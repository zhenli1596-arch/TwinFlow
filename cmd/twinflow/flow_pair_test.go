//go:build flow

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"strings"
	"testing"
	"time"
)

func compare(t *testing.T, acceptMac, acceptPC bool) bond {
	t.Helper()
	a, b := net.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*3)
	defer cancel()
	var left, right string
	type result struct {
		b bond
		e error
	}
	done := make(chan result, 1)
	go func() {
		m, e := pairChannel(ctx, a, true, "我的 Mac", func(_ context.Context, name, pin string) bool { left = pin; return name == "Windows-1" && acceptMac })
		done <- result{m, e}
	}()
	pc, err := pairChannel(ctx, b, false, "Windows-1", func(_ context.Context, name, pin string) bool { right = pin; return name == "我的 Mac" && acceptPC })
	mac := <-done
	if !acceptMac || !acceptPC {
		if mac.e == nil || err == nil || len(pc.Key)+len(mac.b.Key) != 0 {
			t.Fatal("trusted despite rejection")
		}
		return bond{}
	}
	if err != nil || mac.e != nil || left != right || len(left) != 8 || !bytes.Equal(pc.Key, mac.b.Key) || len(pc.Key) != 32 {
		t.Fatal("mismatch", err, mac.e)
	}
	return pc
}
func TestBothConfirm(t *testing.T) {
	b := compare(t, true, true)
	compare(t, true, false)
	compare(t, false, true)
	other := compare(t, true, true)
	if bytes.Equal(other.Key, b.Key) {
		t.Fatal("reused key")
	}
	for _, k := range [][]byte{b.Key, b.Key, other.Key} {
		a, c := net.Pipe()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		done := make(chan error, 1)
		go func() { done <- tls.Server(a, linkTLS(b.Key, true)).HandshakeContext(ctx) }()
		err := tls.Client(c, linkTLS(k, false)).HandshakeContext(ctx)
		c.Close()
		serverErr := <-done
		a.Close()
		cancel()
		if (err == nil && serverErr == nil) != bytes.Equal(k, b.Key) {
			t.Fatal("trusted link authentication", err, serverErr)
		}
	}
}
func TestDiscovery(t *testing.T) {
	nonce := strings.Repeat("x", 16)
	for _, key := range [][]byte{nil, bytes.Repeat([]byte{1}, 32)} {
		q := probe + nonce
		r := reply(q+proof(key, q), bond{Key: key}, "客厅 Mac")
		if parseReply(r, nonce, key) != "客厅 Mac" || parseReply(r, "another", key) != "" || parseReply(r, nonce, []byte("wrong")) != "" {
			t.Fatal("bad reply")
		}
		if len(key) > 0 && (reply(q, bond{Key: key}, "Mac") != "" || parseReply(r+"a", nonce, key) != "") {
			t.Fatal("unauthorized discovery")
		}
	}
	n := net.IPNet{IP: net.ParseIP("192.168.1.10"), Mask: net.CIDRMask(24, 32)}
	if broadcast(n).String() != "192.168.1.255" {
		t.Fatal(broadcast(n))
	}
	for _, s := range []string{"127.0.0.1", "192.168.1.10", "172.16.1.3", "8.8.8.8", "::1"} {
		if neighbors(net.ParseIP(s), []net.IPNet{n}) {
			t.Fatal(s)
		}
	}
	if !neighbors(net.ParseIP("192.168.1.11"), []net.IPNet{n}) {
		t.Fatal("same LAN")
	}
}
func TestCancelPair(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a, b := net.Pipe()
	defer b.Close()
	cancel()
	if found := discover(ctx, bond{}); len(found) != 0 {
		t.Fatal("discovery after cancellation")
	}
	if _, e := pairChannel(ctx, a, true, "Test", nil); e == nil {
		t.Fatal("ignored cancel")
	}
}

func TestCompareTwoSeparateChannels(t *testing.T) {
	// The two screens must not match if the transport is split into two TLS sessions.
	var codes [2]string
	for i := range codes {
		a, b := net.Pipe()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		done := make(chan bool, 1)
		go func() {
			_, e := pairChannel(ctx, a, true, "Mac", func(ctx context.Context, name, pin string) bool { <-ctx.Done(); return false })
			done <- e != nil
		}()
		_, e := pairChannel(ctx, b, false, "Windows", func(_ context.Context, name, pin string) bool { codes[i] = pin; return false })
		if !<-done || e == nil || len(codes[i]) != 8 {
			t.Fatal("failed to compare channels")
		}
		cancel()
	}
	if codes[0] == codes[1] {
		t.Fatal("same code on different channels")
	}
}
