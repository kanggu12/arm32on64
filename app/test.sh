#!/bin/sh
# Tests the app's logic that has no screen in it (app/test/arm32on64/AppTest.java): the command's JSON and steps, file
# names, what the phone runs, the verdict on an app file against the command's (app/test/verdicts.json), the steps an
# import shows, the words in both languages, and the files a report takes. Needs a JDK and the Android SDK's platform
# 34, whose classes are there to be loaded and are never called. It writes nothing but its classes, in a temporary
# folder of its own.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
root=$(dirname "$here")
# shellcheck source=scripts/android.sh
. "$root/scripts/android.sh"
find_sdk
jar=$sdk/platforms/android-34/android.jar
[ -f "$jar" ] || { echo "test.sh: no $jar: install platforms;android-34" >&2; exit 1; }
[ -z "${JAVA_HOME:-}" ] || PATH=$JAVA_HOME/bin:$PATH
command -v javac >/dev/null || { echo "test.sh: no javac on PATH: install a JDK, or name it in JAVA_HOME" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# The app's sources and the bootstrap's that it is built with, as app/build.sh compiles them.
javac -encoding UTF-8 -nowarn -Xlint:-options -cp "$jar" -d "$work/classes" "$here"/src/arm32on64/*.java "$here"/test/arm32on64/*.java \
  "$root/bootstrap/src/arm32on64/Look.java" "$root/bootstrap/src/arm32on64/Soft.java" "$root/bootstrap/src/arm32on64/Proof.java"
java -Dfile.encoding=UTF-8 -cp "$work/classes:$jar" arm32on64.AppTest "$here/test/verdicts.json" "$here/src/arm32on64"
