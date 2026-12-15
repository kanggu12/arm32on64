#!/bin/sh
# Make the working copy the release X.Y.Z: the code's version, the notes gathered under
# Unreleased as the release's section with today's date, the links at the bottom of
# CHANGELOG.md, and the release that README.md, docs/setup.md and the badge name. Then it
# checks them and says what is left to do. It commits nothing and sends nothing. Run again,
# as when a release failed and goes out on another day, it only sets the date anew.
#
#   make release-prepare VERSION=0.2.0
set -eu

fail() {
  echo "release-prepare: $*" >&2
  exit 1
}
[ -n "${1:-}" ] || { echo "usage: make release-prepare VERSION=X.Y.Z" >&2; exit 2; }
version=${1#v}
# Run from anywhere: the repository is the one this script is in.
cd "$(dirname "$0")/.."
echo "$version" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || fail "$1 is not a version: it is X.Y.Z"

# replace FILE: what comes in on stdin takes the place of the file's text. The file itself
# stays, with its permissions, and it is written only once the new text is whole.
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
replace() {
  cat >"$tmp"
  [ -s "$tmp" ] || fail "nothing to write to $1"
  cat "$tmp" >"$1"
}

# The release before: the first section with a number. A release never goes back.
pattern=$(echo "$version" | sed 's/\./\\./g')
last=$(sed -n 's/^## \[\([0-9.]*\)\] - .*/\1/p' CHANGELOG.md | head -n 1)
newest=$(printf '%s\n%s\n' "${last:-0.0.0}" "$version" | sort -t . -k 1,1n -k 2,2n -k 3,3n | tail -n 1)
[ "$newest" = "$version" ] || fail "$version is older than $last, the last release in CHANGELOG.md"

today=$(date +%Y-%m-%d)
if [ "$last" = "$version" ]; then
  # Prepared before: notes that came since have to go under the section by hand.
  ! scripts/release-notes.sh Unreleased >/dev/null 2>&1 ||
    fail "CHANGELOG.md has a section for $version already and notes under Unreleased: move them into the section"
  sed "s/^## \[$pattern\] - .*/## [$version] - $today/" CHANGELOG.md | replace CHANGELOG.md
else
  # They are there and open with what the release is, or this says what is missing.
  scripts/release-notes.sh Unreleased >/dev/null || fail "write the notes for $version under Unreleased in CHANGELOG.md first"
  # The section's heading comes right under Unreleased's, so that the notes below are its
  # own; the links at the bottom get the release's, and Unreleased's starts from it.
  base=https://github.com/kanggu12/arm32on64
  awk -v version="$version" -v today="$today" -v base="$base" '
    /^\[Unreleased\]: / {
      print "[Unreleased]: " base "/compare/v" version "...HEAD"
      print "[" version "]: " base "/releases/tag/v" version
      next
    }
    { print }
    /^## \[Unreleased\]$/ { print ""; print "## [" version "] - " today }
  ' CHANGELOG.md | replace CHANGELOG.md
fi

# The one place the version is written in the code.
sed "s/^const Release = \"[^\"]*\"/const Release = \"$version\"/" internal/version/version.go | replace internal/version/version.go

# The badge is as wide as its text: the sizes for the version it has, and for this one. A
# digit is 7 pixels wide at its size, a v and two dots 14.5 together; a margin of 5 on each
# side goes beside the 49 of the word before it.
badge=docs/assets/badges/release.svg
sizes() {
  echo "$1" | awk '{ digits = gsub(/[0-9]/, ""); text = int(14.51 + 6.99 * digits); print text * 10, text + 10, text + 59, 480 + (text + 10) * 5 }'
}
had=$(sed -n 's/.*<title>release: v\([0-9.]*\)<.*/\1/p' "$badge")
# shellcheck disable=SC2046 # the sizes are words of their own: the old four, then the new
set -- $(sizes "$had") $(sizes "$version")
sed -e "s/textLength=\"$1\"/textLength=\"$5\"/g" -e "s/width=\"$2\"/width=\"$6\"/g" -e "s/width=\"$3\"/width=\"$7\"/g" \
  -e "s/x=\"$4\"/x=\"$8\"/g" "$badge" | replace "$badge"

# Every release these pages name is the one to install: the new one.
for page in README.md docs/setup.md "$badge"; do
  sed -E "s/(v|arm32on64-)[0-9]+\.[0-9]+\.[0-9]+/\1$version/g" "$page" | replace "$page"
done

scripts/release-check.sh "v$version"
# What a release is made of has tests of its own.
go test -count=1 ./internal/release ./internal/version

cat <<NEXT

$version is prepared, and nothing is committed. Next:

  # read it: the notes are what people see
  git diff
  make check
  git commit -am "Release $version"
  git tag -a v$version -m "arm32on64 $version"
  # the tag alone: it runs all of CI and publishes
  git push origin v$version
  gh run watch \$(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId')

Once the release is out, and not before, as its README names files that are only there then:

  git push origin main

.github/CONTRIBUTING.md says how to go on when a step fails.
NEXT
