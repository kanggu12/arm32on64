#!/bin/sh
# Check that a release can be made: the tag, the code's version (version.Release),
# CHANGELOG.md and the pages that give the commands to install it agree, and the release
# has notes. It names everything that does not, all at once. The release workflow runs it
# on the tag it was pushed for, before it builds anything, and scripts/release-prepare.sh
# after it has changed the files; CI runs it without a tag, to see that the notes for the
# code's version, or for the next release, are there.
#
#   scripts/release-check.sh v0.1.0    the tag
#   scripts/release-check.sh           no tag
set -eu

# Run from anywhere: the repository is the one this script is in.
cd "$(dirname "$0")/.."
fail() {
  echo "release-check: $*" >&2
  exit 1
}
# The one place the version is written.
release=$(sed -n 's/^const Release = "\([^"]*\)".*/\1/p' internal/version/version.go)
[ -n "$release" ] || fail "no const Release in internal/version/version.go"

if [ $# -eq 1 ]; then
  tag=$1
  # vX.Y.Z only: a tag such as 0.1.0 or v0.1 would publish files no installer names.
  echo "$tag" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' ||
    fail "$tag is not a release tag: tags are vX.Y.Z"
  version=${tag#v}
  # Dots in the version match only dots.
  pattern=$(echo "$version" | sed 's/\./\\./g')
  wrong=0
  # A problem, said and counted: the ones after it are looked for all the same.
  differs() {
    echo "release-check: $*" >&2
    wrong=$((wrong + 1))
  }
  [ "$release" = "$version" ] || differs "internal/version/version.go: const Release is $release, not $version"
  # The section, dated, with its first line: what the release page will show.
  if ! grep -Eq "^## \[$pattern\] - [0-9]{4}-[0-9]{2}-[0-9]{2}\$" CHANGELOG.md; then
    differs "CHANGELOG.md: no dated section ## [$version] - YYYY-MM-DD"
  elif ! said=$(scripts/release-notes.sh "$version" 2>&1 >/dev/null); then
    differs "CHANGELOG.md: ${said#release-notes: }"
  fi
  # Its links at the bottom: the release's own, and what came after it.
  for link in "[$version]: https://github.com/kanggu12/arm32on64/releases/tag/v$version" \
    "[Unreleased]: https://github.com/kanggu12/arm32on64/compare/v$version...HEAD"; do
    grep -qxF "$link" CHANGELOG.md || differs "CHANGELOG.md: no line $link"
  done
  # What these pages name of a release is this one, with and without the v: the release's
  # own README would otherwise install the one before.
  for page in README.md docs/setup.md docs/assets/badges/release.svg; do
    [ -f "$page" ] || { differs "$page is not there"; continue; }
    others=$(grep -Eno 'v[0-9]+\.[0-9]+\.[0-9]+|arm32on64-[0-9]+\.[0-9]+\.[0-9]+' "$page" | grep -Ev ":(v|arm32on64-)$pattern\$" | sort -u -t : -k 1,1n) || true
    # One problem for the page, with every line that has it: they are changed together.
    [ -z "$others" ] || differs "$page: names another release than $version in line $(echo "$others" | tr '\n' ' ' | sed 's/ $//; s/ /, /g')"
  done
  # A tree with the app for the phone releases it too, signed with the release's own key, whose certificate is named
  # here: a release that could not publish the app stops now, not after all of CI.
  unnamed=0
  if [ -d app ]; then
    cert=$(cat app/release-certificate.txt 2>/dev/null) || cert=
    # The file is that one line and nothing else, as the release compares it whole.
    if [ "$(printf '%s\n' "$cert" | grep -c '')" -ne 1 ] || ! printf '%s\n' "$cert" | grep -Eqx '[0-9a-f]{64}'; then
      echo "release-check: app/release-certificate.txt: no SHA-256 of the certificate the phone app is signed with, 64 hex digits in one line" >&2
      unnamed=1
    fi
  fi
  [ "$wrong" -eq 0 ] || fail "$wrong of these to set for $tag: make release-prepare VERSION=$version does it"
  # Which no command writes: it comes from the release's key.
  [ "$unnamed" -eq 0 ] || fail "$tag needs that line, made once from the release's key (docs/internals.md, A release)"
  echo "release-check: $tag, the code's version, the notes and the pages agree"
  exit 0
fi
[ $# -eq 0 ] || { echo "usage: $0 [vX.Y.Z]" >&2; exit 2; }
# No tag: the code's version has its notes, or, while it is not released yet, the next
# release's notes have begun.
if scripts/release-notes.sh "$release" >/dev/null 2>&1; then
  echo "release-check: $release has its notes"
elif scripts/release-notes.sh Unreleased >/dev/null; then
  echo "release-check: the notes for $release are gathering under Unreleased"
else
  fail "neither $release nor Unreleased has notes in CHANGELOG.md"
fi
