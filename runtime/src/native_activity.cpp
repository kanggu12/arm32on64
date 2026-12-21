// NativeActivity apps: Android opens the library the manifest names (here the proxy, under that name) and calls its
// ANativeActivity_onCreate, without System.loadLibrary and so without JNI_OnLoad. The proxy hands the call here: the
// guest gets an ANativeActivity of its own, laid out for 32 bits, whose callbacks table the guest's onCreate fills; the
// host's table gets functions that call those guest callbacks with the guest's activity, and with guest handles for
// the window, the input queue and the rectangle the host passes.
#include "native_activity.h"

#include "android_numbers.h"
#include "gl_bridge.h"
#include "jni_bridge.h"
#include "pad_input.h"

#include <android/native_activity.h>
#include <jni.h>
#include <cstdlib>
#include <mutex>
#include <unordered_map>
#include <vector>

namespace arm32 {

namespace {

#define H(kind, x) handles().get(HandleKind::kind, x)
#define PUT(kind, x) handles().put(HandleKind::kind, x)

// The guest's ANativeActivity: every pointer one word, as a 32-bit ARM program lays it out.
struct GuestActivity {
    std::uint32_t callbacks;         // its ANativeActivityCallbacks, which the guest fills
    std::uint32_t vm;                // the guest's JavaVM (jni_bridge.cpp)
    std::uint32_t env;               // the guest's JNIEnv: one for every thread, the host's own found per thread
    std::uint32_t clazz;             // a global reference handle to the NativeActivity object
    std::uint32_t internal_data_path;
    std::uint32_t external_data_path;
    std::int32_t sdk_version;
    std::uint32_t instance;          // the guest's own, which it sets in onCreate
    std::uint32_t asset_manager;     // a handle (android_bridge.cpp)
    std::uint32_t obb_path;
};
static_assert(sizeof(GuestActivity) == 40, "ANativeActivity is ten words for a 32-bit app");

// The callbacks in ANativeActivityCallbacks' order, one guest word each.
enum Callback : unsigned {
    kOnStart, kOnResume, kOnSaveInstanceState, kOnPause, kOnStop, kOnDestroy, kOnWindowFocusChanged,
    kOnNativeWindowCreated, kOnNativeWindowResized, kOnNativeWindowRedrawNeeded, kOnNativeWindowDestroyed,
    kOnInputQueueCreated, kOnInputQueueDestroyed, kOnContentRectChanged, kOnConfigurationChanged, kOnLowMemory,
    kCallbackCount
};
static_assert(sizeof(ANativeActivityCallbacks) == kCallbackCount * sizeof(void*), "every host callback is listed");

// One block of the guest's heap per activity: the activity, its callbacks table, and room for the rectangle that
// onContentRectChanged passes (four words).
constexpr std::uint32_t kCallbacksAt = sizeof(GuestActivity);
constexpr std::uint32_t kRectAt = kCallbacksAt + kCallbackCount * 4;
constexpr std::uint32_t kBlockSize = kRectAt + 16;

// An activity: the host's and the guest's, and what the guest got that has to go with it.
struct Activity {
    ANativeActivity* host = nullptr;
    gaddr guest = 0;                 // the block above
    std::uint32_t clazz = 0;         // the guest's global reference handle
    std::vector<gaddr> strings;      // the paths, guest copies
};

// Both ways: the host calls back with its pointer, the guest calls ANativeActivity_finish and the like with its own.
// An app may have more than one activity of this kind at a time (a new one starts before the old one is destroyed).
std::mutex g_lock;
std::unordered_map<ANativeActivity*, Activity> g_by_host;
std::unordered_map<gaddr, ANativeActivity*> g_by_guest;

// The guest's activity and its callback for `which`, 0 when the guest has none; false for an activity this runtime
// does not know (its creation failed).
bool find(ANativeActivity* host, Callback which, gaddr& guest, gaddr& fn) {
    std::lock_guard<std::mutex> l(g_lock);
    auto it = g_by_host.find(host);
    if (it == g_by_host.end()) return false;
    guest = it->second.guest;
    fn = *gmem().ptr<std::uint32_t>(guest + kCallbacksAt + which * 4);
    return true;
}

// Calls the guest's callback for `which`, when it set one, with its activity first and then `args`. The host calls on
// the app's main thread, in Java's NativeActivity: a thread attached to the VM, as a native method's is.
void forward(ANativeActivity* host, Callback which, std::initializer_list<std::uint32_t> args = {}) {
    gaddr guest = 0, fn = 0;
    if (!find(host, which, guest, fn) || !fn) return;
    std::uint32_t words[4] = {guest, 0, 0, 0};
    std::size_t n = 1;
    for (std::uint32_t a : args) words[n++] = a;
    // jni_call_native takes a list: the callbacks have one to three arguments.
    switch (n) {
    case 1: jni_call_native(fn, {words[0]}); break;
    case 2: jni_call_native(fn, {words[0], words[1]}); break;
    default: jni_call_native(fn, {words[0], words[1], words[2]}); break;
    }
}

void on_start(ANativeActivity* a) { forward(a, kOnStart); }
void on_resume(ANativeActivity* a) { forward(a, kOnResume); }
void on_pause(ANativeActivity* a) { forward(a, kOnPause); }
void on_stop(ANativeActivity* a) { forward(a, kOnStop); }
void on_configuration_changed(ANativeActivity* a) { forward(a, kOnConfigurationChanged); }
void on_low_memory(ANativeActivity* a) { forward(a, kOnLowMemory); }

// The size of the view an activity's window has, in pixels, which is the space of its touches, and where it lies on the
// screen: by its methods getWindow, getDecorView, getWidth, getHeight and getLocationOnScreen. 0 by 0 where any of them is
// not there or throws, and at 0, 0 where the place cannot be read. Each call only after the one before went well: no JNI
// call may be made while Java has an exception pending.
void decor_size(JNIEnv* env, jobject activity, int& width, int& height, int& left, int& top) {
    // A method of an object, or null with nothing pending.
    auto method = [&](jobject o, const char* name, const char* signature) -> jmethodID {
        jclass c = env->GetObjectClass(o);
        jmethodID m = c ? env->GetMethodID(c, name, signature) : nullptr;
        if (c) env->DeleteLocalRef(c);
        if (env->ExceptionCheck()) {
            env->ExceptionClear();
            return nullptr;
        }
        return m;
    };
    // An object a method gives, or null with nothing pending.
    auto object = [&](jobject o, jmethodID m) -> jobject {
        jobject r = m ? env->CallObjectMethod(o, m) : nullptr;
        if (env->ExceptionCheck()) {
            env->ExceptionClear();
            return nullptr;
        }
        return r;
    };
    jobject window = object(activity, method(activity, "getWindow", "()Landroid/view/Window;"));
    jobject decor = window ? object(window, method(window, "getDecorView", "()Landroid/view/View;")) : nullptr;
    jmethodID get_width = decor ? method(decor, "getWidth", "()I") : nullptr;
    jmethodID get_height = decor ? method(decor, "getHeight", "()I") : nullptr;
    if (get_width && get_height) {
        width = env->CallIntMethod(decor, get_width);
        height = env->CallIntMethod(decor, get_height);
        if (env->ExceptionCheck()) {
            env->ExceptionClear();
            width = height = 0;
        }
    }
    jmethodID location = width > 0 ? method(decor, "getLocationOnScreen", "([I)V") : nullptr;
    jintArray at = location ? env->NewIntArray(2) : nullptr;
    if (at) {
        env->CallVoidMethod(decor, location, at);
        jint xy[2] = {0, 0};
        if (env->ExceptionCheck()) {
            env->ExceptionClear();
        } else {
            env->GetIntArrayRegion(at, 0, 2, xy);
        }
        left = xy[0];
        top = xy[1];
        env->DeleteLocalRef(at);
    }
    if (decor) env->DeleteLocalRef(decor);
    if (window) env->DeleteLocalRef(window);
}

// Tells the controller's mapping the activity's window size, on the app's main thread, where the host calls. The buffers'
// size says nothing of it: an app may set its own (ANativeWindow_setBuffersGeometry).
void window_size(ANativeActivity* a) {
    if (!a->env || !a->clazz) return;
    int width = 0, height = 0, left = 0, top = 0;
    decor_size(a->env, a->clazz, width, height, left, top);
    pad_window(width, height, left, top);
}

// The controller's mapping hears of the focus first: back from the settings screen, the game's next input goes by the
// mapping made there.
void on_window_focus_changed(ANativeActivity* a, int focused) {
    if (focused) window_size(a);
    pad_focus(focused != 0);
    forward(a, kOnWindowFocusChanged, {static_cast<std::uint32_t>(focused)});
}

// The window as the handle eglCreateWindowSurface and the ANativeWindow functions take (egl_bridge.cpp). The handle
// stays after the window is destroyed, as after ANativeWindow_release: the same window, if it comes back, gets it again.
void on_window_created(ANativeActivity* a, ANativeWindow* w) { forward(a, kOnNativeWindowCreated, {PUT(kWindow, w)}); }
void on_window_resized(ANativeActivity* a, ANativeWindow* w) {
    window_size(a);
    forward(a, kOnNativeWindowResized, {PUT(kWindow, w)});
}
void on_window_redraw_needed(ANativeActivity* a, ANativeWindow* w) { forward(a, kOnNativeWindowRedrawNeeded, {PUT(kWindow, w)}); }
void on_window_destroyed(ANativeActivity* a, ANativeWindow* w) { forward(a, kOnNativeWindowDestroyed, {PUT(kWindow, w)}); }

// The input queue as the handle the AInputQueue functions take (input_bridge.cpp). Once the guest has let go of a
// destroyed queue (its callback returns when its event thread has detached it), the handle goes with the queue.
void on_input_queue_created(ANativeActivity* a, AInputQueue* q) { forward(a, kOnInputQueueCreated, {PUT(kInputQueue, q)}); }
void on_input_queue_destroyed(ANativeActivity* a, AInputQueue* q) {
    const std::uint32_t h = PUT(kInputQueue, q);
    forward(a, kOnInputQueueDestroyed, {h});
    handles().drop(HandleKind::kInputQueue, h);
}

// The rectangle (four int32s, the same on both sides) is copied into the activity's block for the call. It changes as the
// window's views are laid out: the window's size is known then.
void on_content_rect_changed(ANativeActivity* a, const ARect* rect) {
    window_size(a);
    gaddr guest = 0, fn = 0;
    if (!find(a, kOnContentRectChanged, guest, fn) || !fn || !rect) return;
    std::memcpy(gmem().host(guest + kRectAt), rect, sizeof(ARect));
    jni_call_native(fn, {guest, guest + kRectAt});
}

// The guest's saved state, copied into the host's heap: the host frees what this returns with free(), and the guest's
// own copy, which the guest handed over to be freed the same way, goes to the guest's free().
void* on_save_instance_state(ANativeActivity* a, size_t* out_size) {
    *out_size = 0;
    gaddr guest = 0, fn = 0;
    if (!find(a, kOnSaveInstanceState, guest, fn) || !fn) return nullptr;
    Guest& g = Guest::get();
    // The guest's size_t, one word, where its callback writes the size.
    const gaddr size_word = g.malloc(4);
    if (!size_word) return nullptr;
    *gmem().ptr<std::uint32_t>(size_word) = 0;
    const auto state = static_cast<gaddr>(jni_call_native(fn, {guest, size_word}));
    const std::uint32_t size = *gmem().ptr<std::uint32_t>(size_word);
    g.free(size_word);
    if (!state) return nullptr;
    void* copy = size ? std::malloc(size) : nullptr;
    if (copy) {
        std::memcpy(copy, gmem().host(state), size);
        *out_size = size;
    }
    g.free(state);
    return copy;
}

// The guest's onDestroy, then everything the guest got for the activity goes: the host's object goes after this returns.
void on_destroy(ANativeActivity* a) {
    forward(a, kOnDestroy);
    Activity gone;
    {
        std::lock_guard<std::mutex> l(g_lock);
        auto it = g_by_host.find(a);
        if (it == g_by_host.end()) return;
        gone = std::move(it->second);
        g_by_host.erase(it);
        g_by_guest.erase(gone.guest);
    }
    Guest& g = Guest::get();
    for (gaddr s : gone.strings) g.free(s);
    g.free(gone.guest);
    jni_delete_global(gone.clazz);
}

// A guest copy of a host path, kept with the activity; null stays null (an app may have no external storage).
std::uint32_t path_copy(Activity& act, const char* path) {
    if (!path) return 0;
    const gaddr s = Guest::get().strdup(path);
    if (s) act.strings.push_back(s);
    return s;
}

// The host activity behind the guest's pointer, for the ANativeActivity functions the guest calls.
ANativeActivity* host_activity(std::uint32_t guest) {
    std::lock_guard<std::mutex> l(g_lock);
    auto it = g_by_guest.find(guest);
    return it == g_by_guest.end() ? nullptr : it->second;
}

// ANativeActivity_finish and its kin: each asks the host's activity, from any thread (they post to the main thread).
std::uint64_t a_ANativeActivity_finish(Thread& t) {
    Words w{t};
    if (ANativeActivity* a = host_activity(w.u32())) ANativeActivity_finish(a);
    return 0;
}
std::uint64_t a_ANativeActivity_setWindowFormat(Thread& t) {
    Words w{t};
    ANativeActivity* a = host_activity(w.u32());
    const auto format = static_cast<int32_t>(w.u32());
    if (a) ANativeActivity_setWindowFormat(a, format);
    return 0;
}
std::uint64_t a_ANativeActivity_setWindowFlags(Thread& t) {
    Words w{t};
    ANativeActivity* a = host_activity(w.u32());
    const std::uint32_t add = w.u32();
    const std::uint32_t remove = w.u32();
    if (a) ANativeActivity_setWindowFlags(a, add, remove);
    return 0;
}
std::uint64_t a_ANativeActivity_showSoftInput(Thread& t) {
    Words w{t};
    ANativeActivity* a = host_activity(w.u32());
    const std::uint32_t flags = w.u32();
    if (a) ANativeActivity_showSoftInput(a, flags);
    return 0;
}
std::uint64_t a_ANativeActivity_hideSoftInput(Thread& t) {
    Words w{t};
    ANativeActivity* a = host_activity(w.u32());
    const std::uint32_t flags = w.u32();
    if (a) ANativeActivity_hideSoftInput(a, flags);
    return 0;
}

}  // namespace

bool native_activity_create(ANativeActivity* host, gaddr on_create, const void* saved, std::size_t saved_size) {
    Guest& g = Guest::get();
    // The calling thread (the app's main thread) becomes a guest thread here, if it is not one yet, so that the guest's
    // heap can be used from it.
    if (!g.try_current()) return false;
    const gaddr block = g.malloc(kBlockSize);
    if (!block) return false;
    // A callbacks table of zeros: the guest sets the ones it has.
    std::memset(gmem().host(block), 0, kBlockSize);
    Activity act;
    act.host = host;
    act.guest = block;
    act.clazz = jni_new_global(host->clazz);
    GuestActivity ga{};
    ga.callbacks = block + kCallbacksAt;
    ga.vm = jni_guest_vm();
    ga.env = jni_guest_env();
    ga.clazz = act.clazz;
    ga.internal_data_path = path_copy(act, host->internalDataPath);
    ga.external_data_path = path_copy(act, host->externalDataPath);
    ga.sdk_version = host->sdkVersion;
    ga.asset_manager = PUT(kAssetManager, host->assetManager);
    ga.obb_path = path_copy(act, host->obbPath);
    std::memcpy(gmem().host(block), &ga, sizeof ga);
    {
        std::lock_guard<std::mutex> l(g_lock);
        g_by_host[host] = act;
        g_by_guest[block] = host;
    }
    // Every host callback goes to the guest's: the guest fills its table during onCreate, and may change it later.
    ANativeActivityCallbacks* cb = host->callbacks;
    cb->onStart = on_start;
    cb->onResume = on_resume;
    cb->onSaveInstanceState = on_save_instance_state;
    cb->onPause = on_pause;
    cb->onStop = on_stop;
    cb->onDestroy = on_destroy;
    cb->onWindowFocusChanged = on_window_focus_changed;
    cb->onNativeWindowCreated = on_window_created;
    cb->onNativeWindowResized = on_window_resized;
    cb->onNativeWindowRedrawNeeded = on_window_redraw_needed;
    cb->onNativeWindowDestroyed = on_window_destroyed;
    cb->onInputQueueCreated = on_input_queue_created;
    cb->onInputQueueDestroyed = on_input_queue_destroyed;
    cb->onContentRectChanged = on_content_rect_changed;
    cb->onConfigurationChanged = on_configuration_changed;
    cb->onLowMemory = on_low_memory;
    // The saved state, from an activity the system ended and recreates, in guest memory for the call: the guest copies
    // what it keeps (Android's own buffer is freed after onCreate too).
    gaddr state = 0;
    if (saved && saved_size) {
        state = g.malloc(static_cast<std::uint32_t>(saved_size));
        if (state) std::memcpy(gmem().host(state), saved, saved_size);
    }
    // The bootstrap's word of a controller that goes, by the activity's class loader: the runtime's start, on this
    // thread, saw only Android's classes.
    if (host->env) pad_listen(host->env, host->clazz);
    jni_call_native(on_create, {block, state, state ? static_cast<std::uint32_t>(saved_size) : 0});
    if (state) g.free(state);
    return true;
}

void native_activity_register() {
// Each a_<name> under its stub's number (android_numbers.h, made from guest/libandroid.list).
#define R(name) register_host_fn(kAndroid_##name, &a_##name)
    R(ANativeActivity_finish);
    R(ANativeActivity_setWindowFormat);
    R(ANativeActivity_setWindowFlags);
    R(ANativeActivity_showSoftInput);
    R(ANativeActivity_hideSoftInput);
#undef R
}

}  // namespace arm32
