//go:build flow

package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The TCP listener is fixed at pairing time. It has no special input privileges.
type networkRole byte

const (
	legacyRole networkRole = iota
	dialRole
	listenRole
)

func roleFor(server bool) networkRole {
	if server {
		return listenRole
	}
	return dialRole
}

type bond struct {
	Role           networkRole `json:",omitempty"`
	Side           edgeSide    `json:",omitempty"`
	Shift          int         `json:",omitempty"`
	Sizes          calibration `json:",omitzero"`
	Name           string
	Address        string
	Key            []byte
	Clip           clipMode        `json:",omitempty"`
	AllowWake      bool            `json:",omitempty"`
	AllowLockInput bool            `json:",omitempty"`
	Layouts        []layoutProfile `json:",omitempty"`
}

func deviceName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 52 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune(" ._-()", r) {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
func myName() string {
	s, _ := os.Hostname()
	if n := deviceName(strings.TrimSuffix(s, ".local")); n != "" {
		return n
	}
	return "TwinFlow"
}
func bondPath() (string, error) {
	d, e := os.UserConfigDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(d, "TwinFlow", "pair-v3.dat"), nil
}

var storage sync.Mutex

func loadBond() (bond, error) {
	storage.Lock()
	defer storage.Unlock()
	return loadBondLocked()
}
func loadBondLocked() (bond, error) {
	path, e := bondPath()
	if e != nil {
		return bond{}, e
	}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return bond{}, nil
	}
	if e != nil {
		return bond{}, e
	}
	b, e = protect(b, false)
	if e != nil {
		return bond{}, e
	}
	var rec bond
	if json.Unmarshal(b, &rec) != nil || rec.Role > listenRole || len(rec.Key) != 32 || !lan(net.ParseIP(rec.Address)) || rec.Name == "" || deviceName(rec.Name) != rec.Name {
		return bond{}, errors.New("配对记录不可用")
	}
	if rec.Clip > clipOn {
		rec.Clip = clipNew
	}
	return rec, nil
}
func storeBond(ctx context.Context, rec bond) error {
	storage.Lock()
	defer storage.Unlock()
	return storeBondLocked(ctx, rec)
}

// A late write from a closed session must never recreate a forgotten pair.
func changeBond(ctx context.Context, key []byte, update func(*bond)) error {
	storage.Lock()
	defer storage.Unlock()
	b, err := loadBondLocked()
	if err != nil || len(key) != 32 || !bytes.Equal(b.Key, key) {
		return errors.New("设备配对已变更")
	}
	update(&b)
	return storeBondLocked(ctx, b)
}
func storeBondLocked(ctx context.Context, rec bond) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	path, e := bondPath()
	if e != nil {
		return e
	}
	if len(rec.Key) == 0 {
		e = os.Remove(path)
		if os.IsNotExist(e) {
			return nil
		}
		return e
	}
	dir := filepath.Dir(path)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	b, e := json.Marshal(rec)
	if e != nil {
		return e
	}
	b, e = protect(b, true)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".pair-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	err := f.Close()
	if e != nil {
		return e
	}
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return os.Rename(f.Name(), path)
}

type confirmation func(context.Context, string, string) bool

var rejected = errors.New("配对未完成，请在两台设备上核对并确认数字")

const pairProtocol = "twinflow-pair-4"

// The first TLS channel is for comparison only. It can never carry input.
// Publish commitments before revealing nonces so neither peer can choose
// its nonce after learning the other's. Bind both names to the comparison.
func pairChannel(ctx context.Context, raw net.Conn, server bool, local string, ask confirmation) (bond, error) {
	var cfg *tls.Config
	if server {
		var seed [32]byte
		rand.Read(seed[:])
		cfg = &tls.Config{Certificates: []tls.Certificate{identity(seed[:], "receiver")}}
	} else {
		// No prior identity exists. Trust requires an out-of-band comparison below.
		cfg = &tls.Config{InsecureSkipVerify: true}
	}
	cfg.NextProtos = []string{pairProtocol}
	cfg.MinVersion = tls.VersionTLS13
	cfg.SessionTicketsDisabled = true
	var c *tls.Conn
	if server {
		c = tls.Server(raw, cfg)
	} else {
		c = tls.Client(raw, cfg)
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	raw.SetDeadline(time.Now().Add(5 * time.Second))
	if c.HandshakeContext(ctx) != nil {
		return bond{}, rejected
	}
	state := c.ConnectionState()
	if state.NegotiatedProtocol != pairProtocol {
		return bond{}, rejected
	}
	var me, other [96]byte
	rand.Read(me[:32])
	copy(me[32:], deviceName(local))
	commit := sha256.Sum256(me[:])
	var received [32]byte
	exchange := func(mine, theirs []byte) bool {
		write := func() bool { _, e := c.Write(mine); return e == nil }
		read := func() bool { _, e := io.ReadFull(c, theirs); return e == nil }
		if server {
			return read() && write()
		}
		return write() && read()
	}
	if !exchange(commit[:], received[:]) || !exchange(me[:], other[:]) || sha256.Sum256(other[:]) != received {
		return bond{}, rejected
	}
	name := strings.TrimRight(string(other[32:]), "\x00")
	if name == "" || deviceName(name) != name {
		return bond{}, rejected
	}
	input := append(me[:], other[:]...)
	if server {
		input = append(other[:], me[:]...)
	}
	material, e := state.ExportKeyingMaterial("TwinFlow compared pairing v4", input, 36)
	if e != nil {
		return bond{}, e
	}
	pin := fmt.Sprintf("%08d", le.Uint32(material[:4])%100000000)
	verify, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	raw.SetDeadline(time.Now().Add(76 * time.Second))
	// Monitor peer rejection and lost connections while the UI is open.
	peer := make(chan bool, 1)
	go func() {
		var response [1]byte
		_, err := io.ReadFull(c, response[:])
		ok := err == nil && response[0] == 1
		if !ok {
			cancel()
		}
		peer <- ok
	}()
	if !ask(verify, name, pin) || verify.Err() != nil {
		return bond{}, rejected
	}
	if _, err := c.Write([]byte{1}); err != nil {
		return bond{}, rejected
	}
	select {
	case ok := <-peer:
		if !ok {
			return bond{}, rejected
		}
	case <-verify.Done():
		return bond{}, rejected
	}
	return bond{Name: name, Key: material[4:], Role: roleFor(server)}, nil
}

// The v4 hello has no unused feature bits. Only advertise the extension
// on the mutually authenticated control connection, never while pairing.
const lockProtocol = "twinflow-control-4-lock"

func linkTLS(key []byte, server bool) *tls.Config {
	cfg := secure(key, server)
	cfg.NextProtos = []string{lockProtocol, "twinflow-control-4"}
	return cfg
}

const discoverPort = 49382
const probe = "TwinFlow/4?"
const answer = "TwinFlow/4!"

type nearby struct{ Name, Address string }

func neighbors(src net.IP, nets []net.IPNet) bool {
	if !lan(src) {
		return false
	}
	for _, n := range nets {
		if n.Contains(src) && !src.Equal(n.IP) {
			return true
		}
	}
	return false
}
func broadcast(n net.IPNet) net.IP {
	dst := append(net.IP(nil), n.IP.To4()...)
	if len(n.Mask) != 4 || len(dst) != 4 {
		return nil
	}
	for i := range dst {
		dst[i] |= ^n.Mask[i]
	}
	if !lan(dst) {
		return nil
	}
	return dst
}
func proof(key []byte, body string) string {
	if len(key) == 0 {
		return ""
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(body))
	return string(m.Sum(nil)[:16])
}
func reply(request string, b bond, name string) string {
	if len(request) < len(probe)+16 || !strings.HasPrefix(request, probe) {
		return ""
	}
	q := request[:len(probe)+16]
	if !hmac.Equal([]byte(request), []byte(q+proof(b.Key, q))) {
		return ""
	}
	body := answer + q[len(probe):] + deviceName(name)
	return body + proof(b.Key, body)
}
func parseReply(msg, nonce string, key []byte) string {
	prefix := answer + nonce
	if !strings.HasPrefix(msg, prefix) || len(msg) > 128 {
		return ""
	}
	if len(key) > 0 {
		if len(msg) < len(prefix)+16 {
			return ""
		}
		body := msg[:len(msg)-16]
		if !hmac.Equal([]byte(msg[len(body):]), []byte(proof(key, body))) {
			return ""
		}
		msg = body
	}
	n := msg[len(prefix):]
	if deviceName(n) != n {
		return ""
	}
	return n
}

// Broadcast reception needs a wildcard socket. Validate the incoming
// interface from packet metadata before inspecting or answering a probe.
// Send the response on the same interface, from the discovery port.
func announce(ctx context.Context, b bond, nets []lanAdapter) {
	strict := nets[0].strict
	sock, err := (lanAdapter{strict: strict}).udp(ctx, discoverPort)
	if err != nil {
		return
	}
	defer sock.Close()
	defer context.AfterFunc(ctx, func() { sock.Close() })()
	var buf [128]byte
	name := myName()
	for ctx.Err() == nil {
		size, index, src, e := readDatagram(sock, buf[:], strict)
		if e != nil {
			return
		}
		for _, n := range nets {
			if !n.accepts(src.IP, index) {
				continue
			}
			msg := reply(string(buf[:size]), b, name)
			if msg != "" && ctx.Err() == nil {
				if strict {
					sock.WriteMsgUDP([]byte(msg), n.packetInfo(), src)
				} else {
					sock.WriteToUDP([]byte(msg), src)
				}
			}
			break
		}
	}
}
func discover(parent context.Context, b bond) []nearby {
	if parent.Err() != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	nets := targets()
	var wg sync.WaitGroup
	ch := make(chan nearby, 16)
	for rank, n := range nets {
		dst := broadcast(n.IPNet)
		if dst == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sock, e := n.udp(ctx, 0)
			if e != nil {
				return
			}
			defer sock.Close()
			defer context.AfterFunc(ctx, func() { sock.Close() })()
			var rnd [16]byte
			rand.Read(rnd[:])
			nonce := string(rnd[:])
			q := probe + nonce
			sock.SetDeadline(time.Now().Add(1100 * time.Millisecond))
			if !n.current() || ctx.Err() != nil {
				return
			}
			if _, e = sock.WriteToUDP([]byte(q+proof(b.Key, q)), &net.UDPAddr{IP: dst, Port: discoverPort}); e != nil {
				return
			}
			var buf [256]byte
			for {
				size, index, src, err := readDatagram(sock, buf[:], n.strict)
				if err != nil {
					return
				}
				if src.Port != discoverPort || !n.accepts(src.IP, index) {
					continue
				}
				name := parseReply(string(buf[:size]), nonce, b.Key)
				if name != "" {
					select {
					case ch <- nearby{name, src.IP.String()}:
						// A previously paired peer has proved its identity.
						// No other answer can outrank the preferred adapter.
						// Never shorten a new pairing scan.
						if len(b.Key) != 0 {
							if rank == 0 {
								cancel()
							}
							return
						}
					default:
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(ch)
	if parent.Err() != nil {
		return nil
	}
	var found []nearby
	seen := map[string]bool{}
	for d := range ch {
		if !seen[d.Address] {
			found = append(found, d)
			seen[d.Address] = true
		}
	}
	rank := func(d nearby) int {
		for j, n := range nets {
			if n.accepts(net.ParseIP(d.Address), n.index) {
				return j
			}
		}
		return len(nets)
	}
	slices.SortStableFunc(found, func(a, b nearby) int { return rank(a) - rank(b) })
	return found
}
