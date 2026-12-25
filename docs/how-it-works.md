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
    <img alt="What packing changes in an APK, as a list of its files. Kept as they were: classes.dex, res, assets and the library folder lib/armeabi-v7a with libgame.so. Changed: AndroidManifest.xml, with the SDK levels, the library flags and the bootstrap, and the signature, which is yours, in a certificate for this app, in place of the publisher's. Added: classes2.dex with the bootstrap, which keeps the settings, has the settings panel and puts restored data in place, the licenses in assets/arm32on64, and lib/arm64-v8a with a proxy under the name libgame.so, the app's library again with the same bytes, the runtime, the 32-bit linker and libraries of Android 6.0, and the settings. A phone that runs 32-bit code takes lib/armeabi-v7a, the app's own library, without the runtime. A phone that only runs 64-bit code takes lib/arm64-v8a, and runs the same library through the runtime." src="assets/packing-light.svg" width="100%">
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
  It makes the report folder, keeps the settings and takes in expansion files, and only adb's shell can call it. It also
  has the [settings panel](settings.md#on-the-phone) and puts its shortcut on the app's icon. On a phone without 32-bit
  support it also adds `armeabi-v7a` to the ABIs that Android names to this one app, after the phone's own: an app made
  with Qt 5 looks for its libraries by that list. It does so in the app's main process, and not for an app that targets
  Android 17, which keeps that list from being changed.
- **The manifest** gets the provider, the panel's activity and the library flags, a minimum SDK of at least 24 (Android
  7.0, the first that can be asked for an app's 32-bit code) and a target SDK of at least 24
  ([why](settings.md#target-sdk)). A higher target changes how Android treats an old app. Where it was raised, the
  bootstrap makes `file://` links to other apps work again, and asks once, on the first screen, for the permissions the
  app used to get at install. `install` gives a newly installed app the shared storage before that: an old app may
  unpack its data there as it starts, ahead of any answer.

A bundle keeps its splits. The base APK gets the manifest and the bootstrap, and the runtime goes into the first APK
that has 32-bit libraries. The others get the same minimum SDK. Then every APK is signed again, with the v2 and v3
schemes.

`pack --dry-run` lists these changes for an app without writing anything.

## When the app starts

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/start-dark.svg">
    <img alt="What happens from the tap on the app to its first frame, as a path through five lanes. 1, Android: it finds arm64 libraries and starts the app as a 64-bit process. 2, the bootstrap that packing added: it runs before any of the app's own code. 3, the app's Java code: it calls System.loadLibrary(&quot;game&quot;), as it always did. 4, the runtime: the proxy under that name loads libarm32.so, which makes the 32-bit side and takes the code it translated at the last start. 5, the 32-bit side: the linker of Android 6.0 loads the app's real libgame.so, and its JNI_OnLoad runs. 6, from then on for every frame: the Java code calls a native method, the call goes down through the JNI bridge, the 32-bit code draws, and the bridges pass the picture up to the phone's GPU and display." src="assets/start-light.svg" width="100%">
  </picture>
</p>

1. Android finds arm64 libraries and starts the app as any 64-bit process. Its Java code runs on the phone's ART.
2. The bootstrap's provider runs before any of the app's own code: it puts data that a restore left waiting in place,
   makes the report folder, and adds the settings shortcut.
3. The app calls `System.loadLibrary("game")`, and gets the proxy named `libgame.so`. An app that copies its libraries
   and loads a copy by its path gets the proxy too, where the bootstrap has the runtime take such loads.
4. The proxy loads the runtime, `libarm32.so`. The first one to do so starts the 32-bit side, which takes the code it
   translated at the app's last start [from a file](settings.md#code-cache).
5. The 32-bit linker loads the app's real `libgame.so` there, and its `JNI_OnLoad` runs.
6. From then on, a native method that Java calls goes through the JNI bridge to the 32-bit function, on the same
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
block by block as they are first reached, and keeps the result. Each thread has translations of its own; what two of
them have translated the others copy, and the next start of the app takes them [from a file](settings.md#code-cache).
Patches on top of it add NEON instructions it did not know and a Thumb compare it refused, make its floating point,
atomics and cache faster, and let an app handle its own bad memory accesses
([the list](../runtime/patches/dynarmic/README.md)). [`accuracy=exact`](settings.md#cpu-accuracy) trades most of that
speed for exactness.

**System calls.** A 32-bit call is converted to the 64-bit kernel's layout and made for real. The runtime delivers
signals itself, and interrupts and restarts calls around them as Linux does. `/proc` and the system properties read as
they would on a 32-bit phone.

**Threads.** A thread that calls into 32-bit code becomes a 32-bit thread on its first call, and stays one until it
ends.

**The phone's libraries.** For the libraries of graphics, sound, video, input and sensors, such as `libEGL`,
`libGLESv2`, `libandroid`, `libaaudio` and `libmediandk`, the 32-bit side has a stand-in with the same functions. Each
hands its call to the runtime, which converts the arguments and calls the phone's own library, so drawing is done by
the phone's own GPU driver and video is decoded by its own codecs. Where the phone's library answers with memory of its
own, such as a bitmap's pixels or a codec's buffers, the app gets a copy in its 4 GB, which goes back when the app is
done with it. A texture in a compressed format of older GPUs that the
phone's GPU does not take is decoded on its way there
([which formats](compatibility.md#compressed-textures)). [Compatibility](compatibility.md#system-libraries) lists the
libraries covered.

**Vulkan.** An app that cannot start without Vulkan, because one of its libraries links `libvulkan.so` or it is a Godot
4.0 to 4.3 game, gets a stand-in `libvulkan.so` too. Its calls go to the phone's own Vulkan driver, with their structs
and handles converted between the 32-bit and the 64-bit layout on the way. The memory the app maps is lent into its
4 GB, so the app and the GPU write the same bytes, and the driver's debug messages reach the app's callbacks on the
thread that called. Every other app keeps drawing with OpenGL ES ([the setting](settings.md#vulkan)).

## Frames

An app that limits itself with a timer drifts against a display that refreshes several times per frame: some frames
stay longer than others, and motion looks uneven.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/pacing-dark.svg">
    <img alt="The same eight frames of a 60 fps app on a display that refreshes 120 times a second, one above the other. On the app's own timer the frames stay for 2, 3, 1, 2, 3, 1, 1 and 3 refreshes: motion looks uneven. Held by the runtime, each stays for exactly 2." src="assets/pacing-light.svg" width="100%">
  </picture>
</p>

The runtime asks the display for the app's rate, and where the display keeps its own, holds each frame for the same
number of refreshes, by the compositor's timing. On Android 13 and later it also tells the system how long each frame's
work takes, so that the CPU's clock rises before frames are late. [Settings](settings.md#frame-rate) says how to choose
the rate.

## Settings and reports

Settings are packed into the app and can be [changed on the phone](commands.md#on-the-phone), where the bootstrap keeps
them in the app's private data. The runtime reads them once, at the start, and [the first place that has a value
wins](settings.md#which-value-wins).

Each start writes a log in the app's own folder: the runtime's version, the settings in effect, and whatever it could
not do, such as a system call it does not know. An app whose libraries never reach the runtime, as one that loads copies
of them by their path, gets a note there from the bootstrap instead. `arm32on64 report` collects those logs.

## Updates and signatures

A packed app is the same package as the original with another signature: yours, in a certificate made for that app
from your key. So it takes the original's place and cannot be installed beside it or over it, and updates come from
packing the newer version with the same key. Two apps you packed are still two publishers' apps to Android, as they were
before packing. Services that recognize an app by its publisher's signature see a different app
([what that means](compatibility.md#signatures)).

The original app's data does not go over to the packed one by itself, as Android removes it with the app.
[`move` and `backup`](commands.md#to-another-phone) take it along: they read it on the old phone, through Android's own
backup or the bootstrap, and the bootstrap puts it in place on the new one, before the app's code starts there.
