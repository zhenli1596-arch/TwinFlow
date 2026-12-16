//go:build flow

package main

/*
#cgo CFLAGS: -fblocks -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework Carbon
#include <stdlib.h>
#include "flow.h"
*/
import "C"
import (
	"bytes"
	"context"
	"fmt"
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
		fmt.Println("CGEvent OK: constant pointer speed, click, drag, wheel direction, trackpad bypass, four edges, Mac key translation, Ctrl/Win swap, copy/paste, key repeat, release and disconnect. No events posted.")
		return
	}
	C.runApp()
}

// Called only by AppKit's main thread.
//
//export stopShare
func stopShare() { stopNetwork() }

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
	q.status(msg + "\n本机 IPv4   " + strings.Join(ips, "   "))
	startNetwork(peerUI{
		platform: macOS, enqueue: macUI, ask: q.confirm,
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
			if C.connectScreen(id, C.int(d.peer), name) == 0 {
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
		for _, d := range discover(bond{}) {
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
func (q quartz) enter(y uint16) error { return q.post(1, uint64(y)) }
func (q quartz) edge(dx, dy int16) int {
	motion := uint64(uint16(dx)) | uint64(uint16(dy))<<16
	return int(C.deliver(C.int(q), 2, C.uint64_t(motion)))
}
func (q quartz) reset() error { return q.post(0, 0) }
func (q quartz) report(key bool, b []byte) error {
	var a [8]byte
	copy(a[:], b)
	if key {
		return q.post(4, le.Uint64(a[:]))
	}
	return q.post(3, le.Uint64(a[:]))
}
func (q quartz) home(ratio int)       { _ = q.post(5, uint64(ratio)) }
func (q quartz) placed(side edgeSide) { _ = q.post(6, uint64(side)) }
func (q quartz) scrollPixels(v, h int16) error {
	return q.post(7, uint64(uint16(v))|uint64(uint16(h))<<16)
}

var macState inputs

// macMotion is only called at the main display boundary, before control moves.
//
//export macMotion
func macMotion(x, y, dx, dy, w, h C.int, arm *C.int) C.int {
	d := connected
	if d == nil || d.sending || d.receiving {
		return -1
	}
	armed := *arm != 0
	pos, cross := d.side.crossing(&armed, int(x), int(y), int(dx), int(dy), int(w), int(h))
	*arm = 0
	if armed {
		*arm = 1
	}
	if !cross {
		return -1
	}
	return C.int(edgeRatio(pos, d.side.span(int(w), int(h))))
}

// Only locally generated events from the temporary handoff tap reach here.
//
//export macForward
func macForward(kind, a, b C.int) {
	l := connected
	if l == nil {
		return
	}
	var f frame
	switch int(kind) {
	case 1:
		macState = inputs{}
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
func clipRead() (byte, []byte) {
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
		b = packFiles(paths)
	}
	return byte(k), b
}
func clipWrite(k byte, b []byte) bool {
	if k == filesItem {
		dir, err := fileCache()
		if err != nil {
			return false
		}
		paths, err := stageFiles(dir, b)
		if err != nil {
			return false
		}
		b = []byte(strings.Join(paths, "\x00"))
	}
	return C.clipWrite(C.int(k), unsafe.Pointer(&b[0]), C.int(len(b))) != 0
}
