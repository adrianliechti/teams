#!/bin/bash
# Called only by task setup:signing. Return the public fingerprint on stdout.
set -euo pipefail
set +x
umask 077

name=${1:?missing certificate name}
dest=${TEAMS_SIGNING_DIR:-"$HOME/Desktop"}
[[ -d $dest && -w $dest ]] || { echo "Signing backup directory is unavailable." >&2; exit 1; }
work=$(mktemp -d)
cleanup() {
  for file in wrap import-pass key.pem cert.pem public.cer backup.p12 import.p12; do
    if [[ -e $work/$file ]]; then rm "$work/$file"; fi
  done
  rmdir "$work"
}
trap cleanup EXIT
openssl=$(command -v openssl)
case $("$openssl" version) in
  "OpenSSL "[3-9].*) ;;
  *) echo "Use OpenSSL 3 or later to create the encrypted Teams signing backup." >&2; exit 1 ;;
esac

"$openssl" rand -hex -out "$work/wrap" 32
"$openssl" req -x509 -newkey rsa:3072 -sha256 -days 3650 -passout "file:$work/wrap" \
  -subj "/CN=$name" -keyout "$work/key.pem" -out "$work/cert.pem" \
  -addext 'basicConstraints=critical,CA:FALSE' -addext 'keyUsage=critical,digitalSignature' \
  -addext 'extendedKeyUsage=critical,codeSigning'
pin=$("$openssl" x509 -in "$work/cert.pem" -noout -fingerprint -sha1 | sed 's/.*=//;s/://g')
[[ $pin =~ ^[[:xdigit:]]{40}$ ]]
base="$dest/Teams Signing ${pin:0:8}"
for file in "$base.cer" "$base.p12"; do
  if [[ -e $file || -L $file ]]; then echo "Backup already exists at $file" >&2; exit 1; fi
done

# The backup passphrase travels only through a pipe, never through argv,
# environment variables, the clipboard, the repository or the build log.
passphrase=$(/usr/bin/osascript <<'APPLESCRIPT'
repeat
    set firstEntry to text returned of (display dialog "Choose a passphrase for the Teams signing backup (.p12). Keep it in your password manager." with title "Teams Launcher signing" default answer "" with hidden answer buttons {"Cancel", "Continue"} default button "Continue" cancel button "Cancel" giving up after 600)
    if firstEntry is "" then error "A passphrase is required."
    set secondEntry to text returned of (display dialog "Confirm your Teams signing backup passphrase." with title "Teams Launcher signing" default answer "" with hidden answer buttons {"Cancel", "Create Backup"} default button "Create Backup" cancel button "Cancel" giving up after 600)
    considering case, diacriticals
        if firstEntry is secondEntry then return firstEntry
    end considering
    display alert "Passphrases did not match. Please try again."
end repeat
APPLESCRIPT
)
[[ -n $passphrase ]]
args=(-export -name "$name" -inkey "$work/key.pem" -passin "file:$work/wrap" -in "$work/cert.pem")
printf '%s\n' "$passphrase" | "$openssl" pkcs12 "${args[@]}" -out "$work/backup.p12" \
  -keypbe AES-256-CBC -certpbe AES-256-CBC -macalg sha256 -iter 100000 -passout stdin
printf '%s\n' "$passphrase" | "$openssl" pkcs12 -in "$work/backup.p12" -passin stdin -noout
unset passphrase
"$openssl" x509 -in "$work/cert.pem" -outform DER -out "$work/public.cer"
(set -C; cat "$work/backup.p12" > "$base.p12"; cat "$work/public.cer" > "$base.cer")
echo "Saved the encrypted signing backup and public certificate as $base.p12 and .cer." >&2

# Import a separately wrapped copy. Only codesign receives key access.
"$openssl" rand -hex -out "$work/import-pass" 32
"$openssl" pkcs12 "${args[@]}" -passout "file:$work/import-pass" -out "$work/import.p12"
(
  cd "$work"
  printf 'import import.p12 -f pkcs12 -P %s -x -T /usr/bin/codesign\n' "$(cat import-pass)" |
    /usr/bin/security -q -i >/dev/null 2>&1
)
printf '%s\n' "$pin"
