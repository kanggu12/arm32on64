#!/bin/sh
# Builds the runtime for one host, and the 32-bit guest test programs, in a container.
#
#   runtime/build.sh [arm64-v8a|x86_64|linux|linux-arm64]
#
# arm64-v8a and x86_64 are Android hosts: the runner arm32run, libarm32.so and libarm32proxy.so in build/runtime/<abi>.
# linux is this machine's own (x86-64 Linux): arm32run alone, in build/runtime/linux, to run the guest tests without a
# device. linux-arm64 is the same for an arm64 Linux, in build/runtime/linux-arm64: it has the translator that phones have,
# which an x86-64 machine does not run. Needs Docker. The Android NDK is ANDROID_NDK, or r25c in the SDK
# or fetched once into build/cache/ndk. The JNI test also wants the SDK with build-tools and a platform (ANDROID_HOME, or
# where Android Studio puts it: scripts/android.sh). On first use it fetches Dynarmic and the 32-bit system libraries of
# the AOSP Android 6.0 image into build/cache.
set -eu
abi=${1:-arm64-v8a}
case "$abi" in
    arm64-v8a | x86_64 | linux | linux-arm64) ;;
    *) echo "usage: $0 [arm64-v8a|x86_64|linux|linux-arm64]" >&2; exit 2 ;;
esac
here=$(cd "$(dirname "$0")" && pwd)
repo=$(dirname "$here")
cache=$repo/build/cache
out=$repo/build/runtime
image=arm32on64-runtime-dev:local
. "$here/ndk.sh"
find_sdk
# The runtime is released with the command and has its version, which is written in one place.
version=$(sed -n 's/^const Release = "\([^"]*\)".*/\1/p' "$repo/internal/version/version.go")
dynarmic_url=https://github.com/azahar-emu/dynarmic
dynarmic_commit=a46601580d5512d324104f985b5f0209dc980ddc
image_url=https://dl.google.com/android/repository/sys-img/android/armeabi-v7a-23_r06.zip
image_sha1=7cf2ad756e54a3acfd81064b63cb0cb9dff2798d
vk_registry=vk-1.3.204.xml
vk_url=https://raw.githubusercontent.com/KhronosGroup/Vulkan-Headers/v1.3.204/registry/vk.xml
vk_sha256=db19a9f88860d50202d593261805e59264895152b0475d49a43630b3e9969578

mkdir -p "$cache" "$out"
# The NDK's compilers are x86-64 programs: all of this runs as x86-64, emulated on an ARM machine.
docker build -q --platform linux/amd64 --target dev -t "$image" "$here" >/dev/null
# The image with the compiler for arm64 Linux, for that host alone.
if [ "$abi" = linux-arm64 ]; then
    image=arm32on64-runtime-arm64:local
    docker build -q --platform linux/amd64 --target arm64 -t "$image" "$here" >/dev/null
fi
get_ndk
# One step in a container of its own, named for it, removed when it ends. The SDK only when it is there (only the JNI
# test needs it): docker run -v makes a missing folder, as root, which would leave a root-owned ~/Android/Sdk the user
# cannot install the SDK into.
run() {
    step=$1
    shift
    if [ -d "$sdk" ]; then
        docker run --rm --name "a32o64-runtime-$step-$$" --platform linux/amd64 -u "$(id -u):$(id -g)" -v "$repo:/r" -v "$ndk:/ndk:ro" \
            -v "$sdk:/sdk:ro" "$image" sh -ec "$1"
    else
        docker run --rm --name "a32o64-runtime-$step-$$" --platform linux/amd64 -u "$(id -u):$(id -g)" -v "$repo:/r" -v "$ndk:/ndk:ro" \
            "$image" sh -ec "$1"
    fi
}

# Dynarmic at a known commit. A clone or fetch that stalls (under 1 KB/s for a minute) stops rather than waiting for ever.
export GIT_HTTP_LOW_SPEED_LIMIT=1000 GIT_HTTP_LOW_SPEED_TIME=60
[ -d "$cache/dynarmic/.git" ] || git clone -q --recursive "$dynarmic_url" "$cache/dynarmic"
# Local changes to Dynarmic (patches/dynarmic/README.md says what each does). The tree is put back to the commit and
# patched again only when the commit or a patch changed since: a patch edited or taken out leaves nothing of the old one
# behind, and an unchanged tree keeps its times, so that nothing is built again.
patched=$(echo "$dynarmic_commit" | cat - "$here"/patches/dynarmic/*.patch | git hash-object --stdin)
if [ "$(cat "$cache/dynarmic/.git/arm32on64-patched" 2>/dev/null)" != "$patched" ]; then
    rm -f "$cache/dynarmic/.git/arm32on64-patched"
    git -C "$cache/dynarmic" cat-file -e "$dynarmic_commit^{commit}" 2>/dev/null || git -C "$cache/dynarmic" fetch -q origin
    git -C "$cache/dynarmic" checkout -q -f "$dynarmic_commit"
    git -C "$cache/dynarmic" clean -q -fd
    git -C "$cache/dynarmic" submodule update -q --init --recursive
    for patch in "$here"/patches/dynarmic/*.patch; do
        git -C "$cache/dynarmic" apply "$patch"
    done
    echo "$patched" > "$cache/dynarmic/.git/arm32on64-patched"
fi

# The Vulkan registry the bridge is generated from (tools/gen_vk.py): Khronos' vk.xml of the release nearest the NDK's
# header (1.3.203, which has no release of its own). The NDK's own copy is older than its header. Under its name only
# when whole and the same as it ever was.
if [ ! -f "$cache/$vk_registry" ]; then
    run registry "
      cd build/cache
      curl -fsSL --retry 3 --retry-delay 5 --connect-timeout 30 --speed-limit 1000 --speed-time 60 -o $vk_registry.part $vk_url
      echo '$vk_sha256  $vk_registry.part' | sha256sum -c --quiet - || { rm -f $vk_registry.part; exit 1; }
      mv $vk_registry.part $vk_registry"
fi

# Guest system libraries: the 32-bit linker and libraries of the AOSP Android 6.0 image, with their licenses.
if [ ! -f "$out/sysroot/lib/libc.so" ] || [ ! -f "$out/sysroot/NOTICE.html.gz" ]; then
    run sysroot "
      cd build/cache
      # Under its name only when whole; a damaged one goes, or every later run would stop here.
      # A stalled download (under 100 KB/s for a minute) is cut and tried again.
      [ -f system-image.zip ] || { curl -fsSL --retry 3 --retry-delay 5 --connect-timeout 30 --speed-limit 100000 --speed-time 60 \
        -o system-image.zip.part $image_url && mv system-image.zip.part system-image.zip; }
      echo '$image_sha1  system-image.zip' | sha1sum -c --quiet - || { rm -f system-image.zip; exit 1; }
      unzip -o -q system-image.zip armeabi-v7a/system.img
      s=/r/build/runtime/sysroot
      mkdir -p \$s/lib \$s/bin
      for f in libc.so libm.so libdl.so libstdc++.so liblog.so libc++.so; do
        debugfs -R \"dump /lib/\$f \$s/lib/\$f\" armeabi-v7a/system.img 2>/dev/null
      done
      debugfs -R \"dump /bin/linker \$s/bin/linker\" armeabi-v7a/system.img 2>/dev/null
      # Their licenses, which go with the app (bundle.sh).
      debugfs -R \"dump /etc/NOTICE.html.gz \$s/NOTICE.html.gz\" armeabi-v7a/system.img 2>/dev/null
      rm -rf armeabi-v7a"
fi

# Bridge sources generated from the NDK headers and the stub lists, and the guest's stub
# libraries built from them (they join the guest system libraries).
run gen "
  inc=/ndk/toolchains/llvm/prebuilt/linux-x86_64/sysroot/usr/include
  gen=build/runtime/gen
  mkdir -p \$gen
  python3 runtime/tools/gen_gl.py \$inc \$gen 2>/dev/null
  python3 runtime/tools/gen_stubs.py runtime/guest/libEGL.list 0x100000 0x201000 \$gen/egl.S \$gen/egl_numbers.h kEgl_
  python3 runtime/tools/gen_stubs.py runtime/guest/libandroid.list 0x102000 0x201100 \$gen/android.S \$gen/android_numbers.h kAndroid_
  python3 runtime/tools/gen_stubs.py runtime/guest/libOpenSLES.list 0x103000 0x201200 \$gen/opensl.S \$gen/opensl_numbers.h kSl_
  python3 runtime/tools/gen_stubs.py runtime/guest/libjnigraphics.list 0x104000 0x201300 \$gen/jnigraphics.S \$gen/jnigraphics_numbers.h kBitmap_
  python3 runtime/tools/gen_stubs.py runtime/guest/libaaudio.list 0x105000 0x201400 \$gen/aaudio.S \$gen/aaudio_numbers.h kAudio_
  python3 runtime/tools/gen_stubs.py runtime/guest/libmediandk.list 0x107000 0x204000 \$gen/media.S \$gen/media_numbers.h kMedia_ \$gen/media_names.h
  cc=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi21-clang
  lib=build/runtime/sysroot/lib
  python3 runtime/tools/gen_absent.py runtime/guest/absent/libEGL.list \$gen/egl_more.S
  python3 runtime/tools/gen_absent.py runtime/guest/absent/libGLESv1_CM.list \$gen/gl1_more.S
  \$cc -shared -nostdlib -fPIC -O2 -Wl,-soname,libEGL.so -Wl,--no-undefined -o \$lib/libEGL.so \$gen/egl.S \$gen/egl_more.S runtime/guest/absent/egl.c
  \$cc -shared -nostdlib -Wl,-soname,libGLESv2.so -o \$lib/libGLESv2.so \$gen/gl_stubs.S
  \$cc -shared -nostdlib -Wl,-soname,libGLESv3.so -o \$lib/libGLESv3.so \$gen/gl_stubs.S
  \$cc -shared -nostdlib -Wl,-soname,libGLESv1_CM.so -o \$lib/libGLESv1_CM.so \$gen/gl1_stubs.S \$gen/gl1_more.S
  \$cc -shared -nostdlib -Wl,-soname,libandroid.so -o \$lib/libandroid.so \$gen/android.S
  \$cc -shared -nostdlib -Wl,-soname,libOpenSLES.so -o \$lib/libOpenSLES.so \$gen/opensl.S
  \$cc -shared -nostdlib -Wl,-soname,libjnigraphics.so -o \$lib/libjnigraphics.so \$gen/jnigraphics.S
  \$cc -shared -nostdlib -Wl,-soname,libaaudio.so -o \$lib/libaaudio.so \$gen/aaudio.S
  # The Vulkan bridge from the registry, and the layout of each struct it worked out checked by the compilers of both
  # ABIs: a wrong offset stops the build here. The headers go along for the runner of a Linux host.
  python3 runtime/tools/gen_vk.py build/cache/$vk_registry \$inc \$gen
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi24-clang -fsyntax-only \$gen/vk_layout_arm32.c
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android24-clang -fsyntax-only \$gen/vk_layout_arm64.c
  rm -rf \$gen/vkinclude && mkdir \$gen/vkinclude && cp -R \$inc/vulkan \$gen/vkinclude/
  # Its table of names refers to its own stubs, whatever else an app's libraries define under those names.
  \$cc -shared -nostdlib -fPIC -O2 -Wall -Wextra -Werror -I\$gen -Wl,-soname,libvulkan.so -Wl,-Bsymbolic -Wl,--no-undefined \
    -o \$lib/libvulkan.so \$gen/vk_stubs.S runtime/guest/vulkan.c
  # With the SysV hash table too, whose size is the number of symbols: the runtime takes some out at the start.
  \$cc -shared -nostdlib -Wl,-soname,libmediandk.so -Wl,--hash-style=both -o \$lib/libmediandk.so \$gen/media.S
  # What an app may link to and has nothing behind it here (guest/absent), in a library that libarm32compat brings along:
  # the linker finds the functions there, and an app that asks their own library for one by name (dlsym) does not. The
  # libraries that have nothing else are there and empty, as one that an app links to has to be.
  newest=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi30-clang
  rm -rf \$gen/absent && mkdir \$gen/absent
  for part in used camera storage; do
    \$newest -O2 -fPIC -Wall -Wextra -Werror -c -o \$gen/absent/\$part.o runtime/guest/absent/\$part.c
  done
  python3 runtime/tools/gen_absent.py runtime/guest/absent/libarm32absent.list \$gen/absent/libarm32absent.S
  for name in libcamera2ndk libmediandk libOpenMAXAL libamidi libsync; do
    python3 runtime/tools/gen_absent.py runtime/guest/absent/\$name.list \$gen/absent/\$name.S
  done
  # libmediandk.so has its stubs above; the functions of its list here are those an older phone lacks.
  for name in libcamera2ndk libOpenMAXAL libamidi libsync; do
    \$cc -shared -nostdlib -Wl,-soname,\$name.so -o \$lib/\$name.so -x c /dev/null
  done
  \$cc -shared -nostdlib -Wl,-soname,libarm32absent.so -Wl,--no-undefined -o \$lib/libarm32absent.so \$gen/absent/*.S \$gen/absent/*.o -ldl
  # The windows of libandroid under another name: it only brings libandroid along.
  \$cc -shared -nostdlib -Wl,-soname,libnativewindow.so -Wl,--no-as-needed -o \$lib/libnativewindow.so \
    -x c /dev/null -x none \$lib/libandroid.so
  # The NDK's zlib, newer than Android 6's by its fixes and by the functions that came since.
  \$newest -shared -nostdlib -Wl,-soname,libz.so -Wl,--no-undefined -o \$lib/libz.so -Wl,--whole-archive \
    /ndk/toolchains/llvm/prebuilt/linux-x86_64/sysroot/usr/lib/arm-linux-androideabi/libz.a -Wl,--no-whole-archive \
    \$(\$newest --print-libgcc-file-name) -lc
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/llvm-strip \$lib/libz.so
  # What the C library of newer Androids has and the guest's lacks (guest/compat.c), with the parts that stand on their
  # own taken from the NDK's static C library. It links to the guest's own libraries with every symbol found, so a part
  # that began to need more of its library than the guest has fails here.
  rm -rf \$gen/compat && mkdir -p \$gen/compat
  bin=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin
  for part in getsubopt glob hcreate hcreate_r hsearch_r hdestroy_r iconv ifaddrs net_if bionic_netlink langinfo mblen \
    nl_types scandir spawn; do
    \$bin/llvm-ar p /ndk/toolchains/llvm/prebuilt/linux-x86_64/sysroot/usr/lib/arm-linux-androideabi/libc.a \$part.o > \$gen/compat/\$part.o
  done
  \$bin/armv7a-linux-androideabi30-clang -O2 -fPIC -Wall -Wextra -Werror -I\$gen -c -o \$gen/compat/compat.o runtime/guest/compat.c
  \$cc -shared -nostdlib -Wl,-soname,libarm32compat.so -Wl,--no-undefined -Wl,--version-script,runtime/guest/compat.map \
    -o \$lib/libarm32compat.so \$gen/compat/*.o \$lib/libc.so \$lib/libm.so \$lib/libdl.so \
    -Wl,--no-as-needed \$lib/libarm32absent.so
  # Each function of the list is there.
  \$bin/llvm-nm -D --defined-only \$lib/libarm32compat.so | awk '{ print \$3 }' | sort > \$gen/compat/exported
  grep -o '[A-Za-z0-9_][A-Za-z0-9_]*;' runtime/guest/compat.map | tr -d ';' | sort | comm -23 - \$gen/compat/exported > \$gen/compat/missing
  [ ! -s \$gen/compat/missing ] || { echo 'not in libarm32compat.so:' >&2; cat \$gen/compat/missing >&2; exit 1; }
  # The guest's libc brings it along.
  python3 runtime/tools/add_needed.py \$lib/libc.so libarm32compat.so
  # With it, the guest has all that an app's NDK lets it link to, in the versions asked for.
  python3 runtime/tools/check_symbols.py /ndk/toolchains/llvm/prebuilt/linux-x86_64 \$lib
  # The word of each thread's storage that newer Androids leave to the app is free for it.
  python3 runtime/tools/move_errno.py \$lib/libc.so build/runtime/sysroot/bin/linker
  # Its string functions are the host's.
  python3 runtime/tools/host_strings.py \$lib/libc.so"

case "$abi" in
linux*)
    # The runner for this machine, with the container's own compiler: the guest tests then run here (test.sh linux). For
    # arm64 Linux with the cross compiler, and with the C library inside: it runs on whatever system the machine has.
    cross=
    [ "$abi" = linux ] || cross="-DCMAKE_SYSTEM_NAME=Linux -DCMAKE_SYSTEM_PROCESSOR=aarch64 \
      -DCMAKE_C_COMPILER=aarch64-linux-gnu-gcc -DCMAKE_CXX_COMPILER=aarch64-linux-gnu-g++ -DCMAKE_EXE_LINKER_FLAGS=-static"
    run "cmake-$abi" "
      cmake -S runtime -B build/runtime/$abi -G Ninja -DCMAKE_BUILD_TYPE=Release -DARM32ON64_VERSION=$version -DDYNARMIC_DIR=/r/build/cache/dynarmic \
        -DARM32_GEN_DIR=/r/build/runtime/gen -DBoost_INCLUDE_DIR=/opt/boost/include $cross >/dev/null
      ninja -C build/runtime/$abi arm32run > build/runtime/ninja-$abi.log || { tail -n 40 build/runtime/ninja-$abi.log >&2; exit 1; }"
    ;;
*)
    # The runner and the app libraries, for the oldest Android a packed app installs on (bootstrap.MinSDK). Newer platform
    # functions are looked up at run time.
    run "cmake-$abi" "
      cmake -S runtime -B build/runtime/$abi -G Ninja -DCMAKE_TOOLCHAIN_FILE=/ndk/build/cmake/android.toolchain.cmake \
        -DANDROID_ABI=$abi -DANDROID_PLATFORM=android-24 -DANDROID_STL=c++_static -DCMAKE_BUILD_TYPE=Release -DARM32ON64_VERSION=$version \
        -DDYNARMIC_DIR=/r/build/cache/dynarmic -DARM32_GEN_DIR=/r/build/runtime/gen -DBoost_INCLUDE_DIR=/opt/boost/include \
        -DCMAKE_FIND_ROOT_PATH_MODE_INCLUDE=BOTH -DCMAKE_FIND_ROOT_PATH_MODE_PACKAGE=BOTH >/dev/null
      ninja -C build/runtime/$abi arm32run arm32 arm32proxy > build/runtime/ninja-$abi.log || { tail -n 40 build/runtime/ninja-$abi.log >&2; exit 1; }"
    ;;
esac

# Guest test programs, 32-bit ARM, the same for every host; the benchmark also as a native program of this host, to
# compare with (on Linux the container's compiler, on Android the NDK's for the ABI).
# The codecs' checks are built for the phone itself too, as a library for the JNI test, to compare with (tests/jni/codec.c):
# for Android 13 and later, whose functions they use.
media_cc=
case "$abi" in
    arm64-v8a) native_cc=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android26-clang media_cc=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android33-clang ;;
    x86_64) native_cc=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/x86_64-linux-android26-clang media_cc=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/x86_64-linux-android33-clang ;;
    linux) native_cc=gcc ;;
    linux-arm64) native_cc="aarch64-linux-gnu-gcc -static" ;;
esac
run guest "
  cc=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi21-clang
  out=build/runtime/guest t=runtime/tests
  mkdir -p \$out
  \$cc -O2 -o \$out/basic \$t/basic.c -lm
  \$cc -O2 -o \$out/signals \$t/signals.c
  \$cc -O2 -o \$out/faults \$t/faults.c
  \$cc -O2 -o \$out/interrupt \$t/interrupt.c
  \$cc -O2 -o \$out/wakes \$t/wakes.c
  \$cc -O2 -o \$out/landing \$t/landing.c
  \$cc -O2 -o \$out/futexes \$t/futexes.c
  \$cc -O2 -Wno-inline-asm -o \$out/atomics \$t/atomics.c
  \$cc -O2 -o \$out/restart \$t/restart.c
  \$cc -O2 -o \$out/coherence \$t/coherence.c
  \$cc -O2 -Wno-inline-asm -o \$out/loops \$t/loops.c
  \$cc -O2 -fno-builtin -Wno-inline-asm -o \$out/strings \$t/strings.c -ldl
  \$cc -O2 -o \$out/threads \$t/threads.c
  \$cc -O2 -o \$out/cache \$t/cache.c
  \$cc -O2 -o \$out/memory \$t/memory.c
  \$cc -O2 -o \$out/calls \$t/calls.c
  \$cc -O2 -o \$out/descriptors \$t/descriptors.c
  \$cc -O2 -o \$out/zones \$t/zones.c
  # As an app for Android 11 is built: its imports name the versions of the newer C library.
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi30-clang -O2 -fno-builtin -Wno-deprecated-declarations -o \$out/newer \$t/newer.c -lm -ldl
  \$cc -O2 -shared -fPIC -fno-builtin -o \$out/libnewer.so \$t/newer_own.c
  # Every function of Android an app may link to, at the levels that changed them: libraries that refer to all of them,
  # linked to the NDK's own, and the test that loads them.
  rm -rf \$out/linked && mkdir \$out/linked
  for api in 21 24 26 28 29 30; do
    python3 runtime/tools/check_symbols.py /ndk/toolchains/llvm/prebuilt/linux-x86_64 build/runtime/sysroot/lib \$api \$out/linked/all.S
    more=
    [ \$api -lt 24 ] || more=\"-lcamera2ndk -lvulkan\"
    [ \$api -lt 26 ] || more=\"\$more -laaudio -lnativewindow -lsync\"
    [ \$api -lt 29 ] || more=\"\$more -lamidi\"
    /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi\$api-clang -shared -nostdlib -Wl,--no-undefined \
      -Wl,-soname,liblinked\$api.so -o \$out/linked/liblinked\$api.so \$out/linked/all.S -lEGL -lGLESv1_CM -lGLESv2 -lGLESv3 \
      -lOpenSLES -lOpenMAXAL -landroid -ljnigraphics -lmediandk \$more -llog -lz -lstdc++ -lm -ldl -lc
  done
  rm \$out/linked/all.S
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi30-clang -O2 -o \$out/absent \$t/absent.c -lcamera2ndk -lmediandk \
    -lOpenMAXAL -lnativewindow -landroid -lz -llog -ldl
  \$cc -O2 -o \$out/guard \$t/guard.c
  \${cc}++ -O2 -static-libstdc++ -o \$out/cxx \$t/cxx.cpp
  \$cc -O2 -mfpu=neon -o \$out/neon \$t/neon.c -lm
  \$cc -O2 -shared -fPIC -o \$out/libplugin.so \$t/plugin.c
  \$cc -O2 -o \$out/dl \$t/dl.c
  # Libraries of different sizes for one test that loads them all. The bytes after their ends stand for the rest of a
  # larger host page, which reads as zero on a host that has such pages, and cannot be read where they are made up.
  \$cc -O2 -o \$out/libraries \$t/libraries.c
  rm -rf \$out/small && mkdir \$out/small
  i=0
  while [ \$i -lt 24 ]; do
    \$cc -O1 -shared -fPIC -nostdlib -DID=\$i -DTEXT=\$(((i * 7) % 13 + 1)) -DDATA=\$(((i * 5) % 11 + 1)) -Wl,-soname,lib\$i.so \
      -o \$out/small/lib\$i.so \$t/library.c
    head -c 16384 /dev/zero >> \$out/small/lib\$i.so
    i=\$((i + 1))
  done
  \$cc -O2 -o \$out/arm32-agent runtime/guest/agent.c runtime/guest/traps.S
  # AAudio is newer than the rest: its test is compiled for Android 8 and linked with the guest's own library. The same
  # for the functions of libandroid and libEGL that came after Android 6, the last of them with Android 11, and for the
  # codecs, whose test is compiled for Android 13, the newest this NDK knows.
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi26-clang -O2 -fPIC -c -o \$out/aaudio.o \$t/jni/aaudio.c
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi30-clang -O2 -fPIC -c -o \$out/newer_android.o \$t/jni/newer.c
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi33-clang -O2 -fPIC -Wall -Wextra -c -o \$out/codec.o \$t/jni/codec.c
  \$cc -O2 -shared -fPIC -o \$out/libarm32g-libjnitest.so \$t/jni/jnitest.c \$t/jni/media.c \$t/jni/gles1.c \$t/jni/pixels.c \$t/jni/android.c \$t/jni/picture.c \$t/jni/textures.c \$t/jni/vulkan.c \
    \$out/aaudio.o \$out/newer_android.o \$out/codec.o build/runtime/sysroot/lib/libEGL.so -lGLESv3 -lGLESv1_CM -lOpenSLES -ljnigraphics build/runtime/sysroot/lib/libandroid.so \
    build/runtime/sysroot/lib/libaaudio.so build/runtime/sysroot/lib/libmediandk.so
  rm \$out/aaudio.o \$out/newer_android.o \$out/codec.o
  # A library the codecs' test loads later, linked to functions newer than the phone, compiled the same way.
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi33-clang -O2 -shared -fPIC -Wall -Wextra -o \$out/libcodeclate.so \$t/jni/codec_late.c \
    build/runtime/sysroot/lib/libmediandk.so
  \$cc -O2 -mfpu=neon -o \$out/bench \$t/bench.c
  # Vulkan through the bridge, built as an app for Android 7 is: linked to the NDK's libvulkan.so, the guest's at run time.
  /ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/armv7a-linux-androideabi24-clang -O2 -Wall -o \$out/vulkan \$t/vulkan.c -lvulkan
  # Vectorizing off: the guest build is not vectorized either (NEON is not assumed), so both run the same loops.
  # Aligned for Android on 16 KB pages, as the runner is.
  $native_cc -O2 -fno-vectorize -fno-slp-vectorize -Wl,-z,max-page-size=16384 -o build/runtime/$abi/bench-native \$t/bench.c 2>/dev/null ||
    $native_cc -O2 -fno-tree-vectorize -Wl,-z,max-page-size=16384 -o build/runtime/$abi/bench-native \$t/bench.c
  # The Vulkan test for the host too, which test.sh compares the guest's run with; a Linux host's links the loader by its
  # run-time name. The static runner of an arm64 Linux has no loader to open, and no such test.
  case $abi in
    linux) gcc -O2 -Wall -Ibuild/runtime/gen/vkinclude -o build/runtime/$abi/vulkan-native \$t/vulkan.c -l:libvulkan.so.1 -lpthread ;;
    linux-arm64) ;;
    *) $native_cc -O2 -Wall -Wl,-z,max-page-size=16384 -o build/runtime/$abi/vulkan-native \$t/vulkan.c -lvulkan ;;
  esac
  [ -z \"$media_cc\" ] || $media_cc -O2 -shared -fPIC -Wall -Wextra -DCODEC_NATIVE -Wl,-z,max-page-size=16384 -o build/runtime/$abi/libcodec-native.so \$t/jni/codec.c \
    -lmediandk -landroid -lEGL -lGLESv2"
# The Java side of the JNI test, as dex for app_process. Needs an SDK platform and build-tools;
# without them only that test is left out (the runtime does not need it).
if [ "${abi#linux}" = "$abi" ]; then
    run dex "
      platform=\$(ls -d /sdk/platforms/android-* 2>/dev/null | sort -V | tail -n 1)
      tools=\$(ls -d /sdk/build-tools/* 2>/dev/null | sort -V | tail -n 1)
      if [ -z \"\$platform\" ] || [ ! -f \"\$tools/lib/d8.jar\" ]; then
        echo 'no Android SDK platform and build-tools: the JNI test is not built (set ANDROID_HOME)'
        exit 0
      fi
      rm -rf build/runtime/jni-classes && mkdir -p build/runtime/jni-classes
      javac -nowarn -source 8 -target 8 -cp \$platform/android.jar -d build/runtime/jni-classes runtime/tests/jni/Arm32JniTest.java
      # The test needs a class that is not there.
      rm build/runtime/jni-classes/Arm32JniTestMissing.class
      java -cp \$tools/lib/d8.jar com.android.tools.r8.D8 --min-api 26 --output build/runtime/jni-classes build/runtime/jni-classes/*.class
      mv build/runtime/jni-classes/classes.dex build/runtime/guest/jnitest.dex"
fi
echo "built build/runtime/$abi and the guest tests in build/runtime/guest"
