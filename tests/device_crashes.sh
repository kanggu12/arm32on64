#!/bin/sh
# Lists the processes of Android's own that crashed on the device adb sees, from its crash log, one line for each however
# often it did: an emulator image may have a fault of its own, which ends system_server or an app of Android's, and a test
# that fails with it says nothing about this project. The tests print this list when a check failed. It decides nothing: a
# failure stays one.
#
#   tests/device_crashes.sh ["MM-DD HH:MM:SS.000"]     (only those since that time on the device)
#
# adb is ADB (default adb), with its usual ANDROID_SERIAL and ANDROID_ADB_SERVER_PORT. Exits 0, with a list or without.
set -u
adb=${ADB:-adb}
# Only the crash log, which keeps a crash far longer than the main one. A device that does not answer has no list.
if [ -n "${1:-}" ]; then log=$(timeout 60 "$adb" logcat -d -b crash -T "$1" 2>/dev/null); else log=$(timeout 60 "$adb" logcat -d -b crash 2>/dev/null); fi
printf '%s\n' "$log" | tr -d '\r' | awk '
    # The process that crashed and when, if it is none of the tests: every one of those has arm32 in its name.
    # One that Android starts again and again, and that crashes each time, is told once, as it crashed first.
    function told(name, when, why) { if (name != "" && name !~ /arm32/ && !times[name]++) { order[++names] = name; first[name] = when ": " why } }
    # Native: the process, its signal, and the first two places on its stack, which come in this order.
    / F DEBUG .*>>> .* <<</ { told(native, at_native, signal " " places); native = $0; sub(/.*>>> /, "", native); sub(/ <<<.*/, "", native); at_native = $1 " " $2; signal = places = "" }
    native != "" && signal == "" && / F DEBUG .*: signal [0-9]/ { signal = $0; sub(/.*: signal /, "signal ", signal) }
    native != "" && / F DEBUG .*#0[01] pc / { place = $0; sub(/.*#0/, "#0", place); sub(/ \(BuildId.*/, "", place); places = places (places == "" ? "at " : ", ") place }
    # Java: the process, then the exception on the line after. An app that ends since the system did has not crashed itself.
    java != "" { why = $0; sub(/.*AndroidRuntime: /, "", why); if (why !~ /DeadSystem/) told(java, at_java, why); java = "" }
    / E AndroidRuntime: Process: / { java = $0; sub(/.*Process: /, "", java); sub(/, PID.*/, "", java); at_java = $1 " " $2 }
    END {
        told(native, at_native, signal " " places)
        for (i = 1; i <= names; i++) print "crashed on its own: " order[i] (times[order[i]] > 1 ? " (" times[order[i]] " times)" : "") ", " first[order[i]]
    }'
exit 0
