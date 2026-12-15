//go:build !flow

package main

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation -framework CoreGraphics -framework Security
#include <CoreFoundation/CoreFoundation.h>
#include <CoreGraphics/CoreGraphics.h>
#include <IOKit/hidsystem/IOHIDUserDevice.h>
#include <Security/SecTask.h>
#include <mach/mach_time.h>
#include <stdint.h>

// Query the running process, not a plist that may differ from the signature.
static int hidPermission(void) {
 SecTaskRef task=SecTaskCreateFromSelf(NULL);
 if (!task) return -1;
 CFErrorRef error=NULL;
 CFTypeRef value=SecTaskCopyValueForEntitlement(task,CFSTR("com.apple.developer.hid.virtual.device"),&error);
 int result=error ? -1 : (value && CFEqual(value,kCFBooleanTrue));
 if (error) CFRelease(error);
 if (value) CFRelease(value);
 CFRelease(task);
 return result;
}
static CFTypeRef createHID(int keyboard){
 static const uint8_t mouse[]={
  5,1,9,2,0xa1,1,9,1,0xa1,0,
  5,9,0x19,1,0x29,5,0x15,0,0x25,1,0x75,1,0x95,5,0x81,2,
  0x75,3,0x95,1,0x81,3,
  5,1,9,0x30,9,0x31,0x16,1,0x80,0x26,0xff,0x7f,0x75,16,0x95,2,0x81,6,
  9,0x38,0x15,0x81,0x25,127,0x75,8,0x95,1,0x81,6,
  5,12,0x0a,0x38,2,0x81,6,0xc0,0xc0};
 static const uint8_t keys[]={
  5,1,9,6,0xa1,1,5,7,0x19,0xe0,0x29,0xe7,0x15,0,0x25,1,
  0x75,1,0x95,8,0x81,2,0x95,1,0x75,8,0x81,1,
  0x95,6,0x75,8,0x15,0,0x25,0x73,0x19,0,0x29,0x73,0x81,0,0xc0};
 CFDataRef data=CFDataCreate(NULL,keyboard?keys:mouse,keyboard?sizeof(keys):sizeof(mouse));
 const void *k[]={CFSTR(kIOHIDReportDescriptorKey),CFSTR(kIOHIDProductKey),CFSTR(kIOHIDTransportKey)};
 const void *v[]={data,keyboard?CFSTR("TwinHID Keyboard"):CFSTR("TwinHID Mouse"),CFSTR("Virtual")};
 CFDictionaryRef props=CFDictionaryCreate(NULL,k,v,3,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 // Publish immediately and submit synchronously. No async get/set callbacks.
 CFTypeRef device=IOHIDUserDeviceCreateWithProperties(NULL,props,0);
 CFRelease(props); CFRelease(data); return device;
}
static IOReturn submitReport(CFTypeRef device,const uint8_t *report,CFIndex size) {
 return IOHIDUserDeviceHandleReportWithTimeStamp((IOHIDUserDeviceRef)device,mach_absolute_time(),report,size);
}
static CGRect screenBounds(){return CGDisplayBounds(CGMainDisplayID());}
static int enterScreen(double ratio){
 CGRect b=screenBounds();
 return CGWarpMouseCursorPosition(CGPointMake(CGRectGetMaxX(b)-3,b.origin.y+ratio*(b.size.height-1)));
}
static int atRight(){
 CGEventRef e=CGEventCreate(NULL); if(!e)return -1;
 CGPoint p=CGEventGetLocation(e);CFRelease(e);
 CGRect b=screenBounds();
 if(p.x<CGRectGetMaxX(b)-1.1)return -1;
 return (int)((p.y-b.origin.y)*65535/(b.size.height-1));
}
*/
import "C"
import "fmt"

type macSink struct{ mouse, keys C.CFTypeRef }

func openHID() (*macSink, error) {
	switch C.hidPermission() {
	case 0:
		return nil, fmt.Errorf("当前程序缺少 com.apple.developer.hid.virtual.device 授权。请使用包含该权限的 Mac 描述文件和匹配的签名身份打包，详见 README.md。仅测试连接可用 --check-link")
	case -1:
		return nil, fmt.Errorf("无法读取进程的虚拟 HID 授权，请先验证应用签名")
	}
	s := &macSink{C.createHID(0), C.createHID(1)}
	if s.mouse == 0 || s.keys == 0 {
		e := fmt.Errorf("进程有虚拟 HID 权限，但创建设备失败 (mouse=%v, keyboard=%v)，请检查 IOHID 系统日志", s.mouse != 0, s.keys != 0)
		s.close()
		return nil, e
	}
	return s, nil
}
func (s *macSink) close() {
	for _, d := range []C.CFTypeRef{s.mouse, s.keys} {
		if d != 0 {
			C.CFRelease(d)
		}
	}
}
func (s *macSink) enter(y uint16) error {
	if C.enterScreen(C.double(y)/65535) != 0 {
		return fmt.Errorf("无法定位指针")
	}
	return nil
}
func (s *macSink) edge(_, _ int16) int { return int(C.atRight()) }
func (s *macSink) report(key bool, data []byte) error {
	d := s.mouse
	if key {
		d = s.keys
	}
	if code := C.submitReport(d, (*C.uint8_t)(&data[0]), C.CFIndex(len(data))); code != 0 {
		return fmt.Errorf("HID report: %x", uint32(code))
	}
	return nil
}
