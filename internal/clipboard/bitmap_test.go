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
