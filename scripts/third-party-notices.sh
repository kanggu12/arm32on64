#!/bin/sh
# Write docs/THIRD_PARTY_NOTICES.md: the license of every Go module compiled into the
# arm32on64 command and of Go itself. The release archives carry it next to the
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

out="$tmp/notices.md"
{
  echo "# Third-party notices"
  echo
  echo "arm32on64's own code is under the MIT License ([LICENSE](../LICENSE)). The arm32on64 command is built from the"
  echo "Go modules and the Go standard library below; their licenses follow. The runtime built into the command, which"
  echo "packing adds to an app, carries the licenses of its own parts: they go into every packed app as"
  echo "\`assets/arm32on64/NOTICES.txt\`, and the release archives hold them in \`runtime-notices/\`."
  echo "\`scripts/third-party-notices.sh\` writes this file from what the command is built from (\`make notices\`)."
  echo
  echo "| Component | Version | License | Source |"
  echo "|:---|:---:|:---:|:---|"
  while read -r mod ver; do
    dir=$(go list -m -f '{{.Dir}}' "$mod")
    # A module without a license file must not go unnoticed.
    file=$(license_file "$dir") || { echo "no license file in $mod" >&2; exit 1; }
    echo "| \`$mod\` | $ver | $(kind "$file") | https://pkg.go.dev/$mod |"
  done <"$tmp/deps"
  echo "| Go standard library | $gover | $(kind "$(go env GOROOT)/LICENSE") | https://go.dev |"
  while read -r mod ver; do
    dir=$(go list -m -f '{{.Dir}}' "$mod")
    file=$(license_file "$dir")
    echo
    echo "## $mod $ver"
    echo
    echo '```text'
    cat "$file"
    echo '```'
  done <"$tmp/deps"
  echo
  echo "## Go standard library"
  echo
  echo '```text'
  cat "$(go env GOROOT)/LICENSE"
  echo '```'
} >"$out"
mkdir -p docs
mv "$out" docs/THIRD_PARTY_NOTICES.md
echo "wrote docs/THIRD_PARTY_NOTICES.md ($(wc -l <"$tmp/deps" | tr -d ' ') modules)"
