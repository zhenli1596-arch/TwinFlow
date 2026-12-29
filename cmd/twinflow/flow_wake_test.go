//go:build flow

package main

import (
	"bytes"
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

func isolatedWakePair(t *testing.T) bond {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "AppData", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	oldRun, oldLink := network, connected
	network, connected = nil, nil
	t.Cleanup(func() { network, connected = oldRun, oldLink })
	b := bond{Name: "Studio", Address: "192.168.1.10", Key: bytes.Repeat([]byte{1}, 32), Clip: clipOn}
	if err := storeBond(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWakePermission(t *testing.T) {
	b := isolatedWakePair(t)
	l := &peerLink{pairKey: b.Key}
	if l.wakeAllowed() || setAllowWake(true) != nil || !l.wakeAllowed() {
		t.Fatal("wake must be opt-in")
	}
	if err := changeBond(t.Context(), b.Key, func(r *bond) { r.Shift = 80 }); err != nil {
		t.Fatal(err)
	}
	record, err := loadBond()
	if err != nil || record.Shift != 80 || record.Clip != clipOn || !record.AllowWake {
		t.Fatal("wake and existing options must survive independent edits")
	}
	if setAllowWake(false) != nil || l.wakeAllowed() || setAllowWake(true) != nil {
		t.Fatal("cannot revoke or re-enable")
	}
	if storeBond(t.Context(), bond{}) != nil || setAllowWake(true) == nil || l.wakeAllowed() {
		t.Fatal("forgotten pairing retained wake permission")
	}
	b.Key = bytes.Repeat([]byte{2}, 32)
	if storeBond(t.Context(), b) != nil || (&peerLink{pairKey: b.Key}).wakeAllowed() || setAllowWake(true) != nil || l.wakeAllowed() {
		t.Fatal("permission crossed pairing boundary")
	}
}

func TestWakeGesture(t *testing.T) {
	for side := leftEdge; side <= bottomEdge; side++ {
		p := newControlPair()
		d := &p.node[0]
		d.here, d.there, d.side = testGroup(), testGroup(), side
		d.rebuildMap()
		d.wake.supported = true
		if !d.peerStandby() {
			t.Fatal("standby refused")
		}
		d.control.guard = reentryGuard{}
		armed := true
		x, y := side.point(40, 0, 100, 100)
		ix, iy := side.point(40, 8, 100, 100)
		push := func() {
			if _, hit := d.crossing(&armed, x, y, x-ix, y-iy, 100, 100); hit || d.sending || d.receiving {
				t.Fatal("wake captured input")
			}
		}
		push()
		push()
		if len(p.in[1]) != 0 {
			t.Fatal("incidental edge contact")
		}
		push()
		for range 50 {
			push()
		}
		if len(p.in[1]) != 1 || p.in[1][0] != (frame{wakeRequest}) {
			t.Fatal("expected a single request", side, p.in[1])
		}
		d.wake.last = time.Now().Add(-2 * wakeCooldown)
		for range 4 {
			push()
		}
		if len(p.in[1]) != 1 {
			t.Fatal("continuous push repeated")
		}
		d.crossing(&armed, ix, iy, ix-x, iy-y, 100, 100)
		d.setPause(true, true)
		for range 4 {
			push()
		}
		d.local(frame{enter})
		if len(p.in[1]) != 1 || d.sending {
			t.Fatal("paused peer was disturbed")
		}
		d.setPause(true, false)
		p.screen[0].busy = true
		for range 3 {
			push()
		}
		if len(p.in[1]) != 1 {
			t.Fatal("holding a key or dragging a window woke the peer")
		}
		p.screen[0].busy = false
		d.crossing(&armed, ix, iy, ix-x, iy-y, 100, 100)
		for range 3 {
			push()
		}
		if len(p.in[1]) != 2 {
			t.Fatal("new gesture did not work")
		}
	}
}

func TestWakeOnExtendedDisplay(t *testing.T) {
	p := newControlPair()
	if !p.cross(0) {
		t.Fatal("expected initial visit")
	}
	d := &p.node[0]
	d.wake.supported = true
	p.in[1] = nil
	if !d.peerStandby() || d.sending || p.screen[0].landing.absolute == nil {
		t.Fatal("did not return the pointer to the original monitor")
	}
	d.control.guard = reentryGuard{}
	var armed bool
	for range 5 {
		d.crossing(&armed, 0, -64, -32, 0, 100, 100)
	}
	if len(p.in[1]) != 0 {
		t.Fatal("non-adjacent edge woke the peer")
	}
	for range 5 {
		d.crossing(&armed, 99, -64, 8, 0, 100, 100)
	}
	if len(p.in[1]) != 1 || p.in[1][0] != (frame{wakeRequest}) || d.sending {
		t.Fatal("second monitor edge", p.in[1])
	}
	d.incomingFrame(frame{enter})
	d.incomingFrame(frame{keyboard, 32, 0, 4})
	if d.receiving || len(p.screen[0].reports) != 0 {
		t.Fatal("late input accepted")
	}
}

// Advance a virtual hour to exercise both the heartbeat and active read
// deadline. No real polling, physical keyboard, clipboard or OS lock.
func TestLockedWakeSession(t *testing.T) {
	b := isolatedWakePair(t)
	synctest.Test(t, func(t *testing.T) {
		a, c := net.Pipe()
		defer a.Close()
		defer c.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		normal, quiet := context.WithCancel(ctx)
		defer quiet()
		callbacks := make(chan func(), 16)
		var lit, offline int
		run := &peerRun{ctx: ctx, cancel: cancel, peerUI: peerUI{
			enqueue:      func(f func()) { callbacks <- f },
			offline:      func() { offline++ },
			lightDisplay: func() { lit++ },
		}}
		p := newControlPair()
		if !p.cross(0) {
			t.Fatal("no visit")
		}
		p.node[0].local(frame{keyboard, 32, 0, 4})
		p.node[0].local(frame{mouse, 1})
		p.flush(t, 1)
		stream := &inputStream{wake: make(chan struct{}, 1), cancel: cancel, quiet: normal.Done(), start: time.Now()}
		l := &peerLink{duplex: p.node[1], pairKey: b.Key, stream: stream, cancel: cancel,
			quiesce: func() { quiet(); a.SetReadDeadline(time.Time{}) }}
		l.emit = stream.emit
		network, connected = run, l
		if parkForWake() || setAllowWake(true) != nil || parkForWake() {
			t.Fatal("disabled or legacy connection parked")
		}
		l.wake.supported = true
		l.control.local = true
		if parkForWake() {
			t.Fatal("paused connection parked")
		}
		l.control.local = false
		go stream.transmit(ctx, a, true)
		done := make(chan error, 1)
		go func() {
			done <- run.receiveControl(ctx, l, a, layoutSupport{wake: true, extended: true}, func() bool { return true })
		}()
		if send(c, frame{keyboard, 2}) != nil {
			t.Fatal("queue")
		}
		synctest.Wait()
		if !parkForWake() || connected != nil || offline != 1 || p.screen[1].up != 1 || normal.Err() == nil {
			t.Fatal("lock must release inputs and cancel clipboard")
		}
		if f, e := read(c); e != nil || f != (frame{wakeStandby}) {
			t.Fatal(f, e)
		}
		(<-callbacks)()
		if len(p.screen[1].reports) != 2 {
			t.Fatal("queued input applied after lock")
		}
		stream.emit(frame{keyboard, 1})
		stream.emit(frame{mouse, 1})
		time.Sleep(time.Hour)
		if ctx.Err() != nil || stream.lastProbe.Load() != 0 {
			t.Fatal("idle deadline or heartbeat remained active")
		}
		for _, f := range []frame{{ping, 1}, {mouse, 1}, {keyboard, 2}, {enter}, {wakeRequest, 1}, {wakeReceipt}, {wakeRequest}, {wakeRequest}} {
			if err := send(c, f); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if len(callbacks) != 1 {
			t.Fatal("unexpected wake callbacks", len(callbacks))
		}
		(<-callbacks)()
		if f, e := read(c); e != nil || f != (frame{wakeReceipt}) || lit != 1 {
			t.Fatal("wake or receipt", lit, f, e)
		}
		run.requestDisplay(ctx, l, time.Now().Add(-time.Minute))
		(<-callbacks)()
		if lit != 1 {
			t.Fatal("expired request lit the display")
		}
		time.Sleep(wakeCooldown)
		if send(c, frame{wakeRequest}) != nil || send(c, frame{wakeStandby}) != nil {
			t.Fatal("second lock")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		stopParkedWake()
		(<-callbacks)()
		if lit != 1 || network != nil || ctx.Err() == nil {
			t.Fatal("old callback survived unlock or suspend")
		}
	})
}

func TestWakePeerOverTLS(t *testing.T) {
	oldRun, oldLink := network, connected
	defer func() { network, connected = oldRun, oldLink }()
	synctest.Test(t, func(t *testing.T) {
		a, c := pair(t, false)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		normal, quiet := context.WithCancel(ctx)
		defer quiet()
		stream := &inputStream{wake: make(chan struct{}, 1), cancel: cancel, quiet: normal.Done(), start: time.Now()}
		p := newControlPair()
		if !p.cross(0) {
			t.Fatal("expected a live visit")
		}
		l := &peerLink{duplex: p.node[0], stream: stream, cancel: cancel, quiesce: func() { quiet(); a.SetReadDeadline(time.Time{}) }}
		l.wake.supported = true
		l.emit = stream.emit
		callbacks := make(chan func(), 8)
		var clip clipView
		run := &peerRun{ctx: ctx, cancel: cancel, peerUI: peerUI{enqueue: func(f func()) { callbacks <- f }, clip: func(v clipView) { clip = v }}}
		network, connected = run, l
		go stream.transmit(ctx, a, true)
		go run.receiveControl(ctx, l, a, layoutSupport{wake: true, extended: true}, func() bool { return true })
		if err := send(c, frame{wakeStandby}); err != nil {
			t.Fatal(err)
		}
		(<-callbacks)()
		if !l.wake.peerLocked || l.sending || normal.Err() == nil || clip != clipLocked || clip.clickable() {
			t.Fatal("standby did not stop cross-screen input and clipboard")
		}
		var armed bool
		for attempt := range 2 {
			time.Sleep(time.Minute)
			l.crossing(&armed, 65, -64, 1, 0, 100, 100)
			for range 3 {
				l.crossing(&armed, 99, -64, 9, 0, 100, 100)
			}
			if f, err := read(c); err != nil || f != (frame{wakeRequest}) {
				t.Fatal("no request", f, err)
			}
			if attempt == 0 {
				if err := send(c, frame{wakeReceipt}); err != nil {
					t.Fatal(err)
				}
				time.Sleep(5 * time.Second)
				if ctx.Err() != nil || stream.receipt.Load() {
					t.Fatal("successful request lost its session")
				}
			}
		}
		time.Sleep(5 * time.Second)
		if ctx.Err() == nil {
			t.Fatal("stale link survived an unanswered request")
		}
	})
}
