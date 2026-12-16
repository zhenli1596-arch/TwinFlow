// The sheet uses top-left coordinates so its geometry matches the desktop.
@interface ArrangementView : NSView
@end
@implementation ArrangementView {
    BOOL dragging;
}
- (BOOL)isFlipped {return YES;}
- (void)resetCursorRects {
    double v[16];
    if(!layoutSheetEvent(0,0,0,v))return;
    for(int i=0;i<=4;i+=4)
        [self addCursorRect:NSMakeRect(v[i],v[i+1],v[i+2],v[i+3]) cursor:NSCursor.openHandCursor];
}
- (void)mouseDown:(NSEvent*)e {
    NSPoint p=[self convertPoint:e.locationInWindow fromView:nil];
    dragging=layoutSheetEvent(2,p.x,p.y,NULL);
    if(dragging)[NSCursor.closedHandCursor set];
}
- (void)moveScreen:(NSEvent*)e finish:(BOOL)finish {
    if(!dragging)return;
    NSPoint p=[self convertPoint:e.locationInWindow fromView:nil];
    layoutSheetEvent(finish?4:3,p.x,p.y,NULL);
    self.needsDisplay=YES;
    if(finish){
        dragging=NO;
        [self.window invalidateCursorRectsForView:self];
        [NSCursor.arrowCursor set];
    }
}
- (void)mouseDragged:(NSEvent*)e {[self moveScreen:e finish:NO];}
- (void)mouseUp:(NSEvent*)e {[self moveScreen:e finish:YES];}
- (void)centre:(id)sender {
    layoutSheetEvent(5,0,0,NULL);
    [self.window invalidateCursorRectsForView:self];
    self.needsDisplay=YES;
}
- (void)drawRect:(NSRect)dirty {
    [NSColor.controlBackgroundColor setFill];
    [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:12 yRadius:12] fill];
    double v[16];
    if(!layoutSheetEvent(0,0,0,v))return;
    for(int i=0;i<=4;i+=4){
        NSRect r=NSMakeRect(v[i],v[i+1],v[i+2],v[i+3]);
        NSBezierPath *tile=[NSBezierPath bezierPathWithRoundedRect:NSInsetRect(r,1,1) xRadius:7 yRadius:7];
        NSColor *accent=NSColor.systemBlueColor;
        [(i?[accent colorWithAlphaComponent:0.14]:accent) setFill];
        [tile fill];
        [[accent colorWithAlphaComponent:.55] setStroke];[tile stroke];
        NSColor *ink=i?NSColor.labelColor:NSColor.whiteColor;
        BOOL details=r.size.width>=104 && r.size.height>=58;
        if(r.size.width<36 || r.size.height<23)continue;
        for(int line=0;line<=(int)details;line++){
            NSString *s=line?[NSString stringWithFormat:@"%.0f × %.0f",v[12+i/2],v[13+i/2]]:(i?@"对方":@"本机");
            NSFont *font=line?[NSFont monospacedDigitSystemFontOfSize:11 weight:NSFontWeightRegular]:
                [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold];
            NSDictionary *attributes=@{NSFontAttributeName:font,NSForegroundColorAttributeName:line?[ink colorWithAlphaComponent:.82]:ink};
            NSSize size=[s sizeWithAttributes:attributes];
            [s drawAtPoint:NSMakePoint(NSMidX(r)-size.width/2,NSMidY(r)-size.height/2+(details?(line?11:-9):0)) withAttributes:attributes];
        }
    }
    NSBezierPath *line=[NSBezierPath bezierPath];
    [line moveToPoint:NSMakePoint(v[8],v[9])];[line lineToPoint:NSMakePoint(v[10],v[11])];
    line.lineCapStyle=NSLineCapStyleRound;line.lineWidth=5;
    [NSColor.systemGreenColor setStroke];[line stroke];
}
@end

static void closeLayoutSheet(BOOL apply){
    if(!layoutSheet)return;
    NSWindow *window=layoutSheet;
    layoutSheet=nil;
    [window.sheetParent endSheet:window];
    layoutSheetEvent(apply?6:7,0,0,NULL);
}

static NSPanel *makeLayoutSheet(id target){
    NSPanel *panel=[[NSPanel alloc] initWithContentRect:NSMakeRect(0,0,520,374) styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
    panel.releasedWhenClosed=NO;
    panel.title=@"排列屏幕";
    NSView *base=panel.contentView;
    NSTextField *title=[NSTextField labelWithString:@"拖动屏幕，按桌上两台电脑的位置排列。"];
    title.font=[NSFont systemFontOfSize:15 weight:NSFontWeightSemibold];
    title.frame=NSMakeRect(21,333,480,23);[base addSubview:title];
    NSTextField *hint=[NSTextField labelWithString:@"指针只能从绿线处穿过。点「完成」后，两台电脑会同步保存。"];
    hint.textColor=NSColor.secondaryLabelColor;hint.font=[NSFont systemFontOfSize:12];
    hint.frame=NSMakeRect(21,307,480,20);[base addSubview:hint];
    ArrangementView *canvas=[[ArrangementView alloc]initWithFrame:NSMakeRect(20,66,480,228)];
    [base addSubview:canvas];
    NSButton *align=[NSButton buttonWithTitle:@"居中对齐" target:canvas action:@selector(centre:)];
    align.frame=NSMakeRect(14,15,106,32);[base addSubview:align];
    NSButton *cancel=[NSButton buttonWithTitle:@"取消" target:target action:@selector(cancelArrangement:)];
    cancel.keyEquivalent=@"\e";
    cancel.frame=NSMakeRect(334,15,84,32);[base addSubview:cancel];
    NSButton *ok=[NSButton buttonWithTitle:@"完成" target:target action:@selector(applyArrangement:)];
    ok.keyEquivalent=@"\r";
    ok.frame=NSMakeRect(418,15,88,32);[base addSubview:ok];
    return panel;
}
