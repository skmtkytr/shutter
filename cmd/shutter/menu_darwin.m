//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import "_cgo_export.h"

@interface ShutterMenu : NSObject {
    NSString *directory;
    NSStatusItem *item;
    NSPopover *panel;
    NSTextField *state, *counts, *reason, *history, *notice;
    NSProgressIndicator *bar;
    NSButton *start, *quit;
    BOOL refreshing, importing;
}
@end

@implementation ShutterMenu
- (NSTextField *)label:(NSRect)frame size:(CGFloat)size {
    NSTextField *field = [NSTextField wrappingLabelWithString:@""];
    field.frame = frame;
    field.font = [NSFont systemFontOfSize:size];
    field.lineBreakMode = NSLineBreakByTruncatingTail;
    [panel.contentViewController.view addSubview:field];
    return field;
}

- (NSButton *)button:(NSString *)title tag:(NSInteger)tag frame:(NSRect)frame {
    NSButton *button = [NSButton buttonWithTitle:title target:self action:@selector(performAction:)];
    button.frame = frame;
    button.tag = tag;
    [panel.contentViewController.view addSubview:button];
    return button;
}

- (void)setup:(const char *)path {
    directory = [[NSString alloc] initWithUTF8String:path];
    item = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength] retain];
    if (@available(macOS 11.0, *)) {
        item.button.image = [NSImage imageWithSystemSymbolName:@"camera.fill" accessibilityDescription:@"取り込み状況"];
    }
    if (!item.button.image) item.button.title = @"📷";
    item.button.image.template = YES;
    item.button.toolTip = @"shutter 取り込み状況";
    item.button.target = self;
    item.button.action = @selector(toggle:);

    panel = [NSPopover new];
    panel.behavior = NSPopoverBehaviorTransient;
    NSViewController *controller = [[[NSViewController alloc] init] autorelease];
    controller.view = [[[NSView alloc] initWithFrame:NSMakeRect(0,0,360,306)] autorelease];
    panel.contentViewController = controller;
    panel.contentSize = controller.view.frame.size;
    NSTextField *title = [self label:NSMakeRect(20,263,90,24) size:17];
    title.stringValue = @"Shutter";
    title.font = [NSFont boldSystemFontOfSize:17];
    state = [self label:NSMakeRect(112,262,150,23) size:15];
    state.font = [NSFont boldSystemFontOfSize:15];
    state.stringValue = @"読み込み中";
    quit = [self button:@"終了" tag:3 frame:NSMakeRect(274,258,72,32)];
    counts = [self label:NSMakeRect(20,231,320,20) size:14];
    bar = [[NSProgressIndicator alloc] initWithFrame:NSMakeRect(20,210,320,16)];
    bar.indeterminate = NO;
    [panel.contentViewController.view addSubview:bar];
    reason = [self label:NSMakeRect(20,168,320,38) size:13];
    reason.maximumNumberOfLines = 2;
    reason.lineBreakMode = NSLineBreakByWordWrapping;
    [self label:NSMakeRect(20,147,320,18) size:12].stringValue = @"前回の取り込み履歴";
    history = [self label:NSMakeRect(20,124,320,21) size:13];
    notice = [self label:NSMakeRect(20,90,320,34) size:12];
    start = [self button:@"今すぐ取り込む" tag:0 frame:NSMakeRect(14,49,332,36)];
    [self button:@"写真フォルダを開く" tag:1 frame:NSMakeRect(14,12,164,34)];
    [self button:@"動画フォルダを開く" tag:2 frame:NSMakeRect(182,12,164,34)];
    [NSTimer scheduledTimerWithTimeInterval:0.5 target:self selector:@selector(refresh:) userInfo:nil repeats:YES];
}

- (void)toggle:(id)sender {
    if (panel.shown) {
        [panel performClose:sender];
        return;
    }
    [panel showRelativeToRect:item.button.bounds ofView:item.button preferredEdge:NSRectEdgeMinY];
    [self refresh:nil];
}

- (void)refresh:(id)sender {
    if (refreshing || !panel.shown) return;
    refreshing = YES;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY,0), ^{
        @autoreleasepool {
            char *json = shutterSnapshot((char *)directory.UTF8String);
            NSData *data = [NSData dataWithBytesNoCopy:json length:strlen(json) freeWhenDone:YES];
            NSDictionary *snapshot = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
            dispatch_async(dispatch_get_main_queue(), ^{
                refreshing = NO;
                NSString *phase = snapshot[@"State"];
                BOOL active = [phase isEqual:@"確認中"] || [phase isEqual:@"転送中"];
                NSInteger total = [snapshot[@"Total"] integerValue];
                state.stringValue = phase;
                state.textColor = active ? NSColor.controlAccentColor : ([phase isEqual:@"完了"] ? NSColor.systemGreenColor : ([phase isEqual:@"保留"] ? NSColor.systemOrangeColor : NSColor.secondaryLabelColor));
                counts.stringValue = [NSString stringWithFormat:@"%@ / %@ 件　新規 %@ 件",
                    snapshot[@"Done"], snapshot[@"Total"], snapshot[@"Copied"]];
                bar.indeterminate = active && !total;
                if (bar.indeterminate) {
                    [bar startAnimation:nil];
                } else {
                    [bar stopAnimation:nil];
                    bar.maxValue = MAX(total,1);
                    bar.doubleValue = [snapshot[@"Done"] doubleValue];
                }
                NSString *detail = snapshot[@"Reason"];
                if (!detail.length && active) detail = [phase isEqual:@"確認中"] ? @"機種と撮影日を確認しています。" : @"保存済みのファイルも照合しています。\n完了するまでカードを抜かないでください。";
                NSInteger cached = [snapshot[@"Cached"] integerValue];
                if (cached && ![phase isEqual:@"保留"]) {
                    detail = [NSString stringWithFormat:@"照合済み %ld 件は再読み込みを省略しました。%@", (long)cached,
                              active ? @"\n完了するまでカードを抜かないでください。" : @""];
                }
                reason.textColor = [phase isEqual:@"保留"] ? NSColor.systemOrangeColor : NSColor.secondaryLabelColor;
                reason.stringValue = reason.toolTip = detail;
                history.stringValue = snapshot[@"History"];
                start.enabled = !importing && !active;
                if (active && [notice.stringValue isEqual:@"SD カードを確認中…"]) notice.stringValue = @"";
            });
        }
    });
}

- (void)performAction:(NSButton *)sender {
    int action = (int)sender.tag;
    if (action == 3) {
        [NSApp terminate:nil];
        return;
    }
    if (action == 0) {
        if (importing) return;
        importing = YES;
        quit.enabled = NO;
    }
    sender.enabled = NO;
    notice.stringValue = action == 0 ? @"SD カードを確認中…" : @"フォルダを確認中…";
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0), ^{
        @autoreleasepool {
            char *result = shutterAction((char *)directory.UTF8String, action);
            NSString *message = [NSString stringWithUTF8String:result];
            free(result);
            dispatch_async(dispatch_get_main_queue(), ^{
                notice.stringValue = notice.toolTip = message ?: @"操作に失敗しました";
                if (action == 0) {
                    importing = NO;
                    quit.enabled = YES;
                } else {
                    sender.enabled = YES;
                }
                [self refresh:nil];
            });
        }
    });
}
@end

void shutterMenu(const char *dir) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        ShutterMenu *menu = [ShutterMenu new];
        [menu setup:dir];
        [NSApp run];
    }
}
