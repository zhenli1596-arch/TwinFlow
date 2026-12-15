//go:build flow

package main

import (
	"syscall"
	"unsafe"
)

const (
	wmTray        = 0x8012
	wmTrayRefresh = 0x8013
	trayUpdate    = 5
	trayOpen      = 1
	trayPause     = 2
	trayExit      = 3
	trayResume    = 4
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4
)

// NOTIFYICONDATAW for Windows 11 x64. hwnd + id identify this icon.
type notifyIconData struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                [16]byte
	balloon             uintptr
}

var (
	notifyIcon     = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	sessions       = syscall.NewLazyDLL("wtsapi32.dll")
	taskbarCreated uintptr
	tray           struct {
		icon                   uintptr
		added, modern, closing bool
		tip                    string
	}
)

func notify(action uintptr, tip string) bool {
	d := notifyIconData{window: ui.window, id: 1, flags: 1 | 2 | 4 | 0x80, callback: wmTray, icon: tray.icon, version: 4}
	d.size = uint32(unsafe.Sizeof(d))
	copy(d.tip[:], syscall.StringToUTF16(tip))
	d.tip[len(d.tip)-1] = 0
	result, _, _ := notifyIcon.Call(action, uintptr(unsafe.Pointer(&d)))
	return result != 0
}

func syncTray() {
	if tray.closing || tray.icon == 0 || ui.window == 0 {
		return
	}
	tip := trayTip(ui.panelState, active)
	if tray.added && tip == tray.tip {
		return
	}
	if tray.added && notify(nimModify, tip) {
		tray.tip = tip
		return
	}
	tray.added = notify(nimAdd, tip)
	if tray.added {
		tray.tip = tip
		tray.modern = notify(nimSetVersion, tip)
	} else if win("IsWindowVisible", ui.window) == 0 {
		// An Explorer crash must not leave the program inaccessible.
		win("ShowWindow", ui.window, 4)
	}
}
func initTray(icon uintptr) {
	taskbarCreated = win("RegisterWindowMessageW", uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	tray.icon = icon
	if tray.icon == 0 {
		tray.icon = win("LoadIconW", 0, 32512)
	}
	syncTray()
	sessions.NewProc("WTSRegisterSessionNotification").Call(ui.window, 0)
}
func showPanel() {
	returnLocal()
	win("ShowWindow", ui.window, 9)
	win("SetForegroundWindow", ui.window)
}
func removeTray() {
	if tray.closing {
		return
	}
	tray.closing = true
	if tray.added {
		notify(nimDelete, "")
		tray.added = false
	}
	sessions.NewProc("WTSUnRegisterSessionNotification").Call(ui.window)
}
func exitFlow() {
	if tray.closing {
		return
	}
	removeTray()
	win("KillTimer", ui.window, 1)
	ui.serial++
	ui.scan++
	if ui.stopDial != nil {
		ui.stopDial()
	}
	disconnect("已停止")
	win("DestroyWindow", ui.window)
}
func trayMenu() {
	if ui.menuOpen {
		return
	}
	returnLocal()
	ui.menuOpen = true
	defer func() { ui.menuOpen = false }()
	menu := win("CreatePopupMenu")
	if menu == 0 {
		return
	}
	defer win("DestroyMenu", menu)
	add := func(id uintptr, s string) { win("AppendMenuW", menu, 0, id, uintptr(unsafe.Pointer(wide(s)))) }
	add(trayOpen, "打开 TwinFlow")
	add(trayUpdate, "检查更新…")
	if ui.Trusted && !ui.Manual && ui.Pin == "" {
		switch {
		case ui.Connected:
			add(trayPause, "断开并暂停重连")
		case ui.Paused:
			add(trayResume, "恢复自动连接")
		default:
			add(trayPause, "暂停自动连接")
		}
	}
	win("AppendMenuW", menu, 0x800, 0, 0)
	add(trayExit, "退出 TwinFlow")
	var pt point
	win("GetCursorPos", uintptr(unsafe.Pointer(&pt)))
	win("SetForegroundWindow", ui.window)
	id := win("TrackPopupMenu", menu, 0x102, uintptr(pt.x), uintptr(pt.y), 0, ui.window, 0)
	win("PostMessageW", ui.window, 0, 0, 0)
	switch id {
	case trayUpdate:
		checkUpdates(true)
	case trayOpen:
		showPanel()
	case trayPause:
		if !ui.Trusted || ui.Manual || ui.Pin != "" || ui.Paused {
			return
		}
		if ui.Connected || ui.Waiting {
			invoke(primaryID)
		} else {
			ui.Paused = true
			ui.Status = "已暂停自动重连。点击连接即可恢复。"
			redraw()
		}
	case trayResume:
		if ui.Paused && ui.Trusted && !ui.Manual && !ui.Waiting {
			ui.Paused = false
			ui.Status = ""
			redraw()
			scan()
		}
	case trayExit:
		exitFlow()
	}
}

func trayEvent(w, l uintptr) {
	if !tray.added || tray.closing {
		return
	}
	switch trayGesture(tray.modern, w, l) {
	case trayShow:
		showPanel()
	case trayPopup:
		trayMenu()
	}
}
