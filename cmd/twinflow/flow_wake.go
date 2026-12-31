//go:build flow

package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"time"
)

// Locking can only downgrade an existing paired TLS session. Wake alone
// never grants input. Unlock always negotiates a fresh connection.
const (
	wakeCooldown = 10 * time.Second
	pushWindow   = 350 * time.Millisecond
	pushDistance = 16
)

type wakeState struct {
	supported, peerLocked bool
	control               bool // Windows received an opt-in offer from a locked Mac.
	start, last           time.Time
	side                  edgeSide
	distance              int
	latched               bool
}

func setAllowWake(on bool) error {
	if network != nil && network.parked.Load() {
		return errors.New("请先解锁本机")
	}
	b, err := loadBond()
	if err != nil || len(b.Key) == 0 {
		return errors.New("请先完成设备配对")
	}
	return changeBond(context.Background(), b.Key, func(rec *bond) { rec.AllowWake = on })
}

func (l *peerLink) wakeAllowed() bool {
	b, err := loadBond()
	return err == nil && b.AllowWake && bytes.Equal(b.Key, l.pairKey)
}

// Called on the desktop thread only for an actual screen lock. A sleep,
// user switch, disabled preference or incompatible peer uses full disconnect.
func parkForWake() bool {
	a, l := network, connected
	if a == nil || l == nil || !l.wake.supported || l.wake.peerLocked || l.control.paused() ||
		!l.ready() || l.blockedLayout() || l.stream.quieted() || !l.wakeAllowed() {
		return false
	}
	a.parked.Store(true)
	l.quiesce()
	l.stopGames()
	err := l.stop()
	connected = nil
	a.offline()
	if err != nil {
		stopNetwork()
		return false
	}
	l.stream.emit(frame{wakeStandby})
	return true
}

func stopParkedWake() {
	if network != nil && network.parked.Load() {
		stopNetwork()
	}
}

func (a *peerRun) requestDisplay(ctx context.Context, l *peerLink, at time.Time) {
	a.enqueue(func() {
		if network != a || !a.parked.Load() || ctx.Err() != nil || time.Since(at) > 3*time.Second || !l.wakeAllowed() {
			return
		}
		// The native callback also requires a locked session, an off
		// display and an awake OS. A receipt reveals no screen state.
		a.lightDisplay()
		l.stream.emit(frame{wakeReceipt})
	})
}

// End any current visit before arming a new, deliberate edge push.
func (d *duplex) peerStandby() bool {
	if !d.wake.supported || !d.ready() || d.blockedLayout() {
		return false
	}
	d.wake.peerLocked = true
	if d.sending {
		d.home(d.control.departure)
	}
	if d.stop() != nil {
		return false
	}
	d.path = traversal{}
	d.control.guard.arm(time.Now())
	d.screen.pauseChanged()
	return true
}

// Use the same physical intersections as normal crossing. Arriving at the
// edge (even at high speed) doesn't count until the user pushes again.
func (d *duplex) tryWake(hit bool, x, y, dx, dy int, now time.Time) bool {
	w := &d.wake
	if !hit {
		p := image.Pt(x, y).Add(d.here.primary().Min)
		rs := d.here.monitors()
		if i := indexAt(rs, p); i >= 0 && p.In(rs[i].Inset(6)) {
			w.latched = false
			w.start = time.Time{}
		}
		return false
	}
	if w.latched || now.Sub(w.last) < wakeCooldown {
		return false
	}
	side := d.path.entrySide
	if w.start.IsZero() || w.side != side || now.Sub(w.start) > pushWindow {
		w.start, w.side, w.distance = now, side, 0
		return false
	}
	switch side {
	case leftEdge:
		w.distance -= dx
	case rightEdge:
		w.distance += dx
	case topEdge:
		w.distance -= dy
	case bottomEdge:
		w.distance += dy
	}
	if w.distance >= pushDistance {
		w.latched = true
		if d.screen.inputReleased() {
			if w.control {
				return true
			}
			w.last = now
			d.emit(frame{wakeRequest})
		}
	}
	return false
}
