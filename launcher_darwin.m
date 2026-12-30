#import "window_darwin.h"

static TeamsWindow *launcher;
static NSString *const manualKey = @"ManualReconnectOnly";
static NSString *const skipNoticeKey = @"LeaveDefenderPreferenceUnchanged";
static NSString *const profileID = @"1A0C36A1-FF71-4B53-834D-A9CCD49899AF";

static NSString *AgentName(void) {
    // The stock WKWebView UA lacks the version markers used by Teams for
    // Web's browser check. Keep WebKit's own UA and identify this wrapper.
    NSString *version = [[NSBundle bundleWithPath:@"/Applications/Safari.app"]
        objectForInfoDictionaryKey:@"CFBundleShortVersionString"];
    if (!version.length) {
        NSOperatingSystemVersion os = NSProcessInfo.processInfo.operatingSystemVersion;
        version = [NSString stringWithFormat:@"%ld.%ld", (long)os.majorVersion, (long)os.minorVersion];
    }
    return [NSString stringWithFormat:@"Version/%@ Safari/605.1.15 TeamsLauncher/1.0", version];
}

@implementation TeamsWindow

- (void)attach:(NSWindow *)window {
    self.window = window;
    self.chrome = (WKWebView *)window.contentView;
    self.federation = [NSMutableSet set];

    // go-shell reserves Command-W for tabbed apps. Teams has a single
    // page, so use the standard shortcut on AppKit's Close Window item.
    for (NSMenuItem *group in NSApp.mainMenu.itemArray) {
        for (NSMenuItem *item in group.submenu.itemArray) {
            if (item.action == @selector(performClose:) && [item.keyEquivalent isEqual:@"W"]) {
                item.keyEquivalent = @"w";
            }
        }
    }

    NSView *container = [[NSView alloc] initWithFrame:self.chrome.frame];
    window.contentView = container;
    self.chrome.frame = container.bounds;
    self.chrome.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    [container addSubview:self.chrome];
    [self.chrome.configuration.userContentController addScriptMessageHandler:self name:@"launcher"];
    NSNotificationCenter *nc = NSNotificationCenter.defaultCenter;
    [nc addObserver:self selector:@selector(shutdown:) name:NSWindowWillCloseNotification object:window];
    [nc addObserver:self selector:@selector(activated:) name:NSWindowDidBecomeKeyNotification object:window];
}

- (void)start {
    [self observe:EventManual value:nil number:[NSUserDefaults.standardUserDefaults boolForKey:manualKey]];
    __weak TeamsWindow *owner = self;
    self.path = nw_path_monitor_create();
    nw_path_monitor_set_queue(self.path, dispatch_get_main_queue());
    nw_path_monitor_set_update_handler(self.path, ^(nw_path_t path) {
        if (owner.window) [owner networkChanged:nw_path_get_status(path) == nw_path_status_satisfied];
    });
    nw_path_monitor_start(self.path);
    self.timer = [NSTimer scheduledTimerWithTimeInterval:3 repeats:YES block:^(NSTimer *timer) {
        [owner check];
    }];
    self.timer.tolerance = 0.4;
    // Every main view and popup shares this store. Let WebKit enforce
    // origin and SameSite rules across first-party redirects and embeds.
    [self.store.httpCookieStore setCookiePolicy:WKCookiePolicyAllow completionHandler:^{
        if (!self.window) return;
        if ([NSProcessInfo.processInfo.arguments containsObject:@"--reset-session"]) {
            [self clearData:YES];
        } else {
            [self openTeams:NO];
        }
    }];
}

- (void)shutdown:(NSNotification *)note {
    teamsLog(LogStop, NULL);
    [self.timer invalidate];
    if (self.path) nw_path_monitor_cancel(self.path);
    [self retirePage];
    [NSNotificationCenter.defaultCenter removeObserver:self];
    [self.chrome.configuration.userContentController removeScriptMessageHandlerForName:@"launcher"];
    self.window = nil;
    launcher = nil;
}

- (void)activated:(NSNotification *)note {
    [self check];
}

- (void)networkChanged:(BOOL)online {
    // A path update can report the same connectivity many times a minute.
    // Restarting the grace period on every update can prevent recovery.
    BOOL offline = !online;
    if (self.offline == offline) return;
    self.offline = offline;
    [self refreshNetwork];
}

- (void)refreshNetwork {
    if (!self.timer) return;
    self.generation++;
    self.pendingSince = self.firstProbeError = 0;
    [self observe:EventNetwork value:nil number:!self.offline];
    if (!self.offline && self.waitingForNetwork && !self.cleaning) {
        [self openTeams:[self.state[@"retried"] boolValue]];
    } else {
        [self check];
    }
}

- (void)retirePage {
    self.generation++;
    self.pendingSince = self.firstProbeError = self.navigatingSince = 0;
    self.provisional = nil;
    self.committed = NO;
    self.mainHost = self.stoppedHost = nil;
    [self closePopup];
    self.page.navigationDelegate = nil;
    self.page.UIDelegate = nil;
    [self.page stopLoading];
    [self.page removeFromSuperview];
    self.page = nil;
}

- (void)openTeams:(BOOL)retry {
    if (!self.window || self.cleaning) return;
    [self retirePage];
    self.paused = NO;
    self.waitingForNetwork = self.offline;
    [self observe:EventStart value:nil number:retry];
    if (self.offline) return;

    WKWebViewConfiguration *cfg = [WKWebViewConfiguration new];
    cfg.websiteDataStore = self.store;
    cfg.applicationNameForUserAgent = AgentName();
    [cfg.userContentController addUserScript:[[WKUserScript alloc] initWithSource:self.probeScript
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:YES
        inContentWorld:WKContentWorld.defaultClientWorld]];
    [cfg.userContentController addUserScript:[[WKUserScript alloc] initWithSource:self.networkScript
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:YES]];

    WKWebView *view = [[WKWebView alloc] initWithFrame:self.window.contentView.bounds configuration:cfg];
    self.page = view;
    view.navigationDelegate = self;
    view.UIDelegate = self;
    view.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    view.hidden = YES;
    [self.window.contentView addSubview:view];

    // Start at the canonical Teams entry point. Never replay a stale OAuth
    // callback, sign-in form POST, or tenant-specific MCAS URL.
    NSURLRequest *request = [NSURLRequest requestWithURL:self.home
        cachePolicy:retry ? NSURLRequestReloadIgnoringLocalCacheData : NSURLRequestUseProtocolCachePolicy
        timeoutInterval:60];
    [self loadHome:request];
}

- (void)loadHome:(NSURLRequest *)request {
    [self.page loadRequest:request];
}

- (void)clearData:(BOOL)all {
    if (self.cleaning) return;
    self.cleaning = YES;
    [self retirePage];
    [self observe:EventError value:@"cleaning" number:0];
    NSSet *types = all ? WKWebsiteDataStore.allWebsiteDataTypes :
        [NSSet setWithObjects:WKWebsiteDataTypeDiskCache, WKWebsiteDataTypeMemoryCache,
         WKWebsiteDataTypeFetchCache, WKWebsiteDataTypeServiceWorkerRegistrations, nil];
    if (all) [self.federation removeAllObjects];
    [self.store removeDataOfTypes:types modifiedSince:NSDate.distantPast completionHandler:^{
        self.cleaning = NO;
        [self openTeams:YES];
    }];
}

- (void)observe:(int)event value:(NSString *)value number:(NSInteger)number {
    char *bytes = teamsObserve(event, (char *)value.UTF8String, (int)number);
    if (!bytes) return;
    NSData *data = [NSData dataWithBytesNoCopy:bytes length:strlen(bytes) freeWhenDone:YES];
    NSMutableDictionary *next = [NSJSONSerialization JSONObjectWithData:data options:NSJSONReadingMutableContainers error:nil];
    if (!next) return;
    if ([next[@"auto"] boolValue]) {
        [self openTeams:YES];
        return;
    }

    NSString *status = next[@"status"];
    if ([status isEqual:@"loop"] && !self.paused) {
        self.paused = YES;
        [self.page stopLoading];
    }
    if ([status isEqual:@"untrusted"] && self.stoppedHost) next[@"stoppedHost"] = self.stoppedHost;
    BOOL card = !self.committed || self.paused ||
        [@[@"crashed", @"loop", @"load-failed", @"cleaning", @"unsupported"] containsObject:status];
    BOOL notice = !card && ![@[@"running", @"opening", @"signing-in", @"notice"] containsObject:status];
    next[@"layout"] = card ? @"card" : notice ? @"banner" : @"compact";
    if ([self.state isEqual:next]) return;
    // Keep a failed session visible even when the window is behind other apps.
    if (![self.state[@"status"] isEqual:status]) {
        BOOL attention = ![@[@"opening", @"cleaning", @"running"] containsObject:status];
        NSApp.dockTile.badgeLabel = attention ? @"!" : nil;
    }
    self.state = next;

    WKWebView *page = self.page;
    BOOL focusPage = page.hidden && !card;
    if (!card) {
        NSRect frame = self.window.contentView.bounds;
        frame.size.height -= notice ? 104 : 42;
        page.frame = frame;
    }
    page.hidden = card;
    if (focusPage) [self.window makeFirstResponder:page];
    [self.chrome callAsyncJavaScript:@"window.render(view)" arguments:@{@"view":next}
        inFrame:nil inContentWorld:WKContentWorld.pageWorld completionHandler:nil];
}

- (BOOL)protectedActivity {
    return self.popup || self.window.attachedSheet ||
        self.page.cameraCaptureState != WKMediaCaptureStateNone ||
        self.page.microphoneCaptureState != WKMediaCaptureStateNone;
}

- (BOOL)canCheckResponseTime {
    return (self.window.occlusionState & NSWindowOcclusionStateVisible) &&
        !self.window.miniaturized && !self.window.attachedSheet;
}

// At most one poll is outstanding per document. Ignore late results from a
// previous navigation, a retired web view, or the network before sleep.
- (void)check {
    if (!self.page || self.cleaning || self.paused || self.offline) return;
    NSTimeInterval now = NSProcessInfo.processInfo.systemUptime;
    if (self.provisional) {
        if (now - self.navigatingSince > 60) {
            [self observe:EventError value:@"stalled" number:0];
        }
        return;
    }
    if (!self.committed) return;
    if (self.pendingSince) {
        if (now - self.pendingSince > 18 && self.canCheckResponseTime) {
            [self observe:EventError value:@"unresponsive" number:0];
        }
        return;
    }
    self.pendingSince = now;
    NSUInteger generation = self.generation;
    int site = teamsSite((char *)self.mainHost.UTF8String);
    NSString *probe = site == SiteTeams ? @"teamsSample(true)" : @"teamsSample(false)";
    if (site == SiteDefender && ![NSUserDefaults.standardUserDefaults boolForKey:skipNoticeKey]) {
        probe = @"teamsSample(false, true)";
    }
    [self.page evaluateJavaScript:probe
        inFrame:nil inContentWorld:WKContentWorld.defaultClientWorld
        completionHandler:^(id value, NSError *error) {
            if (generation != self.generation) return;
            self.pendingSince = 0;
            if (![value isKindOfClass:NSDictionary.class]) {
                if (!self.firstProbeError) self.firstProbeError = now;
                if (now - self.firstProbeError > 18 && self.canCheckResponseTime) {
                    [self observe:EventError value:@"unresponsive" number:0];
                }
                return;
            }
            self.firstProbeError = 0;
            NSMutableDictionary *sample = [value mutableCopy];
            if (self.protectedActivity) sample[@"busy"] = @YES;
            NSData *data = [NSJSONSerialization dataWithJSONObject:sample options:0 error:nil];
            NSString *json = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
            [self observe:EventSample value:json number:0];
        }];
}

- (void)message:(NSString *)message details:(NSString *)details {
    NSAlert *alert = [NSAlert new];
    alert.messageText = message;
    alert.informativeText = details;
    [alert addButtonWithTitle:@"OK"];
    [alert beginSheetModalForWindow:self.window completionHandler:nil];
}

- (void)menuItem:(NSMenuItem *)sender {
    [self command:sender.representedObject];
}

- (void)connectionDetails {
    if ([self.state[@"status"] isEqual:@"signing-in"]) {
        [self message:@"Microsoft sign-in" details:@"If Microsoft requested verification, check your Authenticator app. If choosing your account stops making progress, try Reconnect once. It keeps this launcher’s saved sign-in data."];
        return;
    }
    NSDateFormatter *format = [NSDateFormatter new];
    format.timeStyle = NSDateFormatterMediumStyle;
    NSString *(^observed)(NSString *) = ^(NSString *key) {
        NSNumber *stamp = self.state[key];
        if (!stamp) return @"None seen";
        return [format stringFromDate:[NSDate dateWithTimeIntervalSince1970:stamp.doubleValue]];
    };
    NSString *details = [NSString stringWithFormat:
        @"Last service response    %@\nLast live activity    %@\n\nThese times reflect requests and connections seen on this page. An idle page can be quiet. If updates stop, try Reconnect first.",
        observed(@"lastResponse"), observed(@"lastLive")];
    [self message:@"Teams connection" details:details];
}

- (void)toggleLogging {
    if (teamsLog(LogStatus, NULL)) {
        teamsLog(LogStop, NULL);
        return;
    }
    NSSavePanel *panel = NSSavePanel.savePanel;
    panel.title = @"Record a Teams session log";
    panel.message = @"Choose a new file for connection states and counts. The log excludes messages, URLs and cookies. Recording stops two hours after Teams opens or three hours from now, whichever comes first.";
    panel.nameFieldStringValue = @"Teams-session.log";
    panel.prompt = @"Start Recording";
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse result) {
        if (result != NSModalResponseOK || !self.window) return;
        if (!teamsLog(LogStart, (char *)panel.URL.fileSystemRepresentation)) {
            [self message:@"Couldn’t create the session log" details:@"Choose a different filename in a writable folder. Existing files are kept intact."];
        } else {
            [self check];
        }
    }];
}

- (void)showMenu {
    NSMenu *menu = [NSMenu new];
    NSString *logTitle = teamsLog(LogStatus, NULL) ? @"Stop Session Log" : @"Record Session Log…";
    for (NSArray *row in @[
        @[@"Connection Details…", @"details"], @[logTitle, @"logging"], @[],
        @[@"Reconnect Teams", @"reconnect"],
        @[@"Clear Cache and Reconnect", @"repair"],
        @[@"Sign In Again…", @"reset"], @[],
        @[@"Reconnect Automatically", @"automatic"],
        @[@"Preselect “Hide for One Week” in Defender", @"preselect"], @[],
        @[@"Open Teams in Browser", @"browser"]]) {
        if (!row.count) {
            [menu addItem:NSMenuItem.separatorItem];
            continue;
        }
        NSMenuItem *item = [menu addItemWithTitle:row[0] action:@selector(menuItem:) keyEquivalent:@""];
        item.representedObject = row[1];
        item.target = self;
        if ([row[1] isEqual:@"automatic"] && ![self.state[@"manual"] boolValue]) item.state = NSControlStateValueOn;
        if ([row[1] isEqual:@"preselect"] && ![NSUserDefaults.standardUserDefaults boolForKey:skipNoticeKey]) {
            item.state = NSControlStateValueOn;
        }
    }
    NSView *container = self.window.contentView;
    [menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(NSWidth(container.bounds) - menu.size.width - 8,
        NSHeight(container.bounds) - 39) inView:container];
}

- (void)command:(NSString *)command {
    if ([command isEqual:@"ready"]) {
        if (!self.timer) {
            [self start];
        } else {
            // The shell's native View > Reload reloads its local page.
            [self.chrome callAsyncJavaScript:@"window.render(view)" arguments:@{@"view":self.state}
                inFrame:nil inContentWorld:WKContentWorld.pageWorld completionHandler:nil];
            if (!self.cleaning) [self command:@"reconnect"];
        }
        return;
    }
    if ([command isEqual:@"browser"]) {
        [NSWorkspace.sharedWorkspace openURL:self.home];
        return;
    }
    if ([command isEqual:@"menu"]) {
        [self showMenu];
        return;
    }
    if (self.cleaning || self.window.attachedSheet) return;
    if ([command isEqual:@"details"]) {
        [self connectionDetails];
        return;
    }
    if ([command isEqual:@"logging"]) {
        [self toggleLogging];
        return;
    }
    if ([command isEqual:@"dismiss"]) {
        self.stoppedHost = nil;
        [self observe:EventDismiss value:nil number:0];
        return;
    }
    if ([command isEqual:@"preselect"]) {
        NSUserDefaults *defaults = NSUserDefaults.standardUserDefaults;
        [defaults setBool:![defaults boolForKey:skipNoticeKey] forKey:skipNoticeKey];
        return;
    }
    if ([command isEqual:@"automatic"]) {
        BOOL manual = ![self.state[@"manual"] boolValue];
        [NSUserDefaults.standardUserDefaults setBool:manual forKey:manualKey];
        [self observe:EventManual value:nil number:manual];
        return;
    }
    if ([command isEqual:@"zoom-in"]) self.page.pageZoom = MIN(3, self.page.pageZoom * 1.1);
    if ([command isEqual:@"zoom-out"]) self.page.pageZoom = MAX(0.5, self.page.pageZoom / 1.1);
    if ([command isEqual:@"actual-size"]) self.page.pageZoom = 1;

    BOOL reset = [command isEqual:@"reset"], repair = [command isEqual:@"repair"];
    if (!reset && !repair && ![command isEqual:@"reconnect"]) return;
    void (^proceed)(void) = ^{
        if (reset || repair) [self clearData:reset];
        else [self openTeams:YES];
    };
    if (reset || self.protectedActivity || [self.state[@"busy"] boolValue]) {
        NSAlert *alert = [NSAlert new];
        alert.messageText = reset ? @"Clear this session and sign in again?" : @"Restart Teams now?";
        alert.informativeText = reset ?
            @"This closes calls and removes cookies, cached data and unsent drafts from this launcher only. Your browser and Microsoft Teams app keep their data." :
            @"Restarting may end a call, interrupt sign-in or discard a draft. Save your work first.";
        [alert addButtonWithTitle:@"Cancel"];
        NSButton *confirm = [alert addButtonWithTitle:reset ? @"Clear and Sign In" : @"Restart"];
        confirm.hasDestructiveAction = YES;
        [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
            if (response == NSAlertSecondButtonReturn && self.window) proceed();
        }];
    } else {
        proceed();
    }
}

- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
    WKSecurityOrigin *origin = message.frameInfo.securityOrigin;
    if (message.webView != self.chrome || !message.frameInfo.isMainFrame ||
        ![origin.protocol isEqual:@"http"] || ![origin.host isEqual:@"127.0.0.1"] ||
        !origin.port || origin.port != self.chrome.URL.port.integerValue ||
        ![message.body isKindOfClass:NSString.class]) return;
    [self command:message.body];
}

@end

void TeamsAttach(uintptr_t handle, const char *home, const char *probe, const char *network) {
    launcher = [TeamsWindow new];
    launcher.store = [WKWebsiteDataStore dataStoreForIdentifier:[[NSUUID alloc] initWithUUIDString:profileID]];
    launcher.home = [NSURL URLWithString:@(home)];
    launcher.probeScript = @(probe);
    launcher.networkScript = @(network);
    [launcher attach:(__bridge NSWindow *)(void *)handle];
}

void TeamsResume(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [launcher refreshNetwork];
    });
}
