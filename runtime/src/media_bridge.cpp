// The phone's media library for the guest (libmediandk): settings, codecs, files and the media services' protected content;
// images out of a window, DRM and what each codec can do are in media_more.cpp.
//
// The guest's libmediandk.so has every function of the NDK's media headers, and each traps to the phone's own
// (guest/libmediandk.list). Objects are handles. Codecs, extractors and the app's own sources of data call the app back
// on threads of their own, which become guest threads for it, as the sound's callbacks do.
//
// Buffers. A codec's buffers are the phone's, outside the guest's 4 GB, and come and go with the codec's own state: a
// codec of Android 10 and later hands out a new block of memory for each input. So the guest has a buffer of its own for
// each index, as large as the codec's, which keeps its address while it is large enough. An input buffer goes to the
// codec when the app queues it, the part the app filled; an output buffer comes from the codec when the app asks for it,
// the part the codec filled. A codec that draws into a window has no output buffers and copies nothing, and video
// players draw so.
//
// Text and bytes that the phone's library hands out and keeps (a setting's string, a codec's name) are copies in the
// guest's heap, tied to what they belong to and freed with it; the functions that make them call the guest's malloc,
// and are reentrant for it (thread.h).
//
// Functions newer than the phone: its library lacks them, and they are taken out of the guest's when it is loaded
// (hide_symbols.h), so that the linker finds those of libarm32absent.so for an app linked to them, which answer as a
// phone without them, and an app that looks one up by name does not find it, as on such a phone. The guest's dlsym looks
// a media name asked for in all libraries at once up in libmediandk.so alone (guest/compat.c).
#include "media_bridge.h"

#include "hide_symbols.h"
#include "media_copy.h"
#include "media_numbers.h"

#include <algorithm>
#include <cinttypes>
#include <cstdio>
#include <dlfcn.h>
#include <map>
#include <media/NdkMediaCodec.h>
#include <media/NdkMediaCrypto.h>
#include <media/NdkMediaDataSource.h>
#include <media/NdkMediaExtractor.h>
#include <media/NdkMediaFormat.h>
#include <media/NdkMediaMuxer.h>
#include <memory>
#include <mutex>
#include <set>
#include <sstream>
#include <vector>

namespace arm32 {

void* media_proc(const char* name) {
    // Every Android a packed app runs on has the library (Android 5 and later); looked up by name all the same.
    static void* lib = dlopen("libmediandk.so", RTLD_NOW | RTLD_LOCAL);
    return lib ? dlsym(lib, name) : nullptr;
}

AMediaFormat* media_format(std::uint32_t handle) { return static_cast<AMediaFormat*>(handles().get(HandleKind::kMediaFormat, handle)); }
std::uint32_t media_format_handle(AMediaFormat* format) { return handles().put(HandleKind::kMediaFormat, format); }

gaddr media_nothing() {
    // The bridges' own memory, zeros that nobody writes.
    static const gaddr nothing = arena_alloc(256);
    return nothing;
}

gaddr media_heap_copy(const void* data, std::size_t size) {
    if (size > kMediaMost) return 0;
    const gaddr g = Guest::get().malloc(static_cast<std::uint32_t>(size ? size : 1));
    if (g && size) std::memcpy(gmem().host(g), data, size);
    return g;
}
void media_heap_free(gaddr g) {
    if (g) Guest::get().free(g);
}

bool MediaBuffer::reserve(std::size_t want) {
    if (at && size >= want) return true;
    if (want > kMediaMost) return false;
    const auto length = static_cast<std::uint32_t>(want ? want : 1);
    const std::int64_t fresh = gmem().map(0, length, kProtRead | kProtWrite, false, "[media]");
    if (fresh < 0) return false;
    if (at) gmem().unmap(at, size);
    at = static_cast<gaddr>(fresh);
    size = length;
    return true;
}
void MediaBuffer::release() {
    if (at) gmem().unmap(at, size);
    at = 0;
    size = 0;
}

namespace {

// The host object of a kind behind a guest handle, and a host object's handle.
#define H(kind, x) handles().get(HandleKind::kind, x)
#define PUT(kind, x) handles().put(HandleKind::kind, x)

// A guest pointer argument as a host pointer of the type the host function takes; null stays null.
template <class T>
T* ptr(std::uint32_t g) { return static_cast<T*>(guest_ptr(g)); }

// A media_status_t, or another 32-bit number, as the guest's r0.
std::uint64_t answer(std::int64_t value) { return static_cast<std::uint32_t>(value); }

// ---- settings (AMediaFormat)

// What a format handed out: its strings and buffers by name, each with its size, and its text.
struct FormatCopies {
    std::map<std::string, std::pair<gaddr, std::size_t>> named;
    gaddr text = 0;
    std::size_t text_size = 0;
};
std::mutex g_formats_lock;
std::unordered_map<AMediaFormat*, FormatCopies> g_format_copies;

// The guest's copy of `size` bytes that a format keeps under `name` (its text for null): the one handed out before while
// the bytes are the same, as the phone's pointer would stay, else a new one in its place.
gaddr format_copy(AMediaFormat* format, const char* name, const void* data, std::size_t size) {
    const auto slot = [&](FormatCopies& copies) -> std::pair<gaddr*, std::size_t*> {
        if (!name) return {&copies.text, &copies.text_size};
        auto& kept = copies.named[name];
        return {&kept.first, &kept.second};
    };
    {
        std::lock_guard<std::mutex> l(g_formats_lock);
        const auto [at, kept_size] = slot(g_format_copies[format]);
        if (*at && *kept_size == size && std::memcmp(gmem().host(*at), data, size) == 0) return *at;
    }
    // Outside the lock, as it calls the guest's malloc.
    const gaddr fresh = media_heap_copy(data, size);
    if (!fresh) return 0;
    gaddr old = 0;
    {
        std::lock_guard<std::mutex> l(g_formats_lock);
        const auto [at, kept_size] = slot(g_format_copies[format]);
        old = *at;
        *at = fresh;
        *kept_size = size;
    }
    media_heap_free(old);
    return fresh;
}

std::uint64_t m_AMediaFormat_new(Thread&) {
    MEDIA_FN(AMediaFormat* (*)(), AMediaFormat_new);
    return fn ? media_format_handle(fn()) : 0;
}
// delete(format): the copies it handed out go with it.
std::uint64_t m_AMediaFormat_delete(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaFormat*), AMediaFormat_delete);
    Words w{t};
    const std::uint32_t h = w.u32();
    // As the phone's: nothing to delete is fine.
    if (!h) return AMEDIA_OK;
    auto* format = static_cast<AMediaFormat*>(handles().part(HandleKind::kMediaFormat, h));
    if (!format) return kMediaInvalid;
    FormatCopies copies;
    {
        // Before the host frees it: a new format may come at the same address, and starts without copies.
        std::lock_guard<std::mutex> l(g_formats_lock);
        auto it = g_format_copies.find(format);
        if (it != g_format_copies.end()) {
            copies = std::move(it->second);
            g_format_copies.erase(it);
        }
    }
    const media_status_t r = fn(format);
    handles().drop(HandleKind::kMediaFormat, h);
    for (const auto& [name, copy] : copies.named) media_heap_free(copy.first);
    media_heap_free(copies.text);
    return answer(r);
}
// toString(format): the text stays the format's until the next call, as on the phone.
std::uint64_t m_AMediaFormat_toString(Thread& t) {
    MEDIA_FN(const char* (*)(AMediaFormat*), AMediaFormat_toString);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* text = format ? fn(format) : nullptr;
    return text ? format_copy(format, nullptr, text, std::strlen(text) + 1) : 0;
}

// Getters of a number written where the guest asks, the same size on both sides: (format, name, T*) -> bool.
#define GET_NUMBER(name, type)                                                       \
    std::uint64_t m_AMediaFormat_##name(Thread& t) {                                 \
        MEDIA_FN(bool (*)(AMediaFormat*, const char*, type*), AMediaFormat_##name);  \
        Words w{t};                                                                  \
        AMediaFormat* format = media_format(w.u32());                                \
        const char* key = ptr<const char>(w.u32());                                  \
        type* out = ptr<type>(w.u32());                                              \
        return fn && format && key && out && fn(format, key, out);                   \
    }
GET_NUMBER(getInt32, std::int32_t)
GET_NUMBER(getInt64, std::int64_t)
GET_NUMBER(getFloat, float)
GET_NUMBER(getDouble, double)
#undef GET_NUMBER
// getSize(format, name, size_t*): the guest's size_t is 32 bits.
std::uint64_t m_AMediaFormat_getSize(Thread& t) {
    MEDIA_FN(bool (*)(AMediaFormat*, const char*, std::size_t*), AMediaFormat_getSize);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const gaddr out = w.u32();
    std::size_t value = 0;
    if (!fn || !format || !key || !out || !fn(format, key, &value)) return false;
    put_u32(out, static_cast<std::uint32_t>(value));
    return true;
}
// getRect(format, name, left, top, right, bottom): four int32_t, as they lie.
std::uint64_t m_AMediaFormat_getRect(Thread& t) {
    MEDIA_FN(bool (*)(AMediaFormat*, const char*, std::int32_t*, std::int32_t*, std::int32_t*, std::int32_t*), AMediaFormat_getRect);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    auto* left = ptr<std::int32_t>(w.u32());
    auto* top = ptr<std::int32_t>(w.u32());
    auto* right = ptr<std::int32_t>(w.u32());
    auto* bottom = ptr<std::int32_t>(w.u32());
    return fn && format && key && left && top && right && bottom && fn(format, key, left, top, right, bottom);
}
// getBuffer(format, name, void** data, size_t* size): a copy of the bytes, the format's.
std::uint64_t m_AMediaFormat_getBuffer(Thread& t) {
    MEDIA_FN(bool (*)(AMediaFormat*, const char*, void**, std::size_t*), AMediaFormat_getBuffer);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const gaddr data_out = w.u32(), size_out = w.u32();
    void* data = nullptr;
    std::size_t size = 0;
    if (!fn || !format || !key || !data_out || !size_out || !fn(format, key, &data, &size)) return false;
    const gaddr copy = format_copy(format, key, data, size);
    if (!copy) return false;
    put_u32(data_out, copy);
    put_u32(size_out, static_cast<std::uint32_t>(size));
    return true;
}
// getString(format, name, const char**): a copy, the format's.
std::uint64_t m_AMediaFormat_getString(Thread& t) {
    MEDIA_FN(bool (*)(AMediaFormat*, const char*, const char**), AMediaFormat_getString);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const gaddr out = w.u32();
    const char* value = nullptr;
    if (!fn || !format || !key || !out || !fn(format, key, &value) || !value) return false;
    const gaddr copy = format_copy(format, key, value, std::strlen(value) + 1);
    if (!copy) return false;
    put_u32(out, copy);
    return true;
}

std::uint64_t m_AMediaFormat_setInt32(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*, const char*, std::int32_t), AMediaFormat_setInt32);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const auto value = static_cast<std::int32_t>(w.u32());
    if (fn && format && key) fn(format, key, value);
    return 0;
}
std::uint64_t m_AMediaFormat_setInt64(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*, const char*, std::int64_t), AMediaFormat_setInt64);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const auto value = static_cast<std::int64_t>(w.u64());
    if (fn && format && key) fn(format, key, value);
    return 0;
}
// A float comes in a core register: 32-bit ARM apps pass them so.
std::uint64_t m_AMediaFormat_setFloat(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*, const char*, float), AMediaFormat_setFloat);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const float value = as_float(w.u32());
    if (fn && format && key) fn(format, key, value);
    return 0;
}
// A double in two of them.
std::uint64_t m_AMediaFormat_setDouble(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*, const char*, double), AMediaFormat_setDouble);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const std::uint64_t bits = w.u64();
    double value = 0;
    std::memcpy(&value, &bits, sizeof value);
    if (fn && format && key) fn(format, key, value);
    return 0;
}
std::uint64_t m_AMediaFormat_setSize(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*, const char*, std::size_t), AMediaFormat_setSize);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const std::size_t value = w.u32();
    if (fn && format && key) fn(format, key, value);
    return 0;
}
std::uint64_t m_AMediaFormat_setRect(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*, const char*, std::int32_t, std::int32_t, std::int32_t, std::int32_t), AMediaFormat_setRect);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    std::int32_t side[4];
    for (std::int32_t& s : side) s = static_cast<std::int32_t>(w.u32());
    if (fn && format && key) fn(format, key, side[0], side[1], side[2], side[3]);
    return 0;
}
// The host copies the string and the bytes.
std::uint64_t m_AMediaFormat_setString(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*, const char*, const char*), AMediaFormat_setString);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const char* value = ptr<const char>(w.u32());
    if (fn && format && key && value) fn(format, key, value);
    return 0;
}
std::uint64_t m_AMediaFormat_setBuffer(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*, const char*, const void*, std::size_t), AMediaFormat_setBuffer);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    const char* key = ptr<const char>(w.u32());
    const void* data = ptr<const void>(w.u32());
    const std::size_t size = w.u32();
    if (fn && format && key && (data || !size)) fn(format, key, data, size);
    return 0;
}
std::uint64_t m_AMediaFormat_clear(Thread& t) {
    MEDIA_FN(void (*)(AMediaFormat*), AMediaFormat_clear);
    Words w{t};
    AMediaFormat* format = media_format(w.u32());
    if (fn && format) fn(format);
    return 0;
}
std::uint64_t m_AMediaFormat_copy(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaFormat*, AMediaFormat*), AMediaFormat_copy);
    Words w{t};
    AMediaFormat* to = media_format(w.u32());
    AMediaFormat* from = media_format(w.u32());
    if (!fn) return kMediaUnsupported;
    return to && from ? answer(fn(to, from)) : kMediaInvalid;
}

// ---- codecs

// An open codec: the guest's buffers and callbacks, by a number of its own, which the host's callbacks get as their
// context. A callback the host still makes while the codec is deleted finds no number then, where a pointer would be
// read after it was freed.
struct Codec {
    std::uintptr_t id = 0;
    std::uint32_t handle = 0;  // the codec's, which the guest's callbacks get as their first argument
    std::mutex lock;
    // The guest's buffers, by index.
    std::unordered_map<std::size_t, MediaBuffer> inputs, outputs;
    // Each output buffer the codec handed over: the range it filled, and whether the guest has it already.
    struct Filled {
        std::int32_t offset = 0, size = 0;
        bool copied = false;
    };
    std::unordered_map<std::size_t, Filled> filled;
    // The guest's callbacks (setAsyncNotifyCallback, setOnFrameRenderedCallback) and their contexts.
    gaddr on_input = 0, on_output = 0, on_format = 0, on_error = 0, context = 0;
    gaddr on_rendered = 0, rendered_context = 0;
    // A page for what a callback gets beside numbers: the buffer's info, and an error's words after it. Callbacks come
    // one at a time, on the codec's own thread.
    MediaBuffer scratch;
    ~Codec() {
        for (auto& [index, b] : inputs) b.release();
        for (auto& [index, b] : outputs) b.release();
        scratch.release();
    }
};
constexpr std::uint32_t kScratchDetail = 64;  // where an error's words start in the page
std::mutex g_codecs_lock;
std::unordered_map<std::uintptr_t, std::shared_ptr<Codec>> g_codecs;
std::unordered_map<AMediaCodec*, std::uintptr_t> g_codec_ids;
std::uintptr_t g_next_codec = 1;

AMediaCodec* codec_of(std::uint32_t h) { return static_cast<AMediaCodec*>(H(kMediaCodec, h)); }
std::shared_ptr<Codec> state_of(AMediaCodec* codec) {
    std::lock_guard<std::mutex> l(g_codecs_lock);
    auto it = g_codec_ids.find(codec);
    return it == g_codec_ids.end() ? nullptr : g_codecs[it->second];
}
std::shared_ptr<Codec> codec_for(void* context) {
    std::lock_guard<std::mutex> l(g_codecs_lock);
    auto it = g_codecs.find(reinterpret_cast<std::uintptr_t>(context));
    return it == g_codecs.end() ? nullptr : it->second;
}

// A codec the host made, with its state here and its handle.
std::uint64_t opened(AMediaCodec* codec) {
    if (!codec) return 0;
    auto c = std::make_shared<Codec>();
    c->handle = PUT(kMediaCodec, codec);
    std::lock_guard<std::mutex> l(g_codecs_lock);
    c->id = g_next_codec++;
    g_codecs[c->id] = c;
    g_codec_ids[codec] = c->id;
    return c->handle;
}

// The three ways to make one: by a name or a type (a string each).
#define CREATE(name)                                              \
    std::uint64_t m_AMediaCodec_##name(Thread& t) {               \
        MEDIA_FN(AMediaCodec* (*)(const char*), AMediaCodec_##name); \
        Words w{t};                                               \
        const char* text = ptr<const char>(w.u32());              \
        return fn && text ? opened(fn(text)) : 0;                 \
    }
CREATE(createCodecByName)
CREATE(createDecoderByType)
CREATE(createEncoderByType)
#undef CREATE

// delete(codec): the host stops the codec's thread, after which no callback comes; then its state here goes.
std::uint64_t m_AMediaCodec_delete(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*), AMediaCodec_delete);
    Words w{t};
    const std::uint32_t h = w.u32();
    if (!h) return AMEDIA_OK;
    auto* codec = static_cast<AMediaCodec*>(handles().part(HandleKind::kMediaCodec, h));
    if (!codec) return kMediaInvalid;
    std::shared_ptr<Codec> c;
    {
        // Out of the tables first: once it is deleted, a codec another thread makes may get the same address.
        std::lock_guard<std::mutex> l(g_codecs_lock);
        auto it = g_codec_ids.find(codec);
        if (it != g_codec_ids.end()) {
            c = g_codecs[it->second];
            g_codecs.erase(it->second);
            g_codec_ids.erase(it);
        }
    }
    const media_status_t r = fn(codec);
    handles().drop(HandleKind::kMediaCodec, h);
    // Its buffers go with the last reference, which a callback that was running may have had.
    return answer(r);
}

// Calls of the codec alone that answer with a status: (codec) -> media_status_t.
#define ON_CODEC(name)                                                  \
    std::uint64_t m_AMediaCodec_##name(Thread& t) {                     \
        MEDIA_FN(media_status_t (*)(AMediaCodec*), AMediaCodec_##name); \
        Words w{t};                                                     \
        AMediaCodec* codec = codec_of(w.u32());                         \
        if (!fn) return kMediaUnsupported;                              \
        return codec ? answer(fn(codec)) : kMediaInvalid;               \
    }
ON_CODEC(start)
ON_CODEC(stop)
ON_CODEC(signalEndOfInputStream)
ON_CODEC(releaseCrypto)
#undef ON_CODEC
// flush: the buffers the app was given are the codec's again, and what they held is forgotten.
std::uint64_t m_AMediaCodec_flush(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*), AMediaCodec_flush);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    if (!codec) return kMediaInvalid;
    if (auto c = state_of(codec)) {
        std::lock_guard<std::mutex> l(c->lock);
        c->filled.clear();
    }
    return answer(fn(codec));
}

// configure(codec, format, window, crypto, flags): the window is the guest's handle of one, as EGL takes it.
std::uint64_t m_AMediaCodec_configure(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, const AMediaFormat*, ANativeWindow*, AMediaCrypto*, std::uint32_t), AMediaCodec_configure);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    AMediaFormat* format = media_format(w.u32());
    auto* window = static_cast<ANativeWindow*>(H(kWindow, w.u32()));
    auto* crypto = static_cast<AMediaCrypto*>(H(kMediaCrypto, w.u32()));
    const std::uint32_t flags = w.u32();
    // The phone's library takes a format for granted.
    if (!codec || !format) return kMediaInvalid;
    return answer(fn(codec, format, window, crypto, flags));
}

// getInputBuffer(codec, index, size_t* size): the guest's buffer for the index, as large as the codec's.
std::uint64_t m_AMediaCodec_getInputBuffer(Thread& t) {
    MEDIA_FN(std::uint8_t* (*)(AMediaCodec*, std::size_t, std::size_t*), AMediaCodec_getInputBuffer);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const std::size_t index = w.u32();
    const gaddr size_out = w.u32();
    auto c = state_of(codec);
    if (!codec || !c) return 0;
    std::size_t capacity = 0;
    if (!fn(codec, index, &capacity)) return 0;
    std::lock_guard<std::mutex> l(c->lock);
    MediaBuffer& buffer = c->inputs[index];
    if (!buffer.reserve(capacity)) return 0;
    put_u32(size_out, static_cast<std::uint32_t>(capacity));
    return buffer.at;
}

// What the guest put in its buffer for `index`, `size` bytes from `offset`, into the codec's, before it is queued.
void copy_input(AMediaCodec* codec, Codec& c, std::size_t index, std::int64_t offset, std::int64_t size) {
    MEDIA_FN(std::uint8_t* (*)(AMediaCodec*, std::size_t, std::size_t*), AMediaCodec_getInputBuffer);
    if (size <= 0) return;
    gaddr from = 0;
    std::size_t have = 0;
    {
        std::lock_guard<std::mutex> l(c.lock);
        auto it = c.inputs.find(index);
        // A buffer the guest never asked for has nothing of its in it.
        if (it == c.inputs.end() || !it->second.at) return;
        from = it->second.at;
        have = it->second.size;
    }
    // The codec's own buffer of that index now; the one the guest's was made for may have been another.
    std::size_t capacity = 0;
    std::uint8_t* to = fn(codec, index, &capacity);
    if (!to) return;
    const auto [begin, end] = media_inside(offset, size, std::min(capacity, have));
    std::memcpy(to + begin, gmem().host(from) + begin, end - begin);
}

// queueInputBuffer(codec, index, off_t offset, size_t size, uint64_t time, uint32_t flags); off_t is 32 bits in the guest.
std::uint64_t m_AMediaCodec_queueInputBuffer(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, std::size_t, off_t, std::size_t, std::uint64_t, std::uint32_t), AMediaCodec_queueInputBuffer);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const std::size_t index = w.u32();
    const auto offset = static_cast<std::int32_t>(w.u32());
    const std::size_t size = w.u32();
    const std::uint64_t time = w.u64();
    const std::uint32_t flags = w.u32();
    auto c = state_of(codec);
    if (!codec || !c) return kMediaInvalid;
    copy_input(codec, *c, index, offset, static_cast<std::int64_t>(size));
    return answer(fn(codec, index, offset, size, time, flags));
}

// The bytes a sample of protected content covers, by its crypto info: its subsamples' clear and encrypted parts.
std::int64_t covered(AMediaCodecCryptoInfo* info) {
    MEDIA_FN(std::size_t (*)(AMediaCodecCryptoInfo*), AMediaCodecCryptoInfo_getNumSubSamples);
    static auto clear = reinterpret_cast<media_status_t (*)(AMediaCodecCryptoInfo*, std::size_t*)>(media_proc("AMediaCodecCryptoInfo_getClearBytes"));
    static auto encrypted = reinterpret_cast<media_status_t (*)(AMediaCodecCryptoInfo*, std::size_t*)>(media_proc("AMediaCodecCryptoInfo_getEncryptedBytes"));
    const std::size_t n = info ? fn(info) : 0;
    if (!n || n > (1u << 16)) return 0;
    std::vector<std::size_t> a(n), b(n);
    if (clear(info, a.data()) != AMEDIA_OK || encrypted(info, b.data()) != AMEDIA_OK) return 0;
    std::int64_t total = 0;
    for (std::size_t i = 0; i < n; ++i) total += static_cast<std::int64_t>(std::min<std::size_t>(a[i] + b[i], kMediaMost));
    return total;
}
// queueSecureInputBuffer(codec, index, off_t offset, info, uint64_t time, uint32_t flags).
std::uint64_t m_AMediaCodec_queueSecureInputBuffer(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, std::size_t, off_t, AMediaCodecCryptoInfo*, std::uint64_t, std::uint32_t),
             AMediaCodec_queueSecureInputBuffer);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const std::size_t index = w.u32();
    const auto offset = static_cast<std::int32_t>(w.u32());
    auto* info = static_cast<AMediaCodecCryptoInfo*>(H(kCryptoInfo, w.u32()));
    const std::uint64_t time = w.u64();
    const std::uint32_t flags = w.u32();
    auto c = state_of(codec);
    if (!codec || !c || !info) return kMediaInvalid;
    copy_input(codec, *c, index, offset, covered(info));
    return answer(fn(codec, index, offset, info, time, flags));
}

// dequeueInputBuffer(codec, int64_t timeout) -> ssize_t: an index, or a negative status.
std::uint64_t m_AMediaCodec_dequeueInputBuffer(Thread& t) {
    MEDIA_FN(ssize_t (*)(AMediaCodec*, std::int64_t), AMediaCodec_dequeueInputBuffer);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const auto timeout = static_cast<std::int64_t>(w.u64());
    return codec ? answer(fn(codec, timeout)) : kMediaInvalid;
}

// An output buffer's info, as the guest's AMediaCodecBufferInfo has it (the same on both sides: two int32_t, an
// int64_t at 8, a uint32_t, 24 bytes).
void put_info(gaddr at, const AMediaCodecBufferInfo& info) {
    if (!at) return;
    std::uint8_t* p = gmem().host(at);
    std::memcpy(p, &info.offset, 4);
    std::memcpy(p + 4, &info.size, 4);
    std::memcpy(p + 8, &info.presentationTimeUs, 8);
    std::memcpy(p + 16, &info.flags, 4);
}
// What the codec filled in an output buffer it handed over.
void note_filled(Codec& c, std::size_t index, const AMediaCodecBufferInfo& info) {
    std::lock_guard<std::mutex> l(c.lock);
    c.filled[index] = Codec::Filled{info.offset, info.size, false};
}

// dequeueOutputBuffer(codec, info*, int64_t timeout): the info is written only with an index, as on the phone.
std::uint64_t m_AMediaCodec_dequeueOutputBuffer(Thread& t) {
    MEDIA_FN(ssize_t (*)(AMediaCodec*, AMediaCodecBufferInfo*, std::int64_t), AMediaCodec_dequeueOutputBuffer);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const gaddr info_out = w.u32();
    const auto timeout = static_cast<std::int64_t>(w.u64());
    auto c = state_of(codec);
    if (!codec || !c) return kMediaInvalid;
    AMediaCodecBufferInfo info{};
    const ssize_t r = fn(codec, &info, timeout);
    if (r >= 0) {
        note_filled(*c, static_cast<std::size_t>(r), info);
        put_info(info_out, info);
    }
    return answer(r);
}

// getOutputBuffer(codec, index, size_t* size): the guest's buffer for the index, with what the codec filled in it.
std::uint64_t m_AMediaCodec_getOutputBuffer(Thread& t) {
    MEDIA_FN(std::uint8_t* (*)(AMediaCodec*, std::size_t, std::size_t*), AMediaCodec_getOutputBuffer);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const std::size_t index = w.u32();
    const gaddr size_out = w.u32();
    auto c = state_of(codec);
    if (!codec || !c) return 0;
    std::size_t capacity = 0;
    // None for a codec that draws into a window.
    const std::uint8_t* data = fn(codec, index, &capacity);
    if (!data) return 0;
    std::lock_guard<std::mutex> l(c->lock);
    MediaBuffer& buffer = c->outputs[index];
    if (!buffer.reserve(capacity)) return 0;
    auto it = c->filled.find(index);
    // Once for each time the codec hands the buffer over; all of it where the guest's range is not known.
    if (it == c->filled.end() || !it->second.copied) {
        const auto [begin, end] = it == c->filled.end() ? std::pair<std::size_t, std::size_t>{0, capacity}
                                                        : media_inside(it->second.offset, it->second.size, capacity);
        std::memcpy(gmem().host(buffer.at) + begin, data + begin, end - begin);
        if (it != c->filled.end()) it->second.copied = true;
    }
    put_u32(size_out, static_cast<std::uint32_t>(capacity));
    return buffer.at;
}

// releaseOutputBuffer(codec, index, bool render): the bool's other bytes are not the caller's to set.
std::uint64_t m_AMediaCodec_releaseOutputBuffer(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, std::size_t, bool), AMediaCodec_releaseOutputBuffer);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const std::size_t index = w.u32();
    const bool render = (w.u32() & 0xff) != 0;
    auto c = state_of(codec);
    if (!codec || !c) return kMediaInvalid;
    {
        std::lock_guard<std::mutex> l(c->lock);
        c->filled.erase(index);
    }
    return answer(fn(codec, index, render));
}
// releaseOutputBufferAtTime(codec, index, int64_t timestampNs).
std::uint64_t m_AMediaCodec_releaseOutputBufferAtTime(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, std::size_t, std::int64_t), AMediaCodec_releaseOutputBufferAtTime);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const std::size_t index = w.u32();
    const auto time = static_cast<std::int64_t>(w.u64());
    auto c = state_of(codec);
    if (!codec || !c) return kMediaInvalid;
    {
        std::lock_guard<std::mutex> l(c->lock);
        c->filled.erase(index);
    }
    return answer(fn(codec, index, time));
}

// Formats the codec makes, which the guest deletes: (codec) and (codec, index).
#define CODEC_FORMAT(name)                                            \
    std::uint64_t m_AMediaCodec_##name(Thread& t) {                   \
        MEDIA_FN(AMediaFormat* (*)(AMediaCodec*), AMediaCodec_##name); \
        Words w{t};                                                   \
        AMediaCodec* codec = codec_of(w.u32());                       \
        return fn && codec ? media_format_handle(fn(codec)) : 0;      \
    }
CODEC_FORMAT(getOutputFormat)
CODEC_FORMAT(getInputFormat)
#undef CODEC_FORMAT
std::uint64_t m_AMediaCodec_getBufferFormat(Thread& t) {
    MEDIA_FN(AMediaFormat* (*)(AMediaCodec*, std::size_t), AMediaCodec_getBufferFormat);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const std::size_t index = w.u32();
    return fn && codec ? media_format_handle(fn(codec, index)) : 0;
}

// Windows: those the guest gives are handles, those the codec makes get one.
std::uint64_t m_AMediaCodec_setOutputSurface(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, ANativeWindow*), AMediaCodec_setOutputSurface);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    auto* window = static_cast<ANativeWindow*>(H(kWindow, w.u32()));
    if (!fn) return kMediaUnsupported;
    return codec ? answer(fn(codec, window)) : kMediaInvalid;
}
std::uint64_t m_AMediaCodec_setInputSurface(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, ANativeWindow*), AMediaCodec_setInputSurface);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    auto* window = static_cast<ANativeWindow*>(H(kWindow, w.u32()));
    if (!fn) return kMediaUnsupported;
    return codec && window ? answer(fn(codec, window)) : kMediaInvalid;
}
std::uint64_t m_AMediaCodec_createInputSurface(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, ANativeWindow**), AMediaCodec_createInputSurface);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const gaddr out = w.u32();
    if (!fn) return kMediaUnsupported;
    if (!codec || !out) return kMediaInvalid;
    ANativeWindow* window = nullptr;
    const media_status_t r = fn(codec, &window);
    if (r == AMEDIA_OK) put_u32(out, PUT(kWindow, window));
    return answer(r);
}
std::uint64_t m_AMediaCodec_createPersistentInputSurface(Thread& t) {
    MEDIA_FN(media_status_t (*)(ANativeWindow**), AMediaCodec_createPersistentInputSurface);
    Words w{t};
    const gaddr out = w.u32();
    if (!fn) return kMediaUnsupported;
    if (!out) return kMediaInvalid;
    ANativeWindow* window = nullptr;
    const media_status_t r = fn(&window);
    if (r == AMEDIA_OK) put_u32(out, PUT(kWindow, window));
    return answer(r);
}
std::uint64_t m_AMediaCodec_setParameters(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, const AMediaFormat*), AMediaCodec_setParameters);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    AMediaFormat* format = media_format(w.u32());
    if (!fn) return kMediaUnsupported;
    return codec && format ? answer(fn(codec, format)) : kMediaInvalid;
}

// getName(codec, char** name): a copy in the guest's heap, which releaseName frees there.
std::uint64_t m_AMediaCodec_getName(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, char**), AMediaCodec_getName);
    static auto release = reinterpret_cast<void (*)(AMediaCodec*, char*)>(media_proc("AMediaCodec_releaseName"));
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const gaddr out = w.u32();
    if (!fn) return kMediaUnsupported;
    if (!codec) return kMediaInvalid;
    char* name = nullptr;
    const media_status_t r = fn(codec, out ? &name : nullptr);
    if (r != AMEDIA_OK || !name) return answer(r);
    const gaddr copy = media_heap_copy(name, std::strlen(name) + 1);
    if (release) release(codec, name);
    if (!copy) return static_cast<std::uint32_t>(AMEDIA_ERROR_UNKNOWN);
    put_u32(out, copy);
    return AMEDIA_OK;
}
std::uint64_t m_AMediaCodec_releaseName(Thread& t) {
    Words w{t};
    w.u32();  // the codec: the name is the guest's copy
    const gaddr name = w.u32();
    // A phone without the function frees nothing, as it handed out nothing (getName).
    if (media_proc("AMediaCodec_releaseName")) media_heap_free(name);
    return 0;
}

// The callbacks of a codec in its asynchronous mode, on the codec's own thread, which becomes a guest thread to call the
// guest's. Each finds the codec by its number.
void on_input_available(AMediaCodec*, void* context, std::int32_t index) {
    auto c = codec_for(context);
    if (!c) return;
    gaddr fn = 0, data = 0;
    {
        std::lock_guard<std::mutex> l(c->lock);
        fn = c->on_input;
        data = c->context;
    }
    Thread* t = Guest::get().try_current();
    if (fn && t) t->call(fn, {c->handle, data, static_cast<std::uint32_t>(index)});
}
// The buffer's info is the guest's to read during the call, in the codec's page.
void on_output_available(AMediaCodec*, void* context, std::int32_t index, AMediaCodecBufferInfo* info) {
    auto c = codec_for(context);
    if (!c || !info || index < 0) return;
    note_filled(*c, static_cast<std::size_t>(index), *info);
    gaddr fn = 0, data = 0, page = 0;
    {
        std::lock_guard<std::mutex> l(c->lock);
        fn = c->on_output;
        data = c->context;
        page = c->scratch.at;
    }
    Thread* t = Guest::get().try_current();
    if (!fn || !page || !t) return;
    put_info(page, *info);
    t->call(fn, {c->handle, data, static_cast<std::uint32_t>(index), page});
}
// The new format is the guest's to delete, as it is the app's on the phone.
void on_format_changed(AMediaCodec*, void* context, AMediaFormat* format) {
    auto c = codec_for(context);
    if (!c) return;
    gaddr fn = 0, data = 0;
    {
        std::lock_guard<std::mutex> l(c->lock);
        fn = c->on_format;
        data = c->context;
    }
    Thread* t = Guest::get().try_current();
    if (fn && t) t->call(fn, {c->handle, data, media_format_handle(format)});
}
// The error's words go in the codec's page, as many as fit.
void on_error(AMediaCodec*, void* context, media_status_t error, std::int32_t action, const char* detail) {
    auto c = codec_for(context);
    if (!c) return;
    gaddr fn = 0, data = 0, page = 0;
    std::uint32_t room = 0;
    {
        std::lock_guard<std::mutex> l(c->lock);
        fn = c->on_error;
        data = c->context;
        page = c->scratch.at;
        room = c->scratch.size;
    }
    Thread* t = Guest::get().try_current();
    if (!fn || !page || room <= kScratchDetail || !t) return;
    const std::size_t n = detail ? std::min<std::size_t>(std::strlen(detail), room - kScratchDetail - 1) : 0;
    char* text = gmem().ptr<char>(page + kScratchDetail);
    if (n) std::memcpy(text, detail, n);
    text[n] = 0;
    t->call(fn, {c->handle, data, static_cast<std::uint32_t>(error), static_cast<std::uint32_t>(action), page + kScratchDetail});
}

// setAsyncNotifyCallback(codec, AMediaCodecOnAsyncNotifyCallback, userdata): the struct of four functions comes by value,
// in r1 to r3 and on the stack, and the host gets the runtime's for those the guest set.
std::uint64_t m_AMediaCodec_setAsyncNotifyCallback(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodec*, AMediaCodecOnAsyncNotifyCallback, void*), AMediaCodec_setAsyncNotifyCallback);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const gaddr input = w.u32(), output = w.u32(), format = w.u32(), error = w.u32(), context = w.u32();
    auto c = state_of(codec);
    if (!fn) return kMediaUnsupported;
    if (!codec || !c) return kMediaInvalid;
    {
        // Before the host has them: a callback may come as soon as it does.
        std::lock_guard<std::mutex> l(c->lock);
        if ((output || error) && !c->scratch.reserve(kPageSize)) return static_cast<std::uint32_t>(AMEDIA_ERROR_UNKNOWN);
        c->on_input = input;
        c->on_output = output;
        c->on_format = format;
        c->on_error = error;
        c->context = context;
    }
    AMediaCodecOnAsyncNotifyCallback host{input ? on_input_available : nullptr, output ? on_output_available : nullptr,
                                          format ? on_format_changed : nullptr, error ? on_error : nullptr};
    return answer(fn(codec, host, reinterpret_cast<void*>(c->id)));
}

// Each frame that reached the window: (codec, userdata, int64_t mediaTimeUs, int64_t systemNano).
void on_rendered(AMediaCodec*, void* context, std::int64_t media_time, std::int64_t system_time) {
    auto c = codec_for(context);
    if (!c) return;
    gaddr fn = 0, data = 0;
    {
        std::lock_guard<std::mutex> l(c->lock);
        fn = c->on_rendered;
        data = c->rendered_context;
    }
    Thread* t = Guest::get().try_current();
    const auto media = static_cast<std::uint64_t>(media_time), system = static_cast<std::uint64_t>(system_time);
    // Each 64-bit number in a pair of registers of its own: r2 and r3, then the stack.
    if (fn && t) {
        t->call(fn, {c->handle, data, static_cast<std::uint32_t>(media), static_cast<std::uint32_t>(media >> 32),
                     static_cast<std::uint32_t>(system), static_cast<std::uint32_t>(system >> 32)});
    }
}
std::uint64_t m_AMediaCodec_setOnFrameRenderedCallback(Thread& t) {
    using Rendered = void (*)(AMediaCodec*, void*, std::int64_t, std::int64_t);
    MEDIA_FN(media_status_t (*)(AMediaCodec*, Rendered, void*), AMediaCodec_setOnFrameRenderedCallback);
    Words w{t};
    AMediaCodec* codec = codec_of(w.u32());
    const gaddr callback = w.u32(), context = w.u32();
    auto c = state_of(codec);
    if (!fn) return kMediaUnsupported;
    if (!codec || !c) return kMediaInvalid;
    {
        std::lock_guard<std::mutex> l(c->lock);
        c->on_rendered = callback;
        c->rendered_context = context;
    }
    return answer(fn(codec, callback ? on_rendered : nullptr, reinterpret_cast<void*>(c->id)));
}

// Numbers alone.
std::uint64_t m_AMediaCodecActionCode_isRecoverable(Thread& t) {
    MEDIA_FN(bool (*)(std::int32_t), AMediaCodecActionCode_isRecoverable);
    Words w{t};
    return fn && fn(static_cast<std::int32_t>(w.u32()));
}
std::uint64_t m_AMediaCodecActionCode_isTransient(Thread& t) {
    MEDIA_FN(bool (*)(std::int32_t), AMediaCodecActionCode_isTransient);
    Words w{t};
    return fn && fn(static_cast<std::int32_t>(w.u32()));
}

// ---- a sample's crypto info: its arrays of size_t are 32 bits in the guest

AMediaCodecCryptoInfo* info_of(std::uint32_t h) { return static_cast<AMediaCodecCryptoInfo*>(H(kCryptoInfo, h)); }

// new(int subsamples, uint8_t key[16], uint8_t iv[16], mode, size_t* clear, size_t* encrypted).
std::uint64_t m_AMediaCodecCryptoInfo_new(Thread& t) {
    MEDIA_FN(AMediaCodecCryptoInfo* (*)(int, std::uint8_t*, std::uint8_t*, cryptoinfo_mode_t, std::size_t*, std::size_t*), AMediaCodecCryptoInfo_new);
    Words w{t};
    const auto n = static_cast<std::int32_t>(w.u32());
    auto* key = ptr<std::uint8_t>(w.u32());
    auto* iv = ptr<std::uint8_t>(w.u32());
    const auto mode = static_cast<cryptoinfo_mode_t>(w.u32());
    const gaddr clear = w.u32(), encrypted = w.u32();
    if (!fn || n < 0 || n > (1 << 16)) return 0;
    std::vector<std::size_t> a(static_cast<std::size_t>(n)), b(static_cast<std::size_t>(n));
    for (std::size_t i = 0; i < a.size(); ++i) {
        if (clear) a[i] = *gmem().ptr<std::uint32_t>(clear + static_cast<gaddr>(i * 4));
        if (encrypted) b[i] = *gmem().ptr<std::uint32_t>(encrypted + static_cast<gaddr>(i * 4));
    }
    return PUT(kCryptoInfo, fn(n, key, iv, mode, clear ? a.data() : nullptr, encrypted ? b.data() : nullptr));
}
std::uint64_t m_AMediaCodecCryptoInfo_delete(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaCodecCryptoInfo*), AMediaCodecCryptoInfo_delete);
    Words w{t};
    const std::uint32_t h = w.u32();
    auto* info = static_cast<AMediaCodecCryptoInfo*>(handles().part(HandleKind::kCryptoInfo, h));
    if (!info) return kMediaInvalid;
    const media_status_t r = fn(info);
    handles().drop(HandleKind::kCryptoInfo, h);
    return answer(r);
}
// setPattern(info, cryptoinfo_pattern_t*): two int32_t, as they lie.
std::uint64_t m_AMediaCodecCryptoInfo_setPattern(Thread& t) {
    MEDIA_FN(void (*)(AMediaCodecCryptoInfo*, cryptoinfo_pattern_t*), AMediaCodecCryptoInfo_setPattern);
    Words w{t};
    AMediaCodecCryptoInfo* info = info_of(w.u32());
    auto* pattern = ptr<cryptoinfo_pattern_t>(w.u32());
    if (fn && info && pattern) fn(info, pattern);
    return 0;
}
std::uint64_t m_AMediaCodecCryptoInfo_getNumSubSamples(Thread& t) {
    MEDIA_FN(std::size_t (*)(AMediaCodecCryptoInfo*), AMediaCodecCryptoInfo_getNumSubSamples);
    Words w{t};
    AMediaCodecCryptoInfo* info = info_of(w.u32());
    return info ? static_cast<std::uint32_t>(fn(info)) : 0;
}
std::uint64_t m_AMediaCodecCryptoInfo_getMode(Thread& t) {
    MEDIA_FN(cryptoinfo_mode_t (*)(AMediaCodecCryptoInfo*), AMediaCodecCryptoInfo_getMode);
    Words w{t};
    AMediaCodecCryptoInfo* info = info_of(w.u32());
    return info ? answer(fn(info)) : kMediaInvalid;
}
// The 16 bytes of the key and of the IV, where the guest asks.
#define INFO_BYTES(name)                                                                       \
    std::uint64_t m_AMediaCodecCryptoInfo_##name(Thread& t) {                                  \
        MEDIA_FN(media_status_t (*)(AMediaCodecCryptoInfo*, std::uint8_t*), AMediaCodecCryptoInfo_##name); \
        Words w{t};                                                                            \
        AMediaCodecCryptoInfo* info = info_of(w.u32());                                        \
        auto* out = ptr<std::uint8_t>(w.u32());                                                \
        return info ? answer(fn(info, out)) : kMediaInvalid;                                   \
    }
INFO_BYTES(getKey)
INFO_BYTES(getIV)
#undef INFO_BYTES
// One size_t for each subsample, written as the guest's 32 bits.
#define INFO_SIZES(name)                                                                       \
    std::uint64_t m_AMediaCodecCryptoInfo_##name(Thread& t) {                                  \
        MEDIA_FN(media_status_t (*)(AMediaCodecCryptoInfo*, std::size_t*), AMediaCodecCryptoInfo_##name); \
        static auto count = reinterpret_cast<std::size_t (*)(AMediaCodecCryptoInfo*)>(          \
            media_proc("AMediaCodecCryptoInfo_getNumSubSamples"));                             \
        Words w{t};                                                                            \
        AMediaCodecCryptoInfo* info = info_of(w.u32());                                        \
        const gaddr out = w.u32();                                                             \
        if (!info) return kMediaInvalid;                                                       \
        std::vector<std::size_t> sizes(std::min<std::size_t>(count(info), 1u << 16));          \
        const media_status_t r = fn(info, out ? sizes.data() : nullptr);                       \
        if (r == AMEDIA_OK && out) {                                                           \
            for (std::size_t i = 0; i < sizes.size(); ++i)                                     \
                put_u32(out + static_cast<gaddr>(i * 4), static_cast<std::uint32_t>(sizes[i])); \
        }                                                                                      \
        return answer(r);                                                                      \
    }
INFO_SIZES(getClearBytes)
INFO_SIZES(getEncryptedBytes)
#undef INFO_SIZES

// ---- the app's own sources of data (AMediaDataSource)

// A source the guest made: its callbacks and their context, by a number of its own, which the host's source has as its
// context. An extractor that takes the source copies its callbacks and its context, on the phone, and keeps calling them
// after the app deleted its source or set others: it gets a copy here too, under a number of its own, which lasts as long
// as the extractor (g_extractor_sources). A number that is no longer here is a source with nothing to read.
//
// No lock is held while the guest's code runs: a callback may call its own source's functions, and the extractor may
// call it from several threads at once, each with a buffer of its own.
struct Source {
    std::uintptr_t id = 0;
    std::mutex lock;  // the fields
    gaddr context = 0, read_at = 0, get_size = 0, close = 0, get_available = 0;
    std::vector<MediaBuffer> spare;  // buffers the guest reads into, which go to the host's after; one for each read at once
    ~Source() {
        for (MediaBuffer& b : spare) b.release();
    }
};
std::mutex g_sources_lock;
std::unordered_map<std::uintptr_t, std::shared_ptr<Source>> g_sources;
std::unordered_map<AMediaDataSource*, std::uintptr_t> g_source_ids;
std::uintptr_t g_next_source = 1;
// The copy of a source each extractor has, by the extractor; under g_sources_lock.
std::unordered_map<AMediaExtractor*, std::uintptr_t> g_extractor_sources;

AMediaDataSource* source_of(std::uint32_t h) { return static_cast<AMediaDataSource*>(H(kDataSource, h)); }
std::shared_ptr<Source> source_state(AMediaDataSource* source) {
    std::lock_guard<std::mutex> l(g_sources_lock);
    auto it = g_source_ids.find(source);
    return it == g_source_ids.end() ? nullptr : g_sources[it->second];
}
std::shared_ptr<Source> source_for(void* context) {
    std::lock_guard<std::mutex> l(g_sources_lock);
    auto it = g_sources.find(reinterpret_cast<std::uintptr_t>(context));
    return it == g_sources.end() ? nullptr : it->second;
}
// A source under a new number, to be forgotten with forget_source.
void keep_source(const std::shared_ptr<Source>& s) {
    std::lock_guard<std::mutex> l(g_sources_lock);
    s->id = g_next_source++;
    g_sources[s->id] = s;
}
void forget_source(std::uintptr_t id) {
    std::lock_guard<std::mutex> l(g_sources_lock);
    g_sources.erase(id);
}
// The extractor's copy of a source goes with the extractor, after the host has deleted it (which closes the source).
void forget_extractor_source(AMediaExtractor* extractor) {
    std::lock_guard<std::mutex> l(g_sources_lock);
    auto it = g_extractor_sources.find(extractor);
    if (it == g_extractor_sources.end()) return;
    g_sources.erase(it->second);
    g_extractor_sources.erase(it);
}

// A guest callback of a source and its context, read under the source's lock: the guest's code then runs without it.
gaddr callback_of(Source& s, gaddr Source::*field, gaddr& context) {
    std::lock_guard<std::mutex> l(s.lock);
    context = s.context;
    return s.*field;
}

// The host's callbacks, on whichever thread reads: the caller's, or one of the media service's binder threads. Without a
// context of the guest's they answer as the phone's library does without one.
ssize_t source_read_at(void* context, off64_t offset, void* data, std::size_t size) {
    auto s = source_for(context);
    Thread* t = Guest::get().try_current();
    if (!s || !t || !data) return -1;
    gaddr guest_context = 0;
    const gaddr fn = callback_of(*s, &Source::read_at, guest_context);
    if (!fn || !guest_context) return -1;
    // A buffer of this read's own, given back after.
    MediaBuffer buffer;
    {
        std::lock_guard<std::mutex> l(s->lock);
        if (!s->spare.empty()) {
            buffer = s->spare.back();
            s->spare.pop_back();
        }
    }
    size = std::min(size, kMediaMost);
    ssize_t answer = -1;
    if (buffer.reserve(size)) {
        const auto at = static_cast<std::uint64_t>(offset);
        const auto n = static_cast<std::int32_t>(t->call(fn, {guest_context, 0, static_cast<std::uint32_t>(at), static_cast<std::uint32_t>(at >> 32), buffer.at,
                                                               static_cast<std::uint32_t>(size)}));
        // No more than was asked for, whatever the guest says.
        const std::size_t got = n > 0 ? std::min<std::size_t>(static_cast<std::size_t>(n), size) : 0;
        if (got) std::memcpy(data, gmem().host(buffer.at), got);
        answer = n > 0 ? static_cast<ssize_t>(got) : n;
    }
    std::lock_guard<std::mutex> l(s->lock);
    if (buffer.at) s->spare.push_back(buffer);
    return answer;
}
// The guest's ssize_t is 32 bits: a size above 2 GB is as a 32-bit phone has it.
ssize_t source_get_size(void* context) {
    auto s = source_for(context);
    Thread* t = Guest::get().try_current();
    if (!s || !t) return -1;
    gaddr guest_context = 0;
    const gaddr fn = callback_of(*s, &Source::get_size, guest_context);
    if (!fn || !guest_context) return -1;
    return static_cast<std::int32_t>(t->call(fn, {guest_context}));
}
void source_close(void* context) {
    auto s = source_for(context);
    Thread* t = Guest::get().try_current();
    if (!s || !t) return;
    gaddr guest_context = 0;
    const gaddr fn = callback_of(*s, &Source::close, guest_context);
    if (fn && guest_context) t->call(fn, {guest_context});
}
ssize_t source_get_available(void* context, off64_t offset) {
    auto s = source_for(context);
    Thread* t = Guest::get().try_current();
    if (!s || !t) return -1;
    gaddr guest_context = 0;
    const gaddr fn = callback_of(*s, &Source::get_available, guest_context);
    if (!fn || !guest_context) return -1;
    const auto at = static_cast<std::uint64_t>(offset);
    return static_cast<std::int32_t>(t->call(fn, {guest_context, 0, static_cast<std::uint32_t>(at), static_cast<std::uint32_t>(at >> 32)}));
}

// new(): the host's source has the number as its context, and the runtime's callbacks once the guest sets its own.
std::uint64_t m_AMediaDataSource_new(Thread&) {
    MEDIA_FN(AMediaDataSource* (*)(), AMediaDataSource_new);
    static auto set_context = reinterpret_cast<void (*)(AMediaDataSource*, void*)>(media_proc("AMediaDataSource_setUserdata"));
    if (!fn) return media_nothing();
    AMediaDataSource* source = fn();
    if (!source) return 0;
    auto s = std::make_shared<Source>();
    keep_source(s);
    {
        std::lock_guard<std::mutex> l(g_sources_lock);
        g_source_ids[source] = s->id;
    }
    set_context(source, reinterpret_cast<void*>(s->id));
    return PUT(kDataSource, source);
}
// newUri(uri, int count, const char* const* keys_and_values): the source is the host's own, with no callbacks here.
std::uint64_t m_AMediaDataSource_newUri(Thread& t) {
    MEDIA_FN(AMediaDataSource* (*)(const char*, int, const char* const*), AMediaDataSource_newUri);
    Words w{t};
    const char* uri = ptr<const char>(w.u32());
    const auto count = static_cast<std::int32_t>(w.u32());
    const gaddr pairs = w.u32();
    if (!fn) return media_nothing();
    if (!uri || count < 0 || count > (1 << 12) || (count && !pairs)) return 0;
    std::vector<const char*> words(static_cast<std::size_t>(count) * 2);
    for (std::size_t i = 0; i < words.size(); ++i) words[i] = ptr<const char>(*gmem().ptr<std::uint32_t>(pairs + static_cast<gaddr>(i * 4)));
    return PUT(kDataSource, fn(uri, count, words.data()));
}
std::uint64_t m_AMediaDataSource_delete(Thread& t) {
    MEDIA_FN(void (*)(AMediaDataSource*), AMediaDataSource_delete);
    Words w{t};
    const std::uint32_t h = w.u32();
    auto* source = static_cast<AMediaDataSource*>(handles().part(HandleKind::kDataSource, h));
    if (!source) return 0;
    {
        // An extractor that took the source has a copy of its own, which stays.
        std::lock_guard<std::mutex> l(g_sources_lock);
        auto it = g_source_ids.find(source);
        if (it != g_source_ids.end()) {
            g_sources.erase(it->second);
            g_source_ids.erase(it);
        }
    }
    fn(source);
    handles().drop(HandleKind::kDataSource, h);
    return 0;
}
std::uint64_t m_AMediaDataSource_setUserdata(Thread& t) {
    Words w{t};
    auto s = source_state(source_of(w.u32()));
    const gaddr context = w.u32();
    if (s) {
        std::lock_guard<std::mutex> l(s->lock);
        s->context = context;
    }
    return 0;
}
// The setters of a callback: the guest's is kept, and the host gets the runtime's, or none for none.
template <gaddr Source::*Field, class Host>
std::uint64_t set_source_callback(Thread& t, const char* name, Host runtime) {
    Words w{t};
    AMediaDataSource* source = source_of(w.u32());
    const gaddr callback = w.u32();
    auto s = source_state(source);
    auto* set = reinterpret_cast<void (*)(AMediaDataSource*, Host)>(media_proc(name));
    if (!s || !set) return 0;
    {
        std::lock_guard<std::mutex> l(s->lock);
        (*s).*Field = callback;
    }
    set(source, callback ? runtime : nullptr);
    return 0;
}
std::uint64_t m_AMediaDataSource_setReadAt(Thread& t) { return set_source_callback<&Source::read_at>(t, "AMediaDataSource_setReadAt", &source_read_at); }
std::uint64_t m_AMediaDataSource_setGetSize(Thread& t) { return set_source_callback<&Source::get_size>(t, "AMediaDataSource_setGetSize", &source_get_size); }
std::uint64_t m_AMediaDataSource_setClose(Thread& t) { return set_source_callback<&Source::close>(t, "AMediaDataSource_setClose", &source_close); }
std::uint64_t m_AMediaDataSource_setGetAvailableSize(Thread& t) {
    return set_source_callback<&Source::get_available>(t, "AMediaDataSource_setGetAvailableSize", &source_get_available);
}
// close(source): a source of the guest's own calls its close back, on this thread; one without it is not closed, where the
// phone's library would call nothing at all.
std::uint64_t m_AMediaDataSource_close(Thread& t) {
    MEDIA_FN(void (*)(AMediaDataSource*), AMediaDataSource_close);
    Words w{t};
    AMediaDataSource* source = source_of(w.u32());
    if (!fn || !source) return 0;
    if (auto s = source_state(source)) {
        gaddr context = 0;
        if (!callback_of(*s, &Source::close, context)) return 0;
    }
    fn(source);
    return 0;
}

// ---- files (AMediaExtractor)

// The guest's copy of each extractor's PSSH info, which is the extractor's.
std::mutex g_extractors_lock;
std::unordered_map<AMediaExtractor*, gaddr> g_pssh;

AMediaExtractor* extractor_of(std::uint32_t h) { return static_cast<AMediaExtractor*>(H(kMediaExtractor, h)); }

std::uint64_t m_AMediaExtractor_new(Thread&) {
    MEDIA_FN(AMediaExtractor* (*)(), AMediaExtractor_new);
    return PUT(kMediaExtractor, fn());
}
std::uint64_t m_AMediaExtractor_delete(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaExtractor*), AMediaExtractor_delete);
    Words w{t};
    const std::uint32_t h = w.u32();
    if (!h) return AMEDIA_OK;
    auto* extractor = static_cast<AMediaExtractor*>(handles().part(HandleKind::kMediaExtractor, h));
    if (!extractor) return kMediaInvalid;
    gaddr pssh = 0;
    {
        std::lock_guard<std::mutex> l(g_extractors_lock);
        auto it = g_pssh.find(extractor);
        if (it != g_pssh.end()) {
            pssh = it->second;
            g_pssh.erase(it);
        }
    }
    // The source of the app's own, if any, is closed here, which calls the guest; then the extractor's copy of it goes.
    const media_status_t r = fn(extractor);
    handles().drop(HandleKind::kMediaExtractor, h);
    forget_extractor_source(extractor);
    media_heap_free(pssh);
    return answer(r);
}
// setDataSourceFd(extractor, int fd, off64_t offset, off64_t length): the guest's descriptors are the process's.
std::uint64_t m_AMediaExtractor_setDataSourceFd(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaExtractor*, int, off64_t, off64_t), AMediaExtractor_setDataSourceFd);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    const auto fd = static_cast<int>(w.u32());
    const auto offset = static_cast<off64_t>(w.u64());
    const auto length = static_cast<off64_t>(w.u64());
    return extractor ? answer(fn(extractor, fd, offset, length)) : kMediaInvalid;
}
// setDataSource(extractor, const char* location): a path as the guest's own calls would open it; anything else, an
// address, as it is.
std::uint64_t m_AMediaExtractor_setDataSource(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaExtractor*, const char*), AMediaExtractor_setDataSource);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    const char* location = ptr<const char>(w.u32());
    if (!extractor || !location) return kMediaInvalid;
    const std::string where = location[0] == '/' ? Guest::get().proc.host_path(location) : location;
    return answer(fn(extractor, where.c_str()));
}
// setDataSourceCustom(extractor, source): the extractor gets a copy of a source of the guest's, under a number of its own,
// as the phone's extractor copies the callbacks and the context: the host's source has that number while the host copies
// it, and its own again after.
std::uint64_t m_AMediaExtractor_setDataSourceCustom(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaExtractor*, AMediaDataSource*), AMediaExtractor_setDataSourceCustom);
    static auto set_context = reinterpret_cast<void (*)(AMediaDataSource*, void*)>(media_proc("AMediaDataSource_setUserdata"));
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    auto* source = static_cast<AMediaDataSource*>(H(kDataSource, w.u32()));
    if (!fn) return kMediaUnsupported;
    if (!extractor || !source) return kMediaInvalid;
    auto own = source_state(source);
    // One of the phone's own (newUri), with no callbacks of the guest's.
    if (!own || !set_context) return answer(fn(extractor, source));
    auto copy = std::make_shared<Source>();
    {
        std::lock_guard<std::mutex> l(own->lock);
        copy->context = own->context;
        copy->read_at = own->read_at;
        copy->get_size = own->get_size;
        copy->close = own->close;
        copy->get_available = own->get_available;
    }
    keep_source(copy);
    set_context(source, reinterpret_cast<void*>(copy->id));
    const media_status_t r = fn(extractor, source);
    set_context(source, reinterpret_cast<void*>(own->id));
    if (r != AMEDIA_OK) {
        forget_source(copy->id);
        return answer(r);
    }
    std::lock_guard<std::mutex> l(g_sources_lock);
    auto it = g_extractor_sources.find(extractor);
    // An extractor takes one source; one it had before goes, as the host let go of it.
    if (it != g_extractor_sources.end()) g_sources.erase(it->second);
    g_extractor_sources[extractor] = copy->id;
    return AMEDIA_OK;
}
std::uint64_t m_AMediaExtractor_getTrackCount(Thread& t) {
    MEDIA_FN(std::size_t (*)(AMediaExtractor*), AMediaExtractor_getTrackCount);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    return extractor ? static_cast<std::uint32_t>(fn(extractor)) : 0;
}
std::uint64_t m_AMediaExtractor_getTrackFormat(Thread& t) {
    MEDIA_FN(AMediaFormat* (*)(AMediaExtractor*, std::size_t), AMediaExtractor_getTrackFormat);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    const std::size_t index = w.u32();
    return extractor ? media_format_handle(fn(extractor, index)) : 0;
}
// selectTrack and unselectTrack: (extractor, size_t index).
#define ON_TRACK(name)                                                                      \
    std::uint64_t m_AMediaExtractor_##name(Thread& t) {                                     \
        MEDIA_FN(media_status_t (*)(AMediaExtractor*, std::size_t), AMediaExtractor_##name); \
        Words w{t};                                                                         \
        AMediaExtractor* extractor = extractor_of(w.u32());                                 \
        const std::size_t index = w.u32();                                                  \
        return extractor ? answer(fn(extractor, index)) : kMediaInvalid;                    \
    }
ON_TRACK(selectTrack)
ON_TRACK(unselectTrack)
#undef ON_TRACK
// readSampleData(extractor, uint8_t* buffer, size_t capacity): straight into the guest's buffer, which is host memory
// too, as far as the guest's 4 GB go.
std::uint64_t m_AMediaExtractor_readSampleData(Thread& t) {
    MEDIA_FN(ssize_t (*)(AMediaExtractor*, std::uint8_t*, std::size_t), AMediaExtractor_readSampleData);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    const gaddr buffer = w.u32();
    const std::size_t capacity = std::min<std::uint64_t>(w.u32(), (std::uint64_t{1} << 32) - buffer);
    if (!extractor) return kMediaInvalid;
    return answer(fn(extractor, buffer ? gmem().host(buffer) : nullptr, capacity));
}
// Numbers about the sample at hand.
std::uint64_t m_AMediaExtractor_getSampleFlags(Thread& t) {
    MEDIA_FN(std::uint32_t (*)(AMediaExtractor*), AMediaExtractor_getSampleFlags);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    return extractor ? fn(extractor) : 0;
}
std::uint64_t m_AMediaExtractor_getSampleTrackIndex(Thread& t) {
    MEDIA_FN(int (*)(AMediaExtractor*), AMediaExtractor_getSampleTrackIndex);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    return answer(extractor ? fn(extractor) : -1);
}
std::uint64_t m_AMediaExtractor_getSampleSize(Thread& t) {
    MEDIA_FN(ssize_t (*)(AMediaExtractor*), AMediaExtractor_getSampleSize);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    return answer(fn && extractor ? fn(extractor) : -1);
}
// The 64-bit ones in r0 and r1.
std::uint64_t m_AMediaExtractor_getSampleTime(Thread& t) {
    MEDIA_FN(std::int64_t (*)(AMediaExtractor*), AMediaExtractor_getSampleTime);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    return static_cast<std::uint64_t>(extractor ? fn(extractor) : -1);
}
std::uint64_t m_AMediaExtractor_getCachedDuration(Thread& t) {
    MEDIA_FN(std::int64_t (*)(AMediaExtractor*), AMediaExtractor_getCachedDuration);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    return static_cast<std::uint64_t>(fn && extractor ? fn(extractor) : -1);
}
std::uint64_t m_AMediaExtractor_advance(Thread& t) {
    MEDIA_FN(bool (*)(AMediaExtractor*), AMediaExtractor_advance);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    return extractor && fn(extractor);
}
// seekTo(extractor, int64_t position, SeekMode mode).
std::uint64_t m_AMediaExtractor_seekTo(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaExtractor*, std::int64_t, SeekMode), AMediaExtractor_seekTo);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    const auto position = static_cast<std::int64_t>(w.u64());
    const auto mode = static_cast<SeekMode>(w.u32());
    return extractor ? answer(fn(extractor, position, mode)) : kMediaInvalid;
}
std::uint64_t m_AMediaExtractor_getFileFormat(Thread& t) {
    MEDIA_FN(AMediaFormat* (*)(AMediaExtractor*), AMediaExtractor_getFileFormat);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    if (!fn) return media_nothing();
    return extractor ? media_format_handle(fn(extractor)) : 0;
}
std::uint64_t m_AMediaExtractor_getSampleFormat(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaExtractor*, AMediaFormat*), AMediaExtractor_getSampleFormat);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    AMediaFormat* format = media_format(w.u32());
    if (!fn) return kMediaUnsupported;
    return extractor && format ? answer(fn(extractor, format)) : kMediaInvalid;
}
// The sample's crypto info is the guest's to delete.
std::uint64_t m_AMediaExtractor_getSampleCryptoInfo(Thread& t) {
    MEDIA_FN(AMediaCodecCryptoInfo* (*)(AMediaExtractor*), AMediaExtractor_getSampleCryptoInfo);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    return extractor ? PUT(kCryptoInfo, fn(extractor)) : 0;
}
// getPsshInfo(extractor): the guest's layout of it in one block, the extractor's: the count, then for each entry its
// UUID, its size and a pointer to its bytes (24 bytes), then the bytes.
std::uint64_t m_AMediaExtractor_getPsshInfo(Thread& t) {
    MEDIA_FN(PsshInfo* (*)(AMediaExtractor*), AMediaExtractor_getPsshInfo);
    Words w{t};
    AMediaExtractor* extractor = extractor_of(w.u32());
    const PsshInfo* info = extractor ? fn(extractor) : nullptr;
    if (!info) return 0;
    std::vector<MediaPssh> entries;
    for (std::size_t i = 0; i < info->numentries && i < (1u << 12); ++i) {
        entries.push_back({info->entries[i].uuid, static_cast<const std::uint8_t*>(info->entries[i].data), info->entries[i].datalen});
    }
    const std::vector<std::uint8_t> block = media_pssh_block(entries, 1u << 12, kMediaMost / 16);
    const gaddr copy = media_heap_copy(block.data(), block.size());
    if (!copy) return 0;
    media_pssh_at(gmem().host(copy), copy);
    gaddr old = 0;
    {
        std::lock_guard<std::mutex> l(g_extractors_lock);
        old = g_pssh[extractor];
        g_pssh[extractor] = copy;
    }
    media_heap_free(old);
    return copy;
}

// ---- writing files (AMediaMuxer)

AMediaMuxer* muxer_of(std::uint32_t h) { return static_cast<AMediaMuxer*>(H(kMediaMuxer, h)); }

// new(int fd, OutputFormat) and append(int fd, AppendMode): the guest's descriptor is the process's.
std::uint64_t m_AMediaMuxer_new(Thread& t) {
    MEDIA_FN(AMediaMuxer* (*)(int, OutputFormat), AMediaMuxer_new);
    Words w{t};
    const auto fd = static_cast<int>(w.u32());
    const auto format = static_cast<OutputFormat>(w.u32());
    return PUT(kMediaMuxer, fn(fd, format));
}
std::uint64_t m_AMediaMuxer_append(Thread& t) {
    MEDIA_FN(AMediaMuxer* (*)(int, AppendMode), AMediaMuxer_append);
    Words w{t};
    const auto fd = static_cast<int>(w.u32());
    const auto mode = static_cast<AppendMode>(w.u32());
    return fn ? PUT(kMediaMuxer, fn(fd, mode)) : 0;
}
std::uint64_t m_AMediaMuxer_delete(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaMuxer*), AMediaMuxer_delete);
    Words w{t};
    const std::uint32_t h = w.u32();
    if (!h) return AMEDIA_OK;
    auto* muxer = static_cast<AMediaMuxer*>(handles().part(HandleKind::kMediaMuxer, h));
    if (!muxer) return kMediaInvalid;
    const media_status_t r = fn(muxer);
    handles().drop(HandleKind::kMediaMuxer, h);
    return answer(r);
}
// setLocation(muxer, float latitude, float longitude): floats in core registers.
std::uint64_t m_AMediaMuxer_setLocation(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaMuxer*, float, float), AMediaMuxer_setLocation);
    Words w{t};
    AMediaMuxer* muxer = muxer_of(w.u32());
    const float latitude = as_float(w.u32());
    const float longitude = as_float(w.u32());
    return muxer ? answer(fn(muxer, latitude, longitude)) : kMediaInvalid;
}
std::uint64_t m_AMediaMuxer_setOrientationHint(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaMuxer*, int), AMediaMuxer_setOrientationHint);
    Words w{t};
    AMediaMuxer* muxer = muxer_of(w.u32());
    const auto degrees = static_cast<int>(w.u32());
    return muxer ? answer(fn(muxer, degrees)) : kMediaInvalid;
}
std::uint64_t m_AMediaMuxer_addTrack(Thread& t) {
    MEDIA_FN(ssize_t (*)(AMediaMuxer*, const AMediaFormat*), AMediaMuxer_addTrack);
    Words w{t};
    AMediaMuxer* muxer = muxer_of(w.u32());
    AMediaFormat* format = media_format(w.u32());
    return muxer && format ? answer(fn(muxer, format)) : kMediaInvalid;
}
#define ON_MUXER(name)                                                  \
    std::uint64_t m_AMediaMuxer_##name(Thread& t) {                     \
        MEDIA_FN(media_status_t (*)(AMediaMuxer*), AMediaMuxer_##name); \
        Words w{t};                                                     \
        AMediaMuxer* muxer = muxer_of(w.u32());                         \
        return muxer ? answer(fn(muxer)) : kMediaInvalid;               \
    }
ON_MUXER(start)
ON_MUXER(stop)
#undef ON_MUXER
// writeSampleData(muxer, size_t track, const uint8_t* data, const AMediaCodecBufferInfo* info): the data where it lies,
// the info read into one of the host's.
std::uint64_t m_AMediaMuxer_writeSampleData(Thread& t) {
    MEDIA_FN(media_status_t (*)(AMediaMuxer*, std::size_t, const std::uint8_t*, const AMediaCodecBufferInfo*), AMediaMuxer_writeSampleData);
    Words w{t};
    AMediaMuxer* muxer = muxer_of(w.u32());
    const std::size_t track = w.u32();
    const auto* data = ptr<const std::uint8_t>(w.u32());
    const gaddr info_at = w.u32();
    if (!muxer || !info_at) return kMediaInvalid;
    AMediaCodecBufferInfo info{};
    const std::uint8_t* p = gmem().host(info_at);
    std::memcpy(&info.offset, p, 4);
    std::memcpy(&info.size, p + 4, 4);
    std::memcpy(&info.presentationTimeUs, p + 8, 8);
    std::memcpy(&info.flags, p + 16, 4);
    return answer(fn(muxer, track, data, &info));
}
std::uint64_t m_AMediaMuxer_getTrackCount(Thread& t) {
    MEDIA_FN(ssize_t (*)(AMediaMuxer*), AMediaMuxer_getTrackCount);
    Words w{t};
    AMediaMuxer* muxer = muxer_of(w.u32());
    if (!fn) return kMediaUnsupported;
    return muxer ? answer(fn(muxer)) : kMediaInvalid;
}
std::uint64_t m_AMediaMuxer_getTrackFormat(Thread& t) {
    MEDIA_FN(AMediaFormat* (*)(AMediaMuxer*, std::size_t), AMediaMuxer_getTrackFormat);
    Words w{t};
    AMediaMuxer* muxer = muxer_of(w.u32());
    const std::size_t index = w.u32();
    return fn && muxer ? media_format_handle(fn(muxer, index)) : 0;
}

// ---- protected content for a codec (AMediaCrypto): a UUID is 16 bytes where the guest has them

std::uint64_t m_AMediaCrypto_isCryptoSchemeSupported(Thread& t) {
    MEDIA_FN(bool (*)(const std::uint8_t*), AMediaCrypto_isCryptoSchemeSupported);
    Words w{t};
    const auto* uuid = ptr<const std::uint8_t>(w.u32());
    return uuid && fn(uuid);
}
std::uint64_t m_AMediaCrypto_requiresSecureDecoderComponent(Thread& t) {
    MEDIA_FN(bool (*)(const char*), AMediaCrypto_requiresSecureDecoderComponent);
    Words w{t};
    const char* mime = ptr<const char>(w.u32());
    return mime && fn(mime);
}
// new(uuid, const void* init, size_t size).
std::uint64_t m_AMediaCrypto_new(Thread& t) {
    MEDIA_FN(AMediaCrypto* (*)(const std::uint8_t*, const void*, std::size_t), AMediaCrypto_new);
    Words w{t};
    const auto* uuid = ptr<const std::uint8_t>(w.u32());
    const void* init = ptr<const void>(w.u32());
    const std::size_t size = w.u32();
    return uuid ? PUT(kMediaCrypto, fn(uuid, init, size)) : 0;
}
std::uint64_t m_AMediaCrypto_delete(Thread& t) {
    MEDIA_FN(void (*)(AMediaCrypto*), AMediaCrypto_delete);
    Words w{t};
    const std::uint32_t h = w.u32();
    auto* crypto = static_cast<AMediaCrypto*>(handles().part(HandleKind::kMediaCrypto, h));
    if (!crypto) return 0;
    fn(crypto);
    handles().drop(HandleKind::kMediaCrypto, h);
    return 0;
}

// ---- functions newer than the phone

// The guest's mappings of a file whose name ends so, as its /proc/self/maps lists them: start, end, whether they may be
// written, and the place in the file.
struct Mapping {
    gaddr from, to;
    bool written;
    std::uint64_t offset;
};
std::vector<Mapping> mappings_of(const std::string& suffix) {
    std::istringstream lines(gmem().maps_text());
    std::vector<Mapping> found;
    for (std::string line; std::getline(lines, line);) {
        unsigned from = 0, to = 0;
        unsigned long long offset = 0;
        char perms[8] = {};
        char name[512] = {};
        // range, permissions, offset, device, inode, name
        if (std::sscanf(line.c_str(), "%x-%x %7s %llx %*s %*s %511s", &from, &to, perms, &offset, name) != 5) continue;
        const std::string file = name;
        if (file.size() < suffix.size() || file.compare(file.size() - suffix.size(), suffix.size(), suffix) != 0) continue;
        found.push_back({from, to, perms[1] == 'w', offset});
    }
    return found;
}

// Where a loaded guest library lies: the first byte of its first mapping, and the end of its last. {0, 0} when it is not
// there.
std::pair<gaddr, gaddr> library_span(const std::string& suffix) {
    gaddr start = 0, end = 0;
    for (const Mapping& m : mappings_of(suffix)) {
        if (!start && m.offset == 0) start = m.from;
        if (start) end = std::max<gaddr>(end, m.to);
    }
    return {start, end};
}

// Which bytes of `size` from `start` the guest has mapped readable, for the readers of a library's tables.
ImageReadable readable_from(gaddr start, std::uint64_t size) {
    return [start, size](std::uint64_t offset, std::uint64_t length) {
        return offset <= size && length <= size - offset && length <= UINT32_MAX && gmem().readable(start + static_cast<gaddr>(offset), static_cast<std::uint32_t>(length));
    };
}

// Has the linker give every library loaded from now on arm32_dlsym of libarm32compat.so in the place of its own dlsym
// (guest/compat.c), which looks a media name asked for in all libraries at once up in libmediandk.so alone. The Android 6
// linker offers libdl's functions from a table of symbols of its own, in its data: the entry with dlsym's address gets the
// other one's. Libraries loaded before keep the linker's own, among them libarm32compat.so itself, which calls it.
void lead_dlsym() {
    const auto compat = library_span("/libarm32compat.so");
    const std::int64_t place = compat.first ? symbol_place(gmem().host(compat.first), readable_from(compat.first, compat.second - compat.first), "arm32_dlsym") : -1;
    if (place < 0) {
        log("arm32: media: no arm32_dlsym in libarm32compat.so");
        return;
    }
    const gaddr wrapper = compat.first + static_cast<gaddr>(place);
    // The address the agent was given for dlsym is the one the linker's table has (agent.c).
    const gaddr own = Guest::get().api.dlsym;
    for (const Mapping& m : mappings_of("/linker")) {
        if (!m.written || !gmem().readable(m.from, m.to - m.from)) continue;
        const std::int64_t entry = linker_symbol_entry(gmem().host(m.from), m.to - m.from, own);
        if (entry < 0) continue;
        // st_value, the second word of the entry.
        *gmem().ptr<std::uint32_t>(m.from + static_cast<gaddr>(entry) + 4) = wrapper;
        return;
    }
    log("arm32: media: the linker's dlsym is not where it was");
}

// Takes `names` out of the loaded guest library whose name ends so; the number taken out, or -1 when it could not.
int hide_in(const std::string& suffix, const std::set<std::string>& names) {
    const auto span = library_span(suffix);
    const gaddr start = span.first, end = span.second;
    if (!start || end <= start) return -1;
    return hide_symbols(gmem().host(start), readable_from(start, end - start), names);
}

// The names of the bridge's functions, for the sorting of those the phone has from those it lacks.
std::vector<const char*> g_media_names;

// The guest's libmediandk.so has been loaded (its constructor, guest/libmediandk.list), by an app's library that needs
// it or by a dlopen: the functions the phone's own lacks go out of it before that call returns. The linker has bound the
// libraries loaded with it already, which then call the bridge's functions, and those answer as the stand-ins do where
// the phone has nothing to call; a library loaded later finds the stand-ins. Only now is the phone's library asked what it
// has: an app that does not use the media library costs nothing at its start.
std::uint64_t m_arm32_media_loaded(Thread&) {
    static const std::set<std::string> missing = [] {
        std::set<std::string> names;
        for (const char* name : g_media_names) {
            if (!media_proc(name)) names.insert(name);
        }
        return names;
    }();
    if (missing.empty()) return 0;
    const int taken = hide_in("/libmediandk.so", missing);
    if (taken < 0) {
        log("arm32: media: cannot read the tables of the 32-bit libmediandk.so; %zu functions newer than the phone stay in it", missing.size());
        return 0;
    }
    log("arm32: media: %d functions newer than the phone's libmediandk are left out of the 32-bit one", taken);
    if (g_trace) {
        for (const std::string& name : missing) log("trace: media: left out %s", name.c_str());
    }
    return 0;
}

}  // namespace

void media_register() {
    // Each function under its number, its name kept for m_arm32_media_loaded.
    const auto add = [](const char* name, std::uint32_t number, HostFn fn) {
        register_host_fn(number, fn);
        g_media_names.push_back(name);
    };
    // The guest library's constructor: the number the runner answers with nothing (main.cpp).
    static_assert(kMedia_arm32_media_loaded == kMediaLoaded);
    register_host_fn(kMedia_arm32_media_loaded, &m_arm32_media_loaded);
// Each m_<name> under its stub's number, kMedia_<name> (media_numbers.h, made from guest/libmediandk.list).
#define R(name) add(#name, kMedia_##name, &m_##name)
    R(AMediaFormat_new);
    R(AMediaFormat_delete);
    R(AMediaFormat_toString);
    R(AMediaFormat_getInt32);
    R(AMediaFormat_getInt64);
    R(AMediaFormat_getFloat);
    R(AMediaFormat_getDouble);
    R(AMediaFormat_getSize);
    R(AMediaFormat_getRect);
    R(AMediaFormat_getBuffer);
    R(AMediaFormat_getString);
    R(AMediaFormat_setInt32);
    R(AMediaFormat_setInt64);
    R(AMediaFormat_setFloat);
    R(AMediaFormat_setDouble);
    R(AMediaFormat_setSize);
    R(AMediaFormat_setRect);
    R(AMediaFormat_setString);
    R(AMediaFormat_setBuffer);
    R(AMediaFormat_clear);
    R(AMediaFormat_copy);
    R(AMediaCodec_createCodecByName);
    R(AMediaCodec_createDecoderByType);
    R(AMediaCodec_createEncoderByType);
    R(AMediaCodec_delete);
    R(AMediaCodec_configure);
    R(AMediaCodec_start);
    R(AMediaCodec_stop);
    R(AMediaCodec_flush);
    R(AMediaCodec_getInputBuffer);
    R(AMediaCodec_getOutputBuffer);
    R(AMediaCodec_dequeueInputBuffer);
    R(AMediaCodec_queueInputBuffer);
    R(AMediaCodec_queueSecureInputBuffer);
    R(AMediaCodec_dequeueOutputBuffer);
    R(AMediaCodec_getOutputFormat);
    R(AMediaCodec_releaseOutputBuffer);
    R(AMediaCodec_setOutputSurface);
    R(AMediaCodec_releaseOutputBufferAtTime);
    R(AMediaCodec_createInputSurface);
    R(AMediaCodec_createPersistentInputSurface);
    R(AMediaCodec_setInputSurface);
    R(AMediaCodec_setParameters);
    R(AMediaCodec_signalEndOfInputStream);
    R(AMediaCodec_getBufferFormat);
    R(AMediaCodec_getName);
    R(AMediaCodec_releaseName);
    R(AMediaCodec_setAsyncNotifyCallback);
    R(AMediaCodec_setOnFrameRenderedCallback);
    R(AMediaCodec_releaseCrypto);
    R(AMediaCodec_getInputFormat);
    R(AMediaCodecActionCode_isRecoverable);
    R(AMediaCodecActionCode_isTransient);
    R(AMediaCodecCryptoInfo_new);
    R(AMediaCodecCryptoInfo_delete);
    R(AMediaCodecCryptoInfo_setPattern);
    R(AMediaCodecCryptoInfo_getNumSubSamples);
    R(AMediaCodecCryptoInfo_getKey);
    R(AMediaCodecCryptoInfo_getIV);
    R(AMediaCodecCryptoInfo_getMode);
    R(AMediaCodecCryptoInfo_getClearBytes);
    R(AMediaCodecCryptoInfo_getEncryptedBytes);
    R(AMediaExtractor_new);
    R(AMediaExtractor_delete);
    R(AMediaExtractor_setDataSourceFd);
    R(AMediaExtractor_setDataSource);
    R(AMediaExtractor_setDataSourceCustom);
    R(AMediaExtractor_getTrackCount);
    R(AMediaExtractor_getTrackFormat);
    R(AMediaExtractor_selectTrack);
    R(AMediaExtractor_unselectTrack);
    R(AMediaExtractor_readSampleData);
    R(AMediaExtractor_getSampleFlags);
    R(AMediaExtractor_getSampleTrackIndex);
    R(AMediaExtractor_getSampleTime);
    R(AMediaExtractor_advance);
    R(AMediaExtractor_seekTo);
    R(AMediaExtractor_getPsshInfo);
    R(AMediaExtractor_getSampleCryptoInfo);
    R(AMediaExtractor_getFileFormat);
    R(AMediaExtractor_getSampleSize);
    R(AMediaExtractor_getCachedDuration);
    R(AMediaExtractor_getSampleFormat);
    R(AMediaDataSource_new);
    R(AMediaDataSource_newUri);
    R(AMediaDataSource_delete);
    R(AMediaDataSource_setUserdata);
    R(AMediaDataSource_setReadAt);
    R(AMediaDataSource_setGetSize);
    R(AMediaDataSource_setClose);
    R(AMediaDataSource_close);
    R(AMediaDataSource_setGetAvailableSize);
    R(AMediaMuxer_new);
    R(AMediaMuxer_append);
    R(AMediaMuxer_delete);
    R(AMediaMuxer_setLocation);
    R(AMediaMuxer_setOrientationHint);
    R(AMediaMuxer_addTrack);
    R(AMediaMuxer_start);
    R(AMediaMuxer_stop);
    R(AMediaMuxer_writeSampleData);
    R(AMediaMuxer_getTrackCount);
    R(AMediaMuxer_getTrackFormat);
    R(AMediaCrypto_isCryptoSchemeSupported);
    R(AMediaCrypto_requiresSecureDecoderComponent);
    R(AMediaCrypto_new);
    R(AMediaCrypto_delete);
#undef R
    media_more_register(add);
    lead_dlsym();
}

}  // namespace arm32
