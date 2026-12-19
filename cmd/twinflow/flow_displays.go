//go:build flow

package main

import (
	"image"
	"slices"

	"twinhi.d/local/internal/monitor"
)

// Desktops are exchanged only after authentication and feature negotiation.
// Screen 0 is the primary. Normalize the union's top left to (0,0) so all
// pointer packets still fit in two unsigned 16-bit coordinates.
const maxScreens = 32

type screenSet struct{ rects []image.Rectangle }

func (m display) primary() image.Rectangle {
	if m.group != nil {
		return m.group.rects[0]
	}
	return image.Rect(0, 0, m.w, m.h)
}
func (m display) monitors() []image.Rectangle {
	if m.group != nil {
		return m.group.rects
	}
	return []image.Rectangle{m.primary()}
}
func (m display) contains(x, y int) bool {
	if x < 0 || y < 0 || x >= m.w || y >= m.h {
		return false
	}
	if m.group == nil {
		return true
	}
	return indexAt(m.group.rects, image.Pt(x, y)) >= 0
}
func indexAt(rs []image.Rectangle, p image.Point) int {
	for i, r := range rs {
		if p.In(r) {
			return i
		}
	}
	return -1
}
func (m display) native(x, y int) (int, int) {
	origin := m.primary().Min
	return x - origin.X, y - origin.Y
}

func (m display) withScreens(all []monitor.Screen) display {
	m.panel = monitor.PrimarySize(all).Oriented(m.w, m.h)
	if len(all) < 2 {
		return m
	}
	main := m.primary()
	found := false
	rects := []image.Rectangle{main}
	for _, s := range all {
		if s.Primary && s.Bounds == main {
			found = true
		}
		if s.Bounds.Empty() || slices.Contains(rects, s.Bounds) {
			continue
		}
		rects = append(rects, s.Bounds)
	}
	if !found || len(rects) < 2 {
		return m
	}
	bounds := main
	for _, r := range rects {
		bounds = bounds.Union(r)
	}
	for i := range rects {
		rects[i] = rects[i].Sub(bounds.Min)
	}
	m.w, m.h = bounds.Dx(), bounds.Dy()
	m.group = &screenSet{rects}
	return m
}
func (m display) single() display {
	main := m.primary()
	m.w, m.h, m.group = main.Dx(), main.Dy(), nil
	return m
}
func (m display) validGroup() bool {
	if m.group == nil {
		return true
	}
	rs := m.group.rects
	if len(rs) < 2 || len(rs) > maxScreens {
		return false
	}
	var bounds image.Rectangle
	for i, r := range rs {
		if r.Dx() < 2 || r.Dy() < 2 {
			return false
		}
		for _, other := range rs[:i] {
			if r.Overlaps(other) {
				return false
			}
		}
		bounds = bounds.Union(r)
	}
	return bounds == image.Rect(0, 0, m.w, m.h)
}
func (m display) sendScreens(emit func(frame)) {
	if m.group == nil {
		return
	}
	emit(frame{screenCount, byte(len(m.group.rects))})
	for _, r := range m.group.rects {
		var f = frame{screenRect}
		for i, v := range [...]int{r.Min.X, r.Min.Y, r.Max.X, r.Max.Y} {
			le.PutUint16(f[1+i*2:], uint16(v))
		}
		emit(f)
	}
}

type screenDecoder struct {
	count int
	rects []image.Rectangle
}

func (s *screenDecoder) add(p frame) error {
	if p[0] == screenCount {
		if s.count != 0 || p[1] < 2 || p[1] > maxScreens {
			return errDisplay
		}
		s.count = int(p[1])
		return nil
	}
	if len(s.rects) >= s.count {
		return errDisplay
	}
	coord := func(i int) int { return int(le.Uint16(p[i:])) }
	r := image.Rectangle{Min: image.Pt(coord(1), coord(3)), Max: image.Pt(coord(5), coord(7))}
	if r.Dx() < 2 || r.Dy() < 2 {
		return errDisplay
	}
	s.rects = append(s.rects, r)
	return nil
}
func (s *screenDecoder) finish(m *display) error {
	if len(s.rects) != s.count {
		return errDisplay
	}
	if s.count > 0 {
		m.group = &screenSet{s.rects}
		*s = screenDecoder{}
	}
	if !m.validGroup() {
		return errDisplay
	}
	return nil
}
func (a arrangement) grouped() bool { return a.here.group != nil || a.there.group != nil }

// The primary's calibration scales the whole desktop uniformly along
// each axis. Applying independent scales would break OS-aligned edges.
func (m display) scaledExtent(primary extent) extent {
	r := m.primary()
	return extent{max(2, (primary.w*m.w+r.Dx()/2)/r.Dx()), max(2, (primary.h*m.h+r.Dy()/2)/r.Dy())}
}
