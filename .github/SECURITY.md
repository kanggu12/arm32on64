# Security

## Reporting a vulnerability

Please report a security problem privately: on GitHub, open the repository's **Security** tab and choose **Report a
vulnerability**. Do not open a public issue for it.

Say what an attacker can do, how to reproduce it, and which version you ran (a release tag or a commit). The
maintainer will reply, agree on a fix with you, and publish an advisory with the fixed release, crediting you unless
you ask not to be named.

The latest release and `main` get security fixes.

## What matters most

arm32on64 reads app files from anywhere, signs what it packs with a key on your computer, and adds code to apps that
runs on phones. These are the problems to report:

- an app file that makes `inspect`, `pack` or `install` write outside the file it was asked to write, run a command,
  or read files on your computer it has no business reading;
- a way to get the signing key, or the password of an exported key, out of arm32on64 or its files, or to make it sign
  with another key than yours;
- a way for another app on the phone, which is not the shell over adb, to use what packing adds to an app: to read its
  reports or settings, change them, or write its expansion files;
- a report zip that holds personal data it says it leaves out (e-mail addresses, the device's serial);
- an installer (`scripts/install.sh`, `scripts/install.ps1`) installing something other than the release it checked.

The runtime is not a sandbox: an app's 32-bit code runs with the app's own permissions, as it would on a phone that
runs 32-bit code.

## What arm32on64 connects to

- **The devices adb gives it**, through adb's server on this computer.
- **github.com, once a day at most**, to learn which release is the newest: a command run in a terminal, and the
  interface, send one `HEAD` request to `https://github.com/kanggu12/arm32on64/releases/latest` and read where it leads.
  Nothing of yours goes with it; GitHub sees the request and the address it comes from, as for any page. The answer is
  kept in your cache folder for a day. Commands run with `--json`, in a script or in CI do not ask, nor does a build from
  the source. `ARM32ON64_NO_UPDATE_CHECK=1` (any value) turns it off.
- **github.com when you ask for it**: `arm32on64 update` and `update --check` ask the same question at once, and
  `update` downloads the release's archive and checksums from there.

The installers download from GitHub over HTTPS. Nothing else is contacted.
