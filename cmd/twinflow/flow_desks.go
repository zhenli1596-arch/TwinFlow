//go:build flow

package main

import (
	"image"
	"math"
)

// A desk preserves the OS's screen joins, including holes and steps.
// Native coordinates are for input. Layout coordinates are used for both
// the drawing and the exact segments where two machines touch.
type desk struct {
	native []image.Rectangle
	layout []image.Rectangle
}
type seam struct {
	home, peer int
	side       edgeSide
	lo, hi     int // half-open interval along the edge in layout units
}
type deskMap struct {
	home, peer desk
	shift      image.Point
	seams      []seam
	overlap    bool
}

func (d *duplex) rebuildMap() {
	d.mapSet = nil
	if d.ready() && d.grouped() {
		d.mapSet = d.arrangement.desks()
	}
}

func makeDesk(m display, size extent) desk {
	b := desk{native: m.monitors()}
	scale := func(p image.Point) image.Point {
		return image.Pt((p.X*size.w+m.w/2)/m.w, (p.Y*size.h+m.h/2)/m.h)
	}
	for _, r := range b.native {
		b.layout = append(b.layout, image.Rectangle{Min: scale(r.Min), Max: scale(r.Max)})
	}
	return b
}
func (s edgeSide) along(p image.Point) int { return s.span(p.X, p.Y) }
func (s edgeSide) normal(p image.Point) int {
	if s >= topEdge {
		return p.Y
	}
	return p.X
}
func (s edgeSide) axes(normal, along int) image.Point {
	if s >= topEdge {
		return image.Pt(along, normal)
	}
	return image.Pt(normal, along)
}
func (s edgeSide) border(r image.Rectangle) int {
	if s == leftEdge || s == topEdge {
		return s.normal(r.Min)
	}
	return s.normal(r.Max)
}

// Move the peer inward from the chosen direction until the first real
// edges meet. Using only the outer bounding boxes loses recessed edges.
func (a arrangement) desks() *deskMap {
	l, r := a.dimensions()
	m := &deskMap{home: makeDesk(a.here, l), peer: makeDesk(a.there, r)}
	side := a.side
	offset := a.offset()
	dist := 0
	found := false
	for _, p := range m.home.layout {
		for _, q := range m.peer.layout {
			if max(side.along(p.Min), offset+side.along(q.Min)) >= min(side.along(p.Max), offset+side.along(q.Max)) {
				continue
			}
			v := side.border(p) - side.opposite().border(q)
			if !found || ((side == rightEdge || side == bottomEdge) && v > dist) || ((side == leftEdge || side == topEdge) && v < dist) {
				dist = v
			}
			found = true
		}
	}
	if !found {
		dist = side.border(image.Rect(0, 0, l.w, l.h)) - side.opposite().border(image.Rect(0, 0, r.w, r.h))
	}
	m.shift = side.axes(dist, offset)
	if a.pin != (image.Point{}) {
		m.shift = a.pin.Add(m.home.layout[0].Min).Sub(m.peer.layout[0].Min)
	}
	for j, q := range m.peer.layout {
		q = q.Add(m.shift)
		m.peer.layout[j] = q
		for i, p := range m.home.layout {
			if p.Overlaps(q) {
				m.overlap = true
			}
			if p.Empty() || q.Empty() {
				continue
			}
			for s := leftEdge; s <= bottomEdge; s++ {
				if s.border(p) != s.opposite().border(q) {
					continue
				}
				lo, hi := max(s.along(p.Min), s.along(q.Min)), min(s.along(p.Max), s.along(q.Max))
				if lo < hi {
					m.seams = append(m.seams, seam{i, j, s, lo, hi})
				}
			}
		}
	}
	if m.overlap {
		m.seams = nil
	}
	return m
}
func (d *duplex) blockedLayout() bool {
	return d.waitLayout || (d.mapSet != nil && len(d.mapSet.seams) == 0)
}
func atPixel(x, y int) landing { return landing{absolute: &vector{float64(x), float64(y)}} }

func (c seam) reverse() seam { return seam{c.peer, c.home, c.side.opposite(), c.lo, c.hi} }
func (c seam) land(src, dst desk, along, over, tail float64) (landing, bool) {
	s := c.side
	from, to := src.native[c.home], dst.native[c.peer]
	a, b := src.layout[c.home], dst.layout[c.peer]
	// Project the centre of the pixel. Use half-open intervals to give
	// each row to exactly one monitor at a three-screen junction.
	scale := float64(s.along(a.Size())) / float64(s.along(from.Size()))
	row := float64(s.along(a.Min)) + (along-float64(s.along(from.Min))+.5)*scale
	if row < float64(c.lo) || row >= float64(c.hi) {
		return landing{}, false
	}
	ratio := float64(s.along(to.Size())) / float64(s.along(b.Size()))
	pos := int(math.Floor((row - float64(s.along(b.Min)) + tail*scale) * ratio))
	depth := over * float64(s.normal(a.Size())*s.normal(to.Size())) / float64(s.normal(from.Size())*s.normal(b.Size()))
	x, y := s.opposite().point(pos, int(math.Round(depth)), to.Dx(), to.Dy())
	return atPixel(to.Min.X+x, to.Min.Y+y), true
}

func pointIn(p vector, r image.Rectangle) vector {
	return vector{max(float64(r.Min.X), min(p.x, float64(r.Max.X-1))), max(float64(r.Min.Y), min(p.y, float64(r.Max.Y-1)))}
}
func components(s edgeSide, r image.Rectangle, p, move vector) (float64, float64, float64, float64) {
	d, along, out, step := s.components(display{w: r.Dx(), h: r.Dy()}, vector{p.x - float64(r.Min.X), p.y - float64(r.Min.Y)}, move)
	return d, along + float64(s.along(r.Min)), out, step
}
func (m *deskMap) cross(t *traversal, x, y, dx, dy int) bool {
	pt := image.Pt(x, y).Add(m.home.native[0].Min)
	move := vector{float64(dx), float64(dy)}
	p := vector{float64(pt.X), float64(pt.Y)}
	idx := indexAt(m.home.native, pt)
	// Quartz may report an unclamped position before hitting the outer edge.
	// Only clamp it back to the known screen, never across a gap.
	prev, known := t.previous, t.known
	if idx < 0 && known {
		idx = indexAt(m.home.native, image.Pt(prev.pixels()))
		if idx >= 0 {
			p = pointIn(p, m.home.native[idx])
		}
	}
	t.previous, t.known = p, idx >= 0
	if idx < 0 {
		return false
	}
	r := m.home.native[idx]
	for _, c := range m.seams {
		if c.home != idx {
			continue
		}
		d, along, out, step := components(c.side, r, p, move)
		if d != 0 || out <= 0 {
			continue
		}
		last, start, _, _ := components(c.side, r, prev, move)
		over, tail := 0., 0.
		if known && image.Pt(prev.pixels()).In(r) && last >= 0 && last < out {
			over = out - last
			tail = (along - start) * over / out
			if math.Abs(tail) > math.Abs(step)*4 {
				tail = 0
			}
		}
		l, ok := c.land(m.home, m.peer, along-tail, over, tail)
		if !ok && last == 0 && tail != 0 {
			l, ok = c.land(m.home, m.peer, along, 0, 0)
		}
		if ok {
			t.entry = l
			t.entrySide = c.side
			return true
		}
	}
	return false
}

// Walk the remote path in screen order. A move can traverse an internal
// join, slide past a gap or return home without a network round trip.
func (m *deskMap) advance(t *traversal, dx, dy, gain int, buttons byte) (landing, bool) {
	move := vector{float64(dx*gain) / 1000, float64(dy*gain) / 1000}
	idx := indexAt(m.peer.native, image.Pt(t.at.pixels()))
	for n := 0; idx >= 0 && n < len(m.peer.native)+3; n++ {
		r := m.peer.native[idx]
		end := vector{t.at.x + move.x, t.at.y + move.y}
		// Keep exact edge hits and subpixel transitions on the seam path.
		// A segment ending inside the same rectangle cannot cross a seam.
		if end.x > float64(r.Min.X) && end.x < float64(r.Max.X-1) &&
			end.y > float64(r.Min.Y) && end.y < float64(r.Max.Y-1) {
			t.at = end
			break
		}
		var side edgeSide
		fraction := 1.
		for s := leftEdge; s <= bottomEdge; s++ {
			d, _, out, _ := components(s, r, t.at, move)
			if out > 0 && d <= out && d/out <= fraction {
				fraction, side = max(0., d/out), s
			}
		}
		if side == 0 {
			t.at = end
			break
		}
		contact := pointIn(vector{t.at.x + move.x*fraction, t.at.y + move.y*fraction}, r)
		_, along, out, step := components(side, r, contact, move)
		remain := 1 - fraction
		t.at = contact
		if t.buttons == 0 && buttons == 0 {
			for _, c := range m.seams {
				if c.peer != idx || c.side.opposite() != side {
					continue
				}
				if l, ok := c.reverse().land(m.peer, m.home, along, out*remain, step*remain); ok {
					return l, true
				}
				if fraction == 0 && step != 0 {
					if l, ok := c.reverse().land(m.peer, m.home, along+step, 0, 0); ok {
						t.at = pointIn(end, r)
						return l, true
					}
				}
			}
		}
		// In desktop coordinates the neighbouring pixel is one unit away.
		sign := 1
		if side == leftEdge || side == topEdge {
			sign = -1
		}
		next := image.Pt(contact.pixels()).Add(side.axes(sign, 0))
		j := indexAt(m.peer.native, next)
		if j >= 0 {
			// Retain fractional motion on both sides of the join. A
			// low-gain mouse may take several reports to cross one pixel.
			dest := image.Pt(end.pixels())
			if dest.In(r) || dest.In(m.peer.native[j]) {
				t.at = end
				break
			}
			idx = j
			t.at = pointIn(contact, m.peer.native[idx])
			move = vector{end.x - t.at.x, end.y - t.at.y}
			continue
		}
		move = vector{end.x - contact.x, end.y - contact.y}
		if side >= topEdge {
			move.y = 0
		} else {
			move.x = 0
		}
		if move == (vector{}) {
			break
		}
	}
	return landing{}, false
}
