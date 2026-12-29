//go:build flow

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// A button, relative delta, key, wheel or crossing is an ordering barrier.
// Preserve the entire path while dragging, even when the receiver is busy.
type inputQueue struct {
	mu           sync.Mutex
	buf          [512]frame
	first, count int
	dragging     bool
}

func (q *inputQueue) push(p frame) (notify, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch p[0] {
	case mouse:
		q.dragging = p[1] != 0
	case leave, enter, enterAt:
		q.dragging = false
	case pointerAt:
		if q.count > 0 && !q.dragging {
			prev := &q.buf[(q.first+q.count-1)%len(q.buf)]
			if prev[0] == pointerAt {
				*prev = p
				return false, true
			}
		}
	}
	if q.count == len(q.buf) {
		return false, false
	}
	q.buf[(q.first+q.count)%len(q.buf)] = p
	q.count++
	return q.count == 1, true
}
func (q *inputQueue) pop() (p frame, ok, more bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.count == 0 {
		return frame{}, false, false
	}
	p = q.buf[q.first]
	q.first = (q.first + 1) % len(q.buf)
	q.count--
	return p, true, q.count > 0
}

type inputStream struct {
	out       inputQueue
	wake      chan struct{}
	cancel    context.CancelFunc
	start     time.Time
	lastProbe atomic.Int64
	rtt       atomic.Int64
	quiet     <-chan struct{}
	receipt   atomic.Bool
}

func (s *inputStream) quieted() bool {
	select {
	case <-s.quiet:
		return true
	default:
		return false
	}
}

func standbyFrame(p frame) bool {
	return p == (frame{wakeStandby}) || p == (frame{wakeRequest}) || p == (frame{wakeReceipt})
}

// The transition is one-way. quiesce also clears a deadline on a read
// already in progress. Recheck after setting it to cover a concurrent lock.
func (s *inputStream) readControl(c net.Conn) (p frame, err error) {
	if !s.quieted() {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
	}
	if s.quieted() {
		c.SetReadDeadline(time.Time{})
	}
	_, err = io.ReadFull(c, p[:])
	return
}

func (s *inputStream) emit(p frame) {
	if s.quieted() && !standbyFrame(p) {
		return
	}
	notify, ok := s.out.push(p)
	if !ok {
		s.cancel()
		return
	}
	if notify {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// Both clocks remain local. A negotiated ping echoes a sequence marker once.
func (s *inputStream) probe() frame {
	p := frame{ping, 1}
	stamp := time.Since(s.start).Nanoseconds()
	if s.lastProbe.Swap(stamp) != 0 {
		s.rtt.Store(-1)
	}
	le.PutUint64(p[1:], uint64(stamp)<<2|1)
	return p
}
func (s *inputStream) heartbeat(p frame) {
	switch p[1] & 3 {
	case 1:
		p[1]++
		s.emit(p)
	case 2:
		stamp := int64(le.Uint64(p[1:]) >> 2)
		if stamp > 0 && s.lastProbe.CompareAndSwap(stamp, 0) {
			s.rtt.Store(max(1, (time.Since(s.start).Nanoseconds()-stamp+500000)/1000000))
		}
	}
}
func (s *inputStream) transmit(ctx context.Context, c net.Conn, extended bool) {
	defer s.cancel()
	interval := 350 * time.Millisecond
	if extended {
		interval = 750 * time.Millisecond
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	quiet := s.quiet
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-quiet:
			tick.Stop()
			quiet = nil
		case <-tick.C:
			if s.quieted() {
				continue
			}
			p := frame{ping}
			if extended {
				p = s.probe()
			}
			if send(c, p) != nil {
				return
			}
		case <-s.wake:
			for range 64 {
				p, ok, more := s.out.pop()
				if !ok {
					break
				}
				if s.quieted() && !standbyFrame(p) {
					continue
				}
				if p == (frame{wakeRequest}) {
					// No keepalives. Only check for a dead path on an explicit push.
					s.receipt.Store(true)
					time.AfterFunc(4*time.Second, func() {
						if s.receipt.Swap(false) {
							s.cancel()
						}
					})
				}
				if ctx.Err() != nil || send(c, p) != nil {
					return
				}
				if !more {
					break
				}
			}
			// A producer only wakes the consumer on the empty-to-nonempty edge.
			s.out.mu.Lock()
			more := s.out.count > 0
			s.out.mu.Unlock()
			if more {
				select {
				case s.wake <- struct{}{}:
				default:
				}
			}
		}
	}
}
func linkSummary() string {
	if connected == nil {
		return "未连接"
	}
	label := connected.adapter
	if connected.wake.peerLocked {
		return label + " · 对方已锁屏"
	}
	if s := connected.stream; s != nil {
		if ms := s.rtt.Load(); ms > 0 {
			label += fmt.Sprintf(" · 往返 %d ms", ms)
		} else if ms < 0 {
			label += " · 延迟过高"
		} else if s.lastProbe.Load() > 0 {
			label += " · 测量中"
		}
	}
	return label
}
