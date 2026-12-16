//go:build flow

package main

import (
	"twinhi.d/local/internal/clipboard"

	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type testBoard struct {
	sync.Mutex
	version               int64
	current               item
	reads, writes, checks int
	mode                  clipMode
	ui                    chan clipView
	clicks                chan struct{}
	copied                chan item
}

func board() *testBoard {
	return &testBoard{ui: make(chan clipView, 100), clicks: make(chan struct{}, 1), copied: make(chan item, 10), current: item{1, []byte("private initial contents")}}
}
func (b *testBoard) set(i item) {
	b.Lock()
	defer b.Unlock()
	b.current = i
	b.version++
}
func (b *testBoard) device() clipDevice {
	return clipDevice{
		version: func() int64 { b.Lock(); defer b.Unlock(); b.checks++; return b.version },
		read:    func() (byte, []byte) { b.Lock(); defer b.Unlock(); b.reads++; return b.current.k, b.current.b },
		write: func(k byte, data []byte) bool {
			b.Lock()
			defer b.Unlock()
			b.writes++
			b.current = item{k, data}
			b.version++
			b.copied <- b.current
			return true
		},
		save: func(mode clipMode) error { b.Lock(); defer b.Unlock(); b.mode = mode; return nil },
		show: func(v clipView) { b.ui <- v },
	}
}
func (b *testBoard) expect(t *testing.T, v clipView) {
	t.Helper()
	select {
	case got := <-b.ui:
		if got != v {
			t.Fatalf("view %d, wanted %d", got, v)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for view %d", v)
	}
}
func (b *testBoard) assertPrivate(t *testing.T) {
	b.Lock()
	defer b.Unlock()
	if b.reads+b.writes+b.checks != 0 {
		t.Fatal("clipboard accessed before two-sided consent")
	}
}
func TestLinkedSwitch(t *testing.T) {
	a, b := board(), board()
	run := func() func() {
		ctx, cancel := context.WithCancel(context.Background())
		server, client := pair(t, false)
		var wg sync.WaitGroup
		start := func(c net.Conn, mac bool, d *testBoard) {
			wg.Add(1)
			go func() { defer wg.Done(); syncClip(ctx, c, mac, d.mode, d.clicks, d.device(), 3*time.Millisecond) }()
		}
		start(server, true, a)
		start(client, false, b)
		stop := func() { cancel(); wg.Wait() }
		t.Cleanup(stop)
		return stop
	}
	check := func(x, y clipView) { t.Helper(); a.expect(t, x); b.expect(t, y) }
	stop := run()
	check(clipIdle, clipIdle)
	a.clicks <- struct{}{}
	check(clipWaiting, clipRequested)
	a.set(item{1, []byte("before consent")})
	time.Sleep(20 * time.Millisecond)
	a.assertPrivate(t)
	b.assertPrivate(t)
	a.clicks <- struct{}{}
	check(clipIdle, clipIdle)
	b.clicks <- struct{}{}
	check(clipRequested, clipWaiting)
	a.clicks <- struct{}{}
	check(clipActive, clipActive)
	transfer := func(from, to *testBoard, i item) {
		t.Helper()
		from.set(i)
		select {
		case got := <-to.copied:
			if i.k != got.k || !bytes.Equal(i.b, got.b) {
				t.Fatal("incorrect data or old clipboard replay")
			}
		case <-time.After(time.Second):
			t.Fatal("transfer timed out")
		}
		check(clipActive, clipActive)
	}
	text := item{1, []byte("中文复制\n🎉")}
	transfer(a, b, text)
	path := filepath.Join(t.TempDir(), "报告.pdf")
	if err := os.WriteFile(path, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	files := item{filesItem, clipboard.PackFiles([]string{path})}
	transfer(b, a, files)
	a.clicks <- struct{}{}
	check(clipIdle, clipIdle)
	a.set(item{1, []byte("not shared")})
	time.Sleep(20 * time.Millisecond)
	stop()
	if a.mode != clipOff || b.mode != clipOff || a.writes != 1 || b.writes != 1 {
		t.Fatal("off not remembered or clipboard loop")
	}
	stop = run()
	check(clipIdle, clipIdle)
	b.clicks <- struct{}{}
	check(clipActive, clipActive)
	transfer(a, b, files)
	stop()
	if a.mode != clipOn || b.mode != clipOn {
		t.Fatal("enabled state lost")
	}
	stop = run()
	check(clipActive, clipActive)
	transfer(b, a, text)
	b.clicks <- struct{}{}
	check(clipIdle, clipIdle)
	stop()
}
func TestClipboardPolicy(t *testing.T) {
	for _, m := range []clipMode{clipOff, clipOn, clipNew} {
		s := clipState{clipNew, clipNew}.fromPeer(m)
		if s.local != clipNew || s.view() == clipActive {
			t.Fatal("peer consented for local user")
		}
	}
	for _, s := range []clipState{{clipOff, clipOn}, {clipOn, clipOff}} {
		if s.initial() != (clipState{clipOff, clipOff}) {
			t.Fatal("conflicting reconnect should pause")
		}
	}
	for _, bad := range [][]byte{{4, 1, 0, 0, 0, 3}, {4, 2, 0, 0, 0, 1, 1}, {3, 1, 0, 0, 0, 0}} {
		if _, err := readClip(bytes.NewReader(bad)); err == nil {
			t.Fatal("invalid control/files accepted")
		}
	}
}
