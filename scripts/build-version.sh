#!/bin/sh
# Print the version a build of this checkout is, for make build to stamp into the
# executable: X.Y.Z (version.Release) on a clean checkout of its tag vX.Y.Z, and
# X.Y.Z-dev+<commit> anywhere else, with .dirty when there are changes not committed. A
# build between releases so names the release it leads to and the commit it came from.
# Outside a git checkout (a source archive) it is X.Y.Z-dev.
set -eu

# Run from anywhere: the repository is the one this script is in.
root=$(cd "$(dirname "$0")/.." && pwd)
# The one place the version is written.
release=$(sed -n 's/^const Release = "\([^"]*\)".*/\1/p' "$root/internal/version/version.go")
[ -n "$release" ] || {
  echo "build-version: no const Release in internal/version/version.go" >&2
  exit 1
}
# git -C names the checkout itself: a worktree inside another checkout is its own.
commit=$(git -C "$root" rev-parse --short=7 HEAD 2>/dev/null) || {
  echo "$release-dev"
  exit 0
}
# Any change git sees, as go build counts it: a file not committed may be built in too.
dirty=""
[ -z "$(git -C "$root" status --porcelain 2>/dev/null)" ] || dirty=.dirty
# The release itself only when this commit is its tag and nothing is changed.
if [ -z "$dirty" ] && git -C "$root" describe --tags --exact-match --match "v$release" HEAD >/dev/null 2>&1; then
  echo "$release"
else
  echo "$release-dev+$commit$dirty"
fi
