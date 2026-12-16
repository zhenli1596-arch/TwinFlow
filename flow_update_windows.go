//go:build flow

package main

import "unsafe"

func updateAlert(message string, confirm bool) bool {
	done := make(chan bool, 1)
	dispatch(ui.window, func() {
		if active || ui.Receiving || ui.locked || ui.sleeping || tray.closing {
			done <- false
			return
		}
		ui.menuOpen = true
		defer func() { ui.menuOpen = false }()
		style := uintptr(0x10040)
		if confirm {
			style = 0x10124
		}
		r := win("MessageBoxW", ui.window, uintptr(unsafe.Pointer(wide(message))), uintptr(unsafe.Pointer(wide("TwinFlow 更新"))), style)
		done <- r == 6
	})
	return <-done
}
func updateInstalled() {
	dispatch(ui.window, func() {
		returnLocal()
		ui.menuOpen = true
		win("MessageBoxW", ui.window, uintptr(unsafe.Pointer(wide("新版已安装。确定后退出，请从原位置重新打开 TwinFlow。"))), uintptr(unsafe.Pointer(wide("TwinFlow 更新"))), 0x10040)
		exitFlow()
	})
}
