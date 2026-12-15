package main

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"time"
)

func listen(s sink) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && lan(n.IP) {
			fmt.Println("Receiver IPv4:", n.IP)
		}
	}
	fmt.Print("请输入 发送端局域网 IPv4: ")
	var addr string
	fmt.Scanln(&addr)
	peer := net.ParseIP(addr)
	if !lan(peer) {
		log.Print("需要局域网 IPv4")
		return
	}
	route, e := net.DialUDP("udp4", nil, &net.UDPAddr{IP: peer, Port: 49381})
	if e != nil {
		log.Print(e)
		return
	}
	ip := route.LocalAddr().(*net.UDPAddr).IP
	route.Close()
	if !lan(ip) {
		return
	}
	listener, e := net.Listen("tcp4", net.JoinHostPort(ip.String(), port))
	if e != nil {
		log.Print(e)
		return
	}
	defer listener.Close()
	secret := make([]byte, 16)
	if _, e = rand.Read(secret); e != nil {
		panic(e)
	}
	cfg := secure(secret, true)
	fmt.Println("TwinHID 接收端", ip, "本次配对密钥", hex.EncodeToString(secret))
	for {
		raw, e := listener.Accept()
		if e != nil {
			return
		}
		if !raw.RemoteAddr().(*net.TCPAddr).IP.Equal(peer) {
			raw.Close()
			continue
		}
		c := tls.Server(raw, cfg)
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if e = c.Handshake(); e == nil {
			fmt.Println("已连接")
			if s == nil {
				e = send(c, frame{check})
				if e == nil {
					var f frame
					f, e = read(c)
					if e == nil && f[0] == check {
						fmt.Println("TLS OK")
						raw.Close()
						return
					}
				}
			} else {
				e = receive(c, s)
			}
		}
		raw.Close()
		log.Print("连接关闭: ", e)
	}
}

func dial() (net.Conn, error) {
	var addr, code string
	fmt.Print("Receiver IPv4: ")
	fmt.Scanln(&addr)
	if !lan(net.ParseIP(addr)) {
		return nil, fmt.Errorf("private IPv4 required")
	}
	fmt.Print("Session key: ")
	fmt.Scanln(&code)
	secret, e := hex.DecodeString(code)
	if e != nil || len(secret) != 16 {
		return nil, fmt.Errorf("invalid key")
	}
	c, e := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp4", net.JoinHostPort(addr, port), secure(secret, false))
	if e != nil {
		return nil, e
	}
	p, e := read(c)
	if e == nil && p[0] == check {
		e = send(c, frame{check})
		c.Close()
		if e == nil {
			fmt.Println("TLS OK. No input captured. Press Enter.")
			fmt.Scanln()
		}
		return nil, e
	}
	if e != nil || p[0] != ready {
		c.Close()
		return nil, fmt.Errorf("receiver unavailable")
	}
	return c, nil
}
