# Teams for macOS

A small launcher for [Teams for Web](https://teams.cloud.microsoft/) behind Microsoft Entra and Defender for Cloud Apps. The window has its own persistent WebKit profile, a connection indicator, and recovery controls. It works with the organization's normal sign-in, MFA and monitoring pages.

## Install with Homebrew

The cask requires macOS 26 or later on Apple silicon.

Only install from this tap if you trust it. Teams Launcher is self-signed and Apple hasn't notarized it. The cask verifies the bundle identifier and pinned signing certificate before clearing quarantine on `Teams.app`. This skips [Gatekeeper's first-launch check](https://support.apple.com/en-us/102445) for that app.

```sh
brew install --cask adrianliechti/tap/teams-app
```

If macOS blocked an earlier Homebrew install, run `brew update` and then `brew reinstall --cask adrianliechti/tap/teams-app` to apply the updated checks.

## Build and open

Use macOS 26 or later, the Xcode command line tools, Go 1.26 or later and [Task](https://taskfile.dev/). Go downloads the pinned [go-shell revision](https://github.com/adrianliechti/go-shell/commit/dcf0fdbcb89fbf78bf076c8aa5cf033f89d1c3da) with native window setup, hide-on-close support and the camera usage description.

```sh
task build
open build/Teams.app
```

`task run` builds and opens the app. To build an update while the existing app is running, use `task build OUT=build/update`. Local builds use the pinned signing identity when available and otherwise use an ad hoc signature. The app doesn't install a system browser, URL handler, background agent or login item.

Complete sign-in in the Teams window. If the account picker seems stuck, check for a Microsoft Authenticator request. If nothing advances, click **Reconnect** once and select your account again. The launcher waits for you during sign-in.

If you see a host such as `teams.cloud.microsoft.mcas.ms`, the extra suffix is part of [Defender's reverse proxy](https://learn.microsoft.com/en-us/defender-cloud-apps/troubleshooting-proxy-url). The launcher starts and reconnects at the new Teams address. It also accepts the older `teams.microsoft.com` during redirects.

Apple's embedded WebKit browser lacks the version identifiers that the Teams browser check expects. The launcher adds Safari compatibility markers and identifies itself as TeamsLauncher. Microsoft [lists supported browsers](https://learn.microsoft.com/en-us/microsoftteams/new-teams-web) separately. If your organization requires a different browser or device policy, choose **Open Teams in Browser**. It opens the clean Teams home page in your usual browser with that browser's profile.

## When updates stop

Click the status next to **Teams** for the last observed service response and live connection activity. The Dock shows an exclamation mark when the page needs attention. The menu at the right has these controls.

| Action | Effect |
| --- | --- |
| **Reconnect Teams** or ⇧⌘R | Opens a fresh page with the existing profile. Try this first when Teams freezes or still looks signed in but stops syncing. |
| **Clear Cache and Reconnect** | Removes cached resources and service worker registrations. Keeps cookies, local storage and IndexedDB. |
| **Sign In Again…** | After confirmation, erases website data in this launcher's profile and returns to Teams. This can discard local drafts. It leaves other browsers and the native Microsoft Teams app alone. |
| **Reconnect Automatically** | Allows one fresh page after a sustained session or connection failure. Turn it off for manual recovery only. |
| **Preselect “Hide for One Week” in Defender** | Selects the optional checkbox once, only on the recognized English Teams monitoring notice. You can untick it and choose **Continue** yourself. Defender controls the preference and its lifetime. |
| **Record Session Log…** | Saves a bounded local diagnostic log. Use **Stop Session Log** to finish early. |

The red close button, ⌘W and ⌘H keep Teams running in the background. Click its Dock icon to return to the same page. **⌘Q quits the app**, including any calls. Persistent website data can survive a relaunch. Session-only cookies can end at quit, and [Entra session controls](https://learn.microsoft.com/en-us/entra/identity/conditional-access/concept-session-lifetime) can prompt for another login. No recovery action extends a token's lifetime.

The launcher checks the main page about every three seconds. It looks for system error notices, the user's own connection badge, failed service requests and dropped sockets. It gives Teams a chance to recover on its own. A persistent expiry signal gets nine seconds and a disconnect gets 24 seconds. A new page, network restoration and waking the Mac also have a 20-second settling period. Another automatic retry requires two healthy minutes and fresh activity.

Microsoft limits a web app's sign-in to [24 hours](https://learn.microsoft.com/en-us/entra/identity-platform/refresh-tokens). Teams then sends the whole page through sign-in again, and Defender can answer with **Access to Microsoft Teams is blocked** even though a fresh page is accepted. If that page replaces a Teams page that was working, the launcher waits nine seconds and reopens Teams once. It never retries a first sign-in that Defender refuses, or a second refusal. Those need **Sign In Again** or your IT team. The launcher recognizes the English block page only.

If a previously regular stream of incoming traffic stops for five minutes, **Check updates** offers a manual reconnect. The launcher first needs to see at least three minutes of live traffic with gaps of at most 90 seconds. Dismiss the warning if Teams is working. It takes another stretch of regular traffic to enable it again.

An idle page, a single batch of authentication errors or an offline presence alone cannot trigger a reload. Calls, visible drafts, file uploads, modal dialogs and sign-in windows pause automatic recovery when detected. A frozen page offers **Reconnect** because the launcher can't verify unsaved work while the page is unresponsive. Save important work before restarting.

These checks are best effort. Teams can change its markup and some activity happens in workers or embedded tabs. A recent response indicates activity, without guaranteeing delivery of any particular message.

## Profile and diagnostics

The go-shell title bar runs on a private loopback origin. Teams runs in a sibling WebKit view with no launcher command bridge. The main page and sign-in popups share one [named website data store](https://developer.apple.com/documentation/webkit/wkwebsitedatastore/init%28foridentifier%3A%29). WebKit allows cookies in that store and still enforces domain, SameSite and [storage access](https://webkit.org/blog/11545/updates-to-the-storage-access-api/) rules. There is no cookie export, token storage outside WebKit or global browser setting change.

Navigation allows specific Teams, identity and Defender hosts, including the access notice, `inline.cdn.mcas.ms` and `mcas-proxyweb.mcas.ms`. An unexpected sign-in host can require approval in a native dialog. Grant access only to a recognized identity provider. The approval expires on quit or a full session reset. Ordinary external links can open in the system browser.

Logging is off by default. To observe startup, quit the launcher first and supply a new absolute log path.

```sh
mkdir -m 700 -p build/logs
open --env "TEAMS_DIAGNOSTICS=$PWD/build/logs/session-$(date +%Y%m%d-%H%M%S).log" build/Teams.app
```

The owner-only file records local timestamps, site categories, state changes and aggregate request and connection outcomes. It excludes URLs, hostnames, account details, cookies, request contents and chat text. The observer listens to existing traffic and sends no keep-alive requests. Recording ends two hours after the first ready Teams sample or three hours after starting the log, whichever comes first. Files remain local until you remove them.

- `measured=true` means a page check supplied the readiness and presence flags. Other rows can represent native events.
- `protected=true` means the launcher found an activity or sign-in step that should stay open.
- `automatic=true` marks a requested automatic restart. `retried=true` means the available retry was used, including by a manual reconnect.
- `ok`, `rejected`, `denied`, `failed`, `socketUp` and `socketDown` count outcomes since the preceding record. `live` reports whether a socket received traffic in that interval.

Run `task report -- path/to/session.log` to see a local timeline, error counts, automatic reconnects and the longest gap in incoming traffic. This works while a recording is in progress. The report separates startup from the period after the first ready Teams page, so transient sign-in errors stay in context. It ends at the last recorded event. A recording gap may include computer sleep or a suspended web view.

## Verification

```sh
task test
go test -race ./...
go vet ./...
task test:live
task test:quiet
task test:entry
```

The live suite uses hidden WebKit windows and simulated pages, including separate profiles, two process launches and a timed disconnect. It never attaches to the launcher's profile. The optional quiet test takes about nine minutes. It simulates a regular incoming stream that stops while service requests keep succeeding, then resumes. The optional entry test loads the public Microsoft sign-in prompt in an ephemeral profile and stops before credentials.

## Signing and release

The release target is Apple silicon on macOS 26 or later. Use GoReleaser v2 on a Mac with the build dependencies above. A [local snapshot](https://goreleaser.com/customization/publish/snapshots/) works without a GitHub token or the release key.

```sh
task release -- --snapshot
```

This tests the app, builds into `build/release/Teams.app`, and writes a ZIP, SHA-256 checksums and a preview of the [Homebrew cask](https://docs.brew.sh/Cask-Cookbook) to `dist/app/`. It leaves `build/Teams.app` and the diagnostic logs alone. Run `task release:check` to recheck the existing archive and regenerate the preview. The snapshot URL in the preview is illustrative.

### Signing identity

`task setup:signing` checks the certificate fingerprint in `scripts/macos-release-identity` against Keychain. A tagged release requires the matching private key. To restore the identity on another Mac, import the encrypted Teams `.p12` into Keychain Access, then run the check. The `.cer` file contains only the public certificate.

Only initial setup without a pin can create an identity. It uses OpenSSL 3 or later and prompts twice on the Mac for a new backup passphrase. It writes the encrypted backup and public certificate to the Desktop, or to `TEAMS_SIGNING_DIR` if set. Store the backup securely and keep its passphrase separate. Commit only the public fingerprint. Signing a build uses Keychain and requires no passphrase in Task, Git or the environment.

Direct ZIP downloads skip the Homebrew checks. macOS may block them because the self-signed app lacks [Apple notarization](https://developer.apple.com/developer-id/).

### Tagged releases

Use a clean checkout at a stable version tag such as `v0.0.1`. The bundle version comes from the [tag's numeric version fields](https://goreleaser.com/customization/general/templates/). Test the tagged build and signing checks without publishing first.

```sh
task setup:signing
task release -- --skip=publish,announce
```

For publication, push the source and tag to `adrianliechti/teams`. Install the GitHub CLI and sign in to GitHub.com with write access to repository contents in both `adrianliechti/teams` and `adrianliechti/homebrew-tap`. Plain **`task release`** (alias `task release:app`) uses `GITHUB_TOKEN` if set and otherwise uses the active GitHub CLI login. It publishes the ZIP and checksums to GitHub. The two local checks above do not request credentials from the GitHub CLI.

A [custom publisher](https://goreleaser.com/customization/publish/publishers/) verifies the archive and updates `Casks/teams-app.rb` in the tap. If the installed app fails the cask's signature check, installation stops before the cask clears quarantine.
