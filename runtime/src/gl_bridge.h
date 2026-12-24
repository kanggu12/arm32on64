// Shared by the system API bridges (EGL, OpenGL ES, libandroid, OpenSL ES, media): argument reading,
// pointer translation, long-lived guest memory and 32-bit handles for host objects.
#pragma once

#include "guest.h"
#include "handles.h"

#include <array>
#include <cstring>
#include <unordered_map>

namespace arm32 {

// The arguments of a stub call: r0-r3, then the caller's stack; 64-bit values at even positions.
struct Words {
    Thread& t;
    unsigned i = 0;
    std::uint32_t u32() { return t.arg(i++); }
    std::uint64_t u64() {
        if (i & 1) ++i;
        std::uint64_t lo = t.arg(i++);
        return lo | (std::uint64_t{t.arg(i++)} << 32);
    }
};

inline float as_float(std::uint32_t bits) {
    float f;
    std::memcpy(&f, &bits, 4);
    return f;
}
inline std::uint32_t float_bits(float f) {
    std::uint32_t b;
    std::memcpy(&b, &f, 4);
    return b;
}

inline Memory& gmem() { return Guest::get().proc.mem; }

// A GL pointer argument as a host pointer; null stays null. mmap places no guest memory below
// kLowestGuestPointer (runtime.h), so smaller non-zero values are offsets into GL buffers and
// pass through unchanged; anything above is guest memory, mapped or not (an unmapped one faults
// in the reservation instead of reaching some host memory at that low address).
void* gl_ptr(std::uint32_t v);
// A pointer argument of the other bridges (EGL, OpenSL ES, libandroid), which take no offsets.
inline void* guest_ptr(std::uint32_t v) { return v ? gmem().host(v) : nullptr; }
// A host pointer into guest memory back as a guest address (0 if it is outside).
gaddr guest_addr(const void* host);

// Long-lived guest memory owned by the bridges: strings and tables handed to the guest.
gaddr arena_alloc(std::size_t size);
// The host's string in guest memory, one copy for each text. By the text, not by its address: a string that belongs to an
// object (the extensions of a GL context) goes with it, and another one may be at its address then.
gaddr arena_string(const char* s);

// Host GL entry point by name; null if the host does not have it.
void* gl_proc(const char* name);
// Logged once per name, returns 0 to the guest.
std::uint64_t gl_missing(const char* name);

// Generated: host functions for every GL function, and their names in stub order.
void gl_register();
extern const char* const kGlNames[];
extern const std::size_t kGlCount;

// Written by hand (gl_special.cpp).
#define ARM32_GL_SPECIALS(X)                                                                     \
    X(glGetString) X(glGetStringi) X(glGetIntegerv) X(glGetInteger64v) X(glMapBufferRange)       \
    X(glMapBufferRangeEXT) X(glMapBufferOES) X(glUnmapBuffer) X(glUnmapBufferOES)                \
    X(glFlushMappedBufferRange) X(glFlushMappedBufferRangeEXT) X(glGetBufferPointerv)            \
    X(glGetBufferPointervOES) X(glGetPointerv) X(glGetPointervKHR) X(glGetVertexAttribPointerv)  \
    X(glShaderSource) X(glTransformFeedbackVaryings) X(glGetUniformIndices)                      \
    X(glCreateShaderProgramv) X(glCreateShaderProgramvEXT) X(glFenceSync) X(glFenceSyncAPPLE)    \
    X(glDeleteSync) X(glDeleteSyncAPPLE) X(glIsSync) X(glIsSyncAPPLE) X(glClientWaitSync)        \
    X(glClientWaitSyncAPPLE) X(glWaitSync) X(glWaitSyncAPPLE) X(glGetSynciv) X(glGetSyncivAPPLE) \
    X(glDebugMessageCallback) X(glDebugMessageCallbackKHR) X(glEGLImageTargetTexture2DOES)       \
    X(glEGLImageTargetRenderbufferStorageOES) X(glDeleteBuffers) X(glMultiDrawElementsEXT)       \
    X(glMultiDrawElementsBaseVertexEXT) X(glExtGetBufferPointervQCOM)
#define ARM32_DECLARE(name) std::uint64_t gl_special_##name(Thread& t);
ARM32_GL_SPECIALS(ARM32_DECLARE)
#undef ARM32_DECLARE

// Registration of the hand-written bridges.
void egl_register();
void android_register();
void android_newer_register();
void input_register();
void native_activity_register();
void opensl_register();
void pixels_register();
void aaudio_register();
// Also has the libraries the app loads find the guest's own dlsym (guest/compat.c); the functions the phone's libmediandk
// lacks go out of the guest's when that is loaded.
void media_register();
// The Vulkan bridge (vk_bridge.h), in the runtime's core: the command-line runner has it too.
void vk_register();

}  // namespace arm32
