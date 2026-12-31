//go:build flow

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
)

type peerUI struct {
	platform platform
	// enqueue is called by workers. All callbacks except ask run on the
	// desktop thread, and are invalidated when the user pauses sharing.
	enqueue        func(func())
	ask            confirmation
	status         func(bond, string, bool)
	online         func(bond, *duplex) desktop
	offline        func()
	clip           func(clipView)
	lightDisplay   func()
	allowLockInput func() bool
}

type peerRun struct {
	peerUI
	ctx    context.Context
	cancel context.CancelFunc
	parked atomic.Bool
}
type peerLink struct {
	adapter string
	stream  *inputStream
	duplex
	buttons chan struct{}
	cancel  context.CancelFunc
	quiesce func()
	pairKey []byte
	lock    lockVisit
}

var network *peerRun
var connected *peerLink

func (a *peerRun) ui(f func()) {
	a.enqueue(a.guarded(f))
}

func (a *peerRun) guarded(f func()) func() {
	return func() {
		if network == a && a.ctx.Err() == nil && !a.parked.Load() {
			f()
		}
	}
}
func endLink() {
	if connected == nil {
		return
	}
	p := connected
	p.lock.stop()
	p.cancel()
	p.stopGames()
	_ = p.stop()
	connected = nil
	network.offline()
}
func stopNetwork() {
	if network == nil {
		return
	}
	network.cancel()
	endLink()
	network = nil
}
func startNetwork(ui peerUI, target string) {
	stopNetwork()
	ctx, cancel := context.WithCancel(context.Background())
	a := &peerRun{peerUI: ui, ctx: ctx, cancel: cancel}
	network = a
	go a.watch(target)
}
func chooseSide(s edgeSide) {
	if connected != nil {
		chooseLayout(alignment{side: s, sizes: connected.sizes})
	}
}
func chooseLayout(v alignment) {
	if l := connected; l != nil {
		if l.sending || l.receiving {
			return
		}
		if err := l.change(v); err != nil {
			l.cancel()
		}
	}
}
func toggleClip() {
	if connected != nil {
		select {
		case connected.buttons <- struct{}{}:
		default:
		}
	}
}

func listenHere(rec bond, local platform, target string) bool {
	if len(rec.Key) == 0 {
		return target == ""
	}
	if rec.Role == legacyRole {
		return local == macOS
	}
	return rec.Role == listenRole
}

func (a *peerRun) update(b bond, msg string, finished bool) {
	a.ui(func() { a.status(b, msg, finished) })
}
func (a *peerRun) watch(target string) {
	for a.ctx.Err() == nil && !a.parked.Load() {
		b, err := loadBond()
		if err != nil {
			a.update(b, "无法读取配对记录，请取消配对后重试。", true)
			return
		}
		server := listenHere(b, a.platform, target)
		var r connectionResult
		if server {
			r = a.listen(b)
		} else {
			addr := target
			if len(b.Key) > 0 && addr == "" {
				addr = b.Address
				if found := discover(a.ctx, b); len(found) > 0 {
					addr = found[0].Address
				}
				if a.ctx.Err() != nil || a.parked.Load() {
					return
				}
			}
			r = openSession(a.ctx, b, addr, a.ask)
		}
		if a.ctx.Err() != nil {
			if r.c != nil {
				r.c.NetConn().Close()
			}
			return
		}
		err = r.err
		if err == nil {
			err = a.session(r, server)
		}
		if a.ctx.Err() != nil || a.parked.Load() {
			return
		}
		b, _ = loadBond()
		// Only authenticated, previously approved devices auto-reconnect.
		waiting := errors.Is(err, errNoLAN) || errors.Is(err, errNoHardware)
		finished := errors.Is(err, rejected) || (len(b.Key) == 0 && !waiting)
		msg := "连接已断开，等待对方重新上线…"
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
			if _, isNet := err.(net.Error); !isNet {
				msg = err.Error()
			}
		}
		a.update(b, msg, finished)
		if finished {
			return
		}
		if !waiting {
			target = ""
		}
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (a *peerRun) listen(b bond) connectionResult {
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	changes, stopWatch := adapterChanges()
	defer stopWatch()
	nets := targets()
	if len(nets) == 0 {
		if physicalOnly() {
			return connectionResult{err: errNoHardware}
		}
		return connectionResult{err: errNoLAN}
	}
	incoming := make(chan acceptedSocket)
	var listening []lanAdapter
	// Changing policy cancels the previous listeners asynchronously.
	// Give their Close callbacks time to release the port before failing.
	for attempt := 0; attempt < 2 && len(listening) == 0; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return connectionResult{err: ctx.Err()}
			case <-time.After(150 * time.Millisecond):
			}
		}
		for _, n := range nets {
			ln, e := n.listen(ctx, port)
			if e != nil {
				continue
			}
			listening = append(listening, n)
			go n.serve(ctx, ln, incoming)
		}
	}
	if len(listening) == 0 {
		return connectionResult{err: errors.New("无法在可用网卡上监听 49381，请检查是否已打开另一份程序")}
	}
	announceCtx, stopAnnounce := context.WithCancel(ctx)
	defer stopAnnounce()
	go announce(announceCtx, b, listening)
	tick := time.NewTicker(adapterAudit(changes))
	defer tick.Stop()
	var deadline <-chan time.Time
	for ctx.Err() == nil {
		var in acceptedSocket
		select {
		case <-ctx.Done():
			return connectionResult{err: ctx.Err()}
		case <-deadline:
			return connectionResult{err: errors.New("等待对方重新连接…")}
		case <-tick.C:
		case <-changes:
		case in = <-incoming:
		}
		if in.raw == nil && in.err == nil {
			if deadline == nil && !slices.EqualFunc(nets, targets(), lanAdapter.same) {
				return connectionResult{err: errNoLAN}
			}
			continue
		}
		if in.err != nil {
			return connectionResult{err: in.err}
		}
		raw := in.raw
		src := raw.RemoteAddr().(*net.TCPAddr).IP
		if !raw.LocalAddr().(*net.TCPAddr).IP.Equal(in.nic.IP) || !in.nic.accepts(src, in.nic.index) || !in.nic.current() {
			raw.Close()
			continue
		}
		if len(b.Key) == 0 {
			next, e := pairChannel(ctx, raw, true, myName(), a.ask)
			if e != nil {
				return connectionResult{err: e}
			}
			next.Address = src.String()
			if storeBond(ctx, next) != nil {
				return connectionResult{err: errors.New("无法保存配对记录")}
			}
			b = next
			a.update(next, "配对成功，正在连接…", false)
			// The new peer already has our address. Keep the listening
			// socket open across pairing and the authenticated reconnect.
			stopAnnounce()
			deadline = time.After(8 * time.Second)
			continue
		}
		c := tls.Server(raw, linkTLS(b.Key, true))
		c.SetDeadline(time.Now().Add(5 * time.Second))
		if c.HandshakeContext(ctx) != nil {
			raw.Close()
			continue
		}
		b.Address = src.String()
		return connectionResult{c: c, rec: b, nic: in.nic}
	}
	return connectionResult{err: ctx.Err()}
}

const duplexProtocol = 4

// Feature bits in the reserved last byte of the v4 hello.
const layoutFeature = 1
const sizeFeature = 2
const screensFeature = 4

// 0.11 peers support RTT heartbeats and the extended file batch format.
const streamFeature = 8
const originFeature = 16
const pauseFeature = 32
const wakeFeature = 64
const sharedRTTFeature = 128

type layoutSupport struct{ seamless, calibratable, screens, extended, origins, pause, wake, sharedRTT, lockInput bool }

func greet(os platform, b bond, port int) frame {
	f := frame{ready, 0, 0, 0, duplexProtocol, byte(os), byte(b.Side), byte(b.Role), layoutFeature | sizeFeature | screensFeature | streamFeature | originFeature | pauseFeature | wakeFeature | sharedRTTFeature}
	if port >= 1024 {
		le.PutUint16(f[1:], uint16(port))
		f[3] = clipProtocol
	}
	return f
}

// Both ends must explicitly extend a legacy unidirectional bond before
// either starts forwarding input. Reuse its TLS identity and clipboard choice.
func authorizeUpgrade(ctx context.Context, c *tls.Conn, name string, ask confirmation) error {
	state := c.ConnectionState()
	data, err := state.ExportKeyingMaterial("TwinFlow mutual control v4", nil, 4)
	if err != nil {
		return err
	}
	pin := fmt.Sprintf("%08d", le.Uint32(data)%100000000)
	wait, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	response := make(chan bool, 1)
	c.SetReadDeadline(time.Now().Add(76 * time.Second))
	go func() {
		var p frame
		_, e := io.ReadFull(c, p[:])
		ok := e == nil && p == (frame{check, 1})
		if !ok {
			cancel()
		}
		response <- ok
	}()
	if !ask(wait, name, pin) || wait.Err() != nil || send(c, frame{check, 1}) != nil {
		return rejected
	}
	select {
	case yes := <-response:
		if yes {
			return nil
		}
	case <-wait.Done():
	}
	return rejected
}

func negotiatePeer(ctx context.Context, r connectionResult, server bool, os platform, port int, ask confirmation) (bond, platform, layoutSupport, error) {
	b, c, other := r.rec, r.c, r.hello
	hello := greet(os, b, port)
	if err := send(c, hello); err != nil {
		return b, 0, layoutSupport{}, err
	}
	if server {
		var err error
		if other, err = read(c); err != nil {
			return b, 0, layoutSupport{}, err
		}
	}
	peer := platform(other[5])
	if other[0] != ready || other[4] != duplexProtocol || !peer.valid() ||
		(other[7] != byte(legacyRole) && other[7] != byte(roleFor(!server))) {
		return b, 0, layoutSupport{}, errors.New("请将两端 TwinFlow 都更新到 0.7 或更高版本")
	}
	if b.Role == legacyRole || other[7] == byte(legacyRole) {
		if err := authorizeUpgrade(ctx, c, b.Name, ask); err != nil {
			return b, 0, layoutSupport{}, err
		}
	}
	b.Role = roleFor(server)
	if !server {
		b.Side = edgeSide(other[6]).opposite()
	}
	if !b.Side.valid() {
		b.Side = initialSide(os, peer, server)
	}
	// A 0.7 peer ignores the feature byte and must not receive new frames.
	seamless := other[8]&layoutFeature != 0
	support := layoutSupport{seamless: seamless, calibratable: seamless && other[8]&sizeFeature != 0}
	support.extended = other[8]&streamFeature != 0
	support.sharedRTT = support.extended && other[8]&sharedRTTFeature != 0
	support.screens = support.calibratable && other[8]&screensFeature != 0
	support.origins = support.screens && other[8]&originFeature != 0
	support.pause = other[8]&pauseFeature != 0
	support.wake = seamless && other[8]&wakeFeature != 0
	support.lockInput = support.wake && support.sharedRTT && os != peer && c.ConnectionState().NegotiatedProtocol == lockProtocol
	if !support.calibratable || !b.Sizes.valid() {
		b.Sizes = calibration{}
	}
	if seamless {
		b.Shift = min(65535, max(-65535, b.Shift))
		if server {
			v := alignment{side: b.Side, shift: b.Shift, sizes: b.Sizes}
			if err := send(c, v.reverse().packet(placementCommit)); err != nil {
				return b, 0, layoutSupport{}, err
			}
		} else {
			layout, err := read(c)
			if err != nil {
				return b, 0, layoutSupport{}, err
			}
			v := readAlignment(layout)
			if layout[0] != placementCommit || v.side != b.Side || !v.valid(support.calibratable) {
				return b, 0, layoutSupport{}, errors.New("对方的屏幕排列无效")
			}
			b.Shift, b.Sizes = v.shift, v.sizes
		}
	}
	return b, peer, support, nil
}

func (a *peerRun) session(r connectionResult, server bool) error {
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	c := r.c
	defer c.NetConn().Close()
	defer context.AfterFunc(ctx, func() { c.NetConn().Close() })()
	nic := r.nic
	changes, stopWatch := adapterChanges()
	if !nic.IP.Equal(c.LocalAddr().(*net.TCPAddr).IP) || !nic.current() {
		stopWatch()
		return errNoLAN
	}
	normal, stopNormal := context.WithCancel(ctx)
	defer stopNormal()
	go func() {
		defer stopWatch()
		tick := time.NewTicker(adapterPoll)
		defer tick.Stop()
		lastAudit := time.Now()
		for {
			select {
			case <-normal.Done():
				return
			case <-changes:
			case now := <-tick.C:
				if changes != nil && now.Sub(lastAudit) < adapterAudit(changes) && nic.stillBound() {
					continue
				}
			}
			if !nic.current() {
				cancel()
				return
			}
			lastAudit = time.Now()
		}
	}()
	var listener *net.TCPListener
	port := 0
	if server {
		listener, _ = nic.listen(ctx, "0")
		if listener != nil {
			defer listener.Close()
			port = listener.Addr().(*net.TCPAddr).Port
		}
	}
	rec, other, support, err := negotiatePeer(ctx, r, server, a.platform, port, a.ask)
	if err != nil {
		return err
	}
	if err = changeBond(ctx, rec.Key, func(b *bond) {
		b.Role, b.Side, b.Address = rec.Role, rec.Side, rec.Address
		if support.seamless {
			b.Shift = rec.Shift
		}
		if support.calibratable {
			b.Sizes = rec.Sizes
		}
	}); err != nil {
		return err
	}
	stream := &inputStream{wake: make(chan struct{}, 1), cancel: cancel, start: time.Now(), quiet: normal.Done()}
	if support.sharedRTT {
		stream.pulse = pulseEcho
		if server {
			stream.pulse = pulseLead
		}
	}
	l := &peerLink{stream: stream, adapter: nic.label(), buttons: make(chan struct{}, 1), cancel: cancel, pairKey: rec.Key}
	l.lock.supported = support.lockInput
	l.quiesce = func() {
		stopNormal()
		c.SetReadDeadline(time.Time{})
		if tcp, ok := c.NetConn().(*net.TCPConn); ok {
			_ = tcp.SetKeepAlive(false)
		}
		if listener != nil {
			listener.Close()
		}
	}
	if !support.seamless {
		rec.Shift = 0
	}
	l.duplex = duplex{server: server, peer: other, seamless: support.seamless, screens: support.screens,
		wake:        wakeState{supported: support.wake},
		arrangement: arrangement{alignment: alignment{side: rec.Side, shift: rec.Shift, sizes: rec.Sizes}, calibratable: support.calibratable},
		emit:        stream.emit,
		waitLayout:  support.origins && !server,
		save: func(v alignment) error {
			return changeBond(ctx, rec.Key, func(b *bond) {
				b.Side, b.Shift = v.side, v.shift
				if server && support.origins && l.arrangement.ready() {
					a := l.arrangement
					a.alignment = v
					b.rememberLayout(a)
				}
				if support.calibratable {
					b.Sizes = v.sizes
				}
			})
		},
	}
	if server && support.origins {
		l.restoreLayout = func(a arrangement) alignment { return a.restored(rec.Layouts) }
	}
	// Dispatch in order with the input stream. If the peer disappears
	// before the desktop thread catches up, skip stale input entirely.
	a.ui(func() {
		if ctx.Err() != nil {
			return
		}
		opt := options()
		l.control = controlState{syncPause: support.pause, local: opt.CrossingPaused}
		connected = l
		l.screen = a.online(rec, &l.duplex)
		if l.screen == nil {
			connected = nil
			cancel()
			msg := "无法启动键鼠共享，请重新连接。"
			if a.platform == macOS {
				msg = "无法监听屏幕边缘，请检查辅助功能和输入监控权限，再点开始共享。"
			}
			a.status(rec, msg, true)
			return
		}
		if l.control.local {
			l.announcePause()
		}
		if l.refreshDisplay() != nil {
			cancel()
			return
		}
		l.screen.placed(rec.Side)
		l.configureGames(opt)
	})
	defer func() {
		cancel()
		// A locked receiver still needs to release held input on disconnect.
		a.enqueue(func() {
			if network == a && connected == l {
				endLink()
			}
		})
	}()
	go stream.transmit(ctx, c, support.extended)
	show := func(v clipView) {
		a.ui(func() {
			if connected == l && normal.Err() == nil {
				a.clip(v)
			}
		})
	}
	if server && listener != nil || !server && r.hello[3] == clipProtocol && le.Uint16(r.hello[1:]) >= 1024 {
		go runClipboard(normal, c, nic, listener, r.hello, rec.Key, l.buttons, show, support.extended)
	} else {
		show(clipUnsupported)
	}
	return a.receiveControl(ctx, l, c, support, nic.current)
}

func (a *peerRun) receiveControl(ctx context.Context, l *peerLink, c net.Conn, support layoutSupport, validAdapter func() bool) error {
	stream, cancel := l.stream, l.cancel
	var inbox inputQueue
	// One queued UI callback per burst. Drain a bounded batch to yield to
	// local events. The last pop re-arms the empty-to-nonempty notification.
	var drain func()
	drain = func() {
		for range 32 {
			f, ok, more := inbox.pop()
			if !ok || network != a || connected != l || ctx.Err() != nil {
				return
			}
			// Frames queued before lock may be in this same batch. Never
			// interpret an ordinary desktop event as a lock-screen event.
			var err error
			if stream.quieted() {
				if stream.lockInput.Load() && lockFrame(f) {
					err = a.lockedFrame(l, f)
				}
			} else if !a.parked.Load() {
				err = l.incomingFrame(f)
			}
			if err != nil {
				cancel()
				return
			}
			if !more {
				return
			}
		}
		go a.enqueue(drain)
	}
	var lastWake time.Time
	for {
		f, e := stream.readControl(c)
		if e != nil {
			return e
		}
		offer := support.lockInput && a.platform == windowsOS && f == (frame{lockStandby})
		if offer || (support.wake && f == (frame{wakeStandby})) {
			if stream.quieted() {
				return nil // both computers locked
			}
			stream.lockInput.Store(offer)
			l.quiesce()
			a.ui(func() {
				if connected == l && ctx.Err() == nil {
					if offer {
						l.wake.control = true
						l.emit = l.emitLocked
					}
					if !l.peerStandby() {
						cancel()
						return
					}
					a.clip(clipLocked)
				}
			})
			continue
		}
		if stream.quieted() && stream.lockInput.Load() {
			if !lockFrame(f) {
				continue
			}
			if (f[0] == lockTag|enter || f[0] == lockTag|enterAt) && !validAdapter() {
				return errNoLAN
			}
		} else if stream.quieted() {
			if a.parked.Load() {
				// Leave margin for network jitter between two permitted pushes.
				if support.wake && f == (frame{wakeRequest}) && time.Since(lastWake) >= wakeCooldown/2 {
					lastWake = time.Now()
					if !validAdapter() {
						return errNoLAN
					}
					a.requestDisplay(ctx, l, lastWake)
				}
			} else if f == (frame{wakeReceipt}) {
				stream.receipt.Store(false)
			}
			continue
		} else if f[0]&lockTag != 0 {
			// An extension frame before standby is never a queued visit.
			continue
		} else if f[0] == ping {
			if support.extended {
				stream.heartbeat(f)
			}
			continue
		}
		notify, ok := inbox.push(f)
		if !ok {
			return errors.New("接收队列已满，正在重新连接…")
		}
		if notify {
			a.enqueue(drain)
		}
	}
}

func runClipboard(ctx context.Context, control *tls.Conn, nic lanAdapter, ln *net.TCPListener, hello frame, pairKey []byte, buttons chan struct{}, show func(clipView), extended bool) {
	peer := control.RemoteAddr().(*net.TCPAddr).IP
	key := clipKey(control)
	addr := net.JoinHostPort(peer.String(), strconv.Itoa(int(le.Uint16(hello[1:]))))
	d := nic.tcpDialer(5 * time.Second)
	dial := tls.Dialer{NetDialer: &d, Config: secure(key, false)}
	if ln != nil {
		defer context.AfterFunc(ctx, func() { ln.Close() })()
	}
	for ctx.Err() == nil {
		show(clipRetry)
		var s net.Conn
		var err error
		if ln != nil {
			raw, e := ln.Accept()
			if e != nil {
				return
			}
			if !raw.RemoteAddr().(*net.TCPAddr).IP.Equal(peer) {
				raw.Close()
				continue
			}
			c := tls.Server(raw, secure(key, true))
			c.SetDeadline(time.Now().Add(4 * time.Second))
			if c.HandshakeContext(ctx) != nil {
				raw.Close()
				continue
			}
			s = c
		} else {
			s, err = dial.DialContext(ctx, "tcp4", addr)
		}
		if err == nil {
			pairedClipboard(ctx, s, ln != nil, pairKey, buttons, show, extended)
		}
		show(clipRetry)
		if ln == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		select {
		case <-buttons:
		default:
		}
	}
}
