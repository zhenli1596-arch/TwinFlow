//go:build flow

package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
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
	files := item{filesItem, packFiles([]string{path})}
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
func TestFileCopy(t *testing.T) {
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "资料 1📎.docx"), filepath.Join(dir, "空文件.txt")}
	for j, p := range paths {
		if e := os.WriteFile(p, bytes.Repeat([]byte{0, 1, 2, 255}, 100*(1-j)), 0600); e != nil {
			t.Fatal(e)
		}
	}
	body := packFiles(paths)
	if !validClip(item{filesItem, body}) || bytes.Contains(body, []byte(dir)) {
		t.Fatal("invalid batch or source paths leaked")
	}
	dst := t.TempDir()
	copied, e := stageFiles(dst, body)
	if e != nil || len(copied) != 2 {
		t.Fatal(e, copied)
	}
	for i, p := range copied {
		data, e := os.ReadFile(p)
		want, _ := os.ReadFile(paths[i])
		if e != nil || !bytes.Equal(data, want) || filepath.Base(p) != filepath.Base(paths[i]) {
			t.Fatal("file mismatch")
		}
	}
	more, e := stageFiles(dst, body)
	if e != nil || more[0] == copied[0] {
		t.Fatal("cache path reused")
	}
	drop := encodeDrop(copied)
	var chars []uint16
	for i := 20; i < len(drop); i += 2 {
		chars = append(chars, le.Uint16(drop[i:]))
	}
	if le.Uint32(drop) != 20 || le.Uint32(drop[16:]) != 1 || string(utf16.Decode(chars)) != strings.Join(copied, "\x00")+"\x00\x00" {
		t.Fatal("DROPFILES")
	}
	cleanBatches(dst, time.Now().Add(25*time.Hour), 8)
	if _, e = os.Stat(more[0]); !os.IsNotExist(e) {
		t.Fatal("cache left behind")
	}
	if _, e = os.Stat(paths[0]); e != nil {
		t.Fatal("source was modified")
	}
	for _, s := range []string{"", "..", ".", "..\\evil", "../x", "C:bad", "/x", "nul.txt", "AUX", "test:stream", "tail.", "a\x00b", "COM1.doc", "LPT².txt", strings.Repeat("a", 256)} {
		if safeLeaf(s) {
			t.Fatalf("unsafe name %q", s)
		}
	}
	for _, bad := range [][]byte{body[:len(body)-1], append(bytes.Clone(body), 0), {1, 2, 0, 0, 0, 0, '.', '.'}, {1, 1, 255, 255, 255, 255, 'x'}} {
		if unpackFiles(bad) != nil {
			t.Fatal("malformed data")
		}
	}
	link := filepath.Join(dir, "shortcut")
	if e = os.Symlink(paths[0], link); e != nil {
		t.Fatal(e)
	}
	if e = os.Truncate(paths[1], clipLimit+1); e != nil {
		t.Fatal(e)
	}
	for _, ps := range [][]string{{link}, {dir}, paths, {paths[0], paths[0]}, make([]string, maxFiles+1)} {
		if packFiles(ps) != nil {
			t.Fatal("unsafe batch accepted")
		}
	}
}
