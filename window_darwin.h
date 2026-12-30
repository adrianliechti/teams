#pragma once

#import <Cocoa/Cocoa.h>
#import <Network/Network.h>
#import <WebKit/WebKit.h>

#import "launcher_darwin.h"
#import "_cgo_export.h"

// The shell page and Teams are sibling views. Only the local shell page has
// the action handler. A popup gets WebKit's configuration from its opener.
@interface TeamsWindow : NSObject <WKScriptMessageHandler>
@property(weak) NSWindow *window;
@property(weak) WKWebView *chrome;
@property(strong) WKWebView *page;
@property(strong) WKNavigation *provisional;
@property(strong) NSWindow *popup;
@property(strong) WKWebView *child;
@property(strong) WKWebsiteDataStore *store;
@property(strong) NSMutableSet<NSString *> *federation;
@property(strong) NSURL *home;
@property(copy) NSString *mainHost, *popupHost, *stoppedHost;
@property(copy) NSString *probeScript;
@property(copy) NSString *networkScript;
@property(strong) NSTimer *timer;
@property(strong) nw_path_monitor_t path;
@property(strong) NSDictionary *state;
@property NSInteger responseStatus;
@property NSUInteger generation;
@property NSTimeInterval pendingSince, navigatingSince, firstProbeError;
@property BOOL committed, cleaning, offline, waitingForNetwork, paused;

- (void)attach:(NSWindow *)window;
- (void)loadHome:(NSURLRequest *)request;
- (void)command:(NSString *)command;
- (void)observe:(int)event value:(NSString *)value number:(NSInteger)number;
- (void)check;
- (void)openTeams:(BOOL)retry;
- (void)networkChanged:(BOOL)online;
- (void)refreshNetwork;
- (BOOL)canCheckResponseTime;
- (void)message:(NSString *)message details:(NSString *)details;
@end

@interface TeamsWindow (Navigation) <WKNavigationDelegate, WKUIDelegate, NSWindowDelegate, WKDownloadDelegate>
- (BOOL)allowed:(NSURL *)url;
- (void)showPopup;
- (void)closePopup;
@end
