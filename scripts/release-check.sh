#!/bin/sh
# Check that a release can be made: the tag, the code's version (version.Release),
# CHANGELOG.md and the pages that give the commands to install it agree, and the release
# has notes. The release workflow runs it on the tag
# it was pushed for, before it builds anything; CI runs it without a tag, to see that the
# notes for the code's version, or for the next release, are there.
#
#   scripts/release-check.sh v0.1.0    the tag
#   scripts/release-check.sh           no tag
#
# RELEASE stands for the code's version, CHANGELOG for the file and PAGES for the pages, in
# the tests.
set -eu

# Run from anywhere: the repository is the one this script is in.
root=$(cd "$(dirname "$0")/.." && pwd)
fail() {
  echo "release-check: $*" >&2
  exit 1
}
# The one place the version is written.
release=${RELEASE:-$(sed -n 's/^const Release = "\([^"]*\)".*/\1/p' "$root/internal/version/version.go")}
[ -n "$release" ] || fail "no const Release in internal/version/version.go"

if [ $# -eq 1 ]; then
  tag=$1
  # vX.Y.Z only: a tag such as 0.1.0 or v0.1 would publish files no installer names.
  echo "$tag" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' ||
    fail "$tag is not a release tag: tags are vX.Y.Z"
  [ "${tag#v}" = "$release" ] ||
    fail "the tag $tag and the code's version $release differ: set const Release in internal/version/version.go to ${tag#v}, or tag v$release"
  # The section, dated, with its first line: what the release page will show.
  grep -Eq "^## \[$(echo "$release" | sed 's/\./\\./g')\] - [0-9]{4}-[0-9]{2}-[0-9]{2}\$" "${CHANGELOG:-$root/CHANGELOG.md}" ||
    fail "CHANGELOG.md has no dated section ## [$release] - YYYY-MM-DD: move the Unreleased notes under it"
  "$root/scripts/release-notes.sh" "$release" >/dev/null
  # What these pages name of a release is this one, with and without the v: the release's
  # own README would otherwise install the one before.
  # shellcheck disable=SC2086 # the pages are words of their own
  for page in ${PAGES-"$root/README.md" "$root/docs/setup.md" "$root/docs/assets/badges/release.svg"}; do
    [ -f "$page" ] || fail "no $page"
    others=$(grep -Eno 'v[0-9]+\.[0-9]+\.[0-9]+|arm32on64-[0-9]+\.[0-9]+\.[0-9]+' "$page" | grep -Ev "[v-]$(echo "$release" | sed 's/\./\\./g')\$" | head -n 1) || true
    [ -z "$others" ] || fail "$page names another release, line $others: write $release"
  done
  echo "release-check: $tag, the code's version and the notes agree"
  exit 0
fi
[ $# -eq 0 ] || { echo "usage: $0 [vX.Y.Z]" >&2; exit 2; }
# No tag: the code's version has its notes, or, while it is not released yet, the next
# release's notes have begun.
if "$root/scripts/release-notes.sh" "$release" >/dev/null 2>&1; then
  echo "release-check: $release has its notes"
elif "$root/scripts/release-notes.sh" Unreleased >/dev/null; then
  echo "release-check: the notes for $release are gathering under Unreleased"
else
  fail "neither $release nor Unreleased has notes in CHANGELOG.md"
fi
