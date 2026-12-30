// Command teams runs Teams for Web in a dedicated desktop window.
package main

import (
	"embed"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/adrianliechti/go-shell"
	"github.com/adrianliechti/teams/internal/session"
)

//go:embed web
var files embed.FS

// The loopback origin only serves the launcher chrome. No proxy, auth
// endpoints or commands are reachable over HTTP.
func frontend() http.Handler {
	mux := http.NewServeMux()
	for path, name := range map[string]string{
		"/{$}": "index.html", "/app.css": "app.css", "/app.js": "app.js", "/mark.svg": "mark.svg",
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			http.ServeFileFS(w, r, files, "web/"+name)
		})
	}
	return mux
}

func script(name string) string {
	b, err := files.ReadFile("web/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func networkScript() string {
	hosts, _ := json.Marshal(session.TeamsHosts())
	return strings.Replace(script("network.js"), "__TEAMS_HOSTS__", string(hosts), 1)
}

func options() shell.Options {
	return shell.Options{
		Title: "Teams", Handler: frontend(),
		Width: 1280, Height: 820, MinWidth: 780, MinHeight: 520,
		TitleBar:       shell.TitleBarOptions{Overlay: true, Height: 42},
		ZoomCommands:   true,
		HideOnClose:    true,
		SingleInstance: "com.adrianliechti.teams",
		OnSecondInstance: func([]string) {
			_ = shell.ShowWindow(nil)
		},
		OnWindowCreated: attach,
		OnSystemEvent: func(e shell.SystemEvent) {
			switch e {
			case shell.SystemResumed, shell.SessionUnlocked, shell.SessionConnected:
				resume()
			}
		},
		FileMenu: []shell.MenuItem{
			{Title: "Reconnect Teams", Command: "reconnect", Key: "r", Shift: true},
			{Title: "Clear Cache and Reconnect", Command: "repair"},
			{Title: "Sign In Again…", Command: "reset"},
			{Separator: true},
			{Title: "Open Teams in Browser", Command: "browser", Key: "b", Alt: true},
			{Separator: true},
		},
	}
}

func main() {
	if err := run(options()); err != nil && !errors.Is(err, shell.ErrAlreadyRunning) {
		log.Fatal(err)
	}
}
