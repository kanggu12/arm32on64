#!/bin/sh
# Builds arm32on64's app for the phone: the command itself, built for Android, in the app's library folder, and the
# screens in Java around it. Without Gradle: the SDK's own tools, as bootstrap/build.sh and tests/apps/build.sh use them.
#
#   app/build.sh [--abi arm64-v8a|x86_64|both] [-o FILE]
#
# --abi arm64-v8a, the default, is the app for phones, which a release carries; x86_64 is a test build for an x86_64
# emulator, where the command packs apps with the runtime for x86_64 as it does for such an emulator on a computer;
# both has the two. The app is FILE, by default build/app/arm32on64-VERSION-android.apk (with -x86_64 or -both before
# .apk for the others), VERSION being what scripts/build-version.sh says, or $VERSION.
#
# It is signed with the key in ARM32ON64_APP_KEYSTORE (a PKCS#12 file; its password in ARM32ON64_APP_KEYSTORE_PASSWORD,
# the key's alias in ARM32ON64_APP_KEY_ALIAS, default arm32on64). Without one, with a key made for this build alone and
# thrown away after: such an app installs and runs, and no later build can update it.
#
# Needs a JDK (javac, keytool), Go, the Android SDK (platform 34, build-tools 34) and NDK r25, and the runtime built
# into the command (internal/runtime/embedded, make runtime).
set -eu

here=$(cd "$(dirname "$0")" && pwd)
root=$(dirname "$here")
cd "$root"

abi=arm64-v8a
out=
while [ $# -gt 0 ]; do
    case "$1" in
        --abi) abi=${2:?--abi takes arm64-v8a, x86_64 or both}; shift 2 ;;
        -o) out=${2:?-o takes a file}; shift 2 ;;
        *) echo "usage: app/build.sh [--abi arm64-v8a|x86_64|both] [-o FILE]" >&2; exit 2 ;;
    esac
done
case "$abi" in
    arm64-v8a) abis=arm64-v8a suffix= ;;
    x86_64) abis=x86_64 suffix=-x86_64 ;;
    both) abis="arm64-v8a x86_64" suffix=-both ;;
    *) echo "build.sh: --abi takes arm64-v8a, x86_64 or both, not $abi" >&2; exit 2 ;;
esac

# The SDK and its parts, and the NDK, whose compiler links the command for Android.
# shellcheck source=scripts/android.sh
. "$root/scripts/android.sh"
find_sdk
jar=$sdk/platforms/android-34/android.jar
bt=$sdk/build-tools/34.0.0
find_ndk || {
    echo "build.sh: no Android NDK in $sdk/ndk: install ndk;$ndk_version" >&2
    exit 1
}
for f in "$jar" "$bt/aapt2" "$bt/d8" "$bt/apksigner" "$bt/zipalign"; do
    [ -e "$f" ] || { echo "build.sh: $f is missing: install platforms;android-34 and build-tools;34.0.0" >&2; exit 1; }
done
if [ -n "${JAVA_HOME:-}" ]; then
    PATH=$JAVA_HOME/bin:$PATH
fi
for t in javac keytool go; do
    command -v "$t" >/dev/null || { echo "build.sh: no $t on PATH" >&2; exit 1; }
done
# An app that packs nothing is no app: the runtime has to be in the command.
[ -f internal/runtime/embedded/bundle.json ] || {
    echo "build.sh: no runtime in internal/runtime/embedded: build it (runtime/build.sh, runtime/bundle.sh) and run make runtime" >&2
    exit 1
}

version=${VERSION:-$(scripts/build-version.sh)}
version=${version#v}
# Android's number for the version, which an update must raise: X.Y.Z as X*1000000 + Y*1000 + Z.
code=$(echo "$version" | sed -n 's/^\([0-9]*\)\.\([0-9]*\)\.\([0-9]*\).*/\1 \2 \3/p' | awk '{ print $1 * 1000000 + $2 * 1000 + $3 }')
[ -n "$code" ] || { echo "build.sh: not a version: $version" >&2; exit 1; }
[ -n "$out" ] || out=build/app/arm32on64-$version-android$suffix.apk
mkdir -p "$(dirname "$out")"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
stage=$work/apk
mkdir -p "$stage"

# The command for each ABI, as the app's one library: Android extracts it to a folder from which the app may run it.
# Linked by the NDK's compiler for Android 12, the oldest the app runs on, and laid out for pages of 16 KB.
for a in $abis; do
    case "$a" in
        arm64-v8a) goarch=arm64 cc=aarch64-linux-android31-clang ;;
        x86_64) goarch=amd64 cc=x86_64-linux-android31-clang ;;
    esac
    echo "building the command for $a"
    mkdir -p "$stage/lib/$a"
    GOOS=android GOARCH=$goarch CGO_ENABLED=1 CC=$llvm/bin/$cc go build -trimpath -buildvcs=false \
        -ldflags "-s -w -buildid= -extldflags=-Wl,-z,max-page-size=16384,--build-id=none -X github.com/kanggu12/arm32on64/internal/version.Version=$version" \
        -o "$stage/lib/$a/libarm32on64.so" ./cmd/arm32on64
done

# The licenses the app shows, with the command's and the runtime's.
mkdir -p "$stage/assets/licenses/runtime"
cp LICENSE docs/THIRD_PARTY_NOTICES.md "$stage/assets/licenses/"
cp internal/runtime/embedded/notices/* "$stage/assets/licenses/runtime/"

# The resources and the manifest, with the version.
"$bt/aapt2" compile --dir "$here/res" -o "$work/res.zip"
"$bt/aapt2" link -I "$jar" --manifest "$here/AndroidManifest.xml" --min-sdk-version 31 --target-sdk-version 34 \
    --version-code "$code" --version-name "$version" -o "$work/linked.apk" "$work/res.zip"

# The Java: the app's, with the bootstrap's look and drawing, which it shares with the panel in packed apps, and the
# bootstrap's proof, which the app signs. Java 8 bytecode, for d8 to compile for Android 12.
javac --release 8 -encoding UTF-8 -nowarn -Xlint:-options -cp "$jar" -d "$work/classes" "$here"/src/arm32on64/*.java \
    bootstrap/src/arm32on64/Look.java bootstrap/src/arm32on64/Soft.java bootstrap/src/arm32on64/Proof.java
"$bt/d8" --release --min-api 31 --lib "$jar" --output "$stage" "$work"/classes/arm32on64/*.class

# Into the APK, in one order with one time, so that a build of one commit gives one file. The library is compressed:
# Android extracts it to run it (extractNativeLibs), so it needs no alignment of its own.
cp "$work/linked.apk" "$work/unsigned.apk"
find "$stage" -exec touch -h -d @315532800 {} +
(cd "$stage" && find classes.dex lib assets -type f | LC_ALL=C sort | zip -q -X -9 -@ "$work/unsigned.apk")
"$bt/zipalign" -f 4 "$work/unsigned.apk" "$work/aligned.apk"

# The key: the one given, or one for this build alone.
alias=${ARM32ON64_APP_KEY_ALIAS:-arm32on64}
if [ -n "${ARM32ON64_APP_KEYSTORE:-}" ]; then
    [ -n "${ARM32ON64_APP_KEYSTORE_PASSWORD:-}" ] || { echo "build.sh: ARM32ON64_APP_KEYSTORE_PASSWORD is not set" >&2; exit 1; }
    ks=$ARM32ON64_APP_KEYSTORE
    pass=env:ARM32ON64_APP_KEYSTORE_PASSWORD
else
    ks=$work/throwaway.p12
    ARM32ON64_APP_THROWAWAY=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
    export ARM32ON64_APP_THROWAWAY
    keytool -genkeypair -keystore "$ks" -storetype PKCS12 -storepass "$ARM32ON64_APP_THROWAWAY" -alias "$alias" \
        -keyalg RSA -keysize 3072 -validity 10000 -dname "CN=arm32on64 build" >/dev/null 2>&1
    pass=env:ARM32ON64_APP_THROWAWAY
    echo "signing with a key made for this build alone"
fi
"$bt/apksigner" sign --ks "$ks" --ks-key-alias "$alias" --ks-pass "$pass" --v4-signing-enabled false --out "$out" "$work/aligned.apk"
"$bt/apksigner" verify "$out"
echo "built $out ($(wc -c < "$out") bytes)"
