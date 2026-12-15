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
	if !neighbors(ip, targets()) {
		r.err = errors.New("请填写与本机同一局域网的 Mac IPv4 地址")
		return r
	}
	return dialSession(ctx, rec, addr, net.JoinHostPort(addr, port), ask, storeBond)
}
func dialSession(ctx context.Context, rec bond, addr, endpoint string, ask confirmation, save func(context.Context, bond) error) connectionResult {
	r := connectionResult{rec: rec}
	dialer := net.Dialer{Timeout: 4 * time.Second}
	if len(rec.Key) == 0 {
		raw, e := dialer.DialContext(ctx, "tcp4", endpoint)
		if e != nil {
			r.err = errors.New("没有找到 Mac，请确认对方已开始接收")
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
		r.err = errors.New("无法连接已配对的 Mac，请检查它是否在接收")
		return r
	}
	c := s.(*tls.Conn)
	p, e := read(c)
	if e != nil || p[0] != ready {
		c.NetConn().Close()
		r.err = errors.New("Mac 暂未就绪，请稍后重试")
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
