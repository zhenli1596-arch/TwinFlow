package main

// edgeSide always describes the neighbour from THIS machine's perspective.
// Along an edge, ratios run top to bottom or left to right on both machines.
type edgeSide byte

const (
	leftEdge edgeSide = iota + 1
	rightEdge
	topEdge
	bottomEdge
)

func (s edgeSide) valid() bool { return s >= leftEdge && s <= bottomEdge }
func (s edgeSide) opposite() edgeSide {
	if !s.valid() {
		return 0
	}
	return ((s - 1) ^ 1) + 1
}
func (s edgeSide) label() string {
	if !s.valid() {
		return "左"
	}
	return [...]string{"", "左", "右", "上", "下"}[s]
}
func (s edgeSide) span(w, h int) int {
	if s == topEdge || s == bottomEdge {
		return w
	}
	return h
}
func (s edgeSide) point(along, inset, w, h int) (x, y int) {
	switch s {
	case rightEdge:
		x, y = w-1-inset, along
	case topEdge:
		x, y = along, inset
	case bottomEdge:
		x, y = along, h-1-inset
	default:
		x, y = inset, along
	}
	return min(w-1, max(0, x)), min(h-1, max(0, y))
}

// Require travel away from the edge after returning. A warp or an injected
// pointer report must not immediately hand control back to the sender.
func (s edgeSide) crossing(armed *bool, x, y, dx, dy, w, h int) (int, bool) {
	if !s.valid() || x < 0 || x >= w || y < 0 || y >= h {
		return 0, false
	}
	distance, delta, along := x, dx, y
	switch s {
	case rightEdge:
		distance, delta = w-1-x, -dx
	case topEdge:
		distance, delta, along = y, dy, x
	case bottomEdge:
		distance, delta, along = h-1-y, -dy, x
	}
	if distance > 8 {
		*armed = true
	}
	if !*armed || distance != 0 || delta >= 0 {
		return 0, false
	}
	*armed = false
	return along, true
}

// Use the actual intersection, not the endpoint of a diagonal report.
func (s edgeSide) intersection(x, y, dx, dy, w, h int) int {
	distance, delta, along, step := x, -dx, y, dy
	switch s {
	case rightEdge:
		distance, delta = w-1-x, dx
	case topEdge:
		distance, delta, along, step = y, -dy, x, dx
	case bottomEdge:
		distance, delta, along, step = h-1-y, dy, x, dx
	}
	if !s.valid() || distance < 0 || delta <= distance {
		return -1
	}
	last := max(1, s.span(w, h)-1)
	n := min(delta*last, max(0, along*delta+distance*step))
	return (n*65535 + last*delta/2) / (last * delta)
}
