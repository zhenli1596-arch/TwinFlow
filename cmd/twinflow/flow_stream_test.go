//go:build flow

package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"twinhi.d/local/internal/clipboard"
)

func TestStreamBursts(t *testing.T) {
	var q inputQueue
	for i := 0; i < 5000; i++ {
		notify, ok := q.push(position(pointerAt, i))
		if !ok || notify != (i == 0) {
			t.Fatal(i)
		}
	}
	order := []frame{{keyboard, 1}, {mouse, 1}, {pointerAt, 1}, {pointerAt, 2}, {mouse}, {pointerAt, 3}, {preciseScroll, 1}, {pointerAt, 4}, {keyboard}, {leave}}
	for _, p := range order {
		if _, ok := q.push(p); !ok {
			t.Fatal("overflow")
		}
	}
	for _, want := range append([]frame{position(pointerAt, 4999)}, order...) {
		got, ok, _ := q.pop()
		if !ok || got != want {
			t.Fatalf("want %v, got %v", want, got)
		}
	}
	if _, ok, _ := q.pop(); ok {
		t.Fatal("stale movement")
	}
}

func TestStreamHeartbeat(t *testing.T) {
	a := inputStream{start: time.Now().Add(-time.Minute)}
	b := inputStream{}
	request := a.probe()
	b.heartbeat(request)
	reply, ok, _ := b.out.pop()
	if !ok || reply == request {
		t.Fatal("no echo")
	}
	a.heartbeat(reply)
	if a.rtt.Load() < 1 || a.out.count != 0 {
		t.Fatal("no measurement or echo loop")
	}
	a.probe()
	a.heartbeat(reply)
	if a.lastProbe.Load() == 0 {
		t.Fatal("stale reply")
	}
}

func TestPhysicalChoice(t *testing.T) {
	all := []lanAdapter{{name: "virtual"}, {kind: "Wi-Fi", name: "wifi"}, {kind: "有线", name: "eth"}}
	if orderedAdapters(slices.Clone(all), "")[0].name != "eth" {
		t.Fatal("wired preference")
	}
	if n := orderedAdapters(slices.Clone(all), "wifi"); len(n) != 1 || !n[0].strict || n[0].name != "wifi" {
		t.Fatal("specific binding")
	}
	for _, name := range []string{"missing", "virtual"} {
		if len(orderedAdapters(slices.Clone(all), name)) > 0 {
			t.Fatal("unexpected fallback")
		}
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	if options().MiB != 16 || options().Folders {
		t.Fatal("unsafe defaults")
	}
	opt := localOptions{Interface: "eth", Folders: true, MiB: 64, CrossingPaused: true}
	if saveOptions(opt) != nil || !reflect.DeepEqual(options(), opt) {
		t.Fatal("options lost")
	}
}

func TestBatchWire(t *testing.T) {
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "doc.txt"), bytes.Repeat([]byte("a"), 2<<20), 0600); e != nil {
		t.Fatal(e)
	}
	data := clipboard.PackBatch([]string{dir}, clipboard.Limit, true)
	if len(data) == 0 {
		t.Fatal("tree missing")
	}
	s, c := net.Pipe()
	defer s.Close()
	defer c.Close()
	done := make(chan error, 1)
	go func() { done <- sendClip(s, item{filesItem, data}, nil) }()
	percent := 0
	got, e := readClipData(c, true, func(p int) { percent = p })
	if e != nil || !bytes.Equal(got.b, data) || percent != 100 || <-done != nil {
		t.Fatal("batch progress", percent, e)
	}
	h := []byte{filesItem, 0, 0, 0, 0}
	le.PutUint32(h[1:], uint32(len(data)))
	if _, err := readClip(bytes.NewReader(append(h, data...))); err == nil {
		t.Fatal("tree not negotiated")
	}
}

func TestClipboardBusyRetry(t *testing.T) {
	a, b := board(), board()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, c := net.Pipe()
	d := a.device()
	first := true
	d.read = func() (byte, []byte) {
		if first {
			first = false
			return clipBusy, nil
		}
		return 1, []byte("latest")
	}
	go syncClip(ctx, s, true, clipOn, a.clicks, d, time.Millisecond)
	go syncClip(ctx, c, false, clipOn, b.clicks, b.device(), time.Millisecond)
	a.expect(t, clipActive)
	b.expect(t, clipActive)
	a.set(item{1, []byte("latest")})
	select {
	case i := <-b.copied:
		if string(i.b) != "latest" {
			t.Fatal("lost copy")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not retry")
	}
}
