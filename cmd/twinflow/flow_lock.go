//go:build flow

package main

import (
	"bytes"
	"context"
	"errors"
	"time"
)

// Lock input is a one-way, in-session extension. A normal event, including
// one already on the wire at lock time, cannot be replayed as lock input.
// Only the Mac can offer this mode. Only Windows can initiate a visit.
const lockTag byte = 0x80

func lockFrame(f frame) bool {
	switch f[0] {
	case lockTag | enter, lockTag | enterAt, lockTag | leave, lockTag | keyboard,
		lockTag | mouse, lockTag | pointerAt, lockTag | preciseScroll,
		lockTag | returned, lockTag | lockAccepted, lockTag | lockPulse, lockTag | lockEcho:
		return true
	}
	return false
}

func lockMessage(kind byte, serial uint32) frame {
	p := frame{lockTag | kind}
	le.PutUint32(p[4:], serial)
	return p
}

type lockVisit struct {
	supported, pending  bool
	waitKeys, waitMouse bool
	moved, declined     bool
	waitDisplay         frame // only an entry position, never key or mouse reports
	lastReply           time.Time
	timer               *time.Timer
}

func setAllowLockInput(on bool) error {
	if (network != nil && (network.platform != macOS || network.parked.Load())) ||
		(connected != nil && (connected.receiving || connected.sending || (on && connected.peer != windowsOS))) {
		return errors.New("请在 Mac 本机操作")
	}
	b, err := loadBond()
	if err != nil || len(b.Key) == 0 {
		return errors.New("请先完成设备配对")
	}
	return changeBond(context.Background(), b.Key, func(rec *bond) { rec.AllowLockInput = on })
}

func (l *peerLink) lockPermissions() (input, wake bool) {
	b, err := loadBond()
	if err != nil || len(l.pairKey) == 0 || !bytes.Equal(b.Key, l.pairKey) {
		return false, false
	}
	return b.AllowLockInput, b.AllowWake
}

// Called from the local Mac lock notification, never in response to the
// network. Preserve the display sink, but shut down all ordinary traffic,
// including clipboard, discovery, reconnect, keepalive and layout changes.
func parkForLockInput() bool {
	a, l := network, connected
	if a == nil || a.platform != macOS || a.allowLockInput == nil || a.ctx.Err() != nil ||
		l == nil || l.peer != windowsOS || !l.lock.supported || !l.wake.supported ||
		l.wake.peerLocked || l.control.paused() || !l.ready() || l.waitLayout ||
		l.blockedLayout() || l.stream.quieted() {
		return false
	}
	if input, _ := l.lockPermissions(); !input {
		return false
	}
	a.parked.Store(true)
	l.quiesce()
	l.stopGames()
	if l.stop() != nil {
		stopNetwork()
		return false
	}
	l.path = traversal{}
	l.stream.lockInput.Store(true)
	l.emit = l.emitLocked
	l.stream.emit(frame{lockStandby})
	return true
}

func (v *lockVisit) stop() {
	if v.timer != nil {
		v.timer.Stop()
	}
	*v = lockVisit{supported: v.supported}
}

func (l *peerLink) abortLockVisit() {
	l.lock.stop()
	_ = l.stop()
	l.cancel()
}

// No timers or heartbeats while waiting at the edge. During an actual
// visit, bound the lifetime of held input even if the link silently dies.
// All callbacks run on the UI thread and belong to a single visit.
func (l *peerLink) watchLockVisit() {
	a := network
	v := &l.lock
	v.lastReply = time.Now()
	var tick func()
	var timer *time.Timer
	tick = func() {
		if network != a || connected != l || v.timer != timer || a.ctx.Err() != nil {
			return
		}
		if !l.sending && !l.receiving {
			v.stop()
			return
		}
		if time.Since(v.lastReply) >= 3*time.Second {
			l.abortLockVisit()
			return
		}
		if l.sending {
			if !v.pending {
				l.stream.emit(lockMessage(lockPulse, l.serial))
			}
		} else if ok, _ := l.lockPermissions(); !ok || !a.allowLockInput() {
			l.abortLockVisit()
			return
		}
		timer.Reset(time.Second)
	}
	timer = time.AfterFunc(time.Second, func() { a.enqueue(tick) })
	v.timer = timer
}

// The duplex owns ordinary pointer mapping and keyboard release. Keep
// protocol-specific tagging and the direction check outside that code.
func (l *peerLink) emitLocked(f frame) {
	v := &l.lock
	if l.wake.control {
		switch f[0] {
		case enter, enterAt:
			v.stop()
			v.pending = true
			l.watchLockVisit()
		case leave:
			v.stop()
		case keyboard:
			if v.pending || v.waitKeys {
				// A key held before the acknowledgement must be released
				// before any subsequent repeat can reach the login window.
				v.waitKeys = f != (frame{keyboard})
				return
			}
		case mouse:
			if v.pending || v.waitMouse {
				v.waitMouse = f[1] != 0
				return
			}
		case preciseScroll, pointerAt:
			if v.pending {
				v.moved = v.moved || f[0] == pointerAt
				return
			}
		default:
			return
		}
	} else {
		if f[0] != returned {
			return
		}
		v.stop()
	}
	f[0] |= lockTag
	l.stream.emit(f)
}

// Display wake is asynchronous. Acknowledge the visit only after the
// native screen is awake, never just because a wake request was submitted.
func (a *peerRun) lockEntry(l *peerLink, f frame, first bool) error {
	allowed, wake := l.lockPermissions()
	if !allowed || !a.allowLockInput() {
		if first && allowed && wake && a.lightDisplay != nil && time.Since(l.wake.last) >= wakeCooldown {
			l.wake.last = time.Now()
			l.lock.waitDisplay = f
			var timer *time.Timer
			timer = time.AfterFunc(1800*time.Millisecond, func() {
				a.enqueue(func() {
					if network == a && connected == l && l.lock.timer == timer {
						a.resumeLockEntry(l)
					}
				})
			})
			l.lock.timer = timer
			a.lightDisplay()
			return nil
		}
		id := le.Uint32(f[4:])
		if f[0] == enterAt {
			id = le.Uint32(f[5:])
		}
		l.emitLocked(reclaimPacket(id))
		return nil
	}
	if err := l.incomingFrame(f); err != nil {
		return err
	}
	if l.receiving {
		l.watchLockVisit()
		l.stream.emit(lockMessage(lockAccepted, l.incoming))
	}
	return nil
}

func (a *peerRun) resumeLockEntry(l *peerLink) {
	f := l.lock.waitDisplay
	if f == (frame{}) || !a.parked.Load() || a.ctx.Err() != nil {
		return
	}
	l.lock.stop()
	if err := a.lockEntry(l, f, false); err != nil {
		l.cancel()
	}
}

func (a *peerRun) lockedFrame(l *peerLink, f frame) error {
	if !l.lock.supported || !lockFrame(f) {
		return nil
	}
	f[0] &^= lockTag
	id := le.Uint32(f[4:])
	if a.platform == windowsOS && !a.parked.Load() && l.peer == macOS && l.wake.control {
		if !l.sending || id != l.serial {
			return nil
		}
		switch f[0] {
		case lockAccepted:
			if l.lock.pending {
				l.lock.pending = false
				l.lock.lastReply = time.Now()
				if l.lock.moved {
					l.sendPoint()
				}
				l.screen.pauseChanged()
			}
		case lockEcho:
			if !l.lock.pending {
				l.lock.lastReply = time.Now()
			}
		case returned:
			declined := l.lock.pending
			l.lock.stop()
			if declined {
				l.lock.declined = true
				l.screen.pauseChanged()
			}
			return l.incomingFrame(f)
		}
		return nil
	}
	if a.platform != macOS || !a.parked.Load() || l.peer != windowsOS || l.wake.control {
		return nil
	}
	switch f[0] {
	case enter, enterAt:
		if l.receiving || l.lock.waitDisplay != (frame{}) {
			return errors.New("锁屏控制请求重复")
		}
		return a.lockEntry(l, f, true)
	case lockPulse:
		if l.receiving && id == l.incoming {
			l.lock.lastReply = time.Now()
			l.stream.emit(lockMessage(lockEcho, id))
		}
	case leave:
		l.lock.stop()
		return l.stop()
	case keyboard, mouse, preciseScroll, pointerAt:
		if l.receiving {
			return l.incomingFrame(f)
		}
	}
	return nil
}
