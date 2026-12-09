#!/bin/sh
# Builds the bootstrap provider into internal/bootstrap/bootstrap.dex, the dex that packing
# adds to every app. Needs a JDK (javac) and the Android SDK: ANDROID_HOME, or ~/android-sdk.
set -eu

# This script's folder and the repository's.
here=$(cd "$(dirname "$0")" && pwd)
root=$(dirname "$here")

# The SDK, its platform 34 and build-tools 34, which the dex is made with.
sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/android-sdk}}
jar=$sdk/platforms/android-34/android.jar
d8=$sdk/build-tools/34.0.0/d8
for f in "$jar" "$d8"; do
    if [ ! -e "$f" ]; then
        echo "build.sh: $f is missing: install platforms;android-34 and build-tools;34.0.0" >&2
        exit 1
    fi
done

# A folder of its own for the class files, removed at the end.
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Java 8 bytecode against Android's classes: what d8 takes for any Android version.
javac --release 8 -nowarn -Xlint:-options -cp "$jar" -d "$work/classes" "$here"/src/arm32on64/*.java

# Android 5 (API 21) is the first that loads a second dex file of an app by itself.
"$d8" --release --min-api 21 --lib "$jar" --output "$work" "$work"/classes/arm32on64/*.class

mkdir -p "$root/internal/bootstrap"
cp "$work/classes.dex" "$root/internal/bootstrap/bootstrap.dex"
echo "built internal/bootstrap/bootstrap.dex ($(wc -c < "$root/internal/bootstrap/bootstrap.dex") bytes)"
