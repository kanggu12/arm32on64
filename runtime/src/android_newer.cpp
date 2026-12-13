// libandroid for the guest, part three: functions newer than Android 6, for apps that need a newer Android and for those
// that look the functions up when the phone has them. A library that links to one the guest lacks does not load at all.
//
// The host's are looked up at run time, as the runtime runs on phones older than they are. There the guest gets what such
// a function answers when it cannot do its work; apps ask for the phone's version first, and never call it.
#include "android_numbers.h"
#include "gl_bridge.h"
#include "jni_bridge.h"

#include <android/configuration.h>
#include <android/native_window_jni.h>
#include <android/sensor.h>
#include <dlfcn.h>
#include <map>
#include <memory>
#include <mutex>

struct AChoreographer;

namespace arm32 {

namespace {

// Defines `fn`, the host's function of that name and type, looked up once; null on a phone without it.
#define FN(type, name) static auto fn = reinterpret_cast<type>(dlsym(RTLD_DEFAULT, #name))
#define H(kind, x) handles().get(HandleKind::kind, x)
#define PUT(kind, x) handles().put(HandleKind::kind, x)

// A guest pointer argument as a host pointer of the type the host function takes; null stays null.
template <class T>
T* ptr(std::uint32_t g) { return static_cast<T*>(guest_ptr(g)); }

// ---- shared memory (Android 8): a descriptor, which the guest maps like any other

std::uint64_t a_ASharedMemory_create(Thread& t) {
    FN(int (*)(const char*, std::size_t), ASharedMemory_create);
    Words w{t};
    const char* name = ptr<const char>(w.u32());
    const std::uint32_t size = w.u32();
    return static_cast<std::uint32_t>(fn ? fn(name, size) : -1);
}
// The Java SharedMemory's descriptor (Android 8.1).
std::uint64_t a_ASharedMemory_dupFromJava(Thread& t) {
    FN(int (*)(JNIEnv*, jobject), ASharedMemory_dupFromJava);
    Words w{t};
    w.u32();  // JNIEnv: the calling thread's own is used
    const jobject memory = jni_object(w.u32());
    return static_cast<std::uint32_t>(fn ? fn(jni_env(), memory) : -1);
}
std::uint64_t a_ASharedMemory_getSize(Thread& t) {
    FN(std::size_t (*)(int), ASharedMemory_getSize);
    Words w{t};
    const auto fd = static_cast<int>(w.u32());
    return fn ? static_cast<std::uint32_t>(fn(fd)) : 0;
}
std::uint64_t a_ASharedMemory_setProt(Thread& t) {
    FN(int (*)(int, int), ASharedMemory_setProt);
    Words w{t};
    const auto fd = static_cast<int>(w.u32());
    const auto prot = static_cast<int>(w.u32());
    return static_cast<std::uint32_t>(fn ? fn(fd, prot) : -1);
}

// ---- the choreographer (Android 7): calls back at the start of the next frame, from the looper of the thread that asked

// The host's callbacks: the first one's `long` is 64 bits here.
using FrameCallback = void (*)(long, void*);
using FrameCallback64 = void (*)(std::int64_t, void*);

// A guest callback waiting for its frame.
struct GuestFrameCallback {
    gaddr fn;
    gaddr data;
    bool wide;  // it takes the time as 64 bits; the older kind takes a 32-bit long, which the time does not fit
};

// Calls the guest's, on the thread whose looper this is, and forgets it: each is for one frame.
void call_frame_callback(std::int64_t time, void* p) {
    const std::unique_ptr<GuestFrameCallback> cb(static_cast<GuestFrameCallback*>(p));
    Thread* t = Guest::get().try_current();
    if (!t) return;
    const auto low = static_cast<std::uint32_t>(time), high = static_cast<std::uint32_t>(time >> 32);
    if (cb->wide) t->call(cb->fn, {low, high, cb->data});
    else t->call(cb->fn, {low, cb->data});
}
void call_frame_callback_long(long time, void* p) { call_frame_callback(time, p); }

// Asks the host for the next frame, or the one after a delay, with whichever function the phone has (the 64-bit ones came
// with Android 10).
void post_frame_callback(Thread& t, bool wide, bool delayed) {
    Words w{t};
    auto* choreographer = static_cast<AChoreographer*>(H(kChoreographer, w.u32()));
    const gaddr fn = w.u32(), data = w.u32();
    const std::uint32_t delay = delayed ? w.u32() : 0;
    if (!choreographer || !fn) return;
    static auto post64 = reinterpret_cast<void (*)(AChoreographer*, FrameCallback64, void*, std::uint32_t)>(
        dlsym(RTLD_DEFAULT, "AChoreographer_postFrameCallbackDelayed64"));
    static auto post = reinterpret_cast<void (*)(AChoreographer*, FrameCallback, void*, long)>(
        dlsym(RTLD_DEFAULT, "AChoreographer_postFrameCallbackDelayed"));
    auto* cb = new GuestFrameCallback{fn, data, wide};
    if (post64) post64(choreographer, &call_frame_callback, cb, delay);
    else if (post) post(choreographer, &call_frame_callback_long, cb, static_cast<long>(delay));
    else delete cb;
}

// The calling thread's, or null when it has no looper.
std::uint64_t a_AChoreographer_getInstance(Thread&) {
    FN(AChoreographer* (*)(), AChoreographer_getInstance);
    return fn ? PUT(kChoreographer, fn()) : 0;
}
std::uint64_t a_AChoreographer_postFrameCallback(Thread& t) {
    post_frame_callback(t, false, false);
    return 0;
}
std::uint64_t a_AChoreographer_postFrameCallbackDelayed(Thread& t) {
    post_frame_callback(t, false, true);
    return 0;
}
std::uint64_t a_AChoreographer_postFrameCallback64(Thread& t) {
    post_frame_callback(t, true, false);
    return 0;
}
std::uint64_t a_AChoreographer_postFrameCallbackDelayed64(Thread& t) {
    post_frame_callback(t, true, true);
    return 0;
}

// The callbacks for the display's refresh rate (Android 11) stay until they are taken back, which names them by the
// guest's function and data.
struct RateCallback {
    gaddr fn;
    gaddr data;
};
std::mutex g_rates_lock;
std::map<std::pair<gaddr, gaddr>, std::unique_ptr<RateCallback>> g_rates;

void call_rate_callback(std::int64_t period, void* p) {
    auto* cb = static_cast<RateCallback*>(p);
    if (Thread* t = Guest::get().try_current()) {
        t->call(cb->fn, {static_cast<std::uint32_t>(period), static_cast<std::uint32_t>(period >> 32), cb->data});
    }
}
std::uint64_t a_AChoreographer_registerRefreshRateCallback(Thread& t) {
    FN(void (*)(AChoreographer*, FrameCallback64, void*), AChoreographer_registerRefreshRateCallback);
    Words w{t};
    auto* choreographer = static_cast<AChoreographer*>(H(kChoreographer, w.u32()));
    const gaddr cb = w.u32(), data = w.u32();
    if (!fn || !choreographer || !cb) return 0;
    std::lock_guard<std::mutex> l(g_rates_lock);
    auto& slot = g_rates[{cb, data}];
    // Once for each function and data: a second registration is the first one again.
    if (slot) return 0;
    slot = std::make_unique<RateCallback>(RateCallback{cb, data});
    fn(choreographer, &call_rate_callback, slot.get());
    return 0;
}
std::uint64_t a_AChoreographer_unregisterRefreshRateCallback(Thread& t) {
    FN(void (*)(AChoreographer*, FrameCallback64, void*), AChoreographer_unregisterRefreshRateCallback);
    Words w{t};
    auto* choreographer = static_cast<AChoreographer*>(H(kChoreographer, w.u32()));
    const gaddr cb = w.u32(), data = w.u32();
    std::lock_guard<std::mutex> l(g_rates_lock);
    auto it = g_rates.find({cb, data});
    if (!fn || !choreographer || it == g_rates.end()) return 0;
    fn(choreographer, &call_rate_callback, it->second.get());
    g_rates.erase(it);
    return 0;
}

// ---- single functions

// The Java Surface of a window (Android 8).
std::uint64_t a_ANativeWindow_toSurface(Thread& t) {
    FN(jobject (*)(JNIEnv*, ANativeWindow*), ANativeWindow_toSurface);
    Words w{t};
    w.u32();  // JNIEnv: the calling thread's own is used
    auto* window = static_cast<ANativeWindow*>(H(kWindow, w.u32()));
    return fn && window ? jni_local(fn(jni_env(), window)) : 0;
}
// ACONFIGURATION_SCREENROUND_ANY, 0, where it is not known (Android 11).
std::uint64_t a_AConfiguration_getScreenRound(Thread& t) {
    FN(std::int32_t (*)(AConfiguration*), AConfiguration_getScreenRound);
    Words w{t};
    auto* c = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    return fn && c ? static_cast<std::uint32_t>(fn(c)) : 0;
}
// The same manager as ASensorManager_getInstance gives, which older phones have only (Android 8).
std::uint64_t a_ASensorManager_getInstanceForPackage(Thread& t) {
    FN(ASensorManager* (*)(const char*), ASensorManager_getInstanceForPackage);
    Words w{t};
    const char* package = ptr<const char>(w.u32());
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    return PUT(kSensorManager, fn ? fn(package) : ASensorManager_getInstance());
#pragma clang diagnostic pop
}
// Enables the sensor at a rate, with room for the events to wait in (Android 8). Without the host's: the same without that
// room.
std::uint64_t a_ASensorEventQueue_registerSensor(Thread& t) {
    FN(int (*)(ASensorEventQueue*, const ASensor*, std::int32_t, std::int64_t), ASensorEventQueue_registerSensor);
    Words w{t};
    auto* queue = static_cast<ASensorEventQueue*>(H(kSensorQueue, w.u32()));
    auto* sensor = static_cast<const ASensor*>(H(kSensor, w.u32()));
    const auto period = static_cast<std::int32_t>(w.u32());
    const auto latency = static_cast<std::int64_t>(w.u64());
    if (fn) return static_cast<std::uint32_t>(fn(queue, sensor, period, latency));
    const int r = ASensorEventQueue_enableSensor(queue, sensor);
    return static_cast<std::uint32_t>(r < 0 ? r : ASensorEventQueue_setEventRate(queue, sensor, period));
}

// ---- trace sections that begin and end on different threads, and counters (Android 10)

std::uint64_t a_ATrace_beginAsyncSection(Thread& t) {
    FN(void (*)(const char*, std::int32_t), ATrace_beginAsyncSection);
    Words w{t};
    const char* name = ptr<const char>(w.u32());
    const auto cookie = static_cast<std::int32_t>(w.u32());
    if (fn) fn(name, cookie);
    return 0;
}
std::uint64_t a_ATrace_endAsyncSection(Thread& t) {
    FN(void (*)(const char*, std::int32_t), ATrace_endAsyncSection);
    Words w{t};
    const char* name = ptr<const char>(w.u32());
    const auto cookie = static_cast<std::int32_t>(w.u32());
    if (fn) fn(name, cookie);
    return 0;
}
std::uint64_t a_ATrace_setCounter(Thread& t) {
    FN(void (*)(const char*, std::int64_t), ATrace_setCounter);
    Words w{t};
    const char* name = ptr<const char>(w.u32());
    const auto value = static_cast<std::int64_t>(w.u64());
    if (fn) fn(name, value);
    return 0;
}

}  // namespace

void android_newer_register() {
// Each a_<name> under its stub's number, kAndroid_<name> (android_numbers.h, made from guest/libandroid.list).
#define R(name) register_host_fn(kAndroid_##name, &a_##name)
    R(ASharedMemory_create);
    R(ASharedMemory_dupFromJava);
    R(ASharedMemory_getSize);
    R(ASharedMemory_setProt);
    R(AChoreographer_getInstance);
    R(AChoreographer_postFrameCallback);
    R(AChoreographer_postFrameCallbackDelayed);
    R(AChoreographer_postFrameCallback64);
    R(AChoreographer_postFrameCallbackDelayed64);
    R(AChoreographer_registerRefreshRateCallback);
    R(AChoreographer_unregisterRefreshRateCallback);
    R(ANativeWindow_toSurface);
    R(AConfiguration_getScreenRound);
    R(ASensorManager_getInstanceForPackage);
    R(ASensorEventQueue_registerSensor);
    R(ATrace_beginAsyncSection);
    R(ATrace_endAsyncSection);
    R(ATrace_setCounter);
#undef R
}

}  // namespace arm32
