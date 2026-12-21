#!/bin/sh
# Build every file a release carries into dist/release (make dist):
#
#   arm32on64-X.Y.Z-{linux,macos}-{x64,arm64}.tar.gz   one executable, the runtime built in
#   arm32on64-X.Y.Z-windows-{x64,arm64}.zip            the same for Windows
#   arm32on64-X.Y.Z-{linux,macos}-installer.sh         installs this release (the same script)
#   arm32on64-X.Y.Z-windows-installer.ps1              installs this release on Windows
#   arm32on64-X.Y.Z-android.apk                        the app for the phone (app/build.sh), arm64-v8a
#   arm32on64-X.Y.Z-checksums.txt                      SHA-256 of all of the above
#
#   scripts/dist.sh [X.Y.Z]      (default: version.Release in internal/version/version.go)
#
# Each archive holds a folder of its own name with the executable, LICENSE, CHANGELOG.md,
# README.md, THIRD_PARTY_NOTICES.md and the runtime's notices in runtime-notices/. The
# runtime must be in internal/runtime/embedded first (make runtime). The files come out the
# same from the same commit: fixed times, owners and order, no build ids; the app too, when it is signed with the
# same key. The app needs a JDK and the Android SDK and NDK besides.
set -eu

# Run from anywhere: the repository is the one this script is in.
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
fail() {
  echo "dist: $*" >&2
  exit 1
}

# The one place the version is written, unless another is given (a test build's).
release=$(sed -n 's/^const Release = "\([^"]*\)".*/\1/p' internal/version/version.go)
version=${1:-$release}
version=${version#v}
# X.Y.Z, maybe with a suffix such as -rc.1: it goes into every file name and address.
case "$version" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *) fail "not a version: '$version'" ;;
esac
case "$version" in
  *[!A-Za-z0-9.+-]*) fail "not a version: '$version'" ;;
esac
# A release without its runtime packs nothing: refuse to build one.
[ -f internal/runtime/embedded/bundle.json ] || fail "no runtime in internal/runtime/embedded: build it (runtime/bundle.sh) and run make runtime"
[ -d internal/runtime/embedded/notices ] || fail "the runtime in internal/runtime/embedded has no notices/"
[ -f docs/THIRD_PARTY_NOTICES.md ] || fail "no docs/THIRD_PARTY_NOTICES.md: run make notices"
# GNU tar's options for files that come out the same each time: the release workflow and
# CI run on Linux.
tar --version 2>/dev/null | grep -q 'GNU tar' || fail "GNU tar is needed"
command -v zip >/dev/null 2>&1 || fail "zip is needed"

# The commit's time for every file inside, so the same commit gives the same archives.
epoch=$(git log -1 --format=%ct 2>/dev/null || echo 0)
out=dist/release
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
# Only this folder is emptied: dist/ also holds make build's executable.
rm -rf "$out"
mkdir -p "$out"

# Each system and processor, in Go's words and in the release's: macos for darwin, x64
# for amd64.
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  goos=${target%/*}
  goarch=${target#*/}
  os=$goos
  [ "$goos" = darwin ] && os=macos
  arch=$goarch
  [ "$goarch" = amd64 ] && arch=x64
  exe=arm32on64
  [ "$goos" = windows ] && exe=arm32on64.exe
  name=arm32on64-$version-$os-$arch
  stage=$tmp/$name
  mkdir -p "$stage/runtime-notices"
  echo "building $name"
  # Static, without local paths or build ids, the version stamped in; -s -w drops the
  # symbol tables, which only a debugger reads.
  CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -trimpath -buildvcs=false \
    -ldflags "-s -w -buildid= -X github.com/kanggu12/arm32on64/internal/version.Version=$version" \
    -o "$stage/$exe" ./cmd/arm32on64
  # What a person looks for next to a program: its license, what changed, how to use it,
  # and the licenses of everything built in.
  cp LICENSE CHANGELOG.md "$stage/"
  cp docs/THIRD_PARTY_NOTICES.md "$stage/"
  # The README's links and pictures point into the repository, which the archive does not
  # hold: they go to this release's tag on GitHub, but for the notices, which are beside it.
  # (# between the parts: | is the regular expressions' "or".)
  sed -e 's#](docs/THIRD_PARTY_NOTICES.md)#](THIRD_PARTY_NOTICES.md)#g' \
    -e "s#](\(docs\|\.github\)/#](https://github.com/kanggu12/arm32on64/blob/v$version/\1/#g" \
    -e "s#\(src\|srcset\)=\"docs/#\1=\"https://raw.githubusercontent.com/kanggu12/arm32on64/v$version/docs/#g" \
    README.md > "$stage/README.md"
  cp internal/runtime/embedded/notices/* "$stage/runtime-notices/"
  # Read for all, written by the owner; the executable runs for all.
  find "$stage" -type d -exec chmod 0755 {} +
  find "$stage" -type f -exec chmod 0644 {} +
  chmod 0755 "$stage/$exe"
  # Every file dated at the commit, for the zip below as for tar.
  find "$stage" -exec touch -h -d "@$epoch" {} +
  if [ "$goos" = windows ]; then
    # Windows opens a zip by itself. Names in order, no extra fields (-X), folders listed.
    (cd "$tmp" && find "$name" | LC_ALL=C sort | TZ=UTC zip -q -X -@ "$root/$out/$name.zip")
  else
    # The mode is kept: the executable stays executable however it was downloaded. gzip -n
    # leaves out the name and time gzip would write.
    tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$epoch" --format=gnu \
      -C "$tmp" -cf - "$name" | gzip -9n >"$out/$name.tar.gz"
  fi
done

# The installers, with this release written in.
scripts/installers.sh "v$version" "$tmp/installers" >/dev/null
for s in linux-installer.sh macos-installer.sh windows-installer.ps1; do
  cp "$tmp/installers/$s" "$out/arm32on64-$version-$s"
done

# The app for the phone, with the command for phones in it. It is signed with the key ARM32ON64_APP_KEYSTORE names,
# or with one made for this build alone (app/build.sh): the release workflow publishes no app signed so.
VERSION=$version app/build.sh --abi arm64-v8a -o "$out/arm32on64-$version-android.apk"

# The checksums of every other file, in the format sha256sum -c reads, sorted by name.
# The glob sorts by name already, in the C locale's order.
(
  cd "$out"
  export LC_ALL=C
  for f in arm32on64-"$version"-*; do
    sha256sum "$f"
  done >"$tmp/checksums.txt"
  mv "$tmp/checksums.txt" "arm32on64-$version-checksums.txt"
)
echo "wrote to $out:"
for f in "$out"/*; do
  echo "  ${f##*/} ($(wc -c <"$f" | tr -d ' ') bytes)"
done
