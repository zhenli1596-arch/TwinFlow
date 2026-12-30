//go:build flow

package main

import (
	"twinhi.d/local/internal/clipboard"

	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
	"unicode/utf8"
)

func clipKey(c *tls.Conn) []byte {
	st := c.ConnectionState()
	k, e := st.ExportKeyingMaterial("TwinFlow clipboard v2", nil, 32)
	if e != nil {
		panic(e)
	}
	return k
}

type item struct {
	k byte
	b []byte
}

func validClip(i item) bool {
	if len(i.b) == 0 || len(i.b) > clipboard.MaxBatch || (i.k != filesItem && len(i.b) > clipboard.Limit) {
		return false
	}
	switch i.k {
	case filesItem:
		return clipboard.ValidFiles(i.b)
	case clipControl:
		return len(i.b) == 1 && clipMode(i.b[0]) <= clipOn
	case 1:
		return utf8.Valid(i.b) && bytes.IndexByte(i.b, 0) < 0
	case 2:
		return clipboard.ValidPNG(i.b)
	}
	return false
}
func readClip(r io.Reader) (item, error) {
	return readClipData(r, false, nil)
}
func readClipData(r io.Reader, extended bool, progress func(int)) (item, error) {
	var h [5]byte
	if _, e := io.ReadFull(r, h[:]); e != nil {
		return item{}, e
	}
	n := le.Uint32(h[1:])
	limit := uint32(clipboard.Limit)
	if extended && h[0] == filesItem {
		limit = clipboard.MaxBatch
	}
	if n == 0 || n > limit || h[0] < 1 || h[0] > clipControl || (h[0] == clipControl && n != 1) {
		return item{}, errors.New("invalid clipboard header")
	}
	i := item{h[0], make([]byte, n)}
	for pos := 0; pos < int(n); {
		end := min(pos+(256<<10), int(n))
		if _, e := io.ReadFull(r, i.b[pos:end]); e != nil {
			return item{}, e
		}
		pos = end
		if progress != nil && n >= 1<<20 {
			progress(pos * 100 / int(n))
		}
	}
	if !extended && i.k == filesItem && i.b[0] == 0 {
		return item{}, errors.New("unexpected folder frame")
	}
	if !validClip(i) {
		return item{}, errors.New("invalid clipboard data")
	}
	return i, nil
}

const (
	clipBusy     byte = 255 // local read result only
	filesItem    byte = 3
	clipControl  byte = 4
	clipProtocol byte = 5
)

type clipMode byte

const (
	clipNew clipMode = iota // this device has not consented to this pairing
	clipOff
	clipOn
)

type clipView int

const (
	clipUnavailable clipView = iota
	clipIdle
	clipWaiting
	clipRequested
	clipActive
	clipRetry
	clipUnsupported
	clipSkipped
	clipWriteFailed
	clipLocked
)

// Encode transient progress in the existing UI state channel.
const clipSending clipView = 100
const clipReceiving clipView = 300

func (v clipView) checked() bool {
	return v >= clipSending || v == clipActive || v == clipSkipped || v == clipWriteFailed
}
func (v clipView) clickable() bool {
	return v.checked() || v == clipIdle || v == clipWaiting || v == clipRequested
}
func (v clipView) message() string {
	if v >= clipReceiving {
		return fmt.Sprintf("正在接收  %d%%", v-clipReceiving)
	}
	if v >= clipSending {
		return fmt.Sprintf("正在发送  %d%%", v-clipSending)
	}
	switch v {
	case clipIdle:
		return "开启后双向同步文字、截图和文件，可能包含密码"
	case clipWaiting:
		return "等待对方开启，再点一次可取消"
	case clipRequested:
		return "对方请求同步文字、截图和文件，点击开启即同意"
	case clipActive:
		return "正在双向同步文字、截图和文件"
	case clipRetry:
		return "剪贴板连接中，键鼠不受影响"
	case clipUnsupported:
		return "剪贴板不可用，请重新连接"
	case clipSkipped:
		return "未发送。请检查大小、文件夹开关、名称和对方版本"
	case clipWriteFailed:
		return "未能写入剪贴板，请重新复制"
	case clipLocked:
		return "对方已锁屏，解锁后恢复同步"
	default:
		return "连接后可开启文字、截图和文件同步"
	}
}

type clipState struct{ local, peer clipMode }

func (s clipState) view() clipView {
	if s.local == clipOn && s.peer == clipOn {
		return clipActive
	}
	if s.local == clipOn && s.peer == clipNew {
		return clipWaiting
	}
	if s.local == clipNew && s.peer == clipOn {
		return clipRequested
	}
	return clipIdle
}

// A remote request cannot establish this device's first consent. Once both
// approved, either end controls the same switch. On reconnect, off wins.
func (s clipState) initial() clipState {
	if s.local != clipNew && s.peer != clipNew && s.local != s.peer {
		return clipState{clipOff, clipOff}
	}
	return s
}
func (s clipState) click() clipState {
	switch s.view() {
	case clipWaiting:
		s.local = clipNew
	case clipActive:
		s.local, s.peer = clipOff, clipOff
	default:
		s.local = clipOn
		if s.peer != clipNew {
			s.peer = clipOn
		}
	}
	return s
}
func (s clipState) fromPeer(m clipMode) clipState {
	s.peer = m
	if s.local != clipNew && m != clipNew {
		s.local = m
	}
	return s
}

type clipDevice struct {
	extended bool
	changes  <-chan struct{}
	idle     func() bool
	version  func() int64
	read     func() (byte, []byte)
	write    func(byte, []byte) bool
	save     func(clipMode) error
	show     func(clipView)
}

func pairedClipboard(ctx context.Context, c net.Conn, server bool, key []byte, buttons <-chan struct{}, show func(clipView), extended bool) {
	defer c.Close()
	b, err := loadBond()
	if err != nil || !bytes.Equal(b.Key, key) || len(key) != 32 {
		return
	}
	if dir, e := clipboard.FileCache(); e == nil {
		clipboard.CleanBatches(dir, time.Now(), 8)
	}
	device := clipDevice{extended: extended, changes: clipboardChanged, idle: clipboardIdle, version: clipVersion, read: func() (byte, []byte) { return clipRead(extended) }, write: func(k byte, data []byte) bool {
		return clipWrite(ctx, k, data)
	}, save: func(m clipMode) error {
		return changeBond(ctx, key, func(b *bond) { b.Clip = m })
	}, show: show}
	syncClip(ctx, c, server, b.Clip, buttons, device, 200*time.Millisecond)
}

func writeClip(c net.Conn, i item) error {
	return sendClip(c, i, nil)
}
func sendClip(c net.Conn, i item, progress func(clipView)) error {
	// A short text or consent update fits in one TLS record. Keep large
	// payloads chunked without copying their contents into a second buffer.
	length := 5
	if len(i.b) <= 1024 {
		length += len(i.b)
	}
	h := make([]byte, length)
	h[0] = i.k
	le.PutUint32(h[1:], uint32(len(i.b)))
	pos := copy(h[5:], i.b)
	c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if n, err := c.Write(h); err != nil {
		return err
	} else if n != len(h) {
		return io.ErrShortWrite
	}
	for pos < len(i.b) {
		end := min(pos+(256<<10), len(i.b))
		if pos > 0 {
			c.SetWriteDeadline(time.Now().Add(15 * time.Second))
		}
		if n, err := c.Write(i.b[pos:end]); err != nil {
			return err
		} else if n != end-pos {
			return io.ErrShortWrite
		}
		pos = end
		if progress != nil && len(i.b) >= 1<<20 {
			progress(clipSending + clipView(pos*100/len(i.b)))
		}
	}
	return nil
}
func clipCommand(m clipMode) item { return item{clipControl, []byte{byte(m)}} }

func syncClip(parent context.Context, c net.Conn, server bool, pref clipMode, buttons <-chan struct{}, d clipDevice, interval time.Duration) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if !server && writeClip(c, clipCommand(pref)) != nil {
		return
	}
	hello, e := readClip(c)
	if e != nil || hello.k != clipControl {
		return
	}
	if server && writeClip(c, clipCommand(pref)) != nil {
		return
	}
	c.SetDeadline(time.Time{})
	incoming := make(chan item, 1)
	progress := make(chan int, 1)
	go func() {
		defer cancel()
		for {
			i, e := readClipData(c, d.extended, func(p int) {
				select {
				case progress <- p:
				default:
				}
			})
			if e != nil {
				return
			}
			select {
			case incoming <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	var last int64
	state := clipState{pref, clipMode(hello.b[0])}
	update := func(next clipState) bool {
		if ctx.Err() != nil {
			return false
		}
		if state.local != next.local && d.save(next.local) != nil {
			return false
		}
		state = next
		v := state.view()
		// No local clipboard access during consent, and never replay old contents.
		if v == clipActive {
			last = d.version()
		}
		d.show(v)
		return true
	}
	if !update(state.initial()) {
		return
	}
	tick := time.NewTimer(interval)
	defer tick.Stop()
	var timer <-chan time.Time
	var changes <-chan struct{}
	var nextIdleCheck time.Time
	schedule := func() {
		timer = nil
		changes = nil
		if state.view() != clipActive {
			tick.Stop()
			return
		}
		delay := interval
		changes = d.changes
		if changes != nil && clipNotified() {
			delay = 3 * time.Second
		} else if d.idle != nil && !time.Now().Before(nextIdleCheck) {
			if d.idle() {
				delay = 600 * time.Millisecond
			} else {
				nextIdleCheck = time.Now().Add(10 * time.Second)
			}
		}
		tick.Reset(delay)
		timer = tick.C
	}
	schedule()
	lastProgress := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-progress:
			if state.view() == clipActive && time.Since(lastProgress) >= 80*time.Millisecond {
				d.show(clipReceiving + clipView(p))
				lastProgress = time.Now()
			}
		case <-buttons:
			if !update(state.click()) || writeClip(c, clipCommand(state.local)) != nil {
				return
			}
			schedule()
		case i := <-incoming:
			select {
			case <-progress:
			default:
			}
			if ctx.Err() != nil {
				return
			}
			if i.k == clipControl {
				if !update(state.fromPeer(clipMode(i.b[0]))) {
					return
				}
				schedule()
			} else if state.view() == clipActive {
				ok := d.write(i.k, i.b)
				if ctx.Err() != nil {
					return
				}
				last = d.version()
				if !ok {
					d.show(clipWriteFailed)
				} else {
					d.show(clipActive)
				}
			}
		case <-changes:
			// Do not continually postpone the check during a burst. A
			// hint never grants consent or supplies clipboard contents.
			changes = nil
			nextIdleCheck = time.Now().Add(10 * time.Second)
			tick.Reset(15 * time.Millisecond)
			timer = tick.C
		case <-timer:
			if state.view() != clipActive || ctx.Err() != nil {
				continue
			}
			v := d.version()
			if v != last {
				nextIdleCheck = time.Now().Add(10 * time.Second)
			}
			schedule()
			if v == last {
				continue
			}
			k, b := d.read()
			if ctx.Err() != nil || d.version() != v {
				continue
			}
			if k == clipBusy {
				// Keep the version pending, and retry even if the OS emits no new notification.
				tick.Reset(300 * time.Millisecond)
				continue
			}
			last = v
			if k == clipControl || !validClip(item{k, b}) {
				if k == filesItem {
					d.show(clipSkipped)
				}
				continue
			}
			// A directory snapshot can take a while. Honor a pending stop before
			// sending the first byte, then let the peer see the control frame.
			select {
			case <-buttons:
				if !update(state.click()) || writeClip(c, clipCommand(state.local)) != nil {
					return
				}
				schedule()
				continue
			default:
			}
			if sendClip(c, item{k, b}, func(v clipView) {
				if time.Since(lastProgress) >= 80*time.Millisecond {
					d.show(v)
					lastProgress = time.Now()
				}
			}) != nil {
				return
			}
			d.show(clipActive)
		}
	}
}

var clipboardChanged = make(chan struct{}, 1)

func signalClipboard() {
	select {
	case clipboardChanged <- struct{}{}:
	default:
	}
}
