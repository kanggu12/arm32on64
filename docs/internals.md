# arm32on64 internals

Where the code for each thing is, and why it is done that way. [How it works](how-it-works.md) tells it from the
outside, [CONTRIBUTING.md](../.github/CONTRIBUTING.md) has the commands to build and test it, and
[runtime/README.md](../runtime/README.md) goes into the runtime.

- [Layout](#layout)
- [One service, two faces](#one-service-two-faces)
- [Editing an app](#editing-an-app)
- [Talking to a device](#talking-to-a-device)
- [The bootstrap](#the-bootstrap)
- [The runtime](#the-runtime)
- [Tests](#tests)
- [A release](#a-release)

## Layout

| Path | Holds |
|:---|:---|
| `cmd/arm32on64` | the executable's `main` |
| `internal/cli` | the command line, one command for each thing the service does |
| `internal/tui` | the interface; `testdata/golden` has a picture in text of every screen |
| `internal/core` | `Service`, the actions both stand on, and the settings' names, values and defaults |
| `internal/core/live`, `fake` | the real service, and one with made-up devices for the interface's tests |
| `internal/pack` | what is added to an app, and where |
| `internal/apk`, `axml`, `arsc` | reading app files and bundles, editing the binary manifest, finding the app's name and icon |
| `internal/zipx`, `sign` | writing the zip, signing it, and the signing key's file |
| `internal/adb` | running adb: devices, installs, files, the provider's calls |
| `internal/runtime` | the runtime bundle, built in from `embedded/` or read from `--runtime` |
| `internal/bootstrap`, `bootstrap/src` | the bootstrap's dex, and its Java source |
| `internal/release`, `scripts` | the installers, the archives and the checks of both |
| `runtime` | the 64-bit runtime in C++, the 32-bit agent in C, the tools that generate the bridges |
| `tests` | the test apps and the end-to-end test |

## One service, two faces

`core.Service` in `internal/core/api.go` is every action there is. The command line and the interface call the same
methods and print what comes back in their own way, so a check or a message exists once. Long work reports steps
through a callback, and stops when its context is cancelled: <kbd>ctrl</kbd>+<kbd>c</kbd> in one, <kbd>esc</kbd> in
the other.

## Editing an app

- **The manifest is edited as the binary it is.** `axml` parses the string pool, the resource map and the nodes of
  `AndroidManifest.xml`, changes attributes and adds elements in place. Nothing is decompiled, so nothing can be lost
  on the way back, and no Java is needed.
- **Other entries keep their compressed bytes.** `zipx` copies an entry without unpacking it, and starts a stored
  one where Android can map it straight from the file.
- **The 32-bit libraries are carried twice.** The folder for 32-bit phones stays as it was, and the runtime's folder
  has to be complete by itself, since Android extracts only one of the two.
- **The proxy is one file under many names.** It asks the linker which file it was loaded from, and loads the 32-bit
  library that the file stands for. So the app's `System.loadLibrary` calls work as they are. Packing writes that
  library's name after the proxy's own bytes: an app made with Qt 5 copies its plugins to other folders under other
  names first, and a copy still stands for the same library, to Java and to the 32-bit code that opens it.
- **The packed file appears whole.** APKs are written and signed in a work folder beside the output and renamed at the
  end; then the result is read back, as `inspect` reads it. An install without `-o` writes no packed file: the signed
  APKs go to adb from the temporary folder.
- **Signing** is the v2 and v3 schemes in Go. The v1 scheme, a JAR signature, is for Android before 7, where a packed app
  does not install; it would read and digest every file of the app a second time. Each file copied is still read once
  against its CRC, so a damaged one is found before it is signed.

## Talking to a device

arm32on64 runs `adb` and reads what it prints. Since Android 11 the shell may not read or write another app's folders,
so expansion files and reports go through the packed app's own content provider (`content write`, `content read`), and
expansion files by `adb push` where an app has none. An expansion file inside a bundle is streamed out of it, so that
gigabytes are not copied on the computer first. It is written beside the file the app has, under a name ending in
`.part`, and a call (`content call`) with its size and SHA-256 has the provider put it in that file's place; the provider
refuses while bytes are missing, and keeps the hash. Before a copy the provider is asked for the size and hash of the
file it has and for the free room. One with the same contents is not copied again, and where there is no room for a new
file beside the old one, the old one is removed first (`content delete`). An app packed by 0.1 has no such calls: the
room comes from the shell's `df`, and the app takes the file under its final name. The same question before the app is
installed stops an install whose files would not fit. Settings go through the provider too, into the app's private data.

adb starts its server when the connection to it is refused. WSL with mirrored networking refuses nothing and lets adb
wait for two minutes, so on Linux `EnsureServer` starts the server itself when the port stays silent for a second.

## The bootstrap

It is a content provider, because Android creates those before the app's `Application.onCreate`, and adding one leaves
the app's own classes alone. Callers need the `DUMP` permission, which adb's shell holds and apps cannot get. It runs
before the app's code, so whatever goes wrong in it is logged and ignored.

## The runtime

| In `runtime/src` | What it does |
|:---|:---|
| `proxy.cpp`, `app.cpp`, `guest.cpp` | from the proxy's load to a 32-bit process ready for calls, and a 32-bit thread for each thread that calls in |
| `memory.cpp`, `loader.cpp` | the 4 GB block, its mappings and protections; loading the 32-bit linker |
| `thread.cpp` | Dynarmic for one thread, atomics, faults, the delivery of signals |
| `strings.cpp` | the C library's functions over memory and strings, done by the phone's |
| `syscalls.cpp`, `timers.cpp` | system calls, `/proc`, system properties; timers that end in a signal |
| `jni_bridge.cpp`, `jni_entry_*.S` | JNI in both directions, with 32-bit handles for 64-bit references |
| `egl_bridge.cpp`, `gl_special.cpp`, `pixels_bridge.cpp` | the phone's OpenGL ES, and pixels drawn by the CPU |
| `android_bridge.cpp`, `android_newer.cpp`, `input_bridge.cpp` | the phone's libandroid, what came after Android 6 in a file of its own |
| `opensl_bridge.cpp`, `aaudio_bridge.cpp` | the phone's sound |
| `native_activity.cpp` | apps built around `NativeActivity` |
| `pacing.cpp`, `follow.cpp`, `window_rate.cpp`, `unity.cpp` | frame pacing, following the display, the Unity cap |
| `qt.cpp` | reads Android's nine-patch tables for Qt, whose 32-bit code cannot hold their addresses |
| `focus_watch.cpp` | tells a Unity game it has the focus when Android says so and the game missed it |
| `hud.cpp`, `hud_layout.cpp` | the performance HUD |
| `settings.cpp`, `log.cpp`, `diag.cpp` | settings, session logs, statistics and hang dumps |

`tools/gen_gl.py` writes the OpenGL ES bridge from the headers, function by function, and `gl_special.cpp` has those
that need more than converted arguments. `tools/gen_stubs.py` writes the 32-bit stand-ins from the lists in `guest/`, and
`tools/gen_absent.py` those of functions with nothing behind them, from the lists in `guest/absent/`. They are all in one
library, `libarm32absent.so`, which the guest's C library brings along. So the linker finds them for an app linked to
them, while `dlsym` on their own library does not, and an app that can do without them takes its other way. If the
linker misses even one name a library needs, that library does not load at all, so the build compares the guest's libraries with all that
the NDK lets an app link to (`tools/check_symbols.py`), and a test loads libraries that refer to every one of them.
`guest/compat.c` is the library of what the C library gained after Android 6, and `guest/compat.map` lists it;
`tools/add_needed.py` has the 32-bit libc bring it along. `tools/host_strings.py` leads that library's `memcpy`, `strlen`
and the like to `strings.cpp`, where the phone's own functions do the work; `tests/strings.c` calls each both ways.
The bundle that packing reads is described in [BUNDLE.md](../runtime/BUNDLE.md).

Frame pacing looks at what the screen showed instead of when the app swapped, where the phone reports it. The time
between swaps can be half a refresh off while every frame still gets its own refresh.

## Tests

| Where | What it shows |
|:---|:---|
| `go test ./...` | every package, with a stand-in for adb that the test binary plays itself; packed apps are read with Android's own tools where the SDK is there |
| `internal/tui` | each screen against its picture in `testdata/golden`, in two sizes |
| `runtime/tests` | 32-bit programs for instructions, atomics, signals, threads, futexes and system calls, run by the runtime on Linux and on the emulator |
| `runtime/tests/host` | the parts with no phone in them, such as the steps of the frame rate |
| `runtime/tests/jni`, `runtime/test_apps.sh` | JNI inside ART, and the drawing app with the performance HUD |
| `tests/e2e.sh` | the command against an emulator: install, run, set, restart, update, report |

## A release

`make dist` builds the six executables with the runtime in them, packs each with its licenses, writes the installers
with the version in them, and the checksums over all of it; two builds of the same commit give the same archives.
`scripts/check-dist.sh` then opens them as a person would. A tag runs all of CI, publishes the files that run built
with the changelog's section as the notes, and then downloads and runs each program and installer from the published
release.
