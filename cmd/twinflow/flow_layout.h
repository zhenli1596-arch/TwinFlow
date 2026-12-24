// The sheet uses top-left coordinates so its geometry matches the desktop.
@interface ArrangementView : TFGroup <NSTextFieldDelegate>
@property(nonatomic,strong) NSArray<NSTextField *> *sizes;
@property(nonatomic,strong) NSTextField *note;
@property(nonatomic,strong) NSButton *done;
- (void)refreshSizes;
@end
@implementation ArrangementView {
    BOOL dragging;
}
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
        [self refreshSizes];
        [NSCursor.arrowCursor set];
    }
}
- (void)mouseDragged:(NSEvent*)e {[self moveScreen:e finish:NO];}
- (void)mouseUp:(NSEvent*)e {[self moveScreen:e finish:YES];}
- (void)centre:(id)sender {
    layoutSheetEvent(5,0,0,NULL);
    [self refreshSizes];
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
    if(v.joins==0)self.note.textColor=NSColor.systemOrangeColor;
    self.note.stringValue=v.overlap?@"屏幕重叠，穿屏已暂停。请拖动一组屏幕，直到出现绿线。":
        !v.joins?@"屏幕未接壤，请拖动一组屏幕，直到出现绿线。":
        !v.canCalibrate?@"当前按桌面比例排列。两端升级到 0.9 后可校准显示器尺寸。":
        v.count>2?@"主屏尺寸会影响整组屏幕的比例。留空使用自动识别的尺寸。":
        v.physical?@"按实际宽高排列。填入显示器标称的英寸数，或留空使用自动值。":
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
    [super drawRect:dirty];
    [[NSColor.labelColor colorWithAlphaComponent:.12] setFill];
    for(CGFloat y=14;y<NSHeight(self.bounds);y+=20)
        for(CGFloat x=10;x<NSWidth(self.bounds);x+=20)
            [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(x-.75,y-.75,1.5,1.5)] fill];
    LayoutPreview v;
    if(!layoutSheetEvent(0,0,0,&v))return;
    tfDiagram(&v,YES);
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
    NSRect frame=NSMakeRect(0,0,528,474);
    NSPanel *panel=[[NSPanel alloc]initWithContentRect:frame styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
    panel.releasedWhenClosed=NO;
    panel.title=@"排列屏幕";panel.titleVisibility=NSWindowTitleHidden;
    TFPane *base=[[TFPane alloc]initWithFrame:frame];
    panel.contentView=base;
    LayoutPreview v={0};
    layoutSheetEvent(0,0,0,&v);
    tfText(base,@"排列屏幕",NSMakeRect(24,17,210,25),17,NSFontWeightSemibold);
    NSString *tip=v.count>2?@"按实际位置拖动整组屏幕，绿线标出可穿过的边缘。":@"按实际位置拖动屏幕，绿线标出可穿过的边缘。";
    tfText(base,tip,NSMakeRect(24,44,480,20),12,NSFontWeightRegular);
    ArrangementView *canvas=[[ArrangementView alloc]initWithFrame:NSMakeRect(24,74,480,228)];
    canvas.accessibilityLabel=@"拖动屏幕调整相对位置";
    [base addSubview:canvas];
    tfText(base,v.count>2?@"主屏尺寸（英寸）":@"显示器尺寸（英寸）",NSMakeRect(24,319,252,21),13,NSFontWeightSemibold);
    NSMutableArray *fields=[NSMutableArray array];
    for(int i=0;i<2;i++){
        CGFloat x=24+i*181;
        NSString *caption=i?@"对方":@"本机";
        tfText(base,caption,NSMakeRect(x,355,51,21),13,NSFontWeightRegular);
        NSTextField *field=[[NSTextField alloc]initWithFrame:NSMakeRect(x+43,351,112,25)];
        field.bezelStyle=NSTextFieldRoundedBezel;
        field.font=[NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightRegular];
        field.usesSingleLineMode=YES;
        field.alignment=NSTextAlignmentCenter;
        field.accessibilityLabel=[caption stringByAppendingString:@"主屏尺寸（英寸）"];
        field.enabled=v.canCalibrate!=0;
        field.placeholderString=!v.canCalibrate?@"—":v.screens[i].automaticInches?[NSString stringWithFormat:@"自动 %.1f",v.screens[i].automaticInches]:@"未识别";
        if(v.screens[i].manualInches)field.stringValue=[NSString stringWithFormat:@"%g",v.screens[i].manualInches];
        field.delegate=canvas;
        [base addSubview:field];[fields addObject:field];
    }
    canvas.sizes=fields;
    NSButton *reset=tfButton(base,@"恢复自动",NSMakeRect(397,347,110,32),canvas,@selector(resetSizes:));
    reset.enabled=v.canCalibrate!=0;
    canvas.note=tfText(base,@"",NSMakeRect(24,388,480,21),12,NSFontWeightRegular);
    tfButton(base,@"居中对齐",NSMakeRect(20,424,107,32),canvas,@selector(centre:));
    NSButton *cancel=tfButton(base,@"取消",NSMakeRect(328,424,85,32),target,@selector(cancelArrangement:));
    cancel.keyEquivalent=@"\e";
    NSButton *ok=tfButton(base,@"完成",NSMakeRect(422,424,85,32),target,@selector(applyArrangement:));
    ok.keyEquivalent=@"\r";
    ok.toolTip=@"同时保存到两台电脑";
    canvas.done=ok;
    [canvas refreshSizes];
    return panel;
}
