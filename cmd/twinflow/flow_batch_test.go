//go:build flow

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type fragmentedControl struct {
	net.Conn
	data      *bytes.Reader
	fragment  int
	deadlines int
}

func (c *fragmentedControl) Read(p []byte) (int, error) {
	return c.data.Read(p[:min(c.fragment, len(p))])
}

func (c *fragmentedControl) SetReadDeadline(time.Time) error { c.deadlines++; return nil }

func TestControlFragmentation(t *testing.T) {
	var data []byte
	for i := range 130 {
		p := position(pointerAt, i)
		data = append(data, p[:]...)
	}
	data = append(data, keyboard, 1)
	for _, n := range []int{1, 2, 7, 8, 9, 10, 13, 36, 275, 301, 2000} {
		s := new(inputStream)
		r := &fragmentedControl{fragment: n, data: bytes.NewReader(data)}
		for i := range 130 {
			p, e := s.readControl(r)
			if e != nil || p != position(pointerAt, i) {
				t.Fatal(n, i, e, p)
			}
		}
		if _, e := s.readControl(r); !errors.Is(e, io.ErrUnexpectedEOF) {
			t.Fatal("truncated frame", e)
		}
	}
}

func TestControlDeadlineBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := new(inputStream)
		r := &fragmentedControl{fragment: frameBytes, data: bytes.NewReader(make([]byte, 1000*frameBytes))}
		for range 1000 {
			if _, err := s.readControl(r); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
		}
		if r.deadlines != 10 {
			t.Fatal("unexpected deadline changes", r.deadlines)
		}
	})
}

func TestControlBatchOrder(t *testing.T) {
	// Cross a ring-buffer wrap, several batches and two input barriers.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	s := &inputStream{wake: make(chan struct{}, 1), cancel: cancel, start: time.Now()}
	s.out.first = len(s.out.buf) - 3
	want := []frame{{enter}, {mouse, 1}}
	for i := range 94 {
		want = append(want, position(pointerAt, i))
	}
	want = append(want, frame{mouse}, frame{keyboard, 2}, frame{preciseScroll, 1}, frame{keyboard}, frame{leave})
	for _, f := range want {
		s.emit(f)
	}
	go s.transmit(ctx, a, true)
	// Old versions read one frame at a time, including from a larger write.
	for _, p := range want {
		got, err := read(b)
		if err != nil || got != p {
			t.Fatal("out of order", p, got, err)
		}
	}
	s.emit(frame{crossingPause, 1})
	got, err := read(b)
	if err != nil || got != (frame{crossingPause, 1}) {
		t.Fatal("failed to rearm", got, err)
	}
}

func TestControlStandbyBacklog(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	quiet := make(chan struct{})
	s := &inputStream{quiet: quiet, wake: make(chan struct{}, 1), cancel: cancel, start: time.Now()}
	for range 77 {
		s.emit(frame{keyboard, 1})
	}
	close(quiet)
	s.emit(frame{wakeStandby})
	s.emit(frame{mouse, 1})
	s.emit(frame{wakeReceipt})
	go s.transmit(ctx, a, true)
	for _, p := range []frame{{wakeStandby}, {wakeReceipt}} {
		got, err := read(b)
		if err != nil || got != p {
			t.Fatal("normal input leaked into standby", p, got, err)
		}
	}
}

func TestSharedRTT(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := inputStream{pulse: pulseLead, start: time.Now().Add(-72 * time.Hour)}
		b := inputStream{pulse: pulseEcho}
		probe := a.probe()
		time.Sleep(4 * time.Millisecond)
		b.heartbeat(probe)
		ack, ok, _ := b.out.pop()
		if !ok {
			t.Fatal("missing reply")
		}
		time.Sleep(5 * time.Millisecond)
		a.heartbeat(ack)
		if a.rtt.Load() != 9 {
			t.Fatal("round-trip", a.rtt.Load())
		}
		time.Sleep(750 * time.Millisecond)
		b.heartbeat(a.probe())
		if b.rtt.Load() != 9 {
			t.Fatal("measurement not shared")
		}
		a.heartbeat(ack)
		if a.lastProbe.Load() == 0 {
			t.Fatal("stale acknowledgement")
		}
		time.Sleep(750 * time.Millisecond)
		b.heartbeat(a.probe())
		if b.rtt.Load() != -1 || a.rtt.Load() != -1 {
			t.Fatal("missed ping not shown")
		}
	})
}

func TestSharedRTTWrap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const wrap = time.Duration(sharedStampMask + 1)
		a := inputStream{pulse: pulseLead, start: time.Now().Add(-wrap + time.Millisecond)}
		b := inputStream{pulse: pulseEcho}
		for _, age := range []time.Duration{wrap - time.Millisecond, wrap, wrap + time.Millisecond, 3 * wrap} {
			time.Sleep(age - time.Since(a.start))
			b.heartbeat(a.probe())
			p, ok, _ := b.out.pop()
			if !ok {
				t.Fatal("missing reply", age)
			}
			time.Sleep(time.Millisecond)
			a.heartbeat(p)
			if a.lastProbe.Load() != 0 || a.rtt.Load() != 1 {
				t.Fatal("lost RTT on timestamp wrap", age)
			}
		}
	})
}

// Optional wall-clock soak for the actual TLS transport. No OS input,
// application windows, system clipboard or network interfaces are involved.
func TestSharedIdleSession(t *testing.T) {
	raw := os.Getenv("TWINFLOW_TEST_SHARED_IDLE")
	if raw == "" {
		t.Skip("set TWINFLOW_TEST_SHARED_IDLE to a duration, e.g. 2m")
	}
	idle, err := time.ParseDuration(raw)
	if err != nil || idle < 2*time.Second {
		t.Fatal("expected at least 2s")
	}
	ctx, cancel := context.WithCancel(t.Context())
	a, b := net.Pipe()
	key := make([]byte, 32)
	conns := [2]*tls.Conn{tls.Server(a, linkTLS(key, true)), tls.Client(b, linkTLS(key, false))}
	var wg sync.WaitGroup
	defer func() { cancel(); a.Close(); b.Close(); wg.Wait() }()
	var streams [2]*inputStream
	received := make(chan frame, 128)
	start := time.Now()
	for i, c := range conns {
		s := &inputStream{start: start, cancel: cancel, wake: make(chan struct{}, 1), pulse: []pulseRole{pulseLead, pulseEcho}[i]}
		streams[i] = s
		wg.Go(func() { s.transmit(ctx, c, true) })
		wg.Go(func() {
			for {
				p, e := s.readControl(c)
				if e != nil {
					cancel()
					return
				}
				if p[0] == ping {
					s.heartbeat(p)
					continue
				}
				select {
				case received <- p:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	verify := func() {
		t.Helper()
		for _, s := range streams {
			want := []frame{{enter}, {mouse, 1}}
			for j := range 64 {
				want = append(want, position(pointerAt, j))
			}
			want = append(want, frame{mouse}, frame{keyboard, 32, 0, 4}, frame{keyboard}, frame{leave})
			for _, p := range want {
				s.emit(p)
			}
			for _, p := range want {
				select {
				case got := <-received:
					if got != p {
						t.Fatal("changed order", got, p)
					}
				case <-ctx.Done():
					t.Fatal("connection lost", time.Since(start))
				}
			}
			if s.rtt.Load() <= 0 {
				t.Fatal("missing link measurement")
			}
		}
		t.Logf("elapsed %s, bidirectional drag, key release and return OK", time.Since(start).Round(time.Second))
	}
	periodic := time.NewTicker(time.Hour)
	defer periodic.Stop()
	finish := time.NewTimer(idle)
	defer finish.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("connection lost", time.Since(start))
		case <-periodic.C:
			verify()
		case <-finish.C:
			verify()
			return
		}
	}
}

// Count both directions, with no desktop or network access and no real wait.
func TestHeartbeatIdleBudget(t *testing.T) {
	for _, paired := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			var count [2]int
			for i, c := range []net.Conn{a, b} {
				s := &inputStream{wake: make(chan struct{}, 1), cancel: cancel, start: time.Now()}
				if paired {
					s.pulse = []pulseRole{pulseLead, pulseEcho}[i]
				}
				go s.transmit(ctx, c, true)
				go func() {
					for {
						p, e := s.readControl(c)
						if e != nil {
							return
						}
						count[i]++
						s.heartbeat(p)
					}
				}()
			}
			time.Sleep(60*time.Second + 10*time.Millisecond)
			synctest.Wait()
			want := 160
			if paired {
				want = 80
			}
			if count != [2]int{want, want} || ctx.Err() != nil {
				t.Fatal(paired, count, ctx.Err())
			}
			t.Logf("shared=%t: %d total frames in 60 s", paired, count[0]+count[1])
		})
	}
}
