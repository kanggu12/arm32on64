# Commands

`arm32on64 COMMAND --help` prints any of this in the terminal. `arm32on64` without a command opens
[the interface](#the-interface).

- [Looking](#looking): `devices`, `inspect`, `scan`, `list`, `settings`
- [Packing and installing](#packing-and-installing): `pack`, `install`, `refresh`, `start`
- [To another phone](#to-another-phone): `move`, `backup`, `restore`
- [On the phone](#on-the-phone): `set`, `controls`, `report`
- [The signing key](#the-signing-key): `key show`, `key export`, `key import`
- [arm32on64 itself](#arm32on64-itself): `update`, `version`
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
expansion files, and whether it needs packing. For 32-bit ARM code it also says whether the app needs Vulkan, by the
rule [`vulkan=auto`](settings.md#vulkan) goes by: a library of it links `libvulkan.so`, or it was made with Godot 4.0 to
4.3 (in JSON `vulkan` says why, and is not there for an app that does not need it). `--icon icon.png` also saves the
app's launcher icon, up to 192 pixels wide; an app that has only a vector icon has none to save.

```console
$ arm32on64 inspect game.apk
Example Game  com.example.game  1.4.2 (142)
  file           game.apk (22.4 MB)
  android        minimum SDK 21, target SDK 34
  native code    armeabi-v7a
  engine         godot
  vulkan         needed, as Godot 4.2, whose Vulkan renderers have no OpenGL ES to fall back to: it gets Vulkan with vulkan at auto
  needs packing  yes: it only has 32-bit ARM code, and runs on 64-bit-only phones once packed
```

**`arm32on64 scan`** looks through the apps on a phone for the ones that a 64-bit-only phone cannot run without
packing, and the packed ones: the apps that [`move`](#to-another-phone) takes. `DATA` says how much of an app's data
comes along:

| `DATA` | What comes along |
|:---:|:---|
| `all` | all of it |
| `part of it` | what the app lets Android back up: some apps name files and folders to leave out, and `backup` lists them |
| `shared files` | its files in the shared storage alone: the app keeps the rest out of Android's backups |
| `refresh first` | all of it, once [`refresh`](#packing-and-installing) has been there: arm32on64 0.1 or 0.2 packed the app |

**`arm32on64 list`** finds the packed apps on a device, with the version that packed each and the settings each runs
with that are not the default. On a device that runs 32-bit code itself no setting applies, and the column says so
(`"native": true` in JSON). An app that stops when it starts cannot say its settings: it is listed as `not read`, with
the reason (`"problem"` in JSON), and `report` collects what its log says. A value given to a setting that the app's
runtime does not read yet, such as [`vulkan`](settings.md#vulkan) by a device property in an app packed before 0.7.0,
is listed `after a refresh`, and [`refresh`](#packing-and-installing) gives the app a runtime that reads it.

**`arm32on64 settings`** lists every [setting](settings.md), its default and the values it takes.

## Packing and installing

**`arm32on64 pack FILE`** writes a packed copy of an app and leaves `FILE` as it was. `FILE` is a plain `.apk` or a
bundle: `.apks`, `.xapk` or `.apkm`. A bundle gives an `.apks` file, with its expansion files inside.

- An app that comes as several APKs goes in as one bundle; a zip of them named `.apks` is one.
- An expansion file that lies beside a plain APK under its own name (`main.12.com.example.game.obb`) counts as part of
  the app. `install` copies it. `pack` leaves it where it is and says so: copy it along when the packed app goes to
  another folder.
- Files that a bundle has for `Android/data` are not carried, and `inspect`, `pack` and `install` name them.

| Flag | What it does |
|:---:|:---|
| `-o`, `--output FILE` | the packed file; without it, `game.apk` becomes `game-arm32on64.apk` in the same folder |
| `--set KEY=VALUE` | write a [setting](settings.md) into the app; repeat it for several |
| `--dry-run` | say what packing would change, and write nothing |
| `--host-abi ABI` | `arm64-v8a` (the default) for phones; `x86_64` makes a test build for an x86_64 emulator |

The packed app is signed with your key, in a certificate of the app's own, or in the key's own where the app updates one
that arm32on64 0.4.0 or earlier packed ([which, and why](setup.md#the-signing-key)). The last of the changes listed says
which.

**`arm32on64 install FILE`** packs an app for the connected device and installs it, splits and expansion files
included. An app installed before from the same key is updated and keeps its data.

- Nothing stays on the computer unless `-o` names a file. The app is packed in the temporary folder, and expansion files
  go from the bundle straight to the device.
- An expansion file takes the place of the one that is there when all of it has arrived, so an `install` that is
  stopped leaves the app with the files it had. One that the phone has already, with the same contents, is not copied
  again.
- When the phone has room for the new expansion file but not for both, the old one is removed first. When it has room
  for neither, nothing changes, and `install` says how many MB are missing.

| Flag | What it does |
|:---:|:---|
| `-o`, `--output FILE` | also keep the packed file |
| `--set`, `--host-abi` | as for `pack`; the host ABI is the device's own unless given |
| `--as-is` | install the file unchanged: an app that needs no packing, or one packed before that is to keep its runtime |
| `--other-publisher` | install over a packed app made from another publisher's app, which then gets its data |

A file that was packed before can be packed and installed again: it gets this version's runtime in place of its old one,
and keeps the settings it was packed with. `install` takes a [backup](#to-another-phone) too, for the app in it without
its data.

Android updates an app only with one signed by the same publisher, and packing signs every app with your key, so a packed
app keeps who signed the app it was packed from. `install`, `restore` and `move` refuse an app that would go over a packed
one made from another publisher's app, or from one that is not signed or was changed after it was signed: such a copy
of an app would get all of its data. `--other-publisher` installs it all the same, and the interface asks first. A file
packed with another key, or by arm32on64 0.4.0 or earlier, cannot say whose app it was made from, and is refused over an
app that can, as one that may be another publisher's, even when it is your own pack of the same app. An app that
`refresh` packed again from your phone, and a backup of it, say that they are yours, and go over the app all the same. So is any file over
an app packed since 0.4.1 that was uninstalled with its data kept, whose word of whose app it was is gone with it. Apps packed by 0.4.0 or earlier keep no such word, and take any update until an install
of 0.4.1 or later.

A setting that `--set` writes into the app runs where no value set on the phone goes over it
([which value wins](settings.md#which-value-wins)). `install` and `refresh` name a setting that one goes over, and
`arm32on64 set PACKAGE KEY=` lets the packed value through.

**`arm32on64 refresh`** gives the packed apps on a device this version's runtime. It reads each app from the device, so
it needs no app file, and the app keeps its data and its settings. Without a package it takes every app that an older
version packed; `--set` writes a setting into the app on the way.

**`arm32on64 start PACKAGE`** opens an app, as tapping its icon does, and fails when the app crashes or ends within its
first two or three seconds.

```sh
arm32on64 install game.xapk --set unityfps=auto
arm32on64 start com.example.game
```

## To another phone

An app that still runs on an old phone goes to a new one with its saves, whether it was packed there or is the original:

```sh
arm32on64 scan                      # the apps on the old phone that need packing
arm32on64 move com.example.game     # with both phones connected
```

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/move-dark.svg">
    <img alt="An app and its saves on their way from an old phone to a new one, as four lanes that go through one backup file. The app's APKs go into the file's app folder as they are, and are packed on the way out to the new phone, where the app runs in the runtime. Its saves go into data, after the old phone has asked once, and are in place on the new phone before the app starts. Its expansion files go into obb and its folders in the shared storage into storage, and lie on the new phone where they lay on the old one. Under the lanes, the commands: arm32on64 backup takes everything from the old phone into the file, arm32on64 restore from the file to the new phone, and arm32on64 move goes all the way." src="assets/move-light.svg" width="100%">
  </picture>
</p>

**`arm32on64 move PACKAGE`** takes the app and its data from the old phone, packs it, installs it on the new one and
puts its data in place. The app on the old phone stays as it was. With two phones connected, the old one is the one that
runs 32-bit code; `--from` and `--to` name them otherwise.

**`arm32on64 backup PACKAGE`** and **`arm32on64 restore FILE`** are its two halves, for phones that are not connected at
one time, and for keeping. A backup is one zip with the app, its expansion files, its data and, for a packed app, its
settings. `restore` takes it on any phone with Android 9 or later, as often as you like.

- **The old phone asks first.** Android backs up an app that is not packed, and shows a page for it: leave the password
  empty and tap <kbd>Back up my data</kbd> within a minute. A phone whose storage is encrypted wants a password; give it
  `1234`. A packed app gives its data by itself.
- **Open the app once** on the old phone if it was never opened, or was stopped in the phone's settings: Android leaves
  such an app out, and `backup` waits for it.
- **What comes along**: the app's own data, its files under `Android/data` and `Android/media`, its expansion files, and
  folders in the shared storage that have its package name. An app that keeps a folder by another name there needs
  `--folder NAME`, for `backup` and again for `restore`.
- **What may not**: an app can keep its own data, or some of it, out of Android's backups. `scan` says so beforehand,
  and `backup` at its end names what is missing. On Android 11, adb may not read what an app that is not packed keeps in
  `Android/data/PACKAGE` outside its folder `files`, and `backup` names that too. Keys an app keeps in the phone's
  hardware never leave it, so an app may ask you to sign in again.
- **Data on the new phone** that would be replaced is asked about first, or refused in a script; `--replace` lets it.
  That goes for files in the folders that come along too, also where the app itself is not there any more.
- **Folders of other names** go back only when `restore --folder NAME` names them: they may hold anybody's files, and
  a backup that someone else made may have any folder, the camera's too. Without it such a folder stays in the backup,
  and `restore` says which. `move` takes the folders it was given.
- **Names the new phone refuses**: from Android 11 on the shared storage takes no file with any of `" * : < > ? \ |` in
  its name. Such a file stays in the backup, and `restore` says which. Android 9 and 10 take them, and from Windows,
  which has no file by such a name, nor by `CON.txt` or one that ends in a dot, such a file goes to the phone under
  another name and gets its own there.
- **Nothing is half done.** All of the data and the folders are copied beside the old ones first. Where that fails, or
  you stop it, the app has the data it had, and the copy is cleared away. Once everything is there it goes in place.
  <kbd>ctrl</kbd>+<kbd>c</kbd>, or quitting the interface, waits for either: a few seconds, or a minute for a folder with
  tens of thousands of files. Pressed once more, it ends at once, and the next restore of the app clears what is left.
  A phone that goes away in the middle is waited for half a minute; where it is not back by then, the copy of the app's
  folder stays on it in a hidden folder, which the error names and the next restore of the app clears away.
- **A move that stops** after the backup keeps it in the folder the move was started in, and names the `restore` that
  goes on from there.

| Flag | For | What it does |
|:---:|:---:|:---|
| `--from SERIAL`, `--to SERIAL` | `move` | the phone the app is on, and the one it goes to |
| `--keep FILE` | `move` | also keep the backup |
| `-o`, `--output FILE` | `backup` | the file to write, or a folder for it; without it, `com.example.game-2026-12-17.backup.zip` in this folder |
| `--folder NAME` | `move`, `backup`, `restore` | also take this folder of the shared storage, or put this folder of the backup in place; repeat it for several |
| `--replace` | `move`, `restore` | replace the data the app has on the new phone, its own folder there, and files of the same names in the other folders |
| `--other-publisher` | `move`, `restore` | install the app over a packed app made from another publisher's app, as for `install` |
| `--set KEY=VALUE` | `move`, `restore` | a [setting](settings.md) for the app there; repeat it for several |
| `--no-app` | `backup`, `restore` | the data alone: leave the app out of the file, or put the data into the app that is there |

## On the phone

**`arm32on64 set PACKAGE KEY=VALUE...`** changes settings of an installed app. They apply from its next start, last
through restarts of the phone and updates of the app, and go when it is uninstalled. `KEY=` goes back to the value the
app was packed with. A [property](settings.md#which-value-wins) that would go over a value is removed, and named. A
setting newer than the version that packed the app, such as `vulkan` in an app packed before 0.7.0, is refused, as the
app's own bootstrap does not know it: `set` says to run `refresh` first, which keeps the app's data; the interface
offers the refresh, and sets the value after it. A setting the bootstrap keeps and the app's runtime does not read yet
is saved, and `set` says that a refresh gives the app a runtime that does, which keeps it. On a device that runs the
app's 32-bit code itself, `set` says so and changes nothing. The app's own [settings panel](settings.md#on-the-phone),
from a long press on its icon, saves its choices in the same place.

```sh
arm32on64 set com.example.game framerate=60 hud=on
arm32on64 set com.example.game hud=
```

**`arm32on64 controls PACKAGE`** shows where a game controller presses an app's window: the places of its
[mapping](controller.md), a layout at a time. `--export FILE` writes them to a file, `--import FILE` puts a file's in
their place, checked whole first, and `--clear` removes them; `-` is standard output or input. An app that runs takes a
change at its controller's next press. On a device that runs the app's 32-bit code itself it says so and changes
nothing.

```sh
arm32on64 controls com.example.game --export game-controls.txt
arm32on64 controls com.example.game -s NEWPHONE --import game-controls.txt
```

**`arm32on64 report PACKAGE`** collects what the runtime wrote for an app into
`arm32on64-report-PACKAGE-DATE-TIME.zip`, in this folder or the one `-o` names, or as the file `-o` names when it
ends in `.zip`:

| In the zip | What it is |
|:---:|:---|
| `summary.txt` | the device, the app, the version that packed it and its settings, and whether the runtime did not start in it |
| `logcat.txt` | the app's lines in Android's log: the runtime's, the bootstrap's, what Android says when the app crashes, and the app's own warnings and errors; where the runtime wrote none, the app's other lines too, the last 1,000 |
| `logs/session-*.log` | the runtime's own logs of the app's last three runs, and of its processes still running |
| `logs/no-runtime.txt` | where no library of the app went through the runtime, the bootstrap's note: the files of 32-bit ARM code the app keeps in its data folder, and what its library folder holds ([why](troubleshooting.md#the-app-closes-at-once-and-the-report-has-no-runtime-log)) |

E-mail addresses, the device's serial and other apps' lines are left out. Of the app's folder for reports it takes only
files named as the runtime names them, at most 64 MB of each and 256 MB in all, newest first, and `summary.txt` says when
something did not fit. [Settings](settings.md#logs) says what `stats` and `trace` add to the logs.

## The signing key

**`arm32on64 key show`** prints the key's fingerprint, since when it is here, made or imported, and where it is kept.

**`arm32on64 key export FILE`** writes the key to a file, encrypted with a password of at least 8 characters. It never
writes over an existing file.

**`arm32on64 key import FILE`** makes an exported key this computer's key. The keys it replaces stay beside it, ending
in `.old`, `.old-2` and so on, and it says which.

Both ask for the password in the terminal. In a script it comes from the first line of `--password-file FILE`, or from
`$ARM32ON64_KEY_PASSWORD`. [Setup](setup.md#the-signing-key) says what the key is for.

## arm32on64 itself

**`arm32on64 update`** downloads the newest release from GitHub, checks it against the release's SHA-256 sums, runs it
once to see that it works on this system, and puts it in place of the executable. When anything on the way fails, the
one you have stays. `--check` only says whether there is a newer release. `arm32on64 refresh` then gives the packed apps
on your phones the runtime of the new version. In the [container image](container.md), whose program goes with the
container, `update` puts nothing in place and names the pull that brings the newer release instead, and the tag that
stays with it:

```console
$ docker run --rm ghcr.io/kanggu12/arm32on64 update
arm32on64 0.9.1 is out, and this image is 0.9.0: `docker pull ghcr.io/kanggu12/arm32on64`, or `docker compose pull`, brings it
  pinned to it: ghcr.io/kanggu12/arm32on64:0.9.1
  what is new: https://github.com/kanggu12/arm32on64/releases/tag/v0.9.1
```

Once a day at most, a command in a terminal and the interface ask GitHub which release is the newest, and say when it is
newer than yours, in the image with the same line. Nothing is sent with the question. Scripts and CI are not told, nor
is `--json`, and `ARM32ON64_NO_UPDATE_CHECK=1` turns it off.

**`arm32on64 version`** prints the version, as `--version` does.

## The interface

`arm32on64` in a terminal opens it: the devices, the packed apps on the selected one, and the settings each app runs
with. Packing goes through six pages, from the file to the installed app, and only offers the devices and settings that
fit. An app that needs no packing is installed as it is, in five, and so is one for a device that runs 32-bit code
itself. A device the app cannot go to is listed with the reason. Moving an app starts from the phone it is on and the
apps found there, and can end in a backup file instead of a phone; a backup is opened like an app file, and restored.

| Command | In the interface |
|:---:|:---|
| `devices` | the first page, left; <kbd>r</kbd> reads them again |
| `list` | the first page: the packed apps on the selected device, with the version that packed each and its settings |
| `inspect` | <kbd>p</kbd> **Pack an app**, its second page, after the file |
| `pack` | <kbd>p</kbd> **Pack an app**, then **Only pack it** on the device page: the packed file goes beside the app file |
| `install` | <kbd>p</kbd> **Pack an app**, through to **Pack and install**; an app that needs no packing is installed as it is |
| `refresh` | <kbd>f</kbd> on an app, or with the devices selected, on every app an older version packed |
| `start` | <kbd>s</kbd> on an app, and **Start the app** at the end of packing |
| `scan` | <kbd>m</kbd> **Move an app**, once the phone is chosen: the apps found there, and how much of their data comes along |
| `move` | <kbd>m</kbd> **Move an app**: the phone, the app, then the phone it goes to |
| `backup` | <kbd>m</kbd> **Move an app**, then **Only back it up**: the file goes in the folder arm32on64 was started in |
| `restore` | <kbd>p</kbd> **Pack an app**, with a `.backup.zip` chosen as the file |
| `settings`, `set` | <kbd>enter</kbd> on an app: its settings by their names, each with its key once opened; <kbd>a</kbd> applies |
| `controls` | <kbd>c</kbd> on an app's page: where its controller presses, with <kbd>i</kbd> import, <kbd>e</kbd> export and <kbd>x</kbd> clear |
| `report` | <kbd>r</kbd> on an app's page: the zip goes in the folder arm32on64 was started in |
| `key show`, `key export`, `key import` | <kbd>k</kbd>, then <kbd>e</kbd> or <kbd>i</kbd> |
| `update` | <kbd>u</kbd>, once the top line says that a newer release is out |
| `version` | the top line |

Where the app would go over a packed app made from another publisher's app, the interface asks before it installs, as
`--other-publisher` does on the command line. These are for the command line alone: `--folder` (`backup`, `move`,
`restore`), `--keep` (`move`), `--no-app` (`backup`, `restore`), `--set` for `move` and `restore`, `--host-abi` (the
interface packs for the device), `--as-is` for an app that was packed already, `install -o`, `backup -o`, `report -o`,
`inspect --icon`, `--password-file` and `--runtime`.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/screen-home-dark.png">
    <img alt="The interface's first page in a terminal. Left, the devices, with a Pixel 10 that needs arm32on64 for 32-bit apps, and the three packed apps on it: Sample Game with the HUD on, Sample Puzzle at 60 fps, and Sample Reader with its defaults. Right, the selected app's settings, the changed one first with where it was set, then its package, version, engine and device. Below, the keys." src="assets/screen-home-light.png" width="100%">
  </picture>
</p>

<kbd>?</kbd> lists the keys:

| Where | Keys |
|:---:|:---|
| Devices | <kbd>↑</kbd> <kbd>↓</kbd> select, <kbd>tab</kbd> devices or their apps, <kbd>pgup</kbd> <kbd>pgdn</kbd> scroll the details, <kbd>enter</kbd> the app's settings, <kbd>p</kbd> pack an app or restore a backup, <kbd>m</kbd> move an app, <kbd>f</kbd> refresh the app, or with the devices selected all older ones, <kbd>s</kbd> start the app, <kbd>k</kbd> signing key, <kbd>u</kbd> update arm32on64 when there is a newer release, <kbd>r</kbd> read the devices again, <kbd>q</kbd> quit |
| Pack an app | <kbd>enter</kbd> open, choose or go on, <kbd>↑</kbd> <kbd>↓</kbd> choose, <kbd>pgup</kbd> <kbd>pgdn</kbd> ten files or scroll, <kbd>←</kbd> up a folder, <kbd>/</kbd> type a path, <kbd>~</kbd> home folder, <kbd>r</kbd> read the devices again, <kbd>p</kbd> pack from the settings page, <kbd>backspace</kbd> back a page, <kbd>esc</kbd> close, or stop packing |
| Move an app | <kbd>enter</kbd> choose or go on, <kbd>↑</kbd> <kbd>↓</kbd> choose, <kbd>pgup</kbd> <kbd>pgdn</kbd> ten apps, <kbd>r</kbd> read the phone again, <kbd>backspace</kbd> back a page, <kbd>esc</kbd> close, or stop |
| App settings | the arrow keys choose, <kbd>enter</kbd> or <kbd>space</kbd> change, <kbd>pgup</kbd> <kbd>pgdn</kbd> scroll, <kbd>a</kbd> apply, <kbd>u</kbd> undo, <kbd>r</kbd> save a report, <kbd>s</kbd> start the app, <kbd>c</kbd> its controller, <kbd>f</kbd> refresh it, <kbd>esc</kbd> back |
| Controller | <kbd>i</kbd> import from a file, <kbd>e</kbd> export to a file, <kbd>x</kbd> clear |
| Signing key | <kbd>e</kbd> export, <kbd>i</kbd> import, <kbd>esc</kbd> back |
| Boxes | <kbd>enter</kbd> do it, <kbd>tab</kbd> next field, <kbd>ctrl</kbd>+<kbd>u</kbd> clear the field, <kbd>o</kbd> open the folder of a saved report, <kbd>esc</kbd> cancel |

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
|:---:|:---|
| `devices` | a list: the `serial`, `state`, `model`, Android version (`android`, `sdk`) and native code (`abis`) of each, whether it runs 32-bit code (`supports32`) and what `install` packs for there (`pack_abi`) |
| `list` | a list: the `package`, `label`, `version_name` and `engine`, the version that packed it (`packer_version`), whether that is older (`outdated`), the `settings` that are not the default with their `sources`, whether the device runs the 32-bit code itself (`native`), why the settings could not be read (`problem`), how many places its controller mapping has (`controls`), why the app needs Vulkan (`vulkan`), the settings its runtime does not read yet (`unread`) and the values given to them (`waiting`) |
| `settings` | a list: the `key`, its `default`, the `values` it takes, whether a `rate` or a percentage from `min` to `max` is one too, whether only packing reads it (`packing_only`), and its `help` |
| `key show` | whether the key `exists`, its `fingerprint` and `algorithm`, when it was made or imported here (`created`) and its `path` |
| `pack` | the packed file (`output`) and the APKs in it (`files`), the packed app as `inspect` gives it (`info`), the `changes`, the key's file when this pack made the key (`new_key`), and whether it wrote over a file packed before (`replaced`) |
| `pack --dry-run` | the ABI it packs for (`host_abi`), the SDK levels (`min_sdk`, `target_sdk`) and the `changes` |
| `scan` | a list: the `app`, as `inspect` gives it, its `data` (`all`, `part`, `shared` or `refresh`) and the `folders` that come along |
| `install` | what `pack` gives, under `pack` (its `output` is empty unless `-o` kept a file), the device (`serial`), whether the app was `updated`, whether it was given the shared `storage`, the expansion files copied (`obbs`) and those the device had already (`obbs_kept`), and the settings given that a value on the device goes over (`shadowed`: the `key`, the value `packed`, the one it `runs` with and its `source`) |
| `refresh` | a list of what `install` gives, one for each app; when one fails, the error names it, and the others are done |
| `backup` | the `path` and its size, the device, and what is in it (`saved`): the app, its settings, the `files` and `bytes` of data for inside the app, the `folders` and, apart, the files and bytes in them (`folder_files`, `folder_bytes`), and what is `missing` |
| `restore` | the device, what is in the backup (`saved`, as `backup` gives it), the `install`, whether data was put in place (`data`) and its `files` and `bytes`, the `folders` put in place and the files and bytes in them (`folder_files`, `folder_bytes`), counted as `backup` counts them, whether the app was given the shared storage for the folders (`storage`), and `notes` |
| `move` | the same as `restore`, with the device it came `from` and the backup that was `kept` |
| `update` | the versions, `from` and `to`, the `path` of the executable and the `page` with the release's notes, and in the container image its name, `image`, and the `newest` release, with `to` the same as `from`; with `--check` the newest `version` and the `page` of its notes, the one `running`, whether the first is `newer`, whether the second was built from the `source`, and in the container image its name, `image` |
| `set` | `package`, `serial`, the `settings` given and, when there were any, the properties it removed (`removed_properties`) and the settings given that the app's runtime does not read yet (`unread`) |
| `controls` | `package`, `serial` and the mapping (`controls`): its places for a window wider than tall (`landscape`) and for the rest (`portrait`), each a `control` with its place across (`x`) and down (`y`), from 0 to 1, and a joystick's `radius`; with `--export` or `--import` also the `file` |
| `start` | `package` and `serial` |
| `report`, `key export` | the `path` written |
| `key import` | the `fingerprint`, and the file the replaced key is kept in (`replaced`, empty when there was none) |
| `version` | the `version` |

`pack`, `install`, `scan`, `backup`, `restore`, `move`, `refresh` and `update` also take `--steps`, which writes each
step to standard error as it happens, a line of JSON each, in place of the words for people: its `name`, how far it is
(`done` of `total`, 0 when it cannot tell), and whether those count `bytes`. A step also says what the device `asks`
while it waits for an answer there, whether an app that was there keeps all it had if the work ends during the step
(`keeps`), and whether the step runs to its end even when the work is stopped (`ends`), as the last part of a restore
does. arm32on64's [app on the phone](phone-app.md) shows its progress from these.

```console
$ arm32on64 pack game.apk --json --steps 2>steps.jsonl
$ head -n 2 steps.jsonl
{"name":"Reading","done":0,"total":0}
{"name":"Adding the runtime","done":0,"total":1}
```

A command that fails under `--json` prints the error and the exit status on standard output too:
`{"error": "...", "status": 1}`. A wrong command line does so as well, wherever its `--json` is before a `--`.

Names come from app files, phones and backups, which anybody may have made. Without `--json` they are printed with their
escape sequences and control characters taken out, so that none of them moves the cursor, writes over a line or sets
the clipboard or the window's title. JSON has them exactly, with every character a terminal acts on escaped (`\u001b`).

`scan`, `list`, `set`, `controls`, `start`, `install`, `refresh`, `backup`, `restore` and `report` take the device as
`-s` (`--serial`) `SERIAL`, else from `$ANDROID_SERIAL`, else the only one connected. With several, `scan` and `backup`
take the only one that runs 32-bit code. Every command also takes `--runtime DIR`, a
[runtime bundle](../runtime/BUNDLE.md) to pack with instead of the built-in one.
