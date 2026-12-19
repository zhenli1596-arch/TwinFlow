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
	return handoffState{ui.Trusted, ui.Connected && connected != nil && !connected.receiving, ui.Paused, ui.locked || ui.sleeping, ui.menuOpen}.allowed()
}
func validRoute() bool {
	if releasing || !canHandOff() || localOwner == 0 {
		return false
	}
	visible, _, _ := isVisible.Call(hwnd)
	owner, _, _ := foregroundWindow.Call()
	return visible != 0 && owner == localOwner
}
func endSoon() {
	if !releasing {
		releasing = true
		win("PostMessageW", hwnd, wmEndControl, 0, generation)
	}
}
func next(code, msg, data uintptr) uintptr {
	r, _, _ := nextHandler.Call(0, code, msg, data)
	return r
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

// Keep the hidden cursor and badge on the originating monitor even
// when its coordinates are negative or it sits above the primary.
func routeAnchor() (int, int, bool) {
	if connected == nil || connected.mapSet == nil || !connected.path.known {
		return 0, 0, false
	}
	x, y := connected.here.native(connected.path.previous.pixels())
	return x, y, true
}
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
	bw, bh := scale(196), scale(30)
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
		if mouseHook != 0 {
			keyHook = win("SetWindowsHookExW", 13, keyHandler, ui.instance, 0)
		}
		if keyHook != 0 && register(true) && validRoute() {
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
	c := newScene(196, 30, ui.dpi, p.button)
	c.text(0, 0, 196, 30, "正在控制对方  ·  F12 返回", 12, 500, p.buttonText, true)
	paint(dc, c)
	win("EndPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
}
