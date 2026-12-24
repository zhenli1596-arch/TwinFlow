//go:build flow

package main

import (
	"encoding/json"
	"image"
	"testing"
)

func TestKeepScreenPositions(t *testing.T) {
	for side := leftEdge; side <= bottomEdge; side++ {
		a := arrangement{testGroup(), testGroup(), alignment{side: side, shift: 10}, true}
		var b bond
		b.rememberLayout(a)
		for _, r := range []image.Rectangle{
			image.Rect(0, -100, 100, 0), image.Rect(0, 100, 100, 200),
			image.Rect(-100, 0, 0, 100), image.Rect(100, 0, 200, 100),
		} {
			for _, which := range []int{1, 2, 3} {
				changed := a
				if which&1 != 0 {
					changed.here = testGroup(r)
				}
				if which&2 != 0 {
					changed.there = testGroup(r)
				}
				changed.alignment = changed.restored(b.Layouts)
				if changed.origin() != a.origin() {
					t.Fatal(side, which, r, changed.origin(), a.origin())
				}
				m := changed.desks()
				if m.overlap != (r.Overlaps(a.there.primary().Add(a.origin())) && which&1 != 0 || r.Overlaps(a.here.primary().Sub(a.origin())) && which&2 != 0) {
					t.Fatal("conflict", side, which, r, m)
				}
				if (len(m.seams) == 0) != m.overlap {
					t.Fatal("seams", m)
				}
				if m.shift.Add(changed.reverse().desks().shift) != (image.Point{}) {
					t.Fatal("asymmetric")
				}
			}
		}
	}
}

func TestProfilesAcrossReconnect(t *testing.T) {
	base := arrangement{testGroup(), testGroup(), alignment{side: rightEdge, shift: 10}, true}
	var rec bond
	rec.rememberLayout(base)
	extra := base
	extra.here = testGroup(image.Rect(0, -100, 100, 0))
	extra.alignment = extra.restored(rec.Layouts)
	if extra.shift != 60 {
		t.Fatal(extra.shift)
	}
	extra.shift = 32 // manually adjusted with the extra screen present
	rec.rememberLayout(extra)
	encoded, _ := json.Marshal(rec)
	var loaded bond
	if err := json.Unmarshal(encoded, &loaded); err != nil {
		t.Fatal(err)
	}
	if base.restored(loaded.Layouts) != base.alignment || extra.restored(loaded.Layouts) != extra.alignment {
		t.Fatal("lost layout")
	}
	plus := extra
	plus.here = testGroup(image.Rect(-100, 0, 0, 100), image.Rect(0, -100, 100, 0))
	plus.alignment = plus.restored(loaded.Layouts)
	if plus.origin() != extra.origin() {
		t.Fatal("second extension", plus.origin(), extra.origin())
	}
	again := plus
	again.here = testGroup(image.Rect(0, -100, 100, 0), image.Rect(-100, 0, 0, 100))
	if again.geometry() != plus.geometry() {
		t.Fatal("enumeration order")
	}
}

func TestOverlapBlocksOnlyHandoff(t *testing.T) {
	var b bond
	orig := arrangement{testGroup(), testGroup(), alignment{side: rightEdge}, true}
	b.rememberLayout(orig)
	var nodes [2]duplex
	var q [2][]frame
	for i := range nodes {
		s := &testScreen{monitor: testGroup()}
		if i == 0 {
			s.monitor = testGroup(image.Rect(100, 0, 200, 100))
		}
		nodes[i] = duplex{server: i == 0, waitLayout: i == 1, screens: true, seamless: true, screen: s,
			arrangement: arrangement{alignment: alignment{side: []edgeSide{rightEdge, leftEdge}[i]}, calibratable: true},
			emit:        func(p frame) { q[1-i] = append(q[1-i], p) }, save: func(v alignment) error { return nil }}
		if i == 0 {
			nodes[i].restoreLayout = func(a arrangement) alignment { return a.restored(b.Layouts) }
		}
		if e := nodes[i].refreshDisplay(); e != nil {
			t.Fatal(e)
		}
	}
	flush := func(i int) {
		t.Helper()
		for _, f := range q[i] {
			if err := nodes[i].incomingFrame(f); err != nil {
				t.Fatal(f, err)
			}
		}
		q[i] = nil
	}
	flush(1)
	if !nodes[1].blockedLayout() {
		t.Fatal("client entered before sync")
	}
	flush(0)
	flush(1)
	for i := range nodes {
		d := &nodes[i]
		if !d.blockedLayout() || !d.mapSet.overlap || d.waitLayout || len(d.mapSet.seams) != 0 {
			t.Fatal("overlap", i, d.mapSet)
		}
		if err := d.incomingFrame(frame{enterAt}); err != nil || d.receiving {
			t.Fatal("unexpected entry", i, err)
		}
		if err := d.incomingFrame(frame{ping}); err != nil {
			t.Fatal("connection lost")
		}
		if err := d.incomingFrame(originPacket(image.Pt(100, 0))); err == nil {
			t.Fatal("unexpected anchor allowed")
		}
	}
	if err := nodes[1].change(alignment{side: leftEdge}); err != nil {
		t.Fatal(err)
	}
	flush(0)
	flush(1)
	for i := range nodes {
		d := &nodes[i]
		if d.blockedLayout() || d.mapSet.overlap || d.pin != (image.Point{}) {
			t.Fatal("manual placement", i)
		}
	}
}

func TestMeasuredExtensionPlacement(t *testing.T) {
	a := arrangement{testGroup(), testGroup(), alignment{side: rightEdge, shift: 55, sizes: calibration{136, 238}}, true}
	var saved bond
	saved.rememberLayout(a)
	for _, r := range []image.Rectangle{image.Rect(0, -120, 155, 0), image.Rect(-150, -7, 0, 120)} {
		plan := a
		plan.here = testGroup(r)
		plan.alignment = plan.restored(saved.Layouts)
		if plan.origin() != a.origin() {
			t.Fatal("measured alignment changed", plan.origin(), a.origin())
		}
		m := plan.desks()
		if !m.overlap && len(m.seams) == 0 {
			t.Fatal("lost seam")
		}
		if m.overlap {
			saved.rememberLayout(plan)
			next := plan
			next.pin = image.Point{}
			next.alignment = next.restored(saved.Layouts)
			if !next.desks().overlap || next.origin() != a.origin() {
				t.Fatal("overlap on reconnect")
			}
		}
	}
}
