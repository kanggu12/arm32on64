#!/bin/sh
# Start and stop an Android emulator for the tests on an adb server of its own, which sees
# that emulator and nothing else: no phone, and no other emulator on this computer.
#
#   ANDROID_ADB_SERVER_PORT=5137 tests/emulator.sh start AVD PORT
#   ANDROID_ADB_SERVER_PORT=5137 tests/emulator.sh stop PORT
#
# PORT is the emulator's console port, an even number from 5554 to 5682; adb names it
# emulator-PORT, the name to give tests/e2e.sh and runtime/test.sh in ANDROID_SERIAL.
# ANDROID_ADB_SERVER_PORT is the server's port, and must not be adb's default 5037: a server
# started the usual way looks for emulators on ports 5555 to 5585 and takes up every one it
# finds, including those other people's tests are using. This one is started with
# ADB_LOCAL_TRANSPORT_MAX_PORT below that range, so it looks for none, and the emulator,
# started with the same server port, makes itself known to it alone.
#
# start leaves the server and the emulator running for the tests, and checks that the
# server lists the emulator and nothing else; stop ends both. The SDK is ANDROID_HOME, or
# where Android Studio puts it; ANDROID_AVD_HOME picks where the AVD is, as for the
# emulator itself.
set -eu

fail() {
  echo "emulator.sh: $*" >&2
  exit 1
}
usage() {
  echo "usage: ANDROID_ADB_SERVER_PORT=N $0 start AVD PORT | stop PORT" >&2
  exit 2
}
# shellcheck source=scripts/android.sh
. "$(dirname "$0")/../scripts/android.sh"
find_sdk
adb=$sdk/platform-tools/adb
emulator=$sdk/emulator/emulator
server=${ANDROID_ADB_SERVER_PORT:-}
# The default server is shared, and may have been started to look for every emulator.
case "$server" in
  "" | 5037) fail "set ANDROID_ADB_SERVER_PORT to a port of this test's own (not 5037), for every adb command of the test" ;;
  *[!0-9]*) fail "ANDROID_ADB_SERVER_PORT is not a port: $server" ;;
esac
[ -x "$adb" ] || fail "no adb at $adb: set ANDROID_HOME"

# devices: the serials the server lists, one a line.
devices() { "$adb" devices | sed -n '2,$s/[[:space:]].*//p' | grep -v '^$' || true; }

cmd=${1:-}
case "$cmd" in
  start)
    [ $# -eq 3 ] || usage
    avd=$2
    port=$3
    ;;
  stop)
    [ $# -eq 2 ] || usage
    port=$2
    ;;
  *) usage ;;
esac
# An even console port in the emulator's own range: adb's name for it follows from it.
case "$port" in *[!0-9]* | "") usage ;; esac
if [ "$port" -lt 5554 ] || [ "$port" -gt 5682 ] || [ $((port % 2)) -ne 0 ]; then
  fail "PORT is an even number from 5554 to 5682, not $port"
fi
serial=emulator-$port
logs=${TMPDIR:-/tmp}/arm32on64-emulator-$port
export ANDROID_ADB_SERVER_PORT="$server"
# For every adb call below too: one that finds no server starts one, with its own
# environment, and that one must not look for emulators either.
export ADB_LOCAL_TRANSPORT_MAX_PORT=5553

if [ "$cmd" = stop ]; then
  # Only this emulator, through this server; the server goes once nothing is left on it.
  if devices | grep -qx "$serial"; then
    "$adb" -s "$serial" emu kill >/dev/null 2>&1 || true
    i=0
    while devices | grep -qx "$serial" && [ $i -lt 60 ]; do
      sleep 1
      i=$((i + 1))
    done
  fi
  [ -n "$(devices)" ] || "$adb" kill-server >/dev/null 2>&1 || true
  echo "emulator.sh: stopped $serial"
  exit 0
fi

[ -x "$emulator" ] || fail "no emulator at $emulator: sdkmanager emulator"
mkdir -p "$logs"
# The server, run here in a background job so that it certainly has the variable. When a
# server already answers on this port, this one cannot take the port and ends at once.
"$adb" -P "$server" nodaemon server >"$logs/server.log" 2>&1 &
sleep 1
i=0
until "$adb" devices >/dev/null 2>&1; do
  i=$((i + 1))
  [ $i -lt 30 ] || fail "the adb server on port $server did not start: $logs/server.log"
  sleep 1
done
# A server that lists other devices was started some other way: tests on it could reach them.
others=$(devices | grep -vx "$serial" || true)
[ -z "$others" ] || fail "the adb server on port $server lists $(echo "$others" | tr '\n' ' ')- stop it (adb kill-server) and start again"

# The emulator, telling the server on ANDROID_ADB_SERVER_PORT that it is there. With 4 GB of memory, as a new AVD has 2
# and a new device's Android nearly fills them.
"$emulator" -avd "$avd" -port "$port" -no-window -no-audio -no-boot-anim -no-snapshot -memory 4096 \
  -gpu swiftshader_indirect >"$logs/emulator.log" 2>&1 &
pid=$!
i=0
until [ "$("$adb" -s "$serial" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do
  i=$((i + 1))
  # One that has ended, for want of its system image for one, never starts: no wait for that.
  kill -0 "$pid" 2>/dev/null || fail "the emulator ended: $(grep -E 'FATAL|ERROR|PANIC' "$logs/emulator.log" | tail -n 1) ($logs/emulator.log)"
  [ $i -lt 300 ] || fail "$serial did not start in ten minutes: $logs/emulator.log"
  sleep 2
done
# A device that says it has started, for the first time above all, goes on starting what comes with it, and Android
# ends apps for want of memory meanwhile, the one in front too; some images even start over then. Ready once neither
# has happened for ten seconds.
quiet=0
last=
i=0
while [ $quiet -lt 5 ] && [ $i -lt 90 ]; do
  sleep 2
  # The apps ended so far, and the process that runs Android's services: another one after a start over.
  now=$("$adb" -s "$serial" shell 'logcat -d -b all -s lowmemorykiller:I | grep -c Kill; pidof system_server' \
    2>/dev/null | tr '\r\n' '  ' || true)
  if [ -n "$now" ] && [ "$now" = "$last" ]; then quiet=$((quiet + 1)); else quiet=0; fi
  last=$now
  i=$((i + 1))
done
[ $quiet -ge 5 ] || fail "$serial did not settle in three minutes: $logs/emulator.log"
# The server sees this emulator and nothing else.
seen=$(devices | tr '\n' ' ' | sed 's/ $//')
[ "$seen" = "$serial" ] || fail "the adb server on port $server lists $seen, not $serial alone"
echo "emulator.sh: $serial is up, alone on the adb server on port $server"
