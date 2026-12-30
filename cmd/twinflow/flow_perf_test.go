//go:build flow

package main

import (
	"context"
	"crypto/tls"
	"image"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// These benchmarks never open an input device or access the system clipboard.
// Use a low gain and alternating directions to stay inside the same display.
func BenchmarkPointer(b *testing.B) {
	b.Run("receive", func(b *testing.B) {
		screen := new(testScreen)
		d := duplex{receiving: true, seamless: true, screen: screen}
		d.here = newDisplay(2560, 1440, 96, 1000, 0)
		p := position(pointerAt, 960)
		le.PutUint16(p[3:], 500)
		b.ReportAllocs()
		for b.Loop() {
			p[1] ^= 1
			if e := d.incomingFrame(p); e != nil {
				b.Fatal(e)
			}
		}
		if screen.py != 500 || screen.x != int(le.Uint16(p[1:])) {
			b.Fatal("position lost")
		}
	})
	for _, grouped := range []bool{false, true} {
		name := "single"
		if grouped {
			name = "multiple"
		}
		b.Run(name, func(b *testing.B) {
			var seen frame
			m := newDisplay(2560, 1440, 96, 900, 0)
			if grouped {
				m.w *= 2
				m.group = &screenSet{[]image.Rectangle{image.Rect(0, 0, 2560, 1440), image.Rect(2560, 0, 5120, 1440)}}
			}
			d := duplex{sending: true, seamless: true, arrangement: arrangement{here: m, there: m, alignment: alignment{side: rightEdge}}, emit: func(f frame) { seen = f }}
			d.rebuildMap()
			d.path.at = vector{960, 500}
			var state inputs
			dx := 6
			b.ReportAllocs()
			for b.Loop() {
				d.local(state.move(dx, dx, 0, 0))
				dx = -dx
			}
			if seen[0] != pointerAt || !d.sending {
				b.Fatal("unexpected crossing")
			}
		})
	}
}

type countedControl struct {
	net.Conn
	writes atomic.Int64
}

func (c *countedControl) Write(p []byte) (int, error) {
	if p[0] != ping {
		c.writes.Add(1)
	}
	return c.Conn.Write(p)
}

// Prequeue an exact drag burst before waking the writer. Consecutive moves
// while dragging must all survive, even if the reader is slow. The single
// case measures the path when there is no backlog. Both use real TLS.
func BenchmarkControlTLS(b *testing.B) {
	for _, size := range []int{1, 32} {
		name := "single"
		if size > 1 {
			name = "drag32"
		}
		b.Run(name, func(b *testing.B) {
			left, right := net.Pipe()
			defer left.Close()
			defer right.Close()
			key := make([]byte, 32)
			tx := &countedControl{Conn: tls.Server(left, linkTLS(key, true))}
			rx := tls.Client(right, linkTLS(key, false))
			ctx, cancel := context.WithCancel(b.Context())
			defer cancel()
			ready := make(chan error, 1)
			go func() { ready <- tx.Conn.(*tls.Conn).HandshakeContext(ctx) }()
			if e := rx.HandshakeContext(ctx); e != nil {
				b.Fatal(e)
			}
			if e := <-ready; e != nil {
				b.Fatal(e)
			}
			tx.writes.Store(0)
			s := &inputStream{start: time.Now(), cancel: cancel, wake: make(chan struct{}, 1)}
			s.out.dragging = true
			var reader inputStream
			go s.transmit(ctx, tx, true)
			b.ReportAllocs()
			for b.Loop() {
				for i := range size {
					if _, ok := s.out.push(position(pointerAt, i)); !ok {
						b.Fatal("queue full")
					}
				}
				select {
				case s.wake <- struct{}{}:
				default:
				}
				for i := 0; i < size; {
					p, e := reader.readControl(rx)
					if e != nil {
						b.Fatal(e)
					}
					if p[0] == ping {
						continue
					}
					if p != position(pointerAt, i) {
						b.Fatalf("out of order at %d", i)
					}
					i++
				}
			}
			b.ReportMetric(float64(tx.writes.Load())/float64(b.N), "writes/op")
		})
	}
}

// Estimate time spent on the input thread when the Windows settings panel
// needs a full repaint. Does not call Win32 or require a visible window.
func BenchmarkPanel(b *testing.B) {
	v := panelState{Connected: true, Name: "Example", Trusted: true, Plan: previewGroups(), Clip: clipActive, Adapter: "Wi-Fi"}
	b.ReportAllocs()
	for b.Loop() {
		c := layout(v, 144)
		if len(c.Pixels) == 0 || len(c.Buttons) == 0 {
			b.Fatal("empty panel")
		}
	}
}
