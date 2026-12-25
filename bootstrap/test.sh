#!/bin/sh
# Tests how the app's data gets in its place (bootstrap/src/arm32on64/AppData.java), with stand-ins for the few classes of
# Android it uses: what happens when a step fails, or the app ends there. Needs a JDK up to 23, which can still refuse a
# program its writes (java.lang.SecurityManager). Then the settings that the screen on the phone stores, offers and
# says, its shortcut and its colors (SettingsTest), who the provider takes calls from, which copies of expansion files it
# keeps, and whom the owner's provider lets in (ProviderTest), and how a controller's mapping is read and the touches it
# makes (ControllerTest, against the cases in test/controller, which the runtime and the tool are checked against too).
# And what the bootstrap says of the app's libraries: how many there are, at every start, and where none of them reached
# the runtime, which copies of them it finds and what it writes (LibrariesTest).
# The tests write and delete in a temporary folder of their own.
set -eu

here=$(cd "$(dirname "$0")" && pwd)

# The JDK that JAVA_HOME names, or the one on PATH.
[ -z "${JAVA_HOME:-}" ] || PATH=$JAVA_HOME/bin:$PATH
command -v javac >/dev/null || { echo "test.sh: no javac on PATH: install a JDK, or name it in JAVA_HOME" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The test's Bootstrap takes the place of the real one, of which only two methods are needed here. Of the screen's
# classes, those with no drawing in them. The sources are UTF-8 (the screen's Korean words), whatever the locale says.
src=$here/src/arm32on64
javac -encoding UTF-8 -nowarn -Xlint:-options -d "$work/classes" "$here"/test/android/*/*.java "$here"/test/android/*/*/*.java \
  "$here"/test/arm32on64/*.java "$src/AppData.java" "$src/Store.java" "$src/Words.java" "$src/Model.java" "$src/Look.java" "$src/Shortcut.java" \
  "$src/Caller.java" "$src/Obb.java" "$src/Controls.java" "$src/Proof.java" "$src/Libraries.java"
java -Djava.security.manager=allow -cp "$work/classes" arm32on64.AppDataTest "$work/app"
java -Dfile.encoding=UTF-8 -cp "$work/classes" arm32on64.SettingsTest "$work/settings"
java -cp "$work/classes" arm32on64.ProviderTest "$work/provider"
java -cp "$work/classes" arm32on64.ControllerTest "$here/test/controller"
java -Dfile.encoding=UTF-8 -cp "$work/classes" arm32on64.LibrariesTest "$work/libraries"
