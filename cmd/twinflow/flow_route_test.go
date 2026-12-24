//go:build flow

package main

import (
	"crypto/tls"
	"os"
	"strings"
	"testing"
	"time"
)

func TestHandoffGate(t *testing.T) {
	for bits := 0; bits < 32; bits++ {
		s := handoffState{bits&1 != 0, bits&2 != 0, bits&4 != 0, bits&8 != 0, bits&16 != 0}
		if s.allowed() != (bits == 3) {
			t.Fatalf("bad handoff state %+v", s)
		}
	}
	for _, v := range []struct {
		panel  panelState
		remote bool
		want   string
	}{
		{panelState{}, false, "未连接"}, {panelState{Pin: "12345678"}, false, "确认配对"},
		{panelState{Trusted: true}, false, "等待对方"}, {panelState{Trusted: true, Paused: true}, false, "已暂停"},
		{panelState{Connected: true}, false, "向左"}, {panelState{Connected: true}, true, "F12"},
	} {
		if tip := trayTip(v.panel, v.remote); !strings.Contains(tip, v.want) || strings.Contains(tip, "12345678") {
			t.Fatal(tip)
		}
	}
}
func TestTrayGesture(t *testing.T) {
	for _, tc := range []struct {
		modern bool
		w, l   uintptr
		want   trayAction
	}{
		{true, 0, 0x10400, trayShow}, {true, 0, 0x10401, trayShow},
		{true, 0, 0x1007b, trayPopup}, {true, 1, 0x10205, trayIgnore},
		{true, 1, 0x20400, trayIgnore}, {true, 1, 0x10202, trayIgnore},
		{false, 1, 0x202, trayShow}, {false, 1, 0x205, trayPopup},
		{false, 2, 0x205, trayIgnore}, {false, 1, 0x200, trayIgnore},
	} {
		if got := trayGesture(tc.modern, tc.w, tc.l); got != tc.want {
			t.Fatalf("unexpected tray action %v for %+v", got, tc)
		}
	}
}

func TestMacRoutedKeyboard(t *testing.T) {
	var i inputs
	for _, tc := range []struct {
		vk, scan, flags uint32
		want            frame
	}{
		{0xa1, 54, 1, frame{keyboard, 32}}, {'A', 30, 0, frame{keyboard, 32, 0, 4}},
		{0xa1, 54, 0x81, frame{keyboard, 0, 0, 4}}, {'A', 30, 128, frame{keyboard}},
		{0x10, 54, 1, frame{keyboard, 32}}, {0x10, 54, 129, frame{keyboard}},
		{0x14, 58, 0, frame{keyboard, 0, 0, 57}}, {0x14, 58, 128, frame{keyboard}},
	} {
		if got, ok := i.macRoutedKey(tc.vk, tc.scan, tc.flags); !ok || got != tc.want {
			t.Fatal(tc, got)
		}
	}
	if _, ok := i.macRoutedKey(0xa1, 54, 0x10); ok {
		t.Fatal("injected shift")
	}
}
func TestRouteEvents(t *testing.T) {
	var i inputs
	for _, tc := range []struct {
		vk, scan, flags uint32
		want            frame
	}{
		{0xa2, 29, 0, frame{keyboard, 1}}, {'C', 46, 0, frame{keyboard, 1, 0, 6}},
		{'C', 46, 0x80, frame{keyboard, 1}}, {0xa2, 29, 0x80, frame{keyboard}},
		{0xa3, 29, 1, frame{keyboard, 16}}, {0xa3, 29, 0x81, frame{keyboard}},
		{0xa1, 0x36, 0, frame{keyboard, 32}}, {0xa0, 0x2a, 0, frame{keyboard, 34}},
		{0xa0, 0x2a, 0x80, frame{keyboard, 32}}, {'A', 0x1e, 0, frame{keyboard, 32, 0, 4}},
		{'A', 0x1e, 0x80, frame{keyboard, 32}}, {0xa1, 0x36, 0x80, frame{keyboard}},
		{0x25, 75, 1, frame{keyboard, 0, 0, 80}}, {0x25, 75, 0x81, frame{keyboard}},
		{0x7b, 88, 0, frame{leave}},
	} {
		if p, ok := i.routedKey(tc.vk, tc.scan, tc.flags); !ok || p != tc.want {
			t.Fatal(tc, p)
		}
	}
	if _, ok := i.routedKey(0x7b, 88, 0x80); ok {
		t.Fatal("F12 release escaped")
	}
	if _, ok := i.routedKey('C', 46, 0x10); ok {
		t.Fatal("synthetic key accepted")
	}
	for _, tc := range []struct {
		msg, data           uint32
		buttons, wheel, pan byte
	}{
		{0x201, 0, 1, 0, 0}, {0x204, 0, 3, 0, 0}, {0x202, 0, 2, 0, 0}, {0x205, 0, 0, 0, 0},
		{0x207, 0, 4, 0, 0}, {0x208, 0, 0, 0, 0},
		{0x20b, 1 << 16, 8, 0, 0}, {0x20c, 1 << 16, 0, 0, 0},
		{0x20b, 2 << 16, 16, 0, 0}, {0x20c, 2 << 16, 0, 0, 0},
		{0x20a, 60 << 16, 0, 0, 0}, {0x20a, 60 << 16, 0, 1, 0}, {0x20e, 0xff88 << 16, 0, 0, 255},
	} {
		if p, ok := i.routedMouse(tc.msg, tc.data); !ok || p != (frame{mouse, tc.buttons, 0, 0, 0, 0, tc.wheel, tc.pan}) {
			t.Fatal(tc, p)
		}
	}
	if _, ok := i.routedMouse(0x200, 0); ok {
		t.Fatal("motion forwarded twice")
	}
}

// Use the actual sender's keepalive and receive loops, without Windows UI,
// hooks or real input. Leave idle for longer than the socket read deadline.
func TestIdleSession(t *testing.T) {
	idle := 2300 * time.Millisecond
	if s := os.Getenv("TWINFLOW_TEST_IDLE"); s != "" {
		var err error
		if idle, err = time.ParseDuration(s); err != nil {
			t.Fatal(err)
		}
	}
	s, c := pair(t, false)
	m := &mock{right: 46500}
	done := make(chan error, 1)
	go func() { done <- receive(s, m) }()
	if p, e := read(c); e != nil || p[0] != ready {
		t.Fatal(e, p)
	}
	frames := make(chan frame, 16)
	back := make(chan uint16, 2)
	go transmitFrames(c, frames)
	go readReturns(c, func(y uint16) { back <- y })
	var armed bool
	crossesLeft(&armed, 320, 50)
	select {
	case e := <-done:
		t.Fatal("idle connection dropped", e)
	case <-time.After(idle):
	}
	if !crossesLeft(&armed, 0, -3) {
		t.Fatal("edge lost while idle")
	}
	frames <- position(enter, 45200)
	var i inputs
	click, _ := i.routedMouse(0x201, 0)
	frames <- click
	release, _ := i.routedMouse(0x202, 0)
	frames <- release
	p, _ := i.routedKey('C', 46, 0)
	frames <- p
	frames <- i.move(20, -10, 0, 0)
	select {
	case y := <-back:
		if y != 46500 {
			t.Fatal("bad return", y)
		}
	case e := <-done:
		t.Fatal("lost after idle", e)
	case <-time.After(2 * time.Second):
		t.Fatal("did not return after idle")
	}
	c.(*tls.Conn).NetConn().Close()
	<-done
	if m.y != 45200 || len(m.reports) != 5 || m.reports[0][0] != 1 || m.reports[2][2] != 6 || m.reports[3][2] != 0 {
		t.Fatal(m)
	}
	t.Logf("After %v idle: edge, button, keyboard, return and release OK", idle)
}

func TestPanelKeyboard(t *testing.T) {
	var i inputs
	for _, tc := range []struct {
		vk, scan, flags uint16
		want            frame
		send            bool
	}{
		{0x10, 54, 0, frame{keyboard, 32}, true},
		{'A', 30, 0, frame{keyboard, 32, 0, 4}, true},
		{'A', 30, 1, frame{keyboard, 32}, true},
		{0x10, 54, 1, frame{keyboard}, true},
		{0x11, 29, 2, frame{keyboard, 16}, true},
		{0x11, 29, 3, frame{keyboard}, true},
		{0x14, 58, 0, frame{keyboard, 0, 0, 57}, true},
		{0x14, 58, 1, frame{keyboard}, true},
		{0xff, 42, 2, frame{}, false},
		{0x13, 29, 4, frame{}, false},
		{0x7b, 88, 0, frame{leave}, true},
	} {
		var b [16]byte
		le.PutUint16(b[:], tc.scan)
		le.PutUint16(b[2:], tc.flags)
		le.PutUint16(b[6:], tc.vk)
		if p, ok := i.panelKey(b[:], macOS); ok != tc.send || p != tc.want {
			t.Fatal(tc, p, ok)
		}
	}
}
