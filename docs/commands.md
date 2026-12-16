# Commands

`arm32on64 COMMAND --help` prints any of this in the terminal. `arm32on64` without a command opens
[the interface](#the-interface).

- [Looking](#looking): `devices`, `inspect`, `list`, `settings`, `version`
- [Packing and installing](#packing-and-installing): `pack`, `install`, `start`
- [On the phone](#on-the-phone): `set`, `report`
- [The signing key](#the-signing-key): `key show`, `key export`, `key import`
- [The interface](#the-interface)
- [In scripts](#in-scripts)

## Looking

**`arm32on64 devices`** lists the devices adb sees, with their model, their Android version and the native code they
run. `32-BIT` says whether the device runs 32-bit code itself. `PACKS FOR` is what `install` packs for there:
`arm64-v8a` on a phone, `x86_64 (test build)` on an x86_64 emulator, `nothing (32-bit)` on a device without 64-bit
code. A device that is not ready is listed with its state and what gets it ready; one that says nothing for 5 seconds is
`not answering`.

**`arm32on64 inspect FILE`** says what an app file is, without changing it: its name, package and version, the Android
versions it asks for, its native code, the [engine](compatibility.md#engines) it was made with, its split APKs and
expansion files, and whether it needs packing. `--icon icon.png` also saves the app's launcher icon, up to 192 pixels
wide; an app that has only a vector icon has none to save.

**`arm32on64 list`** finds the packed apps on a device, with the version that packed each and the settings each runs
with that are not the default. On a device that runs 32-bit code itself no setting applies, and the column says so
(`"native": true` in JSON). An app that stops when it starts cannot say its settings: it is listed as `not read`, with
the reason (`"problem"` in JSON), and `report` collects what its log says.

**`arm32on64 settings`** lists every [setting](settings.md), its default and the values it takes.

**`arm32on64 version`** prints the version, as `--version` does.

## Packing and installing

**`arm32on64 pack FILE`** writes a packed copy of an app and leaves `FILE` as it was. `FILE` is a plain `.apk` or a
bundle: `.apks`, `.xapk` or `.apkm`. A bundle gives an `.apks` file, with its expansion files inside.

- An app that comes as several APKs goes in as one bundle; a zip of them named `.apks` is one.
- An expansion file that lies beside a plain APK under its own name (`main.12.com.example.game.obb`) counts as part of
  the app. `install` copies it. `pack` leaves it where it is and says so: copy it along when the packed app goes to
  another folder.
- Files that a bundle has for `Android/data` are not carried, and `inspect`, `pack` and `install` name them.

| Flag | What it does |
|:---|:---|
| `-o`, `--output FILE` | the packed file; without it, `game.apk` becomes `game-arm32on64.apk` in the same folder |
| `--set KEY=VALUE` | write a [setting](settings.md) into the app; repeat it for several |
| `--dry-run` | say what packing would change, and write nothing |
| `--host-abi ABI` | `arm64-v8a` (the default) for phones; `x86_64` makes a test build for an x86_64 emulator |

**`arm32on64 install FILE`** packs an app for the connected device and installs it, splits and expansion files
included. An app installed before from the same key is updated and keeps its data.

- Nothing stays on the computer unless `-o` names a file. The app is packed in the temporary folder, and expansion files
  go from the bundle straight to the device.
- An expansion file takes the place of the one that is there when all of it has arrived, so an `install` that is
  stopped leaves the app with the files it had. One that the phone has already, with the same contents, is not copied
  again.
- A phone with room for the new expansion file alone has the old one removed first. One without that much room is left
  as it is, and `install` says how many MB are missing.

| Flag | What it does |
|:---|:---|
| `-o`, `--output FILE` | also keep the packed file |
| `--set`, `--host-abi` | as for `pack`; the host ABI is the device's own unless given |
| `--as-is` | install the file unchanged: an app that needs no packing, or one packed before that is to keep its runtime |

A file that was packed before can be packed and installed again: it gets this version's runtime in place of its old one,
and keeps the settings it was packed with.

**`arm32on64 start PACKAGE`** opens an app, as tapping its icon does, and fails when the app crashes or ends within its
first two or three seconds.

```sh
arm32on64 install game.xapk --set unityfps=auto
arm32on64 start com.example.game
```

## On the phone

**`arm32on64 set PACKAGE KEY=VALUE...`** changes settings of an installed app. They apply from its next start, last
through restarts of the phone and updates of the app, and go when it is uninstalled. `KEY=` goes back to the value the
app was packed with. A [property](settings.md#which-value-wins) that would go over a value is removed, and named. On a
device that runs the app's 32-bit code itself, `set` says so and changes nothing.

```sh
arm32on64 set com.example.game framerate=60 hud=on
arm32on64 set com.example.game hud=
```

**`arm32on64 report PACKAGE`** collects what the runtime wrote for an app into
`arm32on64-report-PACKAGE-DATE-TIME.zip`, in this folder or the one `-o` names:

| In the zip | What it is |
|:---|:---|
| `summary.txt` | the device, the app, the version that packed it and its settings |
| `logcat.txt` | the app's lines in Android's log: the runtime's, the bootstrap's, and what Android says when the app crashes |
| `logs/session-*.log` | the runtime's own logs of the app's last three runs |

E-mail addresses, the device's serial and other apps' lines are left out. [Settings](settings.md#logs) says what
`stats` and `trace` add to the logs.

## The signing key

**`arm32on64 key show`** prints the key's fingerprint, when it was made and where it is kept.

**`arm32on64 key export FILE`** writes the key to a file, encrypted with a password of at least 8 characters. It never
writes over an existing file.

**`arm32on64 key import FILE`** makes an exported key this computer's key. The keys it replaces stay beside it, ending
in `.old`, `.old-2` and so on, and it says which.

Both ask for the password in the terminal. In a script it comes from the first line of `--password-file FILE`, or from
`$ARM32ON64_KEY_PASSWORD`. [Setup](setup.md#the-signing-key) says what the key is for.

## The interface

`arm32on64` in a terminal opens it: the devices, the packed apps on the selected one, and the settings each app runs
with. Packing goes through six pages, from the file to the installed app, and only offers the devices and settings
that fit. An app that needs no packing or was packed before is installed as it is, in five, and so is one for a device
that runs 32-bit code itself. A device the app cannot go to is listed with the reason.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/screen-home-dark.png">
    <img alt="The interface's first page in a terminal. Left, the devices, with a Pixel 10 that needs arm32on64 for 32-bit apps, and the three packed apps on it: Sample Game with the HUD on, Sample Puzzle at 60 fps, and Sample Reader with its defaults. Right, the selected app's settings, the changed one first with where it was set, then its package, version, engine and device. Below, the keys." src="assets/screen-home-light.png" width="100%">
  </picture>
</p>

<kbd>?</kbd> lists the keys:

| Where | Keys |
|:---|:---|
| Devices | <kbd>↑</kbd> <kbd>↓</kbd> select, <kbd>tab</kbd> devices or their apps, <kbd>pgup</kbd> <kbd>pgdn</kbd> scroll the details, <kbd>enter</kbd> the app's settings, <kbd>p</kbd> pack an app, <kbd>s</kbd> start the app, <kbd>k</kbd> signing key, <kbd>r</kbd> read the devices again, <kbd>q</kbd> quit |
| Pack an app | <kbd>enter</kbd> open, choose or go on, <kbd>↑</kbd> <kbd>↓</kbd> choose, <kbd>pgup</kbd> <kbd>pgdn</kbd> ten files or scroll, <kbd>←</kbd> up a folder, <kbd>/</kbd> type a path, <kbd>~</kbd> home folder, <kbd>r</kbd> read the devices again, <kbd>p</kbd> pack from the settings page, <kbd>backspace</kbd> back a page, <kbd>esc</kbd> close, or stop packing |
| App settings | the arrow keys choose, <kbd>enter</kbd> change, <kbd>pgup</kbd> <kbd>pgdn</kbd> scroll, <kbd>a</kbd> apply, <kbd>u</kbd> undo, <kbd>r</kbd> save a report, <kbd>s</kbd> start the app, <kbd>esc</kbd> back |
| Signing key | <kbd>e</kbd> export, <kbd>i</kbd> import, <kbd>esc</kbd> back |
| Boxes | <kbd>enter</kbd> do it, <kbd>tab</kbd> next field, <kbd>ctrl</kbd>+<kbd>u</kbd> clear the field, <kbd>esc</kbd> cancel |

## In scripts

Results go to standard output; steps, progress and errors go to standard error. The exit status is 0 when it is done,
1 when something failed, 2 for a wrong command line, and 130 when stopped with <kbd>ctrl</kbd>+<kbd>c</kbd>.

Every command that prints a result takes `--json`:

```console
$ arm32on64 inspect game.xapk --json
{
  "path": "game.xapk",
  "package": "com.example.game",
  "label": "Example Game",
  "version_name": "1.0",
  "version_code": 12,
  "min_sdk": 19,
  "target_sdk": 22,
  "abis": [
    "armeabi-v7a"
  ],
  "has64": false,
  "packed": false,
  "engine": "unity-il2cpp",
  "splits": [
    "base.apk",
    "config.armeabi_v7a.apk"
  ],
  "obbs": [
    "main.12.com.example.game.obb"
  ],
  "size_bytes": 61203456
}
```

The others give:

| Command | With `--json` |
|:---|:---|
| `pack` | the output file, the list of changes, what the packed file is, and whether a signing key was made for it |
| `pack --dry-run` | the changes and the SDK levels |
| `install` | the same as `pack`, with the device, whether the app was updated, whether it was given the shared storage, the expansion files copied (`obbs`) and those the device had already (`obbs_kept`); `output` is empty unless `-o` kept a file |
| `set` | `package`, `serial`, the `settings` given and, when there were any, the properties it removed (`removed_properties`) |
| `start` | `package` and `serial` |
| `report`, `key export` | the `path` written |
| `key import` | the `fingerprint`, and the file the replaced key is kept in (`replaced`, empty when there was none) |
| `version` | the `version` |

A command that fails under `--json` prints the error and the exit status on standard output too:
`{"error": "...", "status": 1}`. A wrong command line does so as well, wherever its `--json` is before a `--`.

`list`, `set`, `start`, `install` and `report` take the device as `-s` (`--serial`) `SERIAL`, else from
`$ANDROID_SERIAL`, else the only one connected. Every command also takes `--runtime DIR`, a [runtime
bundle](../runtime/BUNDLE.md) to pack with instead of the built-in one.
