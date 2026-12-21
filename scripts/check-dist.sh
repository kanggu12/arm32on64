#!/bin/sh
# Check the files make dist wrote, as a person will receive them: the names, the checksums,
# what each archive holds and with which modes, that each executable is built for the
# system and processor its name says, and that the one for this machine runs: its
# version, and with the test apps built (tests/apps/build.sh), inspect and pack.
#
#   scripts/check-dist.sh [X.Y.Z]   (default: version.Release)
set -eu

# Run from anywhere: the repository is the one this script is in.
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
version=${1:-$(sed -n 's/^const Release = "\([^"]*\)".*/\1/p' internal/version/version.go)}
version=${version#v}
dist=dist/release
fails=0
ok() { echo "ok   $*"; }
bad() {
  echo "FAIL $*"
  fails=$((fails + 1))
}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

# Every name a release carries, all lowercase, the version without its v; nothing else.
p=arm32on64-$version
expected="$p-android.apk $p-checksums.txt $p-linux-arm64.tar.gz $p-linux-installer.sh $p-linux-x64.tar.gz $p-macos-arm64.tar.gz
$p-macos-installer.sh $p-macos-x64.tar.gz $p-windows-arm64.zip $p-windows-installer.ps1 $p-windows-x64.zip"
have=$(cd "$dist" && for f in *; do printf '%s ' "$f"; done | sed 's/ $//')
want=$(echo "$expected" | tr '\n' ' ' | tr -s ' ' | sed 's/ $//')
if [ "$have" = "$want" ]; then ok "the release's eleven files, named as installers and docs name them"; else bad "files: $have"; fi

# The checksums cover every other file and match them.
listed=$(awk '{ print $2 }' "$dist/$p-checksums.txt" | tr '\n' ' ' | sed 's/ $//')
others=$(echo "$want" | tr ' ' '\n' | grep -v -- '-checksums\.txt$' | tr '\n' ' ' | sed 's/ $//')
if [ "$listed" = "$others" ]; then ok "the checksums list every other file"; else bad "the checksums list: $listed"; fi
if (cd "$dist" && sha256sum -c --quiet "$p-checksums.txt"); then ok "every file matches its checksum"; else bad "a checksum does not match"; fi

# What each archive holds: one folder of its own name with the executable and the papers.
papers="CHANGELOG.md LICENSE README.md THIRD_PARTY_NOTICES.md runtime-notices/NOTICES.txt runtime-notices/android-NOTICE.html.gz runtime-notices/ndk-NOTICE.gz"
for target in linux-x64 linux-arm64 macos-x64 macos-arm64 windows-x64 windows-arm64; do
  name=$p-$target
  exe=arm32on64
  case "$target" in windows-*) exe=arm32on64.exe ;; esac
  mkdir -p "$tmp/$target"
  case "$target" in
    windows-*)
      unzip -q "$dist/$name.zip" -d "$tmp/$target"
      listing=$(unzip -Z1 "$dist/$name.zip" | grep -v '/$' | LC_ALL=C sort)
      ;;
    *)
      tar -xzf "$dist/$name.tar.gz" -C "$tmp/$target"
      listing=$(tar -tzf "$dist/$name.tar.gz" | grep -v '/$' | LC_ALL=C sort)
      # The executable stays executable however it was downloaded, and the files belong to no one in particular.
      line=$(tar -tvzf "$dist/$name.tar.gz" "$name/$exe")
      case "$line" in
        "-rwxr-xr-x 0/0 "*) ok "$name: the executable is 755, owner 0/0" ;;
        *) bad "$name: $line" ;;
      esac
      ;;
  esac
  wanted=$(for f in $exe $papers; do echo "$name/$f"; done | LC_ALL=C sort)
  if [ "$listing" = "$wanted" ]; then ok "$name holds $name/ with the executable and the papers"; else bad "$name holds: $(echo "$listing" | tr '\n' ' ')"; fi
  # None of the papers is empty, and everyone may read them once unpacked.
  poor=$(for f in $papers; do
    [ -s "$tmp/$target/$name/$f" ] && [ -n "$(find "$tmp/$target/$name/$f" -perm -444)" ] || printf '%s ' "$f"
  done)
  if [ -z "$poor" ]; then ok "$name: the papers say something"; else bad "$name: empty, or not for everyone to read: $poor"; fi
  # Every link and picture of the README is a web address, or a file beside it.
  lost=$(grep -oE '\]\([^)#]+\)|src(set)?="[^"]+"' "$tmp/$target/$name/README.md" | sed -E 's/^\]\(|\)$|^src(set)?="|"$//g' |
    grep -v '^https://' | while read -r f; do [ -e "$tmp/$target/$name/$f" ] || printf '%s ' "$f"; done)
  if [ -z "$lost" ]; then ok "$name: the README's links lead somewhere"; else bad "$name: the README links to what the archive lacks: $lost"; fi
  # Built for the system and processor the name says.
  case "$target" in
    linux-x64) pattern='ELF 64-bit LSB executable, x86-64, .*statically linked' ;;
    linux-arm64) pattern='ELF 64-bit LSB executable, ARM aarch64, .*statically linked' ;;
    macos-x64) pattern='Mach-O 64-bit x86_64 executable' ;;
    macos-arm64) pattern='Mach-O 64-bit arm64 executable' ;;
    # file puts the Windows version before the word console, and ARM64 for Aarch64, since 5.46.
    windows-x64) pattern='PE32\+ executable .*\(console\).*x86-64' ;;
    windows-arm64) pattern='PE32\+ executable .*\(console\).*(Aarch64|ARM64)' ;;
  esac
  kind=$(file -b "$tmp/$target/$name/$exe")
  if echo "$kind" | grep -Eq "$pattern"; then ok "$name: $kind"; else bad "$name: $kind"; fi
done

# The app for the phone: signed, for phones (arm64-v8a alone), Android 12 and later, this version, with the command
# for phones in it, which is a program for Android's own linker, laid out for pages of 16 KB.
apk=$dist/$p-android.apk
# shellcheck source=scripts/android.sh
. scripts/android.sh
find_sdk
bt=$sdk/build-tools/34.0.0
if "$bt/apksigner" verify "$apk" >/dev/null 2>&1; then ok "$p-android.apk is signed"; else bad "$p-android.apk: apksigner verify fails"; fi
badging=$("$bt/aapt2" dump badging "$apk" 2>&1)
for want in "package: name='io.github.kanggu12.arm32on64'" "versionName='$version'" "native-code: 'arm64-v8a'"; do
  case "$badging" in
    *"$want"*) ok "$p-android.apk: $want" ;;
    *) bad "$p-android.apk lacks $want" ;;
  esac
done
# The minimum SDK's line is sdkVersion up to build-tools 34 and minSdkVersion from 35 on.
if printf '%s\n' "$badging" | grep -Eq "^(sdkVersion|minSdkVersion):'31'\$"; then ok "$p-android.apk is for Android 12 and later"; else bad "$p-android.apk: not for Android 12 and later"; fi
case "$badging" in *alt-native-code*) bad "$p-android.apk has another ABI too" ;; esac
mkdir -p "$tmp/apk"
unzip -q "$apk" lib/arm64-v8a/libarm32on64.so -d "$tmp/apk"
kind=$(file -b "$tmp/apk/lib/arm64-v8a/libarm32on64.so")
if echo "$kind" | grep -Eq 'ELF 64-bit LSB pie executable, ARM aarch64, .*interpreter /system/bin/linker64'; then
  ok "the app's command: $kind"
else
  bad "the app's command: $kind"
fi
if readelf -lW "$tmp/apk/lib/arm64-v8a/libarm32on64.so" | awk '$1 == "LOAD" && $NF != "0x4000" { bad = 1 } END { exit bad }'; then
  ok "the app's command is laid out for pages of 16 KB"
else
  bad "the app's command has a segment not aligned to 16 KB"
fi

# The installers install this release.
if grep -qx "release=\"v$version\"" "$dist/$p-linux-installer.sh" && cmp -s "$dist/$p-linux-installer.sh" "$dist/$p-macos-installer.sh"; then
  ok "the Linux and macOS installers are one script, for v$version"
else
  bad "the Linux and macOS installers"
fi
if grep -qx "  \$release = 'v$version'" "$dist/$p-windows-installer.ps1"; then ok "the Windows installer is for v$version"; else bad "the Windows installer"; fi

# The executable for this machine runs, and packs with the runtime built in.
case "$(uname -s)-$(uname -m)" in
  Linux-x86_64) here=linux-x64 ;;
  Linux-aarch64) here=linux-arm64 ;;
  Darwin-x86_64) here=macos-x64 ;;
  Darwin-arm64) here=macos-arm64 ;;
  *) here="" ;;
esac
if [ -n "$here" ]; then
  bin=$tmp/$here/$p-$here/arm32on64
  out=$("$bin" --version)
  if [ "$out" = "arm32on64 $version" ]; then ok "$here runs: $out"; else bad "$here --version: $out"; fi
  apk=build/test-apps/jni-test.apk
  if [ -f "$apk" ]; then
    if "$bin" inspect "$apk" | grep -q 'needs packing  *yes'; then ok "$here inspects a 32-bit app: it needs packing"; else bad "$here inspect"; fi
    # What pack said goes into the failure, so the log says why: a bundle without a
    # runtime for each ABI, or of another format, is caught here.
    if said=$(ARM32ON64_KEY=$tmp/key.pem "$bin" pack "$apk" -o "$tmp/packed.apk" 2>&1) &&
      "$bin" inspect "$tmp/packed.apk" | grep -q 'needs packing  *no: packed already'; then
      ok "$here packs it with the runtime built in"
      # The runtime has the source's version: one built before the version changed shows here.
      release=$(sed -n 's/^const Release = "\([^"]*\)".*/\1/p' internal/version/version.go)
      if printf '%s\n' "$said" | grep -Eq "runtime $(echo "$release" | sed 's/\./\\./g')( |\$)"; then
        ok "the runtime built in is $release"
      else
        bad "the runtime built in is not $release: $(printf '%s\n' "$said" | grep 'runtime' | head -n 1)"
      fi
    else
      bad "$here pack: $(printf '%s' "$said" | tail -n 1)"
    fi
  else
    echo "skip inspect and pack: no $apk (tests/apps/build.sh)"
  fi
fi

if [ "$fails" -gt 0 ]; then
  echo "check-dist: $fails checks failed"
  exit 1
fi
echo "check-dist: the files of $version are as they should be"
