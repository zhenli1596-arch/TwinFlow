package main

import (
	"bytes"
	"crypto/tls"
	"net"
	"testing"
	"time"
	"unsafe"
)

func TestRawInputPacket(t *testing.T) {
	var p rawInputPacket
	if unsafe.Alignof(p) < 4 || uintptr(unsafe.Pointer(&p))%4 != 0 {
		t.Fatal("GetRawInputData requires DWORD alignment")
	}
	const header = 8 + 2*unsafe.Sizeof(uintptr(0))
	if unsafe.Sizeof(p.header) != header || unsafe.Offsetof(p.body) != header || unsafe.Sizeof(p) != header+104 {
		t.Fatal("RAWINPUTHEADER and payload must be contiguous")
	}
	// Simulate Win32 writing the memory by offset, independently of the fields.
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&p)), unsafe.Sizeof(p))
	le.PutUint32(buf[4:], uint32(header+24))
	le.PutUint32(buf[header+12:], 0xffffffed) // -19, towards the left edge
	le.PutUint32(buf[header+16:], 7)
	if x, y, ok := p.relativeMove(); !ok || x != -19 || y != 7 {
		t.Fatalf("mouse delta (%d, %d), valid=%v", x, y, ok)
	}
	buf[header] = 1
	if _, _, ok := p.relativeMove(); ok {
		t.Fatal("absolute movement accepted")
	}
	buf[header], buf[0], buf[8] = 0, 1, 1
	if _, _, ok := p.relativeMove(); ok || !p.foregroundKey() {
		t.Fatal("keyboard report misclassified")
	}
	buf[header-unsafe.Sizeof(uintptr(0))] = 1
	if p.foregroundKey() {
		t.Fatal("background keyboard report accepted")
	}
}

type mock struct {
	y              uint16
	right          int
	exitDX, exitDY int16
	reports        [][]byte
}

func (m *mock) enter(y uint16) error { m.y = y; return nil }
func (m *mock) edge(dx, dy int16) int {
	m.exitDX, m.exitDY = dx, dy
	return m.right
}
func (m *mock) report(key bool, d []byte) error {
	m.reports = append(m.reports, append([]byte{}, d...))
	return nil
}
func pair(t *testing.T, bad bool) (net.Conn, net.Conn) {
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	key := make([]byte, 16)
	s := tls.Server(a, secure(key, true))
	if bad {
		key[0] = 1
	}
	c := tls.Client(b, secure(key, false))
	s.SetDeadline(time.Now().Add(time.Second))
	c.SetDeadline(time.Now().Add(time.Second))
	done := make(chan error, 1)
	go func() { done <- s.Handshake() }()
	e := c.Handshake()
	se := <-done
	if bad {
		if e == nil || se == nil {
			t.Fatal("accepted invalid secret")
		}
	} else if e != nil || se != nil {
		t.Fatal(e, se)
	}
	return s, c
}
func TestBadKey(t *testing.T) { pair(t, true) }
func TestSession(t *testing.T) {
	for _, edge := range []int{-1, 9000} {
		s, c := pair(t, false)
		m := &mock{right: edge}
		done := make(chan error, 1)
		go func() { done <- receive(s, m) }()
		if p, e := read(c); e != nil || p[0] != ready {
			t.Fatal(p, e)
		}
		var i inputs
		i.key(29, 0)
		k, _ := i.key(30, 0)
		for _, p := range []frame{position(enter, 41000), k, i.move(-9, 8, 0x400, -120), i.move(3, 0, 0, 0)} {
			if e := send(c, p); e != nil {
				t.Fatal(e)
			}
		}
		if edge >= 0 {
			if p, e := read(c); e != nil || p != position(leave, edge) {
				t.Fatal(p, e)
			}
		}
		c.(*tls.Conn).NetConn().Close()
		<-done
		r := m.reports
		n := len(r)
		if m.y != 41000 || n < 4 || !bytes.Equal(r[0], []byte{1, 0, 4, 0, 0, 0, 0, 0}) || !bytes.Equal(r[1], []byte{0, 247, 255, 8, 0, 255, 0}) || !bytes.Equal(r[n-2], make([]byte, 8)) || !bytes.Equal(r[n-1], make([]byte, 7)) {
			t.Fatal(m)
		}
	}
}
func TestPhysical(t *testing.T) {
	var i inputs
	for _, tc := range []struct {
		code, flags uint16
		mod, key    byte
	}{{91, 2, 8, 0}, {46, 0, 8, 6}, {46, 1, 8, 0}, {91, 3, 0, 0}, {28, 2, 0, 88}} {
		p, ok := i.key(tc.code, tc.flags)
		if !ok || p[1] != tc.mod || p[3] != tc.key {
			t.Fatal(p)
		}
	}
	if i.move(0, 0, 0x401, 60)[6] != 0 || i.move(0, 0, 0x400, 60)[6] != 1 || i.move(0, 0, 2, 0)[1] != 0 {
		t.Fatal("mouse")
	}
}

func TestEdgeHeights(t *testing.T) {
	for _, h := range []int{720, 768, 900, 1080, 1200, 1440, 1600, 2160, 2880, 4320} {
		for row := 0; row < h; row++ {
			r := edgeRatio(row, h)
			if got := edgeRow(r, h); got != row {
				t.Fatalf("height %d row %d returned at %d", h, row, got)
			}
			for _, to := range []int{1080, 1440, 2160} {
				want := (row*(to-1) + (h-1)/2) / (h - 1)
				if got := edgeRow(r, to); got < want-1 || got > want+1 {
					t.Fatalf("row %d of %d mapped to %d of %d, expected %d", row, h, got, to, want)
				}
			}
		}
		if edgeRatio(-1, h) != 0 || edgeRatio(h, h) != 65535 || edgeRow(-1, h) != 0 || edgeRow(65536, h) != h-1 {
			t.Fatal("unclamped display edge", h)
		}
	}
}

func TestKeyboardRollover(t *testing.T) {
	var in inputs
	for _, k := range []byte{115, 64, 229, 4, 63, 75, 5, 65} {
		in.usage(k, true)
	}
	if got := in.keyboardReport(); got != (frame{keyboard, 32, 0, 1, 1, 1, 1, 1, 1}) {
		t.Fatal("rollover", got)
	}
	want := frame{keyboard, 32, 0, 4, 5, 63, 64, 65, 115}
	if got, ok := in.usage(75, false); !ok || got != want {
		t.Fatal("release order", got)
	}
	if got, ok := in.usage(64, true); !ok || got != want {
		t.Fatal("duplicate make", got)
	}
	for _, k := range []byte{3, 116, 127, 128, 223, 232, 255} {
		if _, ok := in.usage(k, true); ok || in.keyboardReport() != want {
			t.Fatal("accepted unsupported usage", k)
		}
	}
}
func TestWheelRemainderInMotion(t *testing.T) {
	var in inputs
	if p := in.move(0, 0, 0xc01, 120*128+10); p[1] != 1 || p[6] != 127 || p[7] != 127 {
		t.Fatal(p)
	}
	if p := in.move(-20, 22, 0, 0); p[1] != 1 || p[6] != 1 || p[7] != 1 || in.wheel != 10 || in.pan != 10 {
		t.Fatal(p)
	}
	if p := in.move(0, 0, 0xc02, -130); p[1] != 0 || p[6] != 255 || p[7] != 255 || in.wheel != 0 || in.pan != 0 {
		t.Fatal(p)
	}
}
func TestHandoffWatch(t *testing.T) {
	var in inputs
	for _, held := range []inputs{{buttons: 1}, {mods: 32}, {keys: [2]uint64{1 << 4, 0}}, {keys: [2]uint64{0, 1 << 51}}} {
		for range 1000 {
			if held.slowWatch() {
				t.Fatal("reduced confirmation cadence during hold")
			}
		}
	}
	count := 0
	for ms, step := heldInterval, heldInterval; ms <= 60000; ms += step {
		count++
		if in.slowWatch() {
			step = restInterval
		}
	}
	if count != 248 || !in.resumeWatch() || in.resumeWatch() {
		t.Fatal("idle budget or first input", count)
	}
	for range 1000 {
		for range quietAfter - 1 {
			if in.slowWatch() {
				t.Fatal("activity slowed too early")
			}
		}
		if in.resumeWatch() {
			t.Fatal("unnecessary timer reset")
		}
	}
}

func TestHeldKeyState(t *testing.T) {
	for _, tc := range []struct {
		scan, flags uint16
		usage       byte
	}{
		{14, 0, 42}, {83, 2, 76}, {75, 2, 80}, {30, 0, 4}, {47, 0, 25},
	} {
		var i inputs
		first, ok := i.remoteKey(tc.scan, tc.flags)
		if !ok || first != (frame{keyboard, 0, 0, tc.usage}) {
			t.Fatalf("unexpected key down %v", first)
		}
		for n := 0; n < 40; n++ {
			if p := i.keyboardReport(); p != first {
				t.Fatalf("held report %d changed: %v", n, p)
			}
		}
		i.remoteKey(tc.scan, tc.flags|1)
		if p := i.keyboardReport(); p != (frame{keyboard}) {
			t.Fatalf("key remained down %v", p)
		}
	}
}
