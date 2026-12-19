package monitor

import (
	"image"
	"syscall"
	"unsafe"
)

// Active follows each attached adapter to its active monitor interfaces.
// Keep an entry when EDID is missing so manual calibration is available.
func Active() []Screen {
	user := syscall.NewLazyDLL("user32.dll")
	enum := user.NewProc("EnumDisplayDevicesW")
	settings := user.NewProc("EnumDisplaySettingsW")
	type displayDevice struct {
		size        uint32
		name        [32]uint16
		description [128]uint16
		flags       uint32
		id, key     [128]uint16
	}
	const active, primary, interfaceName = 1, 4, 1
	var screens []Screen
	for i := uintptr(0); ; i++ {
		var adapter displayDevice
		adapter.size = uint32(unsafe.Sizeof(adapter))
		ok, _, _ := enum.Call(0, i, uintptr(unsafe.Pointer(&adapter)), 0)
		if ok == 0 {
			break
		}
		if adapter.flags&active == 0 {
			continue
		}
		// ENUM_CURRENT_SETTINGS reports the system's extended desktop in
		// physical pixels. Mirrored outputs share a single desktop.
		var mode struct {
			name                      [32]uint16
			spec, driver, size, extra uint16
			fields                    uint32
			x, y                      int32
			rest                      [88]byte
			w, h                      uint32
			tail                      [40]byte
		}
		mode.size = uint16(unsafe.Sizeof(mode))
		if ok, _, _ := settings.Call(uintptr(unsafe.Pointer(&adapter.name[0])), 0xffffffff, uintptr(unsafe.Pointer(&mode))); ok == 0 || mode.w < 2 || mode.h < 2 {
			continue
		}
		x, y := int(mode.x), int(mode.y)
		screen := Screen{Primary: adapter.flags&primary != 0, Bounds: image.Rect(x, y, x+int(mode.w), y+int(mode.h))}
		for j := uintptr(0); ; j++ {
			var mon displayDevice
			mon.size = uint32(unsafe.Sizeof(mon))
			ok, _, _ = enum.Call(uintptr(unsafe.Pointer(&adapter.name[0])), j, uintptr(unsafe.Pointer(&mon)), interfaceName)
			if ok == 0 {
				break
			}
			if mon.flags&active == 0 {
				continue
			}

			if mon.id[0] != 0 && mon.id[len(mon.id)-1] == 0 {
				screen.Size = monitorPanel(&mon.id[0])
			}
			break
		}
		screens = append(screens, screen)
	}
	return screens
}

// Open the device interface returned by Windows. The read-only hardware key
// is local to this monitor. Never walk the registry or choose a stale EDID.
func monitorPanel(path *uint16) Size {
	var dir [260]uint16
	n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&dir[0])), uintptr(len(dir)))
	if n == 0 || n >= uintptr(len(dir)) {
		return Size{}
	}
	setup := syscall.NewLazyDLL(syscall.UTF16ToString(dir[:]) + "\\setupapi.dll")
	if setup.Load() != nil {
		return Size{}
	}
	defer syscall.FreeLibrary(syscall.Handle(setup.Handle()))
	set, _, _ := setup.NewProc("SetupDiCreateDeviceInfoList").Call(0, 0)
	if set == ^uintptr(0) {
		return Size{}
	}
	defer setup.NewProc("SetupDiDestroyDeviceInfoList").Call(set)
	ok, _, _ := setup.NewProc("SetupDiOpenDeviceInterfaceW").Call(set, uintptr(unsafe.Pointer(path)), 0, 0)
	if ok == 0 {
		return Size{}
	}
	var dev struct {
		size     uint32
		class    syscall.GUID
		instance uint32
		reserved uintptr
	}
	dev.size = uint32(unsafe.Sizeof(dev))
	ok, _, _ = setup.NewProc("SetupDiEnumDeviceInfo").Call(set, 0, uintptr(unsafe.Pointer(&dev)))
	if ok == 0 {
		return Size{}
	}
	const global, hardware = 1, 1
	h, _, _ := setup.NewProc("SetupDiOpenDevRegKey").Call(set, uintptr(unsafe.Pointer(&dev)), global, 0, hardware, syscall.KEY_QUERY_VALUE)
	if h == ^uintptr(0) {
		return Size{}
	}
	key := syscall.Handle(h)
	defer syscall.RegCloseKey(key)
	var raw [4096]byte
	var kind uint32
	size := uint32(len(raw))
	name, _ := syscall.UTF16PtrFromString("EDID")
	if syscall.RegQueryValueEx(key, name, nil, &kind, &raw[0], &size) != nil || kind != syscall.REG_BINARY || size > uint32(len(raw)) {
		return Size{}
	}
	return edidSize(raw[:size])
}
