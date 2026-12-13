#!/bin/sh
# Print a release's notes: its section of CHANGELOG.md, without the heading. The release
# workflow makes them the body of the GitHub release, so a section that is missing, empty,
# or that does not open with a line saying what the release is stops the release.
#
#   scripts/release-notes.sh 0.1.0       (v0.1.0 is the same)
#   scripts/release-notes.sh Unreleased  (what the next release says so far)
#
# A paragraph or list item that the file breaks over several lines comes out as one line:
# a release page shows each line end as a break, unlike the file's own page.
#
# CHANGELOG is the file to read (default: the repository's CHANGELOG.md), for the tests.
set -eu

# One argument, the release: a typo in a workflow must not print some other section.
[ $# -eq 1 ] || { echo "usage: $0 X.Y.Z" >&2; exit 2; }
want=${1#v}
case "$want" in
  Unreleased) ;;
  # Digits and dots only: the version goes into an awk pattern below.
  *[!0-9.]* | "" | .* | *.) echo "release-notes: not a version: $1" >&2; exit 2 ;;
esac
# Run from anywhere: the file is found from the repository this script is in.
root=$(cd "$(dirname "$0")/.." && pwd)
file=${CHANGELOG:-$root/CHANGELOG.md}
[ -f "$file" ] || { echo "release-notes: no $file" >&2; exit 1; }

# The lines after "## [X.Y.Z] - date" (or "## [Unreleased]") up to the next "## " heading,
# or the link lines at the bottom. Blank lines at the start and the end are dropped, so
# the body starts with its first line and ends with its last. Dots in the version match
# only dots.
notes=$(awk -v want="$want" '
  BEGIN { gsub(/\./, "\\.", want) }
  $0 ~ "^## \\[" want "\\]( - [0-9-]+)?$" { found = 1; next }
  found && /^## / { exit }
  found && /^\[[^]]+\]: / { exit }
  found { lines[++n] = $0 }
  END {
    first = 1; while (first <= n && lines[first] ~ /^[ \t]*$/) first++
    last = n; while (last >= first && lines[last] ~ /^[ \t]*$/) last--
    for (i = first; i <= last; i++) {
      line = lines[i]
      fence = line ~ /^[ \t]*```/
      # A line goes on with the one before it, when that one can go on, unless it is blank
      # or code, or begins a list item, a table row, a quote or a heading.
      joins = open && !fence && line !~ /^[ \t]*$/ && line !~ /^[ \t]*([-*+] |[0-9]+\. |[|>#])/
      if (joins) { sub(/^[ \t]+/, "", line); printf " %s", line }
      else printf "%s%s", (i > first ? "\n" : ""), line
      if (fence) code = !code
      # Nothing goes on after a blank line, a heading, or the marks around code and in it.
      open = !code && !fence && line !~ /^[ \t]*$/ && (joins || line !~ /^#/)
    }
    if (n >= first) printf "\n"
  }
' "$file")

# No section, or a heading with nothing under it: nothing to publish.
[ -n "$notes" ] || { echo "release-notes: CHANGELOG.md has no notes for $1" >&2; exit 1; }
# The first line says what the release is, before any ### group or list (a person on the
# release page reads it to decide whether to update).
first=$(printf '%s\n' "$notes" | head -n 1)
case "$first" in
  "#"* | "- "* | "* "*) echo "release-notes: the notes for $1 do not open with a line saying what the release is" >&2; exit 1 ;;
esac
printf '%s\n' "$notes"
