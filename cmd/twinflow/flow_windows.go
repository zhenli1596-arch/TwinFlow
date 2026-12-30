//go:build flow

package main

import (
	"twinhi.d/local/internal/clipboard"

	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var kernel = winLibrary{LazyDLL: syscall.NewLazyDLL("kernel32.dll")}
var moveBytes = kernel.NewProc("RtlMoveMemory")

//go:uintptrescapes
func mem(name string, a ...uintptr) uintptr { v, _, _ := kernel.proc(name).Call(a...); return v }
func clipVersion() int64                    { return int64(win("GetClipboardSequenceNumber")) }
func loadClip(format uintptr) []byte {
	h := win("GetClipboardData", format)
	if h == 0 {
		return nil
	}
	n := mem("GlobalSize", h)
	if n == 0 || n > 68<<20 {
		return nil
	}
	p := mem("GlobalLock", h)
	if p == 0 {
		return nil
	}
	defer mem("GlobalUnlock", h)
	data := make([]byte, n)
	moveBytes.Call(uintptr(unsafe.Pointer(&data[0])), p, n)
	return data
}

const cfHDrop = 15

func copiedPaths() ([]string, bool) {
	if win("IsClipboardFormatAvailable", cfHDrop) == 0 {
		return nil, false
	}
	h := win("GetClipboardData", cfHDrop)
	if h == 0 {
		return nil, true
	}
	query := syscall.NewLazyDLL("shell32.dll").NewProc("DragQueryFileW")
	count, _, _ := query.Call(h, 0xffffffff, 0, 0)
	if count == 0 || count > clipboard.MaxFiles {
		return nil, true
	}
	paths := make([]string, 0, count)
	for i := uintptr(0); i < count; i++ {
		l, _, _ := query.Call(h, i, 0, 0)
		if l == 0 || l > 32767 {
			return nil, true
		}
		buf := make([]uint16, l+1)
		n, _, _ := query.Call(h, i, uintptr(unsafe.Pointer(&buf[0])), l+1)
		if n != l {
			return nil, true
		}
		paths = append(paths, syscall.UTF16ToString(buf))
	}
	return paths, true
}

// Take a consistent snapshot under one lock. Disk I/O and image conversion
// run only after returning the clipboard to the OS.
func clipboardSnapshot() (byte, []byte, []string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !openClipboard() {
		return clipBusy, nil, nil
	}
	defer win("CloseClipboard")
	if paths, files := copiedPaths(); files {
		return filesItem, nil, paths
	}
	if b := loadClip(13); len(b) >= 2 {
		return 1, b, nil
	}
	return 2, loadClip(8), nil
}
func clipRead(extended bool) (byte, []byte) {
	kind, b, paths := clipboardSnapshot()
	switch kind {
	case clipBusy:
		return clipBusy, nil
	case filesItem:
		return filesItem, packSelection(paths, extended)
	case 1:
		u := make([]uint16, 0, len(b)/2)
		for len(b) >= 2 {
			v := le.Uint16(b)
			if v == 0 {
				break
			}
			u = append(u, v)
			b = b[2:]
		}
		return 1, []byte(strings.ReplaceAll(string(utf16.Decode(u)), "\r\n", "\n"))
	}
	return 2, clipboard.DIBToPNG(b)
}
func clipWrite(ctx context.Context, k byte, b []byte) bool {
	f := uintptr(8)
	if k == filesItem {
		dir, e := clipboard.FileCache()
		if e != nil {
			return false
		}
		paths, e := clipboard.StageFiles(dir, b)
		if e != nil {
			return false
		}
		f = cfHDrop
		b = clipboard.EncodeDrop(paths)
	} else if k == 1 {
		f = 13
		u, e := syscall.UTF16FromString(strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n", "\r\n"))
		if e != nil {
			return false
		}
		b = make([]byte, 2*len(u))
		for j, x := range u {
			le.PutUint16(b[j*2:], x)
		}
	} else {
		b = clipboard.PNGToDIB(b)
	}
	if ctx.Err() != nil || len(b) == 0 {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := mem("GlobalAlloc", 2, uintptr(len(b)))
	if h == 0 {
		return false
	}
	defer func() {
		if h != 0 {
			mem("GlobalFree", h)
		}
	}()
	p := mem("GlobalLock", h)
	if p == 0 {
		return false
	}
	moveBytes.Call(p, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	mem("GlobalUnlock", h)
	if !openClipboard() {
		return false
	}
	defer win("CloseClipboard")
	if ctx.Err() == nil && win("EmptyClipboard") != 0 && win("SetClipboardData", f, h) != 0 {
		h = 0
		return true
	}
	return false
}

// Current-user Windows DPAPI. Never write an unprotected pairing key.
func protect(data []byte, seal bool) ([]byte, error) {
	type blob struct {
		size uint32
		buf  *byte
	}
	if len(data) == 0 {
		return nil, syscall.EINVAL
	}
	in := blob{uint32(len(data)), &data[0]}
	var out blob
	fn := "CryptUnprotectData"
	if seal {
		fn = "CryptProtectData"
	}
	r, _, e := syscall.NewLazyDLL("crypt32.dll").NewProc(fn).Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(data)
	if r == 0 {
		return nil, e
	}
	defer mem("LocalFree", uintptr(unsafe.Pointer(out.buf)))
	return append([]byte{}, unsafe.Slice(out.buf, out.size)...), nil
}

var clipboardListener atomic.Bool

func clipNotified() bool  { return clipboardListener.Load() }
func clipboardIdle() bool { return false }

// Called with the goroutine pinned. Do not overwrite a new copy while
// waiting for another process to release its clipboard lock.
func openClipboard() bool {
	version := clipVersion()
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 10 * time.Millisecond)
		}
		if win("OpenClipboard", hwnd) != 0 {
			if clipVersion() == version {
				return true
			}
			win("CloseClipboard")
			return false
		}
	}
	return false
}
