//go:build darwin && cgo && teams_live

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/adrianliechti/go-shell"
	"github.com/adrianliechti/teams/internal/session"
)

func TestMain(m *testing.M) {
	opts := options()
	opts.Title = "Teams tests"
	opts.SingleInstance, opts.OnSecondInstance, opts.OnSystemEvent = "", nil, nil
	// Run a hidden web view without activating the test app over a real call.
	opts.Hidden, opts.OnWindowCreated = true, nil
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewAlpha(image.Rect(0, 0, 36, 36))); err != nil {
		panic(err)
	}
	opts.Tray = &shell.TrayOptions{Icon: icon.Bytes(), Params: map[string]string{"bootstrap": "1"}}
	ready := make(chan struct{})
	loaded := sync.OnceFunc(func() { close(ready) })
	content := opts.Handler
	opts.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("bootstrap") {
			loaded()
			fmt.Fprint(w, "<!doctype html><title>Tests</title>")
			return
		}
		content.ServeHTTP(w, r)
	})
	result := make(chan int, 1)
	go func() {
		select {
		case <-ready:
		case <-time.After(20 * time.Second):
			fmt.Fprintln(os.Stderr, "test launcher did not start")
			os.Exit(1)
		}
		if _, err := shell.NewWindow(shell.WindowOptions{Hidden: true, HideOnClose: opts.HideOnClose, OnWindowCreated: testAttach}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		result <- m.Run()
		shell.Quit()
	}()
	if err := run(opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(<-result)
}

// Exercise two real process launches with an isolated, randomly named test
// store. Cookie checks are confined to synthetic pages in that profile.
func TestProfileAcrossLaunches(t *testing.T) {
	const prefix = "CAFE0000-0000-4000-A000-"
	if stage := os.Getenv("TEAMS_TEST_STAGE"); stage != "" {
		until(t, 10*time.Second, "launcher", func() bool { return state(t).Loads > 0 })
		if testAction("test-store", os.Getenv("TEAMS_TEST_STORE")) != "true" {
			t.Fatal("could not open the test data store")
		}
		fixture(t, "teams.cloud.microsoft.mcas.ms", `<main role="main">Test</main>`)
		waitStatus(t, session.Running)
		if stage == "write" {
			testAction("page", `localStorage.setItem('marker', 'saved');
				document.cookie = 'persistentFixture=yes; Max-Age=300; Path=/; Secure';
				document.cookie = 'sessionFixture=yes; Path=/; Secure'`)
		}
		if testAction("page", `localStorage.getItem('marker') === 'saved'`) != "true" {
			t.Fatal("missing local storage in", stage)
		}
		if testAction("page", `document.cookie.includes('persistentFixture=yes')`) != "true" {
			t.Fatal("missing persistent test cookie in", stage)
		}
		if got := testAction("page", `document.cookie.includes('sessionFixture=yes')`); got != fmt.Sprint(stage == "write") {
			t.Fatalf("session cookie present in %s: %s", stage, got)
		}
		return
	}
	var suffix [6]byte
	rand.Read(suffix[:])
	id := fmt.Sprintf("%s%X", prefix, suffix)
	t.Cleanup(func() {
		if res := testAction("remove-test-store", id); res != "true" {
			t.Error("could not remove the temporary store", res)
		}
	})
	for _, stage := range []string{"write", "reopen"} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProfileAcrossLaunches$", "-test.timeout=45s")
		cmd.Env = append(os.Environ(), "TEAMS_TEST_STAGE="+stage, "TEAMS_TEST_STORE="+id)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("profile %s: %v\n%s", stage, err, output)
		}
	}
}

type snapshot struct {
	session.View
	Layout                                            string
	Hidden, Popup, Sheet, Committed, Separate, Shared bool
	Loads, Top                                        int
}

func state(t *testing.T) snapshot {
	t.Helper()
	var s snapshot
	data := testAction("state", "")
	if err := json.Unmarshal([]byte(data), &s); err != nil {
		t.Fatalf("state = %s (%v)", data, err)
	}
	return s
}

func until(t *testing.T, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		if fn() {
			return
		}
		time.Sleep(60 * time.Millisecond)
	}
	t.Fatalf("waiting for %s, current state %+v", what, state(t))
}

func waitStatus(t *testing.T, want session.Status) {
	t.Helper()
	until(t, 6*time.Second, string(want), func() bool {
		testAction("check", "")
		return state(t).Status == want
	})
}

func fixture(t *testing.T, host, html string) {
	t.Helper()
	until(t, 10*time.Second, "launcher", func() bool { return state(t).Loads > 0 })
	testAction("home", "https://"+host+"/")
	testAction("fixture", "<!doctype html><body>"+html+"</body>")
	until(t, 6*time.Second, "simulated document", func() bool {
		s := state(t)
		return s.Host == host && s.Committed && testAction("page", "document.readyState") == `"complete"`
	})
}

func capture(t *testing.T, name string) {
	t.Helper()
	dir := os.Getenv("TEAMS_TEST_SNAPSHOTS")
	if dir == "" {
		return
	}
	time.Sleep(250 * time.Millisecond)
	if testAction("snapshot", filepath.Join(dir, name+".png")) != "true" {
		t.Error("could not capture launcher")
	}
}

func TestChromeAndIsolation(t *testing.T) {
	fixture(t, "teams.cloud.microsoft.mcas.ms", `<div role="main">Teams</div>`)
	waitStatus(t, session.Running)
	s := state(t)
	if s.Top != 42 || s.Hidden || !s.Separate || !s.Proxy || s.Layout != "compact" {
		t.Fatalf("unexpected layout or shared profile %+v", s)
	}
	got := testAction("page", `typeof window.shell === 'undefined' && typeof window.webkit?.messageHandlers?.launcher === 'undefined' && typeof window.teamsSample === 'undefined'`)
	if got != "true" {
		t.Fatalf("Teams has a native control or isolated probe: %s", got)
	}
	if got := testAction("ui", "document.getElementById('host').textContent"); got != `"teams.cloud.microsoft.mcas.ms"` {
		t.Error(got)
	}
	capture(t, "ready")
	testAction("page", `document.body.insertAdjacentHTML('afterbegin','<div role="alert">You’re offline. Trying to reconnect</div>')`)
	waitStatus(t, session.Disconnected)
	if s := state(t); s.Top != 104 || s.Hidden || s.Layout != "banner" {
		t.Fatalf("no notice %+v", s)
	}
	capture(t, "offline")
	testAction("size", "780")
	testAction("theme", "1")
	capture(t, "offline-dark")
	testAction("page", `document.querySelector('[role="alert"]').remove()`)
	waitStatus(t, session.Running)
	testAction("error", "loop")
	capture(t, "loop-dark")
	testAction("theme", "0")
	testAction("size", "1100")
	capture(t, "loop")
}

func TestMicrosoftEntry(t *testing.T) {
	if os.Getenv("TEAMS_TEST_MICROSOFT") != "1" {
		t.Skip("opt in to the public sign-in page")
	}
	until(t, 10*time.Second, "launcher", func() bool { return state(t).Loads > 0 })
	testAction("microsoft", "")
	until(t, 45*time.Second, "Microsoft's interactive prompt", func() bool {
		s := state(t)
		return s.Status == session.SigningIn && s.Host == "login.microsoftonline.com" && !s.Hidden &&
			testAction("page", `!!document.querySelector('input[type="email"], #i0116')`) == "true"
	})
	capture(t, "sign-in")
}

const workHost = "teams.cloud.microsoft.mcas.ms"

const monitoringNotice = `
	<h1>Access to <strong>Microsoft Teams</strong> is monitored</h1>
	<label><input type=checkbox> Hide this notification for all apps for one week</label>
	<button onclick="window.continued = true">Continue to Microsoft Teams</button>`

func TestDefenderPreference(t *testing.T) {
	const access = "example.access.mcas.ms"
	const checked = `document.querySelector('input').checked`
	fixture(t, access, monitoringNotice)
	waitStatus(t, session.Notice)
	if got := testAction("page", checked); got != "true" {
		t.Fatalf("preference missing: %s", got)
	}
	if testAction("page", "!!window.continued") != "false" {
		t.Fatal("the notice must remain open")
	}
	testAction("page", "document.querySelector('input').click()")
	for range 3 {
		testAction("client", "teamsSample(false, true)")
	}
	if testAction("page", checked) != "false" {
		t.Fatal("overrode user choice")
	}
	for _, tc := range []struct{ host, html string }{
		{"inline.cdn.mcas.ms", monitoringNotice},
		{"login.microsoftonline.com", monitoringNotice},
		{workHost, monitoringNotice},
		{access, `<label><input type=checkbox>Keep me signed in</label>`},
		{access, strings.ReplaceAll(monitoringNotice, "Microsoft Teams", "another app")},
		{access, strings.ReplaceAll(monitoringNotice, "one week", "one month")},
		{access, monitoringNotice + "<input type=checkbox>"},
	} {
		fixture(t, tc.host, tc.html)
		testAction("client", "teamsSample(false, true)")
		if testAction("page", checked) != "false" {
			t.Errorf("selected a box outside the known Teams notice on %s", tc.host)
		}
	}
}

const blockPage = `
	<div><h1>Access to Microsoft Teams is blocked</h1>
	<p>Access to <strong>Microsoft Teams</strong> is blocked by your organization's security policy.</p></div>
	<footer>Microsoft Defender for Cloud Apps <a href="#">Terms</a> <a href="#">Privacy</a></footer>`

func TestDefenderBlockRecovery(t *testing.T) {
	const access = "example.access.mcas.ms"
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	first := state(t)
	start := time.Now()
	testAction("redirect", access+"\n<!doctype html><body>"+blockPage+"</body>")
	waitStatus(t, session.Restricted)
	s := state(t)
	if s.Busy || !s.Pending || s.Retried || s.Hidden || s.Layout != "banner" || s.Host != access {
		t.Fatalf("block page not offered for recovery: %+v", s)
	}
	capture(t, "restricted")
	until(t, 18*time.Second, "one fresh Teams page", func() bool {
		s := state(t)
		return s.Loads == first.Loads+1 && s.Retried && s.Status == session.Running && s.Host == workHost
	})
	if time.Since(start) < 9*time.Second {
		t.Fatal("reopened without giving the user time to step in")
	}
}

func TestDefenderBlockIsRespected(t *testing.T) {
	const access = "example.access.mcas.ms"
	// The organization refuses the first sign-in. Never retry that.
	fixture(t, access, blockPage)
	waitStatus(t, session.Restricted)
	loads := state(t).Loads
	capture(t, "restricted-final")
	time.Sleep(14 * time.Second)
	if s := state(t); s.Pending || s.Retried || s.Loads != loads || s.Status != session.Restricted {
		t.Fatalf("retried a genuine block: %+v", s)
	}
	for _, tc := range []struct {
		host, html string
		status     session.Status
	}{
		{workHost, `<main role="main">Ready</main>` + blockPage, session.Running},
		{"login.microsoftonline.com", blockPage, session.SigningIn},
		{access, strings.ReplaceAll(blockPage, "Microsoft Teams", "another app"), session.SigningIn},
		{access, blockPage + `<input type="password">`, session.SigningIn},
		{access, `<div hidden>` + blockPage + `</div>`, session.SigningIn},
		{access, monitoringNotice, session.Notice},
	} {
		fixture(t, tc.host, tc.html)
		waitStatus(t, tc.status)
	}
}

func TestSessionSignals(t *testing.T) {
	for _, tc := range []struct {
		name, html string
		status     session.Status
		busy, down bool
	}{
		{"brand change", `<div role="alert">Teams has a new URL: teams.cloud.microsoft. Same app, better security.</div>`, session.Running, false, false},
		{"message", `<div role="log"><div role="alert">Sign in again</div></div>`, session.Running, false, false},
		{"hidden", `<div role="alert" style="display:none">Session expired</div>`, session.Running, false, false},
		{"expired", `<div role="alert">Please sign back in</div>`, session.Expired, false, false},
		{"renewal", `<div id="errorText">AADSTS70043</div>`, session.Expired, false, false},
		{"policy", `<div id="errorText">AADSTS53003</div>`, session.Blocked, false, false},
		{"offline", `<div role="alert">Sie sind offline</div>`, session.Disconnected, false, false},
		{"recovered", `<div role="alert">Verbindung wiederhergestellt</div>`, session.Running, false, false},
		{"empty", `<textarea></textarea><div contenteditable="true"><br></div>`, session.Running, false, false},
		{"draft", `<div contenteditable="true">Text</div>`, session.Running, true, false},
		{"textarea", `<textarea>Test</textarea>`, session.Running, true, false},
		{"upload", `<div data-tid="upload-progress">Uploading</div>`, session.Running, true, false},
		{"settings", `<div role="dialog" aria-modal="true">Settings</div>`, session.Running, true, false},
		{"modal with error", `<dialog open><div role="alert">Session expired</div></dialog>`, session.Expired, true, false},
		{"closed dialog", `<dialog>Sign in</dialog>`, session.Running, false, false},
		{"call", `<button id="hangup-button">Leave</button><div role="alert">Trying to reconnect</div>`, session.Disconnected, true, false},
		{"user badge", `<button id="me-control" aria-label="Offline">Me</button>`, session.Running, false, true},
		{"intentional", `<button id="me-control" aria-label="Appear offline">Me</button>`, session.Running, false, false},
		{"other badge", `<div role="status" aria-label="Offline">Another user</div>`, session.Running, false, false},
		{"challenge", `<input type="password">`, session.SigningIn, true, false},
		{"challenge with expiry", `<input type="password"><div role="alert">Session expired</div>`, session.Expired, true, false},
		{"untrusted event", `<script>document.dispatchEvent(new CustomEvent('teams:health',{detail:'reset'}))</script>`, session.Running, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture(t, workHost, `<main role="main">Ready</main>`+tc.html)
			waitStatus(t, tc.status)
			if got := state(t).Busy; got != tc.busy {
				t.Errorf("protected = %t", got)
			}
			if got := testAction("client", "teamsSample(true).presenceDown"); got != fmt.Sprint(tc.down) {
				t.Errorf("own badge = %s", got)
			}
		})
	}
}

func TestProfileControls(t *testing.T) {
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	testAction("other-store", "")
	until(t, 5*time.Second, "second store", func() bool {
		return testAction("other", `!!document.querySelector('[role="main"]')`) == "true"
	})
	const marker = `document.cookie.includes('testMarker=present') && localStorage.getItem('marker') === 'present'`
	const empty = `!document.cookie.includes('testMarker=present') && localStorage.getItem('marker') === null`
	for _, which := range []string{"page", "other"} {
		if testAction(which, empty) != "true" {
			t.Fatal("initial fixture shared state with", which)
		}
		testAction(which, `document.cookie='testMarker=present; Path=/; Secure';localStorage.setItem('marker','present')`)
		if testAction(which, marker) != "true" {
			t.Fatalf("unable to set marker on %s", which)
		}
	}
	for _, command := range []string{"reconnect", "repair", "reset"} {
		loads := state(t).Loads
		testAction("command", command)
		if command == "reset" {
			until(t, 3*time.Second, "reset confirmation", func() bool { return state(t).Sheet })
			testAction("answer", "0")
			until(t, 3*time.Second, "cancel", func() bool { return !state(t).Sheet })
			if state(t).Loads != loads || testAction("page", marker) != "true" {
				t.Fatal("cancellation modified the session")
			}
			testAction("command", command)
			until(t, 3*time.Second, "second confirmation", func() bool { return state(t).Sheet })
			testAction("answer", "1")
		}
		until(t, 10*time.Second, "clean reload", func() bool {
			s := state(t)
			return s.Loads == loads+1 && s.Status == session.Running
		})
		want := marker
		if command == "reset" {
			want = empty
		}
		if testAction("page", want) != "true" || testAction("other", marker) != "true" {
			t.Fatal("unexpected profile change after", command)
		}
	}
}

func TestNavigationPolicy(t *testing.T) {
	for url, want := range map[string]bool{
		"https://teams.cloud.microsoft/":                       true,
		"https://teams.microsoft.com/":                         true,
		"https://teams.cloud.microsoft.mcas.ms/":               true,
		"https://login.microsoftonline.com:443/":               true,
		"https://example.access.mcas.ms/":                      true,
		"https://inline.cdn.mcas.ms/":                          true,
		"https://mcas-proxyweb.mcas.ms/":                       true,
		"http://teams.cloud.microsoft/":                        false,
		"https://user@teams.cloud.microsoft/":                  false,
		"https://teams.cloud.microsoft@other.invalid/":         false,
		"https://teams.cloud.microsoft:444/":                   false,
		"https://teams.cloud.microsoft.mcas.ms.other.invalid/": false,
		"https://other.invalid.mcas.ms/":                       false,
		"https://example.access.mcas.ms.other.invalid/":        false,
		"file:///example":                                      false,
		"msteams://test":                                       false,
	} {
		if got := testAction("allowed", url); got != fmt.Sprint(want) {
			t.Errorf("%s allowed = %s", url, got)
		}
	}
}

func TestFrozenPageRecovery(t *testing.T) {
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	testAction("page", `sessionStorage.setItem('testPage','old');localStorage.setItem('testProfile','current')`)
	loads := state(t).Loads
	testAction("stuck", "")
	if s := state(t); s.Status != session.Unresponsive || s.Layout != "banner" || s.Loads != loads {
		t.Fatal(s)
	}
	capture(t, "frozen")
	testAction("ui", `document.getElementById('primary').click()`)
	waitStatus(t, session.Running)
	if got := testAction("page", `sessionStorage.getItem('testPage') === null && localStorage.getItem('testProfile') === 'current'`); got != "true" || state(t).Loads != loads+1 {
		t.Error("reconnect did not preserve the original profile in a new view")
	}
}

func TestPassiveNetworkObserver(t *testing.T) {
	// All constructors below are in-process stubs. No network connections.
	testAction("fake-net", `
	window.XMLHttpRequest = class extends EventTarget {
	    open(method, url) { this.responseURL = url; }
	}
	window.WebSocket = class extends EventTarget {
	    constructor(url) { super(); this.url = url; }
	}
	window.fetch = window.stub = (url, outcome) => {
	    if (outcome === 'throw') throw new Error('test throw');
	    if (outcome === 'abort') return Promise.reject(new DOMException('cancelled', 'AbortError'));
	    if (outcome === 'fail') return Promise.reject(new Error('test failure'));
	    return window.last = Promise.resolve({status: outcome, url});
	};
	`)
	testAction("timer", "0")
	t.Cleanup(func() {
		testAction("fake-net", "")
		testAction("timer", "1")
	})
	for _, host := range []string{"login.microsoftonline.com", "example.access.mcas.ms", "mcas-proxyweb.mcas.ms"} {
		fixture(t, host, "Sign in")
		if testAction("page", "window.stub === window.fetch") != "true" {
			t.Fatal("network hooks installed on", host)
		}
	}
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	const generate = `(() => {
	    const url = 'https://service.teams.cloud.microsoft.mcas.ms/';
	    const a = fetch(url,200);
	    if (a !== window.last) return 'promise replaced';
	    try { fetch(url,'throw'); return 'no throw'; } catch {}
	    fetch(url,'abort').catch(() => {});
	    fetch(url,'fail').catch(() => {});
	    fetch(url,401);
	    fetch('https://example.invalid',401);
	    fetch('https://teams.cloud.microsoft.other.invalid',401);
	    fetch('https://evil.mcas.ms',403);
	    const xhr = new XMLHttpRequest();
	    xhr.open('GET',url);
	    xhr.status = 403;
	    xhr.dispatchEvent(new Event('loadend'));
	    const socket = new WebSocket('wss://edge.trouter.skype.com.mcas.ms/');
	    socket.dispatchEvent(new Event('open'));
	    socket.dispatchEvent(new MessageEvent('message'));
	    socket.dispatchEvent(new CloseEvent('close',{code:1011}));
	    return true;
	})()`
	if got := testAction("page", generate); got != "true" {
		t.Fatal(got)
	}
	var got session.Sample
	if err := json.Unmarshal([]byte(testAction("client", "teamsSample(true)")), &got); err != nil {
		t.Fatal(err)
	}
	if got.OK != 1 || got.Failed != 1 || got.Denied != 1 || got.Rejected != 1 || got.Opened != 1 || got.Dropped != 1 || !got.Live {
		t.Fatalf("missing, duplicate or unrelated signals %+v", got)
	}
	if testAction("client", `Object.entries(teamsSample(true)).every(([key,value]) => ['online','ready'].includes(key) || !value)`) != "true" {
		t.Error("observations leaked between polls")
	}
}

// Reproduce the difficult case with the real WebKit timers. Teams still
// renders and responds to HTTP, but its established live stream falls silent.
func TestSilentUpdateLoss(t *testing.T) {
	if os.Getenv("TEAMS_TEST_SILENCE") != "1" {
		t.Skip("opt in to the eight-minute connection test")
	}
	testAction("fake-net", `
		window.WebSocket = class extends EventTarget {
			constructor(url) { super(); this.url = url; }
		};
		window.fetch = url => Promise.resolve({status: 200, url});
		window.simulated = true;
	`)
	t.Cleanup(func() { testAction("fake-net", "") })
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	loads := state(t).Loads
	if testAction("page", `window.simulated && !!(window.feed = new WebSocket("wss://edge.trouter.skype.com.mcas.ms/"))`) != "true" {
		t.Fatal("missing simulated socket")
	}
	pulse := func() {
		t.Helper()
		last := state(t).LastLive
		testAction("page", `window.feed.dispatchEvent(new MessageEvent("message"))`)
		until(t, 8*time.Second, "incoming socket activity", func() bool {
			s := state(t)
			return s.Status == session.Running && s.LastLive > last
		})
	}
	// The real session normally has about 30–55 seconds between signals.
	pulse()
	for range 5 {
		time.Sleep(40 * time.Second)
		pulse()
	}
	last := state(t).LastLive
	t.Log("Established a regular stream. Stopping incoming events while HTTP stays healthy.")
	for range 14 {
		time.Sleep(20 * time.Second)
		s := state(t)
		if s.Status != session.Running || s.Loads != loads || s.LastLive != last {
			t.Fatalf("interrupted a quiet but responsive page too early: %+v", s)
		}
		testAction("page", `window.simulated && void fetch("https://service.teams.cloud.microsoft.mcas.ms/")`)
	}
	until(t, 35*time.Second, "manual connection warning", func() bool {
		return state(t).Status == session.Quiet
	})
	s := state(t)
	if time.Now().Unix()-last < 300 || s.LastResponse <= last || s.Retried || s.Loads != loads || s.Layout != "banner" {
		t.Fatalf("unexpected silent failure response: %+v", s)
	}
	if testAction("ui", `document.querySelector("#primary").dataset.action === "reconnect" &&
		document.querySelector("#secondary").dataset.action === "dismiss"`) != "true" {
		t.Fatal("missing recovery or dismissal button")
	}
	t.Log("Warning appeared without replacing the page. Resuming incoming events.")
	pulse()
	if s := state(t); s.Layout != "compact" || s.Loads != loads || s.Retried {
		t.Fatalf("healthy stream did not restore the existing page: %+v", s)
	}
}

func TestOneTimedRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("real clock test")
	}
	fixture(t, workHost, `<div role="main"><div data-tid="offline-banner">Offline</div></div>`)
	waitStatus(t, session.Disconnected)
	first := state(t)
	if first.Manual || first.Busy || first.Retried {
		t.Fatal(first)
	}
	start := time.Now()
	nextUpdate := start
	until(t, 35*time.Second, "one automatic reconnect", func() bool {
		// Repeated successful network notifications used to reset the
		// grace period even though connectivity never changed.
		if time.Now().After(nextUpdate) {
			testAction("network", "1")
			nextUpdate = time.Now().Add(5 * time.Second)
		}
		s := state(t)
		return s.Loads == first.Loads+1 && s.Retried && s.Status == session.Disconnected
	})
	if time.Since(start) < 23*time.Second {
		t.Fatal("reconnected before the grace period elapsed")
	}
	time.Sleep(28 * time.Second)
	if s := state(t); s.Loads != first.Loads+1 || !s.Retried || s.Status != session.Disconnected {
		t.Fatal("reloaded while still offline", s)
	}
}

func TestPopupStoreAndOpener(t *testing.T) {
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	if got := testAction("page", `window.testChild = window.open('about:blank', 'login'); !!window.testChild`); got != "true" {
		t.Fatalf("WebKit did not create a sign-in window: %s", got)
	}
	t.Cleanup(func() { testAction("page", "window.testChild?.close()") })
	until(t, 4*time.Second, "attached popup", func() bool {
		s := state(t)
		return s.Shared && s.Popup && testAction("popup", `!!window.opener`) == "true"
	})
	if testAction("popup", `typeof window.webkit?.messageHandlers?.launcher === 'undefined'`) != "true" {
		t.Fatal("popup can control launcher")
	}
	until(t, 3*time.Second, "popup protection", func() bool {
		testAction("check", "")
		return state(t).Busy
	})
	testAction("popup", `window.opener.postMessage('test','*'); window.close()`)
	until(t, 4*time.Second, "popup closed", func() bool {
		testAction("check", "")
		s := state(t)
		return !s.Busy && !s.Popup
	})
}

func TestFirstPartyHandoff(t *testing.T) {
	// Simulate returning to each origin in the same profile. Host-only
	// cookies must remain scoped even between adjacent Defender domains.
	hosts := []string{"login.microsoftonline.com", "example.access.mcas.ms", "inline.cdn.mcas.ms", "mcas-proxyweb.mcas.ms", workHost}
	for i, host := range hosts {
		fixture(t, host, `<main role="main">Test</main>`)
		if testAction("page", `document.cookie.includes("handOffFixture=")`) != "false" {
			t.Errorf("cookie crossed into %s", host)
		}
		testAction("page", fmt.Sprintf(`document.cookie="handOffFixture=%d; Secure; Path=/"`, i))
	}
	for i, host := range hosts {
		fixture(t, host, `<main role="main">Test</main>`)
		check := fmt.Sprintf(`document.cookie.includes("handOffFixture=%d")`, i)
		if testAction("page", check) != "true" {
			t.Errorf("missing first-party cookie on %s", host)
		}
		// Repeated tests share this in-memory profile until the process exits.
		testAction("page", `document.cookie="handOffFixture=; Max-Age=0; Secure; Path=/"`)
	}
}

func TestBlockedRedirectKeepsPage(t *testing.T) {
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	loads := state(t).Loads
	testAction("page", `location.assign("https://unknown.invalid/callback?code=do-not-display")`)
	waitStatus(t, session.Untrusted)
	until(t, 2*time.Second, "blocked host", func() bool {
		return testAction("ui", `document.getElementById('detail').textContent.includes('unknown.invalid') && !document.body.innerText.includes('do-not-display')`) == "true"
	})
	testAction("ui", `document.getElementById("primary").click()`)
	waitStatus(t, session.Running)
	if state(t).Loads != loads {
		t.Fatal("dismiss reloaded Teams")
	}
	testAction("page", `document.body.insertAdjacentHTML('afterbegin','<div role="alert">Session expired</div>')`)
	waitStatus(t, session.Expired)
}

func TestNetworkTransitions(t *testing.T) {
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	loads := state(t).Loads
	testAction("network", "0")
	t.Cleanup(func() { testAction("network", "1") })
	waitStatus(t, session.Offline)
	testAction("network", "1")
	waitStatus(t, session.Running)
	if state(t).Loads != loads {
		t.Fatal("interrupted a healthy page when the network returned")
	}
	testAction("network", "0")
	testAction("command", "reconnect")
	if s := state(t); s.Loads != loads || s.Status != session.Offline {
		t.Fatal("started an offline navigation", s)
	}
	testAction("network", "1")
	waitStatus(t, session.Running)
	if s := state(t); s.Loads != loads+1 || !s.Retried {
		t.Fatal("missed pending user reconnect", s)
	}
}

func TestUserCloseKeepsTeamsPage(t *testing.T) {
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	loads := state(t).Loads
	testAction("page", `window.fixturePage = 'current'`)
	for _, via := range []string{"button", "shortcut"} {
		if testAction("user-close", via) != "true" {
			t.Fatalf("close via %s did not hide the window", via)
		}
		if testAction("page", `window.fixturePage === 'current'`) != "true" || state(t).Loads != loads {
			t.Fatalf("close via %s replaced the page", via)
		}
	}
	testAction("page", `document.body.insertAdjacentHTML('afterbegin','<div role="alert">Trying to reconnect</div>')`)
	waitStatus(t, session.Disconnected)
}

func TestAccountPickerReconnect(t *testing.T) {
	fixture(t, "login.microsoftonline.com", `<button id="choose" onclick="this.hidden=true">Choose account</button>
		<div role="status">Waiting for verification</div>`)
	waitStatus(t, session.SigningIn)
	loads := state(t).Loads
	testAction("page", `document.getElementById('choose').click(); document.cookie='choiceFixture=present; Secure; Path=/'`)
	for _, response := range []string{"0", "1"} {
		if s := state(t); !s.Busy || s.Status != session.SigningIn || s.Retried || s.Loads != loads {
			t.Fatalf("account selection was interrupted %+v", s)
		}
		testAction("ui", `document.querySelector('.quick').click()`)
		until(t, 3*time.Second, "restart confirmation", func() bool { return state(t).Sheet })
		testAction("answer", response)
		until(t, 3*time.Second, "dismissed confirmation", func() bool { return !state(t).Sheet })
		if response == "0" && testAction("page", `document.getElementById('choose').hidden`) != "true" {
			t.Fatal("cancel lost verification progress")
		}
	}
	until(t, 6*time.Second, "fresh login page", func() bool {
		s := state(t)
		return s.Loads == loads+1 && s.Busy && s.Retried && s.Status == session.SigningIn &&
			testAction("page", `!document.getElementById('choose').hidden && document.cookie.includes('choiceFixture=present')`) == "true"
	})
	testAction("page", `document.cookie="choiceFixture=; Max-Age=0; Secure; Path=/"`)
}

func TestProtectedExpiry(t *testing.T) {
	if testing.Short() {
		t.Skip("real clock test")
	}
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	loads := state(t).Loads
	testAction("page", `document.body.insertAdjacentHTML("afterbegin",
		'<div id="errorText">AADSTS70043</div><input type="password">')`)
	waitStatus(t, session.Expired)
	// Leave the challenge visible past the startup and expiry thresholds.
	time.Sleep(25 * time.Second)
	if s := state(t); !s.Busy || s.Retried || s.Loads != loads || s.Status != session.Expired {
		t.Fatal("replaced sign-in challenge", s)
	}
	start := time.Now()
	testAction("page", `document.querySelector('input').remove()`)
	until(t, 18*time.Second, "a single fresh page after verification", func() bool {
		s := state(t)
		return s.Status == session.Running && s.Loads == loads+1 && s.Retried
	})
	if time.Since(start) < 9*time.Second {
		t.Fatal("expiry recovery did not give the page time to finish signing in")
	}
}

func TestRecoveryLayout(t *testing.T) {
	fixture(t, workHost, `<main role="main">Ready</main>`)
	waitStatus(t, session.Running)
	testAction("timer", "0")
	testAction("size", "780")
	t.Cleanup(func() {
		testAction("size", "1100")
		testAction("timer", "1")
	})
	for _, status := range []session.Status{session.Quiet, session.Uncertain, session.Expired, session.Disconnected,
		session.Untrusted, session.Stalled, session.Unresponsive, session.Blocked, session.Restricted, session.Offline} {
		result := testAction("ui", fmt.Sprintf(`(() => {
			for (const flags of [{}, {busy:true}, {retried:true}, {manual:true}, {pending:true}]) {
				window.render({status:%q, layout:'banner', host:'teams.cloud.microsoft.mcas.ms', proxy:true,
					stoppedHost:'mcas-proxyweb.mcas.ms', ...flags});
				const toolbar = document.querySelector('header');
				const row = document.querySelector('main');
				for (const parent of [toolbar, row]) {
					const box = parent.getBoundingClientRect();
					for (const node of parent.children) {
						if (!node.checkVisibility()) continue;
						const b = node.getBoundingClientRect();
						if (b.top < box.top || b.bottom > box.bottom || b.left < 0 || b.right > innerWidth)
							return [node.className, b.x, b.y, b.width, b.height, flags];
					}
				}
			}
			return true;
		})()`, status))
		if result != "true" {
			t.Errorf("%s overflows at minimum width: %s", status, result)
		}
	}
}
