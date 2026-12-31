package main

import "math/bits"

// GetRawInputData requires a DWORD-aligned destination. A local [128]byte
// can start at any stack byte. The native RAWINPUTHEADER also gives the
// entire packet pointer alignment, including after compiler inlining.
type rawInputHeader struct {
	kind, size   uint32
	device, code uintptr
}

type rawInputPacket struct {
	header rawInputHeader
	body   [104]byte
}

func (r *rawInputPacket) foregroundKey() bool {
	return r.header.kind == 1 && r.header.device != 0 && byte(r.header.code) == 0
}

func (r *rawInputPacket) relativeMove() (dx, dy int, ok bool) {
	b := r.body[:]
	if r.header.kind != 0 || le.Uint16(b)&1 != 0 {
		return 0, 0, false
	}
	return int(int32(le.Uint32(b[12:]))), int(int32(le.Uint32(b[16:]))), true
}

// Physical PC set-1 scan codes to USB HID Keyboard/Keypad usage IDs.
// Text composition and keyboard layout stay on the receiving OS.
var normal = [128]byte{
	1: 41, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 45, 46, 42, 43,
	20, 26, 8, 21, 23, 28, 24, 12, 18, 19, 47, 48, 40, 224,
	4, 22, 7, 9, 10, 11, 13, 14, 15, 51, 52, 53, 225, 49,
	29, 27, 6, 25, 5, 17, 16, 54, 55, 56, 229, 85, 226, 44, 57,
	58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 83, 71, 95, 96, 97, 86, 92, 93, 94, 87, 89, 90, 91, 98, 99,
	86: 100, 68, 69,
}
var extended = [128]byte{28: 88, 29: 228, 53: 84, 55: 70, 56: 230, 71: 74, 72: 82, 73: 75, 75: 80, 77: 79, 79: 77, 80: 81, 81: 78, 82: 73, 83: 76, 91: 227, 92: 231, 93: 101}

type inputs struct {
	keys          [2]uint64
	mods, buttons byte
	wheel, pan    int
	quietTicks    uint8
}

const (
	heldInterval = 50 // milliseconds
	restInterval = 250
	quietAfter   = 500 / heldInterval
)

// The handoff watchdog also confirms held keys. Slow it only when no
// button, modifier or ordinary key is down and the stream has been still
// for half a second. Native input itself is never driven by this clock.
func (i *inputs) slowWatch() bool {
	if i.quietTicks == quietAfter || i.mods != 0 || i.buttons != 0 || i.keys != [2]uint64{} {
		return false
	}
	i.quietTicks++
	return i.quietTicks == quietAfter
}

func (i *inputs) resumeWatch() bool {
	slow := i.quietTicks == quietAfter
	i.quietTicks = 0
	return slow
}

func (i *inputs) key(code, flags uint16) (frame, bool) {
	if code >= 128 || flags&4 != 0 {
		return frame{}, false
	}
	k := normal[code]
	if flags&2 != 0 {
		k = extended[code]
	}
	return i.usage(k, flags&1 == 0)
}

func (i *inputs) usage(k byte, down bool) (frame, bool) {
	if k < 4 || (k >= 116 && k < 224) || k > 231 {
		return frame{}, false
	}
	if k >= 224 {
		m := byte(1 << (k - 224))
		if down {
			i.mods |= m
		} else {
			i.mods &^= m
		}
	} else {
		mask := uint64(1) << (k & 63)
		if down {
			i.keys[k/64] |= mask
		} else {
			i.keys[k/64] &^= mask
		}
	}
	return i.keyboardReport(), true
}

func (i *inputs) keyboardReport() frame {
	p := frame{keyboard, i.mods, 0}
	n := 3
	// Emit only held usages in HID order. Keep all bits on rollover so
	// releasing the seventh key can restore the correct report.
	for index, held := range i.keys {
		for ; held != 0; held &= held - 1 {
			if n >= len(p) {
				return frame{keyboard, i.mods, 0, 1, 1, 1, 1, 1, 1}
			}
			p[n] = byte(index*64 + bits.TrailingZeros64(held))
			n++
		}
	}
	return p
}
func (i *inputs) move(x, y int, flags uint16, delta int) frame {
	for b := 0; flags != 0 && b < 5; b++ {
		if flags&(1<<(2*b)) != 0 {
			i.buttons |= 1 << b
		}
		if flags&(2<<(2*b)) != 0 {
			i.buttons &^= 1 << b
		}
	}
	if flags&0x400 != 0 {
		i.wheel += delta
	}
	if flags&0x800 != 0 {
		i.pan += delta
	}
	p := frame{mouse, i.buttons}
	le.PutUint16(p[2:], uint16(min(32767, max(-32767, x))))
	le.PutUint16(p[4:], uint16(min(32767, max(-32767, y))))
	if i.wheel != 0 || i.pan != 0 {
		w, h := min(127, max(-127, i.wheel/120)), min(127, max(-127, i.pan/120))
		i.wheel -= 120 * w
		i.pan -= 120 * h
		p[6] = byte(w)
		p[7] = byte(h)
	}
	return p
}

// F12 is handled locally; neither the press nor the release goes to the Mac.
func (i *inputs) remoteKey(scan, flags uint16) (frame, bool) {
	if scan == 88 {
		return frame{leave}, flags&1 == 0
	}
	return i.key(scan, flags)
}
func crossesLeft(armed *bool, column int32, dx int) bool {
	if column > 8 {
		*armed = true
	}
	if *armed && column == 0 && dx < 0 {
		*armed = false
		return true
	}
	return false
}

// Both edges include the first and last display row. Round at each conversion
// so horizontal trips between different screen sizes don't drift upward.
func edgeRatio(row, height int) int {
	last := max(1, height-1)
	return (min(last, max(0, row))*65535 + last/2) / last
}

func edgeRow(ratio, height int) int {
	return (min(65535, max(0, ratio))*max(0, height-1) + 32767) / 65535
}
