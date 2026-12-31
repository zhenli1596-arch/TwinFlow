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

const (
	frameBytes  = len(frame{})
	burstFrames = 32
	// Refresh socket deadlines at most ten times a second during a burst.
	// They still expire no later than the original 1s write / 2s read bounds.
	deadlineStep = 100 * time.Millisecond
)

func (q *inputQueue) push(p frame) (notify, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch p[0] &^ lockTag {
	case mouse:
		q.dragging = p[1] != 0
	case leave, enter, enterAt:
		q.dragging = false
	case pointerAt:
		if q.count > 0 && !q.dragging {
			prev := &q.buf[(q.first+q.count-1)%len(q.buf)]
			if prev[0] == p[0] {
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
	if p[0] == lockTag|keyboard {
		q.buf[q.first] = frame{}
	}
	q.first = (q.first + 1) % len(q.buf)
	q.count--
	return p, true, q.count > 0
}

// Drain only frames already queued, never wait to fill a packet. One write
// is still an ordered sequence of the original fixed-size v4 messages.
func (q *inputQueue) take(dst *[burstFrames * frameBytes]byte) (size int, more bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := min(q.count, burstFrames)
	for range n {
		copy(dst[size:], q.buf[q.first][:])
		if q.buf[q.first][0] == lockTag|keyboard {
			q.buf[q.first] = frame{}
		}
		size += frameBytes
		q.first = (q.first + 1) % len(q.buf)
	}
	q.count -= n
	return size, q.count != 0
}

// Two new peers share the listener's RTT measurement. The dialer needs
// no ticker. Older peers continue to send independent probes unchanged.
type pulseRole byte

const (
	pulseBoth pulseRole = iota
	pulseLead
	pulseEcho
)

type inputStream struct {
	out       inputQueue
	wake      chan struct{}
	cancel    context.CancelFunc
	start     time.Time
	lastProbe atomic.Int64
	rtt       atomic.Int64
	quiet     <-chan struct{}
	receipt   atomic.Bool
	lockInput atomic.Bool
	pulse     pulseRole
	// Only the control reader accesses these, including on fragmented TLS reads.
	readBuf  [burstFrames * frameBytes]byte
	unread   []byte
	nextRead time.Time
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

func (s *inputStream) allowedInStandby(p frame) bool {
	if s.lockInput.Load() {
		return p == (frame{lockStandby}) || lockFrame(p)
	}
	return standbyFrame(p)
}

// The transition is one-way. quiesce also clears a deadline on a read
// already in progress. Recheck after setting it to cover a concurrent lock.
func (s *inputStream) readControl(c net.Conn) (frame, error) {
	if len(s.unread) < frameBytes {
		if !s.quieted() {
			now := time.Now()
			if !now.Before(s.nextRead) {
				c.SetReadDeadline(now.Add(2 * time.Second))
				s.nextRead = now.Add(deadlineStep)
				if s.quieted() {
					c.SetReadDeadline(time.Time{})
				}
			}
		}
		n := copy(s.readBuf[:], s.unread)
		got, err := io.ReadAtLeast(c, s.readBuf[n:], frameBytes-n)
		if err != nil {
			if n != 0 && err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return frame{}, err
		}
		s.unread = s.readBuf[:n+got]
	}
	p := frame(s.unread)
	if p[0] == lockTag|keyboard {
		clear(s.unread[:frameBytes])
	}
	s.unread = s.unread[frameBytes:]
	return p, nil
}

func (s *inputStream) emit(p frame) {
	if s.quieted() && !s.allowedInStandby(p) {
		return
	}
	notify, ok := s.out.push(p)
	if !ok {
		s.cancel()
		return
	}
	if notify {
		s.notify()
	}
}

func (s *inputStream) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// The timestamp belongs to the measuring peer. In shared mode its low 46
// bits identify the probe, and the top 16 bits carry the previous RTT in
// milliseconds (-1 when the last reply did not arrive). No clock sync.
const sharedStampMask = 1<<46 - 1

func (s *inputStream) probe() frame {
	p := frame{ping, 1}
	stamp := max(1, time.Since(s.start).Nanoseconds())
	if s.lastProbe.Swap(stamp) != 0 {
		s.rtt.Store(-1)
	}
	le.PutUint64(p[1:], uint64(stamp)<<2|1)
	if s.pulse == pulseLead {
		le.PutUint16(p[7:], uint16(min(32767, s.rtt.Load())))
	}
	return p
}
func (s *inputStream) heartbeat(p frame) {
	switch p[1] & 3 {
	case 1:
		if s.pulse == pulseEcho {
			s.rtt.Store(max(-1, int64(int16(le.Uint16(p[7:])))))
		}
		p[1]++
		s.emit(p)
	case 2:
		stamp := int64(le.Uint64(p[1:]) >> 2)
		if s.pulse == pulseLead {
			last := s.lastProbe.Load()
			if last&sharedStampMask != stamp&sharedStampMask {
				return
			}
			stamp = last
		}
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
	var tick *time.Ticker
	var beats <-chan time.Time
	if s.pulse != pulseEcho {
		tick = time.NewTicker(interval)
		defer tick.Stop()
		beats = tick.C
	}
	quiet := s.quiet
	var batch [burstFrames * frameBytes]byte
	var nextWrite time.Time
	for ctx.Err() == nil {
		var size int
		select {
		case <-ctx.Done():
			return
		case <-quiet:
			if tick != nil {
				tick.Stop()
			}
			beats = nil
			quiet = nil
			continue
		case <-beats:
			if s.quieted() {
				continue
			}
			p := frame{ping}
			if extended {
				p = s.probe()
			}
			size = copy(batch[:], p[:])
		case <-s.wake:
			var more bool
			size, more = s.out.take(&batch)
			if more {
				s.notify()
			}
		}
		if s.quieted() {
			size = s.standbyOnly(batch[:size])
		}
		if size == 0 || ctx.Err() != nil {
			continue
		}
		now := time.Now()
		if !now.Before(nextWrite) {
			c.SetWriteDeadline(now.Add(time.Second))
			nextWrite = now.Add(deadlineStep)
		}
		n, err := c.Write(batch[:size])
		if s.lockInput.Load() {
			clear(batch[:size])
		}
		if err != nil || n != size {
			return
		}
	}
}

// The screen may lock with normal input still in the queue. Recheck the
// whole batch after dequeueing and retain only explicit standby messages.
func (s *inputStream) standbyOnly(data []byte) int {
	size := 0
	for off := 0; off < len(data); off += frameBytes {
		p := frame(data[off:])
		if !s.allowedInStandby(p) {
			continue
		}
		if p == (frame{wakeRequest}) {
			s.receipt.Store(true)
			time.AfterFunc(4*time.Second, func() {
				if s.receipt.Swap(false) {
					s.cancel()
				}
			})
		}
		size += copy(data[size:], p[:])
	}
	return size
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
		} else if s.lastProbe.Load() > 0 || s.pulse == pulseEcho {
			label += " · 测量中"
		}
	}
	return label
}
