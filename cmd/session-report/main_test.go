package main

import (
	"strings"
	"testing"
)

const running = " running site=teams proxy=true protected=false retried=false automatic=false measured=true ready=true presenceDown=false ok=0 rejected=0 denied=0 failed=0 socketUp=0 socketDown=0 live=false\n"

func TestSeparateStartupAndRecovery(t *testing.T) {
	const date = "2026-12-30T"
	at := func(stamp, changes string) string {
		return date + stamp + "+01:00" + changes
	}
	log := at("08:00:00", strings.NewReplacer("running", "opening", "ready=true", "ready=false", "ok=0", "ok=11", "rejected=0", "rejected=4").Replace(running)) +
		at("08:02:00", running) +
		at("08:02:10", strings.NewReplacer("ok=0", "ok=12", "socketUp=0", "socketUp=1", "live=false", "live=true").Replace(running)) +
		at("08:02:25", strings.NewReplacer("running", "disconnected", "socketDown=0", "socketDown=1").Replace(running)) +
		at("08:02:50", strings.NewReplacer("running", "disconnected", "automatic=false", "automatic=true").Replace(running)) +
		at("08:03:00", strings.Replace(running, "live=false", "live=true", 1)) +
		at("08:04:00", running)
	var out strings.Builder
	if err := report(&out, strings.NewReader(log)); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"Successful responses 11  ·  Auth rejections 4", "08:02:50  disconnected   teams  automatic reconnect",
		"08:02:10  rejected=0 denied=0 failed=0 socketUp=1 socketDown=0",
		"From first ready page 08:02:00 to last record 08:04:00 (2m0s)",
		"Successful responses 12  ·  Auth rejections 0", "Socket opens 1  ·  Abnormal closes 1",
		"Automatic reconnects 1", "Intervals with incoming traffic 2", "Last seen at 08:03:00",
		"Longest live signal gap  1m0s", "Longest recording gap  1m0s",
	} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("missing %q in\n%s", s, out.String())
		}
	}
}

func TestNoReadyPageAndOlderLogs(t *testing.T) {
	legacy := strings.NewReplacer(" live=false", "", " measured=true", "").Replace(running)
	for line, want := range map[string]string{
		"10:00:00" + strings.Replace(legacy, "running", "", 1): "No ready Teams page recorded",
		"10:00:00" + legacy:              "predates live traffic measurements",
		"2026-12-30T10:00:00Z" + running: "No incoming live traffic observed",
		"2026-12-30T10:00:00Z" + strings.Replace(running, "measured=true", "measured=false", 1): "No ready Teams page recorded",
	} {
		var out strings.Builder
		if err := report(&out, strings.NewReader(line)); err != nil || !strings.Contains(out.String(), want) {
			t.Errorf("wanted %q, got %q, %v", want, out.String(), err)
		}
	}
}

func TestInvalidInputIsNeverEchoed(t *testing.T) {
	first := "2026-12-30T11:00:00Z" + running
	for _, bad := range []string{"", "sensitive", first + "2026-12-30T10:00:00Z" + running,
		strings.Replace(first, "site=teams", "site=sensitive", 1),
		strings.Replace(first, "running", "sensitive", 1),
		strings.Replace(first, "ok=0", "ok=sensitive", 1),
		strings.Replace(first, "ok=0", "ok=-1", 1),
		strings.Replace(first, "live=false", "live=sensitive", 1),
		strings.Replace(first, "live=false", "live=true live=false", 1),
	} {
		var out strings.Builder
		err := report(&out, strings.NewReader(bad))
		if err == nil || strings.Contains(out.String()+err.Error(), "sensitive") {
			t.Errorf("expected safe error, got %q %v", out.String(), err)
		}
	}
}
