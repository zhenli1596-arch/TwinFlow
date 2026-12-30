//go:build flow

package main

import (
	"context"
	"crypto/tls"
	"testing"
	"time"
)

type testScreen struct {
	mock
	back, up int
	landing  landing
	x, py    int
	monitor  display
	side     edgeSide
	busy     bool
}

func (s *testScreen) home(l landing)                { s.back = l.ratio; s.landing = l }
func (s *testScreen) enter(l landing) error         { s.landing = l; return s.mock.enter(uint16(l.ratio)) }
func (s *testScreen) moveTo(x, y int) error         { s.x, s.py = x, y; return nil }
func (s *testScreen) display() display              { return s.monitor }
func (s *testScreen) reset() error                  { s.up++; return nil }
func (s *testScreen) placed(side edgeSide)          { s.side = side }
func (s *testScreen) pauseChanged()                 {}
func (s *testScreen) inputReleased() bool           { return !s.busy }
func (s *testScreen) scrollPixels(v, h int16) error { return nil }

func TestDuplex(t *testing.T) {
	for _, local := range []platform{macOS, windowsOS} {
		for _, peer := range []platform{macOS, windowsOS} {
			s, c := pair(t, false)
			ctx := context.Background()
			type result struct {
				enabled layoutSupport
				b       bond
				p       platform
				err     error
			}
			resultCh := make(chan result, 1)
			go func() {
				b, p, enabled, err := negotiatePeer(ctx, connectionResult{c: s.(*tls.Conn), rec: bond{Role: listenRole, Shift: 183, Sizes: calibration{270, 238}}}, true, local, 0, nil)
				resultCh <- result{enabled, b, p, err}
			}()
			hello, err := read(c)
			if err != nil {
				t.Fatal(err)
			}
			b, p, enabled, err := negotiatePeer(ctx, connectionResult{c: c.(*tls.Conn), hello: hello, rec: bond{Role: dialRole}}, false, peer, 0, nil)
			a := <-resultCh
			if !enabled.pause || !a.enabled.pause || !enabled.wake || !a.enabled.wake || !enabled.sharedRTT || !a.enabled.sharedRTT {
				t.Fatal("pause, wake or shared heartbeat negotiation")
			}
			if !enabled.origins || !a.enabled.origins || !enabled.screens || !a.enabled.screens || !a.enabled.seamless || !enabled.seamless || !enabled.calibratable || !a.enabled.calibratable || b.Shift != -183 || b.Sizes != (calibration{238, 270}) || a.err != nil || err != nil || a.p != peer || p != local || a.b.Side.opposite() != b.Side {
				t.Fatal(a.err, err, a.p, p)
			}
			var screens [2]testScreen
			var nodes [2]duplex
			var packets [2][]frame
			var saved [2]edgeSide
			for i := range nodes {
				saved[i] = initialSide([]platform{local, peer}[i], []platform{peer, local}[i], i == 0)
				nodes[i] = duplex{server: i == 0, arrangement: arrangement{alignment: alignment{side: saved[i]}}, screen: &screens[i],
					emit: func(f frame) { packets[1-i] = append(packets[1-i], f) },
					save: func(v alignment) error { saved[i] = v.side; return nil }}
			}
			flush := func() {
				for len(packets[0])+len(packets[1]) > 0 {
					for j := range nodes {
						for _, f := range packets[j] {
							if e := nodes[j].incomingFrame(f); e != nil {
								t.Fatal(e)
							}
						}
						packets[j] = nil
					}
				}
			}
			for dir := leftEdge; dir <= bottomEdge; dir++ {
				if err := nodes[1].change(alignment{side: dir}); err != nil {
					t.Fatal(err)
				}
				flush()
				if nodes[1].side != dir || saved[1] != dir || saved[0] != dir.opposite() {
					t.Fatal("layout", dir, saved)
				}
				for j := range nodes {
					in, out := &nodes[j], &screens[1-j]
					out.right = 44123
					in.local(position(enter, 21345))
					in.local(frame{keyboard, 32, 0, 4})
					in.local(frame{mouse, 1})
					in.local(frame{mouse, 0, 3})
					flush()
					if in.sending || nodes[1-j].receiving || out.y != 21345 || screens[j].back != 44123 || out.up == 0 {
						t.Fatal(local, peer, dir, j)
					}
				}
			}
			nodes[0].local(position(enter, 1))
			nodes[1].local(position(enter, 2))
			flush()
			if !nodes[0].sending || !nodes[1].receiving || nodes[1].sending || nodes[0].receiving {
				t.Fatal("double handoff")
			}
			count := screens[1].up
			nodes[0].local(frame{leave})
			flush()
			if screens[1].up != count+1 || nodes[1].receiving {
				t.Fatal("F12 release")
			}
		}
	}
}
func TestFourEdges(t *testing.T) {
	for side := leftEdge; side <= bottomEdge; side++ {
		w, h := 2560, 1440
		x, y := side.point(302, 0, w, h)
		ax, ay := side.point(302, 20, w, h)
		armed := false
		side.crossing(&armed, ax, ay, 0, 0, w, h)
		if along, ok := side.crossing(&armed, x, y, x-ax, y-ay, w, h); !ok || along != 302 || armed {
			t.Fatal(side)
		}
		sx, sy := side.point(312, 10, w, h)
		dx, dy := side.point(307, 0, w, h)
		r := side.intersection(sx, sy, (dx-sx)*3, (dy-sy)*3, w, h)
		if r != edgeRatio(307, side.span(w, h)) {
			t.Fatal("diagonal", side, r)
		}
	}
}
func TestPCInput(t *testing.T) {
	var keys []byte
	k := pcKeyboard{key: func(s pcScan, down bool) bool {
		if down {
			keys = append(keys, s.code)
		} else {
			keys = append(keys, s.code|128)
		}
		return true
	}}
	now := time.Now()
	var r [8]byte
	r[0], r[2] = 32, 4
	k.update(r[:], now)
	k.tick(now)
	k.update(make([]byte, 8), now)
	if string(keys) != string([]byte{54, 30, 30, 158, 182}) || !pcCodes[79].extended || pcCodes[89].extended {
		t.Fatal(keys)
	}
	var flags []uint32
	m := pcMouse{w: 1920, h: 1080, side: rightEdge, inject: func(f uint32, x, y, data int) bool { flags = append(flags, f); return true }}
	m.update([]byte{31, 5, 0, 3, 0, 1, 255})
	m.update(make([]byte, 7))
	if len(flags) != 13 || flags[0] != 0x8001 || flags[6] != 0x800 || flags[12] != 0x100 || m.buttons != 0 || m.x != 5 || m.y != 3 {
		t.Fatal(flags)
	}
}

func TestPCRepeatDeadline(t *testing.T) {
	presses := 0
	k := pcKeyboard{delay: 500 * time.Millisecond, step: 35 * time.Millisecond, key: func(_ pcScan, down bool) bool {
		if down {
			presses++
		}
		return true
	}}
	start := time.Now()
	first := start.Add(k.delay)
	report := []byte{0, 0, 4, 0, 0, 0, 0, 0}
	for ms := 0; ms <= 500; ms += 50 {
		now := start.Add(time.Duration(ms) * time.Millisecond)
		if k.update(report, now) != nil || k.nextRepeat(now) != first {
			t.Fatal("confirmation postponed the first repeat")
		}
	}
	if !k.tick(first.Add(-time.Millisecond)) || presses != 1 || !k.tick(first.Add(4*time.Millisecond)) || presses != 2 || k.due != first.Add(k.step) {
		t.Fatal("early repeat or timer drift")
	}
	late := first.Add(150 * time.Millisecond)
	if !k.tick(late) || presses != 3 || k.due != late.Add(k.step) || !k.nextRepeat(late.Add(1)).IsZero() {
		t.Fatal("late repeat burst or expiration")
	}
	if !k.tick(late.Add(k.step)) || presses != 3 {
		t.Fatal("repeated without confirmation")
	}
	if k.update(report, late.Add(k.step)) != nil || k.nextRepeat(late.Add(k.step)).IsZero() {
		t.Fatal("did not resume after confirmation")
	}
	report[2] = 0
	if k.update(report, late.Add(2*k.step)) != nil || !k.nextRepeat(late.Add(2*k.step)).IsZero() {
		t.Fatal("key release")
	}
}

func TestOlderPeer(t *testing.T) {
	s, c := pair(t, false)
	old := frame{ready, 0, 0, 0, 4, byte(windowsOS), byte(leftEdge), byte(dialRole)}
	done := make(chan error, 1)
	go func() {
		if _, err := read(c); err != nil {
			done <- err
			return
		}
		done <- send(c, old)
	}()
	b, _, enabled, err := negotiatePeer(context.Background(), connectionResult{c: s.(*tls.Conn), rec: bond{Role: listenRole, Side: rightEdge}}, true, macOS, 0, nil)
	if err != nil || <-done != nil || enabled.seamless || enabled.calibratable || enabled.pause || enabled.wake || enabled.sharedRTT || b.Side != rightEdge {
		t.Fatal("0.7.0 compatibility", err, enabled)
	}
}

func TestPreviousHeartbeat(t *testing.T) {
	s, c := pair(t, false)
	// v0.15.0 understands all features through wake, but needs its own probe.
	old := frame{ready, 0, 0, 0, 4, byte(windowsOS), byte(leftEdge), byte(dialRole), 127}
	done := make(chan frame, 1)
	go func() {
		_, _ = read(c)
		_ = send(c, old)
		layout, _ := read(c)
		done <- layout
	}()
	_, _, enabled, err := negotiatePeer(context.Background(), connectionResult{c: s.(*tls.Conn), rec: bond{Role: listenRole, Side: rightEdge}}, true, macOS, 0, nil)
	if err != nil || enabled.sharedRTT || !enabled.extended || !enabled.wake || (<-done)[0] != placementCommit {
		t.Fatal("v0.15.0 fallback", enabled, err)
	}
}

func TestLogicalPeer(t *testing.T) {
	s, c := pair(t, false)
	old := frame{ready, 0, 0, 0, 4, byte(windowsOS), byte(leftEdge), byte(dialRole), layoutFeature}
	done := make(chan frame, 1)
	go func() {
		_, _ = read(c)
		_ = send(c, old)
		f, _ := read(c)
		done <- f
	}()
	rec := bond{Role: listenRole, Side: rightEdge, Shift: 48, Sizes: calibration{270, 320}}
	b, _, support, err := negotiatePeer(context.Background(), connectionResult{c: s.(*tls.Conn), rec: rec}, true, macOS, 0, nil)
	if err != nil || !support.seamless || support.calibratable || b.Sizes != (calibration{}) || <-done != (alignment{side: leftEdge, shift: -48}).packet(placementCommit) {
		t.Fatal("0.8 compatibility", support, err)
	}
}
