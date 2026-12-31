//go:build flow

package main

import (
	"syscall"
	"unsafe"
)

// All of the following run on the message thread. No keyboard listener is
// installed while the Windows desktop has control, including when idle.
var (
	keyHandler                     = syscall.NewCallback(remoteKeyboard)
	mouseHandler                   = syscall.NewCallback(remoteMouse)
	nextHandler                    = user.NewProc("CallNextHookEx")
	isVisible                      = user.NewProc("IsWindowVisible")
	foregroundWindow               = user.NewProc("GetForegroundWindow")
	keyHook, mouseHook, localOwner uintptr
	releasing                      bool
)

func canHandOff() bool {
	return handoffState{ui.Trusted, ui.Connected && connected != nil && !connected.receiving, ui.Paused || ui.Crossing != crossingEnabled, ui.locked || ui.sleeping, ui.menuOpen}.allowed()
}
func validRoute() bool {
	if releasing || !canHandOff() || localOwner == 0 {
		return false
	}
	visible, _, _ := syscall.SyscallN(isVisible.Addr(), hwnd)
	owner, _, _ := syscall.SyscallN(foregroundWindow.Addr())
	return visible != 0 && owner == localOwner
}
func endSoon() {
	if !releasing {
		releasing = true
		win("PostMessageW", hwnd, wmEndControl, 0, generation)
	}
}
func next(code, msg, data uintptr) uintptr {
	r, _, _ := syscall.SyscallN(nextHandler.Addr(), 0, code, msg, data)
	return r
}

// Choose exactly one keyboard path for the entire crossing. The panel
// and the indicator share the same Windows input queue.
func panelKeys() bool { return localOwner != 0 && localOwner == ui.window }

func panelRawKey(data [16]byte) {
	if !validRoute() {
		returnLocal()
		return
	}
	p, send := state.panelKey(data[:], connected.peer)
	if !send {
		return
	}
	if p[0] == leave {
		returnLocal()
	} else {
		post(p)
	}
}

func remoteKeyboard(code, msg, data uintptr) uintptr {
	if code != 0 || !active || data == 0 {
		return next(code, msg, data)
	}
	if !validRoute() {
		endSoon()
		return next(code, msg, data)
	}
	var key struct{ vk, scan, flags uint32 }
	moveBytes.Call(uintptr(unsafe.Pointer(&key)), data, unsafe.Sizeof(key))
	routeKey := state.routedKey
	if connected != nil && connected.peer == macOS {
		routeKey = state.macRoutedKey
	}
	p, send := routeKey(key.vk, key.scan, key.flags)
	if !send {
		return next(code, msg, data)
	}
	if p[0] == leave {
		endSoon()
	} else {
		post(p)
	}
	return 1
}
func remoteMouse(code, msg, data uintptr) uintptr {
	if code != 0 || !active || data == 0 || msg == 0x200 {
		return next(code, msg, data)
	}
	if !validRoute() {
		endSoon()
		return next(code, msg, data)
	}
	var m struct {
		pt          point
		data, flags uint32
	}
	moveBytes.Call(uintptr(unsafe.Pointer(&m)), data, unsafe.Sizeof(m))
	if m.flags&3 == 0 {
		if p, ok := state.routedMouse(uint32(msg), m.data); ok {
			post(p)
			return 1
		}
	}
	return next(code, msg, data)
}
func stopRoute() {
	for _, hook := range []*uintptr{&keyHook, &mouseHook} {
		if *hook != 0 {
			win("UnhookWindowsHookEx", *hook)
			*hook = 0
		}
	}
	localOwner = 0
	releasing = false
	win("PostMessageW", ui.window, wmTrayRefresh, 0, 0)
}

func routeAnchor() (int, int, bool) {
	if connected == nil {
		return 0, 0, false
	}
	return connected.routeAnchor()
}

const (
	routeWidth  = 128
	routeHeight = 30
)

func startRoute(row int32, height int) bool {
	if !canHandOff() {
		return false
	}
	localOwner = win("GetForegroundWindow")
	if localOwner == 0 {
		return false
	}
	// A small non-activating badge follows the entry row. Never raise the
	// control panel or ask the foreground application to yield keyboard focus.
	w, h := monitorSize()
	bw, bh := scale(routeWidth), scale(routeHeight)
	x, y := neighbour().point(int(row), 0, w, h)
	x = max(0, min(w-bw, x-bw/2))
	y = max(0, min(h-bh, y-bh/2))
	if ax, ay, ok := routeAnchor(); ok {
		o := connected.here.primary().Min
		for _, r := range connected.mapSet.home.native {
			r = r.Sub(o)
			if ax >= r.Min.X && ay >= r.Min.Y && ax < r.Max.X && ay < r.Max.Y {
				x = max(r.Min.X, min(r.Max.X-bw, ax-bw/2))
				y = max(r.Min.Y, min(r.Max.Y-bh, ay-bh/2))
				break
			}
		}
	}
	if win("SetWindowPos", hwnd, ^uintptr(0), uintptr(x), uintptr(y), uintptr(bw), uintptr(bh), 0x50) == 0 {
		return false
	}
	if validRoute() {
		mouseHook = win("SetWindowsHookExW", 14, mouseHandler, ui.instance, 0)
		if mouseHook != 0 && !panelKeys() {
			keyHook = win("SetWindowsHookExW", 13, keyHandler, ui.instance, 0)
		}
		if mouseHook != 0 && (panelKeys() || keyHook != 0) && register(true) && validRoute() {
			win("PostMessageW", ui.window, wmTrayRefresh, 0, 0)
			return true
		}
	}
	stopRoute()
	win("ShowWindow", hwnd, 0)
	if !register(false) {
		monitoring = false
		win("PostMessageW", hwnd, wmLost, 0, generation)
	}
	ui.Status = "本次跨屏未成功，已保留 Windows 控制。请松开按键后再试。"
	redraw()
	return false
}
func paintRoute() {
	var ps paintInfo
	dc := win("BeginPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
	p := colors(ui.Dark)
	c := newScene(routeWidth, routeHeight, ui.dpi, p.button)
	label := "控制中 · F12 返回"
	if ui.LockInput {
		label = "等待中 · F12 返回"
		if connected != nil && connected.sending && !connected.lock.pending {
			label = "Mac 锁屏 · F12 返回"
		}
	}
	c.text(0, 0, routeWidth, routeHeight, label, 12, 500, p.buttonText, true)
	paint(dc, c)
	win("EndPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
}
