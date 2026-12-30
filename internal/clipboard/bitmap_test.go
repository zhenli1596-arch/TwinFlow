package clipboard

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestScreenshot(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for i := 0; i < 6; i++ {
		img.SetRGBA(i%3, i/3, color.RGBA{byte(20 * i), byte(i + 3), byte(255 - i), 255})
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		t.Fatal("encode")
	}
	dib := PNGToDIB(buf.Bytes())
	if len(dib) != 64 {
		t.Fatal(len(dib))
	}
	check := func(b []byte) {
		decoded, e := png.Decode(bytes.NewReader(DIBToPNG(b)))
		if e != nil {
			t.Fatal(e)
		}
		for y := 0; y < 2; y++ {
			for x := 0; x < 3; x++ {
				if color.RGBAModel.Convert(decoded.At(x, y)) != img.RGBAAt(x, y) {
					t.Fatal(x, y)
				}
			}
		}
	}
	check(dib)
	top := append([]byte(nil), dib...)
	le.PutUint32(top[8:], 0xfffffffe)
	copy(top[40:], dib[52:])
	copy(top[52:], dib[40:52])
	check(top)
	le.PutUint16(top[14:], 24)
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			off := 40 + y*12
			copy(top[off+3*x:off+3*x+3], top[off+4*x:off+4*x+3])
		}
	}
	check(top)
	if DIBToPNG(dib[:63]) != nil || PNGToDIB([]byte{1, 2}) != nil {
		t.Fatal("truncated screenshot")
	}
	le.PutUint32(dib[4:], 0x7fffffff)
	if DIBToPNG(dib) != nil {
		t.Fatal("huge screenshot")
	}
}

// Check byte-for-byte equivalence with Go's color conversion, including
// sub-pixel transparency, indexed-color screenshots and 16-bit sources.
func TestScreenshotColorModels(t *testing.T) {
	r := image.Rect(0, 0, 37, 13)
	palette := color.Palette{color.Black, color.NRGBA{128, 65, 239, 101}, color.White}
	for _, src := range []interface {
		image.Image
		Set(int, int, color.Color)
	}{
		image.NewRGBA(r), image.NewNRGBA(r), image.NewGray(r), image.NewGray16(r),
		image.NewRGBA64(r), image.NewNRGBA64(r), image.NewPaletted(r, palette),
	} {
		for y := range r.Dy() {
			for x := range r.Dx() {
				a := uint16((y*811 + x*23593) % 65536)
				if x%3 == 0 {
					a = 65535
				}
				src.Set(x, y, color.NRGBA64{uint16(x * 1479), uint16(y * 3113), uint16(65535 - x*y), a})
			}
		}
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, src); err != nil {
			t.Fatal(err)
		}
		decoded, err := png.Decode(bytes.NewReader(encoded.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		dib := PNGToDIB(encoded.Bytes())
		if len(dib) != 40+r.Dx()*r.Dy()*4 {
			t.Fatal("size")
		}
		for y := range r.Dy() {
			for x := range r.Dx() {
				off := 40 + 4*((r.Dy()-1-y)*r.Dx()+x)
				red, g, b, _ := decoded.At(x, y).RGBA()
				if [4]byte(dib[off:]) != [4]byte{byte(b >> 8), byte(g >> 8), byte(red >> 8), 255} {
					t.Fatalf("%T pixel at (%d,%d) changed", src, x, y)
				}
			}
		}
	}
}
