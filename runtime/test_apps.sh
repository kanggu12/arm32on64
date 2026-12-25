#!/bin/sh
# Packs the repository's GLES test app (tests/apps/gles: a NativeActivity with the NDK's native app glue) with this
# runtime and runs it on the device adb sees: it has to start, draw frames, take touches, stop drawing in the
# background and draw again when it comes back, draw the performance overlay (hud) cheaply and without changing the
# app's GL state, and go through the picture settings (scale and the like) with its pixels and its state as it left them. With latency=low
# its frames have to start later, and so reach the screen sooner after their start. Then the Vulkan app (tests/apps/vulkan)
# has to draw with Vulkan, or with the CPU on a device without a Vulkan driver, and not start with vulkan=off.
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
now() { $adb shell "date '+%m-%d %H:%M:%S.000'" | tr -d '\r'; }
# When this started, for the device's crash log at the end.
began=$(now)
# The app's lines (its own tag and the glue's) and the runtime's, kept in a file as they come from now on: the device's
# log may have dropped the first of them by the time they are read. The GL library of the Android 8 emulator logs every
# state query it does not know, a thousand lines a second while glcheck compares the state, and the log then keeps less
# than a minute of the app's lines.
lines=$out/apps-log.txt
$adb logcat -v threadtime -T "$(now)" -s a32test:I a32vk:I threaded_app:V arm32:I >"$lines" 2>/dev/null &
logger=$!
# It ends with the test, however the test ends. Called from the traps alone, which shellcheck does not follow.
# shellcheck disable=SC2329
stop_log() { kill "$logger" 2>/dev/null || true; }
trap stop_log EXIT
# The app's lines and the runtime's since `since` (a logcat -T time: "12-21 02:22:16.000"), which leads each line.
log_since() { tr -d '\r' <"$lines" | awk -v since="$1" 'substr($0, 1, 18) >= since'; }
# Lines that came since `since` matching `pattern`, counted.
count() { log_since "$1" | grep -c -E "$2" || true; }
# Waits until `count` is $3 or more, for at most $4 seconds (20 when not given).
await() {
    tries=0
    while [ "$(count "$1" "$2")" -lt "$3" ] && [ $tries -lt "${4:-20}" ]; do
        sleep 1
        tries=$((tries + 1))
    done
}
# Waits until the app has no process left, for at most 10 seconds, and then for the next second: now gives whole
# seconds, so a line the process logged in the second it ended would be after a start time taken in that same second.
gone() {
    tries=0
    while $adb shell pidof $package >/dev/null 2>&1 && [ $tries -lt 50 ]; do
        sleep 0.2
        tries=$((tries + 1))
    done
    sleep 1
}

# Start: the scene's first line, then a frame line every 120 frames (two seconds at 60 Hz).
$adb shell am force-stop $package
t0=$(now)
$adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
sleep 7
frames=$(count "$t0" "a32test.*frames [0-9]+ mean")
log_since "$t0" | grep -q "a32test.*started: " && [ "$frames" -ge 2 ] && code=0 || code=1
result "$code" start "$(log_since "$t0" | grep -E "a32test|cannot" | tail -n 5)"
echo "    $(log_since "$t0" | grep "a32test.*frames" | tail -n 1 | sed 's/.*a32test *: //')"

# Newer Android tells at an old app's first start, in a window over it, that it was made for an older version: closed, as
# it would take the touches. The last focus dumpsys window names is the window in front: after an ANR it begins with the
# windows of that moment, whose focus is gone.
case "$($adb shell dumpsys window | grep mCurrentFocus | tail -n 1)" in
    *DeprecatedTargetSdk*)
        $adb shell input keyevent KEYCODE_BACK
        sleep 1
        ;;
esac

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
result "$code" touch "$downs presses, $ups releases, $frames frame lines after them"
echo "    $downs presses, $ups releases"

# Background: home pauses the activity and takes its window (the app stops its EGL context), and starting it again
# resumes it with a new window it draws to. Android 9 stops the activity and lets its window go without a word to the
# app, which finds a new one when it comes back: a NativeActivity of 64-bit code does the same there, without the
# runtime. There the stop is what counts.
t2=$(now)
$adb shell input keyevent KEYCODE_HOME
sleep 3
window_gone="NativeWindowDestroyed"
[ "$($adb shell getprop ro.build.version.sdk | tr -d '\r')" = 28 ] && window_gone="Stop:"
log_since "$t2" | grep -q "threaded_app.*Pause:" && log_since "$t2" | grep -q "threaded_app.*$window_gone" && code=0 || code=1
result "$code" pause "$(log_since "$t2" | grep threaded_app | tail -n 6)"
t3=$(now)
$adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
sleep 6
frames=$(count "$t3" "a32test.*frames [0-9]+ mean")
log_since "$t3" | grep -q "threaded_app.*Resume:" && log_since "$t3" | grep -q "a32test.*started: " && [ "$frames" -ge 2 ] && code=0 || code=1
result "$code" resume "$(log_since "$t3" | grep -E "threaded_app.*(Resume|NativeWindowCreated)|a32test" | tail -n 5)"

# Still the same process, and no fault on the way.
crashes=$($adb logcat -d -T "$t0" -b crash | tr -d '\r' | grep -c "$package" || true)
$adb shell pidof $package >/dev/null && [ "$crashes" = 0 ] && code=0 || code=1
result "$code" alive "$crashes crash lines"
$adb shell am force-stop $package

# The performance overlay, set for the app as properties (cleared again on the way out): drawn every frame, costing
# under 0.3 ms a frame on the swapping thread (the stats line every 600 frames; the lowest of those past the first, which
# has the first frame's set-up, counts: one second of a busy computer must not fail it), and with the test aid glcheck the
# copy of the app's GL state equal to the driver's before and after every frame.
props=debug.arm32on64.$package
clear_props() { $adb shell "setprop $props.hud ''; setprop $props.stats ''; setprop $props.glcheck ''" >/dev/null 2>&1 || true; }
trap 'stop_log; clear_props' EXIT
$adb shell "setprop $props.hud on; setprop $props.stats on; setprop $props.glcheck on"
t4=$(now)
$adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
# Three stats lines and two of glcheck's, which come every ten seconds at 60 frames a second; longer on a busy computer.
await "$t4" "stats: hud " 3 60
await "$t4" "arm32: glcheck: 1200 checks" 2 30
renderer=$(log_since "$t4" | grep "arm32: hud: drawing with" | tail -n 1 | sed 's/.*drawing with //')
checks=$(log_since "$t4" | grep -c "arm32: glcheck: 1200 checks, 0 with" || true)
unlike=$(log_since "$t4" | grep "arm32: glcheck:" | grep -v -c ": 1200 checks, 0 with" || true)
cost=$(log_since "$t4" | grep "stats: hud " | sed -n 's/.*stats: hud \([0-9.]*\) ms.*/\1/p' | sed 1d | sort -n | head -n 1)
$adb shell am force-stop $package
clear_props
[ -n "$renderer" ] && [ "$checks" -ge 2 ] && [ "$unlike" = 0 ] && awk -v c="$cost" 'BEGIN { exit !(c != "" && c < 0.3) }' && code=0 || code=1
result "$code" hud "$(log_since "$t4" | grep -E "hud|glcheck" | tail -n 6)"
echo "    $cost ms a frame, $checks times 1200 checks of the state matched, on $renderer"

# The picture settings on a real window, with the samples the app asks for: the window is drawn at the scale asked, the app
# finds its own pixels and state (its lines "window ... as drawn"), the copy of its GL state is the driver's, and the
# same after the screen has turned and after a pause. The screen is turned while the app shows: the home screen has a turn
# of its own. How it turns ("free", or "lock" and a turn) is put back at the end.
rotation="wm user-rotation"
turns=$($adb shell "$rotation" 2>/dev/null | tr -d '\r' | grep -E '^(free|lock [0-3])$' || true)
if [ -z "$turns" ]; then
    case "$($adb shell "wm help 2>&1" | tr -d '\r')" in
        # Android 11 has another name for it, and does not tell how it is.
        *set-user-rotation*) rotation="wm set-user-rotation" turns=free ;;
        # Android 10 and older have neither: the two system settings that the screen's turn follows, whether it turns
        # with the device and the turn it keeps otherwise, as they are now.
        *)
            rotation=settings
            turns=$($adb shell "settings get system accelerometer_rotation; settings get system user_rotation" | tr -d '\r' | tr '\n' ' ')
            ;;
    esac
fi
# turn_screen "lock N" turns the screen by N quarters and keeps it so; turn_screen "$turns" puts back how it turned.
turn_screen() {
    [ "$rotation" = settings ] || { $adb shell "$rotation $1"; return; }
    case "$1" in
        "lock "*) $adb shell "settings put system accelerometer_rotation 0; settings put system user_rotation ${1#lock }" ;;
        *)
            # The two values as they were; one that was never set ("null") stays as the device has it now.
            # shellcheck disable=SC2086 # the two values, each a word
            set -- $1
            [ "${2:-null}" = null ] || $adb shell "settings put system user_rotation $2"
            [ "${1:-null}" = null ] || $adb shell "settings put system accelerometer_rotation $1"
            ;;
    esac
}
clear_picture() {
    for k in scale upscale antialias saturation slowgpu slowframe glcheck; do $adb shell "setprop $props.$k ''"; done >/dev/null 2>&1 || true
    turn_screen "$turns" >/dev/null 2>&1 || true
}
trap 'stop_log; clear_props; clear_picture' EXIT
for settings in "scale=50" "scale=67 upscale=nis antialias=smaa" "scale=150 antialias=fxaa saturation=50"; do
    for s in $settings glcheck=on; do $adb shell "setprop $props.${s%%=*} ${s#*=}"; done
    # The run before gone first, so that none of its last lines count as this one's.
    gone
    t5=$(now)
    looked="a32test.*window .*: (as drawn|WRONG)"
    $adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
    await "$t5" "$looked" 1
    # Upright, on its side, and back.
    for turn in 0 1 0; do
        # The log is read from a whole second on: the lines before it are not of this part.
        sleep 1
        t6=$(now)
        turn_screen "lock $turn"
        await "$t6" "$looked" 1
    done
    sleep 1
    t6=$(now)
    $adb shell input keyevent KEYCODE_HOME
    await "$t6" "threaded_app.*NativeWindowDestroyed" 1
    sleep 1
    t6=$(now)
    $adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
    await "$t6" "$looked" 1
    $adb shell am force-stop $package
    for s in $settings glcheck=on; do $adb shell "setprop $props.${s%%=*} ''"; done
    percent=${settings%% *}
    percent=${percent#scale=}
    # The window upright, on its side, upright, and made again: four buffers at least, of both shapes.
    drawn=$(log_since "$t5" | grep "arm32: picture: a window of .*($percent %)" || true)
    shapes=$(echo "$drawn" | sed -n 's/.*a window of \([0-9]*\) x \([0-9]*\) drawn.*/\1 \2/p' | awk '{ print ($1 > $2) }' | sort -u | wc -l)
    right=$(count "$t5" "a32test.*window .*: as drawn")
    wrong=$(count "$t5" "a32test.*window .*: WRONG|glcheck: the copy is unlike|picture: the .* does not build")
    [ "$(echo "$drawn" | grep -c .)" -ge 4 ] && [ "$shapes" = 2 ] && [ "$right" -ge 4 ] && [ "$wrong" = 0 ] && code=0 || code=1
    result "$code" "picture, $settings" "$(log_since "$t5" | grep -E "picture|glcheck|a32test.*window" | tail -n 12)"
    echo "    $right looks at the window, each as drawn"
done
# The scale that goes by the GPU: with a GPU made slow (slowgpu) it goes down step by step, the app's pixels and state as
# it left them, and with a slow CPU (slowframe) it stays. A device that does not tell when its GPU is done says so.
for slow in slowgpu slowframe; do
    for s in scale=auto upscale=linear $slow=40 glcheck=on; do $adb shell "setprop $props.${s%%=*} ${s#*=}"; done
    # The run before is ended, and its process gone, before this one's lines are counted: a process that force-stop is
    # ending can still log for a moment, and its last step down was once counted as this run's.
    gone
    t7=$(now)
    $adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
    await "$t7" "$looked" 1
    [ $slow = slowframe ] || await "$t7" "render scale (goes to 75 %|stays)" 1
    sleep 4
    $adb shell am force-stop $package
    for s in scale=auto upscale=linear $slow=40 glcheck=on; do $adb shell "setprop $props.${s%%=*} ''"; done
    steps=$(count "$t7" "frames come late; the render scale goes to")
    untold=$(count "$t7" "does not tell when the GPU is done")
    right=$(count "$t7" "a32test.*window .*: as drawn")
    wrong=$(count "$t7" "a32test.*window .*: WRONG|glcheck: the copy is unlike|picture: the .* does not build")
    [ "$right" -ge 1 ] && [ "$wrong" = 0 ] && code=0 || code=1
    case "$slow $untold" in
        "slowgpu 0") [ "$steps" -ge 2 ] || code=1 ;;
        *) [ "$steps" = 0 ] || code=1 ;;
    esac
    result "$code" "picture, scale=auto, $slow" "$(log_since "$t7" | grep -E "picture|glcheck|a32test.*window" | tail -n 12)"
    [ "$untold" = 0 ] && echo "    $steps steps down" || echo "    this device does not tell when its GPU is done"
done
clear_picture

# The latency setting: at "low" a frame takes less time from its start to the screen than at "normal", and the app's pixels
# and state are as it left them. At "normal" no frame is held back. Also at half of a 60 Hz display's rate, where a compositor
# may take frames at every second refresh only. A device that does not tell when it takes a frame says so.
clear_latency() {
    for k in latency framerate stats glcheck; do $adb shell "setprop $props.$k ''"; done >/dev/null 2>&1 || true
}
trap 'stop_log; clear_props; clear_picture; clear_latency' EXIT
for settings in latency=normal latency=low "framerate=30 latency=normal" "framerate=30 latency=low"; do
    latency=${settings##*=}
    for s in $settings stats=on glcheck=on; do $adb shell "setprop $props.${s%%=*} ${s#*=}"; done
    # The run before gone first, so that none of its last lines count as this one's.
    gone
    t8=$(now)
    $adb shell am start -W -n $package/android.app.NativeActivity >/dev/null
    # The statistics come every five seconds; the first are those of the start.
    await "$t8" "stats: ms from a frame's start" 3
    if [ "$latency" = low ]; then
        # Frames are held once enough of them say what they need, which takes longer on a busy computer. What counts is the
        # first time that is wholly after that.
        await "$t8" "latency: frames start" 1
        t9=$(now)
        await "$t9" "stats: ms from a frame's start" 2
    fi
    $adb shell am force-stop $package
    clear_latency
    log_since "$t8" | grep -E "latency:|from a frame's start|glcheck|a32test.*window" >"$out/latency.log" || true
    # The best p50 of the run: for low, of those after frames were first held; else of those after the start's own. The
    # runtime lets frames go as they come again for a while when they miss, as on a busy computer, so the last one need
    # not be one of a held frame.
    took=$(awk -v low="$latency" '
        /latency: frames start just in time/ { held = 1 }
        /from a frame.s start to the screen p50/ {
            for (i = 1; i <= NF; i++) if ($i == "p50") v = $(i + 1) + 0
            n++
            if ((low == "low" && held) || (low != "low" && n > 1)) if (best == "" || v < best) best = v
        }
        END { if (best != "") print best }' "$out/latency.log")
    held=$(grep -c "latency: frames start just in time" "$out/latency.log" || true)
    untold=$(grep -c "latency: frames start as they come, as this device" "$out/latency.log" || true)
    right=$(grep -c "window .*: as drawn" "$out/latency.log" || true)
    wrong=$(grep -c -E "window .*: WRONG|glcheck: the copy is unlike" "$out/latency.log" || true)
    [ "$right" -ge 1 ] && [ "$wrong" = 0 ] && code=0 || code=1
    case "$latency $untold" in
        "low 0") [ "$held" = 1 ] && awk -v low="$took" -v normal="$before" 'BEGIN { exit !(low > 0 && low < normal) }' || code=1 ;;
        *) [ "$held" = 0 ] || code=1 ;;
    esac
    result "$code" "$settings" "$(cat "$out/latency.log")"
    [ "$untold" = 0 ] && echo "    ${took:-?} ms from a frame's start to the screen" || echo "    this device does not tell when it takes a frame"
    before=$took
done

# The Vulkan app (tests/apps/vulkan), which links libvulkan.so: packing finds that it needs Vulkan and says so, and the
# runtime gives it Vulkan with the setting at its default, auto. On a device with a Vulkan driver it draws its frames with
# it and finds its window's frame as it drew it; on one without, it finds no instance or no GPU for it, and starts all
# the same and draws with the CPU. It draws again when it comes back from the home screen. With vulkan=off it does not start: the
# guest's linker finds no libvulkan.so, as on a phone without Vulkan.
vkpackage=org.arm32on64.test.vulkan
vkpacked=$out/vulkan-test-$abi.apk
if (cd "$repo" && ARM32ON64_KEY="$out/test-key.pem" go run ./cmd/arm32on64 --runtime "$out/bundle" pack "$repo/build/test-apps/vulkan-test.apk" \
    --host-abi "$abi" -o "$vkpacked") >"$out/pack-vulkan.log" 2>&1; then
    grep -q "offered the Vulkan library to its 32-bit code, which needs it: libvulkantest.so links libvulkan.so" "$out/pack-vulkan.log" && code=0 || code=1
    result "$code" "vulkan app: packing finds that it needs Vulkan" "$(cat "$out/pack-vulkan.log")"
    timeout 120 "$adb" install -r "$vkpacked" >/dev/null 2>&1 || { timeout 60 "$adb" uninstall $vkpackage >/dev/null 2>&1 || true; timeout 120 "$adb" install "$vkpacked" >/dev/null; }
    driver=0
    timeout 30 "$adb" shell pm list features | grep -q "android.hardware.vulkan.level" && driver=1
    for round in start again; do
        t0=$(now)
        if [ $round = start ]; then
            timeout 30 "$adb" shell am force-stop $vkpackage
            timeout 60 "$adb" shell am start -W -n $vkpackage/android.app.NativeActivity >/dev/null || true
        else
            # The home screen, then the app again: its window goes and comes back.
            timeout 30 "$adb" shell input keyevent KEYCODE_HOME
            sleep 2
            t0=$(now)
            timeout 60 "$adb" shell am start -W -n $vkpackage/android.app.NativeActivity >/dev/null || true
        fi
        await "$t0" "a32vk.*frames [0-9]+ with" 2 25
        if [ $driver = 1 ]; then
            frames=$(count "$t0" "a32vk.*frames [0-9]+ with Vulkan")
            [ "$frames" -ge 2 ] && [ "$(count "$t0" "a32vk.*window as drawn")" -ge 1 ] && [ "$(count "$t0" "a32vk.*WRONG")" = 0 ] && code=0 || code=1
            result "$code" "vulkan app, $round: frames drawn with Vulkan, the window as drawn" "$(log_since "$t0" | grep -E "a32vk|vulkan|cannot" | tail -n 8)"
        else
            code=0
            [ "$(count "$t0" "a32vk.*frames [0-9]+ with the CPU")" -ge 2 ] || code=1
            # At the first start it found no instance or no GPU.
            [ $round = again ] || log_since "$t0" | grep -q "a32vk.*no Vulkan driver here" || code=1
            result "$code" "vulkan app, $round, a device without Vulkan: it finds no driver, and draws with the CPU" \
                "$(log_since "$t0" | grep -E "a32vk|vulkan|cannot" | tail -n 8)"
        fi
    done
    timeout 30 "$adb" shell "setprop debug.arm32on64.$vkpackage.vulkan off"
    timeout 30 "$adb" shell am force-stop $vkpackage
    gone_vk() { tries=0; while timeout 10 "$adb" shell pidof $vkpackage >/dev/null 2>&1 && [ $tries -lt 50 ]; do sleep 0.2; tries=$((tries + 1)); done; sleep 1; }
    gone_vk
    t0=$(now)
    timeout 60 "$adb" shell am start -n $vkpackage/android.app.NativeActivity >/dev/null || true
    await "$t0" 'library "libvulkan.so" not found' 1 15
    sleep 3
    [ "$(count "$t0" 'library "libvulkan.so" not found')" -ge 1 ] && [ "$(count "$t0" "a32vk.*frames")" = 0 ] && code=0 || code=1
    result "$code" "vulkan app, vulkan=off: it does not start, as on a phone without Vulkan" "$(log_since "$t0" | grep -E "a32vk|vulkan|cannot" | tail -n 8)"
    timeout 30 "$adb" shell "setprop debug.arm32on64.$vkpackage.vulkan ''"
    timeout 30 "$adb" shell am force-stop $vkpackage
    timeout 60 "$adb" uninstall $vkpackage >/dev/null 2>&1 || true
else
    result 1 "vulkan app: packing" "$(cat "$out/pack-vulkan.log")"
fi

echo "$passed passed"
# After a failure, what crashed of Android's own meanwhile: an emulator image may be why.
[ "$failed" = 0 ] || "$repo/tests/device_crashes.sh" "$began"
[ "$failed" = 0 ] && echo "ALL TESTS PASSED" || echo "SOME TESTS FAILED"
exit $failed
