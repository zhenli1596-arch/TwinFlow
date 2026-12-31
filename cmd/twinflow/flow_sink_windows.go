//go:build flow

package main

import (
	"errors"
	"syscall"
	"time"
	"unsafe"
)

// INPUT on Windows x64. The union is aligned to an 8-byte pointer.
// Use the ordinary interactive desktop at the current user's integrity level.
type winInput struct {
	kind    uint32
	_       uint32
	payload [32]byte
}

var sendInput = user.proc("SendInput")

func (i *winInput) send() bool {
	n, _, _ := syscall.SyscallN(sendInput.Addr(), 1, uintptr(unsafe.Pointer(i)), unsafe.Sizeof(*i))
	return n == 1
}
func pcPress(scan pcScan, down bool) bool {
	in := winInput{kind: 1}
	flags := uint32(8) // KEYEVENTF_SCANCODE
	if scan.extended {
		flags |= 1
	}
	if !down {
		flags |= 2
	}
	le.PutUint16(in.payload[2:], uint16(scan.code))
	le.PutUint32(in.payload[4:], flags)
	return in.send()
}
func pcPointer(flags uint32, x, y, data int) bool {
	var in winInput
	le.PutUint32(in.payload[:], uint32(x))
	le.PutUint32(in.payload[4:], uint32(y))
	le.PutUint32(in.payload[8:], uint32(data))
	le.PutUint32(in.payload[12:], flags)
	le.PutUint64(in.payload[24:], pcPointerTag)
	return in.send()
}

type winScreen struct {
	kb        pcKeyboard
	repeatDue time.Time
	mouse     pcMouse
}

const repeatTimer = 2

func (s *winScreen) placed(side edgeSide) {
	endDrag(false)
	ui.Calibrating = false
	ui.Side = side
	if connected != nil {
		ui.Plan = connected.arrangement
		ui.Crossing = connected.control.mode()
		s.syncInput()
	}
	ui.rec.Side = side
	ui.Status = "向" + side.label() + "移出相邻边缘可控制对方，移回或按 F12 返回。"
	if connected != nil && connected.mapSet != nil && connected.blockedLayout() && !connected.waitLayout {
		ui.Status = "屏幕未接壤，已暂停穿屏。请拖动屏幕调整排列，剪贴板不受影响。"
		if connected.mapSet.overlap {
			ui.Status = "屏幕重叠，已暂停穿屏。请拖动屏幕调整排列，剪贴板不受影响。"
		}
	}
	var cur point
	armed = false
	if win("GetCursorPos", uintptr(unsafe.Pointer(&cur))) != 0 {
		w, h := monitorSize()
		side.crossing(&armed, int(cur.x), int(cur.y), 0, 0, w, h)
	}
	redraw()
}
func (s *winScreen) inputReleased() bool { return inputReleased() }

// Pause also covers manual and peer requests. Layout and game changes
// have independent notifications and can resume without raw mouse traffic.
func (s *winScreen) syncInput() {
	suspended := connected.control.paused() || connected.blockedLayout()
	if suspended && monitoring {
		stopInputMonitor()
	} else if !suspended && !monitoring && !register(false) {
		connected.cancel()
	}
}
func (s *winScreen) pauseChanged() {
	armed = false
	s.syncInput()
	ui.Crossing = connected.control.mode()
	ui.PeerLocked = connected.wake.peerLocked
	ui.LockInput = connected.wake.control
	ui.LockDeclined = connected.lock.declined
	if ui.PeerLocked {
		if active && ui.LockInput {
			win("InvalidateRect", hwnd, 0, 0)
		}
		endDrag(false)
		ui.Calibrating = false
		ui.Plan = connected.arrangement
		ui.Adapter = linkSummary()
		updateLinkTimer(win("IsWindowVisible", ui.window) != 0)
	}
	queuePanelRefresh()
}
func (s *winScreen) home(l landing) {
	if l.absolute != nil {
		restorePoint(connected.here.native(l.absolute.pixels()))
		return
	}
	restoreAt(l.ratio, l.inset)
}
func (s *winScreen) display() display {
	w, h := monitorSize()
	m := newDisplay(w, h, max(96, int(win("GetDpiForSystem"))), 1000, 0)
	return m.detectScreens()
}
func (s *winScreen) moveTo(x, y int) error { return s.mouse.move(x, y) }
func (s *winScreen) enter(l landing) error {
	if ui.menuOpen {
		return errDesktopBusy
	}
	if ui.locked || ui.sleeping || ui.inactive || ui.PeerLocked || active || !ui.Connected {
		return errors.New("当前无法接管")
	}
	w, h := monitorSize()
	if w < 2 || h < 2 {
		return errors.New("显示器不可用")
	}
	armed = false
	endDrag(false)
	ui.Calibrating = false
	ui.Plan = connected.arrangement
	ui.Receiving = true
	s.mouse = pcMouse{w: w, h: h, side: ui.Side, inject: pcPointer}
	if l.absolute != nil && connected.here.group != nil {
		s.mouse.virtual = true
		s.mouse.w, s.mouse.h = connected.here.w, connected.here.h
	}
	var delay, speed uint32 = 1, 20
	win("SystemParametersInfoW", 0x16, 0, uintptr(unsafe.Pointer(&delay)), 0)
	win("SystemParametersInfoW", 0xa, 0, uintptr(unsafe.Pointer(&speed)), 0)
	s.kb = pcKeyboard{key: pcPress, delay: time.Duration(250*(min(delay, 3)+1)) * time.Millisecond,
		step: time.Duration(float64(time.Second) / (2.5 + 27.5*float64(min(speed, 31))/31))}
	ui.Status = "对方正在控制这台电脑。移动本机鼠标或点击即可接管。"
	x, y := ui.Side.point(edgeRow(l.ratio, ui.Side.span(w, h)), l.inset, w, h)
	if l.absolute != nil {
		x, y = l.absolute.pixels()
	}
	err := s.mouse.move(x, y)
	queuePanelRefresh()
	return err
}
func (s *winScreen) edge(x, y int16) int { return s.mouse.exit(x, y) }
func (s *winScreen) scrollPixels(v, h int16) error {
	// 40 points per typical detent. Preserve fractional detents for apps
	// that understand high-resolution wheel messages.
	return s.mouse.wheel(3*int(v), -3*int(h))
}
func (s *winScreen) report(key bool, b []byte) error {
	if key {
		now := time.Now()
		if err := s.kb.update(b, now); err != nil {
			return err
		}
		return s.scheduleRepeat(now)
	}
	return s.mouse.update(b)
}

// Wait for the actual key deadline instead of waking throughout the
// initial delay. Held-key confirmations do not reset a pending timer.
func (s *winScreen) scheduleRepeat(now time.Time) error {
	due := s.kb.nextRepeat(now)
	if due == s.repeatDue {
		return nil
	}
	if due.IsZero() {
		win("KillTimer", ui.window, repeatTimer)
	} else {
		ms := max(1, (due.Sub(now)+time.Millisecond-1)/time.Millisecond)
		if win("SetTimer", ui.window, repeatTimer, uintptr(ms), 0) == 0 {
			return errors.New("键盘计时器不可用")
		}
	}
	s.repeatDue = due
	return nil
}
func (s *winScreen) reset() error {
	win("KillTimer", ui.window, repeatTimer)
	s.repeatDue = time.Time{}
	armed = false
	ui.Receiving = false
	if s.kb.key == nil {
		return nil
	}
	var up [8]byte
	err := errors.Join(s.kb.update(up[:], time.Now()), s.mouse.update(up[:]))
	ui.Status = "向" + ui.Side.label() + "移出相邻边缘可控制对方，移回或按 F12 返回。"
	queuePanelRefresh()
	return err
}
