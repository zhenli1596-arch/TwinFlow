//go:build flow

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"time"
)

type connectionResult struct {
	nic   lanAdapter
	c     *tls.Conn
	hello frame
	err   error
	rec   bond
}

func openSession(ctx context.Context, rec bond, addr string, ask confirmation) connectionResult {
	if len(rec.Key) > 0 {
		fresh, err := loadBond()
		if err != nil || !bytes.Equal(fresh.Key, rec.Key) {
			return connectionResult{err: errors.New("配对记录已变更，请重新打开应用")}
		}
		rec = fresh
	}
	r := connectionResult{rec: rec}
	ip := net.ParseIP(addr)
	nets := targets()
	if len(nets) == 0 {
		r.err = errNoLAN
		if physicalOnly() {
			r.err = errNoHardware
		}
		return r
	}
	for _, n := range nets {
		if !n.accepts(ip, n.index) {
			continue
		}
		r = dialSession(ctx, rec, addr, net.JoinHostPort(addr, port), ask, storeBond, n.tcpDialer(4*time.Second))
		r.nic = n
		if r.c != nil || errors.Is(r.err, rejected) || ctx.Err() != nil || (len(rec.Key) == 0 && !errors.Is(r.err, errNotFound)) {
			return r
		}
	}
	if r.err == nil {
		r.err = errors.New("请填写与本机同一局域网的对方 IPv4 地址")
		if physicalOnly() && lan(ip) {
			r.err = errors.New("请确认对方与本机的实体有线或 Wi-Fi 位于同一网段。")
		}
	}
	return r
}

var errNotFound = errors.New("未找到设备，请确认对方已打开新版共享")

func dialSession(ctx context.Context, rec bond, addr, endpoint string, ask confirmation, save func(context.Context, bond) error, dialer net.Dialer) connectionResult {
	r := connectionResult{rec: rec}

	if len(rec.Key) == 0 {
		raw, e := dialer.DialContext(ctx, "tcp4", endpoint)
		if e != nil {
			r.err = errNotFound
			return r
		}
		next, e := pairChannel(ctx, raw, false, myName(), ask)
		if e != nil {
			r.err = e
			return r
		}
		next.Address = addr
		if save(ctx, next) != nil {
			r.err = errors.New("无法保存配对，请在两端取消配对后重试")
			return r
		}
		rec = next
		r.rec = rec
	}
	dial := tls.Dialer{NetDialer: &dialer, Config: linkTLS(rec.Key, false)}
	s, err := dial.DialContext(ctx, "tcp4", endpoint)
	if err != nil {
		r.err = errors.New("等待对方上线，请确认两端均已更新到 0.7 或更高版本")
		return r
	}
	c := s.(*tls.Conn)
	p, e := read(c)
	if e != nil || p[0] != ready {
		c.NetConn().Close()
		r.err = errors.New("对方暂未就绪，请稍后重试")
		return r
	}
	if addr != rec.Address {
		rec.Address = addr
		save(ctx, rec)
	}
	r.c = c
	r.hello = p
	r.rec = rec
	return r
}
