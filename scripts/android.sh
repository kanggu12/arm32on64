# shellcheck shell=sh
# Sourced by every script that needs the Android SDK or NDK: where they are, by one rule for all of them.
# internal/sdktest looks for the SDK in the same places, for the Go tests.

# The NDK that the runtime and the test apps are built with, r25c, by the number sdkmanager and its folder have. It is
# the last one that builds for Android 4.4 (API 19).
ndk_version=25.2.9519653

# find_sdk sets sdk to the SDK's folder: the one ANDROID_HOME or ANDROID_SDK_ROOT names, else the first of the usual
# places that has one. There being none, it is the first of them, for the caller's message to name.
find_sdk() {
  sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}
  [ -z "$sdk" ] || return 0
  # Android Studio's folder on Linux, one of its own in the home folder, and Android Studio's on macOS.
  for sdk in "$HOME/Android/Sdk" "$HOME/android-sdk" "$HOME/Library/Android/sdk"; do
    # Some of it is enough: the caller says which part it misses.
    if [ -d "$sdk/build-tools" ] || [ -d "$sdk/platform-tools" ]; then return 0; fi
  done
  sdk=$HOME/Android/Sdk
}

# find_ndk [HOST] [FOLDER...] sets ndk to the NDK's folder and llvm to that of its compilers, after find_sdk: the one
# ANDROID_NDK names, else r25c in the SDK, else one of the folders given, else the newest the SDK has, else the one
# ANDROID_NDK_HOME or ANDROID_NDK_ROOT names. Those come last, as a CI runner sets them to a newer NDK of its own. It has
# to have compilers that run on HOST, in the NDK's words: this computer unless another is named. It says so when it is not
# r25c, as what is built then differs, and fails when there is none.
find_ndk() {
  ndk_host=${1:-}
  [ $# -eq 0 ] || shift
  # An NDK for macOS has one folder for both kinds of Mac.
  [ -n "$ndk_host" ] || case "$(uname -s)" in Darwin) ndk_host=darwin-x86_64 ;; *) ndk_host=linux-x86_64 ;; esac
  if [ -n "${ANDROID_NDK:-}" ]; then
    # Asked for by name: another in its place would not be what was asked for.
    [ -d "$ANDROID_NDK/toolchains/llvm/prebuilt/$ndk_host" ] || {
      echo "ANDROID_NDK is $ANDROID_NDK, which has no compilers for $ndk_host" >&2
      return 1
    }
    set -- "$ANDROID_NDK"
  else
    # The folders' names sort by their version.
    ndk_newest=
    for ndk in "$sdk"/ndk/*; do ndk_newest=$ndk; done
    set -- "$sdk/ndk/$ndk_version" "$@" "$ndk_newest" "${ANDROID_NDK_HOME:-}" "${ANDROID_NDK_ROOT:-}"
  fi
  for ndk in "$@"; do
    llvm=$ndk/toolchains/llvm/prebuilt/$ndk_host
    if [ -z "$ndk" ] || [ ! -d "$llvm" ]; then continue; fi
    # What it is, as it says itself.
    ndk_is=$(sed -n 's/^Pkg\.Revision *= *//p' "$ndk/source.properties" 2>/dev/null) || ndk_is=
    [ "$ndk_is" = "$ndk_version" ] ||
      echo "taking the Android NDK ${ndk_is:-of an unknown version} in $ndk: releases are built with r25c ($ndk_version)" >&2
    return 0
  done
  ndk=
  return 1
}
