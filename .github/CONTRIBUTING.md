# Contributing to arm32on64

arm32on64 changes other people's apps and runs their code, so a change comes with a test that shows packed apps still
install and run. None of it needs a phone: the end-to-end test and the runtime's tests run on an Android emulator, and
the runtime is built in a container.

- [Ways to help](#ways-to-help)
- [How the pieces fit](#how-the-pieces-fit)
- [Build and try it](#build-and-try-it)
- [Run the tests](#run-the-tests)
- [Make a change](#make-a-change): a setting, the runtime, the bootstrap, the interface, a dependency
- [Make a release](#make-a-release)
- [Style](#style)
- [Report a problem](#report-a-problem)

## Ways to help

- **An app that fails once packed.** It does not start, crashes, draws wrong or runs slowly: the zip from
  `arm32on64 report` holds what the runtime saw, which is most of what it takes to find the cause.
- **Another phone or Android version.** Say which ones run packed apps well, and which do not.
- **The runtime.** An instruction, a system call or a library the bridges do not cover yet:
  [runtime/README.md](../runtime/README.md) says how each part works.
- **Docs.** If something made you stop and search, add what you were looking for.

## How the pieces fit

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../docs/assets/code-dark.svg">
    <img alt="The parts of the command, from top to bottom. The command line, internal/cli, and the interface, internal/tui, stand on one core.Service, whose actions are Devices, Inspect, Plan, Pack, Install, List, Set, Report, Start, Scan, Backup, Restore, Move, Refresh, KeyInfo, ExportKey, ImportKey, UpdateTool and LatestRelease. Under it are two parts. internal/pack goes from an app file to the packed one in four steps: apk reads it, axml changes its manifest, bootstrap and runtime are added, and zipx and sign write it. internal/adb runs adb, which talks to the phone." src="../docs/assets/code-light.svg" width="100%">
  </picture>
</p>

- **One service, two faces.** The command line (`internal/cli`) and the terminal interface (`internal/tui`) do
  everything through `core.Service` (`internal/core/api.go`), so every action exists in both. `internal/core/live` is
  the real service; `internal/core/fake` stands in for it in the interface's tests.
- **Packing** (`internal/pack`) opens an APK or a bundle of split APKs with `internal/apk`, edits the manifest with
  `internal/axml` and reads resources with `internal/arsc`, adds the runtime and the bootstrap, writes the zip with
  `internal/zipx` and signs it with `internal/sign` (APK signature schemes v2 and v3, in Go).
- **The runtime** (`runtime/`) runs the app's 32-bit ARM code inside its 64-bit process. `runtime/build.sh` builds it
  with the Android NDK in a container, and `runtime/bundle.sh` collects it into `build/runtime/bundle`
  ([runtime/BUNDLE.md](../runtime/BUNDLE.md)). `make build` copies the bundle into `internal/runtime/embedded`, so the
  executable carries the runtime.
- **The bootstrap** (`bootstrap/src`) is a content provider that runs first in a packed app: it makes the report folder,
  asks once for the permissions a raised target SDK takes away, and lets adb reach the settings, the reports and the
  expansion files. `bootstrap/build.sh` builds it into `internal/bootstrap/bootstrap.dex`, which is committed.
- **Devices** (`internal/adb`): finding them, installing, copying expansion files, and the settings and reports the
  bootstrap serves.
- **The app on the phone** (`app/`) is the command built for Android, inside an app of Java screens that runs it.
  `app/build.sh` builds it with the SDK's tools ([Internals](../docs/internals.md#the-app-on-the-phone)).

## Build and try it

You need Go (the version in `go.mod`; `go` fetches it if yours is older) and shellcheck. Docker builds the runtime. The
test apps and the bootstrap need a JDK and the Android SDK with platform 34, build-tools 34 and NDK r25c
(`sdkmanager "platforms;android-34" "build-tools;34.0.0" "ndk;25.2.9519653"`); `runtime/build.sh` downloads the NDK
itself when there is none. The scripts find the SDK where `ANDROID_HOME` says or where Android Studio puts it, and in it
NDK r25c before any other, which they name when they take it (`scripts/android.sh`).

```sh
git clone https://github.com/kanggu12/arm32on64 && cd arm32on64
runtime/bundle.sh          # the runtime, for arm64-v8a and x86_64 (the first build takes a while)
make build                 # dist/arm32on64, with that runtime built in
tests/apps/build.sh        # the 32-bit test apps, in build/test-apps
dist/arm32on64 inspect build/test-apps/jni-test.apk
dist/arm32on64 pack build/test-apps/jni-test.apk -o jni-packed.apk
make app                   # the app for the phone, in build/app; make app ABI=x86_64 for an emulator
```

`make build` without a bundle builds an executable without a runtime: `--runtime build/runtime/bundle` gives it one.
Its version is the next release's with the commit, `X.Y.Z-dev+5ae44d5` (`.dirty` with changes not committed), and the
release itself only on a clean checkout of its tag.
Packing writes a new file and leaves the input as it was. `install` changes the device: try it on an emulator.

## Run the tests

```sh
make check                 # gofmt, go vet, shellcheck on every script, go test ./...
make race                  # the same Go tests with the race detector, which takes longer
make vuln                  # known vulnerabilities in Go and the modules, with govulncheck
runtime/test.sh host       # the runtime's host unit tests
bootstrap/test.sh          # how the bootstrap puts an app's data in place, where every step may fail; needs a JDK up to 23
app/test.sh                # the app on the phone's logic, its words, and its verdicts against the command's
runtime/build.sh linux && runtime/test.sh linux      # the guest test programs, on this machine in a container
runtime/build.sh linux-arm64                         # the same for an arm64 Linux, to run there: runtime/test.sh linux-arm64
export ANDROID_ADB_SERVER_PORT=5137                  # an adb server for the tests alone
tests/emulator.sh start AVD 5554                     # an emulator that server sees, and nothing else
export ANDROID_SERIAL=emulator-5554
runtime/build.sh x86_64 && runtime/test.sh           # the runtime's tests on the emulator
tests/e2e.sh                                         # the command end to end on the emulator
app/build.sh --abi x86_64 && app/e2e.sh              # the app on the phone end to end, tapped through on the emulator
tests/emulator.sh stop 5554
```

`tests/emulator.sh` starts the emulator on an adb server of its own, which looks for no other emulators and lists no
phone: adb's usual server on port 5037 takes up every emulator it finds on this computer, other people's tests' too.

`tests/e2e.sh` installs the test apps, runs them, sets settings, restarts the device, updates an app and writes a
report, and checks what the apps and the runtime log. It runs only on an emulator, named in `ANDROID_SERIAL`, that the
adb server sees alone, and leaves it without the test apps. CI runs it and the runtime's tests on x86_64 images of three
Android versions: 11 (`android-30;google_apis`), 15 (`android-35;google_apis`) and 17 (`android-37.2;google_apis_ps16k`, with
memory pages of 16 KB). The Android 15 image with 16 KB pages is left out: Android's own processes crash on it at random,
and tests with them.

When a check fails, the tests also list what crashed of Android's own meanwhile, and `runtime/test.sh` says how often the
device's Java ended early without the runtime. A device where either happens may have failed the check itself; the check
still counts as failed.

A Go test that needs what this computer lacks, such as the Android SDK or PowerShell, is left out, and `make test` ends
with a line for each one that was. On CI that fails the run, but for the few that `internal/testrun` lists with the
reason.

Code that differs by system: run `GOOS=windows go vet ./...` before pushing it. CI runs the unit tests on Windows too.
The interface's tests compare frames with `internal/tui/testdata`: `go test ./internal/tui -update` writes them anew,
and the diff shows what changed on screen.

`.github/workflows/ci.yml` runs all of the above on every push to `main` and every pull request, builds every file a
release carries, runs each system's program on its own runner and each installer on its own system, and builds the
container image from those files and runs it on amd64 and on arm64 (`scripts/check-image.sh`). A newer push to a
branch ends the run of the one before. Once a week it runs the checks, the unit tests and the newest emulator again,
since the runners, the SDK and the known vulnerabilities change too, and lists in its summary the Go modules and actions
that have newer versions.

## Make a change

### A setting

Add its key and its `SettingInfo` in `internal/core` (`api.go`, `settings.go`), with rows in `settings_test.go`, and its
tile in the interface's `catalogue` (`internal/tui/settings.go`). A setting only packing reads is `Packing: true`, and
that is all. One that can be set on the device also goes, in the same order, in

- the table `SETTINGS` in `bootstrap/src/arm32on64/Store.java`, with the values it takes;
- the table `ITEMS` in `bootstrap/src/arm32on64/Words.java`, the settings panel's row, with its words in English and
  Korean; `bootstrap/build.sh` then builds the dex again;
- the list `kKeys` in `runtime/src/settings.cpp`, which says in the log where each value came from, and the place in the
  runtime that reads it with `setting()` or `setting_on()`.

`go test ./internal/...` compares them: `internal/bootstrap` and `internal/core` the keys and values of the command
line, the bootstrap and the runtime, `internal/tui` the panel's rows with the interface's tiles. `tests/e2e.sh` checks
that a set value reaches the runtime.

### The runtime

Start with [runtime/README.md](../runtime/README.md). A fix comes with a guest test program in `runtime/tests` or a host
unit test in `runtime/tests/host`, and runs through `runtime/test.sh` on Linux and on the emulator. A change to what
the bundle holds changes [runtime/BUNDLE.md](../runtime/BUNDLE.md) and the packer that reads it in the same pull
request; a bundle the packer cannot read must stop packing with a message, never make an app that fails on the phone.

### The bootstrap

Edit `bootstrap/src`, run `bootstrap/build.sh` and commit the new `internal/bootstrap/bootstrap.dex` with it: CI builds
it again and stops when the committed one differs. The bootstrap runs before the app's own code, so whatever goes wrong
in it is logged and ignored. A change to `AppData.java`, which handles people's data, has to pass `bootstrap/test.sh`.

### The interface

Every action goes through `core.Service`: add it there first, then to the command line and the interface. Run
`go test ./internal/tui -update` and look at the frames that changed.

### A dependency

After adding, removing or upgrading a Go module, run `make notices`. CI fails while `docs/THIRD_PARTY_NOTICES.md` does
not match what the executable is built from. A change to what the runtime is built from updates `runtime/NOTICES.txt`.

## Make a release

Start on `main` as GitHub has it, with CI green and the notes gathered under Unreleased in `CHANGELOG.md`. They open
with one sentence that says what the release is. The app on the phone is released signed with the release's own key:
`app/release-certificate.txt` names its certificate, and two of the repository's secrets hold it
([A release](../docs/internals.md#a-release)); a tag without them stops in its first minute.

1. `make release-prepare VERSION=X.Y.Z` writes the version where it is named: `const Release` in
   `internal/version/version.go`, the section and the links of `CHANGELOG.md`, with today's date, and the install
   commands and the badge in `README.md`, `docs/setup.md` and `docs/assets/badges`. It checks them, commits nothing and
   prints the commands for the steps below.
2. Read `git diff`, run `make check`, commit, and put an annotated tag `vX.Y.Z` on the commit.
3. Push the tag alone: `git push origin vX.Y.Z`. `.github/workflows/release.yml` runs all of CI on it, makes the
   container image from the files that CI built and checked and pushes it as `ghcr.io/kanggu12/arm32on64:X.Y.Z`, signs
   a record of where the image and the files came from, puts the files into a draft, and publishes it with the section
   as its notes. Then the image's `X.Y` and `latest` move to it, and `installers.yml` downloads and runs each program
   and installer, and pulls and runs the image, from the published release.
4. Once the release is out, `git push origin main`. Until then GitHub shows the `README.md` of the release before, whose
   install commands work.

Versions follow [semantic versioning](https://semver.org/); before 1.0 a minor release may also change how something
works, and its notes say what.

### When a release stops half way

`gh release view vX.Y.Z --json isDraft` says whether it is out. A release that is out stays as it is: its files and its
tag cannot be changed, and its version is used up.

- **A step failed for a reason outside the code**, such as a runner or a download: `gh run rerun RUN --failed` runs the
  jobs that failed again, and those after them. It takes up the draft when there is one.
- **The first release with the image stops at "cannot be pulled without signing in"**: a new package on ghcr.io may
  start private. Make it public in its settings (Change visibility, on the package's page), then
  `gh run rerun RUN --failed`.
- **The code, the notes or a workflow has to change**, and the release is not out: end the run if it still goes on
  (`gh run cancel RUN`), and take back the tag with `git push --delete origin vX.Y.Z` and `git tag -d vX.Y.Z`, and a
  draft with `gh release delete vX.Y.Z`. Fix it, run `make release-prepare VERSION=X.Y.Z` again, which sets the date
  anew, and go on from step 2. `main` was not pushed, so nothing on GitHub names the release yet. An image pushed as
  `X.Y.Z` already is pushed again over it; `X.Y` and `latest` had not moved.
- **The release is out and something in it is wrong**, such as an installer that fails in `installers.yml`: push `main`,
  fix it there, and release the next version.

## Style

- Comment nearly every step, saying why it is there.
- Words people see say what happened and what to do next, in plain English.
- Tests never touch a real phone or a key of yours: they use emulators, temporary keys and fixtures made for the test.
- Commits: a short subject in the imperative ("Keep a packed app's settings across updates"), then what was wrong,
  what changed and how it was checked.

By contributing you agree that your contribution is licensed under the [MIT License](../LICENSE), and to follow the
[code of conduct](CODE_OF_CONDUCT.md).

## Report a problem

- **An app that fails once packed**: open an issue with the zip from `arm32on64 report PACKAGE`, the phone and its
  Android version, and the app's name and version. Do not link to or attach the app itself.
- **A larger change** (a new command, a new setting): open an issue first, so the behavior is agreed before the code.
- **A security problem**: see [SECURITY.md](SECURITY.md), not an issue.
