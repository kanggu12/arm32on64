# Settings

Each packed app has its own settings. `--set KEY=VALUE` writes them in while packing, `arm32on64 set` changes them on
the phone, the interface offers them by their names, and the app's own [settings panel](#on-the-phone) changes them on
the phone itself.

| Key | Setting | What it does | Values | Default |
|:---:|:---|:---|:---:|:---:|
| [`framerate`](#frame-rate) | Frame rate | the rate frames are paced to | `auto`, a rate, `0`, `off` | `auto` |
| [`pacing`](#frame-rate) | Frame pacing | holds each frame for a whole number of refreshes | `on`, `off` | `on` |
| [`latency`](#latency) | Latency | `low` can show touches sooner | `normal`, `low` | `normal` |
| [`unityfps`](#unity-games) | Unity frame rate | raises a Unity game's own frame cap | `off`, `auto`, a rate | `off` |
| [`scale`](#picture) | Render scale | how large the app draws its picture, in percent of the screen's width and height | `auto`, `50` to `200` | `100` |
| [`upscale`](#picture) | Upscaling | what enlarges a picture drawn under 100 % | `fsr`, `nis`, `linear` | `fsr` |
| [`sharpness`](#picture) | Sharpness | how much `fsr` and `nis` sharpen | `0` to `100` | `50` |
| [`antialias`](#picture) | Anti-aliasing | smooths the stairs on slanted edges | `off`, `fxaa`, `smaa` | `off` |
| [`brightness`](#picture) | Brightness | the picture's brightness, in percent of what the app draws | `0` to `200` | `100` |
| [`contrast`](#picture) | Contrast | the picture's contrast, in percent of what the app draws | `0` to `200` | `100` |
| [`saturation`](#picture) | Saturation | the strength of the picture's colors, in percent of what the app draws; `0` leaves grays | `0` to `200` | `100` |
| [`accuracy`](#cpu-accuracy) | CPU accuracy | `exact` turns off the shortcuts in the CPU | `fast`, `exact` | `fast` |
| [`codecache`](#code-cache) | Code cache | keeps the app's translated code for its next start | `on`, `off` | `on` |
| [`hud`](#performance-hud) | Performance HUD | draws the frame rate, frame times and CPU use over the app | `on`, `off` | `off` |
| [`stats`](#logs) | Statistics | logs performance every five seconds | `on`, `off` | `off` |
| [`trace`](#logs) | Trace log | logs signals, library loads and calls to the phone | `on`, `off` | `off` |
| [`vulkan`](#vulkan) | Vulkan | gives the app's 32-bit code the phone's Vulkan; `auto` only where it cannot start without it | `auto`, `on`, `off` | `auto` |
| [`raisetarget`](#target-sdk) | Target SDK | raises a target SDK that new Android refuses; only while packing | `on`, `off` | `on` |

A rate is a whole number of frames a second, from 1 to 1000. Anything else in its place, such as `1e3` or `inf` in a
system property, counts as not set, and the session log says so.

## Frame rate

`framerate` is the rate an app is meant to run at. The app's window asks the display for that rate (Android 11 and
later), and when the display refreshes several times per frame all the same, `pacing` holds every frame for the same
number of refreshes: a 60 fps app on a 120 Hz display shows each frame for exactly two ([how that
looks](how-it-works.md#frames)).

- `auto` is 60. In a [Unity game](#unity-games) with `unityfps` on, it is the rate `unityfps` asks for: the
  display's own with `unityfps=auto`.
- A rate such as `30` or `120` sets it. It paces the frames an app makes and does not make it draw more of them: an
  app that limits itself to 30 stays there.
- `0`, or `off`, leaves the app's own pace alone.

```sh
arm32on64 set com.example.game framerate=120
```

## Latency

An app reads its touches when it begins a frame, and frames that are ready early wait for the display, one behind the
other: what the screen shows is that much older. With `latency=low` the runtime holds the app after each frame, so that
none wait in line and the next one begins as late as it can and still be ready: by what the last few hundred frames
took, and one refresh of the display before it is due at the latest. A frame that takes much longer than those before
it then shows late, where `normal` often has another one waiting that covers for it. After such a frame the next ones
begin at once, for longer each time it happens, and so do those of an app with no time to spare. Where frames do not
wait, it changes nothing: on a Galaxy S26 Ultra a light test app showed touches with `normal` within a millisecond or two
of `low`.

It takes `pacing`, under which the interface has it, and works where the app's 32-bit code shows its frames itself, as
the [picture settings](#picture) do.

```sh
arm32on64 set com.example.game latency=low
```

## Unity games

A Unity game sets a cap of its own, often 30 or 60 frames a second. `unityfps` raises it in games built with IL2CPP,
and puts it back within a second whenever the game sets its own again. Games built with Mono keep their cap;
`arm32on64 inspect` says which one a game is.

- `auto` goes by `framerate`: to its rate, or with both on `auto`, to the display's, up to 144.
- A rate such as `60` sets the cap to it.
- `off` leaves the game's cap alone.

With both on `auto`, the rate steps down through 144, 120, 90, 72 and 60 when the game does not keep up or the phone
reports that it is hot, and starts from the top again at the game's next start.

```sh
arm32on64 set com.example.game unityfps=auto
```

## Picture

The app draws its picture into a buffer, and the runtime puts that on the screen: at another size, with smoother edges
or in other colors. The app does not notice, and takes its touches and lays its screens out as before. With these
settings at their defaults there is no buffer, and the app draws straight to the screen.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/picture-dark.png">
    <img alt="One small part of an app's picture under eight settings, with every pixel of the screen enlarged. At scale 100 slanted edges are stairs without anti-aliasing, and even with fxaa, with smaa and at scale 200. At scale 50 linear is blurred with larger stairs, fsr is sharp with stairs, nis is sharper still with bright and dark rims along the edges, and fsr with smaa has sharp, even edges." src="assets/picture-light.png" width="100%">
  </picture>
</p>

- `scale` is the buffer's width and height in percent of the screen's. At `50` the GPU has a quarter of the pixels to
  draw, which helps a game that the GPU holds up and changes nothing where the CPU does. Above `100` the picture is
  drawn larger and averaged down, which smooths all of it, and takes more work: `200` is four times the pixels. On a
  Galaxy S26 Ultra a light test app's own GPU time for a frame went down to a third at `50` and up to almost five times
  at `200`, and it kept 60 frames a second with every picture setting.
- `scale=auto` starts at `100` and goes by the GPU. Where frames come late because the GPU takes too long for them, or
  the phone reports that it is hot, it goes down a step at a time, to `85`, `75`, `67` and `50`, and up again once the
  GPU has had room for ten seconds. Where the CPU holds the game up it stays as it is. With `unityfps=auto` the scale
  goes down before the frame rate does. It takes a phone that tells when its GPU is done with a frame; the
  [session log](#logs) has every step, or says that the phone does not.
- `upscale` says what enlarges a picture drawn under `100`: `fsr` is AMD's FidelityFX Super Resolution 1, `nis` NVIDIA
  Image Scaling, and `linear` mixes neighboring pixels, as a screen does by itself. The first two find edges and keep
  them sharp.
- `sharpness` is how much `fsr` and `nis` sharpen what they enlarge. High values draw bright rims around text, with
  `nis` sooner than with `fsr`: the same value sharpens more there.
- `antialias` smooths edges that look like stairs. `fxaa` is the quicker one and softens fine detail a little; `smaa`
  leaves text as it is and takes longer.
- `brightness`, `contrast` and `saturation` change the colors. `saturation=0` leaves grays.

```sh
arm32on64 set com.example.game scale=67 antialias=smaa
```

They work where the app's 32-bit code draws with OpenGL ES 2 or 3 and shows its frames itself, as Unity games do. An app
keeps its picture as it is when it draws with OpenGL ES 1 or without OpenGL ES, or when Java shows its frames through
`GLSurfaceView`, as in games made with Cocos2d-x. `smaa` and `nis` need OpenGL ES 3: an app that has only OpenGL ES 2
gets `fxaa` and `fsr` in their place. Where two OpenGL ES contexts draw one picture of a window together, only the part
of the one that shows it is seen, and in an app that uses program pipelines, of OpenGL ES 3.1, effects can be out of
place or of the wrong size at a `scale` other than `100`; both are rare. An app that keeps its compiled shaders compiles
them again at each start with a `scale` other than `100`, which can make it start more slowly. The [session log](#logs)
says what size each window is drawn at, and what took another's place.

## CPU accuracy

`fast` takes four shortcuts: the app's memory is read and written directly, NEON math runs with the arm64 default
floating-point mode, atomic instructions count the writes to each address in place of a lock that all threads share,
and the floating-point exception flags, which few programs read, are not kept. `exact` does all four as a 32-bit CPU
would. It is the first thing to try when an app computes something wrong or crashes in its own code. Where it changes
nothing, set it back, as it costs much of the speed: on a Galaxy S26, NEON math takes 21 times as long with it, an
atomic addition 37 times, and an app that counts references at every call, as one written in Objective-C does, runs at
a fifth of its speed. A value set on the phone stays when the app is packed and installed again; `accuracy=` takes it
back to the one it was packed with.

## Code cache

The runtime translates an app's 32-bit code into the phone's own as the app runs it, and a start spends a good part of
its time on that. With `codecache=on` the translations are kept, and the next start takes them in place of translating
the same code again, which saves most of that time. The first start writes them down, which costs it a few percent.

They are kept in the app's private folder for caches, `code_cache`, which Android empties when the app or Android is
updated and which backups leave out, `backup` and `move` too. `refresh`, a runtime of another version and other settings
for the CPU each start them anew. They take up to 256 MB in one file, its index included, and up to 64 MB more in the
logs of the starts since that file was written; those that the app has not run for a while are dropped. A new file is
written beside the old one, which keeps its room until the app's process that read it ends. Each translation is checked
before it is used: one that is cut off or damaged is left out and made anew, and the app runs as it would without it.
The [session log](#logs) says at each start how many translations came from earlier starts, and how many new ones were
kept.

The interface has it behind the CPU accuracy tile. On an x86-64 emulator the runtime translates anew at every start.

## Performance HUD

`hud=on` draws a small box at the top left of the app: the frame rate and the mean frame time, the frame times of the
last two seconds as a graph, where a frame that took more than one and a half times its share is amber, and the CPU use
of the app's process, where 100% is one core. It keeps clear of the status bar and a camera cut-out. It is drawn in
OpenGL ES 2 and 3.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/hud-dark.png">
    <img alt="The performance HUD, cut from a running app, with its parts named. The first line has the frame rate, the frames in the last second, and the mean frame time in milliseconds. Under it is a graph of the last two seconds, the newest at the right, as high as each frame took; two bars are amber, frames that took over 1.5 times their share. The last line is the CPU use of the app, where 100% is one core." src="assets/hud-light.png" width="100%">
  </picture>
</p>

## Logs

The runtime keeps the logs of an app's last three runs, at most 4 MB each, in
`/sdcard/Android/data/PACKAGE/files/arm32on64/`, and [`arm32on64 report`](commands.md#on-the-phone) collects them.

- Statistics, `stats=on`, adds numbers every five seconds: frame times, CPU use by thread, memory, system calls, sound.
  When no frame has come for eight seconds, or thirty before the first one, it also writes down where every thread
  stands.
- The trace log, `trace=on`, adds signals, library loads, and the calls into the phone's graphics, input and Java, and
  the same record of the threads.

## Vulkan

A 32-bit app draws with OpenGL ES or with Vulkan. The runtime has a stand-in for Android's Vulkan library,
`libvulkan.so`, whose calls go to the phone's own driver, as those of OpenGL ES do.

- `auto` gives it to an app that cannot start without it, as packing found: one of its 32-bit libraries links
  `libvulkan.so`, or it is a game made with Godot 4.0 to 4.3, which picks Vulkan on a phone that has it and has no
  OpenGL ES to fall back to. [`inspect`](commands.md#looking) says so before packing, packing lists it among its
  changes, and `list --json` says why in `vulkan`. Vulkan is the whole app's then, not the one library's: where the
  library that links it is a helper, for computing, say, the app's engine finds Vulkan too, and may draw with it. Every
  other app draws with OpenGL ES, as before.
- `on` gives it to every app. One that has both, as many Unity and Unreal games do, may then draw with Vulkan, and a
  game made with Godot 4 keeps the renderer it was made with, where it gets the OpenGL one otherwise.
- `off` gives it to none: an app that links it does not start, and one that looks for it goes on without it, as on a
  phone without Vulkan.

On Vulkan the frame rate and frame pacing, latency, the picture settings and the HUD do nothing: in this version they
work on OpenGL ES alone. The interface and the settings panel say so under them for an app that is given Vulkan. On a phone
without a Vulkan driver the app finds no instance or no GPU, as its 64-bit build would.

The app is told of Vulkan 1.0 to 1.3, as far as the phone has it, with the extensions of Android's Vulkan profiles and
those that Vulkan 1.1 to 1.3 took over, of no layers, and of memory heaps of at most 2 GB, all that a 32-bit app could
map. Its own validation layers do not load, its allocation callbacks are left for the driver's own allocator, as the
specification allows, and it gets no hardware buffers. Debug messengers work: a message reaches the app's callback on
the thread that caused it, once that call returns, and warnings and errors go to the [session log](#logs) too.

An app packed before 0.7.0 has a runtime that does not read `vulkan`, and none of the library. Its bootstrap does not
know the key either: `set` refuses a value for it and says to run [`refresh`](commands.md#packing-and-installing) first,
which keeps the app's data; the interface offers the refresh, and sets the value after it. A value that a device
property gives it waits for the refresh, as `list` shows, and the app's own settings panel, of the same version as its
runtime, does not offer it.

```sh
arm32on64 set com.example.game vulkan=on
```

## Target SDK

An app says which Android version it was written for, its target SDK. Android 14 refuses to install an app that
targets below 23, and Android 15 can refuse one below 24. Packing raises such a target to 24 and
[makes up for what that changes](how-it-works.md#what-packing-changes), all but
[files shared with other apps](compatibility.md#apps). `raisetarget=off` keeps the app's own, for a phone that
installs it. It is the one setting `arm32on64 set` does not take: pack the app again to change it.

At such an app's first start, newer Android still says that it was built for an older version. <kbd>OK</kbd> closes
that note for good. Back closes it for that time only: it comes again over each of the app's screens that opens, the
[settings panel](#on-the-phone) too.

Google Play Protect, on a phone that has it, asks about any app whose target is more than two versions below the phone's
Android: on Android 17 (SDK 37), a target below 35, as every target that packing raised is. The install waits for the
answer on the phone: <kbd>More details</kbd>, then <kbd>Install anyway</kbd>, and the phone confirms that it is you. It
asks once for each app; an update does not ask again. Raising the target that far would change how the app behaves too
much to make up for.

## On the phone

A long press on a packed app's icon shows **arm32on64 settings** beside the app's own shortcuts. It opens a panel over
the app, which goes on running beside it, with the settings, choices and words of the interface: in Korean on a phone
set to Korean, in English on any other, light or dark as the phone is. A choice is saved at once, where `arm32on64 set`
saves it, and `arm32on64 list` shows it.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/panel-dark.png">
    <img alt="A packed game on a phone held sideways, with the settings panel over its right half. The game, its performance HUD at the top left, stays in sight and dimmed beside the panel. The panel has the app's icon and name with arm32on64 settings under them, a Close button, and rows of settings: Frame rate, 30 fps, with a gray dot; Frame pacing, On; Picture, As the app draws; then CPU accuracy, whose arrow opens a page of its own, fading under the foot, with a thin bar at the side that shows more rows follow. At its foot it says that changes apply from the app's next start, and under that, after a gray dot, Not the default." src="assets/panel-light.png" width="100%">
  </picture>
</p>

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/panel-ko-dark.png">
    <img alt="The same panel on a phone set to Korean: the app's name, arm32on64 설정, 닫기, and the rows 프레임 레이트, 30 fps, with a gray dot; 프레임 페이싱, 켬; 화면, 앱이 그리는 그대로; then CPU 정확도, whose arrow opens a page of its own, fading under the foot. At its foot: 바꾼 설정은 앱을 다음에 시작할 때부터 적용됩니다, and under that, after a gray dot, 기본값과 다름." src="assets/panel-ko-light.png" width="100%">
  </picture>
</p>

Every setting is read once, when the app starts, so a choice applies from the app's next start. The foot of the panel
says how many choices wait for it, and <kbd>Restart</kbd> starts the app again with them. Opened while the app is not
running, the panel comes alone, and <kbd>Start</kbd> starts the app once the choices are made: started behind the panel
at once, the app would have read the old values.

Back, <kbd>Close</kbd> or a tap beside the panel closes it, and the app goes on as it was, in full screen if it was.
While Android's note that the app was built for an older version ([Target SDK](#target-sdk)) lies over the panel, the
first Back closes the note. The panel takes the app's orientation, so it never turns the screen.

A gray dot after a setting marks a value that is not the default, and a blue one a choice that waits for the app's next
start; the foot of the panel says so while a page shows one. A value held by a [system property](#which-value-wins)
shows in amber: the property goes over a choice made here until the device restarts or `arm32on64 set` removes it. A
value the runtime does not take, set as a property or written in the settings file by hand, shows as what the app runs
with instead: the default, or for a percentage past its ends the nearest end.

The last row, **Controller**, opens the page where a game controller's buttons and sticks get their places on the screen
([Game controllers](controller.md#on-the-phone)). What is set there applies as soon as the panel closes.

Target SDK is changed only by packing, and is not on the panel. On a phone that runs the app's 32-bit code itself no
setting is read: the app has no shortcut there, and the panel says so.

- **Android 7.0** has no shortcuts of an app's own. There, `arm32on64 set` and the interface change the settings, or
  `adb shell am start -n PACKAGE/arm32on64.Panel` opens the panel from a computer, as it does on any Android.
- **The app's own shortcuts** stay as they are. The settings shortcut comes after them, and is there only while the
  long-press menu, four places in most launchers, has room for it after them. An app that replaces its shortcuts takes
  it away until its next start.
- **Apps packed by 0.1.0 to 0.3.0** get the panel with [`arm32on64 refresh`](commands.md#packing-and-installing), and
  keep working without it. Apps packed by 0.4.0 or later have it.

The panel has no switch of its own: it does nothing until its shortcut or adb opens it.

## Which value wins

Each setting is read once, when the app starts, from the first of these that has it:

1. the property `debug.arm32on64.PACKAGE.KEY`, for one app
2. the property `debug.arm32on64.KEY`, for every packed app on the phone
3. the value `arm32on64 set` or [the panel on the phone](#on-the-phone) saved in the app's data
4. the value packed into the app
5. the default

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/values-dark.svg">
    <img alt="Which value of a setting wins, as five steps going down, with the performance HUD as the example. 1, the property for this app, is not set. 2, the property for every app, is not set. 3, saved on the phone with arm32on64 set or the settings panel, says on: it is the first with a value, and the app runs with it. 4, packed into the app, says off, and is not looked at. 5, the default, off, neither." src="assets/values-light.svg" width="100%">
  </picture>
</p>

Properties are for a quick try over adb. They are gone once the phone restarts, and an empty value removes one:

```sh
adb shell setprop debug.arm32on64.hud on
adb shell "setprop debug.arm32on64.hud ''"
```

The double quotes keep the two single ones for the phone, in every shell.

`arm32on64 set` removes a property that goes over a value it saves, one for every app too, and names it.
`arm32on64 list` shows what each app runs with, and `list --json` where each value comes from. The runtime takes a value
in any case, `Exact` as `exact`. That of an app packed by 0.1.0 to 0.3.0 takes `on`, `off` and the words for them in any
case, and other words only as they are written: it runs `accuracy=Exact` as `fast`, and `list` says so. A value that the
runtime does not take at all, such as `framerate=1e3` or `hud=maybe` set as a property, runs as the setting's default,
and a percentage past an end of its range, such as `scale=500`, as that end: `list` shows what it runs with. So does the
app's page in the interface: a value that is not the default is *from packing*, *set on this phone*, by `set`, the
interface or the panel, or *from a system property*. One just changed waits for <kbd>a</kbd>.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/screen-app-settings-dark.png">
    <img alt="An app's page in the interface, with one change to apply: Frame rate is set to 30 fps and not applied yet, Performance HUD is On since packing, and Frame pacing, Picture, CPU accuracy, Statistics, Trace log and Vulkan have their defaults. Beside them are the app, its device, its controller, which has no mapping, and that no report is saved yet." src="assets/screen-app-settings-light.png" width="100%">
  </picture>
</p>
