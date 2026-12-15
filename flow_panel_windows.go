//go:build flow

package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	wmUI        = 0x8010
	wmClipboard = 0x8011
)

type controls struct {
	panelState
	window, instance, address, brush, hover uintptr
	fonts                                   map[[2]int]uintptr
	buttons                                 map[int]uintptr
	dpi                                     int
	panel                                   *scene
	devices                                 []nearby
	selectedIP                              string
	rec                                     bond
	serial, scan                            int
	c                                       *tls.Conn
	cancel, stopDial                        context.CancelFunc
	confirm                                 chan bool
	clipButtons                             chan struct{}
	locked, sleeping, menuOpen              bool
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
	route = &remoteRoute{start: startRoute, stop: stopRoute, valid: validRoute, paint: paintRoute}
	panelRun = runPanel
	panelFailure = func(e error) {
		win("MessageBoxW", 0, uintptr(unsafe.Pointer(wide("无法打开 TwinFlow 窗口。\n"+e.Error()))), uintptr(unsafe.Pointer(wide("TwinFlow"))), 0x10)
	}
	panelLost = func() {
		disconnect("已恢复 Windows 控制，正在等待 Mac 重新连接。")
		scan()
	}
}
func load() {
	rec, e := loadBond()
	ui.Blocked = e != nil
	ui.rec = rec
	ui.Trusted = len(rec.Key) > 0
	ui.Name = rec.Name
	ui.IP = rec.Address
	if e != nil {
		ui.Status = "无法读取已保存的设备，请取消配对后重试。"
	}
}
func scan() {
	if ui.Scanning || ui.Waiting || ui.Connected || ui.Manual || ui.Blocked || ui.sleeping || ui.locked || tray.closing {
		return
	}
	ui.Scanning = true
	ui.scan++
	token, window, rec := ui.scan, ui.window, ui.rec
	redraw()
	go func() {
		devices := discover(rec)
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
			if ui.Trusted && !ui.Paused && ui.IP != "" {
				connect(true)
			} else {
				redraw()
			}
		})
	}()
}
func connect(auto bool) {
	if ui.Waiting || ui.Connected || ui.Blocked || ui.locked || ui.sleeping || tray.closing {
		return
	}
	addr := ui.IP
	if ui.Manual {
		addr = strings.TrimSpace(readText(ui.address))
	}
	if !lan(net.ParseIP(addr)) {
		ui.Status = "请在此输入 Mac 显示的局域网 IPv4 地址。"
		redraw()
		return
	}
	ui.scan++
	ui.Scanning = false
	ui.Waiting = true
	ui.Paused = false
	ui.Status = "正在连接 Mac…"
	if auto {
		ui.Status = "正在自动重连已配对的 Mac…"
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.stopDial = cancel
	ui.serial++
	token, window, rec := ui.serial, ui.window, ui.rec
	redraw()
	go func() {
		defer cancel()
		ask := func(ctx context.Context, name, pin string) bool {
			ch := make(chan bool, 1)
			dispatch(window, func() {
				if token != ui.serial || ctx.Err() != nil {
					return
				}
				ui.confirm = ch
				ui.Pin = pin
				ui.Name = name
				ui.IP = addr
				ui.Manual = false
				ui.Status = "仅在两端数字完全一致时确认。配对后，打开应用将自动重连。"
				redraw()
				if win("IsWindowVisible", ui.window) == 0 {
					win("ShowWindow", ui.window, 4)
				}
			})
			select {
			case ok := <-ch:
				return ok
			case <-ctx.Done():
				return false
			}
		}
		r := openSession(ctx, rec, addr, ask)
		dispatch(window, func() {
			if token != ui.serial {
				if r.c != nil {
					r.c.NetConn().Close()
				}
				return
			}
			ui.confirm = nil
			ui.Pin = ""
			ui.Waiting = false
			ui.stopDial = nil
			if len(r.rec.Key) > 0 {
				ui.Trusted = true
				ui.rec = r.rec
				ui.Name = r.rec.Name
				ui.IP = r.rec.Address
			}
			if r.err != nil {
				ui.Status = r.err.Error()
				if auto {
					ui.Status = "等待已配对的 Mac 上线，将自动重试。"
				}
				redraw()
				return
			}
			if !register(false) {
				r.c.NetConn().Close()
				ui.Status = "暂时无法接收鼠标，稍后自动重试。"
				redraw()
				return
			}
			generation++
			var current point
			armed = win("GetCursorPos", uintptr(unsafe.Pointer(&current))) != 0 && current.x > 8
			out = make(chan frame, 512)
			ui.c = r.c
			ui.Connected = true
			ui.Manual = false
			ui.Status = "向左移出屏幕进入 Mac。最小化或关闭窗口后，仍可从托盘使用。"
			go pump(ui.c, hwnd, generation)
			go transmit(ui.c, hwnd, generation, out)
			startClip(r.hello)
			redraw()
		})
	}()
}
func startClip(hello frame) {
	port := le.Uint16(hello[1:])
	if port < 1024 || hello[3] != clipProtocol {
		ui.Clip = clipUnsupported
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancel = cancel
	ui.Clip = clipRetry
	ui.clipButtons = make(chan struct{}, 1)
	addr := net.JoinHostPort(ui.c.RemoteAddr().(*net.TCPAddr).IP.String(), strconv.Itoa(int(port)))
	go clipboardSession(ctx, ui.window, generation, addr, clipKey(ui.c), ui.rec.Key, ui.clipButtons)
}
func clipboardSession(ctx context.Context, window, gen uintptr, addr string, key, pairKey []byte, buttons chan struct{}) {
	show := func(v clipView) {
		if ctx.Err() == nil {
			win("PostMessageW", window, wmClipboard, uintptr(v), gen)
		}
	}
	dial := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: secure(key, false)}
	for ctx.Err() == nil {
		s, e := dial.DialContext(ctx, "tcp4", addr)
		if e == nil {
			pairedClipboard(ctx, s, false, pairKey, buttons, show)
		}
		show(clipRetry)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		select {
		case <-buttons:
		default:
		}
	}
}
func disconnect(msg string) {
	if ui.c == nil {
		return
	}
	generation++
	restore(32768)
	monitoring = false
	armed = false
	devices := [2]device{{1, 2, 1, 0}, {1, 6, 1, 0}}
	win("RegisterRawInputDevices", uintptr(unsafe.Pointer(&devices)), 2, unsafe.Sizeof(devices[0]))
	if ui.cancel != nil {
		ui.cancel()
		ui.cancel = nil
	}
	ui.c.NetConn().Close()
	ui.c = nil
	ui.Connected = false
	ui.Clip = clipUnavailable
	ui.clipButtons = nil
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
func invoke(id int) {
	if ui.confirm != nil {
		if id != primaryID && id != manualID {
			return
		}
		ui.confirm <- id == primaryID
		ui.confirm = nil
		ui.Pin = ""
		ui.Status = "正在等待 Mac 确认…"
		redraw()
		return
	}
	switch id {
	case primaryID:
		if ui.Waiting {
			ui.serial++
			ui.stopDial()
			ui.Waiting = false
			ui.Paused = true
			ui.Status = "已取消连接，点击连接可继续。"
			load()
		} else if ui.Connected {
			ui.Paused = true
			disconnect("已暂停自动重连。点击连接即可恢复。")
		} else {
			connect(false)
		}
	case manualID:
		ui.Manual = !ui.Manual
		ui.scan++
		ui.Scanning = false
		if ui.Manual {
			ui.Paused = true
			ui.Status = "在 Mac 的接收窗口中查看本机 IPv4，只需在这里输入一次。"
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
	case clipID:
		if ui.Connected && ui.Clip.clickable() {
			select {
			case ui.clipButtons <- struct{}{}:
				ui.Clip = clipRetry
			default:
			}
		}
	case forgetID:
		wasPaused := ui.Paused
		ui.Paused = true
		ui.scan++
		ui.Scanning = false
		if win("MessageBoxW", ui.window, uintptr(unsafe.Pointer(wide("断开连接并移除本机配对记录？重新配对前，请在 Mac 也取消配对。"))), uintptr(unsafe.Pointer(wide("取消配对"))), 0x124) != 6 {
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
		ui.Status = "已取消配对。请在 Mac 上也取消配对。"
		load()
		scan()
	}
	redraw()
}

// Never keep remote control across a lock, user switch or suspend. Network
// recovery is independent of whether the settings window is visible.
func sessionChanged() {
	if ui.sleeping || ui.locked {
		ui.scan++
		ui.Scanning = false
		ui.serial++
		if ui.stopDial != nil {
			ui.stopDial()
			ui.stopDial = nil
		}
		if ui.Waiting {
			ui.Status = "连接已中断，解锁或唤醒后可继续。"
		}
		ui.Waiting = false
		ui.confirm = nil
		ui.Pin = ""
		if ui.c != nil {
			disconnect("已暂停，解锁或唤醒后恢复。")
		} else {
			redraw()
		}
	} else if !ui.Paused {
		scan()
	}
}

func panelProc(h, id, w, l uintptr) uintptr {
	if taskbarCreated != 0 && id == taskbarCreated {
		tray.added = false
		syncTray()
		return 0
	}
	switch id {
	case wmTray:
		trayEvent(w, l)
		return 0
	case wmTrayRefresh:
		syncTray()
		return 0
	case 5: // WM_SIZE, including taskbar-initiated minimization
		if w == 1 && tray.added {
			win("ShowWindow", h, 0)
			return 0
		}
	case 0x112: // WM_SYSCOMMAND
		if w&0xfff0 == 0xf020 && tray.added {
			win("ShowWindow", h, 0)
			return 0
		}
	case 0x218: // WM_POWERBROADCAST
		switch w {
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
		case 2, 4, 7:
			ui.locked = true
			sessionChanged()
		case 1, 3, 8:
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
		if ui.panel != nil && w>>16 == 0 {
			for _, a := range ui.panel.Buttons {
				if a.Enabled && a.ID == int(w&0xffff) && l == ui.buttons[a.ID] {
					invoke(a.ID)
					break
				}
			}
		}
		return 0
	case wmUI:
		select {
		case f := <-queue:
			f()
		default:
		}
		return 0
	case 0x113:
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
	case wmClipboard:
		if l == generation && ui.c != nil {
			ui.Clip = clipView(w)
			redraw()
		}
		return 0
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
	load()
	redraw()
	if ui.address == 0 || ui.buttons[primaryID] == 0 {
		return fmt.Errorf("无法创建连接控件")
	}
	initTray(cls.icon)
	checkUpdates(false)
	defer removeTray()
	win("SetTimer", ui.window, 1, 6000, 0)
	scan()
	win("ShowWindow", ui.window, 5)
	win("UpdateWindow", ui.window)
	win("SetFocus", ui.window)
	var msg message
	for int32(win("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) > 0 {
		if msg.wnd == ui.address && msg.id == 0x100 && msg.w == 13 {
			connect(false)
			continue
		}
		if msg.wnd != hwnd && msg.id >= 0x100 && msg.id <= 0x109 && win("IsWindowVisible", ui.window) != 0 && win("IsDialogMessageW", ui.window, uintptr(unsafe.Pointer(&msg))) != 0 {
			continue
		}
		win("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		win("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}
