//go:build flow

#import <Cocoa/Cocoa.h>
#import "flow.h"

int gameFrontPID(void) {
    NSRunningApplication *front=NSWorkspace.sharedWorkspace.frontmostApplication;
    return front && !front.isTerminated && front.processIdentifier!=getpid() ? front.processIdentifier : 0;
}

// Inspect local application metadata only when the foreground app changes.
char *gameBundlePath(int pid, int *category) {
    if(pid<=0)return NULL;
    @autoreleasepool {
        NSURL *url=[NSRunningApplication runningApplicationWithProcessIdentifier:pid].bundleURL;
        if(!url.isFileURL || !url.path.length)return NULL;
        NSDictionary *info=CFBridgingRelease(CFBundleCopyInfoDictionaryForURL((__bridge CFURLRef)url));
        NSString *kind=info[@"LSApplicationCategoryType"];
        if([kind isKindOfClass:NSString.class] && [kind hasPrefix:@"public.app-category."] &&
           ([kind isEqual:@"public.app-category.games"] || [kind hasSuffix:@"-games"])) *category=1;
        return strdup(url.path.UTF8String);
    }
}

// Test visible window geometry, including borderless windows on a secondary
// display. No window titles, screenshots, or screen-recording permission.
int gameWindowCoversScreen(int pid) {
    @autoreleasepool {
        NSArray *windows=CFBridgingRelease(CGWindowListCopyWindowInfo(
            kCGWindowListOptionOnScreenOnly|kCGWindowListExcludeDesktopElements,kCGNullWindowID));
        CGDirectDisplayID displays[32];
        uint32_t count=0;
        if(CGGetActiveDisplayList(32,displays,&count)!=kCGErrorSuccess)return 0;
        for(NSDictionary *w in windows) {
            // Some games put their fullscreen surface above normal windows.
            if([w[(__bridge NSString*)kCGWindowOwnerPID] intValue]!=pid ||
               [w[(__bridge NSString*)kCGWindowLayer] intValue]<0 ||
               [w[(__bridge NSString*)kCGWindowAlpha] doubleValue]<=0)continue;
            CGRect rect;
            NSDictionary *bounds=w[(__bridge NSString*)kCGWindowBounds];
            if(!bounds || !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)bounds,&rect))continue;
            for(uint32_t i=0;i<count;i++){
                CGRect display=CGDisplayBounds(displays[i]);
                if(!CGRectIsEmpty(display) && CGRectContainsRect(rect,CGRectInset(display,2,2)))return 1;
            }
        }
        return 0;
    }
}
