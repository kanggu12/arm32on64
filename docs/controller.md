# Game controllers

Many games of the 32-bit days have buttons on the screen and take nothing else. With a mapping, a game controller
presses them: each button, the sticks, the d-pad and the triggers of a Bluetooth or USB controller press a place on the
game's window, as a finger would.

- [What a mapping does](#what-a-mapping-does)
- [On the phone](#on-the-phone)
- [On the computer](#on-the-computer)
- [The file](#the-file)

## What a mapping does

- **A button** presses its place while it is held down, and lifts when it is let go. So do the four directions of the
  d-pad, and L2 and R2, whether the controller reports them as keys or as axes, from half way down.
- **A stick** is a joystick or four directions. As a joystick it holds a finger down at a center once it leans, moves
  the finger as far as it leans, out to a radius, and lifts it back in the middle, as a thumb does on a game's joystick
  of the screen. As four directions each of them presses a place of its own, like a button, from half way; a stick on
  a slant presses two.
- **Several at once** are several fingers, and the person's own fingers on the screen go to the game in the same stream,
  each with an id of its own: the game gets what it would get from a hand.
- **When the game's window loses the focus**, as the settings panel opens or the person goes to the home screen, what
  the controller holds lets go the way Android lets go of a touch it interrupts: the game hears the touch canceled, and
  a button of the screen's that acts as it is let go does nothing.
- **A controller that goes**, unplugged or out of battery, lets go of everything it held, sticks and triggers too. A
  button it held, or let go just as it went, lets go as a touch that is interrupted: the game hears it canceled, also
  where Android never tells of the release, as Android 17 does not when the release goes with the controller. What
  another controller holds stays down, and a place that two controllers hold lifts when the last of them lets go.
- **In both cases**, where other fingers stay down (the screen's, or another controller's), the fingers that end go up
  marked canceled one by one, as Android marks them; on Android 12 and older, or in a game that does not read that
  mark, such an end reads as a lift.
- **A control with no place** goes to the game as it did before. A game with its own support for controllers keeps it
  whole while it has no mapping, and arm32on64 brings none for any app: nothing changes until someone makes one.

A place is a fraction of the window: how far across from its left edge, and how far down from its top, so that a
mapping fits a screen of another size. A window wider than tall has a layout of its own, and one that is not has
another, made separately: a game's buttons lie elsewhere when it stands upright. A game that turns half way round keeps
its layout, and one shown in the shape that has no layout gets the controller as it is. A joystick's radius is a
fraction of the window's shorter side, so that it stays round.

It works where the runtime runs the app, in apps whose screens are Java views and in those built around
`NativeActivity` alike. A change applies at once: the game reads the mapping when it starts, when its window gets the
focus back, as the settings panel closes, and at the controller's next press after `arm32on64 controls` changed it. On
a phone that runs the app's 32-bit code itself there is none.

Like the settings, the mapping is kept in the app's private data, on the phone, and the [backups](commands.md#to-another-phone)
leave it out with them: another phone's screen may want other places. `controls --export` and `--import` take it there.

## On the phone

The [settings panel](settings.md#on-the-phone) over the game has **Controller** as its last row. It opens a page over
the whole screen, with the game dimmed under it and each place of the mapping where it presses, for the way the game's
window stands now: a key with an edge in the color of the words on it, which shows over a game of any color. The
system's bars that lie over the game are hidden there, and come back with a swipe from an edge, so that a place under
them can be picked up too. The bar of the page goes where no place lies under it: along the top, else as near the top or
the bottom as it fits, beside or between places, and narrower on a small screen; while a place is dragged it fades
almost away.

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/controller-dark.png">
    <img alt="A game held sideways under the controller's page, its picture dimmed and the system's bars hidden. Along the top, on frosted glass between two places at the corners: Back, Controller, sideways, and Drag a place to move it, or tap it for more, with Test and Clear. Over the game, raised round keys with an edge of their own, where a game has its buttons: Select at the top left and Start at the top right, R1 at the right edge, and A, B, X and Y as a diamond at the bottom right; at the bottom left a joystick, a ring with its knob L, ringed in blue as the selected place. Beside it, clear of the other places, its card: Left stick, Remove, a switch of Joystick and Four directions with Joystick chosen, and Radius 12 % between a minus and a plus." src="assets/controller-light.png" width="100%">
  </picture>
</p>

- **To place a control**, press it on the controller, then tap where it should press. A stick pushed out waits as its
  joystick; a d-pad and a trigger as the button they stand for. A control that has a place moves to the tap.
- **A place** can be dragged elsewhere. A tap on it opens its card, by it and clear of the other places where there is
  room: **Remove**, and for a stick **Joystick** or **Four directions**, which turns the joystick into four places
  around its center, or four places into a joystick at their middle, and the joystick's radius.
- **Test** lights each place up while the controller presses it, a joystick's knob where the stick holds the finger,
  and lets it go dark as the game would let it go, also when the controller goes.
  **Clear** removes every place of the layout shown, after it asks.
- **With a screen reader** each place is an item of its own, named with where it lies, which opens its card as a tap
  does and has actions to move it a step up, down, left or right. What to do next is said as it changes.

Each change is kept at once, where `arm32on64 controls` reads it, and the game takes it as the panel closes. The page
follows the phone's language, Korean or English:

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/controller-ko-dark.png">
    <img alt="The same page and places on a phone set to Korean: 뒤로, 컨트롤러 가로, 자리를 끌어서 옮기거나, 탭해서 더 바꾸세요, 테스트 and 모두 지우기 on the glass, and the card 왼쪽 스틱 with 지우기, a switch of 조이스틱 and 네 방향, and 반경 12 %." src="assets/controller-ko-light.png" width="100%">
  </picture>
</p>

## On the computer

**`arm32on64 controls PACKAGE`** shows an app's mapping:

```console
$ arm32on64 controls com.example.game
controller mapping of com.example.game on R5CX10ABCDE: 5 places in landscape
  landscape
    a             A                  88 %, 78 %
    b             B                  95 %, 60 %
    x             X                  80 %, 60 %
    start         Start              95 %, 8 %
    lstick        Left stick         16 %, 74 %, radius 14 %
```

`--export FILE` writes it to a file, `--import FILE` puts a file's in the place of the app's own, checked whole first,
and `--clear` removes it. `-` is standard output or input. A game that runs takes a change at its controller's next
press.

```sh
arm32on64 controls com.example.game --export game-controls.txt
arm32on64 controls com.example.game -s NEWPHONE --import game-controls.txt
```

In the [interface](commands.md#the-interface), <kbd>c</kbd> on an app's page shows its mapping, with <kbd>i</kbd> to
import, <kbd>e</kbd> to export and <kbd>x</kbd> to clear. `list --json` says how many places each app's mapping has.

## The file

Plain text, a line for each place, under the line of its layout:

```
# arm32on64 controller
landscape
a 0.880 0.780
b 0.950 0.600
start 0.950 0.080
lstick 0.160 0.740 0.140
portrait
a 0.500 0.900
up 0.150 0.700
down 0.150 0.850
```

- `landscape` starts the places for a window wider than tall, `portrait` those for the rest. Each comes once.
- A place is a control's name, then how far across the window it is and how far down, each from 0 to 1. A joystick has
  its radius after them, from 0.01 to 0.5 of the window's shorter side.
- A number is digits with a point, without a sign or an exponent, of at most 12 characters: `0.5`, `.5` and `1` are
  fine. Three decimals are kept.
- A control comes once in a layout, and a stick is a joystick or four directions there, not both.
- `#` starts a comment, to the end of its line. Names are read in any case of A to Z, and spaces and tabs part words.
- The file has at most 16 KB, 16,384 bytes. One that is wrong anywhere maps nothing: `controls --import` refuses it with
  its line.

| Name | Control | As Android reports it |
|:---:|:---|:---|
| `a` `b` `x` `y` | the four face buttons | `BUTTON_A`, `BUTTON_B`, `BUTTON_X`, `BUTTON_Y` |
| `l1` `r1` | the shoulder buttons | `BUTTON_L1`, `BUTTON_R1` |
| `l2` `r2` | the triggers | `BUTTON_L2`, `BUTTON_R2`, or `AXIS_LTRIGGER` and `AXIS_RTRIGGER` (`AXIS_BRAKE` and `AXIS_GAS`) |
| `l3` `r3` | a stick pressed in | `BUTTON_THUMBL`, `BUTTON_THUMBR` |
| `start` `select` | the buttons in the middle | `BUTTON_START`, `BUTTON_SELECT` |
| `up` `down` `left` `right` | the d-pad | `DPAD_UP` and the others, or `AXIS_HAT_X` and `AXIS_HAT_Y` |
| `lstick` `rstick` | a stick as a joystick | `AXIS_X` and `AXIS_Y`, and `AXIS_Z` and `AXIS_RZ` |
| `lstick-up` ... `rstick-right` | a stick as four directions: `-up`, `-down`, `-left`, `-right` | the same axes |

The game gets a controller's motion event with the axes a mapping takes at rest, and its other axes as they are: a
game that reads the right stick itself keeps it while the left one presses the screen. A stick or the d-pad as four
directions is taken only toward the directions that have a place. Android turns the left stick and the d-pad into d-pad
keys for a game that does not read them, and those go to the game the same way: with only `up` placed, the d-pad's down
still reaches it, and a mapping of the left stick leaves the d-pad's keys alone.
