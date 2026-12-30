//go:build flow

package main

import (
	"image"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGameIdentification(t *testing.T) {
	manual := []string{"/Applications/Track.app", `D:\Play\Track\Game.exe`}
	for _, tc := range []struct {
		app            string
		evidence, want bool
	}{
		{`D:\PLAY\Track\GAME.EXE`, false, true},
		{"D:/Another/Game.exe", false, false},
		{"/Applications/Track.app", false, true},
		{"/Applications/Other.app", false, false},
		{"/Applications/Other.app", true, true},
		{"C:/SteamLibrary/SteamApps/common/Track/track.exe", false, true},
		{"/Library/steamapps/common/Track/Track.app", false, true},
		{"C:/Games/Track/Binaries/Win64/Track-Win64-Shipping.exe", false, true},
		{"C:/XboxGames/Track/Content/Game.exe", false, true},
		{"C:/Tools/steam.exe", true, false},
		{"C:/Apps/chrome.exe", true, false},
		{"/Applications/Safari.app", true, false},
		{"/Applications/IINA.app", true, false},
		{"C:/Apps/vlc.exe", true, false},
		{"", true, false},
	} {
		if gameCandidate(tc.app, manual, tc.evidence) != tc.want {
			t.Errorf("unexpected match for %q", tc.app)
		}
	}
	screen := image.Rect(-2560, -520, 0, 920)
	for _, r := range []image.Rectangle{screen, screen.Inset(1), screen.Inset(-2), image.Rect(-2560, -520, 1920, 1080)} {
		if !coversMonitor(r, screen) {
			t.Fatal("missed fullscreen on secondary monitor", r)
		}
	}
	for _, r := range []image.Rectangle{image.Rect(0, 0, 2560, 1440), screen.Inset(30), image.Rect(-2560, -520, 0, 880), {}} {
		if coversMonitor(r, screen) {
			t.Fatal("wrong display, maximized or windowed", r)
		}
	}
}

func TestGameListLocal(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []string{"HOME", "AppData", "XDG_CONFIG_HOME"} {
		t.Setenv(k, dir)
	}
	previous := connected
	connected = nil
	defer func() { connected = previous }()
	one, two := filepath.Join(dir, "Track", "Game.exe"), filepath.Join(dir, "Rally", "Game.exe")
	if options().GameMode || changeGame("relative.exe", true) == nil {
		t.Fatal("default or invalid selection")
	}
	if saveOptions(localOptions{CrossingPaused: true, Folders: true, MiB: 64}) != nil || setGameMode(true) != nil ||
		changeGame(one, true) != nil || changeGame(one, true) != nil || changeGame(two, true) != nil {
		t.Fatal("save list")
	}
	opt := options()
	if !opt.GameMode || !slices.Equal(opt.Games, []string{one, two}) || !opt.CrossingPaused || !opt.Folders || opt.MiB != 64 {
		t.Fatal("options not preserved")
	}
	if changeGame(one, false) != nil || setGameMode(false) != nil || setCrossingPaused(false) != nil {
		t.Fatal("edit")
	}
	if opt = options(); opt.GameMode || !slices.Equal(opt.Games, []string{two}) || opt.CrossingPaused || !opt.Folders {
		t.Fatal("disabled mode lost list")
	}
}

func TestGameInterruptsBothDirections(t *testing.T) {
	for owner := range 2 {
		p := newControlPair()
		d, other := &p.node[0], &p.node[1]
		if !p.cross(owner) {
			t.Fatal("initial handoff")
		}
		p.node[owner].local(frame{keyboard, 32, 0, 4})
		p.node[owner].local(frame{mouse, 1})
		p.flush(t, 1-owner)
		if err := d.setGame(true); err != nil {
			t.Fatal(err)
		}
		p.flush(t, 1)
		p.flush(t, 0)
		if d.control.mode() != pausedGame || other.control.mode() != pausedThere || p.screen[1-owner].up != 1 ||
			d.sending || d.receiving || other.sending || other.receiving || p.cross(0) || p.cross(1) {
			t.Fatal("control or held inputs leaked into game", owner)
		}
		if d.setGame(true) != nil || len(p.in[1]) != 0 {
			t.Fatal("repeated announcement")
		}
		if !strings.Contains(trayTip(panelState{Connected: true, Crossing: d.control.mode()}, false), "游戏模式") {
			t.Fatal("missing game indicator")
		}
		// Manual pause still takes effect after leaving a game.
		if d.setPause(true, true) != nil || d.setGame(false) != nil || d.control.mode() != pausedHere || len(p.in[1]) != 0 {
			t.Fatal("game exit revoked manual pause")
		}
		if d.setPause(true, false) != nil {
			t.Fatal("manual resume")
		}
		p.flush(t, 1)
		if !p.cross(0) {
			t.Fatal("manual resume left protection on")
		}
	}
}

func TestGameConcurrentAndWake(t *testing.T) {
	p := newControlPair()
	a, b := &p.node[0], &p.node[1]
	for _, d := range []*duplex{a, b} {
		if d.setGame(true) != nil {
			t.Fatal("activate")
		}
	}
	for i := range 2 {
		if !slices.Equal(p.in[i], []frame{{crossingPause, 1}}) {
			t.Fatal("expected only a pause bit", p.in[i])
		}
		p.flush(t, i)
	}
	if a.setGame(false) != nil {
		t.Fatal("exit")
	}
	p.flush(t, 1)
	if p.cross(0) || p.cross(1) || a.control.mode() != pausedThere {
		t.Fatal("other game still active")
	}
	if b.setGame(false) != nil {
		t.Fatal("exit second")
	}
	p.flush(t, 0)
	if a.control.paused() || b.control.paused() {
		t.Fatal("did not resume")
	}
	// A peer already at the lock screen must never receive a wake request
	// during gameplay. No pause traffic on its parked TLS session either.
	a.wake.peerLocked = true
	active := true
	a.watch.probe = func() bool { return active }
	var armed bool
	for range 5 {
		a.crossing(&armed, 99, -60, 16, 0, 100, 100)
	}
	if !a.control.game || len(p.in[1]) != 0 {
		t.Fatal("woke a locked computer")
	}
	active = false
	if a.checkGame(true) != nil {
		t.Fatal("switch to desktop")
	}
	a.control.guard.arm(time.Now().Add(-time.Second))
	for range 3 {
		a.crossing(&armed, 99, -60, 16, 0, 100, 100)
	}
	if !slices.Equal(p.in[1], []frame{{wakeRequest}}) {
		t.Fatal("wake did not resume", p.in[1])
	}
}

func TestGamePreflightAndCleanup(t *testing.T) {
	p := newControlPair()
	a, b := &p.node[0], &p.node[1]
	if !p.cross(0) {
		t.Fatal("initial crossing")
	}
	calls, closed := 0, 0
	b.watch = gameWatch{probe: func() bool { calls++; return true }, close: func() { closed++ }}
	p.flush(t, 1)
	p.flush(t, 0)
	if b.receiving || a.sending || !b.control.game || calls != 1 || len(p.screen[1].reports) > 0 {
		t.Fatal("in-flight entry was not rejected")
	}
	for range 1000 {
		p.cross(1)
	}
	if calls != 1 {
		t.Fatal("per-report polling")
	}
	b.configureGames(localOptions{})
	b.stopGames()
	p.flush(t, 0)
	if closed != 1 || a.control.paused() || b.control.paused() {
		t.Fatal("watcher or pause survived disabling the mode")
	}
}
