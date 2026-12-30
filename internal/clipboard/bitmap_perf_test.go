package clipboard

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

// A deterministic 1080p desktop-like gradient with small areas of detail.
func BenchmarkScreenshot(b *testing.B) {
	const w, h = 1920, 1080
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(x/4), byte(y/6), byte((x^y)/16), 255
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		b.Fatal(err)
	}
	data := out.Bytes()
	dib := PNGToDIB(data)
	if len(dib) != 40+4*w*h {
		b.Fatal("bad fixture")
	}
	b.Run("toDIB", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if len(PNGToDIB(data)) != len(dib) {
				b.Fatal("bad DIB")
			}
		}
	})
	b.Run("toPNG", func(b *testing.B) {
		b.ReportAllocs()
		var n int
		for b.Loop() {
			n = len(DIBToPNG(dib))
			if n == 0 {
				b.Fatal("bad PNG")
			}
		}
		b.ReportMetric(float64(n), "encoded-B/op")
	})
}
