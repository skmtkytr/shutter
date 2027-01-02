//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import "_cgo_export.h"

@interface ShutterMenu : NSObject {
    NSString *directory;
    NSStatusItem *item;
    NSPopover *panel;
    NSTextField *state, *counts, *reason, *history, *notice, *overall;
    NSTextField *filename, *step, *amount, *percent, *speed, *eta, *position;
    NSView *summary, *current;
    NSProgressIndicator *bar, *phaseBar;
    NSButton *start, *quit;
    BOOL refreshing, importing;
}
@end

@implementation ShutterMenu
- (NSTextField *)label:(NSRect)frame size:(CGFloat)size in:(NSView *)parent {
    NSTextField *field = [NSTextField wrappingLabelWithString:@""];
    field.frame = frame;
    field.font = [NSFont systemFontOfSize:size];
    field.lineBreakMode = NSLineBreakByTruncatingTail;
    [parent addSubview:field];
    return field;
}

- (NSButton *)button:(NSString *)title tag:(NSInteger)tag frame:(NSRect)frame in:(NSView *)parent {
    NSButton *button = [NSButton buttonWithTitle:title target:self action:@selector(performAction:)];
    button.frame = frame;
    button.tag = tag;
    [parent addSubview:button];
    return button;
}

- (NSView *)section:(NSRect)frame {
    NSView *view = [[[NSView alloc] initWithFrame:frame] autorelease];
    [panel.contentViewController.view addSubview:view];
    return view;
}

- (NSProgressIndicator *)meter:(NSView *)parent y:(CGFloat)y {
    NSProgressIndicator *meter = [[[NSProgressIndicator alloc] initWithFrame:NSMakeRect(20,y,360,16)] autorelease];
    meter.indeterminate = NO;
    [parent addSubview:meter];
    return meter;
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
    controller.view = [[[NSView alloc] initWithFrame:NSMakeRect(0,0,400,302)] autorelease];
    panel.contentViewController = controller;
    panel.contentSize = controller.view.frame.size;

    summary = [self section: NSMakeRect(0,204,400,98)];
    summary.autoresizingMask = NSViewMinYMargin;
    NSTextField *title = [self label:NSMakeRect(20,55,90,24) size:17 in:summary];
    title.stringValue = @"Shutter";
    title.font = [NSFont boldSystemFontOfSize:17];
    state = [self label:NSMakeRect(111,55,180,23) size:14 in:summary];
    state.font = [NSFont boldSystemFontOfSize:14];
    state.stringValue = @"読み込み中";
    quit = [self button:@"終了" tag:3 frame:NSMakeRect(314,51,72,32) in:summary];
    counts = [self label:NSMakeRect(20,26,190,21) size:13 in:summary];
    overall = [self label:NSMakeRect(210,26,170,21) size:12 in:summary];
    overall.alignment = NSTextAlignmentRight;
    overall.textColor = NSColor.secondaryLabelColor;
    bar = [self meter:summary y:6];

    current = [self section:NSMakeRect(0,204,400,122)];
    current.hidden = YES;
    position = [self label:NSMakeRect(20,88,116,20) size:13 in:current];
    position.textColor = NSColor.secondaryLabelColor;
    filename = [self label:NSMakeRect(137,88,243,20) size:13 in:current];
    filename.lineBreakMode = NSLineBreakByTruncatingMiddle;
    filename.alignment = NSTextAlignmentRight;
    step = [self label:NSMakeRect(20,56,132,24) size:15 in:current];
    step.font = [NSFont boldSystemFontOfSize:15];
    amount = [self label:NSMakeRect(152,56,170,22) size:13 in:current];
    amount.alignment = NSTextAlignmentRight;
    percent = [self label:NSMakeRect(323,56,57,24) size:15 in:current];
    percent.font = [NSFont boldSystemFontOfSize:15];
    percent.alignment = NSTextAlignmentRight;
    percent.textColor = NSColor.controlAccentColor;
    phaseBar = [self meter:current y:36];
    speed = [self label:NSMakeRect(20,10,118,20) size:13 in:current];
    eta = [self label:NSMakeRect(140,10,240,20) size:13 in:current];
    eta.alignment = NSTextAlignmentRight;
    for (NSTextField *field in @[position,counts,overall,amount,speed,eta]) {
        field.font = [NSFont monospacedDigitSystemFontOfSize:field.font.pointSize weight:NSFontWeightRegular];
    }

    NSView *body = controller.view;
    reason = [self label:NSMakeRect(20,162,360,38) size:13 in:body];
    reason.maximumNumberOfLines = 2;
    reason.lineBreakMode = NSLineBreakByWordWrapping;
    NSTextField *caption = [self label:NSMakeRect(20,139,360,18) size:12 in:body];
    caption.stringValue = @"前回の取り込み";
    caption.textColor = NSColor.secondaryLabelColor;
    history = [self label:NSMakeRect(20,117,360,21) size:13 in:body];
    notice = [self label:NSMakeRect(20,82,360,34) size:12 in:body];
    start = [self button:@"今すぐ取り込む" tag:0 frame:NSMakeRect(14,46,372,36) in:body];
    [self button:@"写真フォルダを開く" tag:1 frame:NSMakeRect(14,10,184,34) in:body];
    [self button:@"動画フォルダを開く" tag:2 frame:NSMakeRect(202,10,184,34) in:body];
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
                counts.stringValue = [NSString stringWithFormat:@"完了 %@ / %@ 件　新規 %@ 件",
                    snapshot[@"Done"], snapshot[@"Total"], snapshot[@"Copied"]];
                bar.indeterminate = active && !total;
                if (bar.indeterminate) {
                    [bar startAnimation:nil];
                } else {
                    [bar stopAnimation:nil];
                    bar.maxValue = MAX(total,1);
                    bar.doubleValue = [snapshot[@"Done"] doubleValue];
                }
                NSDictionary *view = snapshot[@"Display"];
                overall.stringValue = view[@"Overall"];
                if ([phase isEqual:@"確認中"]) counts.stringValue = [NSString stringWithFormat:@"確認 %@ / %@ 件", snapshot[@"Done"], snapshot[@"Total"]];
                BOOL expanded = [view[@"Name"] length] > 0;
                if (current.hidden == expanded) {
                    current.hidden = !expanded;
                    panel.contentSize = NSMakeSize(400, expanded ? 424 : 302);
                }
                if (expanded) {
                    position.stringValue = view[@"Index"];
                    filename.stringValue = filename.toolTip = view[@"Name"];
                    step.stringValue = snapshot[@"Phase"];
                    amount.stringValue = view[@"Amount"];
                    percent.stringValue = view[@"Percent"];
                    speed.stringValue = view[@"Speed"];
                    eta.stringValue = view[@"ETA"];
                    double size = [snapshot[@"PhaseTotal"] doubleValue];
                    phaseBar.indeterminate = size <= 0;
                    if (phaseBar.indeterminate) {
                        [phaseBar startAnimation:nil];
                    } else {
                        [phaseBar stopAnimation:nil];
                        phaseBar.maxValue = size;
                        phaseBar.doubleValue = [snapshot[@"PhaseDone"] doubleValue];
                    }
                } else if (active && [snapshot[@"Phase"] length]) {
                    state.stringValue = snapshot[@"Phase"];
                }
                NSString *detail = snapshot[@"Reason"];
                if (!detail.length && expanded) {
                    NSString *estimate = view[@"Remaining"];
                    if (!estimate.length) estimate = @"全体の残り時間を計測中";
                    detail = [estimate stringByAppendingString:@"\n完了までカードを抜かないでください。"];
                }
                if (!detail.length && active) detail = [phase isEqual:@"確認中"] ? @"機種と撮影日を確認しています。" : @"保存済みのファイルも照合しています。\n完了するまでカードを抜かないでください。";
                NSInteger cached = [snapshot[@"Cached"] integerValue];
                if (cached && !expanded && ![phase isEqual:@"保留"]) {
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
