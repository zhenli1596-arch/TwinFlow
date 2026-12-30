//go:build flow

package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// This preference is local to the machine, even when unpaired. Fail closed
// if we cannot read it. Forgetting a peer never changes the network policy.
func physicalOnly() bool {
	p, e := bondPath()
	if e != nil {
		return true
	}
	_, e = os.Stat(filepath.Join(filepath.Dir(p), "allow-virtual"))
	return e != nil
}
func setPhysicalOnly(on bool) error {
	p, e := bondPath()
	if e != nil {
		return e
	}
	dir := filepath.Dir(p)
	path := filepath.Join(dir, "allow-virtual")
	if on {
		e = os.Remove(path)
		if os.IsNotExist(e) {
			return nil
		}
		return e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	return os.WriteFile(path, []byte("1\n"), 0600)
}

var errNoLAN = errors.New("等待可用的局域网连接…")
var errNoHardware = errors.New("等待实体有线或 Wi-Fi 连接，已排除虚拟网卡。")

type lanAdapter struct {
	net.IPNet
	index      int
	name, kind string
	strict     bool
}

func (n lanAdapter) label() string {
	kind := n.kind
	if kind == "" {
		kind = "其他"
	}
	if kind == n.name {
		return kind
	}
	return kind + " · " + n.name
}
func lanInterface(it net.Interface) bool {
	return it.Index > 0 && it.Flags&(net.FlagUp|net.FlagBroadcast) == net.FlagUp|net.FlagBroadcast &&
		it.Flags&(net.FlagLoopback|net.FlagPointToPoint) == 0
}

func adapters(strict bool) []lanAdapter {
	list, _ := net.Interfaces()
	var result []lanAdapter
	for _, it := range list {
		if !lanInterface(it) {
			continue
		}
		ips, _ := it.Addrs()
		kind := ""
		checked := false
		for _, addr := range ips {
			n, ok := addr.(*net.IPNet)
			if !ok || !lan(n.IP) || len(n.Mask) != 4 {
				continue
			}
			if !checked {
				kind = adapterKind(it)
				checked = true
			}
			if strict && kind == "" {
				break
			}
			result = append(result, lanAdapter{net.IPNet{IP: n.IP.To4(), Mask: n.Mask}, it.Index, it.Name, kind, strict})
		}
	}
	return result
}
func targets() []lanAdapter { return orderedAdapters(adapters(physicalOnly()), options().Interface) }
func (n lanAdapter) accepts(src net.IP, index int) bool {
	return (!n.strict || (n.kind != "" && n.index == index)) && neighbors(src, []net.IPNet{n.IPNet})
}
func (n lanAdapter) same(other lanAdapter) bool {
	return n.strict == other.strict && n.index == other.index && n.kind == other.kind && n.name == other.name && n.IP.Equal(other.IP) && slices.Equal(n.Mask, other.Mask)
}
func (n lanAdapter) current() bool {
	return slices.ContainsFunc(targets(), n.same)
}

// Only for a socket already validated and bound to this interface. An OS
// change notification, a new connection or a periodic audit always goes
// through current(), including the hardware type and adapter selection.
func (n lanAdapter) stillBound() bool {
	selected := options().Interface
	if (selected != "" && n.name != selected) || n.strict != (selected != "" || physicalOnly()) || (n.strict && n.kind == "") {
		return false
	}
	it, err := net.InterfaceByIndex(n.index)
	if err != nil || it.Name != n.name || !lanInterface(*it) {
		return false
	}
	ips, err := it.Addrs()
	if err != nil {
		return false
	}
	for _, addr := range ips {
		if ip, ok := addr.(*net.IPNet); ok && n.IP.Equal(ip.IP) && slices.Equal(n.Mask, ip.Mask) {
			return true
		}
	}
	return false
}

const adapterPoll = 3 * time.Second

func adapterAudit(events <-chan struct{}) time.Duration {
	if events != nil {
		return 30 * time.Second
	}
	return adapterPoll
}

func (n lanAdapter) tcpDialer(timeout time.Duration) net.Dialer {
	return net.Dialer{Timeout: timeout, LocalAddr: &net.TCPAddr{IP: n.IP}, Control: n.control}
}
func (n lanAdapter) listen(ctx context.Context, port string) (*net.TCPListener, error) {
	lc := net.ListenConfig{Control: n.control}
	ln, e := lc.Listen(ctx, "tcp4", net.JoinHostPort(n.IP.String(), port))
	if e != nil {
		return nil, e
	}
	return ln.(*net.TCPListener), nil
}

// Bind a specific source IP and constrain egress to its OS interface. Do
// not retry with an unrestricted socket if the platform rejects the bind.
func (n lanAdapter) control(network, addr string, c syscall.RawConn) error {
	if !n.strict {
		return nil
	}
	var err error
	e := c.Control(func(fd uintptr) {
		if n.index > 0 {
			err = bindAdapter(fd, n.index)
		}
		if err == nil && network == "udp4" {
			err = enablePacketInfo(fd)
		}
	})
	if e != nil {
		return e
	}
	return err
}
func (n lanAdapter) udp(ctx context.Context, p int) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: n.control}
	ip := ""
	if n.IP != nil {
		ip = n.IP.String()
	}
	pc, e := lc.ListenPacket(ctx, "udp4", net.JoinHostPort(ip, strconv.Itoa(p)))
	if e != nil {
		return nil, e
	}
	return pc.(*net.UDPConn), nil
}
func readDatagram(sock *net.UDPConn, buf []byte, strict bool) (int, int, *net.UDPAddr, error) {
	if !strict {
		size, src, e := sock.ReadFromUDP(buf)
		return size, 0, src, e
	}
	var data [128]byte
	size, used, _, src, e := sock.ReadMsgUDP(buf, data[:])
	if e != nil {
		return 0, 0, nil, e
	}
	return size, packetIndex(data[:used]), src, nil
}

type acceptedSocket struct {
	raw net.Conn
	nic lanAdapter
	err error
}

// Each TCP listener belongs to a single eligible address. Keep the same
// sockets through pairing and the subsequent authenticated connection.
func (n lanAdapter) serve(ctx context.Context, ln *net.TCPListener, ch chan<- acceptedSocket) {
	defer ln.Close()
	defer context.AfterFunc(ctx, func() { ln.Close() })()
	for ctx.Err() == nil {
		raw, err := ln.Accept()
		select {
		case ch <- acceptedSocket{raw, n, err}:
		case <-ctx.Done():
			if raw != nil {
				raw.Close()
			}
			return
		}
		if err != nil {
			return
		}
	}
}
