//go:build flow

package main

/*
#include <stdlib.h>
#include "flow.h"
*/
import "C"
import "unsafe"

//export requestUpdate
func requestUpdate(manual C.int) { checkUpdates(manual != 0) }
func updateAlert(message string, confirm bool) bool {
	s := C.CString(message)
	defer C.free(unsafe.Pointer(s))
	var ask C.int
	if confirm {
		ask = 1
	}
	return C.showUpdate(s, ask) != 0
}
func updateInstalled() { C.finishUpdate() }
