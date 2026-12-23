//go:build flow

package main

import (
	"errors"
	"image"
	"slices"
	"testing"

	"twinhi.d/local/internal/monitor"
)

func testGroup(extra ...image.Rectangle) display {
	screens := []monitor.Screen{{Primary: true, Bounds: image.Rect(0, 0, 100, 100)}}
	for _, r := range extra {
		screens = append(screens, monitor.Screen{Bounds: r})
	}
	return newDisplay(100, 100, 96, 1000, 0).withScreens(screens)
}

func TestTwoExtendedDesktops(t *testing.T) {
	// Each primary has another screen above it. Enter through an upper
	// monitor, move down entirely on the remote PC, return via its lower one.
	var screens [2]testScreen
	var nodes [2]duplex
	var packets [2][]frame
	for i := range nodes {
		screens[i].monitor = testGroup(image.Rect(0, -100, 100, 0))
		nodes[i] = duplex{seamless: true, screens: true, server: i == 0, screen: &screens[i],
			arrangement: arrangement{alignment: alignment{side: []edgeSide{rightEdge, leftEdge}[i]}, calibratable: true},
			emit:        func(f frame) { packets[1-i] = append(packets[1-i], f) }}
		if e := nodes[i].refreshDisplay(); e != nil {
			t.Fatal(e)
		}
	}
	flush := func(i int) {
		t.Helper()
		for _, p := range packets[i] {
			if e := nodes[i].incomingFrame(p); e != nil {
				t.Fatal(p, e)
			}
		}
		packets[i] = nil
	}
	flush(0)
	flush(1)
	for i := range nodes {
		a, b := &nodes[i], &nodes[1-i]
		if a.mapSet == nil || len(a.mapSet.seams) != 2 || !slices.Equal(a.here.monitors(), b.there.monitors()) {
			t.Fatal("layout exchange")
		}
		var armed bool
		sign := 1 - 2*i
		x := 99 * (1 - i)
		if _, ok := a.crossing(&armed, x, -50, sign, 0, 100, 100); !ok {
			t.Fatal("upper monitor")
		}
		if ax, ay, ok := a.routeAnchor(); !ok || ax != x || ay != -50 {
			t.Fatal("wrong local cursor anchor", ax, ay, ok)
		}
		a.local(frame{enter})
		if len(packets[1-i]) != 1 || packets[1-i][0][0] != enterAt {
			t.Fatal("missing absolute entry")
		}
		flush(1 - i)
		target := screens[1-i].landing.absolute
		if target == nil || *target != (vector{float64(99 * i), 50}) {
			t.Fatal("wrong remote landing", target)
		}
		var in inputs
		a.local(in.move(10*sign, 100, 0, 0))
		flush(1 - i)
		if screens[1-i].py != 150 || !b.receiving {
			t.Fatal("internal movement", screens[1-i].py)
		}
		a.local(in.move(-15*sign, 0, 0, 0))
		back := screens[i].landing.absolute
		if back == nil || a.sending || !b.receiving {
			t.Fatal("return must be local")
		}
		if px, py := a.here.native(back.pixels()); px != x-sign*5 || py != 50 {
			t.Fatal("wrong return point", px, py)
		}
		flush(1 - i)
		if b.receiving {
			t.Fatal("release")
		}
	}
	// Moving a screen without changing the desktop extent still invalidates the session.
	screens[0].monitor = testGroup(image.Rect(0, 100, 100, 200))
	if !errors.Is(nodes[0].refreshDisplay(), errDisplay) {
		t.Fatal("layout change")
	}
}
func TestSteppedDesktop(t *testing.T) {
	home := testGroup(image.Rect(0, 100, 200, 200))
	a := arrangement{home, testGroup(), alignment{side: rightEdge, shift: -50}, true}
	m := a.desks()
	if len(m.seams) != 2 || m.shift != image.Pt(100, 0) || a.reverse().desks().shift != image.Pt(-100, 0) {
		t.Fatal("recessed edge", m)
	}
	for _, hit := range []struct{ x, y, dx, dy, tx, ty int }{
		{99, 44, 1, 0, 0, 44}, {170, 100, 0, -1, 70, 99},
		{30, 100, 0, -1, -1, 0}, {199, 145, 1, 0, -1, 0}, {51, 99, 0, 1, -1, 0},
	} {
		var path traversal
		ok := m.cross(&path, hit.x, hit.y, hit.dx, hit.dy)
		if ok != (hit.tx >= 0) {
			t.Fatal(hit, ok)
		}
		if !ok {
			continue
		}
		if x, y := path.entry.absolute.pixels(); x != hit.tx || y != hit.ty {
			t.Fatal(hit, x, y)
		}
		path.at = *path.entry.absolute
		l, back := m.advance(&path, -hit.dx, -hit.dy, 1000, 0)
		if !back || *l.absolute != (vector{float64(hit.x - hit.dx), float64(hit.y - hit.dy)}) {
			t.Fatal("return", hit, l)
		}
		if _, back := m.advance(&path, -hit.dx, -hit.dy, 1000, 1); back {
			t.Fatal("drag handoff")
		}
	}
	g := a.diagram(panelDiagram)
	parts, lines := g.parts(a)
	if len(parts) != 3 || len(lines) != 2 {
		t.Fatal("diagram missing seam")
	}
	for _, p := range parts {
		x, y := p.x+p.w/2, p.y+p.h/2
		drag := beginDrag(a, panelDiagram, x, y)
		if drag == nil {
			t.Fatal("not draggable", p)
		}
		v := drag.moved(panelDiagram, x, y+90)
		if v.here != a.here || v.there != a.there || v.alignment == a.alignment {
			t.Fatal("failed to drag whole group")
		}
	}
	// With an empty recess, clicking the bounding box must not start a drag.
	a.shift = 50
	g = a.diagram(panelDiagram)
	if beginDrag(a, panelDiagram, g.home.x+g.home.w*.75, g.home.y+g.home.h*.25) != nil {
		t.Fatal("grabbed a hole")
	}
}
func TestGroupedDirections(t *testing.T) {
	home := testGroup(image.Rect(-100, 0, 0, 100), image.Rect(-100, 0, 0, 100))
	if len(home.monitors()) != 2 || !home.validGroup() {
		t.Fatal("mirror")
	}
	for side := leftEdge; side <= bottomEdge; side++ {
		a := arrangement{home, testGroup(), alignment{side: side}, false}
		m := a.desks()
		if len(m.seams) == 0 || len(m.seams) != len(a.reverse().desks().seams) {
			t.Fatal(side, m.seams)
		}
		for _, s := range m.seams {
			d := side.axes(1, 0)
			if side == leftEdge || side == topEdge {
				d = d.Mul(-1)
			}
			edge := side.border(m.home.layout[s.home])
			if side == rightEdge || side == bottomEdge {
				edge--
			}
			p := side.axes(edge, (s.lo+s.hi)/2).Sub(home.primary().Min)
			var tr traversal
			if !m.cross(&tr, p.X, p.Y, d.X, d.Y) {
				t.Fatal("missed", side, p)
			}
			tr.at = *tr.entry.absolute
			l, ok := m.advance(&tr, -d.X, -d.Y, 1000, 0)
			if !ok || image.Pt(home.native(l.absolute.pixels())) != p.Sub(d) {
				t.Fatal("asymmetric", side, p, l)
			}
		}
	}
}
func TestGroupedMotion(t *testing.T) {
	m := arrangement{testGroup(), testGroup(image.Rect(100, 0, 200, 100)), alignment{side: rightEdge}, false}.desks()
	for _, gain := range []int{100, 300, 700, 1000, 2000} {
		tr := traversal{at: vector{99, 40}}
		for i := 0; i < 10; i++ {
			m.advance(&tr, 1, 0, gain, 0)
		}
		if x, _ := tr.at.pixels(); x != 99+gain/100 {
			t.Fatalf("gain %d stalled or jumped at the join: %v", gain, tr.at)
		}
	}
	m = arrangement{testGroup(), testGroup(image.Rect(100, 50, 200, 150)), alignment{side: rightEdge}, false}.desks()
	tr := traversal{at: vector{94, 20}}
	m.advance(&tr, 50, 3, 1000, 0)
	if tr.at != (vector{99, 23}) {
		t.Fatal("jumped across gap", tr.at)
	}
	m.advance(&tr, 0, 55, 1000, 0)
	m.advance(&tr, 25, 0, 1000, 0)
	if tr.at != (vector{124, 78}) {
		t.Fatal("failed to enter extension", tr.at)
	}
}
func TestGroupProtocolLimits(t *testing.T) {
	m := testGroup(image.Rect(-100, -10, 0, 90))
	if m.contains(180, 0) || m.contains(10, 109) || !m.contains(190, 90) {
		t.Fatal("wrong virtual desktop")
	}
	for _, bad := range []display{
		testGroup(image.Rect(0, 50, 100, 150)), testGroup(image.Rect(0, 100, 1, 150)), testGroup(image.Rect(100, 0, 66000, 100)),
	} {
		if bad.validGroup() && bad.valid() {
			t.Fatal("invalid accepted", bad)
		}
	}
	var dec screenDecoder
	if dec.add(frame{screenRect}) == nil || dec.add(frame{screenCount, 33}) == nil || dec.add(frame{screenCount, 2}) != nil || dec.finish(&m) == nil {
		t.Fatal("invalid screen packet")
	}
	var sent []frame
	d := duplex{screen: &testScreen{monitor: m}, seamless: true, arrangement: arrangement{calibratable: true}, emit: func(p frame) { sent = append(sent, p) }}
	if d.refreshDisplay() != nil || d.here != m.single() || len(sent) != 2 || sent[0][0] != panelInfo || sent[1][0] != displayInfo || d.incomingFrame(frame{screenCount, 2}) == nil {
		t.Fatal("legacy fallback", sent)
	}
	d.here = m
	d.receiving = true
	if d.incomingFrame(position(pointerAt, 180)) == nil {
		t.Fatal("pointer in gap")
	}
	mouse := pcMouse{virtual: true, w: 200, h: 110, inject: func(flags uint32, x, y, _ int) bool { return flags == 0xc001 && x*200/65536 == 31 && y*110/65536 == 20 }}
	if mouse.move(31, 20) != nil {
		t.Fatal("Windows virtual desktop coordinates")
	}
}
