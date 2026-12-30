//go:build flow

package main

import (
	"syscall"
	"unsafe"
)

var gdi32 = winLibrary{LazyDLL: syscall.NewLazyDLL("gdi32.dll")}

//go:uintptrescapes
func gdi(name string, args ...uintptr) uintptr {
	v, _, _ := gdi32.proc(name).Call(args...)
	return v
}
func colorRef(rgb uint32) uintptr { return uintptr((rgb&255)<<16 | rgb&0xff00 | rgb>>16) }
func scale(n int) int             { return (n*ui.dpi + 48) / 96 }
func px(n int) uintptr            { return uintptr(scale(n)) }

type paintInfo struct {
	dc           uintptr
	erase        int32
	update       rect
	restore, inc int32
	reserved     [32]byte
}
type drawItem struct {
	kind, id, index, action, state uint32
	window, dc                     uintptr
	bounds                         rect
	data                           uintptr
}

func font(size, weight int) uintptr {
	k := [2]int{size, weight}
	if f := ui.fonts[k]; f != 0 {
		return f
	}
	f := gdi("CreateFontW", -px(size), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Microsoft YaHei UI"))))
	ui.fonts[k] = f
	return f
}
func paint(target uintptr, c *scene) {
	dc := gdi("CreateCompatibleDC", target)
	w, h := uintptr(c.W), uintptr(c.H)
	bmp := gdi("CreateCompatibleBitmap", target, w, h)
	old := gdi("SelectObject", dc, bmp)
	header := [10]uint32{40, uint32(w), uint32(-int32(h)), 32<<16 | 1}
	gdi("StretchDIBits", dc, 0, 0, w, h, 0, 0, w, h, uintptr(unsafe.Pointer(&c.Pixels[0])), uintptr(unsafe.Pointer(&header)), 0, 0xcc0020)
	gdi("SetBkMode", dc, 1)
	for _, s := range c.Words {
		r := rect{int32(scale(s.X)), int32(scale(s.Y)), int32(scale(s.X + s.W)), int32(scale(s.Y + s.H))}
		prev := gdi("SelectObject", dc, font(s.Size, s.Weight))
		gdi("SetTextColor", dc, colorRef(s.Color))
		flags := uintptr(0x800 | 0x8000 | 0x20 | 4)
		if s.Center {
			flags |= 1
		}
		win("DrawTextW", dc, uintptr(unsafe.Pointer(wide(s.Text))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
		gdi("SelectObject", dc, prev)
	}
	gdi("BitBlt", target, 0, 0, w, h, dc, 0, 0, 0xcc0020)
	gdi("SelectObject", dc, old)
	gdi("DeleteObject", bmp)
	gdi("DeleteDC", dc)
}

func theme() {
	var light uint32 = 1
	n := uint32(4)
	syscall.NewLazyDLL("advapi32.dll").NewProc("RegGetValueW").Call(^uintptr(0x7ffffffe),
		uintptr(unsafe.Pointer(wide(`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`))),
		uintptr(unsafe.Pointer(wide("AppsUseLightTheme"))), 0x10, 0, uintptr(unsafe.Pointer(&light)), uintptr(unsafe.Pointer(&n)))
	ui.Dark = light == 0
	p := colors(ui.Dark)
	if ui.brush != 0 {
		gdi("DeleteObject", ui.brush)
	}
	ui.brush = gdi("CreateSolidBrush", colorRef(p.card))
	attr := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	dark := uint32(0)
	if ui.Dark {
		dark = 1
	}
	for k, v := range map[int]uint32{20: dark, 33: 2, 35: uint32(colorRef(p.bg))} {
		attr.Call(ui.window, uintptr(k), uintptr(unsafe.Pointer(&v)), 4)
	}
}
func invalid(h uintptr) {
	if h != 0 {
		win("InvalidateRect", h, 0, 0)
	}
}
func redraw() {
	ui.refreshQueued = false
	syncTray()
	if ui.panel != nil && win("IsWindowVisible", ui.window) == 0 {
		ui.panelDirty = true
		return
	}
	renderPanel()
}

// Keep the tray live while the settings window is hidden. Rebuild once
// when the window is shown, including when opened by a second launch.
func renderPanel() {
	ui.panelDirty, ui.planDirty = false, false
	if ui.panel == nil {
		ui.panel = new(scene)
	}
	ui.panel.layout(ui.panelState, ui.dpi)
	shown := map[int]bool{}
	for _, a := range ui.panel.Buttons {
		shown[a.ID] = true
		h := ui.buttons[a.ID]
		if h == 0 {
			h = win("CreateWindowExW", 0, uintptr(unsafe.Pointer(wide("BUTTON"))), uintptr(unsafe.Pointer(wide(a.Title))), 0x4001000b, px(a.X), px(a.Y), px(a.W), px(a.H), ui.window, uintptr(a.ID), ui.instance, 0)
			ui.buttons[a.ID] = h
		}
		label(h, a.Title)
		win("SetWindowPos", h, 0, px(a.X), px(a.Y), px(a.W), px(a.H), 0x54)
		enabled := uintptr(0)
		if a.Enabled {
			enabled = 1
		}
		win("EnableWindow", h, enabled)
		invalid(h)
	}
	for id, h := range ui.buttons {
		if !shown[id] {
			win("ShowWindow", h, 0)
		}
	}
	if ui.Manual && ui.Pin == "" {
		win("ShowWindow", ui.address, 8)
		enabled := uintptr(1)
		if ui.Waiting {
			enabled = 0
		}
		win("EnableWindow", ui.address, enabled)
	} else {
		win("ShowWindow", ui.address, 0)
	}
	for _, h := range ui.sizeEdits {
		if ui.Calibrating {
			win("ShowWindow", h, 8)
		} else {
			win("ShowWindow", h, 0)
		}
	}
	invalid(ui.window)
}

// Latency and transfer progress are text-only changes. Do not rearrange
// every control or rasterize the panel again on the input thread.
func updateCaption(i int, text string) {
	if ui.panelDirty || win("IsWindowVisible", ui.window) == 0 {
		ui.panelDirty = true
		return
	}
	if i < 0 || i >= len(ui.panel.Words) {
		redraw()
		return
	}
	word := &ui.panel.Words[i]
	if word.Text == text {
		return
	}
	word.Text = text
	dirty := rect{int32(scale(word.X)), int32(scale(word.Y)), int32(scale(word.X + word.W)), int32(scale(word.Y + word.H))}
	win("InvalidateRect", ui.window, uintptr(unsafe.Pointer(&dirty)), 0)
}
