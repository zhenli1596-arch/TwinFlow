//go:build flow

package main

/*
#cgo LDFLAGS: -framework SystemConfiguration -framework CoreFoundation
#include <SystemConfiguration/SystemConfiguration.h>
#include <dispatch/dispatch.h>
#include <stdlib.h>
#include <string.h>

extern void macAdapterChange(void);
static void adapterEvent(SCDynamicStoreRef store, CFArrayRef keys, void *info) {
 macAdapterChange();
}
static SCDynamicStoreRef watchAdapters(void) {
 SCDynamicStoreRef store=SCDynamicStoreCreate(NULL,CFSTR("TwinFlow"),adapterEvent,NULL);
 if(!store) return NULL;
 const void *names[]={CFSTR("State:/Network/Interface/.*"),CFSTR("State:/Network/Service/.+/IPv4"),
                     CFSTR("State:/Network/Global/IPv4"),CFSTR("Setup:/Network/.*")};
 CFArrayRef keys=CFArrayCreate(NULL,names,sizeof(names)/sizeof(names[0]),&kCFTypeArrayCallBacks);
 Boolean ok=keys && SCDynamicStoreSetNotificationKeys(store,NULL,keys) &&
            SCDynamicStoreSetDispatchQueue(store,dispatch_get_global_queue(QOS_CLASS_UTILITY,0));
 if(keys) CFRelease(keys);
 if(ok) return store;
 CFRelease(store);
 return NULL;
}
static void unwatchAdapters(SCDynamicStoreRef store) {
 SCDynamicStoreSetDispatchQueue(store,NULL);
 CFRelease(store);
}

static int portKind(const char *bsd) {
 CFArrayRef list=SCNetworkInterfaceCopyAll();
 if(!list) return 0;
 int result=0;
 for(CFIndex i=0; i<CFArrayGetCount(list); i++){
  SCNetworkInterfaceRef item=CFArrayGetValueAtIndex(list,i);
  CFStringRef name=SCNetworkInterfaceGetBSDName(item);
  char buf[32];
  if(!name || !CFStringGetCString(name,buf,sizeof buf,kCFStringEncodingUTF8) || strcmp(bsd,buf)!=0) continue;
  CFStringRef type=SCNetworkInterfaceGetInterfaceType(item);
  if(!type || SCNetworkInterfaceGetInterface(item)) continue;
  if(CFEqual(type,kSCNetworkInterfaceTypeIEEE80211)) result=1;
  if(CFEqual(type,kSCNetworkInterfaceTypeEthernet)) result=2;
  break;
 }
 CFRelease(list);
 return result;
}
*/
import "C"
import (
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// The OS callback can race with a reconnect. Do not pass Go pointers to
// SystemConfiguration or close a channel while a callback is in flight.
var macAdapterListeners sync.Map

//export macAdapterChange
func macAdapterChange() {
	macAdapterListeners.Range(func(key, _ any) bool {
		select {
		case key.(chan struct{}) <- struct{}{}:
		default:
		}
		return true
	})
}

func adapterChanges() (<-chan struct{}, func()) {
	events := make(chan struct{}, 1)
	macAdapterListeners.Store(events, true)
	store := C.watchAdapters()
	if store == 0 {
		macAdapterListeners.Delete(events)
		return nil, func() {}
	}
	return events, func() {
		macAdapterListeners.Delete(events)
		C.unwatchAdapters(store)
	}
}

func adapterKind(it net.Interface) string {
	// Ignore bridges, awdl, vmnet and tunnels even if they have a private IPv4.
	id, ok := strings.CutPrefix(it.Name, "en")
	if !ok {
		return ""
	}
	if _, err := strconv.ParseUint(id, 10, 32); err != nil {
		return ""
	}
	name := C.CString(it.Name)
	defer C.free(unsafe.Pointer(name))
	switch C.portKind(name) {
	case 1:
		return "Wi-Fi"
	case 2:
		return "有线"
	}
	return ""
}
func bindAdapter(fd uintptr, index int) error {
	return syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_BOUND_IF, index)
}
func enablePacketInfo(fd uintptr) error {
	return syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_PKTINFO, 1)
}
func packetIndex(oob []byte) int {
	msgs, e := syscall.ParseSocketControlMessage(oob)
	if e == nil {
		for _, msg := range msgs {
			if msg.Header.Level == syscall.IPPROTO_IP && msg.Header.Type == syscall.IP_PKTINFO && len(msg.Data) >= 12 {
				return int(le.Uint32(msg.Data))
			}
		}
	}
	return 0
}
func (n lanAdapter) packetInfo() []byte {
	if !n.strict {
		return nil
	}
	b := make([]byte, syscall.CmsgSpace(12))
	h := (*syscall.Cmsghdr)(unsafe.Pointer(&b[0]))
	h.SetLen(syscall.CmsgLen(12))
	h.Level, h.Type = syscall.IPPROTO_IP, syscall.IP_PKTINFO
	data := b[syscall.CmsgLen(0):]
	le.PutUint32(data, uint32(n.index))
	copy(data[4:], n.IP.To4())
	return b
}
