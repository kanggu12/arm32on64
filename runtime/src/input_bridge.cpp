// libandroid for the guest, part two: loopers, input queues and input events, what a native app's event loop uses
// (android_native_app_glue, and apps with loops of their own).
//
// Guest code hands a looper a 32-bit data pointer with each file descriptor it adds; the host looper keeps it as a host
// pointer whose value is that guest address, and gives it back the same way. A guest callback for a descriptor is
// called by a host function that stands in for it, with the guest's function and data. The poll functions are reentrant
// (guest/libandroid.list marks them): they may run those guest callbacks, and while they wait, the guest thread is free
// for its signals.
#include "android_numbers.h"
#include "gl_bridge.h"
#include "looper_callbacks.h"
#include "pacing.h"

#include <android/input.h>
#include <android/looper.h>
#include <map>
#include <mutex>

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
    return 0;
}
std::uint64_t a_AInputQueue_detachLooper(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    AInputQueue_detachLooper(queue);
    drop_looper_callback(queue, -1);
    return 0;
}
std::uint64_t a_AInputQueue_hasEvents(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(AInputQueue_hasEvents(static_cast<AInputQueue*>(H(kInputQueue, w.u32()))));
}
// With trace on, the presses and releases the guest is handed (not the moves between them, many a second): where an
// input problem lies, before the app or after the runtime.
void trace_event(const AInputEvent* e) {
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
    AInputEvent* event = nullptr;
    const int r = AInputQueue_getEvent(queue, &event);
    if (r >= 0 && event && g_trace) trace_event(event);
    if (r >= 0 && event && g_stats && AInputEvent_getType(event) == AINPUT_EVENT_TYPE_MOTION &&
        (AMotionEvent_getAction(event) & AMOTION_EVENT_ACTION_MASK) == AMOTION_EVENT_ACTION_DOWN) {
        pacing_touched(AMotionEvent_getEventTime(event));
    }
    if (out) *gmem().ptr<std::uint32_t>(out) = r >= 0 ? PUT(kInputEvent, event) : 0;
    return static_cast<std::uint32_t>(r);
}
// Non-zero: the input method took the event and finishes it itself; the app must not touch it again.
std::uint64_t a_AInputQueue_preDispatchEvent(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    const std::uint32_t h = w.u32();
    const int r = AInputQueue_preDispatchEvent(queue, static_cast<AInputEvent*>(handles().part(HandleKind::kInputEvent, h)));
    if (r) handles().drop(HandleKind::kInputEvent, h);
    else handles().join(HandleKind::kInputEvent, h);
    return static_cast<std::uint32_t>(r);
}
std::uint64_t a_AInputQueue_finishEvent(Thread& t) {
    Words w{t};
    auto* queue = static_cast<AInputQueue*>(H(kInputQueue, w.u32()));
    const std::uint32_t h = w.u32();
    const auto handled = static_cast<int>(w.u32());
    AInputQueue_finishEvent(queue, static_cast<AInputEvent*>(handles().part(HandleKind::kInputEvent, h)), handled);
    handles().drop(HandleKind::kInputEvent, h);
    return 0;
}

// ---- input events: getters by their result's type. Arguments are read in order into locals first (the order of a
// call's arguments is not fixed in C++).

const AInputEvent* event(std::uint32_t h) { return static_cast<const AInputEvent*>(H(kInputEvent, h)); }

// (event) -> int32_t, in r0.
#define EVENT_I32(name)                                                \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        return static_cast<std::uint32_t>(name(event(w.u32())));       \
    }
// (event) -> int64_t, in r0 and r1.
#define EVENT_I64(name)                                                \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        return static_cast<std::uint64_t>(name(event(w.u32())));       \
    }
// (event) -> float, its bits in r0 (softfp).
#define EVENT_F(name)                                                  \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        return float_bits(name(event(w.u32())));                       \
    }
// (event, pointer index) -> float.
#define POINTER_F(name)                                                \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        const AInputEvent* e = event(w.u32());                         \
        const std::size_t p = w.u32();                                 \
        return float_bits(name(e, p));                                 \
    }
// (event, pointer index, history index) -> float.
#define HISTORY_F(name)                                                \
    std::uint64_t a_##name(Thread& t) {                               \
        Words w{t};                                                    \
        const AInputEvent* e = event(w.u32());                         \
        const std::size_t p = w.u32();                                 \
        const std::size_t h = w.u32();                                 \
        return float_bits(name(e, p, h));                              \
    }

EVENT_I32(AInputEvent_getType)
EVENT_I32(AInputEvent_getDeviceId)
EVENT_I32(AInputEvent_getSource)
EVENT_I32(AKeyEvent_getAction)
EVENT_I32(AKeyEvent_getFlags)
EVENT_I32(AKeyEvent_getKeyCode)
EVENT_I32(AKeyEvent_getScanCode)
EVENT_I32(AKeyEvent_getMetaState)
EVENT_I32(AKeyEvent_getRepeatCount)
EVENT_I64(AKeyEvent_getDownTime)
EVENT_I64(AKeyEvent_getEventTime)
EVENT_I32(AMotionEvent_getAction)
EVENT_I32(AMotionEvent_getFlags)
EVENT_I32(AMotionEvent_getMetaState)
EVENT_I32(AMotionEvent_getButtonState)
EVENT_I32(AMotionEvent_getEdgeFlags)
EVENT_I64(AMotionEvent_getDownTime)
EVENT_I64(AMotionEvent_getEventTime)
EVENT_F(AMotionEvent_getXOffset)
EVENT_F(AMotionEvent_getYOffset)
EVENT_F(AMotionEvent_getXPrecision)
EVENT_F(AMotionEvent_getYPrecision)
// size_t counts are one word for the guest.
EVENT_I32(AMotionEvent_getPointerCount)
EVENT_I32(AMotionEvent_getHistorySize)
POINTER_F(AMotionEvent_getRawX)
POINTER_F(AMotionEvent_getRawY)
POINTER_F(AMotionEvent_getX)
POINTER_F(AMotionEvent_getY)
POINTER_F(AMotionEvent_getPressure)
POINTER_F(AMotionEvent_getSize)
POINTER_F(AMotionEvent_getTouchMajor)
POINTER_F(AMotionEvent_getTouchMinor)
POINTER_F(AMotionEvent_getToolMajor)
POINTER_F(AMotionEvent_getToolMinor)
POINTER_F(AMotionEvent_getOrientation)
HISTORY_F(AMotionEvent_getHistoricalRawX)
HISTORY_F(AMotionEvent_getHistoricalRawY)
HISTORY_F(AMotionEvent_getHistoricalX)
HISTORY_F(AMotionEvent_getHistoricalY)
HISTORY_F(AMotionEvent_getHistoricalPressure)
HISTORY_F(AMotionEvent_getHistoricalSize)
HISTORY_F(AMotionEvent_getHistoricalTouchMajor)
HISTORY_F(AMotionEvent_getHistoricalTouchMinor)
HISTORY_F(AMotionEvent_getHistoricalToolMajor)
HISTORY_F(AMotionEvent_getHistoricalToolMinor)
HISTORY_F(AMotionEvent_getHistoricalOrientation)

// (event, pointer index) -> int32_t.
std::uint64_t a_AMotionEvent_getPointerId(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const std::size_t p = w.u32();
    return static_cast<std::uint32_t>(AMotionEvent_getPointerId(e, p));
}
std::uint64_t a_AMotionEvent_getToolType(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const std::size_t p = w.u32();
    return static_cast<std::uint32_t>(AMotionEvent_getToolType(e, p));
}
// (event, history index) -> int64_t.
std::uint64_t a_AMotionEvent_getHistoricalEventTime(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const std::size_t h = w.u32();
    return static_cast<std::uint64_t>(AMotionEvent_getHistoricalEventTime(e, h));
}
// (event, axis, pointer index) -> float.
std::uint64_t a_AMotionEvent_getAxisValue(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const auto axis = static_cast<std::int32_t>(w.u32());
    const std::size_t p = w.u32();
    return float_bits(AMotionEvent_getAxisValue(e, axis, p));
}
// (event, axis, pointer index, history index) -> float.
std::uint64_t a_AMotionEvent_getHistoricalAxisValue(Thread& t) {
    Words w{t};
    const AInputEvent* e = event(w.u32());
    const auto axis = static_cast<std::int32_t>(w.u32());
    const std::size_t p = w.u32();
    const std::size_t h = w.u32();
    return float_bits(AMotionEvent_getHistoricalAxisValue(e, axis, p, h));
}

}  // namespace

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
