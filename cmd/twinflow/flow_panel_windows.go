//go:build flow

package main

import (
	"context"
	"fmt"
	"image"
	"net"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	linkTimer      = 3
	wmUI           = 0x8010
	wmRefreshPanel = 0x8011
)

type controls struct {
	panelState
	sizeEdits                               [2]uintptr
	window, instance, address, brush, hover uintptr
	fonts                                   map[[2]int]uintptr
	buttons                                 map[int]uintptr
	dpi                                     int
	panel                                   *scene
	panelDirty, planDirty, refreshQueued    bool
	scanRunning, linkRunning                bool
	drag                                    *layoutDrag
	devices                                 []nearby
	selectedIP                              string
	rec                                     bond
	scan                                    int
	confirm                                 chan bool
	locked, sleeping, menuOpen              bool
	inactive, displayDark                   bool
	displayWatch                            uintptr
}

var queue = make(chan func(), 32)

func dispatch(window uintptr, f func()) {
	queue <- f
	win("PostMessageW", window, wmUI, 0, 0)
}

var ui controls

func wide(s string) *uint16     { p, _ := syscall.UTF16PtrFromString(s); return p }
func label(h uintptr, s string) { win("SetWindowTextW", h, uintptr(unsafe.Pointer(wide(s)))) }
func readText(h uintptr) string {
	var b [128]uint16
	win("GetWindowTextW", h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return syscall.UTF16ToString(b[:])
}
func init() {
	route = &remoteRoute{start: startRoute, stop: stopRoute, valid: validRoute, paint: paintRoute,
		anchor: routeAnchor, panelKeys: panelKeys, rawKey: panelRawKey,
		side: func() edgeSide { return ui.Side },
		blocked: func(dx, dy int, flags uint16, extra uint32) bool {
			return blockLocalCrossing(dx, dy, flags, extra) || ui.menuOpen || ui.drag != nil || ui.Calibrating
		},
		cross: func(armed *bool, x, y, dx, dy int) (int, bool) {
			// The display snapshot is invalidated by WM_DISPLAYCHANGE.
			// Old sessions without a layout still query the primary monitor.
			r := connected.here.primary()
			w, h := r.Dx(), r.Dy()
			if !connected.seamless || w < 2 || h < 2 {
				w, h = monitorSize()
			}
			return connected.crossing(armed, x, y, dx, dy, w, h)
		},
		send: func(p frame) {
			if connected != nil {
				connected.local(p)
			}
		},
	}
	panelRun = runPanel
	panelFailure = func(e error) {
		win("MessageBoxW", 0, uintptr(unsafe.Pointer(wide("无法打开 TwinFlow 窗口。\n"+e.Error()))), uintptr(unsafe.Pointer(wide("TwinFlow"))), 0x10)
	}
	panelLost = func() {
		disconnect("已恢复本机控制，正在等待对方重新连接。")
		scan()
	}
}
func load() {
	ui.PhysicalOnly = physicalOnly()
	ui.GameMode = options().GameMode
	rec, e := loadBond()
	ui.Blocked = e != nil
	ui.rec = rec
	ui.Trusted = len(rec.Key) > 0
	ui.AllowWake = rec.AllowWake
	ui.Name = rec.Name
	ui.IP = rec.Address
	ui.Side = rec.Side
	if !ui.Side.valid() {
		ui.Side = leftEdge
	}
	ui.Listener = listenHere(rec, windowsOS, "") && ui.Trusted
	ui.MyIP = ""
	if nets := targets(); len(nets) != 0 {
		ui.MyIP = nets[0].IP.String()
	}
	if e != nil {
		ui.Status = "无法读取已保存的设备，请取消配对后重试。"
	}
}
func scan() {
	if ui.Scanning || ui.Waiting || ui.Connected || ui.Manual || ui.Blocked || ui.sleeping || ui.locked || ui.inactive || tray.closing {
		return
	}
	if network == nil && !ui.Paused {
		watchWindows("")
	}
	if ui.Trusted {
		return
	}
	ui.Scanning = true
	ui.scan++
	token, window, rec := ui.scan, ui.window, ui.rec
	redraw()
	go func() {
		devices := discover(context.Background(), rec)
		dispatch(window, func() {
			if token != ui.scan {
				return
			}
			ui.Scanning = false
			if ui.Waiting || ui.Connected || ui.Manual || ui.sleeping || ui.locked {
				return
			}
			ui.devices = devices
			ui.Count = len(devices)
			if !ui.Trusted {
				ui.Name = ""
				ui.IP = ""
			}
			if len(devices) > 0 {
				index := 0
				for i, d := range devices {
					if d.Address == ui.selectedIP {
						index = i
					}
				}
				ui.Name = devices[index].Name
				ui.IP = devices[index].Address
			}
			redraw()
		})
	}()
}

func connect() {
	if ui.Waiting || ui.Connected || ui.Blocked || ui.locked || ui.inactive || ui.sleeping || tray.closing {
		return
	}
	addr := ui.IP
	if ui.Manual {
		addr = strings.TrimSpace(readText(ui.address))
	}
	if !lan(net.ParseIP(addr)) {
		ui.Status = "请输入对方电脑的局域网 IPv4 地址。"
		redraw()
		return
	}
	ui.scan++
	ui.Scanning = false
	ui.Waiting = true
	ui.Paused = false
	ui.Status = "正在连接对方…"
	if ui.Listener {
		ui.Status = "正在等待已配对的电脑连接…"
		addr = ""
	}
	watchWindows(addr)
	redraw()
}

func stopInputMonitor() {
	monitoring = false
	armed = false
	devices := [2]device{{1, 2, 1, 0}, {1, 6, 1, 0}}
	win("RegisterRawInputDevices", uintptr(unsafe.Pointer(&devices)), 2, unsafe.Sizeof(devices[0]))
}

func updateLinkTimer(visible bool) {
	needed := ui.Connected && (ui.GameMode || (visible && !ui.PeerLocked))
	if needed == ui.linkRunning {
		return
	}
	if needed {
		ui.linkRunning = win("SetTimer", ui.window, linkTimer, 1000, 0) != 0
	} else {
		win("KillTimer", ui.window, linkTimer)
		ui.linkRunning = false
	}
}

// Reconnection of an approved peer belongs to peerRun. A healthy tray
// needs a scan timer only for initial discovery or a stopped worker.
func updateScanTimer() {
	needed := !tray.closing && !ui.locked && !ui.sleeping && !ui.inactive &&
		(!tray.added || (!ui.Connected && !ui.Paused && !ui.Blocked && (!ui.Trusted || network == nil)))
	if needed == ui.scanRunning {
		return
	}
	if needed {
		ui.scanRunning = win("SetTimer", ui.window, 1, 6000, 0) != 0
	} else {
		win("KillTimer", ui.window, 1)
		ui.scanRunning = false
	}
}

func watchWindows(addr string) {
	window := ui.window
	dispatchUI := func(f func()) { dispatch(window, f) }
	ask := func(ctx context.Context, name, pin string) bool {
		choice := make(chan bool, 1)
		dispatchUI(func() {
			if ctx.Err() != nil {
				return
			}
			ui.scan++
			ui.Scanning = false
			ui.Waiting = true
			ui.confirm = choice
			ui.Pin = pin
			ui.Name = name
			ui.Manual = false
			ui.Status = "数字一致再确认。确认后，两台电脑可以互相控制键盘和鼠标。"
			redraw()
			if win("IsWindowVisible", ui.window) == 0 {
				win("ShowWindow", ui.window, 4)
			}
		})
		select {
		case ok := <-choice:
			return ok
		case <-ctx.Done():
			return false
		}
	}
	startNetwork(peerUI{
		platform: windowsOS, enqueue: dispatchUI, ask: ask,
		lightDisplay: lightLockedDisplay,
		status: func(b bond, msg string, finished bool) {
			ui.confirm = nil
			ui.Pin = ""
			ui.Waiting = false
			load()
			if finished {
				stopNetwork()
				ui.Paused = ui.Trusted
			}
			if !ui.Blocked {
				ui.Status = msg
			}
			redraw()
		},
		online: func(b bond, d *duplex) desktop {
			if !register(false) {
				ui.Status = "无法监听屏幕边缘。"
				redraw()
				return nil
			}
			generation++
			ui.confirm = nil
			ui.Pin = ""
			ui.Waiting = false
			ui.scan++
			ui.Scanning = false
			ui.Connected = true
			ui.PeerLocked = false
			ui.LockInput, ui.LockDeclined = false, false
			updateScanTimer()
			ui.AllowWake = connected.wakeAllowed()
			ui.Adapter = connected.adapter
			updateLinkTimer(win("IsWindowVisible", ui.window) != 0)
			ui.Manual = false
			ui.Paused = false
			ui.rec = b
			ui.Name = b.Name
			ui.IP = b.Address
			ui.Peer = d.peer
			ui.Trusted = true
			ui.Listener = d.server
			return &winScreen{}
		},
		offline: func() {
			generation++
			stopInputMonitor()
			endDrag(false)
			ui.Calibrating = false
			ui.Plan = arrangement{}
			ui.Connected = false
			ui.PeerLocked = false
			ui.LockInput, ui.LockDeclined = false, false
			ui.Adapter = ""
			updateLinkTimer(false)
			ui.Receiving = false
			ui.Crossing = crossingEnabled
			ui.Clip = clipUnavailable
			ui.Status = "已恢复本机控制，等待对方重新连接。"
			redraw()
		},
		clip: func(v clipView) {
			before := ui.Clip
			ui.Clip = v
			if before == v {
				return
			}
			if before.checked() && v.checked() && ui.panel != nil {
				updateCaption(ui.panel.clipWord, v.message())
				return
			}
			redraw()
		},
	}, addr)
}

func disconnect(msg string) {
	stopNetwork()
	ui.Waiting = false
	ui.confirm = nil
	ui.Pin = ""
	ui.Status = msg
	redraw()
}
func choose() {
	menu := win("CreatePopupMenu")
	defer win("DestroyMenu", menu)
	for i, d := range ui.devices {
		win("AppendMenuW", menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(wide(d.Name+"   "+d.Address))))
	}
	pt := point{int32(px(90)), int32(px(350))}
	win("ClientToScreen", ui.window, uintptr(unsafe.Pointer(&pt)))
	list := ui.devices
	i := win("TrackPopupMenu", menu, 0x100, uintptr(pt.x), uintptr(pt.y), 0, ui.window, 0)
	if i > 0 && i <= uintptr(len(list)) {
		d := list[i-1]
		ui.IP = d.Address
		ui.Name = d.Name
		ui.selectedIP = d.Address
		redraw()
	}
}
func updateSizePreview() {
	if !ui.Calibrating || connected == nil {
		return
	}
	sizes, valid := parseCalibration(readText(ui.sizeEdits[0]), readText(ui.sizeEdits[1]))
	ui.InvalidSize = !valid
	if valid {
		if ui.Plan.sizes != sizes {
			ui.Plan.pin = image.Point{}
		}
		ui.Plan.sizes = sizes
	}
	redraw()
}

func editSize(id int) {
	if connected == nil || active || ui.Receiving || ui.PeerLocked || !connected.calibratable || !connected.ready() {
		return
	}
	switch id {
	case sizeID:
		for i, v := range []int{connected.sizes.Local, connected.sizes.Peer} {
			label(ui.sizeEdits[i], diagonalText(v))
		}
		ui.Calibrating, ui.InvalidSize = true, false
		redraw()
		win("SetFocus", ui.sizeEdits[0])
		win("SendMessageW", ui.sizeEdits[0], 0xb1, 0, ^uintptr(0))
	case autoSizeID:
		for _, h := range ui.sizeEdits {
			label(h, "")
		}
		updateSizePreview()
	case cancelSizeID, saveSizeID:
		if !ui.Calibrating || (id == saveSizeID && ui.InvalidSize) {
			return
		}
		proposal := ui.Plan.alignment
		ui.Calibrating = false
		ui.Plan = connected.arrangement
		if id == saveSizeID && proposal != ui.Plan.alignment {
			chooseLayout(proposal)
		}
		redraw()
		win("SetFocus", ui.buttons[sizeID])
	}
}

func invoke(id int) {
	if ui.locked || ui.inactive || ui.sleeping {
		return
	}
	if ui.confirm != nil {
		if id != primaryID && id != manualID {
			return
		}
		ui.confirm <- id == primaryID
		ui.confirm = nil
		ui.Pin = ""
		ui.Status = "正在等待对方确认…"
		redraw()
		return
	}
	switch id {
	case sizeID, autoSizeID, cancelSizeID, saveSizeID:
		editSize(id)
		return
	case primaryID:
		if ui.Waiting {
			stopNetwork()
			ui.Waiting = false
			ui.Status = "已取消连接，点击连接可继续。"
			load()
			ui.Paused = ui.Trusted
			if !ui.Trusted && !ui.Manual {
				scan()
			}
		} else if ui.Connected {
			ui.Paused = true
			disconnect("已暂停自动重连。点击连接即可恢复。")
		} else {
			connect()
		}
	case manualID:
		ui.Manual = !ui.Manual
		ui.scan++
		ui.Scanning = false
		if ui.Manual {
			ui.Paused = true
			stopNetwork()
			ui.Status = "请输入对方电脑显示的局域网 IPv4。"
			redraw()
			win("SetFocus", ui.address)
			return
		}
		ui.Paused = false
		ui.Status = ""
		scan()
	case scanID:
		ui.Status = ""
		scan()
	case chooseID:
		choose()
	case nicID:
		if active || ui.Receiving || ui.Waiting || ui.Calibrating {
			return
		}
		if setPhysicalOnly(!ui.PhysicalOnly) != nil {
			ui.Status = "无法保存网卡设置。"
			break
		}
		refreshAdapter()
	case clipID:
		if ui.Connected && ui.Clip.clickable() {
			toggleClip()
			ui.Clip = clipRetry
		}
	case wakeID:
		if !ui.Trusted || ui.Blocked || ui.Pin != "" {
			return
		}
		if setAllowWake(!ui.AllowWake) != nil {
			ui.Status = "无法保存唤醒设置，请检查配对状态。"
			break
		}
		ui.AllowWake = !ui.AllowWake
		ui.rec.AllowWake = ui.AllowWake
	case gameID:
		if setGameMode(!ui.GameMode) != nil {
			ui.Status = "无法保存游戏模式。"
			break
		}
		ui.GameMode = !ui.GameMode
		updateLinkTimer(win("IsWindowVisible", ui.window) != 0)
	case gameListID:
		manageGames()
	case leftID, rightID, topID, bottomID:
		if ui.Connected && !active && !ui.Receiving {
			chooseSide(edgeSide(id - leftID + 1))
		}
	case forgetID:
		wasPaused := ui.Paused
		ui.Paused = true
		ui.scan++
		ui.Scanning = false
		if win("MessageBoxW", ui.window, uintptr(unsafe.Pointer(wide("断开连接并移除本机配对记录？重新配对前，请在对方也取消配对。"))), uintptr(unsafe.Pointer(wide("取消配对"))), 0x124) != 6 {
			ui.Paused = wasPaused
			redraw()
			return
		}
		ui.scan++
		ui.Scanning = false
		ui.Paused = true
		disconnect("已断开")
		if storeBond(context.Background(), bond{}) != nil {
			ui.Status = "移除配对记录失败。"
			break
		}
		ui.Manual = false
		ui.Paused = false
		ui.Clip = clipUnavailable
		ui.Status = "已取消配对。请在对方也取消配对。"
		load()
		scan()
	}
	redraw()
}

// Never keep remote control across a lock, user switch or suspend. Network
// recovery is independent of whether the settings window is visible.
func sessionChanged() {
	defer updateScanTimer()
	if ui.sleeping || ui.locked || ui.inactive {
		ui.scan++
		ui.Scanning = false
		if ui.locked && !ui.sleeping && !ui.inactive && ui.displayWatch != 0 &&
			((network != nil && network.parked.Load()) || parkForWake()) {
			ui.Status = "本机已锁屏，解锁后恢复共享。"
			redraw()
			return
		}
		disconnect("已暂停，解锁或唤醒后恢复。")
		return
	}
	stopParkedWake()
	if !ui.Paused {
		scan()
	}
}

func dragPoint(l uintptr) (float64, float64) {
	k := 96. / float64(ui.dpi)
	return float64(int16(l)) * k, float64(int16(l>>16)) * k
}
func updateDrag(l uintptr) {
	if ui.drag == nil {
		return
	}
	x, y := dragPoint(l)
	plan := ui.drag.moved(panelDiagram, x, y)
	if plan != ui.Plan {
		sideChanged := ui.Side != plan.side
		ui.Plan, ui.Side = plan, plan.side
		// Mouse reports can arrive faster than a window can present.
		// Keep the latest geometry and rasterize it once at WM_PAINT.
		if !ui.planDirty {
			ui.planDirty = true
			invalid(ui.window)
		}
		if sideChanged {
			for i := leftID; i <= bottomID; i++ {
				invalid(ui.buttons[i])
			}
		}
	}
}
func endDrag(apply bool) {
	if ui.drag == nil {
		return
	}
	proposal := ui.Plan
	ui.drag = nil
	if win("GetCapture") == ui.window {
		win("ReleaseCapture")
	}
	if connected != nil {
		ui.Plan = connected.arrangement
		ui.Side = ui.Plan.side
		if apply && proposal.ready() && proposal != ui.Plan {
			chooseLayout(proposal.alignment)
		}
	}
	redraw()
}

func queuePanelRefresh() {
	if !ui.refreshQueued {
		ui.refreshQueued = win("PostMessageW", ui.window, wmRefreshPanel, 0, 0) != 0
	}
}
func panelProc(h, id, w, l uintptr) uintptr {
	if taskbarCreated != 0 && id == taskbarCreated {
		tray.added = false
		syncTray()
		return 0
	}
	switch id {
	case 0x201: // WM_LBUTTONDOWN
		if ui.Connected && !active && !ui.Receiving && !ui.PeerLocked && !ui.Calibrating && ui.drag == nil {
			x, y := dragPoint(l)
			if ui.drag = beginDrag(ui.Plan, panelDiagram, x, y); ui.drag != nil {
				win("SetCapture", h)
				if win("GetCapture") != h {
					ui.drag = nil
				}
				return 0
			}
		}
	case 0x200: // WM_MOUSEMOVE
		if ui.drag != nil {
			updateDrag(l)
			return 0
		}
	case 0x202: // WM_LBUTTONUP
		if ui.drag != nil {
			updateDrag(l)
			endDrag(true)
			return 0
		}
	case 0x215, 0x1f: // WM_CAPTURECHANGED, WM_CANCELMODE
		endDrag(false)
	case 0x100:
		if w == 0x1b && ui.drag != nil {
			endDrag(false)
			return 0
		}
	case wmRefreshPanel:
		if ui.refreshQueued {
			redraw()
		}
		return 0
	case wmTray:
		trayEvent(w, l)
		return 0
	case wmTrayRefresh:
		syncTray()
		return 0
	case 0x18: // WM_SHOWWINDOW
		if ui.window == h {
			updateLinkTimer(w != 0)
			if w != 0 && ui.panelDirty {
				renderPanel()
			}
		}
	case 5: // WM_SIZE, including taskbar-initiated minimization
		if w == 1 && tray.added {
			win("ShowWindow", h, 0)
			return 0
		}
		if ui.window == h && w != 1 && win("IsWindowVisible", h) != 0 {
			updateLinkTimer(true)
		}
	case 0x112: // WM_SYSCOMMAND
		if w&0xfff0 == 0xf020 && tray.added {
			win("ShowWindow", h, 0)
			return 0
		}
	case 0x218: // WM_POWERBROADCAST
		switch w {
		case 0x8013: // PBT_POWERSETTINGCHANGE
			displayChanged(l)
		case 4:
			ui.sleeping = true
			sessionChanged()
		case 7, 18:
			ui.sleeping = false
			sessionChanged()
		}
		return 1
	case 0x2b1: // WM_WTSSESSION_CHANGE
		switch w {
		case 2, 4:
			ui.inactive = true
			sessionChanged()
		case 1, 3:
			ui.inactive = false
			sessionChanged()
		case 7:
			ui.locked = true
			sessionChanged()
		case 8:
			ui.locked = false
			sessionChanged()
		}
		return 0
	case 0x16: // WM_ENDSESSION
		if w != 0 {
			exitFlow()
		}
		return 0
	case 0x111:
		if w>>16 == 0x300 && l != 0 && (l == ui.sizeEdits[0] || l == ui.sizeEdits[1]) {
			updateSizePreview()
			return 0
		}
		if ui.panel != nil && w>>16 == 0 {
			for _, a := range ui.panel.Buttons {
				if a.Enabled && a.ID == int(w&0xffff) && l == ui.buttons[a.ID] {
					invoke(a.ID)
					break
				}
			}
		}
		return 0
	case 0x031D: // WM_CLIPBOARDUPDATE
		signalClipboard()
		return 0
	case wmGameChanged:
		refreshGame()
		return 0
	case wmUI:
		select {
		case f := <-queue:
			f()
		default:
		}
		return 0
	case 0x7e: // WM_DISPLAYCHANGE: keep coordinates and the confinement box consistent.
		if ui.Connected {
			disconnect("显示器排列已更改，正在重连…")
			scan()
		}
		return 0
	case 0x113:
		if w == repeatTimer && connected != nil && connected.receiving {
			if s, ok := connected.screen.(*winScreen); ok {
				now := time.Now()
				// A stale or early WM_TIMER must not leave the initial
				// repeat delay running for a second full period.
				if !s.repeatDue.IsZero() && now.Before(s.repeatDue) {
					win("KillTimer", h, repeatTimer)
					s.repeatDue = time.Time{}
				}
				if !s.kb.tick(now) || s.scheduleRepeat(now) != nil {
					connected.cancel()
				}
			}
			return 0
		}
		if w == linkTimer {
			refreshGame()
			if !active && connected != nil && ui.Connected && win("IsWindowVisible", ui.window) != 0 {
				if label := linkSummary(); ui.Adapter != label {
					ui.Adapter = label
					if ui.panel != nil {
						updateCaption(ui.panel.adapterWord, "本机网卡   "+label)
					}
				}
			}
			return 0
		}
		if w != 1 {
			return 0
		}
		if !tray.added {
			syncTray()
		}
		if !ui.Paused {
			scan()
		}
		return 0
	case 0x14:
		return 1
	case 0x0f:
		if ui.panelDirty && win("IsWindowVisible", h) != 0 {
			renderPanel()
		} else if ui.planDirty && ui.panel != nil {
			ui.planDirty = false
			ui.panel.layout(ui.panelState, ui.dpi)
		}
		var ps paintInfo
		dc := win("BeginPaint", h, uintptr(unsafe.Pointer(&ps)))
		if ui.panel != nil {
			paint(dc, ui.panel)
		}
		win("EndPaint", h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case 0x2b:
		if ui.panel != nil && l != 0 {
			var d drawItem
			moveBytes.Call(uintptr(unsafe.Pointer(&d)), l, unsafe.Sizeof(d))
			for _, a := range ui.panel.Buttons {
				if a.ID == int(d.id) && ui.buttons[a.ID] == d.window {
					paint(d.dc, button(ui.panelState, a, ui.dpi, ui.hover == d.window, d.state&1 != 0, d.state&16 != 0))
					return 1
				}
			}
		}
	case 0x133, 0x138:
		p := colors(ui.Dark)
		gdi("SetTextColor", w, colorRef(p.ink))
		gdi("SetBkColor", w, colorRef(p.card))
		return ui.brush
	case 0x20:
		if w == h && l&0xffff == 1 && ui.Connected && !ui.Receiving && !ui.PeerLocked && !ui.Calibrating && ui.Plan.ready() {
			var pt point
			win("GetCursorPos", uintptr(unsafe.Pointer(&pt)))
			win("ScreenToClient", h, uintptr(unsafe.Pointer(&pt)))
			scale := 96. / float64(ui.dpi)
			if ui.drag != nil || beginDrag(ui.Plan, panelDiagram, float64(pt.x)*scale, float64(pt.y)*scale) != nil {
				win("SetCursor", win("LoadCursorW", 0, 32646))
				return 1
			}
		}
		if ui.hover != w {
			prev := ui.hover
			ui.hover = w
			for _, b := range ui.buttons {
				if b == prev || b == w {
					invalid(b)
				}
			}
		}
	case 0x1a, 0x31a:
		if ui.panel != nil {
			theme()
			redraw()
		}
	case 16:
		if tray.added {
			win("ShowWindow", h, 0)
		} else {
			exitFlow()
		}
		return 0
	case 2:
		removeTray()
		win("PostQuitMessage", 0)
		return 0
	}
	return win("DefWindowProcW", h, id, w, l)
}
func runPanel(inst uintptr) error {
	awaitUpdateExit()
	name := wide("TwinFlowSettings")
	if prev := win("FindWindowW", uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(wide("TwinFlow")))); prev != 0 {
		win("ShowWindowAsync", prev, 9)
		win("SetForegroundWindow", prev)
		return nil
	}
	ui.instance = inst
	ui.dpi = int(win("GetDpiForSystem"))
	if ui.dpi < 96 {
		ui.dpi = 96
	}
	work := rect{r: int32(win("GetSystemMetrics", 0)), b: int32(height)}
	win("SystemParametersInfoW", 0x30, 0, uintptr(unsafe.Pointer(&work)), 0)
	chrome := rect{}
	const style = 0x02ca0000
	win("AdjustWindowRectEx", uintptr(unsafe.Pointer(&chrome)), style, 0, 0)
	ui.dpi = fitDPI(ui.dpi, int(work.r-work.l-chrome.r+chrome.l), int(work.b-work.t-chrome.b+chrome.t))
	ui.fonts = map[[2]int]uintptr{}
	ui.buttons = map[int]uintptr{}
	cls := windowClass{callback: syscall.NewCallback(panelProc), name: name, instance: inst, brush: 16, cursor: win("LoadCursorW", 0, 32512), icon: win("LoadIconW", inst, 1)}
	if win("RegisterClassW", uintptr(unsafe.Pointer(&cls))) == 0 {
		return fmt.Errorf("RegisterClassW")
	}

	box := rect{0, 0, int32(px(panelWidth)), int32(px(panelHeight))}
	win("AdjustWindowRectEx", uintptr(unsafe.Pointer(&box)), style, 0, 0)
	w, h := uintptr(box.r-box.l), uintptr(box.b-box.t)
	x := int(work.l) + max(0, (int(work.r-work.l)-int(w))/2)
	y := int(work.t) + max(0, (int(work.b-work.t)-int(h))/2)
	ui.window = win("CreateWindowExW", 0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(wide("TwinFlow"))), style, uintptr(x), uintptr(y), w, h, 0, 0, inst, 0)
	if ui.window == 0 {
		return fmt.Errorf("CreateWindowExW")
	}
	theme()
	ui.address = win("CreateWindowExW", 0, uintptr(unsafe.Pointer(wide("EDIT"))), 0, 0x40010080, px(138), px(316), px(262), px(23), ui.window, 1100, inst, 0)
	win("SendMessageW", ui.address, 0x30, font(15, 400), 1)
	win("SendMessageW", ui.address, 0xc5, 32, 0)
	for i, r := range sizeFields {
		h := win("CreateWindowExW", 0, uintptr(unsafe.Pointer(wide("EDIT"))), 0, 0x40010081, px(r.X+4), px(r.Y+6), px(r.W-8), px(20), ui.window, uintptr(1101+i), inst, 0)
		if h == 0 {
			return fmt.Errorf("无法创建屏幕尺寸输入框")
		}
		ui.sizeEdits[i] = h
		win("SendMessageW", h, 0x30, font(14, 400), 1)
		win("SendMessageW", h, 0xc5, 12, 0)
	}
	load()
	redraw()
	if ui.address == 0 || ui.buttons[primaryID] == 0 {
		return fmt.Errorf("无法创建连接控件")
	}
	initTray(cls.icon)
	cleanAfterLaunch()
	if win("AddClipboardFormatListener", ui.window) != 0 {
		clipboardListener.Store(true)
	}
	checkUpdates(false)
	defer removeTray()
	scan()
	updateScanTimer()
	win("ShowWindow", ui.window, 5)
	win("UpdateWindow", ui.window)
	win("SetFocus", ui.window)
	var msg message
	for {
		result, _, _ := syscall.SyscallN(getMessage.Addr(), uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(result) <= 0 {
			break
		}
		// Never let the settings dialog interpret a remote key as a local
		// button shortcut or text edit (including pending WM_CHAR events).
		if active && panelKeys() && msg.id >= 0x100 && msg.id <= 0x109 &&
			(msg.wnd == ui.window || win("IsChild", ui.window, msg.wnd) != 0) {
			continue
		}
		if ui.Calibrating && msg.id == 0x100 && (msg.wnd == ui.sizeEdits[0] || msg.wnd == ui.sizeEdits[1]) {
			if msg.w == 13 {
				editSize(saveSizeID)
				continue
			}
			if msg.w == 0x1b {
				editSize(cancelSizeID)
				continue
			}
		}
		if msg.wnd == ui.address && msg.id == 0x100 && msg.w == 13 {
			connect()
			continue
		}
		if msg.wnd != hwnd && msg.id >= 0x100 && msg.id <= 0x109 && win("IsWindowVisible", ui.window) != 0 && win("IsDialogMessageW", ui.window, uintptr(unsafe.Pointer(&msg))) != 0 {
			continue
		}
		if msg.id >= 0x100 && msg.id <= 0x109 {
			win("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		}
		syscall.SyscallN(dispatchMessage.Addr(), uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}

func refreshAdapter() {
	ui.scan++
	ui.Scanning = false
	ui.devices = nil
	ui.Count = 0
	ui.selectedIP = ""
	disconnect("网卡设置已更新。")
	load()
	if !ui.Paused && !ui.Manual {
		scan()
	}
}
