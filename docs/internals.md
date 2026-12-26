# arm32on64 internals

Where the code for each thing is, and why it is done that way. [How it works](how-it-works.md) tells it from the
outside, [CONTRIBUTING.md](../.github/CONTRIBUTING.md) has the commands to build and test it, and
[runtime/README.md](../runtime/README.md) goes into the runtime.

- [Layout](#layout)
- [One service, two faces](#one-service-two-faces)
- [Editing an app](#editing-an-app)
- [Talking to a device](#talking-to-a-device)
- [An app's data](#an-apps-data)
- [The bootstrap](#the-bootstrap)
- [The app on the phone](#the-app-on-the-phone)
- [The runtime](#the-runtime)
- [A game controller](#a-game-controller)
- [Tests](#tests)
- [A release](#a-release)

## Layout

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/code-dark.svg">
    <img alt="The parts of the command, from top to bottom. The command line, internal/cli, and the interface, internal/tui, stand on one core.Service, whose actions are Devices, Inspect, Plan, Pack, Install, List, Set, Controls, SetControls, Report, Start, Scan, Backup, Restore, Move, Refresh, KeyInfo, ExportKey, ImportKey, UpdateTool and LatestRelease. Under it are two parts. internal/pack goes from an app file to the packed one in four steps: apk reads it, axml changes its manifest, bootstrap and runtime are added, and zipx and sign write it. internal/adb runs adb, which talks to the phone." src="assets/code-light.svg" width="100%">
  </picture>
</p>

| Path | Holds |
|:---:|:---|
| `cmd/arm32on64` | the executable's `main` |
| `internal/cli` | the command line, one command for each thing the service does |
| `internal/tui` | the interface; `testdata/golden` has a picture in text of every screen |
| `internal/core` | `Service`, the actions both stand on, and the settings' names, values and defaults |
| `internal/core/live`, `fake` | the real service, and one with made-up devices for the interface's tests |
| `internal/pack` | what is added to an app, and where |
| `internal/apk`, `axml`, `arsc` | reading app files and bundles, editing the binary manifest, finding the app's name and icon |
| `internal/zipx`, `sign` | writing the zip, signing it, and the signing key's file |
| `internal/apksig` | checking an app's signature as Android does, and who signed it |
| `internal/adb` | running adb: devices, installs, files, the provider's calls |
| `internal/backup` | the file an app and its data are saved in, and Android's own backups, which it is made from |
| `internal/update` | the newest release on GitHub, and putting it in place of the executable |
| `internal/shown` | names from app files, phones and backups made safe to show in a terminal, for the command line and the interface |
| `internal/runtime` | the runtime bundle, built in from `embedded/` or read from `--runtime` |
| `internal/bootstrap`, `bootstrap/src` | the bootstrap's dex, and its Java source |
| `internal/release`, `scripts` | the installers, the archives and the checks of both |
| `docker` | the container image, made from a release's Linux archives, and the compose file that runs it |
| `runtime` | the 64-bit runtime in C++, the 32-bit agent in C, the tools that generate the bridges |
| `app` | the app on the phone: its screens in Java, and the build that puts the command inside it |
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
- **A packed app can be packed again.** Packing tells one by its runtime. It takes out what is arm32on64's, and keeps the
  settings and the target SDK the app was made with.
- **The packed file appears whole.** APKs are written and signed in a work folder beside the output and renamed at the
  end; then the result is read back, as `inspect` reads it. An install without `-o` writes no packed file: the signed
  APKs go to adb from the temporary folder.
- **Signing** is the v2 and v3 schemes in Go. The v1 scheme, a JAR signature, is for Android before 7, where a packed app
  does not install; it would read and digest every file of the app a second time. Each file copied is still read once
  against its CRC, so a damaged one is found before it is signed.
- **A packed app keeps who signed the app it was packed from**, as comment lines of its settings file (`# signer:`, the
  SHA-256 of each certificate, and `# lineage:` for a key rotated by the v3 scheme), which the runtime and the bootstrap
  skip. `internal/apksig` checks an app's signature as Android does, every byte of it: the v3.1, v3 and v2 schemes with
  their lineage, and the JAR signature where an app has none of them. Before an install over a packed app that keeps
  such lines, `install` reads them from its library folder on the device and compares them with the new file's, as
  Android compares an update's signers with the app's (`Record.Takes`). A packed file counts only when this key signed
  it: anybody can write a settings file. `refresh` of an app packed before records were kept writes `# from: phone`
  instead, the person's own app from their phone, which goes back over the same app installed since, as its backups do.
- **Each app has a certificate of its own**, which `sign.Key.ForPackage` makes from the key and the package: the package
  as its name, a serial that is a digest of the public key and the package, fixed dates (1970 to 9999), and an RSA
  signature, which has nothing random in it. So the same private key makes the same bytes on any computer, whatever its
  file's own certificate, and every pack of an app updates the one before; a test compares them with the bytes they had. Android reads one certificate as one publisher, and lets such apps share their
  signature permissions and their user ID. Apps packed before 0.4.1 all have the key's own certificate, and their updates
  need it again. `install` asks the package manager which certificate the app on the device has (`dumpsys package` gives
  a hash of each, Java's `Arrays.hashCode` of its bytes, on every Android since 4); where it names the key's own, or says
  nothing, the app's base APK is read from the device and taken only when it is of that package and its signature by the
  key in that certificate holds, as a device could give any hash. `refresh` takes what the APKs it reads from the device
  are signed with; `pack` what the file it packs again, or the packed file it replaces, is signed with. Each once its
  signature holds (`Input.Signer`): the certificate is in every app packed with it, and a signing block of one put on
  another signs nothing there.

## Talking to a device

arm32on64 runs `adb` and reads what it prints. Since Android 11 the shell may not read or write another app's folders,
so settings, expansion files and reports go through the packed app's own content provider (`content write`, `content
read`), and expansion files by `adb push` where an app has none. Before Android 9 the content tool cannot write, and
`adb push` leaves the copy beside the app's file for the provider to check and put in place. An expansion file can be
gigabytes, so it is copied with care:

1. The provider is asked for the size and hash of the file it has, and for the free room. A file with the same contents
   is not copied again. The same question before the app is installed stops an install whose files would not fit.
2. Where there is no room for a new file beside the old one, the old one is removed first (`content delete`).
3. A file inside a bundle is streamed out of it, without a copy on the computer, and written beside the one the app has,
   under a name ending in `.part`.
4. A call (`content call`) with its size and SHA-256 has the provider put it in that file's place. The provider refuses
   while bytes are missing, reads the copy through and refuses, and removes, one whose SHA-256 is another, and keeps the
   hash for the next time.

An app packed by 0.1 has no such calls: the room comes from the shell's `df`, and the app takes the file under its final
name.

adb starts its server when the connection to it is refused. WSL with mirrored networking refuses nothing and lets adb
wait for two minutes, so on Linux `EnsureServer` starts the server itself when the port stays silent for a second.

Files go to the device through `adb shell -T`, which tells the command there that its input is over and waits until it
has read it. `adb exec-in` hangs up after the last byte, and the adb of Android 9 then drops what is still on the way.
Before Android 5 there is no raw way out either: what comes through the shell's terminal has a return put before each
line's end, and `adb.Client` takes it out again.

## An app's data

`backup` writes one zip: the app's APKs, its expansion files, its data by the parts Android's own backups have for it,
and a file that says what it is. `restore` and `move` read it, and `pack` and `install` take it for a bundle.

- **Out of an app that is not packed** the data comes by Android's backup, run as `bu backup` on the device: adb's own
  command for it quotes its arguments in a way that Android 4 reads as one name. What it gives is a tar in a format of
  Android's own, encrypted where the phone wants a password, and `internal/backup` reads both.
- **Out of a packed app** it comes from the bootstrap, as a zip that ends with an entry of its own, so that one that was
  cut off is known.
- **Into a packed app** it goes in two steps. The bootstrap writes it beside the data that is there and checks how many
  files and bytes came. Then the app is stopped, and at its next start the bootstrap renames the folders before any of
  the app's code runs. Each step is seen from what lies where, so a phone that is switched off in the middle goes on
  from there, and an app never sees half of it. The marks and folders this needs are made while there is room for them,
  so the renames work on a full phone. When one fails, the old data goes back, and what was set aside is not removed
  before all of it is in its place. `bootstrap/test.sh` has each step fail, each pair of steps fail, and the app end
  before each step.
- **One at a time**: `restore` and `move` lock the app they put data into, so a second one for the same app and phone
  stops with a word about the first. The lock is a byte of a file in the user's own cache folder, where no other user of
  the computer can take it or hold it, and ends with its process.
- **Folders of the shared storage** are copied by adb beside the ones there, before the app is told to take its data.
  Then they take their places by renames too. A folder that is not the app's by its name may have files of others, so
  what comes is moved into it, over files of the same names, and a restore puts such a folder of a backup in place only
  where the person names it: a backup can come from anybody. The part of Android behind that storage ends at times when
  many files move, and the storage is away for some seconds: a folder's copy begins again once it is back, its place
  goes on from where it was cut off, and it counts as done only when it is seen in its place with nothing left beside
  it. A copy that is stopped on its way goes on arriving for a moment, as the phone writes what adb's server had taken
  of it: an empty file takes its place until nothing more comes, and the next restore of the app clears what an earlier
  one left beside its folders.
- **An app that Android's backups leave out** is told from its manifest before anybody is asked to do anything: one that
  says `allowBackup="false"`, or one for Android 12 and later on such a phone. One that leaves out some of its data
  has a list of it in its resources (`fullBackupContent`), which Android follows without a word: `backup` reads the list
  too, and names what is on it.
- **A folder the app keeps something out of** is not called empty in the backup: a restore leaves what the other phone has
  there, unless the backup has files of it.
- **Links**, sockets and files whose names are no text stay out of a packed app's backup, as do its caches and the folder
  `no_backup`, which is by its name for nothing that goes to another phone. `backup` names a link or a file that it left
  out, and says when the app has something in the storage for the time before the phone is unlocked.

`refresh` reads a packed app's APKs back from the device and packs them again.

## The bootstrap

It is a content provider, because Android creates those before the app's `Application.onCreate`, and adding one leaves
the app's own classes alone. Android lets in only callers that hold the `DUMP` permission, which adb's shell holds and
an app from a store cannot get. Some apps that come with the phone hold it too, such as the system UI and the phone
app, so the provider itself takes calls only from the shell, from root after `adb root`, and from the app itself
(`Caller.java`), before it reads or writes anything. It runs before the app's code, so whatever goes wrong in it is
logged and ignored.

At every start it logs, under the tag `arm32on64`, what packed the app and how many libraries of 32-bit ARM code it has
(`Libraries.started`): a log in which the runtime says nothing still shows that the app started packed. Where the runtime
runs the app, it also watches whether any library of the app reaches the runtime (`Bootstrap.RuntimeWatch`): as the
app's first screen pauses or closes, or 3 seconds after it came up, whichever comes first, it looks for `libarm32.so` in
`/proc/self/maps`. An app that copies its libraries and loads the copies by their path never loads a stand-in, so the
runtime never starts and writes nothing. The bootstrap then logs a warning and writes `no-runtime.txt` in the report
folder (`Libraries.java`): the process and when it looked, the files of 32-bit ARM code in the app's data folder, known by
their ELF header, with whether a library of the app has their name and size, and what the library folder holds. The walk
looks at most 4 names deep, at 1,000 entries and 300 of one folder, for 30 ms, and follows no link, as it runs while
the app's process may be ending. Then it looks again at each step of the app's screens, as an app may load its
libraries from a later screen, and removes the note once the runtime runs; a start with the runtime removes the note of
an earlier one. Where the walk found copies of packed libraries, it writes their paths into `files/arm32on64/copies`, and
from the next start on the bootstrap sends the app's loads by path to the runtime (`Libraries.redirect`), as it does
from the first start for an app whose engine packing named `apportable`: before the app's code runs it loads
`libarm32.so` itself, whose native method changes the address of `android_dlopen_ext` in libnativeloader's imports
(`runtime/src/load_path.cpp`). A load that fails for a 32-bit ARM file named as a packed library then gets the stand-in
of that name, in the same namespace, and ART runs its `JNI_OnLoad` as for `System.loadLibrary`; the runtime logs a line
each time. Such a start asks the runtime whether a stand-in called in, as `/proc/self/maps` has `libarm32.so` from its
first moment. Other apps load nothing early. `report` takes the note with the runtime's logs, and its summary says that the runtime did not start
when no session log comes from the process the note names (`runtimeMissed`). Its `logcat.txt` keeps the app's own
warnings and errors of any tag beside the lines of the runtime, the bootstrap and a crash, and, where the runtime wrote
no line, the app's other lines too, the last 1,000 (`appLog`): the app may say there what it could not load.

Any app can still have Android start a packed app's process, without a screen: Android answers any app that asks a
provider for the type of an address (`getType`), and starts the provider's process to ask it, before the provider can
say who may ask. The bootstrap's start then runs, and the app's own `Application.onCreate` after it, as at any start of
the app, a restore that waits included. The provider answers that question with nothing, and does nothing more for that
caller. So it is for every app with a provider that other apps can reach.

The [settings panel](settings.md#on-the-phone) is an activity of the bootstrap's, `arm32on64.Panel`, in the app's own
process. Packing declares it with a translucent theme, the orientation of the screen behind it, and the changes of
configuration it takes itself, so that opening it neither turns the screen nor starts the app's activity again; the
same `DUMP` permission keeps apps from a store from opening it. It stores through the same code as the provider
(`Store.java`), and its words and rules (`Words.java`, `Model.java`) follow `internal/tui`, which a test compares.
What waits for the app's next start it tells from `files/arm32on64/started`, which the runtime writes in the app's
process that first draws to a window, where the game runs: the panel's own, or another, which the panel goes by while
that process runs. The bootstrap adds the shortcut at the app's start, in a thread of its own. Whatever goes wrong in
the panel ends the panel, not the app.

The panel's controller page (`ControllerPage.java`) takes the whole screen: the window grows over it, and the page draws
its places over the game's window, which it finds from the app's screen in this process. It hides the system's bars that
lie over that window, and only those: one beside it, hidden, would make the game's window larger behind the page than in
play. Its own bar goes where no place lies under it, and each place is a node of its own to accessibility services, by
its name and bounds, which the end-to-end test finds and drags it by. The controller's keys and moves come to the panel,
its window having the focus, and the page takes them; it keeps each change through `Store`, as the provider does.

A second provider, `arm32on64.Owner` (`PACKAGE.arm32on64.owner`), is for whoever holds the key the app is signed with:
the [app on the phone](phone-app.md), which packs and signs apps there. No app can hold `DUMP`, so Android lets any app
call this one, and it lets a caller in only once it has shown the key (`Proof.java`). The caller asks for a question, 32
random bytes, and signs a message with the key that names the app, the caller's user ID and the question; the provider
checks the signature against the certificates the app is signed with now, and lets that user ID in for a minute. A
question is answered once and waits a minute at most. Then the caller may list and read the reports, get the settings
panel as a `PendingIntent` of the app's own, which it starts as if the app did, and copy expansion files into the app's
folder through the same code and checks as a computer's copies take. Nothing else is there: the data and the settings
stay with the bootstrap's provider. Whoever holds the key could sign an update of the app, which Android installs over
it with its data, so the key lets in nobody who did not have the app in hand already.

The phone app, for its part, talks to such a provider only when Android says it belongs to that package and the package
is signed with one of its keys, and signs only a question of the provider's form: a provider's name is any app's to
take first. And as with `getType` above, any app may have Android start a packed app's process by calling this
provider, also after the person stopped the app: the provider refuses the call, and the app's start runs as at any
start, without a screen. A permission that only the phone app could hold would have to name the phone app's release
certificate in every packed app, those packed on a computer before the phone app existed too, and lets nobody in that
the question does not.

## The app on the phone

The [app](phone-app.md) is the command and a screen around it. `app/build.sh` builds the command for Android
(`GOOS=android`, linked by the NDK's compiler for Android 12 and laid out for pages of 16 KB) and puts it in the APK as
the one library, `lib/arm64-v8a/libarm32on64.so`: Android extracts an app's libraries to a folder from which the app may
run a program, which it may not from its own data. The runtime is built into the command, as on a computer. Then the Java
around it, compiled with the bootstrap's `Look.java` and `Soft.java`, so that it is drawn as the settings panel in
packed apps is, and `Proof.java`, which it signs with. No Gradle and no library: the SDK's `aapt2`, `javac`, `d8`,
`zipalign` and `apksigner`, as for the bootstrap and the test apps.

| In `app/src/arm32on64` | What it does |
|:---:|:---|
| `Home.java`, `Parts.java`, `Say.java` | the one activity, its pages and sheets, the pieces they are drawn with, the words in English and Korean |
| `Job.java`, `Steps.java`, `Verdict.java` | an app on its way in, from the file to the install, kept in the cache across the app's end; its steps; what the file is |
| `Tool.java`, `Json.java` | runs the command (`inspect --json`, `pack --json --steps`, `key`), with the app's folders for its key and its temporary files |
| `Session.java`, `Done.java` | the install through Android's `PackageInstaller`, in one session, and Android's answer |
| `Apps.java`, `Phone.java` | the packed apps, by the meta-data packing puts in each, and what the phone runs |
| `Reach.java`, `Report.java`, `Files.java` | a packed app's `Owner` provider, the report zip, and the provider it is shared through |
| `Key.java`, `Notices.java`, `Names.java` | the key's file, export and import; the licenses; file names |

- **The command is run, not linked.** Each call is a process of its own (`ProcessBuilder`), with `ARM32ON64_KEY` in the
  app's files, `TMPDIR` in its cache and no look for a new release. It needs no adb for what the app asks of it. The app
  reads its result as JSON and its steps from `--steps`, and ends a pack that is stopped as a computer's
  <kbd>ctrl</kbd>+<kbd>c</kbd> does, which clears what it wrote.
- **One ABI a build.** A release's APK has the command for arm64-v8a; `app/build.sh --abi x86_64` makes the test build
  for an x86_64 emulator, which packs apps with the runtime for x86_64, as the command does for such an emulator. Each
  is about 10 MB, as the library is compressed.
- **The app's own signing** is a key of the release's (`ARM32ON64_APP_KEYSTORE`), not the person's: the person's key
  signs the apps it packs. A build without one signs with a key it makes and throws away, which installs and runs and
  which no later build can update.
- **The expansion files** go into the packed app's folder through its `Owner` provider, as a computer's go through the
  bootstrap's: a copy beside the file there, put in place once its SHA-256 is that of the bytes sent. Android lets an
  app that may install apps into other apps' folders only from its next start after it was allowed, which the first
  install comes right after. An app installed as it is has no such provider: its files go there directly.
- **The words** a person reads are in `Say.java`. What the command and Android say comes under them as they say it.

## The runtime

| In `runtime/src` | What it does |
|:---:|:---|
| `proxy.cpp`, `app.cpp`, `guest.cpp` | from the proxy's load to a 32-bit process ready for calls, and a 32-bit thread for each thread that calls in |
| `load_path.cpp`, `load_path.h` | where the bootstrap asks for it, the app's loads of its 32-bit libraries by their path sent to their stand-ins |
| `memory.cpp`, `loader.cpp` | the 4 GB block, its mappings and protections; loading the 32-bit linker |
| `thread.cpp` | Dynarmic for one thread, atomics, faults, the delivery of signals |
| `strings.cpp` | the C library's functions over memory and strings, done by the phone's |
| `syscalls.cpp`, `timers.cpp` | system calls, `/proc`, system properties; timers that end in a signal |
| `isys_*.S` | a system call that cannot miss a signal for the 32-bit thread |
| `tzdata.cpp` | the time zones of a newer Android in the 32-bit form that Android 6.0's C library reads |
| `jni_bridge.cpp`, `jni_entry_*.S`, `handles.cpp` | JNI in both directions, with 32-bit handles for 64-bit references |
| `egl_bridge.cpp`, `gl_host.cpp`, `gl_special.cpp`, `pixels_bridge.cpp` | the phone's OpenGL ES, and pixels drawn by the CPU |
| `gl_extensions.cpp` | the extensions the app is not told of, such as `GL_EXT_buffer_storage` |
| `gl_textures.cpp`, `texture_decode.cpp` | the [compressed textures](compatibility.md#compressed-textures) of older GPUs, decoded where the phone's GPU does not take them |
| `android_bridge.cpp`, `android_newer.cpp`, `input_bridge.cpp` | the phone's libandroid, what came after Android 6 in a file of its own |
| `controller.cpp`, `pad_input.h` | a game controller's mapping and the touches it makes ([A game controller](#a-game-controller)) |
| `opensl_bridge.cpp`, `aaudio_bridge.cpp` | the phone's sound |
| `media_bridge.cpp`, `media_more.cpp`, `media_copy.h` | the phone's codecs, files, images, DRM and the codecs' capabilities, with copies of their buffers |
| `hide_symbols.cpp` | takes the functions out of the guest's libmediandk that the phone's lacks |
| `native_activity.cpp` | apps built around `NativeActivity` |
| `pacing.cpp`, `follow.cpp`, `window_rate.cpp`, `unity.cpp` | frame pacing, following the display, the Unity cap |
| `just_in_time.cpp` | when a frame starts with `latency` at `low` |
| `scale_follow.cpp`, `gpu_fence.cpp` | the render scale that goes by the GPU, and what the GPU takes for a frame |
| `own_frame.cpp`, `own_frame_gl.cpp`, `shader_text.cpp` | the buffer between an app and its window at a render scale of its own, and the app's calls converted to it |
| `passes.cpp`, `pass_shaders.h`, `smaa_area.cpp` | the upscaling, anti-aliasing and color filters on the way to the window |
| `gl_state.cpp` | the app's OpenGL ES state, set back after the runtime draws |
| `vk_bridge.cpp`, `vk_bridge.h` | the phone's Vulkan: what `gen_vk.py` leaves to hand-written code, with its handles, memory, window surface and debug messengers |
| `qt.cpp` | reads Android's nine-patch tables for Qt, whose 32-bit code cannot hold their addresses |
| `focus_watch.cpp` | tells a Unity game it has the focus when Android says so and the game missed it |
| `hud.cpp`, `hud_layout.cpp` | the performance HUD |
| `settings.cpp`, `settings_text.h`, `log.cpp`, `diag.cpp` | settings, session logs, statistics and hang dumps |
| `code_cache.cpp`, `own_fds.h` | the translations kept for the next start, and the descriptors the app's code cannot close |
| `main.cpp` | `arm32run`, which runs a 32-bit program by itself, for the runtime's tests |

The scripts in `runtime/tools` write what is too long to write by hand, and change the Android 6.0 libraries:

| In `runtime/tools` | What it does |
|:---:|:---|
| `gen_gl.py` | writes the OpenGL ES bridge from the headers, function by function; `gl_special.cpp` has those that need more than converted arguments |
| `gen_vk.py`, `vkreg.py` | write the Vulkan bridge from Khronos' registry: a stub and a thunk for each command, a converter for each struct whose 32-bit layout differs, and checks of those layouts for the compilers; `gen_vk_test.py` checks it |
| `gen_stubs.py` | writes the 32-bit stand-ins from the lists in `guest/`, with the names of settings that libmediandk exports |
| `gen_absent.py` | writes those of functions with nothing behind them, from the lists in `guest/absent/` |
| `check_symbols.py` | compares the guest's libraries with all that the NDK lets an app link to |
| `add_needed.py` | has the 32-bit libc bring along `guest/compat.c`, the functions the C library gained after Android 6 (`guest/compat.map` lists them) |
| `move_errno.py` | moves `errno` out of the place in a thread's storage that apps have had for themselves since Android 10 |
| `host_strings.py` | leads the 32-bit libc's `memcpy`, `strlen` and the like to `strings.cpp`, where the phone's own functions do the work; `runtime/tests/strings.c` calls each both ways |
| `bundle_manifest.py` | writes the list of the files that packing reads, described in [BUNDLE.md](../runtime/BUNDLE.md) |

**Vulkan** is generated from Khronos' registry, `vk.xml`, pinned at the release nearest the NDK's header and fetched
into `build/cache` with its checksum (the NDK's own copy is older than the header). The scope is Vulkan 1.0 to 1.3, the
extensions of Android's Vulkan profiles, those that core took over, and the two debug extensions: 342 commands, 349
structs. ARM's EABI aligns 64-bit members as the 64-bit ABIs do, so a struct's two layouts differ only where it holds a
pointer, a `size_t`, a dispatchable handle or a function pointer, as nearly all do through `pNext`. `gen_vk.py` lays
each struct out for both, and writes 2,840 static assertions of every offset, size and alignment, which the build
compiles with the NDK's compilers for 32-bit ARM and arm64: a wrong offset stops the build. For each of 288 structs it
writes a converter in (the guest's struct into the host's, deep, into scratch memory of the call), and for the 105 that
can be answers a preparing one and one back; a `pNext` chain goes through a switch on `sType` in each direction, which
leaves out a struct it does not know, and logs it once, and ends at one that is not in the guest's memory or 64 structs
deep. Arrays are read only where the guest has all of their memory, so a count of garbage costs nothing. A pointer the
specification lets an app leave dangling where it is not used is read only where it is used, where that is known: a
secondary command buffer's inheritance, a pipeline's tessellation state with tessellation shaders, the states that only
rasterization uses where the pipeline rasterizes. Elsewhere it is read only where the guest has memory, and so is all
that the struct there points at, as a stale pointer can point at memory the app has and at garbage there; the driver
gets null otherwise, as some drivers read such pointers all the same. Non-dispatchable handles are 64
bits on both sides and pass as they are. Dispatchable ones (instances, physical devices, devices, queues, command
buffers) are numbers in a table of the bridge's, read without a lock, each with the dispatch table of its instance or
device; a queue or a command buffer goes with its device, a command buffer with its pool, and a queue has one handle
however many the driver gives for it. 316 commands are generated; the 24 written by hand in `vk_bridge.cpp` check the
extensions and layers an app asks for, cap the versions at 1.3 and the memory heaps at 2 GB, lend device memory to the
guest, keep one handle for each queue, and make the window surface from the app's window handle.
Calls that can wait for the GPU, or compile pipelines, are reentrant, as OpenGL ES's are.

`vkMapMemory` lends the driver's mapping to the guest (`Memory::lend`): the app reads and writes the driver's memory
itself, with no copies, as a coherent mapping needs, since the GPU reads it at a submit with no unmap in between. The
whole allocation is mapped at the first map and, up to 16 MB, stays so until it is freed, so a map again is the same
range, and mapping costs nothing after the first; a larger one gives its room back at the unmap, as a 32-bit driver
does. Where the guest's 4 GB have no room for all of it, only the part asked for is mapped.
The guest's `libvulkan.so` holds the stubs, exports what Android's does, and answers `vkGetInstanceProcAddr` and
`vkGetDeviceProcAddr` itself from a sorted table of names, once the host says it has that command for that instance or
device: an app gets null for a command that is not there, as on a phone. A debug messenger's callback is the app's code,
which a call that does not leave the translated code cannot run: its messages wait in the thread's own queue, a word of
the library says so, and each stub looks at that word when its call returns and has them handed over then, on the same
thread, with the command's result kept.

Whether the guest finds its `libvulkan.so` is the [`vulkan` setting](settings.md#vulkan)'s: the runtime's file lookup
has no such file where it is not offered. At `auto` packing decides (`apk.Input.Vulkan`): a 32-bit library that links
`libvulkan.so`, or Godot 4.0 to 4.3 by the version in its library, makes a fact in the packed settings file, `# vulkan:
...`, which the runtime reads. Of each library only the headers and the dynamic section are read, in place where it is
stored as it is and as a stream no further than them where it is compressed, and of Godot's its constants; in a test
build the libraries are the ones under their packed names in the 64-bit folder. A runtime with the bridge, which its bundle shows by the guest's `libvulkan.so`, has
another, `# reads: vulkan`, by which the tool and the app's own panel know that it reads the setting, however its build
is numbered; without it a value given to `vulkan` waits for a refresh. The bootstrap has a Godot 4 game draw with
OpenGL ES unless it is given Vulkan.

**Functions with nothing behind them** are all in one library, `libarm32absent.so`, which the guest's C library brings
along. So the linker finds them for an app linked to them, while `dlsym` on their own library does not, and an app that
can do without them takes its other way. If the linker misses even one name a library needs, that library does not load
at all: that is why `check_symbols.py` runs in the build, and a test loads libraries that refer to every one of them.

**Functions newer than the phone** go the same way. The guest's libmediandk has every function up to Android 16, and
`libarm32absent.so` has each of them too, answering as a phone without it. When the guest's libmediandk is loaded, its
constructor, which the linker runs before the call that loaded it returns, has the runtime ask the phone's library which
functions it has, and make those it lacks undefined in the guest's table of symbols, which every Android linker skips
(`hide_symbols.cpp`). The libraries loaded with it are bound by then: their calls reach the bridge, whose functions
answer as the stand-ins do where the phone has nothing to call. A library loaded later is bound to the stand-in, and
`dlsym` on libmediandk does not find the function, as on a phone of that version. Nor does `dlsym` of all libraries at
once (RTLD_DEFAULT), which would otherwise find the stand-in in a library the C library brought along: the libraries an
app loads get `arm32_dlsym` of `libarm32compat.so` in the place of the linker's own, which the runtime writes into the
linker's table of libdl's functions at the start (`guest/compat.c`). It looks a media name asked for in all libraries
at once up in libmediandk alone, which it loads for that if the app had not, as on a phone no other library has them,
and passes every other question to the linker's own by a jump that keeps the caller's address. An app that does not use
the media library costs nothing more at its start.

**Frame pacing** looks at what the screen showed instead of when the app swapped, where the phone reports it. The time
between swaps can be half a refresh off while every frame still gets its own refresh.

### Translations kept for the next start

With `codecache=on`, Dynarmic's arm64 back end hands each block it translates to `code_cache.cpp` as bytes
(`dynarmic-written-blocks.patch`): the code, the places in it that are linked, and every read the translation made, of
instructions, of whether memory is constant and of constants, each with its answer. They go to `code_cache/arm32on64/`
in the app's data folder, which Android empties when the app or Android is updated and keeps out of backups.

- **The file.** `NAME.blocks`, one for each process name, has a header with a CRC-32C of its own, a key, an index sorted
  by guest address, and the blocks, each with a CRC-32C over its address and its bytes. The key is the runtime's
  version, the GNU build id of `libarm32.so`, which holds Dynarmic, every setting that changes the code that is emitted,
  the processor's features and the page size. A file of another key, or one whose header is wrong, is removed when it is
  opened.
- **Taking a block.** A start maps the file. A block is taken when its bounds and its CRC are right and every read,
  asked again, gets the same answer; then it is linked as a block copied from another thread is
  ([how](../runtime/patches/dynarmic/README.md#blocks-that-threads-copy-from-one-another)). A block reaches what belongs
  to the process (the dispatcher, other blocks, the page table, the counts of exclusive stores) through its links and
  the registers the prelude sets, and linking writes the links anew. A block that holds such an address anywhere else, a
  coprocessor's, a host function's or a fallback of the emitter's, is not kept. Whatever is not taken is translated, so
  a damaged block is a miss and nothing else.
- **Writing.** A thread of the cache's own, at a lower priority, appends the new blocks to a log of this process,
  `NAME.PID.N.log`, and which of the file's blocks were taken: every half second while the start is busy, and once it
  has gone quiet only when a block is kept or taken. Nothing is merged while the app starts. Once the start has been
  quiet for ten seconds, and the logs it read and its own hold enough new blocks, or eight logs hold some, one process
  merges the file and the logs into a new file, under a lock, and renames it into place: the newest blocks first, those
  that went unused in the last eight merges dropped, at most 256 MB with the header and the index. The new file is
  written beside the old one (`NAME.blocks.PID.tmp`), and a process keeps the file it started with mapped, so a file
  that a merge replaced keeps its room until the processes that read it end. A start's log takes no more blocks once the
  logs there come to 64 MB together, so that a start can read them all; two processes of the app writing at once can
  each take that room, and a start that finds more reads none of them. Logs that only say which blocks were used wait
  for such a merge, the newest eight of them, and a merge that would add, replace or drop no block writes nothing. A
  process that ends leaves its log behind, and the next merge takes it in; a log that a running process of the app still
  writes, this one's included, is left to a later merge. The guest's `exit_group` writes what waits. A start that
  cannot make that thread (the process or its user at their most threads, or no memory for a stack) runs without the
  cache, as with `codecache=off`, and its session log says why.
- **Descriptors.** The app's code uses the process's descriptors and may close any of them. The cache's are moved above
  1000, opened for each write, and the guest's `close`, `dup2` and `dup3` refuse those and the session log's.

A test aid, which only a system property sets, translates every block anyway and compares it with the one in the file,
byte for byte; the session log counts those that are the same and those that differ:

```sh
adb shell setprop debug.arm32on64.codecache check
```

## A game controller

A [mapping](controller.md) is applied on the way between Android and the app. Apps take their input in one of two places,
and each place has the same code for it, written twice, in Java and in C++, and checked against the same cases
(`bootstrap/test/controller`): which file is right, and which touches each step of a controller makes.

- **An app of Java views** gets its input through each screen's window callback (`Window.Callback`). The bootstrap puts
  one of its own in front of each screen's (`Pad.java`), which hands the screen's callback touch events of the touch
  screen in place of the controller's keys and moves that the mapping takes (`Controls.Fingers`), before the app sees
  them.
- **A `NativeActivity` app** reads its input queue in its 32-bit code, through the runtime's libandroid
  (`input_bridge.cpp`). `AInputQueue_getEvent` hands it events of the runtime's own in place of the controller's keys
  and moves that the mapping takes, and every `AMotionEvent` getter answers for those; Android hears the keys it took as
  handled. A descriptor added to the queue's looper is readable while such events wait, for an app that reads one event
  each time its looper wakes. Android hands the queue each key the app does not take twice: a copy from before the
  input method sees it (`AKEY_EVENT_FLAG_PREDISPATCH`, which the app passes on unread), then the key itself. The mapping
  reads a key once, at its first copy, and the second goes where the first went (`pad::Copies`): read again, the up of
  a button with no place could find its controller gone and be kept from the game. The bootstrap's callback leaves
  these screens alone: Android gives their input to the queue before any callback.
- **The screen's own touches** are followed from the first, mapping or not, and go to the app as they are while no
  finger of the controller is down. Then both are rewritten into one stream: a finger of the controller's takes the
  lowest pointer id that none has, and one of the screen's keeps its own id unless the controller's has it, until it
  lifts. The controller's touches have the screen's coordinates as their raw ones, by where the decor view lies on the
  screen.
- **A controller's motion event** goes on with the axes the mapping takes at rest (a joystick's both, a direction's axis
  while it leans that way, a trigger's) and with the game's own answer. Of one the game did not take Android makes d-pad
  keys of the left stick and the hat (`FLAG_FALLBACK`, in `ViewRootImpl`): both places count them as Android does, from
  half way, in its order, let go of after an event the game took, and keep from the game those made of what the mapping
  takes, which must not press a place a second time.
- **What ends a gesture**: the window losing the focus, a new mapping or size, and for one controller alone, an up of
  one of its keys that Android canceled, or Android's cancel of its motion, which comes with the last values where a
  stick, the d-pad or a trigger is off rest as the controller goes or the focus leaves (before or after the notice of
  its going, and the same either way): what its keys hold ends, and with it what its sticks, d-pad and triggers hold
  where its motion events were the last read. Those fingers then go with `ACTION_CANCEL` where they are
  all the fingers down, or each with `FLAG_CANCELED` where others stay, the screen's or another controller's; so do the
  screen's own fingers where Android cancels their gesture while the controller's stay down. A
  controller that goes sends nothing more: the bootstrap hears of it (`InputManager.InputDeviceListener`) and lifts what
  its sticks, d-pad and triggers held, in the runtime through `Pad.controllerGone`, a native method the runtime
  registers. A key's up can go unread with the controller, where the kernel drops the device before Android's input
  reader gets to it, and Android 17 then sends no cancel either: a key of the controller whose down pressed a place and
  that is still down ends there as that cancel would end it. Both places keep, for each control, the numbers of the
  controllers whose keys hold it, so a place stays down while any of them does, and what comes of a controller that went
  (its up read late, the cancel Android sends of a key it still counts down as the focus goes) changes nothing, but
  where the key's down went to the game. Nor does a motion event of one: the notice of its going comes another way than
  its input, and can be first.
- **The window's size** turns fractions into pixels and picks the layout. The bootstrap reads the screen's decor view;
  the runtime asks the `NativeActivity` for it over JNI, on the app's main thread, as the window is laid out, changes
  size and gets the focus. The size of the window's buffers says nothing: an app may set its own.
- **The mapping** is read when the app starts taking input and each time its window gets the focus back, so that one
  made on the settings panel applies as the panel closes; and at a controller's event once the file is another, which
  `arm32on64 controls` has the provider write while the game is in front, looked at once in half a second at most.
  Without one, nothing on the way changes.

## Tests

| Where | What it shows |
|:---:|:---|
| `go test ./...` | every package, with a stand-in for adb that the test binary plays itself; packed apps are read with Android's own tools where the SDK is there |
| `internal/tui` | each screen against its picture in `testdata/golden`, in two sizes |
| `runtime/tests` | 32-bit programs for instructions, atomics, signals, threads, futexes and system calls, and Vulkan against the same program built for the host, run by the runtime on Linux and on the emulator |
| `runtime/tests/host`, `runtime/tools/gen_vk_test.py` | the parts with no phone in them, such as the steps of the frame rate, the file of kept translations and the Vulkan generator |
| `runtime/tests/jni`, `runtime/test_apps.sh` | JNI inside ART, the phone's codecs (compared with the same test built for the phone), Vulkan frames presented to a window, the drawing app with the performance HUD, and the Vulkan app, which links Vulkan and draws with the CPU where there is no driver |
| `bootstrap/test/controller` | a controller's mapping and the touches it makes, the cases that the runtime's host test, the bootstrap's and the tool's read alike |
| `tests/e2e.sh` | the command against an emulator: install, run, set, restart, update, report, and a controller, made through uinput by `tests/apps/pad`, pressing both test apps (on Android 8, whose shell may not make one, a gamepad's keys from Android's input command); and the Java test app's screen that loads a copy of its library by its path: at its first start the bootstrap's note and the report's summary name it as a start without the runtime, at its second the load goes through the runtime and the library answers |
| `scripts/check-image.sh` | the container image as a person runs it: its version, user and adb, an app packed in a folder of the person's as that person, the key in that folder and in a new volume, and `update` naming the image to pull; CI runs it on each processor's own machine |
| `tests/device_crashes.sh` | after a failed check on a device, which processes of Android's own crashed meanwhile; it changes no result |
| `app/test.sh` | the app's logic without its screens: the command's JSON and steps, file names, the verdict against the command's (`app/test/verdicts.json`), the words |
| `app/e2e.sh` | the app on an emulator, tapped through as a person does: an app packed and installed, a second file from a file manager's own screen, the app ended by Android on the way, a bundle with its expansion file, an app's panel and report, the key to the computer and back; on Android 11, that Android refuses it |

## A release

`make dist` builds the four executables with the runtime in them, packs each with its licenses, builds the app for the
phone, writes the installers with the version in them, and the checksums over all of it; two builds of the same commit
give the same archives, and the same app where both are signed with one key. `scripts/check-dist.sh` then opens them as
a person would. A tag runs all of CI, publishes the files that run built with the changelog's section as the notes, and
then downloads and runs each program and installer from the published release. The app is published only when it is
signed with the release's own key, whose certificate's SHA-256 is in `app/release-certificate.txt`: an app signed with a
key made for one build could never be updated by the next release. That file is one line, made once from the key:
`keytool -exportcert -keystore FILE -alias arm32on64 | sha256sum | cut -d ' ' -f 1`. The key is in two of the
repository's secrets, `ARM32ON64_APP_KEYSTORE_BASE64`, the PKCS#12 keystore, and `ARM32ON64_APP_KEYSTORE_PASSWORD`. A
tag on a tree without that line (`scripts/release-check.sh`), or with a secret missing or of another key
(`scripts/app-key-check.sh`), stops in its first minute. The release passes the two on to CI, whose build signs the app
with them on a tag; any other build has neither, and signs with a key made for it alone. A release of the command alone
goes out from a tree without `app/`.

The container image is made from those files too, not from the source: `docker/Dockerfile` takes the release's folder
as its context, holds the Linux archive for the image's processor against the checksums, and puts its program,
unchanged, on Debian with Debian's adb (`docker build -f docker/Dockerfile --build-arg VERSION=X.Y.Z dist/release` after
`make dist`). CI builds it for both processors and runs it on each. A tag pushes it, for linux/amd64 and linux/arm64,
as `ghcr.io/kanggu12/arm32on64:X.Y.Z` with a signed record of where it was built, and pulls it back without signing in
to run `scripts/check-image.sh` on it, before the release is published: the image a release names is there, and can be
pulled by anybody, when people read of it. `X.Y` and `latest` move to it once the release is out.
The labels and annotations naming this repository link the package to it. The image sets `ARM32ON64_IMAGE` to its own
name, and `update` there names the pull that brings a newer release in place of replacing a program that goes with
the container.
