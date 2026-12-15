<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img alt="arm32on64" src="docs/assets/logo-light.svg" width="480">
  </picture>
</p>

<p align="center">
  <b>Run 32-bit Android apps on phones that only run 64-bit code.</b><br>
  Packed on your computer, installed and opened like any other app.
</p>

<p align="center">
  <a href="https://github.com/kanggu12/arm32on64/releases"><img alt="release v0.1.0" src="docs/assets/badges/release.svg"></a>
  <a href="LICENSE"><img alt="license: MIT" src="docs/assets/badges/license.svg"></a>
  <img alt="runs on Linux, macOS and Windows" src="docs/assets/badges/runs-on.svg">
  <img alt="packs for arm64-v8a" src="docs/assets/badges/android.svg">
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> |
  <a href="#what-it-does">What it does</a> |
  <a href="#how-it-works">How it works</a> |
  <a href="#documentation">Documentation</a> |
  <a href="#contributing">Contributing</a>
</p>

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/demo-dark.gif">
    <img alt="arm32on64's interface packing a test app for a device that only runs 64-bit code, from start to end: the device and what it runs, the file picked from a folder, the app found to be 32-bit only and what packing will change, the device to install on, the settings with the performance HUD turned on, the bars of packing and installing, the list of what changed, the app started, and the device again with the packed app in its list." src="docs/assets/demo-light.gif">
  </picture>
</p>

Many new phones have dropped 32-bit support, and with it every app whose native code was only ever built for 32-bit ARM:
Android refuses to install it. arm32on64 repacks such an app with a 64-bit runtime that translates its ARM code as it
runs. The packed app keeps its name, icon and package, runs in its own process, and needs no root and no helper app.

## Quick start

On Linux:

```sh
# 1. Install the command (to ~/.local/bin; it says how to add that to PATH where needed)
curl -fsSL https://github.com/kanggu12/arm32on64/releases/download/v0.1.0/arm32on64-0.1.0-linux-installer.sh \
  | sh

# 2. Connect the phone with USB debugging on, and see that it is listed
arm32on64 devices

# 3. Pack the app and install it on the phone
arm32on64 install game.apk
```

On macOS, step 1 is:

```sh
curl -fsSL https://github.com/kanggu12/arm32on64/releases/download/v0.1.0/arm32on64-0.1.0-macos-installer.sh \
  | sh
```

And on Windows, in PowerShell:

```powershell
iex (irm https://github.com/kanggu12/arm32on64/releases/download/v0.1.0/arm32on64-0.1.0-windows-installer.ps1)
```

It talks to the phone through Android's `adb`, and says how to get it when there is none. `arm32on64` alone opens the
interface, which goes through the same steps page by page. [Setup](docs/setup.md) covers USB debugging, wireless
debugging and other ways to install.

## What it does

- **Packs APKs and bundles.** It reads `.apk`, `.apks`, `.xapk` and `.apkm` files and leaves them as they are; the
  packed app is a new file.
- **Installs in one step.** `install` packs for the connected phone, installs every split and copies the expansion
  files (OBB) to where the app looks for them. Packing a newer version updates the app and keeps its data.
- **One packed app for every phone.** A phone that still runs 32-bit code loads the app's own libraries, without the
  runtime.
- **Paces frames.** Each frame stays on screen for a whole number of display refreshes, and the window asks the
  display for the app's rate. A Unity game's own frame cap can be raised to follow the display.
- **Changes settings without repacking.** `arm32on64 set com.example.game hud=on` applies from the app's next start
  and lasts through updates.
- **Shows how an app runs.** The performance HUD draws the frame rate, the frame times and the CPU use over the app,
  and `arm32on64 report` collects the runtime's logs into a zip to attach to an issue.
- **Signs with your own key.** The first pack makes it; `key export` and `key import` take it to another computer.
- **Works in scripts.** Everything the interface does is also a command, with `--json` for what it found.

## How it works

Packing adds a 64-bit library folder beside the app's 32-bit one. In it, under the name of each of the app's
libraries, sits a small proxy that starts the runtime; the app's Java code stays as it is and loads what it always
loaded.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
    <img alt="Inside a packed app on a 64-bit-only phone, one process. The app's Java code runs on the phone's ART. Beside it is the 32-bit side, in a 4 GB block of memory: the app's libraries, the linker and C library of Android 6.0, and stand-ins for the phone's system libraries. That side rides on the runtime, libarm32.so: a JNI bridge for calls between Java and the libraries, Dynarmic, which translates their ARM code as it runs, the system calls, signals and threads of 32-bit Linux, and bridges to graphics, sound and input. Under the runtime is the phone." src="docs/assets/architecture-light.svg">
  </picture>
</p>

The runtime gives the app's libraries the 32-bit Android 6.0 they were built for, linker and C library included.
[Dynarmic](https://github.com/azahar-emu/dynarmic) translates their ARM, Thumb and NEON code to the phone's arm64, and
bridges pass their calls on to the phone: Java, OpenGL ES, sound, input, sensors and the kernel.
[How it works](docs/how-it-works.md) follows an app from the file to the first frame.

## What it runs on

- **Computer**: Linux, macOS or Windows, on x64 or arm64, with adb 1.0.39 or later.
- **Phone**: 64-bit ARM with Android 7.0 or later.
- **Apps**: native code for 32-bit ARM, ARMv7 with NEON or ARMv6, drawing with OpenGL ES 1, 2 or 3.

[Compatibility](docs/compatibility.md) has the kinds of apps and the system libraries covered, and what is not yet.

## Documentation

| Guide | What it covers |
|:---|:---|
| [Setup](docs/setup.md) | installing, adb, connecting a phone, the signing key, uninstalling |
| [Commands](docs/commands.md) | every command and flag, the interface's keys, using it from scripts |
| [Settings](docs/settings.md) | what each setting does, and which one wins |
| [How it works](docs/how-it-works.md) | what packing changes in an app, and what happens when it runs |
| [Compatibility](docs/compatibility.md) | phones, kinds of apps and the system libraries the runtime covers |
| [Troubleshooting](docs/troubleshooting.md) | by symptom: devices, packing, installing, running |
| [Internals](docs/internals.md) | the code, for changing it |

## Contributing

An app that fails once packed, a phone or Android version you tried, a missing system call: each is worth an
[issue](https://github.com/kanggu12/arm32on64/issues), and the zip from `arm32on64 report` holds most of what it takes
to find the cause. [CONTRIBUTING.md](.github/CONTRIBUTING.md) says how to build, test and change it; changes are in
[CHANGELOG.md](CHANGELOG.md), and security problems go to [SECURITY.md](.github/SECURITY.md).

## License

MIT ([LICENSE](LICENSE)). Dynarmic, the Android 6.0 libraries and everything else a release carries are listed with
their licenses in [THIRD_PARTY_NOTICES.md](docs/THIRD_PARTY_NOTICES.md).

Android is a trademark of Google LLC. arm32on64 is not affiliated with or endorsed by Google.
