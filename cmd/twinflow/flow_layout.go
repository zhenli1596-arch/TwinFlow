//go:build flow

package main

import (
	"errors"
	"image"
	"math"
	"slices"
	"time"
)

var errDisplay = errors.New("显示器排列已更改，正在重连")

// Native coordinates are Quartz points or Windows pixels. DPI is only
// needed for the logical fallback and compatibility with 0.8 peers.
type display struct {
	w, h, dpi int
	gain      int  // thousandths, incoming pointer only
	gestures  byte // buttons whose drags are gestures rather than motion
	panel     panelSize
	group     *screenSet
}

func newDisplay(w, h, dpi, gain int, gestures byte) display {
	return display{w: w, h: h, dpi: dpi, gain: gain, gestures: gestures}
}

func (m display) valid() bool {
	return m.w >= 2 && m.h >= 2 && m.w <= 65535 && m.h <= 65535 &&
		m.dpi >= 96 && m.dpi <= 960 && m.gain >= 100 && m.gain <= 3000
}

func (m display) logical(n int) int { return max(2, (n*96+m.dpi/2)/m.dpi) }

func (m display) packet() frame {
	f := frame{displayInfo}
	le.PutUint16(f[1:], uint16(m.w))
	le.PutUint16(f[3:], uint16(m.h))
	le.PutUint16(f[5:], uint16(m.dpi))
	le.PutUint16(f[7:], uint16(m.gain)|uint16(m.gestures&28)<<11)
	return f
}

func readDisplay(f frame) display {
	options := le.Uint16(f[7:])
	return newDisplay(int(le.Uint16(f[1:])), int(le.Uint16(f[3:])), int(le.Uint16(f[5:])), int(options&4095), byte(options>>11)&28)
}

// Shift is the distance between the two centres along the common edge,
// positive down or right. Swapping computers just negates this value.
type alignment struct {
	side  edgeSide
	shift int
	sizes calibration
	pin   image.Point
}

func (v alignment) reverse() alignment {
	return alignment{side: v.side.opposite(), shift: -v.shift, sizes: calibration{v.sizes.Peer, v.sizes.Local}, pin: image.Point{}.Sub(v.pin)}
}

type arrangement struct {
	here, there display
	alignment
	calibratable bool
}

func (a arrangement) reverse() arrangement {
	return arrangement{a.there, a.here, a.alignment.reverse(), a.calibratable}
}
func (a arrangement) ready() bool { return a.here.valid() && a.there.valid() && a.side.valid() }

func (a arrangement) spans() (int, int) {
	l, r := a.dimensions()
	return a.side.span(l.w, l.h), a.side.span(r.w, r.h)
}

// Keep at least a small piece of seam, even after a resolution change.
func (a arrangement) offset() int {
	n, m := a.spans()
	minimum := min(16, n, m)
	return min(n-minimum, max(minimum-m, (n-m)/2+a.shift))
}

// Map the intersection, not the endpoint of a diagonal move. In particular,
// never clamp a crossing on an unshared portion to the nearest shared corner.
func (a arrangement) project(along float64) (float64, bool) {
	n, m := a.spans()
	row := along*float64(n-1)/float64(a.side.span(a.here.w, a.here.h)-1) - float64(a.offset())
	if row < 0 || row > float64(m-1) {
		return 0, false
	}
	return row * float64(a.side.span(a.there.w, a.there.h)-1) / float64(m-1), true
}

type vector struct{ x, y float64 }

func (v vector) clamp(m display) vector {
	return vector{max(0, min(float64(m.w-1), v.x)), max(0, min(float64(m.h-1), v.y))}
}
func (v vector) pixels() (int, int) { return int(math.Round(v.x)), int(math.Round(v.y)) }

// Convert native coordinates to distance inside, parallel position, outward
// movement and parallel movement. The two systems share the same axis signs.
func (s edgeSide) components(m display, p, move vector) (float64, float64, float64, float64) {
	switch s {
	case rightEdge:
		return float64(m.w-1) - p.x, p.y, move.x, move.y
	case topEdge:
		return p.y, p.x, -move.y, move.x
	case bottomEdge:
		return float64(m.h-1) - p.y, p.x, move.y, move.x
	default:
		return p.x, p.y, -move.x, move.y
	}
}

type landing struct {
	ratio, inset int
	absolute     *vector
}

func (a arrangement) land(along, normal, tangent float64) (landing, bool) {
	target, ok := a.project(along)
	if !ok {
		return landing{}, false
	}
	normalScale := float64(a.there.dpi) / float64(a.here.dpi)
	tangentScale := normalScale
	if l, r, ok := a.physicalSizes(); ok {
		// Convert only the remainder of the edge-crossing report. Subsequent
		// movement is still controlled by the destination's pointer gain.
		sx := float64(a.there.w-1) * float64(l.Width) / (float64(a.here.w-1) * float64(r.Width))
		sy := float64(a.there.h-1) * float64(l.Height) / (float64(a.here.h-1) * float64(r.Height))
		normalScale, tangentScale = sx, sy
		if a.side >= topEdge {
			normalScale, tangentScale = sy, sx
		}
	}
	span := a.side.span(a.there.w, a.there.h)
	depth := a.there.w
	if a.side >= topEdge {
		depth = a.there.h
	}
	return landing{ratio: edgeRatio(int(math.Round(target+tangent*tangentScale)), span),
		inset: min(depth-1, max(0, int(math.Round(normal*normalScale))))}, true
}
func (l landing) point(m display, side edgeSide) vector {
	if l.absolute != nil {
		return *l.absolute
	}
	x, y := side.point(edgeRow(l.ratio, side.span(m.w, m.h)), l.inset, m.w, m.h)
	return vector{float64(x), float64(y)}
}

// The OS normally reports a point already clamped to the home screen.
// Remember only its previous position so the remainder of a fast report
// continues on the neighbour. A discontinuity (e.g. a warp) starts fresh.
type borderMotion struct {
	previous vector
	known    bool
}

func (b *borderMotion) cross(a arrangement, p, move vector) (landing, bool) {
	d, along, out, step := a.side.components(a.here, p, move)
	last, prev, _, _ := a.side.components(a.here, b.previous, move)
	known := b.known
	b.previous, b.known = p, true
	if d != 0 || out <= 0 {
		return landing{}, false
	}
	over, tail := 0., 0.
	if known && last >= 0 && last < out {
		over = out - last
		tail = (along - prev) * over / out
		if math.Abs(tail) > math.Abs(step)*4 {
			tail = 0
		}
	}
	landing, ok := a.land(along-tail, over, tail)
	if !ok && known && last == 0 && tail != 0 {
		// When sliding along an outside edge, allow passage as soon as
		// the cursor reaches the shared part of the seam.
		return a.land(along, 0, 0)
	}
	return landing, ok
}

// The physical mouse's computer owns the pointer calculation on both
// desktops. Returning is local, even if TLS is still delivering earlier moves.
type traversal struct {
	borderMotion
	at        vector
	entry     landing
	entrySide edgeSide
	buttons   byte
	gesture   byte
}

func (t *traversal) advance(a *arrangement, dx, dy int, buttons byte) (landing, bool) {
	m := a.there
	scale := float64(m.gain) / 1000
	move := vector{float64(dx) * scale, float64(dy) * scale}
	d, along, out, step := a.side.opposite().components(m, t.at, move)
	if t.buttons == 0 && buttons == 0 && out > 0 && out >= d {
		back := a.reverse()
		part := d / out
		if end, ok := back.land(along+part*step, out-d, step*(1-part)); ok {
			t.at = vector{t.at.x + part*move.x, t.at.y + part*move.y}.clamp(m)
			return end, true
		}
		if d == 0 && step != 0 {
			if end, ok := back.land(along+step, 0, 0); ok {
				t.at = vector{t.at.x + move.x, t.at.y + move.y}.clamp(m)
				return end, true
			}
		}
	}
	t.at = vector{t.at.x + move.x, t.at.y + move.y}.clamp(m)
	return landing{}, false
}

func (d *duplex) refreshDisplay() error {
	if !d.seamless {
		return nil
	}
	m := d.screen.display()
	if !d.screens {
		m = m.single()
	}
	if !m.validGroup() {
		return errDisplay
	}
	if d.here.group != nil && m.group != nil && slices.Equal(d.here.group.rects, m.group.rects) {
		m.group = d.here.group
	}
	if !d.calibratable {
		m.panel = panelSize{}
	}
	if !m.valid() {
		return errDisplay
	}
	if d.here != m {
		if d.here.valid() && (d.here.w != m.w || d.here.h != m.h || d.here.dpi != m.dpi || d.here.panel != m.panel || d.here.group != m.group) {
			return errDisplay // begin a fresh session after a monitor change
		}
		if d.calibratable && !d.here.valid() {
			m.sendScreens(d.emit)
			d.emit(panelPacket(m.panel))
		}
		d.here = m
		d.rebuildMap()
		d.emit(m.packet())
	}
	return nil
}

func (d *duplex) crossing(armed *bool, x, y, dx, dy, w, h int) (int, bool) {
	pos, hit := d.crossBoundary(armed, x, y, dx, dy, w, h)
	if hit && d.watch.probe != nil {
		if d.checkGame(false) != nil || d.control.paused() {
			return 0, false
		}
	}
	if d.wake.peerLocked {
		d.tryWake(hit, x, y, dx, dy, time.Now())
		return 0, false
	}
	return pos, hit
}

func (d *duplex) crossBoundary(armed *bool, x, y, dx, dy, w, h int) (int, bool) {
	if d.sending || d.receiving || d.control.paused() || d.blockedLayout() {
		return 0, false
	}
	if g := &d.control.guard; !g.until.IsZero() && g.blocked(time.Now(), d.here, x, y) {
		*armed = false
		return 0, false
	}
	if !d.seamless {
		return d.side.crossing(armed, x, y, dx, dy, w, h)
	}
	if d.mapSet != nil {
		if w != d.here.primary().Dx() || h != d.here.primary().Dy() {
			return 0, false
		}
		return 0, d.mapSet.cross(&d.path, x, y, dx, dy)
	}
	if !d.arrangement.ready() || w != d.here.w || h != d.here.h || x < 0 || y < 0 || x >= w || y >= h {
		return 0, false
	}
	entry, ok := d.path.cross(d.arrangement, vector{float64(x), float64(y)}, vector{float64(dx), float64(dy)})
	if !ok {
		return 0, false
	}
	d.path.entry = entry
	d.path.entrySide = d.side
	if d.side >= topEdge {
		return x, true
	}
	return y, true
}

func (d *duplex) home(l landing) {
	d.sending = false
	d.path = traversal{}
	if d.seamless && d.here.valid() {
		d.path.previous = l.point(d.here, d.side)
		d.path.known = true
	}
	d.screen.home(l)
}

func (d *duplex) sendPoint() {
	x, y := d.path.at.pixels()
	p := position(pointerAt, x)
	le.PutUint16(p[3:], uint16(y))
	d.emit(p)
}

// Pointer movements are absolute in the new mode. Keep button changes,
// wheel ticks and mapped drag gestures in the original relative format.
func (d *duplex) routeMouse(p frame) {
	t := &d.path
	dx, dy := int(int16(le.Uint16(p[2:]))), int(int16(le.Uint16(p[4:])))
	if (dx != 0 || dy != 0) && t.gesture == 0 {
		x, y := t.at.pixels()
		var end landing
		var back bool
		if d.mapSet != nil {
			end, back = d.mapSet.advance(t, dx, dy, d.there.gain, p[1])
		} else {
			end, back = t.advance(&d.arrangement, dx, dy, p[1])
		}
		if nx, ny := t.at.pixels(); nx != x || ny != y {
			d.sendPoint()
		}
		if back {
			d.emit(frame{leave})
			d.home(end)
			return
		}
		clear(p[2:6])
		if p[1] == t.buttons && p[6] == 0 && p[7] == 0 {
			return
		}
	}
	t.gesture = (t.gesture & p[1]) | ((p[1] &^ t.buttons) & d.there.gestures)
	t.buttons = p[1]
	d.emit(p)
}
