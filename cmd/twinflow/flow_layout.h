// The sheet uses top-left coordinates so its geometry matches the desktop.
@interface ArrangementView : NSView <NSTextFieldDelegate>
@property(nonatomic,strong) NSArray<NSTextField *> *sizes;
@property(nonatomic,strong) NSTextField *note;
@property(nonatomic,strong) NSButton *done;
- (void)refreshSizes;
@end
@implementation ArrangementView {
    BOOL dragging;
}
- (BOOL)isFlipped {return YES;}
- (void)resetCursorRects {
    LayoutPreview v;
    if(!layoutSheetEvent(0,0,0,&v))return;
    for(int j=0;j<v.count;j++){
        struct LayoutTile r=v.tiles[j];
        [self addCursorRect:NSMakeRect(r.x,r.y,r.width,r.height) cursor:NSCursor.openHandCursor];
    }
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
- (void)refreshSizes {
    LayoutPreview v;
    if(!layoutSheetEvent(0,0,0,&v))return;
    BOOL valid=!v.canCalibrate||previewSizes((char*)self.sizes[0].stringValue.UTF8String,
                                    (char*)self.sizes[1].stringValue.UTF8String);
    self.done.enabled=valid;
    self.note.textColor=valid?NSColor.secondaryLabelColor:NSColor.systemRedColor;
    if(!valid){
        self.note.stringValue=@"请输入 4 到 200 之间的英寸数，最多一位小数。";
        return;
    }
    layoutSheetEvent(0,0,0,&v);
    self.note.stringValue=!v.canCalibrate?@"当前按桌面比例排列。两端升级到 0.9 后可校准显示器尺寸。":
        v.count>2?@"按系统排列整组拖动。主屏英寸数用于缩放整组，留空使用自动值。":
        v.physical?@"按实际宽高排列。可填入显示器的标称英寸数，留空使用自动值。":
        @"尺寸不全，暂按桌面比例排列。请补填未识别的显示器尺寸。";
    [self.window invalidateCursorRectsForView:self];
    self.needsDisplay=YES;
}
- (void)controlTextDidChange:(NSNotification *)notification {[self refreshSizes];}
- (void)resetSizes:(id)sender {
    [self.window makeFirstResponder:nil];
    for(NSTextField *field in self.sizes)field.stringValue=@"";
    [self refreshSizes];
}
- (void)drawRect:(NSRect)dirty {
    [NSColor.controlBackgroundColor setFill];
    [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:12 yRadius:12] fill];
    LayoutPreview v;
    if(!layoutSheetEvent(0,0,0,&v))return;
    for(int j=0;j<v.count;j++){
        struct LayoutTile part=v.tiles[j];
        int i=part.peer;
        LayoutScreen screen=v.screens[i];
        NSRect r=NSMakeRect(part.x,part.y,part.width,part.height);
        if(r.size.width<2||r.size.height<2)continue;
        NSBezierPath *tile=[NSBezierPath bezierPathWithRoundedRect:NSInsetRect(r,1,1) xRadius:7 yRadius:7];
        NSColor *accent=NSColor.systemBlueColor;
        [(i?[accent colorWithAlphaComponent:0.14]:accent) setFill];
        [tile fill];
        [[accent colorWithAlphaComponent:.55] setStroke];[tile stroke];
        NSColor *ink=i?NSColor.labelColor:NSColor.whiteColor;
        BOOL details=v.count==2 && r.size.width>=(v.physical?122:104) && r.size.height>=58;
        if(r.size.width<18 || r.size.height<23)continue;
        for(int line=0;line<=(int)details;line++){
            NSString *s=i?@"对方":@"本机";
            if(v.count>2)s=[NSString stringWithFormat:@"%@%d",r.size.width<52?@"":s,part.number];
            if(line)s=[NSString stringWithFormat:v.physical?@"%.1f × %.1f 厘米":@"%.0f × %.0f",screen.labelWidth,screen.labelHeight];
            NSFont *font=line?[NSFont monospacedDigitSystemFontOfSize:11 weight:NSFontWeightRegular]:
                [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold];
            NSDictionary *attributes=@{NSFontAttributeName:font,NSForegroundColorAttributeName:line?[ink colorWithAlphaComponent:.82]:ink};
            NSSize size=[s sizeWithAttributes:attributes];
            [s drawAtPoint:NSMakePoint(NSMidX(r)-size.width/2,NSMidY(r)-size.height/2+(details?(line?11:-9):0)) withAttributes:attributes];
        }
    }
    NSBezierPath *line=[NSBezierPath bezierPath];
    for(int j=0;j<v.joins;j++){
        struct LayoutLine join=v.lines[j];
        [line moveToPoint:NSMakePoint(join.fromX,join.fromY)];
        [line lineToPoint:NSMakePoint(join.toX,join.toY)];
    }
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
    NSPanel *panel=[[NSPanel alloc] initWithContentRect:NSMakeRect(0,0,520,450) styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
    panel.releasedWhenClosed=NO;
    panel.title=@"排列屏幕";
    NSView *base=panel.contentView;
    NSTextField *title=[NSTextField labelWithString:@"拖动屏幕，按桌上两台电脑的位置排列。"];
    title.font=[NSFont systemFontOfSize:15 weight:NSFontWeightSemibold];
    title.frame=NSMakeRect(21,409,480,23);[base addSubview:title];
    NSTextField *hint=[NSTextField labelWithString:@"指针只能从绿线处穿过。点「完成」后，两台电脑会同步保存。"];
    hint.textColor=NSColor.secondaryLabelColor;hint.font=[NSFont systemFontOfSize:12];
    hint.frame=NSMakeRect(21,383,480,20);[base addSubview:hint];
    ArrangementView *canvas=[[ArrangementView alloc]initWithFrame:NSMakeRect(20,142,480,228)];
    [base addSubview:canvas];
    LayoutPreview v={0};
    layoutSheetEvent(0,0,0,&v);
    NSMutableArray *fields=[NSMutableArray array];
    for(int i=0;i<2;i++){
        CGFloat x=22+i*188;
        NSString *caption=v.count>2?(i?@"对方主屏":@"本机主屏"):(i?@"对方（英寸）":@"本机（英寸）");
        NSTextField *name=[NSTextField labelWithString:caption];
        name.frame=NSMakeRect(x,102,84,19);[base addSubview:name];
        NSTextField *field=[[NSTextField alloc]initWithFrame:NSMakeRect(x+80,99,94,25)];
        field.bezelStyle=NSTextFieldRoundedBezel;
        field.font=[NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightRegular];
        field.usesSingleLineMode=YES;
        field.alignment=NSTextAlignmentCenter;
        field.accessibilityLabel=caption;
        field.enabled=v.canCalibrate!=0;
        field.placeholderString=!v.canCalibrate?@"—":v.screens[i].automaticInches?[NSString stringWithFormat:@"自动 %.1f",v.screens[i].automaticInches]:@"未识别";
        if(v.screens[i].manualInches)field.stringValue=[NSString stringWithFormat:@"%g",v.screens[i].manualInches];
        field.delegate=canvas;
        [base addSubview:field];[fields addObject:field];
    }
    canvas.sizes=fields;
    NSButton *reset=[NSButton buttonWithTitle:@"恢复自动" target:canvas action:@selector(resetSizes:)];
    reset.frame=NSMakeRect(399,94,107,32);reset.enabled=v.canCalibrate!=0;[base addSubview:reset];
    canvas.note=[NSTextField labelWithString:@""];
    canvas.note.font=[NSFont systemFontOfSize:12];
    canvas.note.frame=NSMakeRect(21,66,480,21);[base addSubview:canvas.note];
    NSButton *align=[NSButton buttonWithTitle:@"居中对齐" target:canvas action:@selector(centre:)];
    align.frame=NSMakeRect(14,15,106,32);[base addSubview:align];
    NSButton *cancel=[NSButton buttonWithTitle:@"取消" target:target action:@selector(cancelArrangement:)];
    cancel.keyEquivalent=@"\e";
    cancel.frame=NSMakeRect(334,15,84,32);[base addSubview:cancel];
    NSButton *ok=[NSButton buttonWithTitle:@"完成" target:target action:@selector(applyArrangement:)];
    ok.keyEquivalent=@"\r";
    ok.frame=NSMakeRect(418,15,88,32);[base addSubview:ok];
    canvas.done=ok;
    [canvas refreshSizes];
    return panel;
}
