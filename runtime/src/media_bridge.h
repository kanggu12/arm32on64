// What the two files of the media bridge share (media_bridge.cpp: settings, codecs, files, protected content;
// media_more.cpp: images out of a window, and what each codec can do).
#pragma once

#include "gl_bridge.h"

#include <cstdint>
#include <functional>
#include <media/NdkMediaError.h>

struct AMediaFormat;

namespace arm32 {

// The phone's libmediandk.so function of this name, or null on a phone without it.
void* media_proc(const char* name);

// Defines `fn`, the host's function of that name and type, looked up once.
#define MEDIA_FN(type, name) static auto fn = reinterpret_cast<type>(media_proc(#name))

// What a function answers that cannot do its work here, as one of a phone without it would.
constexpr std::uint32_t kMediaUnsupported = static_cast<std::uint32_t>(AMEDIA_ERROR_UNSUPPORTED);
// For a handle that stands for nothing, where the phone's library would have been given null.
constexpr std::uint32_t kMediaInvalid = static_cast<std::uint32_t>(AMEDIA_ERROR_INVALID_OBJECT);
// What a function that makes something answers on a phone without it, as its stand-in in libarm32absent.so does: an
// object of zero bytes, which nothing else takes for one of its own.
gaddr media_nothing();

// The host's format behind a guest handle, and a host format's handle.
AMediaFormat* media_format(std::uint32_t handle);
std::uint32_t media_format_handle(AMediaFormat* format);

// Writes a 32-bit word where the guest asked for it; nothing for null.
inline void put_u32(std::uint32_t at, std::uint32_t value) {
    if (at) *gmem().ptr<std::uint32_t>(at) = value;
}

// The most of a codec's buffer, an image's planes or a read that the guest is given room for: more than any frame a 32-bit
// app decodes (a 4K frame of 10-bit samples is 25 MB), and less than its 4 GB can spare.
constexpr std::size_t kMediaMost = 256u << 20;

// A copy of `size` bytes in the guest's heap, or 0 when there is no room; and freeing one (0 is none). They call the
// guest's malloc and free: only reentrant functions and callbacks may.
gaddr media_heap_copy(const void* data, std::size_t size);
void media_heap_free(gaddr g);

// A guest buffer of its own pages, which keeps its address while it is large enough.
struct MediaBuffer {
    gaddr at = 0;
    std::uint32_t size = 0;
    // `want` bytes or more: the buffer there is while it is large enough, else a new one in its place. False, the old one
    // kept, when the guest has no room.
    bool reserve(std::size_t want);
    void release();
};

// Registers each function of media_more.cpp under its stub's number, with its name: `add(name, number, function)`.
void media_more_register(const std::function<void(const char*, std::uint32_t, HostFn)>& add);

}  // namespace arm32
