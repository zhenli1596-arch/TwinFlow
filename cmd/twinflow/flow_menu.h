// Included inside Controller. Build a fresh menu on open, keeping the
// selection tied to the interface name even if a dock is unplugged.
- (void)updateLinkLabel {
    char *raw=connectionLabel();
    NSString *label=[NSString stringWithUTF8String:raw];free(raw);
    if(linked&&window.visible){
        NSString *next=[@"本机网卡   " stringByAppendingString:label];
        if(![adapterInfo.stringValue isEqual:next]){
            adapterInfo.stringValue=next;
            adapterInfo.toolTip=next;
        }
    }
    NSString *title=linked?label:connectionState.stringValue;
    if(linkItem&&![linkItem.title isEqual:title])linkItem.title=title;
}
- (void)menuDidClose:(NSMenu*)menu {linkItem=nil;}
- (void)toggleGameMode:(id)sender {
    BOOL on=sender==gameCheck?gameCheck.state==NSControlStateValueOn:!gameCheck.state;
    if(!preview&&!macSetGameMode(on)){
        gameCheck.state=macGameMode();
        info.stringValue=@"无法保存游戏模式设置。";NSBeep();return;
    }
    gameCheck.state=on;
}
- (void)addGame:(id)sender {
    if(preview||locked||asleep)return;
    NSOpenPanel *picker=NSOpenPanel.openPanel;
    picker.title=@"指定游戏";
    picker.message=@"选择游戏本身的应用。开启游戏模式后，前台全屏和无边框全屏都会暂停穿屏。";
    picker.prompt=@"添加";
    picker.canChooseFiles=YES;picker.canChooseDirectories=NO;picker.allowsMultipleSelection=NO;
    picker.allowedContentTypes=@[UTTypeApplicationBundle];
    if([picker runModal]!=NSModalResponseOK||locked||asleep)return;
    if(!macEditGame((char*)picker.URL.path.UTF8String,1)){
        info.stringValue=@"无法添加游戏，请选择 .app 应用。";NSBeep();
    }
}
- (void)removeGame:(NSMenuItem*)sender {
    if(!preview&&!macEditGame((char*)[sender.representedObject UTF8String],0)){
        info.stringValue=@"无法从名单移除游戏。";NSBeep();
    }
}
- (NSMenu*)gamesMenu {
    NSMenu *list=[NSMenu new];list.autoenablesItems=NO;
    [list addItemWithTitle:@"添加游戏…" action:@selector(addGame:) keyEquivalent:@""].target=self;
    NSArray *paths=@[@"/Applications/Example.app"];
    if(!preview){
        char *raw=macGames();
        paths=[NSJSONSerialization JSONObjectWithData:[NSData dataWithBytes:raw length:strlen(raw)] options:0 error:nil];
        free(raw);
    }
    [list addItem:NSMenuItem.separatorItem];
    [list addItemWithTitle:paths.count?@"已指定的游戏":@"自动识别已知游戏，可手动补充" action:NULL keyEquivalent:@""].enabled=NO;
    for(NSString *path in paths){
        NSString *title=[@"移除 " stringByAppendingString:path.lastPathComponent.stringByDeletingPathExtension];
        NSMenuItem *entry=[list addItemWithTitle:title action:@selector(removeGame:) keyEquivalent:@""];
        entry.target=self;entry.representedObject=path;entry.toolTip=path;
    }
    return list;
}
- (void)manageGames:(NSButton*)sender {
    [[self gamesMenu] popUpMenuPositioningItem:nil atLocation:NSMakePoint(0,NSHeight(sender.bounds)) inView:sender];
}
- (void)menuNeedsUpdate:(NSMenu*)menu {
    [menu removeAllItems];
    menu.autoenablesItems=NO;
    NSMenuItem *(^add)(NSMenu*,NSString*,SEL)=^NSMenuItem*(NSMenu *parent,NSString *label,SEL action){
        NSMenuItem *entry=[parent addItemWithTitle:label action:action keyEquivalent:@""];
        entry.target=self;return entry;
    };
    if(linked)add(menu,deviceName.stringValue,NULL).enabled=NO;
    linkItem=add(menu,@"连接",NULL);linkItem.enabled=NO;
    [self updateLinkLabel];
    [menu addItem:NSMenuItem.separatorItem];
    add(menu,sharing?@"停止共享":@"开始共享",@selector(start:)).enabled=approve.hidden&&!locked&&!asleep;
    int mode=pauseModeForMenu();
    NSMenuItem *pause=add(menu,mode==1?@"恢复穿屏":mode==2?@"对方已暂停穿屏":@"暂停穿屏",@selector(pauseCrossing:));
    pause.tag=mode==0||mode==3;
    pause.enabled=mode!=2;
    pause.toolTip=mode==2?@"请在对方电脑恢复穿屏。":@"两台电脑各用自己的键鼠，保持连接和剪贴板设置。";
    NSString *title=!cancelClip.hidden?@"取消剪贴板请求":clip.state?@"双向剪贴板":@"开启双向剪贴板…";
    NSMenuItem *board=add(menu,title,@selector(quickClipboard:));
    board.enabled=linked&&clip.enabled;board.state=clip.state;
    board.toolTip=clipInfo.stringValue;
    NSMenuItem *wake=add(menu,@"允许对方唤醒本机",@selector(wakeMode:));
    wake.enabled=wakeCheck.enabled;wake.state=wakeCheck.state;
    wake.toolTip=wakeCheck.toolTip;
    NSMenuItem *login=add(menu,@"允许 Windows 控制锁屏界面",@selector(lockInputMode:));
    login.enabled=lockInputCheck.enabled;login.state=lockInputCheck.state;
    login.toolTip=lockInputCheck.toolTip;
    NSMenuItem *game=add(menu,@"游戏模式",@selector(toggleGameMode:));
    game.state=gameCheck.state;game.enabled=!locked&&!asleep;
    game.toolTip=gameCheck.toolTip;
    add(menu,@"指定游戏",NULL).submenu=[self gamesMenu];
    add(menu,@"本地增强",@selector(toggle:)).state=toggle.state;
    [menu addItem:NSMenuItem.separatorItem];
    char *raw=preview?strdup("{\"Choices\":[[\"\",\"自动（有线优先）\"]],\"Interface\":\"\",\"MiB\":16}"):menuOptions();
    NSDictionary *options=[NSJSONSerialization JSONObjectWithData:[NSData dataWithBytes:raw length:strlen(raw)] options:0 error:nil];
    free(raw);
    NSMenu *nets=[NSMenu new];nets.autoenablesItems=NO;
    add(menu,@"连接网卡",NULL).submenu=nets;
    for(NSArray *pair in options[@"Choices"]){
        NSMenuItem *n=add(nets,pair[1],@selector(pickInterface:));
        n.representedObject=pair[0];
        n.state=[pair[0] isEqual:options[@"Interface"]];
        n.enabled=!sending&&!remote&&approve.hidden;
    }
    NSMenu *files=[NSMenu new];files.autoenablesItems=NO;
    add(menu,@"剪贴板传输",NULL).submenu=files;
    NSMenuItem *folders=add(files,@"允许发送文件夹",@selector(pickLimit:));
    folders.state=[options[@"Folders"] boolValue];folders.tag=!folders.state;
    [files addItem:NSMenuItem.separatorItem];
    add(files,@"每批发送上限",NULL).enabled=NO;
    for(NSNumber *v in @[@4,@16,@64]){
        NSMenuItem *m=add(files,[NSString stringWithFormat:@"%@ MiB",v],@selector(pickLimit:));
        m.tag=v.integerValue;m.state=[v isEqual:options[@"MiB"]];
    }
    [menu addItem:NSMenuItem.separatorItem];
    add(menu,@"TwinFlow 设置…",@selector(show:)).keyEquivalent=@",";
    add(menu,@"检查更新…",@selector(checkForUpdate:));
    [menu addItem:NSMenuItem.separatorItem];
    NSMenuItem *quit=add(menu,@"退出 TwinFlow",@selector(terminate:));quit.target=NSApp;quit.keyEquivalent=@"q";
}
- (void)pauseCrossing:(NSMenuItem*)sender {
    if(!preview&&!macSetPause((int)sender.tag)){
        info.stringValue=@"无法更改穿屏设置。";NSBeep();
    }
}
- (void)quickClipboard:(id)sender {
    if(!linked||!clip.enabled)return;
    if(!clip.state&&cancelClip.hidden){
        NSAlert *alert=[NSAlert new];alert.messageText=@"开启双向剪贴板？";
        alert.informativeText=@"同步后，新复制的文字、截图和文件会发给对方，可能包含密码或私人资料。";
        [alert addButtonWithTitle:@"取消"];[alert addButtonWithTitle:@"开启"];
        if([alert runModal]!=NSAlertSecondButtonReturn||!linked||!clip.enabled||clip.state)return;
    }
    [self changeClipboard:clip];
}
- (void)pickInterface:(NSMenuItem*)sender {
    if(sending||remote||!approve.hidden||sender.state)return;
    if(!menuOption(0,(char*)[sender.representedObject UTF8String])){NSBeep();return;}
    if(sharing){[self start:nil];[self start:nil];}
    [self refreshConnection];
}
- (void)pickLimit:(NSMenuItem*)sender {
    if(sender.tag==1){
        NSAlert *a=[NSAlert new];a.messageText=@"允许发送文件夹？";
        a.informativeText=@"双向剪贴板开启时，复制的文件夹及其子目录和隐藏文件会自动发送给对方。";
        [a addButtonWithTitle:@"取消"];[a addButtonWithTitle:@"允许"];
        if([a runModal]!=NSAlertSecondButtonReturn)return;
    }
    if(!menuOption((int)sender.tag,NULL))NSBeep();
}
