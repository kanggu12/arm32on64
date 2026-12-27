# Compatibility

arm32on64 is for one kind of app on one kind of phone: an app whose native code is 32-bit ARM only, on a phone that
runs 64-bit code only. `arm32on64 devices` and `arm32on64 inspect FILE` say which kind yours are.

- [Phones](#phones)
- [Apps](#apps)
- [Engines](#engines)
- [System libraries](#system-libraries)
- [Video and sound](#video-and-sound)
- [Compressed textures](#compressed-textures)
- [Not covered yet](#not-covered-yet)
- [Signatures](#signatures)
- [What the tests run](#what-the-tests-run)

## Phones

| Phone | Packed apps |
|:---:|:---|
| 64-bit only (`32-BIT no` in `devices`) | run through the runtime |
| 64-bit that also runs 32-bit code | run their own libraries, without the runtime |
| 32-bit | run their own libraries |
| Android 6 and older | do not install: every phone of that time runs 32-bit code, so the original app is the one for it |

An app [moves with its data](commands.md#to-another-phone) from a phone with Android 4.4 or later to one with Android 9
or later.

Tablets count as phones here. Phones with 16 KB memory pages are covered.

### Older Android

A packed app installs on Android 7.0 and later. Every ARM phone that came with Android 10 or older runs 32-bit code
itself, so a packed app runs its own libraries there, as the original did. What differs from a newer Android:

| Android | What differs |
|:---:|:---|
| 7.0 | no shortcut to the [settings panel](settings.md#on-the-phone) on the app's icon: `arm32on64 set`, the interface, or `adb shell am start -n PACKAGE/arm32on64.Panel` change the settings |
| 7.0 to 8.1 | an app's data does not go in: `restore`, and `move` to such a phone, need Android 9. The content tool cannot write to an app there, so `install` copies expansion files with `adb push`, beside the app's file, and the app checks each copy's SHA-256 and puts it in place, as on a newer Android |

## Apps

| App | What to do |
|:---:|:---|
| only `lib/armeabi-v7a` or `lib/armeabi` | pack it; with both folders, the ARMv7 one is used |
| `lib/arm64-v8a` too | it runs on new phones already: `install --as-is` |
| no native code | the same: `install --as-is` |
| only x86 code | there is no ARM code to run |
| starts in a native function of its own naming (`android.app.func_name`) | packing refuses it; a `NativeActivity` that starts the usual way is fine |

Java code is the phone's own business: an app written for an old Android meets the same changes in it as any other old
app does, packed or not.

One change comes with packing itself, where it raises an app's [target SDK](settings.md#target-sdk) to 24: Android
refuses an app of that target a file that other apps may read or write (`MODE_WORLD_READABLE`, `MODE_WORLD_WRITEABLE`,
with which old apps shared files and settings), with a `SecurityException` the app does not expect. An app that does so
stops there. The bootstrap cannot make up for it: Android decides by the target the app has, which the install needs,
and keeps such an app's folder from other apps all the same, so the file would not reach them. Packed with
`raisetarget=off`, the app keeps its own target, on a phone that installs it.

## Engines

`inspect` names the engine an app was made with, from its libraries:

| `engine` | What it is |
|:---:|:---|
| `unity-il2cpp` | Unity, its scripts compiled to native code |
| `unity-mono` | Unity with the Mono runtime |
| `unreal` | Unreal Engine 4 and later |
| `godot` | Godot |
| `cocos2d` | Cocos2d-x and Cocos Creator |
| `libgdx` | libGDX |
| `flutter` | Flutter |
| `qt` | Qt 5 and 6 |
| `sdl` | SDL |
| `apportable` | Apportable, which brought apps written for iOS to Android |
| `native` | native code none of the above is known by |

The runtime works below the engine, at the system libraries an app calls, so an app made with none of these is packed
in the same way. The engine matters for four things:

- the setting [`unityfps`](settings.md#unity-games) works on `unity-il2cpp`
- a game made with Godot 4.4 or later draws with the engine's OpenGL renderer, where the picture settings, the HUD and
  pacing work. One made with Godot 4.0 to 4.3, whose Vulkan renderers have no OpenGL to fall back to, gets Vulkan
  ([`vulkan`](settings.md#vulkan)) and keeps its renderer, and so does every Godot 4 game with `vulkan=on`. On a phone
  that runs the 32-bit code itself a game keeps the renderer it was made with
- an app made with Qt reads Android's look (colors, fonts, sizes) at its first start; the runtime reads it in its
  place, as the 32-bit code cannot reach it
- an app made with Apportable copies its libraries and loads the copies by their path, which Android refuses in a 64-bit
  app; the bootstrap has the runtime take those loads from the app's first start. Any other app that does the same gets
  it from its second start, once the first found the copies ([troubleshooting](troubleshooting.md#the-app-closes-at-once-and-the-report-has-no-runtime-log))

## System libraries

These are what the 32-bit side offers an app:

| Library | Where its calls go |
|:---:|:---|
| `libc`, `libm`, `libdl`, `libstdc++`, `libc++`, `liblog` | stay in the 32-bit side: the libraries of Android 6.0, and beside them the functions that came up to Android 11 |
| `libz` | stays there too: zlib 1.2.12, the Android NDK's |
| `libEGL` | the phone's, with [frame pacing](settings.md#frame-rate) and the [picture settings](settings.md#picture) |
| `libGLESv1_CM` | the phone's OpenGL ES 1.1, extensions included |
| `libGLESv2`, `libGLESv3` | the phone's OpenGL ES 2.0 to 3.2, extensions included |
| `libandroid`, `libnativewindow` | the phone's assets, input, sensors, loopers, configuration, tracing, and windows, to draw into with the CPU too; from later versions of Android, shared memory and the choreographer |
| `libjnigraphics` | the pixels of Java bitmaps |
| `libOpenSLES` | the phone's sound output: players of files and of buffers, with volume, seeking, looping, playback rate, muted channels, prefetch state and metadata |
| `libaaudio` | the phone's, playing and recording, on Android 8 and later |
| `libmediandk` | the phone's codecs, files and the rest of its native media interfaces, up to Android 16 ([more](#video-and-sound)) |
| `libvulkan` | the phone's Vulkan 1.0 to 1.3, with the extensions of Android's Vulkan profiles, for the apps the [`vulkan` setting](settings.md#vulkan) gives it: by default those that cannot start without it |
| JNI | Java on the phone's ART, in both directions |

## Video and sound

A game or a player that decodes video or sound through Android's native media interfaces (`libmediandk`) gets the
phone's own codecs, hardware ones included, for every type the phone has a codec for:

| What | Covered |
|:---:|:---|
| codecs (`AMediaCodec`) | decoding and encoding into buffers, into a window (the app's own, or a `SurfaceTexture`'s, as players draw video) and from a window, the asynchronous mode with its callbacks, frames reported as they reach the screen, protected input |
| files (`AMediaExtractor`, `AMediaMuxer`) | reading a file, a part of one or an address, or the app's own source of data through its callbacks; writing MP4, WebM and 3GP files, and adding to them |
| settings (`AMediaFormat`) | numbers of every size, strings, bytes and rectangles, copied and cleared |
| images (`AImageReader`, `AImage`) | frames out of a window, their planes and their listeners |
| protected content (`AMediaDrm`, `AMediaCrypto`) | every function, with its listeners; the tests open a session of ClearKey, ask for a key request and make a crypto object for it, where the phone has ClearKey. Playing protected content has not been tried |
| what each codec can do (`AMediaCodecStore`, `AMediaCodecInfo`) | on Android 16 and later |

The [tests](#what-the-tests-run) try all of it but encoding from a window, protected input, adding to a file and reading
an address.

A codec's buffers are the phone's, so the app gets its own copy of each: what it puts in an input buffer goes to the
codec when it queues it, and what the codec puts in an output buffer comes when the app asks for that buffer. Frames that
go to a window are not copied. The same for an image's planes, each copied on its own: those of one buffer keep their
places relative to one another.

A function newer than the phone's Android is not there, as on such a phone: an app that looks it up by name, in
`libmediandk` or in all libraries at once, does not find it, and one that is linked to it is told that it is not
supported. The session log says how many functions that
leaves out (`media: 44 functions newer than the phone's libmediandk are left out of the 32-bit one`, on Android 15).

OpenMAX AL (`libOpenMAXAL`) has no bridge. It is Android 4.0's interface for playing video from native code, which few
apps used and later ones replaced with the codecs above. It is all objects and interfaces, as OpenSL ES is, and a bridge
of it would be as large as that one, for few apps. An app that has it is told that the phone does not have the media
engine, and takes its other way.

## Compressed textures

Games made for the GPUs of their time often keep their textures in that GPU's compressed format: PVRTC on PowerVR, ATC
on older Adreno, S3TC (DXT1, DXT3, DXT5) on Tegra. A phone whose GPU lacks the format leaves such textures black or
missing. Where the phone's GPU does not take one of these formats, the runtime decodes the texture to plain 8-bit RGBA
on its way to the GPU, with its mipmap levels, the parts an app updates later, textures set aside with `glTexStorage`
and the layers of 2D arrays. A format the GPU takes goes to it as before.

| Format | Decoded |
|:---:|:---|
| PVRTC, its first version, at 2 and 4 bits a pixel, with and without alpha | in 2D textures, as `GL_IMG_texture_compression_pvrtc` has them |
| ATC, with explicit and with interpolated alpha | in 2D textures, 2D arrays and 3D textures |
| S3TC: DXT1 with and without alpha, DXT3, DXT5 | in 2D textures, 2D arrays and cube map arrays |

Their sRGB forms (`GL_EXT_texture_compression_s3tc_srgb`, `GL_EXT_pvrtc_sRGB`) and PVRTC 2
(`GL_IMG_texture_compression_pvrtc2`) are not decoded, and go to the GPU as before.

A decoded texture takes four bytes a pixel in the GPU's memory: eight times as much as PVRTC 4bpp, DXT1 and ATC RGB
took, sixteen times PVRTC 2bpp, and four times the formats with alpha in 8 bits a pixel. A game that filled most of the
GPU's memory with them may run out of it sooner. Decoding is done on the CPU, a big texture on up to four cores, while
the game loads it.

The formats are not added to the ones the GPU names: a game that asks for them picks another format it has, as before,
and only one that uploads them regardless has them decoded. The log says so once for each format:
`gl: decoded PVRTC 4bpp RGBA textures the GPU does not take to 8-bit RGBA`. A game that asks a decoded texture for its
format (`glGetTexLevelParameter`, OpenGL ES 3.1) is told 8-bit RGBA.

## Not covered yet

Every function that Android's native development kit let an app link to, up to Android 11, is there, so that an app
starts even when it links to something it rarely uses. These have nothing behind them yet, and the runtime's log names
the one an app calls:

| What | How it answers |
|:---:|:---|
| `libcamera2ndk` | as a phone without cameras |
| `libOpenMAXAL` | as a phone without a media engine ([why](#video-and-sound)) |
| `libamidi` | no device can be opened |
| of `libandroid`: hardware buffers, surface control, surface textures, fonts, the thermal service, expansion files mounted as disks, and a network of the app's choice | the call fails |
| of `libjnigraphics`: the image decoder of Android 11 | no format is supported |

That is for an app that is linked to them. One that opens the library and looks for a function by name does not find it,
as on an older Android, and takes the other way it has: an app that would open the camera from its native code opens it
through Java. An app's Java code plays video and opens the camera as before; only the native interfaces above are meant
here.

The rest fails as it is asked for, and the log names that too:

- `libneuralnetworks` and `libbinder_ndk` are not there: an app that links to one does not start, and one that only
  tries goes on without it. So it is with `libvulkan` for an app that the [`vulkan` setting](settings.md#vulkan) does
  not give it to
- of `libvulkan`: layers, hardware buffers (`VK_ANDROID_external_memory_android_hardware_buffer`), the device memory
  report, the extensions outside Android's Vulkan profiles, and Vulkan 1.4; on Vulkan the frame rate, pacing, latency,
  the picture settings and the HUD do nothing
- recording through OpenSL ES, and its sound effects (equalizer, reverb and the others): an app that asks for one is told
  that the phone does not have it
- starting other programs from native code: `fork`, `exec`, `system` and `popen` fail
- `ptrace`, to trace or steer another process

If an app you pack needs one, its [report](commands.md#on-the-phone) in an
[issue](https://github.com/kanggu12/arm32on64/issues) says what to add next.

## Signatures

A packed app is signed with [your key](setup.md#the-signing-key) instead of its publisher's, in a certificate of its
own. Sign-in, purchases, maps and other services that identify an app by its publisher's signature do not recognize the
packed one, and an app that checks its own signature refuses to run. arm32on64 changes nothing about either.

Apps that one publisher made to work together, sharing a user ID or permissions only for that publisher's apps, no longer
know each other once packed: each has a certificate of its own. Apps packed before 0.4.1 keep the one certificate they
share, for their updates.

## What the tests run

The end-to-end test packs the repository's own test apps, installs them on an emulator and runs them, with Android 11,
with Android 15, and with Android 17, the last with 16 KB memory pages: a Java app with a JNI library for ARMv7 and
for ARMv6, the same app as a bundle with an expansion file, and a native app that draws with OpenGL ES. It also passes on
Android 7.0, the oldest a packed app installs on, and on Android 8.0 and 9; the runtime's own tests run on Android 11 and
later, as no phone before that needs the runtime, and pass on the Android 8.0 and 9 emulators too, which run no 32-bit
ARM code of their own.

Among the runtime's tests, 32-bit code decodes two clips of its own with the emulators' codecs, on Android 8.0, 15 and
17: H.264 and VP9 to the same bits as any decoder gives, AAC and Opus to a second of sound, the H.264 one also in the
asynchronous mode, from the app's own source of data, into an image reader and into a texture that OpenGL ES reads back.
It encodes frames of its own into H.264 and decodes them again, writes a file with the muxer, opens a ClearKey session
where the emulator has one, and makes and deletes 60 codecs. On Android 15 and 17 the same test built for the phone
itself gives the same answers, and its process keeps as many of the media services' descriptors as the runtime's does.

32-bit code also draws with Vulkan, on the Android 15 emulator, whose driver runs on the computer's CPU, and on Linux
with Mesa's software driver: an instance and a device, properties and pNext chains with a struct no driver knows,
device memory written and read by the 32-bit code itself, four threads recording at once, the app's debug callbacks, and
a picture read back the same to the byte as the same program built for the 64-bit side draws it; on the emulator also
frames presented to a window and read back. On Android 8.0 and 9, whose emulators have no Vulkan driver, 32-bit code finds
an instance without a GPU, as the same code built for the phone does, and an app that links Vulkan starts there all the
same.

Beside those, 24 open-source 32-bit apps were packed with 0.2.0 and started on the Android 17 emulator: made with
Godot 3 and 4, SDL, Qt 5, Flutter, libGDX, Kivy, Go, Rust, C and NativeActivity. All 24 came up, one of them with its
whole picture only under the emulator's second graphics driver, as its shaders are too large for the first. Twelve were
used by hand on Android 11, two of those without two OpenGL ES 1 calls that crash the emulator itself. An open-source
game made with Unity 2022.3 came up in both its builds, IL2CPP and Mono, on Android 15 and 17, and with
`unityfps=auto` its IL2CPP build took the display's rate as its cap.

On a phone, a Galaxy S26 Ultra with Android 17 that runs 64-bit code only, the runtime's own tests passed, and so did
the end-to-end test without its two checks that restart the device. All 24 open-source apps came up and drew their
screens, and the Unity game came up in both its builds, the IL2CPP one at the display's 120 Hz with `unityfps=auto`.
There the codecs' test runs with the phone's own decoders and encoder, and the test app that links Vulkan draws with the
phone's own driver.

Reports from phones are welcome, the ones that work and the ones that do not: the phone, its Android version and the
kind of app.
