//go:build flow

package main

import (
	"os"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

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
func updateInstalled() { dispatch(ui.window, exitFlow) }

// Wait before the single-instance check so the new process never mistakes
// the retiring settings window for another copy of itself.
func awaitUpdateExit() {
	if len(os.Args) != 3 || os.Args[1] != "--after-update" {
		return
	}
	pid, err := strconv.ParseUint(os.Args[2], 10, 32)
	if err != nil || pid == 0 {
		return
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	syscall.WaitForSingleObject(h, uint32(15*time.Second/time.Millisecond))
}
