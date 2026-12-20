// AppKit settings use the same top-left coordinate system as the display sheet.
// Dynamic colors resolve when drawn, including after an appearance change.
enum { TFWidth=800, TFHeight=560, TFBarWidth=204, TFMargin=26,
       TFContent=TFWidth-TFBarWidth-2*TFMargin };

static BOOL tfDark(void){
    return [[NSAppearance.currentDrawingAppearance bestMatchFromAppearancesWithNames:
            @[NSAppearanceNameAqua,NSAppearanceNameDarkAqua]] isEqual:NSAppearanceNameDarkAqua];
}
static NSColor *tfRGB(unsigned rgb){
    return [NSColor colorWithSRGBRed:(rgb>>16)/255. green:((rgb>>8)&255)/255. blue:(rgb&255)/255. alpha:1];
}
static NSBezierPath *tfRound(NSRect rect,CGFloat r){
    return [NSBezierPath bezierPathWithRoundedRect:rect xRadius:r yRadius:r];
}
static void tfGradient(NSBezierPath *path,NSColor *first,NSColor *last,CGFloat angle){
    NSGradient *g=[[NSGradient alloc] initWithStartingColor:first endingColor:last];
    [g drawInBezierPath:path angle:angle];
}
static void tfCentered(NSString *s,NSPoint p,NSFont *font,NSColor *ink){
    NSDictionary *attr=@{NSFontAttributeName:font,NSForegroundColorAttributeName:ink};
    NSSize size=[s sizeWithAttributes:attr];
    [s drawAtPoint:NSMakePoint(round(p.x-size.width/2),round(p.y-size.height/2)) withAttributes:attr];
}
static NSImage *tfSymbol(NSString *name,CGFloat points,NSColor *ink){
    NSImage *img=[NSImage imageWithSystemSymbolName:name accessibilityDescription:nil];
    NSImageSymbolConfiguration *config=[NSImageSymbolConfiguration configurationWithPointSize:points weight:NSFontWeightMedium];
    if(@available(macOS 12,*)){
        config=[config configurationByApplyingConfiguration:[NSImageSymbolConfiguration configurationWithPaletteColors:@[ink]]];
    }
    return [img imageWithSymbolConfiguration:config];
}
static void tfDrawIcon(NSImage *icon,NSPoint center,CGFloat limit){
    NSSize s=icon.size;
    CGFloat k=MIN(1,limit/MAX(1,MAX(s.width,s.height)));
    NSRect rect=NSMakeRect(center.x-s.width*k/2,center.y-s.height*k/2,s.width*k,s.height*k);
    [icon drawInRect:rect fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
}

@interface TFPane : NSView
@end
@implementation TFPane
- (BOOL)isFlipped {return YES;}
@end

@interface TFSidebar : NSVisualEffectView
@end
@implementation TFSidebar
- (BOOL)isFlipped {return YES;}
- (void)drawRect:(NSRect)dirty {
    [super drawRect:dirty];
    // The online sidebar uses the window material. Offscreen renders have no backdrop.
    if(preview){
        [tfRGB(tfDark()?0x29292d:0xeff0f3) setFill];
        NSRectFill(self.bounds);
    }
    [[NSColor.labelColor colorWithAlphaComponent:.1] setFill];
    NSRectFillUsingOperation(NSMakeRect(NSWidth(self.bounds)-.5,0,.5,NSHeight(self.bounds)),NSCompositingOperationSourceOver);
}
@end

@interface TFGroup : TFPane
@property(nonatomic,copy) NSArray<NSNumber*> *dividers;
@end
@implementation TFGroup
- (void)drawRect:(NSRect)dirty {
    NSBezierPath *outline=tfRound(NSInsetRect(self.bounds,.35,.35),NSHeight(self.bounds)<30?6:12);
    [tfRGB(tfDark()?0x303033:0xf6f6f8) setFill];[outline fill];
    [[NSColor.labelColor colorWithAlphaComponent:tfDark()?.14:.095] setStroke];
    outline.lineWidth=.65;[outline stroke];
    [NSColor.separatorColor setFill];
    for(NSNumber *y in self.dividers)NSRectFillUsingOperation(NSMakeRect(16,y.doubleValue,NSWidth(self.bounds)-32,.5),NSCompositingOperationSourceOver);
}
@end

@interface TFNavButton : NSButton
@property(nonatomic,copy) NSString *symbol;
@property(nonatomic,strong) NSColor *tint;
@end
@implementation TFNavButton
- (BOOL)isFlipped {return YES;}
- (void)drawRect:(NSRect)dirty {
    BOOL chosen=self.state==NSControlStateValueOn;
    NSRect rect=self.bounds;
    if(chosen||self.highlighted){
        [(chosen?NSColor.controlAccentColor:[NSColor.labelColor colorWithAlphaComponent:.08]) setFill];
        [tfRound(rect,9) fill];
    }
    CGFloat mid=NSMidY(rect);
    NSColor *ink=chosen?NSColor.alternateSelectedControlTextColor:NSColor.labelColor;
    NSBezierPath *badge=tfRound(NSMakeRect(9,mid-11,22,22),5.5);
    tfGradient(badge,[self.tint blendedColorWithFraction:.22 ofColor:NSColor.whiteColor],self.tint,90);
    tfDrawIcon(tfSymbol(self.symbol,12,NSColor.whiteColor),NSMakePoint(20,mid),19);
    NSDictionary *attr=@{NSFontAttributeName:[NSFont systemFontOfSize:13 weight:chosen?NSFontWeightSemibold:NSFontWeightRegular],
                         NSForegroundColorAttributeName:ink};
    [self.title drawAtPoint:NSMakePoint(40,round(mid-[self.title sizeWithAttributes:attr].height/2)) withAttributes:attr];
}
- (void)drawFocusRingMask {[tfRound(self.bounds,9) fill];}
@end

static NSTextField *tfText(NSView *parent,NSString *s,NSRect frame,CGFloat size,NSFontWeight weight){
    NSTextField *label=[NSTextField labelWithString:s];
    label.font=[NSFont systemFontOfSize:size weight:weight];
    label.frame=frame;
    label.lineBreakMode=NSLineBreakByTruncatingTail;
    if(size<=12)label.textColor=NSColor.secondaryLabelColor;
    [parent addSubview:label];
    return label;
}
static NSTextField *tfRow(NSView *group,NSString *s,CGFloat y){
    return tfText(group,s,NSMakeRect(16,y,NSWidth(group.bounds)-180,21),13,NSFontWeightRegular);
}
static NSTextField *tfNote(NSView *group,NSString *s,CGFloat y){
    return tfText(group,s,NSMakeRect(16,y,NSWidth(group.bounds)-90,20),12,NSFontWeightRegular);
}
static TFGroup *tfGroup(NSView *page,int y,int height,NSArray<NSNumber*> *lines){
    TFGroup *g=[[TFGroup alloc] initWithFrame:NSMakeRect(0,y,TFContent,height)];
    g.dividers=lines;
    [page addSubview:g];return g;
}
static void tfHeading(NSView *page,NSString *text,CGFloat y){
    tfText(page,text,NSMakeRect(2,y,TFContent-4,20),13,NSFontWeightSemibold);
}
static NSButton *tfButton(NSView *parent,NSString *title,NSRect rect,id target,SEL action){
    NSButton *b=[NSButton buttonWithTitle:title target:target action:action];
    b.frame=rect;[parent addSubview:b];return b;
}
static NSSwitch *tfSwitch(NSView *parent,NSString *name,CGFloat mid,id target,SEL action){
    NSSwitch *s=[NSSwitch new];
    s.target=target;s.action=action;s.accessibilityLabel=name;
    [s sizeToFit];
    [s setFrameOrigin:NSMakePoint(NSWidth(parent.bounds)-16-NSWidth(s.frame),round(mid-NSHeight(s.frame)/2))];
    [parent addSubview:s];return s;
}

// Both the live overview and the layout editor use the same screen artwork.
// Keep the outer rectangles in desktop coordinates, even for irregular joins.
static void tfScreen(NSRect r,BOOL peer,NSString *name,NSString *detail){
    CGFloat w=NSWidth(r),h=NSHeight(r);
    if(w<2||h<2)return;
    CGFloat bezel=MIN(3,MIN(w,h)/10),radius=MIN(8,MIN(w,h)*.16);
    NSBezierPath *frame=tfRound(NSInsetRect(r,.45,.45),radius);
    [NSGraphicsContext saveGraphicsState];
    NSShadow *shadow=[NSShadow new];
    shadow.shadowBlurRadius=4;shadow.shadowOffset=NSMakeSize(0,-1);
    shadow.shadowColor=[NSColor.blackColor colorWithAlphaComponent:.25];[shadow set];
    [tfRGB(0x24242b) setFill];[frame fill];
    [NSGraphicsContext restoreGraphicsState];
    [NSGraphicsContext saveGraphicsState];
    [tfRound(NSInsetRect(r,bezel,bezel),radius*.66) addClip];
    tfGradient(frame,tfRGB(peer?0xffbc79:0x7ce9fd),tfRGB(peer?0x9e388c:0x3e3bd0),65);
    // Two overlapping waves follow the proportions of each desktop.
    NSBezierPath *wave=[NSBezierPath bezierPath];
    CGFloat x=NSMinX(r),y=NSMinY(r);
    [wave moveToPoint:NSMakePoint(x,y+h*.34)];
    [wave curveToPoint:NSMakePoint(x+w,y+h*.08) controlPoint1:NSMakePoint(x+w*.53,y+h) controlPoint2:NSMakePoint(x+w*.58,y-h*.29)];
    [wave lineToPoint:NSMakePoint(x+w,y+h)];[wave lineToPoint:NSMakePoint(x,y+h)];[wave closePath];
    tfGradient(wave,tfRGB(peer?0xff7770:0x2595f5),tfRGB(peer?0x7a36ae:0x4029b8),44);
    [wave removeAllPoints];
    [wave moveToPoint:NSMakePoint(x,y+h*.92)];
    [wave curveToPoint:NSMakePoint(x+w,y+h*.6) controlPoint1:NSMakePoint(x+w*.24,y+h*.04) controlPoint2:NSMakePoint(x+w*.72,y+h*.99)];
    [wave lineToPoint:NSMakePoint(x+w,y+h)];[wave lineToPoint:NSMakePoint(x,y+h)];[wave closePath];
    tfGradient(wave,tfRGB(peer?0x873ab3:0x4145c3),tfRGB(peer?0xfa6e86:0x37bbed),12);
    if(w>=18&&h>=20){
        BOOL details=detail&&h>=58&&w>=124;
        NSPoint center=NSMakePoint(NSMidX(r),NSMidY(r));
        shadow.shadowBlurRadius=3;shadow.shadowColor=[NSColor.blackColor colorWithAlphaComponent:.48];[shadow set];
        NSFont *font=[NSFont systemFontOfSize:w<75||h<36?11:14 weight:NSFontWeightSemibold];
        tfCentered(name,NSMakePoint(center.x,center.y-(details?9:0)),font,NSColor.whiteColor);
        if(details)tfCentered(detail,NSMakePoint(center.x,center.y+10),[NSFont monospacedDigitSystemFontOfSize:11 weight:NSFontWeightRegular],NSColor.whiteColor);
    }
    [NSGraphicsContext restoreGraphicsState];
}
static void tfDiagram(LayoutPreview *layout,BOOL detailed){
    for(int j=0;j<layout->count;j++){
        struct LayoutTile part=layout->tiles[j];
        LayoutScreen screen=layout->screens[part.peer];
        NSString *s=part.peer?@"对方":@"本机",*detail=nil;
        if(layout->count>2){
            s=[NSString stringWithFormat:@"%@%d",part.width<52?@"":s,part.number];
        }else if(detailed){
            detail=[NSString stringWithFormat:layout->physical?@"%.1f × %.1f 厘米":@"%.0f × %.0f",screen.labelWidth,screen.labelHeight];
        }
        if(layout->count==2&&part.width<34)s=@"";
        tfScreen(NSMakeRect(part.x,part.y,part.width,part.height),part.peer,s,detail);
    }
    NSBezierPath *lines=[NSBezierPath bezierPath];
    for(int j=0;j<layout->joins;j++){
        struct LayoutLine join=layout->lines[j];
        [lines moveToPoint:NSMakePoint(join.fromX,join.fromY)];
        [lines lineToPoint:NSMakePoint(join.toX,join.toY)];
    }
    lines.lineCapStyle=NSLineCapStyleRound;lines.lineWidth=4;
    [NSColor.systemGreenColor setStroke];[lines stroke];
}

@interface TFOverview : TFPane
@end
@implementation TFOverview
- (void)drawRect:(NSRect)dirty {
    LayoutPreview group;
    int example=preview?([NSProcessInfo.processInfo.arguments containsObject:@"--groups-view"]?2:1):0;
    NSPoint center=NSMakePoint(NSMidX(self.bounds),NSMidY(self.bounds));
    if(linked&&layoutOverview(example,332,114,&group)){
        [NSGraphicsContext saveGraphicsState];
        NSAffineTransform *move=[NSAffineTransform transform];
        [move translateXBy:center.x-166 yBy:center.y-57];[move concat];
        tfDiagram(&group,NO);
        [NSGraphicsContext restoreGraphicsState];
    }else{
        // An illustration, without a crossing seam, until actual geometry arrives.
        for(int i=0;i<2;i++){
            NSRect r=NSMakeRect(center.x+(i?28:-161),center.y-41,133,76);
            tfScreen(r,i,i?@"对方":@"本机",nil);
        }
        tfDrawIcon(tfSymbol(@"arrow.left.arrow.right",20,NSColor.secondaryLabelColor),center,29);
    }
}
@end

// Run only during --preview. Check the actual view hierarchy for occluded
// controls, including a transparent title bar on top of a full-size content view.
static void tfCheckControls(NSView *view,NSView *root){
    if(view.hidden)return;
    if([view isKindOfClass:NSControl.class]){
        if([view isKindOfClass:NSTextField.class]&&![(NSTextField*)view isEditable])return;
        if([view isKindOfClass:NSImageView.class])return;
        for(CGFloat f=.25;f<1;f+=.25){
            NSPoint p=NSMakePoint(NSMidX(view.bounds),NSHeight(view.bounds)*f);
            NSView *hit=[root hitTest:[view convertPoint:p toView:root.superview]];
            if(hit!=view&&![hit isDescendantOf:view]){
                fprintf(stderr,"Control obscured: %s (%s)\n",view.className.UTF8String,view.accessibilityLabel.UTF8String);
                exit(1);
            }
        }
        return;
    }
    for(NSView *child in view.subviews)tfCheckControls(child,root);
}
