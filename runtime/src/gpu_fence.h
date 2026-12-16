// A point in the GPU's work, and when the GPU got there: what a frame took it is the time between two of these.
//
// The time is the kernel's own, on the monotonic clock, so it can be read frames later and nothing waits for it. It takes
// EGL_ANDROID_native_fence_sync and Android 8; without them there is no time, and what needs one does without.
#pragma once

#include <EGL/egl.h>
#include <cstdint>
#include <utility>

namespace arm32 {

class GpuFence {
public:
    // Whether this device has them.
    static bool available(EGLDisplay d);
    GpuFence() = default;
    // After all that the calling thread's context was given so far, which goes to the GPU now.
    explicit GpuFence(EGLDisplay d);
    GpuFence(GpuFence&& o) noexcept : fd_(std::exchange(o.fd_, -1)), at_(o.at_) {}
    GpuFence& operator=(GpuFence&& o) noexcept {
        std::swap(fd_, o.fd_);
        at_ = o.at_;
        return *this;
    }
    ~GpuFence();
    explicit operator bool() const { return fd_ >= 0; }
    // When it was made.
    std::int64_t at() const { return at_; }
    // When the GPU got there, in nanoseconds; 0 while it has not, or where that cannot be read.
    std::int64_t reached() const;

private:
    int fd_ = -1;
    std::int64_t at_ = 0;
};

}  // namespace arm32
