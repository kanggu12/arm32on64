# shellcheck shell=sh
# Sourced by build.sh and bundle.sh: find_sdk sets sdk to the Android SDK (scripts/android.sh), and get_ndk sets ndk to the
# NDK to use, for someone who has never heard of one too.
# $here, $cache and $image are the caller's (runtime, build/cache, and the build image's tag).
# shellcheck disable=SC2154
# shellcheck source=scripts/android.sh
. "$here/../scripts/android.sh"
ndk_url=https://dl.google.com/android/repository/android-ndk-r25c-linux.zip
ndk_sha1=53af80a1cce9144025b81c78c8cd556bff42bd0e

get_ndk() {
    # Asked for by name, or one that is there already: an SDK's, or the one fetched before. The containers are x86-64
    # Linux on every machine, and so are the compilers.
    find_ndk linux-x86_64 "$cache/ndk/android-ndk-r25c" && return 0
    # The one asked for is not there, as find_ndk said.
    [ -z "${ANDROID_NDK:-}" ] || exit 1
    # None: once, in a container, since a host may have neither curl nor unzip. About 600 MB, 2 GB unpacked.
    echo "runtime: fetching the Android NDK (once; about 600 MB)" >&2
    mkdir -p "$cache/ndk"
    docker run --rm --name "a32o64-runtime-ndk-$$" --platform linux/amd64 -u "$(id -u):$(id -g)" -v "$cache/ndk:/n" "$image" sh -ec "
      cd /n
      # Interrupted earlier: over again. Unpacked aside, so that only a whole NDK ever has the name looked for above.
      rm -rf part ndk.zip
      # A download that stalls (under 100 KB/s for a minute) is cut and tried again, rather than waiting for ever.
      curl -fsSL --retry 3 --retry-delay 5 --connect-timeout 30 --speed-limit 100000 --speed-time 60 -o ndk.zip $ndk_url
      echo '$ndk_sha1  ndk.zip' | sha1sum -c --quiet -
      mkdir part
      unzip -q ndk.zip -d part
      mv part/android-ndk-* .
      rm -rf part ndk.zip"
    find_ndk linux-x86_64 "$cache/ndk/android-ndk-r25c"
}
