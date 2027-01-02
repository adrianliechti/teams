package session

import "time"

// Only bounded, content-free observations cross from the Teams page.
// Counters cover the interval since the previous poll.
type Sample struct {
	Online       bool   `json:"online"`
	Ready        bool   `json:"ready"`
	Busy         bool   `json:"busy"`
	Hint         string `json:"hint"`
	PresenceDown bool   `json:"presenceDown"`
	OK           int    `json:"ok"`
	Rejected     int    `json:"rejected"`
	Failed       int    `json:"failed"`
	Denied       int    `json:"denied"`
	Dropped      int    `json:"dropped"`
	Opened       int    `json:"opened"`
	Live         bool   `json:"live"` // at least one incoming socket event, never its contents
}

type Status string

const (
	Opening      Status = "opening"
	Running      Status = "running"
	SigningIn    Status = "signing-in"
	Notice       Status = "notice"
	Disconnected Status = "disconnected"
	Expired      Status = "expired"
	Uncertain    Status = "uncertain"
	Quiet        Status = "quiet"
	Offline      Status = "offline"
	Blocked      Status = "blocked"
	Restricted   Status = "restricted" // Defender's own block page, which a fresh page can clear
	Loop         Status = "loop"
	Unsupported  Status = "unsupported"
	Stalled      Status = "stalled"
	Unresponsive Status = "unresponsive"
	LoadFailed   Status = "load-failed"
	Crashed      Status = "crashed"
	Untrusted    Status = "untrusted"
	Cleaning     Status = "cleaning"
)

const (
	// Give the client its own retry window, especially on wake or a VPN change.
	settleTime      = 20 * time.Second
	expiryGrace     = 9 * time.Second
	restrictedGrace = 9 * time.Second
	disconnectGrace = 24 * time.Second
	evidenceWindow  = 45 * time.Second
	healthyWindow   = 2 * time.Minute
	loadingTimeout  = 60 * time.Second

	// Only advise about silent loss after observing a steady stream of
	// incoming messages on this document. Quiet pages can be healthy.
	regularGap    = 90 * time.Second
	regularWindow = 3 * time.Minute
	quietWindow   = 5 * time.Minute
)

type View struct {
	Status       Status `json:"status"`
	Host         string `json:"host"`
	Proxy        bool   `json:"proxy"`
	Busy         bool   `json:"busy"`
	Retried      bool   `json:"retried"`
	Manual       bool   `json:"manual"`
	Auto         bool   `json:"auto"`    // a single request to replace a disconnected tab
	Pending      bool   `json:"pending"` // Teams will reopen once unless the user intervenes
	LastResponse int64  `json:"lastResponse,omitempty"`
	LastLive     int64  `json:"lastLive,omitempty"`
}

// Monitor is driven on the main thread. Navigation changes what we observe,
// but must not replenish the automatic retry budget.
type Monitor struct {
	site                              Site
	host                              string
	since, settleUntil, healthySince  time.Time
	status, documentError             Status
	suspect                           Status
	suspectSince, presenceSince       time.Time
	lastResponse, lastLive, lostSince time.Time
	inboundSince, lastInbound         time.Time
	history                           []observation
	trips                             []trip
	retried, offline, busy, manual    bool
	stopped, browserOffline, loaded   bool
	worked                            bool // Teams was ready in this tab, across navigations
}

type observation struct {
	at                                time.Time
	rejected, failed, denied, dropped int
}

type trip struct {
	at   time.Time
	site Site
}

func (m *Monitor) View() View {
	status := m.status
	if m.stopped && (status == Opening || status == SigningIn || status == Notice || status == Running || status == Stalled) {
		status = Untrusted
	}
	if (m.offline || m.browserOffline) && status != Cleaning {
		status = Offline
	}
	v := View{Status: status, Host: m.host, Proxy: Proxied(m.host),
		Busy: m.busy, Retried: m.retried, Manual: m.manual,
		Pending: status == Restricted && m.canReopen()}
	if !m.lastResponse.IsZero() {
		v.LastResponse = m.lastResponse.Unix()
	}
	if !m.lastLive.IsZero() {
		v.LastLive = m.lastLive.Unix()
	}
	return v
}

// A block that replaces a working Teams page can follow the daily sign-in
// renewal. Ask Defender again once. A first sign-in that is refused, or a
// second refusal, is the organization's answer and stays on screen.
func (m *Monitor) canReopen() bool { return m.worked && !m.retried && !m.manual }

func (m *Monitor) restrict(now time.Time, busy bool) View {
	// The block page has no form to protect. A popup or dialog still counts.
	m.busy = busy
	if m.suspect != Restricted || busy {
		m.resetEvidence()
		m.suspect, m.suspectSince = Restricted, now
	}
	m.status = Restricted
	if busy || !m.canReopen() || now.Sub(m.suspectSince) < restrictedGrace {
		return m.View()
	}
	m.retried = true
	view := m.View()
	view.Auto = true
	return view
}

// Start begins a new tab. A user who explicitly reconnects has already made
// the one retry. Don't surprise them with another reload a few seconds later.
func (m *Monitor) Start(now time.Time, retry bool) View {
	*m = Monitor{status: Opening, since: now, settleUntil: now.Add(settleTime),
		manual: m.manual, offline: m.offline, retried: retry}
	return m.View()
}

func (m *Monitor) SetManual(manual bool) View {
	m.manual = manual
	return m.View()
}

func (m *Monitor) Dismiss() View {
	if m.status == Quiet {
		// Wait for another established stream before warning again.
		m.inboundSince, m.lastInbound = time.Time{}, time.Time{}
		m.status, m.suspect = Running, ""
	} else {
		m.stopped = false
	}
	return m.View()
}

func (m *Monitor) resetEvidence() {
	m.suspect, m.suspectSince, m.presenceSince = "", time.Time{}, time.Time{}
	m.history = nil
	m.healthySince = time.Time{}
	m.lostSince = time.Time{}
}

// Network also handles wake/unlock. Stale observations from before sleep
// must not cause an immediate reconnect on the new network.
func (m *Monitor) Network(now time.Time, online bool) View {
	m.offline = !online
	m.browserOffline = false
	m.resetEvidence()
	m.settleUntil = now.Add(settleTime)
	return m.View()
}

// Count complete returns from Teams to sign-in. One legitimate sign-in can
// include both a Defender handoff and multiple identity and MFA pages.
func (m *Monitor) Navigate(now time.Time, host string, site Site, status int) View {
	for len(m.trips) > 0 && now.Sub(m.trips[0].at) > 90*time.Second {
		m.trips = m.trips[1:]
	}
	if (m.site == Teams && (site == Identity || site == Defender)) ||
		(m.site == Defender && site == Identity) {
		m.trips = append(m.trips, trip{now, site})
	}
	identityTrips := 0
	for _, t := range m.trips {
		if t.site == Identity {
			identityTrips++
		}
	}
	m.host, m.site, m.since, m.busy = host, site, now, site != Teams
	m.stopped, m.browserOffline, m.loaded = false, false, false
	m.settleUntil = now.Add(settleTime)
	m.lastResponse, m.lastLive = time.Time{}, time.Time{}
	m.inboundSince, m.lastInbound = time.Time{}, time.Time{}
	m.resetEvidence()
	m.documentError = ""
	switch {
	case status == 403:
		return m.Failure(Blocked)
	case identityTrips >= 4 || len(m.trips) >= 6:
		return m.Failure(Loop)
	case status >= 500 || status == 429:
		return m.Failure(LoadFailed)
	case status == 401:
		m.documentError = Expired
		m.status = Expired
	case site == Identity || site == Defender:
		m.status = SigningIn
	default:
		m.status = Opening
	}
	return m.View()
}

func (m *Monitor) Failure(status Status) View {
	if status == Untrusted {
		// The original Teams document may still be active. Keep checking it.
		m.stopped = true
		return m.View()
	}
	m.status, m.documentError = status, status
	m.resetEvidence()
	return m.View()
}

// A successful renewal cancels stale failures. A burst of 401s during initial
// startup, mixed with successful requests, is common behind Defender.
func (m *Monitor) record(now time.Time, s Sample) {
	if m.site != Teams {
		return
	}
	if s.OK > 0 {
		m.lastResponse = now
	}
	if s.Live || s.Opened > 0 {
		m.lastLive, m.lostSince = now, time.Time{}
	}
	if s.Live {
		if m.lastInbound.IsZero() || now.Sub(m.lastInbound) > regularGap {
			m.inboundSince = now
		}
		m.lastInbound = now
	}
	if now.Before(m.settleUntil) {
		return
	}
	if s.Dropped > 0 && m.lostSince.IsZero() {
		m.lostSince = now
	}
	for len(m.history) > 0 && now.Sub(m.history[0].at) > evidenceWindow {
		m.history = m.history[1:]
	}
	if s.OK > 0 || s.Live || s.Opened > 0 {
		for i := range m.history {
			o := &m.history[i]
			o.failed, o.rejected = 0, 0
			if s.Live || s.Opened > 0 {
				o.dropped = 0
			}
			if s.Denied == 0 {
				o.denied = 0
			}
		}
		// A mixed response is inconclusive. Wait for repeated rejections
		// without any sign of recovery before reopening the page.
		s.Rejected = 0
	}
	if s.Rejected+s.Denied+s.Failed+s.Dropped == 0 {
		return
	}
	// Activation and a timer can poll in the same second. Bound the
	// history to at most one entry per second of the evidence window.
	if len(m.history) == 0 || now.Sub(m.history[len(m.history)-1].at) >= time.Second {
		m.history = append(m.history, observation{at: now})
	}
	o := &m.history[len(m.history)-1]
	o.rejected += s.Rejected
	o.failed += s.Failed
	o.denied += s.Denied
	o.dropped += s.Dropped
}

// Silence or an offline profile badge alone does not prove that Teams has
// lost its session. A user can deliberately choose to appear offline.
func (m *Monitor) evidence(now time.Time, s Sample) Status {
	if s.PresenceDown {
		if m.presenceSince.IsZero() {
			m.presenceSince = now
		}
	} else {
		m.presenceSince = time.Time{}
	}
	var rejected, failed, denied, dropped int
	var firstReject, lastReject, firstFailure, lastFailure time.Time
	m.record(now, s)
	for _, o := range m.history {
		dropped += o.dropped
		if o.rejected > 0 {
			if rejected == 0 {
				firstReject = o.at
			}
			rejected += o.rejected
			lastReject = o.at
		}
		if o.failed > 0 {
			if failed == 0 {
				firstFailure = o.at
			}
			failed += o.failed
			lastFailure = o.at
		}
		denied += o.denied
	}
	switch {
	case s.Hint == "expired" || m.documentError == Expired:
		return Expired
	case rejected >= 3 && lastReject.Sub(firstReject) >= 5*time.Second && now.Sub(lastReject) < 20*time.Second:
		return Expired
	case s.Hint == "disconnected":
		return Disconnected
	case dropped >= 2 || (dropped > 0 && s.PresenceDown):
		return Disconnected
	case failed >= 3 && lastFailure.Sub(firstFailure) >= 5*time.Second && now.Sub(lastFailure) < 30*time.Second && (s.PresenceDown || dropped > 0):
		return Disconnected
	case denied >= 3 || (s.PresenceDown && now.Sub(m.presenceSince) >= 45*time.Second):
		return Uncertain
	case !m.lostSince.IsZero() && now.Sub(m.lostSince) >= 90*time.Second:
		return Uncertain
	case m.loaded && !m.busy && m.lastInbound.Sub(m.inboundSince) >= regularWindow &&
		now.Sub(m.lastInbound) >= quietWindow && now.Sub(m.settleUntil) >= quietWindow:
		// HTTP requests may keep succeeding even when live updates stop.
		// Start a full grace period after wake or network restoration.
		return Quiet
	}
	return ""
}

func (m *Monitor) Poll(now time.Time, s Sample) View {
	wasBusy := m.busy
	m.busy = s.Busy || m.site != Teams || s.Hint == "sign-in"
	if m.browserOffline && s.Online {
		m.settleUntil = now.Add(settleTime)
	}
	m.browserOffline = !s.Online
	if m.offline || !s.Online {
		m.resetEvidence()
		return m.View()
	}
	switch m.documentError {
	case Blocked, Loop, Unsupported, LoadFailed, Crashed, Cleaning:
		return m.View()
	}
	switch s.Hint {
	case "blocked":
		return m.Failure(Blocked)
	case "loop":
		return m.Failure(Loop)
	case "unsupported":
		return m.Failure(Unsupported)
	case "notice":
		if m.site == Defender {
			m.resetEvidence()
			m.status = Notice
			return m.View()
		}
	case "restricted":
		if m.site == Defender {
			return m.restrict(now, s.Busy)
		}
	case "sign-in":
		m.resetEvidence()
		m.status = SigningIn
		return m.View()
	}
	issue := m.evidence(now, s)
	switch {
	case issue != "":
		m.healthySince = time.Time{}
		// When a form, call or draft closes, allow a full recovery
		// interval before acting on errors observed while it was open.
		if m.suspect != issue || wasBusy {
			m.suspect, m.suspectSince = issue, now
		}
		m.status = issue
		grace := disconnectGrace
		if issue == Expired {
			grace = expiryGrace
		}
		// Only a Teams document can be restarted automatically. Leave
		// challenges, forms, calls, drafts and sign-in windows untouched.
		if (issue == Expired || issue == Disconnected) && m.site == Teams && !m.retried && !m.manual &&
			!m.busy && !now.Before(m.settleUntil) && now.Sub(m.suspectSince) >= grace {
			m.retried = true
			view := m.View()
			view.Auto = true
			return view
		}
	case m.site == Identity || m.site == Defender:
		m.status = SigningIn
	case s.Ready || m.loaded:
		// Teams can hide its app bar while idle or in a dialog. Once
		// loaded, missing controls alone don't indicate a stalled page.
		m.loaded, m.worked = true, true
		m.suspect = ""
		m.status = Running
		if !s.Ready {
			m.healthySince = time.Time{}
			break
		}
		if m.healthySince.IsZero() {
			m.healthySince = now
		}
		if now.Sub(m.healthySince) >= healthyWindow && (s.OK > 0 || s.Opened > 0 || s.Live) {
			m.retried = false
			m.trips = nil
		}
	case now.Sub(m.since) >= loadingTimeout:
		m.suspect = ""
		m.healthySince = time.Time{}
		m.status = Stalled
	default:
		m.suspect = ""
		m.healthySince = time.Time{}
		m.status = Opening
	}
	return m.View()
}
