#!/bin/bash
set -euo pipefail

name='Teams Launcher'
bundle_id=com.adrianliechti.teams
pins="$(dirname "$0")/macos-release-identity"
pin=$(cat "$pins" 2>/dev/null || true)
identity=${TEAMS_MACOS_IDENTITY:-$pin}

die() { echo "$*" >&2; exit 1; }
check_fingerprint() {
  [[ $1 =~ ^[[:xdigit:]]{40}$ ]] || die "Expected one 40-character signing certificate fingerprint."
}
has_identity() {
  # Also include self-signed identities, which security -v omits.
  /usr/bin/security find-identity -p codesigning |
    awk -v pin="$1" 'toupper($2)==toupper(pin){found=1} END{exit !found}'
}

if [[ ${1:-} == --setup ]]; then
  if [[ -f $pins ]]; then
    check_fingerprint "$pin"
    has_identity "$pin" || die "The release certificate is pinned. Import the matching Teams signing backup into Keychain."
    echo "Keeping the pinned Teams signing identity."
    exit 0
  fi

  # Only this explicit setup step may create a key or write the public pin.
  if [[ -z $identity ]]; then
    identity=$(/usr/bin/security find-identity -p codesigning |
      awk -F'"' -v name="$name" '$2 == name {split($1,fields," "); print fields[2]}' | sort -u)
  fi
  if [[ -z $identity ]]; then
    if /usr/bin/security find-certificate -a -c "$name" -Z 2>/dev/null | grep -Fq "\"labl\"<blob>=\"$name\""; then
      die "The Teams certificate is already present. Import its private key to continue."
    fi
    identity=$("$(dirname "$0")/create-identity.sh" "$name")
  fi
  check_fingerprint "$identity"
  has_identity "$identity" || die "The signing identity is missing from Keychain."
  (set -C; printf '%s\n' "$identity" > "$pins")
  echo "Commit the public fingerprint in $pins before tagging."
  exit 0
fi

app=${1:?missing path to Teams.app}
mode=${2:-development}
[[ ${app##*/} == Teams.app && -d $app && ! -L $app ]] || die "Expected a Teams.app bundle."
requirement="identifier \"$bundle_id\""
/usr/bin/codesign --verify --strict -R="$requirement" "$app"
case "$mode" in
  release)
    # Reject mismatched tags before GoReleaser can upload any assets.
    version=$(plutil -extract CFBundleShortVersionString raw "$app/Contents/Info.plist")
    if [[ -n ${TEAMS_RELEASE_TAG:-} && $TEAMS_RELEASE_TAG != "v$version" && $TEAMS_RELEASE_TAG != "$version" ]]; then
      die "Use a stable tag matching the app version, such as v$version."
    fi
    [[ -n $pin ]] || die "Run 'task setup:signing' and commit $pins before releasing."
    identity=$pin
    ;;
  development|snapshot)
    # The appbundle tool already ad-hoc signs local builds.
    if [[ -z $identity ]]; then exit 0; fi
    if [[ -z ${TEAMS_MACOS_IDENTITY:-} ]] && ! has_identity "$identity"; then
      echo "Using ad-hoc signing for this local build." >&2
      exit 0
    fi
    ;;
  *) die "Expected development, snapshot or release." ;;
esac
check_fingerprint "$identity"
has_identity "$identity" || die "Import the Teams signing identity and its private key into Keychain."
/usr/bin/codesign --force --sign "$identity" --identifier "$bundle_id" "$app"
/usr/bin/codesign --verify --strict -R="$requirement and certificate leaf = H\"$identity\"" "$app"
