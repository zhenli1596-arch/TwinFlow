//go:build flow

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	wmTray        = 0x8012
	wmTrayRefresh = 0x8013
	trayUpdate    = 5
	trayClip      = 6
	trayFolders   = 7
	trayCrossing  = 8
	trayWake      = 9
	trayGame      = 10
	trayAdapter   = 100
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
	defer updateScanTimer()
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
	ui.displayWatch = win("RegisterPowerSettingNotification", ui.window, uintptr(unsafe.Pointer(&sessionDisplay)), 0)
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
	if ui.displayWatch != 0 {
		win("UnregisterPowerSettingNotification", ui.displayWatch)
		ui.displayWatch = 0
	}
}
func exitFlow() {
	if tray.closing {
		return
	}
	removeTray()
	win("KillTimer", ui.window, 1)
	ui.scan++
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
	if ui.Connected {
		win("AppendMenuW", menu, 1, 0, uintptr(unsafe.Pointer(wide(ui.Name+" · "+linkSummary()))))
		win("AppendMenuW", menu, 0x800, 0, 0)
	}
	add(trayOpen, "打开 TwinFlow")
	mode := crossingMode()
	switch mode {
	case pausedHere:
		add(trayCrossing, "恢复穿屏")
	case pausedThere:
		win("AppendMenuW", menu, 1, 0, uintptr(unsafe.Pointer(wide("对方已暂停穿屏"))))
	default:
		add(trayCrossing, "暂停穿屏")
	}
	if ui.Connected && ui.Clip.clickable() {
		title := "开启双向剪贴板…"
		if ui.Clip.checked() {
			title = "关闭双向剪贴板"
		} else if ui.Clip == clipWaiting {
			title = "取消剪贴板请求"
		}
		add(trayClip, title)
	}
	opt := options()
	choices := adapterChoices(opt.Interface)
	submenu := func(label string) uintptr {
		sub := win("CreatePopupMenu")
		if sub != 0 && win("AppendMenuW", menu, 0x10, sub, uintptr(unsafe.Pointer(wide(label)))) != 0 {
			return sub
		}
		if sub != 0 {
			win("DestroyMenu", sub)
		}
		return 0
	}
	choice := func(parent, id uintptr, title string, checked bool) {
		var flag uintptr
		if checked {
			flag = 8
		}
		win("AppendMenuW", parent, flag, id, uintptr(unsafe.Pointer(wide(title))))
	}
	if ui.Trusted && !ui.Blocked && ui.Pin == "" {
		choice(menu, trayWake, "允许对方唤醒本机", ui.AllowWake)
	}
	choice(menu, trayGame, "游戏模式", ui.GameMode)
	if sub := submenu("指定游戏"); sub != 0 {
		fillGameMenu(sub, opt.Games)
	}
	if sub := submenu("剪贴板传输"); sub != 0 {
		choice(sub, trayFolders, "允许发送文件夹", opt.Folders)
		win("AppendMenuW", sub, 0x800, 0, 0)
		for _, n := range []int{4, 16, 64} {
			choice(sub, uintptr(10+n), fmt.Sprintf("每批最多 %d MiB", n), opt.MiB == n)
		}
	}
	if sub := submenu("连接网卡"); sub != 0 {
		for i, c := range choices {
			choice(sub, uintptr(trayAdapter+i), c.label, c.name == opt.Interface)
		}
	}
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
	confirm := func(text string) bool {
		return win("MessageBoxW", ui.window, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("TwinFlow"))), 0x124) == 6
	}
	if id >= addGameCommand {
		handleGameCommand(id, opt.Games)
		return
	}
	if id >= trayAdapter && int(id-trayAdapter) < len(choices) {
		if active || ui.Receiving || ui.Pin != "" || ui.Calibrating {
			return
		}
		name := choices[id-trayAdapter].name
		if name == opt.Interface {
			return
		}
		if chooseAdapter(name) != nil {
			ui.Status = "网卡已不可用或无法保存。"
			showPanel()
			redraw()
			return
		}
		refreshAdapter()
		redraw()
		return
	}
	switch id {
	case trayWake:
		invoke(wakeID)
	case trayGame:
		invoke(gameID)
	case trayCrossing:
		if setCrossingPaused(mode != pausedHere) != nil {
			win("MessageBoxW", ui.window, uintptr(unsafe.Pointer(wide("无法更改穿屏设置。"))), uintptr(unsafe.Pointer(wide("TwinFlow"))), 0x10)
		}
	case trayClip:
		if ui.Clip.checked() || ui.Clip == clipWaiting || confirm("开启双向剪贴板后，新复制的文字、截图和文件可能包含密码和私人资料。继续吗？") {
			invoke(clipID)
		}
	case trayFolders, 14, 26, 74:
		if id == trayFolders {
			if !opt.Folders && !confirm("开启后，复制的整个文件夹（包括子目录和隐藏文件）将通过已开启的双向剪贴板发给对方。继续吗？") {
				return
			}
			opt.Folders = !opt.Folders
		} else {
			opt.MiB = int(id) - 10
		}
		if saveOptions(opt) != nil {
			ui.Status = "无法保存剪贴板设置。"
			showPanel()
			redraw()
		}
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
			stopNetwork()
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
