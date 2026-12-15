//go:build flow

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"image/png"
	"io"
	"net"
	"time"
	"unicode/utf8"
)

const clipLimit = 16 << 20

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
	if len(i.b) == 0 || len(i.b) > clipLimit {
		return false
	}
	switch i.k {
	case filesItem:
		return len(unpackFiles(i.b)) != 0
	case clipControl:
		return len(i.b) == 1 && clipMode(i.b[0]) <= clipOn
	case 1:
		return utf8.Valid(i.b) && bytes.IndexByte(i.b, 0) < 0
	case 2:
		cfg, e := png.DecodeConfig(bytes.NewReader(i.b))
		return e == nil && cfg.Width <= 16384 && cfg.Height <= 16384 && cfg.Width*cfg.Height <= 16000000
	}
	return false
}
func readClip(r io.Reader) (item, error) {
	var h [5]byte
	if _, e := io.ReadFull(r, h[:]); e != nil {
		return item{}, e
	}
	n := le.Uint32(h[1:])
	if n == 0 || n > clipLimit || h[0] < 1 || h[0] > clipControl || (h[0] == clipControl && n != 1) {
		return item{}, errors.New("invalid clipboard header")
	}
	i := item{h[0], make([]byte, n)}
	_, e := io.ReadFull(r, i.b)
	if e == nil && !validClip(i) {
		e = errors.New("invalid clipboard data")
	}
	return i, e
}

const (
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
)

func (v clipView) checked() bool { return v == clipActive || v == clipSkipped || v == clipWriteFailed }
func (v clipView) clickable() bool {
	return v.checked() || v == clipIdle || v == clipWaiting || v == clipRequested
}
func (v clipView) message() string {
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
		return "剪贴板不可用，请确认两端均使用 0.5"
	case clipSkipped:
		return "文件未发送。仅支持普通文件，最多 32 个、共 16 MiB"
	case clipWriteFailed:
		return "未能写入剪贴板，请重新复制"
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
	version func() int64
	read    func() (byte, []byte)
	write   func(byte, []byte) bool
	save    func(clipMode) error
	show    func(clipView)
}

func pairedClipboard(ctx context.Context, c net.Conn, server bool, key []byte, buttons <-chan struct{}, show func(clipView)) {
	defer c.Close()
	b, err := loadBond()
	if err != nil || !bytes.Equal(b.Key, key) || len(key) != 32 {
		return
	}
	if dir, e := fileCache(); e == nil {
		cleanBatches(dir, time.Now(), 8)
	}
	device := clipDevice{clipVersion, clipRead, clipWrite, func(m clipMode) error {
		return changeBond(ctx, key, func(b *bond) { b.Clip = m })
	}, show}
	syncClip(ctx, c, server, b.Clip, buttons, device, 200*time.Millisecond)
}

func writeClip(c net.Conn, i item) error {
	h := [5]byte{i.k}
	le.PutUint32(h[1:], uint32(len(i.b)))
	c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if _, err := c.Write(h[:]); err != nil {
		return err
	}
	_, err := c.Write(i.b)
	return err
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
	go func() {
		defer cancel()
		for {
			i, e := readClip(c)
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
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-buttons:
			if !update(state.click()) || writeClip(c, clipCommand(state.local)) != nil {
				return
			}
		case i := <-incoming:
			if ctx.Err() != nil {
				return
			}
			if i.k == clipControl {
				if !update(state.fromPeer(clipMode(i.b[0]))) {
					return
				}
			} else if state.view() == clipActive {
				ok := d.write(i.k, i.b)
				last = d.version()
				if !ok {
					d.show(clipWriteFailed)
				} else {
					d.show(clipActive)
				}
			}
		case <-tick.C:
			if state.view() != clipActive || ctx.Err() != nil {
				continue
			}
			v := d.version()
			if v == last {
				continue
			}
			k, b := d.read()
			if ctx.Err() != nil || d.version() != v {
				continue
			}
			last = v
			if k == clipControl || !validClip(item{k, b}) {
				if k == filesItem {
					d.show(clipSkipped)
				}
				continue
			}
			if writeClip(c, item{k, b}) != nil {
				return
			}
			d.show(clipActive)
		}
	}
}
