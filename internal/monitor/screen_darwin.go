package monitor

/*
#cgo LDFLAGS: -framework CoreGraphics
#include <CoreGraphics/CoreGraphics.h>
*/
import "C"
import (
	"image"
	"math"
)

// Active returns the active desktops in the current login session.
func Active() []Screen {
	var n C.uint32_t
	if C.CGGetActiveDisplayList(0, nil, &n) != 0 || n == 0 {
		return nil
	}
	ids := make([]C.CGDirectDisplayID, n)
	if C.CGGetActiveDisplayList(n, &ids[0], &n) != 0 || int(n) > len(ids) {
		return nil
	}
	main := C.CGMainDisplayID()
	screens := make([]Screen, 0, n)
	for _, id := range ids[:n] {
		mm := C.CGDisplayScreenSize(id)
		rect := C.CGDisplayBounds(id)
		bounds := rect.size
		width, height := float64(mm.width), float64(mm.height)
		w, h := int(bounds.width), int(bounds.height)
		var size Size
		// Core Graphics substitutes an estimate based on desktop bounds
		// and 72 dpi when the monitor supplies no physical dimensions.
		if math.Abs(width-float64(w)*25.4/72) > 1 || math.Abs(height-float64(h)*25.4/72) > 1 {
			size = Size{int(math.Round(width * 10)), int(math.Round(height * 10))}.Oriented(w, h)
		}
		x, y := int(rect.origin.x), int(rect.origin.y)
		screens = append(screens, Screen{Primary: id == main, Size: size, Bounds: image.Rect(x, y, x+w, y+h)})
	}
	return screens
}
