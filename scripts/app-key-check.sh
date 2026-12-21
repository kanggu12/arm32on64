#!/bin/sh
# Check that a release can sign the phone app with its own key: the keystore in the secrets
# opens with its password, and its certificate is the one app/release-certificate.txt names.
# The release workflow runs it on the tag, before it builds anything: a secret that is
# missing, or of another key, would otherwise stop the release only after all of CI.
#
#   ARM32ON64_APP_KEYSTORE_BASE64=... ARM32ON64_APP_KEYSTORE_PASSWORD=... scripts/app-key-check.sh
set -eu

# Run from anywhere: the repository is the one this script is in.
cd "$(dirname "$0")/.."
fail() {
  echo "app-key-check: $*" >&2
  exit 1
}
# A tree without the app signs none.
[ -d app ] || { echo "app-key-check: no app in this tree"; exit 0; }
# Both at once, by the names the repository's settings have.
missing=
[ -n "${ARM32ON64_APP_KEYSTORE_BASE64:-}" ] || missing=" ARM32ON64_APP_KEYSTORE_BASE64"
[ -n "${ARM32ON64_APP_KEYSTORE_PASSWORD:-}" ] || missing="$missing ARM32ON64_APP_KEYSTORE_PASSWORD"
[ -z "$missing" ] || fail "no secret$missing: the release's app would not be signed with its key"
# The key lies on the disk only while this runs, and only for this user.
umask 077
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
printf '%s' "$ARM32ON64_APP_KEYSTORE_BASE64" | base64 -d >"$work/app.p12" 2>/dev/null ||
  fail "the secret ARM32ON64_APP_KEYSTORE_BASE64 is not base64"
# The certificate alone comes out of it, never the key; the password goes in by the environment, where no list of
# processes shows it.
export ARM32ON64_APP_KEYSTORE_PASSWORD
openssl pkcs12 -in "$work/app.p12" -clcerts -nokeys -passin env:ARM32ON64_APP_KEYSTORE_PASSWORD -out "$work/app.pem" 2>/dev/null ||
  fail "the keystore does not open: its password, or the keystore, in the secrets is wrong"
openssl x509 -in "$work/app.pem" -outform DER -out "$work/app.der" 2>/dev/null ||
  fail "the keystore in the secrets has no certificate"
got=$(openssl dgst -sha256 -r "$work/app.der" | cut -d ' ' -f 1)
want=$(cat app/release-certificate.txt 2>/dev/null) || fail "no app/release-certificate.txt"
[ "$got" = "$want" ] || fail "the keystore in the secrets has the certificate $got, not the release's $want"
echo "app-key-check: the secrets hold the key the phone app is signed with"
