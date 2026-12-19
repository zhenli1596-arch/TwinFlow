//go:build flow

#import <Cocoa/Cocoa.h>
#import <Carbon/Carbon.h>
#import <IOKit/hidsystem/IOLLEvent.h>
#import "flow.h"
#import "../../macos/motion.h"
#import "_cgo_export.h"

static BOOL preview;
static int session;
static BOOL sharing,local,remote,sending,linked,peerMac;
static int side=2,armed;
static NSString *peerName;
static NSPopUpButton *layoutChoice;
static NSButton *findPeer,*arrangeButton,*networkCheck;
static NSTextField *adapterInfo;
static NSPanel *layoutSheet;
static void closeLayoutSheet(BOOL apply);
static NSStatusItem *statusItem;
static void returnHome(int ratio,int inset);
static void showDirection(void);

void enqueueUI(void){dispatch_async(dispatch_get_main_queue(),^{macDispatch();});}
static NSTextField *info,*localInfo,*pairHint;
static NSButton *approve,*deny,*forget,*clip;
static int pairToken;
static void pairingUI(NSString *msg,int token){
    approve.hidden=deny.hidden=!msg;
    networkCheck.enabled=!msg&&!sending&&!remote;
    findPeer.enabled=!msg&&!linked&&(preview||bondState()==0);
    info.frame=NSMakeRect(24,518,msg?321:510,40);
    info.font=[NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular];
    info.textColor=NSColor.secondaryLabelColor;
    if(msg){
        pairToken=token;
        pairHint.stringValue=@"请核对两端数字。确认后，两台电脑可互相控制键盘和鼠标。";
        NSMutableAttributedString *s=[[NSMutableAttributedString alloc] initWithString:msg attributes:@{NSFontAttributeName:info.font,NSForegroundColorAttributeName:NSColor.labelColor}];
        [s addAttributes:@{NSFontAttributeName:[NSFont monospacedDigitSystemFontOfSize:20 weight:NSFontWeightSemibold],NSForegroundColorAttributeName:NSColor.controlAccentColor} range:NSMakeRange(0,9)];
        info.attributedStringValue=s;
    }else{
        pairHint.stringValue=@"配对后，打开两端应用即可自动重连。";
    }
}
void promptPair(int id,int token,const char *text){
    @autoreleasepool{
        NSString *msg=text?[NSString stringWithUTF8String:text]:nil;
        dispatch_async(dispatch_get_main_queue(),^{
            if(session!=id || (!msg && token!=pairToken))return;
            pairingUI(msg,token);
            if(msg)[NSApp requestUserAttention:NSInformationalRequest];
        });
    }
}
static double speed=1,pixels=44,smooth=.60;
static BOOL invert,swapCtrlWin=YES;
static int mapping[5]={0,0,3,1,2};
static CFMachPortRef tap;
static const int64_t tag=0x5457494e464c4f57;
static CGPoint pos;
static int buttons,mods,held[256],clicks[5];
static double clicked[5];
static CGPoint clickPos[5];
static Gesture gestures[2][5];
static Axis axes[2][2];
static CGEventFlags masks[]={kCGEventFlagMaskControl,kCGEventFlagMaskShift,kCGEventFlagMaskAlternate,kCGEventFlagMaskCommand};

// Lock belongs to the remote keyboard for this visit only.
static struct { BOOL down, consumed, locked; double start; } caps;
static CGEventFlags flags(void){
    CGEventFlags f=caps.locked?kCGEventFlagMaskAlphaShift:0;
    for(int i=0;i<8;i++) if(mods&(1<<i)) f|=masks[i%4];
    // CGEventSetFlags replaces the original flags, including the side
    // Core Graphics adds when creating a Shift key event.
    if(mods&(1<<1))f|=NX_DEVICELSHIFTKEYMASK;
    if(mods&(1<<5))f|=NX_DEVICERSHIFTKEYMASK;
    return f;
}
// The CLI self-test never starts the app, a network session or an input tap.
// It inspects events immediately before the only CGEventPost call.
static BOOL testing;
static double testTime;
static double now(void){return testing?testTime:NSProcessInfo.processInfo.systemUptime;}
static int eventCount;
static struct {
    CGEventType type;
    CGEventFlags flags;
    int keyCode,dx,dy,scroll,repeat;
    CGPoint position;
} recorded[32];
static void post(CGEventRef e,CGEventFlags f){
    if(!e)return;
    CGEventSetFlags(e,f);
    CGEventSetIntegerValueField(e,kCGEventSourceUserData,tag);
    if(testing){
        if(eventCount<32){
            int i=eventCount++;
            recorded[i].type=CGEventGetType(e);
            recorded[i].flags=CGEventGetFlags(e);
            recorded[i].keyCode=(int)CGEventGetIntegerValueField(e,kCGKeyboardEventKeycode);
            recorded[i].repeat=(int)CGEventGetIntegerValueField(e,kCGKeyboardEventAutorepeat);
            recorded[i].dx=(int)CGEventGetIntegerValueField(e,kCGMouseEventDeltaX);
            recorded[i].dy=(int)CGEventGetIntegerValueField(e,kCGMouseEventDeltaY);
            recorded[i].scroll=(int)CGEventGetIntegerValueField(e,kCGScrollWheelEventPointDeltaAxis1);
            recorded[i].position=CGEventGetLocation(e);
        }
    }else CGEventPost(kCGSessionEventTap,e);
    CFRelease(e);
}
static void key(int code,bool down,CGEventFlags f){
    if(code>=0)post(CGEventCreateKeyboardEvent(NULL,code,down),f);
}
// Keep one repeat source on the AppKit thread. Repeated Windows make codes
// refresh the held state without generating extra characters or resetting delay.
typedef struct {
    int usage;
    double due,interval,confirmed;
} KeyRepeat;
static KeyRepeat repeating;
static void beginRepeat(int k,double t){
    repeating=(KeyRepeat){0};
    // Text, editing, navigation and keypad keys. Avoid shortcuts and lock keys.
    if((flags()&kCGEventFlagMaskCommand)||k==41||
       !((k>=4&&k<=56)||(k>=74&&k<=82)||(k>=84&&k<=100)))return;
    double delay=testing?.4:NSEvent.keyRepeatDelay;
    double step=testing?.04:NSEvent.keyRepeatInterval;
    if(!isfinite(delay)||delay<0||!isfinite(step)||step<=0)return;
    repeating=(KeyRepeat){k,t+delay,fmax(1./120,step),t};
}
static void repeatTick(double t){
    int k=repeating.usage;
    // Skip missed ticks, and stop if confirmations stall before the longer
    // network timeout (e.g. while holding Backspace during a Wi-Fi drop).
    if(!remote||!k||!held[k]||t<repeating.due||t-repeating.confirmed>.15)return;
    CGEventRef e=CGEventCreateKeyboardEvent(NULL,macKey(k),true);
    if(e)CGEventSetIntegerValueField(e,kCGKeyboardEventAutorepeat,1);
    post(e,flags());
    repeating.due+=repeating.interval;
    if(repeating.due<=t)repeating.due=t+repeating.interval;
}
static int mappedModifiers(int raw){
    // Finish a held chord with the mapping it started with.
    static BOOL swap;
    if(!mods)swap=swapCtrlWin&&!peerMac;
    if(!swap)return raw;
    return (raw&0x66)|((raw&0x11)<<3)|((raw&0x88)>>3);
}
static int testSwitches;
static void switchLanguage(BOOL forceEnglish){
    if(testing){if(!forceEnglish)testSwitches++;return;}
    TISInputSourceRef current=TISCopyCurrentKeyboardInputSource();
    if(!current)return;
    BOOL ascii=TISGetInputSourceProperty(current,kTISPropertyInputSourceIsASCIICapable)==kCFBooleanTrue;
    if(!ascii){
        TISInputSourceRef latin=TISCopyCurrentASCIICapableKeyboardInputSource();
        if(latin){TISSelectInputSource(latin);CFRelease(latin);}
    }else if(!forceEnglish){
        // The language lookup can return a parent IM rather than its selectable mode.
        NSArray *sources=CFBridgingRelease(TISCreateInputSourceList(NULL,false));
        for(id item in sources){
            TISInputSourceRef source=(__bridge TISInputSourceRef)item;
            if(TISGetInputSourceProperty(source,kTISPropertyInputSourceIsSelectCapable)!=kCFBooleanTrue)continue;
            NSArray *languages=(__bridge NSArray *)TISGetInputSourceProperty(source,kTISPropertyInputSourceLanguages);
            if([languages containsObject:@"zh-Hans"] && TISSelectInputSource(source)==noErr)break;
        }
    }
    CFRelease(current);
}
static void remoteCaps(BOOL down,double t){
    if(down&&!caps.down){
        caps.start=t;
        caps.consumed=caps.locked;
        caps.locked=NO;
    }else if(caps.down&&!caps.consumed){
        // Windows confirms held keys periodically. Never infer a hold
        // from a timer alone during a network stall.
        if(t-caps.start>=.5){
            switchLanguage(YES);
            caps.locked=YES;
            caps.consumed=YES;
        }else if(!down)switchLanguage(NO);
    }
    caps.down=down;
}
static void keyboard(const uint8_t *b){
    int next[256]={0};
    for(int i=2;i<8;i++){
        if(b[i]==1){repeating=(KeyRepeat){0};return;}
        if(b[i]<224 && macKey(b[i])>=0)next[b[i]]=1;
    }
    double t=now();
    if(!peerMac){
        remoteCaps(next[57],t);
        next[57]=0;
    }
    for(int k=4;k<224;k++)if(held[k]&&!next[k])key(macKey(k),false,flags());
    int target=mappedModifiers(b[0]);
    for(int j=0;j<8;j++){
        int bit=1<<j;
        if((mods^target)&bit){mods^=bit;key(macKey(224+j),mods&bit,flags());}
    }
    if(!next[repeating.usage]||(flags()&kCGEventFlagMaskCommand))repeating=(KeyRepeat){0};
    else repeating.confirmed=t;
    for(int k=4;k<224;k++)if(!held[k]&&next[k]){
        key(macKey(k),true,flags());
        beginRepeat(k,t);
    }
    memcpy(held,next,sizeof held);
}
static void shortcut(int action){
    int codes[]={-1,33,30,-1,13,24,27,8,9,-1};
    if(action<1||action>9||codes[action]<0)return;
    key(codes[action],true,kCGEventFlagMaskCommand);
    key(codes[action],false,kCGEventFlagMaskCommand);
}
static bool mapped(int src,int b,bool down,bool cancel){
    if(b<2||b>4)return false;
    Gesture *g=&gestures[src][b];
    if(down)*g=(Gesture){mapping[b]};
    if(!g->action)return false;
    if(!down){
        if(!cancel){
            int action=finishGesture(*g);
            if(action==-1){
                CGEventRef current=CGEventCreate(NULL);
                CGPoint p=src?pos:CGEventGetLocation(current);
                if(current)CFRelease(current);
                CGEventFlags f=src?flags():CGEventSourceFlagsState(kCGEventSourceStateCombinedSessionState);
                post(CGEventCreateMouseEvent(NULL,kCGEventOtherMouseDown,p,b),f);
                post(CGEventCreateMouseEvent(NULL,kCGEventOtherMouseUp,p,b),f);
            }else shortcut(action);
        }
        *g=(Gesture){0};
    }
    return true;
}
static bool drag(int src,double x,double y){
    for(int i=2;i<5;i++){
        Gesture *g=&gestures[src][i];
        if(g->action==3){g->x+=x;g->y+=y;return true;}
    }
    return false;
}
static void scroll(int src,int v,int h){
    if(!v&&!h)return;
    CGEventRef e=CGEventCreateScrollWheelEvent(NULL,kCGScrollEventUnitPixel,2,v,h);
    if(e)CGEventSetIntegerValueField(e,kCGScrollWheelEventIsContinuous,1);
    post(e,src?flags():CGEventSourceFlagsState(kCGEventSourceStateCombinedSessionState));
}
// A discrete macOS event describes line displacement, not a count of
// mechanical detents. Keep its direction and cadence, not the line gain.
// Windows reports are already notch counts and can contain multiple steps.
static int localStep(int64_t lines){
    return (lines>0)-(lines<0);
}
static void wheel(int src,int v,int h,BOOL systemReversed){
    if(src==0){v=localStep(v);h=localStep(h);}
    // Remove macOS's per-event inversion before applying our shared option.
    double t=now(),p=(invert!=systemReversed)?-pixels:pixels;
    // Only the timer advances idle axes. Pointer reports must not drive scrolling.
    scroll(src,v?scrollStep(&axes[src][0],v,t,p,smooth):0,
               h?scrollStep(&axes[src][1],h,t,p,smooth):0);
}
static BOOL discreteWheel(CGEventRef e){
    return !CGEventGetIntegerValueField(e,kCGScrollWheelEventIsContinuous)&&
           !CGEventGetIntegerValueField(e,kCGScrollWheelEventScrollPhase)&&
           !CGEventGetIntegerValueField(e,kCGScrollWheelEventMomentumPhase);
}
static void tick(void){
    double t=now();
    repeatTick(t);
    for(int i=0;i<2;i++)
        scroll(i,scrollStep(&axes[i][0],0,t,pixels,smooth),
                 scrollStep(&axes[i][1],0,t,pixels,smooth));
}
static CGRect screen(void){return testing?CGRectMake(0,0,1920,1080):CGDisplayBounds(CGMainDisplayID());}
void localDisplay(int *w,int *h,int *gain,int *mask){
    CGRect r=screen();
    *w=(int)r.size.width;*h=(int)r.size.height;
    *gain=(int)lround(fmin(3,fmax(.1,speed))*1000);
    *mask=0;
    for(int b=2;b<5;b++)if(mapping[b]==3)*mask|=1<<b;
}
static void pointer(CGEventType type,int b,double x,double y){
    CGEventRef e=CGEventCreateMouseEvent(NULL,type,pos,b);
    if(!e)return;
    CGEventSetIntegerValueField(e,kCGMouseEventDeltaX,lround(x));
    CGEventSetIntegerValueField(e,kCGMouseEventDeltaY,lround(y));
    CGEventSetIntegerValueField(e,kCGMouseEventClickState,clicks[b]);
    post(e,flags());
}
// Coordinates increase rightward/downward in Quartz global display space.
static CGPoint borderPoint(int ratio,int inset){
    CGRect r=screen();
    double w=r.size.width-1,h=r.size.height-1,p=ratio/65535.;
    inset=MAX(0,MIN(inset,(int)(side<=2?w:h)));
    if(side<=2)return CGPointMake(r.origin.x+(side==1?inset:w-inset),r.origin.y+h*p);
    return CGPointMake(r.origin.x+w*p,r.origin.y+(side==3?inset:h-inset));
}
static void enterPoint(CGPoint target){
    if(!testing)closeLayoutSheet(NO);
    remote=YES;armed=0;
    pos=target;
    pointer(kCGEventMouseMoved,0,0,0);
    if(!testing)showDirection();
}
static void enterScreen(uint16_t y,int inset){enterPoint(borderPoint(y,inset));}
static int exitHeight(int dx,int dy){
    if(buttons)return -1;
    CGRect r=screen();
    CGPoint edge=borderPoint(0,0);
    double dist=side<=2?fabs(pos.x-edge.x):fabs(pos.y-edge.y);
    double out=side==1?-dx:side==2?dx:side==3?-dy:dy;
    double last=(side<=2?r.size.height:r.size.width)-1;
    if(last<=0||out<=0||dist>=out*speed)return -1;
    CGPoint old=pos;
    double along=(side<=2?pos.y-r.origin.y:pos.x-r.origin.x)+dist*(side<=2?dy:dx)/out;
    along=fmin(last,fmax(0,along));
    pos=edge;
    if(side<=2)pos.y+=along;else pos.x+=along;
    if(!CGPointEqualToPoint(pos,old))pointer(kCGEventMouseMoved,0,pos.x-old.x,pos.y-old.y);
    return (int)lround(along*65535/last);
}
static int passed;
static void moveRemotePoint(CGPoint target){
    CGPoint old=pos;
    pos=target;
    int button=passed?__builtin_ctz(passed):0;
    CGEventType type=!passed?kCGEventMouseMoved:button==0?kCGEventLeftMouseDragged:button==1?kCGEventRightMouseDragged:kCGEventOtherMouseDragged;
    pointer(type,button,pos.x-old.x,pos.y-old.y);
}
static void moveRemote(double x,double y){
    CGRect r=screen();
    moveRemotePoint(CGPointMake(fmin(CGRectGetMaxX(r)-1,fmax(r.origin.x,x)),
                               fmin(CGRectGetMaxY(r)-1,fmax(r.origin.y,y))));
}
static void mouse(const uint8_t *b,bool cancel){
    int dx=(int16_t)(b[1]|b[2]<<8),dy=(int16_t)(b[3]|b[4]<<8);
    double t=now();
    if((dx||dy)&&!drag(1,dx,dy))moveRemote(pos.x+dx*speed,pos.y+dy*speed);
    for(int i=0;i<5;i++){
        int bit=1<<i;
        if(!((buttons^b[0])&bit))continue;
        bool down=b[0]&bit;
        if(mapped(1,i,down,cancel))continue;
        if(down){
            passed|=bit;
            clicks[i]=(t-clicked[i]<NSEvent.doubleClickInterval&&hypot(pos.x-clickPos[i].x,pos.y-clickPos[i].y)<5)?clicks[i]+1:1;
            clicked[i]=t;clickPos[i]=pos;
        }else passed&=~bit;
        int base=i==0?kCGEventLeftMouseDown:i==1?kCGEventRightMouseDown:kCGEventOtherMouseDown;
        pointer(base+!down,i,0,0);
    }
    buttons=b[0]&31;
    wheel(1,(int8_t)b[5],-(int8_t)b[6],NO);
}
static void resetRemote(void){
    uint8_t empty[8]={0};
    memset(&caps,0,sizeof caps);
    keyboard(empty);mouse(empty,true);
    memset(axes[1],0,sizeof axes[1]);remote=NO;
}
#import "flow_source.h"
#import "flow_layout.h"

int testInput(void){
    @autoreleasepool{
        testing=YES;
        swapCtrlWin=YES;remote=YES;testTime=1;
        pos=CGPointMake(900,500);speed=1;
        const uint8_t move[]={0,239,255,9,0,0,0};
        const uint8_t left[]={1,0,0,0,0,0,0};
        const uint8_t dragLeft[]={1,4,0,0,0,0,0};
        const uint8_t up[8]={0};
        const uint8_t wheelUp[]={0,0,0,0,0,1,0};
        const uint8_t ctrlC[8]={1,0,6};
        const uint8_t ctrlV[8]={1,0,25};
        mouse(move,false);mouse(left,false);mouse(dragLeft,false);mouse(up,false);
        if(eventCount!=4||recorded[0].type!=kCGEventMouseMoved||
           recorded[0].dx!=-17||recorded[0].dy!=9||
           recorded[0].position.x!=883||recorded[0].position.y!=509||
           recorded[1].type!=kCGEventLeftMouseDown||recorded[2].type!=kCGEventLeftMouseDragged||
           recorded[3].type!=kCGEventLeftMouseUp)return 1;
        mouse(wheelUp,false);
        if(eventCount!=5||recorded[4].type!=kCGEventScrollWheel||recorded[4].scroll<=0)return 2;
        keyboard(ctrlC);
        if(eventCount!=7||recorded[6].type!=kCGEventKeyDown||recorded[6].keyCode!=8||
           recorded[5].keyCode!=55||recorded[6].flags!=kCGEventFlagMaskCommand)return 3;
        mouse(left,false);resetRemote();
        if(eventCount!=11||recorded[8].type!=kCGEventKeyUp||recorded[8].keyCode!=8||
           recorded[9].keyCode!=55||recorded[10].type!=kCGEventLeftMouseUp||
           mods||held[6]||buttons||axes[1][0].velocity)return 4;

        remote=YES;eventCount=0;
        keyboard(ctrlV);
        testTime+=1;keyboard(ctrlV);repeatTick(testTime);
        if(eventCount!=2||recorded[1].keyCode!=9||recorded[1].flags!=kCGEventFlagMaskCommand)return 5;
        keyboard(up);
        const uint8_t rightWin[8]={128},rightCtrl[8]={16},win[8]={8};
        keyboard(rightWin);keyboard(up);keyboard(rightCtrl);keyboard(up);
        if(recorded[4].keyCode!=62||recorded[4].flags!=kCGEventFlagMaskControl||
           recorded[6].keyCode!=54||recorded[6].flags!=kCGEventFlagMaskCommand)return 6;
        keyboard(win);swapCtrlWin=NO;keyboard(win);keyboard(up);
        if(eventCount!=10||recorded[8].keyCode!=59||recorded[9].keyCode!=59||mods)return 7;
        keyboard(ctrlC);keyboard(up);
        if(recorded[11].flags!=kCGEventFlagMaskControl)return 8;
        swapCtrlWin=YES;

        const uint8_t backspace[8]={0,0,42},shiftLeft[8]={2,0,80},letter[8]={0,0,4};
        eventCount=0;testTime=3;keyboard(backspace);
        for(int j=1;j<=7;j++){testTime=3+.05*j;keyboard(backspace);repeatTick(testTime);}
        if(eventCount!=1||recorded[0].repeat||recorded[0].keyCode!=51)return 9;
        repeatTick(3.401);repeatTick(3.403);repeatTick(3.441);
        if(eventCount!=3||!recorded[1].repeat||!recorded[2].repeat||
           recorded[1].type!=kCGEventKeyDown||recorded[1].keyCode!=51)return 10;
        repeatTick(3.6); // No recent confirmation.
        keyboard(up);repeatTick(4);
        if(eventCount!=4||recorded[3].type!=kCGEventKeyUp||repeating.usage)return 11;
        testTime=5;keyboard(shiftLeft);
        testTime=5.41;keyboard(shiftLeft);repeatTick(testTime);
        if(eventCount!=7||!recorded[6].repeat||recorded[6].keyCode!=123||
           recorded[6].flags!=(kCGEventFlagMaskShift|NX_DEVICELSHIFTKEYMASK))return 12;
        resetRemote();repeatTick(5.46);
        if(eventCount!=9||mods||held[80]||repeating.usage)return 13;
        remote=YES;testTime=6;keyboard(letter);
        testTime=6.41;keyboard(letter);repeatTick(testTime);
        if(eventCount!=11||recorded[10].keyCode||!recorded[10].repeat)return 14;
        resetRemote();

        remote=YES;eventCount=0;
        const uint8_t rightShift[8]={32},bothShifts[8]={34},rightShiftA[8]={32,0,4};
        CGEventFlags rightFlags=kCGEventFlagMaskShift|NX_DEVICERSHIFTKEYMASK;
        keyboard(rightShift);
        keyboard(bothShifts);
        keyboard(rightShift);
        keyboard(rightShiftA);
        resetRemote();
        if(eventCount!=6||
           recorded[0].type!=kCGEventFlagsChanged||recorded[0].keyCode!=60||recorded[0].flags!=rightFlags||
           recorded[1].keyCode!=56||recorded[1].flags!=(rightFlags|NX_DEVICELSHIFTKEYMASK)||
           recorded[2].keyCode!=56||recorded[2].flags!=rightFlags||
           recorded[3].type!=kCGEventKeyDown||recorded[3].keyCode!=0||recorded[3].flags!=rightFlags||
           recorded[4].type!=kCGEventKeyUp||recorded[4].flags!=rightFlags||
           recorded[5].type!=kCGEventFlagsChanged||recorded[5].keyCode!=60||recorded[5].flags||mods)return 28;

        eventCount=0;
        const uint8_t lockKey[8]={0,0,57};
        remote=YES;testTime=7;keyboard(lockKey);testTime=7.1;keyboard(up);
        if(testSwitches!=1||caps.locked||eventCount)return 29;
        keyboard(lockKey);testTime=7.61;keyboard(lockKey);keyboard(lockKey);keyboard(up);
        keyboard(letter);keyboard(up);
        if(testSwitches!=1||eventCount!=2||!(recorded[0].flags&kCGEventFlagMaskAlphaShift))return 30;
        keyboard(lockKey);keyboard(up);
        if(caps.locked||testSwitches!=1)return 31;
        keyboard(lockKey);resetRemote();
        if(testSwitches!=1||caps.down||caps.locked)return 32;
        eventCount=0;
        for(int y=0;y<=65535;y+=4369){
            enterScreen(y,3);
            if(exitHeight(2,0)!=-1||exitHeight(8,0)!=y)return 15;
        }
        eventCount=0;
        pos=CGPointMake(1909,630);
        if(exitHeight(40,-120)!=lround(600*65535./1079)||pos.y!=600)return 16;
        if(exitHeight(2,30)!=lround(600*65535./1079))return 17;
        pos=CGPointMake(1918,1078);
        if(exitHeight(2,50)!=65535)return 18;
        mouse(left,false);
        if(exitHeight(3,0)!=-1)return 19;
        resetRemote();
        for(int rev=0;rev<2;rev++)for(int natural=0;natural<2;natural++){
            invert=rev;
            memset(axes,0,sizeof axes);
            eventCount=0;
            for(int sign=-1;sign<=1;sign+=2){
                uint8_t report[]={0,0,0,0,0,(uint8_t)sign,(uint8_t)-sign};
                mouse(report,false);
                int step=natural?-sign:sign;
                wheel(0,step,step,natural);
                int n=eventCount-1;
                if(n<1||recorded[n].scroll!=recorded[n-1].scroll||
                   recorded[n].scroll*(rev?-sign:sign)<=0||
                   axes[0][1].velocity!=axes[1][1].velocity)return 20;
            }
        }
        // Equal normalized cadence must produce the same scroll events for
        // both sources, during acceleration, reversal and the final coast.
        for(int rev=0;rev<2;rev++)for(int natural=0;natural<2;natural++){
            invert=rev;
            memset(axes,0,sizeof axes);
            int lines[]={1,3,6,10,12,8,-5,-1};
            for(int i=0;i<8;i++){
                testTime+=.025;
                eventCount=0;
                int delta=natural?-lines[i]:lines[i];
                wheel(0,delta,-delta,natural);
                int step=localStep(lines[i]);
                uint8_t report[]={0,0,0,0,0,(uint8_t)step,(uint8_t)step};
                mouse(report,false);
                if(eventCount!=2||recorded[0].scroll!=recorded[1].scroll)return 25;
            }
            for(int i=0;i<120;i++){
                testTime+=1./120;
                eventCount=0;
                tick();
                if(eventCount!=0&&(eventCount!=2||recorded[0].scroll!=recorded[1].scroll))return 26;
            }
        }
        memset(axes,0,sizeof axes);invert=NO;
        wheel(1,3,0,NO);
        if(axes[1][0].velocity!=3||axes[1][1].velocity!=0)return 27;
        resetRemote();
        CGEventRef sample=CGEventCreateScrollWheelEvent(NULL,kCGScrollEventUnitLine,1,1);
        if(!sample||!discreteWheel(sample))return 21;
        CGEventField fields[]={kCGScrollWheelEventIsContinuous,kCGScrollWheelEventScrollPhase,kCGScrollWheelEventMomentumPhase};
        for(int i=0;i<3;i++){
            CGEventSetIntegerValueField(sample,fields[i],1);
            if(discreteWheel(sample))return 22;
            CGEventSetIntegerValueField(sample,fields[i],0);
        }
        CFRelease(sample);
        const uint8_t rightStep[]={0,4,0,0,0,0,0};
        eventCount=0;speed=.5;
        pos=CGPointMake(900,500);
        mouse(rightStep,false);testTime+=.001;mouse(rightStep,false);
        testTime+=.5;mouse(rightStep,false);
        if(eventCount!=3||pos.x!=906||recorded[1].dx!=2||recorded[2].dx!=2)return 23;
        pos.x=1917;
        if(exitHeight(4,0)!=-1||exitHeight(5,0)<0)return 24;
        speed=1;
        for(side=1;side<=4;side++){
            enterScreen(38543,3);
            int dx=side==1?-7:side==2?7:0;
            int dy=side==3?-7:side==4?7:0;
            if(exitHeight(dx,dy)!=38543)return 29;
        }
        if(usbKey(0)!=4||usbKey(60)!=229||usbKey(111)!=69||
           modifierUsage(227,YES)!=224||modifierUsage(231,NO)!=231)return 30;
        peerMac=YES;keyboard(ctrlC);
        if(mods!=1)return 31;
        resetRemote();
        side=2;eventCount=0;
        CGPoint target=borderPoint(38543,8);
        placeHome(target);
        if(eventCount!=1||recorded[0].type!=kCGEventMouseMoved||
           !CGPointEqualToPoint(recorded[0].position,target)||target.x!=1911)return 32;
        enterScreen(38543,12);
        moveRemote(1881,467);
        if(eventCount!=3||recorded[1].position.x!=1907||recorded[2].dx!=-26||
           recorded[2].position.y!=467)return 33;
        resetRemote();
        eventCount=0;
        enterPoint(CGPointMake(-1150,-75));
        moveRemotePoint(CGPointMake(-1134,-90));
        if(eventCount!=2||recorded[0].position.x!=-1150||recorded[1].position.y!=-90||
           recorded[1].dx!=16||recorded[1].dy!=-15)return 34;
        resetRemote();
        return 0;
    }
}
int deliver(int id,int op,uint64_t data){
    // Network frames and local events are serialized by the AppKit queue.
    if(!sharing||session!=id||!linked)return -1;
    switch(op){
    case 0:resetRemote();armed=0;showDirection();break;
    case 1:enterScreen((uint16_t)data,(uint16_t)(data>>16));break;
    case 2:return exitHeight((int16_t)data,(int16_t)(data>>16));
    case 3:mouse((const uint8_t*)&data,false);break;
    case 4:keyboard((const uint8_t*)&data);break;
    case 5:returnHome((uint16_t)data,(uint16_t)(data>>16));break;
    case 8:case 9:case 10:{
        CGPoint target=CGPointMake((int32_t)data,(int32_t)(data>>32));
        if(op==8)moveRemotePoint(target);
        else if(op==9)enterPoint(target);
        else returnToPoint(target);
        break;
    }
    case 6:closeLayoutSheet(NO);side=(int)data;armed=0;[layoutChoice selectItemAtIndex:side-1];showDirection();break;
    case 7:scroll(1,(int16_t)data,(int16_t)(data>>16));break;
    }
    return 0;
}
void statusText(int id,const char *text){
    @autoreleasepool{
        NSString *s=[NSString stringWithUTF8String:text];
        dispatch_async(dispatch_get_main_queue(),^{if(session==id)info.stringValue=s;});
    }
}

static CGEventRef intercept(CGEventTapProxy proxy,CGEventType t,CGEventRef e,void *ctx){
    if(t==kCGEventTapDisabledByTimeout||t==kCGEventTapDisabledByUserInput){
        if(local&&tap)CGEventTapEnable(tap,true);
        return e;
    }
    if(!local||sending||CGEventGetIntegerValueField(e,kCGEventSourceUserData)==tag||
       CGEventGetIntegerValueField(e,kCGEventSourceUnixProcessID)>0)return e;
    if(t==kCGEventScrollWheel){
        if(!discreteWheel(e))return e;
        int v=CGEventGetIntegerValueField(e,kCGScrollWheelEventDeltaAxis1);
        int h=CGEventGetIntegerValueField(e,kCGScrollWheelEventDeltaAxis2);
        if(!v&&!h)return e;
        @autoreleasepool {
            NSEvent *event=[NSEvent eventWithCGEvent:e];
            if(!event)return e;
            wheel(0,v,h,event.isDirectionInvertedFromDevice);
        }
        return NULL;
    }
    if(t==kCGEventOtherMouseDown||t==kCGEventOtherMouseUp){
        int b=CGEventGetIntegerValueField(e,kCGMouseEventButtonNumber);
        return mapped(0,b,t==kCGEventOtherMouseDown,false)?NULL:e;
    }
    double x=CGEventGetDoubleValueField(e,kCGMouseEventDeltaX);
    double y=CGEventGetDoubleValueField(e,kCGMouseEventDeltaY);
    if(t==kCGEventOtherMouseDragged){
        if(drag(0,x,y))return NULL;
        int b=CGEventGetIntegerValueField(e,kCGMouseEventButtonNumber);
        if(b>=2&&b<=4&&gestures[0][b].action)return NULL;
    }
    return e;
}
static BOOL enableLocal(BOOL enable){
    if(!enable){
        local=NO;
        if(tap){CFMachPortInvalidate(tap);CFRelease(tap);tap=NULL;}
        memset(gestures[0],0,sizeof gestures[0]);memset(axes[0],0,sizeof axes[0]);
        return YES;
    }
    CGEventMask mask=CGEventMaskBit(kCGEventScrollWheel)|CGEventMaskBit(kCGEventOtherMouseDown)|
      CGEventMaskBit(kCGEventOtherMouseUp)|CGEventMaskBit(kCGEventOtherMouseDragged);
    tap=CGEventTapCreate(kCGSessionEventTap,kCGHeadInsertEventTap,kCGEventTapOptionDefault,mask,intercept,NULL);
    if(!tap)return NO;
    CFRunLoopSourceRef src=CFMachPortCreateRunLoopSource(NULL,tap,0);
    CFRunLoopAddSource(CFRunLoopGetMain(),src,kCFRunLoopCommonModes);CFRelease(src);
    local=YES;
    return YES;
}

static void setClip(int enabled,int checked,NSString *message){
    clip.enabled=enabled;
    clip.title=checked<0?@"取消同步请求":@"双向剪贴板";
    clip.state=checked>0?NSControlStateValueOn:NSControlStateValueOff;
    pairHint.stringValue=message;
}
void clipStatus(int id,int enabled,int checked,const char *message){
    @autoreleasepool{
        NSString *s=[NSString stringWithUTF8String:message];
        dispatch_async(dispatch_get_main_queue(),^{
            if(session==id&&sharing)setClip(enabled,checked,s);
        });
    }
}
long clipVersion(void){
    __block long v;dispatch_sync(dispatch_get_main_queue(),^{v=NSPasteboard.generalPasteboard.changeCount;});return v;
}
static int readBoard(NSPasteboard *pb,void **ptr,int *size){
    int kind=0;
    if([pb.types containsObject:@"org.nspasteboard.ConcealedType"]||
       [pb.types containsObject:@"org.nspasteboard.TransientType"])return 0;
    NSData *d=nil;
    if([pb.types containsObject:NSPasteboardTypeFileURL]){
        kind=3;
        NSArray *items=pb.pasteboardItems;
        if(!items.count||items.count>32)return 3;
        NSMutableData *paths=[NSMutableData data];
        for(NSPasteboardItem *item in items){
            NSString *raw=[item stringForType:NSPasteboardTypeFileURL];
            NSURL *url=raw?[NSURL URLWithString:raw]:nil;
            if(!url.fileURL||(url.host.length&&![url.host isEqual:@"localhost"])||!url.path.length)return 3;
            if(paths.length)[paths appendBytes:"\0" length:1];
            [paths appendData:[url.path dataUsingEncoding:NSUTF8StringEncoding]];
        }
        d=paths;
    }else if((d=[[pb stringForType:NSPasteboardTypeString] dataUsingEncoding:NSUTF8StringEncoding]))kind=1;
    else{
        kind=2;d=[pb dataForType:NSPasteboardTypePNG];
        if(!d){
            NSData *t=[pb dataForType:NSPasteboardTypeTIFF];
            if(t&&t.length<=68000000)d=[[NSBitmapImageRep imageRepWithData:t] representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
        }
    }
    if(d.length&&d.length<=16*1024*1024){
        *ptr=malloc(d.length);if(*ptr){memcpy(*ptr,d.bytes,d.length);*size=(int)d.length;}
    }
    return kind;
}
static int writeBoard(NSPasteboard *pb,int kind,const void *ptr,int size){
    NSData *d=[NSData dataWithBytes:ptr length:size];
    if(kind==3){
        NSString *s=[[NSString alloc]initWithData:d encoding:NSUTF8StringEncoding];
        NSMutableArray *urls=[NSMutableArray array];
        for(NSString *path in [s componentsSeparatedByString:@"\0"]){
            if(!path.isAbsolutePath)return 0;
            [urls addObject:[NSURL fileURLWithPath:path isDirectory:NO]];
        }
        if(!urls.count)return 0;
        [pb clearContents];return [pb writeObjects:urls];
    }else{
        [pb clearContents];return [pb setData:d forType:kind==1?NSPasteboardTypeString:NSPasteboardTypePNG];
    }

}

int clipRead(void **ptr,int *size){
    __block int kind=0;
    dispatch_sync(dispatch_get_main_queue(),^{
        if(sharing&&clip.state==NSControlStateValueOn)
            kind=readBoard(NSPasteboard.generalPasteboard,ptr,size);
    });
    return kind;
}
int clipWrite(int kind,void *ptr,int size){
    __block int ok=0;
    dispatch_sync(dispatch_get_main_queue(),^{
        if(sharing&&clip.state==NSControlStateValueOn)
            ok=writeBoard(NSPasteboard.generalPasteboard,kind,ptr,size);
    });
    return ok;
}

// Use a unique, independent pasteboard. Never replace the user's clipboard.
int testPasteboard(void){
    @autoreleasepool{
        NSPasteboard *pb=[NSPasteboard pasteboardWithUniqueName];
        if(!pb)return 1;
        int result=0;
        const char text[]="TwinFlow 剪贴板";
        const char files[]="/tmp/TwinFlow 1.pdf\0/tmp/测试文档.docx";
        for(int k=1;k<=3;k+=2){
            const char *input=k==1?text:files;
            int n=(int)(k==1?sizeof(text):sizeof(files))-1;
            if(!writeBoard(pb,k,input,n)){result=2;break;}
            void *out=NULL;int size=0;
            int kind=readBoard(pb,&out,&size);
            if(kind!=k||size!=n||!out||memcmp(out,input,n))result=3+k;
            free(out);
            if(result)break;
        }
        [pb releaseGlobally];
        return result;
    }
}

int showUpdate(const char *text,int confirm){
    __block int ok=0;
    dispatch_sync(dispatch_get_main_queue(),^{
        if((remote||sending)&&confirm)return;
        NSAlert *a=[NSAlert new];
        a.messageText=@"TwinFlow 更新";
        a.informativeText=[NSString stringWithUTF8String:text];
        if(confirm){[a addButtonWithTitle:@"稍后"];[a addButtonWithTitle:@"下载并安装"];}
        else [a addButtonWithTitle:@"好"];
        [NSApp activateIgnoringOtherApps:YES];
        ok=[a runModal]==NSAlertSecondButtonReturn;
    });
    return ok;
}
void finishUpdate(void){
    dispatch_async(dispatch_get_main_queue(),^{
        NSAlert *a=[NSAlert new];
        a.messageText=@"新版已安装";
        a.informativeText=@"退出后请从原位置重新打开 TwinFlow。";
        [a addButtonWithTitle:@"退出 TwinFlow"];
        [a runModal];
        [NSApp terminate:nil];
    });
}
@interface Controller:NSObject<NSApplicationDelegate>
- (void)start:(id)sender;
- (void)selectNearby:(NSMenuItem*)sender;
@end
void sharingEnded(int id,const char *msg){
    if(session==id&&sharing){
        [(Controller*)NSApp.delegate start:nil];
        info.stringValue=[NSString stringWithUTF8String:msg];
    }
}
void nearbyMenu(int id,const char *list){
    @autoreleasepool{
        NSString *results=[NSString stringWithUTF8String:list];
        dispatch_async(dispatch_get_main_queue(),^{
            if(id!=session||!sharing||linked||bondState()!=0||!approve.hidden)return;
            findPeer.enabled=YES;
            findPeer.title=@"选择设备…";
            NSMenu *menu=[NSMenu new];
            for(NSString *line in [results componentsSeparatedByString:@"\n"]){
                NSRange space=[line rangeOfString:@" "];if(space.location==NSNotFound)continue;
                NSString *ip=[line substringToIndex:space.location];
                NSString *title=[NSString stringWithFormat:@"%@   ·   %@",[line substringFromIndex:NSMaxRange(space)],ip];
                NSMenuItem *device=[menu addItemWithTitle:title action:@selector(selectNearby:) keyEquivalent:@""];
                device.target=NSApp.delegate;device.representedObject=ip;
            }
            if(!menu.numberOfItems)[menu addItemWithTitle:@"未发现设备，请在对方开启共享" action:NULL keyEquivalent:@""];
            [menu addItem:NSMenuItem.separatorItem];
            [menu addItemWithTitle:@"手动输入对方 IPv4…" action:@selector(selectNearby:) keyEquivalent:@""].target=NSApp.delegate;
            [menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0,0) inView:findPeer];
        });
    }
}
static NSString *flowOptionKey(int i){
    // Reuse the old single-notch distance. The new percentage has its own key.
    if(i==1)return @"option2";
    if(i==2)return @"scrollSmoothness";
    return [NSString stringWithFormat:@"option%d",i];
}
@implementation Controller {
    NSWindow *window;
    NSStatusItem *item;
    NSTextField *values[3];
    NSButton *start,*toggle;
    BOOL resumeSharing,asleep,locked;
    NSView *view;
}
- (NSTextField*)label:(NSString*)text x:(int)x y:(int)y size:(int)n {
    NSTextField *l=[NSTextField labelWithString:text];
    l.frame=NSMakeRect(x,y,546-x,n+7);
    l.font=[NSFont systemFontOfSize:n weight:n>=15?NSFontWeightSemibold:NSFontWeightRegular];
    if(n<=12)l.textColor=NSColor.secondaryLabelColor;
    [view addSubview:l];return l;
}
- (NSButton*)button:(NSString*)s x:(int)x y:(int)y action:(SEL)sel check:(BOOL)c {
    NSButton *b=c?[NSButton checkboxWithTitle:s target:self action:sel]:[NSButton buttonWithTitle:s target:self action:sel];
    [b sizeToFit];[b setFrameOrigin:NSMakePoint(x,y)];[view addSubview:b];return b;
}
- (void)line:(int)y {
    NSBox *b=[[NSBox alloc]initWithFrame:NSMakeRect(24,y,512,1)];b.boxType=NSBoxSeparator;[view addSubview:b];
}
- (void)show:(id)sender {
    [NSApp activateIgnoringOtherApps:YES];[window makeKeyAndOrderFront:nil];
}
- (void)changeKeyboard:(NSButton*)sender {
    swapCtrlWin=sender.state==NSControlStateValueOn;
    if(!preview)[NSUserDefaults.standardUserDefaults setBool:swapCtrlWin forKey:@"swapCtrlWin"];
}
- (void)change:(NSControl*)sender {
    int i=(int)sender.tag;
    double value=i>=6?[(NSPopUpButton*)sender indexOfSelectedItem]:sender.doubleValue;
    if(!preview)[NSUserDefaults.standardUserDefaults setDouble:value forKey:flowOptionKey(i)];
    switch(i){
    case 0:speed=value;break;
    case 1:case 2:
        memset(axes,0,sizeof axes);
        if(i==1)pixels=round(value);
        else smooth=round(value)/100.;
        break;
    case 4:
        if(invert!=(BOOL)value)memset(axes,0,sizeof axes);
        invert=value;break;
    default:mapping[i-4]=(int)value;
    }
    if(linked&&(i==0||i>=6))refreshMacDisplay();
    if(i<3)values[i].stringValue=[NSString stringWithFormat:@[@"%.2f ×",@"%.0f px",@"%.0f%%"][i],value];
}
- (void)setup:(NSControl*)control index:(int)i initial:(double)v {
    control.tag=i;control.target=self;control.action=@selector(change:);
    NSNumber *saved=[NSUserDefaults.standardUserDefaults objectForKey:flowOptionKey(i)];
    if(saved)v=saved.doubleValue;
    if(i>=6)[(NSPopUpButton*)control selectItemAtIndex:MAX(0,MIN(9,(int)v))];
    else control.doubleValue=v;
    [self change:control];
}
- (BOOL)permission {
    if(CGPreflightPostEventAccess())return YES;
    return CGRequestPostEventAccess();
}
- (void)toggle:(id)sender {
    if(local){
        if(sender)[NSUserDefaults.standardUserDefaults setBool:NO forKey:@"localEnhancement"];
        enableLocal(NO);toggle.title=@"开启本地增强";localInfo.stringValue=@"增强滚轮、中键和侧键，记住上次开关状态";return;
    }
    if(!sender&&!CGPreflightPostEventAccess()){localInfo.stringValue=@"请点开启本地增强并允许控制权限";return;}
    if(![self permission]){localInfo.stringValue=@"请允许控制目标 App，授权后重新开启";return;}
    localInfo.stringValue=@"已开启滚轮和按键增强，指针由 macOS 处理";
    if(!enableLocal(YES)){
        localInfo.stringValue=@"未能拦截事件，请检查权限后重试";
        if(sender&&!CGPreflightListenEventAccess())CGRequestListenEventAccess();
        return;
    }
    if(sender)[NSUserDefaults.standardUserDefaults setBool:YES forKey:@"localEnhancement"];
    toggle.title=@"关闭本地增强";
}
- (void)decide:(NSButton*)sender {
    approve.hidden=deny.hidden=YES;
    info.stringValue=sender==approve?@"等待对方确认…":@"已拒绝配对";
    answerPair(pairToken,sender==approve);
}
- (void)unpair:(id)sender {
    NSAlert *alert=[NSAlert new];
    alert.messageText=@"取消与对方的配对？";
    alert.informativeText=@"当前连接将停止。下次配对前，请在对方也取消配对。";
    [alert addButtonWithTitle:@"保留配对"];[alert addButtonWithTitle:@"取消配对"];
    if([alert runModal]!=NSAlertSecondButtonReturn)return;
    if(sharing)[self start:nil];
    BOOL removed=forgetDevice();findPeer.enabled=removed;
    info.stringValue=removed?@"已移除本机配对记录。点击开始共享可重新配对。":@"配对记录删除失败";
}
- (void)changeClipboard:(NSButton*)sender {
    sender.enabled=NO;
    sender.state=NSControlStateValueOff;
    flipClip();
}
- (void)arrangeScreens:(id)sender {
    if(layoutSheet||!layoutSheetEvent(1,0,0,NULL))return;
    layoutSheet=makeLayoutSheet(self);
    [window beginSheet:layoutSheet completionHandler:nil];
}
- (void)applyArrangement:(id)sender {closeLayoutSheet(YES);}
- (void)cancelArrangement:(id)sender {closeLayoutSheet(NO);}
- (void)chooseSide:(NSPopUpButton*)sender {
    if(!linked)return;
    int choice=(int)sender.indexOfSelectedItem+1;
    [layoutChoice selectItemAtIndex:side-1];
    setLayout(choice);
}
- (void)find:(id)sender {
    if(!sharing)[self start:sender];
    if(!sharing||linked||bondState()!=0||!approve.hidden)return;
    findPeer.enabled=NO;findPeer.title=@"搜索中…";searchPeers(session);
}
- (void)selectNearby:(NSMenuItem*)sender {
    NSString *ip=sender.representedObject;
    if(!ip){
        NSAlert *a=[NSAlert new];a.messageText=@"连接同一局域网的电脑";
        NSTextField *text=[[NSTextField alloc]initWithFrame:NSMakeRect(0,0,275,24)];
        text.placeholderString=@"对方的 IPv4 地址";
        a.accessoryView=text;[a addButtonWithTitle:@"连接"];[a addButtonWithTitle:@"取消"];
        a.window.initialFirstResponder=text;
        if([a runModal]!=NSAlertFirstButtonReturn)return;
        ip=[text.stringValue stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
    }
    if(!ip.length||!sharing||linked||bondState()!=0||!approve.hidden)return;
    findPeer.enabled=NO;
    startShare(++session,(char*)ip.UTF8String);
}
- (void)networkMode:(NSButton*)sender {
    BOOL on=sender.state==NSControlStateValueOn;
    if(preview)return;
    if(sending||remote||!approve.hidden||!changeHardwareMode(on)){
        sender.state=hardwareMode()?NSControlStateValueOn:NSControlStateValueOff;
        if(!sending&&!remote&&approve.hidden)info.stringValue=@"无法保存网卡设置。";
        return;
    }
    if(sharing){[self start:nil];[self start:nil];}
}
- (void)start:(id)sender {
    if(sharing){
        stopShare();disconnectScreen(session);++session;sharing=NO;
        pairingUI(nil,0);
        findPeer.title=@"选择设备…";
        start.title=@"开始共享";setClip(NO,0,@"配对后，打开两端应用即可自动重连。");
        info.stringValue=@"已停止共享";return;
    }
    if(locked||asleep)return;
    if(![self permission]){info.stringValue=@"请为 TwinFlow 允许控制目标 App，然后再次点击开始共享。";return;}
    if(sender&&!CGPreflightListenEventAccess()&&!AXIsProcessTrusted())CGRequestListenEventAccess();
    sharing=YES;start.title=@"停止共享";clip.enabled=NO;
    info.stringValue=@"准备连接…";
    startShare(++session,NULL);
}
- (void)sessionState:(NSNotification*)n {
    NSString *name=n.name;
    if([name isEqual:NSWorkspaceWillSleepNotification])asleep=YES;
    if([name isEqual:NSWorkspaceDidWakeNotification])asleep=NO;
    if([name isEqual:@"com.apple.screenIsLocked"]||[name isEqual:NSWorkspaceSessionDidResignActiveNotification])locked=YES;
    if([name isEqual:@"com.apple.screenIsUnlocked"]||[name isEqual:NSWorkspaceSessionDidBecomeActiveNotification])locked=NO;
    if(asleep||locked){
        if(sharing){resumeSharing=YES;[self start:nil];}
    }else if(resumeSharing){
        resumeSharing=NO;if(!sharing&&CGPreflightPostEventAccess())[self start:nil];
    }
}
- (void)screenChanged:(NSNotification*)note {if(linked)refreshMacDisplay();}
- (void)checkForUpdate:(id)sender {requestUpdate(1);}
- (void)applicationWillTerminate:(NSNotification*)n {
    stopShare();disconnectScreen(session);sharing=NO;++session;enableLocal(NO);
}
- (void)applicationDidFinishLaunching:(NSNotification*)n {
    preview=[NSProcessInfo.processInfo.arguments containsObject:@"--preview"];
    item=[NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
    statusItem=item;
    item.button.image=[NSImage imageWithSystemSymbolName:@"rectangle.connected.to.line.below" accessibilityDescription:@"TwinFlow"];
    if(!item.button.image)item.button.title=@"TF";
    NSMenu *menu=[NSMenu new];
    [menu addItemWithTitle:@"TwinFlow 设置…" action:@selector(show:) keyEquivalent:@","].target=self;
    [menu addItemWithTitle:@"检查更新…" action:@selector(checkForUpdate:) keyEquivalent:@""].target=self;
    [menu addItem:NSMenuItem.separatorItem];
    [menu addItemWithTitle:@"退出 TwinFlow" action:@selector(terminate:) keyEquivalent:@"q"].target=NSApp;
    item.menu=menu;
    NSMenu *main=[NSMenu new];NSMenuItem *app=[NSMenuItem new];[main addItem:app];app.submenu=[menu copy];
    NSMenuItem *edit=[NSMenuItem new];[main addItem:edit];edit.submenu=[[NSMenu alloc]initWithTitle:@"编辑"];
    [edit.submenu addItemWithTitle:@"复制" action:@selector(copy:) keyEquivalent:@"c"];
    [edit.submenu addItemWithTitle:@"粘贴" action:@selector(paste:) keyEquivalent:@"v"];
    [edit.submenu addItemWithTitle:@"全选" action:@selector(selectAll:) keyEquivalent:@"a"];
    NSApp.mainMenu=main;
    window=[[NSWindow alloc]initWithContentRect:NSMakeRect(0,0,560,682) styleMask:NSWindowStyleMaskTitled|NSWindowStyleMaskClosable|NSWindowStyleMaskMiniaturizable backing:NSBackingStoreBuffered defer:NO];
    window.title=@"TwinFlow";window.releasedWhenClosed=NO;view=window.contentView;
    [self label:@"跨屏键鼠" x:24 y:637 size:18];
    arrangeButton=[self button:@"排列屏幕…" x:135 y:631 action:@selector(arrangeScreens:) check:NO];
    arrangeButton.enabled=NO;
    arrangeButton.toolTip=@"拖动屏幕组调整相对位置。两端升级到 0.10 后支持多屏。";
    [self label:@"对方屏幕在本机" x:296 y:638 size:13];
    layoutChoice=[[NSPopUpButton alloc]initWithFrame:NSMakeRect(403,633,137,29) pullsDown:NO];
    [layoutChoice addItemsWithTitles:@[@"←  左侧",@"→  右侧",@"↑  上方",@"↓  下方"]];
    [layoutChoice selectItemAtIndex:1];layoutChoice.enabled=NO;
    layoutChoice.toolTip=@"选择方向并居中对齐，两台电脑自动同步保存。";
    layoutChoice.target=self;layoutChoice.action=@selector(chooseSide:);[view addSubview:layoutChoice];
    pairHint=[self label:@"两端打开共享，在任一端选择对方，然后核对数字。" x:24 y:604 size:13];
    start=[self button:@"开始共享" x:18 y:563 action:@selector(start:) check:NO];
    findPeer=[self button:@"选择设备…" x:128 y:563 action:@selector(find:) check:NO];
    findPeer.enabled=preview||bondState()==0;
    clip=[self button:@"双向剪贴板" x:266 y:571 action:@selector(changeClipboard:) check:YES];
    clip.enabled=NO;
    clip.toolTip=@"首次需两端同意。之后任一端可随时开关，自动记住选择。复制的文字、截图和文件会传到对方，可能包含密码。";
    forget=[self button:@"取消配对…" x:433 y:563 action:@selector(unpair:) check:NO];
    info=[self label:@"配对后自动重连。连接后可开启文字、截图和文件同步。" x:24 y:518 size:12];
    info.frame=NSMakeRect(24,518,510,40);info.maximumNumberOfLines=2;info.selectable=YES;
    info.font=[NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular];
    approve=[self button:@"数字一致" x:431 y:523 action:@selector(decide:) check:NO];
    deny=[self button:@"拒绝" x:354 y:523 action:@selector(decide:) check:NO];
    approve.hidden=deny.hidden=YES;
    adapterInfo=[self label:@"本机网卡   未连接" x:24 y:492 size:13];
    adapterInfo.frame=NSMakeRect(24,490,352,22);
    adapterInfo.lineBreakMode=NSLineBreakByTruncatingTail;
    networkCheck=[self button:@"仅用实体网卡" x:421 y:492 action:@selector(networkMode:) check:YES];
    networkCheck.state=(preview||hardwareMode())?NSControlStateValueOn:NSControlStateValueOff;
    networkCheck.toolTip=@"仅允许本机有线和 Wi-Fi，排除 VPN 和虚拟网卡。切换后会自动重连。";
    [self line:480];
    [self label:@"本地鼠标" x:24 y:441 size:17];
    toggle=[self button:@"开启本地增强" x:415 y:437 action:@selector(toggle:) check:NO];
    localInfo=[self label:@"增强滚轮、中键和侧键，记住上次开关状态" x:24 y:415 size:12];
    [self label:@"本地指针和触控板沿用系统设置。下方指针速度只影响对方传来的移动。" x:24 y:386 size:12];
    [self line:370];
    [self label:@"鼠标手感" x:24 y:332 size:17];
    NSButton *rev=[self button:@"反转滚动方向" x:414 y:333 action:NULL check:YES];
    rev.toolTip=@"同时反转跨屏鼠标与已开启本地增强的 Mac 鼠标滚轮。触控板沿用系统设置。";
    [self setup:rev index:4 initial:0];
    double lo[]={.1,5,0},hi[]={3,150,100},initial[]={1,44,60};
    for(int i=0;i<3;i++){
        int y=294-36*i;
        [self label:@[@"指针速度",@"滚轮速度",@"滚动顺滑度"][i] x:24 y:y size:13];
        NSSlider *s=[NSSlider sliderWithValue:initial[i] minValue:lo[i] maxValue:hi[i] target:self action:@selector(change:)];
        s.frame=NSMakeRect(116,y,326,22);[view addSubview:s];
        values[i]=[self label:@"" x:460 y:y size:13];
        [self setup:s index:i initial:initial[i]];
    }
    [self label:@"滚轮速度决定单格距离。顺滑度越高，连续快滚加速越明显，松手后滑行越久。" x:24 y:187 size:12];
    [self line:172];
    [self label:@"按键与手势" x:24 y:134 size:17];
    [NSUserDefaults.standardUserDefaults registerDefaults:@{@"swapCtrlWin":@YES}];
    swapCtrlWin=[NSUserDefaults.standardUserDefaults boolForKey:@"swapCtrlWin"];
    NSButton *swap=[self button:@"跨系统时互换 Ctrl 与 ⌘（Win）" x:208 y:136 action:@selector(changeKeyboard:) check:YES];
    swap.state=swapCtrlWin?NSControlStateValueOn:NSControlStateValueOff;
    swap.toolTip=@"与 Windows 互控时，Ctrl 和 Command 对应，Win 和 Control 对应。Mac 之间保持原键位。";
    for(int i=0;i<3;i++){
        int x=24+175*i;
        [self label:@[@"中键",@"侧键 1",@"侧键 2"][i] x:x y:106 size:12];
        NSPopUpButton *p=[[NSPopUpButton alloc]initWithFrame:NSMakeRect(x-4,73,160,29) pullsDown:NO];
        [p addItemsWithTitles:@[@"保留原键",@"后退",@"前进",@"按住拖动",@"关闭标签页",@"放大",@"缩小",@"复制",@"粘贴",@"停用"]];
        [view addSubview:p];[self setup:p index:6+i initial:i==0?0:i];
    }
    [self label:@"按住拖动时，左右为后退或前进，上下为放大或缩小，轻点保留原键。" x:24 y:44 size:12];
    [self label:@"关闭窗口后仍在菜单栏运行。退出应用即可停止全部功能。" x:24 y:16 size:12];
    if(preview){
        if([NSProcessInfo.processInfo.arguments containsObject:@"--linked-view"]){
            adapterInfo.stringValue=@"本机网卡   Wi-Fi · en0";
            peerName=@"Studio";linked=YES;peerMac=YES;side=3;
            findPeer.enabled=NO;layoutChoice.enabled=YES;[layoutChoice selectItemAtIndex:2];
            start.title=@"停止共享";clip.enabled=YES;showDirection();
        }
        if([NSProcessInfo.processInfo.arguments containsObject:@"--pair-view"]){
            pairingUI(@"8725 1694   ·   Windows 11",0);
            start.title=@"停止共享";clip.enabled=NO;
        }
        if([NSProcessInfo.processInfo.arguments containsObject:@"--layout-view"]){
            layoutSheetEvent(8,0,0,NULL);
            layoutSheet=makeLayoutSheet(self);
            view=layoutSheet.contentView;
        }
        view.wantsLayer=YES;
        view.layer.backgroundColor=NSColor.windowBackgroundColor.CGColor;
        [view layoutSubtreeIfNeeded];
        NSBitmapImageRep *rep=[view bitmapImageRepForCachingDisplayInRect:view.bounds];
        [view cacheDisplayInRect:view.bounds toBitmapImageRep:rep];
        NSBitmapImageRep *opaque=[[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:rep.pixelsWide pixelsHigh:rep.pixelsHigh bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
        [NSGraphicsContext saveGraphicsState];
        NSGraphicsContext.currentContext=[NSGraphicsContext graphicsContextWithBitmapImageRep:opaque];
        NSRect frame=NSMakeRect(0,0,rep.pixelsWide,rep.pixelsHigh);
        [NSColor.windowBackgroundColor setFill];NSRectFill(frame);
        [rep drawInRect:frame];
        [NSGraphicsContext restoreGraphicsState];
        NSData *data=[opaque representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
        exit(data.length&&fwrite(data.bytes,1,data.length,stdout)==data.length?0:1);
    }
    [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(screenChanged:) name:NSApplicationDidChangeScreenParametersNotification object:nil];
    for(NSString *event in @[NSWorkspaceWillSleepNotification,NSWorkspaceDidWakeNotification,NSWorkspaceSessionDidResignActiveNotification,NSWorkspaceSessionDidBecomeActiveNotification])
        [NSWorkspace.sharedWorkspace.notificationCenter addObserver:self selector:@selector(sessionState:) name:event object:nil];
    for(NSString *event in @[@"com.apple.screenIsLocked",@"com.apple.screenIsUnlocked"])
        [NSDistributedNotificationCenter.defaultCenter addObserver:self selector:@selector(sessionState:) name:event object:nil];
    [window center];[self show:nil];
    requestUpdate(0);
    if([NSUserDefaults.standardUserDefaults boolForKey:@"localEnhancement"])[self toggle:nil];
    if(bondState()==1){
        if(CGPreflightPostEventAccess())[self start:nil];
        else info.stringValue=@"已有配对。请点击开始共享，根据系统提示授权后重连。";
    }
    NSTimer *timer=[NSTimer timerWithTimeInterval:1./120 repeats:YES block:^(NSTimer *t){
        if(!local&&!sharing)return;
        static double checked;
        if(now()-checked>1){
            checked=now();
            if(!CGPreflightPostEventAccess()){
                if(local)[self toggle:nil];
                if(sharing)[self start:nil];
                info.stringValue=@"控制权限已失效，已停止共享和本地增强";return;
            }
        }
        sendingTick(now());
        tick();
    }];
    [NSRunLoop.mainRunLoop addTimer:timer forMode:NSRunLoopCommonModes];
}
@end
void runApp(void){
    @autoreleasepool{
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        static Controller *delegate;delegate=[Controller new];NSApp.delegate=delegate;
        [NSApp run];
    }
}
