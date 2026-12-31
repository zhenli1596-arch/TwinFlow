//go:build flow

package main

import (
	"errors"
	"fmt"
	"image"
	"time"
)

const (
	returned byte = 10 + iota
	placementRequest
	placementCommit
	preciseScroll
	displayInfo
	pointerAt
	panelInfo
	screenCount
	screenRect
	enterAt
	placementOrigin
	crossingPause
	wakeStandby
	wakeRequest
	wakeReceipt
	lockStandby
	lockAccepted
	lockPulse
	lockEcho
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
	pauseChanged()
	inputReleased() bool
}

// All state transitions, native events and input injection run on the UI
// thread. The TLS reader and writer never call OS input APIs directly.
type duplex struct {
	server bool
	peer   platform
	arrangement
	seamless           bool
	gotPanel           bool
	screens            bool
	pending            screenDecoder
	mapSet             *deskMap
	path               traversal
	control            controlState
	watch              gameWatch
	wake               wakeState
	sending, receiving bool
	serial, incoming   uint32
	screen             desktop
	emit               func(frame)
	save               func(alignment) error
	restoreLayout      func(arrangement) alignment
	waitLayout         bool
	pendingOrigin      image.Point
}

func (d *duplex) local(p frame) {
	if d.wake.peerLocked && !d.wake.control {
		return
	}
	switch p[0] {
	case enter:
		if d.receiving || d.sending || d.control.paused() || !d.control.guard.until.IsZero() || d.blockedLayout() || (d.seamless && !d.arrangement.ready()) {
			d.home(landing{ratio: 32768, inset: 4})
			return
		}
		d.control.departure = d.departurePoint(int(le.Uint16(p[1:])))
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
		if d.mapSet != nil {
			x, y := d.path.at.pixels()
			p = position(enterAt, x)
			le.PutUint16(p[3:], uint16(y))
			le.PutUint32(p[5:], d.serial)
			d.emit(p)
			return
		}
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
		d.home(landing{ratio: 32768, inset: 4})
	}
	if d.receiving {
		d.receiving = false
		d.control.intent = pointerIntent{}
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

// In the negotiated size mode, two 12-bit diagonals fit in the previously
// unused last three bytes of a placement. Position and calibration commit
// together, in the receiver's orientation.
func (v alignment) packet(kind byte) frame {
	p := frame{kind, byte(v.side)}
	le.PutUint32(p[2:], uint32(v.shift))
	p[6], p[7], p[8] = byte(v.sizes.Local), byte(v.sizes.Local>>8|v.sizes.Peer<<4), byte(v.sizes.Peer>>4)
	return p
}
func readAlignment(p frame) alignment {
	return alignment{side: edgeSide(p[1]), shift: int(int32(le.Uint32(p[2:]))),
		sizes: calibration{int(p[6]) | int(p[7]&15)<<8, int(p[7]>>4) | int(p[8])<<4}}
}
func (v alignment) valid(allowSizes bool) bool {
	return v.side.valid() && v.shift >= -65535 && v.shift <= 65535 && v.sizes.valid() &&
		(allowSizes || v.sizes == (calibration{}))
}
func (d *duplex) change(v alignment) error {
	if d.wake.peerLocked || d.waitLayout || v == d.alignment {
		return nil
	}
	// Only an explicit edit releases a saved position.
	v.pin = image.Point{}
	if !v.valid(d.calibratable) {
		return errors.New("屏幕排列无效")
	}
	if !d.server {
		d.emit(v.reverse().packet(placementRequest))
		return nil
	}
	return d.commit(v)
}

// The listener orders edits made on either machine so concurrent choices and
// reconnects always converge. Never rotate a live drag or held shortcut.
func (d *duplex) commit(v alignment) error {
	if !v.valid(d.calibratable) || (!d.seamless && v.shift != 0) {
		return errors.New("屏幕排列无效")
	}
	if v != d.alignment {
		if d.sending {
			d.emit(frame{leave})
		}
		if err := d.giveBack(32768); err != nil {
			return err
		}
		if err := d.stop(); err != nil {
			return err
		}
		if err := d.save(v); err != nil {
			return fmt.Errorf("保存屏幕布局失败: %w", err)
		}
		d.alignment = v
		d.rebuildMap()
		d.path = traversal{}
		d.screen.placed(v.side)
	}
	if d.server {
		if v.pin != (image.Point{}) {
			d.emit(originPacket(v.reverse().pin))
		}
		d.emit(v.reverse().packet(placementCommit))
	}
	return nil
}
func (d *duplex) incomingFrame(p frame) error {
	if d.wake.peerLocked && !(d.wake.control && p[0] == returned) {
		return nil
	}
	switch p[0] {
	case ping:
		return nil
	case crossingPause:
		if !d.control.syncPause || p[1] > 1 {
			return errors.New("无效的穿屏暂停消息")
		}
		return d.setPause(false, p[1] != 0)
	case screenCount, screenRect:
		if !d.screens || d.gotPanel || d.there.valid() {
			return errDisplay
		}
		return d.pending.add(p)
	case panelInfo:
		size := panelSize{Width: int(le.Uint16(p[1:])), Height: int(le.Uint16(p[3:]))}
		if !d.calibratable || d.gotPanel || (size != (panelSize{}) && !size.Valid()) {
			return errors.New("对方的显示器尺寸无效")
		}
		d.gotPanel = true
		d.there.panel = size
		return nil
	case displayInfo:
		m := readDisplay(p)
		m.panel = d.there.panel
		m.group = d.there.group
		if d.pending.finish(&m) != nil {
			return errDisplay
		}
		if !d.seamless || !m.valid() || (d.calibratable && !d.gotPanel) {
			return errors.New("对方的屏幕尺寸无效")
		}
		if d.there.w != m.w || d.there.h != m.h || d.there.dpi != m.dpi {
			if d.there.valid() && (d.sending || d.receiving) {
				return errDisplay
			}
			d.path = traversal{}
			d.there = m
			if restore := d.restoreLayout; restore != nil && d.ready() {
				d.restoreLayout = nil
				v := restore(d.arrangement)
				if v != d.alignment {
					return d.commit(v)
				}
				if err := d.save(v); err != nil {
					return err
				}
				d.emit(v.reverse().packet(placementCommit))
			}
			d.rebuildMap()
			d.screen.placed(d.side)
		} else {
			d.there = m
		}
		return nil
	case placementRequest:
		if d.server {
			return d.commit(readAlignment(p))
		}
	case placementOrigin:
		if !d.waitLayout || !d.ready() || !d.grouped() || d.pendingOrigin != (image.Point{}) || !validOrigin(readOrigin(p)) {
			return errDisplay
		}
		d.pendingOrigin = readOrigin(p)
		return nil
	case placementCommit:
		if !d.server {
			v := readAlignment(p)
			if d.waitLayout {
				if !d.ready() {
					return errDisplay
				}
				v.pin = d.pendingOrigin
				d.pendingOrigin = image.Point{}
				d.waitLayout = false
				if v == d.alignment {
					d.screen.placed(v.side)
				}
			}
			return d.commit(v)
		}
	case enter, enterAt:
		if (p[0] == enterAt) != (d.mapSet != nil) {
			return errDisplay
		}
		if err := d.checkGame(false); err != nil {
			return err
		}
		id := le.Uint32(p[4:])
		if p[0] == enterAt {
			id = le.Uint32(p[5:])
		}
		if d.control.paused() || time.Now().Before(d.control.guard.until) {
			d.emit(reclaimPacket(id))
			return nil
		}
		// In a simultaneous crossing only the original listener continues.
		// An old rejection cannot cancel a newer handoff.
		if d.blockedLayout() || (p[0] == enter && edgeSide(p[3]) != d.side.opposite()) || (d.sending && d.server) || (d.seamless && !d.arrangement.ready()) {
			d.emit(returnPacket(32768, id))
			return nil
		}
		if d.receiving {
			return errors.New("重复的跨屏请求")
		}
		if d.sending {
			d.home(landing{ratio: 32768, inset: 4})
			d.emit(frame{leave})
		}
		d.receiving = true
		d.control.intent = pointerIntent{}
		d.control.guard = reentryGuard{}
		d.incoming = id
		entry := landing{ratio: int(le.Uint16(p[1:])), inset: 3}
		if d.seamless {
			entry.inset = int(p[8])
		}
		if p[0] == enterAt {
			x, y := int(le.Uint16(p[1:])), int(le.Uint16(p[3:]))
			if !d.here.contains(x, y) {
				return errDisplay
			}
			entry = atPixel(x, y)
		}
		if err := d.screen.enter(entry); err != nil {
			if errors.Is(err, errDesktopBusy) {
				d.receiving = false
				d.emit(reclaimPacket(id))
				return nil
			}
			_ = d.giveBack(32768)
			return err
		}
		return nil
	case returned:
		if d.sending && le.Uint32(p[4:]) == d.serial {
			if p[3] == localReclaim {
				d.control.guard.arm(time.Now())
				d.home(d.control.departure)
			} else {
				d.home(landing{ratio: int(le.Uint16(p[1:])), inset: 4})
			}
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
			report := [8]byte(p[1:])
			return d.screen.report(true, report[:])
		case preciseScroll:
			return d.screen.scrollPixels(int16(le.Uint16(p[1:])), int16(le.Uint16(p[3:])))
		case pointerAt:
			if !d.seamless {
				return errors.New("未启用屏幕排列")
			}
			x, y := int(le.Uint16(p[1:])), int(le.Uint16(p[3:]))
			if !d.here.contains(x, y) {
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
			report := [7]byte(p[1:])
			return d.screen.report(false, report[:])
		}
	}
	return errors.New("无法识别的双向控制消息")
}
