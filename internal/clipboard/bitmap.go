package clipboard

import (
	"bytes"
	"image"
	"image/png"
)

func ValidPNG(b []byte) bool {
	if len(b) == 0 || len(b) > Limit {
		return false
	}
	cfg, e := png.DecodeConfig(bytes.NewReader(b))
	return e == nil && cfg.Width <= 16384 && cfg.Height <= 16384 && cfg.Width*cfg.Height <= 16000000
}

// Windows CF_DIB uses padded BGR rows, usually bottom up.
func DIBToPNG(b []byte) []byte {
	if len(b) < 40 {
		return nil
	}
	header := int(le.Uint32(b))
	w := int(int32(le.Uint32(b[4:])))
	h := int(int32(le.Uint32(b[8:])))
	top := h < 0
	if top {
		h = -h
	}
	bits := le.Uint16(b[14:])
	step := int(bits / 8)
	if header < 40 || header > len(b) || w < 1 || h < 1 || w > 16384 || h > 16384 || w*h > 16000000 || le.Uint16(b[12:]) != 1 || (bits != 24 && bits != 32) || le.Uint32(b[32:]) != 0 {
		return nil
	}
	switch le.Uint32(b[16:]) {
	case 0:
	case 3:
		if header == 40 {
			header += 12
		}
		if header < 52 || len(b) < 52 || le.Uint32(b[40:]) != 0xff0000 || le.Uint32(b[44:]) != 0xff00 || le.Uint32(b[48:]) != 0xff {
			return nil
		}
	default:
		return nil
	}
	stride := (w*step + 3) &^ 3
	if header+stride*h > len(b) {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := h - 1 - y
		if top {
			row = y
		}
		p := b[header+stride*row:]
		d := img.Pix[y*w*4:]
		for x := 0; x < w; x++ {
			d[0], d[1], d[2], d[3] = p[2], p[1], p[0], 255
			p = p[step:]
			d = d[4:]
		}
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return nil
	}
	return out.Bytes()
}
func PNGToDIB(b []byte) []byte {
	if !ValidPNG(b) {
		return nil
	}
	img, e := png.Decode(bytes.NewReader(b))
	if e != nil {
		return nil
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := make([]byte, 40+w*h*4)
	for i, v := range []int{40, w, h, 32<<16 | 1, 0, w * h * 4} {
		le.PutUint32(out[i*4:], uint32(v))
	}
	// Avoid boxing a color.Color for every pixel. Common 8-bit screenshots
	// can go straight from their source rows to the bottom-up BGRX bitmap.
	rgba, _ := img.(*image.RGBA)
	nrgba, _ := img.(*image.NRGBA)
	wide, _ := img.(image.RGBA64Image)
	for y := 0; y < h; y++ {
		start := 40 + (h-1-y)*w*4
		d := out[start : start+w*4]
		if rgba != nil || nrgba != nil {
			var row []byte
			if rgba != nil {
				row = rgba.Pix[y*rgba.Stride:][:len(d)]
			} else {
				row = nrgba.Pix[y*nrgba.Stride:][:len(d)]
			}
			for i := 0; i < len(d); i += 4 {
				if nrgba != nil && row[i+3] != 255 {
					// Retain Go's exact premultiplication and rounding.
					r, g, b, _ := nrgba.NRGBAAt(i/4, y).RGBA()
					d[i], d[i+1], d[i+2], d[i+3] = byte(b>>8), byte(g>>8), byte(r>>8), 255
				} else {
					d[i], d[i+1], d[i+2], d[i+3] = row[i+2], row[i+1], row[i], 255
				}
			}
			continue
		}
		for x := range w {
			if wide != nil {
				c := wide.RGBA64At(x, y)
				d[0], d[1], d[2], d[3] = byte(c.B>>8), byte(c.G>>8), byte(c.R>>8), 255
			} else {
				r, g, b, _ := img.At(x, y).RGBA()
				d[0], d[1], d[2], d[3] = byte(b>>8), byte(g>>8), byte(r>>8), 255
			}
			d = d[4:]
		}
	}
	return out
}
