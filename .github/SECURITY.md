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
- a way for another app on the phone, which is not the shell over adb, to use what packing adds to an app: to read or
  replace its data, read its reports or settings, change them, or write its expansion files;
- a way to have arm32on64 install another publisher's app over a packed app, which then gets its data, or sign an app in
  the certificate of another;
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

## What `update` and the installers check

- **The connection.** Every download is over HTTPS with the server's certificate checked, and a redirect to a plain
  `http` address is refused (`install.sh` asks curl for HTTPS and TLS 1.2 at every step, `install.ps1` turns TLS 1.2
  on in PowerShell 5.1). Someone on the network between you and GitHub cannot hand you another file.
- **The file.** The archive's SHA-256 has to match its line in the release's own `arm32on64-VERSION-checksums.txt`, so a
  download that was cut short or changed on the way is refused.
- **The version.** `update` takes only a release newer than the one you run, never an older one, and only a version
  made of digits, dots and the usual suffix. It runs the new executable once with `--version` before it puts it in place
  of yours; anything that fails on the way leaves yours as it was.

What they cannot catch: the checksums come from the same release as the archive. Someone who can publish a release of
this repository, with the maintainer's GitHub login or a token of it, could publish a changed archive with checksums
that match it, and `update` and the installers would take it.

What does catch that: every file of a release is built by GitHub Actions, which signs a record of the repository, the
workflow and the commit each file was built from. A file someone uploaded by hand has no such record. To check a
download yourself, with the [GitHub CLI](https://cli.github.com/), where `FILE` is the archive or installer you
downloaded:

```sh
gh attestation verify FILE --repo kanggu12/arm32on64
```

It prints the workflow and the commit, which you can compare with the release's tag, and fails for a file that this
repository's workflows did not build. For a copy that `update` already put in place, verify the archive of that version
from the releases page and compare the executable in it with yours.
