#!/bin/bash
# GoReleaser calls this for the macOS archive. Snapshots and DRY_RUN only
# render the cask, so the same checks run when testing a release offline.
set -euo pipefail

version=${1:?missing version}
tag=${2:?missing tag}
archive=${3:?missing archive}
bundle_id=com.adrianliechti.teams
homepage=https://github.com/adrianliechti/teams
die() { echo "$*" >&2; exit 1; }

[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-SNAPSHOT-[[:alnum:]]+)?$ ]] || die "Unexpected release version."
if [[ $version == *-SNAPSHOT-* ]]; then
  DRY_RUN=1
  tag="v$version"
else
  [[ $tag == "v$version" || $tag == "$version" ]] || die "Tag does not match the release version."
fi
[[ ${archive##*/} == "teams-app_${version}_macOS_arm64.zip" ]] || die "Unexpected Teams archive."
sha=$(shasum -a 256 "$archive" | awk '{print $1}')
grep -Fqx "$sha  ${archive##*/}" "$(dirname "$archive")/teams-app_checksums.txt" ||
  die "Archive does not match the GoReleaser checksum."

# Only the four regular files produced by appbundle belong in this ZIP.
files=(Info.plist MacOS/Teams Resources/Assets.car _CodeSignature/CodeResources)
[[ $(unzip -Z1 "$archive" | LC_ALL=C sort) == $(printf 'Teams.app/Contents/%s\n' "${files[@]}") ]] ||
  die "Unexpected contents in the Teams archive."
unzip -Z -l "$archive" | awk '/^-/ {n++} END {exit (n != 4)}' || die "Expected regular files."
work=$(mktemp -d)
app="$work/Teams.app"
cleanup() {
  for path in "${files[@]}"; do
    if [[ -f $app/Contents/$path ]]; then rm "$app/Contents/$path"; fi
  done
  if [[ -f $work/teams-app.rb ]]; then rm "$work/teams-app.rb"; fi
  for path in Contents/MacOS Contents/Resources Contents/_CodeSignature Contents; do
    if [[ -d $app/$path ]]; then rmdir "$app/$path"; fi
  done
  if [[ -d $app ]]; then rmdir "$app"; fi
  rmdir "$work"
}
trap cleanup EXIT

/usr/bin/ditto -x -k "$archive" "$work"
executable="$app/Contents/MacOS/Teams"
[[ -x $executable ]] || die "The Teams executable is missing or not executable."
/usr/bin/lipo "$executable" -verify_arch arm64
plist="$app/Contents/Info.plist"
[[ $(plutil -extract CFBundleShortVersionString raw "$plist") == "${version%%-*}" &&
   $(plutil -extract CFBundleVersion raw "$plist") == "${version%%-*}" &&
   $(plutil -extract LSMinimumSystemVersion raw "$plist") == 26.0 ]] ||
  die "Unexpected bundle version or minimum macOS version."
pin=$(cat "$(dirname "$0")/macos-release-identity")
[[ $pin =~ ^[[:xdigit:]]{40}$ ]] || die "Invalid signing certificate fingerprint."
identifier="identifier \"$bundle_id\""
requirement="$identifier and certificate leaf = H\"$pin\""
if [[ $version == *-SNAPSHOT-* ]]; then
  # Contributors can build local snapshots without the maintainer's key.
  /usr/bin/codesign --verify --strict -R="$identifier" "$app"
else
  /usr/bin/codesign --verify --strict -R="$requirement" "$app"
fi

cat > "$work/teams-app.rb" <<CASK
cask "teams-app" do
  version "$version"
  sha256 "$sha"

  url "$homepage/releases/download/$tag/${archive##*/}"
  name "Teams Launcher"
  desc "Dedicated WebKit window for Microsoft Teams with session recovery"
  homepage "$homepage"

  depends_on arch: :arm64
  depends_on macos: :tahoe

  app "Teams.app"

  # Clear quarantine only after verifying the installed app against the pinned certificate.
  postflight_steps do
    run "/usr/bin/codesign",
        args: ["--verify", "--strict", '-R=$requirement', "{{appdir}}/Teams.app"]
    run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{appdir}}/Teams.app"]
  end

  uninstall quit: "$bundle_id"
end
CASK

if [[ ${DRY_RUN:-0} == 1 ]]; then
  cat "$work/teams-app.rb"
  exit 0
fi

# The file SHA protects against concurrent updates to the same cask.
: "${GITHUB_TOKEN:?GITHUB_TOKEN is required to update the tap}"
export GH_HOST=github.com GH_TOKEN="$GITHUB_TOKEN"
tap=repos/adrianliechti/homebrew-tap/contents/Casks
old=$(gh api "$tap" --jq '.[] | select(.name == "teams-app.rb") | .sha')
[[ -z $old || $old =~ ^[[:xdigit:]]{40}$ ]] || die "Could not identify the existing Homebrew cask."
[[ $old != "$(git hash-object "$work/teams-app.rb")" ]] || exit 0
set --
if [[ -n $old ]]; then set -- -f "sha=$old"; fi
gh api --method PUT --silent "$tap/teams-app.rb" "$@" \
  -f "message=teams-app $version" -f "content=$(base64 < "$work/teams-app.rb" | tr -d '\n')"
