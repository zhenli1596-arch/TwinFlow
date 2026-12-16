//go:build flow

package main

import (
	"bytes"
	"crypto/tls"
	"testing"
)

func TestFlowNegotiation(t *testing.T) {
	s, c := pair(t, false)
	sk := clipKey(s.(*tls.Conn))
	ck := clipKey(c.(*tls.Conn))
	if !bytes.Equal(sk, ck) || len(ck) != 32 {
		t.Fatal("TLS session binding")
	}
	s2, _ := pair(t, false)
	if bytes.Equal(sk, clipKey(s2.(*tls.Conn))) {
		t.Fatal("clipboard key reused")
	}
	done := make(chan error, 1)
	m := &mock{right: -1}
	hello := frame{ready}
	le.PutUint16(hello[1:], 50401)
	go func() { done <- receiveWithReady(s, m, hello) }()
	p, e := read(c)
	if p != hello || e != nil {
		t.Fatal(p, e)
	}
	for _, f := range []frame{{mouse, 1}, {enter}, {keyboard, 8, 0, 4}, {mouse, 1}, {leave}} {
		if err := send(c, f); err != nil {
			t.Fatal(err)
		}
	}
	c.(*tls.Conn).NetConn().Close()
	<-done
	if len(m.reports) != 4 || m.reports[0][0] != 8 || m.reports[1][0] != 1 || m.reports[2][0] != 0 || m.reports[3][0] != 0 {
		t.Fatal(m)
	}
}
func TestClipFrames(t *testing.T) {
	text := []byte("中文\n⌘")
	packet := []byte{1, 0, 0, 0, 0}
	le.PutUint32(packet[1:], uint32(len(text)))
	i, e := readClip(bytes.NewReader(append(packet, text...)))
	if e != nil || i.k != 1 || !bytes.Equal(i.b, text) {
		t.Fatal(i, e)
	}
	for _, p := range [][]byte{nil, {1, 1, 0, 0, 0, 0}, {1, 1, 0, 0, 0, 0xff}, {1, 1, 0, 0, 0}, {1, 0, 0, 0, 0}, {1, 1, 0, 0, 1}, {2, 1, 0, 0, 0, 1}, {3, 1, 0, 0, 0, 1}} {
		if _, err := readClip(bytes.NewReader(p)); err == nil {
			t.Errorf("accepted %v", p)
		}
	}
}
