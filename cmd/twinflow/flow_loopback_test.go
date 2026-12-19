//go:build flow

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"testing"
	"time"
)

// Real loopback sockets. No OS input capture, control event posting,
// user credentials, clipboard access, or external network traffic.
func TestLoopback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	mac, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer mac.Close()
	stop := context.AfterFunc(ctx, func() { mac.Close() })
	defer stop()
	endpoint := mac.Addr().String()
	codes := make(chan string, 1)
	paired := make(chan bond, 1)
	go func() {
		raw, err := mac.Accept()
		if err != nil {
			paired <- bond{}
			return
		}
		rec, err := pairChannel(ctx, raw, true, "Test-Mac", func(_ context.Context, _ string, code string) bool {
			codes <- code
			return true
		})
		if err != nil {
			rec = bond{}
		}
		paired <- rec
	}()
	sinkCh := make(chan *mock, 1)
	failures := make(chan error, 1)
	go func() {
		rec := <-paired
		if len(rec.Key) != 32 {
			failures <- fmt.Errorf("pairing failed")
			return
		}
		for turn := 0; turn < 3; turn++ {
			raw, err := mac.Accept()
			if err != nil {
				failures <- err
				return
			}
			c := tls.Server(raw, linkTLS(rec.Key, true))
			if err = c.HandshakeContext(ctx); err != nil {
				raw.Close()
				failures <- err
				return
			}
			m := &mock{right: 45000}
			receive(c, m)
			raw.Close()
			sinkCh <- m
		}
	}()
	var saved bond
	writes := 0
	connect := func() *tls.Conn {
		r := dialSession(ctx, saved, "192.168.1.21", endpoint, func(_ context.Context, n, pin string) bool {
			if writes > 0 || n != "Test-Mac" {
				return false
			}
			select {
			case code := <-codes:
				return code == pin
			case <-ctx.Done():
				return false
			}
		}, func(_ context.Context, b bond) error { writes++; saved = b; return nil }, net.Dialer{Timeout: 4 * time.Second})
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.c.ConnectionState().Version != tls.VersionTLS13 || r.hello[0] != ready {
			t.Fatal("wrong protocol")
		}
		return r.c
	}
	next := func() *mock {
		select {
		case m := <-sinkCh:
			return m
		case e := <-failures:
			t.Fatal(e)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return nil
	}
	checkRelease := func(m *mock) {
		n := len(m.reports)
		if n < 2 || !bytes.Equal(m.reports[n-2], make([]byte, 8)) || !bytes.Equal(m.reports[n-1], make([]byte, 7)) {
			t.Fatal("stuck input", m)
		}
	}
	tx := func(c net.Conn, p frame) {
		if err := send(c, p); err != nil {
			t.Fatal(err)
		}
	}
	c := connect()
	t.Log("paired over loopback TCP, matched comparison codes and TLS 1.3 ready")
	var armed bool
	if crossesLeft(&armed, 0, -5) || crossesLeft(&armed, 130, 30) || !crossesLeft(&armed, 0, -5) || crossesLeft(&armed, 0, -5) {
		t.Fatal("bad edge arming")
	}
	tx(c, position(enter, 33000))
	var i inputs
	tx(c, i.move(-17, 9, 1, 0))
	tx(c, i.move(-1, 0, 2, 0))
	tx(c, i.move(0, 0, 0x400, 120))
	p, _ := i.remoteKey(29, 0)
	tx(c, p)
	p, _ = i.remoteKey(46, 0)
	tx(c, p)
	tx(c, i.move(40, -120, 0, 0))
	if got, err := read(c); err != nil || got != position(leave, 45000) {
		t.Fatal(got, err)
	}
	c.NetConn().Close()
	m := next()
	checkRelease(m)
	if m.y != 33000 || m.exitDX != 40 || m.exitDY != -120 || len(m.reports) != 7 || !bytes.Equal(m.reports[0], []byte{1, 239, 255, 9, 0, 0, 0}) || m.reports[1][0] != 0 || m.reports[2][5] != 1 || !bytes.Equal(m.reports[4], []byte{1, 0, 6, 0, 0, 0, 0, 0}) {
		t.Fatal("reports", m)
	}
	t.Log("edge enter / mouse / left click / scroll / Ctrl+C / diagonal return / release OK")
	c = connect()
	i = inputs{}
	tx(c, position(enter, 12))
	p, _ = i.remoteKey(14, 0)
	tx(c, p)
	tx(c, i.keyboardReport())
	tx(c, i.move(0, 0, 1, 0))
	p, ok := i.remoteKey(88, 0)
	if !ok || p[0] != leave {
		t.Fatal("F12")
	}
	tx(c, p)
	if _, ok = i.remoteKey(88, 1); ok {
		t.Fatal("forwarded F12 up")
	}
	tx(c, i.move(99, 77, 1, 0))
	tx(c, frame{ping})
	if ack, err := read(c); err != nil || ack[0] != ping {
		t.Fatal("ping", err)
	}
	c.NetConn().Close()
	m = next()
	checkRelease(m)
	if len(m.reports) != 5 || m.reports[0][2] != 42 || !bytes.Equal(m.reports[0], m.reports[1]) {
		t.Fatal("held Backspace or F12 release", m)
	}
	t.Log("reconnect, held Backspace, F12 return and ignored late input OK")
	c = connect()
	i = inputs{}
	tx(c, position(enter, 65535))
	p, _ = i.remoteKey(29, 0)
	tx(c, p)
	tx(c, i.move(-2, -2, 1, 0))
	c.NetConn().Close()
	m = next()
	checkRelease(m)
	if len(m.reports) != 4 || writes != 1 {
		t.Fatal("expected exactly one pairing and disconnect cleanup")
	}
	t.Log("second reconnect without pairing, link dropped with Control + left button held, both released")
}
func TestLocalDiscoveryPacket(t *testing.T) {
	server, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	client, e := net.DialUDP("udp4", nil, server.LocalAddr().(*net.UDPAddr))
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	server.SetDeadline(time.Now().Add(2 * time.Second))
	client.SetDeadline(time.Now().Add(2 * time.Second))
	for _, key := range [][]byte{nil, bytes.Repeat([]byte{7}, 32)} {
		nonce := "1234567890abcdef"
		query := probe + nonce
		if _, e = client.Write([]byte(query + proof(key, query))); e != nil {
			t.Fatal(e)
		}
		var b [128]byte
		n, addr, e := server.ReadFromUDP(b[:])
		if e != nil {
			t.Fatal(e)
		}
		response := reply(string(b[:n]), bond{Key: key}, "Test-Mac")
		if _, e = server.WriteToUDP([]byte(response), addr); e != nil {
			t.Fatal(e)
		}
		n, e = client.Read(b[:])
		if e != nil || parseReply(string(b[:n]), nonce, key) != "Test-Mac" {
			t.Fatal("UDP reply", e)
		}
	}
	t.Log("unpaired and trusted discovery packets sent and received via loopback UDP")
}
