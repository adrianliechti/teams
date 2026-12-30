//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework Network
#include <stdlib.h>
#include "launcher_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"time"
	"unsafe"

	"github.com/adrianliechti/go-shell"
	"github.com/adrianliechti/teams/internal/session"
)

func run(opts shell.Options) error { return shell.Run(opts) }

func attach(handle uintptr) {
	trace = openDiagnostics()
	home := C.CString(session.Home)
	probe, network := C.CString(script("probe.js")), C.CString(networkScript())
	defer C.free(unsafe.Pointer(home))
	defer C.free(unsafe.Pointer(probe))
	defer C.free(unsafe.Pointer(network))
	C.TeamsAttach(C.uintptr_t(handle), home, probe, network)
}

func resume() { C.TeamsResume() }

// All native callbacks are synchronous on the AppKit thread. WebKit only
// passes hostnames, status codes and sanitized counters across this boundary.
var monitor session.Monitor
var trace diagnostics

//export teamsLog
func teamsLog(action C.int, path *C.char) C.int {
	switch action {
	case C.LogStart:
		if trace.out == nil {
			trace = openDiagnosticsAt(C.GoString(path))
		}
	case C.LogStop:
		trace.stop()
	}
	if trace.out != nil {
		return 1
	}
	return 0
}

//export teamsSite
func teamsSite(host *C.char) C.int {
	switch session.Classify(C.GoString(host)) {
	case session.Teams:
		return C.SiteTeams
	case session.Identity:
		return C.SiteIdentity
	case session.Defender:
		return C.SiteDefender
	default:
		return C.SiteOutside
	}
}

//export teamsObserve
func teamsObserve(event C.int, value *C.char, number C.int) *C.char {
	now := time.Now()
	var view session.View
	var sample session.Sample
	switch event {
	case C.EventStart:
		view = monitor.Start(now, number != 0)
	case C.EventNetwork:
		view = monitor.Network(now, number != 0)
	case C.EventManual:
		view = monitor.SetManual(number != 0)
	case C.EventDismiss:
		view = monitor.Dismiss()
	case C.EventNavigate:
		host := C.GoString(value)
		site := session.Classify(host)
		if site == session.Outside {
			// Only a user-approved federation host reaches this point.
			site = session.Identity
		}
		view = monitor.Navigate(now, host, site, int(number))
	case C.EventSample:
		if err := json.Unmarshal([]byte(C.GoString(value)), &sample); err != nil {
			return nil
		}
		view = monitor.Poll(now, sample)
	case C.EventError:
		view = monitor.Failure(session.Status(C.GoString(value)))
	default:
		return nil
	}
	trace.record(now, view, sample, event == C.EventSample)
	data, _ := json.Marshal(view)
	return C.CString(string(data))
}
