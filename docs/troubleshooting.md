# Troubleshooting

Messages say what happened and what to do next; this page has the longer story, by where it stops.

- [The phone is not listed](#the-phone-is-not-listed)
- [The app is not packed](#the-app-is-not-packed)
- [The app is not installed](#the-app-is-not-installed)
- [The app does not move to the new phone](#the-app-does-not-move-to-the-new-phone)
- [The app does not start, or stops](#the-app-does-not-start-or-stops)
- [The app closes at once, and the report has no runtime log](#the-app-closes-at-once-and-the-report-has-no-runtime-log)
- [Motion is uneven, or the frame rate is low](#motion-is-uneven-or-the-frame-rate-is-low)
- [Textures are black or missing](#textures-are-black-or-missing)
- [The settings shortcut is not on the icon](#the-settings-shortcut-is-not-on-the-icon)
- [A setting does not apply](#a-setting-does-not-apply)
- [The controller presses nothing](#the-controller-presses-nothing)
- [Sign-in or purchases fail](#sign-in-or-purchases-fail)
- [The report is empty](#the-report-is-empty)
- [Opening an issue](#opening-an-issue)

## The phone is not listed

`arm32on64 devices` shows every device adb sees, with its state.

- **"adb was not found"**: [install it](setup.md#adb), or point `ARM32ON64_ADB` at the one you have.
- **"no devices"**: the cable carries no data, or USB debugging is off ([turn it on](setup.md#connect-a-phone)). Some
  phones also ask what the USB connection is for: choose file transfer.
- **`unauthorized`**: unlock the phone and allow this computer in the prompt it shows.
- **`no permissions`** (Linux): the system keeps the phone from your user. Installing `adb` from the distribution's
  packages usually brings the rule for it; [Android's page](https://developer.android.com/studio/run/device) has the
  rest. Then plug the phone in again.
- **`offline`**: plug the phone in again. Over Wi-Fi, run `adb connect ADDRESS` again.
- **`not answering`**: adb still has the phone, but it said nothing for 5 seconds: it left the Wi-Fi, or it hangs. Wake
  it, then run `adb connect ADDRESS` again, or plug it in again.
- **"adb 1.0.N is too old"**: another, older adb comes first. The message names it; `ARM32ON64_ADB` picks a newer one.
- **"ADB_SERVER_SOCKET names adb's server at HOST:PORT, which ..."**: adb's server is to be on another computer, or on
  the one a container runs on, and is not reached there:

  | It says | What it means |
  |:---:|:---|
  | refuses the connection | no server listens at that port for other computers: start one there, or start it with `adb -a start-server`, which listens on every network, where anyone can then use the phone over adb |
  | does not answer within 5 seconds | a firewall drops the connection on the way |
  | has a name that no address was found for | the name is unknown here; in a container on Linux, `host.docker.internal` needs `--add-host host.docker.internal:host-gateway` |

## The app is not packed

- **"already has arm64-v8a code and needs no packing"** or **"has no native code"**: the app runs on new phones as it
  is. `arm32on64 install FILE --as-is` installs it.
- **"which is newer than this one"**: a newer arm32on64 packed the file. Update this one, or install the file with
  `arm32on64 install FILE --as-is`.
- **"was packed already, and the runtime is missing from it"**: the file was changed after it was packed. Pack the
  original app.
- **"has no ARM code"**: the app has native code for other CPUs only, such as an emulator's, and phones do not run it.
- **"has no 32-bit code to run"**: what lies in the app's 32-bit library folder is data under library names, not code.
- **"starts in a native function of its own"**: the app does not start the way the runtime can
  ([which apps](compatibility.md#apps)).
- **"is one part of an app that comes as several APKs"** or **"was made as the base of an app in several APKs"**: the
  app was split for one kind of phone, and the file is one of the pieces. Give them all as one `.apks`, `.xapk` or
  `.apkm` file.
- **"is cut short or damaged"** or **"is not an app file"**: the download is not whole, or not an app.
  `arm32on64 inspect` reads a good one.
- **"which no app does: the file is damaged, or made to fill the disk"**: an APK inside the bundle would unpack to far
  more than its compressed size, as no real app does. Nothing was unpacked. Get the app from another source.
- **"which no app's do: the file is damaged, or made to fill the memory"**: its manifests, or the strings in one, come
  to far more than any app's. Nothing more was read. Get the app from another source.

## The app is not installed

- **"signed with another key"**: the app is on the phone already, from its publisher or packed with another key. Android
  updates an app only with the same key, so uninstall it first, and its data goes with it. When it was packed on another
  computer, [bring that key over](setup.md#the-signing-key) instead, and the data stays.
- **"has a permission of the same name and another key"**, **"shares its data with an app that is on the device with
  another key"**: another app of the same publisher is on the phone, and Android lets the two work together only under
  one key. Packing gives an app your key, so uninstall the other one, then pack and install both. Its data goes with it.
- **"has a content provider of the same name"**: an app on the phone, often another edition of the same one, has a name
  that Android gives to one app only. Uninstall that app first.
- **"has a content provider named PACKAGE.arm32on64"**: another app took the name of the packed app's own provider, which
  any app may take first. Uninstall the app it names first.
- **"Google Play Protect asks about the app on the device"**, and the install waits: on the phone, choose
  <kbd>More details</kbd>, then <kbd>Install anyway</kbd>. Play Protect asks about apps built for an older Android, as
  a packed app is ([why](settings.md#target-sdk)), once for each app.
- **"did not let the app in"**: <kbd>OK</kbd> was chosen at Google Play Protect's question. Install again, and
  choose <kbd>Install anyway</kbd>.
- **"a newer version of the app is installed"**: uninstall it first, or pack a newer version.
- **"was packed from an app signed by"**: the app on the phone was packed from one publisher's app, and the file is
  another's, or not signed, or changed after it was signed. A copy changed by someone else would get the app's data.
  Get the app from where the one on the phone came from. `--other-publisher` installs it all the same, when you know
  where it comes from, such as a new key of the same publisher.
- **"it may be another publisher's app"**: the file cannot say whose app it was packed from, as one packed with another
  key or by arm32on64 0.4.0 or earlier cannot. Install the original app file instead, which says it; or, for a file you
  packed yourself from the same app, `--other-publisher`. After **"was uninstalled with its data kept"** nothing on the
  phone says whose app it was: when the file is the one you had, `--other-publisher` gives it that data again.
- **"the device refused the install"**: some phones have their own switch, **Install via USB** or a similar name, in
  the developer options.
- **"target SDK is too low for this Android"**: the app was packed with `raisetarget=off`. Pack it
  [without](settings.md#target-sdk).
- **"is a 32-bit device"**: it runs the original app. Install that.
- **"every phone before Android 7 runs 32-bit apps itself"**: the phone has Android 6 or older, which a packed app
  does not install on. Install the original app, or `arm32on64 install --as-is FILE`.
- **"out of storage"**: the phone is full. Free as many MB as it says, then install again. A packed app needs room for
  itself and the libraries Android unpacks from it, an update for the old app beside it while it installs, and Android
  keeps the last 5% of the phone, at most 500 MB, free for itself.
- **"has no room for the app's expansion files"**: free as many MB on the phone as it says, then install again. An app
  that had such files keeps them until then.
- **"no space is left in"** a folder: the computer's disk is full. `install` packs the app in the temporary folder, and
  `TMPDIR` (`TMP` on Windows) can name another. `pack` writes beside the input, or where `-o` says.
- **"the connection to the device was lost"**: the cable came loose, or the phone left the network. Connect it and
  install again: an app that was already on the phone keeps its data.

## The app does not move to the new phone

- **"the phone gave no backup"**: nobody tapped <kbd>Back up my data</kbd> on the old phone within a minute, or the
  other button was tapped. Unlock the phone, keep its screen on, and run the command again.
- **"the backup came with another password"**: the page on the old phone takes a password of its own. Leave it empty, or
  type `1234` where the phone wants one. The field above it is for the **desktop backup password** from the developer
  options, when you set one.
- **"Waiting for the app to be opened"**: Android leaves an app out of backups until it has been opened. Open it on the
  old phone, up to its first screen.
- **"not in it: the data inside the app, which it keeps out of Android's backups"**: the app was made so that Android
  does not back it up, and nothing but the app itself reads its data there. The app comes along without it. Some have a
  sign-in or an export of their own for this.
- **"which the app keeps out of Android's backups"**, **"the app lets Android back up nothing else"**: the same for the
  files and folders it names. Look at the app on the new phone before you clear it from the old one: its saves may be
  among them.
- **"had no way to take data out"**: an older arm32on64 packed the app on this phone. `arm32on64 refresh PACKAGE` gives
  it the way, and keeps its data.
- **"has data of its own on"** the new phone: the app was used there already, or its folder is still there from before.
  `--replace` puts the old phone's data in its place.
- **"cannot say whether it has data there"**: an older arm32on64 packed the app on the new phone. Open it there and look;
  `--replace` goes on.
- **"an app's data goes in from Android 9 on"**: the new phone has an older Android, and runs the original app.
- **"has no room for the app's data"**, **"the device has no room left"**: free some room on the new phone, then run it
  again. The app has the data it had.
- **"the connection to the device was lost while"** the data or a folder was copied: the cable came loose, or the phone
  left the network. The app has the data it had. Connect the phone and run it again, which also clears away what was
  copied: a phone that was not back within half a minute keeps the copy of the app's folder in the hidden folder that
  the message names until then.
- **"stayed in the backup, as it is not the app's own by its name"**: the backup has a folder of the shared storage that
  is not named after the app. If you took it along with `--folder` yourself, the command the note gives puts it in
  place too, `arm32on64 restore FILE --folder NAME --no-app --replace -s SERIAL`. A backup from someone else has no
  business there. The note leaves out a name that a shell could read as more than a name; give it in quotes yourself.
- **"shared storage was away"**: the part of Android behind the phone's shared storage ended again and again while a
  folder was copied. The app has the data it had: run it again.
- **"is a folder in the backup and a file on"** the new phone, or the other way round: rename the one on the new phone
  with a file manager, then run it again. Nothing was changed yet.
- **The app starts like new** although its data came along: it keeps its saves in a folder of another name in the shared
  storage. Look for it on the old phone with a file manager, and name it: `--folder NAME`.

## The app does not start, or stops

1. Run it with exact CPU math. If that helps, say so in an [issue](#opening-an-issue):

   ```sh
   arm32on64 set com.example.game accuracy=exact
   arm32on64 start com.example.game
   ```

   If it does not help, set it back, as `exact` [costs an app much of its speed](settings.md#cpu-accuracy):

   ```sh
   arm32on64 set com.example.game accuracy=
   ```

2. Look at what the runtime wrote: `arm32on64 report com.example.game`, then `logs/session-*.log` in the zip. An app
   that "stopped right after it started", or that `list` calls "not read: it stops when it starts", may have ended
   before that log began; then `logcat.txt` has what Android said as it crashed, and the app's own warnings and errors,
   such as a game's reason for stopping. These lines name the usual causes:

   | In the log | What it means |
   |:---:|:---|
   | `cannot load the 32-bit libgame.so: library "libvulkan.so" not found` | the app links Vulkan, and its [`vulkan` setting](settings.md#vulkan) does not give it: `off`, or `auto` for a library that packing did not see. Set it to `on` (or `auto` where it was `off`); an app packed by an older version gets Vulkan with `refresh` |
   | `arm32: vulkan: the app asked for the device extension ..., which the bridge does not offer` | the app wants a Vulkan extension the runtime does not carry yet: the report in an issue says which |
   | `cannot load the 32-bit libgame.so: cannot locate symbol ...` | it uses a system function that Android never offered to apps, or that came after Android 11 |
   | `the app calls ACameraManager_create, which has nothing behind it here` | it uses a part of Android that is [not covered yet](compatibility.md#not-covered-yet), or, for a media function (`AMedia...`, `AImage...`), one that came after the phone's Android version ([video and sound](compatibility.md#video-and-sound)); the app goes on without it |
   | `opensl: interface ... is not supported` | it asks for a sound effect or for recording, which are [not covered yet](compatibility.md#not-covered-yet); the app goes on without it |
   | `unhandled system call`, `jni: function ... is not supported` | the runtime lacks that call |
   | `fork/exec is not supported`, `clone without ... is not supported` | it starts another program, which is [not covered](compatibility.md#not-covered-yet) |
   | `gl: ... is not available on this device` | the phone's GPU driver lacks that function |
   | `guest killed by signal` | the app's own code crashed; the lines before it say where |

3. An app made before Android 6 may close by itself when it has no storage access. `install` gives it over adb, and
   then says "storage access given"; a packed file installed in another way starts without. Some phones keep that from
   adb: ColorOS, for one, refuses `pm grant` and `appops set` to it. There, as for a file installed another way, allow
   it in the phone's Settings, under the app's permissions, and start the app again.
4. An app that checks its own signature closes by itself, often with a message of its own:
   [signatures](compatibility.md#signatures).
5. An app that hangs: `arm32on64 set com.example.game stats=on`, start it again, let it hang for half a minute, and
   take the report. Its log then says where every thread stands.

## The app closes at once, and the report has no runtime log

Then the runtime may not have started at all. Each library of a packed app in its library folder is a stand-in that
starts the runtime; an app that copies its libraries and loads the copies by their path, as some apps made with old
toolchains do, never loads one by itself, and Android cannot run the 32-bit copies in a 64-bit app. The app says so
itself, as its first screen goes:

- `summary.txt` says `runtime: it did not start in this app`.
- `logs/no-runtime.txt` lists the files of 32-bit ARM code the app keeps in its data folder, with their size and whether
  one of its packed libraries has that name, and what its library folder holds.
- `logcat.txt` holds the app's own lines too, where it may say which library it could not load.

Where the note finds copies of packed libraries, the app's next start sends their loads to the runtime, and the app runs:
start it once more. An app made with Apportable (`inspect` says `engine: apportable`) has its loads sent there from its
first start. When the app still closes, or the note says that loads went to the runtime and none came, send the whole
zip in an [issue](#opening-an-issue). An app packed by an older version does neither: `arm32on64 refresh PACKAGE` gives
it this version, with its data kept.

## Motion is uneven, or the frame rate is low

Turn the performance HUD on and watch where it goes wrong: `arm32on64 set com.example.game hud=on`.

- **Steady 30 or 60 on a faster display**: the app limits itself. In a Unity game built with IL2CPP, `unityfps=auto`
  [raises the limit](settings.md#unity-games).
- **60, in an app that could do more**: frames are paced to 60 unless you say otherwise. Set `framerate=120`, or the
  display's rate.
- **The rate drops after a few minutes**: the phone is hot, and its CPU slows down. A lower `framerate` keeps it
  cooler and even, and `scale=auto` gives the GPU less to draw while it lasts.
- **Slow in scenes with much to draw, with the CPU use well under 100%**: the GPU may hold the app up. `scale=67` gives it
  less than half the pixels to draw, and `scale=auto` fewer only while it is late ([render scale](settings.md#picture)).
- **Slow right after the start, or in a new scene**: code is translated the first time it runs. From the second start
  on, the [code cache](settings.md#code-cache) has most of it ready. A start after an update of the app, of Android or
  of arm32on64, or with other CPU settings, translates anew, and so does every start on an x86-64 emulator.
- **Wrong speed or timing**: try `pacing=off`, which leaves the app's own timing alone.

## Textures are black or missing

A game made for older GPUs may keep its textures in PVRTC, ATC or S3TC, which the runtime
[decodes](compatibility.md#compressed-textures) where the phone's GPU does not take them. The session log names each
format it decoded once, as `gl: decoded PVRTC 4bpp RGBA textures the GPU does not take to 8-bit RGBA`. Without such a
line, and with the textures still wrong, the game uses a format that is not decoded, such as PVRTC 2 or an sRGB one:
say so in an [issue](#opening-an-issue), with the report.

## The settings shortcut is not on the icon

- **Android 7.0** has no shortcuts of an app's own. `arm32on64 set` and the interface change the settings, or
  `adb shell am start -n PACKAGE/arm32on64.Panel` opens the panel from a computer.
- **The app's own shortcuts fill the long-press menu**: the settings shortcut comes only where there is room after
  them. The same command opens the panel.
- **The app replaced its shortcuts** since it started: the settings shortcut comes back at its next start.
- **arm32on64 0.3.0 or older packed the app**: `arm32on64 refresh PACKAGE` gives it the panel.
- **The phone runs the app's 32-bit code itself**: no setting applies there, and the app has no shortcut.

## A setting does not apply

- The app reads its settings when it starts. Close it, swiping it off the recent apps too, and open it again.
- `arm32on64 list` shows what it runs with. A value set with `adb shell setprop` goes over the others
  ([which value wins](settings.md#which-value-wins)): `arm32on64 set` removes it.
- **"has no setting"** and its name: an older arm32on64 packed the app, before there was that setting.
  `arm32on64 refresh PACKAGE` gives it this version's runtime, with its data kept.
- **"settings change nothing there"**: the phone runs the app's 32-bit code itself,
  [without the runtime](compatibility.md#phones).

## The controller presses nothing

- A mapping has a layout for a window wider than tall and one for the rest: the game, as it stands now, takes the one of
  its shape. `arm32on64 controls PACKAGE` lists both.
- **"has no controller mapping"** with `refresh`: an older arm32on64 packed the app, before there were mappings.
  `arm32on64 refresh PACKAGE` gives it this version's runtime and bootstrap, with its data kept.
- **"changes nothing there"**: the phone runs the app's 32-bit code itself,
  [without the runtime](compatibility.md#phones).
- The left stick is read on `AXIS_X` and `AXIS_Y`, the right one on `AXIS_Z` and `AXIS_RZ`, as Android reports a
  standard controller. A controller that reports them elsewhere moves no stick; its buttons still press.
- The [session log](settings.md#logs) says how many places the runtime read at the game's start, and why it took
  none from a file that is wrong.

## Sign-in or purchases fail

The packed app has your signature, and services that go by its publisher's do not know it:
[signatures](compatibility.md#signatures).

## The report is empty

The zip holds logs once the packed app has started at least once. On a phone that runs 32-bit code there are none, and
`summary.txt` says why: "by the device itself, without the runtime".

## Opening an issue

Open an [issue](https://github.com/kanggu12/arm32on64/issues) with the zip from `arm32on64 report PACKAGE`, the phone
and its Android version, and the app's name and version. Set `stats=on` before the run when it is slow or hangs, and
`trace=on` when it crashes. The app itself does not belong in an issue.
