#!/bin/sh
# Install arm32on64 on Linux or macOS from a GitHub release. Windows takes the release's
# windows-installer.ps1. Each release carries this script under the name of each system,
# the same script in both, with the release written in here and below, and installs that
# release for the system it runs on:
#
#   curl -fsSL https://github.com/kanggu12/arm32on64/releases/download/vX.Y.Z/arm32on64-X.Y.Z-linux-installer.sh | sh
#   curl -fsSL https://github.com/kanggu12/arm32on64/releases/download/vX.Y.Z/arm32on64-X.Y.Z-macos-installer.sh | sh
#
# Settings, all optional:
#   ARM32ON64_VERSION   release to install (default: the release this script came with;
#                       this copy in the repository installs the latest)
#   ARM32ON64_BIN_DIR   where the executable goes (default: ~/.local/bin)
#   ARM32ON64_BASE_URL  where releases are downloaded from (mirrors, tests)
set -eu

# The release this script installs. scripts/installers.sh writes it into the copy each
# release carries; empty here, so a run from the repository installs the latest.
release=""

repo=kanggu12/arm32on64
base=${ARM32ON64_BASE_URL:-https://github.com/$repo/releases/download}
# From GitHub, HTTPS only, redirects too, and TLS 1.2 or newer: a downgrade on the way
# cannot hand over another executable with its own checksums. A mirror named in
# ARM32ON64_BASE_URL is taken as given.
secure="--proto =https --proto-redir =https --tlsv1.2"
[ -n "${ARM32ON64_BASE_URL:-}" ] && from="" || from=$secure
# A container, a service or a CI step may set next to no variables: each one read below may be missing.
home=${HOME:-}
bin_dir=${ARM32ON64_BIN_DIR:-${home:+$home/.local/bin}}

say() { printf '%s\n' "$*"; }
fail() {
  printf 'arm32on64 install: %s\n' "$*" >&2
  exit 1
}

# Everything from here on is one function, called by the last line: a script that was cut off before that line on its
# way into the shell installs nothing, where it would stop halfway.
main() {
  # The one thing the installer cannot choose by itself.
  [ -n "$bin_dir" ] || fail "HOME is not set: set ARM32ON64_BIN_DIR to the folder to put arm32on64 in"

  # Linux and macOS take this script; Windows takes windows-installer.ps1. The words are
  # those of the release's file names: macos, and x64 for what uname -m calls x86_64, arm64
  # for arm64 and for Linux's aarch64.
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=macos ;;
    *) fail "no release for $(uname -s): on Windows, use the release's windows-installer.ps1" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=x64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "no release for $(uname -m)" ;;
  esac
  command -v curl >/dev/null 2>&1 || fail "curl is needed"
  command -v tar >/dev/null 2>&1 || fail "tar is needed"
  # What computes the download's checksum: sha256sum on Linux, shasum on a Mac.
  if command -v sha256sum >/dev/null 2>&1; then sha="sha256sum"
  elif command -v shasum >/dev/null 2>&1; then sha="shasum -a 256"
  else fail "sha256sum or shasum is needed"
  fi

  # The release asked for, else the one this script came with, else the latest: where
  # github.com/<repo>/releases/latest redirects.
  version=${ARM32ON64_VERSION:-$release}
  if [ -z "$version" ]; then
    # shellcheck disable=SC2086 # the options are words of their own
    url=$(curl $secure -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") ||
      fail "could not find the latest release; on a network that cannot reach GitHub, set ARM32ON64_BASE_URL and ARM32ON64_VERSION"
    # A release redirects to its tag. With none published yet, GitHub lands on the list of
    # releases instead, whose last word is not a version.
    case "$url" in
      */releases/tag/?*) version=${url##*/} ;;
      *) fail "no release published yet; set ARM32ON64_VERSION or build from source" ;;
    esac
  fi
  # A release typed without its v is the same release.
  case "$version" in
    v*) ;;
    *) version=v$version ;;
  esac
  # The version goes into file names and addresses: nothing else may ride along.
  case "$version" in
    *[!A-Za-z0-9.+-]*) fail "not a release: $version" ;;
  esac

  # Every file of a release starts with the name and the version, without its v, and the
  # archive holds a folder of the same name: arm32on64-0.1.0-linux-x64.
  name="arm32on64-${version#v}-$os-$arch"
  archive="$name.tar.gz"
  sums="arm32on64-${version#v}-checksums.txt"
  tmp=$(mktemp -d) || fail "no folder to download to: set TMPDIR to one that is there and that you may write to"
  # The new copy, beside its place until it is known to run.
  new=$bin_dir/.arm32on64.new
  # The download and an unfinished copy go away however the script ends. A signal, or the
  # terminal closing, also stops the install there, with the status a shell gives for it,
  # instead of going on with the step it interrupted.
  trap 'rm -rf "$tmp" "$new"' EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM

  say "downloading $archive"
  # shellcheck disable=SC2086 # the options are words of their own
  curl $from -fsSL "$base/$version/$archive" -o "$tmp/$archive" ||
    fail "could not download $archive from $base/$version"
  # shellcheck disable=SC2086
  curl $from -fsSL "$base/$version/$sums" -o "$tmp/$sums" || fail "could not download $sums from $base/$version"

  # Refuse a download whose checksum does not match the release's list.
  want=$(grep " $archive\$" "$tmp/$sums" | cut -d' ' -f1)
  [ -n "$want" ] || fail "$archive is not in $sums"
  got=$($sha "$tmp/$archive" | cut -d' ' -f1)
  [ "$got" = "$want" ] || fail "checksum mismatch for $archive: the download is not the release's file"

  # Only the executable, out of the archive's folder.
  tar -xzf "$tmp/$archive" -C "$tmp" "$name/arm32on64" || fail "$archive holds no $name/arm32on64"
  mkdir -p "$bin_dir"
  # Copied next to its place, run there, and renamed over it: one step, so a copy that is
  # running, or an install cut short, never leaves half a file under the name, and one that
  # does not run in that folder leaves the program that was there.
  cp "$tmp/$name/arm32on64" "$new" || fail "could not write to $bin_dir"
  chmod 0755 "$new"
  # It runs here, and says which release it is.
  installed=$("$new" --version) || fail "the program does not run in $bin_dir on this system"
  mv -f "$new" "$bin_dir/arm32on64"
  say "installed $installed in $bin_dir"

  # When the folder is not on the PATH yet, the line that puts it there for the user's own
  # shell, as one to paste: the next command in the Quick start runs it by name.
  case ":${PATH:-}:" in
    *":$bin_dir:"*) ;;
    *)
      # The folder as the shell's startup file should keep it: under $HOME, by that name.
      shown=$bin_dir
      [ -n "$home" ] && case "$bin_dir" in "$home"/*) shown="\$HOME${bin_dir#"$home"}" ;; esac
      say "$bin_dir is not on your PATH yet; to put it there, and run arm32on64 by name in this terminal too:"
      # The shell the user logs in with, not this one (sh, from the pipe). Without a login there is none to name.
      login=${SHELL:-}
      case "${login##*/}" in
        fish) say "  fish_add_path $bin_dir" ;;
        zsh) say "  echo 'export PATH=\"$shown:\$PATH\"' >> ~/.zshrc && export PATH=\"$bin_dir:\$PATH\"" ;;
        bash)
          # macOS opens every terminal as a login shell, which reads .bash_profile; Linux reads .bashrc.
          rc=.bashrc
          [ "$(uname -s)" = Darwin ] && rc=.bash_profile
          say "  echo 'export PATH=\"$shown:\$PATH\"' >> ~/$rc && export PATH=\"$bin_dir:\$PATH\""
          ;;
        *) say "  echo 'export PATH=\"$shown:\$PATH\"' >> ~/.profile && export PATH=\"$bin_dir:\$PATH\"" ;;
      esac
      ;;
  esac
}

main "$@"
