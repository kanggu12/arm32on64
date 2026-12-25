#!/bin/sh
# arm32on64's app on the phone against an Android emulator, end to end, as a person uses it: an app file handed to it
# with "open with", packed on the phone, installed through Android's installer with its one question (answered with a
# tap), run with the runtime; a second file opened from another app's own screen; the app ended by Android at three
# moments, and what goes on after; a bundle with an expansion file; an app's own settings panel and its report; the signing
# key exported to the computer, which updates an app the phone installed, and a key of the computer imported, with which
# the phone updates an app the computer installed; and the app opened again.
#
#   ANDROID_SERIAL=emulator-5554 app/e2e.sh
#
# APP is the app's test build for an x86_64 emulator (default build/app/arm32on64-*-android-x86_64.apk, which
# `app/build.sh --abi x86_64` makes); ARM32ON64 is the command (default dist/arm32on64), and the test apps come from
# tests/apps/build.sh. On Android 11 and older, which the app is not for, it checks that Android refuses to install it,
# and ends there. It runs only on an emulator: it uninstalls apps, lays files out as root and taps the screen. Prints a
# PASS or FAIL line per check; exits 1 when one failed. E2E_LOGS=DIR keeps the device's whole log in DIR as each check
# fails, as tests/e2e.sh does, beside its own.
set -u
here=$(cd "$(dirname "$0")" && pwd)
repo=$(dirname "$here")
apps=$repo/build/test-apps
bin=${ARM32ON64:-$repo/dist/arm32on64}
adb=${ADB:-adb}
serial=${ANDROID_SERIAL:-}
pkg=io.github.kanggu12.arm32on64
jni=org.arm32on64.test.jni
v6=org.arm32on64.test.armv6
split=org.arm32on64.test.split
plain=org.arm32on64.test.plain
squat=org.arm32on64.test.squat
fails=0
last=""

say() { printf '%s\n' "$*"; }
# check NAME COMMAND...: runs the command, and counts a PASS or a FAIL under the name, with what the last step said.
check() {
    name=$1
    shift
    if "$@"; then
        say "PASS $name"
    else
        say "FAIL $name"
        [ -n "$last" ] && printf '%s\n' "$last" | sed 's/^/    /'
        fails=$((fails + 1))
        # An emulator whose system_server ended just then fails the check too, and this says so.
        "$repo/tests/device_crashes.sh" | sed 's/^/    /'
        keep_log "$name"
    fi
}
# keep_log NAME: with E2E_LOGS set, writes the device's log as it is now into that folder, under the failure's number and
# name, as tests/e2e.sh does: the steps after a failure go on, and a log taken at the end no longer holds the moment.
keep_log() {
    [ -n "${E2E_LOGS:-}" ] || return 0
    # The folder may not be there yet; a log that cannot be kept must not fail the run.
    mkdir -p "$E2E_LOGS" || return 0
    # The name as a file name, after the app's name: the command's test keeps its logs in the same folder.
    file="$E2E_LOGS/app-$fails-$(printf '%s' "$1" | tr -c 'A-Za-z0-9' '-' | cut -c1-60).txt"
    # Every buffer, and the screen as uiautomator read it last; a device that does not answer must not hold the run up.
    timeout 60 "$adb" logcat -d -b all >"$file" 2>&1 || true
    sh_ cat /data/local/tmp/app-e2e-ui.xml >"${file%.txt}.xml" 2>/dev/null || true
}
has() { printf '%s' "$1" | grep -qF -- "$2"; }
lacks() { ! has "$1" "$2"; }
sh_() { timeout 60 "$adb" shell "$@" | tr -d '\r'; }

# One device, named, an emulator, alone on its adb server: as tests/e2e.sh, for the same reasons.
[ -n "$serial" ] || { say "e2e: set ANDROID_SERIAL to the emulator to test on"; exit 2; }
export ANDROID_SERIAL="$serial"
[ "$(sh_ getprop ro.kernel.qemu)" = 1 ] || [ "$(sh_ getprop ro.boot.qemu)" = 1 ] ||
    { say "e2e: $serial is not an emulator: the test runs only on one"; exit 2; }
seen=$("$adb" devices | sed -n '2,$s/[[:space:]].*//p' | grep -v '^$' | tr '\n' ' ' | sed 's/ $//')
[ "$seen" = "$serial" ] || { say "e2e: the adb server sees $seen: it must see $serial alone"; exit 2; }
app=${APP:-}
if [ -z "$app" ]; then
    for f in "$repo"/build/app/arm32on64-*-android-x86_64.apk; do app=$f; done
fi
[ -f "$app" ] || { say "e2e: no app: app/build.sh --abi x86_64, or set APP"; exit 2; }

sdk=$(sh_ getprop ro.build.version.sdk)
say "the app on $serial (Android SDK $sdk): $(basename "$app")"
"$adb" uninstall "$pkg" >/dev/null 2>&1
if [ "$sdk" -lt 31 ]; then
    # Android 12 is the oldest the app installs on: an older one says so, and nothing is installed.
    last=$(timeout 120 "$adb" install "$app" 2>&1)
    check "Android of SDK $sdk refuses the app, which is for Android 12 (SDK 31) and later" has "$last" "INSTALL_FAILED_OLDER_SDK"
    last=$(sh_ pm list packages "$pkg")
    check "nothing is installed" [ -z "$last" ]
    [ "$fails" -eq 0 ] || exit 1
    exit 0
fi

[ -x "$bin" ] || { say "e2e: no command at $bin: make build (with the runtime), or set ARM32ON64"; exit 2; }
for f in jni-test.apk armv6-test.apk split-test.xapk plain-test.xapk squat-test.apk; do
    [ -f "$apps/$f" ] || { say "e2e: no $apps/$f: run tests/apps/build.sh"; exit 2; }
done
work=$(mktemp -d)
# small_screen, own_screen: the emulator as a small phone with large words, 360 dp across and words of 1.3, and as it is.
small_screen() {
    sh_ wm size 720x1280
    sh_ wm density 320
    sh_ settings put system font_scale 1.3
    small=yes
    sleep 4
}
own_screen() {
    [ -n "$small" ] || return 0
    sh_ wm size reset
    sh_ wm density reset
    sh_ settings put system font_scale 1.0
    small=
    sleep 4
}
small=
trap 'own_screen; rm -rf "$work"' EXIT
trap 'exit 130' INT TERM
# The computer's side has a key of the test's own.
export ARM32ON64_KEY="$work/computer-key.pem"
password=correcthorsebattery9
# The split app's expansion file as the sheet shows it: after each dot, a mark that nobody sees, where a line may end.
obb='main[.].*split[.].*obb'

# ui_find ATTRIBUTE VALUE: whether the screen has a view whose ATTRIBUTE (text, content-desc, resource-id) matches VALUE,
# an extended regular expression; its bounds go into bounds. The views TalkBack reads, as it reads them: what a sheet
# covers is not among them, so a word under the sheet is not taken for the sheet's own.
# A screen that never stands still is not read at all ("could not get idle state"): the file of the last one read is
# removed first, so it is not taken for this one.
ui_find() {
    ui_read "$1" "$2" && return 0
    # Not there: what Android may have laid over it on its own is answered, and the screen read again, once; not from
    # within notes, which reads the screen itself.
    [ -z "$noting" ] || return 1
    ui_missed=$last
    noting=yes
    notes
    noting=
    [ "$notes_n" -gt 0 ] || { last=$ui_missed; return 1; }
    ui_read "$1" "$2"
}
noting=
notes_n=0
# ui_read ATTRIBUTE VALUE: ui_find without answering Android's notes first.
ui_read() {
    sh_ rm -f /data/local/tmp/app-e2e-ui.xml
    said=$(sh_ uiautomator dump --compressed /data/local/tmp/app-e2e-ui.xml 2>&1)
    screen=$(sh_ cat /data/local/tmp/app-e2e-ui.xml 2>/dev/null | tr '>' '\n')
    bounds=$(printf '%s\n' "$screen" | grep -E "$1=\"$2\"" | head -n 1 |
        sed -n 's/.*bounds="\[\([0-9]*\),\([0-9]*\)\]\[\([0-9]*\),\([0-9]*\)\]".*/\1 \2 \3 \4/p')
    [ -n "$bounds" ] || {
        if [ -z "$screen" ]; then
            last="the screen was not read: $said"
        else
            last="no view with $1=\"$2\" in front of $(front), which says: $(printf '%s\n' "$screen" |
                sed -n 's/.* text="\([^"][^"]*\)".*/\1/p' | head -n 12 | tr '\n' '|')"
        fi
        return 1
    }
}
# seek_tap ATTRIBUTE VALUE: taps the middle of that view, once seek has brought it into sight.
seek_tap() {
    seek "$1" "$2" || return 1
    # shellcheck disable=SC2086 # four numbers, each a word
    set -- $bounds
    sh_ input tap $((($1 + $3) / 2)) $((($2 + $4) / 2))
}
# ui_tap ATTRIBUTE VALUE: taps the middle of that view.
ui_tap() {
    ui_find "$1" "$2" || return 1
    # shellcheck disable=SC2086 # four numbers, each a word
    set -- $bounds
    sh_ input tap $((($1 + $3) / 2)) $((($2 + $4) / 2))
}
# seek ATTRIBUTE VALUE: ui_find, and where the view is not in sight, the rows of the app's sheet or page scrolled on, a
# little at a time, as a person does on a small screen; nothing is swiped where the app is not in front.
seek() {
    seek_a=$1
    seek_v=$2
    seek_n=0
    until ui_find "$seek_a" "$seek_v"; do
        seek_miss=$last
        # What Android lays over the app on its own goes first, as a person would answer it.
        notes
        # The rows that scroll: the sheet's, which hides the page under it from what reads the screen, or the page's.
        seek_box=$(printf '%s\n' "$screen" | grep 'scrollable="true"' | tail -n 1 |
            sed -n 's/.*bounds="\[\([0-9]*\),\([0-9]*\)\]\[\([0-9]*\),\([0-9]*\)\]".*/\1 \2 \3 \4/p')
        if [ "$seek_n" -ge 4 ] || [ -z "$seek_box" ] || ! in_front "$pkg/arm32on64.Home"; then
            last=$seek_miss
            return 1
        fi
        # From low in the rows to high in them, inside them alone: a swipe that ends outside a sheet might close it.
        # shellcheck disable=SC2086 # four numbers, each a word
        set -- $seek_box
        sh_ input swipe $((($1 + $3) / 2)) $(($2 + ($4 - $2) * 4 / 5)) $((($1 + $3) / 2)) $(($2 + ($4 - $2) / 5)) 400
        sleep 1
        seek_n=$((seek_n + 1))
    done
}
# wait_until SECONDS COMMAND...: runs COMMAND about once a second until it succeeds, for at most SECONDS.
wait_until() {
    until_end=$(($(date +%s) + $1))
    shift
    until "$@"; do
        [ "$(date +%s)" -lt "$until_end" ] || return 1
        sleep 1
    done
}
# front: the window with the focus, as package/class: the last that dumpsys window names, as after an ANR it begins with
# the windows of that moment, whose focus is gone.
front() { sh_ dumpsys window | sed -n 's/.*mCurrentFocus=Window{[^ ]* [^ ]* \([^}]*\)}.*/\1/p' | tail -n 1; }
# in_front WINDOW: whether the window with the focus is WINDOW, an extended regular expression.
in_front() {
    last="in front: $(front)"
    printf '%s' "$last" | grep -qE "^in front: .*($1)"
}
# notes: answers what Android puts over an app on its own, as a person would: the note that a test app was made for an
# older Android, which may come a while after the app ended (OK), a test app's asks for permissions, which may outlive it
# and come up again with its task (Don't allow), and the note that one of Android's own apps, such as its file picker, is
# slow to answer on a busy emulator (Wait). That this app does not answer is not waited out: it stays a failure. Several
# may lie one over another.
notes() {
    notes_n=0
    while [ $notes_n -lt 4 ]; do
        if in_front DeprecatedTargetSdkVersionDialog; then
            ui_tap resource-id 'android:id/button1'
        elif in_front GrantPermissionsActivity; then
            ui_tap resource-id '[a-z.]*:id/permission_deny_button' || ui_tap text "Don.t allow"
        elif in_front 'Application Not Responding' && ! in_front "Application Not Responding: $pkg"; then
            ui_tap text 'Wait'
        else
            break
        fi
        sleep 1
        notes_n=$((notes_n + 1))
    done
    return 0
}
# keyboard_up: whether the keyboard is on the screen.
keyboard_up() { sh_ dumpsys input_method | grep -q 'mInputShown=true'; }
# type_into HINT TEXT: types TEXT into the empty field that shows HINT, once the keyboard is there for it: what is
# typed while the keyboard comes up may reach the field in another order.
type_into() {
    ui_tap text "$1" || return 1
    wait_until 10 keyboard_up || { last="no keyboard for the field $1"; return 1; }
    sleep 1
    sh_ input text "$2"
    sleep 1
}
# home: the app in front, as its launcher opens it.
home() { notes; sh_ am start -W -n "$pkg/arm32on64.Home" >/dev/null 2>&1; sleep 1; notes; }
# lay PACKAGE FILE: lays the file in an app's own folder of the shared storage, made the app's. The folder is made as
# root, which only lays it out; the app reads it as itself.
lay() {
    uid=$(sh_ pm list packages -U "$1" | sed -n "s/^package:$1 uid:\([0-9]*\).*/\1/p")
    folder=/data/media/0/Android/data/$1/files
    timeout 30 "$adb" root >/dev/null 2>&1
    wait_until 60 sh_ true >/dev/null
    sleep 2
    sh_ mkdir -p "$folder"
    timeout 120 "$adb" push "$2" "$folder/" >/dev/null 2>&1
    sh_ chown -R "$uid:1078" "/data/media/0/Android/data/$1"
    timeout 30 "$adb" unroot >/dev/null 2>&1
    wait_until 60 sh_ true >/dev/null
    sleep 2
}
# give FILE: lays the file in the app's folder, and hands it to the app as "open with" does.
give() {
    lay "$pkg" "$1"
    sh_ am start -a android.intent.action.VIEW -d "file:///sdcard/Android/data/$pkg/files/$(basename "$1")" \
        -t application/vnd.android.package-archive -n "$pkg/arm32on64.Home" >/dev/null 2>&1
}
# manager FILE: opens a file laid in Squat Test's folder from that app's own screen, in its task, as a file manager does;
# a shell's `am start` always asks for a task of its own, which hides what becomes of a second screen.
manager() {
    sh_ am start -n "$squat/.Manager" -e doc "content://$squat.doc/file/$1" -e to "$pkg/arm32on64.Home" >/dev/null 2>&1
}
# icon: the app in front from its icon, as the launcher starts it.
icon() { sh_ monkey -p "$pkg" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1; }
# confirm: answers Android's question to install or update with yes, when it comes.
confirm() { notes; in_front 'packageinstaller' && { ui_tap resource-id 'android:id/button1' || ui_tap text '(Install|Update)'; }; }
# app_log PACKAGE: starts the packed app and sets log to its lines once it says it ran, or after 60 seconds; then answers
# the note that it was made for an older Android, and ends it.
app_log() {
    log=
    sh_ am force-stop "$1"
    timeout 10 "$adb" logcat -c
    sh_ monkey -p "$1" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1
    i=0
    while [ $i -lt 60 ]; do
        log=$(timeout 10 "$adb" logcat -d -s a32test:I 2>/dev/null | tr -d '\r')
        has "$log" "runs: " && break
        sleep 1
        i=$((i + 1))
    done
    last=$log
    # What Android puts over the app comes a moment after it ran.
    sleep 2
    notes
    sh_ am force-stop "$1"
}
# android_page, allow_switch: Android's page of this app's leave to install apps, and the switch on it: "Allow from this
# source" up to Android 16, "Always allow" from Android 17.
android_page() { ui_find text 'Allow from this source' || ui_find text 'Always allow'; }
allow_switch() { ui_tap text 'Allow from this source' || ui_tap text 'Always allow'; }
# nothing_goes: no install question in front, and the sheet still offers Pack and install.
nothing_goes() { ! in_front packageinstaller && ui_find text 'Pack and install'; }
# away: the app is out of sight, with nothing of Android's installer in its place.
away() { ! in_front "$pkg|packageinstaller"; }
# new_process: whether the app runs in another process than before, which is in before.
new_process() {
    now=$(sh_ pidof "$pkg")
    last="before $before, now $now"
    [ -n "$before" ] && [ -n "$now" ] && [ "$now" != "$before" ]
}
# packed_by_app PACKAGE: whether Android says this app installed the package.
packed_by_app() {
    last=$(sh_ pm list packages -i "$1")
    has "$last" "installer=$pkg"
}

# A clean start: no test app, no key file of an earlier run in the shared Downloads, English words.
for p in $jni $v6 $split $plain $squat; do "$adb" uninstall "$p" >/dev/null 2>&1; done
sh_ rm -f '/sdcard/Download/arm32on64-signing-key*.json' /sdcard/Download/computer-key.json "'/sdcard/Download/JNI Test-arm32on64.apk'" "'/sdcard/Download/Split Test-arm32on64.apks'"
last=$(timeout 120 "$adb" install "$app" 2>&1)
check "the app installs" has "$last" "Success"
sh_ cmd locale set-app-locales "$pkg" --locales en-US

# The first screen: the name with its version, what the phone runs, the button that brings an app in.
home
check "the app opens on its list" wait_until 30 ui_find text 'arm32on64'
check "it says what this phone runs" ui_find text 'This phone runs 64-bit code only'
check "its button says what it does" ui_find content-desc 'Import app'

# An app file, from "open with": the command reads it, on the phone.
give "$apps/jni-test.apk"
check "the app reads the file: it needs packing" wait_until 60 seek text 'Needs packing'
check "it names the app" ui_find text 'JNI Test'
check "and its native code" seek text 'armeabi-v7a'
# Pack and install: Android asks once whether the app may install apps, in its own settings. Back without allowing it,
# nothing goes on; another file comes in, and installs are allowed later in Android's settings: that file is not packed
# by itself, nor the first.
ui_tap text 'Pack and install'
check "it asks for Android's permission to install apps" wait_until 20 ui_find text 'Allow installing apps'
ui_tap text "Open Android's setting"
check "Android's switch for it opens" wait_until 20 android_page
sh_ input keyevent KEYCODE_BACK
check "back without allowing it, the file waits" wait_until 20 ui_find text 'Pack and install'
give "$apps/split-test.xapk"
wait_until 60 ui_find text "$obb"
sh_ input keyevent KEYCODE_HOME
sh_ appops set "$pkg" REQUEST_INSTALL_PACKAGES allow
home
sleep 8
check "allowed later, no file is packed or installed without a tap" nothing_goes
sh_ appops set "$pkg" REQUEST_INSTALL_PACKAGES default
ui_tap text 'Close'

# An app that runs as it is, in a bundle with an expansion file, while another app has taken the name of its provider
# for the holder of its key. Installs are allowed on the way, which Android lets the app's process into other apps'
# folders of expansion files for only from its next start: the app starts again, and the install goes on there. The
# file goes to the app's own folder, and nothing goes to the other app, nor is anything signed for it.
last=$(timeout 120 "$adb" install "$apps/squat-test.apk" 2>&1)
check "an app takes the name of Plain Test's provider" has "$last" "Success"
give "$apps/plain-test.xapk"
check "an app without native code runs as it is" wait_until 60 seek text 'Runs as it is'
timeout 10 "$adb" logcat -c
before=$(sh_ pidof "$pkg")
ui_tap text 'Install as it is'
wait_until 20 ui_find text 'Allow installing apps'
ui_tap text "Open Android's setting"
wait_until 20 android_page
allow_switch
sleep 1
sh_ input keyevent KEYCODE_BACK
check "back in the app, it starts again and installs, and Android asks whether to install" wait_until 120 confirm
check "in a process of its own" new_process
check "installed, with its expansion file" wait_until 120 seek text 'copied 1 expansion file'
check "the app installed it" packed_by_app $plain
last=$(sh_ ls -l "/sdcard/Android/obb/$plain/" 2>&1)
check "the expansion file is in the app's own folder" has "$last" "131072"
last=$(timeout 10 "$adb" logcat -d -s a32test:I | tr -d '\r' | grep 'squat:')
check "the app that took the name was asked nothing, and given nothing" [ -z "$last" ]
ui_tap text 'Done'

# A packed app, from a file manager, with installs not allowed yet; and Android ends the app while its page for that is
# open, as it does when it needs the room: back from there, the pack goes on, and the file is not read again.
sh_ appops set "$pkg" REQUEST_INSTALL_PACKAGES default
lay $squat "$apps/jni-test.apk"
timeout 10 "$adb" logcat -c
manager jni-test.apk
wait_until 60 seek text 'Needs packing'
ui_tap text 'Pack and install'
wait_until 20 ui_find text 'Allow installing apps'
ui_tap text "Open Android's setting"
wait_until 20 android_page
sh_ am kill "$pkg"
sleep 1
last=$(sh_ pidof "$pkg")
check "Android ends the app while its page is open" [ -z "$last" ]
allow_switch
sleep 1
sh_ input keyevent KEYCODE_BACK
check "back in the app, it packs, and Android asks whether to install" wait_until 120 confirm
check "installed" wait_until 120 ui_find text 'Installed'
last=$(timeout 10 "$adb" logcat -d -s a32test:I | tr -d '\r' | grep 'doc: opened')
check "the file was read once" [ "$(printf '%s\n' "$last" | grep -c .)" = 1 ]
check "the app installed it" packed_by_app $jni
check "the sheet lists what packing changed" seek text 'signed with the key [0-9a-f]+, in a certificate for this app alone'
app_log $jni
check "the packed app calls its library" has "$log" "add 2 + 3 = 5"
check "its library is 32-bit ARM, run by the runtime" has "$log" "library: armv7-a, 32-bit pointers"
check "it finds its ABI among the phone's" has "$log" "names armeabi-v7a: true"
home
ui_tap text 'Done'

# Left while Android asks, and come back from the app's icon: Android's question is there again, and once it is
# answered, nothing more is asked.
give "$apps/jni-test.apk"
wait_until 60 ui_find text 'Pack and install'
ui_tap text 'Pack and install'
wait_until 120 in_front packageinstaller
sh_ input keyevent KEYCODE_HOME
sleep 2
icon
check "back from its icon, Android's question is there again" wait_until 30 confirm
check "and the app is updated" wait_until 120 ui_find text 'Updated, with its data kept'
sleep 4
check "nothing is asked after the answer" in_front "$pkg/arm32on64.Home"
ui_tap text 'Done'
sleep 1
sh_ input keyevent KEYCODE_BACK
sleep 2
check "Back leaves the app: no question that was answered lies under it, nor an old screen" away

# A second file, from a file manager's own screen, while the first one's sheet is open: the app shows the file opened
# last, from its icon too, and its button packs that one.
lay $squat "$apps/jni-test.apk"
give "$apps/armv6-test.apk"
check "a first file's sheet" wait_until 60 ui_find text 'ARMv6 Test'
sh_ input keyevent KEYCODE_HOME
sleep 1
manager jni-test.apk
check "a file manager opens a second file: its sheet" wait_until 60 ui_find text 'JNI Test'
sh_ input keyevent KEYCODE_HOME
sleep 1
icon
sleep 2
check "from its icon, the app shows the file opened last" ui_find text 'JNI Test'
last=$(sh_ dumpsys activity activities | grep 'Hist .*arm32on64.Home')
check "on the one screen it has" [ "$(printf '%s\n' "$last" | grep -c .)" = 1 ]
ui_tap text 'Pack and install'
check "and packs it" wait_until 120 confirm
check "it is the file shown that is updated" wait_until 120 ui_find text 'Updated, with its data kept'
last=$(sh_ pm list packages "$v6")
check "and not the first" [ -z "$last" ]
home
ui_tap text 'Done'

# The app ended while Android asks: that install is over, and does not keep the next file out.
manager jni-test.apk
wait_until 60 ui_tap text 'Pack and install'
wait_until 120 in_front packageinstaller
sh_ am force-stop "$pkg"
sleep 1
give "$apps/armv6-test.apk"
check "ended while Android asked, the app takes the next file" wait_until 60 ui_find text 'ARMv6 Test'
ui_tap text 'Close'
# Ended while it packed, with half a packed file in its folder, laid there as that pack would have left it: packed again.
manager jni-test.apk
wait_until 60 ui_find text 'Pack and install'
sh_ am force-stop "$pkg"
timeout 30 "$adb" root >/dev/null 2>&1
wait_until 60 sh_ true >/dev/null
sleep 2
sh_ "cd /data/data/$pkg/cache/jobs/* && mkdir out-1 && echo half >out-1/app.apk && chown -R \$(stat -c %u:%g job) out-1 && restorecon -R out-1"
timeout 30 "$adb" unroot >/dev/null 2>&1
wait_until 60 sh_ true >/dev/null
sleep 2
home
wait_until 20 ui_tap text 'Pack and install'
check "ended while it packed, the app packs the file again" wait_until 120 confirm
wait_until 120 ui_find text 'Updated, with its data kept'
ui_tap text 'Done'

# A bundle with an expansion file: the APKs in one session, the file where the app reads it.
give "$apps/split-test.xapk"
check "a bundle: it has an expansion file" wait_until 60 ui_find text "$obb"
ui_tap text 'Pack and install'
check "Android asks whether to install the bundle" wait_until 120 confirm
check "the bundle is installed, with its expansion file" wait_until 120 seek text 'copied 1 expansion file'
app_log $split
check "the app reads its expansion file" has "$log" "obb: 65536 bytes read, crc32 b11de6a1"
home
ui_tap text 'Done'

# A packed file to carry to another phone: packed into a file in Downloads, which the command reads as packed.
give "$apps/jni-test.apk"
wait_until 60 ui_find text 'Save packed file'
ui_tap text 'Save packed file'
check "Android asks where the packed file goes" wait_until 30 ui_find text 'SAVE'
ui_tap text 'SAVE'
check "saved" wait_until 120 ui_find text 'Saved'
timeout 60 "$adb" pull "/sdcard/Download/JNI Test-arm32on64.apk" "$work/saved.apk" >/dev/null 2>&1
last=$("$bin" inspect "$work/saved.apk" 2>&1)
check "the command reads it as packed, for x86_64" has "$last" "packed already by arm32on64"
ui_tap text 'Done'
# A bundle, under a bundle's name.
give "$apps/split-test.xapk"
wait_until 60 ui_tap text 'Save packed file'
wait_until 30 ui_tap text 'SAVE'
wait_until 120 ui_find text 'Saved'
last=$(sh_ ls /sdcard/Download/ | grep 'Split Test')
check "a packed bundle is saved under a bundle's name" [ "$last" = "Split Test-arm32on64.apks" ]
ui_tap text 'Done'

# An app installed: its sheet, its own settings panel, its report.
check "the list shows the app" wait_until 20 seek_tap content-desc 'JNI Test, 1.0'
check "its sheet says this phone's key signed it" wait_until 20 seek text "This phone's key"
seek_tap content-desc 'Settings, .*'
panel_up() { notes; in_front "$jni/arm32on64.Panel"; }
check "its own settings panel opens, as the app's" wait_until 30 panel_up
sh_ input keyevent KEYCODE_BACK
# Back in the app, its sheet is still open.
home
seek_tap content-desc 'Report, .*' || { seek_tap content-desc 'JNI Test, 1.0' && sleep 1 && seek_tap content-desc 'Report, .*'; }
check "the report goes to Android's sharing" wait_until 60 in_front 'ChooserActivity|intentresolver'
sh_ input keyevent KEYCODE_BACK
# What is in it, read as root from the app's cache, where sharing reads it.
timeout 30 "$adb" root >/dev/null 2>&1
wait_until 60 sh_ true >/dev/null
sleep 2
zip=$(sh_ "ls /data/data/$pkg/cache/share/*.zip" | head -n 1)
timeout 60 "$adb" pull "$zip" "$work/report.zip" >/dev/null 2>&1
timeout 30 "$adb" unroot >/dev/null 2>&1
wait_until 60 sh_ true >/dev/null
sleep 2
last=$(unzip -l "$work/report.zip" 2>&1)
check "the report has a summary" has "$last" "summary.txt"
check "and the runtime's session logs" has "$last" "logs/"
last=$(unzip -p "$work/report.zip" summary.txt 2>&1)
check "the summary names the app and the phone" has "$last" "app: $jni 1.0, packed by"

# The key to the computer: exported on the phone, imported by the command, which then updates the app the phone installed.
home
ui_tap text 'Close' >/dev/null 2>&1
ui_tap text 'Settings'
check "the settings show the key" wait_until 20 ui_find text 'SHA-256'
# The password first, then where it goes: a sheet closed on the way leaves no file.
ui_tap content-desc 'Export, .*'
check "the app asks for a password" wait_until 20 ui_find text 'Export the signing key'
ui_tap text 'Close'
last=$(sh_ ls /sdcard/Download/)
check "closed, it leaves no key file" lacks "$last" signing-key
# On a small phone with large words, what is typed stays in sight over the keyboard.
small_screen
home
wait_until 20 ui_tap content-desc 'Export, .*'
wait_until 20 ui_tap text 'Password'
wait_until 10 keyboard_up
sleep 1
check "on a small screen, the first password's field is in sight over the keyboard" ui_find text 'Password'
check "and the second" ui_find text 'Password again'
check "and the button" ui_find text 'Export'
sh_ input keyevent KEYCODE_BACK
sleep 1
ui_tap text 'Close'
own_screen
home
# export_to_picker: through the export's sheet, up to Android's question where the file goes.
export_to_picker() {
    ui_tap content-desc 'Export, .*'
    wait_until 20 ui_find text 'Export the signing key'
    type_into 'Password' "$password"
    type_into 'Password again' "$password"
    ui_tap text 'Export'
    wait_until 30 ui_find text 'SAVE'
}
# Android ends the app while its picker is open, and the password goes with it: the file the picker makes goes too.
export_to_picker
sh_ am kill "$pkg"
sleep 1
ui_tap text 'SAVE'
check "ended while the file is chosen, the app says that the key is not exported" wait_until 30 ui_find text 'Not exported'
last=$(sh_ ls /sdcard/Download/)
check "and leaves no key file" lacks "$last" signing-key
ui_tap text 'Close'
ui_tap text 'Settings'
wait_until 20 ui_find text 'SHA-256'
check "Android asks where the key goes" export_to_picker
ui_tap text 'SAVE'
check "exported" wait_until 60 ui_find text 'Exported'
timeout 60 "$adb" pull /sdcard/Download/arm32on64-signing-key.json "$work/phone-key.json" >/dev/null 2>&1
last=$(ARM32ON64_KEY_PASSWORD=$password "$bin" key import "$work/phone-key.json" 2>&1)
check "the command imports the phone's key" has "$last" "imported the signing key"
last=$("$bin" install "$apps/jni-test.apk" 2>&1)
check "the computer updates the app the phone installed, with the phone's key" has "$last" "updated"

# A key of the computer's to the phone: imported there, it updates an app the computer installed.
export ARM32ON64_KEY="$work/computer-key-2.pem"
last=$("$bin" install "$apps/armv6-test.apk" 2>&1)
check "the computer installs an app with a key of its own" has "$last" "installed ARMv6 Test"
ARM32ON64_KEY_PASSWORD=$password "$bin" key export "$work/computer-key.json" >/dev/null
timeout 60 "$adb" push "$work/computer-key.json" /sdcard/Download/computer-key.json >/dev/null 2>&1
home
sh_ input keyevent KEYCODE_BACK
ui_tap text 'Close' >/dev/null 2>&1
ui_tap content-desc 'Import, .*'
# The picker may open where it was last, or on its recent files: Downloads, from its list of places, then the file.
if ! wait_until 20 ui_find text 'computer-key.json'; then
    ui_tap content-desc 'Show roots'
    wait_until 10 ui_tap text 'Downloads'
fi
check "Android's picker shows the computer's key" wait_until 20 ui_tap text 'computer-key.json'
check "the app asks for its password" wait_until 20 ui_find text 'Import a signing key'
check "and says the key in use stays, with the apps it signed" seek text 'The key in use stays in this app as an earlier key.*JNI Test, Split Test.*'
type_into 'Password' "$password"
ui_tap text 'Import'
check "imported" wait_until 60 ui_find text 'Imported'
home
ui_tap text 'Close' >/dev/null 2>&1
check "Settings lists the earlier key, with the apps it signs" wait_until 20 seek text 'Signs JNI Test, Split Test'
sh_ input keyevent KEYCODE_BACK
# A tap while the page goes back to the list may be lost: tapped again until its sheet is up, which hides the card.
split_sheet() {
    seek_tap content-desc 'Split Test, 1.0' >/dev/null 2>&1
    sleep 2
    seek text 'An earlier key of this phone'
}
check "an app of the earlier key says so" wait_until 30 split_sheet
check "and its report is still reachable" seek content-desc 'Report, Its session logs, in a zip to share'
ui_tap text 'Close'
give "$apps/armv6-test.apk"
check "the app knows the app is installed, with this key" wait_until 60 seek text 'Installed already .*it is updated, with its data kept.'
ui_tap text 'Pack and install'
check "Android asks whether to update it" wait_until 120 confirm
check "the phone updates the app the computer installed" wait_until 120 ui_find text 'Updated, with its data kept'
home
ui_tap text 'Done'

# A file of the app's own, named by another app in a file:// address, its signing key here: not read, not copied.
sh_ am start -a android.intent.action.VIEW -d "file:///data/user/0/$pkg/files/key/signing-key.pem" -n "$pkg/arm32on64.Home" >/dev/null 2>&1
check "a file of the app's own is not read" wait_until 30 ui_find text 'Not a file this app reads.*'
timeout 30 "$adb" root >/dev/null 2>&1
wait_until 60 sh_ true >/dev/null
sleep 2
last=$(sh_ "ls -R /data/data/$pkg/cache/jobs 2>/dev/null")
timeout 30 "$adb" unroot >/dev/null 2>&1
wait_until 60 sh_ true >/dev/null
sleep 2
check "nor copied" lacks "$last" signing-key
ui_tap text 'Close'

# Documents another app hands over: one that says it is larger than any app file is not read at all; one that goes on
# and on stops when its sheet is closed, and what was read of it goes.
sh_ am start -a android.intent.action.VIEW -d "content://$squat.doc/sized/9000000000/huge.apk" --grant-read-uri-permission \
    -n "$pkg/arm32on64.Home" >/dev/null 2>&1
check "a document larger than any app file is not read" wait_until 30 ui_find text 'Larger than any app file.*'
ui_tap text 'Close'
timeout 10 "$adb" logcat -c
sh_ am start -a android.intent.action.VIEW -d "content://$squat.doc/slow/6000000000/game.apk" --grant-read-uri-permission \
    -n "$pkg/arm32on64.Home" >/dev/null 2>&1
check "a document that does not end is read" wait_until 30 ui_find text 'Reading the file'
# One handed over meanwhile waits, and the one being read is in sight again after the words that say so.
sh_ am start -a android.intent.action.VIEW -d "content://$squat.doc/sized/1000/other.apk" --grant-read-uri-permission \
    -n "$pkg/arm32on64.Home" >/dev/null 2>&1
check "another file meanwhile: the app names the one it is busy with" wait_until 30 ui_find text 'arm32on64 is still busy with game.apk.*'
ui_tap text 'Close'
check "and shows it again" wait_until 30 ui_find text 'Reading the file'
sleep 2
ui_tap text 'Close'
stopped_reading() {
    last=$(timeout 10 "$adb" logcat -d -s a32test:I | tr -d '\r' | grep 'doc: ')
    has "$last" "doc: stopped after"
}
check "closed while it is read, the reading stops" wait_until 30 stopped_reading
timeout 30 "$adb" root >/dev/null 2>&1
wait_until 60 sh_ true >/dev/null
sleep 2
last=$(sh_ "ls -R /data/data/$pkg/cache/jobs 2>/dev/null")
timeout 30 "$adb" unroot >/dev/null 2>&1
wait_until 60 sh_ true >/dev/null
sleep 2
check "and what was read of it is gone" lacks "$last" game.apk

# Opened again: the list has the apps.
sh_ am force-stop "$pkg"
home
check "opened again, the list has the apps" wait_until 30 seek content-desc 'JNI Test, 1.0'
check "all of them" seek content-desc 'ARMv6 Test, 1.0'

# What the test laid out goes; the apps stay, for a look after.
sh_ rm -f '/sdcard/Download/arm32on64-signing-key*.json' /sdcard/Download/computer-key.json "'/sdcard/Download/JNI Test-arm32on64.apk'" "'/sdcard/Download/Split Test-arm32on64.apks'"
sh_ cmd locale set-app-locales "$pkg" --locales ""
if [ "$fails" -gt 0 ]; then
    say "$fails failed"
    exit 1
fi
say "all passed"
