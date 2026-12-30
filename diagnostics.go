package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/adrianliechti/teams/internal/session"
)

// Optional, short-lived diagnostics. No destinations, page text, timestamps
// from Microsoft, account identifiers, or URL components are written.
type diagnostics struct {
	out         io.WriteCloser
	until, last time.Time
	started     bool
	previous    string
	total       session.Sample
}

func openDiagnostics() diagnostics {
	return openDiagnosticsAt(os.Getenv("TEAMS_DIAGNOSTICS"))
}

func openDiagnosticsAt(path string) diagnostics {
	if !filepath.IsAbs(path) {
		return diagnostics{}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return diagnostics{}
	}
	return diagnostics{out: file, until: time.Now().Round(0).Add(3 * time.Hour)}
}

func (d *diagnostics) stop() {
	if d.out != nil {
		_ = d.out.Close()
	}
	*d = diagnostics{}
}

func (d *diagnostics) record(now time.Time, view session.View, s session.Sample, measured bool) {
	if d.out == nil || view.Status == "" {
		return
	}
	// Use wall time for the recording limit so sleep counts toward it.
	now = now.Round(0)
	if !now.Before(d.until) {
		d.stop()
		return
	}
	if !d.started && measured && s.Ready && view.Status == session.Running {
		d.started = true
		if cutoff := now.Add(2 * time.Hour); cutoff.Before(d.until) {
			d.until = cutoff
		}
	}
	kind := "none"
	switch session.Classify(view.Host) {
	case session.Teams:
		kind = "teams"
	case session.Identity:
		kind = "identity"
	case session.Defender:
		kind = "defender"
	default:
		if view.Host != "" {
			kind = "other"
		}
	}
	key := fmt.Sprintf("%s site=%s proxy=%t protected=%t retried=%t automatic=%t", view.Status, kind, view.Proxy, view.Busy, view.Retried, view.Auto)
	d.total.OK += s.OK
	d.total.Denied += s.Denied
	d.total.Failed += s.Failed
	d.total.Rejected += s.Rejected
	d.total.Opened += s.Opened
	d.total.Dropped += s.Dropped
	d.total.Live = d.total.Live || s.Live
	if d.previous == key && now.Sub(d.last) < 15*time.Second && s.Rejected+s.Denied+s.Dropped+s.Failed+s.Opened == 0 {
		return
	}
	d.previous, d.last = key, now
	_, err := fmt.Fprintf(d.out, "%s %s measured=%t ready=%t presenceDown=%t ok=%d rejected=%d denied=%d failed=%d socketUp=%d socketDown=%d live=%t\n",
		now.Format(time.RFC3339), key, measured, s.Ready, s.PresenceDown, d.total.OK, d.total.Rejected, d.total.Denied, d.total.Failed, d.total.Opened, d.total.Dropped, d.total.Live)
	d.total = session.Sample{}
	if err != nil {
		d.stop()
	}
}
