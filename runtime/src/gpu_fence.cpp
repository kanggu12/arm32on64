// When the GPU got to a point in its work (gpu_fence.h).
#include "gpu_fence.h"

#include "host.h"

#include <EGL/eglext.h>
#include <GLES2/gl2.h>
#include <algorithm>
#include <android/sync.h>
#include <cstring>
#include <ctime>
#include <dlfcn.h>
#include <poll.h>
#include <unistd.h>

namespace arm32 {

namespace {

// The host's calls, null where this device or this Android lacks one. libsync came with Android 8, after the one that
// the runtime is built for.
struct Calls {
    decltype(::eglQueryString)* query = nullptr;
    PFNEGLCREATESYNCKHRPROC create = nullptr;
    PFNEGLDESTROYSYNCKHRPROC destroy = nullptr;
    PFNEGLDUPNATIVEFENCEFDANDROIDPROC dup = nullptr;
    decltype(::glFlush)* flush = nullptr;
    struct sync_file_info* (*info)(int) = nullptr;
    void (*free)(struct sync_file_info*) = nullptr;
    bool all = false;
};

const Calls& calls(EGLDisplay d) {
    static const Calls c = [d] {
        Calls r;
        r.query = reinterpret_cast<decltype(r.query)>(gl_proc("eglQueryString"));
        const char* const has = r.query ? r.query(d, EGL_EXTENSIONS) : nullptr;
        void* const lib = dlopen("libsync.so", RTLD_NOW | RTLD_LOCAL);
        if (!has || !std::strstr(has, "EGL_ANDROID_native_fence_sync") || !lib) return r;
        r.create = reinterpret_cast<decltype(r.create)>(gl_proc("eglCreateSyncKHR"));
        r.destroy = reinterpret_cast<decltype(r.destroy)>(gl_proc("eglDestroySyncKHR"));
        r.dup = reinterpret_cast<decltype(r.dup)>(gl_proc("eglDupNativeFenceFDANDROID"));
        r.flush = reinterpret_cast<decltype(r.flush)>(gl_proc("glFlush"));
        r.info = reinterpret_cast<decltype(r.info)>(dlsym(lib, "sync_file_info"));
        r.free = reinterpret_cast<decltype(r.free)>(dlsym(lib, "sync_file_info_free"));
        r.all = r.create && r.destroy && r.dup && r.flush && r.info && r.free;
        return r;
    }();
    return c;
}

std::int64_t now_ns() {
    timespec ts{};
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return std::int64_t{ts.tv_sec} * 1000000000 + ts.tv_nsec;
}

}  // namespace

bool GpuFence::available(EGLDisplay d) { return calls(d).all; }

GpuFence::GpuFence(EGLDisplay d) {
    const Calls& c = calls(d);
    if (!c.all) return;
    const EGLSyncKHR sync = c.create(d, EGL_SYNC_NATIVE_FENCE_ANDROID, nullptr);
    if (sync == EGL_NO_SYNC_KHR) return;
    at_ = now_ns();
    // It has a file descriptor once it is on its way to the GPU.
    c.flush();
    fd_ = c.dup(d, sync);
    c.destroy(d, sync);
    // Looked at once without waiting: the kernel then takes the time when the fence is reached. Without anybody who waits for
    // it, it may take it when it is first asked for the time.
    pollfd look{fd_, POLLIN, 0};
    if (fd_ >= 0) poll(&look, 1, 0);
}

GpuFence::~GpuFence() {
    if (fd_ >= 0) close(fd_);
}

std::int64_t GpuFence::reached() const {
    if (fd_ < 0) return 0;
    const Calls& c = calls(EGL_NO_DISPLAY);
    struct sync_file_info* const info = c.info(fd_);
    if (!info) return 0;
    // Made of more than one, it is reached with the last of them. A status of 1 is reached, 0 not yet, and below an error.
    std::uint64_t last = 0;
    if (info->status == 1) {
        const sync_fence_info* const each = sync_get_fence_info(info);
        for (std::uint32_t i = 0; i < info->num_fences; ++i) last = std::max<std::uint64_t>(last, each[i].timestamp_ns);
    }
    c.free(info);
    return static_cast<std::int64_t>(last);
}

}  // namespace arm32
