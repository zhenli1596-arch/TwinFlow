//go:build flow

package main

import "unsafe"

// GUID_SESSION_DISPLAY_STATUS reports off (0), on (1), dimmed (2).
// The session's window receives changes without polling or a power request.
var sessionDisplay = [16]byte{0x0e, 0xc2, 0x84, 0x2b, 0x23, 0xad, 0xdf, 0x4d, 0x93, 0xdb, 0x05, 0xff, 0xbd, 0x7e, 0xfc, 0xa5}

func displayChanged(data uintptr) {
	if data == 0 || ui.displayWatch == 0 {
		return
	}
	var change struct {
		guid          [16]byte
		length, value uint32
	}
	moveBytes.Call(uintptr(unsafe.Pointer(&change)), data, 20)
	if change.guid != sessionDisplay || change.length != 4 {
		return
	}
	moveBytes.Call(uintptr(unsafe.Pointer(&change.value)), data+20, 4)
	ui.displayDark = change.value == 0
}

func lightLockedDisplay() {
	if !ui.locked || ui.inactive || ui.sleeping || !ui.displayDark {
		return
	}
	// ES_DISPLAY_REQUIRED once, without ES_CONTINUOUS or ES_SYSTEM_REQUIRED.
	// Never inject an input event into the secure desktop.
	if mem("SetThreadExecutionState", 0x2) != 0 {
		ui.displayDark = false
	}
}
