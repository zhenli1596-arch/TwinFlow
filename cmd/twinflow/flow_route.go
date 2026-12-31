//go:build flow

package main

// Remote control is a short-lived part of a paired connection. A hidden
// settings panel is fine; the separate active-control indicator is required.
type handoffState struct {
	paired, connected, paused, unavailable, menu bool
}

func (s handoffState) allowed() bool {
	return s.paired && s.connected && !s.paused && !s.unavailable && !s.menu
}

// MOUSEINPUT.dwExtraInfo / RAWMOUSE.ulExtraInformation. Keep the marker
// within 32 bits. Absolute moves have already been filtered in raw().
const pcPointerTag = 0x54464c57

func blockLocalCrossing(dx, dy int, flags uint16, extra uint32) bool {
	if connected == nil || extra == pcPointerTag || connected.control.paused() {
		return true
	}
	if connected.receiving {
		// Five physical button-down flags. Wheel and button-up don't claim.
		localPointer(dx, dy, flags&0x0155 != 0)
		return true // the same report must never start a reverse crossing
	}
	return false
}

type trayAction int

const (
	trayIgnore trayAction = iota
	trayShow
	trayPopup
)

// Version 4 puts the icon ID in HIWORD(lParam), legacy shells in wParam.
// Only handle one notification per gesture.
func trayGesture(modern bool, w, l uintptr) trayAction {
	event := l & 0xffff
	if modern {
		if l>>16 != 1 {
			return trayIgnore
		}
		switch event {
		case 0x400, 0x401: // NIN_SELECT, NIN_KEYSELECT
			return trayShow
		case 0x7b: // WM_CONTEXTMENU
			return trayPopup
		}
	} else if w == 1 {
		switch event {
		case 0x202, 0x203:
			return trayShow
		case 0x205:
			return trayPopup
		}
	}
	return trayIgnore
}

// Decode the RAWKEYBOARD payload using the same mapping as the hook.
// Raw break/E0 flags differ from KBDLLHOOKSTRUCT. Skip fake Shift events
// around Print Screen and E1 sequences, and keep F12 on the sending PC.
func (i *inputs) panelKey(data []byte, peer platform) (frame, bool) {
	if len(data) < 16 {
		return frame{}, false
	}
	scan, raw, vk := le.Uint16(data), le.Uint16(data[2:]), le.Uint16(data[6:])
	if vk == 0xff || raw&4 != 0 || scan == 0xff {
		return frame{}, false
	}
	flags := uint32((raw&1)<<7 | (raw&2)>>1)
	if peer == macOS {
		return i.macRoutedKey(uint32(vk), uint32(scan), flags)
	}
	return i.routedKey(uint32(vk), uint32(scan), flags)
}

// Prefer explicit side information. Some hooks mark right Shift as
// extended, but set-1 has no E0 36 mapping for this physical key.
func (i *inputs) macRoutedKey(vk, scan, flags uint32) (frame, bool) {
	if flags&0x12 == 0 {
		switch vk {
		case 0xa0, 0xa1:
			return i.usage(byte(225+4*(vk-0xa0)), flags&0x80 == 0)
		case 0x10:
			if scan == 0x36 || scan == 0x2a {
				flags &^= 1
			}
		case 0x14:
			return i.usage(57, flags&0x80 == 0)
		}
	}
	return i.routedKey(vk, scan, flags)
}

// Convert physical key changes to the existing PC scan-code path. The
// emergency key always stays local. Synthetic events do not cross machines.
func (i *inputs) routedKey(vk, scan, flags uint32) (frame, bool) {
	if flags&0x12 != 0 {
		return frame{}, false
	}
	if vk == 0x7b {
		return frame{leave}, flags&0x80 == 0
	}
	if scan == 0 || scan >= 128 || vk == 0x13 {
		return frame{}, false
	}
	var bits uint16
	if flags&1 != 0 {
		bits |= 2
	}
	if flags&0x80 != 0 {
		bits |= 1
	}
	return i.remoteKey(uint16(scan), bits)
}

// While control is on the peer, only motion comes from Raw Input. Convert
// other physical mouse actions to the same button and wheel representation.
func (i *inputs) routedMouse(message, data uint32) (frame, bool) {
	var flags uint16
	var delta int
	switch message {
	case 0x201, 0x202:
		flags = 1 << (message - 0x201)
	case 0x204, 0x205:
		flags = 4 << (message - 0x204)
	case 0x207, 0x208:
		flags = 16 << (message - 0x207)
	case 0x20b, 0x20c:
		side := data >> 16
		if side != 1 && side != 2 {
			return frame{}, false
		}
		flags = 64 << ((side-1)*2 + message - 0x20b)
	case 0x20a, 0x20e:
		flags = 0x400
		if message == 0x20e {
			flags = 0x800
		}
		delta = int(int16(data >> 16))
	default:
		return frame{}, false
	}
	return i.move(0, 0, flags, delta), true
}

// Keep the local cursor and any badge on the originating monitor even
// when its coordinates are negative or it sits above the primary.
func (d *duplex) routeAnchor() (int, int, bool) {
	if d.mapSet == nil || !d.path.known {
		return 0, 0, false
	}
	x, y := d.here.native(d.path.previous.pixels())
	return x, y, true
}

func trayTip(v panelState, remote bool) string {
	switch {
	case v.Connected && remote && v.LockInput:
		return "TwinFlow · Mac 锁屏 · F12 返回"
	case v.Connected && remote:
		return "TwinFlow · 正在控制对方 · F12 返回"
	case v.Connected:
		if v.Crossing == pausedGame {
			return "TwinFlow · 游戏模式 · 已暂停穿屏和唤醒"
		}
		if v.Crossing == pausedHere {
			return "TwinFlow · 本机已暂停穿屏 · 右键恢复"
		}
		if v.Crossing == pausedThere {
			return "TwinFlow · 对方已暂停穿屏"
		}
		if v.PeerLocked && v.LockInput && v.LockDeclined {
			return "TwinFlow · Mac 未接受控制，请检查屏幕和键鼠权限"
		}
		if v.PeerLocked && v.LockInput {
			return "TwinFlow · 向相接边缘继续推鼠标可控制 Mac 锁屏"
		}
		if v.PeerLocked {
			return "TwinFlow · 对方已锁屏 · 向相接边缘推鼠标可请求亮屏"
		}
		if v.Plan.ready() && v.Plan.grouped() && len(v.Plan.desks().seams) == 0 {
			return "TwinFlow · 穿屏暂停，请打开窗口调整屏幕排列"
		}
		if v.Receiving {
			return "TwinFlow · 对方正在控制本机"
		}
		return "TwinFlow · 已连接 · 向" + v.Side.label() + "进入对方屏幕"
	case v.Pin != "":
		return "TwinFlow · 请打开窗口确认配对"
	case v.Paused:
		return "TwinFlow · 已暂停自动连接"
	case v.Waiting:
		return "TwinFlow · 正在连接"
	case v.Trusted:
		return "TwinFlow · 等待对方自动连接"
	default:
		return "TwinFlow · 未连接"
	}
}
