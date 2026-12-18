#!/bin/sh
# Builds the bootstrap provider into internal/bootstrap/bootstrap.dex, the dex that packing
# adds to every app. Needs a JDK (javac) and the Android SDK: ANDROID_HOME, or where Android
# Studio puts it. The JDK is the one JAVA_HOME names, or the javac on PATH.
#
# CI builds it again and compares it with the committed file, with JDK 21, which is the
# reference, and d8 from build-tools 34.0.0. JDK 17 and 25 give the same bytes.
set -eu

# This script's folder and the repository's.
here=$(cd "$(dirname "$0")" && pwd)
root=$(dirname "$here")

# The SDK, its platform 34 and build-tools 34, which the dex is made with.
# shellcheck source=scripts/android.sh
. "$root/scripts/android.sh"
find_sdk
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

# One JDK for both steps: d8 is a script that runs the java on PATH, whatever JAVA_HOME says.
if [ -n "${JAVA_HOME:-}" ]; then
    # Named and not there: another one in its place would not be what was asked for.
    [ -x "$JAVA_HOME/bin/javac" ] || { echo "build.sh: JAVA_HOME is $JAVA_HOME, which has no bin/javac" >&2; exit 1; }
    PATH=$JAVA_HOME/bin:$PATH
fi
command -v javac >/dev/null || { echo "build.sh: no javac on PATH: install a JDK, or name it in JAVA_HOME" >&2; exit 1; }

# Java 8 bytecode against Android's classes: what d8 takes for any Android version. The sources are UTF-8 (the
# screen's Korean words), whatever the locale says.
javac --release 8 -encoding UTF-8 -nowarn -Xlint:-options -cp "$jar" -d "$work/classes" "$here"/src/arm32on64/*.java

# Android 7 (API 24) is the oldest a packed app installs on (bootstrap.MinSDK).
"$d8" --release --min-api 24 --lib "$jar" --output "$work" "$work"/classes/arm32on64/*.class

mkdir -p "$root/internal/bootstrap"
cp "$work/classes.dex" "$root/internal/bootstrap/bootstrap.dex"
echo "built internal/bootstrap/bootstrap.dex ($(wc -c < "$root/internal/bootstrap/bootstrap.dex") bytes)"
