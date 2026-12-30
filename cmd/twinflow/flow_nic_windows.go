//go:build flow

package main

import (
	"math/bits"
	"net"
	"syscall"
	"unsafe"
)

var ifEntry = syscall.NewLazyDLL("iphlpapi.dll").NewProc("GetIfEntry2")

// GetIfEntry2 queries just the selected hardware device.
func adapterChanges() (<-chan struct{}, func()) { return nil, func() {} }

func adapterKind(it net.Interface) string {
	// MIB_IF_ROW2 through InterfaceAndOperStatusFlags. A TAP or Hyper-V
	// adapter can report Ethernet; also require the OS hardware flag.
	var row struct {
		luid                                                  uint64
		index                                                 uint32
		guid                                                  syscall.GUID
		alias, description                                    [257]uint16
		length                                                uint32
		address, permanent                                    [32]byte
		mtu, kind, tunnel, media, physical, access, direction uint32
		flags                                                 byte
		remaining                                             [512]byte
	}
	row.index = uint32(it.Index)
	if ifEntry.Find() != nil {
		return ""
	}
	rc, _, _ := ifEntry.Call(uintptr(unsafe.Pointer(&row)))
	const hardware, filter = 1, 2
	if rc != 0 || row.flags&(hardware|filter) != hardware || row.tunnel != 0 {
		return ""
	}
	switch row.kind {
	case 6:
		return "有线"
	case 71:
		return "Wi-Fi"
	}
	return ""
}

const ipPktInfo = 19

func bindAdapter(fd uintptr, index int) error {
	const ipUnicastIF = 31
	return syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, ipUnicastIF, int(bits.ReverseBytes32(uint32(index))))
}
func enablePacketInfo(fd uintptr) error {
	return syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, ipPktInfo, 1)
}

// WSACMSGHDR is pointer-aligned; IN_PKTINFO holds the IPv4 followed by
// the host-order interface index. Only IPv4 packet info is requested.
const headerSize = int(unsafe.Sizeof(uintptr(0))) + 8

func packetIndex(b []byte) int {
	if len(b) < headerSize+8 || le.Uint32(b) != uint32(headerSize+8) || le.Uint32(b[headerSize-8:]) != syscall.IPPROTO_IP || le.Uint32(b[headerSize-4:]) != ipPktInfo {
		return 0
	}
	return int(le.Uint32(b[headerSize+4:]))
}
func (n lanAdapter) packetInfo() []byte {
	if !n.strict {
		return nil
	}
	b := make([]byte, headerSize+8)
	le.PutUint32(b, uint32(headerSize+8))
	le.PutUint32(b[headerSize-4:], ipPktInfo)
	copy(b[headerSize:], n.IP.To4())
	le.PutUint32(b[headerSize+4:], uint32(n.index))
	return b
}
