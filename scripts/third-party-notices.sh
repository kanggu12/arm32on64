#!/bin/sh
# Write docs/THIRD_PARTY_NOTICES.md: every Go module compiled into the arm32on64 command
# and Go itself, the parts of the runtime packing adds to apps, what the container image
# has beside the command, and the font of the logo and the figures, with their licenses. The release archives carry it next to the
# executable, with the runtime's own notices. Run it after changing dependencies:
#
#   make notices
set -eu

# Run from anywhere: the repository is the one this script is in.
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

# Only what is linked into the executable is distributed with it, not every module go.mod
# names, so the list comes from the executables themselves: one for Linux and one for
# Windows, which links modules of its own (cobra's mousetrap).
for os in linux windows; do
  CGO_ENABLED=0 GOOS=$os GOARCH=amd64 go build -trimpath -o "$tmp/arm32on64-$os" ./cmd/arm32on64
  go version -m "$tmp/arm32on64-$os" | awk '$1 == "dep" { print $2, $3 }'
done | sort -u >"$tmp/deps"

# license_file prints the license file of the module in directory $1.
license_file() {
  for name in LICENSE LICENSE.txt LICENSE.md COPYING LICENCE; do
    if [ -f "$1/$name" ]; then
      echo "$1/$name"
      return 0
    fi
  done
  return 1
}

# kind names the license in file $1 from words every copy of it carries.
kind() {
  if grep -q "Apache License" "$1"; then
    echo "Apache-2.0"
  elif grep -q "Permission is hereby granted, free of charge" "$1"; then
    echo "MIT"
  elif grep -q "Neither the name" "$1"; then
    echo "BSD-3-Clause"
  elif grep -q "Redistribution and use in source and binary forms" "$1"; then
    echo "BSD-2-Clause"
  else
    echo "see the text below"
  fi
}

# The Go release go.mod asks for, not the one this machine has: the file must read the
# same wherever it is generated.
gover=$(awk '$1 == "go" { print $2 }' go.mod)

# The runtime's parts are C++ that CMake and the runtime's container fetch, so no tool here
# can list them: the table below is written by hand, for this Dynarmic, system image and
# NDK. When runtime/build.sh or ndk.sh takes another, the table has to be read again.
built_for() {
  grep -q "^$2=.*$3" "$1" || {
    echo "$1 has another $2 than $3: check the runtime's table in $0 against it" >&2
    exit 1
  }
}
built_for runtime/build.sh dynarmic_commit a46601580d5512d324104f985b5f0209dc980ddc
built_for runtime/build.sh image_url armeabi-v7a-23_r06.zip
built_for runtime/ndk.sh ndk_url android-ndk-r25c-linux.zip

# The lettering of the logo and the figures, with the font's license kept next to them.
font_license=docs/assets/IBMPlex-OFL.txt

out="$tmp/notices.md"
{
  echo "# Third-party notices"
  echo
  echo "arm32on64's own code is under the MIT License ([LICENSE](../LICENSE)). A release also carries the work of others:"
  echo
  echo "- [the command](#the-command): the Go modules and the Go standard library it is built from"
  echo "- [the runtime](#the-runtime): what it is built from, and the Android libraries it brings, which packing adds to apps"
  echo "- [the container image](#the-container-image): Debian, with its adb, which the image has beside the command"
  echo "- [the logo and the figures](#the-logo-and-the-figures): the font they are drawn from"
  echo
  echo "\`scripts/third-party-notices.sh\` writes this file (\`make notices\`)."
  echo
  echo "## The command"
  echo
  echo "| Component | Version | License | Source |"
  echo "|:---:|:---:|:---:|:---|"
  while read -r mod ver; do
    dir=$(go list -m -f '{{.Dir}}' "$mod")
    # A module without a license file must not go unnoticed.
    file=$(license_file "$dir") || { echo "no license file in $mod" >&2; exit 1; }
    echo "| \`$mod\` | $ver | $(kind "$file") | https://pkg.go.dev/$mod |"
  done <"$tmp/deps"
  echo "| Go standard library | $gover | $(kind "$(go env GOROOT)/LICENSE") | https://go.dev |"
  echo
  echo "Their licenses are at the end of this file."
  echo
  echo "## The runtime"
  echo
  echo "The texts of these licenses travel with the runtime: in \`runtime-notices/\` in a release's archives, and in"
  echo "\`assets/arm32on64/\` in every packed app. Boost's and the NDK's libc++'s ask for no notice in a built program."
  echo
  # Printed as it stands: the versions are those of the commit and the files checked above.
  cat <<'TABLE'
| Component | Version | License | Source |
|:---:|:---:|:---:|:---|
| Dynarmic, the translator, with the changes in `runtime/patches/dynarmic` | a466015 | 0BSD | https://github.com/azahar-emu/dynarmic |
| fmt | 11.1.4 | MIT | https://github.com/fmtlib/fmt |
| mcl | 0.1.14 | MIT | https://github.com/azahar-emu/mcl |
| robin-map | 1.3.0 | MIT | https://github.com/Tessil/robin-map |
| oaknut, in the runtime for phones | 2.0.2 | MIT | https://github.com/merryhime/oaknut |
| xbyak, in the runtime for x86_64 emulators | 7.33.2 | BSD-3-Clause | https://github.com/herumi/xbyak |
| zydis, the same | 4.0.0 | MIT | https://github.com/zyantific/zydis |
| zycore, the same | 1.5.2 | MIT | https://github.com/zyantific/zycore-c |
| FidelityFX Super Resolution, which the runtime's shader of that name is written after | 1.0 | MIT | https://github.com/GPUOpen-Effects/FidelityFX-FSR |
| NVIDIA Image Scaling, the same | 1.0.3 | MIT | https://github.com/NVIDIAGameWorks/NVIDIAImageScaling |
| SMAA, the same | 2013 | MIT | https://github.com/iryoku/smaa |
| FXAA, the same | 3.11 | BSD-3-Clause | https://github.com/CesiumGS/cesium |
| the Vulkan registry, `vk.xml`, which the runtime's Vulkan bridge is generated from | 1.3.204 | Apache-2.0 OR MIT | https://github.com/KhronosGroup/Vulkan-Headers |
| Boost, headers only | 1.74 | BSL-1.0 | https://www.boost.org |
| the NDK's libc++, linked into the runtime | r25c | Apache-2.0 WITH LLVM-exception | https://developer.android.com/ndk |
| Android's 32-bit libm, libdl, libstdc++ and liblog, unchanged, and its linker and libc, changed by `add_needed.py`, `move_errno.py` and `host_strings.py` in `runtime/tools` | 6.0 (API 23, r06) | Apache-2.0, BSD, MIT, ISC | https://android.googlesource.com |
| zlib, the NDK's, as the guest's `libz.so` | 1.2.12 (r25c) | Zlib | https://developer.android.com/ndk |
| the parts of the NDK's libc in `libarm32compat.so` | r25c | Apache-2.0, BSD | https://developer.android.com/ndk |
| Android's 32-bit libc++, unchanged | 6.0 (API 23, r06) | NCSA or MIT | https://android.googlesource.com/platform/external/libcxx |
TABLE
  echo
  echo "## The container image"
  echo
  echo "The image \`ghcr.io/kanggu12/arm32on64\` (\`docs/container.md\`) holds the command of a release's Linux archive, with"
  echo "that archive's papers in \`/usr/share/doc/arm32on64/\`, on Debian 13 (trixie) slim, and adds these of Debian's packages:"
  echo
  # By package, not by version: the image takes Debian's current ones each time it is built.
  cat <<'TABLE'
| Component | License | Source |
|:---:|:---:|:---|
| `adb`, which Debian builds from Android's platform tools, with Android's libbase, libcutils, liblog and libziparchive | Apache-2.0, with parts under the BSD, MIT and other licenses its copyright file names | https://sources.debian.org/src/android-platform-tools/ |
| BoringSSL, the one adb is built with | OpenSSL, ISC, Apache-2.0 and others its copyright file names | https://sources.debian.org/src/android-platform-external-boringssl/ |
| `ca-certificates`, which GitHub's certificate is checked with | MPL-2.0, its scripts GPL-2.0+ | https://sources.debian.org/src/ca-certificates/ |
| the other libraries adb links (protobuf, libusb, brotli, lz4, zstd) and Debian's own system | each its own | https://sources.debian.org |
TABLE
  echo
  echo "Each package's license is in the image, in \`/usr/share/doc/PACKAGE/copyright\`."
  echo "\`docker run --rm --entrypoint dpkg-query ghcr.io/kanggu12/arm32on64 -W\` lists the packages with their versions, and"
  echo "Debian keeps the source of every version at https://snapshot.debian.org."
  echo
  echo "## The logo and the figures"
  echo
  echo "Their lettering is IBM Plex Mono 2.3 and IBM Plex Sans 3.006 (OFL-1.1, https://github.com/IBM/plex). The logo"
  echo "draws its letters as outlines. Each figure carries, as text, subsets of the faces it uses, named a32 Sans and"
  echo "a32 Mono as the license asks of a changed font, with this notice in the file and the license in"
  echo "\`docs/assets/IBMPlex-OFL.txt\`."
  echo
  echo '```text'
  cat "$font_license"
  echo '```'
  echo
  echo "## Licenses of the command's parts"
  while read -r mod ver; do
    dir=$(go list -m -f '{{.Dir}}' "$mod")
    file=$(license_file "$dir")
    echo
    echo "### $mod $ver"
    echo
    echo '```text'
    cat "$file"
    echo '```'
  done <"$tmp/deps"
  echo
  echo "### Go standard library"
  echo
  echo '```text'
  cat "$(go env GOROOT)/LICENSE"
  echo '```'
} >"$out"
mkdir -p docs
mv "$out" docs/THIRD_PARTY_NOTICES.md
echo "wrote docs/THIRD_PARTY_NOTICES.md ($(wc -l <"$tmp/deps" | tr -d ' ') modules)"
