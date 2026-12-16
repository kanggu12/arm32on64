#!/bin/sh
# Tests how the app's data gets in its place (bootstrap/src/arm32on64/AppData.java), with stand-ins for the few classes of
# Android it uses: what happens when a step fails, or the app ends there. Needs a JDK up to 23, which can still refuse a
# program its writes (java.lang.SecurityManager). The test writes and deletes in a temporary folder of its own.
set -eu

here=$(cd "$(dirname "$0")" && pwd)

# The JDK that JAVA_HOME names, or the one on PATH.
[ -z "${JAVA_HOME:-}" ] || PATH=$JAVA_HOME/bin:$PATH
command -v javac >/dev/null || { echo "test.sh: no javac on PATH: install a JDK, or name it in JAVA_HOME" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The test's Bootstrap takes the place of the real one, of which only two methods are needed here.
javac -nowarn -Xlint:-options -d "$work/classes" "$here"/test/android/*/*.java "$here"/test/arm32on64/*.java "$here/src/arm32on64/AppData.java"
java -Djava.security.manager=allow -cp "$work/classes" arm32on64.AppDataTest "$work/app"
