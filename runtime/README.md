# arm32on64 runtime

Runs the 32-bit ARM native code of an Android app inside the app's own 64-bit process, on phones that can no longer
run 32-bit code. It is the part of arm32on64 that lives in the packed app; the packer adds it ([BUNDLE.md](BUNDLE.md)).

## How it works

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../docs/assets/architecture-dark.svg">
    <img alt="Inside a packed app on a phone that only runs 64-bit code, drawn as three shapes set into one another. The outermost is the phone: on its shoulder the app's Java code, kept as it was, and the bootstrap that packing added, with the settings, the settings panel on the phone and restored data, both run on the phone's own ART; along its foot are the CPU, the Linux kernel and the system libraries. Seated in it is the runtime, libarm32.so, and seated in the runtime the app's 32-bit side, 4 GB of memory of its own. Three things pass from that side through the runtime to the phone. The app's own library, libgame.so, has the instruction vadd.f32 s0, s1, s2; Dynarmic translates it, keeps the translation in the app's code_cache folder for the next start, and the CPU runs fadd s0, s1, s2. The C library of Android 6.0 makes the system call mmap2; the runtime converts it, and the kernel gets mmap. A stand-in for libGLESv2.so takes the call glDrawArrays; a bridge passes it on to the phone's libGLESv2.so, and decodes PVRTC, ATC and S3TC textures that the phone's GPU does not take. Between the Java code and the 32-bit side the runtime's JNI bridge carries calls both ways." src="../docs/assets/architecture-light.svg" width="100%">
  </picture>
</p>

- **Proxy** (`src/proxy.cpp`). `System.loadLibrary("foo")` gets the proxy, which lies under the name `libfoo.so`. The
  first one to be loaded starts the guest, and the guest's linker then opens the app's own library,
  `libarm32g-libfoo.so`. An app that loads a copy of `libfoo.so` by its path (`System.load`) gets the proxy too, where
  the bootstrap has the runtime send such loads to it (`src/load_path.cpp`): the address of `android_dlopen_ext` in
  libnativeloader's imports is changed for one that loads the proxy of that name when the 32-bit copy fails to load.
- **Guest process.** Guest memory is one 4 GB block of host address space. The guest's own dynamic linker and C
  library (from the AOSP Android 6.0 ARM image) load the app's libraries, so they see the 32-bit Android they were
  built for. A small guest program, the agent (`guest/agent.c`), serves the runtime's requests: load a library, look
  up a symbol, give a host thread a guest thread. What later versions up to Android 11 added to the C library
  (`guest/compat.map` lists it) is in a library of its own, `libarm32compat.so`, which the guest's libc names as needed:
  an app built for a newer Android finds those functions after libc's. Both keep `errno` in another word of a thread's
  storage than Android 6 did: since Android 10 the old one is the app's own. The host does the work of `memcpy`,
  `strlen` and eight more like them (`src/strings.cpp`); libc's own code takes short lengths and whatever the host
  cannot do the same way, such as an address that faults.
- **CPU.** Dynarmic translates A32, T32 and NEON code to the host's (`src/thread.cpp`), with fast memory access straight
  to the guest block, lock-free exclusives and NEON without FPCR switches (`patches/dynarmic`). Each thread has a
  translator and translated code of its own. On arm64 a block that two threads have translated is kept, 8 MB of them in
  all, and the next threads copy it once the code it was made from is found unchanged.
- **Code cache** (`src/code_cache.cpp`, `patches/dynarmic/dynarmic-written-blocks.patch`): with `codecache` on, on
  arm64, the blocks a start translates are kept for the next one, in `code_cache/arm32on64/` of the app's data folder.
  The file is keyed by the runtime's build, the settings that change the emitted code, the processor's features and
  the page size. A start maps it, and takes a block only when its CRC is right and every read its translation made gets
  the same answer again; anything else is translated as without the file. A thread of the cache's own writes new blocks
  to a log of the process, and merges the logs into a new file once a start has been quiet for ten seconds
  ([more](../docs/internals.md#translations-kept-for-the-next-start)).
- **System calls and signals** (`src/syscalls.cpp`): the ARM EABI calls an app's libraries make are converted to the
  host's layout and run by the host kernel, or answered by the runtime where they concern the guest alone (its memory,
  its threads and signals). One that is not there fails with ENOSYS and is named in the log ("Limits" below). The
  runtime delivers guest signals itself, interrupts blocked calls and restarts them as Linux does. An access to memory
  that is not there raises SIGSEGV in the guest, and one to a page of a file that was cut short since it was mapped
  SIGBUS, with the instruction and the registers as they were, so an app's own handler works. `/proc` and the system
  properties are shown as a 32-bit Android would show them.
- **Threads.** Each Java or system thread that calls guest code becomes a guest thread the first time and stays one
  until it ends (`src/guest.cpp`).
- **Native activities** (`src/native_activity.cpp`): an app whose activity is Android's NativeActivity has the proxy
  opened under its library's name and its `ANativeActivity_onCreate` called. The guest gets a 32-bit
  `ANativeActivity` of its own, and each of the host's callbacks (start, pause, window, input queue, focus, saved
  state and the rest) calls the guest's with guest handles for the window and the input queue.
- **Bridges** (`src/*_bridge.cpp`, `tools/gen_gl.py`, `tools/gen_vk.py`, `guest/*.list`): the guest's libEGL,
  libGLESv1_CM, libGLESv2/3, libandroid, libjnigraphics, libOpenSLES, libaaudio, libmediandk and libvulkan are stubs
  that trap into the runtime, which calls the phone's own libraries with converted arguments. What else an app may link to is there without a bridge, in a
  library of its own (`libarm32absent.so`), and answers as on a phone without the part (`guest/absent/*.list`,
  `tools/gen_absent.py`). Sound callbacks run the app's code on the phone's audio thread. Pixels an app draws with the
  CPU, into a locked window or a Java bitmap, go through a copy in guest memory. JNI goes through `src/jni_bridge.cpp` in
  both directions.
- **Media** (`src/media_bridge.cpp`, `src/media_more.cpp`): the phone's codecs, extractor, muxer, image reader, DRM and,
  on Android 16, what each codec can do. A codec's buffers are the phone's, outside the 4 GB, and come and go with the
  codec (one of Android 10 and later hands out new memory for each input), so the guest has a buffer of its own for each
  index, as large as the codec's: an input buffer goes to the codec when the app queues it, the part it filled, and an
  output buffer comes when the app asks for it, the part the codec filled. A codec that draws into a window copies
  nothing. An image's planes are one copy, each plane copied on its own, in which those of one buffer keep their places
  relative to one another. The callbacks of codecs, image readers, DRM and the app's own sources of data run on the
  threads the phone calls them on, as guest threads. Text and bytes the phone's library keeps (a setting's string, a
  codec's name) are copies in the guest's heap, freed with what they belong to. The phone's library has the functions of
  its Android version only: when the guest's is loaded, those it lacks are taken out of it (`src/hide_symbols.cpp`). The
  libraries loaded with it then reach the bridge for them, which answers as an older phone does, a library loaded later
  finds them in `libarm32absent.so`, where they answer the same, and `dlsym` does not find them at all: the guest's own
  dlsym looks a media name asked for in all libraries at once up in libmediandk alone (`guest/compat.c`).
- **Vulkan** (`src/vk_bridge.cpp`, `tools/gen_vk.py`, `guest/vulkan.c`): generated from Khronos' registry (`vk.xml`,
  fetched into `build/cache`): a converter for each struct whose 32-bit layout differs, `pNext` chains in both
  directions, dispatchable handles in a table of the bridge's, and device memory lent to the guest when it is mapped.
  The guest's libvulkan.so answers `vkGetInstanceProcAddr` itself. It is there for the guest as the `vulkan` setting
  says (below); with it off the runtime's file lookup has no such file. Debug messages reach the app's callbacks once
  the call they came in returns ([more](../docs/internals.md#the-runtime)).
- **Compressed textures** (`src/gl_textures.cpp`, `src/texture_decode.cpp`): a texture in PVRTC 1, ATC or S3TC that the
  phone's GPU does not take (neither in `GL_COMPRESSED_TEXTURE_FORMATS` nor by its extension) is checked as the format's
  extension asks, decoded to 8-bit RGBA, on up to four threads when it is big, and handed to the driver as an ordinary
  image of the same level, past the app's unpack state, which is put back after. `glTexStorage` of such a format sets
  aside 8-bit RGBA. The decoders are written from the formats' public descriptions (`tests/host/texture_decode_test.cpp`
  checks them against blocks worked out by hand).
- **Frames** (`src/pacing.cpp`, `src/follow.cpp`, `src/window_rate.cpp`, `src/unity.cpp`): each frame stays on screen
  for the same number of refreshes (presentation times from the compositor's timing), the window asks the display for
  the app's frame rate, and with `unityfps` a Unity app's own cap follows the display, stepping down when frames fall
  short or the phone runs hot. Only window surfaces are paced.
- **Latency** (`src/just_in_time.cpp`): with `latency` at `low` the app's thread is held after its swap until the next
  frame has to start to be ready for its composition: the longest that the app took for one of the last 300 frames,
  what the GPU takes for three of four, and a spare that grows when a held frame was late, and never less than a
  refresh. Such a frame has a presentation time, so that frames do not queue up after a refresh that the display
  missed.
- **Picture** (`src/own_frame.cpp`, `src/own_frame_gl.cpp`, `src/passes.cpp`): with a picture setting on, the app draws
  its window's frames in a framebuffer object of the runtime's, which goes to the window at the swap, so it can have
  more or fewer pixels than the window. The app keeps the window's own size in all it sets and asks for: the bridge
  converts the viewport, the scissor box, line widths and the rectangles of reads, copies and blits on framebuffer 0,
  and the shaders that use `gl_FragCoord` or `gl_PointSize` are changed to count the window's pixels
  (`src/shader_text.cpp`). Only for windows, and in OpenGL ES 2 and 3; a context of OpenGL ES 1, and an app that swaps
  its frames from Java (`GLSurfaceView`), whose swaps do not come through the bridge, draw into the window as ever.
  With the settings at their defaults no buffer is made, and each of those calls costs one test of a flag.
- **Filters** (`src/passes.cpp`, `src/pass_shaders.h`): on the way to the window the frame is smoothed (FXAA or SMAA),
  enlarged (FidelityFX Super Resolution 1 with its sharpening, NVIDIA Image Scaling, or linear) or reduced (the mean of
  the pixels each one covers), and its colors changed in the last of these passes. The app's own GL state is set back
  after them. SMAA and Image Scaling need OpenGL ES 3: in a context of OpenGL ES 2 FXAA and Super Resolution take their
  place, and where a filter's program does not build the next simpler one does, which the log says once.
- **HUD** (`src/hud.cpp`, `src/hud_layout.cpp`): with `hud` on, a small box at the top left of the app's own frame,
  drawn just before each swap: the frame rate and mean frame time, the frame times of the last two seconds (a column
  every 21 ms, amber where a frame took more than half again the target), and the process's CPU use. It sizes itself
  by the display's density and keeps clear of the status bar and a camera cut-out. It draws with the app's context and
  sets back every piece of GL state it changes.
- **The app's GL state** (`src/gl_state.cpp`), for what the runtime draws itself: known from the app's own GL calls (the
  bridge reports those that change it) rather than asked of the driver each frame, since a `glGet` waits for the GPU on
  some drivers.
- **Diagnostics** (`src/diag.cpp`, `src/log.cpp`): performance counters every five seconds, a dump of every guest
  thread when frames stop, and a session log in the app's report folder.

## Settings

Each setting is read, the first found winning, from:

1. the system property `debug.arm32on64.<package>.<key>` (one app),
2. the system property `debug.arm32on64.<key>` (every app on the device),
3. the app's saved settings, `files/arm32on64/settings` in its private data folder, which the packed app's bootstrap
   writes on `arm32on64 set`; the bootstrap also tells the runtime where that folder is (`ARM32ON64_APP_DATA`), as an
   app moved to an SD card used as internal storage has it under `/mnt/expand`, and a process the bootstrap did not
   start in looks in `/data/user/<user>/<package>`,
4. the settings file the packer baked into the app, `lib/<abi>/libarm32on64-settings.so`,
5. the default.

Both files hold `key=value` lines; `#` starts a comment. A line ends at a line feed or a carriage return, spaces and
control bytes at the ends of a key or value are left out, and only a file's first 64 KB is read. Keys and values are
taken in any case, a value from any source in lower case: `accuracy=Exact` runs exact. The settings panel and `arm32on64
list` read a file by the same rules (`src/settings_text.h`), so they show what the runtime runs.
The command-line runner also reads the environment variable
`ARM32ON64_<KEY>` before all of these. Every source is read once, when the app starts: a property set with
`adb shell setprop` or a saved setting applies at the app's next start; `adb shell "setprop <name> ''"` removes a
property, and properties are gone after the phone restarts, saved settings are not. What a run read is written to
`files/arm32on64/started` beside the saved settings, after the process's id, for the settings panel on the phone,
which tells from it what waits for the app's next start. The process that writes it is the one whose 32-bit code
first draws to a window (an EGL window surface, or a frame it posts itself), where the game runs: another process of
the app that loads a 32-bit library, or draws off the screen only, leaves it alone.

| Key | Values | Default | What it does |
|:---:|:---:|:---:|:---|
| `framerate` | `auto`, `0`, a rate | `auto` | The frame rate frames are paced to and the window asks for. `auto` follows the display when `unityfps` is `auto` too, takes the rate `unityfps` gives, else 60; `0` leaves the app's own pace |
| `pacing` | `on`, `off` | `on` | Hold each frame for a whole number of refreshes |
| `latency` | `normal`, `low` | `normal` | `low` starts each frame as late as it can and still be ready, so that the app reads its input later; with `pacing` on |
| `unityfps` | `off`, `auto`, a rate | `off` | Set a Unity (IL2CPP) app's `Application.targetFrameRate`: to the runtime's frame rate (`auto`) or to the rate given, twice that while paced, and again whenever the app changes it |
| `scale` | 50 to 200, `auto` | `100` | Draw the app's frames with this percentage of the window's width and height; `auto` lowers it from 100 while the GPU holds the frames up or the phone is hot |
| `upscale` | `fsr`, `nis`, `linear` | `fsr` | What enlarges frames with a `scale` below 100: FidelityFX Super Resolution 1, NVIDIA Image Scaling, or linear interpolation |
| `sharpness` | 0 to 100 | `50` | How much `fsr` and `nis` sharpen |
| `antialias` | `off`, `fxaa`, `smaa` | `off` | Smooth the stairs on slanted edges |
| `brightness`, `contrast`, `saturation` | 0 to 200 | `100` | Change the frame's colors, in percent of what the app draws |
| `hud` | `on`, `off` | `off` | Draw the performance HUD (frame rate, frame times, CPU use) in the app's frames; with `stats`, log its own cost every 600 frames |
| `accuracy` | `fast`, `exact` | `fast` | `exact` turns off fast memory access, fast NEON (the ignored standard FPCR), exclusives without the monitor's lock and the ignored FPSCR flags |
| `codecache` | `on`, `off` | `on` | Keep translated blocks in `code_cache/arm32on64/` of the app's data folder for its next start, and take those of earlier starts (arm64 only; [how](../docs/internals.md#translations-kept-for-the-next-start)) |
| `stats` | `on`, `off` | `off` | Log performance counters every five seconds, and dump every guest thread when no frame has come for eight seconds (thirty before the first) |
| `trace` | `on`, `off` | `off` | Log signal traffic and library loads, and dump the guest threads as `stats` does |
| `vulkan` | `auto`, `on`, `off` | `auto` | Give the guest its libvulkan.so: `auto` where the packed settings file says the app needs it (`# vulkan: ...`, which packing writes when a library of the app links it, or for Godot 4.0 to 4.3); the command-line runner unless it is `off` |

A rate is a whole number of frames a second up to 1000, in digits (`60`). A value of `framerate` or `unityfps` that
is none of its words or rates (`inf`, `1e3`, `0x3c`, `59.94`) is logged and taken as unset.

Test aids, read the same way, for measurements and bug hunts: `fastmem`, `fastneon`, `fastatomics` (`off` turns one
speed-up off alone), `adpf` (`off` leaves the performance hints out), `slowframe` (milliseconds added to every frame,
to try the frame rate's steps down), `slowgpu` (the same, counted as the GPU's work and less with fewer pixels, to try
`scale=auto`), `ownframe` (`on`: the frames go through the runtime's buffer with no other setting asking for it, which
must not change a pixel), `glcheck` (`on`, with `hud` or a picture setting: compare the copy of the app's GL state
with the driver's before and after the runtime draws, and log the count every 1200 checks), `texdecode` (`all`:
decode PVRTC, ATC and S3TC textures where the GPU takes them too, to compare the two pictures; `off`: decode none) and
`codecache=check` (translate every block anew and compare it with the one kept from an earlier start, byte for byte; the
session log counts those that are the same and those that are different). The command-line runner keeps blocks with
`--keep-blocks DIR`, in a file named after the program; as its programs end before they go quiet, it merges what is due
when they end.

## Reports

When the folder `/sdcard/Android/data/<package>/files/arm32on64/` exists (the packed app's bootstrap makes it), each
start writes `session-<date>-<time>-<pid>.log` there: every line the runtime logs, with the stats and hang dumps when
they are on. A session keeps at most 4 MB (two parts of 2 MB, the older named `.log.1`); the folder keeps the last
three sessions of processes that have ended, and every session that a process of the app still writes. Each part
starts with the runtime version, the host ABI, the Android release and the phone model; the runtime writes nothing
there that names a person or a device (no account, serial or IMEI).

## Build

Needs Docker; everything else is fetched into `build/cache` on first use (the Android NDK r25c unless the Android
SDK has an NDK or `ANDROID_NDK` names one, Dynarmic, the AOSP system image).

```sh
runtime/build.sh arm64-v8a      # phones: build/runtime/arm64-v8a
runtime/build.sh x86_64         # emulators: build/runtime/x86_64
runtime/build.sh linux          # the runner for this machine, for the guest tests: build/runtime/linux
runtime/build.sh linux-arm64    # the same for an arm64 Linux: build/runtime/linux-arm64
runtime/bundle.sh               # both Android ABIs into build/runtime/bundle (BUNDLE.md)
```

Each build also makes the 32-bit test programs (`build/runtime/guest`), and, with an Android SDK (`ANDROID_HOME`, or
where Android Studio puts it), the JNI test's dex.

## Test

```sh
runtime/test.sh host            # the host unit tests (tests/host)
runtime/test.sh linux           # the guest tests on this machine, in the build's container
runtime/test.sh linux-arm64     # the guest tests on an arm64 Linux, with the folders that build.sh linux-arm64 made
SIGNAL_RUNS=50 runtime/test.sh  # everything on the device adb sees (an x86_64 emulator, or a phone)
ABI=arm64-v8a runtime/test.sh   # the same with the arm64 runner, on an x86_64 emulator that runs arm64 programs
KEEP_BLOCKS=/data/local/tmp/kept runtime/test.sh  # every run keeps its translations there: run it twice
runtime/test_apps.sh            # the packed GLES and Vulkan test apps on that device (tests/apps/build.sh first)
```

The Vulkan bridge's conversions also build with AddressSanitizer and UndefinedBehaviorSanitizer, for the Linux runner:
`cmake` with `-DARM32_SANITIZE_VULKAN=ON` as `build.sh linux` runs it, into a folder of its own, and `tests/vulkan
--dangling` run with it in the build's container (`ASAN_OPTIONS=detect_leaks=0:allow_user_segv_handler=1:handle_segv=0`:
the runtime handles its own faults).

On a device the tests are: the guest programs in `tests/` (each prints `ALL CHECKS PASSED`), a guard page under fast
memory, the translations kept from one run for the next (a first run, a second that takes them, a third that translates
them again and compares, and files cut short, changed or kept with other settings, where the arm64 back end keeps them),
the app bridge from four and from eight host threads, the JNI test in ART (`tests/jni`, run with app_process under a
package name) with the settings file, the properties, the saved settings, the report folder, the HUD on a pbuffer (drawn
at the swap, the GL state the test set read back unchanged) and the picture in a window of an ImageReader
(`tests/jni/picture.c`: what the app draws, reads, copies and asks for, and the frames handed over, at several render
scales and with each filter, and through the runtime's buffer at the window's own size the same to the last bit), the
compressed textures of older GPUs (`tests/jni/textures.c`: each format uploaded, drawn and read back in OpenGL ES 1, 2
and 3, from an unpack buffer, set aside and filled, in a 2D array, the errors of wrong sizes, with every format decoded
the same pixels, and frames in a window at half the render scale and with the HUD, where the copy of the app's GL state
stays equal to the driver's), the phone's codecs (`tests/jni/codec.c`: an H.264 and AAC clip and a VP9 and Opus one
decoded into buffers, every frame the same to the bit as the checksums of `tests/jni/media/make.sh`, in the asynchronous
mode, from a source of the app's own, into an image reader's window and into a texture that OpenGL ES reads back;
frames encoded and decoded again, settings of every kind, a file written by the muxer and read again, a ClearKey
session, the functions the phone lacks not found by name, and 60 codecs made and deleted, after which the runtime's
threads and buffers are gone and the process keeps no more descriptors than the same test built for the phone keeps,
from Android 13 on), Vulkan (`tests/vulkan.c`, against the device's driver: an instance, a device, properties and chains, mapped memory,
four threads recording, debug callbacks and a drawing read back, each line that starts with `same ` the same as in the
program built for the host; with `vulkan=off` no library to open, and a program that links it does not start; on Linux
with Mesa's software driver in the build's container, also with dangling and stale pointers; `tests/jni/vulkan.c`: frames
presented to an ImageReader's window and read back), the time a Vulkan call takes against the program built for the
host, and the benchmark against the same code built natively, with each line's ratio. The guest
programs run with the speed-ups an app has by default, and those about memory, NEON and atomic operations without them
too; the benchmark runs both with an app's default settings and with `accuracy=exact`. Beside plain loops it times calls
through pointers, calls of the runtime's own functions, new threads and each string function on 1 to 4096 bytes, and a
line that is missing fails the tests. `test_apps.sh` packs the repository's NativeActivity test app with this runtime,
installs it, and checks that it draws, takes a tap and a swipe, stops drawing in the background and draws again when it
comes back, draws the HUD in under 0.3 ms a frame with the copy of the app's GL state equal to the driver's (`glcheck`),
and finds its pixels and its state as it left them at several render scales and with the filters, also when the screen
turns and after a pause. Then it packs the Vulkan test app, which links Vulkan, so that packing finds it needs it: with a
Vulkan driver it draws with it and finds its frame as it drew it, without one it starts all the same and draws with the
CPU, both again after the home screen, and with `vulkan=off` it does not start.

Dynarmic has a back end for each processor, and phones use the arm64 one, which neither an x86-64 machine nor its
emulators run. `build.sh linux-arm64` builds the runner for arm64 Linux on an x86-64 machine (the NDK is x86-64 only),
with the C library inside. `test.sh linux-arm64` needs `build/runtime/{linux-arm64,guest,sysroot}` from there, beside
`test.sh` itself, and neither Docker nor an NDK. CI runs it on GitHub's arm64 machines, with the benchmark.

The guest's C library is Android 6.0's: its recursive mutexes hold the owning thread's id in 16 bits, so thread ids
must stay below 65536 (on Android devices `pid_max` is usually 32768). `test.sh linux` runs in a container for that
reason, since a desktop Linux often raises `pid_max` to 4194304, and `test.sh linux-arm64` asks for a lower one. The log
names the first thread whose id is larger.

## Limits

- **One process.** The guest lives inside the app's process, so `fork`, `vfork` and `execve` fail with ENOSYS, and with
  them `system` and `popen`. So does `ptrace`.
- **Page protection.** A write to a page that may only be read, and code in one that may not be run, go through and
  raise no signal. A page with no access at all does raise one, for all three.
- **Atomic operations between processes.** The exclusive monitor, and the counts that stand for it with
  `accuracy=fast`, are the process's own. In memory shared with another process, a STREX fails when the value is another
  one than LDREX read, so locks and counters work, and does not notice that the other process wrote the same value again.
- **Files mapped shared on 16 KB pages.** A file mapped with `MAP_FIXED` at an address that is not as far into a 16 KB
  page as its place is into the file, or whose first or last 16 KB page holds other mappings, is mapped private: what
  is written to it does not reach the file, and what is written to the file later may not show in it.
- **The end of a file on 16 KB pages.** Past the end of a file, reading a private mapping of it gives zeros where a
  phone of 4 KB pages raises SIGBUS. A file that is cut short later raises it there too. In a 16 KB page of which the
  app has unmapped or replaced a part, that cut takes all of the page, and a part that goes after it leaves zeros.
- **A mapped file that only others can cut short.** Where the app may not write to the file itself, `memcpy`, `strlen` and
  the others that the host does end the app when they come to a page that is gone, and raise no SIGBUS.
- **Libraries on 16 KB pages.** A 32-bit library's segments are the file's own pages as far as whole 16 KB pages fit in
  them and their addresses allow. What is left, up to 16 KB at each end of a segment, is a copy in memory, and so is a
  segment whose address is not as far into a 16 KB page as its place is into the file; the library is put where that is
  so for the least of it.
- **Not there:** System V IPC, `signalfd`, the interval timers that count CPU time (`ITIMER_VIRTUAL`, `ITIMER_PROF`).
- **OpenGL ES.** `GL_EXT_buffer_storage` is not offered to the app: a mapped buffer is a copy in guest memory, which the
  driver gets when it is unmapped or flushed, and never while it stays mapped.
- **At most 1024 threads** that run 32-bit code at once; one more is refused with EAGAIN.

## Layout

| Path | What |
|:---:|:---|
| `src/` | the runtime: core (memory, loader, threads, system calls, signals), bridges, pacing, settings, diagnostics |
| `guest/` | the agent, the newer C library's functions, and the stub lists of the guest's libEGL, libandroid, libjnigraphics, libOpenSLES, libaaudio and libmediandk (those of libGLESv1_CM, libGLESv2 and libGLESv3 are generated, `tools/gen_gl.py`) |
| `tests/` | guest test programs; `tests/jni` the JNI test, with the clips the codecs decode in `tests/jni/media`; `tests/host` unit tests for this machine |
| `tools/` | generators of the GL and Vulkan bridges and the stubs, the three that change the guest's libc and linker (`add_needed.py`, `move_errno.py`, `host_strings.py`), the check that an app finds all its NDK lets it link to (`check_symbols.py`), and the bundle's manifest |
| `patches/dynarmic/` | changes to Dynarmic, each described in its README |

## License

MIT (`../LICENSE`). The bundle carries the licenses of everything it includes in `notices/` (NOTICES.txt).
