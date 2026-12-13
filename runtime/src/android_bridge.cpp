// libandroid for the guest: assets, native windows, sensors and the configuration (loopers and input
// in input_bridge.cpp, the NativeActivity functions in native_activity.cpp, those newer than
// Android 6 in android_newer.cpp). Host objects are
// handles; buffers and strings the host returns are copied into guest memory.
// Every function here has a simple stub number (guest/libandroid.list marks none of them
// reentrant): it runs inside the JIT callback and must not call guest code, so guest memory comes
// from fresh pages or the bridges' arena, never from the guest's malloc.
#include "android_numbers.h"
#include "gl_bridge.h"
#include "jni_bridge.h"
#include "looper_callbacks.h"
#include "pacing.h"

#include <android/asset_manager.h>
#include <android/asset_manager_jni.h>
#include <android/configuration.h>
#include <android/native_window_jni.h>
#include <android/sensor.h>
#include <climits>
#include <cstdlib>
#include <mutex>
#include <dlfcn.h>

namespace arm32 {

namespace {

// The host object behind a guest handle of the given kind (see HandleKind), and a host object's
// handle.
#define H(kind, x) handles().get(HandleKind::kind, x)
#define PUT(kind, x) handles().put(HandleKind::kind, x)

// A guest pointer argument as a host pointer of the type the host function takes; null stays null.
template <class T>
T* ptr(std::uint32_t g) { return static_cast<T*>(guest_ptr(g)); }

// Guest copies tied to an asset or a directory, freed with it.
std::mutex g_copies_lock;
std::unordered_map<std::uint32_t, std::pair<gaddr, std::uint32_t>> g_copies;

void forget_copy(std::uint32_t h) {
    std::lock_guard<std::mutex> l(g_copies_lock);
    auto it = g_copies.find(h);
    if (it == g_copies.end()) return;
    // The copy's own pages, mapped for it alone by copy_for.
    gmem().unmap(it->second.first, it->second.second);
    g_copies.erase(it);
}

// The guest copy for handle h, made from size bytes at data the first time (without data: size
// zero bytes, a buffer to fill).
gaddr copy_for(std::uint32_t h, const void* data, std::size_t size) {
    {
        std::lock_guard<std::mutex> l(g_copies_lock);
        auto it = g_copies.find(h);
        // Made once: a second call for the same handle gives the same copy, as a second getBuffer
        // gives the same buffer.
        if (it != g_copies.end()) return it->second.first;
    }
    // Pages of its own, at least one byte long, which start as zeros. The host's buffer lies
    // outside the guest's 4 GB, where guest code cannot read it.
    std::int64_t g = gmem().map(0, static_cast<std::uint32_t>(size ? size : 1), kProtRead | kProtWrite, false, "[asset]");
    // No room left in guest memory: null, as for an asset with no buffer.
    if (g < 0) return 0;
    if (size && data) std::memcpy(gmem().host(static_cast<gaddr>(g)), data, size);
    std::lock_guard<std::mutex> l(g_copies_lock);
    // With its length, for the unmap.
    g_copies[h] = {static_cast<gaddr>(g), static_cast<std::uint32_t>(size ? size : 1)};
    return static_cast<gaddr>(g);
}

// ---- assets

// The host's asset manager for the Java AssetManager, which the guest passes as a JNI handle
// (jni_object).
std::uint64_t a_AAssetManager_fromJava(Thread& t) {
    Words w{t};
    w.u32();  // JNIEnv: the calling thread's own is used
    return PUT(kAssetManager, AAssetManager_fromJava(jni_env(), jni_object(w.u32())));
}
// The name is read where it lies in guest memory. A missing asset is null from the host, and null
// is handle 0.
std::uint64_t a_AAssetManager_open(Thread& t) {
    Words w{t};
    auto* m = static_cast<AAssetManager*>(H(kAssetManager, w.u32()));
    auto* name = ptr<const char>(w.u32());
    return PUT(kAsset, AAssetManager_open(m, name, static_cast<int>(w.u32())));
}
std::uint64_t a_AAssetManager_openDir(Thread& t) {
    Words w{t};
    auto* m = static_cast<AAssetManager*>(H(kAssetManager, w.u32()));
    return PUT(kAssetDir, AAssetManager_openDir(m, ptr<const char>(w.u32())));
}
std::uint64_t a_AAssetDir_getNextFileName(Thread& t) {
    Words w{t};
    std::uint32_t h = w.u32();
    const char* name = AAssetDir_getNextFileName(static_cast<AAssetDir*>(H(kAssetDir, h)));
    // The end of the list: null.
    if (!name) return 0;
    // One name buffer per directory, reused for every name like the host's (made empty: copying
    // PATH_MAX bytes from "" read past the end of the literal).
    gaddr buf = copy_for(h, nullptr, PATH_MAX);
    if (!buf) return 0;
    // strncpy fills the rest with zeros, so no tail of a longer name before it is left; the last
    // byte is never written and stays the zero the pages started as.
    std::strncpy(reinterpret_cast<char*>(gmem().host(buf)), name, PATH_MAX - 1);
    return buf;
}
// Back to the first name; the name buffer stays with the directory.
std::uint64_t a_AAssetDir_rewind(Thread& t) {
    Words w{t};
    AAssetDir_rewind(static_cast<AAssetDir*>(H(kAssetDir, w.u32())));
    return 0;
}
// The host's directory, then its name buffer, then the handle (handles.h). The copy goes before the
// handle: a dropped handle's number may be given to the next object, which must not find this
// one's copy.
std::uint64_t a_AAssetDir_close(Thread& t) {
    Words w{t};
    std::uint32_t h = w.u32();
    AAssetDir_close(static_cast<AAssetDir*>(handles().part(HandleKind::kAssetDir, h)));
    forget_copy(h);
    handles().drop(HandleKind::kAssetDir, h);
    return 0;
}
// The same for an asset, with its getBuffer copy.
std::uint64_t a_AAsset_close(Thread& t) {
    Words w{t};
    std::uint32_t h = w.u32();
    AAsset_close(static_cast<AAsset*>(handles().part(HandleKind::kAsset, h)));
    forget_copy(h);
    handles().drop(HandleKind::kAsset, h);
    return 0;
}
// Straight into the guest's buffer: guest memory is host memory at an offset.
std::uint64_t a_AAsset_read(Thread& t) {
    Words w{t};
    auto* a = static_cast<AAsset*>(H(kAsset, w.u32()));
    void* buf = guest_ptr(w.u32());
    return static_cast<std::uint32_t>(AAsset_read(a, buf, w.u32()));
}
// A 32-bit app's off_t is one signed word: the offset is sign-extended for the host, and the result
// narrowed to r0.
std::uint64_t a_AAsset_seek(Thread& t) {
    Words w{t};
    auto* a = static_cast<AAsset*>(H(kAsset, w.u32()));
    auto offset = static_cast<std::int32_t>(w.u32());
    return static_cast<std::uint32_t>(AAsset_seek(a, offset, static_cast<int>(w.u32())));
}
// The off64_t starts at an even word: r2 and r3, with r1 skipped and whence on the stack. The
// result comes back in r0 and r1.
std::uint64_t a_AAsset_seek64(Thread& t) {
    Words w{t};
    auto* a = static_cast<AAsset*>(H(kAsset, w.u32()));
    auto offset = static_cast<off64_t>(w.u64());
    return static_cast<std::uint64_t>(AAsset_seek64(a, offset, static_cast<int>(w.u32())));
}
// The off_t forms answer in r0 alone, the 64 forms in r0 and r1.
std::uint64_t a_AAsset_getLength(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(AAsset_getLength(static_cast<AAsset*>(H(kAsset, w.u32()))));
}
std::uint64_t a_AAsset_getLength64(Thread& t) {
    Words w{t};
    return static_cast<std::uint64_t>(AAsset_getLength64(static_cast<AAsset*>(H(kAsset, w.u32()))));
}
std::uint64_t a_AAsset_getRemainingLength(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(AAsset_getRemainingLength(static_cast<AAsset*>(H(kAsset, w.u32()))));
}
std::uint64_t a_AAsset_getRemainingLength64(Thread& t) {
    Words w{t};
    return static_cast<std::uint64_t>(AAsset_getRemainingLength64(static_cast<AAsset*>(H(kAsset, w.u32()))));
}
// The whole asset copied into guest memory, once, and freed with the asset (AAsset_close). A host
// with no buffer for it gives null.
std::uint64_t a_AAsset_getBuffer(Thread& t) {
    Words w{t};
    std::uint32_t h = w.u32();
    auto* a = static_cast<AAsset*>(H(kAsset, h));
    const void* data = AAsset_getBuffer(a);
    if (!data) return 0;
    return copy_for(h, data, static_cast<std::size_t>(AAsset_getLength64(a)));
}
// Whether the host reads the asset from memory of its own rather than from a mapped file. The guest's buffer is a copy
// either way, but apps ask this to choose between a buffer and a file descriptor, where the host's answer is the one
// that counts.
std::uint64_t a_AAsset_isAllocated(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(AAsset_isAllocated(static_cast<AAsset*>(H(kAsset, w.u32()))));
}
// A 32-bit app's off_t is one word and the host's may be two: the host writes its own, which are
// narrowed into the guest's. A null pointer from the guest is not written. The descriptor needs no
// change: guest file descriptors are the host's own (syscalls.cpp).
std::uint64_t a_AAsset_openFileDescriptor(Thread& t) {
    Words w{t};
    auto* a = static_cast<AAsset*>(H(kAsset, w.u32()));
    gaddr start = w.u32(), length = w.u32();
    off_t s = 0, n = 0;
    int fd = AAsset_openFileDescriptor(a, &s, &n);
    if (start) *gmem().ptr<std::int32_t>(start) = static_cast<std::int32_t>(s);
    if (length) *gmem().ptr<std::int32_t>(length) = static_cast<std::int32_t>(n);
    return static_cast<std::uint32_t>(fd);
}
// off64_t is two words on both sides: the guest's own variables are handed to the host where they
// lie.
std::uint64_t a_AAsset_openFileDescriptor64(Thread& t) {
    Words w{t};
    auto* a = static_cast<AAsset*>(H(kAsset, w.u32()));
    auto* start = ptr<off64_t>(w.u32());
    auto* length = ptr<off64_t>(w.u32());
    return static_cast<std::uint32_t>(AAsset_openFileDescriptor64(a, start, length));
}

// ---- configuration

std::uint64_t a_AConfiguration_new(Thread&) { return PUT(kConfiguration, AConfiguration_new()); }
std::uint64_t a_AConfiguration_delete(Thread& t) {
    Words w{t};
    std::uint32_t h = w.u32();
    AConfiguration_delete(static_cast<AConfiguration*>(handles().part(HandleKind::kConfiguration, h)));
    handles().drop(HandleKind::kConfiguration, h);
    return 0;
}
std::uint64_t a_AConfiguration_fromAssetManager(Thread& t) {
    Words w{t};
    auto* c = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    AConfiguration_fromAssetManager(c, static_cast<AAssetManager*>(H(kAssetManager, w.u32())));
    return 0;
}
std::uint64_t a_AConfiguration_getDensity(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(AConfiguration_getDensity(static_cast<AConfiguration*>(H(kConfiguration, w.u32()))));
}
std::uint64_t a_AConfiguration_getOrientation(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(AConfiguration_getOrientation(static_cast<AConfiguration*>(H(kConfiguration, w.u32()))));
}
// Every getter that answers with a number: (configuration) -> int32_t.
#define CONFIG_I32(name)                                                                  \
    std::uint64_t a_AConfiguration_##name(Thread& t) {                                   \
        Words w{t};                                                                       \
        return static_cast<std::uint32_t>(                                                \
            AConfiguration_##name(static_cast<AConfiguration*>(H(kConfiguration, w.u32())))); \
    }
CONFIG_I32(getMcc)
CONFIG_I32(getMnc)
CONFIG_I32(getTouchscreen)
CONFIG_I32(getKeyboard)
CONFIG_I32(getNavigation)
CONFIG_I32(getKeysHidden)
CONFIG_I32(getNavHidden)
CONFIG_I32(getSdkVersion)
CONFIG_I32(getScreenSize)
CONFIG_I32(getScreenLong)
CONFIG_I32(getUiModeType)
CONFIG_I32(getUiModeNight)
CONFIG_I32(getScreenWidthDp)
CONFIG_I32(getScreenHeightDp)
CONFIG_I32(getSmallestScreenWidthDp)
CONFIG_I32(getLayoutDirection)
#undef CONFIG_I32
// Every setter that takes a number: (configuration, int32_t).
#define CONFIG_SET(name)                                                                  \
    std::uint64_t a_AConfiguration_##name(Thread& t) {                                   \
        Words w{t};                                                                       \
        auto* c = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));               \
        AConfiguration_##name(c, static_cast<int32_t>(w.u32()));                          \
        return 0;                                                                         \
    }
CONFIG_SET(setMcc)
CONFIG_SET(setMnc)
CONFIG_SET(setOrientation)
CONFIG_SET(setTouchscreen)
CONFIG_SET(setDensity)
CONFIG_SET(setKeyboard)
CONFIG_SET(setNavigation)
CONFIG_SET(setKeysHidden)
CONFIG_SET(setNavHidden)
CONFIG_SET(setSdkVersion)
CONFIG_SET(setScreenSize)
CONFIG_SET(setScreenLong)
CONFIG_SET(setUiModeType)
CONFIG_SET(setUiModeNight)
CONFIG_SET(setScreenWidthDp)
CONFIG_SET(setScreenHeightDp)
CONFIG_SET(setSmallestScreenWidthDp)
CONFIG_SET(setLayoutDirection)
#undef CONFIG_SET
// The two that take a two-letter code, which the host reads where it lies in guest memory.
std::uint64_t a_AConfiguration_setLanguage(Thread& t) {
    Words w{t};
    auto* c = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    AConfiguration_setLanguage(c, ptr<const char>(w.u32()));
    return 0;
}
std::uint64_t a_AConfiguration_setCountry(Thread& t) {
    Words w{t};
    auto* c = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    AConfiguration_setCountry(c, ptr<const char>(w.u32()));
    return 0;
}
// Comparisons of two or three configurations, read in order into locals.
std::uint64_t a_AConfiguration_copy(Thread& t) {
    Words w{t};
    auto* out = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    auto* in = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    AConfiguration_copy(out, in);
    return 0;
}
std::uint64_t a_AConfiguration_diff(Thread& t) {
    Words w{t};
    auto* a = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    auto* b = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    return static_cast<std::uint32_t>(AConfiguration_diff(a, b));
}
std::uint64_t a_AConfiguration_match(Thread& t) {
    Words w{t};
    auto* base = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    auto* requested = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    return static_cast<std::uint32_t>(AConfiguration_match(base, requested));
}
std::uint64_t a_AConfiguration_isBetterThan(Thread& t) {
    Words w{t};
    auto* base = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    auto* test = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    auto* requested = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    return static_cast<std::uint32_t>(AConfiguration_isBetterThan(base, test, requested));
}
// The host writes its two letters straight into the guest's buffer.
std::uint64_t a_AConfiguration_getLanguage(Thread& t) {
    Words w{t};
    auto* c = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    AConfiguration_getLanguage(c, ptr<char>(w.u32()));
    return 0;
}
std::uint64_t a_AConfiguration_getCountry(Thread& t) {
    Words w{t};
    auto* c = static_cast<AConfiguration*>(H(kConfiguration, w.u32()));
    AConfiguration_getCountry(c, ptr<char>(w.u32()));
    return 0;
}

// ---- native windows

// The guest hands this handle to eglCreateWindowSurface, whose bridge finds the host window by it
// (egl_bridge.cpp).
std::uint64_t a_ANativeWindow_fromSurface(Thread& t) {
    Words w{t};
    // The guest's JNIEnv, as in AAssetManager_fromJava: the calling thread's own is used.
    w.u32();
    ANativeWindow* win = ANativeWindow_fromSurface(jni_env(), jni_object(w.u32()));
    return PUT(kWindow, win);
}
std::uint64_t a_ANativeWindow_acquire(Thread& t) {
    Words w{t};
    ANativeWindow_acquire(static_cast<ANativeWindow*>(H(kWindow, w.u32())));
    return 0;
}
std::uint64_t a_ANativeWindow_release(Thread& t) {
    Words w{t};
    // The handle stays: the window may still be referenced by others.
    ANativeWindow_release(static_cast<ANativeWindow*>(H(kWindow, w.u32())));
    return 0;
}
std::uint64_t a_ANativeWindow_getWidth(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ANativeWindow_getWidth(static_cast<ANativeWindow*>(H(kWindow, w.u32()))));
}
std::uint64_t a_ANativeWindow_getHeight(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ANativeWindow_getHeight(static_cast<ANativeWindow*>(H(kWindow, w.u32()))));
}
std::uint64_t a_ANativeWindow_getFormat(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ANativeWindow_getFormat(static_cast<ANativeWindow*>(H(kWindow, w.u32()))));
}
std::uint64_t a_ANativeWindow_setBuffersGeometry(Thread& t) {
    Words w{t};
    auto* win = static_cast<ANativeWindow*>(H(kWindow, w.u32()));
    auto width = static_cast<int32_t>(w.u32());
    auto height = static_cast<int32_t>(w.u32());
    return static_cast<std::uint32_t>(ANativeWindow_setBuffersGeometry(win, width, height, static_cast<int32_t>(w.u32())));
}

// ---- sensors. ASensorEvent has no pointers and the same layout on 32 and 64 bits.

std::uint64_t a_ASensorManager_getInstance(Thread&) {
// The form the guest calls, which the host's headers mark deprecated.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    return PUT(kSensorManager, ASensorManager_getInstance());
#pragma clang diagnostic pop
}
std::uint64_t a_ASensorManager_getSensorList(Thread& t) {
    Words w{t};
    auto* m = static_cast<ASensorManager*>(H(kSensorManager, w.u32()));
    gaddr out = w.u32();
    ASensorList list = nullptr;
    int n = ASensorManager_getSensorList(m, &list);
    // The host's error, passed on, and nothing written.
    if (n < 0) return static_cast<std::uint32_t>(n);
    // The guest gets an array of sensor handles in long-lived memory.
    gaddr array = arena_alloc(static_cast<std::size_t>(n) * 4 + 4);
    for (int i = 0; i < n; ++i) *gmem().ptr<std::uint32_t>(array + static_cast<gaddr>(i) * 4) = PUT(kSensor, list[i]);
    // Through the guest's ASensorList pointer, as the host returns its list.
    if (out) *gmem().ptr<std::uint32_t>(out) = array;
    return static_cast<std::uint32_t>(n);
}
std::uint64_t a_ASensorManager_getDefaultSensor(Thread& t) {
    Words w{t};
    auto* m = static_cast<ASensorManager*>(H(kSensorManager, w.u32()));
    return PUT(kSensor, ASensorManager_getDefaultSensor(m, static_cast<int>(w.u32())));
}
// The same, choosing between the sensor that wakes the phone and the one that does not (a bool in a whole word).
std::uint64_t a_ASensorManager_getDefaultSensorEx(Thread& t) {
    Words w{t};
    auto* m = static_cast<ASensorManager*>(H(kSensorManager, w.u32()));
    auto type = static_cast<int>(w.u32());
    return PUT(kSensor, ASensorManager_getDefaultSensorEx(m, type, (w.u32() & 0xff) != 0));
}
std::uint64_t a_ASensorManager_createEventQueue(Thread& t) {
    Words w{t};
    auto* m = static_cast<ASensorManager*>(H(kSensorManager, w.u32()));
    auto* looper = static_cast<ALooper*>(H(kLooper, w.u32()));
    auto ident = static_cast<int>(w.u32());
    gaddr fn = w.u32();
    gaddr data = w.u32();
    // The looper calls the callback inside a poll, which is where guest code may run.
    const LooperCallback cb = add_looper_callback(fn, data);
    ASensorEventQueue* q = ASensorManager_createEventQueue(m, looper, ident, cb.fn, cb.data);
    if (q) keep_looper_callback(cb, q, -1);
    else drop_looper_callback(cb);
    return PUT(kSensorQueue, q);
}
std::uint64_t a_ASensorManager_destroyEventQueue(Thread& t) {
    Words w{t};
    auto* m = static_cast<ASensorManager*>(H(kSensorManager, w.u32()));
    std::uint32_t q = w.u32();
    // The handle goes whatever the host answers.
    auto* queue = static_cast<ASensorEventQueue*>(handles().part(HandleKind::kSensorQueue, q));
    // Before the queue is freed and another one may have its address.
    drop_looper_callback(queue, -1);
    int r = ASensorManager_destroyEventQueue(m, queue);
    handles().drop(HandleKind::kSensorQueue, q);
    return static_cast<std::uint32_t>(r);
}
// Sensor handles are the ones getSensorList and getDefaultSensor gave out; any other is null to the
// host.
std::uint64_t a_ASensorEventQueue_enableSensor(Thread& t) {
    Words w{t};
    auto* q = static_cast<ASensorEventQueue*>(H(kSensorQueue, w.u32()));
    return static_cast<std::uint32_t>(ASensorEventQueue_enableSensor(q, static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensorEventQueue_disableSensor(Thread& t) {
    Words w{t};
    auto* q = static_cast<ASensorEventQueue*>(H(kSensorQueue, w.u32()));
    return static_cast<std::uint32_t>(ASensorEventQueue_disableSensor(q, static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensorEventQueue_setEventRate(Thread& t) {
    Words w{t};
    auto* q = static_cast<ASensorEventQueue*>(H(kSensorQueue, w.u32()));
    auto* s = static_cast<const ASensor*>(H(kSensor, w.u32()));
    return static_cast<std::uint32_t>(ASensorEventQueue_setEventRate(q, s, static_cast<int32_t>(w.u32())));
}
std::uint64_t a_ASensorEventQueue_hasEvents(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ASensorEventQueue_hasEvents(static_cast<ASensorEventQueue*>(H(kSensorQueue, w.u32()))));
}
std::uint64_t a_ASensorEventQueue_getEvents(Thread& t) {
    static_assert(sizeof(ASensorEvent) == 104, "ASensorEvent must keep its 32-bit layout");
    Words w{t};
    auto* q = static_cast<ASensorEventQueue*>(H(kSensorQueue, w.u32()));
    // The host writes the events straight into the guest's array; the assert above stops the build
    // if a host header ever lays the event out otherwise.
    auto* events = ptr<ASensorEvent>(w.u32());
    return static_cast<std::uint32_t>(ASensorEventQueue_getEvents(q, events, w.u32()));
}
// Copied into the bridges' long-lived memory, never freed: the guest may keep the pointer, as it
// may the host's.
std::uint64_t a_ASensor_getName(Thread& t) {
    Words w{t};
    return arena_string(ASensor_getName(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensor_getVendor(Thread& t) {
    Words w{t};
    return arena_string(ASensor_getVendor(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensor_getType(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ASensor_getType(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensor_getResolution(Thread& t) {
    Words w{t};
    // A float result goes back as its bits in r0 (softfp).
    return float_bits(ASensor_getResolution(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensor_getMinDelay(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ASensor_getMinDelay(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensor_getFifoMaxEventCount(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ASensor_getFifoMaxEventCount(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensor_getFifoReservedEventCount(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ASensor_getFifoReservedEventCount(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensor_getReportingMode(Thread& t) {
    Words w{t};
    return static_cast<std::uint32_t>(ASensor_getReportingMode(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
// A string of the host's, copied as the name is.
std::uint64_t a_ASensor_getStringType(Thread& t) {
    Words w{t};
    return arena_string(ASensor_getStringType(static_cast<const ASensor*>(H(kSensor, w.u32()))));
}
std::uint64_t a_ASensor_isWakeUpSensor(Thread& t) {
    Words w{t};
    return ASensor_isWakeUpSensor(static_cast<const ASensor*>(H(kSensor, w.u32())));
}

// ---- system trace sections (Android 6): looked up, since the runtime runs on Android 5 too, where nothing is traced

std::uint64_t a_ATrace_beginSection(Thread& t) {
    static auto fn = reinterpret_cast<void (*)(const char*)>(dlsym(RTLD_DEFAULT, "ATrace_beginSection"));
    Words w{t};
    if (fn) fn(ptr<const char>(w.u32()));
    return 0;
}
std::uint64_t a_ATrace_endSection(Thread&) {
    static auto fn = reinterpret_cast<void (*)()>(dlsym(RTLD_DEFAULT, "ATrace_endSection"));
    if (fn) fn();
    return 0;
}
std::uint64_t a_ATrace_isEnabled(Thread&) {
    static auto fn = reinterpret_cast<bool (*)()>(dlsym(RTLD_DEFAULT, "ATrace_isEnabled"));
    return fn && fn();
}

}  // namespace

void android_register() {
// Each a_<name> under its stub's number, kAndroid_<name> (android_numbers.h, made from
// guest/libandroid.list).
#define R(name) register_host_fn(kAndroid_##name, &a_##name)
    R(AAssetManager_fromJava);
    R(AAssetManager_open);
    R(AAssetManager_openDir);
    R(AAssetDir_getNextFileName);
    R(AAssetDir_close);
    R(AAsset_close);
    R(AAsset_read);
    R(AAsset_seek);
    R(AAsset_seek64);
    R(AAsset_getLength);
    R(AAsset_getLength64);
    R(AAsset_getRemainingLength);
    R(AAsset_getRemainingLength64);
    R(AAsset_getBuffer);
    R(AAsset_openFileDescriptor);
    R(AAsset_openFileDescriptor64);
    R(AConfiguration_new);
    R(AConfiguration_delete);
    R(AConfiguration_fromAssetManager);
    R(AConfiguration_getDensity);
    R(AConfiguration_getOrientation);
    R(AConfiguration_getLanguage);
    R(AConfiguration_getCountry);
    R(AConfiguration_getMcc);
    R(AConfiguration_getMnc);
    R(AConfiguration_getTouchscreen);
    R(AConfiguration_getKeyboard);
    R(AConfiguration_getNavigation);
    R(AConfiguration_getKeysHidden);
    R(AConfiguration_getNavHidden);
    R(AConfiguration_getSdkVersion);
    R(AConfiguration_getScreenSize);
    R(AConfiguration_getScreenLong);
    R(AConfiguration_getUiModeType);
    R(AConfiguration_getUiModeNight);
    R(AConfiguration_getScreenWidthDp);
    R(AConfiguration_getScreenHeightDp);
    R(AConfiguration_getSmallestScreenWidthDp);
    R(AConfiguration_getLayoutDirection);
    R(AConfiguration_copy);
    R(AConfiguration_diff);
    R(AConfiguration_match);
    R(AConfiguration_isBetterThan);
    R(ANativeWindow_fromSurface);
    R(ANativeWindow_acquire);
    R(ANativeWindow_release);
    R(ANativeWindow_getWidth);
    R(ANativeWindow_getHeight);
    R(ANativeWindow_getFormat);
    R(ANativeWindow_setBuffersGeometry);
    R(ASensorManager_getInstance);
    R(ASensorManager_getSensorList);
    R(ASensorManager_getDefaultSensor);
    R(ASensorManager_createEventQueue);
    R(ASensorManager_destroyEventQueue);
    R(ASensorEventQueue_enableSensor);
    R(ASensorEventQueue_disableSensor);
    R(ASensorEventQueue_setEventRate);
    R(ASensorEventQueue_hasEvents);
    R(ASensorEventQueue_getEvents);
    R(ASensor_getName);
    R(ASensor_getVendor);
    R(ASensor_getType);
    R(ASensor_getResolution);
    R(ASensor_getMinDelay);
    R(AAsset_isAllocated);
    R(AAssetDir_rewind);
    R(AConfiguration_setMcc);
    R(AConfiguration_setMnc);
    R(AConfiguration_setLanguage);
    R(AConfiguration_setCountry);
    R(AConfiguration_setOrientation);
    R(AConfiguration_setTouchscreen);
    R(AConfiguration_setDensity);
    R(AConfiguration_setKeyboard);
    R(AConfiguration_setNavigation);
    R(AConfiguration_setKeysHidden);
    R(AConfiguration_setNavHidden);
    R(AConfiguration_setSdkVersion);
    R(AConfiguration_setScreenSize);
    R(AConfiguration_setScreenLong);
    R(AConfiguration_setUiModeType);
    R(AConfiguration_setUiModeNight);
    R(AConfiguration_setScreenWidthDp);
    R(AConfiguration_setScreenHeightDp);
    R(AConfiguration_setSmallestScreenWidthDp);
    R(AConfiguration_setLayoutDirection);
    R(ASensorManager_getDefaultSensorEx);
    R(ASensor_getFifoMaxEventCount);
    R(ASensor_getFifoReservedEventCount);
    R(ASensor_getReportingMode);
    R(ASensor_getStringType);
    R(ASensor_isWakeUpSensor);
    R(ATrace_beginSection);
    R(ATrace_endSection);
    R(ATrace_isEnabled);
#undef R
}

}  // namespace arm32
