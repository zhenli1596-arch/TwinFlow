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
	sink
	reset() error
	scrollPixels(int16, int16) error
	home(int)
	placed(edgeSide)
}

// All state transitions, native events and input injection run on the UI
// thread. The TLS reader and writer never call OS input APIs directly.
type duplex struct {
	server             bool
	peer               platform
	side               edgeSide
	sending, receiving bool
	serial, incoming   uint32
	screen             desktop
	emit               func(frame)
	save               func(edgeSide) error
}

func (d *duplex) local(p frame) {
	switch p[0] {
	case enter:
		if d.receiving || d.sending {
			d.screen.home(32768)
			return
		}
		d.sending = true
		d.serial++
		p[3] = byte(d.side)
		le.PutUint32(p[4:], d.serial)
	case leave:
		if !d.sending {
			return
		}
		d.sending = false
	case keyboard, mouse, preciseScroll:
		if !d.sending {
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
		d.sending = false
		d.screen.home(32768)
	}
	if d.receiving {
		d.receiving = false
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
func (d *duplex) change(side edgeSide) error {
	if !side.valid() {
		return errors.New("屏幕方向无效")
	}
	if !d.server {
		d.emit(frame{placementRequest, byte(side.opposite())})
		return nil
	}
	return d.commit(side)
}

// The listener orders edits made on either machine so concurrent choices and
// reconnects always converge. Never rotate a live drag or held shortcut.
func (d *duplex) commit(side edgeSide) error {
	if !side.valid() {
		return errors.New("屏幕方向无效")
	}
	if side != d.side {
		if d.sending {
			d.emit(frame{leave})
		}
		if err := d.giveBack(32768); err != nil {
			return err
		}
		if err := d.stop(); err != nil {
			return err
		}
		if err := d.save(side); err != nil {
			return fmt.Errorf("保存屏幕布局失败: %w", err)
		}
		d.side = side
		d.screen.placed(side)
	}
	if d.server {
		d.emit(frame{placementCommit, byte(side.opposite())})
	}
	return nil
}
func (d *duplex) incomingFrame(p frame) error {
	switch p[0] {
	case ping:
		return nil
	case placementRequest:
		if d.server {
			return d.commit(edgeSide(p[1]))
		}
	case placementCommit:
		if !d.server {
			return d.commit(edgeSide(p[1]))
		}
	case enter:
		id := le.Uint32(p[4:])
		// In a simultaneous crossing only the original listener continues.
		// An old rejection cannot cancel a newer handoff.
		if edgeSide(p[3]) != d.side.opposite() || (d.sending && d.server) {
			d.emit(returnPacket(32768, id))
			return nil
		}
		if d.receiving {
			return errors.New("重复的跨屏请求")
		}
		if d.sending {
			d.sending = false
			d.screen.home(32768)
			d.emit(frame{leave})
		}
		d.receiving = true
		d.incoming = id
		if err := d.screen.enter(le.Uint16(p[1:])); err != nil {
			_ = d.giveBack(32768)
			return err
		}
		return nil
	case returned:
		if d.sending && le.Uint32(p[4:]) == d.serial {
			d.sending = false
			d.screen.home(int(le.Uint16(p[1:])))
		}
		return nil
	case leave:
		if d.receiving {
			return d.stop()
		}
		return nil
	case keyboard, mouse, preciseScroll:
		if !d.receiving {
			return nil
		}
		switch p[0] {
		case keyboard:
			return d.screen.report(true, p[1:])
		case preciseScroll:
			return d.screen.scrollPixels(int16(le.Uint16(p[1:])), int16(le.Uint16(p[3:])))
		case mouse:
			if p[1] == 0 {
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
