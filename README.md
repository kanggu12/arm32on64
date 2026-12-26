<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img alt="arm32on64" src="docs/assets/logo-light.svg" width="480">
  </picture>
</p>

<p align="center">
  <b>Run 32-bit Android apps on phones that only run 64-bit code.</b><br>
  Packed on your computer or on the phone itself, installed and opened like any other app.
</p>

<p align="center">
  <a href="https://github.com/kanggu12/arm32on64/releases"><img alt="release v0.9.0" src="docs/assets/badges/release.svg"></a>
  <a href="LICENSE"><img alt="license: MIT" src="docs/assets/badges/license.svg"></a>
  <img alt="runs on Linux and Windows" src="docs/assets/badges/runs-on.svg">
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
    <img alt="arm32on64's interface packing an app for a phone that only runs 64-bit code, from start to end: the phone and the two packed apps on it, the file picked from the Downloads folder, the app found to be 32-bit only and what packing will change, the phone to install on, the settings with the performance HUD turned on, the bars of packing, installing and copying the expansion file, the list of what changed, the app started, and the first page again with the new app in its list." src="docs/assets/demo-light.gif" width="100%">
  </picture>
</p>

## Quick start

**On the phone alone**, without a computer: install
[arm32on64-0.9.0-android.apk](https://github.com/kanggu12/arm32on64/releases/download/v0.9.0/arm32on64-0.9.0-android.apk)
on a phone with Android 12 or later and bring an app in with **Import app**. It packs, signs and installs the app there
([On the phone](docs/phone-app.md)). With a computer:

**1. Install the command.** On Linux:

```sh
curl -fsSL https://github.com/kanggu12/arm32on64/releases/download/v0.9.0/arm32on64-0.9.0-linux-installer.sh \
  | sh
```

On Windows, in PowerShell:

```powershell
iex (irm https://github.com/kanggu12/arm32on64/releases/download/v0.9.0/arm32on64-0.9.0-windows-installer.ps1)
```

On macOS, or to install nothing, Docker runs the [container image](docs/container.md) in its place. It packs so, and
runs the steps below [through the computer's adb](docs/container.md#with-a-phone-through-the-computers-adb):

```sh
docker run --rm -u "$(id -u):$(id -g)" -v "$PWD:/work" -v arm32on64-home:/home/arm32on64 \
  ghcr.io/kanggu12/arm32on64 pack game.apk
```

**2. Connect the phone** with USB debugging on, and see that it is listed:

```sh
arm32on64 devices
```

**3. Pack the app** and install it on the phone, in one step:

```sh
arm32on64 install game.apk
```

Then open it on the phone like any other app. If it still runs on an old phone, bring it over from there with its saves
instead, with both phones connected:

```sh
arm32on64 scan                     # what is on the old phone
arm32on64 move com.example.game
```

`arm32on64` alone opens the interface above, which goes through the same steps page by page. Both talk to the phone
through Android's `adb`, and say how to get it when there is none. [Setup](docs/setup.md) covers USB debugging, wireless
debugging and other ways to install.

## What it does

Many new phones have dropped 32-bit support, and with it every app whose native code was only ever built for 32-bit ARM:
Android refuses to install it. arm32on64 repacks such an app with a 64-bit runtime that translates its ARM code as it
runs. The packed app keeps its name, icon and package, runs in its own process, and needs no root and no helper app.

**Packing**

- **APKs and bundles.** It reads `.apk`, `.apks`, `.xapk` and `.apkm` files and leaves them as they are: the packed app
  is a new file. `install` also copies the expansion files (OBB) to where the app looks for them.
- **One packed app for every phone.** A phone that still runs 32-bit code loads the app's own libraries, without the
  runtime.
- **Your own signing key.** The first pack makes it. A newer version packed with the same key updates the app and keeps
  its data.
- **On the phone itself.** arm32on64's app for Android 12 and later packs with the same code as the computer's command,
  installs through Android's installer, and opens the settings and reports of the apps its keys signed. Its key moves to
  and from a computer, so both update the same apps ([On the phone](docs/phone-app.md)).

**Moving to a new phone**

- **With your saves.** `move` takes an app from an old phone to a new one, with its data, its expansion files and its
  folder in the shared storage, and packs it on the way. The old phone keeps its copy.
- **Backups.** `backup` saves an app and its data into one file, and `restore` puts it on a phone with Android 9 or
  later, as often as you like.
- **New versions.** `refresh` gives every packed app on a phone the runtime of a newer arm32on64, without the app files
  and with the data kept.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/move-dark.svg">
    <img alt="An app and its saves on their way from an old phone to a new one, as four lanes that go through one backup file. The app's APKs go into the file's app folder as they are, and are packed on the way out to the new phone, where the app runs in the runtime. Its saves go into data, after the old phone has asked once, and are in place on the new phone before the app starts. Its expansion files go into obb and its folders in the shared storage into storage, and lie on the new phone where they lay on the old one. Under the lanes, the commands: arm32on64 backup takes everything from the old phone into the file, arm32on64 restore from the file to the new phone, and arm32on64 move goes all the way." src="docs/assets/move-light.svg" width="100%">
  </picture>
</p>

**Running**

- **Even frames.** Each frame stays on screen for the same number of display refreshes, and the window asks the display
  for the app's rate. A Unity game's own frame cap can be raised to follow the display.
- **A picture of your choosing.** Draw the app at 50 to 200% of the screen's size, or let the size follow the GPU; enlarge
  it with FSR 1 or NVIDIA Image Scaling, smooth its edges with SMAA or FXAA, and set its colors.
- **Sooner from the second start.** The code the runtime translated is kept in the app's cache folder, and the next
  start takes it in place of translating it again.
- **Textures of older GPUs.** Games that keep their textures in PVRTC, ATC or S3TC show them on phones whose GPU does not
  take those formats.
- **Libraries loaded by path.** When an app copies its 32-bit libraries and loads the copies by path, those loads go
  through the runtime too: from the first start for apps made with Apportable, from the second for others. Where the
  runtime does not start at all, the app says so in its report
  ([what to do](docs/troubleshooting.md#the-app-closes-at-once-and-the-report-has-no-runtime-log)).
- **Vulkan where an app needs it.** An app that cannot start without Vulkan draws with the phone's own, Vulkan 1.0 to
  1.3; [`vulkan=on`](docs/settings.md#vulkan) offers it to any app, which then gives up the picture settings, the HUD
  and pacing, as they work on OpenGL ES alone.
- **Settings without repacking.** `arm32on64 set com.example.game hud=on` applies from the app's next start and lasts
  through updates.
- **Settings on the phone.** A long press on the app's icon (Android 7.1 and later) shows **arm32on64 settings**, which
  opens its settings over the running game, with the words of the interface, in English or Korean.
- **A game controller for touch games.** The buttons and sticks of a Bluetooth or USB controller press the buttons a
  game has on its screen, several at once, where its settings on the phone place them. `arm32on64 controls` takes the
  places to another phone ([how](docs/controller.md)).
- **A look inside.** The performance HUD draws the frame rate, the frame times and the CPU use over the app, and
  `arm32on64 report` collects the runtime's logs into a zip to attach to an issue.

<p align="center">
  <img alt="A phone held sideways, running a packed app: the arm32on64 logo in 3D, its blue tile rising from the seat in the gray slab. At the top left is the performance HUD: 60 FPS, 16.7 ms a frame, a graph of the frame times and the CPU use." src="docs/assets/running.png" width="640">
  <br>
  <i>A 32-bit test app of this repository, packed, on an Android 15 emulator that has no 32-bit support. The box at the
  top left is the performance HUD, which <code>--set hud=on</code> turns on.</i>
</p>

Everything the interface does is also a command, with `--json` for scripts. `arm32on64 update` brings arm32on64 itself
to the newest release.

## How it works

Packing adds a 64-bit library folder beside the app's 32-bit one. In it, under the name of each of the app's
libraries, sits a small proxy that starts the runtime; the app's Java code stays as it is and loads what it always
loaded. Beside that code, the bootstrap runs first: it keeps the settings, has the settings panel, and puts restored data
in place.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
    <img alt="Inside a packed app on a phone that only runs 64-bit code, drawn as three shapes set into one another. The outermost is the phone: on its shoulder the app's Java code, kept as it was, and the bootstrap that packing added, with the settings, the settings panel on the phone and restored data, both run on the phone's own ART; along its foot are the CPU, the Linux kernel and the system libraries. Seated in it is the runtime, libarm32.so, and seated in the runtime the app's 32-bit side, 4 GB of memory of its own. Three things pass from that side through the runtime to the phone. The app's own library, libgame.so, has the instruction vadd.f32 s0, s1, s2; Dynarmic translates it, keeps the translation in the app's code_cache folder for the next start, and the CPU runs fadd s0, s1, s2. The C library of Android 6.0 makes the system call mmap2; the runtime converts it, and the kernel gets mmap. A stand-in for libGLESv2.so takes the call glDrawArrays; a bridge passes it on to the phone's libGLESv2.so, and decodes PVRTC, ATC and S3TC textures that the phone's GPU does not take. Between the Java code and the 32-bit side the runtime's JNI bridge carries calls both ways." src="docs/assets/architecture-light.svg" width="100%">
  </picture>
</p>

The runtime gives the app's libraries the 32-bit Android 6.0 they were built for, linker and C library included.
[Dynarmic](https://github.com/azahar-emu/dynarmic) translates their ARM, Thumb and NEON code to the phone's arm64, and
bridges pass their calls on to the phone: Java, OpenGL ES, Vulkan, sound, video, input, sensors and the kernel.
[How it works](docs/how-it-works.md) follows an app from the file to the first frame.

## What it runs on

- **Computer**: Linux or Windows, on x64 or arm64, with adb 1.0.39 or later; macOS and the rest through Docker, with
  the [container image](docs/container.md).
- **Phone, packing by itself**: 64-bit ARM with Android 12 or later.
- **Phone**: 64-bit ARM with Android 7.0 or later; Android 9 or later for an app that comes with its data. An old phone
  to move apps from needs Android 4.4 or later.
- **Apps**: native code for 32-bit ARM, ARMv7 with NEON or ARMv6, drawing with OpenGL ES 1, 2 or 3, or with Vulkan
  1.0 to 1.3 where the phone has it.

[Compatibility](docs/compatibility.md) has the kinds of apps and the system libraries covered, and what is not yet.

## Documentation

| Guide | What it covers |
|:---:|:---|
| [Setup](docs/setup.md) | installing on Linux and Windows, adb, connecting a phone, the signing key, uninstalling |
| [Container image](docs/container.md) | arm32on64 with Docker, on macOS and in CI too: packing, a phone through the computer's adb or over Wi-Fi, the key's volume, updating |
| [Commands](docs/commands.md) | every command and flag, the interface's way to each, JSON output and exit codes |
| [On the phone](docs/phone-app.md) | the app that packs and installs on the phone itself, its apps' settings and reports, and the key |
| [Settings](docs/settings.md) | what each setting does, the settings panel on the phone, and which value wins |
| [Game controllers](docs/controller.md) | a controller pressing a game's buttons on the screen, its mapping and the file of it |
| [How it works](docs/how-it-works.md) | what packing changes in an app, how the runtime runs its code, how frames are paced |
| [Compatibility](docs/compatibility.md) | phones and Android versions, kinds of apps, the system libraries covered, video and sound, compressed textures |
| [Troubleshooting](docs/troubleshooting.md) | a phone that is not listed, an app that is not packed, installed or moved, or does not run well |
| [Internals](docs/internals.md) | the packages and source files, the tests, how a release is built |

## Contributing

An app that fails once packed, a phone or Android version you tried, a missing system call: each is worth an
[issue](https://github.com/kanggu12/arm32on64/issues), and the zip from `arm32on64 report` holds most of what it takes
to find the cause. [CONTRIBUTING.md](.github/CONTRIBUTING.md) says how to build, test and change it; changes are in
[CHANGELOG.md](CHANGELOG.md), and security problems go to [SECURITY.md](.github/SECURITY.md).

## License

MIT ([LICENSE](LICENSE)). Dynarmic, the Android 6.0 libraries and everything else a release carries are listed with
their licenses in [THIRD_PARTY_NOTICES.md](docs/THIRD_PARTY_NOTICES.md).

Android is a trademark of Google LLC. arm32on64 is not affiliated with or endorsed by Google.
