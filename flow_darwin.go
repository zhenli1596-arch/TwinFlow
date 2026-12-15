//go:build flow

package main

/*
#cgo CFLAGS: -fblocks -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices
#include <stdlib.h>
#include "flow.h"
*/
import "C"
import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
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
		fmt.Println("CGEvent OK: constant pointer speed, click, drag, wheel direction, trackpad bypass, edge heights, Ctrl/Win swap, copy/paste, key repeat, release and disconnect. No events posted.")
		return
	}
	C.runApp()
}

// Called only by AppKit's main thread.
var stop context.CancelFunc

//export stopShare
func stopShare() {
	if stop != nil {
		stop()
		stop = nil
	}
}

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
func startShare(id C.int) {
	stopShare()
	ctx, cancel := context.WithCancel(context.Background())
	stop = cancel
	go serve(ctx, int(id))
}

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
func serve(ctx context.Context, id int) {
	q := quartz(id)
	rec, err := loadBond()
	if err != nil {
		q.status("无法读取配对记录。请停止接收并取消配对。")
		return
	}
	ln, e := net.Listen("tcp4", ":"+port)
	if e != nil {
		q.status("无法监听，请检查端口 49381")
		return
	}
	defer ln.Close()
	defer context.AfterFunc(ctx, func() { ln.Close() })()
	var advertise context.CancelFunc
	var finished chan struct{}
	restart := func() {
		if advertise != nil {
			advertise()
			<-finished
		}
		adv, cancel := context.WithCancel(ctx)
		advertise = cancel
		finished = make(chan struct{})
		go func(b bond, done chan struct{}) { defer close(done); announce(adv, b) }(rec, finished)
	}
	restart()
	defer func() { advertise() }()
	for ctx.Err() == nil {
		var ips []string
		for _, n := range targets() {
			ips = append(ips, n.IP.String())
		}
		msg := "等待 Windows 选择这台 Mac。请在两端核对数字。"
		if len(rec.Key) > 0 {
			msg = "等待 " + rec.Name + " 自动连接…"
		}
		if len(ips) == 0 {
			msg = "请先连接私人局域网。"
		}
		q.status(msg + "\n本机 IPv4   " + strings.Join(ips, "   "))
		raw, e := ln.Accept()
		if e != nil {
			return
		}
		peer := raw.RemoteAddr().(*net.TCPAddr).IP
		ip := raw.LocalAddr().(*net.TCPAddr).IP
		if !lan(ip) || !neighbors(peer, targets()) {
			raw.Close()
			continue
		}
		closeOnStop := context.AfterFunc(ctx, func() { raw.Close() })
		if len(rec.Key) == 0 {
			next, e := pairChannel(ctx, raw, true, myName(), q.confirm)
			closeOnStop()
			if e == nil && ctx.Err() == nil {
				next.Address = peer.String()
				if storeBond(ctx, next) != nil {
					q.status("保存配对失败，请在两端取消后重试。")
					return
				}
				rec = next
				restart()
			}
			continue
		}
		c := tls.Server(raw, linkTLS(rec.Key, true))
		c.SetDeadline(time.Now().Add(5 * time.Second))
		if c.HandshakeContext(ctx) == nil && ctx.Err() == nil {
			session, end := context.WithCancel(ctx)
			hello := frame{ready}
			q.status("已连接  " + rec.Name + "    ·    F12 返回 Windows")
			cl, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip})
			var done chan struct{}
			if err == nil {
				hello[3] = clipProtocol
				le.PutUint16(hello[1:], uint16(cl.Addr().(*net.TCPAddr).Port))
				done = make(chan struct{})
				go func() {
					defer close(done)
					acceptClip(session, cl, peer, clipKey(c), rec.Key, q)
				}()
			} else {
				q.clip(clipUnsupported)
			}
			receiveWithReady(c, q, hello)
			end()
			if done != nil {
				<-done
			}
			q.clip(clipUnavailable)
		}
		raw.Close()
		closeOnStop()
	}
}

var macClip struct {
	sync.Mutex
	buttons chan struct{}
}

//export flipClip
func flipClip() {
	macClip.Lock()
	defer macClip.Unlock()
	select {
	case macClip.buttons <- struct{}{}:
	default:
	}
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

func acceptClip(ctx context.Context, l *net.TCPListener, peer net.IP, key, pairKey []byte, q quartz) {
	defer l.Close()
	defer context.AfterFunc(ctx, func() { l.Close() })()
	q.clip(clipRetry)
	for ctx.Err() == nil {
		r, e := l.Accept()
		if e != nil {
			return
		}
		if !r.RemoteAddr().(*net.TCPAddr).IP.Equal(peer) {
			r.Close()
			continue
		}
		c := tls.Server(r, secure(key, true))
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if c.HandshakeContext(ctx) != nil {
			r.Close()
			continue
		}
		buttons := make(chan struct{}, 1)
		macClip.Lock()
		macClip.buttons = buttons
		macClip.Unlock()
		pairedClipboard(ctx, c, true, pairKey, buttons, q.clip)
		macClip.Lock()
		if macClip.buttons == buttons {
			macClip.buttons = nil
		}
		macClip.Unlock()
		if ctx.Err() == nil {
			q.clip(clipRetry)
		}
	}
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
