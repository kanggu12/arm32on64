# shellcheck shell=sh
# Sourced by build.sh and bundle.sh: sets ndk to the Android NDK to use, for someone who has never heard of one too.
# $cache and $image are the caller's (build/cache, and the build image's tag).
# shellcheck disable=SC2154,SC2012 # assigned by the caller; and no NDK folder has an odd letter in its name
ndk_url=https://dl.google.com/android/repository/android-ndk-r25c-linux.zip
ndk_sha1=53af80a1cce9144025b81c78c8cd556bff42bd0e

find_ndk() {
    # Asked for by name, or one that is there already: an SDK's, or the one fetched before.
    ndk=${ANDROID_NDK:-$(ls -d "$HOME"/android-sdk/ndk/* "$cache"/ndk/android-ndk-* 2>/dev/null | sort -V | tail -n 1)}
    [ -n "$ndk" ] && [ -d "$ndk" ] && return 0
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
    ndk=$(ls -d "$cache"/ndk/android-ndk-* | sort -V | tail -n 1)
}
