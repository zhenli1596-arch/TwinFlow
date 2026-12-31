//go:build flow

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestLockInputPermission(t *testing.T) {
	b := isolatedWakePair(t)
	l := &peerLink{pairKey: b.Key}
	if input, wake := l.lockPermissions(); input || wake {
		t.Fatal("unexpected default permission")
	}
	for _, on := range []bool{true, false} {
		for _, light := range []bool{false, true} {
			if setAllowWake(light) != nil || setAllowLockInput(on) != nil {
				t.Fatal("saving preferences")
			}
			if input, wake := l.lockPermissions(); input != on || wake != light {
				t.Fatal("permissions are not independent")
			}
		}
	}
	if err := setAllowLockInput(true); err != nil {
		t.Fatal(err)
	}
	if record, err := loadBond(); err != nil || record.Clip != clipOn || !record.AllowLockInput {
		t.Fatal("clipboard choice changed")
	}
	connected = l
	l.receiving = true
	if setAllowLockInput(false) == nil {
		t.Fatal("remote control changed local permission")
	}
	connected = nil
	l.pairKey = bytes.Repeat([]byte{2}, 32)
	if input, wake := l.lockPermissions(); input || wake {
		t.Fatal("pair change inherited consent")
	}
	if storeBond(t.Context(), bond{}) != nil || setAllowLockInput(true) == nil {
		t.Fatal("enabled without pairing")
	}
}

func TestLockNegotiation(t *testing.T) {
	for _, which := range []string{"current", "old client", "old server", "both Mac", "both Windows", "reversed"} {
		t.Run(which, func(t *testing.T) {
			key := make([]byte, 32)
			left, right := net.Pipe()
			defer left.Close()
			defer right.Close()
			sc, cc := linkTLS(key, true), linkTLS(key, false)
			local, peer := macOS, windowsOS
			switch which {
			case "old client":
				cc.NextProtos = []string{"twinflow-control-4"}
			case "old server":
				sc.NextProtos = []string{"twinflow-control-4"}
			case "both Mac":
				peer = macOS
			case "both Windows":
				local = windowsOS
			case "reversed":
				local, peer = peer, local
			}
			s, c := tls.Server(left, sc), tls.Client(right, cc)
			type result struct {
				f   layoutSupport
				err error
			}
			ch := make(chan result, 1)
			ctx := t.Context()
			go func() {
				_, _, support, err := negotiatePeer(ctx, connectionResult{c: s, rec: bond{Role: listenRole}}, true, local, 0, nil)
				ch <- result{support, err}
			}()
			hello, err := read(c)
			if err != nil {
				t.Fatal(err)
			}
			_, _, support, err := negotiatePeer(ctx, connectionResult{c: c, rec: bond{Role: dialRole}, hello: hello}, false, peer, 0, nil)
			r := <-ch
			enabled := which == "current" || which == "reversed"
			if err != nil || r.err != nil || !support.wake || !r.f.wake || support.lockInput != enabled || r.f.lockInput != enabled {
				t.Fatal("negotiation", err, r.err, support, r.f)
			}
		})
	}
}

// One actual control reader/writer over TLS and a scripted opposite end.
// Native UI, login fields, clipboard and physical input are never touched.
type lockFixture struct {
	*peerRun
	l            *peerLink
	screen       *testScreen
	normal       context.Context
	wire         net.Conn
	queue        chan func()
	clipState    clipView
	native, dark bool
	lights       int
}

func lockSide(t *testing.T, b bond, os platform) *lockFixture {
	t.Helper()
	c, wire := pair(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	normal, quiet := context.WithCancel(ctx)
	x := &lockFixture{wire: wire, normal: normal, queue: make(chan func(), 64), native: true}
	x.peerRun = &peerRun{ctx: ctx, cancel: cancel, peerUI: peerUI{
		platform: os, enqueue: func(fn func()) { x.queue <- fn }, offline: func() {},
		clip:           func(v clipView) { x.clipState = v },
		lightDisplay:   func() { x.lights++ },
		allowLockInput: func() bool { return x.native && !x.dark },
	}}
	p := newControlPair()
	i := 0
	if os == windowsOS {
		i = 1
	}
	if !p.cross(1) {
		t.Fatal("original crossing")
	}
	if os == macOS {
		p.node[1].local(frame{keyboard, 32})
		p.flush(t, 0)
	}
	x.screen = &p.screen[i]
	stream := &inputStream{wake: make(chan struct{}, 1), cancel: cancel, quiet: normal.Done(), start: time.Now()}
	l := &peerLink{duplex: p.node[i], stream: stream, cancel: cancel, pairKey: b.Key,
		quiesce: func() { quiet(); c.SetReadDeadline(time.Time{}) }}
	l.peer = []platform{windowsOS, macOS}[i]
	l.wake.supported = true
	l.lock.supported = true
	l.emit = stream.emit
	x.l = l
	network, connected = x.peerRun, l
	go stream.transmit(ctx, c, true)
	go func() {
		defer cancel()
		_ = x.receiveControl(ctx, l, c, layoutSupport{wake: true, lockInput: true, extended: true}, func() bool { return true })
	}()
	t.Cleanup(func() { stopNetwork(); quiet() })
	return x
}

func (x *lockFixture) pump() {
	for {
		synctest.Wait()
		select {
		case f := <-x.queue:
			f()
		default:
			return
		}
	}
}
func (x *lockFixture) send(t *testing.T, frames ...frame) {
	t.Helper()
	for _, p := range frames {
		if err := send(x.wire, p); err != nil {
			t.Fatal(err)
		}
	}
}
func (x *lockFixture) expect(t *testing.T, f frame) {
	t.Helper()
	got, err := read(x.wire)
	if err != nil || got != f {
		t.Fatal("unexpected frame", got, "expected", f, err)
	}
}

func TestLockInputMac(t *testing.T) {
	b := isolatedWakePair(t)
	if err := setAllowLockInput(true); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		x := lockSide(t, b, macOS)
		l := x.l
		l.lock.supported = false
		if parkForLockInput() {
			t.Fatal("old peer accepted")
		}
		l.lock.supported = true
		l.control.local = true
		if parkForLockInput() {
			t.Fatal("paused desktop accepted")
		}
		l.control.local = false
		l.peer = macOS
		if parkForLockInput() {
			t.Fatal("wrong platform")
		}
		l.peer = windowsOS
		// Leave an ordinary key queued on the desktop thread.
		x.send(t, frame{keyboard, 1})
		synctest.Wait()
		if !parkForLockInput() || connected != l || x.normal.Err() == nil || !x.parked.Load() || l.receiving || x.screen.up != 1 {
			t.Fatal("failed to downgrade the active desktop")
		}
		x.expect(t, frame{lockStandby})
		x.pump()
		if len(x.screen.reports) != 1 || setAllowLockInput(true) == nil {
			t.Fatal("stale reports or local setting accepted during lock")
		}
		l.emit(frame{keyboard, 32})
		l.emit(frame{mouse, 1})
		time.Sleep(time.Hour)
		if x.ctx.Err() != nil || l.lock.timer != nil || l.stream.lastProbe.Load() != 0 {
			t.Fatal("traffic or deadline while idle")
		}
		const serial = 42
		p := position(lockTag|enterAt, 89)
		le.PutUint16(p[3:], 29)
		le.PutUint32(p[5:], serial)
		reject := reclaimPacket(serial)
		reject[0] |= lockTag
		x.dark = true
		x.send(t, frame{lockTag | keyboard, 32}, frame{enter}, frame{keyboard, 32}, p)
		x.pump()
		x.expect(t, reject)
		if l.receiving || !x.dark {
			t.Fatal("input without display permission")
		}
		x.dark = false
		x.native = false
		x.send(t, p)
		x.pump()
		x.expect(t, reject)
		x.native = true
		x.send(t, p)
		x.pump()
		x.expect(t, lockMessage(lockAccepted, serial))
		if !l.receiving || len(x.screen.reports) != 1 {
			t.Fatal("visit not isolated")
		}
		for range 5 {
			time.Sleep(time.Second)
			x.send(t, lockMessage(lockPulse, serial))
			x.pump()
			x.expect(t, lockMessage(lockEcho, serial))
		}
		x.send(t, frame{keyboard, 1}, frame{mouse, 1}, frame{leave}, frame{lockTag | crossingPause, 1}, frame{lockTag | pointerAt, 75, 0, 18}, frame{lockTag | mouse, 1}, frame{lockTag | keyboard, 32})
		x.pump()
		if !l.receiving || x.screen.x != 75 || x.screen.py != 18 || len(x.screen.reports) != 3 || l.control.paused() {
			t.Fatal("incorrect input in locked visit")
		}
		localPointer(0, 0, true)
		x.expect(t, reject)
		x.send(t, frame{lockTag | keyboard, 32})
		x.pump()
		if l.receiving || x.screen.up != 2 || l.lock.timer != nil || len(x.screen.reports) != 3 {
			t.Fatal("takeover did not release or stop input")
		}
		time.Sleep(time.Minute)
		x.send(t, p)
		x.pump()
		x.expect(t, lockMessage(lockAccepted, serial))
		x.send(t, frame{lockTag | keyboard, 32})
		synctest.Wait()
		stopParkedWake()
		x.pump()
		if connected != nil || network != nil || x.screen.up != 3 || len(x.screen.reports) != 3 || x.ctx.Err() == nil {
			t.Fatal("queued lock key survived unlock")
		}
	})
}

func TestLockInputWindows(t *testing.T) {
	b := isolatedWakePair(t)
	synctest.Test(t, func(t *testing.T) {
		x := lockSide(t, b, windowsOS)
		l := x.l
		x.send(t, frame{lockStandby})
		x.pump()
		if !l.wake.peerLocked || !l.wake.control || l.sending || x.normal.Err() == nil || x.clipState != clipLocked {
			t.Fatal("Windows did not end previous visit")
		}
		time.Sleep(time.Hour)
		var armed bool
		push := func(x, dx int) bool {
			_, hit := l.crossing(&armed, x, -64, dx, 0, 100, 100)
			return hit
		}
		x.screen.busy = true
		if push(40, -1) || push(0, -50) || push(0, -18) {
			t.Fatal("held button crossed")
		}
		x.screen.busy = false
		if push(0, -17) || push(50, 1) || push(0, -60) || push(0, -13) || !push(0, -4) {
			t.Fatal("deliberate left-edge push")
		}
		l.local(frame{enter})
		req, err := read(x.wire)
		if err != nil || req[0] != lockTag|enterAt || le.Uint32(req[5:]) != l.serial || !l.lock.pending {
			t.Fatal(req, err)
		}
		l.local(frame{keyboard, 32})
		l.local(frame{mouse, 1})
		x.send(t, lockMessage(lockAccepted, l.serial-1), frame{lockTag | keyboard, 32})
		x.pump()
		if !l.lock.pending || l.receiving {
			t.Fatal("wrong serial or reverse input")
		}
		x.send(t, lockMessage(lockAccepted, l.serial))
		x.pump()
		if l.lock.pending {
			t.Fatal("missing confirmation")
		}
		l.local(frame{keyboard, 32})
		l.local(frame{keyboard})
		l.local(frame{mouse})
		l.local(frame{keyboard, 2})
		x.expect(t, frame{lockTag | keyboard, 2})
		time.Sleep(time.Second)
		x.pump()
		x.expect(t, lockMessage(lockPulse, l.serial))
		x.send(t, lockMessage(lockEcho, l.serial))
		x.pump()
		l.local(frame{leave})
		x.expect(t, frame{lockTag | leave})
		time.Sleep(time.Hour)
		x.pump()
		if l.sending || l.lock.timer != nil || x.ctx.Err() != nil {
			t.Fatal("F12 or idle failure")
		}
		if push(42, 2) || push(0, -45) || !push(0, -20) {
			t.Fatal("second visit")
		}
		l.local(frame{enter})
		if got, err := read(x.wire); err != nil || got[0] != lockTag|enterAt {
			t.Fatal(got, err)
		}
		for range 3 {
			time.Sleep(time.Second)
			x.pump()
		}
		if x.ctx.Err() == nil {
			t.Fatal("unanswered request kept Windows captured")
		}
	})
}

func TestLockInputStatus(t *testing.T) {
	v := panelState{Connected: true, PeerLocked: true}
	if !strings.Contains(trayTip(v, false), "亮屏") {
		t.Fatal("wake only hint")
	}
	v.LockInput = true
	if !strings.Contains(trayTip(v, false), "控制 Mac 锁屏") || !strings.Contains(trayTip(v, true), "F12") {
		t.Fatal("Windows lock control hint")
	}
}

func TestLockInputDarkDisplay(t *testing.T) {
	b := isolatedWakePair(t)
	if setAllowLockInput(true) != nil || setAllowWake(true) != nil {
		t.Fatal("permission")
	}
	synctest.Test(t, func(t *testing.T) {
		x := lockSide(t, b, macOS)
		l := x.l
		if !parkForLockInput() {
			t.Fatal("lock refused")
		}
		x.expect(t, frame{lockStandby})
		x.dark = true
		const id = 12
		f := position(lockTag|enterAt, 96)
		le.PutUint16(f[3:], 35)
		le.PutUint32(f[5:], id)
		reject := reclaimPacket(id)
		reject[0] |= lockTag
		x.send(t, f, frame{lockTag | keyboard, 2}, frame{lockTag | mouse, 1})
		x.pump()
		if l.receiving || x.lights != 1 || len(x.screen.reports) != 1 || l.lock.waitDisplay == (frame{}) {
			t.Fatal("blind input during display wake")
		}
		time.Sleep(2 * time.Second)
		x.pump()
		x.expect(t, reject)
		if x.lights != 1 || l.lock.timer != nil || x.ctx.Err() != nil {
			t.Fatal("display timeout")
		}
		x.send(t, f)
		x.pump()
		x.expect(t, reject)
		if x.lights != 1 {
			t.Fatal("repeated display request")
		}
		time.Sleep(wakeCooldown)
		x.send(t, f, frame{lockTag | leave})
		x.pump()
		x.dark = false
		x.resumeLockEntry(l)
		if l.receiving || l.lock.timer != nil {
			t.Fatal("F12 did not cancel pending entry")
		}
		time.Sleep(wakeCooldown)
		x.dark = true
		x.send(t, f)
		x.pump()
		x.dark = false
		x.resumeLockEntry(l)
		x.expect(t, lockMessage(lockAccepted, id))
		if !l.receiving || x.lights != 3 {
			t.Fatal("wake did not resume the requested visit")
		}
		x.send(t, frame{lockTag | keyboard, 32})
		x.pump()
		for range 3 {
			time.Sleep(time.Second)
			x.pump()
		}
		if l.receiving || x.ctx.Err() == nil || x.screen.up != 2 || l.lock.timer != nil {
			t.Fatal("network interruption did not release input")
		}
	})
}

func TestLockInputQueueIsolation(t *testing.T) {
	q := new(inputQueue)
	expected := []frame{{pointerAt, 1}, {lockTag | pointerAt, 3}, {lockTag | mouse, 1}, {lockTag | pointerAt, 4}, {lockTag | pointerAt, 5}, {lockTag | keyboard, 32}, {lockTag | keyboard}}
	for _, p := range []frame{{pointerAt, 1}, {lockTag | pointerAt, 2}, {lockTag | pointerAt, 3}, {lockTag | mouse, 1}, {lockTag | pointerAt, 4}, {lockTag | pointerAt, 5}, {lockTag | keyboard, 32}, {lockTag | keyboard}} {
		q.push(p)
	}
	var batch [frameBytes * burstFrames]byte
	size, _ := q.take(&batch)
	if size != len(expected)*frameBytes {
		t.Fatal("coalescing changed order")
	}
	s := new(inputStream)
	s.lockInput.Store(true)
	size = s.standbyOnly(batch[:size])
	if size != (len(expected)-1)*frameBytes {
		t.Fatal("normal and tagged input mixed")
	}
	for i, p := range expected[1:] {
		if frame(batch[i*frameBytes:]) != p {
			t.Fatal("standby batch order", i)
		}
	}
	for _, p := range q.buf {
		if p[0] == lockTag|keyboard {
			t.Fatal("keyboard left in drained queue")
		}
	}
}
