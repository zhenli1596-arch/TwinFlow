package main

import (
	"fmt"
	"net"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// Keep the lazy procedures themselves, not just the DLL. Calling NewProc
// for each message would resolve the same Windows symbol over and over.
type winLibrary struct {
	*syscall.LazyDLL
	procedures sync.Map
}

func (lib *winLibrary) proc(name string) *syscall.LazyProc {
	if p, ok := lib.procedures.Load(name); ok {
		return p.(*syscall.LazyProc)
	}
	p, _ := lib.procedures.LoadOrStore(name, lib.NewProc(name))
	return p.(*syscall.LazyProc)
}

var (
	user            = winLibrary{LazyDLL: syscall.NewLazyDLL("user32.dll")}
	getRawInputData = user.proc("GetRawInputData")
	getCursorPos    = user.proc("GetCursorPos")
	asyncKeyState   = user.proc("GetAsyncKeyState")
	getMessage      = user.proc("GetMessageW")
	dispatchMessage = user.proc("DispatchMessageW")
	defWindowProc   = user.proc("DefWindowProcW")
)

//go:uintptrescapes
func win(name string, a ...uintptr) uintptr { r, _, _ := user.proc(name).Call(a...); return r }

type point struct{ x, y int32 }
type rect struct{ l, t, r, b int32 }
type message struct {
	wnd     uintptr
	id      uint32
	w, l    uintptr
	time    uint32
	pt      point
	private uint32
}
type device struct {
	page, usage uint16
	flags       uint32
	wnd         uintptr
}
type windowClass struct {
	style                         uint32
	callback                      uintptr
	clsExtra, wndExtra            int32
	instance, icon, cursor, brush uintptr
	menu, name                    *uint16
}

const (
	wmInputDeviceChange = 0xfe
	wmInput             = 0xff
	wmTimer             = 0x113
	wmReturn            = 0x8001
	wmLost              = 0x8002
	wmEndControl        = 0x8003
	heldTimer           = 1
)

var hwnd, previous uintptr
var generation uintptr
var panelRun func(uintptr) error
var panelLost func()
var panelFailure func(error)
var height int
var active, armed bool

// TwinFlow supplies a visible, non-activating remote control indicator.
// The separate TwinHID prototype uses foreground Raw Input as before.
type remoteRoute struct {
	start     func(row int32, height int) bool
	stop      func()
	valid     func() bool
	paint     func()
	panelKeys func() bool
	rawKey    func(data [16]byte)
	side      func() edgeSide
	anchor    func() (int, int, bool)
	blocked   func(dx, dy int, flags uint16, extra uint32) bool
	cross     func(*bool, int, int, int, int) (int, bool)
	send      func(frame)
}

var route *remoteRoute
var monitoring bool
var state inputs
var out = make(chan frame, 512)

func register(remote bool) bool {
	// Local mode only subscribes to mouse reports.
	d := [2]device{{1, 2, 0x100, hwnd}, {1, 6, 1, 0}}
	if remote {
		// RIDEV_DEVNOTIFY lets us end a held key when its device disappears
		// without sending a break code.
		d = [2]device{{1, 2, 0x2030, hwnd}, {1, 6, 0x2230, hwnd}}
		if route != nil {
			// Only our own foreground settings panel uses raw keys. Never
			// subscribe to background keyboard input via RIDEV_INPUTSINK.
			d = [2]device{{1, 2, 0x2100, hwnd}, {1, 6, 0x2000, hwnd}}
			if route.panelKeys() {
				d[1].flags |= 0x230 // RIDEV_NOLEGACY | RIDEV_NOHOTKEYS
			}
		}
	}
	ok := win("RegisterRawInputDevices", uintptr(unsafe.Pointer(&d)), 2, unsafe.Sizeof(d[0])) != 0
	if ok {
		monitoring = true
	}
	return ok
}
func post(f frame) {
	if route != nil {
		if f[0] != leave && state.resumeWatch() && win("SetTimer", hwnd, heldTimer, heldInterval, 0) == 0 {
			win("PostMessageW", hwnd, wmEndControl, 0, generation)
			return
		}
		route.send(f)
		return
	}
	select {
	case out <- f:
	default:
		win("PostMessageW", hwnd, wmLost, 0, generation)
	}
}
func screenHeight() int {
	if h := int(win("GetSystemMetrics", 1)); h > 1 {
		height = h
	}
	return height
}
func monitorSize() (int, int) { return int(win("GetSystemMetrics", 0)), screenHeight() }
func neighbour() edgeSide {
	if route != nil {
		return route.side()
	}
	return leftEdge
}
func confine(x, y int32) bool {
	box := rect{x, y, x + 1, y + 1}
	return win("ClipCursor", uintptr(unsafe.Pointer(&box))) != 0
}
func restore(y int) { restoreAt(y, 4) }
func restoreAt(y, inset int) {
	w, h := monitorSize()
	side := neighbour()
	restorePoint(side.point(edgeRow(y, side.span(w, h)), inset, w, h))
}
func restorePoint(x, row int) {
	if !active {
		return
	}
	active = false
	armed = false
	state = inputs{}
	win("KillTimer", hwnd, heldTimer)
	if route != nil {
		route.stop()
	}
	// Move the confinement rectangle to the return point before releasing it.
	// Never unhide the cursor in the old parking spot during a focus change.
	if route != nil || (previous != 0 && win("GetForegroundWindow") == hwnd) {
		confine(int32(x), int32(row))
	}
	win("ClipCursor", 0)
	placed := win("SetCursorPos", uintptr(x), uintptr(row)) != 0
	var actual point
	if !placed || win("GetCursorPos", uintptr(unsafe.Pointer(&actual))) == 0 ||
		(int(actual.x) != x || int(actual.y) != row) {
		win("ClipCursor", 0)
		win("SetCursorPos", uintptr(x), uintptr(row))
	}
	win("ShowCursor", 1)
	win("ShowWindow", hwnd, 0)
	if previous != 0 {
		win("SetForegroundWindow", previous)
	}
	if !register(false) {
		monitoring = false
		win("PostMessageW", hwnd, wmLost, 0, generation)
	}
}
func inputReleased() bool {
	// Avoid carrying held local keys/buttons over the boundary.
	keyState := asyncKeyState.Addr()
	for k := 1; k < 256; k++ {
		if st, _, _ := syscall.SyscallN(keyState, uintptr(k)); st&0x8000 != 0 {
			return false
		}
	}
	return true
}
func take(row int32) {
	if !monitoring || active || !inputReleased() {
		return
	}
	w, screenH := monitorSize()
	side := neighbour()
	h := side.span(w, screenH)
	row = min(int32(h-1), max(0, row))
	y := edgeRatio(int(row), h)
	if route != nil {
		previous = 0
		if !route.start(row, h) {
			return
		}
	} else {
		previous = win("GetForegroundWindow")
		top := max(0, min(int(row)-4, h-8))
		if win("SetWindowPos", hwnd, 0, 0, uintptr(top), 0, 0, 0x15) == 0 {
			return
		}
		win("ShowWindow", hwnd, 5)
		win("SetForegroundWindow", hwnd)
		if win("GetForegroundWindow") != hwnd || !register(true) {
			win("ShowWindow", hwnd, 0)
			return
		}
	}
	active = true
	win("ShowCursor", 0)
	px, py := side.point(int(row), 2, w, screenH)
	if route != nil && route.anchor != nil {
		if ax, ay, ok := route.anchor(); ok {
			px, py = ax, ay
		}
	}
	if !confine(int32(px), int32(py)) {
		restore(y)
		return
	}
	if route != nil && (!route.valid() || win("SetTimer", hwnd, heldTimer, heldInterval, 0) == 0) {
		restore(y)
		return
	}
	post(position(enter, y))
	if route != nil {
		win("SetCursor", 0)
		win("InvalidateRect", hwnd, 0, 0)
		win("UpdateWindow", hwnd)
	}
}
func raw(handle uintptr) {
	if !monitoring {
		return
	}
	var packet rawInputPacket
	const headerSize = unsafe.Sizeof(packet.header)
	size := uint32(unsafe.Sizeof(packet))
	n, _, _ := syscall.SyscallN(getRawInputData.Addr(), handle, 0x10000003, uintptr(unsafe.Pointer(&packet)), uintptr(unsafe.Pointer(&size)), headerSize)
	if n > unsafe.Sizeof(packet) || n < headerSize+16 {
		return
	}
	d := packet.body[:]
	if packet.header.kind == 1 {
		if !active {
			return
		}
		if route != nil {
			// Require foreground physical input from a keyboard device.
			if route.panelKeys() && packet.foregroundKey() {
				route.rawKey([16]byte(d))
			}
			return
		}
		scan, flags := le.Uint16(d), le.Uint16(d[2:])
		if p, ok := state.remoteKey(scan, flags); ok {
			post(p)
			if p[0] == leave {
				restore(32768)
			}
		}
		return
	}
	if n < headerSize+24 {
		return
	}
	x, y, relative := packet.relativeMove()
	if !relative {
		return
	}
	if !active {
		if route != nil && route.blocked(x, y, le.Uint16(d[4:]), le.Uint32(d[20:])) {
			return
		}
		if x == 0 && y == 0 {
			return
		}
		var pt point
		if got, _, _ := syscall.SyscallN(getCursorPos.Addr(), uintptr(unsafe.Pointer(&pt))); got != 0 {
			var along int
			var ok bool
			if route != nil {
				along, ok = route.cross(&armed, int(pt.x), int(pt.y), x, y)
			} else {
				w, h := monitorSize()
				along, ok = neighbour().crossing(&armed, int(pt.x), int(pt.y), x, y, w, h)
			}
			if ok {
				take(int32(along))
			}
		}
		return
	}
	if route != nil {
		// Buttons and wheel are routed independently and exactly once.
		if !route.valid() {
			returnLocal()
			return
		}
		if x != 0 || y != 0 {
			post(state.move(x, y, 0, 0))
		}
		return
	}
	post(state.move(x, y, le.Uint16(d[4:]), int(int16(le.Uint16(d[6:])))))
}
func returnLocal() {
	if active {
		post(frame{leave})
		restore(32768)
	}
}
func callback(h, id, w, l uintptr) uintptr {
	switch id {
	case wmEndControl:
		if generation == l {
			returnLocal()
		}
		return 0
	case 0xf: // WM_PAINT
		if route != nil && active {
			route.paint()
			return 0
		}
	case 0x21: // WM_MOUSEACTIVATE
		if route != nil && active {
			return 4
		}
	case wmInputDeviceChange:
		if active && w == 2 { // GIDC_REMOVAL
			post(frame{leave})
			restore(32768)
		}
		return 0
	case wmInput:
		raw(l)
	case wmTimer:
		// Confirm an ordinary key is still held even on keyboards which don't
		// send repeated make codes. The receiving computer owns repeat timing.
		if w == heldTimer && active && route != nil {
			if !route.valid() {
				returnLocal()
				return 0
			}
			if state.slowWatch() {
				if win("SetTimer", hwnd, heldTimer, restInterval, 0) == 0 {
					returnLocal()
				}
			} else if p := state.keyboardReport(); p[3] >= 4 {
				post(p)
			}
		}
		return 0
	case wmReturn:
		if l == generation {
			restore(int(w))
		}
		return 0
	case 8:
		if active {
			previous = 0
			post(frame{leave})
			restore(32768)
		}
	case 16, wmLost:
		if id == wmLost && l != generation {
			return 0
		}
		if panelLost != nil {
			panelLost()
			return 0
		}
		restore(32768)
		win("PostQuitMessage", 0)
		return 0
	case 0x20:
		if active {
			win("SetCursor", 0)
			return 1
		}
	}
	result, _, _ := syscall.SyscallN(defWindowProc.Addr(), h, id, w, l)
	return result
}
func pump(c net.Conn, h, gen uintptr) {
	defer win("PostMessageW", h, wmLost, 0, gen)
	readReturns(c, func(y uint16) { win("PostMessageW", h, wmReturn, uintptr(y), gen) })
}
func transmit(c net.Conn, h, gen uintptr, frames <-chan frame) {
	defer win("PostMessageW", h, wmLost, 0, gen)
	transmitFrames(c, frames)
}
func run() error {
	runtime.LockOSThread()
	if route == nil || win("SetProcessDpiAwarenessContext", ^uintptr(3)) == 0 {
		win("SetProcessDPIAware")
	}
	height = int(win("GetSystemMetrics", 1))
	if height < 2 {
		return fmt.Errorf("display unavailable")
	}
	name, _ := syscall.UTF16PtrFromString("TwinHID")
	inst, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	cls := windowClass{callback: syscall.NewCallback(callback), name: name, instance: inst}
	if win("RegisterClassW", uintptr(unsafe.Pointer(&cls))) == 0 {
		return fmt.Errorf("RegisterClass failed")
	}
	exStyle := uintptr(0x88)
	if route != nil {
		exStyle |= 0x08000000
	} // WS_EX_NOACTIVATE
	hwnd = win("CreateWindowExW", exStyle, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0x80000000, 0, 0, 8, 8, 0, 0, inst, 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindow failed")
	}
	if panelRun != nil {
		return panelRun(inst)
	}
	c, e := dial()
	if e != nil || c == nil {
		return e
	}
	defer c.Close()
	if !register(false) {
		return fmt.Errorf("Raw Input unavailable")
	}
	defer restore(32768)
	fmt.Println("TwinHID connected. Move left to switch. F12 returns control.")
	go pump(c, hwnd, generation)
	go transmit(c, hwnd, generation, out)
	var msg message
	for int32(win("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) > 0 {
		win("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		if panelFailure != nil {
			panelFailure(e)
			return
		}
		fmt.Println(e)
		fmt.Scanln()
	}
}
