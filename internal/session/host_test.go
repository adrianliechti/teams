package session

import (
	"net/url"
	"slices"
	"testing"
)

func TestSites(t *testing.T) {
	for want, hosts := range map[Site][]string{
		Teams: {
			"teams.cloud.microsoft", "Teams.Microsoft.Com",
			"teams.microsoft.com.mcas.ms", "teams.cloud.microsoft.mcas.ms",
			"teams-cloud-microsoft.mcas.ms", "teams-microsoft-com.mcas.ms",
		},
		Identity: {
			"login.microsoftonline.com", "login.microsoft.com",
			"login.microsoftonline.com.mcas.ms", "login-microsoftonline-com.mcas.ms",
		},
		Defender: {
			"inline.cdn.mcas.ms", "mcas-proxyweb.mcas.ms",
			"company-test.access.mcas.ms", "company-name.access.rs-mcas.ms",
			"cookie.mcas.ms", "example.cookie.mcas.ms",
			"company.access.mcas-gov.us", "company.access.mcas-gov.ms",
		},
		Outside: {
			"", "other.example", "evil.teams.microsoft.com", "teams.microsoft.com.evil.test",
			"teams-microsoft-com", "inline.cdn.mcas.ms.evil", "fake.mcas-proxyweb.mcas.ms", "evil.mcas.ms", "evil.test.mcas.ms", "mcas.ms",
			"maliciousteams.cloud.microsoft.mcas.ms", "teams.cloud.microsoft.mcas.ms.evil.test",
			"company.access.mcas.ms.evil.tld", "a.b.access.mcas.ms", "blehaccess.mcas.ms",
			"-bad.access.mcas.ms", "bad_label.access.mcas.ms", "équipe.cookie.mcas.ms",
			".access.mcas.ms", "account@teams.cloud.microsoft",
			"login.microsoftonline.com:444", "login.microsoftonline.com.evil.tld",
			"teams.cloud.microsoft.mcas.ms.mcas.ms", "teams.microsoft.com.",
		},
	} {
		for _, candidate := range hosts {
			if got := Classify(candidate); got != want {
				t.Errorf("Classify(%q) = %d, want %d", candidate, got, want)
			}
		}
	}
}

func TestTeamsHosts(t *testing.T) {
	home, err := url.Parse(Home)
	if err != nil || home.Scheme != "https" || home.User != nil || home.Path != "/" ||
		home.RawQuery != "" || home.Fragment != "" || !slices.Contains(TeamsHosts(), home.Host) {
		t.Fatalf("home URL must be a clean HTTPS Teams entry point: %q", Home)
	}
	for _, host := range TeamsHosts() {
		if Classify(host) != Teams {
			t.Errorf("observer installed outside Teams: %s", host)
		}
	}
}
