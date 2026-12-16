//go:build flow

package main

import (
	"errors"
	"fmt"
)

const (
	returned byte = 10 + iota
	placementRequest
	placementCommit
	preciseScroll
	displayInfo
	pointerAt
)

type platform byte

const (
	macOS     platform = 1
	windowsOS platform = 2
)

func (p platform) valid() bool { return p == macOS || p == windowsOS }
func (p platform) label() string {
	if p == macOS {
		return "Mac"
	}
	return "Windows"
}

func initialSide(local, peer platform, server bool) edgeSide {
	if (local != peer && local == macOS) || (local == peer && server) {
		return rightEdge
	}
	return leftEdge
}

type desktop interface {
	enter(landing) error
	edge(int16, int16) int
	report(bool, []byte) error
	moveTo(int, int) error
	display() display
	reset() error
	scrollPixels(int16, int16) error
	home(landing)
	placed(edgeSide)
}

// All state transitions, native events and input injection run on the UI
// thread. The TLS reader and writer never call OS input APIs directly.
type duplex struct {
	server             bool
	peer               platform
	side               edgeSide
	shift              int
	seamless           bool
	here, there        display
	path               traversal
	sending, receiving bool
	serial, incoming   uint32
	screen             desktop
	emit               func(frame)
	save               func(edgeSide, int) error
}

func (d *duplex) local(p frame) {
	switch p[0] {
	case enter:
		if d.receiving || d.sending || (d.seamless && !d.plan().ready()) {
			d.home(landing{32768, 4})
			return
		}
		extra := false
		if d.seamless {
			l := d.path.entry
			extra = l.inset > 255
			d.path = traversal{at: l.point(d.there, d.side.opposite())}
			p = position(enter, l.ratio)
			p[8] = byte(min(l.inset, 255))
		}
		d.sending = true
		d.serial++
		p[3] = byte(d.side)
		le.PutUint32(p[4:], d.serial)
		if extra {
			d.emit(p)
			d.sendPoint()
			return
		}
	case leave:
		if !d.sending {
			return
		}
		d.sending = false
	case keyboard, mouse, preciseScroll:
		if !d.sending {
			return
		}
		if d.seamless && p[0] == mouse {
			d.routeMouse(p)
			return
		}
	default:
		return
	}
	d.emit(p)
}

func returnPacket(ratio int, serial uint32) frame {
	p := position(returned, ratio)
	le.PutUint32(p[4:], serial)
	return p
}
func (d *duplex) stop() error {
	if d.sending {
		d.home(landing{32768, 4})
	}
	if d.receiving {
		d.receiving = false
		d.path = traversal{}
		return d.screen.reset()
	}
	return nil
}
func (d *duplex) giveBack(ratio int) error {
	if !d.receiving {
		return nil
	}
	err := d.stop()
	d.emit(returnPacket(ratio, d.incoming))
	return err
}
func placement(kind byte, side edgeSide, shift int) frame {
	p := frame{kind, byte(side)}
	le.PutUint32(p[2:], uint32(shift))
	return p
}
func (d *duplex) change(side edgeSide, shift int) error {
	if !side.valid() {
		return errors.New("屏幕方向无效")
	}
	if !d.server {
		d.emit(placement(placementRequest, side.opposite(), -shift))
		return nil
	}
	return d.commit(side, shift)
}

// The listener orders edits made on either machine so concurrent choices and
// reconnects always converge. Never rotate a live drag or held shortcut.
func (d *duplex) commit(side edgeSide, shift int) error {
	if !side.valid() || shift < -65535 || shift > 65535 || (!d.seamless && shift != 0) {
		return errors.New("屏幕方向无效")
	}
	if side != d.side || shift != d.shift {
		if d.sending {
			d.emit(frame{leave})
		}
		if err := d.giveBack(32768); err != nil {
			return err
		}
		if err := d.stop(); err != nil {
			return err
		}
		if err := d.save(side, shift); err != nil {
			return fmt.Errorf("保存屏幕布局失败: %w", err)
		}
		d.side, d.shift = side, shift
		d.path = traversal{}
		d.screen.placed(side)
	}
	if d.server {
		d.emit(placement(placementCommit, side.opposite(), -shift))
	}
	return nil
}
func (d *duplex) incomingFrame(p frame) error {
	switch p[0] {
	case ping:
		return nil
	case displayInfo:
		m := readDisplay(p)
		if !d.seamless || !m.valid() {
			return errors.New("对方的屏幕尺寸无效")
		}
		if d.there.w != m.w || d.there.h != m.h || d.there.dpi != m.dpi {
			if d.there.valid() && (d.sending || d.receiving) {
				return errDisplay
			}
			d.path = traversal{}
			d.there = m
			d.screen.placed(d.side)
		} else {
			d.there = m
		}
		return nil
	case placementRequest:
		if d.server {
			return d.commit(edgeSide(p[1]), int(int32(le.Uint32(p[2:]))))
		}
	case placementCommit:
		if !d.server {
			return d.commit(edgeSide(p[1]), int(int32(le.Uint32(p[2:]))))
		}
	case enter:
		id := le.Uint32(p[4:])
		// In a simultaneous crossing only the original listener continues.
		// An old rejection cannot cancel a newer handoff.
		if edgeSide(p[3]) != d.side.opposite() || (d.sending && d.server) || (d.seamless && !d.plan().ready()) {
			d.emit(returnPacket(32768, id))
			return nil
		}
		if d.receiving {
			return errors.New("重复的跨屏请求")
		}
		if d.sending {
			d.home(landing{32768, 4})
			d.emit(frame{leave})
		}
		d.receiving = true
		d.incoming = id
		entry := landing{int(le.Uint16(p[1:])), 3}
		if d.seamless {
			entry.inset = int(p[8])
		}
		if err := d.screen.enter(entry); err != nil {
			_ = d.giveBack(32768)
			return err
		}
		return nil
	case returned:
		if d.sending && le.Uint32(p[4:]) == d.serial {
			d.home(landing{int(le.Uint16(p[1:])), 4})
		}
		return nil
	case leave:
		if d.receiving {
			return d.stop()
		}
		return nil
	case keyboard, mouse, preciseScroll, pointerAt:
		if !d.receiving {
			return nil
		}
		switch p[0] {
		case keyboard:
			return d.screen.report(true, p[1:])
		case preciseScroll:
			return d.screen.scrollPixels(int16(le.Uint16(p[1:])), int16(le.Uint16(p[3:])))
		case pointerAt:
			if !d.seamless {
				return errors.New("未启用屏幕排列")
			}
			x, y := int(le.Uint16(p[1:])), int(le.Uint16(p[3:]))
			if x >= d.here.w || y >= d.here.h {
				return errDisplay
			}
			return d.screen.moveTo(x, y)
		case mouse:
			if !d.seamless && p[1] == 0 {
				dx, dy := int16(le.Uint16(p[2:])), int16(le.Uint16(p[4:]))
				if pos := d.screen.edge(dx, dy); pos >= 0 {
					return d.giveBack(pos)
				}
			}
			return d.screen.report(false, p[1:8])
		}
	}
	return errors.New("无法识别的双向控制消息")
}
