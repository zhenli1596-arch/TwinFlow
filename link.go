package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"time"
)

// Both endpoints derive distinct TLS identities from the receiver's fresh
// 128-bit pairing secret. No discovery packets or persistent credentials.
func identity(secret []byte, name string) tls.Certificate {
	seed := sha256.Sum256(append([]byte("TwinHID/1/"+name), secret...))
	key := ed25519.NewKeyFromSeed(seed[:])
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: time.Unix(0, 0), NotAfter: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, key.Public(), key)
	if err != nil {
		panic(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		panic(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}
func secure(secret []byte, server bool) *tls.Config {
	local, peer := identity(secret, "sender"), identity(secret, "receiver")
	if server {
		local, peer = peer, local
	}
	roots := x509.NewCertPool()
	roots.AddCert(peer.Leaf)
	return &tls.Config{MinVersion: tls.VersionTLS13, ServerName: "receiver", Certificates: []tls.Certificate{local}, RootCAs: roots, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, SessionTicketsDisabled: true}
}

const port = "49381"
const (
	ping byte = iota
	enter
	leave
	mouse
	keyboard
	ready
	check
)

type frame [9]byte

var le = binary.LittleEndian

func position(kind byte, y int) frame { p := frame{kind}; le.PutUint16(p[1:], uint16(y)); return p }
func send(c net.Conn, p frame) error {
	c.SetWriteDeadline(time.Now().Add(time.Second))
	_, e := c.Write(p[:])
	return e
}
func read(c net.Conn) (p frame, e error) {
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, e = io.ReadFull(c, p[:])
	return
}
func lan(ip net.IP) bool { return ip.To4() != nil && ip.IsPrivate() }

type sink interface {
	enter(uint16) error
	edge(dx, dy int16) int
	report(bool, []byte) error
}

func release(s sink) error {
	if r, ok := s.(interface{ reset() error }); ok {
		return r.reset()
	}
	a := s.report(true, make([]byte, 8))
	b := s.report(false, make([]byte, 7))
	return errors.Join(a, b)
}
func receive(c net.Conn, s sink) error {
	return receiveWithReady(c, s, frame{ready})
}
func receiveWithReady(c net.Conn, s sink, hello frame) error {
	active := false
	defer func() {
		if active {
			release(s)
		}
	}()
	if e := send(c, hello); e != nil {
		return e
	}
	for {
		p, e := read(c)
		if e != nil {
			return e
		}
		switch p[0] {
		case ping:
			e = send(c, frame{ping})
		case enter:
			if active {
				return errors.New("duplicate enter")
			}
			active = true
			e = s.enter(le.Uint16(p[1:]))
		case leave:
			if active {
				e = release(s)
				active = false
			}
		case mouse, keyboard:
			if !active {
				continue
			}
			if p[0] == keyboard {
				e = s.report(true, p[1:])
			} else {
				dx := int16(le.Uint16(p[2:]))
				y := -1
				if dx > 0 && p[1] == 0 {
					y = s.edge(dx, int16(le.Uint16(p[4:])))
				}
				if y >= 0 {
					if e = release(s); e == nil {
						active = false
						e = send(c, position(leave, y))
					}
				} else {
					e = s.report(false, p[1:8])
				}
			}
		default:
			return errors.New("invalid frame")
		}
		if e != nil {
			return e
		}
	}
}

func readReturns(c net.Conn, back func(uint16)) {
	for {
		p, e := read(c)
		if e != nil {
			return
		}
		if p[0] == leave {
			back(le.Uint16(p[1:]))
		} else if p[0] != ping {
			return
		}
	}
}
func transmitFrames(c net.Conn, frames <-chan frame) {
	transmitFramesContext(context.Background(), c, frames)
}
func transmitFramesContext(ctx context.Context, c net.Conn, frames <-chan frame) {
	t := time.NewTicker(350 * time.Millisecond)
	defer t.Stop()
	for {
		var p frame
		select {
		case <-ctx.Done():
			return
		case p = <-frames:
		case <-t.C:
			p = frame{ping}
		}
		if send(c, p) != nil {
			return
		}
	}
}
