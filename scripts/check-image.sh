#!/bin/sh
# Check arm32on64's container image as a person runs it (docs/container.md): it is the release its label says, runs as a
# user who is not root, has adb, packs a 32-bit test app in a folder of the person's, as that person, with a key that
# lands in the folder or volume given for it, and asked to update, names the image to pull and replaces nothing.
#
#   scripts/check-image.sh IMAGE [APP]   (APP: default build/test-apps/jni-test.apk, which tests/apps/build.sh makes)
#
# CI runs it on the image it built for each processor. It needs Docker, and GitHub for the update.
set -eu

[ $# -ge 1 ] || { echo "usage: $0 IMAGE [APP]" >&2; exit 2; }
image=$1
# Run from anywhere: the repository is the one this script is in, and the app's path is taken before going there.
app=$(cd "$(dirname "${2:-build/test-apps/jni-test.apk}")" && pwd)/$(basename "${2:-build/test-apps/jni-test.apk}")
cd "$(dirname "$0")/.."
fails=0
ok() { echo "ok   $*"; }
bad() {
  echo "FAIL $*"
  fails=$((fails + 1))
}
[ -f "$app" ] || { echo "check-image: no $app: build the test apps with tests/apps/build.sh" >&2; exit 2; }
# The person's folders. They stay, for a look after a failure, and are named at the end: nothing here removes a file.
tmp=$(mktemp -d)
# run runs the image once; the container goes when it ends, with the volume it was given without a name.
run() { docker run --rm "$@"; }

# The release the image says it is, and the one its program says.
version=$(docker image inspect -f '{{ index .Config.Labels "org.opencontainers.image.version" }}' "$image")
said=$(run --network none "$image" --version 2>&1) || true
if [ -n "$version" ] && [ "$said" = "arm32on64 $version" ]; then ok "$said, as its label says"; else bad "--version says '$said', the label '$version'"; fi

# Not root, and the interface's words for a run without a terminal.
uid=$(run --network none --entrypoint id "$image" -u) || uid=0
if [ "$uid" != 0 ]; then ok "runs as user $uid"; else bad "runs as root"; fi
if out=$(run --network none "$image" 2>&1); then bad "with no command and no terminal it ended well: $out"; else
  case "$out" in *"no terminal for the interface"*) ok "with no command and no terminal it says so" ;; *) bad "with no command: $out" ;; esac
fi

# adb, Debian's, new enough for the program, and its license with the program's papers.
adb=$(run --network none --entrypoint adb "$image" version 2>&1 | head -n 1)
case "$adb" in
  "Android Debug Bridge version 1.0."*)
    n=${adb##*1.0.}
    if [ "$n" -ge 39 ]; then ok "$adb"; else bad "$adb is older than 1.0.39"; fi
    ;;
  *) bad "adb version: $adb" ;;
esac
papers=$(run --network none --entrypoint ls "$image" /usr/share/doc/arm32on64 /usr/share/doc/adb 2>&1 | tr '\n' ' ')
lacks=$(for f in LICENSE THIRD_PARTY_NOTICES.md runtime-notices copyright; do
  case " $papers " in *" $f "*) ;; *) printf '%s ' "$f" ;; esac
done)
if [ -z "$lacks" ]; then ok "the program's papers and adb's license are in /usr/share/doc"; else bad "/usr/share/doc lacks $lacks"; fi

# The person's folders: owned by someone who is neither root nor the image's user, as on a computer. Run as root, this
# script makes such a someone of them.
mkdir -p "$tmp/apps" "$tmp/home"
cp "$app" "$tmp/apps/app.apk"
[ "$(id -u)" != 0 ] || chown -R 10002:10002 "$tmp/apps" "$tmp/home"
owner=$(stat -c %u:%g "$tmp/apps")
# Packed beside the app, as the person, with the key made on first use in the home folder given; inspected after.
if said=$(run --network none --user "$owner" -v "$tmp/apps:/work" -v "$tmp/home:/home/arm32on64" "$image" pack app.apk 2>&1) &&
  run --network none --user "$owner" -v "$tmp/apps:/work:ro" "$image" inspect app-arm32on64.apk | grep -q 'needs packing  *no: packed already'; then
  ok "packs the test app in the folder given, and the packed copy is packed"
else
  bad "pack: $(printf '%s' "$said" | tail -n 3)"
fi
for f in "$tmp/apps/app-arm32on64.apk" "$tmp/home/.config/arm32on64/signing-key.pem"; do
  if [ -f "$f" ] && [ "$(stat -c %u:%g "$f")" = "$owner" ]; then ok "${f#"$tmp"/} belongs to the person ($owner)"; else bad "${f#"$tmp"/}: $(stat -c '%u:%g' "$f" 2>&1)"; fi
done
case "$(stat -c %a "$tmp/home/.config/arm32on64/signing-key.pem" 2>/dev/null)" in
  600) ok "the key is for its owner alone" ;;
  *) bad "the key's mode: $(stat -c %a "$tmp/home/.config/arm32on64/signing-key.pem" 2>&1)" ;;
esac
# The same in a new volume, which takes the mode of the image's home as a new named one does: any user id writes there.
# One without a name, in one container, goes with it. $HOME is the container's.
# shellcheck disable=SC2016
if run --network none --user "$owner" -v "$tmp/apps:/work" -v /home/arm32on64 --entrypoint sh "$image" \
  -c 'arm32on64 pack app.apk -o again.apk >/dev/null 2>&1 && test -s "$HOME/.config/arm32on64/signing-key.pem"'; then
  ok "a new volume holds the key of user $owner"
else
  bad "user $owner keeps no key in a new volume"
fi

# Asked to update, it names the pulls that bring a newer release, and its tag, or says this is the newest, and replaces
# nothing.
want=$(docker image inspect -f '{{ range .Config.Env }}{{ println . }}{{ end }}' "$image" | sed -n 's/^ARM32ON64_IMAGE=//p')
looked=$(run "$image" update --check --json 2>&1) || bad "update --check --json: $looked"
named=$(printf '%s\n' "$looked" | sed -n 's/^  "image": "\(.*\)",*$/\1/p')
newest=$(printf '%s\n' "$looked" | sed -n 's/^  "version": "\(.*\)",*$/\1/p')
if [ -n "$want" ] && [ "$named" = "$want" ]; then ok "update --check --json names the image, $named"; else bad "update --check --json names '$named', the image is '$want'"; fi
said=$(run "$image" update 2>&1) || bad "update failed: $said"
if printf '%s\n' "$looked" | grep -q '"newer": true'; then
  case "$said" in
    *"\`docker pull $want\`, or \`docker compose pull\`, brings it"*"pinned to it: $want:$newest"*) ok "update names the pulls that bring $newest" ;;
    *) bad "update: $said" ;;
  esac
else
  case "$said" in
    "arm32on64 $version is the newest release") ok "update: $said" ;;
    *) bad "update: $said" ;;
  esac
fi
case "$said" in *Downloading* | *updated*) bad "update downloaded or replaced something: $said" ;; esac

echo "the folders of the checks are in $tmp"
if [ "$fails" -gt 0 ]; then
  echo "$fails of the checks of $image failed"
  exit 1
fi
echo "$image is as it should be"
