//go:build flow

package main

import (
	"fmt"
	"image"
	"slices"
	"strings"
)

// Only the paired listener chooses the starting layout. No display IDs,
// serial numbers or additional hardware identifiers are needed.
type layoutProfile struct {
	Geometry string
	Side     edgeSide
	Shift    int
	Origin   image.Point // peer primary top left relative to the local primary
	Pinned   bool
}

func (a arrangement) geometry() string {
	var id strings.Builder
	for _, m := range []display{a.here, a.there} {
		rs := slices.Clone(m.monitors())
		// Primary always comes first. Enumeration order of the others varies.
		slices.SortFunc(rs[1:], func(p, q image.Rectangle) int {
			if p.Min.X != q.Min.X {
				return p.Min.X - q.Min.X
			}
			return p.Min.Y - q.Min.Y
		})
		fmt.Fprintf(&id, "%d:%v;", m.dpi, rs)
	}
	return id.String()
}

func (a arrangement) origin() image.Point {
	m := a.desks()
	return m.peer.layout[0].Min.Sub(m.home.layout[0].Min)
}

func (a arrangement) profile() layoutProfile {
	return layoutProfile{a.geometry(), a.side, a.shift, a.origin(), a.pin != (image.Point{})}
}

func (b *bond) rememberLayout(a arrangement) {
	p := a.profile()
	entries := []layoutProfile{p}
	for _, v := range b.Layouts {
		if v.Geometry != p.Geometry {
			entries = append(entries, v)
			if len(entries) == 16 {
				break
			}
		}
	}
	b.Layouts = entries
}

func (a arrangement) restored(profiles []layoutProfile) alignment {
	if len(profiles) == 0 {
		return a.alignment
	}
	key := a.geometry()
	p := profiles[0]
	for _, v := range profiles {
		if v.Geometry == key {
			p = v
			break
		}
	}
	if !p.Side.valid() || p.Shift < -65535 || p.Shift > 65535 || !validOrigin(p.Origin) {
		return a.alignment
	}
	a.side = p.Side
	a.shift = p.Shift
	if p.Geometry != key {
		// The union's top left can move when a screen is added above or
		// left. Compensate for both primary offsets and the new spans.
		l, r := a.dimensions()
		h := makeDesk(a.here, l).layout[0].Min
		t := makeDesk(a.there, r).layout[0].Min
		n, m := a.spans()
		a.shift = max(-65535, min(65535, a.side.along(p.Origin.Add(h).Sub(t))-(n-m)/2))
	}
	if a.grouped() && (p.Geometry != key || p.Pinned) {
		// In particular, don't silently push one computer out of the way
		// when a newly attached monitor would cover an existing screen.
		diff := a.origin().Sub(p.Origin)
		if diff.X < -1 || diff.X > 1 || diff.Y < -1 || diff.Y > 1 {
			a.pin = p.Origin
		}
	}
	return a.alignment
}

// The optional origin precedes the first placement commit on a newly
// negotiated session. Manual drag or centring resumes edge snapping.
func validOrigin(p image.Point) bool {
	const limit = 1 << 29
	return p != (image.Point{}) && p.X >= -limit && p.X <= limit && p.Y >= -limit && p.Y <= limit
}
func originPacket(p image.Point) frame {
	f := frame{placementOrigin}
	le.PutUint32(f[1:], uint32(p.X))
	le.PutUint32(f[5:], uint32(p.Y))
	return f
}
func readOrigin(f frame) image.Point {
	return image.Pt(int(int32(le.Uint32(f[1:]))), int(int32(le.Uint32(f[5:]))))
}
