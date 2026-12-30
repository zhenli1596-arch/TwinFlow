//go:build flow

package main

import (
	"errors"
	"image"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Keep full paths local. Two different programs can have the same filename
// (notably Game.exe), and a launcher is not necessarily the game process.
func gamePath(s string) string {
	return strings.ToLower(path.Clean(strings.ReplaceAll(s, "\\", "/")))
}

func gameIndex(games []string, app string) int {
	key := gamePath(app)
	return slices.IndexFunc(games, func(item string) bool { return gamePath(item) == key })
}

func setGameMode(on bool) error {
	opt := options()
	opt.GameMode = on
	return saveGames(opt)
}

func changeGame(app string, add bool) error {
	opt := options()
	i := gameIndex(opt.Games, app)
	if add {
		if !filepath.IsAbs(app) || strings.ContainsRune(app, 0) {
			return errors.New("请选择本机游戏程序")
		}
		if i == -1 {
			opt.Games = append(opt.Games, filepath.Clean(app))
		}
	} else if i >= 0 {
		opt.Games = slices.Delete(opt.Games, i, i+1)
	}
	return saveGames(opt)
}

func saveGames(opt localOptions) error {
	if err := saveOptions(opt); err != nil {
		return err
	}
	if l := connected; l != nil {
		l.configureGames(opt)
	}
	return nil
}

// The client area must cover an entire physical monitor. A maximized window
// that stops at the taskbar or menu bar is not a borderless fullscreen game.
// Allow for rounding between display and desktop coordinates.
func coversMonitor(window, monitor image.Rectangle) bool {
	return !window.Empty() && !monitor.Empty() && monitor.Inset(2).In(window)
}

// Automatic detection is deliberately conservative. A fullscreen geometry
// alone is not evidence of a game. Manual selection takes precedence.
func gameCandidate(app string, games []string, evidence bool) bool {
	if app == "" {
		return false
	}
	if gameIndex(games, app) >= 0 {
		return true
	}
	key := gamePath(app)
	name := strings.TrimSuffix(strings.TrimSuffix(path.Base(key), ".exe"), ".app")
	switch name {
	case "explorer", "finder", "windowserver", "dwm", "twinflow", "steam", "steamwebhelper", "epicgameslauncher",
		"chrome", "google chrome", "chromium", "msedge", "microsoft edge", "firefox", "brave", "brave browser", "safari", "arc", "opera", "vivaldi",
		"vlc", "iina", "quicktime player", "mpv", "wmplayer", "microsoft.media.player", "mpc-hc64", "potplayermini64", "obs64", "obs", "discord":
		return false
	}
	return evidence || strings.Contains(key, "/steamapps/common/") || strings.Contains(key, "/xboxgames/") ||
		strings.Contains(key, "/epic games/") || strings.Contains(key, "/riot games/") ||
		strings.HasSuffix(key, "-win64-shipping.exe")
}

// Only the UI thread owns a detector. Create it on connect or settings
// changes, and drop its cached identity and native observer on disconnect.
type gameWatch struct {
	probe func() bool
	close func()
	last  time.Time
}

func (d *duplex) stopGames() {
	if d.watch.close != nil {
		d.watch.close()
	}
	d.watch = gameWatch{}
}

func (d *duplex) configureGames(opt localOptions) {
	d.stopGames()
	if opt.GameMode {
		d.watch = newGameWatch(opt.Games)
	}
	if err := d.checkGame(true); err != nil && connected != nil {
		connected.cancel()
	}
}

// Foreground notifications update immediately. An extra preflight at the
// seam catches a resize without doing expensive work on every mouse report.
func (d *duplex) checkGame(force bool) error {
	if d.watch.probe == nil {
		if force {
			return d.setGame(false)
		}
		return nil
	}
	if !force && time.Since(d.watch.last) < 100*time.Millisecond {
		return nil
	}
	d.watch.last = time.Now()
	return d.setGame(d.watch.probe())
}

func refreshGame() {
	if l := connected; l != nil && l.screen != nil && l.watch.probe != nil {
		if err := l.checkGame(true); err != nil {
			l.cancel()
		}
	}
}
