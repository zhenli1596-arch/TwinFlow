// Package monitor reads physical dimensions without exposing monitor identities.
package monitor

import (
	"image"
	"math"
)

// Size is measured in tenths of a millimetre. Zero means unavailable.
type Size struct{ Width, Height int }

func (p Size) Valid() bool {
	short, long := min(p.Width, p.Height), max(p.Width, p.Height)
	return short >= 200 && long <= 60000 && long <= short*6
}

func (p Size) Oriented(w, h int) Size {
	if !p.Valid() {
		return Size{}
	}
	if (w < h) != (p.Width < p.Height) {
		return Size{p.Height, p.Width}
	}
	return p
}

func (p Size) Inches10() int {
	return int(math.Round(math.Hypot(float64(p.Width), float64(p.Height)) / 25.4))
}

type Screen struct {
	Bounds  image.Rectangle // native desktop coordinates, including negative origins
	Primary bool
	Size    Size
}

// Screen order differs across platforms. Never substitute an external
// display's dimensions for an unknown primary display.
func PrimarySize(screens []Screen) Size {
	for _, s := range screens {
		if s.Primary {
			return s.Size
		}
	}
	return Size{}
}
