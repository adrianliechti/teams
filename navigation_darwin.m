#import "window_darwin.h"

// Apply the same policy to clicked links, script navigation and the final
// response after an HTTP redirect. Never forward a failed sign-in to the OS.
static BOOL Secure(NSURL *url) {
    return [url.scheme.lowercaseString isEqual:@"https"] && url.host.length &&
        !url.user && !url.password && (!url.port || url.port.integerValue == 443);
}

static int Site(NSURL *url) {
    return Secure(url) ? teamsSite((char *)url.host.UTF8String) : SiteOutside;
}

static BOOL OrdinaryLink(WKNavigationAction *action) {
    NSURL *url = action.request.URL;
    if (action.navigationType != WKNavigationTypeLinkActivated ||
        ![action.request.HTTPMethod isEqual:@"GET"] || !url.host.length || url.user || url.password ||
        ![@[@"https", @"http"] containsObject:url.scheme.lowercaseString]) return NO;
    for (NSString *text in @[url.query ?: @"", url.fragment ?: @""]) {
        NSString *lower = (text.stringByRemovingPercentEncoding ?: text).lowercaseString;
        for (NSString *sensitive in @[@"code=", @"state=", @"token=", @"samlresponse=", @"samlrequest=",
                                     @"client_id=", @"redirect_uri=", @"login_hint=", @"wresult="]) {
            if ([lower containsString:sensitive]) return NO;
        }
    }
    return YES;
}

@implementation TeamsWindow (Navigation)

- (BOOL)allowed:(NSURL *)url {
    return Site(url) != SiteOutside || (Secure(url) && [self.federation containsObject:url.host.lowercaseString]);
}

// Federation endpoints are organization-specific. Ask about the exact HTTPS
// host in native UI. Do not persist approval, or grant it media access.
- (void)askForHost:(NSURL *)url inView:(WKWebView *)view reply:(void (^)(BOOL))reply {
    NSString *name = url.host.lowercaseString;
    NSWindow *window = view.window;
    if (!window || window.attachedSheet || !Secure(url) || name.length > 253 ||
        ![name canBeConvertedToEncoding:NSASCIIStringEncoding]) {
        reply(NO);
        return;
    }
    NSAlert *alert = [NSAlert new];
    alert.messageText = @"Continue sign-in on another site?";
    alert.informativeText = [NSString stringWithFormat:
        @"The next site is %@. Continue only if you recognize it as your organization’s sign-in provider. Approval lasts until you quit or clear the session.", name];
    [alert addButtonWithTitle:@"Cancel"];
    [alert addButtonWithTitle:@"Allow for This Session"];
    [alert beginSheetModalForWindow:window completionHandler:^(NSModalResponse response) {
        BOOL allow = response == NSAlertSecondButtonReturn && (self.page == view || self.child == view);
        if (allow) [self.federation addObject:name];
        reply(allow);
    }];
}

// WKWebView.URL can already be the provisional destination when WebKit
// consults the delegate. Route a handoff using the actual committed page.
- (BOOL)signingIn:(WKWebView *)view {
    NSString *host = view == self.page ? self.mainHost : self.popupHost ?: self.mainHost;
    int site = teamsSite((char *)host.UTF8String);
    return site == SiteIdentity || site == SiteDefender || (host && [self.federation containsObject:host]);
}

- (void)stopped:(NSURL *)url inView:(WKWebView *)view {
    if (view != self.page) return;
    self.provisional = nil;
    self.stoppedHost = url.host;
    [self observe:EventError value:@"untrusted" number:0];
}

- (void)webView:(WKWebView *)view decidePolicyForNavigationAction:(WKNavigationAction *)action
    decisionHandler:(void (^)(WKNavigationActionPolicy))reply {
    NSURL *url = action.request.URL;
    if ((view != self.page && view != self.child) || self.paused) {
        reply(WKNavigationActionPolicyCancel);
        return;
    }
    if (action.targetFrame && !action.targetFrame.mainFrame) {
        // Teams embeds third-party tabs. WebKit enforces frame isolation.
        BOOL safe = [@[@"https", @"about", @"data", @"blob"] containsObject:url.scheme.lowercaseString];
        reply(safe ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
        return;
    }
    if (action.shouldPerformDownload && Site(view.URL) == SiteTeams &&
        ([self allowed:url] || [url.scheme isEqual:@"blob"])) {
        reply(WKNavigationActionPolicyDownload);
        return;
    }
    if ([self allowed:url] || ((!action.targetFrame || view == self.child) &&
        [url.absoluteString isEqual:@"about:blank"])) {
        reply(WKNavigationActionPolicyAllow);
        return;
    }
    if (Secure(url) && action.targetFrame && [self signingIn:view] &&
        (action.navigationType != WKNavigationTypeLinkActivated ||
         teamsSite((char *)self.mainHost.UTF8String) == SiteDefender)) {
        [self askForHost:url inView:view reply:^(BOOL ok) {
            reply(ok ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
            if (!ok) [self stopped:url inView:view];
        }];
        return;
    }
    reply(WKNavigationActionPolicyCancel);
    if (OrdinaryLink(action)) {
        [NSWorkspace.sharedWorkspace openURL:url];
    } else if (action.targetFrame && Secure(url)) {
        [self stopped:url inView:view];
    }
}

- (void)webView:(WKWebView *)view decidePolicyForNavigationResponse:(WKNavigationResponse *)response
    decisionHandler:(void (^)(WKNavigationResponsePolicy))reply {
    if (!response.forMainFrame) {
        reply(WKNavigationResponsePolicyAllow);
        return;
    }
    NSURL *url = response.response.URL;
    if (view == self.child && [url.absoluteString isEqual:@"about:blank"]) {
        reply(WKNavigationResponsePolicyAllow);
        return;
    }
    if (self.paused || (view != self.page && view != self.child)) {
        reply(WKNavigationResponsePolicyCancel);
        return;
    }
    if (![self allowed:url] && ![url.scheme isEqual:@"blob"]) {
        if (Secure(url) && [self signingIn:view]) {
            [self askForHost:url inView:view reply:^(BOOL ok) {
                if (ok) [self webView:view decidePolicyForNavigationResponse:response decisionHandler:reply];
                else {
                    reply(WKNavigationResponsePolicyCancel);
                    [self stopped:url inView:view];
                }
            }];
        } else {
            reply(WKNavigationResponsePolicyCancel);
            [self stopped:url inView:view];
        }
        return;
    }
    NSHTTPURLResponse *http = [response.response isKindOfClass:NSHTTPURLResponse.class] ?
        (NSHTTPURLResponse *)response.response : nil;
    NSString *disposition = [http valueForHTTPHeaderField:@"Content-Disposition"];
    if ([disposition.lowercaseString hasPrefix:@"attachment"] || !response.canShowMIMEType) {
        BOOL allowed = Site(view.URL) == SiteTeams && (Site(url) == SiteTeams || [url.scheme isEqual:@"blob"]);
        reply(allowed ? WKNavigationResponsePolicyDownload : WKNavigationResponsePolicyCancel);
        return;
    }
    if (view == self.page) self.responseStatus = http.statusCode;
    reply(WKNavigationResponsePolicyAllow);
}

- (void)webView:(WKWebView *)view didStartProvisionalNavigation:(WKNavigation *)navigation {
    if (view != self.page) return;
    self.generation++;
    self.pendingSince = self.firstProbeError = self.responseStatus = 0;
    self.navigatingSince = NSProcessInfo.processInfo.systemUptime;
    self.provisional = navigation;
}

- (void)webView:(WKWebView *)view didCommitNavigation:(WKNavigation *)navigation {
    if (view == self.child) {
        self.popupHost = view.URL.host.lowercaseString;
        self.popup.title = view.URL.host ?: @"Teams";
        return;
    }
    if (view != self.page) return;
    self.provisional = nil;
    self.committed = YES;
    self.mainHost = view.URL.host.lowercaseString;
    self.stoppedHost = nil;
    [self observe:EventNavigate value:self.mainHost number:self.responseStatus];
}

- (void)webView:(WKWebView *)view didFinishNavigation:(WKNavigation *)navigation {
    if (view == self.page) [self check];
}

- (void)webView:(WKWebView *)view didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error {
    [self webView:view didFailNavigation:navigation withError:error];
}

- (void)webView:(WKWebView *)view didFailNavigation:(WKNavigation *)navigation withError:(NSError *)error {
    if (([error.domain isEqual:NSURLErrorDomain] && error.code == NSURLErrorCancelled) ||
        ([error.domain isEqual:@"WebKitErrorDomain"] && error.code == 102)) {
        // A cancelled provisional request can leave the old document live.
        // Don't suspend checks forever or interrupt a newer navigation.
        if (view == self.page && self.provisional == navigation) {
            self.provisional = nil;
            if (!self.committed && !self.paused && !self.stoppedHost) {
                [self observe:EventError value:@"load-failed" number:0];
            }
        }
        return;
    }
    if (view == self.child) {
        [self closePopup];
        [self message:@"The extra Teams window couldn’t load." details:@"Try opening it again, or open Teams in your browser."];
        return;
    }
    if (view != self.page || self.paused || (self.provisional && self.provisional != navigation)) return;
    self.generation++;
    self.provisional = nil;
    self.paused = YES;
    if (self.offline) {
        self.waitingForNetwork = YES;
        [self refreshNetwork];
    } else {
        BOOL loop = [error.domain isEqual:NSURLErrorDomain] && error.code == NSURLErrorHTTPTooManyRedirects;
        [self observe:EventError value:loop ? @"loop" : @"load-failed" number:0];
    }
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)view {
    if (view == self.child) [self closePopup];
    if (view != self.page) return;
    self.generation++;
    self.paused = YES;
    [self observe:EventError value:@"crashed" number:0];
}

// Preserve window.opener and the exact configuration WebKit supplies for
// authentication popups. Replacing that request with a new main navigation
// breaks OAuth postMessage and form POST callbacks.
- (WKWebView *)webView:(WKWebView *)view createWebViewWithConfiguration:(WKWebViewConfiguration *)cfg
    forNavigationAction:(WKNavigationAction *)action windowFeatures:(WKWindowFeatures *)features {
    NSURL *url = action.request.URL;
    if (![self allowed:url] && ![url.absoluteString isEqual:@"about:blank"]) {
        if (OrdinaryLink(action)) [NSWorkspace.sharedWorkspace openURL:url];
        return nil;
    }
    if (view != self.page || self.paused) return nil;
    if (self.popup) {
        [self showPopup];
        return nil;
    }
    NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable;
    NSWindow *window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 560, 690)
        styleMask:style backing:NSBackingStoreBuffered defer:NO];
    window.releasedWhenClosed = NO;
    window.delegate = self;
    window.title = url.host ?: @"Teams";
    window.minSize = NSMakeSize(420, 420);
    [window center];
    self.popup = window;
    self.child = [[WKWebView alloc] initWithFrame:window.contentView.bounds configuration:cfg];
    self.child.navigationDelegate = self;
    self.child.UIDelegate = self;
    window.contentView = self.child;
    [self showPopup];
    return self.child;
}

- (void)showPopup {
    [self.popup makeKeyAndOrderFront:nil];
}

- (void)closePopup {
    [self.popup close];
}

- (void)windowWillClose:(NSNotification *)notification {
    if (notification.object != self.popup) return;
    self.child.navigationDelegate = nil;
    self.child.UIDelegate = nil;
    [self.child stopLoading];
    self.child = nil;
    self.popupHost = nil;
    self.popup.delegate = nil;
    self.popup = nil;
}

- (void)webViewDidClose:(WKWebView *)view {
    if (view == self.child) [self closePopup];
}

- (void)webView:(WKWebView *)view requestMediaCapturePermissionForOrigin:(WKSecurityOrigin *)origin
    initiatedByFrame:(WKFrameInfo *)frame type:(WKMediaCaptureType)type
    decisionHandler:(void (^)(WKPermissionDecision))reply {
    BOOL teams = frame.mainFrame && Site(view.URL) == SiteTeams && [origin.protocol isEqual:@"https"] &&
        [origin.host.lowercaseString isEqual:view.URL.host.lowercaseString] && (!origin.port || origin.port == 443);
    // Bare development binaries do not have macOS usage descriptions.
    NSBundle *bundle = NSBundle.mainBundle;
    BOOL mic = [bundle objectForInfoDictionaryKey:@"NSMicrophoneUsageDescription"] != nil;
    BOOL camera = [bundle objectForInfoDictionaryKey:@"NSCameraUsageDescription"] != nil;
    BOOL declared = (type == WKMediaCaptureTypeCamera || mic) && (type == WKMediaCaptureTypeMicrophone || camera);
    reply(teams && declared ? WKPermissionDecisionPrompt : WKPermissionDecisionDeny);
}

- (void)webView:(WKWebView *)view runOpenPanelWithParameters:(WKOpenPanelParameters *)parameters
    initiatedByFrame:(WKFrameInfo *)frame completionHandler:(void (^)(NSArray<NSURL *> *))reply {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseDirectories = parameters.allowsDirectories;
    panel.allowsMultipleSelection = parameters.allowsMultipleSelection;
    [panel beginSheetModalForWindow:view.window completionHandler:^(NSModalResponse result) {
        reply(result == NSModalResponseOK ? panel.URLs : nil);
    }];
}

- (void)webView:(WKWebView *)view navigationAction:(WKNavigationAction *)action didBecomeDownload:(WKDownload *)download {
    download.delegate = self;
}

- (void)webView:(WKWebView *)view navigationResponse:(WKNavigationResponse *)response didBecomeDownload:(WKDownload *)download {
    download.delegate = self;
}

- (void)download:(WKDownload *)download decideDestinationUsingResponse:(NSURLResponse *)response
    suggestedFilename:(NSString *)suggestedFilename completionHandler:(void (^)(NSURL *))reply {
    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.nameFieldStringValue = suggestedFilename.lastPathComponent;
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse result) {
        reply(result == NSModalResponseOK ? panel.URL : nil);
    }];
}
@end
