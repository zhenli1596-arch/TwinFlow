package monitor

// Only the EDID 1.x base block is needed. Prefer millimetres from a detailed
// timing descriptor to the rounded centimetres in the basic parameters.
// A zero axis in the latter can encode an aspect ratio, not a length.
func edidSize(b []byte) Size {
	if len(b) < 128 || string(b[:8]) != "\x00\xff\xff\xff\xff\xff\xff\x00" || b[18] != 1 {
		return Size{}
	}
	var checksum byte
	for _, v := range b[:128] {
		checksum += v
	}
	if checksum != 0 {
		return Size{}
	}
	for i := 54; i < 126; i += 18 {
		d := b[i : i+18]
		if d[0] == 0 && d[1] == 0 {
			continue
		}
		p := Size{(int(d[12]) | int(d[14]>>4)<<8) * 10, (int(d[13]) | int(d[14]&15)<<8) * 10}
		if p.Valid() {
			return p
		}
	}
	p := Size{int(b[21]) * 100, int(b[22]) * 100}
	if p.Valid() {
		return p
	}
	return Size{}
}
