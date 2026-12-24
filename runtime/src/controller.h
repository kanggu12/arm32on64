// A game controller that presses the screen: a mapping gives controls of a controller places on the game's window, and
// Pad turns what the controller does into the touches a person would make there. The mapping is the text file the
// bootstrap keeps (files/arm32on64/controller), read the same way by the bootstrap (Controls.java) and the tool
// (internal/core/controls.go); docs/controller.md describes it. This part has nothing of Android in it, so that it is
// built and tested on any machine (tests/host/controller_test.cpp); input_bridge.cpp hands it the app's events.
#pragma once

#include <cstdint>
#include <string>
#include <string_view>
#include <vector>

namespace arm32::pad {

// The controls a mapping can place, in the order the file lists them. A stick is a joystick (a finger held at a center
// and moved by the stick within a radius) or four directions, each pressed like a button.
enum Control : int {
    kA, kB, kX, kY, kL1, kR1, kL2, kR2, kL3, kR3, kStart, kSelect,
    kUp, kDown, kLeft, kRight,
    kLStick, kLStickUp, kLStickDown, kLStickLeft, kLStickRight,
    kRStick, kRStickUp, kRStickDown, kRStickLeft, kRStickRight,
    kControls
};

// Each control's name in the file, by Control.
extern const char* const kNames[kControls];

// The two shapes of window a mapping has a layout for: wider than tall, and not.
enum Shape : int { kLandscape, kPortrait, kShapes };
extern const char* const kShapeNames[kShapes];

// A control's place: fractions of the window's width (x) and height (y), from 0 at the left or top to 1; for a stick
// as a joystick also its radius, a fraction of the window's shorter side. set is false for a control with no place.
struct Point {
    bool set = false;
    float x = 0, y = 0, r = 0;
};

// The places of one shape of window, by Control.
struct Layout {
    Point at[kControls];
    // How many controls have a place.
    int count() const;
};

// A whole mapping: a layout for each shape.
struct Mapping {
    Layout shape[kShapes];
    // How many places in all; 0 is no mapping.
    int count() const { return shape[kLandscape].count() + shape[kPortrait].count(); }
};

// The longest mapping file read, in bytes: what a mapping of every control in both shapes takes is about a kilobyte.
constexpr std::size_t kMostText = 16384;
// The longest number in it, in characters: three decimals are kept.
constexpr std::size_t kMostDigits = 12;

// Reads a mapping file into `out`. Returns "" when the whole of it is right, or what is wrong, with its line's number,
// in the same words as the bootstrap and the tool: a file that is wrong anywhere maps nothing.
std::string parse(std::string_view text, Mapping& out);

// The mapping as the file is written: every place with three decimals, the shapes and controls in their order.
std::string format(const Mapping& m);

// Android's numbers that a controller is read by (android/keycodes.h, android/input.h), here so that this part needs no
// Android header.
namespace android {
// A gesture's finger that goes away without being lifted (MotionEvent.FLAG_CANCELED).
constexpr int kFlagCanceled = 0x20;
// The copy of a key that a NativeActivity's queue has before the input method sees the key (AKEY_EVENT_FLAG_PREDISPATCH,
// one of Android's own flags that the NDK's headers leave out).
constexpr int kFlagPredispatch = 0x20000000;
constexpr int kKeyDpadUp = 19, kKeyDpadDown = 20, kKeyDpadLeft = 21, kKeyDpadRight = 22;
constexpr int kKeyA = 96, kKeyB = 97, kKeyX = 99, kKeyY = 100, kKeyL1 = 102, kKeyR1 = 103, kKeyL2 = 104, kKeyR2 = 105;
constexpr int kKeyThumbL = 106, kKeyThumbR = 107, kKeyStart = 108, kKeySelect = 109;
// Motion actions, and where an action's pointer index sits in it.
constexpr int kDown = 0, kUp = 1, kMove = 2, kCancel = 3, kPointerDown = 5, kPointerUp = 6, kIndexShift = 8;
}  // namespace android

// The control a key of a controller is, or -1 for a key that is none.
int control_of_key(int keycode);

// What a controller's sticks, d-pad and triggers read in one event, as Android reports them for a standard controller:
// the left stick on AXIS_X and AXIS_Y, the right one on AXIS_Z and AXIS_RZ, the d-pad on AXIS_HAT_X and AXIS_HAT_Y,
// and each trigger on its own axis or as brake and gas (the larger of the two). -1 to 1, the triggers 0 to 1.
struct Axes {
    float lx = 0, ly = 0, rx = 0, ry = 0, hx = 0, hy = 0, lt = 0, rt = 0;
};

// The axes of Axes a mapping takes in an event, which the game then reads as at rest: a stick's both while it is a
// joystick, and of a stick or the hat as four directions, an axis while it leans toward a direction that has a place;
// a trigger's while it has one. What leans toward a direction without a place goes to the game as it is.
enum AxisBit : unsigned {
    kAxisLX = 1, kAxisLY = 2, kAxisRX = 4, kAxisRY = 8, kAxisHX = 16, kAxisHY = 32, kAxisLT = 64, kAxisRT = 128
};

// A finger of a touch: its pointer id and where it is, in the window's pixels.
struct Finger {
    int id = 0;
    float x = 0, y = 0;
};

// A touch event as the game gets it: Android's action, the index of the finger it is about (for a finger that comes
// down or goes up while others stay), the time of the gesture's first finger and of this event, and every finger down,
// in the order of their ids.
struct Touch {
    int action = android::kMove;
    int index = 0;
    // kFlagCanceled on a finger that goes up without being lifted, where others stay.
    int flags = 0;
    std::int64_t down_time = 0, time = 0;
    std::vector<Finger> fingers;
};

// The touches a mapping makes of a controller, merged with the person's own on the screen into one stream of events,
// as the game would get from fingers. A controller's finger takes the lowest pointer id that none has; a finger of the
// screen keeps the id it comes with unless one of the controller's has it, and takes the lowest free one then, until it
// lifts. While no finger of the controller is down and none of the screen's has another id, the screen's events go to
// the game as they are. Not thread-safe: one caller at a time.
class Pad {
public:
    // The mapping to go by; the controller's fingers lift first.
    void set_mapping(const Mapping& m, std::int64_t time, std::vector<Touch>& out);
    // The window's size in pixels, which picks the layout and turns places into pixels; the controller's fingers lift
    // first when the layout changes.
    void set_window(float width, float height, std::int64_t time, std::vector<Touch>& out);
    // Whether the layout for the window as it is has any place: with none, the controller goes to the game as it is.
    bool active() const;
    // A key of a controller going down or up; device is the controller's, as Android numbers it. Returns true when the
    // mapping takes the key: the game does not get it.
    bool key(int keycode, bool down, int device, std::int64_t time, std::vector<Touch>& out);
    // A key's up that Android canceled (FLAG_CANCELED), as it does for a key down when the window loses the focus or the
    // controller goes: what that controller's keys hold goes as an interrupted gesture's does (end). Returns true when
    // the mapping takes the key.
    bool cancel(int keycode, int device, std::int64_t time, std::vector<Touch>& out);
    // The controller `device` went (unplugged, out of battery). The up of a key it held can go with it, unread, and
    // Android 17 then sends none, not even a cancel: a key of it whose down the mapping took and that is still down ends
    // as Android's cancel of it would end it (cancel), and what other controllers hold stays down. What comes of the
    // controller after, its up read late or Android's cancel of a key it still counts down as the focus goes, changes
    // nothing, but where the key's down went to the game.
    void unplugged(int device, std::int64_t time, std::vector<Touch>& out);
    // The axes of a controller's motion event, from the controller `device`. Returns the axes the mapping takes in it
    // (mask), which the game reads at rest. One of a controller that went, come after Android told of its going (the two
    // come different ways), presses and lifts nothing.
    unsigned axes(const Axes& a, int device, std::int64_t time, std::vector<Touch>& out);
    // Android's cancel of a controller's motion (ACTION_CANCEL, with the last values), which it sends where a stick, the
    // d-pad or a trigger is off rest as the controller goes, and as the focus leaves the window: what that controller
    // holds goes as an interrupted gesture's does (end), as with Android's cancel of one of its keys. The notice of its
    // going comes another way and may be first or after: the hold ends once, the same either way. The controller does
    // not count as gone, as the focus may be all that went. Returns the axes the mapping takes in it (mask), which the
    // game reads at rest.
    unsigned axes_canceled(const Axes& a, int device, std::int64_t time, std::vector<Touch>& out);
    // The axes the mapping takes in an event with these values (AxisBit).
    unsigned mask(const Axes& a) const;
    // The controller went (unplugged, out of battery): what its sticks, d-pad and triggers held lifts, as no event of it
    // comes any more to say they came back to rest.
    void gone(std::int64_t time, std::vector<Touch>& out);
    // What the game answered to a controller's motion event, as Android goes on with it: one it did not take, a move,
    // Android turns into d-pad keys of its own (FLAG_FALLBACK) where the left stick or the hat crosses half way; after
    // one it took, or one that is not a move, Android lets go of those keys (their ups follow) and starts from rest.
    void unhandled(const Axes& a);
    void handled();
    // A d-pad key Android made so (keycode, down or up, and whether a down repeats). Returns true when the mapping takes
    // what made it, which the game then does not get: the left stick as a joystick, or a direction of it or of the hat
    // that has a place. A key whose down was taken has its repeats and its up taken too.
    bool fallback(int keycode, bool down, bool repeat);
    // A touch of the screen's. Returns true when it is merged: the game gets `out` in its place. False: it goes to the
    // game as it is.
    bool touch(const Touch& real, std::vector<Touch>& out);
    // The window lost the focus, and with it the rest of what the controller does: its fingers go away as an interrupted
    // gesture's do (a cancel, where the screen has no finger down, else each one up as canceled), and every control counts
    // as let go.
    void release(std::int64_t time, std::vector<Touch>& out);
    // Whether a controller is one that went (unplugged): what comes of it changes nothing.
    bool went(int device) const;
    // Whether a control is held down now, for a test of the mapping.
    bool held(Control c) const { return !holders_[c].empty() || moved_[c]; }

private:
    // A finger down: its id in the stream to the game, where it is, and whose it is: a control's (control >= 0), or the
    // screen's, by the id the screen gave it.
    struct Slot {
        int id;
        float x, y;
        int control;
        int real;
    };

    const Layout& layout() const { return mapping_.shape[shape_]; }
    // A control's place in pixels.
    void place(Control c, float& x, float& y) const;
    // Whether a control's state changed, pressing or lifting its finger.
    void update(Control c, std::int64_t time, std::vector<Touch>& out);
    // What one controller's keys hold goes as an interrupted gesture's does, and with them what its sticks, d-pad and
    // triggers hold where its motion events were the last read: the fingers of places no other controller holds too go,
    // with a cancel where they are all the fingers down, else each up as canceled; its keys count as let go.
    void end(int device, std::int64_t time, std::vector<Touch>& out);
    // The sticks, the hat and the triggers as they read now (axes).
    unsigned sticks(const Axes& a, std::int64_t time, std::vector<Touch>& out);
    // A stick's joystick from its two axes.
    void stick(Control c, float x, float y, std::int64_t time, std::vector<Touch>& out, bool& moved);
    // A stick's four directions, or a d-pad's, from its two axes, with a threshold to press and a lower one to let go.
    void directions(Control up, float x, float y, float press, float let_go, std::int64_t time, std::vector<Touch>& out);
    // A trigger read as a button.
    void trigger(Control c, float v, std::int64_t time, std::vector<Touch>& out);
    // Fingers of the controller.
    void press(int control, float x, float y, std::int64_t time, std::vector<Touch>& out);
    void lift(int control, std::int64_t time, std::vector<Touch>& out);
    // The event with every finger as it is now.
    Touch now(int action, int index, std::int64_t time) const;
    int free_id() const;
    int index_of(const Slot* s) const;
    Slot* control_slot(int control);
    Slot* real_slot(int real);
    // Whether the screen's events are rewritten: a finger of the controller is down, or one of the screen's has another id.
    bool merging() const;

    Mapping mapping_;
    Shape shape_ = kLandscape;
    float width_ = 0, height_ = 0;
    // What holds each control down: the keys of controllers, by their numbers (the place stays down while any of them
    // does), or an axis past its threshold.
    std::vector<int> holders_[kControls];
    bool moved_[kControls] = {};
    // Whether each stick's joystick finger is down, and the controller whose motion events were read last, whose axes
    // those are.
    bool engaged_[2] = {};
    int sticks_from_ = -1;
    // Keys whose down the mapping took and which counted as let go since (release), by their controllers: their repeats
    // and ups change nothing. Keys whose down went to the game, by their controllers: their ups go there too.
    std::vector<int> let_go_[kControls];
    std::vector<int> game_[kControls];
    // The controllers that went, the last few of them.
    std::vector<int> gone_;
    // Android's d-pad keys made of the left stick and the hat: where it holds each of their axes (x and y of the stick,
    // x and y of the hat: -1, 0 or 1), the downs it made and the game has not had yet, in order (direction: up, down,
    // left, right; and whether the mapping takes it), and whether the last down of each direction was taken.
    int android_[4] = {};
    struct Made {
        int direction;
        bool take;
    };
    std::vector<Made> made_;
    bool held_[4] = {};
    // The fingers down, in the order of their ids.
    std::vector<Slot> slots_;
    std::int64_t down_time_ = 0;
};

// What both copies of a key in a NativeActivity's queue (Copies) read alike: its controller, code, action and repeat,
// and its two times.
struct KeyCopy {
    int device = 0, keycode = 0, action = 0, repeat = 0;
    std::int64_t down_time = 0, time = 0;
    bool operator==(const KeyCopy&) const = default;
};

// A NativeActivity's queue has each key twice where the app does not take it at once: first a copy from before the
// input method sees the key (android::kFlagPredispatch), which the app passes on unread (AInputQueue_preDispatchEvent),
// then the key itself. A key taken at its first copy is handled for Android, and its second never comes. The mapping
// reads each key once, at its first copy: the second copy of one whose first went to the game goes there too, unread.
// Read twice, the first copy of an up took away the mark of a key whose down went to the game (Pad::key), and the key
// itself, where its controller went in between, found none: the game never got the up. An app of Java views has one
// copy of each key; this is the runtime's alone. Not thread-safe: one caller at a time.
class Copies {
public:
    // A key's first copy went to the game: its second goes there too.
    void first(const KeyCopy& k);
    // Whether a key is the second copy of one whose first went to the game; it is forgotten then.
    bool second(const KeyCopy& k);
    // The queue went: no second copy comes of those waiting.
    void clear() { waiting_.clear(); }

private:
    // First copies whose second has not come, the last few: a second copy comes soon after its first, or never, where
    // the input method took the key.
    std::vector<KeyCopy> waiting_;
};

}  // namespace arm32::pad
