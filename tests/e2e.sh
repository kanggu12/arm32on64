#!/bin/sh
# The command line against an Android emulator, end to end: install the test apps (tests/apps/build.sh), run them with
# the runtime, change settings and see the runtime read them, restart the device and see them kept, update an app and
# see its data kept, copy expansion files, start a NativeActivity app that draws with GLES and its overlay, press both
# apps with a game controller, collect a report, and run an app that loads a copy of its library by its path: reported
# at its first start as one in which the runtime did not start, run through the runtime from its second.
#
#   ANDROID_SERIAL=emulator-5554 tests/e2e.sh
#
# ARM32ON64 is the command (default dist/arm32on64, make build with the runtime built in); ADB is adb (default adb, on
# the PATH); E2E_REBOOT=0 leaves out the restart of the device; E2E_LOGS=DIR keeps the device's whole log in DIR as each
# check fails, while the moment is still in it. It runs only on an emulator: it uninstalls the test apps and restarts the
# device. Prints a PASS or FAIL line per check; exits 1 when one failed.
set -u
here=$(cd "$(dirname "$0")" && pwd)
repo=$(dirname "$here")
apps=$repo/build/test-apps
bin=${ARM32ON64:-$repo/dist/arm32on64}
adb=${ADB:-adb}
serial=${ANDROID_SERIAL:-}
fails=0
checks=0
# What the last step printed: a failing check shows it, so the run says why.
last=""

say() { printf '%s\n' "$*"; }
# check NAME COMMAND...: runs the command, and counts a PASS or a FAIL under the name.
check() {
    name=$1
    shift
    checks=$((checks + 1))
    if "$@"; then
        say "PASS $name"
    else
        say "FAIL $name"
        [ -n "$last" ] && printf '%s\n' "$last" | sed 's/^/    /'
        fails=$((fails + 1))
        # An emulator whose system_server ended just then fails the check too, and this says so.
        "$here/device_crashes.sh" | sed 's/^/    /'
        keep_log "$name"
    fi
}
# keep_log NAME: with E2E_LOGS set, writes the device's log as it is now into that folder, under the failure's number and
# name. The steps after a failure clear the log and uninstall the apps, so a log taken at the end no longer holds the moment.
keep_log() {
    [ -n "${E2E_LOGS:-}" ] || return 0
    # The folder may not be there yet; a log that cannot be kept must not fail the run.
    mkdir -p "$E2E_LOGS" || return 0
    # The name as a file name: letters and digits, the rest as dashes.
    file="$E2E_LOGS/$fails-$(printf '%s' "$1" | tr -c 'A-Za-z0-9' '-' | cut -c1-60).txt"
    # Every buffer, crashes and the kernel's too: an app that ends at once leaves its reason in the crash buffer. A device
    # that does not answer must not hold the run up.
    timeout 60 "$adb" logcat -d -b all >"$file" 2>&1 || true
}
# has TEXT WORDS: whether TEXT holds WORDS, for check.
has() { printf '%s' "$1" | grep -qF -- "$2"; }

# One device, named, and an emulator: the script uninstalls apps and restarts the device, which it must never do to a
# phone. adb's own variable picks the device for every adb and arm32on64 call below.
[ -n "$serial" ] || { say "e2e: set ANDROID_SERIAL to the emulator to test on (adb devices lists it)"; exit 2; }
export ANDROID_SERIAL="$serial"
qemu=$("$adb" -s "$serial" shell getprop ro.kernel.qemu 2>/dev/null | tr -d '\r')
boot_qemu=$("$adb" -s "$serial" shell getprop ro.boot.qemu 2>/dev/null | tr -d '\r')
[ "$qemu" = 1 ] || [ "$boot_qemu" = 1 ] || { say "e2e: $serial is not an emulator: the test runs only on one"; exit 2; }
# And the adb server sees nothing else: a server that also reaches a phone or another emulator could have the test, or a
# slip in it, act on that one. tests/emulator.sh starts an emulator on a server of its own.
seen=$("$adb" devices | sed -n '2,$s/[[:space:]].*//p' | grep -v '^$' | tr '\n' ' ' | sed 's/ $//')
[ "$seen" = "$serial" ] || {
    say "e2e: the adb server sees $seen: it must see $serial alone (tests/emulator.sh starts one that does)"
    exit 2
}
[ -x "$bin" ] || { say "e2e: no command at $bin: make build (with the runtime), or set ARM32ON64"; exit 2; }
for f in jni-test.apk armv6-test.apk split-test.xapk gles-test.apk main.1.org.arm32on64.test.jni.obb pad-x86_64 pad-arm64-v8a; do
    [ -f "$apps/$f" ] || { say "e2e: no $apps/$f: run tests/apps/build.sh"; exit 2; }
done
# A key of the test's own, so the user's key is neither made nor used.
work=$(mktemp -d)
# The folder goes when the script ends, however it ends.
trap 'rm -rf "$work"' EXIT
# Stopped with ctrl+c or kill: the script ends there (the EXIT trap then removes the folder), not going on without it.
trap 'exit 130' INT TERM
export ARM32ON64_KEY="$work/signing-key.pem"

jni=org.arm32on64.test.jni
v6=org.arm32on64.test.armv6
split=org.arm32on64.test.split
gles=org.arm32on64.test.gles

# run_frames PACKAGE: starts a drawing app afresh and sets log to its lines and the runtime's once it has drawn 240
# frames (two frame lines), or after 30 seconds.
run_frames() {
    # Empty until it has run: the checks after one that does not start then fail, and say what it did say.
    log=
    "$adb" shell am force-stop "$1" >/dev/null 2>&1
    "$adb" logcat -c
    last=$("$bin" start "$1" 2>&1) || return 1
    i=0
    while [ $i -lt 30 ]; do
        log=$("$adb" logcat -d -s a32test:I arm32:I 2>/dev/null | tr -d '\r')
        [ "$(printf '%s\n' "$log" | grep -c "frames [0-9]* mean")" -ge 2 ] && break
        sleep 1
        i=$((i + 1))
    done
    last=$log
    # Android 17 asks by itself whether an older app may notify, at the app's first start.
    answer_question
    "$adb" shell am force-stop "$1" >/dev/null 2>&1
}

# on_top: the activity in front, as the activity manager names it: mResumedActivity, and ResumedActivity since Android 13.
on_top() { "$adb" shell dumpsys activity activities | tr -d '\r' | sed -n 's/.*ResumedActivity[:=] *ActivityRecord{[^ ]* [^ ]* \([^ ]*\).*/\1/p' | head -n 1; }

# answer_question: says no to a permission question on the screen. One left there would come up in place of its app at the
# app's next start, and the app would not run.
answer_question() {
    question=$(on_top)
    case "$question" in
        */*.GrantPermissionsActivity)
            "$adb" shell input keyevent KEYCODE_BACK
            sleep 1
            # Newer Android keeps the question up until it is answered: its app is ended instead.
            case "$(on_top)" in */*.GrantPermissionsActivity) "$adb" shell am force-stop "${question%%/*}" ;; esac
            ;;
    esac
}

# run_app PACKAGE: starts the app afresh, waits for its last line ("runs: N") for up to 60 seconds, and sets log to its
# lines and the runtime's. The packed app asks once, on its first screen, for the permissions it was given at install
# before: asked is the activity that asked, and the question is answered no, so that it does not stand in front of the
# app at its next start.
run_app() {
    log=
    asked=
    "$adb" shell am force-stop "$1" >/dev/null 2>&1
    "$adb" logcat -c
    last=$("$bin" start "$1" 2>&1) || return 1
    i=0
    while [ $i -lt 60 ]; do
        log=$("$adb" logcat -d -s a32test:I arm32:I 2>/dev/null | tr -d '\r')
        has "$log" "runs: " && break
        sleep 1
        i=$((i + 1))
    done
    # The question comes up just after the app's screen.
    sleep 2
    asked=$(on_top)
    # The bootstrap's lines as well, which say what it asked for.
    log=$("$adb" logcat -d -s a32test:I arm32:I arm32on64:I 2>/dev/null | tr -d '\r')
    last=$log
    answer_question
}

# settings_of PACKAGE [FIELD]: what list --json gives for the app, as k=v words in key order: its settings, or
# where each comes from (sources); with FIELD engine, its engine.
settings_of() {
    "$bin" list --json | python3 -c '
import json, sys
for app in json.load(sys.stdin):
    if app["package"] == sys.argv[1]:
        field = sys.argv[2]
        value = app.get(field)
        if isinstance(value, dict) or value is None:
            print(" ".join(k + "=" + v for k, v in sorted((value or {}).items())))
        else:
            print(value)
' "$1" "${2:-settings}"
}

# pid_of PACKAGE: the app's process, or nothing when it does not run.
pid_of() { "$adb" shell pidof "$1" | tr -d '\r'; }

# ui_find ATTRIBUTE VALUE: whether the window in front has a view whose ATTRIBUTE (content-desc, resource-id) is VALUE, an
# extended regular expression, as uiautomator finds it; its bounds go into bounds, four numbers. Sets last to what
# uiautomator said where there is none. Once: wait_until tries again.
ui_find() {
    # In the shell's own folder, which is there for it on every Android, and not in the shared storage.
    last=$("$adb" shell uiautomator dump /data/local/tmp/e2e-ui.xml 2>&1 | tr -d '\r')
    bounds=$("$adb" shell cat /data/local/tmp/e2e-ui.xml 2>/dev/null | tr -d '\r' | tr '>' '\n' | grep -E "$1=\"$2\"" |
        head -n 1 | sed -n 's/.*bounds="\[\([0-9]*\),\([0-9]*\)\]\[\([0-9]*\),\([0-9]*\)\]".*/\1 \2 \3 \4/p')
    # The screen as uiautomator saw it, kept with E2E_LOGS where it had no such view: what was in front, and what it said.
    if [ -z "$bounds" ] && [ -n "${E2E_LOGS:-}" ] && mkdir -p "$E2E_LOGS"; then
        "$adb" shell cat /data/local/tmp/e2e-ui.xml >"$E2E_LOGS/screen-$(date +%H%M%S).xml" 2>/dev/null || true
    fi
    "$adb" shell rm -f /data/local/tmp/e2e-ui.xml
    [ -n "$bounds" ] || { last="no view with $1=\"$2\": $last"; return 1; }
}

# ui_tap ATTRIBUTE VALUE: taps the middle of the first view that ui_find finds; fails when there is none.
ui_tap() {
    ui_find "$1" "$2" || return 1
    # shellcheck disable=SC2086 # the four numbers, each a word
    set -- $bounds
    "$adb" shell input tap $((($1 + $3) / 2)) $((($2 + $4) / 2))
}

# wait_until SECONDS COMMAND...: runs COMMAND about once a second until it succeeds, for at most SECONDS; fails then. A
# busy computer makes the emulator slow, and a screen's first frame slower still, as its software GPU compiles shaders
# then: a fixed wait would race it.
wait_until() {
    until_end=$(($(date +%s) + $1))
    shift
    until "$@"; do
        [ "$(date +%s)" -lt "$until_end" ] || return 1
        sleep 1
    done
}

# in_front WINDOW: whether the window with the focus is WINDOW (package/class). What newer Android puts over an app made
# for an older one is answered on the way, as a person would: the note that the app was built for an older version
# (OK), and the question whether it may notify (no); so is a busy emulator's word that another app does not respond
# (Wait). That of the app itself stays, and fails the check. Sets last to the window in front, for the check that fails.
in_front() {
    # The last focus dumpsys window names: after an ANR it begins with the windows of that moment, whose focus is gone.
    front=$("$adb" shell dumpsys window | tr -d '\r' | sed -n 's/.*mCurrentFocus=Window{[^ ]* [^ ]* \([^}]*\)}.*/\1/p' | tail -n 1)
    case "$front" in
        *DeprecatedTargetSdkVersionDialog*) ui_tap resource-id 'android:id/button1' ;;
        */*.GrantPermissionsActivity) ui_tap resource-id '[a-z.]*:id/permission_deny_button' ;;
        "Application Not Responding: ${1%%/*}") ;;
        "Application Not Responding: "*) ui_tap resource-id 'android:id/aerr_wait' ;;
        # Android's word on a screen without its bars, the first time an app has one (GOT IT on Android 8).
        ImmersiveModeConfirmation) ui_tap text '(Got it|GOT IT)' ;;
    esac
    last="in front: $front"
    [ "$front" = "$1" ]
}

# has_shortcut PACKAGE ID: whether the app has the shortcut ID, as Android's shortcut service lists it in its dump, which
# every Android with shortcuts has (cmd shortcut get-shortcuts came with Android 12). The dump names a package, then its
# shortcuts.
has_shortcut() {
    # A phone sold to people prints each id as ***: the bootstrap's own mark in the shortcut tells it there.
    last=$("$adb" shell dumpsys shortcut | tr -d '\r' | awk -v id="$2" '$1 == "Package:" { p = $2 } index($0, "id=" id ",") || /arm32on64\.revision=/ { print p }')
    printf '%s\n' "$last" | grep -qxF "$1"
}

# wait_boot: until the device says it has started and has its shared storage, where reports and expansion files go, or
# three minutes.
wait_boot() {
    i=0
    while [ $i -lt 180 ]; do
        [ "$("$adb" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ] &&
            "$adb" shell '[ -d /sdcard/Android/data ]' && return 0
        sleep 1
        i=$((i + 1))
    done
    return 1
}

say "e2e on $serial with $("$bin" --version)"
# A clean start: no test app from an earlier run, whatever key signed it.
for p in $jni $v6 $split $gles; do "$adb" uninstall "$p" >/dev/null 2>&1; done

# The device is ready and runs 64-bit code. One just started may not have its storage yet.
wait_boot
devices=$("$bin" devices --json)
last=$devices
check "devices lists $serial, ready" has "$devices" "\"serial\": \"$serial\""

# Install: packed for the device's ABI, the expansion file copied, a setting written into the app.
out=$("$bin" install "$apps/jni-test.apk" --set hud=on 2>&1)
last=$out
check "install jni-test" has "$out" "installed JNI Test 1.0 on $serial"
check "install copies the expansion file" has "$out" "copied main.1.$jni.obb"
check "install gives an old app its storage access" has "$out" "storage access given"

# The app runs its 32-bit library through the runtime, and reads the expansion file.
run_app $jni
check "jni-test calls its library" has "$log" "add 2 + 3 = 5"
check "jni-test's library is ARMv7" has "$log" "library: armv7-a"
check "jni-test reads the expansion file" has "$log" "obb: 65536 bytes read, crc32 b11de6a1"
check "the runtime reads the packed setting" has "$log" "hud=on (file)"
check "jni-test finds its ABI among the phone's" has "$log" "names armeabi-v7a: true"
check "jni-test has its storage access at the first start" has "$log" "storage: true"
check "the packed app asks for the other permission it had at install" has "$asked" "GrantPermissionsActivity"
# Newer Android splits the storage into more permissions, which the app has with it.
check "and for that one alone" has "$log" "asking for [android.permission.READ_CALENDAR]"

# set: kept in the app's data, read by the runtime at the next start, shown by list.
out=$("$bin" set $jni framerate=30 stats=on 2>&1)
last=$out
check "set takes framerate and stats" has "$out" "set framerate=30 stats=on for $jni"
check "list shows the packed and the set settings" [ "$(settings_of $jni)" = "framerate=30 hud=on stats=on" ]
check "list says where each comes from" [ "$(settings_of $jni sources)" = "framerate=device hud=packed stats=device" ]
check "list names the app's engine" [ "$(settings_of $jni engine)" = "native" ]
run_app $jni
check "the runtime reads the set settings" has "$log" "framerate=30 (saved)"
refuses_packing_only() { ! "$bin" set $jni raisetarget=off >/dev/null 2>&1; }
check "set refuses a packing-only setting" refuses_packing_only
# A property for every app would go over the setting: set takes it away and says so. The docs' own command removes one too.
"$adb" shell setprop debug.arm32on64.stats off
out=$("$bin" set $jni stats=on 2>&1)
last=$out
check "set removes a property that goes over a setting" has "$out" "removed the device property debug.arm32on64.stats=off"
last=$("$adb" shell getprop debug.arm32on64.stats | tr -d '\r')
check "the property is gone" [ -z "$last" ]
"$adb" shell setprop debug.arm32on64.hud off
"$adb" shell "setprop debug.arm32on64.hud ''"
last=$("$adb" shell getprop debug.arm32on64.hud | tr -d '\r')
check "the docs' command removes a property" [ -z "$last" ]

# A copy that stops half way: the app refuses to put it in the place of the file it has.
obb=main.1.$jni.obb
obbs_of() { "$adb" shell "content query --uri content://$jni.arm32on64/obb" | tr -d '\r'; }
# write_part: what comes on stdin, as a copy beside the app's expansion file, as arm32on64 sends one: through the app's
# provider, or before Android 9, whose content tool cannot write, with adb push into the app's folder. Through the shell,
# which tells the tool that its input is over: adb exec-in hangs up after the last byte, and the adb of Android 9 then
# drops what the tool has not read yet.
if [ "$("$adb" shell getprop ro.build.version.sdk | tr -d '\r')" -ge 28 ]; then
    write_part() { "$adb" shell -T "content write --uri content://$jni.arm32on64/obb/$obb.part"; }
else
    write_part() { cat >"$work/part" && "$adb" push -q "$work/part" "/sdcard/Android/obb/$jni/$obb.part"; }
fi
before=$(obbs_of)
head -c 1000 "$apps/$obb" | write_part
out=$("$adb" shell "content call --uri content://$jni.arm32on64 --method obb-done --arg $obb --extra size:l:131072 \
    --extra sha256:s:$(sha256sum "$apps/$obb" | cut -d ' ' -f 1)" 2>&1)
last=$out
check "half an expansion file is not put in place" has "$out" " of 131072 bytes of $obb are there"
last=$(obbs_of)
check "the app keeps the expansion file it has" has "$last" "${before#*name=}"
out=$("$adb" shell "content call --uri content://$jni.arm32on64 --method obb --arg $obb" 2>&1)
last=$out
check "the app says what it has, and the room there is" has "$out" "room="
check "the half copy is gone then" [ "$(obbs_of)" = "$before" ]
# A whole copy with other bytes than were sent: the app reads it through, and keeps the file it has.
head -c 131072 /dev/zero | write_part
# Asked again while not all the bytes are there yet, as arm32on64 asks: on Android 11 a copy just written may show none
# of them for a moment.
for _ in $(seq 20); do
    out=$("$adb" shell "content call --uri content://$jni.arm32on64 --method obb-done --arg $obb --extra size:l:131072 \
        --extra sha256:s:$(sha256sum "$apps/$obb" | cut -d ' ' -f 1)" 2>&1)
    has "$out" " bytes of $obb are there" || break
    sleep 0.5
done
last=$out
check "a copy with other bytes is not put in place" has "$out" "$obb came with other bytes than were sent"
last=$(obbs_of)
check "the app keeps the expansion file it had" [ "$last" = "$before" ]

# A restart of the device keeps what set changed: it is in the app's data, not in a property.
if [ "${E2E_REBOOT:-1}" = 1 ]; then
    # The emulator is stopped and started: some of its versions crash now and then when Android restarts inside them.
    # sync first, as it stops as if its power were cut.
    avd=$("$adb" emu avd name | head -n 1 | tr -d '\r')
    "$adb" shell sync
    "$here/emulator.sh" stop "${serial#emulator-}" >/dev/null
    # It says why itself when there is no device any more to go on with.
    "$here/emulator.sh" start "$avd" "${serial#emulator-}" >/dev/null || exit 2
    check "the device starts again" wait_boot
    check "set survives a restart" [ "$(settings_of $jni)" = "framerate=30 hud=on stats=on" ]
fi

# An update from the same key keeps the app's data: its run count and the set settings.
out=$("$bin" install "$apps/jni-test.apk" --set hud=on 2>&1)
last=$out
check "install again updates" has "$out" "updated (its data kept) JNI Test 1.0 on $serial"
check "the same expansion file is not copied again" has "$out" "$obb is on the device already"
run_app $jni
runs=$(printf '%s\n' "$log" | sed -n 's/.*runs: \([0-9]*\).*/\1/p' | tail -n 1)
check "the update keeps the app's data (runs: ${runs:-none})" [ "${runs:-0}" -ge 3 ]
check "the update keeps the set settings" [ "$(settings_of $jni)" = "framerate=30 hud=on stats=on" ]
"$bin" set $jni stats= >/dev/null
check "KEY= goes back to the packed value" [ "$(settings_of $jni)" = "framerate=30 hud=on" ]

# ARMv6 code, and a bundle of split APKs with its expansion file inside.
out=$("$bin" install "$apps/armv6-test.apk" 2>&1)
last=$out
check "install armv6-test" has "$out" "installed ARMv6 Test 1.0 on $serial"
run_app $v6
check "armv6-test's library is ARMv6" has "$log" "library: armv6"
out=$("$bin" install "$apps/split-test.xapk" 2>&1)
last=$out
check "install split-test.xapk" has "$out" "installed Split Test 1.0 on $serial"
check "the bundle's expansion file is copied" has "$out" "copied main.1.$split.obb"
run_app $split
check "split-test calls its library from the split" has "$log" "add 2 + 3 = 5"
check "split-test reads the expansion file" has "$log" "obb: 65536 bytes read, crc32 b11de6a1"
# What makes room for a new file on a phone that has none for both.
"$adb" shell "content delete --uri content://$split.arm32on64/obb/main.1.$split.obb"
last=$("$adb" shell "content query --uri content://$split.arm32on64/obb" | tr -d '\r')
check "the app removes an expansion file" has "$last" "No result found."

# A NativeActivity app, which Android starts in native code through the runtime's proxy: it starts and draws frames
# (a line every 120), and with hud set on the device it draws the overlay after a restart.
out=$("$bin" install "$apps/gles-test.apk" 2>&1)
last=$out
check "install gles-test, a NativeActivity app" has "$out" "installed GLES Test 1.0 on $serial"
run_frames $gles
check "gles-test starts through the proxy" has "$log" "started: "
check "gles-test draws frames" [ "$(printf '%s\n' "$log" | grep -c "frames [0-9]* mean")" -ge 2 ]
out=$("$bin" set $gles hud=on 2>&1)
last=$out
run_frames $gles
check "the runtime reads hud from the saved settings" has "$log" "settings: hud=on (saved)"
check "gles-test draws the overlay" has "$log" "hud: drawing with"

# The settings screen on the phone, opened over the running app as its shortcut opens it: the app goes on in the same
# process, a choice made with a tap is stored where set stores it, Back leaves the app in front, and the app's next
# start reads the choice. Android 7.1 and later also have the shortcut on the app's icon. Each step waits for what it
# leads to, up to a minute, and not for a set time.
last=$("$bin" start $gles 2>&1)
check "gles-test comes to the front" wait_until 60 in_front "$gles/android.app.NativeActivity"
before=$(pid_of $gles)
same_process() { [ -n "$before" ] && [ "$(pid_of $gles)" = "$before" ]; }
"$adb" shell am start -n $gles/arm32on64.Panel -a arm32on64.SETTINGS >/dev/null 2>&1
check "the settings screen opens over the app" wait_until 60 in_front "$gles/arm32on64.Panel"
check "the app goes on under it" same_process
# A tap on Exact while the panel is in front, until the app has it: a tap on what is chosen already changes nothing. The
# switch is on the page of the CPU accuracy tile, which the list opens (its row says the tile's name, a comma and what it
# is set to); on that page Back goes to the list again.
tap_exact() {
    has "$(settings_of $gles)" "accuracy=exact" && return 0
    in_front "$gles/arm32on64.Panel" || return 1
    ui_tap content-desc "CPU accuracy: Exact" || ui_tap content-desc "CPU accuracy, [^\"]*"
    return 1
}
check "a tap on the screen stores the choice" wait_until 60 tap_exact
# One Back goes up from that page to the list, and one more closes the panel: each is seen to do its part before the
# next, and none is pressed twice. A note of Android's over the panel would take a Back for itself: in_front answers it
# first, as a person would, so none is lost to it.
on_page() { in_front "$gles/arm32on64.Panel" && ui_find content-desc "CPU accuracy: Exact"; }
on_list() { in_front "$gles/arm32on64.Panel" && ui_find content-desc "CPU accuracy, [^\"]*"; }
check "the panel shows the CPU accuracy page" wait_until 60 on_page
"$adb" shell input keyevent KEYCODE_BACK
check "Back goes up to the list" wait_until 30 on_list
"$adb" shell input keyevent KEYCODE_BACK
check "Back from the list leaves the app in front" wait_until 30 in_front "$gles/android.app.NativeActivity"
check "in the same process" same_process
if [ "$("$adb" shell getprop ro.build.version.sdk | tr -d '\r')" -ge 25 ]; then
    # Published in a thread of its own as the app starts.
    check "the app's icon has the shortcut to the screen" wait_until 60 has_shortcut $gles arm32on64.settings
fi
run_frames $gles
check "the app's next start reads the choice" has "$log" "accuracy=exact (saved)"

# A game controller, made through uinput by a program of the device's own (tests/apps/pad), presses both test apps where
# a mapping says: one from a file on the computer, then one made on the settings panel. Each press waits until the app
# has logged it, and the controller is made again once where nothing came: Android may take its time to find it on a
# busy computer.
case "$("$adb" shell getprop ro.product.cpu.abi | tr -d '\r')" in
    x86_64) padbin=$apps/pad-x86_64 ;;
    *) padbin=$apps/pad-arm64-v8a ;;
esac
"$adb" push "$padbin" /data/local/tmp/arm32on64-pad >/dev/null 2>&1
# Whether the shell may make a controller: Android 8 gives /dev/uinput to system and bluetooth alone, where Android 9 and
# later let the shell's group uhid have it too. Without one, a gamepad's keys come from Android's input command (a key
# pressed and let go at once), and the checks that hold a key down or move a stick are left out, and say so.
can_pad=no
has "$("$adb" shell /data/local/tmp/arm32on64-pad 2>&1)" "pad: made" && can_pad=yes
# pad STEP...: the controller made, then its steps after 2.5 seconds, in which Android finds it, each one word for the shell.
pad() {
    if [ "$can_pad" = no ]; then
        keys "$@"
        return
    fi
    steps=
    for st in "$@"; do steps="$steps '$st'"; done
    "$adb" shell "/data/local/tmp/arm32on64-pad 'wait 2500'$steps" >/dev/null 2>&1
}
# keys STEP...: a controller's steps as a gamepad's keys from Android's input command: a button's down presses and lets
# go of it at once, its up and a stick's move do nothing, a wait waits. With a source, Android 8's input sends the first
# of the keys it is given, and wants two.
keys() {
    for st in "$@"; do
        # shellcheck disable=SC2086 # the step's two words
        set -- $st
        case "$1 $2" in
            "wait "*) sleep "$(awk -v ms="$2" 'BEGIN { print ms / 1000 }')" ;;
            *" 1")
                code=$(printf '%s\n' "a 96" "b 97" "x 99" "y 100" "l1 102" "r1 103" "l2 104" "r2 105" "l3 106" "r3 107" "start 108" \
                    "select 109" "up 19" "down 20" "left 21" "right 22" | awk -v n="$1" '$1 == n { print $2 }')
                [ -n "$code" ] && "$adb" shell input gamepad keyevent "$code" "$code" >/dev/null 2>&1
                ;;
        esac
    done
}
# pad_check NAME COMMAND...: a check that needs a controller of the kernel's (a key held, a stick), or a line that says
# it is left out.
pad_check() {
    if [ "$can_pad" = yes ]; then
        check "$@"
    else
        say "SKIP $1: the shell cannot make a controller on this Android"
    fi
}
# pressed WINDOW UNTIL STEP...: with WINDOW in front, the controller's steps, and input set to the input lines the app
# logged, once one of them has UNTIL in it or after 15 seconds; the steps again once where it did not come.
pressed() {
    front=$1 until=$2
    shift 2
    input=
    for _ in 1 2; do
        wait_until 60 in_front "$front" || return 1
        "$adb" logcat -c
        pad "$@"
        i=0
        while [ $i -lt 15 ]; do
            input=$("$adb" logcat -d -s a32test:I 2>/dev/null | tr -d '\r' | grep ' input ')
            has "$input" "$until" && { last=$input; return 0; }
            sleep 1
            i=$((i + 1))
        done
    done
    last=$input
    return 1
}
# touched ACTION FX FY [DX]: whether the app got a touch ACTION (down, pointer_down, move) with a finger at FX, FY of its
# window and DX of its shorter side to the right, within 2 pixels: each line has the window's size.
touched() {
    printf '%s\n' "$input" | awk -v act="$1" -v fx="$2" -v fy="$3" -v dx="${4:-0}" '
        index($0, "input touch " act " ") {
            for (i = 1; i <= NF; i++) {
                if ($i ~ /^[0-9]+x[0-9]+:$/) { split($i, s, "[x:]"); w = s[1]; h = s[2] }
                if ($i ~ /^[0-9]+@/) {
                    split($i, p, "[@,]")
                    x = fx * w + dx * (w < h ? w : h)
                    if ((p[2] - x) ^ 2 + (p[3] - fy * h) ^ 2 < 5) found = 1
                }
            }
        }
        END { exit !found }'
}
# no_key CODE: whether the app got no key CODE; no_touch: whether it got no touch.
no_key() { ! has "$input" "input key $1 "; }
no_touch() { ! has "$input" "input touch"; }
# screen: the screen's width and height as it stands now, into w and h.
screen() {
    # shellcheck disable=SC2046 # the two numbers, a word each
    set -- $("$adb" shell wm size | tr -d '\r' | sed -n 's/.*: \([0-9]*\)x\([0-9]*\).*/\1 \2/p' | tail -n 1)
    w=$1 h=$2
    case "$("$adb" shell dumpsys input | tr -d '\r' | sed -n 's/.*SurfaceOrientation: \([0-9]\).*/\1/p' | head -n 1)" in
        1 | 3) w=$2 h=$1 ;;
    esac
}
# The same places in both layouts, so that the checks hold whichever way the emulator stands.
places="a 0.5 0.5
b 0.25 0.25
lstick 0.3 0.7 0.1"
printf 'landscape\n%s\nportrait\n%s\n' "$places" "$places" >"$work/controls.txt"
# Without a mapping the app gets the controller as it is.
"$bin" start $gles >/dev/null 2>&1
check "with no mapping, a controller's button goes to the app" pressed "$gles/android.app.NativeActivity" "input key 96 up" \
    "a 1" "wait 100" "a 0"
check "and presses nothing" no_touch
# The first mapping, read as the controller presses while a thumb is on the screen: A's finger takes an id beside the
# thumb's, and the thumb's own lift comes. Android 8 has no motionevent to hold a finger down with.
under_thumb() {
    screen
    "$adb" logcat -c
    "$adb" shell input motionevent DOWN $((w / 4)) $((h / 4))
    out=$("$bin" controls $gles --import "$work/controls.txt" 2>&1)
    pad "a 1" "wait 300" "a 0"
    "$adb" shell input motionevent UP $((w / 4)) $((h / 4))
    sleep 1
    input=$("$adb" logcat -d -s a32test:I 2>/dev/null | tr -d '\r' | grep ' input touch ')
    last=$input
    has "$input" "input touch pointer_down 1 " && has "$input" "input touch pointer_up 1 " && has "$input" "input touch up 0 "
}
if has "$("$adb" shell input 2>&1)" motionevent; then
    pad_check "a first mapping read under a thumb gives A a finger of its own" under_thumb
fi
out=$("$bin" controls $gles --import "$work/controls.txt" 2>&1)
last=$out
check "controls --import sets a mapping" has "$out" "set the controller mapping of $gles on $serial: 3 places in landscape, 3 in portrait"
out=$("$bin" controls $gles --json 2>&1)
last=$out
check "controls --json reads it back" has "$out" '"radius": 0.1'
out=$("$bin" controls $jni --import "$work/controls.txt" 2>&1)
last=$out
check "and sets it for the app of Java views" has "$out" "set the controller mapping of $jni"
# let_go_as_it_goes WINDOW: with WINDOW in front, A pressed, and let go as the controller goes while a second device keeps
# Android's input reader busy: the release then often goes unread with the controller, and Android 17 tells nothing of
# it. Whether the game's finger lifted all the same.
let_go_as_it_goes() {
    pressed "$1" "input touch down" "a 1" "wait 200" "busy 3000" "a 0" || return 1
    sleep 1
    input=$("$adb" logcat -d -s a32test:I 2>/dev/null | tr -d '\r' | grep ' input touch ')
    last=$input
    case "$(printf '%s\n' "$input" | tail -n 1)" in *"input touch up 0"* | *"input touch cancel 0"*) ;; *) return 1 ;; esac
}
# raw_place WINDOW: with WINDOW in front, a tap of the screen and then A: whether every touch's raw place lies as far
# from its place in the window as the tap's does, the window's place on the screen.
raw_place() {
    wait_until 60 in_front "$1" || return 1
    screen
    "$adb" logcat -c
    "$adb" shell input tap $((w / 3)) $((h / 3))
    pad "a 1" "wait 200" "a 0"
    sleep 1
    input=$("$adb" logcat -d -s a32test:I 2>/dev/null | tr -d '\r' | grep ' input touch ')
    last=$input
    printf '%s\n' "$input" | awk '
        / raw / {
            for (i = 1; i <= NF; i++) {
                if ($i ~ /^0@/) { split($i, p, "[@,]") }
                if ($i == "raw") { split($(i + 1), r, ","); d = (r[1] - p[2]) " " (r[2] - p[3]) }
            }
            if (seen == "") seen = d
            else if (d != seen) bad = 1
            n++
        }
        END { exit !(n >= 4 && !bad) }'
}
# canceled_at_panel WINDOW: with WINDOW in front, A held while the settings panel opens over it: whether the game
# heard the touch canceled, as Android cancels one it interrupts, and not let go. A stays down more than five seconds
# after the panel is asked for: the focus moves only with the panel's first frame, which a software GPU takes two
# seconds and more to draw on a busy computer.
canceled_at_panel() {
    wait_until 60 in_front "$1" || return 1
    "$adb" logcat -c
    pad "a 1" "wait 8000" "a 0" &
    sleep 5
    "$adb" shell am start -n "${1%%/*}/arm32on64.Panel" -a arm32on64.SETTINGS >/dev/null 2>&1
    wait
    input=$("$adb" logcat -d -s a32test:I 2>/dev/null | tr -d '\r' | grep ' input touch ')
    last=$input
    "$adb" shell input keyevent KEYCODE_BACK
    # The last two: A's finger down, then canceled (a log cleared on a busy emulator may still hold lines before them).
    has "$(printf '%s\n' "$input" | tail -n 2 | head -n 1)" "input touch down 0" &&
        has "$(printf '%s\n' "$input" | tail -n 1)" "input touch cancel 0"
}
for app in "$gles/android.app.NativeActivity" "$jni/$jni.MainActivity"; do
    to=${app%%/*}
    "$bin" start "$to" >/dev/null 2>&1
    check "$to: the controller presses the app" pressed "$app" "input key 99 up" "a 1" "wait 300" "b 1" "wait 300" "a 0" \
        "wait 100" "b 0" "wait 300" "lx 1" "wait 300" "lx 0" "wait 300" "x 1" "wait 100" "x 0"
    check "$to: A presses the middle of its window" touched down 0.5 0.5
    pad_check "$to: B held with it is a second finger" touched pointer_down 0.25 0.25
    pad_check "$to: the stick holds a finger down at its center" touched down 0.3 0.7
    pad_check "$to: and moves it within its radius" touched move 0.3 0.7 0.1
    pad_check "$to: Android's d-pad keys of the stick, which has a place, do not reach the app" no_key 22
    check "$to: X, which has no place, goes to the app" has "$input" "input key 99 down"
    check "$to: A, which has one, does not" no_key 96
    # The d-pad back at rest before the controller goes: Android repeats a d-pad key it made for good where its device goes
    # while the key is down, its last event dropped.
    pad_check "$to: the d-pad's keys, which have no place, reach the app" pressed "$app" "input key 19 up" "hy -1" "wait 300" "hy 0" \
        "wait 300"
    # Its finger ends as an interrupted touch does: the person did not let go, the controller went.
    pad_check "$to: a stick held as the controller goes lets go" pressed "$app" "input touch cancel" "lx 1" "wait 400"
    pad_check "$to: A let go as the controller goes lets go" let_go_as_it_goes "$app"
    check "$to: the controller's touches have the screen's raw place" raw_place "$app"
    pad_check "$to: A held as the settings panel opens is canceled" canceled_at_panel "$app"
done
# Made on the phone: the controller's page of the settings panel over the game, Y pressed, then a tap where it should
# press. The game takes it as the panel closes.
"$bin" start $gles >/dev/null 2>&1
wait_until 60 in_front "$gles/android.app.NativeActivity" >/dev/null
"$adb" shell am start -n $gles/arm32on64.Panel -a arm32on64.SETTINGS >/dev/null 2>&1
# to_controller: the controller's row, the list's last, scrolled to where the panel lies (along the right of a wide
# screen, along the bottom of a tall one) and tapped, and its page in front, which says what to do in its description.
to_controller() {
    # Android's word on a screen without its bars, the first time an app has one: answered as a person would.
    ui_find text "(Got it|GOT IT)" && ui_tap text "(Got it|GOT IT)"
    ui_find content-desc "(Press a button on the controller|Connect a controller|Drag a place).*" && return 0
    in_front "$gles/arm32on64.Panel" || return 1
    screen
    x=$((w / 2))
    [ "$w" -gt "$h" ] && x=$((w * 3 / 4))
    for _ in 1 2 3; do "$adb" shell input swipe $x $((h * 4 / 5)) $x $((h / 5)) 200; done
    ui_tap content-desc "Controller, [^\"]*"
    return 1
}
check "the panel opens the controller's page" wait_until 60 to_controller
armed() { ui_find content-desc "Y: tap where it should press\."; }
pad "y 1" "wait 100" "y 0"
check "a button pressed there waits for a tap" wait_until 30 armed
screen
"$adb" shell input tap $((w / 2)) $((h / 2))
y_set() { has "$("$bin" controls $gles --json 2>&1)" '"control": "y"'; }
check "the tap places it, where controls finds it" wait_until 30 y_set
"$adb" shell input keyevent KEYCODE_BACK
wait_until 30 in_front "$gles/arm32on64.Panel" >/dev/null
"$adb" shell input keyevent KEYCODE_BACK
# The controller stays a moment after Y's up: one that goes with it may take the up along, and the game hears a cancel.
check "the game, in front again, takes it at once" pressed "$gles/android.app.NativeActivity" "input touch up" "y 1" "wait 200" "y 0" \
    "wait 300"
check "and Y does not reach it as a key" no_key 100
# Places at the top corners and where the page's bar would lie, as a game has its pause button: the bar goes where none
# is under it, and each is found, as a place of its own, and dragged away from there.
printf 'landscape\nselect 0.05 0.04\nstart 0.95 0.04\nr1 0.5 0.04\nportrait\nselect 0.06 0.03\nstart 0.94 0.03\nr1 0.5 0.03\n' >"$work/corners.txt"
"$bin" controls $gles --import "$work/corners.txt" >/dev/null 2>&1
"$adb" shell am start -n $gles/arm32on64.Panel -a arm32on64.SETTINGS >/dev/null 2>&1
check "the controller's page opens with places at the top" wait_until 60 to_controller
# clear_of_bar: whether no place lies under the bar's words and pills, by their bounds as uiautomator gives them.
clear_of_bar() {
    "$adb" shell uiautomator dump /data/local/tmp/e2e-ui.xml >/dev/null 2>&1
    last=$("$adb" shell cat /data/local/tmp/e2e-ui.xml | tr -d '\r' | tr '>' '\n' |
        sed -n 's/.*\(content-desc="\(Select\|Start\|R1\), [^"]*"\|text="\(‹  Back\|Test\|Clear\|Drag a place[^"]*\)"\).*bounds="\[\([0-9]*\),\([0-9]*\)\]\[\([0-9]*\),\([0-9]*\)\]".*/\1 \4 \5 \6 \7/p')
    "$adb" shell rm -f /data/local/tmp/e2e-ui.xml
    printf '%s\n' "$last" | awk '
        { n = NF; r[NR] = $(n-3) " " $(n-2) " " $(n-1) " " $n; place[NR] = ($0 ~ /^content-desc/) }
        END {
            if (NR < 6) exit 1
            for (i = 1; i <= NR; i++) for (j = 1; j <= NR; j++) {
                if (!place[i] || place[j]) continue
                split(r[i], a, " "); split(r[j], b, " ")
                if (a[1] < b[3] && b[1] < a[3] && a[2] < b[4] && b[2] < a[4]) exit 1
            }
        }'
}
check "no place lies under the page's bar" wait_until 30 clear_of_bar
# drag NAME CONTROL: the place found by its name dragged toward the middle of the screen, and whether controls then has
# the control elsewhere.
drag() {
    before=$("$bin" controls $gles 2>&1 | grep " $2 ")
    ui_find content-desc "$1, [^\"]*" || return 1
    # shellcheck disable=SC2086 # the four numbers, each a word
    set -- "$1" "$2" $bounds
    screen
    "$adb" shell input swipe $((($3 + $5) / 2)) $((($4 + $6) / 2)) $((w / 2 + ($3 - w / 2) / 3)) $((h / 2)) 800
    # A swipe from the top edge shows the system's bars for a moment, over the next place: they go again first.
    sleep 4
    after=$("$bin" controls $gles 2>&1 | grep " $2 ")
    last="before: $before, after: $after"
    [ -n "$after" ] && [ "$after" != "$before" ]
}
check "a place at the top left is dragged away" drag Select select
check "a place at the top right is dragged away" drag Start start
check "a place where the bar would lie is dragged away" drag R1 r1
testing() { ui_tap text "Test" >/dev/null; sleep 1; ui_find content-desc "Press the controller's buttons.*"; }
check "the bar's own pills still answer" wait_until 30 testing
"$adb" shell input keyevent KEYCODE_BACK
wait_until 30 in_front "$gles/arm32on64.Panel" >/dev/null
"$adb" shell input keyevent KEYCODE_BACK
for p in $gles $jni; do "$bin" controls "$p" --clear >/dev/null 2>&1; done
"$bin" start $jni >/dev/null 2>&1
check "cleared, the controller goes to the app as it is again" pressed "$jni/$jni.MainActivity" "input key 96 up" "a 1" "wait 100" "a 0"
"$adb" shell rm -f /data/local/tmp/arm32on64-pad

# A report: the summary, the log, the runtime's sessions; no serial number in any of it.
out=$("$bin" report $jni -o "$work" 2>&1)
last=$out
zip=$(printf '%s\n' "$out" | sed -n 's/^wrote //p')
check "report writes a zip" [ -f "$zip" ]
if [ -f "$zip" ]; then
    mkdir -p "$work/report"
    (cd "$work/report" && unzip -q "$zip")
    check "the report's summary names what it runs with" grep -q "^settings it runs with: framerate=30, hud=on" "$work/report/summary.txt"
    has_sessions() { ls "$work"/report/logs/session-*.log >/dev/null 2>&1; }
    check "the report holds the runtime's session logs" has_sessions
    no_serial() { ! grep -rqF "$serial" "$work/report"; }
    check "the report leaves the serial out" no_serial
fi

# An app that copies its 32-bit library and loads the copy by its path, as an app made with an old toolchain may. The
# test app's screen LoadCopy does that, calls the library, and closes as soon as it is up when the copy does not load.
# Packing names its engine native, not one known to load copies, so its first start goes without the runtime: the
# bootstrap says so in the log, and in a note in the report folder that names the copy, which the report takes and its
# summary names; and it keeps the copy in mind. The second start sends the load to the runtime: the copy loads, its JNI
# call answers, the runtime writes a session log of that start, and the note goes.
"$adb" shell am force-stop $jni
"$adb" logcat -c
"$adb" shell am start -n "$jni/$jni.LoadCopy" >/dev/null 2>&1
no_runtime_said() {
    last=$("$adb" logcat -d -s arm32on64:W a32test:I 2>/dev/null | tr -d '\r')
    has "$last" "the runtime did not start"
}
check "a copy loaded by its path: the first start says the runtime did not start" wait_until 60 no_runtime_said
check "and that the next start sends the copy's load to the runtime" has "$last" "the next start sends their loads to the runtime"
# report_to DIR: a report of the test app, unpacked in DIR/report.
report_to() {
    mkdir -p "$1/report"
    out=$("$bin" report $jni -o "$1" 2>&1)
    last=$out
    zip=$(printf '%s\n' "$out" | sed -n 's/^wrote //p')
    [ -f "$zip" ] && (cd "$1/report" && unzip -q "$zip")
}
report_to "$work/copy1"
# names_copy: whether the note names the copy, by its path under the data folder, as a library that was packed.
names_copy() {
    last=$(cat "$work/copy1/report/logs/no-runtime.txt" 2>&1)
    printf '%s\n' "$last" | grep -q '^  app_lib/libjnitest\.so  [0-9]* bytes  packed'
}
check "the report has the note, which names the copy" names_copy
says_missed() {
    last=$(cat "$work/copy1/report/summary.txt" 2>&1)
    has "$last" "runtime: it did not start in this app"
}
check "the report's summary says the runtime did not start" says_missed
"$adb" shell am force-stop $jni
"$adb" logcat -c
"$adb" shell am start -n "$jni/$jni.LoadCopy" >/dev/null 2>&1
copy_answers() {
    last=$("$adb" logcat -d -s a32test:I arm32:I arm32on64:I 2>/dev/null | tr -d '\r')
    has "$last" "copy: add 2 + 3 = 5"
}
check "the second start loads the copy through the runtime, and its JNI call answers" wait_until 60 copy_answers
check "the runtime names the load by its path" has "$last" "app_lib/libjnitest.so, loaded by its path, goes through the runtime as libjnitest.so"
note_gone() {
    last=$("$adb" logcat -d -s arm32on64:I 2>/dev/null | tr -d '\r')
    has "$last" "no-runtime.txt of an earlier start is removed"
}
check "and the note of the first start goes" wait_until 30 note_gone
copy_pid=$(pid_of $jni)
report_to "$work/copy2"
session_of_copy() {
    last="the process: ${copy_pid:-none}; $(find "$work/copy2/report/logs" -type f 2>&1 | sed 's|.*/||' | tr '\n' ' ')"
    [ -n "$copy_pid" ] && ls "$work/copy2/report/logs/"session-*-"$copy_pid".log >/dev/null 2>&1
}
check "the runtime wrote a session log of the second start" session_of_copy
"$adb" shell am force-stop $jni

# The emulator as it was found.
for p in $jni $v6 $split $gles; do "$adb" uninstall "$p" >/dev/null 2>&1; done
if [ $fails -gt 0 ]; then
    say "e2e: $fails of $checks checks failed"
    exit 1
fi
say "e2e: all $checks checks passed"
