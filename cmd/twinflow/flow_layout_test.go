//go:build flow

package main

import (
	"math"
	"testing"
)

func TestLocalReturn(t *testing.T) {
	// The PC at 150% starts 320 points below the Mac's upper right corner.
	mac := &testScreen{monitor: newDisplay(1920, 1080, 96, 1000, 4)}
	pc := &testScreen{monitor: newDisplay(2560, 1440, 144, 1000, 0)}
	var toPC, toMac []frame
	var onMac, onPC int
	a := duplex{server: true, screen: mac, arrangement: arrangement{alignment: alignment{side: rightEdge}}, seamless: true,
		emit: func(p frame) { toPC = append(toPC, p) }, save: func(v alignment) error { onMac = v.shift; return nil }}
	b := duplex{screen: pc, arrangement: arrangement{alignment: alignment{side: leftEdge}}, seamless: true,
		emit: func(p frame) { toMac = append(toMac, p) }, save: func(v alignment) error { onPC = v.shift; return nil }}
	flush := func(d *duplex, queue *[]frame) {
		t.Helper()
		for _, p := range *queue {
			if err := d.incomingFrame(p); err != nil {
				t.Fatal(err)
			}
		}
		*queue = nil
	}
	if a.refreshDisplay() != nil || b.refreshDisplay() != nil {
		t.Fatal("display info")
	}
	flush(&a, &toMac)
	flush(&b, &toPC)
	if err := b.change(alignment{side: leftEdge, shift: -260}); err != nil {
		t.Fatal(err)
	}
	flush(&a, &toMac)
	flush(&b, &toPC)
	if a.arrangement != b.arrangement.reverse() || onMac != 260 || onPC != -260 || a.arrangement.offset() != 320 || b.there != mac.monitor {
		t.Fatal("layout mismatch", a.arrangement, b.arrangement, onMac, onPC)
	}
	var armed bool
	move := func(x, y, dx, dy int) bool {
		_, ok := a.crossing(&armed, x, y, dx, dy, 1920, 1080)
		return ok
	}
	if move(1919, 319, 2, 0) || move(1913, 620, -6, 301) || !move(1919, 632, 18, 12) {
		t.Fatal("wrong entry segment")
	}
	a.local(frame{enter})
	flush(&b, &toPC)
	x, y := pc.landing.point(pc.monitor, leftEdge).pixels()
	if x != 18 || y != 468 || !b.receiving {
		t.Fatal("diagonal overshoot", x, y)
	}
	var in inputs
	a.local(in.move(11, 0, 0, 0))
	a.local(in.move(-41, 15, 0, 0))
	// Nothing has reached the peer yet. A round trip must not be needed.
	x, y = mac.landing.point(mac.monitor, rightEdge).pixels()
	if a.sending || !b.receiving || x != 1911 || y != 642 || len(toMac) != 0 {
		t.Fatal("lost movement while returning", x, y, a.sending, b.receiving)
	}
	if !move(1919, 642, 8, 0) {
		t.Fatal("8-pixel dead zone after return")
	}
	a.local(frame{enter})
	flush(&b, &toPC)
	if !b.receiving || pc.up != 1 || pc.landing.inset != 0 || len(toMac) != 0 {
		t.Fatal("immediate reversal")
	}
	a.local(in.move(-1, 0, 0, 0))
	flush(&b, &toPC)
	if a.sending || b.receiving || mac.landing.inset != 1 {
		t.Fatal("one pixel return")
	}
}

func TestSharedEdge(t *testing.T) {
	for s := leftEdge; s <= bottomEdge; s++ {
		a := arrangement{newDisplay(1920, 1080, 96, 1000, 0), newDisplay(1920, 1080, 96, 1000, 0), alignment{side: s, shift: 200}, false}
		if _, ok := a.project(199); ok {
			t.Fatal("gap", s)
		}
		if v, ok := a.project(200); !ok || v != 0 {
			t.Fatal("first row", s, v)
		}
		n, _ := a.spans()
		if _, ok := a.reverse().project(float64(n - 200)); ok {
			t.Fatal("opposite gap", s)
		}
		if v, ok := a.reverse().project(float64(n - 201)); !ok || v != float64(n-1) {
			t.Fatal("last row", s, v)
		}
		x, y := s.opposite().point(n-150, 3, 1920, 1080)
		ex, ey := s.opposite().point(n-150, 0, 1920, 1080)
		path := traversal{at: vector{float64(x), float64(y)}}
		if _, back := path.advance(&a, (ex-x)*2, (ey-y)*2, 0); back {
			t.Fatal("clamped non-overlap", s)
		}
		x, y = s.opposite().point(300, 3, 1920, 1080)
		path.at = vector{float64(x), float64(y)}
		ex, ey = s.opposite().point(300, 0, 1920, 1080)
		if _, back := path.advance(&a, (ex-x)*2, (ey-y)*2, 1); back {
			t.Fatal("drag crossed seam", s)
		}
	}
}

func TestArrangeDrag(t *testing.T) {
	for _, box := range []tile{panelDiagram, {16, 14, 448, 200}} {
		a := arrangement{newDisplay(1920, 1080, 96, 1000, 0), newDisplay(1920, 1080, 96, 1000, 0), alignment{side: rightEdge}, false}
		g := a.diagram(box)
		for _, r := range []tile{g.home, g.peer} {
			x, y := r.x+r.w/2, r.y+r.h/2
			d := beginDrag(a, box, x, y)
			if d == nil {
				t.Fatal("missed display")
			}
			sign := 1.
			if r == g.home {
				sign = -1
			}
			b := d.moved(box, x, y+sign*r.h/4)
			if b.side != rightEdge || b.offset() != 540 {
				t.Fatal("offset", b)
			}
			q := b.diagram(box)
			if math.Abs(q.to.y-q.from.y-r.h/2) > .001 {
				t.Fatal("seam size")
			}
			if c := d.moved(box, x-sign*r.w/2, y-sign*r.h/2); c.side != topEdge || c.shift != 0 {
				t.Fatal("rotate", c)
			}
		}
	}
}
