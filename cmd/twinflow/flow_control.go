//go:build flow

package main

import (
	"errors"
	"image"
	"time"
)

// Physical reports only. Net movement ignores small alternating vibrations.
// Do not turn a succession of isolated bumps into an intentional takeover.
const (
	intentDistance = 8
	intentWindow   = 180 * time.Millisecond
	reentryDelay   = 300 * time.Millisecond
	motionBreak    = 150 * time.Millisecond
	returnInset    = 20
)

type pointerIntent struct {
	start time.Time
	x, y  int
}

func (m *pointerIntent) deliberate(dx, dy int, down bool, now time.Time) bool {
	if down {
		return true
	}
	if dx == 0 && dy == 0 {
		return false
	}
	if m.start.IsZero() || now.Sub(m.start) > intentWindow {
		*m = pointerIntent{start: now}
	}
	m.x += dx
	m.y += dy
	// Bound the operands before squaring even for extreme device reports.
	const n = intentDistance
	return m.x >= n || m.x <= -n || m.y >= n || m.y <= -n || m.x*m.x+m.y*m.y >= n*n
}

// A forced return often catches one mouse still pushing against the seam.
// Let that gesture finish. Ordinary crossings and returns never arm this.
type reentryGuard struct {
	until, last time.Time
}

func (g *reentryGuard) arm(now time.Time) {
	*g = reentryGuard{until: now.Add(reentryDelay), last: now}
}

func (g *reentryGuard) blocked(now time.Time, m display, x, y int) bool {
	rested := now.Sub(g.last) >= motionBreak
	g.last = now
	if now.Before(g.until) {
		return true
	}
	if !rested {
		p := image.Pt(x, y).Add(m.primary().Min)
		rs := m.monitors()
		i := indexAt(rs, p)
		if i < 0 || !p.In(rs[i].Inset(4)) {
			return true
		}
	}
	*g = reentryGuard{}
	return false
}

type controlState struct {
	intent      pointerIntent
	guard       reentryGuard
	departure   landing
	syncPause   bool
	local, peer bool
	game        bool // transient, never persisted as a user pause
}

func (c *controlState) paused() bool { return c.local || c.game || c.peer }

// Save the original screen and position before the traversal starts tracking
// the other desktop. A normal return still uses the live crossing point.
func (d *duplex) departurePoint(ratio int) landing {
	if d.path.known && d.here.valid() {
		p := image.Pt(d.path.previous.pixels())
		rs := d.here.monitors()
		if i := indexAt(rs, p); i >= 0 {
			r := rs[i]
			r = r.Inset(min(returnInset, (r.Dx()-1)/2, (r.Dy()-1)/2))
			return atPixel(pointIn(d.path.previous, r).pixels())
		}
	}
	return landing{ratio: ratio, inset: returnInset}
}

// The reserved reason byte on returned is ignored by older peers. Keep the
// visit serial so a late return can't cancel a subsequent crossing.
const localReclaim = 1

func reclaimPacket(id uint32) frame {
	p := returnPacket(32768, id)
	p[3] = localReclaim
	return p
}

func (d *duplex) reclaim(now time.Time) error {
	d.control.guard.arm(now)
	err := d.stop()
	d.emit(reclaimPacket(d.incoming))
	return err
}

func (d *duplex) observePointer(dx, dy int, down bool, now time.Time) error {
	if d.receiving && d.control.intent.deliberate(dx, dy, down, now) {
		return d.reclaim(now)
	}
	return nil
}

func localPointer(dx, dy int, down bool) {
	if l := connected; l != nil && l.receiving {
		if err := l.observePointer(dx, dy, down, time.Now()); err != nil {
			l.cancel()
		}
	}
}

var errDesktopBusy = errors.New("本机正在使用菜单")

type pauseMode int

const (
	crossingEnabled pauseMode = iota
	pausedHere
	pausedThere
	pausedGame
)

func (c *controlState) mode() pauseMode {
	if c.local {
		return pausedHere
	}
	if c.game {
		return pausedGame
	}
	if c.peer {
		return pausedThere
	}
	return crossingEnabled
}

func (d *duplex) announcePause() {
	if d.control.syncPause && !d.wake.peerLocked {
		p := frame{crossingPause}
		if d.control.local || d.control.game {
			p[1] = 1
		}
		d.emit(p)
	}
}

// Each end owns its own veto. A peer can never clear this machine's pause.
// Release any live visit before notifying the peer. Leave TLS and the
// independently consented clipboard stream untouched.
func (d *duplex) setPause(local, paused bool) error {
	if local {
		return d.setVeto(&d.control.local, paused)
	}
	return d.setVeto(&d.control.peer, paused)
}

func (d *duplex) setGame(active bool) error {
	return d.setVeto(&d.control.game, active)
}

func (d *duplex) setVeto(flag *bool, paused bool) error {
	if *flag == paused {
		return nil
	}
	wasLocal := d.control.local || d.control.game
	*flag = paused
	if paused {
		if d.sending {
			d.emit(frame{leave})
			d.home(d.control.departure)
		}
		if d.receiving {
			if err := d.reclaim(time.Now()); err != nil {
				return err
			}
		}
	}
	d.path = traversal{}
	d.control.guard = reentryGuard{}
	d.wake.start = time.Time{}
	d.wake.distance = 0
	if flag == &d.control.game && !paused && !d.control.paused() {
		d.control.guard.arm(time.Now())
	}
	// The wire carries only an aggregate veto. A peer never receives
	// the game name, installation path, category or list.
	if wasLocal != (d.control.local || d.control.game) {
		d.announcePause()
	}
	d.screen.pauseChanged()
	return nil
}

func crossingMode() pauseMode {
	if connected != nil {
		return connected.control.mode()
	}
	if options().CrossingPaused {
		return pausedHere
	}
	return crossingEnabled
}

func setCrossingPaused(paused bool) error {
	opt := options()
	opt.CrossingPaused = paused
	if err := saveOptions(opt); err != nil {
		return err
	}
	if l := connected; l != nil {
		if err := l.setPause(true, paused); err != nil {
			l.cancel()
			return err
		}
	}
	return nil
}
