//go:build flow

package main

import (
	"image"
	"math"
)

func previewArrangement() arrangement {
	l, r := newDisplay(1920, 1080, 96, 1000, 0), newDisplay(2560, 1440, 144, 1000, 0)
	l.panel, r.panel = panelSize{Width: 5984, Height: 3408}, panelSize{Width: 5310, Height: 2990}
	return arrangement{l, r, alignment{side: rightEdge, shift: 260}, true}
}

func previewGroups() arrangement {
	a := previewArrangement()
	a.here.group = &screenSet{rects: []image.Rectangle{image.Rect(0, 0, 1920, 1080), image.Rect(0, 1080, 1920, 2160)}}
	a.here.h = 2160
	a.there.group = &screenSet{rects: []image.Rectangle{image.Rect(0, 1440, 2560, 2880), image.Rect(0, 0, 2560, 1440)}}
	a.there.h = 2880
	return a
}

// One preview and one drag calculation for AppKit and the Windows panel.
// Coordinates in the diagram, like desktop coordinates, start at top left.
type tile struct{ x, y, w, h float64 }

func (r tile) contains(x, y float64) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

type diagram struct {
	home, peer tile
	from, to   vector
	scale      float64
}

func (a arrangement) diagram(box tile) diagram {
	l, r := a.dimensions()
	w, h := float64(l.w), float64(l.h)
	u, v := float64(r.w), float64(r.h)
	dx, dy := 0., 0.
	switch a.side {
	case leftEdge:
		dx, dy = -u, float64(a.offset())
	case rightEdge:
		dx, dy = w, float64(a.offset())
	case topEdge:
		dx, dy = float64(a.offset()), -v
	case bottomEdge:
		dx, dy = float64(a.offset()), h
	}
	if a.grouped() {
		delta := a.desks().shift
		dx, dy = float64(delta.X), float64(delta.Y)
	}
	// Keep the scale constant as the pair rotates. Centre the two display
	// centres where possible, then fit them both into the available space.
	k := min(box.w/(w+u), box.h/(h+v))
	x := box.x + min(box.w-max(w, u+dx)*k, max(-min(0., dx)*k, box.w/2-(w/2+dx+u/2)*k/2))
	y := box.y + min(box.h-max(h, v+dy)*k, max(-min(0., dy)*k, box.h/2-(h/2+dy+v/2)*k/2))
	b, c := tile{x, y, w * k, h * k}, tile{x + dx*k, y + dy*k, u * k, v * k}
	f := vector{max(b.x, c.x), max(b.y, c.y)}
	t := vector{min(b.x+b.w, c.x+c.w), min(b.y+b.h, c.y+c.h)}
	return diagram{b, c, f, t, k}
}

type layoutDrag struct {
	start     arrangement
	at, delta vector
	factor    float64
}

func beginDrag(a arrangement, box tile, x, y float64) *layoutDrag {
	if !a.ready() {
		return nil
	}
	g := a.diagram(box)
	sign := 0.
	parts, _ := g.parts(a)
	for _, r := range parts {
		if r.contains(x, y) {
			sign = -1
			if r.peer {
				sign = 1
			}
			break
		}
	}
	if sign == 0 {
		return nil
	}
	delta := vector{g.peer.x + g.peer.w/2 - g.home.x - g.home.w/2, g.peer.y + g.peer.h/2 - g.home.y - g.home.h/2}
	return &layoutDrag{a, vector{x, y}, delta, sign}
}

func (d *layoutDrag) moved(box tile, x, y float64) arrangement {
	a := d.start
	dx, dy := x-d.at.x, y-d.at.y
	if math.Abs(dx)+math.Abs(dy) < 2 {
		return a
	}
	g := a.diagram(box)
	a.pin = image.Point{}
	// The other tile moves by the same distance in the other direction as
	// the pair re-centres. Base every drag sample on the original layout.
	rx, ry := d.delta.x+2*dx*d.factor, d.delta.y+2*dy*d.factor
	normalX, normalY := (g.home.w+g.peer.w)/2, (g.home.h+g.peer.h)/2
	if math.Abs(rx)/normalX >= math.Abs(ry)/normalY {
		a.side = rightEdge
		if rx < 0 {
			a.side = leftEdge
		}
	} else {
		a.side = bottomEdge
		if ry < 0 {
			a.side = topEdge
		}
	}
	n, m := a.spans()
	parallel := ry
	if a.side >= topEdge {
		parallel = rx
	}
	// Snap to centre or to matching leading/trailing corners.
	distance := parallel / g.scale
	near := 4 / g.scale
	snap := func(candidate float64) {
		if gap := math.Abs(parallel/g.scale - candidate); gap < near {
			near, distance = gap, candidate
		}
	}
	snap(0)
	snap(float64(m-n) / 2)
	snap(float64(n-m) / 2)
	// Snap recessed corners, too. The drawing may be hundreds of
	// times smaller than the desktops, making exact alignment difficult.
	if a.grouped() {
		l, r := a.dimensions()
		home, peer := makeDesk(a.here, l), makeDesk(a.there, r)
		for _, p := range home.layout {
			for _, q := range peer.layout {
				for _, u := range []image.Point{p.Min, p.Max} {
					for _, v := range []image.Point{q.Min, q.Max} {
						snap(float64(a.side.along(u) - a.side.along(v) - (n-m)/2))
					}
				}
			}
		}
	}
	a.shift = int(math.Round(distance))
	a.shift = max(-65535, min(65535, a.offset()-(n-m)/2))
	return a
}

type diagramTile struct {
	tile
	peer   bool
	number int
}
type diagramLine struct{ from, to vector }

func (g diagram) parts(a arrangement) ([]diagramTile, []diagramLine) {
	if !a.grouped() {
		return []diagramTile{{g.home, false, 1}, {g.peer, true, 1}}, []diagramLine{{g.from, g.to}}
	}
	m := a.desks()
	toView := func(p image.Point) vector {
		return vector{g.home.x + float64(p.X)*g.scale, g.home.y + float64(p.Y)*g.scale}
	}
	var screens []diagramTile
	var lines []diagramLine
	for side, b := range []desk{m.home, m.peer} {
		for i, r := range b.layout {
			p, q := toView(r.Min), toView(r.Max)
			screens = append(screens, diagramTile{tile{p.x, p.y, q.x - p.x, q.y - p.y}, side == 1, i + 1})
		}
	}
	for _, c := range m.seams {
		s := c.side
		edge := s.border(m.home.layout[c.home])
		lines = append(lines, diagramLine{toView(s.axes(edge, c.lo)), toView(s.axes(edge, c.hi))})
	}
	return screens, lines
}
