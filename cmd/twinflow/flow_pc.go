//go:build flow

package main

import (
	"errors"
	"time"
)

// USB keyboard usages back to PC set-1. Keep the E0 prefix distinct so
// the keypad, navigation keys and right-side modifiers remain independent.
type pcScan struct {
	code     byte
	extended bool
}

var pcCodes = func() (codes [256]pcScan) {
	for k, u := range normal {
		if u != 0 {
			codes[u] = pcScan{byte(k), false}
		}
	}
	for k, u := range extended {
		if u != 0 {
			codes[u] = pcScan{byte(k), true}
		}
	}
	return
}()

type pcKeyboard struct {
	down           [256]bool
	repeat         byte
	due, confirmed time.Time
	delay, step    time.Duration
	key            func(pcScan, bool) bool
}

func repeatable(k byte) bool {
	return (k >= 4 && k <= 56 && k != 41) || (k >= 74 && k <= 82) || (k >= 84 && k <= 100)
}
func (kb *pcKeyboard) update(b []byte, now time.Time) error {
	var next [256]bool
	for j := 0; j < 8; j++ {
		next[224+j] = b[0]&(1<<j) != 0
	}
	for _, k := range b[2:8] {
		if k == 1 {
			kb.repeat = 0
			return nil
		}
		if k >= 4 && k < 224 && k != 69 && pcCodes[k].code != 0 {
			next[k] = true
		}
	}
	var err error
	set := func(k int) {
		if kb.down[k] == next[k] {
			return
		}
		if !kb.key(pcCodes[k], next[k]) {
			err = errors.New("无法投递键盘事件")
			return
		}
		kb.down[k] = next[k]
		if k < 224 && next[k] {
			kb.repeat = 0
			if repeatable(byte(k)) {
				kb.repeat = byte(k)
				kb.due = now.Add(kb.delay)
			}
		}
	}
	for k := 4; k < 224; k++ {
		if !next[k] {
			set(k)
		}
	}
	for k := 224; k < 232; k++ {
		set(k)
	}
	for k := 4; k < 224; k++ {
		if next[k] {
			set(k)
		}
	}
	if !next[kb.repeat] || b[0]&0xdd != 0 {
		kb.repeat = 0
	}
	kb.confirmed = now
	return err
}
func (kb *pcKeyboard) nextRepeat(now time.Time) time.Time {
	if kb.repeat == 0 || now.Sub(kb.confirmed) > 150*time.Millisecond {
		return time.Time{}
	}
	return kb.due
}

func (kb *pcKeyboard) tick(now time.Time) bool {
	if due := kb.nextRepeat(now); due.IsZero() || now.Before(due) {
		return true
	}
	// A late timer must not accumulate drift or replay missed characters.
	kb.due = kb.due.Add(kb.step)
	if !kb.due.After(now) {
		kb.due = now.Add(kb.step)
	}
	return kb.key(pcCodes[kb.repeat], true)
}

// Absolute coordinates keep the motion used for edge detection identical
// to the position submitted to Windows, including on scaled displays.
type pcMouse struct {
	x, y, w, h int
	buttons    byte
	virtual    bool
	side       edgeSide
	inject     func(flags uint32, x, y, data int) bool
}

func (m *pcMouse) move(x, y int) error {
	m.x, m.y = min(m.w-1, max(0, x)), min(m.h-1, max(0, y))
	flags := uint32(0x8001)
	ax, ay := edgeRatio(m.x, m.w), edgeRatio(m.y, m.h)
	if m.virtual {
		flags |= 0x4000 // MOUSEEVENTF_VIRTUALDESK
		ax, ay = (m.x*65536+32768)/m.w, (m.y*65536+32768)/m.h
	}
	if !m.inject(flags, ax, ay, 0) {
		return errors.New("无法移动 Windows 指针")
	}
	return nil
}
func (m *pcMouse) wheel(v, h int) error {
	if (v != 0 && !m.inject(0x800, 0, 0, v)) || (h != 0 && !m.inject(0x1000, 0, 0, h)) {
		return errors.New("无法投递滚轮事件")
	}
	return nil
}
func (m *pcMouse) update(b []byte) error {
	dx, dy := int(int16(le.Uint16(b[1:]))), int(int16(le.Uint16(b[3:])))
	if dx != 0 || dy != 0 {
		if err := m.move(m.x+dx, m.y+dy); err != nil {
			return err
		}
	}
	var err error
	for i := 0; i < 5; i++ {
		bit := byte(1 << i)
		if (m.buttons^b[0])&bit == 0 {
			continue
		}
		mask, data := uint32(2<<(min(i, 3)*2)), max(0, i-2)
		if b[0]&bit == 0 {
			mask <<= 1
		}
		if m.inject(mask, 0, 0, data) {
			m.buttons ^= bit
		} else {
			err = errors.New("无法投递鼠标按键")
		}
	}
	if err != nil {
		return err
	}
	return m.wheel(int(int8(b[5]))*120, int(int8(b[6]))*120)
}
func (m *pcMouse) exit(dx, dy int16) int {
	if m.buttons != 0 {
		return -1
	}
	return m.side.intersection(m.x, m.y, int(dx), int(dy), m.w, m.h)
}
