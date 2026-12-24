#!/bin/sh
# Collects the runtime into the bundle a packer adds to an app (BUNDLE.md): build/runtime/bundle.
#
#   runtime/bundle.sh [ABI...]     (default: arm64-v8a x86_64)
#
# Builds the runtime for each ABI first (incrementally: a build that is up to date takes seconds), so the bundle always
# holds the current source. The bundle is assembled beside the old one and swapped in whole, so that a packer never
# reads half of one.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=$(dirname "$here")
cache=$repo/build/cache
out=$repo/build/runtime/bundle
image=arm32on64-runtime-dev:local
abis=${*:-arm64-v8a x86_64}
. "$here/ndk.sh"
for abi in $abis; do
    case "$abi" in
        arm64-v8a | x86_64) "$here/build.sh" "$abi" ;;
        *) echo "usage: $0 [arm64-v8a] [x86_64]" >&2; exit 2 ;;
    esac
done
find_sdk
get_ndk

# What the manifest records: the version build.sh gave the runtime, from the one place it is written, the Dynarmic
# commit built, and this source's commit (with -dirty when it has changes not committed).
version=$(sed -n 's/^const Release = "\([^"]*\)".*/\1/p' "$repo/internal/version/version.go")
dynarmic=$(git -C "$cache/dynarmic" rev-parse HEAD)
source=$(git -C "$repo" describe --always --dirty 2>/dev/null || echo unknown)

rm -rf "${out:?}.new"
mkdir -p "$out.new"
# In the build's container: the NDK's strip is an x86-64 Linux program.
docker run --rm --name "a32o64-runtime-bundle-$$" --platform linux/amd64 -u "$(id -u):$(id -g)" -v "$repo:/r" -v "$ndk:/ndk:ro" "$image" sh -ec '
strip=/ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/llvm-strip
o=/r/build/runtime/bundle.new
b=/r/build/runtime
for abi in '"$abis"'; do
    mkdir -p "$o/$abi"
    # Without the debug information (most of the file): a phone extracts these uncompressed. The unstripped builds stay
    # in build/runtime/<abi> for symbolizing crashes.
    for lib in libarm32.so libarm32proxy.so; do
        "$strip" --strip-unneeded -o "$o/$abi/$lib" "$b/$abi/$lib"
    done
done
mkdir -p "$o/sysroot"
cp -R "$b/sysroot/bin" "$b/sysroot/lib" "$o/sysroot/"
cp "$b/guest/arm32-agent" "$o/"
# The licenses that have to travel with these parts. Each ABI has its own translator back end: oaknut on arm64, xbyak
# and Zydis on x86_64.
mkdir -p "$o/notices"
d=/r/build/cache/dynarmic
parts="LICENSE.txt externals/fmt/LICENSE externals/mcl/LICENSE externals/robin-map/LICENSE"
for abi in '"$abis"'; do
    case "$abi" in
        arm64-v8a) parts="$parts externals/oaknut/LICENSE" ;;
        x86_64) parts="$parts externals/xbyak/COPYRIGHT externals/zycore/LICENSE externals/zydis/LICENSE" ;;
    esac
done
{
    cat /r/runtime/NOTICES.txt
    printf "\n\n---- arm32on64\n\n"
    cat /r/LICENSE
    # Android'"'"'s own notices, the image'"'"'s file, do not name libc++.
    printf "\n\n---- libc++\n\n"
    cat /r/runtime/libc++-LICENSE.txt
    # The filters the runtime'"'"'s shaders are written after.
    printf "\n\n---- picture filters\n\n"
    cat /r/runtime/filters-LICENSE.txt
    # The registry the Vulkan bridge is generated from.
    printf "\n\n---- Vulkan registry\n\n"
    cat /r/runtime/vulkan-LICENSE.txt
    for part in $parts; do
        # The part'"'"'s name: its folder, or Dynarmic for its own license at the top.
        name=$(basename "$(dirname "$part")")
        [ "$name" = . ] && name=dynarmic
        printf "\n\n---- %s\n\n" "$name"
        cat "$d/$part"
    done
} > "$o/notices/NOTICES.txt"
cp "$b/sysroot/NOTICE.html.gz" "$o/notices/android-NOTICE.html.gz"
# The NDK'"'"'s own, for the parts of libarm32compat that are its C library'"'"'s. No time of packing inside (-n): the same
# bundle each time.
gzip -9nc /ndk/toolchains/llvm/prebuilt/linux-x86_64/sysroot/NOTICE > "$o/notices/ndk-NOTICE.gz"
python3 /r/runtime/tools/bundle_manifest.py "$o" '"$version"' '"$dynarmic"' '"$source"'
'
rm -rf "${out:?}"
mv "$out.new" "$out"
echo "bundle: $out (runtime $version, $abis)"
