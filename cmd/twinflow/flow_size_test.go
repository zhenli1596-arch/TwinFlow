//go:build flow

package main

import (
	"math"
	"testing"
)

func TestPhysicalLayout(t *testing.T) {
	a := previewArrangement()
	a.shift = 0
	a.there = newDisplay(3840, 2160, 144, 1000, 0)
	a.there.panel = a.here.panel
	for side := leftEdge; side <= bottomEdge; side++ {
		a.side = side
		g := a.diagram(panelDiagram)
		if g.home.w != g.peer.w || g.home.h != g.peer.h {
			t.Fatal("same monitors drawn at different sizes", g)
		}
		n, m := side.span(a.here.w, a.here.h), side.span(a.there.w, a.there.h)
		for _, f := range []float64{0, .25, .9, 1} {
			x, ok := a.project(float64(n-1) * f)
			if !ok || math.Abs(x-f*float64(m-1)) > 1e-6 {
				t.Fatal("wrong crossing", side, x)
			}
		}
		if p, ok := a.land(0, 8, 4); !ok || p.inset != 16 || edgeRow(p.ratio, m) != 8 {
			t.Fatal("diagonal overshoot", p)
		}
		a.there.dpi = 192
		if a.diagram(panelDiagram) != g {
			t.Fatal("scaled layout changed")
		}
		a.there.dpi = 144
	}

	a.side = rightEdge
	a.there.panel = panelSize{Width: 5310, Height: 2990}
	a.shift = 96 // right screen's centre is one inch lower
	if _, ok := a.project(0); ok {
		t.Fatal("crossed above overlap")
	}
	if y, ok := a.project(539.5); !ok || math.Abs((y/2159-.5)*299+25.4) > .3 {
		t.Fatal("wrong physical height", y)
	}
	if x, ok := a.reverse().project(1079.5); !ok || math.Abs((x/1079-.5)*340.8-25.4) > .3 {
		t.Fatal("wrong return height", x)
	}
}

func TestCalibration(t *testing.T) {
	a := previewArrangement()
	a.there.panel = panelSize{}
	if l, r := a.dimensions(); l != a.here.logicalSize() || r != a.there.logicalSize() {
		t.Fatal("mixed units")
	}
	c, ok := parseCalibration("27.0", "27")
	if !ok {
		t.Fatal("manual calibration")
	}
	a.sizes = c
	if l, r := a.dimensions(); l != r || l == a.here.logicalSize() {
		t.Fatal("missing override", l, r)
	}
	for _, s := range []string{"-10", "NaN", "0", "23.45", "201", "1e1", "4.0.0"} {
		if _, ok := parseDiagonal(s); ok {
			t.Fatal("invalid size", s)
		}
	}
	if c, ok := parseCalibration("", "23,8"); !ok || c != (calibration{0, 238}) {
		t.Fatal(c)
	}
	for _, v := range []alignment{{side: rightEdge, shift: -425, sizes: calibration{270, 238}}, {side: bottomEdge, shift: 339, sizes: calibration{0, 2000}}} {
		f := v.reverse().packet(placementCommit)
		if got := readAlignment(f); got != v.reverse() || !got.valid(true) || got.valid(false) {
			t.Fatal("wire", got)
		}
	}
}

func TestSizeUpdates(t *testing.T) {
	plan := previewArrangement()
	a, b := &testScreen{monitor: plan.here}, &testScreen{monitor: plan.there}
	var first, second duplex
	var saved [2]alignment
	receive := func(d *duplex) func(frame) {
		return func(f frame) {
			if err := d.incomingFrame(f); err != nil {
				t.Fatal(err)
			}
		}
	}
	first = duplex{server: true, seamless: true, screen: a, emit: receive(&second), save: func(v alignment) error { saved[0] = v; return nil }}
	second = duplex{seamless: true, screen: b, emit: receive(&first), save: func(v alignment) error { saved[1] = v; return nil }}
	first.calibratable, second.calibratable = true, true
	first.side, second.side = rightEdge, leftEdge
	if first.refreshDisplay() != nil || second.refreshDisplay() != nil || !first.ready() || first.arrangement != second.arrangement.reverse() || first.there.panel != plan.there.panel {
		t.Fatal("panel size exchange")
	}
	for _, c := range []calibration{{238, 270}, {}} {
		v := alignment{side: leftEdge, shift: -96, sizes: c}
		if err := second.change(v); err != nil || first.arrangement != second.arrangement.reverse() || saved[0] != v.reverse() || saved[1] != v {
			t.Fatal("calibration was not synced", err, saved)
		}
	}
	a.monitor.gain = 1500
	if first.refreshDisplay() != nil || second.there != a.monitor {
		t.Fatal("lost physical size during speed update")
	}
	if second.incomingFrame(panelPacket(plan.here.panel)) == nil {
		t.Fatal("duplicate size accepted")
	}
}
