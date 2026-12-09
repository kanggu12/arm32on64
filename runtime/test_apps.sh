#!/bin/sh
# Packs the repository's GLES test app (tests/apps/gles: a NativeActivity with the NDK's native app glue) with this
# runtime and runs it on the device adb sees: it has to start, draw frames, take touches, and stop drawing in the
# background and draw again when it comes back.
#
#   runtime/test_apps.sh     (build first: runtime/bundle.sh and tests/apps/build.sh; needs Go for the packer)
#
# adb is ADB (default adb), with its usual ANDROID_SERIAL and ANDROID_ADB_SERVER_PORT. The test key the app is signed
# with is made in build/runtime on first use, so the user's own key is never touched. Exits 1 when a check failed.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=$(dirname "$here")
out=$repo/build/runtime
adb=${ADB:-adb}
app=$repo/build/test-apps/gles-test.apk
[ -f "$out/bundle/bundle.json" ] || { echo "no runtime bundle; run runtime/bundle.sh" >&2; exit 1; }
[ -f "$app" ] || { echo "no test apps; run tests/apps/build.sh" >&2; exit 1; }
package=org.arm32on64.test.gles
failed=0
passed=0

result() {
    if [ "$1" = 0 ]; then
        echo "PASS $2"
        passed=$((passed + 1))
    else
        echo "FAIL $2"
        printf '%s\n' "$3" | sed 's/^/    /'
        failed=1
    fi
}

# Packed for the device's own ABI (x86_64 on an emulator: a test build without the 32-bit folders, so that the
# emulator's own ARM translation cannot run them instead), with trace on for the input lines.
abi=$($adb shell getprop ro.product.cpu.abi | tr -d '\r')
packed=$out/gles-test-$abi.apk
# The packer's progress lines go to a log, shown only when it fails.
if ! (cd "$repo" && ARM32ON64_KEY="$out/test-key.pem" go run ./cmd/arm32on64 --runtime "$out/bundle" pack "$app" \
    --host-abi "$abi" --set trace=on -o "$packed") >"$out/pack.log" 2>&1; then
    cat "$out/pack.log" >&2
    exit 1
fi
# A copy signed with another key (an earlier test key, a store build) is replaced: install refuses to update it.
$adb install -r "$packed" >/dev/null 2>&1 || { $adb uninstall $package >/dev/null 2>&1 || true; $adb install "$packed" >/dev/null; }
# The app's lines (its own tag and the glue's) and the runtime's, since `since` (a logcat -T time).
log_since() { $adb logcat -d -T "$1" -s a32test:I threaded_app:V arm32:I | tr -d '\r'; }
# Lines that came since `since` matching `pattern`, counted.
count() { log_since "$1" | grep -c -E "$2" || true; }
now() { $adb shell "date '+%m-%d %H:%M:%S.000'" | tr -d '\r'; }

# Start: the scene's first line, then a frame line every 120 frames (two seconds at 60 Hz).
$adb shell am force-stop $package
t0=$(now)
$adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
sleep 7
frames=$(count "$t0" "a32test.*frames [0-9]+ mean")
log_since "$t0" | grep -q "a32test.*started: " && [ "$frames" -ge 2 ] && code=0 || code=1
result $code start "$(log_since "$t0" | grep -E "a32test|cannot" | tail -n 5)"
echo "    $(log_since "$t0" | grep "a32test.*frames" | tail -n 1 | sed 's/.*a32test *: //')"

# Touches: a tap and a swipe in the middle of the screen reach the guest's event loop (the runtime's trace lines of the
# events it handed over) and the app goes on drawing.
size=$($adb shell wm size | tr -d '\r' | sed -n 's/.*: \([0-9]*\)x\([0-9]*\)$/\1 \2/p' | tail -n 1)
w=${size% *}
h=${size#* }
t1=$(now)
$adb shell input tap $((w / 2)) $((h / 2))
$adb shell input swipe $((w / 4)) $((h * 2 / 3)) $((w * 3 / 4)) $((h / 3)) 300
sleep 3
downs=$(count "$t1" "trace: input: touch down")
ups=$(count "$t1" "trace: input: touch up")
frames=$(count "$t1" "a32test.*frames [0-9]+ mean")
[ "$downs" -ge 2 ] && [ "$ups" -ge 2 ] && [ "$frames" -ge 1 ] && code=0 || code=1
result $code touch "$downs presses, $ups releases, $frames frame lines after them"
echo "    $downs presses, $ups releases"

# Background: home pauses the activity and takes its window (the app stops its EGL context), and starting it again
# resumes it with a new window it draws to.
t2=$(now)
$adb shell input keyevent KEYCODE_HOME
sleep 3
log_since "$t2" | grep -q "threaded_app.*Pause:" && log_since "$t2" | grep -q "threaded_app.*NativeWindowDestroyed" && code=0 || code=1
result $code pause "$(log_since "$t2" | grep threaded_app | tail -n 6)"
t3=$(now)
$adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
sleep 6
frames=$(count "$t3" "a32test.*frames [0-9]+ mean")
log_since "$t3" | grep -q "threaded_app.*Resume:" && log_since "$t3" | grep -q "a32test.*started: " && [ "$frames" -ge 2 ] && code=0 || code=1
result $code resume "$(log_since "$t3" | grep -E "threaded_app.*(Resume|NativeWindowCreated)|a32test" | tail -n 5)"

# Still the same process, and no fault on the way.
crashes=$($adb logcat -d -T "$t0" -b crash | tr -d '\r' | grep -c "$package" || true)
$adb shell pidof $package >/dev/null && [ "$crashes" = 0 ] && code=0 || code=1
result $code alive "$crashes crash lines"
$adb shell am force-stop $package

echo "$passed passed"
[ "$failed" = 0 ] && echo "ALL TESTS PASSED" || echo "SOME TESTS FAILED"
exit $failed
