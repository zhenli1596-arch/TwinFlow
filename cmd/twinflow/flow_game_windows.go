//go:build flow

package main

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const (
	wmGameChanged  = 0x8014
	addGameCommand = 0x5000
)

var (
	notificationState = syscall.NewLazyDLL("shell32.dll").NewProc("SHQueryUserNotificationState")
	commonDialogs     = syscall.NewLazyDLL("comdlg32.dll")
	foregroundChanged = syscall.NewCallback(func(hook, event, window, object, child, thread, stamp uintptr) uintptr {
		// WINEVENT_OUTOFCONTEXT. Serialize all state changes on the panel
		// thread, outside the WinEvent callback.
		win("PostMessageW", ui.window, wmGameChanged, 0, 0)
		return 0
	})
)

func foregroundCoversMonitor(h uintptr) bool {
	var info struct {
		size          uint32
		monitor, work rect
		flags         uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	var client rect
	var origin point
	display := win("MonitorFromWindow", h, 2)
	if display == 0 || win("IsIconic", h) != 0 || win("IsWindowVisible", h) == 0 ||
		win("GetMonitorInfoW", display, uintptr(unsafe.Pointer(&info))) == 0 ||
		win("GetClientRect", h, uintptr(unsafe.Pointer(&client))) == 0 ||
		win("ClientToScreen", h, uintptr(unsafe.Pointer(&origin))) == 0 {
		return false
	}
	r := info.monitor
	return coversMonitor(image.Rect(int(origin.x), int(origin.y), int(origin.x+client.r), int(origin.y+client.b)),
		image.Rect(int(r.l), int(r.t), int(r.r), int(r.b)))
}

func programPath(pid uint32) string {
	// PROCESS_QUERY_LIMITED_INFORMATION. Never read process memory.
	handle := mem("OpenProcess", 0x1000, 0, uintptr(pid))
	if handle == 0 {
		return ""
	}
	defer mem("CloseHandle", handle)
	b := make([]uint16, 32768)
	n := uint32(len(b))
	ok, _, _ := kernel.NewProc("QueryFullProcessImageNameW").Call(handle, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)))
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(b[:n])
}

func gameEngine(name string) bool {
	if name == "" || strings.HasPrefix(name, `\\`) {
		return false
	}
	// Unity players outside known game libraries. Inspect only fixed
	// siblings of the foreground executable, never enumerate a directory.
	dir := filepath.Dir(name)
	if _, e := os.Stat(filepath.Join(dir, "UnityPlayer.dll")); e != nil {
		return false
	}
	info, e := os.Stat(strings.TrimSuffix(name, filepath.Ext(name)) + "_Data")
	return e == nil && info.IsDir()
}

func newGameWatch(games []string) gameWatch {
	const foreground = 3 // EVENT_SYSTEM_FOREGROUND
	hook := win("SetWinEventHook", foreground, foreground, 0, foregroundChanged, 0, 0, 0)
	// Keep the existing UI timer available for resizes in the same window,
	// including when the peer is at its lock screen.
	win("SetTimer", ui.window, linkTimer, 1000, 0)
	var last uintptr
	var pid uint32
	var candidate bool
	var app string
	return gameWatch{close: func() {
		if hook != 0 {
			win("UnhookWinEvent", hook)
		}
		if ui.PeerLocked {
			win("KillTimer", ui.window, linkTimer)
		}
	}, probe: func() bool {
		h := win("GetForegroundWindow")
		if h == 0 || h == ui.window || h == hwnd || !foregroundCoversMonitor(h) {
			last = 0
			return false
		}
		var current uint32
		if win("GetWindowThreadProcessId", h, uintptr(unsafe.Pointer(&current))) == 0 {
			return false
		}
		if last != h || pid != current || app == "" {
			pid, last = current, h
			app = programPath(pid)
			candidate = gameCandidate(app, games, false) || gameCandidate(app, nil, gameEngine(app))
		}
		if candidate {
			return true
		}
		// Exclusive Direct3D can start after the window becomes foreground.
		// Do not infer a game from QUNS_BUSY (also reported by browsers).
		var state uint32
		hr, _, _ := notificationState.Call(uintptr(unsafe.Pointer(&state)))
		return hr == 0 && state == 3 && (app == "" || gameCandidate(app, nil, true))
	}}
}

func chooseGameProgram() (string, error) {
	// OPENFILENAMEW with a double-NUL-terminated filter. The dialog never
	// launches the selected file or changes the process working directory.
	filter := utf16.Encode([]rune("游戏程序 (*.exe)\x00*.exe\x00\x00"))
	file := make([]uint16, 32768)
	var dialog struct {
		size                           uint32
		owner, instance                uintptr
		filter, custom                 *uint16
		maxCustom, index               uint32
		file                           *uint16
		maxFile                        uint32
		fileTitle                      *uint16
		maxTitle                       uint32
		dir, title                     *uint16
		flags                          uint32
		offset, extension              uint16
		defaultExt                     *uint16
		data, hook, template, reserved uintptr
		reservedWord, flagsEx          uint32
	}
	dialog.size = uint32(unsafe.Sizeof(dialog))
	dialog.owner = ui.window
	dialog.filter = &filter[0]
	dialog.index = 1
	dialog.file = &file[0]
	dialog.maxFile = uint32(len(file))
	dialog.title = wide("指定游戏 · 选择游戏本身的程序")
	dialog.flags = 0x02000000 | 0x80000 | 0x1000 | 0x800 | 0x08 | 0x04 // Also omit the selection from Recent Items.
	ok, _, _ := commonDialogs.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&dialog)))
	if ok == 0 {
		if code, _, _ := commonDialogs.NewProc("CommDlgExtendedError").Call(); code != 0 {
			return "", syscall.Errno(code)
		}
		return "", nil
	}
	name := syscall.UTF16ToString(file)
	if !strings.EqualFold(filepath.Ext(name), ".exe") {
		return "", syscall.EINVAL
	}
	return name, nil
}

func fillGameMenu(menu uintptr, games []string) {
	win("AppendMenuW", menu, 0, addGameCommand, uintptr(unsafe.Pointer(wide("添加游戏…"))))
	win("AppendMenuW", menu, 0x800, 0, 0)
	label := "已指定的游戏"
	if len(games) == 0 {
		label = "自动识别已知游戏，可手动补充"
	}
	win("AppendMenuW", menu, 1, 0, uintptr(unsafe.Pointer(wide(label))))
	for idx, app := range games {
		title := "移除 " + strings.ReplaceAll(filepath.Base(app), "&", "&&")
		win("AppendMenuW", menu, 0, uintptr(addGameCommand+1+idx), uintptr(unsafe.Pointer(wide(title))))
	}
}

func handleGameCommand(id uintptr, games []string) {
	if ui.locked || ui.inactive || ui.sleeping || tray.closing {
		return
	}
	var err error
	if id == addGameCommand {
		var name string
		name, err = chooseGameProgram()
		if err == nil && name != "" && !ui.locked && !ui.inactive && !ui.sleeping && !tray.closing {
			err = changeGame(name, true)
		}
	} else if id > addGameCommand && id-addGameCommand <= uintptr(len(games)) {
		err = changeGame(games[id-addGameCommand-1], false)
	}
	if err != nil {
		win("MessageBoxW", ui.window, uintptr(unsafe.Pointer(wide("无法更新游戏名单。请选择游戏本身的 .exe 程序。"))), uintptr(unsafe.Pointer(wide("TwinFlow"))), 0x10)
	}
}

func manageGames() {
	if ui.menuOpen || active || ui.Receiving {
		return
	}
	ui.menuOpen = true
	defer func() { ui.menuOpen = false }()
	menu := win("CreatePopupMenu")
	if menu == 0 {
		return
	}
	defer win("DestroyMenu", menu)
	games := options().Games
	fillGameMenu(menu, games)
	var r rect
	win("GetWindowRect", ui.buttons[gameListID], uintptr(unsafe.Pointer(&r)))
	id := win("TrackPopupMenu", menu, 0x102, uintptr(r.l), uintptr(r.b), 0, ui.window, 0)
	handleGameCommand(id, games)
}
