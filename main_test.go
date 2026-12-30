package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/teams/internal/session"
)

func TestLocalAssetsOnly(t *testing.T) {
	server := frontend()
	for _, url := range []string{"/", "/app.js", "/app.css", "/mark.svg"} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != 200 || rec.Body.Len() == 0 || rec.Header().Get("Referrer-Policy") != "no-referrer" ||
			!strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
			rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("asset %q: status %d headers %v", url, rec.Code, rec.Header())
		}
	}
	for _, path := range []string{"/probe.js", "/network.js", "/web/probe.js", "/command", "/auth", "/../go.mod", "/build/logs/session.log"} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == 200 {
			t.Errorf("unexpected public asset: %q", path)
		}
	}
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Error("local page accepts POST")
	}
	if net := networkScript(); strings.Contains(net, "__TEAMS_HOSTS__") || !strings.Contains(net, "teams.cloud.microsoft.mcas.ms") {
		t.Error("missing proxy hosts in observer")
	}
}

func TestPrivateLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.log")
	t.Setenv("TEAMS_DIAGNOSTICS", "")
	if openDiagnostics().out != nil {
		t.Fatal("unexpected logging without opt-in")
	}
	t.Setenv("TEAMS_DIAGNOSTICS", "relative-file")
	if openDiagnostics().out != nil {
		t.Fatal("accepted a relative logging path")
	}
	t.Setenv("TEAMS_DIAGNOSTICS", path)
	d := openDiagnostics()
	if d.out == nil {
		t.Fatal("could not open diagnostics")
	}
	defer d.out.Close()
	if openDiagnostics().out != nil {
		t.Fatal("overwrote an existing log")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0077 != 0 {
		t.Fatalf("log accessible to others: %v", perm)
	}
	now := time.Now().Round(0)
	d.record(now, session.View{}, session.Sample{}, false)
	d.record(now, session.View{Status: session.SigningIn, Host: "secret-tenant.access.mcas.ms", Proxy: true}, session.Sample{}, false)
	view := session.View{Status: session.Running, Host: "teams.cloud.microsoft.mcas.ms", Proxy: true}
	start := now.Add(30 * time.Second)
	d.record(start, view, session.Sample{Ready: true, Hint: "secret-token", Opened: 1}, true)
	d.record(start.Add(3*time.Second), view, session.Sample{Ready: true, OK: 4, Live: true}, true)
	d.record(start.Add(6*time.Second), view, session.Sample{Ready: true, OK: 5}, true)
	d.record(start.Add(9*time.Second), view, session.Sample{Ready: true, Rejected: 1}, true)
	d.record(start.Add(time.Minute), view, session.Sample{Ready: true, OK: 3}, true)
	d.record(start.Add(2*time.Hour), view, session.Sample{Ready: true, OK: 99}, true)
	if d.out != nil {
		t.Fatal("log not closed after two hours")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	if strings.Count(log, "\n") != 4 || strings.Contains(log, "secret") || strings.Contains(log, "mcas.ms") ||
		!strings.Contains(log, "site=defender") || !strings.Contains(log, "ok=9 rejected=1") ||
		!strings.Contains(log, "live=true") || strings.Contains(log, "ok=99") {
		t.Errorf("unexpected log:\n%s", log)
	}
}

func TestLogDeadlineRegardlessOfSignIn(t *testing.T) {
	t.Setenv("TEAMS_DIAGNOSTICS", filepath.Join(t.TempDir(), "events.log"))
	now := time.Now()
	d := openDiagnostics()
	if d.out == nil {
		t.Fatal("missing log")
	}
	defer d.out.Close()
	d.record(now.Add(90*time.Minute), session.View{Status: session.Running}, session.Sample{Ready: true}, true)
	d.record(now.Add(3*time.Hour+time.Second), session.View{Status: session.Running}, session.Sample{Ready: true}, true)
	if d.out != nil {
		t.Error("logging exceeded absolute three-hour cap")
	}
}
