// AAudio for the guest (Android 8's sound interface, which Oboe and most newer engines play through).
//
// Builders and streams are handles. The numbers and blocking calls pass straight through; read and write use the
// guest's buffer where it lies. The data callback runs on the host's audio thread, which becomes a guest thread to
// call the guest's: the host's buffer is outside guest memory, so the guest fills (or reads) one of the stream's own,
// copied after (or before) the call.
//
// The host's library is looked up at run time, as the runtime runs on phones older than Android 8 too: there the guest
// is told that AAudio is unavailable, and falls back to OpenSL ES as it would on such a phone. A function newer than
// the phone does nothing, or answers what a stream has when nobody set it.
#include "aaudio_numbers.h"
#include "gl_bridge.h"

#include <aaudio/AAudio.h>
#include <dlfcn.h>
#include <memory>
#include <mutex>

namespace arm32 {

namespace {

// The host's function of this name, or null on a phone without it.
void* aaudio_proc(const char* name) {
    static void* lib = dlopen("libaaudio.so", RTLD_NOW | RTLD_LOCAL);
    return lib ? dlsym(lib, name) : nullptr;
}

// Defines `fn`, the host's function of that name and type, looked up once.
#define FN(type, name) static auto fn = reinterpret_cast<type>(aaudio_proc(#name))

// The host object behind a guest handle.
AAudioStreamBuilder* builder_of(std::uint32_t h) { return static_cast<AAudioStreamBuilder*>(handles().get(HandleKind::kAudioBuilder, h)); }
AAudioStream* stream_of(std::uint32_t h) { return static_cast<AAudioStream*>(handles().get(HandleKind::kAudioStream, h)); }

// ---- callbacks

// The guest's callbacks and their contexts, as set on a builder.
struct Callbacks {
    gaddr data_fn = 0, data_context = 0;
    gaddr error_fn = 0, error_context = 0;
};

// An open stream with callbacks.
struct Stream {
    Callbacks cb;
    std::uint32_t handle = 0;       // the stream's, which the guest's callbacks get as their first argument
    std::uint32_t frame_bytes = 0;  // one sample of every channel
    bool input = false;
    gaddr buffer = 0;               // the guest's side of the callback's buffer, and its size
    std::uint32_t buffer_size = 0;

    // Room for size bytes. Only the stream's own audio thread calls it, one callback at a time.
    bool reserve(std::uint32_t size) {
        if (size <= buffer_size) return true;
        std::int64_t at = gmem().map(0, size, kProtRead | kProtWrite, false, "[aaudio]");
        if (at < 0) return false;
        if (buffer) gmem().unmap(buffer, buffer_size);
        buffer = static_cast<gaddr>(at);
        buffer_size = size;
        return true;
    }
    ~Stream() {
        if (buffer) gmem().unmap(buffer, buffer_size);
    }
};

std::mutex g_lock;
// What the guest set on each builder that is not deleted yet.
std::unordered_map<AAudioStreamBuilder*, Callbacks> g_builders;
// Open streams with callbacks by a number of their own, which the host's callbacks get as their context: the host may
// still report an error from another thread while the stream closes, and a number that is no longer here is ignored
// where a pointer would be read after it was freed.
std::unordered_map<std::uintptr_t, std::shared_ptr<Stream>> g_streams;
std::unordered_map<AAudioStream*, std::uintptr_t> g_stream_ids;
std::uintptr_t g_next_id = 1;

std::shared_ptr<Stream> stream_for(void* context) {
    std::lock_guard<std::mutex> l(g_lock);
    auto it = g_streams.find(reinterpret_cast<std::uintptr_t>(context));
    return it == g_streams.end() ? nullptr : it->second;
}

// The host's data callback, on the stream's audio thread.
aaudio_data_callback_result_t on_data(AAudioStream*, void* context, void* data, std::int32_t frames) {
    auto s = stream_for(context);
    // Closed meanwhile: nothing more to play or record.
    if (!s) return AAUDIO_CALLBACK_RESULT_STOP;
    const std::uint32_t size = static_cast<std::uint32_t>(frames) * s->frame_bytes;
    Thread* t = Guest::get().try_current();
    if (!t || !s->reserve(size)) {
        // No guest thread or no room (either is logged or passing): this buffer is silent, and the next one tries again.
        if (!s->input) std::memset(data, 0, size);
        return AAUDIO_CALLBACK_RESULT_CONTINUE;
    }
    if (s->input) std::memcpy(gmem().host(s->buffer), data, size);
    // With stats on, how long the app takes to fill a buffer and the time between buffers (as the OpenSL bridge).
    const auto start = g_stats ? std::chrono::steady_clock::now() : std::chrono::steady_clock::time_point{};
    const auto result = static_cast<aaudio_data_callback_result_t>(
        t->call(s->cb.data_fn, {s->handle, s->cb.data_context, s->buffer, static_cast<std::uint32_t>(frames)}));
    if (g_stats) note_audio(start);
    // Whatever the guest answered: the buffer of a callback that stops the stream is played too.
    if (!s->input) std::memcpy(data, gmem().host(s->buffer), size);
    return result;
}

// The host's error callback (the stream's device went away), on a thread the host made for it.
void on_error(AAudioStream*, void* context, aaudio_result_t error) {
    auto s = stream_for(context);
    if (!s) return;
    if (Thread* t = Guest::get().try_current()) t->call(s->cb.error_fn, {s->handle, s->cb.error_context, static_cast<std::uint32_t>(error)});
}

// Bytes of one sample.
std::uint32_t sample_bytes(aaudio_format_t format) {
    switch (format) {
    case AAUDIO_FORMAT_PCM_I16: return 2;
    case AAUDIO_FORMAT_PCM_I24_PACKED: return 3;
    // AAUDIO_FORMAT_IEC61937 (Android 14, compressed sound in 16-bit words), which these headers do not have.
    case 5: return 2;
    default: return 4;  // float and 32-bit integers
    }
}

// ---- the library

// The host's constant strings, copied once each into long-lived guest memory.
std::uint64_t text(const char* s) {
    static std::mutex lock;
    static std::unordered_map<const char*, gaddr> copies;
    if (!s) return 0;
    std::lock_guard<std::mutex> l(lock);
    gaddr& g = copies[s];
    if (!g) g = arena_strdup(s);
    return g;
}
std::uint64_t u_AAudio_convertResultToText(Thread& t) {
    FN(const char* (*)(aaudio_result_t), AAudio_convertResultToText);
    Words w{t};
    return text(fn ? fn(static_cast<aaudio_result_t>(w.u32())) : "AAudio is not available");
}
std::uint64_t u_AAudio_convertStreamStateToText(Thread& t) {
    FN(const char* (*)(aaudio_stream_state_t), AAudio_convertStreamStateToText);
    Words w{t};
    return text(fn ? fn(static_cast<aaudio_stream_state_t>(w.u32())) : "AAudio is not available");
}

// ---- builders

std::uint64_t u_AAudio_createStreamBuilder(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStreamBuilder**), AAudio_createStreamBuilder);
    Words w{t};
    gaddr out = w.u32();
    if (!fn) return static_cast<std::uint32_t>(AAUDIO_ERROR_UNAVAILABLE);
    if (!out) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    AAudioStreamBuilder* b = nullptr;
    aaudio_result_t r = fn(&b);
    *gmem().ptr<std::uint32_t>(out) = handles().put(HandleKind::kAudioBuilder, b);
    return static_cast<std::uint32_t>(r);
}

// Setters of one number: (builder, int32_t).
#define SET_I32(name)                                                                 \
    std::uint64_t u_AAudioStreamBuilder_##name(Thread& t) {                           \
        FN(void (*)(AAudioStreamBuilder*, std::int32_t), AAudioStreamBuilder_##name); \
        Words w{t};                                                                   \
        AAudioStreamBuilder* b = builder_of(w.u32());                                 \
        if (fn && b) fn(b, static_cast<std::int32_t>(w.u32()));                       \
        return 0;                                                                     \
    }
SET_I32(setDeviceId)
SET_I32(setSampleRate)
SET_I32(setChannelCount)
SET_I32(setSamplesPerFrame)
SET_I32(setFormat)
SET_I32(setSharingMode)
SET_I32(setDirection)
SET_I32(setBufferCapacityInFrames)
SET_I32(setPerformanceMode)
SET_I32(setUsage)
SET_I32(setContentType)
SET_I32(setSpatializationBehavior)
SET_I32(setInputPreset)
SET_I32(setAllowedCapturePolicy)
SET_I32(setSessionId)
SET_I32(setChannelMask)
SET_I32(setFramesPerDataCallback)
#undef SET_I32
// Setters of one bool, whose other bytes the guest's caller leaves undefined.
#define SET_BOOL(name)                                                        \
    std::uint64_t u_AAudioStreamBuilder_##name(Thread& t) {                   \
        FN(void (*)(AAudioStreamBuilder*, bool), AAudioStreamBuilder_##name); \
        Words w{t};                                                           \
        AAudioStreamBuilder* b = builder_of(w.u32());                         \
        if (fn && b) fn(b, (w.u32() & 0xff) != 0);                            \
        return 0;                                                             \
    }
SET_BOOL(setIsContentSpatialized)
SET_BOOL(setPrivacySensitive)
#undef SET_BOOL
// Setters of a string, which the host copies.
#define SET_TEXT(name)                                                               \
    std::uint64_t u_AAudioStreamBuilder_##name(Thread& t) {                          \
        FN(void (*)(AAudioStreamBuilder*, const char*), AAudioStreamBuilder_##name); \
        Words w{t};                                                                  \
        AAudioStreamBuilder* b = builder_of(w.u32());                                \
        if (fn && b) fn(b, static_cast<const char*>(guest_ptr(w.u32())));            \
        return 0;                                                                    \
    }
SET_TEXT(setPackageName)
SET_TEXT(setAttributionTag)
#undef SET_TEXT

// The callbacks are kept here, and given to the host for one stream at a time when it is opened.
std::uint64_t u_AAudioStreamBuilder_setDataCallback(Thread& t) {
    Words w{t};
    AAudioStreamBuilder* b = builder_of(w.u32());
    gaddr fn = w.u32(), context = w.u32();
    if (!b) return 0;
    std::lock_guard<std::mutex> l(g_lock);
    g_builders[b].data_fn = fn;
    g_builders[b].data_context = context;
    return 0;
}
std::uint64_t u_AAudioStreamBuilder_setErrorCallback(Thread& t) {
    Words w{t};
    AAudioStreamBuilder* b = builder_of(w.u32());
    gaddr fn = w.u32(), context = w.u32();
    if (!b) return 0;
    std::lock_guard<std::mutex> l(g_lock);
    g_builders[b].error_fn = fn;
    g_builders[b].error_context = context;
    return 0;
}
std::uint64_t u_AAudioStreamBuilder_delete(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStreamBuilder*), AAudioStreamBuilder_delete);
    Words w{t};
    std::uint32_t h = w.u32();
    AAudioStreamBuilder* b = builder_of(h);
    if (!fn || !b) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    {
        // Before the host frees it: a new builder may come at the same address, and starts without callbacks.
        std::lock_guard<std::mutex> l(g_lock);
        g_builders.erase(b);
    }
    handles().part(HandleKind::kAudioBuilder, h);
    const aaudio_result_t r = fn(b);
    handles().drop(HandleKind::kAudioBuilder, h);
    return static_cast<std::uint32_t>(r);
}

// openStream(builder, AAudioStream**): the host opens it with callbacks of the runtime's, where the guest set any.
std::uint64_t u_AAudioStreamBuilder_openStream(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStreamBuilder*, AAudioStream**), AAudioStreamBuilder_openStream);
    static auto set_data = reinterpret_cast<void (*)(AAudioStreamBuilder*, AAudioStream_dataCallback, void*)>(aaudio_proc("AAudioStreamBuilder_setDataCallback"));
    static auto set_error = reinterpret_cast<void (*)(AAudioStreamBuilder*, AAudioStream_errorCallback, void*)>(aaudio_proc("AAudioStreamBuilder_setErrorCallback"));
    static auto format = reinterpret_cast<aaudio_format_t (*)(AAudioStream*)>(aaudio_proc("AAudioStream_getFormat"));
    static auto channels = reinterpret_cast<std::int32_t (*)(AAudioStream*)>(aaudio_proc("AAudioStream_getChannelCount"));
    static auto direction = reinterpret_cast<aaudio_direction_t (*)(AAudioStream*)>(aaudio_proc("AAudioStream_getDirection"));
    Words w{t};
    AAudioStreamBuilder* b = builder_of(w.u32());
    gaddr out = w.u32();
    // Every function above is as old as openStream itself.
    if (!fn || !b || !out) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    auto s = std::make_shared<Stream>();
    std::uintptr_t id = 0;
    {
        std::lock_guard<std::mutex> l(g_lock);
        auto it = g_builders.find(b);
        if (it != g_builders.end()) s->cb = it->second;
        // Listed before it is opened: the host may report an error as soon as it is.
        if (s->cb.data_fn || s->cb.error_fn) g_streams[id = g_next_id++] = s;
    }
    set_data(b, s->cb.data_fn ? on_data : nullptr, reinterpret_cast<void*>(id));
    set_error(b, s->cb.error_fn ? on_error : nullptr, reinterpret_cast<void*>(id));
    AAudioStream* stream = nullptr;
    aaudio_result_t r = fn(b, &stream);
    if (r != AAUDIO_OK || !stream) {
        std::lock_guard<std::mutex> l(g_lock);
        g_streams.erase(id);
        *gmem().ptr<std::uint32_t>(out) = 0;
        return static_cast<std::uint32_t>(r);
    }
    // No data callback comes before the guest starts the stream, which it cannot before it has the handle.
    s->frame_bytes = sample_bytes(format(stream)) * static_cast<std::uint32_t>(channels(stream));
    s->input = direction(stream) == AAUDIO_DIRECTION_INPUT;
    s->handle = handles().put(HandleKind::kAudioStream, stream);
    if (id) {
        std::lock_guard<std::mutex> l(g_lock);
        g_stream_ids[stream] = id;
    }
    *gmem().ptr<std::uint32_t>(out) = s->handle;
    return static_cast<std::uint32_t>(r);
}

// ---- streams

// close(stream): the host waits for a callback that is running; after that the stream's state here goes.
std::uint64_t u_AAudioStream_close(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStream*), AAudioStream_close);
    Words w{t};
    std::uint32_t h = w.u32();
    auto* stream = static_cast<AAudioStream*>(handles().part(HandleKind::kAudioStream, h));
    if (!fn || !stream) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    // Out of this table first too: once it is closed, a stream another thread opens may get the same address.
    std::uintptr_t id = 0;
    {
        std::lock_guard<std::mutex> l(g_lock);
        auto it = g_stream_ids.find(stream);
        if (it != g_stream_ids.end()) {
            id = it->second;
            g_stream_ids.erase(it);
        }
    }
    aaudio_result_t r = fn(stream);
    std::lock_guard<std::mutex> l(g_lock);
    if (r == AAUDIO_OK) {
        handles().drop(HandleKind::kAudioStream, h);
        g_streams.erase(id);
    } else {
        // Refused, which happens to a close from the stream's own callback: it stays open, for the guest to close from
        // another thread.
        handles().join(HandleKind::kAudioStream, h);
        if (id) g_stream_ids[stream] = id;
    }
    return static_cast<std::uint32_t>(r);
}

// Calls of the stream alone that answer with a number: (stream) -> int32_t, `missing` on a phone without them.
#define GET_I32(name, missing)                                        \
    std::uint64_t u_AAudioStream_##name(Thread& t) {                  \
        FN(std::int32_t (*)(AAudioStream*), AAudioStream_##name);     \
        Words w{t};                                                   \
        AAudioStream* s = stream_of(w.u32());                         \
        if (!s) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL); \
        return static_cast<std::uint32_t>(fn ? fn(s) : (missing));    \
    }
GET_I32(release, AAUDIO_ERROR_UNIMPLEMENTED)
GET_I32(requestStart, AAUDIO_ERROR_UNIMPLEMENTED)
GET_I32(requestPause, AAUDIO_ERROR_UNIMPLEMENTED)
GET_I32(requestFlush, AAUDIO_ERROR_UNIMPLEMENTED)
GET_I32(requestStop, AAUDIO_ERROR_UNIMPLEMENTED)
GET_I32(getState, AAUDIO_STREAM_STATE_UNKNOWN)
GET_I32(getBufferSizeInFrames, 0)
GET_I32(getFramesPerBurst, 0)
GET_I32(getBufferCapacityInFrames, 0)
GET_I32(getFramesPerDataCallback, AAUDIO_UNSPECIFIED)
GET_I32(getXRunCount, 0)
GET_I32(getSampleRate, 0)
GET_I32(getChannelCount, 0)
GET_I32(getSamplesPerFrame, 0)
GET_I32(getDeviceId, AAUDIO_UNSPECIFIED)
GET_I32(getFormat, AAUDIO_FORMAT_INVALID)
GET_I32(getSharingMode, AAUDIO_SHARING_MODE_SHARED)
GET_I32(getPerformanceMode, AAUDIO_PERFORMANCE_MODE_NONE)
GET_I32(getDirection, AAUDIO_DIRECTION_OUTPUT)
// Newer than AAudio itself: what a stream has when nobody chose.
GET_I32(getSessionId, AAUDIO_SESSION_ID_NONE)
GET_I32(getUsage, AAUDIO_USAGE_MEDIA)
GET_I32(getContentType, AAUDIO_CONTENT_TYPE_MUSIC)
GET_I32(getSpatializationBehavior, AAUDIO_SPATIALIZATION_BEHAVIOR_AUTO)
GET_I32(getInputPreset, AAUDIO_INPUT_PRESET_VOICE_RECOGNITION)
GET_I32(getAllowedCapturePolicy, AAUDIO_ALLOW_CAPTURE_BY_ALL)
GET_I32(getChannelMask, AAUDIO_UNSPECIFIED)
#undef GET_I32
// The same, answering yes or no; a phone without them has neither.
#define GET_BOOL(name)                                    \
    std::uint64_t u_AAudioStream_##name(Thread& t) {      \
        FN(bool (*)(AAudioStream*), AAudioStream_##name); \
        Words w{t};                                       \
        AAudioStream* s = stream_of(w.u32());             \
        return fn && s && fn(s);                          \
    }
GET_BOOL(isContentSpatialized)
GET_BOOL(isPrivacySensitive)
#undef GET_BOOL
// The same, answering in 64 bits (r0 and r1).
#define GET_I64(name)                                             \
    std::uint64_t u_AAudioStream_##name(Thread& t) {              \
        FN(std::int64_t (*)(AAudioStream*), AAudioStream_##name); \
        Words w{t};                                               \
        AAudioStream* s = stream_of(w.u32());                     \
        return fn && s ? static_cast<std::uint64_t>(fn(s)) : 0;   \
    }
GET_I64(getFramesWritten)
GET_I64(getFramesRead)
#undef GET_I64

std::uint64_t u_AAudioStream_setBufferSizeInFrames(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStream*, std::int32_t), AAudioStream_setBufferSizeInFrames);
    Words w{t};
    AAudioStream* s = stream_of(w.u32());
    if (!fn || !s) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    return static_cast<std::uint32_t>(fn(s, static_cast<std::int32_t>(w.u32())));
}
// waitForStateChange(stream, state, next, timeout): the state written where the guest wants it (an int on both sides).
std::uint64_t u_AAudioStream_waitForStateChange(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStream*, aaudio_stream_state_t, aaudio_stream_state_t*, std::int64_t), AAudioStream_waitForStateChange);
    Words w{t};
    AAudioStream* s = stream_of(w.u32());
    auto state = static_cast<aaudio_stream_state_t>(w.u32());
    auto* next = static_cast<aaudio_stream_state_t*>(guest_ptr(w.u32()));
    auto timeout = static_cast<std::int64_t>(w.u64());
    if (!fn || !s) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    return static_cast<std::uint32_t>(fn(s, state, next, timeout));
}
// Straight into and out of the guest's buffer, which is host memory too and stays put meanwhile.
std::uint64_t u_AAudioStream_read(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStream*, void*, std::int32_t, std::int64_t), AAudioStream_read);
    Words w{t};
    AAudioStream* s = stream_of(w.u32());
    void* buffer = guest_ptr(w.u32());
    auto frames = static_cast<std::int32_t>(w.u32());
    auto timeout = static_cast<std::int64_t>(w.u64());
    if (!fn || !s) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    return static_cast<std::uint32_t>(fn(s, buffer, frames, timeout));
}
std::uint64_t u_AAudioStream_write(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStream*, const void*, std::int32_t, std::int64_t), AAudioStream_write);
    Words w{t};
    AAudioStream* s = stream_of(w.u32());
    const void* buffer = guest_ptr(w.u32());
    auto frames = static_cast<std::int32_t>(w.u32());
    auto timeout = static_cast<std::int64_t>(w.u64());
    if (!fn || !s) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    return static_cast<std::uint32_t>(fn(s, buffer, frames, timeout));
}
// Both results are int64_t on both sides; a clock's number is the same too.
std::uint64_t u_AAudioStream_getTimestamp(Thread& t) {
    FN(aaudio_result_t (*)(AAudioStream*, clockid_t, std::int64_t*, std::int64_t*), AAudioStream_getTimestamp);
    Words w{t};
    AAudioStream* s = stream_of(w.u32());
    auto clock = static_cast<clockid_t>(w.u32());
    auto* frame = static_cast<std::int64_t*>(guest_ptr(w.u32()));
    auto* time = static_cast<std::int64_t*>(guest_ptr(w.u32()));
    if (!fn || !s) return static_cast<std::uint32_t>(AAUDIO_ERROR_NULL);
    return static_cast<std::uint32_t>(fn(s, clock, frame, time));
}

}  // namespace

void aaudio_register() {
// Each u_<name> under its stub's number, kAudio_<name> (aaudio_numbers.h, made from guest/libaaudio.list).
#define R(name) register_host_fn(kAudio_##name, &u_##name)
    R(AAudio_convertResultToText);
    R(AAudio_convertStreamStateToText);
    R(AAudio_createStreamBuilder);
    R(AAudioStreamBuilder_setDeviceId);
    R(AAudioStreamBuilder_setPackageName);
    R(AAudioStreamBuilder_setAttributionTag);
    R(AAudioStreamBuilder_setSampleRate);
    R(AAudioStreamBuilder_setChannelCount);
    R(AAudioStreamBuilder_setSamplesPerFrame);
    R(AAudioStreamBuilder_setFormat);
    R(AAudioStreamBuilder_setSharingMode);
    R(AAudioStreamBuilder_setDirection);
    R(AAudioStreamBuilder_setBufferCapacityInFrames);
    R(AAudioStreamBuilder_setPerformanceMode);
    R(AAudioStreamBuilder_setUsage);
    R(AAudioStreamBuilder_setContentType);
    R(AAudioStreamBuilder_setSpatializationBehavior);
    R(AAudioStreamBuilder_setIsContentSpatialized);
    R(AAudioStreamBuilder_setInputPreset);
    R(AAudioStreamBuilder_setAllowedCapturePolicy);
    R(AAudioStreamBuilder_setSessionId);
    R(AAudioStreamBuilder_setPrivacySensitive);
    R(AAudioStreamBuilder_setChannelMask);
    R(AAudioStreamBuilder_setFramesPerDataCallback);
    R(AAudioStreamBuilder_setDataCallback);
    R(AAudioStreamBuilder_setErrorCallback);
    R(AAudioStreamBuilder_delete);
    R(AAudioStreamBuilder_openStream);
    R(AAudioStream_release);
    R(AAudioStream_close);
    R(AAudioStream_requestStart);
    R(AAudioStream_requestPause);
    R(AAudioStream_requestFlush);
    R(AAudioStream_requestStop);
    R(AAudioStream_waitForStateChange);
    R(AAudioStream_read);
    R(AAudioStream_write);
    R(AAudioStream_getState);
    R(AAudioStream_setBufferSizeInFrames);
    R(AAudioStream_getBufferSizeInFrames);
    R(AAudioStream_getFramesPerBurst);
    R(AAudioStream_getBufferCapacityInFrames);
    R(AAudioStream_getFramesPerDataCallback);
    R(AAudioStream_getXRunCount);
    R(AAudioStream_getSampleRate);
    R(AAudioStream_getChannelCount);
    R(AAudioStream_getSamplesPerFrame);
    R(AAudioStream_getDeviceId);
    R(AAudioStream_getFormat);
    R(AAudioStream_getSharingMode);
    R(AAudioStream_getPerformanceMode);
    R(AAudioStream_getDirection);
    R(AAudioStream_getFramesWritten);
    R(AAudioStream_getFramesRead);
    R(AAudioStream_getSessionId);
    R(AAudioStream_getTimestamp);
    R(AAudioStream_getUsage);
    R(AAudioStream_getContentType);
    R(AAudioStream_getSpatializationBehavior);
    R(AAudioStream_isContentSpatialized);
    R(AAudioStream_getInputPreset);
    R(AAudioStream_getAllowedCapturePolicy);
    R(AAudioStream_isPrivacySensitive);
    R(AAudioStream_getChannelMask);
#undef R
}

}  // namespace arm32
