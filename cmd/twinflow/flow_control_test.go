//go:build flow

package main

import (
	"image"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Queue both directions separately so that local input can overtake frames
// already on the wire. Both primary screens have a display above them.
type controlPair struct {
	node   [2]duplex
	screen [2]testScreen
	in     [2][]frame
}

func newControlPair() *controlPair {
	p := new(controlPair)
	m := testGroup(image.Rect(0, -100, 100, 0))
	for i := range p.node {
		p.node[i] = duplex{server: i == 0, screen: &p.screen[i], seamless: true, screens: true,
			control:     controlState{syncPause: true},
			arrangement: arrangement{m, m, alignment{side: []edgeSide{rightEdge, leftEdge}[i]}, true},
			emit:        func(f frame) { p.in[1-i] = append(p.in[1-i], f) }}
		p.node[i].rebuildMap()
	}
	return p
}

func (p *controlPair) cross(i int) bool {
	var armed bool
	d := &p.node[i]
	if _, ok := d.crossing(&armed, 99*(1-i), -64, 1-2*i, 0, 100, 100); !ok {
		return false
	}
	d.local(frame{enter})
	return d.sending
}

func (p *controlPair) flush(t *testing.T, i int) {
	t.Helper()
	for _, f := range p.in[i] {
		if err := p.node[i].incomingFrame(f); err != nil {
			t.Fatal(f, err)
		}
	}
	p.in[i] = nil
}

func TestLocalTakeover(t *testing.T) {
	for i := range 2 {
		p := newControlPair()
		j := 1 - i
		a, b := &p.node[i], &p.node[j]
		if !p.cross(i) {
			t.Fatal("initial crossing")
		}
		a.local(frame{keyboard, 32, 0, 4})
		a.local(frame{mouse, 1})
		p.flush(t, j)
		now := time.Now()
		for n := range 40 {
			if b.observePointer(1-2*(n%2), 0, false, now) != nil || !b.receiving {
				t.Fatal("tiny alternating jitter interrupted visit")
			}
		}
		// Delayed button, key and motion from the old owner.
		a.local(frame{mouse, 3, 20})
		a.local(frame{keyboard, 2, 0, 5})
		if err := b.observePointer(0, 0, i == 1, now); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			for step := range 3 {
				if err := b.observePointer(2, -2, false, now.Add(time.Duration(step)*15*time.Millisecond)); err != nil {
					t.Fatal(err)
				}
			}
		}
		p.flush(t, j)
		if b.receiving || p.screen[j].up != 1 || len(p.screen[j].reports) != 2 || p.screen[j].x != 0 ||
			len(p.in[i]) != 1 || p.in[i][0] != reclaimPacket(a.serial) {
			t.Fatal("failed takeover or stale input", i, p.in[i], p.screen[j])
		}
		late := p.in[i][0]
		p.flush(t, i)
		if a.sending || p.screen[i].landing.absolute == nil || p.cross(i) || p.cross(j) {
			t.Fatal("re-entry immediately after reclaim")
		}
		x, y := a.here.native(p.screen[i].landing.absolute.pixels())
		if x != 99*(1-i)-(1-2*i)*returnInset || y != -64 {
			t.Fatal("wrong return monitor or position", x, y)
		}
		for k := range p.node {
			p.node[k].control.guard.arm(now.Add(-time.Second))
		}
		if !p.cross(i) || a.incomingFrame(late) != nil || !a.sending {
			t.Fatal("late return cancelled a fresh visit")
		}
		p.flush(t, j)
		if !b.receiving || b.control.intent != (pointerIntent{}) {
			t.Fatal("new visit inherited movement")
		}
	}
}

func TestTakeoverIntentAndReentry(t *testing.T) {
	var m pointerIntent
	now := time.Now()
	if m.deliberate(7, 0, false, now) || m.deliberate(1, 0, false, now.Add(intentWindow+1)) ||
		!m.deliberate(-9, 0, false, now.Add(intentWindow+2)) {
		t.Fatal("net displacement or timeout")
	}
	var g reentryGuard
	g.arm(now)
	for step := 1; step <= 12; step++ {
		if !g.blocked(now.Add(time.Duration(step)*50*time.Millisecond), testGroup(), 99, 50) {
			t.Fatal("still pushing into seam", step)
		}
	}
	if g.blocked(now.Add(650*time.Millisecond), testGroup(), 80, 50) || !g.until.IsZero() {
		t.Fatal("moved back inside")
	}
}

func TestWindowsLocalPointer(t *testing.T) {
	prev := connected
	defer func() { connected = prev }()
	for _, flag := range []uint16{1, 4, 16, 64, 256} {
		var f frame
		connected = &peerLink{duplex: duplex{receiving: true, incoming: 19, screen: &testScreen{}, emit: func(p frame) { f = p }}}
		if !blockLocalCrossing(80, 200, flag, pcPointerTag) || !blockLocalCrossing(0, 0, flag<<1|0xc00, 0) || !connected.receiving {
			t.Fatal("injected mouse, wheel or button-up reclaimed")
		}
		if !blockLocalCrossing(0, 0, flag, 0) || connected.receiving || f != reclaimPacket(19) {
			t.Fatal("did not reclaim on physical button-down", flag)
		}
	}
}

func TestPauseInEitherDirection(t *testing.T) {
	for i := range 2 {
		p := newControlPair()
		a, b := &p.node[0], &p.node[1]
		if !p.cross(i) {
			t.Fatal("start")
		}
		p.flush(t, 1-i)
		if err := a.setPause(true, true); err != nil {
			t.Fatal(err)
		}
		p.flush(t, 1)
		p.flush(t, 0)
		if a.control.mode() != pausedHere || b.control.mode() != pausedThere || p.cross(0) || p.cross(1) ||
			a.sending || b.sending || a.receiving || b.receiving || p.screen[1-i].up != 1 {
			t.Fatal("pause left a live visit", i)
		}
		if !strings.Contains(trayTip(panelState{Connected: true, Crossing: b.control.mode()}, false), "对方已暂停") {
			t.Fatal("missing peer status")
		}
		// Both users clicked before seeing the other request. Each can
		// resume only their own pause, and must not echo peer updates.
		if b.setPause(true, true) != nil || a.setPause(true, false) != nil {
			t.Fatal("toggle")
		}
		p.flush(t, 0)
		p.flush(t, 1)
		if b.control.mode() != pausedHere || a.control.mode() != pausedThere || len(p.in[0])+len(p.in[1]) != 0 {
			t.Fatal("one end cancelled the other's pause")
		}
		if b.setPause(true, false) != nil {
			t.Fatal("resume")
		}
		p.flush(t, 0)
		if !p.cross(1 - i) {
			t.Fatal("could not resume")
		}
		p.flush(t, i)
		if !p.node[i].receiving {
			t.Fatal("did not receive after resume")
		}
	}
}

func TestPauseDuringEntry(t *testing.T) {
	for _, sync := range []bool{false, true} {
		p := newControlPair()
		a, b := &p.node[0], &p.node[1]
		b.control.syncPause = sync
		if !p.cross(0) || b.setPause(true, true) != nil || (!sync && len(p.in[0]) > 0) {
			t.Fatal("pause sent unsupported packet")
		}
		a.local(frame{keyboard, 2, 0, 4})
		p.flush(t, 1)
		p.flush(t, 0)
		p.flush(t, 1)
		if a.sending || b.receiving || len(p.screen[1].reports) > 0 || !b.control.local || a.control.peer != sync {
			t.Fatal("pause lost race with entry")
		}
		if b.incomingFrame(frame{crossingPause, 2}) == nil || (!sync && b.incomingFrame(frame{crossingPause, 1}) == nil) {
			t.Fatal("bad pause accepted")
		}
	}
}

func TestPauseSurvivesReconnect(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	prev := connected
	defer func() { connected = prev }()
	opt := localOptions{Interface: "eth", Folders: true, MiB: 64}
	if err := saveOptions(opt); err != nil {
		t.Fatal(err)
	}
	clip := make(chan struct{}, 1)
	var packets []frame
	connect := func() {
		connected = &peerLink{buttons: clip, cancel: func() { t.Fatal("pause disconnected the link") },
			duplex: duplex{screen: &testScreen{}, control: controlState{local: options().CrossingPaused, syncPause: true},
				emit: func(f frame) { packets = append(packets, f) }}}
	}
	connect()
	if err := setCrossingPaused(true); err != nil || crossingMode() != pausedHere || len(clip) != 0 {
		t.Fatal("pause touched clipboard or failed", err)
	}
	connected = nil
	if crossingMode() != pausedHere {
		t.Fatal("pause lost offline")
	}
	connect()
	connected.announcePause()
	if err := setCrossingPaused(false); err != nil || !reflect.DeepEqual(options(), opt) || len(clip) != 0 || crossingMode() != crossingEnabled {
		t.Fatal("resume damaged saved settings", err)
	}
	if len(packets) != 3 || packets[0] != (frame{crossingPause, 1}) || packets[1] != packets[0] || packets[2] != (frame{crossingPause}) {
		t.Fatal("pause announcements", packets)
	}
}

type menuScreen struct{ testScreen }

func (*menuScreen) enter(landing) error { return errDesktopBusy }

func TestBusyMenuRejectsVisitWithoutDisconnect(t *testing.T) {
	p := newControlPair()
	p.node[1].screen = &menuScreen{}
	if !p.cross(0) {
		t.Fatal("expected crossing")
	}
	p.flush(t, 1)
	p.flush(t, 0)
	if p.node[0].sending || p.node[1].receiving || p.cross(0) {
		t.Fatal("menu left control active")
	}
}
