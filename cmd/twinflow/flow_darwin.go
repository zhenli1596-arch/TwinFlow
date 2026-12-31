//go:build flow

package main

/*
#cgo CFLAGS: -fblocks -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework Carbon -framework IOKit -framework UniformTypeIdentifiers
#include <stdlib.h>
#include "flow.h"
*/
import "C"
import (
	"twinhi.d/local/internal/clipboard"

	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"
)

func init() { runtime.LockOSThread() }
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--clipboard-test" {
		if result := C.testPasteboard(); result != 0 {
			fmt.Fprintln(os.Stderr, "Private pasteboard test failed:", int(result))
			os.Exit(1)
		}
		fmt.Println("Private macOS pasteboard OK: text and two file URLs. System clipboard untouched.")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--self-test" {
		if result := C.testInput(); result != 0 {
			fmt.Fprintln(os.Stderr, "CGEvent check failed:", int(result))
			os.Exit(1)
		}
		fmt.Println("CGEvent OK: constant pointer speed, click, drag, wheel direction, trackpad bypass, four edges, negative display coordinates, cursor parking and return, Mac key translation, Ctrl/Win swap, copy/paste, key repeat, release, disconnect and simulated lock transitions. No events posted.")
		return
	}
	C.runApp()
}

// Called only by AppKit's main thread.
//
//export stopShare
func stopShare() { stopNetwork() }

//export macParkWake
func macParkWake() C.int {
	if parkForWake() {
		return 1
	}
	return 0
}

//export macStopParked
func macStopParked() { stopParkedWake() }

//export macParkLockInput
func macParkLockInput() C.int {
	if parkForLockInput() {
		macState = inputs{}
		return 1
	}
	return 0
}

//export macEndLockVisit
func macEndLockVisit() {
	if network != nil && network.parked.Load() {
		localPointer(0, 0, true)
	}
}

//export macResumeLockVisit
func macResumeLockVisit() {
	if network != nil && connected != nil {
		network.resumeLockEntry(connected)
	}
}

//export macLockInputAllowed
func macLockInputAllowed() C.int {
	if b, err := loadBond(); err == nil && len(b.Key) != 0 && b.AllowLockInput {
		return 1
	}
	return 0
}

//export macSetLockInput
func macSetLockInput(on C.int) C.int {
	if setAllowLockInput(on != 0) == nil {
		return 1
	}
	return 0
}

//export macLockCompatible
func macLockCompatible() C.int {
	if connected != nil && connected.lock.supported {
		return 1
	}
	return 0
}

//export macPeerLocked
func macPeerLocked() C.int {
	if connected != nil && connected.wake.peerLocked {
		return 1
	}
	return 0
}

//export macWakeAllowed
func macWakeAllowed() C.int {
	if b, err := loadBond(); err == nil && b.AllowWake {
		return 1
	}
	return 0
}

//export macSetWake
func macSetWake(on C.int) C.int {
	if setAllowWake(on != 0) == nil {
		return 1
	}
	return 0
}

var macQueue = make(chan func(), 128)

func macUI(f func()) { macQueue <- f; C.enqueueUI() }

//export macDispatch
func macDispatch() { (<-macQueue)() }

func protect(data []byte, seal bool) ([]byte, error) { return data, nil }

//export bondState
func bondState() C.int {
	rec, e := loadBond()
	if e != nil {
		return -1
	}
	if len(rec.Key) > 0 {
		return 1
	}
	return 0
}

//export forgetDevice
func forgetDevice() C.int {
	stopShare()
	if storeBond(context.Background(), bond{}) != nil {
		return 0
	}
	return 1
}

//export hardwareMode
func hardwareMode() C.int {
	if physicalOnly() {
		return 1
	}
	return 0
}

//export changeHardwareMode
func changeHardwareMode(mode C.int) C.int {
	if setPhysicalOnly(mode != 0) != nil {
		return 0
	}
	return 1
}

//export startShare
func startShare(id C.int, addr *C.char) {
	q := quartz(id)
	target := ""
	if addr != nil {
		target = C.GoString(addr)
	}
	rec, _ := loadBond()
	msg := "等待对方选择这台电脑，也可点「选择设备」主动连接。"
	if len(rec.Key) > 0 {
		msg = "正在重连 " + rec.Name + "…"
	}
	if target != "" {
		msg = "正在连接…"
	}
	var ips []string
	for _, n := range targets() {
		ips = append(ips, n.IP.String())
	}
	if len(ips) > 0 {
		msg += "\n本机 IPv4   " + strings.Join(ips, "   ")
	}
	q.status(msg)
	startNetwork(peerUI{
		platform: macOS, enqueue: macUI, ask: q.confirm,
		lightDisplay:   func() { C.lightLockedDisplay() },
		allowLockInput: func() bool { return C.acceptLockInput() != 0 },
		status: func(b bond, msg string, finished bool) {
			if finished {
				message := C.CString(msg)
				C.sharingEnded(id, message)
				C.free(unsafe.Pointer(message))
				return
			}
			q.status(msg)
		},
		online: func(b bond, d *duplex) desktop {
			name := C.CString(b.Name)
			defer C.free(unsafe.Pointer(name))
			adapter := C.CString(connected.adapter)
			defer C.free(unsafe.Pointer(adapter))
			if C.connectScreen(id, C.int(d.peer), name, adapter) == 0 {
				return nil
			}
			return q
		},
		offline: func() { C.disconnectScreen(id); q.clip(clipUnavailable) },
		clip:    q.clip,
	}, target)
}

//export searchPeers
func searchPeers(id C.int) {
	go func() {
		var items []string
		for _, d := range discover(context.Background(), bond{}) {
			items = append(items, d.Address+" "+d.Name)
		}
		list := C.CString(strings.Join(items, "\n"))
		defer C.free(unsafe.Pointer(list))
		C.nearbyMenu(id, list)
	}()
}

//export setLayout
func setLayout(side C.int) { chooseSide(edgeSide(side)) }

//export flipClip
func flipClip() { toggleClip() }

var approval struct {
	sync.Mutex
	next  int
	reply chan bool
}

//export answerPair
func answerPair(token C.int, yes C.int) {
	approval.Lock()
	defer approval.Unlock()
	if int(token) == approval.next && approval.reply != nil {
		select {
		case approval.reply <- yes != 0:
		default:
		}
	}
}
func (q quartz) confirm(ctx context.Context, name, pin string) bool {
	ch := make(chan bool, 1)
	approval.Lock()
	approval.next++
	token := approval.next
	approval.reply = ch
	approval.Unlock()
	message := C.CString(fmt.Sprintf("%s %s   ·   %.16s", pin[:4], pin[4:], name))
	C.promptPair(C.int(q), C.int(token), message)
	C.free(unsafe.Pointer(message))
	defer C.promptPair(C.int(q), C.int(token), nil)
	select {
	case ok := <-ch:
		return ok
	case <-ctx.Done():
		return false
	}
}

type quartz int

func (q quartz) status(msg string) {
	p := C.CString(msg)
	defer C.free(unsafe.Pointer(p))
	C.statusText(C.int(q), p)
}
func (q quartz) post(op int, v uint64) error {
	if C.deliver(C.int(q), C.int(op), C.uint64_t(v)) < 0 {
		return fmt.Errorf("已停用或权限失效")
	}
	return nil
}
func (l landing) packed() uint64 { return uint64(l.ratio) | uint64(l.inset)<<16 }

// The wire uses normalized coordinates; Quartz accepts signed global points.
func quartzPoint(x, y int) uint64 {
	x, y = connected.here.native(x, y)
	return uint64(uint32(x)) | uint64(uint32(y))<<32
}
func (q quartz) enter(l landing) error {
	if network == nil || !network.parked.Load() {
		signalClipboard()
	}
	if l.absolute != nil {
		return q.post(9, quartzPoint(l.absolute.pixels()))
	}
	return q.post(1, l.packed())
}
func (q quartz) moveTo(x, y int) error { return q.post(8, quartzPoint(x, y)) }
func (q quartz) display() display {
	var w, h, g, mask C.int
	C.localDisplay(&w, &h, &g, &mask)
	m := newDisplay(int(w), int(h), 96, int(g), byte(mask))
	return m.detectScreens()
}

//export refreshMacDisplay
func refreshMacDisplay() {
	if l := connected; l != nil && l.refreshDisplay() != nil {
		l.cancel()
	}
}
func (q quartz) edge(dx, dy int16) int {
	motion := uint64(uint16(dx)) | uint64(uint16(dy))<<16
	return int(C.deliver(C.int(q), 2, C.uint64_t(motion)))
}

var macCopyHeld bool

func (q quartz) reset() error {
	macCopyHeld = false
	if network == nil || !network.parked.Load() {
		signalClipboard()
	}
	return q.post(0, 0)
}
func (q quartz) report(key bool, b []byte) error {
	var a [8]byte
	copy(a[:], b)
	if key {
		if network != nil && network.parked.Load() {
			return q.post(4, le.Uint64(a[:]))
		}
		// An already forwarded Ctrl/Command+C or X may change the
		// pasteboard. Ignore the repeated held-key confirmations.
		copyDown := a[0]&0x99 != 0 && (bytes.IndexByte(a[2:], 6) >= 0 || bytes.IndexByte(a[2:], 27) >= 0)
		if copyDown && !macCopyHeld {
			signalClipboard()
		}
		macCopyHeld = copyDown
		return q.post(4, le.Uint64(a[:]))
	}
	return q.post(3, le.Uint64(a[:]))
}
func (q quartz) home(l landing) {
	signalClipboard()
	if l.absolute != nil {
		_ = q.post(10, quartzPoint(l.absolute.pixels()))
		return
	}
	_ = q.post(5, l.packed())
}
func (q quartz) placed(side edgeSide) { _ = q.post(6, uint64(side)) }
func (q quartz) pauseChanged()        { _ = q.post(11, 0) }
func (q quartz) inputReleased() bool  { return C.inputReleased() != 0 }
func (q quartz) scrollPixels(v, h int16) error {
	return q.post(7, uint64(uint16(v))|uint64(uint16(h))<<16)
}

var macState inputs

//export macLocalPointer
func macLocalPointer(dx, dy, down C.int) {
	localPointer(int(dx), int(dy), down != 0)
}

// macMotion sees physical motion on the home display before control moves.
//
//export macMotion
func macMotion(x, y *C.int, dx, dy, w, h C.int, arm *C.int) C.int {
	d := connected
	if d == nil || d.sending || d.receiving || network.parked.Load() {
		return -1
	}
	armed := *arm != 0
	pos, cross := d.crossing(&armed, int(*x), int(*y), int(dx), int(dy), int(w), int(h))
	*arm = 0
	if armed {
		*arm = 1
	}
	if !cross {
		return -1
	}
	// Use the clamped position on the originating display before enter
	// replaces the traversal with the remote pointer's coordinates.
	if ax, ay, ok := d.routeAnchor(); ok {
		*x, *y = C.int(ax), C.int(ay)
	}
	return C.int(edgeRatio(pos, d.side.span(int(w), int(h))))
}

// Only locally generated events from the temporary handoff tap reach here.
//
//export macForward
func macForward(kind, a, b C.int) {
	l := connected
	if l == nil || network.parked.Load() {
		return
	}
	var f frame
	switch int(kind) {
	case 1:
		signalClipboard()
		macState = inputs{}
		C.controlClock(heldInterval)
		f = position(enter, int(a))
	case 2:
		macState = inputs{}
		f = frame{leave}
	case 3:
		f = macState.move(int(a), int(b), 0, 0)
	case 4:
		if a < 0 || a > 4 {
			return
		}
		shift := uint(a) * 2
		if b == 0 {
			shift++
		}
		f = macState.move(0, 0, 1<<shift, 0)
	case 5:
		f = frame{mouse, macState.buttons, 0, 0, 0, 0, byte(a), byte(b)}
	case 6:
		var ok bool
		if f, ok = macState.usage(byte(a), b != 0); !ok {
			return
		}
	case 7:
		if macState.slowWatch() {
			C.controlClock(restInterval)
			return
		}
		f = macState.keyboardReport()
		if f[3] < 4 {
			return
		}
	case 8:
		f = position(preciseScroll, min(32767, max(-32767, int(a))))
		le.PutUint16(f[3:], uint16(min(32767, max(-32767, int(b)))))
	default:
		return
	}
	if kind != 7 && macState.resumeWatch() {
		C.controlClock(heldInterval)
	}
	l.local(f)
}

func (q quartz) clip(v clipView) {
	message := C.CString(v.message())
	defer C.free(unsafe.Pointer(message))
	enabled, checked := 0, 0
	if v.clickable() {
		enabled = 1
	}
	if v.checked() {
		checked = 1
	}
	if v == clipWaiting {
		checked = -1
	}
	C.clipStatus(C.int(q), C.int(enabled), C.int(checked), message)
}

func clipVersion() int64 { return int64(C.clipVersion()) }
func clipRead(extended bool) (byte, []byte) {
	var ptr unsafe.Pointer
	var n C.int
	k := C.clipRead(&ptr, &n)
	if ptr == nil {
		return byte(k), nil
	}
	defer C.free(ptr)
	b := C.GoBytes(ptr, n)
	if byte(k) == filesItem {
		fields := bytes.Split(b, []byte{0})
		paths := make([]string, len(fields))
		for j, p := range fields {
			paths[j] = string(p)
		}
		b = packSelection(paths, extended)
	}
	return byte(k), b
}
func clipWrite(ctx context.Context, k byte, b []byte) bool {
	if k == filesItem {
		dir, err := clipboard.FileCache()
		if err != nil {
			return false
		}
		paths, err := clipboard.StageFiles(dir, b)
		if err != nil {
			return false
		}
		for j, path := range paths {
			if st, e := os.Stat(path); e == nil && st.IsDir() {
				paths[j] += "/"
			}
		}
		b = []byte(strings.Join(paths, "\x00"))
	}
	return ctx.Err() == nil && C.clipWrite(C.int(k), unsafe.Pointer(&b[0]), C.int(len(b))) != 0
}

// All sheet interactions run on AppKit's thread. Only the final choice is
// shared, so cancelling a drag never writes a partial arrangement.
var sheet struct {
	owner *peerLink
	plan  arrangement
	drag  *layoutDrag
}

//export layoutIssue
func layoutIssue() C.int {
	if connected != nil && !connected.waitLayout && connected.blockedLayout() {
		if connected.mapSet.overlap {
			return 1
		}
		return 2
	}
	return 0
}

//export canArrange
func canArrange() C.int {
	if connected != nil && !connected.waitLayout && connected.arrangement.ready() && !connected.sending && !connected.receiving {
		return 1
	}
	return 0
}

//export previewSizes
func previewSizes(local, peer *C.char) C.int {
	if !sheet.plan.calibratable {
		return 0
	}
	sizes, ok := parseCalibration(C.GoString(local), C.GoString(peer))
	if !ok {
		return 0
	}
	if sheet.plan.sizes != sizes {
		sheet.plan.pin = image.Point{}
	}
	sheet.plan.sizes = sizes
	sheet.drag = nil
	return 1
}

//export layoutSheetEvent
func layoutSheetEvent(op C.int, px, py C.double, out *C.LayoutPreview) C.int {
	box := tile{16, 14, 448, 200}
	x, y := float64(px), float64(py)
	switch op {
	case 1: // begin
		if canArrange() == 0 {
			return 0
		}
		sheet.owner, sheet.plan, sheet.drag = connected, connected.arrangement, nil
	case 2:
		sheet.drag = beginDrag(sheet.plan, box, x, y)
		if sheet.drag == nil {
			return 0
		}
	case 3, 4:
		if sheet.drag == nil {
			return 0
		}
		sheet.plan = sheet.drag.moved(box, x, y)
		if op == 4 {
			sheet.drag = nil
		}
	case 5: // centre
		sheet.plan.shift = 0
		sheet.plan.pin = image.Point{}
		sheet.drag = nil
	case 6, 7: // finish, cancel
		apply := op == 6 && sheet.owner != nil && connected == sheet.owner && canArrange() != 0
		a := sheet.plan
		sheet.owner, sheet.drag = nil, nil
		sheet.plan = arrangement{}
		if apply {
			chooseLayout(a.alignment)
		}
		return 1
	case 8: // offline preview
		sheet.plan = previewGroups()
	}
	if !sheet.plan.ready() {
		return 0
	}
	if out == nil {
		return 1
	}
	return writePreview(sheet.plan, sheet.plan.diagram(box), out)
}

// The settings overview reads the committed layout only. Opening, dragging or
// cancelling the sheet must never alter the overview or its data source.
//
//export layoutOverview
func layoutOverview(example C.int, w, h C.double, out *C.LayoutPreview) C.int {
	var a arrangement
	switch {
	case example == 1:
		a = previewArrangement()
	case example == 2:
		a = previewGroups()
	case connected != nil:
		a = connected.arrangement
	}
	if !a.ready() || w <= 0 || h <= 0 || out == nil {
		return 0
	}
	return writePreview(a, a.overview(float64(w), float64(h)), out)
}

// Unlike the draggable canvas, a thumbnail can fit the current orientation.
func (a arrangement) overview(width, height float64) diagram {
	g := a.diagram(tile{0, 0, width, height})
	left, top := min(g.home.x, g.peer.x), min(g.home.y, g.peer.y)
	dx := max(g.home.x+g.home.w, g.peer.x+g.peer.w) - left
	dy := max(g.home.y+g.home.h, g.peer.y+g.peer.h) - top
	k := min(width/dx, height/dy)
	x := func(v float64) float64 { return (width-dx*k)/2 + (v-left)*k }
	y := func(v float64) float64 { return (height-dy*k)/2 + (v-top)*k }
	for _, r := range []*tile{&g.home, &g.peer} {
		*r = tile{x(r.x), y(r.y), r.w * k, r.h * k}
	}
	g.scale *= k
	g.from, g.to = vector{x(g.from.x), y(g.from.y)}, vector{x(g.to.x), y(g.to.y)}
	return g
}

func writePreview(a arrangement, g diagram, out *C.LayoutPreview) C.int {
	*out = C.LayoutPreview{}
	parts, lines := g.parts(a)
	if len(parts) > len(out.tiles) || len(lines) > len(out.lines) {
		return 0
	}
	out.count, out.joins = C.int(len(parts)), C.int(len(lines))
	if a.grouped() && len(lines) == 0 && a.desks().overlap {
		out.overlap = 1
	}
	for i, r := range parts {
		v := &out.tiles[i]
		v.x, v.y, v.width, v.height = C.double(r.x), C.double(r.y), C.double(r.w), C.double(r.h)
		v.number = C.int(r.number)
		if r.peer {
			v.peer = 1
		}
	}
	for i, l := range lines {
		v := &out.lines[i]
		v.fromX, v.fromY, v.toX, v.toY = C.double(l.from.x), C.double(l.from.y), C.double(l.to.x), C.double(l.to.y)
	}
	if a.calibratable {
		out.canCalibrate = 1
	}
	left, right, physical := a.physicalSizes()
	if physical {
		out.physical = 1
	}
	for i, r := range [2]tile{g.home, g.peer} {
		m := [2]display{a.here, a.there}[i]
		p := [2]panelSize{left, right}[i]
		manual := [2]int{a.sizes.Local, a.sizes.Peer}[i]
		l := m.logicalSize()
		w, h := float64(l.w), float64(l.h)
		if physical {
			w, h = float64(p.Width)/100, float64(p.Height)/100
		}
		out.screens[i] = C.LayoutScreen{x: C.double(r.x), y: C.double(r.y), width: C.double(r.w), height: C.double(r.h),
			labelWidth: C.double(w), labelHeight: C.double(h), automaticInches: C.double(m.panel.Inches10()) / 10,
			manualInches: C.double(manual) / 10}
	}
	return 1
}

func clipNotified() bool  { return false }
func clipboardIdle() bool { return C.clipboardIdle() != 0 }

//export connectionLabel
func connectionLabel() *C.char { return C.CString(linkSummary()) }

//export macPauseMode
func macPauseMode() C.int { return C.int(crossingMode()) }

//export macSetPause
func macSetPause(paused C.int) C.int {
	if setCrossingPaused(paused != 0) != nil {
		return 0
	}
	return 1
}

//export menuOptions
func menuOptions() *C.char {
	opt := options()
	var choices [][2]string
	for _, c := range adapterChoices(opt.Interface) {
		choices = append(choices, [2]string{c.name, c.label})
	}
	b, _ := json.Marshal(struct {
		localOptions
		Choices [][2]string
	}{opt, choices})
	return C.CString(string(b))
}

//export menuOption
func menuOption(value C.int, name *C.char) C.int {
	var err error
	if name != nil {
		err = chooseAdapter(C.GoString(name))
	} else {
		opt := options()
		switch v := int(value); v {
		case 0, 1:
			opt.Folders = v == 1
		case 4, 16, 64:
			opt.MiB = v
		default:
			return 0
		}
		err = saveOptions(opt)
	}
	if err != nil {
		return 0
	}
	return 1
}

//export settingsReady
func settingsReady() { cleanAfterLaunch() }
