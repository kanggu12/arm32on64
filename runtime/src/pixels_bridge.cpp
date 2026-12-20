// Pixels the guest draws with the CPU: a window locked for software drawing (ANativeWindow_lock, in libandroid) and a
// Java bitmap's pixels (libjnigraphics). The host hands out its own memory for both, outside the guest's 4 GB, where
// guest code cannot reach it; the guest gets a copy in its own memory instead, filled from the host's when locked and
// written back when unlocked, before the host's unlock. Copies are fresh pages (gmem().map), kept for the next lock.
#include "android_numbers.h"
#include "gl_bridge.h"
#include "jni_bridge.h"
#include "jnigraphics_numbers.h"
#include "settings.h"

#include <algorithm>
#include <android/bitmap.h>
#include <android/native_window.h>
#include <cerrno>
#include <dlfcn.h>
#include <mutex>
#include <vector>

namespace arm32 {

namespace {

// The host object behind a guest handle of the given kind (see HandleKind).
#define H(kind, x) handles().get(HandleKind::kind, x)

// One lock for the spare copies and the lists of what is locked; never held over the copying of the pixels, which takes
// milliseconds for a screenful and would make one thread's bitmap wait for another's window.
std::mutex g_lock;

// ---- the copies: guest pages, kept for the next lock instead of unmapped, since an app that draws with the CPU locks
// a window or a bitmap of the same size every frame, and mapping, zero-filling and unmapping a screenful (about 10 MB)
// each time costs more than the copy itself.

struct Copy {
    gaddr at = 0;
    std::uint32_t size = 0;
};
// Two at most: a window's and a bitmap's, or a window's two sizes around a rotation. More would hold guest memory
// that a window gone for good never gives back.
constexpr std::size_t kSpares = 2;
std::vector<Copy> g_spares;

// A copy of at least size bytes: a spare one that is big enough, else new pages. Called with g_lock held.
Copy take_copy(std::uint32_t size) {
    for (std::size_t i = 0; i < g_spares.size(); ++i) {
        if (g_spares[i].size >= size) {
            Copy c = g_spares[i];
            g_spares.erase(g_spares.begin() + static_cast<std::ptrdiff_t>(i));
            return c;
        }
    }
    // At least one byte: an empty bitmap still has an address.
    const std::uint32_t bytes = size ? size : 1;
    std::int64_t at = gmem().map(0, bytes, kProtRead | kProtWrite, false, "[pixels]");
    // No room in guest memory: an empty copy, which the caller reports as the lock failing.
    if (at < 0) return {};
    return {static_cast<gaddr>(at), bytes};
}

// A copy no longer locked: kept as a spare, the smallest one going when there are too many. Called with g_lock held.
void give_back(Copy c) {
    if (!c.at) return;
    g_spares.push_back(c);
    if (g_spares.size() <= kSpares) return;
    auto smallest = std::min_element(g_spares.begin(), g_spares.end(), [](const Copy& a, const Copy& b) { return a.size < b.size; });
    gmem().unmap(smallest->at, smallest->size);
    g_spares.erase(smallest);
}

// ---- windows

// Bytes per pixel of a window buffer format (AHardwareBuffer's numbers, which the window formats share). An unknown
// format is taken as four bytes, the common case.
std::size_t pixel_bytes(std::int32_t format) {
    switch (format) {
    case WINDOW_FORMAT_RGB_565: return 2;
    case 3: return 3;     // RGB_888
    case 0x16: return 8;  // R16G16B16A16_FLOAT
    default: return 4;    // RGBA_8888, RGBX_8888, R10G10B10A2 and the rest
    }
}

// A window locked by the guest: its copy and the rows of the host buffer the copy stands for.
struct WindowLock {
    Copy copy;
    std::uint8_t* bits = nullptr;
    std::size_t from = 0, bytes = 0;  // the part of the buffer the guest may draw over
};
std::unordered_map<ANativeWindow*, WindowLock> g_windows;

// The guest's ANativeWindow_Buffer: as the host's, with a 32-bit pointer.
struct GuestWindowBuffer {
    std::int32_t width, height, stride, format;
    std::uint32_t bits;
    std::uint32_t reserved[6];
};

// ANativeWindow_lock(window, buffer, dirty): the host locks its buffer, the guest gets a copy of it. ARect is four
// int32 on both sides, so the dirty rectangle passes as it is; the host widens it to all it wants redrawn, and only
// those rows are copied in and out (or every row when the guest gives none).
std::uint64_t a_ANativeWindow_lock(Thread& t) {
    Words w{t};
    auto* win = static_cast<ANativeWindow*>(H(kWindow, w.u32()));
    gaddr out = w.u32();
    auto* dirty = static_cast<ARect*>(guest_ptr(w.u32()));
    if (!win || !out) return static_cast<std::uint32_t>(-EINVAL);
    ANativeWindow_Buffer b{};
    std::int32_t r = ANativeWindow_lock(win, &b, dirty);
    // A window already locked, or one whose surface is gone: the host's own error.
    if (r != 0) return static_cast<std::uint32_t>(r);
    const std::size_t row = static_cast<std::size_t>(b.stride) * pixel_bytes(b.format);
    WindowLock lock;
    lock.bits = static_cast<std::uint8_t*>(b.bits);
    std::int32_t top = 0, bottom = b.height;
    if (dirty) {
        // Clamped to the buffer: the rectangle is the host's answer, and the sizes below are computed from it.
        top = std::clamp(dirty->top, 0, b.height);
        bottom = std::clamp(dirty->bottom, top, b.height);
    }
    lock.from = static_cast<std::size_t>(top) * row;
    lock.bytes = static_cast<std::size_t>(bottom - top) * row;
    {
        std::lock_guard<std::mutex> l(g_lock);
        // The whole buffer's size, whatever is dirty: the guest computes its addresses from the buffer's start.
        lock.copy = take_copy(static_cast<std::uint32_t>(row * static_cast<std::size_t>(b.height)));
        if (lock.copy.at) g_windows[win] = lock;
    }
    if (!lock.copy.at) {
        // No guest memory for it: the host's lock is undone, with the frame as it was, and the guest told why.
        ANativeWindow_unlockAndPost(win);
        return static_cast<std::uint32_t>(-ENOMEM);
    }
    // The rows the guest may draw over start as what the window shows, which a partial redraw keeps.
    std::memcpy(gmem().host(lock.copy.at) + lock.from, lock.bits + lock.from, lock.bytes);
    auto* g = gmem().ptr<GuestWindowBuffer>(out);
    g->width = b.width;
    g->height = b.height;
    g->stride = b.stride;
    g->format = b.format;
    g->bits = lock.copy.at;
    std::memset(g->reserved, 0, sizeof g->reserved);
    return 0;
}

// ANativeWindow_unlockAndPost(window): the rows of the copy back into the host's buffer, then the host posts it.
std::uint64_t a_ANativeWindow_unlockAndPost(Thread& t) {
    Words w{t};
    auto* win = static_cast<ANativeWindow*>(H(kWindow, w.u32()));
    if (!win) return static_cast<std::uint32_t>(-EINVAL);
    WindowLock lock;
    {
        std::lock_guard<std::mutex> l(g_lock);
        auto it = g_windows.find(win);
        if (it != g_windows.end()) {
            lock = it->second;
            g_windows.erase(it);
        }
    }
    if (lock.copy.at) {
        std::memcpy(lock.bits + lock.from, gmem().host(lock.copy.at) + lock.from, lock.bytes);
        std::lock_guard<std::mutex> l(g_lock);
        give_back(lock.copy);
    }
    std::int32_t r = ANativeWindow_unlockAndPost(win);
    // A frame on the screen, as a buffer swap is: without it an app that never uses EGL looks hung to the stats. And this
    // process shows the app's screen: what it started with is the one the settings panel goes by.
    if (r == 0) {
        note_frame();
        settings_started();
    }
    return static_cast<std::uint32_t>(r);
}

// ---- bitmaps

// A bitmap the guest has locked: a global reference to know it again at the unlock (the guest may pass another local
// reference to the same bitmap), the host's pixels, the guest's copy and how often it is locked. One copy for every
// lock of a bitmap, as the host gives one address: two parts of an app that lock it at once see each other's pixels.
struct BitmapLock {
    jobject bitmap;
    void* pixels;
    Copy copy;
    std::uint32_t size;
    int count;
};
std::vector<BitmapLock> g_bitmaps;

// The entry of a locked bitmap, or the end of the list. Called with g_lock held.
std::vector<BitmapLock>::iterator find_bitmap(JNIEnv* e, jobject bitmap) {
    return std::find_if(g_bitmaps.begin(), g_bitmaps.end(), [&](const BitmapLock& b) { return e->IsSameObject(b.bitmap, bitmap); });
}

// AndroidBitmap_getInfo(env, bitmap, info): AndroidBitmapInfo is five 32-bit fields on both sides. The guest's JNIEnv
// is not needed: the calling thread's own is used, as in AAssetManager_fromJava.
std::uint64_t b_AndroidBitmap_getInfo(Thread& t) {
    static_assert(sizeof(AndroidBitmapInfo) == 20, "AndroidBitmapInfo must keep its 32-bit layout");
    Words w{t};
    w.u32();
    jobject bitmap = jni_object(w.u32());
    auto* info = static_cast<AndroidBitmapInfo*>(guest_ptr(w.u32()));
    return static_cast<std::uint32_t>(AndroidBitmap_getInfo(jni_env(), bitmap, info));
}

// AndroidBitmap_lockPixels(env, bitmap, addr): the host locks the pixels, the guest gets a copy of all of them (a
// bitmap has no dirty rectangle) and its address in *addr.
std::uint64_t b_AndroidBitmap_lockPixels(Thread& t) {
    Words w{t};
    w.u32();
    jobject bitmap = jni_object(w.u32());
    gaddr addr = w.u32();
    JNIEnv* e = jni_env();
    AndroidBitmapInfo info{};
    int r = AndroidBitmap_getInfo(e, bitmap, &info);
    if (r != ANDROID_BITMAP_RESULT_SUCCESS) return static_cast<std::uint32_t>(r);
    void* pixels = nullptr;
    // One lock on the host for each of the guest's, so that each unlock below has its own.
    r = AndroidBitmap_lockPixels(e, bitmap, &pixels);
    if (r != ANDROID_BITMAP_RESULT_SUCCESS) return static_cast<std::uint32_t>(r);
    const auto size = static_cast<std::uint32_t>(std::size_t{info.stride} * info.height);
    std::lock_guard<std::mutex> l(g_lock);
    auto it = find_bitmap(e, bitmap);
    if (it != g_bitmaps.end()) {
        ++it->count;
    } else {
        Copy c = take_copy(size);
        if (!c.at) {
            // No guest memory for the copy: the host's lock is undone, and the guest told as the host tells of the same.
            AndroidBitmap_unlockPixels(e, bitmap);
            return static_cast<std::uint32_t>(ANDROID_BITMAP_RESULT_ALLOCATION_FAILED);
        }
        // Filled with the lock held, unlike a window's: a second lock of this bitmap must not read it half filled.
        std::memcpy(gmem().host(c.at), pixels, size);
        it = g_bitmaps.insert(g_bitmaps.end(), BitmapLock{e->NewGlobalRef(bitmap), pixels, c, size, 1});
    }
    // A null addr is allowed: the pixels are locked all the same.
    if (addr) *gmem().ptr<std::uint32_t>(addr) = it->copy.at;
    return ANDROID_BITMAP_RESULT_SUCCESS;
}

// AndroidBitmap_unlockPixels(env, bitmap): the copy back into the pixels, then the host's unlock, which tells the
// bitmap it changed.
std::uint64_t b_AndroidBitmap_unlockPixels(Thread& t) {
    Words w{t};
    w.u32();
    jobject bitmap = jni_object(w.u32());
    JNIEnv* e = jni_env();
    {
        std::lock_guard<std::mutex> l(g_lock);
        auto it = find_bitmap(e, bitmap);
        if (it != g_bitmaps.end()) {
            const void* copy = gmem().host(it->copy.at);
            // Only pixels that changed: an immutable bitmap's may lie in memory mapped read-only (one that came from
            // another process), where writing even the same bytes back would fault.
            if (std::memcmp(it->pixels, copy, it->size) != 0) std::memcpy(it->pixels, copy, it->size);
            if (--it->count == 0) {
                give_back(it->copy);
                e->DeleteGlobalRef(it->bitmap);
                g_bitmaps.erase(it);
            }
        }
    }
    return static_cast<std::uint32_t>(AndroidBitmap_unlockPixels(e, bitmap));
}

// AndroidBitmap_getDataSpace(env, bitmap), Android 11: looked up, since the runtime runs on older phones too, where
// the guest is told the bitmap's space is unknown (ADATASPACE_UNKNOWN, 0), as an old bitmap's is.
std::uint64_t b_AndroidBitmap_getDataSpace(Thread& t) {
    Words w{t};
    w.u32();
    jobject bitmap = jni_object(w.u32());
    using Fn = std::int32_t (*)(JNIEnv*, jobject);
    static auto fn = reinterpret_cast<Fn>(dlsym(RTLD_DEFAULT, "AndroidBitmap_getDataSpace"));
    return fn ? static_cast<std::uint32_t>(fn(jni_env(), bitmap)) : 0;
}

}  // namespace

void pixels_register() {
    register_host_fn(kAndroid_ANativeWindow_lock, &a_ANativeWindow_lock);
    register_host_fn(kAndroid_ANativeWindow_unlockAndPost, &a_ANativeWindow_unlockAndPost);
// Each b_<name> under its stub's number, kBitmap_<name> (jnigraphics_numbers.h, made from guest/libjnigraphics.list).
#define R(name) register_host_fn(kBitmap_##name, &b_##name)
    R(AndroidBitmap_getInfo);
    R(AndroidBitmap_lockPixels);
    R(AndroidBitmap_unlockPixels);
    R(AndroidBitmap_getDataSpace);
#undef R
}

}  // namespace arm32
