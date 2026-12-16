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
	side     edgeSide
}

func (s *testScreen) home(r int)                    { s.back = r }
func (s *testScreen) reset() error                  { s.up++; return nil }
func (s *testScreen) placed(side edgeSide)          { s.side = side }
func (s *testScreen) scrollPixels(v, h int16) error { return nil }

func TestDuplex(t *testing.T) {
	for _, local := range []platform{macOS, windowsOS} {
		for _, peer := range []platform{macOS, windowsOS} {
			s, c := pair(t, false)
			ctx := context.Background()
			type result struct {
				b   bond
				p   platform
				err error
			}
			resultCh := make(chan result, 1)
			go func() {
				b, p, err := negotiatePeer(ctx, connectionResult{c: s.(*tls.Conn), rec: bond{Role: listenRole}}, true, local, 0, nil)
				resultCh <- result{b, p, err}
			}()
			hello, err := read(c)
			if err != nil {
				t.Fatal(err)
			}
			b, p, err := negotiatePeer(ctx, connectionResult{c: c.(*tls.Conn), hello: hello, rec: bond{Role: dialRole}}, false, peer, 0, nil)
			a := <-resultCh
			if a.err != nil || err != nil || a.p != peer || p != local || a.b.Side.opposite() != b.Side {
				t.Fatal(a.err, err, a.p, p)
			}
			var screens [2]testScreen
			var nodes [2]duplex
			var packets [2][]frame
			var saved [2]edgeSide
			for i := range nodes {
				saved[i] = initialSide([]platform{local, peer}[i], []platform{peer, local}[i], i == 0)
				nodes[i] = duplex{server: i == 0, side: saved[i], screen: &screens[i],
					emit: func(f frame) { packets[1-i] = append(packets[1-i], f) },
					save: func(s edgeSide) error { saved[i] = s; return nil }}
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
				if err := nodes[1].change(dir); err != nil {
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
