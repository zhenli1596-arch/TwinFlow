//go:build flow

package main

/*
#include <stdlib.h>
#include "flow.h"
*/
import "C"

import (
	"encoding/json"
	"strings"
	"unsafe"
)

func newGameWatch(games []string) gameWatch {
	var pid C.int
	var candidate bool
	return gameWatch{probe: func() bool {
		front := C.gameFrontPID()
		if front != pid {
			pid, candidate = front, false
			var category C.int
			if name := C.gameBundlePath(pid, &category); name != nil {
				candidate = gameCandidate(C.GoString(name), games, category != 0)
				C.free(unsafe.Pointer(name))
			}
		}
		return candidate && C.gameWindowCoversScreen(pid) != 0
	}}
}

//export macCheckGame
func macCheckGame() { refreshGame() }

//export macGameMode
func macGameMode() C.int {
	if options().GameMode {
		return 1
	}
	return 0
}

//export macSetGameMode
func macSetGameMode(on C.int) C.int {
	if setGameMode(on != 0) != nil {
		return 0
	}
	return 1
}

//export macGames
func macGames() *C.char {
	b, _ := json.Marshal(append([]string{}, options().Games...))
	return C.CString(string(b))
}

//export macEditGame
func macEditGame(name *C.char, add C.int) C.int {
	app := C.GoString(name)
	if (add != 0 && !strings.HasSuffix(strings.ToLower(app), ".app")) || changeGame(app, add != 0) != nil {
		return 0
	}
	return 1
}
