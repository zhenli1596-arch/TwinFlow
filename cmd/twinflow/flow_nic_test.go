//go:build flow

package main

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

func TestAdapterPolicy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	if !physicalOnly() || setPhysicalOnly(false) != nil || physicalOnly() || setPhysicalOnly(true) != nil || !physicalOnly() {
		t.Fatal("per-machine preference")
	}
	n := lanAdapter{IPNet: net.IPNet{IP: net.IPv4(192, 168, 2, 1), Mask: net.CIDRMask(24, 32)}, index: 4, kind: "Wi-Fi", name: "en0", strict: true}
	peer := net.IPv4(192, 168, 2, 2)
	if !n.accepts(peer, 4) || n.accepts(peer, 0) || n.accepts(peer, 5) || n.accepts(n.IP, 4) || n.accepts(net.IPv4(192, 168, 3, 2), 4) || n.label() != "Wi-Fi · en0" {
		t.Fatal("invalid ingress filter")
	}
	if packetIndex(n.packetInfo()) != 4 || packetIndex(nil) != 0 || packetIndex(n.packetInfo()[:10]) != 0 {
		t.Fatal("invalid packet metadata")
	}
	n.kind = ""
	if n.accepts(peer, 4) {
		t.Fatal("unidentified adapter allowed")
	}
	n.strict = false
	if !n.accepts(peer, 0) || n.packetInfo() != nil {
		t.Fatal("relaxed policy")
	}
}
func TestBoundLoopback(t *testing.T) {
	list, e := net.Interfaces()
	if e != nil {
		t.Fatal(e)
	}
	var n lanAdapter
	for _, it := range list {
		if it.Flags&net.FlagLoopback != 0 {
			n = lanAdapter{IPNet: net.IPNet{IP: net.IPv4(127, 0, 0, 1)}, index: it.Index, strict: true}
			if adapterKind(it) != "" {
				t.Fatal("loopback classified as hardware")
			}
			break
		}
	}
	if n.index == 0 {
		t.Fatal("loopback missing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ln, e := n.listen(ctx, "0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	ch := make(chan acceptedSocket)
	go n.serve(ctx, ln, ch)
	dial := n.tcpDialer(2 * time.Second)
	client, e := dial.DialContext(ctx, "tcp4", ln.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	select {
	case a := <-ch:
		if a.err != nil {
			t.Fatal(a.err)
		}
		a.raw.Close()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s, e := (lanAdapter{strict: true}).udp(ctx, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	u, e := n.udp(ctx, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer u.Close()
	end, _ := ctx.Deadline()
	s.SetDeadline(end)
	u.SetDeadline(end)
	dst := &net.UDPAddr{IP: n.IP, Port: s.LocalAddr().(*net.UDPAddr).Port}
	if _, e = u.WriteToUDP([]byte{1}, dst); e != nil {
		t.Fatal(e)
	}
	var buf [4]byte
	size, idx, src, e := readDatagram(s, buf[:], true)
	if e != nil || size != 1 || idx != n.index {
		t.Fatal("UDP input", e, size, idx, n.index)
	}
	if _, _, e = s.WriteMsgUDP([]byte{2}, n.packetInfo(), src); e != nil {
		t.Fatal(e)
	}
	size, idx, src, e = readDatagram(u, buf[:], true)
	if e != nil || size != 1 || idx != n.index || buf[0] != 2 || src.Port != dst.Port {
		t.Fatal("UDP reply", e, size, idx)
	}
}
func TestActiveAdapters(t *testing.T) {
	if os.Getenv("TWINFLOW_CHECK_ADAPTERS") == "" {
		t.Skip("optional local adapter check")
	}
	for _, n := range adapters(true) {
		if n.kind == "" {
			t.Fatal("unknown adapter")
		}
		t.Log(n.kind, n.index)
	}
}
