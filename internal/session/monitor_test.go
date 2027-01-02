package session

import (
	"testing"
	"time"
)

var epoch = time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
var ready = Sample{Online: true, Ready: true}

func at(seconds int) time.Time { return epoch.Add(time.Duration(seconds) * time.Second) }

func active() *Monitor {
	m := &Monitor{}
	m.Start(at(0), false)
	m.Navigate(at(1), "teams.cloud.microsoft.mcas.ms", Teams, 200)
	m.Poll(at(2), ready)
	return m
}

func expect(t *testing.T, got View, status Status, auto bool) {
	t.Helper()
	if got.Status != status || got.Auto != auto {
		t.Fatalf("got %+v, want %s with auto=%t", got, status, auto)
	}
}

func TestLoggedInButDisconnected(t *testing.T) {
	m := active()
	banner := ready
	banner.Hint = "disconnected"
	expect(t, m.Poll(at(60), banner), Disconnected, false)
	expect(t, m.Poll(at(76), banner), Disconnected, false)
	expect(t, m.Poll(at(77), ready), Running, false)
	expect(t, m.Poll(at(80), banner), Disconnected, false)
	expect(t, m.Poll(at(103), banner), Disconnected, false)
	expect(t, m.Poll(at(104), banner), Disconnected, true)
	expect(t, m.Poll(at(105), banner), Disconnected, false)

	m.Start(at(105), true)
	m.Navigate(at(106), "teams.cloud.microsoft", Teams, 200)
	for _, sec := range []int{107, 135, 300, 3600} {
		expect(t, m.Poll(at(sec), banner), Disconnected, false)
	}
}

func TestBudgetReplenishesOnlyAfterHealthyActivity(t *testing.T) {
	m := active()
	m.Start(at(10), true)
	m.Navigate(at(11), "teams.cloud.microsoft", Teams, 200)
	m.Poll(at(13), ready)
	tick := ready
	tick.OK = 1
	if !m.Poll(at(120), tick).Retried || !m.Poll(at(134), ready).Retried {
		t.Error("renewed budget on a short session or idle UI")
	}
	if m.Poll(at(135), tick).Retried {
		t.Error("never replenished budget after sustained recovery")
	}
}

func TestNetworkUnavailable(t *testing.T) {
	m := active()
	banner := ready
	banner.Hint = "disconnected"
	m.Poll(at(45), banner)
	expect(t, m.Network(at(60), false), Offline, false)
	expect(t, m.Poll(at(115), banner), Offline, false)
	m.Network(at(120), true)
	expect(t, m.Poll(at(121), banner), Disconnected, false)
	expect(t, m.Poll(at(143), banner), Disconnected, false)
	expect(t, m.Poll(at(144), ready), Running, false)

	browserOffline := banner
	browserOffline.Online = false
	expect(t, m.Poll(at(200), browserOffline), Offline, false)
	expect(t, m.Poll(at(245), browserOffline), Offline, false)
	expect(t, m.Poll(at(246), ready), Running, false)
}

func TestSignInAndMFAAreNeverReplaced(t *testing.T) {
	m := active()
	for i := range 12 {
		expect(t, m.Navigate(at(50+i), "login.microsoftonline.com", Identity, 200), SigningIn, false)
	}
	for _, site := range []Site{Identity, Defender} {
		m.Navigate(at(64), "", site, 200)
		// A response from the page before the account picker or MFA
		// controls appear must remain protected, even if it looks ready.
		if v := m.Poll(at(65), ready); v.Status != SigningIn || !v.Busy || v.Auto {
			t.Fatal("unprotected sign-in handoff", v)
		}
		for _, sec := range []int{66, 90, 150} {
			expect(t, m.Poll(at(sec), Sample{Online: true, Hint: "expired"}), Expired, false)
		}
	}
	m.Navigate(at(160), "teams.cloud.microsoft", Teams, 200)
	expect(t, m.Poll(at(220), Sample{Online: true, Hint: "sign-in"}), SigningIn, false)
	expect(t, m.Poll(at(260), Sample{Online: true, Hint: "sign-in"}), SigningIn, false)
}

func TestRedirectLoop(t *testing.T) {
	m := active()
	for round := range 4 {
		m.Navigate(at(30+round*5), "teams.microsoft.com", Teams, 200)
		view := m.Navigate(at(31+round*5), "login.microsoftonline.com", Identity, 200)
		if round < 3 {
			expect(t, view, SigningIn, false)
		} else {
			expect(t, view, Loop, false)
		}
	}
	m = active()
	for round := range 6 {
		m.Navigate(at(30+round*100), "teams.microsoft.com", Teams, 200)
		expect(t, m.Navigate(at(31+round*100), "login.microsoftonline.com", Identity, 200), SigningIn, false)
	}
}

func TestRequestsAndSocket(t *testing.T) {
	m := active()
	auth := ready
	auth.Rejected = 5
	expect(t, m.Poll(at(60), auth), Running, false)
	expect(t, m.Poll(at(61), auth), Running, false)
	expect(t, m.Poll(at(66), auth), Expired, false)
	expect(t, m.Poll(at(75), auth), Expired, true)

	m = active()
	socket := ready
	socket.Dropped = 1
	expect(t, m.Poll(at(60), socket), Running, false)
	expect(t, m.Poll(at(66), socket), Disconnected, false)
	reopened := ready
	reopened.Opened = 1
	expect(t, m.Poll(at(70), reopened), Running, false)
	expect(t, m.Poll(at(130), ready), Running, false)

	m = active()
	down := ready
	down.PresenceDown = true
	down.Failed = 2
	expect(t, m.Poll(at(70), down), Running, false)
	expect(t, m.Poll(at(76), down), Disconnected, false)
	expect(t, m.Poll(at(100), down), Disconnected, true)
}

func TestManualModeAndProtectedActivity(t *testing.T) {
	for _, hint := range []string{"expired", "disconnected"} {
		for _, busy := range []bool{true, false} {
			m := active()
			m.SetManual(!busy)
			s := Sample{Ready: true, Online: true, Busy: busy, Hint: hint}
			for _, sec := range []int{10, 70, 190} {
				view := m.Poll(at(sec), s)
				expect(t, view, Status(hint), false)
				if view.Busy != busy || view.Manual == busy || view.Retried {
					t.Fatalf("bad guard state %+v", view)
				}
			}
		}
	}
}

func TestWeakSignalsNeverRestart(t *testing.T) {
	for _, s := range []Sample{
		{Ready: true, Online: true, PresenceDown: true},
		{Ready: true, Online: true, Denied: 4},
		{Ready: true, Online: true, Failed: 5},
		ready,
	} {
		m := active()
		for seconds := 30; seconds < 7200; seconds += 3 {
			v := m.Poll(at(seconds), s)
			if v.Auto || v.Retried {
				t.Fatalf("weak signal triggered retry after %ds: %+v", seconds, v)
			}
		}
		if len(m.history) > 16 {
			t.Error("history grew unbounded")
		}
	}
}

func TestRecoveryWaitsForProtectedWorkToFinish(t *testing.T) {
	m := active()
	s := Sample{Ready: true, Online: true, Busy: true, Hint: "expired"}
	expect(t, m.Poll(at(60), s), Expired, false)
	expect(t, m.Poll(at(180), s), Expired, false)
	s.Busy = false
	expect(t, m.Poll(at(183), s), Expired, false)
	expect(t, m.Poll(at(191), s), Expired, false)
	expect(t, m.Poll(at(192), s), Expired, true)
}

func TestProtectionAndHttpOutcomes(t *testing.T) {
	for code, want := range map[int]Status{200: Opening, 401: Expired, 403: Blocked, 429: LoadFailed, 502: LoadFailed} {
		m := active()
		expect(t, m.Navigate(at(40), "teams.cloud.microsoft", Teams, code), want, false)
		if want == Blocked || want == LoadFailed {
			expect(t, m.Poll(at(50), ready), want, false)
			expect(t, m.Poll(at(90), Sample{Online: true, Hint: "expired"}), want, false)
		}
	}
	for _, hint := range []string{"blocked", "unsupported", "loop"} {
		m := active()
		expect(t, m.Poll(at(50), Sample{Online: true, Hint: hint}), Status(hint), false)
		expect(t, m.Poll(at(150), ready), Status(hint), false)
	}
	m := active()
	m.Navigate(at(100), "teams.cloud.microsoft", Teams, 200)
	expect(t, m.Poll(at(110), Sample{Online: true}), Opening, false)
	expect(t, m.Poll(at(180), Sample{Online: true}), Stalled, false)
	expect(t, m.Poll(at(185), ready), Running, false)
}

func TestWakeDoesNotUseOldEvidence(t *testing.T) {
	m := active()
	s := Sample{Online: true, Hint: "expired"}
	expect(t, m.Poll(at(50), s), Expired, false)
	m.Network(at(6000), true)
	expect(t, m.Poll(at(6001), s), Expired, false)
	expect(t, m.Poll(at(6012), s), Expired, false)
	expect(t, m.Poll(at(6015), ready), Running, false)
}

func TestDefenderHandoff(t *testing.T) {
	m := &Monitor{}
	m.Start(at(0), false)
	// Startup can include several returns to Entra and responses with
	// different outcomes before a single live socket is established.
	for i, host := range []string{
		"teams.cloud.microsoft", "login.microsoftonline.com",
		"company.access.mcas.ms", "inline.cdn.mcas.ms",
		"teams.cloud.microsoft.mcas.ms", "mcas-proxyweb.mcas.ms",
		"teams.cloud.microsoft.mcas.ms", "login.microsoftonline.com",
		"teams.cloud.microsoft.mcas.ms",
	} {
		v := m.Navigate(at(20+i), host, Classify(host), 200)
		if v.Status == Loop || v.Status == Untrusted || v.Auto {
			t.Fatalf("%s interrupted normal handoff: %+v", host, v)
		}
	}
	expect(t, m.Poll(at(33), Sample{Online: true, OK: 9, Rejected: 2}), Opening, false)
	expect(t, m.Poll(at(36), Sample{Online: true, OK: 2, Rejected: 2}), Opening, false)
	v := m.Poll(at(42), Sample{Online: true, Ready: true, OK: 12, Opened: 1})
	expect(t, v, Running, false)
	if !v.Proxy || v.LastResponse != at(42).Unix() || v.LastLive != at(42).Unix() {
		t.Error(v)
	}
	expect(t, m.Poll(at(60), ready), Running, false)
}

func TestDefenderLoop(t *testing.T) {
	m := active()
	for i := range 6 {
		m.Navigate(at(10+i*4), "teams.cloud.microsoft.mcas.ms", Teams, 200)
		v := m.Navigate(at(11+i*4), "mcas-proxyweb.mcas.ms", Defender, 200)
		if i == 5 {
			expect(t, v, Loop, false)
		} else {
			expect(t, v, SigningIn, false)
		}
	}
}

func TestAutomaticRecoveryCancelledByService(t *testing.T) {
	for _, recovered := range []Sample{
		{Online: true, Ready: true, OK: 1},
		{Online: true, Ready: true, OK: 2, Rejected: 1},
		{Online: true, Ready: true, Live: true},
		{Online: true, Ready: true, Opened: 1},
	} {
		m := active()
		fail := Sample{Ready: true, Online: true, Rejected: 2}
		expect(t, m.Poll(at(60), fail), Running, false)
		expect(t, m.Poll(at(66), fail), Expired, false)
		expect(t, m.Poll(at(72), recovered), Running, false)
		expect(t, m.Poll(at(75), ready), Running, false)
		expect(t, m.Poll(at(76), fail), Running, false)
	}
}

func TestSingleSocketLossIsAmbiguous(t *testing.T) {
	m := active()
	s := ready
	s.Dropped = 1
	expect(t, m.Poll(at(50), s), Running, false)
	expect(t, m.Poll(at(95), ready), Running, false)
	expect(t, m.Poll(at(140), ready), Uncertain, false)
	expect(t, m.Poll(at(700), ready), Uncertain, false)
	live := ready
	live.Live = true
	expect(t, m.Poll(at(710), live), Running, false)
	expect(t, m.Poll(at(900), ready), Running, false)
}

func steady(t *testing.T) *Monitor {
	t.Helper()
	m := active()
	for _, sec := range []int{30, 75, 120, 165, 210} {
		expect(t, m.Poll(at(sec), Sample{Online: true, Ready: true, Live: true}), Running, false)
	}
	return m
}

func TestSilentLossOffersOneManualWarning(t *testing.T) {
	m := steady(t)
	httpOK := ready
	httpOK.OK = 2
	expect(t, m.Poll(at(509), httpOK), Running, false)
	expect(t, m.Poll(at(510), httpOK), Quiet, false)
	expect(t, m.Poll(at(710), httpOK), Quiet, false)
	if m.View().Retried {
		t.Fatal("quiet connection used up the retry")
	}
	expect(t, m.Dismiss(), Running, false)
	expect(t, m.Poll(at(9000), httpOK), Running, false)
	for _, sec := range []int{9010, 9070, 9130, 9190} {
		expect(t, m.Poll(at(sec), Sample{Online: true, Ready: true, Live: true}), Running, false)
	}
	expect(t, m.Poll(at(9490), ready), Quiet, false)
	expect(t, m.Poll(at(9491), Sample{Online: true, Ready: true, Live: true}), Running, false)
}

func TestQuietNeedsPreviouslyRegularTraffic(t *testing.T) {
	m := active()
	for _, sec := range []int{70, 75, 200, 205, 900, 901} {
		expect(t, m.Poll(at(sec), Sample{Online: true, Ready: true, Live: true}), Running, false)
	}
	expect(t, m.Poll(at(1700), ready), Running, false)
	m = steady(t)
	m.Navigate(at(300), "teams.cloud.microsoft", Teams, 200)
	expect(t, m.Poll(at(303), ready), Running, false)
	expect(t, m.Poll(at(3300), ready), Running, false)
}

func TestQuietAfterWakeAndStrongerEvidence(t *testing.T) {
	m := steady(t)
	m.Network(at(5000), true)
	expect(t, m.Poll(at(5319), ready), Running, false)
	expect(t, m.Poll(at(5320), Sample{Online: true, Ready: true, Busy: true}), Running, false)
	expect(t, m.Poll(at(5321), ready), Quiet, false)
	expired := Sample{Online: true, Ready: true, Hint: "expired"}
	expect(t, m.Poll(at(5340), expired), Expired, false)
	expect(t, m.Poll(at(5349), expired), Expired, true)
}

func TestRedirectDoesNotDisableMonitoring(t *testing.T) {
	m := active()
	expect(t, m.Failure(Untrusted), Untrusted, false)
	expect(t, m.Poll(at(2), ready), Untrusted, false)
	expect(t, m.Dismiss(), Running, false)
	m.Failure(Untrusted)
	bad := ready
	bad.Hint = "expired"
	expect(t, m.Poll(at(100), bad), Expired, false)
	expect(t, m.Navigate(at(105), "teams.cloud.microsoft", Teams, 200), Opening, false)
	expect(t, m.Poll(at(110), ready), Running, false)
}

func TestTemporarilyHiddenInterface(t *testing.T) {
	m := active()
	s := Sample{Online: true}
	expect(t, m.Poll(at(300), s), Running, false)
	expect(t, m.Poll(at(365), s), Running, false)
	expect(t, m.Poll(at(370), ready), Running, false)
	m.Navigate(at(400), "teams.cloud.microsoft", Teams, 200)
	expect(t, m.Poll(at(401), s), Opening, false)
	expect(t, m.Poll(at(461), s), Stalled, false)
}

func TestRepeatedFocusDoesNotGrowEvidence(t *testing.T) {
	m := active()
	for i := range 10000 {
		m.Poll(at(45).Add(time.Duration(i)*time.Millisecond), Sample{Online: true, Ready: true, Denied: 1})
	}
	if len(m.history) > 10 {
		t.Errorf("kept %d samples in ten seconds", len(m.history))
	}
}

func TestAccessRedirectLoopWithoutTeams(t *testing.T) {
	var m Monitor
	m.Start(at(0), false)
	for i := range 4 {
		m.Navigate(at(2*i+1), "example.access.mcas.ms", Defender, 200)
		m.Navigate(at(2*i+2), "login.microsoftonline.com", Identity, 200)
	}
	expect(t, m.View(), Loop, false)
}

func TestDefenderNoticeOnlyOnDefender(t *testing.T) {
	m := active()
	s := Sample{Online: true, Ready: true, Hint: "notice"}
	expect(t, m.Poll(at(50), s), Running, false)
	m.Navigate(at(60), "example.access.mcas.ms", Defender, 200)
	v := m.Poll(at(61), s)
	expect(t, v, Notice, false)
	if !v.Busy {
		t.Error("Defender notice unprotected")
	}
}

var refused = Sample{Online: true, Hint: "restricted"}

// renewal follows the redirects seen when the daily sign-in expired.
func renewal(m *Monitor, sec int) {
	m.Navigate(at(sec), "login.microsoftonline.com", Identity, 200)
	m.Navigate(at(sec), "example.access.mcas.ms", Defender, 200)
}

func TestBlockAfterRenewalReopensOnce(t *testing.T) {
	m := active()
	renewal(m, 86000)
	v := m.Poll(at(86003), refused)
	expect(t, v, Restricted, false)
	if !v.Pending || v.Busy {
		t.Fatalf("recovery not announced: %+v", v)
	}
	expect(t, m.Poll(at(86011), refused), Restricted, false)
	v = m.Poll(at(86012), refused)
	expect(t, v, Restricted, true)
	if v.Pending || !v.Retried {
		t.Fatalf("retry not spent: %+v", v)
	}

	// Defender refuses the fresh page too. Leave its answer on screen.
	m.Start(at(86012), true)
	renewal(m, 86014)
	for _, sec := range []int{86016, 86040, 90000} {
		if v := m.Poll(at(sec), refused); v.Auto || v.Pending || v.Status != Restricted {
			t.Fatalf("retried a second time: %+v", v)
		}
	}
}

func TestReopenedPageNeedsHealthyTimeBeforeAnotherRetry(t *testing.T) {
	m := active()
	m.Start(at(100), true)
	m.Navigate(at(101), "teams.cloud.microsoft.mcas.ms", Teams, 200)
	tick := ready
	tick.OK = 1
	expect(t, m.Poll(at(103), tick), Running, false)
	renewal(m, 110)
	m.Poll(at(112), refused)
	expect(t, m.Poll(at(200), refused), Restricted, false)

	m.Navigate(at(210), "teams.cloud.microsoft.mcas.ms", Teams, 200)
	m.Poll(at(212), tick)
	m.Poll(at(340), tick)
	renewal(m, 400)
	m.Poll(at(402), refused)
	expect(t, m.Poll(at(411), refused), Restricted, true)
}

func TestGenuineBlockIsNeverRetried(t *testing.T) {
	m := &Monitor{}
	m.Start(at(0), false)
	renewal(m, 1)
	for _, sec := range []int{3, 15, 60, 7200} {
		if v := m.Poll(at(sec), refused); v.Auto || v.Pending || v.Retried || v.Status != Restricted {
			t.Fatalf("retried a refused first sign-in: %+v", v)
		}
	}
}

func TestBlockRecoveryCanBeHeldBack(t *testing.T) {
	m := active()
	m.SetManual(true)
	renewal(m, 50)
	m.Poll(at(52), refused)
	if v := m.Poll(at(500), refused); v.Auto || v.Pending || v.Retried {
		t.Fatalf("ignored manual mode: %+v", v)
	}

	// A dialog or sign-in window stays open, then gets a full grace period.
	m = active()
	renewal(m, 50)
	busy := refused
	busy.Busy = true
	expect(t, m.Poll(at(52), busy), Restricted, false)
	expect(t, m.Poll(at(100), busy), Restricted, false)
	expect(t, m.Poll(at(103), refused), Restricted, false)
	expect(t, m.Poll(at(108), refused), Restricted, false)
	expect(t, m.Poll(at(109), refused), Restricted, true)

	m = active()
	renewal(m, 50)
	m.Poll(at(52), refused)
	expect(t, m.Network(at(55), false), Offline, false)
	expect(t, m.Poll(at(90), refused), Offline, false)
	m.Network(at(100), true)
	expect(t, m.Poll(at(101), refused), Restricted, false)
	expect(t, m.Poll(at(110), refused), Restricted, true)
}

func TestBlockPageOnlyOnDefender(t *testing.T) {
	m := active()
	s := ready
	s.Hint = "restricted"
	expect(t, m.Poll(at(50), s), Running, false)
	expect(t, m.Poll(at(90), s), Running, false)
}
