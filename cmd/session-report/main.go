// Command session-report summarizes a local Teams diagnostic log. It does
// not open the app, inspect the WebKit profile or contact a service.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/adrianliechti/teams/internal/session"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: task report -- <session.log>")
		os.Exit(2)
	}
	file, err := os.Open(os.Args[1])
	if err == nil {
		err = report(os.Stdout, file)
		file.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type record struct {
	at     time.Time
	status session.Status
	site   string
	session.Sample
	automatic, tracksLive bool
}

// Only render known categories and numbers. A malformed file must never
// leak arbitrary input lines, URL components or other strings into a report.
func parse(line string) (record, bool) {
	var r record
	stamp, rest, _ := strings.Cut(line, " ")
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		// The first launcher builds logged only the local time.
		at, err = time.Parse(time.TimeOnly, stamp)
		if err != nil {
			return r, false
		}
	}
	r.at = at
	status, rest, _ := strings.Cut(rest, " ")
	r.status = session.Status(status)
	switch r.status {
	case session.Opening, session.SigningIn, session.Notice, session.Running,
		session.Disconnected, session.Expired, session.Uncertain, session.Quiet,
		session.Offline, session.Blocked, session.Restricted, session.Loop, session.Unsupported,
		session.Stalled, session.Unresponsive, session.LoadFailed, session.Crashed,
		session.Untrusted, session.Cleaning:
	case "": // Early logs included an initial event before the first load.
		r.status = session.Opening
	default:
		return r, false
	}
	fields := make(map[string]string)
	for pair := range strings.FieldsSeq(rest) {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" || value == "" || fields[key] != "" {
			return r, false
		}
		fields[key] = value
	}
	r.site = fields["site"]
	switch r.site {
	case "none", "teams", "identity", "defender", "other":
	default:
		return r, false
	}
	for key, dest := range map[string]*int{
		"ok": &r.OK, "rejected": &r.Rejected, "denied": &r.Denied,
		"failed": &r.Failed, "socketUp": &r.Opened, "socketDown": &r.Dropped,
	} {
		n, err := strconv.ParseUint(fields[key], 10, 31)
		if err != nil {
			return r, false
		}
		*dest = int(n)
	}
	for key, dest := range map[string]*bool{
		"ready": &r.Ready, "automatic": &r.automatic, "presenceDown": &r.PresenceDown,
	} {
		if fields[key] != "true" && fields[key] != "false" {
			return r, false
		}
		*dest = fields[key] == "true"
	}
	for _, key := range []string{"measured", "live"} {
		if value, ok := fields[key]; ok && value != "true" && value != "false" {
			return r, false
		}
	}
	r.Ready = r.Ready && r.status == session.Running && fields["measured"] != "false"
	r.Live = fields["live"] == "true"
	r.tracksLive = r.Live || fields["live"] == "false"
	return r, true
}

type totals struct {
	records, ok, rejected, denied, failed, opened, dropped, presence, automatic int
}

func (s *totals) add(r record) {
	s.records++
	s.ok += r.OK
	s.rejected += r.Rejected
	s.denied += r.Denied
	s.failed += r.Failed
	s.opened += r.Opened
	s.dropped += r.Dropped
	if r.PresenceDown {
		s.presence++
	}
	if r.automatic {
		s.automatic++
	}
}

func (s totals) print(w io.Writer, label string) {
	fmt.Fprintf(w, "\n%s  ·  Records %d\n", label, s.records)
	fmt.Fprintf(w, "  Successful responses %d  ·  Auth rejections %d  ·  Access denials %d  ·  Request failures %d\n", s.ok, s.rejected, s.denied, s.failed)
	fmt.Fprintf(w, "  Socket opens %d  ·  Abnormal closes %d  ·  Offline presence flags %d  ·  Automatic reconnects %d\n", s.opened, s.dropped, s.presence, s.automatic)
}

type gap struct{ from, to time.Time }

func (g *gap) observe(from, to time.Time) {
	if !from.IsZero() && to.Sub(from) > g.to.Sub(g.from) {
		g.from, g.to = from, to
	}
}

func (g gap) print(w io.Writer, name string) {
	if !g.from.IsZero() {
		fmt.Fprintf(w, "  Longest %s gap  %s (%s to %s)\n", name, g.to.Sub(g.from), g.from.Format(time.TimeOnly), g.to.Format(time.TimeOnly))
	}
}

func report(w io.Writer, input io.Reader) error {
	var start, ready, lastLive time.Time
	var prev record
	var before, after totals
	var records, live gap
	var liveIntervals int
	var tracksLive bool
	scanner := bufio.NewScanner(input)
	for line := 1; scanner.Scan(); line++ {
		r, ok := parse(scanner.Text())
		if !ok || (!prev.at.IsZero() && r.at.Before(prev.at)) {
			return fmt.Errorf("invalid session record or clock change at line %d", line)
		}
		if start.IsZero() {
			start = r.at
			layout := time.RFC3339
			if start.Year() == 0 {
				layout = time.TimeOnly
			}
			fmt.Fprintln(w, "Teams session", start.Format(layout))
		}
		if r.status != prev.status || r.site != prev.site || r.automatic {
			retry := ""
			if r.automatic {
				retry = "  automatic reconnect"
			}
			fmt.Fprintf(w, "  %s  %-14s %s%s\n", r.at.Format(time.TimeOnly), r.status, r.site, retry)
		}
		if r.Rejected+r.Denied+r.Failed+r.Opened+r.Dropped > 0 {
			fmt.Fprintf(w, "  %s  rejected=%d denied=%d failed=%d socketUp=%d socketDown=%d\n",
				r.at.Format(time.TimeOnly), r.Rejected, r.Denied, r.Failed, r.Opened, r.Dropped)
		}
		if ready.IsZero() && r.Ready {
			ready, lastLive = r.at, r.at
		}
		if ready.IsZero() {
			before.add(r)
		} else {
			after.add(r)
			if after.records > 1 {
				records.observe(prev.at, r.at)
			}
			tracksLive = tracksLive || r.tracksLive
			if r.Live {
				liveIntervals++
				live.observe(lastLive, r.at)
				lastLive = r.at
			}
		}
		prev = r
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if start.IsZero() {
		return errors.New("empty session log")
	}
	if ready.IsZero() {
		before.print(w, "No ready Teams page recorded")
		return nil
	}
	if before.records > 0 {
		before.print(w, "Before Teams was ready")
	}
	after.print(w, fmt.Sprintf("From first ready page %s to last record %s (%s)", ready.Format(time.TimeOnly), prev.at.Format(time.TimeOnly), prev.at.Sub(ready)))
	records.print(w, "recording")
	if tracksLive && liveIntervals > 0 {
		fmt.Fprintf(w, "  Intervals with incoming traffic %d  ·  Last seen at %s\n", liveIntervals, lastLive.Format(time.TimeOnly))
		live.observe(lastLive, prev.at)
		live.print(w, "live signal")
	} else if tracksLive {
		fmt.Fprintln(w, "  No incoming live traffic observed")
	} else {
		fmt.Fprintln(w, "  This log predates live traffic measurements")
	}
	return nil
}
