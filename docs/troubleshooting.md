# Troubleshooting

Messages say what happened and what to do next; this page has the longer story, by where it stops.

- [The phone is not listed](#the-phone-is-not-listed)
- [The app is not packed](#the-app-is-not-packed)
- [The app is not installed](#the-app-is-not-installed)
- [The app does not start, or stops](#the-app-does-not-start-or-stops)
- [Motion is uneven, or the frame rate is low](#motion-is-uneven-or-the-frame-rate-is-low)
- [A setting does not apply](#a-setting-does-not-apply)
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
- **"is one part of an app that comes as several APKs"** or **"was made as the base of an app in several
  APKs"**: the app was split for one kind of phone, and the file is one of the pieces. Give them all as one `.apks`, `.xapk` or `.apkm` file.
- **"is cut short or damaged"** or **"is not an app file"**: the download is not whole, or not an app.
  `arm32on64 inspect` reads a good one.

## The app is not installed

- **"signed with another key"**: the app is on the phone already, from its publisher or packed with another key. Android
  updates an app only with the same key, so uninstall it first, and its data goes with it. When it was packed on another
  computer, [bring that key over](setup.md#the-signing-key) instead, and the data stays.
- **"has a permission of the same name and another key"**, **"shares its data with an app that is on the device with
  another key"**: another app of the same publisher is on the phone, and Android lets the two work together only under
  one key. Packing gives an app your key, so uninstall the other one, then pack and install both. Its data goes with it.
- **"has a content provider of the same name"**: an app on the phone, often another edition of the same one, has a name
  that Android gives to one app only. Uninstall that app first.
- **"Google Play Protect asks about the app on the device"**, and the install waits: on the phone, choose
  <kbd>More details</kbd>, then <kbd>Install anyway</kbd>. Play Protect asks about apps built for an older Android, as
  a packed app is ([why](settings.md#target-sdk)), once for each app.
- **"did not let the app in"**: <kbd>OK</kbd> was chosen at Google Play Protect's question. Install again, and
  choose <kbd>Install anyway</kbd>.
- **"a newer version of the app is installed"**: uninstall it first, or pack a newer version.
- **"the device refused the install"**: some phones have their own switch, **Install via USB** or a similar name, in
  the developer options.
- **"target SDK is too low for this Android"**: the app was packed with `raisetarget=off`. Pack it
  [without](settings.md#target-sdk).
- **"is a 32-bit device"**: it runs the original app. Install that.
- **"every phone before Android 7 runs 32-bit apps itself"**: the phone has Android 6 or older, which a packed app
  does not install on. Install the original app, or `arm32on64 install --as-is FILE`.
- **"out of storage"**: the phone is full. A packed app needs room for itself and, while installing, for its copy.
- **"has no room for the app's expansion files"**: free as many MB on the phone as it says, then install again. An app
  that had such files keeps them until then.
- **"no space is left in"** a folder: the computer's disk is full. `install` packs the app in the temporary folder, and
  `TMPDIR` (`TMP` on Windows) can name another. `pack` writes beside the input, or where `-o` says.
- **"the connection to the device was lost"**: the cable came loose, or the phone left the network. Connect it and
  install again: an app that was already on the phone keeps its data.

## The app does not start, or stops

1. Run it with exact CPU maths. If that helps, say so in an [issue](#opening-an-issue):

   ```sh
   arm32on64 set com.example.game accuracy=exact
   arm32on64 start com.example.game
   ```

2. Look at what the runtime wrote: `arm32on64 report com.example.game`, then `logs/session-*.log` in the zip. An app
   that "stopped right after it started", or that `list` calls "not read: it stops when it starts", may have ended
   before that log began; then `logcat.txt` has what Android said as it crashed. These lines name the usual causes:

   | In the log | What it means |
   |:---|:---|
   | `cannot load the 32-bit libgame.so: library "libvulkan.so" not found` | the app uses a system library that is [not covered yet](compatibility.md#not-covered-yet) |
   | `cannot load the 32-bit libgame.so: cannot locate symbol ...` | it uses a system function that Android never offered to apps, or that came after Android 11 |
   | `the app calls ACameraManager_create, which has nothing behind it here` | it uses a part of Android that is [not covered yet](compatibility.md#not-covered-yet); the app goes on without it |
   | `opensl: interface ... is not supported` | it asks for a sound effect or for recording, which are [not covered yet](compatibility.md#not-covered-yet); the app goes on without it |
   | `unhandled system call`, `jni: function ... is not supported` | the runtime lacks that call |
   | `fork/exec is not supported`, `clone without ... is not supported` | it starts another program, which is [not covered](compatibility.md#not-covered-yet) |
   | `gl: ... is not available on this device` | the phone's GPU driver lacks that function |
   | `guest killed by signal` | the app's own code crashed; the lines before it say where |

3. An app made before Android 6 may close by itself when it has no storage access. `install` gives it, unless the phone
   keeps that from adb, and a packed file installed in another way starts without. Allow it in the phone's settings,
   under the app's permissions, and start the app again.
4. An app that checks its own signature closes by itself, often with a message of its own:
   [signatures](compatibility.md#signatures).
5. An app that hangs: `arm32on64 set com.example.game stats=on`, start it again, let it hang for half a minute, and
   take the report. Its log then says where every thread stands.

## Motion is uneven, or the frame rate is low

Turn the performance HUD on and watch where it goes wrong: `arm32on64 set com.example.game hud=on`.

- **Steady 30 or 60 on a faster display**: the app limits itself. In a Unity game built with IL2CPP, `unityfps=auto`
  [raises the limit](settings.md#unity-games).
- **60, in an app that could do more**: frames are paced to 60 unless you say otherwise. Set `framerate=120`, or the
  display's rate.
- **The rate drops after a few minutes**: the phone is hot, and its CPU slows down. A lower `framerate` keeps it
  cooler and even.
- **Slow right after the start, or in a new scene**: code is translated the first time it runs.
- **Wrong speed or timing**: try `pacing=off`, which leaves the app's own timing alone.

## A setting does not apply

- The app reads its settings when it starts. Close it, swiping it off the recent apps too, and open it again.
- `arm32on64 list` shows what it runs with. A value set with `adb shell setprop` goes over the others
  ([which value wins](settings.md#which-value-wins)): `arm32on64 set` removes it.
- **"settings change nothing there"**: the phone runs the app's 32-bit code itself,
  [without the runtime](compatibility.md#phones).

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
