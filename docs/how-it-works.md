# How arm32on64 works

An app with native code brings one library folder per kind of CPU. When the only folder is for 32-bit ARM, a phone that
runs 64-bit code alone has nothing to load, and Android refuses the install. Packing gives the app the folder that is
missing, and fills it with what runs the 32-bit code there.

- [What packing changes](#what-packing-changes)
- [When the app starts](#when-the-app-starts)
- [The 32-bit side](#the-32-bit-side)
- [Frames](#frames)
- [Settings and reports](#settings-and-reports)
- [Updates and signatures](#updates-and-signatures)

## What packing changes

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/packing-dark.svg">
    <img alt="What packing changes in an APK. Kept as they were: classes.dex, resources.arsc, res, assets and the library folder lib/armeabi-v7a with libgame.so. Changed: AndroidManifest.xml, which gets the SDK levels, the library flags and the bootstrap, and META-INF, signed with your key. Added: classes2.dex with the bootstrap, the licenses in assets/arm32on64, and lib/arm64-v8a with a proxy under the name libgame.so, the app's library again with the same bytes, the runtime, the 32-bit linker and libraries of Android 6.0, and the settings. A phone that runs 32-bit code takes lib/armeabi-v7a, the app's own library; a 64-bit-only phone takes lib/arm64-v8a and runs the same library through the runtime." src="assets/packing-light.svg">
  </picture>
</p>

The app's Java code, resources and libraries are copied byte for byte; nothing in them is decompiled or patched.

- **`lib/arm64-v8a/`** is new. For each of the app's libraries it holds a proxy under the library's own name and the
  library itself under `libarm32g-`. Beside them are the runtime, the 32-bit system files under `libarm32s-` and the
  packed settings. The names start with `lib` and end in `.so` because Android extracts only those when it installs. A
  data file that an app names that way for the same reason goes in under its own name.
- **`lib/armeabi-v7a/`** (or `lib/armeabi/`) stays. The manifest asks Android for the 32-bit code where the phone has
  a choice, so a phone that runs 32-bit code starts the packed app as a 32-bit process with the app's own libraries, and
  nothing of the runtime is loaded.
- **The bootstrap** is one more `classesN.dex` with a content provider, which Android starts before the app's own code.
  It makes the report folder, keeps the settings and takes in expansion files, and only the system and adb's shell can
  call it. On a phone without 32-bit support it also adds `armeabi-v7a` to the ABIs that Android names to this one app,
  after the phone's own: an app made with Qt 5 looks for its libraries by that list. It does so in the app's main process,
  and not for an app that targets Android 17, which keeps that list from being changed.
- **The manifest** gets the provider and the library flags, a minimum SDK of at least 24 (Android 7.0, the first that
  can be asked for an app's 32-bit code) and a target SDK of at least 24 ([why](settings.md#target-sdk)). A higher
  target changes how Android treats an old app. Where it was raised, the bootstrap makes `file://` links to other apps
  work again, and asks once, on the first screen, for the permissions the app used to get at install. `install` gives a
  newly installed app the shared storage before that: an old app may unpack its data there as it starts, ahead of any
  answer.

A bundle keeps its splits. The base APK gets the manifest and the bootstrap, and the runtime goes into the first APK
that has 32-bit libraries. The others get the same minimum SDK. Then every APK is signed again, with the v2 and v3
schemes.

`pack --dry-run` lists these changes for an app without writing anything.

## When the app starts

1. Android finds arm64 libraries and starts the app as any 64-bit process. Its Java code runs on the phone's ART.
2. The app calls `System.loadLibrary("game")`, and gets the proxy named `libgame.so`.
3. The proxy loads the runtime, `libarm32.so`. The first one to do so starts the 32-bit side.
4. The 32-bit linker loads the app's real `libgame.so` there, and its `JNI_OnLoad` runs.
5. From then on, a native method that Java calls goes through the JNI bridge to the 32-bit function, on the same
   thread, and the library's calls back into Java come the same way.

An app built around `NativeActivity` has no such Java code: Android opens the library itself. The proxy answers that
too, and gives the 32-bit library an activity, a window and an input queue of its own.

## The 32-bit side

**Memory.** The runtime reserves 4 GB of the process's address space, and a 32-bit address is an offset into it. Memory
pages are 4 KB there, also on phones whose own pages are 16 KB.

**System libraries.** The linker, the C library and the rest come from the 32-bit ARM image of Android 6.0, which is
close to what old libraries were built against. The functions the C library gained up to Android 11 are in a library
beside it, where an app built for a newer Android finds them.

**CPU.** [Dynarmic](https://github.com/azahar-emu/dynarmic) translates the ARM, Thumb and NEON instructions to arm64
block by block as they are first reached, and keeps the result. Each thread has translations of its own; what two of them
have translated the others copy. Patches on top of it add NEON instructions it did not know and a Thumb compare it
refused, make its floating point, atomics and cache faster, and let an app handle its own bad memory accesses
([the list](../runtime/patches/dynarmic/README.md)).
[`accuracy=exact`](settings.md#cpu-accuracy) trades most of that speed for exactness.

**System calls.** A 32-bit call is converted to the 64-bit kernel's layout and made for real. The runtime delivers
signals itself, and interrupts and restarts calls around them as Linux does. `/proc` and the system properties read as
they would on a 32-bit phone.

**Threads.** A thread that calls into 32-bit code becomes a 32-bit thread on its first call, and stays one until it
ends.

**The phone's libraries.** For the libraries of graphics, sound, input and sensors, such as `libEGL`, `libGLESv2`,
`libandroid` and `libaaudio`, the 32-bit side has a stand-in with the same functions. Each hands its call to the
runtime, which converts the arguments and calls the phone's own library, so drawing is done by the phone's own GPU
driver. Where the phone's library answers with memory of its own, such as a bitmap's pixels, the app gets a copy in
its 4 GB, which goes back when the app is done with it.
[Compatibility](compatibility.md#system-libraries) lists the libraries covered.

## Frames

An app that limits itself with a timer drifts against a display that refreshes several times per frame: some frames
stay for two refreshes and some for three, and motion looks uneven. The runtime asks the display for the app's rate,
and where it keeps its own, holds each frame for the same number of refreshes, by the compositor's timing. On Android
13 and later it also tells the system how long each frame's work takes, so that the CPU's clock rises before frames are
late. [Settings](settings.md#frame-rate) says how to choose the rate.

## Settings and reports

Settings are packed into the app and can be [changed on the phone](commands.md#on-the-phone), where the bootstrap keeps
them in the app's private data. The runtime reads them once, at the start.

Each start writes a log in the app's own folder: the runtime's version, the settings in effect, and whatever it could
not do, such as a system call it does not know. `arm32on64 report` collects those logs.

## Updates and signatures

A packed app is the same package as the original with another signature: yours. So it takes the original's place and
cannot be installed beside it or over it, and updates come from packing the newer version with the same key. Services
that recognize an app by its publisher's signature see a different app
([what that means](compatibility.md#signatures)).
