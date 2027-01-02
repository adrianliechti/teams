//go:build darwin && cgo && teams_live

#import "window_darwin.h"

// In-process fixtures use real WKWebViews and delegate callbacks. Only the
// response and website data store differ from the production launcher.
@interface TestTeamsWindow : TeamsWindow
@property(copy) NSString *fixture;
@property(copy) NSString *network;
@property NSInteger loads;
@property(strong) WKWebView *other;
@end

@implementation TestTeamsWindow
- (void)showPopup {
    // A synthetic sign-in window must never take keyboard focus.
}

- (BOOL)canCheckResponseTime {
    // The fixture is hidden, but exercise the visible-window timeout.
    return YES;
}

- (void)loadHome:(NSURLRequest *)request {
    self.loads++;
    if (self.fixture) {
        [self.page loadSimulatedRequest:request responseHTMLString:self.fixture];
    } else {
        [super loadHome:request];
    }
}
@end

static TestTeamsWindow *test;
static NSString *const startup = @"<!doctype html><main role='main'>Ready</main>";

void testAttach(uintptr_t handle, const char *probe, const char *network) {
    NSWindow *window = (__bridge NSWindow *)(void *)handle;
    [window setFrameOrigin:NSMakePoint(-10000, 0)];
    test = [TestTeamsWindow new];
    test.fixture = startup;
    test.home = [NSURL URLWithString:@"https://teams.cloud.microsoft/"];
    test.store = WKWebsiteDataStore.nonPersistentDataStore;
    test.probeScript = @(probe);
    test.network = test.networkScript = @(network);
    [test attach:window];
}

static NSString *asJSON(id value) {
    NSData *data = [NSJSONSerialization dataWithJSONObject:value ?: NSNull.null
        options:NSJSONWritingFragmentsAllowed error:nil];
    return [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
}

char *testAction(const char *operation, const char *argument) {
    @autoreleasepool {
        NSString *op = @(operation), *arg = @(argument);
        __block NSString *answer;
        dispatch_semaphore_t done = dispatch_semaphore_create(0);
        void (^finish)(id) = ^(id result) {
            answer = asJSON(result);
            dispatch_semaphore_signal(done);
        };
        dispatch_async(dispatch_get_main_queue(), ^{
            if ([op isEqual:@"state"]) {
                NSMutableDictionary *state = [test.state mutableCopy] ?: [NSMutableDictionary dictionary];
                state[@"loads"] = @(test.loads);
                state[@"hidden"] = @(test.page.hidden);
                state[@"popup"] = @((BOOL)(test.popup != nil));
                state[@"shared"] = @((BOOL)(test.child && test.child.configuration.websiteDataStore == test.store));
                state[@"sheet"] = @((BOOL)(test.window.attachedSheet != nil));
                state[@"top"] = @(NSHeight(test.window.contentView.bounds) - NSHeight(test.page.frame));
                state[@"committed"] = @(test.committed);
                state[@"separate"] = @((BOOL)(test.page.configuration.websiteDataStore != test.chrome.configuration.websiteDataStore));
                finish(state);
                return;
            }
            if ([op isEqual:@"ui"] || [op isEqual:@"page"] || [op isEqual:@"client"] || [op isEqual:@"other"] || [op isEqual:@"popup"]) {
                WKWebView *view = [op isEqual:@"ui"] ? test.chrome : [op isEqual:@"other"] ? test.other : test.page;
                if ([op isEqual:@"popup"]) view = test.child;
                WKContentWorld *world = [op isEqual:@"client"] ? WKContentWorld.defaultClientWorld : WKContentWorld.pageWorld;
                if (!view) { finish(@"no view"); return; }
                [view evaluateJavaScript:arg inFrame:nil inContentWorld:world completionHandler:^(id value, NSError *error) {
                    finish(error ? [NSString stringWithFormat:@"error %ld", (long)error.code] : value);
                }];
                return;
            }
            if ([op isEqual:@"snapshot"]) {
                WKSnapshotConfiguration *cfg = [WKSnapshotConfiguration new];
                cfg.snapshotWidth = @(NSWidth(test.chrome.frame) / test.window.backingScaleFactor);
                [test.chrome takeSnapshotWithConfiguration:cfg completionHandler:^(NSImage *image, NSError *error) {
                    NSBitmapImageRep *bitmap = [NSBitmapImageRep imageRepWithData:image.TIFFRepresentation];
                    NSData *png = [bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
                    finish(@([png writeToFile:arg atomically:YES]));
                }];
                return;
            }
            if ([op isEqual:@"allowed"]) {
                finish(@([test allowed:[NSURL URLWithString:arg]]));
                return;
            }
            if ([op isEqual:@"user-close"]) {
                NSWindow *window = test.window;
                window.alphaValue = 0;
                [window orderFrontRegardless];
                BOOL handled = NO;
                if ([arg isEqual:@"button"]) {
                    [window performClose:nil];
                    handled = YES;
                } else {
                    // Direct the menu action at our offscreen window without
                    // activating the fixture or posting system-wide input.
                    NSMenuItem *item = nil;
                    for (NSMenuItem *parent in NSApp.mainMenu.itemArray) {
                        for (NSMenuItem *candidate in parent.submenu.itemArray) {
                            if (candidate.action == @selector(performClose:) &&
                                candidate.keyEquivalentModifierMask == NSEventModifierFlagCommand) item = candidate;
                        }
                    }
                    NSMenu *file = item.menu;
                    id target = item.target;
                    item.target = window;
                    NSEvent *key = [NSEvent keyEventWithType:NSEventTypeKeyDown location:NSZeroPoint
                        modifierFlags:NSEventModifierFlagCommand timestamp:0 windowNumber:window.windowNumber
                        context:nil characters:@"w" charactersIgnoringModifiers:@"w" isARepeat:NO keyCode:13];
                    handled = [file performKeyEquivalent:key];
                    item.target = target;
                }
                finish(@((BOOL)(handled && test.window == window && !window.visible && test.timer.valid)));
                [window orderOut:nil];
                return;
            }
            if ([op isEqual:@"test-store"] || [op isEqual:@"remove-test-store"]) {
                NSUUID *identifier = [[NSUUID alloc] initWithUUIDString:arg];
                if (![identifier.UUIDString hasPrefix:@"CAFE0000-0000-4000-A000-"]) {
                    finish(@NO);
                    return;
                }
                if ([op isEqual:@"remove-test-store"]) {
                    [WKWebsiteDataStore removeDataStoreForIdentifier:identifier completionHandler:^(NSError *error) {
                        finish(error ? error.localizedDescription : @YES);
                    }];
                    return;
                }
                test.store = [WKWebsiteDataStore dataStoreForIdentifier:identifier];
                [test.store.httpCookieStore setCookiePolicy:WKCookiePolicyAllow completionHandler:^{
                    finish(@(test.store.persistent));
                }];
                return;
            }
            if ([op isEqual:@"fixture"]) {
                test.fixture = arg;
                [test openTeams:NO];
            } else if ([op isEqual:@"redirect"]) {
                // Replace the document in the same tab, as Teams does when
                // it sends the whole page to sign-in. The argument is the
                // host and the document, separated by a newline.
                NSRange line = [arg rangeOfString:@"\n"];
                NSString *address = [NSString stringWithFormat:@"https://%@/", [arg substringToIndex:line.location]];
                [test.page loadSimulatedRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:address]]
                    responseHTMLString:[arg substringFromIndex:NSMaxRange(line)]];
            } else if ([op isEqual:@"other-store"]) {
                WKWebViewConfiguration *config = [WKWebViewConfiguration new];
                config.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
                test.other = [[WKWebView alloc] initWithFrame:NSMakeRect(0,0,640,480) configuration:config];
                [test.other loadSimulatedRequest:[NSURLRequest requestWithURL:test.home] responseHTMLString:startup];
            } else if ([op isEqual:@"home"]) {
                test.home = [NSURL URLWithString:arg];
            } else if ([op isEqual:@"microsoft"]) {
                test.fixture = nil;
                test.home = [NSURL URLWithString:@"https://teams.cloud.microsoft/"];
                test.networkScript = test.network;
                [test openTeams:NO];
            } else if ([op isEqual:@"command"]) {
                [test command:arg];
            } else if ([op isEqual:@"network"]) {
                [test networkChanged:arg.boolValue];
            } else if ([op isEqual:@"check"]) {
                [test check];
            } else if ([op isEqual:@"stuck"]) {
                test.generation++;
                test.pendingSince = NSProcessInfo.processInfo.systemUptime - 25;
                [test check];
            } else if ([op isEqual:@"timer"]) {
                test.timer.fireDate = arg.boolValue ? [NSDate dateWithTimeIntervalSinceNow:3] : NSDate.distantFuture;
            } else if ([op isEqual:@"error"]) {
                [test observe:EventError value:arg number:0];
            } else if ([op isEqual:@"answer"]) {
                NSWindow *sheet = test.window.attachedSheet;
                if (sheet) [test.window endSheet:sheet returnCode:arg.boolValue ? NSAlertSecondButtonReturn : NSAlertFirstButtonReturn];
            } else if ([op isEqual:@"fake-net"]) {
                test.networkScript = [arg stringByAppendingString:test.network];
            } else if ([op isEqual:@"size"]) {
                [test.window setContentSize:NSMakeSize(arg.intValue, 630)];
            } else if ([op isEqual:@"theme"]) {
                test.window.appearance = [NSAppearance appearanceNamed:arg.boolValue ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua];
            }
            finish(@YES);
        });
        if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 8 * NSEC_PER_SEC)) != 0)
            return strdup("timeout");
        return strdup(answer.UTF8String ?: "null");
    }
}
