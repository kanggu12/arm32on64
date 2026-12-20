# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
versions follow [semantic versioning](https://semver.org/): a release that adds something raises the minor number, one
that only fixes raises the patch number, and before 1.0 a minor release may also change how something works, which its
notes then say. Each release's section here is its release notes.

## [Unreleased]

Each packed app is signed with a certificate of its own, an app from another publisher no longer goes over a packed app
and gets its data, and app files and phones made to harm the computer are refused.

### Changed

- Each packed app is signed with a certificate of its own, made from your one key and named for the app's package, the
  same every time and on any computer. Every app packed on a computer had one certificate, which Android takes for one
  publisher: any of them got the `signature` permissions of the others, and could ask to run as another and read its data
  (`sharedUserId`), whoever made them. Apps packed by 0.4.0 and earlier keep the key's own certificate for their updates:
  `install`, `refresh`, `restore` and `move` sign an app as the app on the phone is signed, and `pack` does so for a file
  packed with it before, and for a newer version packed in place of such a file. You keep and export one key as before.

### Fixed

- An app no longer ends at once when the runtime cannot make a thread (the app at its limit of threads, or a phone
  short of memory): it starts without the code cache, a timer of its 32-bit code is refused as Android refuses one, a
  signal for a thread that is in Java waits until that thread runs 32-bit code again, and `stats` and `trace` go
  without their watch, each said in the session log. Where the 32-bit code cannot start at all, the app is told that its
  library did not load.
- `framerate` and `unityfps` set as a system property take a whole number up to 1000, as the settings panel and `set`
  do. `inf`, `nan`, `1e3` and `0x3c` are logged and taken as unset, where `inf` asked the display for an endless rate
  and left the frames unpaced, `1e3` ran at 1000 fps, and `unityfps=inf` set a Unity game's cap to an undefined value.
- A start of an app's second process no longer removes the session log that the app's main process is still writing,
  which a report then lacked: the report folder keeps every session of a process that still runs, beside the last
  three that ended.
- The settings panel goes by what the app's game runs with, where a second process of the app that loads 32-bit code
  (a service started after the game) wrote its own settings over the game's: the runtime writes them from the process
  whose 32-bit code draws to a window. A changed setting then shows as waiting for the next start until the game is
  started again.

### Security

- `install`, `restore` and `move` refuse an app that would go over a packed app made from another publisher's app, or
  from one that is not signed or was changed after it was signed, and say who signed which; `--other-publisher` installs
  it all the same, and the interface asks. Android refuses such an update of an app by its signature, which packing
  replaces with yours: a copy of an app changed by anyone, packed by you, went over the app as an update and got its
  data. Each packed app now keeps who signed the app it was packed from, after checking the signature as Android does.
  Apps packed by 0.4.0 and earlier keep nothing, and take an update as before until they are installed by this version.
- The command line prints app names, version names, packages, device models and the names that errors quote without
  their escape sequences and control characters, as the interface did already: an app file could set the clipboard or
  the terminal's title, or write over a line, through its name. `--json` keeps the values exact and escapes those
  characters.
- An app file made to fill the memory of whoever reads it is refused, or read without its icon: a manifest whose strings
  all lead to one long string (17 KB that came to terabytes), a resource table whose entries are one entry a million
  times, an icon of 40000 pixels a side. `inspect`, `pack`, `install`, `scan`, `move` and the interface's file page took
  memory until the system stopped them. Resource tables are now read as Android reads them, one value at a time, which
  also takes less time and memory for large real apps.
- A bundle whose compressed APKs would unpack to far more than any app (an APK of zeros, 6 MB that unpack to 6 GB) is
  refused before anything is written, with words that say the file is not right. `inspect`, `pack`, `install` and the
  interface's file page unpacked it into the temporary folder until the disk was full, and then asked for more room.
- `report` takes at most 64 MB of a file from the app's folder for reports, and 256 MB in all, and refuses names that
  Windows keeps for its devices (`CON`, `NUL`, `COM1` and the like, with or without an extension), where it took any
  size the app handed it. On Android 10 and older it reads the folder file by file, with the same checks, instead of
  copying all of it.
- The security policy says what arm32on64 connects to: the devices adb gives it, and github.com, once a day at most, to
  learn which release is the newest, which `ARM32ON64_NO_UPDATE_CHECK=1` turns off. It said that arm32on64 connects to
  nothing but the devices.
- The security policy says what `update` and the installers check (HTTPS, the release's checksums, only a newer
  version) and what they cannot: a release published by someone who has taken over the maintainer's account. It shows
  how to check a download's signed build record with `gh attestation verify`.
- The lock that keeps two restores of one app apart is a file in your own cache folder, readable by you alone, in place
  of one file in the shared temporary folder that any user of the computer could make first, and so switch the lock off
  or hold it.
- A packed app takes calls to what packing adds to it, through which `arm32on64` reads and replaces the app's data,
  settings and expansion files, only from adb's shell, root and the app itself. Before, any app holding Android's
  `DUMP` permission could make them, as some apps that come with the phone do. Apps packed before get it with
  `refresh`.

### Changed

- Each packed app is signed with a certificate of its own, made from your one key and named for the app's package, the
  same every time and on any computer. Every app packed on a computer had one certificate, which Android takes for one
  publisher: any of them got the `signature` permissions of the others, and could ask to run as another and read its data
  (`sharedUserId`), whoever made them. Apps packed by 0.4.0 and earlier keep the key's own certificate for their updates:
  `install`, `refresh`, `restore` and `move` sign an app as the app on the phone is signed, and `pack` does so for a file
  packed with it before, and for a newer version packed in place of such a file. You keep and export one key as before.

### Fixed

- An app no longer ends at once when the runtime cannot make a thread (the app at its limit of threads, or a phone
  short of memory): it starts without the code cache, a timer of its 32-bit code is refused as Android refuses one, a
  signal for a thread that is in Java waits until that thread runs 32-bit code again, and `stats` and `trace` go
  without their watch, each said in the session log. Where the 32-bit code cannot start at all, the app is told that its
  library did not load.
- `framerate` and `unityfps` set as a system property take a whole number up to 1000, as the settings panel and `set`
  do. `inf`, `nan`, `1e3` and `0x3c` are logged and taken as unset, where `inf` asked the display for an endless rate
  and left the frames unpaced, `1e3` ran at 1000 fps, and `unityfps=inf` set a Unity game's cap to an undefined value.
- A start of an app's second process no longer removes the session log that the app's main process is still writing,
  which a report then lacked: the report folder keeps every session of a process that still runs, beside the last
  three that ended.
- The settings panel goes by what the app's game runs with, where a second process of the app that loads 32-bit code
  (a service started after the game) wrote its own settings over the game's: the runtime writes them from the process
  whose 32-bit code draws to a window. A changed setting then shows as waiting for the next start until the game is
  started again.
- A restore into a packed app that was given up, of data with nothing for the app's own folder, no longer leaves its
  copy in the app's folder of the shared storage (`Android/data/PACKAGE/arm32on64-restore`): the app's next start
  removes it.
- `set KEY=` puts a setting back to its packed value also where a packed app's settings file on the phone is over
  64 KB, which only root or the app itself can make, and which `set` and the panel do not change otherwise. The file
  keeps the settings that still apply, and takes changes again.
- The settings panel on the phone shows what the app runs with where a system property or a settings file written by
  hand gives a setting a value the runtime does not take: the default, or for a percentage past its ends the nearest
  end, in place of the value as written.
- An expansion file copied to a packed app is put in place only with the bytes that were sent: the app reads the copy
  through and checks its SHA-256, where it took the hash the computer gave. A copy of the right size with other bytes
  was kept under the right file's hash, and never copied again.

### Security

- `install`, `restore` and `move` refuse an app that would go over a packed app made from another publisher's app, or
  from one that is not signed or was changed after it was signed, and say who signed which; `--other-publisher` installs
  it all the same, and the interface asks. Android refuses such an update of an app by its signature, which packing
  replaces with yours: a copy of an app changed by anyone, packed by you, went over the app as an update and got its
  data. Each packed app now keeps who signed the app it was packed from, after checking the signature as Android does.
  Apps packed by 0.4.0 and earlier keep nothing, and take an update as before until they are installed by this version.
- The command line prints app names, version names, packages, device models and the names that errors quote without
  their escape sequences and control characters, as the interface did already: an app file could set the clipboard or
  the terminal's title, or write over a line, through its name. `--json` keeps the values exact and escapes those
  characters.
- An app file made to fill the memory of whoever reads it is refused, or read without its icon: a manifest whose strings
  all lead to one long string (17 KB that came to terabytes), a resource table whose entries are one entry a million
  times, an icon of 40000 pixels a side. `inspect`, `pack`, `install`, `scan`, `move` and the interface's file page took
  memory until the system stopped them. Resource tables are now read as Android reads them, one value at a time, which
  also takes less time and memory for large real apps.
- A bundle whose compressed APKs would unpack to far more than any app (an APK of zeros, 6 MB that unpack to 6 GB) is
  refused before anything is written, with words that say the file is not right. `inspect`, `pack`, `install` and the
  interface's file page unpacked it into the temporary folder until the disk was full, and then asked for more room.
- `report` takes at most 64 MB of a file from the app's folder for reports, and 256 MB in all, and refuses names that
  Windows keeps for its devices (`CON`, `NUL`, `COM1` and the like, with or without an extension), where it took any
  size the app handed it. On Android 10 and older it reads the folder file by file, with the same checks, instead of
  copying all of it.
- The security policy says what arm32on64 connects to: the devices adb gives it, and github.com, once a day at most, to
  learn which release is the newest, which `ARM32ON64_NO_UPDATE_CHECK=1` turns off. It said that arm32on64 connects to
  nothing but the devices.
- The security policy says what `update` and the installers check (HTTPS, the release's checksums, only a newer
  version) and what they cannot: a release published by someone who has taken over the maintainer's account. It shows
  how to check a download's signed build record with `gh attestation verify`.
- The lock that keeps two restores of one app apart is a file in your own cache folder, readable by you alone, in place
  of one file in the shared temporary folder that any user of the computer could make first, and so switch the lock off
  or hold it.
- A packed app takes calls to what packing adds to it, through which `arm32on64` reads and replaces the app's data,
  settings and expansion files, only from adb's shell, root and the app itself. Before, any app holding Android's
  `DUMP` permission could make them, as some apps that come with the phone do. Apps packed before get it with
  `refresh`.

### Changed

- Each packed app is signed with a certificate of its own, made from your one key and named for the app's package, the
  same every time and on any computer. Every app packed on a computer had one certificate, which Android takes for one
  publisher: any of them got the `signature` permissions of the others, and could ask to run as another and read its data
  (`sharedUserId`), whoever made them. Apps packed by 0.4.0 and earlier keep the key's own certificate for their updates:
  `install`, `refresh`, `restore` and `move` sign an app as the app on the phone is signed, and `pack` does so for a file
  packed with it before, and for a newer version packed in place of such a file. You keep and export one key as before.

### Fixed

- An app no longer ends at once when the runtime cannot make a thread (the app at its limit of threads, or a phone
  short of memory): it starts without the code cache, a timer of its 32-bit code is refused as Android refuses one, a
  signal for a thread that is in Java waits until that thread runs 32-bit code again, and `stats` and `trace` go
  without their watch, each said in the session log. Where the 32-bit code cannot start at all, the app is told that its
  library did not load.
- `framerate` and `unityfps` set as a system property take a whole number up to 1000, as the settings panel and `set`
  do. `inf`, `nan`, `1e3` and `0x3c` are logged and taken as unset, where `inf` asked the display for an endless rate
  and left the frames unpaced, `1e3` ran at 1000 fps, and `unityfps=inf` set a Unity game's cap to an undefined value.
- A start of an app's second process no longer removes the session log that the app's main process is still writing,
  which a report then lacked: the report folder keeps every session of a process that still runs, beside the last
  three that ended.
- The settings panel goes by what the app's game runs with, where a second process of the app that loads 32-bit code
  (a service started after the game) wrote its own settings over the game's: the runtime writes them from the process
  whose 32-bit code draws to a window. A changed setting then shows as waiting for the next start until the game is
  started again.
- A restore into a packed app that was given up, of data with nothing for the app's own folder, no longer leaves its
  copy in the app's folder of the shared storage (`Android/data/PACKAGE/arm32on64-restore`): the app's next start
  removes it.

### Security

- `install`, `restore` and `move` refuse an app that would go over a packed app made from another publisher's app, or
  from one that is not signed or was changed after it was signed, and say who signed which; `--other-publisher` installs
  it all the same, and the interface asks. Android refuses such an update of an app by its signature, which packing
  replaces with yours: a copy of an app changed by anyone, packed by you, went over the app as an update and got its
  data. Each packed app now keeps who signed the app it was packed from, after checking the signature as Android does.
  Apps packed by 0.4.0 and earlier keep nothing, and take an update as before until they are installed by this version.
- The command line prints app names, version names, packages, device models and the names that errors quote without
  their escape sequences and control characters, as the interface did already: an app file could set the clipboard or
  the terminal's title, or write over a line, through its name. `--json` keeps the values exact and escapes those
  characters.
- An app file made to fill the memory of whoever reads it is refused, or read without its icon: a manifest whose strings
  all lead to one long string (17 KB that came to terabytes), a resource table whose entries are one entry a million
  times, an icon of 40000 pixels a side. `inspect`, `pack`, `install`, `scan`, `move` and the interface's file page took
  memory until the system stopped them. Resource tables are now read as Android reads them, one value at a time, which
  also takes less time and memory for large real apps.
- A bundle whose compressed APKs would unpack to far more than any app (an APK of zeros, 6 MB that unpack to 6 GB) is
  refused before anything is written, with words that say the file is not right. `inspect`, `pack`, `install` and the
  interface's file page unpacked it into the temporary folder until the disk was full, and then asked for more room.
- `report` takes at most 64 MB of a file from the app's folder for reports, and 256 MB in all, and refuses names that
  Windows keeps for its devices (`CON`, `NUL`, `COM1` and the like, with or without an extension), where it took any
  size the app handed it. On Android 10 and older it reads the folder file by file, with the same checks, instead of
  copying all of it.
- The security policy says what arm32on64 connects to: the devices adb gives it, and github.com, once a day at most, to
  learn which release is the newest, which `ARM32ON64_NO_UPDATE_CHECK=1` turns off. It said that arm32on64 connects to
  nothing but the devices.
- The security policy says what `update` and the installers check (HTTPS, the release's checksums, only a newer
  version) and what they cannot: a release published by someone who has taken over the maintainer's account. It shows
  how to check a download's signed build record with `gh attestation verify`.
- The lock that keeps two restores of one app apart is a file in your own cache folder, readable by you alone, in place
  of one file in the shared temporary folder that any user of the computer could make first, and so switch the lock off
  or hold it.
- A packed app takes calls to what packing adds to it, through which `arm32on64` reads and replaces the app's data,
  settings and expansion files, only from adb's shell, root and the app itself. Before, any app holding Android's
  `DUMP` permission could make them, as some apps that come with the phone do. Apps packed before get it with
  `refresh`.


## [0.4.0] - 2026-12-20

Packed apps have their settings on the phone itself, a long press away on their icon, start sooner from their
second start on, and games made for older GPUs show their compressed textures on phones that lack those formats.

### Added

- Packed apps have their settings on the phone itself. A long press on the app's icon shows **arm32on64 settings**
  (Android 7.1 and later), which opens a panel over the running app with the settings, choices and words of the
  interface, in English or Korean, light or dark. A choice is saved where `arm32on64 set` saves it and applies from the
  app's next start, which the panel can start at once. Apps packed by 0.1.0 to 0.3.0 get it with `refresh`.
- Textures in PVRTC, ATC and S3TC (DXT1, DXT3, DXT5), the compressed formats of older GPUs, are decoded where the phone's
  GPU does not take them, so that games made for those GPUs show them instead of black. A decoded texture takes more of
  the GPU's memory, eight times as much for PVRTC 4bpp, DXT1 and ATC RGB
  ([which formats, and what it costs](docs/compatibility.md#compressed-textures)).
- Apps start sooner from their second start on: the runtime keeps the code it translated, and the next start takes it in
  place of translating the same code again ([`codecache`](docs/settings.md#code-cache), on by default). It is kept in
  the app's own folder for caches, which Android empties when the app or Android is updated and backups leave out. The
  interface has it behind the CPU accuracy tile, and the session log says how much each start took from it. Phones keep
  it; an x86-64 emulator translates anew at every start.

### Fixed

- `set` changes only its own lines of an app's settings file on the phone: comments and values someone wrote there by
  hand stay, byte for byte in any encoding and with their line ends, and so does a file left with comments only. The
  settings list reads the file as the runtime does, a comment after a value and `yes` for `on` included. Apps packed
  before get it with `refresh`.
- A setting's value in capitals, written by hand in the settings file or set as a system property (`accuracy=Exact`,
  `framerate=OFF`), runs as the settings panel, `list` and the interface show it: the runtime takes every value in any
  case.
- The runtime, the settings panel and `list` read a settings file by one rule: a carriage return alone ends a line too,
  control bytes at the ends of a key or value are left out, and only the first 64 KB is read. A file longer than that
  is not changed by `set` or the panel.
- Settings set on the phone with `set` now apply also to an app moved to an SD card that is used as internal storage.

## [0.3.0] - 2026-12-18

Apps move from an old phone to a new one with their saves, and get a picture of your choosing.

### Added

- `move` takes an app from an old phone to a new one with its data: it backs the app up there, packs it, installs it on
  the new phone and puts the data, the expansion files and the app's folder in the shared storage in place. The
  interface has it under <kbd>m</kbd>.
- `backup` saves an app and its data into one file, packed or not, and `restore` puts it on a phone. Data the app has
  there is replaced only when you say so, and stays when anything fails on the way.
- `scan` lists the apps on a phone that a 64-bit-only phone cannot run without packing, and how much of their data comes
  along.
- `refresh` gives the packed apps on a phone the runtime of this version, without the app files and with their data and
  settings kept. Apps packed by 0.1 and 0.2 need it once before `backup` can take their data out. The interface has it
  under <kbd>f</kbd>, for one app or all of them.
- Picture settings for apps that draw with OpenGL ES 2 and 3: a render scale from 50 to 200 %, upscaling with
  FidelityFX Super Resolution 1 or NVIDIA Image Scaling and a sharpness for both, FXAA or SMAA anti-aliasing, and
  brightness, contrast and saturation ([what each does](docs/settings.md#picture)). The interface has them behind one
  tile, Picture. With none of them set an app draws as before.
- `scale=auto`: the render scale goes down by itself while the GPU holds the frames up or the phone is hot, before the
  frame rate does, and up again when there is room.
- `latency=low` shows touches sooner where an app's frames wait for the display: each frame begins as late as it can
  and still be ready ([how](docs/settings.md#latency)).
- `stats` logs what the GPU takes for a frame, and how long after its start a frame reaches the screen.
- `update` brings arm32on64 itself to the newest release: it downloads it, checks it against the release's checksums and
  puts it in place of the one that runs. A command in a terminal and the interface, where it is <kbd>u</kbd>, say once a
  day at most that there is a newer one; `ARM32ON64_NO_UPDATE_CHECK=1` turns that off.

### Changed

- `pack` and `install` take a file that was packed before and renew its runtime, where they refused it.
- `set` on an app that an older version packed says so when the setting is newer than the app, and what to do.

### Fixed

- The sheet of a setting shows a value that the screen does not offer, such as `framerate=75` set by the command, and
  opens on it.
- An expansion file could lose its end on the way to a phone with Android 9, and was then copied again: it now goes
  through adb's shell, which waits until the phone has read all of it.
- `hud=on` in an app with OpenGL ES 2 that uses buffer names of its own making: the box and the app's picture could take
  each other's shapes.
- `hud=on` in an app that asks for a program which did not link: the app's next calls could go to the box's program.

## [0.2.1] - 2026-12-15

A small release: one fix to the interface, a new logo, and guides with new pictures. How apps are packed and run is as
in 0.2.0.

### Changed

- The logo: the 32-bit tile now sits in a seat of the 64-bit slab, in the interface as in the guides.
- The README and the guides: what packing changes, what happens as an app starts, how frames are paced and which value
  of a setting wins each have a picture, and the performance HUD's parts are named.

### Fixed

- The interface shows how much of an expansion file is copied with its unit: an amount of 100 MB and more was cut short.

## [0.2.0] - 2026-12-15

The second release: packed apps run faster and take less memory, the interface says plainly what it does and what it
waits for, and more than thirty faults of the first release are fixed.

### Added

- OpenSL ES players have more of their interfaces: seeking and looping, prefetch state with its callback, playback rate,
  muted and solo channels, the level sent to effects, and a file's metadata. Asking for an interface that is not there,
  such as the equalizer, fails as on a phone without it, and the session log names it once.
- The interface tells devices of one name apart, with how each is connected or its serial: two phones of one model,
  or one phone over its cable and over Wi-Fi.

### Changed

- `install` leaves out an expansion file that the phone has from an earlier install and that is the same, and says so
  (`obbs_kept` in JSON): an update of an app with a large one takes seconds.
- `list`, and the interface's first page, read the packed apps of a phone eight at once, with one look at its
  properties for all of them.
- A packed app has no JAR signature (v1) any more: only Android before 7 reads it, where a packed app does not install.
  Packing an app of 600 MB takes a quarter less time without it. An app packed by 0.1.0 takes the update as before.
- A packed app takes about 10 MB less memory from its start on (8 MB on phones with 16 KB pages).
- A library with many native methods loads faster: one with 1600 of them in 9 ms instead of a second.
- JNI's `ExceptionCheck`, `GetEnv`, `GetVersion`, `GetJavaVM` and `GetObjectRefType` take a sixth of the time they took,
  and threads that call Java at the same time no longer wait for one another over method and field IDs.
- The phone's own 64-bit functions do the work of `memcpy`, `strlen`, `strcmp` and seven more like them for 32-bit code:
  they are 1.4 to 4.5 times as fast on 16 bytes, and 8 to 100 times on 4 KB.
- An atomic addition or exchange in 32-bit code, as reference counts use it, takes two fifths less time on phones.
- 32-bit code runs faster on phones where it jumps to an address it has in a register, as it does to call C++'s virtual
  functions: such a call takes a third less time, and one into Android's own libraries a quarter less.
- An app's new threads start sooner on phones, and take over code that others have translated already: twelve at once, each
  with the same small work, are done in 21 ms instead of 59.
- On phones with 16 KB pages, an app's large 32-bit libraries load faster and take memory only for what is used of them:
  a 48 MB one took all of its size before.
- On a device that runs 32-bit code itself the interface installs the original app, without packing and without
  asking for settings that do nothing there. Where Android refuses the original for the old Android it was made for,
  or has the packed app already, it packs as before, and so it does on Android 11 and later for an app with expansion
  files, which only a packed app can be given there.
- While an install waits for an answer on the phone, as for Google Play Protect's question, the interface says
  "Waiting for you on the phone" in amber with what to choose, and nothing moves until then. A phone that asks
  whether to allow USB debugging is shown the same way.
- Keeping a copy of a new signing key from the interface's last page leaves that page open, with the copy ticked and
  the app still there to start.
- What the last key did, such as "Started", stands on a line of its own in the interface, a blank row over and under
  it, and help says how many more lines there are.
- The interface says where a setting's value comes from only when it is not the default, and in words: "from
  packing", "set on this phone" or "from a system property".
- The settings page of packing in the interface opens with "Pack and install" chosen, so <kbd>enter</kbd> goes
  forward on every page; the arrows lead to the settings, and a line says what the chosen one does. On a short
  screen the settings are a list, all in sight.
- The interface shows an app's changed settings first. What a small window has no room for, such as what packing
  will change, is scrolled to with the arrows or <kbd>pgup</kbd> and <kbd>pgdn</kbd>, and a line says how much more
  there is.
- One name for each thing in the interface, the commands and the docs: PACKED BY heads the version that packed an
  app, the performance HUD is called that everywhere, and where a setting is opened in the interface its key for
  `set` stands beside its name.
- `list` shows the settings that are not the default, or `defaults`, however an app was packed. `list --json` has
  them all.
- The statistics (`stats=on`) no longer count exclusive stores (`strex`): most are done without the runtime seeing them.
- What a packed app keeps in memory about the 32-bit code it has translated takes a quarter of the room on phones: almost
  5 MB less when it starts, and 0.9 MB less for every thousand pieces of code that a thread has run.

### Fixed

- The Linux and macOS installers no longer end with an error after installing where `SHELL` is not set, as in a
  container or a CI step, and take `ARM32ON64_BIN_DIR` without a `HOME`. The Windows one asks Windows for its folder
  where `LOCALAPPDATA` is not set. Each says what to set when there is no folder to install in.
- A Linux or macOS installer that is cut off before its last line while it is downloaded installs nothing, where it
  could stop halfway and report success.
- An app is packed by its libraries alone: a text or another file in one of its library folders no longer has the app
  refused as one with 64-bit code, nor packed without the 32-bit code it has in another folder. An app with no 32-bit
  library to run is refused.
- A bundle's expansion files are copied whatever their names are, as long as they end in `.obb` and are of letters,
  digits, spaces and `.`, `-`, `_`: until now the packed app took only the names a store gives them, and that came out
  after it was installed. Any other name is refused before anything is packed.
- `install` begins the copy of an expansion file again when nothing of it has gone for 30 seconds. Now and then one through
  adb stands still, and the install waited for it without an end.
- An expansion file takes the place of the one on the phone only once all of it is there: an `install` that is stopped
  or loses the connection leaves the app with the file it had, and the interface says so. Only where the phone has no
  room for both does the old one go first. Where it has none even then, `install` says how many MB are missing before it
  changes anything.
- A device that adb lists but that does not answer, such as a phone that left the Wi-Fi, no longer holds up `devices` and
  every other command: it is `not answering` after 5 seconds, with what to do about it, and the others are listed.
  `-s` asks no other device. <kbd>ctrl</kbd>+<kbd>c</kbd> while devices are asked ends the command as stopped, with
  status 130, where it listed every device as offline.
- `set` removes a device property (`adb shell setprop debug.arm32on64.KEY`) that goes over the value it saves, one for
  every app too, and names it in its result. It failed after saving the value, with a command to remove the property that
  no shell passed on whole. The docs have one that works.
- Packing an app that has `arm64-v8a` code alone says that the app runs as it is and how to install it, as for one that
  has 32-bit code too. An app with code for other CPUs only, such as x86, is said to run on no phone, packed or not.
- On a phone with several users, `list` shows the packed apps of the user who is at it, and the other commands go by the
  same: an app only another user has was listed as one that stops when it starts.
- `pack` says so when an expansion file beside the APK stays in another folder than the packed app, and `pack`, `install`
  and `inspect` name the files of a bundle that are not carried, such as those for `Android/data` (`not_carried` in JSON).
- Packing a bundle leaves a file named like the output with `.part` at its end alone, and two packs of one bundle at once
  both end well.
- The signing key is made when the first app is signed, no longer for a file that is then refused.
- A mistyped command after `key`, such as `key exprot`, is a wrong command line with exit status 2. It printed the help
  and ended with 0, as if the key had been exported. The same goes for `completion` and `help`.
- `version` takes `--json`, as the docs say of every command that prints a result, and a wrong command line answers in
  JSON wherever its `--json` is: `list --bad --json` printed nothing on standard output.
- `install` says what to do when another app on the phone is in the way, with its name: one with the same permission or
  the same content provider, or one that shares its data with the new app. It passed on Android's codes.
- A graphics buffer that cannot be mapped because the app has no memory addresses left stays usable: the app's other way
  to fill it works.
- `mkfifo` and `mknod` work in an app's own folders.
- The session log names a call the runtime does not know once, however often the app makes it.
- A native method that a library has under both of its JNI names runs the one that Android takes, the short one.
- The garbage collector that stops all of an app's threads, as Unity's does, no longer waits for one that is waiting
  itself: for the GPU in `glReadPixels`, `glMapBufferRange` or a query's result, for a window's next buffer, or for the
  audio service in a player's `SetPlayState`.
- The interface's messages leave the names of files, packages, devices and settings as they are written, also at the
  start of a sentence.
- A path that is too long for its place in the interface is cut between folders, with the start and the file's name
  kept whole.
- The interface no longer lets an app go to a device that cannot take it, such as one with an older Android than the
  app needs: the device is listed with the reason. Until now that came out after the last page.
- The interface lists devices as soon as adb names them, and each says what it is when it answers: a phone that does
  not answer holds up nothing but its own row. The first one that can be used is selected, and reading them again
  keeps what is known on the screen.
- The interface and `inspect` say the same of an app file, and an app that cannot be packed, such as one for x86
  alone, ends on its page with the reason and leads to another file. It was announced as one that packing makes run,
  and failed three pages later.
- Applying a setting in the interface that a device property went over no longer ends in "Could not apply the
  settings" with the change still waiting: it is applied, and a box names the property that was removed.
- On a window of 60 columns the interface no longer cuts the words of the signing key's page and the name of the
  longest step.
- The interface sets a setting back to its default in an app that was packed with another value. It said that it had
  applied it, and the app kept the packed value.
- What packing for an x86_64 emulator makes is said in full beside the interface's list of devices, where its end
  was cut.
- An app's atomic instructions notice a write of another thread also when that write puts the old value back. With
  `accuracy=fast`, the default, it went unseen, and an app that keeps a list without locks that way could lose entries
  of it or use one twice. Where several threads change one address all the time, each change takes about twice as long
  for that.
- On an x86_64 emulator, a thread takes signals, and runs code that another thread replaced, also while it is in a loop
  made of jumps through registers or a table alone, as an interpreter's may be; it stayed in its loop.
- 32-bit code that calls Java classes which an app loads and drops again, as plugins and ad libraries are, no longer
  crashes or passes the wrong arguments when Android gives a new class's method the ID of one that has gone.
- Reading or writing a file no longer fails now and then with "Interrupted system call" in an app that handles signals.
- An app with a handler of its own for SIGBUS, as databases have for a mapped file that another part of the app cuts
  short, has it called; the app ended there.

## [0.1.0] - 2026-12-15

The first release: arm32on64 packs an Android app that only has 32-bit ARM code with a runtime that runs that code on
64-bit-only phones, signs it and installs it, and the packed app stays one app for every phone.

### Added

- `pack` writes a packed copy of an `.apk`, or of a bundle of split APKs (`.apks`, `.xapk`, `.apkm`) as an `.apks`; the
  runtime goes beside the app's own 32-bit libraries, so a phone that runs 32-bit code keeps running those. Apps that
  start in native code through Android's NativeActivity are packed too.
  `pack --dry-run` says what packing would change and writes nothing.
- `install` packs for the device at hand and installs, with the app's expansion files; an update keeps the app's data. An
  app made before Android 6 is given its storage access along with a new install. When Google Play Protect asks about
  the app on the phone, it says so and waits for the answer.
- A packed app installs on Android 7.0 and later: packing raises a lower minimum SDK, and a target SDK below 24, to 24.
- `inspect` says what an app file is and whether it needs packing, without changing it.
- `devices`, `list`, `start` and `report`: the devices adb sees, the packed apps on one with the settings each runs with,
  an app started as from its icon, and a zip of an app's logs and performance numbers for a bug report.
- Settings for the runtime (frame rate, pacing, a Unity game's own frame cap, accuracy, an on-screen display, statistics
  and tracing): written into the app with `--set` when packing, or changed on a device with `set`, which keeps them in
  the app's own data until it is uninstalled. `raisetarget` decides, when packing, whether a low target SDK is raised.
- One signing key per computer, made on first use; `key export` and `key import` move it, so that updates from another
  computer install over the app.
- Run without a command in a terminal, `arm32on64` opens an interface for the same tasks.
- Archives for Linux, macOS and Windows on x64 and arm64, each one executable with the runtime built in, and an
  installer script for each system.

[Unreleased]: https://github.com/kanggu12/arm32on64/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/kanggu12/arm32on64/releases/tag/v0.4.0
[0.3.0]: https://github.com/kanggu12/arm32on64/releases/tag/v0.3.0
[0.2.1]: https://github.com/kanggu12/arm32on64/releases/tag/v0.2.1
[0.2.0]: https://github.com/kanggu12/arm32on64/releases/tag/v0.2.0
[0.1.0]: https://github.com/kanggu12/arm32on64/releases/tag/v0.1.0
