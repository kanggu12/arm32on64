#!/bin/sh
# Builds the test apps from source into build/test-apps/:
#
#   gles-test.apk     a NativeActivity app drawing with GLES2, armeabi-v7a, target SDK 22
#   vulkan-test.apk   a NativeActivity app drawing with Vulkan, which it links, armeabi-v7a, target SDK 24
#   jni-test.apk      a Java app with a JNI library bound both ways, armeabi-v7a, target SDK 22,
#                     and main.1.org.arm32on64.test.jni.obb, an expansion file it reads; a second
#                     screen, LoadCopy, copies the library, loads the copy by its path and calls it
#   armv6-test.apk    the Java app again with its library built for ARMv6, in lib/armeabi
#   split-test.xapk   the Java app again as a bundle: a base APK, a split APK with the
#                     library, and the expansion file
#   pad-x86_64, pad-arm64-v8a
#                     a game controller for the tests, made through uinput on the device
#                     (pad/pad.c), for an emulator and for a phone
#   plain-test.xapk   an app with no code, which runs as it is, as a bundle with an expansion file
#   squat-test.apk    an app that takes the name of Plain Test's provider for the holder of its key, hands
#                     out documents of any size, and opens app files from a screen of its own as a file
#                     manager does
#
# They have only 32-bit ARM code: the inputs packing is for. Needs a JDK, the Android
# SDK (platform 34, build-tools 34) and NDK r25 at ANDROID_HOME, or where Android
# Studio puts it.
set -eu

# This script's folder, the repository's, and the output folder.
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
out=$root/build/test-apps
mkdir -p "$out"

# The SDK and its parts, and the NDK.
# shellcheck source=scripts/android.sh
. "$root/scripts/android.sh"
find_sdk
jar=$sdk/platforms/android-34/android.jar
bt=$sdk/build-tools/34.0.0
find_ndk || {
    echo "build.sh: no Android NDK in $sdk/ndk: install ndk;$ndk_version" >&2
    exit 1
}
for f in "$jar" "$bt/aapt2" "$bt/d8" "$bt/apksigner" "$bt/zipalign" "$llvm/bin/armv7a-linux-androideabi19-clang"; do
    if [ ! -e "$f" ]; then
        echo "build.sh: $f is missing: install platforms;android-34, build-tools;34.0.0 and ndk;$ndk_version" >&2
        exit 1
    fi
done

# A folder of its own for the intermediate files, removed at the end.
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# A key of the test apps' own, made once; the apps are signed so that they also install as
# they are, on phones that run 32-bit code.
keystore=$out/test-apps.keystore
if [ ! -f "$keystore" ]; then
    keytool -genkeypair -keystore "$keystore" -storepass test-apps -keypass test-apps -alias test \
        -keyalg RSA -keysize 2048 -validity 10000 -dname "CN=Test apps" >/dev/null 2>&1
fi

# The C compiler for 32-bit ARM at API 19, the oldest the NDK builds for.
cc_v7="$llvm/bin/armv7a-linux-androideabi19-clang"

# apk NAME MANIFEST LIBDIR [DEX] [RENAME]: links the manifest, adds the libraries under
# lib/ (when LIBDIR has any) and the dex, aligns and signs into $out/NAME.apk. RENAME gives
# another package name.
apk() {
    name=$1 manifest=$2 libdir=$3 dex=${4:-} rename=${5:-}
    stage=$work/$name
    mkdir -p "$stage"
    if [ -n "$rename" ]; then
        "$bt/aapt2" link -I "$jar" --manifest "$manifest" --rename-manifest-package "$rename" -o "$stage/linked.apk"
    else
        "$bt/aapt2" link -I "$jar" --manifest "$manifest" -o "$stage/linked.apk"
    fi
    # Libraries stored, as Android maps them; the dex compressed.
    if [ -d "$libdir/lib" ]; then
        (cd "$libdir" && zip -q -0 -r "$stage/linked.apk" lib)
    fi
    if [ -n "$dex" ]; then
        (cd "$(dirname "$dex")" && zip -q "$stage/linked.apk" "$(basename "$dex")")
    fi
    "$bt/zipalign" -f -p 4 "$stage/linked.apk" "$stage/aligned.apk"
    "$bt/apksigner" sign --ks "$keystore" --ks-pass pass:test-apps --ks-key-alias test \
        --out "$out/$name.apk" "$stage/aligned.apk"
    rm -f "$out/$name.apk.idsig"
    echo "built build/test-apps/$name.apk"
}

# The GLES app: the NDK's native app glue and the scene, one library.
glue=$ndk/sources/android/native_app_glue
mkdir -p "$work/gles/lib/armeabi-v7a"
"$cc_v7" -shared -fPIC -O2 -Wall -I"$glue" "$here/gles/main.c" "$glue/android_native_app_glue.c" \
    -u ANativeActivity_onCreate -landroid -lEGL -lGLESv2 -llog -lm \
    -o "$work/gles/lib/armeabi-v7a/libglestest.so"
apk gles-test "$here/gles/AndroidManifest.xml" "$work/gles"

# The Vulkan app: the glue and the frames, one library that links libvulkan.so, which the NDK has from Android 7.
mkdir -p "$work/vulkan/lib/armeabi-v7a"
"$llvm/bin/armv7a-linux-androideabi24-clang" -shared -fPIC -O2 -Wall -I"$glue" "$here/vulkan/main.c" "$glue/android_native_app_glue.c" \
    -u ANativeActivity_onCreate -landroid -lvulkan -llog -o "$work/vulkan/lib/armeabi-v7a/libvulkantest.so"
apk vulkan-test "$here/vulkan/AndroidManifest.xml" "$work/vulkan"

# The Java app's code: Java 8 bytecode, then a dex for Android 5 and later.
mkdir -p "$work/java/classes"
javac --release 8 -nowarn -Xlint:-options -cp "$jar" -d "$work/java/classes" \
    "$here"/jni/src/org/arm32on64/test/jni/*.java
"$bt/d8" --release --min-api 19 --lib "$jar" --output "$work/java" "$work"/java/classes/org/arm32on64/test/jni/*.class

# Its library for ARMv7-A.
mkdir -p "$work/jni/lib/armeabi-v7a"
"$cc_v7" -shared -fPIC -O2 -Wall "$here/jni/native/jnitest.c" -llog -o "$work/jni/lib/armeabi-v7a/libjnitest.so"
apk jni-test "$here/jni/AndroidManifest.xml" "$work/jni" "$work/java/classes.dex"

# The expansion file it reads: a fixed pattern, so its CRC-32 is known.
python3 -c "import sys; sys.stdout.buffer.write(bytes(range(256)) * 512)" > "$out/main.1.org.arm32on64.test.jni.obb"

# The same library for ARMv6 in lib/armeabi: the NDK no longer builds armeabi, so clang is
# asked for ARMv6 directly, in ARM mode, without the NDK's start files (built for ARMv7).
mkdir -p "$work/v6/lib/armeabi"
"$llvm/bin/clang" --target=armv6-linux-androideabi19 --sysroot="$llvm/sysroot" -march=armv6 -marm \
    -mfloat-abi=softfp -shared -fPIC -O2 -Wall -nostartfiles "$here/jni/native/jnitest.c" -llog \
    -o "$work/v6/lib/armeabi/libjnitest.so"
sed 's/android:label="JNI Test"/android:label="ARMv6 Test"/' "$here/jni/AndroidManifest.xml" > "$work/v6.xml"
apk armv6-test "$work/v6.xml" "$work/v6" "$work/java/classes.dex" org.arm32on64.test.armv6

# The bundle: the base with the code and no library, the split with the ARMv7-A library, and
# the expansion file, with the manifest.json that .xapk readers look for.
split=org.arm32on64.test.split
sed 's/android:label="JNI Test"/android:label="Split Test"/' "$here/jni/AndroidManifest.xml" > "$work/split.xml"
apk split-base "$work/split.xml" "$work/none" "$work/java/classes.dex" $split
apk split-lib "$here/split/AndroidManifest.xml" "$work/jni"
mkdir -p "$work/xapk/Android/obb/$split"
mv "$out/split-base.apk" "$work/xapk/base.apk"
mv "$out/split-lib.apk" "$work/xapk/config.armeabi_v7a.apk"
cp "$out/main.1.org.arm32on64.test.jni.obb" "$work/xapk/Android/obb/$split/main.1.$split.obb"
cat > "$work/xapk/manifest.json" <<JSON
{
  "xapk_version": 2,
  "package_name": "$split",
  "name": "Split Test",
  "version_code": "1",
  "version_name": "1.0",
  "min_sdk_version": "19",
  "target_sdk_version": "22",
  "split_apks": [
    {"file": "base.apk", "id": "base"},
    {"file": "config.armeabi_v7a.apk", "id": "config.armeabi_v7a"}
  ],
  "expansions": [
    {"file": "Android/obb/$split/main.1.$split.obb", "install_location": "EXTERNAL_STORAGE",
     "install_path": "Android/obb/$split/main.1.$split.obb"}
  ]
}
JSON
rm -f "$out/split-test.xapk"
(cd "$work/xapk" && zip -q -r -D "$out/split-test.xapk" manifest.json base.apk config.armeabi_v7a.apk Android)
echo "built build/test-apps/split-test.xapk"

# The test controller, a program of the device's own: for an x86-64 emulator and for a phone, laid out for pages of
# 16 KB, which newer devices have and which run programs laid out for 4 KB not at all.
for target in x86_64 aarch64; do
    abi=$target
    [ "$target" = aarch64 ] && abi=arm64-v8a
    "$llvm/bin/$target-linux-android24-clang" -O2 -Wall -Wl,-z,max-page-size=16384 "$here/pad/pad.c" -o "$out/pad-$abi"
done
echo "built build/test-apps/pad-x86_64 and pad-arm64-v8a"

# An app that runs as it is, without code, in a bundle with an expansion file: what an install as it is takes.
plain=org.arm32on64.test.plain
apk plain-base "$here/plain/AndroidManifest.xml" "$work/none"
mkdir -p "$work/plain/Android/obb/$plain"
mv "$out/plain-base.apk" "$work/plain/base.apk"
cp "$out/main.1.org.arm32on64.test.jni.obb" "$work/plain/Android/obb/$plain/main.1.$plain.obb"
rm -f "$out/plain-test.xapk"
(cd "$work/plain" && zip -q -r -D "$out/plain-test.xapk" base.apk Android)
echo "built build/test-apps/plain-test.xapk"

# An app that takes the name of Plain Test's provider for the holder of its key, and logs what it is asked.
mkdir -p "$work/squat/classes"
javac --release 8 -nowarn -Xlint:-options -cp "$jar" -d "$work/squat/classes" "$here"/squat/src/org/arm32on64/test/squat/*.java
"$bt/d8" --release --min-api 21 --lib "$jar" --output "$work/squat" "$work"/squat/classes/org/arm32on64/test/squat/*.class
apk squat-test "$here/squat/AndroidManifest.xml" "$work/none" "$work/squat/classes.dex"
