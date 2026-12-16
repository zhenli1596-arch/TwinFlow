package monitor

import "testing"

func TestPrimarySize(t *testing.T) {
	screens := []Screen{{Size: Size{5300, 2980}}, {Primary: true, Size: Size{5980, 3360}}}
	if got := PrimarySize(screens).Oriented(1080, 1920); got != (Size{3360, 5980}) || got.Inches10() != 270 {
		t.Fatal("wrong portrait monitor", got)
	}
	screens[1].Size = Size{}
	if PrimarySize(screens).Valid() || PrimarySize(screens[:1]).Valid() {
		t.Fatal("secondary substituted for primary")
	}
}

func TestEDID(t *testing.T) {
	var block [128]byte
	copy(block[:], "\x00\xff\xff\xff\xff\xff\xff\x00")
	block[18], block[21], block[22] = 1, 60, 34
	// Preferred timing reports 598 x 336 mm, more precise than centimetres.
	block[54], block[66], block[67], block[68] = 1, 86, 80, 0x21
	check := func(want Size) {
		t.Helper()
		block[127] = 0
		for _, b := range block[:127] {
			block[127] -= b
		}
		if got := edidSize(block[:]); got != want {
			t.Fatal("size", got, want)
		}
	}
	check(Size{5980, 3360})
	block[54] = 0
	check(Size{6000, 3400})
	block[127]++
	if edidSize(block[:]).Valid() || edidSize(block[:64]).Valid() {
		t.Fatal("bad EDID")
	}
	block[21] = 0
	check(Size{})
}
