#!/bin/sh
# Runs the runtime's tests: the guest test programs through the runner, the app bridge, the JNI test in ART with the
# settings, the overlay, the picture and the report folder, and the benchmark against native code.
#
#   runtime/test.sh          on a device or emulator over adb (build first: runtime/build.sh <its ABI>)
#   runtime/test.sh linux    on this machine, in the build's container (build first: runtime/build.sh linux); no JNI test
#   runtime/test.sh linux-arm64
#                            the same on an arm64 Linux, without a container: it needs build/runtime/{linux-arm64,guest,sysroot}
#                            as runtime/build.sh linux-arm64 makes them on an x86-64 machine, and nothing else. QEMU, a
#                            command that runs arm64 programs (qemu-aarch64), takes the place of such a machine
#   runtime/test.sh host     the host unit tests (tests/host), built with this machine's c++ (CXX)
#
# adb is ADB (default adb); it picks the device and its server as it always does (ANDROID_SERIAL,
# ANDROID_ADB_SERVER_PORT). SIGNAL_RUNS (default 5) is how many times the signal test runs: thread handshakes are where
# timing bugs show, and they show rarely. ABI (default the device's own) picks the runner: arm64-v8a on an x86-64
# emulator whose Android runs arm64 programs through a translator of its own. With KEEP_BLOCKS=DIR every run of the
# runner keeps its translations in DIR (on the device over adb), which this script leaves in place: a second run of it
# takes those of the first. Exits 1 when a test failed.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
out=$(dirname "$here")/build/runtime

if [ "${1:-}" = host ]; then
    # Each test is one file with the sources it checks; it prints ALL CHECKS PASSED, or what failed.
    mkdir -p "$out/host"
    status=0
    # Each test, a colon, and the source file it checks beside its own, if what it checks is not a header alone.
    for t in follow_test:src/follow.cpp handles_test:src/handles.cpp gl_extensions_test:src/gl_extensions.cpp hud_test:src/hud_layout.cpp scale_follow_test:src/scale_follow.cpp just_in_time_test:src/just_in_time.cpp \
        memory_test:src/memory.cpp thread_id_test: growing_table_test: trap_code_test: tzdata_test:src/tzdata.cpp frame_scale_test: \
        shader_text_test:src/shader_text.cpp picture_test: smaa_area_test:src/smaa_area.cpp texture_decode_test:src/texture_decode.cpp code_cache_test:src/code_cache.cpp settings_test: report_sessions_test: settings_started_test:src/settings.cpp \
        controller_test:src/controller.cpp hide_symbols_test:src/hide_symbols.cpp media_copy_test: load_path_test:; do
        name=${t%%:*}
        src=${t#*:}
        [ -n "$src" ] && src=$here/$src
        # shellcheck disable=SC2086 # src is one path or nothing
        ${CXX:-c++} -std=c++20 -O1 -Wall -Wextra -I"$here/src" -o "$out/host/$name" "$here/tests/host/$name.cpp" $src
        if "$out/host/$name" > "$out/host/$name.log"; then
            echo "PASS $name ($(grep " checks$" "$out/host/$name.log"))"
        else
            echo "FAIL $name"
            sed 's/^/    /' "$out/host/$name.log"
            status=1
        fi
    done
    # The texture decoders once more, built to stop at the first read or write outside a buffer or undefined arithmetic,
    # and fed random blocks at random sizes; the same for the media bridge's taking functions out of a library, with
    # libraries damaged at random, and for its copies' arithmetic, with random ranges. A compiler without these checks
    # leaves them out.
    for t in texture_decode:src/texture_decode.cpp:TEXTURE_FUZZ=100000 hide_symbols:src/hide_symbols.cpp:HIDE_FUZZ=200000 media_copy::MEDIA_FUZZ=100000; do
        name=${t%%:*}
        rest=${t#*:}
        src=${rest%%:*}
        [ -n "$src" ] && src=$here/$src
        # shellcheck disable=SC2086 # src is one path or nothing
        if ${CXX:-c++} -std=c++20 -O1 -g -fsanitize=address,undefined -fno-sanitize-recover=all -I"$here/src" -o "$out/host/${name}_fuzz" \
            "$here/tests/host/${name}_test.cpp" $src 2> "$out/host/${name}_fuzz.build.log"; then
            if env "${rest#*:}" "$out/host/${name}_fuzz" > "$out/host/${name}_fuzz.log" 2>&1; then
                echo "PASS ${name}_fuzz ($(grep " checks$" "$out/host/${name}_fuzz.log"))"
            else
                echo "FAIL ${name}_fuzz"
                sed 's/^/    /' "$out/host/${name}_fuzz.log"
                status=1
            fi
        else
            echo "SKIP ${name}_fuzz (no -fsanitize=address,undefined here)"
        fi
    done
    # The Vulkan bridge's generator on a registry of its own, and on the pinned one with the NDK's headers where a build
    # left both (build/cache, build/runtime/gen).
    if command -v python3 >/dev/null; then
        registry=$(dirname "$here")/build/cache/vk-1.3.204.xml
        if [ -f "$registry" ] && [ -d "$out/gen/vkinclude" ]; then set -- VK_XML="$registry" VK_INCLUDE="$out/gen/vkinclude"; else set --; fi
        if env "$@" python3 -I "$here/tools/gen_vk_test.py" > "$out/host/gen_vk_test.log" 2>&1; then
            echo "PASS gen_vk_test ($(grep " checks$" "$out/host/gen_vk_test.log"))"
        else
            echo "FAIL gen_vk_test"
            sed 's/^/    /' "$out/host/gen_vk_test.log"
            status=1
        fi
    else
        echo "SKIP gen_vk_test (no python3 here)"
    fi
    exit $status
fi
runs=${SIGNAL_RUNS:-5}
mode=adb
case "${1:-}" in linux | linux-arm64) mode=$1 ;; esac

# The Linux runner runs in a container of its own: a new PID namespace keeps thread ids below 65536, which Android 6's C
# library needs (its recursive mutexes keep the holding thread's id in 16 bits, and a host whose pid_max is larger, as
# systemd sets it, gives ids that do not fit: the guest then waits on its own lock forever).
if [ "$mode" = linux ] && [ -z "${ARM32ON64_IN_CONTAINER:-}" ]; then
    repo=$(dirname "$here")
    exec docker run --rm --name "a32o64-runtime-test-$$" --platform linux/amd64 -u "$(id -u):$(id -g)" \
        -e ARM32ON64_IN_CONTAINER=1 -e SIGNAL_RUNS="$runs" -e KEEP_BLOCKS="${KEEP_BLOCKS:-}" -v "$repo:/r" -w /r arm32on64-runtime-dev:local \
        sh /r/runtime/test.sh linux
fi
adb=${ADB:-adb}
# When this started, on the device's clock, for its crash log at the end.
[ "$mode" != adb ] || began=$($adb shell "date '+%m-%d %H:%M:%S.000'" | tr -d '\r')
failed=0
passed=0

# Where the runner, the guest system and the test programs are, as the runner sees them, and a command run there.
if [ "$mode" != adb ]; then
    runner=$out/$mode/arm32run
    [ -x "$runner" ] || { echo "no runner in build/runtime/$mode; run runtime/build.sh $mode" >&2; exit 1; }
    dir=$out/guest
    sysroot=$out/sysroot
    native=$out/$mode/bench-native
    # The Vulkan test built for this machine; none for the static runner of an arm64 Linux, which has no loader to open.
    vk_native=
    [ ! -x "$out/$mode/vulkan-native" ] || vk_native=$out/$mode/vulkan-native
    if [ "$mode" = linux-arm64 ]; then
        [ "$(uname -m)" = aarch64 ] || [ -n "${QEMU:-}" ] || { echo "this machine is no arm64 one; run runtime/test.sh linux here" >&2; exit 1; }
        # Without a container, whose thread ids start at one (above), they are the machine's.
        [ -n "${ARM32ON64_IN_CONTAINER:-}" ] || [ "$(cat /proc/sys/kernel/pid_max)" -le 65536 ] || {
            echo "thread ids here can be too large for the guest's C library: sudo sysctl -w kernel.pid_max=65536" >&2
            exit 1
        }
        runner="${QEMU:+$QEMU }$runner"
        native="${QEMU:+$QEMU }$native"
    fi
    # A test that hangs is stopped after five minutes, and the ones after it still run.
    on() { (cd "$dir" && timeout -k 10 300 sh -c "$1" 2>&1) || true; }
else
    dir=/data/local/tmp/arm32on64
    sysroot=$dir/sysroot
    abi=${ABI:-$($adb shell getprop ro.product.cpu.abi | tr -d '\r')}
    runner=$out/$abi/arm32run
    [ -f "$runner" ] || { echo "no runner for $abi; run runtime/build.sh $abi" >&2; exit 1; }
    native=$dir/bench-native
    vk_native=$dir/vulkan-native
    # A test that hangs is stopped after five minutes here too, where the device has timeout (Android 7 and later).
    on() { $adb shell "cd $dir && if command -v timeout >/dev/null; then timeout -k 10 300 sh -c '$1'; else sh -c '$1'; fi 2>&1" | tr -d '\r' || true; }
    $adb shell "rm -rf $dir && mkdir -p $dir/sysroot"
    $adb push -q "$out/sysroot/." "$dir/sysroot/"
    $adb push -q "$runner" "$dir/arm32run"
    $adb push -q "$out/guest/." "$dir/"
    $adb push -q "$out/$abi/bench-native" "$dir/bench-native"
    $adb push -q "$out/$abi/vulkan-native" "$dir/vulkan-native"
    $adb shell "chmod 755 $dir/arm32run $dir/bench-native $dir/vulkan-native"
    runner=$dir/arm32run
fi
# Every run keeps its translations there, and takes those of the runs before (src/code_cache.cpp).
taken=0
# The threads program's word for that: its first thread then takes code where it would translate it (tests/threads.c).
threads_kept=
if [ -n "${KEEP_BLOCKS:-}" ]; then
    on "mkdir -p $KEEP_BLOCKS" >/dev/null
    runner="$runner --keep-blocks $KEEP_BLOCKS"
    threads_kept=" kept"
fi
# The program and its words: threads with the word above.
program() { case "$1" in threads) echo "$dir/threads$threads_kept" ;; *) echo "$dir/$1" ;; esac; }

# One result: PASS, or FAIL with the output indented under it.
result() {
    # The runs that took translations of an earlier one.
    case "$3" in *"code cache: used "[1-9]*) taken=$((taken + 1)) ;; esac
    if [ "$1" = 0 ]; then
        echo "PASS $2"
        passed=$((passed + 1))
    else
        echo "FAIL $2"
        printf '%s\n' "$3" | sed 's/^/    /'
        failed=1
    fi
}

# The speed-ups that an app has unless its settings turn them off (src/app.cpp).
app_mode="--fastmem --fast-neon --fast-atomics"

# The guest test programs as apps run, each to its "ALL CHECKS PASSED". The time zones need the phone's own file: the Linux
# runner has none (the guest keeps to GMT there), so zones runs over adb only.
tests="basic"
i=0
while [ $i -lt "$runs" ]; do tests="$tests signals"; i=$((i + 1)); done
tests="$tests faults interrupt interrupt interrupt wakes wakes wakes landing futexes atomics restart restart coherence loops threads cxx neon memory strings calls descriptors"
[ "$mode" = adb ] && tests="$tests zones"
for test in $tests "dl $dir/libplugin.so" "libraries $dir/small" "newer $dir/libnewer.so" "absent $dir/linked"; do
    text=$(on "$runner --sysroot $sysroot $app_mode $(program "$test")")
    echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
    result "$code" "${test%% *}" "$text"
done
echo "signals ran $runs times"

# Without the speed-ups the translator has other code for memory, NEON and atomic operations: the programs about those,
# and landing, whose reads across a page end then go through the runtime.
for test in basic signals faults landing atomics coherence loops threads neon memory strings calls; do
    text=$(on "$runner --sysroot $sysroot $(program "$test")")
    echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
    result "$code" "$test, no speed-ups" "$text"
done
# Fast memory with atomic operations through the monitor (fastatomics=off): faults in them take a way of their own.
text=$(on "$runner --sysroot $sysroot --fastmem $dir/faults")
echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
result "$code" "faults --fastmem" "$text"

# The guest's pages are 4 KB on hosts with larger ones too: all that maps memory, files and libraries again as on a phone
# with 16 KB pages.
for options in "--host-page 16384" "--host-page 16384 $app_mode"; do
    for test in memory faults calls descriptors threads cxx "dl $dir/libplugin.so" "libraries $dir/small" "newer $dir/libnewer.so" "absent $dir/linked"; do
        text=$(on "$runner --sysroot $sysroot $options $(program "$test")")
        echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" "${test%% *} $options" "$text"
    done
done

# With fastmem, a store into a PROT_NONE page (a thread's stack guard) must still fault: the
# guest has no handler for it and ends there, so the line after the store never prints.
text=$(on "$runner --sysroot $sysroot $app_mode $dir/guard")
echo "$text" | grep -q "touching a PROT_NONE page" && ! echo "$text" | grep -q "did not fault" && code=0 || code=1
result "$code" guard "$text"

# More threads than there can be at once.
text=$(on "$runner --sysroot $sysroot $app_mode --max-threads 40 $dir/threads 40")
echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
result "$code" "threads at the limit" "$text"

# More code than there is room for.
text=$(on "$runner --sysroot $sysroot $app_mode --code-cache 5 $dir/cache")
echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
result "$code" "a full code cache" "$text"

# Translations kept from one run for the next, as an app keeps them in its code_cache folder (codecache): the first run of
# a program keeps them, the second takes them, and the third translates every block again and finds it the same as the one
# kept. A file cut short, one with bytes changed in its header or among its blocks, and one of other settings are left
# out, and the program passes with each. A host that translates anew at every start (x86-64) says so, which is then the
# check: the arm64 back end, which phones have, must keep them, and every other must say it does not.
kept=$dir/kept
text=$(on "rm -rf $kept && mkdir $kept && $runner --sysroot $sysroot $app_mode --keep-blocks $kept $dir/basic")
# The runner is the arm64 one on an arm64 Linux machine and on a device or emulator whose ABI is arm64-v8a.
case "$mode/${abi:-}" in linux-arm64/* | adb/arm64-v8a) keeps=1 ;; *) keeps=0 ;; esac
if echo "$text" | grep -q "code cache: not on this host"; then
    [ "$keeps" = 0 ] && code=0 || code=1
    result "$code" "kept translations: none on this host, which translates anew at every start" "$text"
else
    # Every run here may take code kept by an earlier one.
    threads_kept=" kept"
    for test in basic faults atomics coherence threads neon calls; do
        # basic's first run is the one above.
        [ "$test" = basic ] || text=$(on "$runner --sysroot $sysroot $app_mode --keep-blocks $kept $(program "$test")")
        echo "$text" | grep -q "code cache: empty, " && echo "$text" | grep -q "code cache: used 0 blocks of earlier starts, kept [1-9]" &&
            echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" "$test, keeping its translations" "$text"
        text=$(on "$runner --sysroot $sysroot $app_mode --keep-blocks $kept $(program "$test")")
        echo "$text" | grep -q "code cache: used [1-9][0-9]* blocks of earlier starts" && echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" "$test, with those kept" "$text"
        text=$(on "ARM32ON64_CODECACHE=check $runner --sysroot $sysroot $app_mode --keep-blocks $kept $(program "$test")")
        echo "$text" | grep -q "code cache: checked [1-9][0-9]* blocks of earlier starts: [0-9]* the same, 0 different" &&
            echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" "$test, those kept the same as translated anew" "$text"
    done
    # basic's file after its three runs (the second merged the first one's log into it), set aside: each case below starts
    # from it alone, with no log beside it whose blocks would come first.
    name=$(on "cd $kept && ls basic*.blocks" | head -n 1)
    if [ -z "$name" ]; then
        result 1 "a file of kept translations" "$(on "ls -l $kept")"
    else
        on "cp $kept/$name $dir/kept-basic" >/dev/null
        size=$(on "wc -c < $dir/kept-basic" | tr -d ' ')
        # basic from that file, changed by the command given; under another name and with other options when they are given.
        changed() { on "rm -f $kept/basic* && cp $dir/kept-basic $kept/${2:-$name} && $1 && $runner --sysroot $sysroot ${3:-$app_mode} --keep-blocks $kept $dir/basic"; }
        text=$(changed "truncate -s $((size / 2)) $kept/$name")
        echo "$text" | grep -q "code cache: left out a damaged file" && echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" "kept translations, the file cut short" "$text"
        text=$(changed "printf XXXXXXXX | dd of=$kept/$name bs=1 seek=16 conv=notrunc 2>/dev/null")
        echo "$text" | grep -q "code cache: left out a damaged file" && echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" "kept translations, the header changed" "$text"
        # Among the blocks, which come after the index: bytes in four places, each in a block that basic runs again.
        flips=
        for at in $((size / 2)) $((size * 5 / 8)) $((size * 3 / 4)) $((size * 7 / 8)); do
            flips="$flips && printf XXXXXXXX | dd of=$kept/$name bs=1 seek=$at conv=notrunc 2>/dev/null"
        done
        text=$(changed "true $flips")
        echo "$text" | grep -q "code cache: used [1-9][0-9]* blocks of earlier starts, .*left out [1-9][0-9]* damaged" &&
            echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" "kept translations, blocks changed" "$text"
        # The file by the name of a run that keeps the float flags and has none of the speed-ups: other settings.
        text=$(changed true basic.fpflags.blocks --fp-flags)
        echo "$text" | grep -q "code cache: left out the blocks of another build or other settings" && echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" "kept translations of other settings" "$text"
    fi
    on "rm -rf $kept $dir/kept-basic" >/dev/null
fi

# Vulkan through the bridge (src/vk_bridge.cpp), against the host's driver: the program in the guest and built for the
# host, whose lines that start with "same " must agree, the picture drawn among them byte for byte; with the speed-ups,
# without them, and as on 16 KB pages, and on a Linux host's software driver with the pointers an app may leave dangling
# too (the emulator's driver reads those itself, also natively). A host without a Vulkan driver says so, and the guest must
# be told the same by vkCreateInstance. With vulkan=off the guest has no libvulkan.so, and a program that links it does not
# start, as on a phone without Vulkan.
vk_same=
# Android 11's emulator driver loses recorded work, at times the emulator with it, also for the program built for the
# host and with the threads one after another: on an emulator of Android 11 or older neither side tries it.
vk_driver=
if [ "$mode" = adb ] && [ "$($adb shell getprop ro.build.version.sdk | tr -d '\r')" -le 30 ] &&
    case "$($adb shell getprop ro.hardware | tr -d '\r')" in ranchu | goldfish) true ;; *) false ;; esac; then
    vk_driver="--no-recorders"
fi
if [ -n "${vk_native:-}" ]; then
    vk_host=$(on "$vk_native $vk_driver")
    vk_same=$(echo "$vk_host" | grep '^same ' || true)
fi
if [ -z "${vk_native:-}" ] || echo "$vk_host" | grep -q "no Vulkan driver here"; then
    text=$(on "$runner --sysroot $sysroot $app_mode $dir/vulkan")
    echo "$text" | grep -q "no Vulkan driver here" && code=0 || code=1
    result "$code" "vulkan: no Vulkan driver here${vk_native:+, nor for the program built for this host}, and the guest is told so" "$text"
elif ! echo "$vk_host" | grep -q "ALL CHECKS PASSED" || [ -z "$vk_same" ]; then
    result 1 "vulkan, the program built for this host" "$vk_host"
else
    dangling=
    [ "$mode" = linux ] && dangling="--dangling"
    for options in "$app_mode" "" "--host-page 16384 $app_mode"; do
        text=$(on "$runner --sysroot $sysroot $options $dir/vulkan $vk_driver")
        echo "$text" | grep -q "ALL CHECKS PASSED" && [ "$(echo "$text" | grep '^same ' || true)" = "$vk_same" ] && code=0 || code=1
        result "$code" "vulkan${options:+ $options}, the same as the program built for this host" "$text
    the host's:
$vk_same"
    done
    if [ -n "$dangling" ]; then
        vk_dangling=$(on "$vk_native $dangling $vk_driver" | grep '^same ' || true)
        text=$(on "$runner --sysroot $sysroot $app_mode $dir/vulkan $dangling $vk_driver")
        echo "$text" | grep -q "ALL CHECKS PASSED" && [ "$(echo "$text" | grep '^same ' || true)" = "$vk_dangling" ] && [ -n "$vk_dangling" ] && code=0 || code=1
        result "$code" "vulkan with dangling pointers, the same as the program built for this host" "$text"
    fi
fi
text=$(on "ARM32ON64_VULKAN=off $runner --sysroot $sysroot $app_mode $dir/vulkan")
echo "$text" | grep -q 'library "libvulkan.so" not found' && ! echo "$text" | grep -q "CHECKS PASSED" && code=0 || code=1
result "$code" "vulkan=off: a program that links libvulkan.so does not start" "$text"
text=$(on "ARM32ON64_VULKAN=off $runner --sysroot $sysroot $app_mode $dir/absent $dir/linked without-vulkan")
echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
result "$code" "vulkan=off: no libvulkan.so to open" "$text"

# The app bridge: four host threads become guest threads and call into a guest library.
text=$(on "$runner --sysroot $sysroot $app_mode --agent $dir/arm32-agent --call $dir/libplugin.so plugin_add --threads 4 2 3")
[ "$(echo "$text" | grep -c 'returned 1005')" = 4 ] && code=0 || code=1
result "$code" bridge "$text"
# The guest's own process id there, in the calls that take one.
text=$(on "$runner --sysroot $sysroot $app_mode --agent $dir/arm32-agent --call $dir/libplugin.so plugin_knows_itself")
echo "$text" | grep -q 'returned 42$' && code=0 || code=1
result "$code" bridge-pid "$text"
# Eight host threads become guest threads, 5 ms apart, while the ones already running create and
# join guest threads: every clone must run its own start routine, none may land on a host thread
# that waits for a guest thread. Each guest thread ends with its host thread.
text=$(on "$runner --sysroot $sysroot $app_mode --agent $dir/arm32-agent --call $dir/libplugin.so plugin_spawn --threads 8 --stagger 5 100")
[ "$(echo "$text" | grep -c 'returned 100$')" = 8 ] && code=0 || code=1
result "$code" bridge-spawn "$text"

if [ "$mode" = adb ]; then
    # JNI in ART: an app-style library folder (runtime, proxy, guest files under their prefixes, the settings file) and a
    # Java test run with app_process under a package's name, so that the runtime finds that package's settings and
    # report folder as in an app.
    app=$dir/app
    package=com.example.arm32on64test
    reports=/sdcard/Android/data/$package/files/arm32on64
    $adb shell "rm -rf $app && mkdir -p $app"
    $adb push -q "$out/$abi/libarm32.so" "$app/libarm32.so"
    $adb push -q "$out/$abi/libarm32proxy.so" "$app/libjnitest.so"
    $adb push -q "$out/sysroot/bin/linker" "$app/libarm32s-linker.so"
    for f in "$out"/sysroot/lib/*.so; do $adb push -q "$f" "$app/libarm32s-$(basename "$f")"; done
    $adb push -q "$out/guest/arm32-agent" "$app/libarm32s-arm32-agent.so"
    $adb push -q "$out/guest/libarm32g-libjnitest.so" "$app/"
    $adb push -q "$out/guest/libplugin.so" "$app/libarm32g-libplugin.so"
    $adb push -q "$out/guest/libcodeclate.so" "$app/libarm32g-libcodeclate.so"
    $adb push -q "$out/guest/jnitest.dex" "$app/test.dex"
    # The clips the codecs decode.
    $adb push -q "$here/tests/jni/media/clip.mp4" "$here/tests/jni/media/clip.webm" "$app/"
    # A proxy as the packer writes it, with its library's name at the end.
    $adb push -q "$out/guest/libplugin.so" "$app/libarm32g-libcopied.so"
    $adb shell "{ cat $app/libjnitest.so; printf '\narm32on64 proxy for libcopied.so'; } > $app/libcopied.so"
    # A settings file as a packer writes one, with a comment and spaces around a value.
    $adb shell "printf 'stats=on\n# a comment\n unityfps = auto \n' > $app/libarm32on64-settings.so"
    # Android 11 and later keep the shell user out of other apps' data folders: there the report folder can be made
    # only as root (adb root, on an emulator or a debug build), and without it the report check is skipped.
    $adb shell "rm -rf /sdcard/Android/data/$package; mkdir -p $reports" 2>/dev/null && can_report=1 || can_report=0
    # An argument picks one part of the test (Arm32JniTest.java).
    jni() { $adb shell "app_process -cp $app/test.dex /system/bin --nice-name=$package Arm32JniTest $app ${1:-} 2>&1" | tr -d '\r' || true; }
    text=$(jni)
    echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
    result "$code" jni "$text"
    # The file's settings, read as written.
    echo "$text" | grep -q "arm32: settings: unityfps=auto (file), stats=on (file)" && code=0 || code=1
    result "$code" settings-file "$(echo "$text" | grep 'settings:' || echo 'no settings line')"
    # The app's own property comes before the file, the device-wide one after the app's.
    $adb shell "setprop debug.arm32on64.$package.stats off; setprop debug.arm32on64.stats on; setprop debug.arm32on64.trace on"
    text=$(jni)
    $adb shell "setprop debug.arm32on64.$package.stats ''; setprop debug.arm32on64.stats ''; setprop debug.arm32on64.trace ''"
    echo "$text" | grep -q "arm32: settings: unityfps=auto (file), stats=off (app), trace=on (device)" && echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
    # Failing, the run's last lines too: one that stopped part way says where only there.
    if [ "$code" = 0 ]; then said=$(echo "$text" | grep 'settings:'); else said=$(echo "$text" | tail -n 40); fi
    result "$code" settings-properties "${said:-no settings line}"
    # The app's saved settings, in its private data folder, which only root can write for an app_process run: they come
    # after the device-wide property and before the baked file.
    saved=/data/user/0/$package/files/arm32on64
    if [ "$($adb shell id -u | tr -d '\r')" = 0 ]; then
        $adb shell "mkdir -p $saved && printf 'unityfps=30\ntrace = on\n' > $saved/settings; setprop debug.arm32on64.stats on"
        text=$(jni)
        $adb shell "setprop debug.arm32on64.stats ''; rm -rf /data/user/0/$package"
        echo "$text" | grep -q "arm32: settings: unityfps=30 (saved), stats=on (device), trace=on (saved)" && echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        result "$code" settings-saved "$(echo "$text" | grep 'settings:\|^FAIL\|fault\|CHECKS' || echo 'no settings line')"
    else
        echo "SKIP settings-saved (the shell user may not write $saved; adb root first)"
    fi
    # The performance overlay on a pbuffer: drawn at the swap, and the app's GL state left as the app set it.
    $adb shell "setprop debug.arm32on64.$package.hud on"
    text=$(jni hud)
    $adb shell "setprop debug.arm32on64.$package.hud ''"
    echo "$text" | grep -q "arm32: hud: drawing with" && echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
    result "$code" hud "$text"
    # What an app finds in its window and what the window shows: with its calls going to the driver, through a buffer of
    # the runtime's at the window's size (the same frames, to the last bit, where edges are not smoothed over several
    # samples), and at other render scales with each filter.
    # The GL state is compared with the driver's along the way.
    direct=
    for settings in "" "ownframe=on" "scale=50" "scale=85 upscale=linear" "scale=67 upscale=nis" "scale=200" "antialias=fxaa" \
        "scale=67 antialias=smaa sharpness=100" "brightness=80 contrast=120 saturation=50"; do
        for s in $settings ${settings:+glcheck=on}; do $adb shell "setprop debug.arm32on64.$package.${s%%=*} ${s#*=}"; done
        text=$(jni picture)
        for s in $settings ${settings:+glcheck=on}; do $adb shell "setprop debug.arm32on64.$package.${s%%=*} ''"; done
        frames=$(echo "$text" | sed -n 's/^ *frames //p' | sort -u)
        [ -n "$settings" ] || direct=$frames
        echo "$text" | grep -q "ALL CHECKS PASSED" && [ -n "$frames" ] && code=0 || code=1
        # Drawn through the buffer, and not, as the settings say.
        [ -z "$settings" ] || echo "$text" | grep -q "arm32: picture: a window of 320 x 240 drawn at" || code=1
        echo "$text" | grep -q "glcheck: the copy is unlike" && code=1
        [ "$settings" != ownframe=on ] || [ "$frames" = "$direct" ] || code=1
        result "$code" "picture${settings:+, $settings}" "$text
    drawn to the window itself: $(echo "$direct" | tr '\n' ' ')"
    done
    # The compressed textures of older GPUs (src/gl_textures.h), uploaded, drawn and read back: each format as the GPU takes
    # it or decoded by the runtime, then every format decoded, which must give the same pixels, and with the window's frames
    # going through a buffer of the runtime's at half its size, and with the HUD, where the copy of the app's GL state is
    # compared with the driver's at each swap.
    sums=
    for settings in "" "texdecode=all" "scale=50" "hud=on"; do
        # glcheck with the settings that draw at the swap, which are what it compares at.
        glcheck=
        case "$settings" in scale=* | hud=*) glcheck=glcheck=on ;; esac
        for s in $settings $glcheck; do $adb shell "setprop debug.arm32on64.$package.${s%%=*} ${s#*=}"; done
        text=$(jni textures)
        for s in $settings $glcheck; do $adb shell "setprop debug.arm32on64.$package.${s%%=*} ''"; done
        echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        # Drawn through the runtime's buffer where the scale says so, with the copy of the state like the driver's.
        case "$settings" in scale=*) echo "$text" | grep -q "arm32: picture: a window of 320 x 240 drawn at" || code=1 ;; esac
        echo "$text" | grep -q "glcheck: the copy is unlike" && code=1
        pixels=$(echo "$text" | sed -n 's/^ *pixels //p' | tr '\n' ' ')
        [ -n "$settings" ] || sums=$pixels
        # The runtime's own decoding is exact, and decoding the formats the GPU takes as well changes no pixel, where the GPU
        # rounds as the runtime does.
        if [ "$settings" = texdecode=all ]; then
            case "$pixels" in *rounded*) code=1 ;; esac
            case "$sums" in *rounded*) ;; "$pixels") ;; *) code=1 ;; esac
        fi
        # A format is logged as decoded where some context's GPU lacks it, and not where every one takes it, unless every
        # format is decoded. Each context says what its GPU takes.
        contexts=$(echo "$text" | grep -c '^ *takes ' || true)
        for name in "DXT1 RGB" "DXT1 RGBA" DXT3 DXT5 "ATC RGB" "ATC RGBA with explicit alpha" "ATC RGBA with interpolated alpha" \
            "PVRTC 4bpp RGB" "PVRTC 2bpp RGB" "PVRTC 4bpp RGBA" "PVRTC 2bpp RGBA"; do
            logged=$(echo "$text" | grep -cF "arm32: gl: decoded $name textures" || true)
            lacking=$(echo "$text" | sed -n 's/^ *takes /,/p' | grep -vcF ",$name," || true)
            if [ "$settings" = texdecode=all ] || [ "$lacking" -gt 0 ]; then [ "$logged" -gt 0 ] || code=1; else [ "$logged" = 0 ] || code=1; fi
        done
        [ "$contexts" -gt 0 ] || code=1
        result "$code" "textures${settings:+, $settings}" "$text"
    done
    # Vulkan in a window (tests/jni/vulkan.c): with vulkan=on, frames cleared to colours of their own go to an image
    # reader's window through a swapchain, and the last is read back; at auto, its default, an app that packing did not
    # find to need Vulkan has no library to open.
    for v in on ""; do
        [ -z "$v" ] || $adb shell "setprop debug.arm32on64.$package.vulkan $v"
        text=$(jni vulkan)
        [ -z "$v" ] || $adb shell "setprop debug.arm32on64.$package.vulkan ''"
        echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
        # Drawn to the window, where the device has a driver.
        [ "$v" != on ] || echo "$text" | grep -q "no Vulkan driver" || echo "$text" | grep -q "arm32: vulkan: drawing to a window" || code=1
        result "$code" "vulkan in a window, vulkan=${v:-auto}" "$text"
    done
    # The phone's codecs from 32-bit code (src/media_bridge.cpp): the clips decoded into buffers, in the asynchronous mode,
    # from a source of the app's own, into an image reader's window and a texture read back with OpenGL ES; settings, the
    # muxer, protected content, the functions the phone's library lacks, and codecs made and deleted one after the other.
    text=$(jni media)
    echo "$text" | grep -q "ALL CHECKS PASSED" && code=0 || code=1
    result "$code" media "$text"
    # The same checks built for the phone itself, from Android 13 on, whose functions they use. Its codecs and extractors
    # may keep descriptors of the media services' for each one, and an emulator's do, with or without the runtime: the
    # runtime keeps no more of them.
    sdk=$($adb shell getprop ro.build.version.sdk | tr -d '\r')
    if [ "$sdk" -lt 33 ]; then
        # Nothing left out: this Android has no such functions, and SKIP is for what could have run (CI fails on it).
        echo "no media from code of the phone's own, which takes Android 13"
    elif [ -f "$out/$abi/libcodec-native.so" ]; then
        $adb push -q "$out/$abi/libcodec-native.so" "$app/"
        own=$(jni media-native)
        # The descriptors one run kept after its codecs: the second number of its line less the first.
        kept() { echo "$1" | sed -n 's/.* codecs: descriptors \([0-9]*\) to \([0-9]*\),.*/\2 \1/p' | awk '{ print $1 - $2 }'; }
        with=$(kept "$text")
        without=$(kept "$own")
        echo "$own" | grep -q "ALL CHECKS PASSED" && [ -n "$with" ] && [ -n "$without" ] && [ "$with" -le $((without + 4)) ] && code=0 || code=1
        result "$code" "media, the same from code of the phone's own: ${with:-?} descriptors kept by 60 codecs with the runtime, ${without:-?} without" "$own"
    else
        echo "SKIP media from code of the phone's own (no libcodec-native.so in build/runtime/$abi)"
    fi
    if [ "$can_report" = 1 ]; then
        # Two more sessions: four in all, of which the report folder keeps the last three, each starting with the header.
        jni >/dev/null
        jni >/dev/null
        sessions=$($adb shell "ls $reports" | tr -d '\r' | grep -c '^session-.*\.log$' || true)
        header=$($adb shell "head -n 1 \$(ls -d $reports/session-*.log | tail -n 1)" | tr -d '\r')
        lines=$($adb shell "cat $reports/session-*.log | wc -l" | tr -d '\r ')
        [ "$sessions" = 3 ] && echo "$header" | grep -q "^arm32on64 runtime " && [ "$lines" -gt 10 ] && code=0 || code=1
        result "$code" reports "$sessions sessions kept, $lines lines; header: $header"
        $adb shell "rm -rf /sdcard/Android/data/$package"
    else
        echo "SKIP reports (the shell user may not make $reports; adb root first)"
    fi
fi

# The benchmark, translated against native, and each line's ratio (guest time over native time): with the speed-ups an app
# has by default, and as with accuracy=exact, which turns them off. A line that is missing is a failure: the benchmark, or
# the translated code it times, ended early. The times themselves have no limits, since they are the machine's.
host=$(on "$native")
for options in "default:$app_mode" "exact:--fp-flags"; do
    guest=$(on "$runner --sysroot $sysroot ${options#*:} $dir/bench")
    echo "bench, ${options%%:*} (guest / native):"
    lost=
    for name in sieve matmul memcpy atomic clock shared neon call host leave first short long; do
        # Each line's name, then its number (seconds or nanoseconds; the same unit in both runs).
        g=$(echo "$guest" | awk -v k=$name '$1 == k { print $2; exit }')
        n=$(echo "$host" | awk -v k=$name '$1 == k { print $2; exit }')
        if [ -z "$g" ] || [ -z "$n" ]; then
            printf '  %-7s missing\n' $name
            failed=1
            lost=1
            continue
        fi
        awk -v k=$name -v g="$g" -v n="$n" 'BEGIN { printf "  %-7s guest %9.3f  native %9.3f  x%.2f\n", k, g, n, (n > 0 ? g / n : 0) }'
    done
    # What the two said instead.
    [ -z "$lost" ] || printf '%s\n' "$host" "$guest" | sed 's/^/    /'
    # The string functions one by one, each with the time it takes on so many bytes.
    printf '%s\n' "$host" "$guest" | awk '
        # Their lines follow the one with the sizes, the native run first. Each run starts with sieve, and has another
        # line named memcpy before the sizes.
        $1 == "sieve" { on = 0 }
        $1 == "bytes" { run++; on = 1; if (run == 1) { printf "  guest / native ns on bytes:"; for (i = 2; i <= NF; i++) printf "%16s", $i; print "" } next }
        on && run == 1 { native[$1] = $0 }
        on && run == 2 && ($1 in native) { split(native[$1], n); printf "  %-27s", $1; for (i = 2; i <= NF; i++) printf "%16s", $i " / " n[i]; print "" }'
done

# What a Vulkan call costs through the bridge, against the program built for the host: nanoseconds a call, with an app's
# speed-ups. Only where the host has Vulkan, and no limits: the times are the machine's, and an emulator's GPU is software.
if [ -n "$vk_same" ]; then
    host=$(on "$vk_native --bench $vk_driver")
    guest=$(on "$runner --sysroot $sysroot $app_mode $dir/vulkan --bench $vk_driver")
    echo "vulkan bench, ns a call (guest / native):"
    for name in fill barrier properties queue map; do
        g=$(echo "$guest" | awk -v k=$name '$1 == "bench" && $2 == k { print $3; exit }')
        n=$(echo "$host" | awk -v k=$name '$1 == "bench" && $2 == k { print $3; exit }')
        if [ -z "$g" ] || [ -z "$n" ]; then
            printf '  %-10s missing\n' $name
            failed=1
            continue
        fi
        awk -v k=$name -v g="$g" -v n="$n" 'BEGIN { printf "  %-10s guest %9.1f  native %9.1f  +%.1f\n", k, g, n, g - n }'
    done
fi

echo "$passed passed"
[ -z "${KEEP_BLOCKS:-}" ] || echo "$taken runs took translations kept by earlier ones"
# After a failure, whether the device itself may be why: what crashed of Android's own meanwhile, and how often its Java ends
# without the runtime (Arm32JniTest's "plain"), forty times, two at once: on the emulator's Android 15 image with 16 KB pages
# about one run in twelve does, as its garbage collector loses methods of Java classes. The failure stays one.
if [ "$failed" != 0 ] && [ "$mode" = adb ]; then
    "$(dirname "$here")/tests/device_crashes.sh" "$began"
    if $adb shell "[ -f $dir/app/test.dex ]"; then
        died=$($adb shell "one() { i=0; while [ \$i -lt 20 ]; do i=\$((i + 1)); app_process -cp $dir/app/test.dex /system/bin \
            --nice-name=com.example.arm32on64test Arm32JniTest $dir/app plain 2>&1 | grep -q 'ALL CHECKS PASSED' || echo died; done; }
            one & one & wait" 2>/dev/null | grep -c '^died' || true)
        echo "the device's own Java, without the runtime: $died of 40 runs ended early"
    fi
fi
[ "$failed" = 0 ] && echo "ALL TESTS PASSED" || echo "SOME TESTS FAILED"
exit $failed
