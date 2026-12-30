// Package session classifies Teams navigation and watches for failed connections.
// It never needs an account, a token, or the contents of a message.
package session

import "strings"

const Home = "https://teams.cloud.microsoft/"

type Site int

const (
	Outside Site = iota
	Teams
	Identity
	Defender
)

// MCAS rewrites the host. Recognize the protected site as well as the
// suffix. An arbitrary site behind the same proxy is not a Teams origin.
var suffixes = []string{".mcas.ms", ".rs-mcas.ms", ".mcas-gov.us", ".mcas-gov.ms"}

func unproxy(host string) (string, bool) {
	for _, suffix := range suffixes {
		if name, ok := strings.CutSuffix(host, suffix); ok {
			return name, true
		}
	}
	return host, false
}

func Proxied(host string) bool {
	_, ok := unproxy(strings.ToLower(host))
	return ok
}

// TeamsHosts limits the page-world network observer to work Teams itself.
func TeamsHosts() []string {
	var hosts []string
	for _, name := range []string{"teams.cloud.microsoft", "teams.microsoft.com"} {
		hosts = append(hosts, name)
		for _, suffix := range suffixes {
			hosts = append(hosts, name+suffix, strings.ReplaceAll(name, ".", "-")+suffix)
		}
	}
	return hosts
}

// Classify is called with the canonical hostname from WebKit. The navigation
// delegate separately enforces HTTPS, the default port and no URL credentials.
func Classify(host string) Site {
	base, proxy := unproxy(strings.ToLower(host))
	switch base {
	case "teams.cloud.microsoft", "teams.microsoft.com":
		return Teams
	case "login.microsoftonline.com", "login.microsoft.com", "login.windows.net",
		"login.live.com", "login.microsoftonline-p.com", "account.live.com",
		"autologon.microsoftazuread-sso.com", "device.login.microsoftonline.com",
		"mysignins.microsoft.com", "account.activedirectory.windowsazure.com",
		"passwordreset.microsoftonline.com", "login.microsoftonline.us":
		return Identity
	}
	if proxy {
		switch base {
		case "teams-cloud-microsoft", "teams-microsoft-com":
			return Teams
		case "login-microsoftonline-com", "login-microsoft-com", "login-windows-net", "login-live-com":
			return Identity
		case "inline.cdn", "mcas-proxyweb", "portal", "myapps", "login", "access", "cookie", "cookies":
			return Defender
		}
		// The monitoring notice and cookie handoff can run on a
		// tenant-scoped access endpoint, separate from proxied Teams.
		label, kind, ok := strings.Cut(base, ".")
		if ok && (kind == "access" || kind == "cookie" || kind == "cookies") && tenantLabel(label) {
			return Defender
		}
	}
	return Outside
}

func tenantLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for _, ch := range label {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
			return false
		}
	}
	return true
}
