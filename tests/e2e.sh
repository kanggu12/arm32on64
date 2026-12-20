#!/bin/sh
# The command line against an Android emulator, end to end: install the test apps (tests/apps/build.sh), run them with
# the runtime, change settings and see the runtime read them, restart the device and see them kept, update an app and
# see its data kept, copy expansion files, start a NativeActivity app that draws with GLES and its overlay, and collect
# a report.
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
for f in jni-test.apk armv6-test.apk split-test.xapk gles-test.apk main.1.org.arm32on64.test.jni.obb; do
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
    front=$("$adb" shell dumpsys window | tr -d '\r' | sed -n 's/.*mCurrentFocus=Window{[^ ]* [^ ]* \([^}]*\)}.*/\1/p' | head -n 1)
    case "$front" in
        *DeprecatedTargetSdkVersionDialog*) ui_tap resource-id 'android:id/button1' ;;
        */*.GrantPermissionsActivity) ui_tap resource-id '[a-z.]*:id/permission_deny_button' ;;
        "Application Not Responding: ${1%%/*}") ;;
        "Application Not Responding: "*) ui_tap resource-id 'android:id/aerr_wait' ;;
    esac
    last="in front: $front"
    [ "$front" = "$1" ]
}

# has_shortcut PACKAGE ID: whether the app has the shortcut ID, as Android's shortcut service lists it in its dump, which
# every Android with shortcuts has (cmd shortcut get-shortcuts came with Android 12). The dump names a package, then its
# shortcuts.
has_shortcut() {
    last=$("$adb" shell dumpsys shortcut | tr -d '\r' | awk -v id="$2" '$1 == "Package:" { p = $2 } index($0, "id=" id ",") { print p }')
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

# The emulator as it was found.
for p in $jni $v6 $split $gles; do "$adb" uninstall "$p" >/dev/null 2>&1; done
if [ $fails -gt 0 ]; then
    say "e2e: $fails of $checks checks failed"
    exit 1
fi
say "e2e: all $checks checks passed"
