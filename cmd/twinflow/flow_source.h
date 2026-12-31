// AppKit thread only. Observe motion and button downs on a trusted connection.
// The separate forwarding tap exists only while sending to the peer.
#import <Carbon/Carbon.h>

static CFMachPortRef boundaryTap,sendTap;
static BOOL cursorHidden,cursorDetached,sendSwap,boundarySuspended;
static CGPoint cursorAnchor;
static NSTimer *sendClock;
// Main thread only. A display change invalidates both this snapshot and
// the negotiated layout. Never ask AppKit for all screens per mouse report.
static CGRect primaryBounds;
static BOOL singleScreen;
static void refreshBoundaryDisplay(void){
    CGDirectDisplayID main=CGMainDisplayID();
    primaryBounds=CGDisplayIsActive(main)?CGDisplayBounds(main):CGRectZero;
    singleScreen=NSScreen.screens.count==1;
}
static void sendingTick(void);
static BOOL validForwarding(void){
    return sendTap&&CGEventTapIsEnabled(sendTap)&&boundaryTap&&CGEventTapIsEnabled(boundaryTap)&&!IsSecureEventInputEnabled();
}
static BOOL idleClock;
void controlClock(int milliseconds){
    if(!sending)return;
    [sendClock invalidate];
    idleClock=milliseconds>50;
    sendClock=[NSTimer timerWithTimeInterval:milliseconds/1000. repeats:YES block:^(NSTimer *timer){sendingTick();}];
    [NSRunLoop.mainRunLoop addTimer:sendClock forMode:NSRunLoopCommonModes];
}
static int pauseModeForMenu(void){
    if(!preview)return macPauseMode();
    NSArray *args=NSProcessInfo.processInfo.arguments;
    return [args containsObject:@"--paused-view"]?1:[args containsObject:@"--peer-paused-view"]?2:
        [args containsObject:@"--game-view"]?3:0;
}
static BOOL peerIsLocked(void){
    return preview?[NSProcessInfo.processInfo.arguments containsObject:@"--locked-view"]:macPeerLocked();
}
static void showDirection(void){
    if(!linked)return;
    NSString *direction=@[@"左侧",@"右侧",@"上方",@"下方"][side-1];
    NSString *summary=sending?@"正在控制对方   ·   F12 返回本机":
        remote?@"对方正在控制本机，移动本机鼠标或点按即可接管。":[NSString stringWithFormat:@"从%@相接的边缘移出，键鼠会一起切换。",direction];
    int issue=layoutIssue();
    if(issue)summary=issue==1?@"屏幕重叠，已暂停穿屏。请点「排列屏幕」调整。":@"屏幕未接壤，已暂停穿屏。请调整排列。";
    int paused=pauseModeForMenu();
    BOOL suspend=paused!=0||issue!=0;
    if(boundaryTap&&suspend!=boundarySuspended){
        boundarySuspended=suspend;
        CGEventTapEnable(boundaryTap,!suspend);
        armed=0;
    }
    if(paused)summary=paused==1?@"本机已暂停穿屏，可在菜单栏恢复。剪贴板不受影响。":@"对方已暂停穿屏，请在对方电脑恢复。剪贴板不受影响。";
    BOOL sleepingPeer=peerIsLocked();
    if(sleepingPeer)summary=paused?@"对方已锁屏。恢复穿屏后可请求亮屏。":@"向相接边缘继续推鼠标可点亮对方屏幕。解锁后恢复共享。";
    if(paused==3)summary=@"游戏模式已生效。穿屏和唤醒已暂停，切出游戏后自动恢复。";
    if(lockInputSession)summary=@"本机已锁屏，剪贴板已暂停。解锁后会重新连接。";
    info.stringValue=summary;
    refreshConnection();
    statusItem.button.title=sending?@" 控制中 · F12 返回":remote?@" 对方控制中":paused==3?@" 游戏中":sleepingPeer?@" 对方已锁屏":(issue||paused)?@" 穿屏暂停":@"";
    statusItem.button.toolTip=summary;
    networkCheck.enabled=!sending&&!remote&&!sessionProtected;
    layoutChoice.enabled=networkCheck.enabled&&!sleepingPeer;
    arrangeButton.enabled=layoutChoice.enabled&&(preview||canArrange());
}
static void discardTap(CFMachPortRef *port){
    if(*port){CFMachPortInvalidate(*port);CFRelease(*port);*port=NULL;}
}
static BOOL installTap(CFMachPortRef *port,CGEventMask mask,CGEventTapCallBack handler){
    *port=CGEventTapCreate(kCGSessionEventTap,kCGHeadInsertEventTap,kCGEventTapOptionDefault,mask,handler,NULL);
    if(!*port)return NO;
    CFRunLoopSourceRef src=CFMachPortCreateRunLoopSource(NULL,*port,0);
    if(!src){discardTap(port);return NO;}
    CFRunLoopAddSource(CFRunLoopGetMain(),src,kCFRunLoopCommonModes);
    CFRelease(src);
    return YES;
}
// Deliver the landing as a normal tagged move. Do not warp and wait for
// another hardware report to refresh the app under the pointer.
static void placeHome(CGPoint target){
    CGEventSourceRef src=CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
    if(src)CGEventSourceSetLocalEventsSuppressionInterval(src,0);
    CGEventRef e=CGEventCreateMouseEvent(src,kCGEventMouseMoved,target,kCGMouseButtonLeft);
    if(src)CFRelease(src);
    if(e)post(e,CGEventGetFlags(e));
    else if(!testing)CGWarpMouseCursorPosition(target);
}
// Dropping a session event alone may leave the hardware cursor moving.
// Quartz only guarantees disassociation in the foreground. If the cursor
// drifts while we run in the menu bar, park it without posting another move.
static BOOL parkCursor(CGPoint point){
    cursorAnchor=point;
    if(testing){cursorHidden=cursorDetached=YES;return YES;}
    if(CGWarpMouseCursorPosition(point)!=kCGErrorSuccess)return NO;
    cursorHidden=CGDisplayHideCursor(CGMainDisplayID())==kCGErrorSuccess;
    cursorDetached=CGAssociateMouseAndMouseCursorPosition(false)==kCGErrorSuccess;
    return YES;
}
static BOOL holdCursor(CGEventRef e){
    if(CGPointEqualToPoint(CGEventGetLocation(e),cursorAnchor))return YES;
    CGEventSetLocation(e,cursorAnchor);
    return testing||CGWarpMouseCursorPosition(cursorAnchor)==kCGErrorSuccess;
}
static void returnToPoint(CGPoint target){
    if(!sending)return;
    sending=NO;armed=0;
    [sendClock invalidate];sendClock=nil;
    if(cursorDetached&&!testing)CGAssociateMouseAndMouseCursorPosition(true);
    cursorDetached=NO;
    placeHome(target);
    if(cursorHidden&&!testing)CGDisplayShowCursor(CGMainDisplayID());
    cursorHidden=NO;
    discardTap(&sendTap);
    if(!testing)dispatch_async(dispatch_get_main_queue(),^{showDirection();});
}
static void returnHome(int ratio,int inset){if(sending)returnToPoint(borderPoint(ratio,inset));}
static void yieldControl(void){
    if(!sending)return;
    macForward(2,0,0);
    returnHome(32768,4);
}
static int usbKey(int code){
    if(code<0||code>127)return -1;
    for(int k=4;k<232;k++)if(macKey(k)==code)return k;
    return -1;
}
static int modifierUsage(int k,BOOL swap){
    if(!swap||k<224||k>231)return k;
    return ((k&3)==0||(k&3)==3)?k^3:k;
}
static BOOL ownEvent(CGEventRef e){
    return CGEventGetIntegerValueField(e,kCGEventSourceUserData)==tag||
           CGEventGetIntegerValueField(e,kCGEventSourceUnixProcessID)>0;
}
static CGEventRef sendMotion(CGEventRef e){
    if(idleClock&&!validForwarding()){yieldControl();return e;}
    int dx=(int)CGEventGetIntegerValueField(e,kCGMouseEventDeltaX);
    int dy=(int)CGEventGetIntegerValueField(e,kCGMouseEventDeltaY);
    // macForward can synchronously cross back. Never warp after it returns.
    if(!holdCursor(e)){yieldControl();return NULL;}
    if(dx||dy)macForward(3,dx,dy);
    return NULL;
}
static CGEventRef forwardTap(CGEventTapProxy proxy,CGEventType t,CGEventRef e,void *ctx){
    if(t==kCGEventTapDisabledByTimeout||t==kCGEventTapDisabledByUserInput){
        yieldControl();return e;
    }
    if(!sending||ownEvent(e))return e;
    if(IsSecureEventInputEnabled()){yieldControl();return e;}
    if(t==kCGEventKeyDown||t==kCGEventKeyUp||t==kCGEventFlagsChanged){
        int k=usbKey((int)CGEventGetIntegerValueField(e,kCGKeyboardEventKeycode));
        if(k==69){if(t==kCGEventKeyDown)yieldControl();return NULL;}
        if(k<4)return e;
        if(t==kCGEventFlagsChanged){
            static const int masksBySide[]={NX_DEVICELCTLKEYMASK,NX_DEVICELSHIFTKEYMASK,
                NX_DEVICELALTKEYMASK,NX_DEVICELCMDKEYMASK,NX_DEVICERCTLKEYMASK,
                NX_DEVICERSHIFTKEYMASK,NX_DEVICERALTKEYMASK,NX_DEVICERCMDKEYMASK};
            if(k==57){macForward(6,k,1);macForward(6,k,0);}
            else if(k>=224)macForward(6,modifierUsage(k,sendSwap),(CGEventGetFlags(e)&masksBySide[k-224])!=0);
            else return e;
        }else if(!CGEventGetIntegerValueField(e,kCGKeyboardEventAutorepeat)){
            macForward(6,modifierUsage(k,sendSwap),t==kCGEventKeyDown);
        }
        return NULL;
    }
    if(t==kCGEventScrollWheel){
        if(discreteWheel(e)){
            int v=localStep(CGEventGetIntegerValueField(e,kCGScrollWheelEventDeltaAxis1));
            int h=localStep(CGEventGetIntegerValueField(e,kCGScrollWheelEventDeltaAxis2));
            @autoreleasepool {
                NSEvent *event=[NSEvent eventWithCGEvent:e];
                int sign=event.isDirectionInvertedFromDevice?-1:1;
                macForward(5,v*sign,-h*sign);
            }
        }else{
            int v=(int)CGEventGetIntegerValueField(e,kCGScrollWheelEventPointDeltaAxis1);
            int h=(int)CGEventGetIntegerValueField(e,kCGScrollWheelEventPointDeltaAxis2);
            if(v||h)macForward(8,v,h);
        }
        return NULL;
    }
    if(t==kCGEventLeftMouseDragged||t==kCGEventRightMouseDragged||t==kCGEventOtherMouseDragged){
        return sendMotion(e);
    }
    int b=(int)CGEventGetIntegerValueField(e,kCGMouseEventButtonNumber);
    if(b<0||b>4)return e;
    macForward(4,b,t==kCGEventLeftMouseDown||t==kCGEventRightMouseDown||t==kCGEventOtherMouseDown);
    return NULL;
}
int inputReleased(void){
    if(IsSecureEventInputEnabled()||NSApp.modalWindow||layoutSheet)return NO;
    for(int b=0;b<5;b++)if(CGEventSourceButtonState(kCGEventSourceStateHIDSystemState,b))return NO;
    for(int k=0;k<128;k++)if(k!=57&&CGEventSourceKeyState(kCGEventSourceStateHIDSystemState,k))return NO;
    return YES;
}
static BOOL takeControl(int ratio,CGPoint anchor){
    // Recheck at the actual hand-off in case display notification is pending.
    CGDirectDisplayID main=CGMainDisplayID();
    if(!CGDisplayIsActive(main)||!CGRectEqualToRect(CGDisplayBounds(main),primaryBounds)||!inputReleased())return NO;
    CGEventMask mask=CGEventMaskBit(kCGEventKeyDown)|CGEventMaskBit(kCGEventKeyUp)|CGEventMaskBit(kCGEventFlagsChanged)|
        CGEventMaskBit(kCGEventLeftMouseDown)|CGEventMaskBit(kCGEventLeftMouseUp)|CGEventMaskBit(kCGEventLeftMouseDragged)|
        CGEventMaskBit(kCGEventRightMouseDown)|CGEventMaskBit(kCGEventRightMouseUp)|CGEventMaskBit(kCGEventRightMouseDragged)|
        CGEventMaskBit(kCGEventOtherMouseDown)|CGEventMaskBit(kCGEventOtherMouseUp)|CGEventMaskBit(kCGEventOtherMouseDragged)|
        CGEventMaskBit(kCGEventScrollWheel);
    if(!installTap(&sendTap,mask,forwardTap)){
        info.stringValue=@"无法转发键鼠，请检查辅助功能和输入监控权限。";return NO;
    }
    if(!parkCursor(anchor)){
        discardTap(&sendTap);
        info.stringValue=@"无法固定本机指针，已保留本机控制。";return NO;
    }
    memset(axes[0],0,sizeof axes[0]);
    memset(gestures[0],0,sizeof gestures[0]);
    sendSwap=!peerMac&&swapCtrlWin;
    sending=YES;
    macForward(1,ratio,0);
    dispatch_async(dispatch_get_main_queue(),^{showDirection();});
    return YES;
}
static void observeLocalPointer(CGEventType t,CGEventRef e){
    BOOL down=t==kCGEventLeftMouseDown||t==kCGEventRightMouseDown||t==kCGEventOtherMouseDown;
    int dx=(int)CGEventGetIntegerValueField(e,kCGMouseEventDeltaX);
    int dy=(int)CGEventGetIntegerValueField(e,kCGMouseEventDeltaY);
    // If a remote drag is released during this callback, its mouse-up
    // belongs at the physical pointer, not the last remote position.
    CGPoint previous=pos;
    pos=CGEventGetLocation(e);
    macLocalPointer(dx,dy,down);
    if(remote)pos=previous;
}
static CGEventRef onMotion(CGEventTapProxy proxy,CGEventType t,CGEventRef e,void *ctx){
    if(t==kCGEventTapDisabledByTimeout||t==kCGEventTapDisabledByUserInput){
        yieldControl();if(boundaryTap&&!boundarySuspended)CGEventTapEnable(boundaryTap,true);return e;
    }
    if(!linked||boundarySuspended||(!remote&&t!=kCGEventMouseMoved)||ownEvent(e))return e;
    if(remote){observeLocalPointer(t,e);return e;}
    if(sessionProtected)return e;
    if(sending)return sendMotion(e);
    int dx=(int)CGEventGetIntegerValueField(e,kCGMouseEventDeltaX);
    int dy=(int)CGEventGetIntegerValueField(e,kCGMouseEventDeltaY);
    CGRect r=primaryBounds;
    if(CGRectIsEmpty(r)||(!dx&&!dy))return e;
    CGPoint p=CGEventGetLocation(e);
    int x=(int)floor(p.x-r.origin.x),y=(int)floor(p.y-r.origin.y);
    int w=(int)r.size.width,h=(int)r.size.height;
    // A tap may observe a pre-clamped point on a fast report.
    if(singleScreen){
        x=MAX(0,MIN(w-1,x)); y=MAX(0,MIN(h-1,y));
    }
    int ratio=macMotion(&x,&y,dx,dy,w,h,&armed);
    if(ratio>=0 && takeControl(ratio,CGPointMake(r.origin.x+x,r.origin.y+y)))return NULL;
    return e;
}
int connectScreen(int id,int peer,const char *name,const char *adapter){
    if(!sharing||session!=id)return 0;
    refreshBoundaryDisplay();
    CGEventMask mask=CGEventMaskBit(kCGEventMouseMoved)|
        CGEventMaskBit(kCGEventLeftMouseDown)|CGEventMaskBit(kCGEventRightMouseDown)|CGEventMaskBit(kCGEventOtherMouseDown)|
        CGEventMaskBit(kCGEventLeftMouseDragged)|CGEventMaskBit(kCGEventRightMouseDragged)|CGEventMaskBit(kCGEventOtherMouseDragged);
    if(!installTap(&boundaryTap,mask,onMotion)){
        info.stringValue=@"无法监听屏幕边缘，请为 TwinFlow 允许辅助功能和输入监控。";
        return 0;
    }
    adapterInfo.stringValue=[NSString stringWithFormat:@"本机网卡   %s",adapter];
    adapterInfo.toolTip=adapterInfo.stringValue;
    linked=YES;peerMac=peer==1;peerName=[NSString stringWithUTF8String:name];
    findPeer.enabled=NO;
    return 1;
}
void disconnectScreen(int id){
    if(session!=id)return;
    returnHome(32768,4);
    if(remote)resetRemote();
    linked=NO;armed=0;boundarySuspended=NO;
    adapterInfo.toolTip=nil;networkCheck.enabled=YES;
    discardTap(&boundaryTap);discardTap(&sendTap);
    statusItem.button.title=@"";
    statusItem.button.toolTip=@"TwinFlow";
    closeLayoutSheet(NO);
    layoutChoice.enabled=arrangeButton.enabled=NO;
    findPeer.enabled=bondState()==0;
    if(sharing)info.stringValue=@"等待对方重新连接…";
    refreshConnection();
}
static void sendingTick(void){
    if(!sending)return;
    if(!validForwarding()){yieldControl();return;}
    macForward(7,0,0);
}
