// libandroid for the guest, part two: loopers, input queues and input events, what a native app's event loop uses
// (android_native_app_glue, and apps with loops of their own).
//
// Guest code hands a looper a 32-bit data pointer with each file descriptor it adds; the host looper keeps it as a host
// pointer whose value is that guest address, and gives it back the same way. A guest callback for a descriptor is
// called by a host function that stands in for it, with the guest's function and data. The poll functions are reentrant
// (guest/libandroid.list marks them): they may run those guest callbacks, and while they wait, the guest thread is free
// for its signals.
//
// With a controller's mapping (controller.h), the input queue hands the guest touches in place of the controller's keys
// and moves that the mapping takes: events of the runtime's own, which every getter answers for, merged with the screen's
// touches into one stream. A controller's motion event that the mapping takes an axis of goes to the guest with that
// axis at rest; the d-pad keys Android makes of one the guest did not take (FLAG_FALLBACK) go to the guest only where the
// mapping does not take what made them.
#include "android_numbers.h"
#include "controller.h"
#include "gl_bridge.h"
#include "looper_callbacks.h"
#include "own_fds.h"
#include "pacing.h"
#include "pad_input.h"
#include "settings.h"

#include <android/input.h>
#include <android/keycodes.h>
#include <android/looper.h>
#include <atomic>
#include <deque>
#include <fcntl.h>
#include <map>
#include <mutex>
#include <sys/eventfd.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include <unordered_map>
#include <unordered_set>

namespace arm32 {

namespace {

#define H(kind, x) handles().get(HandleKind::kind, x)
#define PUT(kind, x) handles().put(HandleKind::kind, x)

// A guest data pointer as the host pointer the host looper keeps, and back: the value is the guest address.
void* as_host(std::uint32_t g) { return reinterpret_cast<void*>(static_cast<std::uintptr_t>(g)); }
std::uint32_t as_guest(void* p) { return static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(p)); }

// ---- guest callbacks for loopers and input queues

struct GuestCallback {
    gaddr fn;
    gaddr data;
};

// By the number the host has for each (looper_callbacks.h), and the number each owner's last registration has. Under one
// lock: any thread may add or remove a descriptor.
std::mutex g_callbacks_lock;
std::map<std::uintptr_t, GuestCallback> g_callbacks;
std::map<std::pair<const void*, int>, std::uintptr_t> g_callback_owners;

// Called by the host looper inside a poll, on the thread that polls: a guest thread, in a reentrant host function, so
// guest code may run here. Its result says whether to keep the descriptor (1) or remove it (0).
int call_guest_callback(int fd, int events, void* p) {
    GuestCallback cb;
    {
        std::lock_guard<std::mutex> l(g_callbacks_lock);
        auto it = g_callbacks.find(reinterpret_cast<std::uintptr_t>(p));
        // Removed, or replaced, after the looper had found the descriptor ready: no longer for it to call, nor for this to
        // take away.
        if (it == g_callbacks.end()) return 1;
        cb = it->second;
    }
    Thread* t = Guest::get().try_current();
    // No guest thread (a looper polled by host code alone): the descriptor goes, as nothing could serve it.
    if (!t) return 0;
    return static_cast<int>(static_cast<std::uint32_t>(t->call(cb.fn, {static_cast<std::uint32_t>(fd), static_cast<std::uint32_t>(events), cb.data})));
}

}  // namespace

LooperCallback add_looper_callback(gaddr fn, gaddr data) {
    if (!fn) return {nullptr, as_host(data)};
    std::lock_guard<std::mutex> l(g_callbacks_lock);
    static std::uintptr_t next = 1;
    g_callbacks[next] = {fn, data};
    return {&call_guest_callback, reinterpret_cast<void*>(next++)};
}

void keep_looper_callback(const LooperCallback& cb, const void* owner, int fd) {
    drop_looper_callback(owner, fd);
    if (!cb.fn) return;
    std::lock_guard<std::mutex> l(g_callbacks_lock);
    g_callback_owners[{owner, fd}] = reinterpret_cast<std::uintptr_t>(cb.data);
}

void drop_looper_callback(const LooperCallback& cb) {
    if (!cb.fn) return;
    std::lock_guard<std::mutex> l(g_callbacks_lock);
    g_callbacks.erase(reinterpret_cast<std::uintptr_t>(cb.data));
}

void drop_looper_callback(const void* owner, int fd) {
    std::lock_guard<std::mutex> l(g_callbacks_lock);
    auto it = g_callback_owners.find({owner, fd});
    if (it == g_callback_owners.end()) return;
    g_callbacks.erase(it->second);
    g_callback_owners.erase(it);
}

namespace {

// ---- loopers

// The table gives the same pointer the same handle: a thread that asks again gets the handle it got before.
std::uint64_t a_ALooper_forThread(Thread&) { return PUT(kLooper, ALooper_forThread()); }
std::uint64_t a_ALooper_prepare(Thread& t) {
    Words w{t};
    return PUT(kLooper, ALooper_prepare(static_cast<int>(w.u32())));
}
std::uint64_t a_ALooper_acquire(Thread& t) {
    Words w{t};
    ALooper_acquire(static_cast<ALooper*>(H(kLooper, w.u32())));
    return 0;
}
std::uint64_t a_ALooper_release(Thread& t) {
    Words w{t};
    // The handle stays: other references to the looper may remain, and its thread keeps it.
    ALooper_release(static_cast<ALooper*>(H(kLooper, w.u32())));
    return 0;
}
std::uint64_t a_ALooper_wake(Thread& t) {
    Words w{t};
    ALooper_wake(static_cast<ALooper*>(H(kLooper, w.u32())));
    return 0;
}
// Descriptors are the host's own (syscalls.cpp): only the callback and data need standing in for.
std::uint64_t a_ALooper_addFd(Thread& t) {
    Words w{t};
    auto* looper = static_cast<ALooper*>(H(kLooper, w.u32()));
    const auto fd = static_cast<int>(w.u32());
    const auto ident = static_cast<int>(w.u32());
    const auto events = static_cast<int>(w.u32());
    const gaddr fn = w.u32();
    const gaddr data = w.u32();
    const LooperCallback cb = add_looper_callback(fn, data);
    const int r = ALooper_addFd(looper, fd, ident, events, cb.fn, cb.data);
    // Refused (no callback and a looper that takes only those), an earlier registration stays as it was.
    if (r == 1) keep_looper_callback(cb, looper, fd);
    else drop_looper_callback(cb);
    return static_cast<std::uint32_t>(r);
}
std::uint64_t a_ALooper_removeFd(Thread& t) {
    Words w{t};
    auto* looper = static_cast<ALooper*>(H(kLooper, w.u32()));
    const auto fd = static_cast<int>(w.u32());
    const int r = ALooper_removeFd(looper, fd);
    drop_looper_callback(looper, fd);
    return static_cast<std::uint32_t>(r);
}

// Both polls write the descriptor and events where the guest asked (host ints in guest memory) and the data, a guest
// pointer, into the guest's 32-bit word.
template <class Poll>
std::uint64_t poll(Thread& t, Poll fn) {
    Words w{t};
    const auto timeout = static_cast<int>(w.u32());
    auto* out_fd = static_cast<int*>(guest_ptr(w.u32()));
    auto* out_events = static_cast<int*>(guest_ptr(w.u32()));
    const gaddr out_data = w.u32();
    void* data = nullptr;
    const int r = fn(timeout, out_fd, out_events, &data);
    if (out_data) *gmem().ptr<std::uint32_t>(out_data) = as_guest(data);
    return static_cast<std::uint32_t>(r);
}
std::uint64_t a_ALooper_pollOnce(Thread& t) { return poll(t, ALooper_pollOnce); }
std::uint64_t a_ALooper_pollAll(Thread& t) {
// The form android_native_app_glue calls, which newer host headers mark deprecated (it can miss a wake).
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    return poll(t, ALooper_pollAll);
#pragma clang diagnostic pop
}

// ---- a controller's mapping

// A touch the runtime hands the guest: one the mapping makes of a controller, or the screen's own merged with those. The
// screen's event it stands for, if any, is finished with the guest's answer when the guest finishes this one.
struct VirtualEvent {
    pad::Touch touch;
    std::int32_t device = 0;
    AInputEvent* real = nullptr;
};

// Everything below, under one lock: the guest's input thread reads events, the app's main thread tells of the window
// and the focus.
std::mutex g_pad_lock;
pad::Pad g_pad;
// Whether a mapping with places was read in this process: until then every event goes to the guest as it is, and no
// getter looks further.
std::atomic<bool> g_pad_on{false};
// The mapping file's text as last read, to say in the log when it changes.
std::string g_pad_text;
bool g_pad_read = false;
// Events made and waiting for the guest's next call to AInputQueue_getEvent, in order: virtual ones, and the
// controller's own motion events, which go after the touches made of them.
std::deque<const void*> g_pending;
// The runtime's events the guest holds now, and the controller's events that go after touches made of them, with the
// axes the mapping takes in each (none, for one whose touches lifted what it held).
std::unordered_set<const void*> g_virtual;
std::unordered_map<const void*, unsigned> g_masked;
// How many of those two the guest holds: while none, the getters ask nothing more.
std::atomic<int> g_held{0};
// The screen's device, from its last touch, and how far its raw coordinates lie from the window's, from the window's
// place on the screen and each touch: what the runtime's touches say of themselves.
std::int32_t g_touch_device = 0;
// The controller of the last motion event of a stick, the d-pad or a trigger: the one whose going lifts what they held.
std::int32_t g_stick_device = -1;
// The keys whose first copy, from before the input method, went to the guest: their second copy, the key itself, goes
// there too without being read again (pad::Copies).
pad::Copies g_copies;
float g_raw_dx = 0, g_raw_dy = 0;

// The queue the guest reads, its looper, and a descriptor added to that looper with the queue's ident, callback and
// data, which is readable while events wait: a guest that reads one event each time its looper wakes gets them too.
AInputQueue* g_queue = nullptr;
ALooper* g_looper = nullptr;
int g_ident = 0;
LooperCallback g_queue_cb{nullptr, nullptr};
int g_wake = -1;

// Now, on the clock of Android's input events (CLOCK_MONOTONIC), in nanoseconds: the time of the touches the runtime
// makes without an event of the controller's, as its fingers lift.
std::int64_t now_ns() {
    timespec ts{};
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return static_cast<std::int64_t>(ts.tv_sec) * 1000000000 + ts.tv_nsec;
}

// The descriptor that wakes the looper, made and added once there is a mapping and a looper. g_pad_lock is held.
void wake_add() {
    if (!g_pad_on.load() || !g_looper || g_wake >= 0) return;
    const int fd = eventfd(0, EFD_NONBLOCK | EFD_CLOEXEC);
    if (fd < 0) return;
    // Above where the guest's own descriptors are, and kept from its close.
    const int high = fcntl(fd, F_DUPFD_CLOEXEC, 1000);
    close(fd);
    if (high < 0) return;
    own_fd(high, true);
    if (ALooper_addFd(g_looper, high, g_ident, ALOOPER_EVENT_INPUT, g_queue_cb.fn, g_queue_cb.data) != 1) {
        own_fd(high, false);
        close(high);
        return;
    }
    g_wake = high;
}

void wake_remove() {
    if (g_wake < 0) return;
    if (g_looper) ALooper_removeFd(g_looper, g_wake);
    own_fd(g_wake, false);
    close(g_wake);
    g_wake = -1;
}

// Readable while events wait, and not once they are all taken. g_pad_lock is held.
void wake_set() {
    if (g_wake < 0) return;
    std::uint64_t n = 0;
    if (g_pending.empty()) {
        while (read(g_wake, &n, sizeof n) > 0) {
        }
    } else {
        n = 1;
        (void)!write(g_wake, &n, sizeof n);
    }
}

// The touches made, as events waiting for the guest; the first stands for `real` where there is one. g_pad_lock is held.
void enqueue(std::vector<pad::Touch>& touches, AInputEvent* real) {
    for (pad::Touch& t : touches) {
        auto* v = new VirtualEvent{std::move(t), g_touch_device, real};
        real = nullptr;
        g_pending.push_back(v);
        g_virtual.insert(v);
        g_held.fetch_add(1);
    }
    touches.clear();
}

// The mapping file, in the app's data folder where the bootstrap keeps it.
std::string mapping_file() {
    for (const std::string& folder : app_data_folders()) {
        std::string path = folder + "/files/arm32on64/controller";
        if (access(path.c_str(), F_OK) == 0) return path;
    }
    return {};
}

// What tells one mapping file from the next: the bootstrap writes a new file and renames it over the old one.
struct FileId {
    ino_t inode = 0;
    off_t size = 0;
    std::int64_t mtime = 0;
    bool operator==(const FileId& o) const { return inode == o.inode && size == o.size && mtime == o.mtime; }
};
FileId g_file_id;
// When the file was last looked at, on the clock of input events.
std::int64_t g_file_looked = 0;

FileId file_id() {
    FileId id;
    struct stat st{};
    const std::string path = mapping_file();
    if (!path.empty() && stat(path.c_str(), &st) == 0) {
        id.inode = st.st_ino;
        id.size = st.st_size;
        id.mtime = static_cast<std::int64_t>(st.st_mtim.tv_sec) * 1000000000 + st.st_mtim.tv_nsec;
    }
    return id;
}

// The mapping file, as the bootstrap keeps it in the app's data, read again: a new mapping goes in place of the one before,
// whose fingers lift. "" where there is none. g_pad_lock is held.
void read_mapping(std::vector<pad::Touch>& out) {
    std::string text;
    g_file_id = file_id();
    for (const std::string& folder : app_data_folders()) {
        const int fd = open((folder + "/files/arm32on64/controller").c_str(), O_RDONLY | O_CLOEXEC);
        if (fd < 0) continue;
        char buf[4096];
        // One byte more than a mapping may have, which parse refuses.
        for (ssize_t n; text.size() <= pad::kMostText && (n = read(fd, buf, sizeof buf)) > 0;) text.append(buf, static_cast<std::size_t>(n));
        close(fd);
        break;
    }
    if (g_pad_read && text == g_pad_text) return;
    const bool first = !g_pad_read;
    g_pad_read = true;
    g_pad_text = text;
    pad::Mapping m;
    const std::string err = parse(text, m);
    if (!err.empty()) {
        // A file that is wrong anywhere maps nothing: the controller goes to the game as it is.
        log("controller: the mapping is not used: %s", err.c_str());
        m = pad::Mapping{};
    } else if (m.count() > 0) {
        log("controller: %d places for a window in landscape, %d in portrait", m.shape[pad::kLandscape].count(), m.shape[pad::kPortrait].count());
        g_pad_on.store(true);
    } else if (!first) {
        log("controller: no mapping");
    }
    if (!g_pad_on.load()) return;
    g_pad.set_mapping(m, now_ns(), out);
    wake_add();
}

// A key of a controller: one of its buttons, or its d-pad (a keyboard's arrows are not), not one Android made of a
// stick that the guest did not take (FLAG_FALLBACK).
bool from_controller(const AInputEvent* e) {
    if (AKeyEvent_getFlags(e) & AKEY_EVENT_FLAG_FALLBACK) return false;
    const std::int32_t source = AInputEvent_getSource(e);
    // The class bits of a gamepad and of a d-pad, beside a keyboard's; a joystick's whole source.
    return (source & (AINPUT_SOURCE_GAMEPAD & ~AINPUT_SOURCE_CLASS_BUTTON)) != 0 || (source & (AINPUT_SOURCE_DPAD & ~AINPUT_SOURCE_CLASS_BUTTON)) != 0 ||
           (source & AINPUT_SOURCE_JOYSTICK) == AINPUT_SOURCE_JOYSTICK;
}

// Whether a controller's event at `time` finds the mapping file another one than was read, which `arm32on64 controls`
// has the bootstrap write while the game is in front: looked at once in half a second at most, as a controller's sticks
// send events many times a second. g_pad_lock is held.
bool mapping_changed(std::int64_t time) {
    if (g_file_looked != 0 && time - g_file_looked < 500000000 && time >= g_file_looked) return false;
    g_file_looked = time;
    return !(file_id() == g_file_id);
}

// Whether an event is a controller's: a key of one (from_controller), or its sticks, d-pad and triggers.
bool controllers(const AInputEvent* e) {
    const std::int32_t type = AInputEvent_getType(e);
    if (type == AINPUT_EVENT_TYPE_KEY) return from_controller(e);
    return type == AINPUT_EVENT_TYPE_MOTION && (AInputEvent_getSource(e) & AINPUT_SOURCE_CLASS_JOYSTICK);
}

// Whether an axis is one of those the mapping takes (pad::AxisBit), which the guest reads at rest; a trigger may be read
// on either of two.
bool masked_axis(unsigned taken, std::int32_t axis) {
    switch (axis) {
    case AMOTION_EVENT_AXIS_X: return taken & pad::kAxisLX;
    case AMOTION_EVENT_AXIS_Y: return taken & pad::kAxisLY;
    case AMOTION_EVENT_AXIS_Z: return taken & pad::kAxisRX;
    case AMOTION_EVENT_AXIS_RZ: return taken & pad::kAxisRY;
    case AMOTION_EVENT_AXIS_HAT_X: return taken & pad::kAxisHX;
    case AMOTION_EVENT_AXIS_HAT_Y: return taken & pad::kAxisHY;
    case AMOTION_EVENT_AXIS_LTRIGGER: case AMOTION_EVENT_AXIS_BRAKE: return taken & pad::kAxisLT;
    case AMOTION_EVENT_AXIS_RTRIGGER: case AMOTION_EVENT_AXIS_GAS: return taken & pad::kAxisRT;
    }
    return false;
}

// A controller's sticks, d-pad and triggers as an event of its reads them.
pad::Axes axes_of(const AInputEvent* e) {
    pad::Axes a;
    a.lx = AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_X, 0);
    a.ly = AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_Y, 0);
    a.rx = AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_Z, 0);
    a.ry = AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_RZ, 0);
    a.hx = AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_HAT_X, 0);
    a.hy = AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_HAT_Y, 0);
    a.lt = std::max(AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_LTRIGGER, 0), AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_BRAKE, 0));
    a.rt = std::max(AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_RTRIGGER, 0), AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_GAS, 0));
    return a;
}

// A d-pad key Android made of a stick or the hat that the guest did not take (android.view.ViewRootImpl's joystick keys):
// FLAG_FALLBACK, from a joystick.
bool made_of_stick(const AInputEvent* e) {
    const std::int32_t code = AKeyEvent_getKeyCode(e);
    return (AKeyEvent_getFlags(e) & AKEY_EVENT_FLAG_FALLBACK) && (AInputEvent_getSource(e) & AINPUT_SOURCE_CLASS_JOYSTICK) &&
           code >= AKEYCODE_DPAD_UP && code <= AKEYCODE_DPAD_RIGHT;
}

// Whether an event is a touch of the screen's.
bool screens(const AInputEvent* e) {
    return AInputEvent_getType(e) == AINPUT_EVENT_TYPE_MOTION && (AInputEvent_getSource(e) & AINPUT_SOURCE_TOUCHSCREEN) == AINPUT_SOURCE_TOUCHSCREEN;
}

// A touch of the screen's as the mapping reads it, and what the runtime's touches say of themselves after it: the
// screen's device, and how far its raw coordinates lie from the window's. g_pad_lock is held.
pad::Touch touch_of(const AInputEvent* e) {
    pad::Touch t;
    const std::int32_t action = AMotionEvent_getAction(e);
    t.action = action & AMOTION_EVENT_ACTION_MASK;
    t.index = (action & AMOTION_EVENT_ACTION_POINTER_INDEX_MASK) >> AMOTION_EVENT_ACTION_POINTER_INDEX_SHIFT;
    t.down_time = AMotionEvent_getDownTime(e);
    t.time = AMotionEvent_getEventTime(e);
    const std::size_t n = AMotionEvent_getPointerCount(e);
    for (std::size_t i = 0; i < n; ++i) t.fingers.push_back({AMotionEvent_getPointerId(e, i), AMotionEvent_getX(e, i), AMotionEvent_getY(e, i)});
    g_touch_device = AInputEvent_getDeviceId(e);
    if (n) {
        g_raw_dx = AMotionEvent_getRawX(e, 0) - AMotionEvent_getX(e, 0);
        g_raw_dy = AMotionEvent_getRawY(e, 0) - AMotionEvent_getY(e, 0);
    }
    return t;
}

// What both copies of a key in the queue read alike (pad::Copies).
pad::KeyCopy copy_of(const AInputEvent* e) {
    return {AInputEvent_getDeviceId(e), AKeyEvent_getKeyCode(e), AKeyEvent_getAction(e), AKeyEvent_getRepeatCount(e),
            AKeyEvent_getDownTime(e), AKeyEvent_getEventTime(e)};
}

// A key the mapping read and leaves to the guest: true. Where it is the first copy, from before the input method, the
// key itself comes next and goes there too, unread (pad::Copies). g_pad_lock is held.
bool to_guest(const AInputEvent* e) {
    if (AKeyEvent_getFlags(e) & pad::android::kFlagPredispatch) g_copies.first(copy_of(e));
    return true;
}

// An event of the queue's, with a mapping: one of the controller's that the mapping takes turned into touches, and the
// screen's merged with those, which wait for the guest. True when the guest gets the event itself; false when it went
// into what waits, or was finished. g_pad_lock is held.
bool take(AInputQueue* queue, AInputEvent* e) {
    std::vector<pad::Touch> touches;
    const std::int32_t type = AInputEvent_getType(e);
    const std::int32_t source = AInputEvent_getSource(e);
    // The key itself after its first copy went to the guest: it goes there too, as the mapping read it once. Read again,
    // it can find the mark of its down taken by the first copy of its up (pad::Copies).
    if (type == AINPUT_EVENT_TYPE_KEY && !(AKeyEvent_getFlags(e) & pad::android::kFlagPredispatch) && g_copies.second(copy_of(e))) return true;
    // A mapping changed from the computer while the game is in front applies from the controller's next press.
    if (controllers(e) && mapping_changed(type == AINPUT_EVENT_TYPE_KEY ? AKeyEvent_getEventTime(e) : AMotionEvent_getEventTime(e))) {
        read_mapping(touches);
        enqueue(touches, nullptr);
    }
    if (type == AINPUT_EVENT_TYPE_KEY && made_of_stick(e)) {
        const std::int32_t action = AKeyEvent_getAction(e);
        if (action != AKEY_EVENT_ACTION_DOWN && action != AKEY_EVENT_ACTION_UP) return true;
        if (!g_pad.fallback(AKeyEvent_getKeyCode(e), action == AKEY_EVENT_ACTION_DOWN, AKeyEvent_getRepeatCount(e) > 0)) return to_guest(e);
        // Made of what the mapping takes: the guest does not get it.
        AInputQueue_finishEvent(queue, e, 1);
        return false;
    }
    if (type == AINPUT_EVENT_TYPE_KEY && from_controller(e)) {
        const std::int32_t action = AKeyEvent_getAction(e);
        // A key held down repeats as more downs, which change nothing; a key of several at once is no controller's.
        if (action != AKEY_EVENT_ACTION_DOWN && action != AKEY_EVENT_ACTION_UP) return true;
        // An up Android canceled (the window loses the focus, the controller goes) ends what the controller holds as an
        // interrupted gesture.
        const bool canceled = action == AKEY_EVENT_ACTION_UP && (AKeyEvent_getFlags(e) & AKEY_EVENT_FLAG_CANCELED);
        // The controller's number goes with it: what it held goes as it does (controller_gone).
        const std::int32_t device = AInputEvent_getDeviceId(e);
        const bool taken = canceled ? g_pad.cancel(AKeyEvent_getKeyCode(e), device, AKeyEvent_getEventTime(e), touches)
                                    : g_pad.key(AKeyEvent_getKeyCode(e), action == AKEY_EVENT_ACTION_DOWN, device, AKeyEvent_getEventTime(e), touches);
        if (!taken) return to_guest(e);
        // Taken: Android hears it was handled, and the guest gets the touches, if it made any.
        AInputQueue_finishEvent(queue, e, 1);
        enqueue(touches, nullptr);
        return false;
    }
    if (type == AINPUT_EVENT_TYPE_MOTION && (source & AINPUT_SOURCE_CLASS_JOYSTICK)) {
        const std::int32_t device = AInputEvent_getDeviceId(e);
        // The controller whose sticks were read last, but not one that went: its going was told already, and this event
        // of it came after (controller_gone).
        if (!g_pad.went(device)) g_stick_device = device;
        const pad::Axes a = axes_of(e);
        unsigned taken;
        if ((AMotionEvent_getAction(e) & AMOTION_EVENT_ACTION_MASK) == AMOTION_EVENT_ACTION_MOVE) {
            taken = g_pad.axes(a, device, AMotionEvent_getEventTime(e), touches);
        } else {
            // Not a move: Android's cancel, the only other action of a controller's motion, with the last values. It
            // comes as the controller goes (before or after the notice of its going, controller_gone) or as the focus
            // leaves the window: what the controller holds ends as an interrupted gesture, the same in either order, and
            // the guest reads the taken axes at rest in it.
            taken = g_pad.axes_canceled(a, device, AMotionEvent_getEventTime(e), touches);
        }
        if (!taken && touches.empty()) return true;
        // The touches first, then the event itself with those axes at rest, for a game that reads the rest.
        enqueue(touches, nullptr);
        g_masked[e] = taken;
        g_held.fetch_add(1);
        g_pending.push_back(e);
        return false;
    }
    if (screens(e)) {
        if (!g_pad.touch(touch_of(e), touches)) return true;
        if (touches.empty()) {
            // Merged into nothing (a finger the stream never had): Android hears it was handled.
            AInputQueue_finishEvent(queue, e, 1);
            return false;
        }
        enqueue(touches, e);
        return false;
    }
    return true;
}

// The next event for the guest, with a mapping: what waits first, then the queue's, each taken (take). `given` is what
// the guest gets. g_pad_lock is held.
int next_event(AInputQueue* queue, const void*& given) {
    for (;;) {
        if (!g_pending.empty()) {
            given = g_pending.front();
            g_pending.pop_front();
            wake_set();
            return 0;
        }
        AInputEvent* e = nullptr;
        const int r = AInputQueue_getEvent(queue, &e);
        if (r < 0 || !e) {
            wake_set();
            return r;
        }
        given = e;
        if (take(queue, e)) return r;
    }
}

const VirtualEvent* as_virtual(const void* e) {
    if (g_held.load(std::memory_order_acquire) == 0) return nullptr;
    std::lock_guard<std::mutex> l(g_pad_lock);
    return g_virtual.count(e) ? static_cast<const VirtualEvent*>(e) : nullptr;
}

unsigned masked_parts(const void* e) {
    if (g_held.load(std::memory_order_acquire) == 0) return 0;
    std::lock_guard<std::mutex> l(g_pad_lock);
    auto it = g_masked.find(e);
    return it == g_masked.end() ? 0 : it->second;
}

// ---- input queues (handed to the guest by a NativeActivity, native_activity.cpp)

std::uint64_t a_AInputQueue_attachLooper(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    auto* looper = static_cast<ALooper*>(H(kLooper, w.u32()));
    const auto ident = static_cast<int>(w.u32());
    const gaddr fn = w.u32();
    const gaddr data = w.u32();
    const LooperCallback cb = add_looper_callback(fn, data);
    AInputQueue_attachLooper(queue, looper, ident, cb.fn, cb.data);
    keep_looper_callback(cb, queue, -1);
    // The controller's mapping goes with this queue and looper: read as the guest begins to take input.
    std::vector<pad::Touch> touches;
    std::lock_guard<std::mutex> l(g_pad_lock);
    wake_remove();
    g_queue = queue;
    g_looper = looper;
    g_ident = ident;
    g_queue_cb = cb;
    read_mapping(touches);
    enqueue(touches, nullptr);
    wake_add();
    wake_set();
    return 0;
}
std::uint64_t a_AInputQueue_detachLooper(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    {
        std::lock_guard<std::mutex> l(g_pad_lock);
        if (queue == g_queue) {
            wake_remove();
            g_queue = nullptr;
            g_looper = nullptr;
            // What waits for the guest goes with the queue: the screen's events among it are finished as not handled,
            // the controller's as handled, as the window that would make d-pad keys of them goes too.
            for (const void* p : g_pending) {
                if (g_virtual.erase(p)) {
                    auto* v = static_cast<const VirtualEvent*>(p);
                    if (v->real) AInputQueue_finishEvent(queue, v->real, 0);
                    delete v;
                    g_held.fetch_sub(1);
                } else if (g_masked.erase(p)) {
                    AInputQueue_finishEvent(queue, static_cast<AInputEvent*>(const_cast<void*>(p)), 1);
                    g_held.fetch_sub(1);
                }
            }
            g_pending.clear();
            // No second copy of a key comes through a queue that went.
            g_copies.clear();
        }
    }
    AInputQueue_detachLooper(queue);
    drop_looper_callback(queue, -1);
    return 0;
}
std::uint64_t a_AInputQueue_hasEvents(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    if (g_pad_on.load()) {
        std::lock_guard<std::mutex> l(g_pad_lock);
        if (!g_pending.empty()) return 1;
    }
    return static_cast<std::uint32_t>(AInputQueue_hasEvents(queue));
}
// With trace on, the presses and releases the guest is handed (not the moves between them, many a second): where an
// input problem lies, before the app or after the runtime.
void trace_event(const void* given) {
    if (const VirtualEvent* v = as_virtual(given)) {
        const int action = v->touch.action;
        if (action == AMOTION_EVENT_ACTION_MOVE) return;
        const pad::Finger& f = v->touch.fingers[std::min<std::size_t>(v->touch.index, v->touch.fingers.size() - 1)];
        const char* what = action == AMOTION_EVENT_ACTION_DOWN || action == AMOTION_EVENT_ACTION_POINTER_DOWN ? "down"
                           : action == AMOTION_EVENT_ACTION_CANCEL                                           ? "cancel"
                                                                                                             : "up";
        log("trace: input: touch %s at %.0f,%.0f, of %zu, with the controller's", what, static_cast<double>(f.x), static_cast<double>(f.y),
            v->touch.fingers.size());
        return;
    }
    const auto* e = static_cast<const AInputEvent*>(given);
    if (AInputEvent_getType(e) == AINPUT_EVENT_TYPE_KEY) {
        log("trace: input: key %d %s", AKeyEvent_getKeyCode(e), AKeyEvent_getAction(e) == AKEY_EVENT_ACTION_DOWN ? "down" : "up");
        return;
    }
    const int action = AMotionEvent_getAction(e) & AMOTION_EVENT_ACTION_MASK;
    if (action != AMOTION_EVENT_ACTION_DOWN && action != AMOTION_EVENT_ACTION_UP) return;
    log("trace: input: touch %s at %.0f,%.0f", action == AMOTION_EVENT_ACTION_DOWN ? "down" : "up",
        static_cast<double>(AMotionEvent_getX(e, 0)), static_cast<double>(AMotionEvent_getY(e, 0)));
}

// The event gets a handle until it is finished (or taken by the input method), after which the host reuses it.
std::uint64_t a_AInputQueue_getEvent(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    const gaddr out = w.u32();
    const void* given = nullptr;
    int r;
    if (g_pad_on.load()) {
        std::lock_guard<std::mutex> l(g_pad_lock);
        r = next_event(queue, given);
    } else {
        AInputEvent* event = nullptr;
        r = AInputQueue_getEvent(queue, &event);
        given = event;
        // The screen's fingers are followed without a mapping too: one read while a thumb is down then knows the
        // thumb's id, and keeps the controller's fingers off it. The game gets the touch as it is.
        if (r >= 0 && event && screens(event)) {
            std::vector<pad::Touch> none;
            std::lock_guard<std::mutex> l(g_pad_lock);
            g_pad.touch(touch_of(event), none);
        }
        // A mapping made from the computer while the game, without one, is in front: read at the controller's next press,
        // which it then takes.
        if (r >= 0 && event && controllers(event)) {
            std::lock_guard<std::mutex> l(g_pad_lock);
            const bool key = AInputEvent_getType(event) == AINPUT_EVENT_TYPE_KEY;
            if (g_queue && mapping_changed(key ? AKeyEvent_getEventTime(event) : AMotionEvent_getEventTime(event))) {
                std::vector<pad::Touch> none;
                read_mapping(none);
                if (g_pad_on.load() && !take(queue, event)) r = next_event(queue, given);
            }
        }
    }
    if (r >= 0 && given && g_trace) trace_event(given);
    if (r >= 0 && given && g_stats) {
        if (const VirtualEvent* v = as_virtual(given)) {
            if (v->touch.action == AMOTION_EVENT_ACTION_DOWN) pacing_touched(v->touch.time);
        } else {
            const auto* event = static_cast<const AInputEvent*>(given);
            if (AInputEvent_getType(event) == AINPUT_EVENT_TYPE_MOTION && (AMotionEvent_getAction(event) & AMOTION_EVENT_ACTION_MASK) == AMOTION_EVENT_ACTION_DOWN) {
                pacing_touched(AMotionEvent_getEventTime(event));
            }
        }
    }
    if (out) *gmem().ptr<std::uint32_t>(out) = r >= 0 ? PUT(kInputEvent, given) : 0;
    return static_cast<std::uint32_t>(r);
}
// Non-zero: the input method took the event and finishes it itself; the app must not touch it again. The runtime's
// touches are no input method's.
std::uint64_t a_AInputQueue_preDispatchEvent(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    const std::uint32_t h = w.u32();
    if (as_virtual(H(kInputEvent, h))) return 0;
    const int r = AInputQueue_preDispatchEvent(queue, static_cast<AInputEvent*>(handles().part(HandleKind::kInputEvent, h)));
    if (r) handles().drop(HandleKind::kInputEvent, h);
    else handles().join(HandleKind::kInputEvent, h);
    return static_cast<std::uint32_t>(r);
}
std::uint64_t a_AInputQueue_finishEvent(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    const std::uint32_t h = w.u32();
    auto handled = static_cast<int>(w.u32());
    void* p = handles().part(HandleKind::kInputEvent, h);
    AInputEvent* real = static_cast<AInputEvent*>(p);
    if (g_held.load() > 0) {
        std::lock_guard<std::mutex> l(g_pad_lock);
        if (g_virtual.erase(p)) {
            // The screen's event it stood for takes the guest's answer; one of the controller's had none.
            auto* v = static_cast<VirtualEvent*>(p);
            real = v->real;
            delete v;
            g_held.fetch_sub(1);
        } else if (g_masked.erase(p)) {
            g_held.fetch_sub(1);
        }
    }
    // What Android does next with a controller's motion event: of a move the guest did not take, d-pad keys of the left
    // stick and the hat, which take sees as they come; after one it took, or one that is not a move, it lets go of them.
    if (real && g_pad_on.load() && AInputEvent_getType(real) == AINPUT_EVENT_TYPE_MOTION && (AInputEvent_getSource(real) & AINPUT_SOURCE_CLASS_JOYSTICK)) {
        const bool move = (AMotionEvent_getAction(real) & AMOTION_EVENT_ACTION_MASK) == AMOTION_EVENT_ACTION_MOVE;
        const pad::Axes a = axes_of(real);
        std::lock_guard<std::mutex> l(g_pad_lock);
        if (move && !handled) g_pad.unhandled(a);
        else g_pad.handled();
    }
    if (real) AInputQueue_finishEvent(queue, real, handled);
    handles().drop(HandleKind::kInputEvent, h);
    return 0;
}

// ---- input events: getters by their result's type. Arguments are read in order into locals first (the order of a
// call's arguments is not fixed in C++). For a touch of the runtime's, `answer` with the event as v (and the pointer's
// finger as f); for a controller's event whose parts the mapping takes, what those parts' axes read is 0.

const AInputEvent* event(std::uint32_t h) { return static_cast<const AInputEvent*>(H(kInputEvent, h)); }

// The finger at an index of a touch of the runtime's, the last for one past them.
const pad::Finger& finger(const VirtualEvent* v, std::size_t p) {
    static const pad::Finger none{};
    if (v->touch.fingers.empty()) return none;
    return v->touch.fingers[std::min(p, v->touch.fingers.size() - 1)];
}

// The axis an AMotionEvent getter of a place reads, for a controller's event: getX reads AXIS_X.
constexpr std::int32_t kNoAxis = -1;

// (event) -> int32_t, in r0.
#define EVENT_I32(name, answer)                                        \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        const AInputEvent* e = event(w.u32());                         \
        if (const VirtualEvent* v = as_virtual(e)) {                   \
            (void)v;                                                   \
            return static_cast<std::uint32_t>(answer);                 \
        }                                                              \
        return static_cast<std::uint32_t>(name(e));                    \
    }
// (event) -> int64_t, in r0 and r1.
#define EVENT_I64(name, answer)                                        \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        const AInputEvent* e = event(w.u32());                         \
        if (const VirtualEvent* v = as_virtual(e)) {                   \
            (void)v;                                                   \
            return static_cast<std::uint64_t>(answer);                 \
        }                                                              \
        return static_cast<std::uint64_t>(name(e));                    \
    }
// (event) -> float, its bits in r0 (softfp).
#define EVENT_F(name, answer)                                          \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        const AInputEvent* e = event(w.u32());                         \
        if (const VirtualEvent* v = as_virtual(e)) {                   \
            (void)v;                                                   \
            return float_bits(answer);                                 \
        }                                                              \
        return float_bits(name(e));                                    \
    }
// (event, pointer index) -> float; axis is what it reads of a controller's event.
#define POINTER_F(name, axis, answer)                                  \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        const AInputEvent* e = event(w.u32());                         \
        const std::size_t p = w.u32();                                 \
        if (const VirtualEvent* v = as_virtual(e)) {                   \
            const pad::Finger& f = finger(v, p);                       \
            (void)f;                                                   \
            return float_bits(answer);                                 \
        }                                                              \
        if (axis != kNoAxis && masked_axis(masked_parts(e), axis)) {   \
            return float_bits(0);                                      \
        }                                                              \
        return float_bits(name(e, p));                                 \
    }
// (event, pointer index, history index) -> float. A touch of the runtime's has no history.
#define HISTORY_F(name, axis)                                          \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        const AInputEvent* e = event(w.u32());                         \
        const std::size_t p = w.u32();                                 \
        const std::size_t h = w.u32();                                 \
        if (as_virtual(e) || (axis != kNoAxis && masked_axis(masked_parts(e), axis))) { \
            return float_bits(0);                                      \
        }                                                              \
        return float_bits(name(e, p, h));                              \
    }

EVENT_I32(AInputEvent_getType, AINPUT_EVENT_TYPE_MOTION)
EVENT_I32(AInputEvent_getDeviceId, v->device)
EVENT_I32(AInputEvent_getSource, AINPUT_SOURCE_TOUCHSCREEN)
// A key's getters of a touch: nothing, as a touch has none of it.
EVENT_I32(AKeyEvent_getAction, 0)
EVENT_I32(AKeyEvent_getFlags, 0)
EVENT_I32(AKeyEvent_getKeyCode, 0)
EVENT_I32(AKeyEvent_getScanCode, 0)
EVENT_I32(AKeyEvent_getMetaState, 0)
EVENT_I32(AKeyEvent_getRepeatCount, 0)
EVENT_I64(AKeyEvent_getDownTime, 0)
EVENT_I64(AKeyEvent_getEventTime, 0)
// The finger an action is about in its second byte, as Android packs it.
EVENT_I32(AMotionEvent_getAction, v->touch.action | v->touch.index << AMOTION_EVENT_ACTION_POINTER_INDEX_SHIFT)
// A finger of the controller's that goes as the focus does, beside the screen's, is canceled.
EVENT_I32(AMotionEvent_getFlags, v->touch.flags)
EVENT_I32(AMotionEvent_getMetaState, 0)
EVENT_I32(AMotionEvent_getButtonState, 0)
EVENT_I32(AMotionEvent_getEdgeFlags, 0)
EVENT_I64(AMotionEvent_getDownTime, v->touch.down_time)
EVENT_I64(AMotionEvent_getEventTime, v->touch.time)
// The window's coordinates are the screen's with this added.
EVENT_F(AMotionEvent_getXOffset, -g_raw_dx)
EVENT_F(AMotionEvent_getYOffset, -g_raw_dy)
EVENT_F(AMotionEvent_getXPrecision, 1.0f)
EVENT_F(AMotionEvent_getYPrecision, 1.0f)
// size_t counts are one word for the guest.
EVENT_I32(AMotionEvent_getPointerCount, v->touch.fingers.size())
EVENT_I32(AMotionEvent_getHistorySize, 0)
POINTER_F(AMotionEvent_getRawX, AMOTION_EVENT_AXIS_X, f.x + g_raw_dx)
POINTER_F(AMotionEvent_getRawY, AMOTION_EVENT_AXIS_Y, f.y + g_raw_dy)
POINTER_F(AMotionEvent_getX, AMOTION_EVENT_AXIS_X, f.x)
POINTER_F(AMotionEvent_getY, AMOTION_EVENT_AXIS_Y, f.y)
// A fingertip pressing as `input tap` does: fully, with no size of its own.
POINTER_F(AMotionEvent_getPressure, kNoAxis, 1.0f)
POINTER_F(AMotionEvent_getSize, kNoAxis, 0.0f)
POINTER_F(AMotionEvent_getTouchMajor, kNoAxis, 0.0f)
POINTER_F(AMotionEvent_getTouchMinor, kNoAxis, 0.0f)
POINTER_F(AMotionEvent_getToolMajor, kNoAxis, 0.0f)
POINTER_F(AMotionEvent_getToolMinor, kNoAxis, 0.0f)
POINTER_F(AMotionEvent_getOrientation, kNoAxis, 0.0f)
HISTORY_F(AMotionEvent_getHistoricalRawX, AMOTION_EVENT_AXIS_X)
HISTORY_F(AMotionEvent_getHistoricalRawY, AMOTION_EVENT_AXIS_Y)
HISTORY_F(AMotionEvent_getHistoricalX, AMOTION_EVENT_AXIS_X)
HISTORY_F(AMotionEvent_getHistoricalY, AMOTION_EVENT_AXIS_Y)
HISTORY_F(AMotionEvent_getHistoricalPressure, kNoAxis)
HISTORY_F(AMotionEvent_getHistoricalSize, kNoAxis)
HISTORY_F(AMotionEvent_getHistoricalTouchMajor, kNoAxis)
HISTORY_F(AMotionEvent_getHistoricalTouchMinor, kNoAxis)
HISTORY_F(AMotionEvent_getHistoricalToolMajor, kNoAxis)
HISTORY_F(AMotionEvent_getHistoricalToolMinor, kNoAxis)
HISTORY_F(AMotionEvent_getHistoricalOrientation, kNoAxis)

// (event, pointer index) -> int32_t.
std::uint64_t a_AMotionEvent_getPointerId(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const std::size_t p = w.u32();
    if (const VirtualEvent* v = as_virtual(e)) return static_cast<std::uint32_t>(finger(v, p).id);
    return static_cast<std::uint32_t>(AMotionEvent_getPointerId(e, p));
}
std::uint64_t a_AMotionEvent_getToolType(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const std::size_t p = w.u32();
    if (as_virtual(e)) return AMOTION_EVENT_TOOL_TYPE_FINGER;
    return static_cast<std::uint32_t>(AMotionEvent_getToolType(e, p));
}
// (event, history index) -> int64_t.
std::uint64_t a_AMotionEvent_getHistoricalEventTime(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const std::size_t h = w.u32();
    if (as_virtual(e)) return 0;
    return static_cast<std::uint64_t>(AMotionEvent_getHistoricalEventTime(e, h));
}
// (event, axis, pointer index) -> float.
std::uint64_t a_AMotionEvent_getAxisValue(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const auto axis = static_cast<std::int32_t>(w.u32());
    const std::size_t p = w.u32();
    if (const VirtualEvent* v = as_virtual(e)) {
        // A touch's place, and its pressure; nothing else.
        const pad::Finger& f = finger(v, p);
        return float_bits(axis == AMOTION_EVENT_AXIS_X ? f.x : axis == AMOTION_EVENT_AXIS_Y ? f.y : axis == AMOTION_EVENT_AXIS_PRESSURE ? 1.0f : 0.0f);
    }
    if (masked_axis(masked_parts(e), axis)) return float_bits(0);
    return float_bits(AMotionEvent_getAxisValue(e, axis, p));
}
// (event, axis, pointer index, history index) -> float.
std::uint64_t a_AMotionEvent_getHistoricalAxisValue(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const auto axis = static_cast<std::int32_t>(w.u32());
    const std::size_t p = w.u32();
    const std::size_t h = w.u32();
    if (as_virtual(e) || masked_axis(masked_parts(e), axis)) return float_bits(0);
    return float_bits(AMotionEvent_getHistoricalAxisValue(e, axis, p, h));
}

}  // namespace

void pad_window(int width, int height, int left, int top) {
    // Kept with or without a mapping: one may come with the next focus.
    if (width <= 0 || height <= 0) return;
    std::vector<pad::Touch> touches;
    std::lock_guard<std::mutex> l(g_pad_lock);
    // A window that does not start at the screen's corner (beside a cut-out, in split screen, a window of its own): the
    // raw coordinates of the runtime's touches are the screen's, as the screen's own touches have them.
    g_raw_dx = static_cast<float>(left);
    g_raw_dy = static_cast<float>(top);
    g_pad.set_window(static_cast<float>(width), static_cast<float>(height), now_ns(), touches);
    enqueue(touches, nullptr);
    wake_set();
}

void pad_focus(bool focused) {
    std::vector<pad::Touch> touches;
    std::lock_guard<std::mutex> l(g_pad_lock);
    if (focused) {
        // Back from the settings screen, or from another app: the mapping as it is now. Not before the guest takes input.
        if (g_queue) read_mapping(touches);
    } else if (g_pad_on.load()) {
        // What the controller held goes: its key ups now go to another window. Android lets go of the d-pad keys it made
        // of the sticks too.
        g_pad.release(now_ns(), touches);
        g_pad.handled();
    }
    enqueue(touches, nullptr);
    wake_set();
}

namespace {

// A class by its name, from the class loader of a context (Context.getClassLoader().loadClass), or null with nothing
// pending. Each call only after the one before went well.
jclass class_by_loader(JNIEnv* env, jobject context, const char* name) {
    jclass of = env->GetObjectClass(context);
    jmethodID get_loader = of ? env->GetMethodID(of, "getClassLoader", "()Ljava/lang/ClassLoader;") : nullptr;
    if (of) env->DeleteLocalRef(of);
    jobject loader = get_loader && !env->ExceptionCheck() ? env->CallObjectMethod(context, get_loader) : nullptr;
    if (env->ExceptionCheck()) {
        env->ExceptionClear();
        loader = nullptr;
    }
    jclass loader_class = loader ? env->GetObjectClass(loader) : nullptr;
    jmethodID load = loader_class ? env->GetMethodID(loader_class, "loadClass", "(Ljava/lang/String;)Ljava/lang/Class;") : nullptr;
    if (loader_class) env->DeleteLocalRef(loader_class);
    jstring n = load && !env->ExceptionCheck() ? env->NewStringUTF(name) : nullptr;
    auto found = n ? static_cast<jclass>(env->CallObjectMethod(loader, load, n)) : nullptr;
    if (env->ExceptionCheck()) {
        env->ExceptionClear();
        found = nullptr;
    }
    if (n) env->DeleteLocalRef(n);
    if (loader) env->DeleteLocalRef(loader);
    return found;
}

// arm32on64.Pad.controllerGone(int device): a controller went. Its keys still down may never have their ups (Android 17
// sends none for one whose up went unread with the controller), and its sticks never come back to rest.
void JNICALL controller_gone(JNIEnv*, jclass, jint device) {
    std::vector<pad::Touch> touches;
    std::lock_guard<std::mutex> l(g_pad_lock);
    if (!g_pad_on.load()) return;
    // Its keys that pressed places, as Android's cancel of them would end them, and the rest of its keys, which change
    // nothing now.
    g_pad.unplugged(device, now_ns(), touches);
    // The sticks, d-pad and triggers, where it is the controller whose motion events were read last.
    if (device == g_stick_device) {
        g_stick_device = -1;
        g_pad.gone(now_ns(), touches);
    }
    enqueue(touches, nullptr);
    wake_set();
}

}  // namespace

void pad_listen(JNIEnv* env, jobject context) {
    jclass pad = env->FindClass("arm32on64/Pad");
    if (!pad) {
        env->ExceptionClear();
        pad = context ? class_by_loader(env, context, "arm32on64.Pad") : nullptr;
    }
    if (!pad) return;
    const JNINativeMethod gone{"controllerGone", "(I)V", reinterpret_cast<void*>(&controller_gone)};
    if (env->RegisterNatives(pad, &gone, 1) != JNI_OK) {
        env->ExceptionClear();
        log("controller: the bootstrap's Pad has no controllerGone");
    }
    env->DeleteLocalRef(pad);
}

void input_register() {
// Each a_<name> under its stub's number (android_numbers.h, made from guest/libandroid.list).
#define R(name) register_host_fn(kAndroid_##name, &a_##name)
    R(ALooper_forThread);
    R(ALooper_prepare);
    R(ALooper_acquire);
    R(ALooper_release);
    R(ALooper_wake);
    R(ALooper_addFd);
    R(ALooper_removeFd);
    R(ALooper_pollOnce);
    R(ALooper_pollAll);
    R(AInputQueue_attachLooper);
    R(AInputQueue_detachLooper);
    R(AInputQueue_hasEvents);
    R(AInputQueue_getEvent);
    R(AInputQueue_preDispatchEvent);
    R(AInputQueue_finishEvent);
    R(AInputEvent_getType);
    R(AInputEvent_getDeviceId);
    R(AInputEvent_getSource);
    R(AKeyEvent_getAction);
    R(AKeyEvent_getFlags);
    R(AKeyEvent_getKeyCode);
    R(AKeyEvent_getScanCode);
    R(AKeyEvent_getMetaState);
    R(AKeyEvent_getRepeatCount);
    R(AKeyEvent_getDownTime);
    R(AKeyEvent_getEventTime);
    R(AMotionEvent_getAction);
    R(AMotionEvent_getFlags);
    R(AMotionEvent_getMetaState);
    R(AMotionEvent_getButtonState);
    R(AMotionEvent_getEdgeFlags);
    R(AMotionEvent_getDownTime);
    R(AMotionEvent_getEventTime);
    R(AMotionEvent_getXOffset);
    R(AMotionEvent_getYOffset);
    R(AMotionEvent_getXPrecision);
    R(AMotionEvent_getYPrecision);
    R(AMotionEvent_getPointerCount);
    R(AMotionEvent_getHistorySize);
    R(AMotionEvent_getRawX);
    R(AMotionEvent_getRawY);
    R(AMotionEvent_getX);
    R(AMotionEvent_getY);
    R(AMotionEvent_getPressure);
    R(AMotionEvent_getSize);
    R(AMotionEvent_getTouchMajor);
    R(AMotionEvent_getTouchMinor);
    R(AMotionEvent_getToolMajor);
    R(AMotionEvent_getToolMinor);
    R(AMotionEvent_getOrientation);
    R(AMotionEvent_getHistoricalRawX);
    R(AMotionEvent_getHistoricalRawY);
    R(AMotionEvent_getHistoricalX);
    R(AMotionEvent_getHistoricalY);
    R(AMotionEvent_getHistoricalPressure);
    R(AMotionEvent_getHistoricalSize);
    R(AMotionEvent_getHistoricalTouchMajor);
    R(AMotionEvent_getHistoricalTouchMinor);
    R(AMotionEvent_getHistoricalToolMajor);
    R(AMotionEvent_getHistoricalToolMinor);
    R(AMotionEvent_getHistoricalOrientation);
    R(AMotionEvent_getPointerId);
    R(AMotionEvent_getToolType);
    R(AMotionEvent_getHistoricalEventTime);
    R(AMotionEvent_getAxisValue);
    R(AMotionEvent_getHistoricalAxisValue);
#undef R
}

}  // namespace arm32
