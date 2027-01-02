//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import "_cgo_export.h"

@interface ShutterMenu : NSObject {
    NSString *directory;
    NSStatusItem *item;
    NSPopover *panel;
    NSTextField *state, *counts, *reason, *history, *notice, *overall;
    NSTextField *uploadState, *uploadCounts, *uploadSize;
    NSTextField *filename, *step, *amount, *percent, *speed, *eta, *position;
    NSView *summary, *current;
    NSProgressIndicator *bar, *phaseBar, *uploadBar;
    NSButton *start, *quit, *send;
    BOOL refreshing, importing, uploading;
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
    controller.view = [[[NSView alloc] initWithFrame:NSMakeRect(0,0,400,372)] autorelease];
    panel.contentViewController = controller;
    panel.contentSize = controller.view.frame.size;

    summary = [self section:NSMakeRect(0,204,400,168)];
    summary.autoresizingMask = NSViewMinYMargin;
    NSTextField *title = [self label:NSMakeRect(20,129,180,24) size:17 in:summary];
    title.stringValue = @"Shutter";
    title.font = [NSFont boldSystemFontOfSize:17];
    quit = [self button:@"終了" tag:3 frame:NSMakeRect(314,126,72,32) in:summary];

    state = [self label:NSMakeRect(20,102,360,21) size:14 in:summary];
    state.stringValue = @"読み込み中";
    counts = [self label:NSMakeRect(20,82,197,19) size:12 in:summary];
    overall = [self label:NSMakeRect(217,82,163,19) size:12 in:summary];
    bar = [self meter:summary y:65];

    uploadState = [self label:NSMakeRect(20,42,260,21) size:14 in:summary];
    uploadCounts = [self label:NSMakeRect(20,22,197,19) size:12 in:summary];
    uploadSize = [self label:NSMakeRect(217,22,163,19) size:12 in:summary];
    uploadBar = [self meter:summary y:5];
    for (NSTextField *label in @[state, uploadState]) {
        label.font = [NSFont boldSystemFontOfSize:14];
    }
    for (NSTextField *label in @[overall, uploadSize]) {
        label.alignment = NSTextAlignmentRight;
        label.textColor = NSColor.secondaryLabelColor;
    }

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
    for (NSTextField *field in @[position,counts,overall,uploadCounts,uploadSize,amount,speed,eta]) {
        field.font = [NSFont monospacedDigitSystemFontOfSize:field.font.pointSize weight:NSFontWeightRegular];
    }

    NSView *body = controller.view;
    reason = [self label:NSMakeRect(20,162,360,38) size:13 in:body];
    reason.maximumNumberOfLines = 2;
    reason.lineBreakMode = NSLineBreakByWordWrapping;
    NSTextField *caption = [self label:NSMakeRect(20,139,360,18) size:12 in:body];
    caption.stringValue = @"前回の NAS 保存";
    caption.textColor = NSColor.secondaryLabelColor;
    history = [self label:NSMakeRect(20,117,360,21) size:13 in:body];
    notice = [self label:NSMakeRect(20,82,360,34) size:12 in:body];
    start = [self button:@"SD から取り込む" tag:0 frame:NSMakeRect(14,46,184,36) in:body];
    send = [self button:@"NAS に送る" tag:4 frame:NSMakeRect(202,46,184,36) in:body];
    send.enabled = NO;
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

- (void)renderJob:(NSDictionary *)job card:(BOOL)card active:(BOOL)active {
    NSTextField *label = card ? state : uploadState;
    NSString *status = job[@"State"];
    label.stringValue = [NSString stringWithFormat:@"%@　%@", card ? @"SD カード" : @"Mac → NAS", status];
    label.toolTip = job[@"Reason"];
    BOOL done = [status isEqual:@"完了"] || [status isEqual:@"取り出し済み"] || [status isEqual:@"Mac に保存済み"];
    label.textColor = active ? NSColor.controlAccentColor : (done ? NSColor.systemGreenColor :
        ([status isEqual:@"保留"] ? NSColor.systemOrangeColor : NSColor.labelColor));
    (card ? counts : uploadCounts).stringValue = job[@"Counts"];
    (card ? overall : uploadSize).stringValue = job[@"Overall"];
    NSProgressIndicator *meter = card ? bar : uploadBar;
    NSInteger total = [job[@"Total"] integerValue];
    meter.indeterminate = active && !total;
    if (meter.indeterminate) {
        [meter startAnimation:nil];
    } else {
        [meter stopAnimation:nil];
        meter.maxValue = MAX(total,1);
        meter.doubleValue = [job[@"Done"] doubleValue];
    }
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
                BOOL active = [snapshot[@"CardBusy"] boolValue];
                BOOL sending = [snapshot[@"NASBusy"] boolValue];
                [self renderJob:snapshot[@"Card"] card:YES active:active];
                [self renderJob:snapshot[@"NAS"] card:NO active:sending];
                NSDictionary *view = snapshot[@"Display"];
                BOOL expanded = [view[@"Name"] length] > 0;
                if (current.hidden == expanded) {
                    current.hidden = !expanded;
                    panel.contentSize = NSMakeSize(400, expanded ? 494 : 372);
                }
                if (expanded) {
                    position.stringValue = view[@"Index"];
                    filename.stringValue = filename.toolTip = view[@"Name"];
                    step.stringValue = [NSString stringWithFormat:@"%@ · %@", snapshot[@"Focus"], snapshot[@"Phase"]];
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
                }
                BOOL held = [snapshot[@"Card"][@"State"] isEqual:@"保留"] || [snapshot[@"NAS"][@"State"] isEqual:@"保留"];
                reason.textColor = held ? NSColor.systemOrangeColor : NSColor.secondaryLabelColor;
                reason.stringValue = reason.toolTip = snapshot[@"Detail"];
                send.enabled = !uploading && !sending && [snapshot[@"Pending"] boolValue];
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
    } else if (action == 4) {
        if (uploading) return;
        uploading = YES;
        quit.enabled = NO;
    }
    sender.enabled = NO;
    notice.stringValue = action == 0 ? @"SD カードを確認中…" : (action == 4 ? @"" : @"フォルダを確認中…");
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0), ^{
        @autoreleasepool {
            char *result = shutterAction((char *)directory.UTF8String, action);
            NSString *message = [NSString stringWithUTF8String:result];
            free(result);
            dispatch_async(dispatch_get_main_queue(), ^{
                notice.stringValue = notice.toolTip = message ?: @"操作に失敗しました";
                if (action == 0) {
                    importing = NO;
                    quit.enabled = !uploading;
                } else if (action == 4) {
                    uploading = NO;
                    quit.enabled = !importing;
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
