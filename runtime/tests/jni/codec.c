// The 32-bit side of the media checks (src/media_bridge.cpp): the phone's codecs through libmediandk. The clips are
// tests/jni/media/clip.mp4 (H.264 and AAC) and clip.webm (VP9 and Opus), ten frames of 176 x 144 each, made as
// tests/jni/media/make.sh says; H.264 and VP9 decode to the same bits on every decoder, whose checksums are below.
//
// Each clip is read and decoded into buffers, the H.264 one also in the asynchronous mode, from a source of the app's own
// whose callbacks the extractor calls, into a window of an image reader, and into a texture of a SurfaceTexture that
// OpenGL ES draws and reads back. Then settings of every kind, a file written by the muxer and read again, protected
// content (ClearKey, where the phone has it), what Android 16 says each codec can do, and the functions newer than the
// phone, which the app must not find by name. Built for Android 13, the newest the NDK used here knows; Android 16's
// functions are declared here.
#define EGL_EGLEXT_PROTOTYPES 1
#include <EGL/egl.h>
#include <EGL/eglext.h>
#include <GLES2/gl2.h>
#include <GLES2/gl2ext.h>
#include <android/native_window_jni.h>
#include <dirent.h>
#include <dlfcn.h>
#include <fcntl.h>
#include <jni.h>
#include <media/NdkImageReader.h>
#include <media/NdkMediaCodec.h>
#include <media/NdkMediaCrypto.h>
#include <media/NdkMediaDataSource.h>
#include <media/NdkMediaDrm.h>
#include <media/NdkMediaExtractor.h>
#include <media/NdkMediaFormat.h>
#include <media/NdkMediaMuxer.h>
#include <pthread.h>
#include <stdarg.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

// Android 16's, which this NDK does not declare: weak, for the program built without the runtime to compare with, whose
// NDK has none of them.
typedef struct AMediaCodecInfo AMediaCodecInfo;
typedef struct ACodecVideoCapabilities ACodecVideoCapabilities;
typedef struct {
    int32_t mLower, mUpper;
} AIntRange;
__attribute__((weak)) media_status_t AMediaCodecStore_getCodecInfo(const char* name, const AMediaCodecInfo** info);
__attribute__((weak)) int32_t AMediaCodecInfo_getKind(const AMediaCodecInfo* info);
__attribute__((weak)) const char* AMediaCodecInfo_getMediaType(const AMediaCodecInfo* info);
__attribute__((weak)) media_status_t AMediaCodecInfo_getVideoCapabilities(const AMediaCodecInfo* info, const ACodecVideoCapabilities** caps);
__attribute__((weak)) media_status_t ACodecVideoCapabilities_getSupportedWidths(const ACodecVideoCapabilities* caps, AIntRange* range);
__attribute__((weak)) int32_t ACodecVideoCapabilities_isSizeSupported(const ACodecVideoCapabilities* caps, int32_t width, int32_t height);
__attribute__((weak)) extern const char* AMediaCodecInfo_FEATURE_AdaptivePlayback;
typedef struct ACodecPerformancePoint ACodecPerformancePoint;
__attribute__((weak)) ACodecPerformancePoint* ACodecPerformancePoint_create(int32_t width, int32_t height, int32_t rate);
// Android 14's.
__attribute__((weak)) media_status_t AImageReader_newWithDataSpace(int32_t width, int32_t height, uint64_t usage, int32_t most, uint32_t format,
                                                                   int32_t space, AImageReader** reader);

enum { W = 176, H = 144, FRAMES = 10, FRAME_BYTES = W * H * 3 / 2 };
// The checksums (CRC-32) of each decoded frame, its planes Y, U and V one after the other, as make.sh printed them.
static const uint32_t kAvc[FRAMES] = {0xf6ddab88, 0x762ba626, 0x05a8500a, 0x16976d1c, 0x16238b3f, 0xfdf1f3f0, 0x1f4bf0b1, 0x4acec83a, 0x256f6000, 0x8f8c994d};
static const uint32_t kVp9[FRAMES] = {0x998fee15, 0x58b9eb45, 0x7fada54a, 0x56bd1a52, 0x1a7c0552, 0xc98507d8, 0x5890ad08, 0x3c564cd4, 0xffe3608f, 0x320bfc47};
// The frame that goes to the window and to the texture.
enum { SHOWN = 4 };

static char wrong[4096], said[4096];
static void check(int ok, const char* what) {
    if (!ok && strlen(wrong) + strlen(what) + 3 < sizeof wrong) strcat(strcat(wrong, what), "; ");
}
// A line for the log of the run, with numbers measured.
static void note(const char* format, ...) __attribute__((format(printf, 1, 2)));
static void note(const char* format, ...) {
    char line[256];
    va_list a;
    va_start(a, format);
    vsnprintf(line, sizeof line, format, a);
    va_end(a);
    if (strlen(said) + strlen(line) + 2 < sizeof said) strcat(strcat(said, line), "\n");
}

static uint32_t crc32_of(uint32_t crc, const uint8_t* p, size_t n) {
    crc = ~crc;
    while (n--) {
        crc ^= *p++;
        for (int k = 0; k < 8; k++) crc = crc >> 1 ^ (0xedb88320u & -(crc & 1));
    }
    return ~crc;
}
static int64_t now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (int64_t)t.tv_sec * 1000 + t.tv_nsec / 1000000;
}

static char folder[512];
static int api;

// ---- a decoded frame, from a buffer of a codec's layout

// How a codec lays out a frame in its buffers, from its output format.
struct layout {
    int32_t stride, rows, color, left, top;
};
static void layout_of(AMediaFormat* f, struct layout* l) {
    int32_t width = W, height = H;
    AMediaFormat_getInt32(f, AMEDIAFORMAT_KEY_WIDTH, &width);
    AMediaFormat_getInt32(f, AMEDIAFORMAT_KEY_HEIGHT, &height);
    l->stride = width;
    l->rows = height;
    l->color = 0;
    l->left = l->top = 0;
    AMediaFormat_getInt32(f, AMEDIAFORMAT_KEY_STRIDE, &l->stride);
    AMediaFormat_getInt32(f, AMEDIAFORMAT_KEY_SLICE_HEIGHT, &l->rows);
    AMediaFormat_getInt32(f, AMEDIAFORMAT_KEY_COLOR_FORMAT, &l->color);
    AMediaFormat_getInt32(f, "crop-left", &l->left);
    AMediaFormat_getInt32(f, "crop-top", &l->top);
    if (l->stride < W) l->stride = width;
    if (l->rows < H) l->rows = height;
}
// The visible frame as Y, U and V planes one after the other (I420), from a codec's buffer: planar (19, and the flexible
// format of the software decoders) or with U and V interleaved (21, and the name Qualcomm's decoders have for their own
// kind of it). 0 when the buffer is too small for it.
static int to_i420(const uint8_t* b, size_t size, const struct layout* l, uint8_t* out) {
    const size_t luma = (size_t)l->stride * l->rows, chroma_stride = (size_t)l->stride / 2;
    const int interleaved = l->color == 21 || l->color == 0x7fa30c04;
    // Up to the last byte of the visible frame: what a codec pads the rows and the planes with may be missing after it.
    const size_t last = (size_t)(l->top / 2 + H / 2 - 1);
    const size_t need = luma + (interleaved ? last * l->stride + l->left / 2 * 2 + W : chroma_stride * (l->rows / 2) + last * chroma_stride + l->left / 2 + W / 2);
    if (size < need) return 0;
    for (int y = 0; y < H; y++) memcpy(out + y * W, b + (size_t)(y + l->top) * l->stride + l->left, W);
    uint8_t* u = out + W * H;
    uint8_t* v = u + W * H / 4;
    for (int y = 0; y < H / 2; y++) {
        for (int x = 0; x < W / 2; x++) {
            const int cy = y + l->top / 2, cx = x + l->left / 2;
            if (interleaved) {
                u[y * W / 2 + x] = b[luma + (size_t)cy * l->stride + cx * 2];
                v[y * W / 2 + x] = b[luma + (size_t)cy * l->stride + cx * 2 + 1];
            } else {
                u[y * W / 2 + x] = b[luma + (size_t)cy * chroma_stride + cx];
                v[y * W / 2 + x] = b[luma + chroma_stride * (l->rows / 2) + (size_t)cy * chroma_stride + cx];
            }
        }
    }
    return 1;
}

// ---- reading a clip

// The clip's file opened, its size, and an extractor of it with the first track whose type starts so selected.
struct clip {
    int fd;
    off_t size;
    AMediaExtractor* ex;
    AMediaFormat* format;
    char mime[64];
    int track;
};
static int open_clip(struct clip* c, const char* name, const char* kind) {
    char path[600];
    snprintf(path, sizeof path, "%s/%s", folder, name);
    memset(c, 0, sizeof *c);
    c->fd = open(path, O_RDONLY | O_CLOEXEC);
    struct stat st;
    if (c->fd < 0 || fstat(c->fd, &st) != 0) return 0;
    c->size = st.st_size;
    c->ex = AMediaExtractor_new();
    if (!c->ex || AMediaExtractor_setDataSourceFd(c->ex, c->fd, 0, c->size) != AMEDIA_OK) return 0;
    const size_t tracks = AMediaExtractor_getTrackCount(c->ex);
    for (size_t i = 0; i < tracks; i++) {
        AMediaFormat* f = AMediaExtractor_getTrackFormat(c->ex, i);
        const char* mime = NULL;
        if (f && AMediaFormat_getString(f, AMEDIAFORMAT_KEY_MIME, &mime) && !strncmp(mime, kind, strlen(kind))) {
            snprintf(c->mime, sizeof c->mime, "%s", mime);
            c->format = f;
            c->track = (int)i;
            return AMediaExtractor_selectTrack(c->ex, i) == AMEDIA_OK;
        }
        AMediaFormat_delete(f);
    }
    return 0;
}
static void close_clip(struct clip* c) {
    if (c->format) AMediaFormat_delete(c->format);
    if (c->ex) AMediaExtractor_delete(c->ex);
    if (c->fd >= 0) close(c->fd);
}

// Feeds the codec one sample of the extractor's, or the end of the stream; 1 at the end.
static int feed(AMediaCodec* codec, AMediaExtractor* ex, ssize_t index) {
    size_t room = 0;
    uint8_t* in = AMediaCodec_getInputBuffer(codec, (size_t)index, &room);
    const ssize_t n = in ? AMediaExtractor_readSampleData(ex, in, room) : -1;
    if (n < 0) {
        AMediaCodec_queueInputBuffer(codec, (size_t)index, 0, 0, 0, AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM);
        return 1;
    }
    AMediaCodec_queueInputBuffer(codec, (size_t)index, 0, (size_t)n, (uint64_t)AMediaExtractor_getSampleTime(ex), 0);
    AMediaExtractor_advance(ex);
    return 0;
}

// What a decode found: video frames and their checksums, the frame shown, or sound's samples and channels.
struct decoded {
    int frames, matched, eos;
    long samples;
    int32_t channels, rate;
    uint8_t shown[FRAME_BYTES];
    int64_t shown_time;
};

// Frames that reached a window, as the codec reports them (Android 13), and the last one's time.
static atomic_int rendered_frames;
static atomic_llong rendered_time;
static void on_rendered(AMediaCodec* codec, void* data, int64_t media_time, int64_t system_time) {
    (void)codec, (void)system_time;
    if (data != &rendered_frames) return;
    atomic_store(&rendered_time, media_time);
    atomic_fetch_add(&rendered_frames, 1);
}

// Decodes the clip's track into buffers, the synchronous way, until the end of the stream or five seconds. With a
// window, each frame goes to it, the one shown alone, and nothing is read from the buffers; the codec is left to the
// caller with `keep`, for the frames it reports later.
static int decode_keeping(struct clip* c, const uint32_t* sums, struct decoded* d, ANativeWindow* window, AMediaCodec** keep) {
    memset(d, 0, sizeof *d);
    AMediaCodec* codec = AMediaCodec_createDecoderByType(c->mime);
    if (!codec) return 0;
    if (AMediaCodec_configure(codec, c->format, window, NULL, 0) != AMEDIA_OK) {
        AMediaCodec_delete(codec);
        return 0;
    }
    if (window && api >= 33) {
        atomic_store(&rendered_frames, 0);
        AMediaCodec_setOnFrameRenderedCallback(codec, on_rendered, &rendered_frames);
    }
    if (AMediaCodec_start(codec) != AMEDIA_OK) {
        AMediaCodec_delete(codec);
        return 0;
    }
    struct layout l = {W, H, 0, 0, 0};
    AMediaFormat* out = AMediaCodec_getOutputFormat(codec);
    if (out) layout_of(out, &l), AMediaFormat_delete(out);
    int input_done = 0;
    static uint8_t frame[FRAME_BYTES];
    for (const int64_t end = now_ms() + 5000; !d->eos && now_ms() < end;) {
        if (!input_done) {
            const ssize_t i = AMediaCodec_dequeueInputBuffer(codec, 2000);
            if (i >= 0) input_done = feed(codec, c->ex, i);
        }
        AMediaCodecBufferInfo info;
        const ssize_t o = AMediaCodec_dequeueOutputBuffer(codec, &info, 2000);
        if (o == AMEDIACODEC_INFO_OUTPUT_FORMAT_CHANGED) {
            AMediaFormat* f = AMediaCodec_getOutputFormat(codec);
            if (f) {
                layout_of(f, &l);
                AMediaFormat_getInt32(f, AMEDIAFORMAT_KEY_CHANNEL_COUNT, &d->channels);
                AMediaFormat_getInt32(f, AMEDIAFORMAT_KEY_SAMPLE_RATE, &d->rate);
                AMediaFormat_delete(f);
            }
        }
        if (o < 0) continue;
        if (info.flags & AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM) d->eos = 1;
        int render = 0;
        if (info.size > 0 && sums) {
            if (window) {
                render = d->frames == SHOWN;
                if (render) d->shown_time = info.presentationTimeUs;
            } else {
                size_t size = 0;
                const uint8_t* b = AMediaCodec_getOutputBuffer(codec, (size_t)o, &size);
                if (b && to_i420(b + info.offset, (size_t)info.size, &l, frame)) {
                    if (d->frames < FRAMES && crc32_of(0, frame, FRAME_BYTES) == sums[d->frames]) d->matched++;
                    if (d->frames == SHOWN) memcpy(d->shown, frame, FRAME_BYTES), d->shown_time = info.presentationTimeUs;
                }
            }
            d->frames++;
        } else if (info.size > 0) {
            // Sound: 16-bit samples of every channel.
            size_t size = 0;
            if (AMediaCodec_getOutputBuffer(codec, (size_t)o, &size)) d->samples += info.size / 2 / (d->channels > 0 ? d->channels : 1);
        }
        AMediaCodec_releaseOutputBuffer(codec, (size_t)o, render);
    }
    if (keep) {
        *keep = codec;
        return 1;
    }
    AMediaCodec_stop(codec);
    AMediaCodec_delete(codec);
    return 1;
}
static int decode(struct clip* c, const uint32_t* sums, struct decoded* d, ANativeWindow* window) { return decode_keeping(c, sums, d, window, NULL); }

// ---- the asynchronous mode

// The callbacks only note what came, as Android's own tests do: they run on the codec's thread, which also handles its
// calls, so a call that waits for the codec, such as queueing a buffer, would wait for itself there. The app's thread
// does the rest.
struct async_run {
    pthread_mutex_t lock;
    pthread_cond_t changed;
    int inputs[64], input_count;                 // input buffers the codec gave, not used yet
    int outputs[64], output_count;               // output buffers, with their infos
    AMediaCodecBufferInfo infos[64];
    struct layout layouts[64];  // how each one's frame lies: a codec may change that between two frames, as Qualcomm's does
    int input_calls, formats, errors, bad;
    struct layout l;  // of the frames to come
    pthread_t thread;  // the codec's thread, which runs every callback
};
static void same_thread(struct async_run* r) {
    // Every callback on one thread, which is not the app's.
    if (!r->thread) r->thread = pthread_self();
    else if (!pthread_equal(r->thread, pthread_self())) r->bad++;
}
static void on_input(AMediaCodec* codec, void* data, int32_t index) {
    (void)codec;
    struct async_run* r = data;
    pthread_mutex_lock(&r->lock);
    same_thread(r);
    r->input_calls++;
    if (r->input_count < 64) r->inputs[r->input_count++] = index;
    pthread_cond_signal(&r->changed);
    pthread_mutex_unlock(&r->lock);
}
// The info is the codec's only for the call: a copy is kept.
static void on_output(AMediaCodec* codec, void* data, int32_t index, AMediaCodecBufferInfo* info) {
    (void)codec;
    struct async_run* r = data;
    pthread_mutex_lock(&r->lock);
    same_thread(r);
    if (r->output_count < 64) {
        r->infos[r->output_count] = *info;
        r->layouts[r->output_count] = r->l;
        r->outputs[r->output_count++] = index;
    }
    pthread_cond_signal(&r->changed);
    pthread_mutex_unlock(&r->lock);
}
// The format is the app's to delete.
static void on_format(AMediaCodec* codec, void* data, AMediaFormat* format) {
    (void)codec;
    struct async_run* r = data;
    pthread_mutex_lock(&r->lock);
    same_thread(r);
    r->formats++;
    layout_of(format, &r->l);
    pthread_mutex_unlock(&r->lock);
    AMediaFormat_delete(format);
}
static void on_error(AMediaCodec* codec, void* data, media_status_t error, int32_t action, const char* detail) {
    (void)codec, (void)error, (void)action, (void)detail;
    struct async_run* r = data;
    pthread_mutex_lock(&r->lock);
    r->errors++;
    pthread_cond_signal(&r->changed);
    pthread_mutex_unlock(&r->lock);
}
static void async_start(struct async_run* r) {
    memset(r, 0, sizeof *r);
    pthread_mutex_init(&r->lock, NULL);
    pthread_cond_init(&r->changed, NULL);
    r->l = (struct layout){W, H, 0, 0, 0};
}
static void async_end(struct async_run* r) {
    pthread_mutex_destroy(&r->lock);
    pthread_cond_destroy(&r->changed);
}
// Runs a codec in the asynchronous mode on the app's thread until `frames` frames or the end of the stream, or five
// seconds: feeds it from the extractor, and checks each frame with `sums`. The frames that came, and those the same.
static int async_run_codec(AMediaCodec* codec, AMediaExtractor* ex, struct async_run* r, const uint32_t* sums, int frames, int* matched) {
    static uint8_t frame[FRAME_BYTES];
    int got = 0, input_done = 0, end = 0;
    *matched = 0;
    for (const int64_t until = now_ms() + 5000; !end && got < frames && now_ms() < until;) {
        pthread_mutex_lock(&r->lock);
        if (!r->input_count && !r->output_count && !r->errors) {
            struct timespec t;
            clock_gettime(CLOCK_REALTIME, &t);
            t.tv_nsec += 50 * 1000000;
            if (t.tv_nsec >= 1000000000) t.tv_sec++, t.tv_nsec -= 1000000000;
            pthread_cond_timedwait(&r->changed, &r->lock, &t);
        }
        int inputs[64], outputs[64], n_in = r->input_count, n_out = r->output_count;
        AMediaCodecBufferInfo infos[64];
        memcpy(inputs, r->inputs, sizeof inputs);
        memcpy(outputs, r->outputs, sizeof outputs);
        memcpy(infos, r->infos, sizeof infos);
        struct layout layouts[64];
        memcpy(layouts, r->layouts, sizeof layouts);
        r->input_count = r->output_count = 0;
        const int errors = r->errors;
        pthread_mutex_unlock(&r->lock);
        if (errors) break;
        for (int i = 0; i < n_in; i++) {
            if (!input_done) input_done = feed(codec, ex, inputs[i]);
        }
        for (int i = 0; i < n_out; i++) {
            if (infos[i].size > 0) {
                size_t size = 0;
                const uint8_t* b = AMediaCodec_getOutputBuffer(codec, (size_t)outputs[i], &size);
                if (b && got < FRAMES && to_i420(b + infos[i].offset, (size_t)infos[i].size, &layouts[i], frame) && crc32_of(0, frame, FRAME_BYTES) == sums[got]) {
                    ++*matched;
                }
                got++;
            }
            if (infos[i].flags & AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM) end = 1;
            AMediaCodec_releaseOutputBuffer(codec, (size_t)outputs[i], false);
        }
    }
    return got;
}
// The H.264 track decoded with callbacks on the codec's thread: frames counted and checked.
static void async_decode(void) {
    struct clip c;
    if (!open_clip(&c, "clip.mp4", "video/")) {
        check(0, "the clip for the asynchronous mode opens");
        close_clip(&c);
        return;
    }
    static struct async_run r;
    async_start(&r);
    AMediaCodec* codec = AMediaCodec_createDecoderByType(c.mime);
    const AMediaCodecOnAsyncNotifyCallback callbacks = {on_input, on_output, on_format, on_error};
    const media_status_t set = codec ? AMediaCodec_setAsyncNotifyCallback(codec, callbacks, &r) : AMEDIA_ERROR_UNKNOWN;
    if (api < 28) {
        // The phone has no such function: the app's call answers as on such a phone.
        check(set == AMEDIA_ERROR_UNSUPPORTED, "the asynchronous mode is not there before Android 9");
    } else if (set != AMEDIA_OK || AMediaCodec_configure(codec, c.format, NULL, NULL, 0) != AMEDIA_OK || AMediaCodec_start(codec) != AMEDIA_OK) {
        check(0, "a codec in the asynchronous mode starts");
    } else {
        int matched = 0;
        const int frames = async_run_codec(codec, c.ex, &r, kAvc, FRAMES + 1, &matched);
        AMediaCodec_stop(codec);
        check(!r.errors, "no error in the asynchronous mode");
        check(frames == FRAMES && matched == FRAMES, "every frame decoded in the asynchronous mode is the clip's");
        check(r.input_calls > FRAMES && r.formats >= 1 && !r.bad, "the callbacks of the asynchronous mode, on the codec's thread");
        note("asynchronous: %d frames, %d the same, %d inputs, %d formats", frames, matched, r.input_calls, r.formats);
    }
    if (codec) AMediaCodec_delete(codec);
    async_end(&r);
    close_clip(&c);
}

// ---- a source of the app's own

struct memory_source {
    uint8_t* bytes;
    size_t size;
    atomic_int reads, closed, threads_other;
    pthread_t caller;
    // The source itself, whose functions the first read calls, as an app may from its callback.
    AMediaDataSource* self;
};
static ssize_t source_size(void* data);
static ssize_t source_read(void* data, off64_t offset, void* buffer, size_t size) {
    struct memory_source* s = data;
    // The source's own setters from inside its callback, on the extractor's thread: they only set its fields.
    if (atomic_fetch_add(&s->reads, 1) == 0 && s->self) {
        AMediaDataSource_setUserdata(s->self, s);
        AMediaDataSource_setGetSize(s->self, source_size);
    }
    if (!pthread_equal(pthread_self(), s->caller)) atomic_fetch_add(&s->threads_other, 1);
    if (offset < 0) return -1;
    // The end: nothing more. Android reads such a source in pieces, and takes a piece cut short by the end and then
    // nothing for the end, where -1 after a short piece is an error to it.
    if ((uint64_t)offset >= s->size) return 0;
    if (size > s->size - (size_t)offset) size = s->size - (size_t)offset;
    memcpy(buffer, s->bytes + offset, size);
    return (ssize_t)size;
}
static ssize_t source_size(void* data) { return (ssize_t)((struct memory_source*)data)->size; }
static void source_close(void* data) { atomic_fetch_add(&((struct memory_source*)data)->closed, 1); }

// The H.264 clip read from the app's memory by callbacks the extractor calls, and decoded.
static void own_source(void) {
    struct clip c;
    if (!open_clip(&c, "clip.mp4", "video/")) {
        check(0, "the clip opens for the app's own source");
        close_clip(&c);
        return;
    }
    struct memory_source s = {.size = (size_t)c.size, .caller = pthread_self()};
    s.bytes = malloc(s.size);
    const int loaded = s.bytes && pread(c.fd, s.bytes, s.size, 0) == (ssize_t)s.size;
    AMediaDataSource* source = AMediaDataSource_new();
    if (api < 28) {
        // Before Android 9 there is no such source: what an older phone answers.
        check(AMediaExtractor_setDataSourceCustom(c.ex, source) == AMEDIA_ERROR_UNSUPPORTED, "no source of the app's own before Android 9");
        free(s.bytes);
        close_clip(&c);
        return;
    }
    s.self = source;
    AMediaDataSource_setUserdata(source, &s);
    AMediaDataSource_setReadAt(source, source_read);
    AMediaDataSource_setGetSize(source, source_size);
    AMediaDataSource_setClose(source, source_close);
    AMediaExtractor* ex = AMediaExtractor_new();
    struct clip own = c;
    own.ex = ex;
    const int opened = loaded && AMediaExtractor_setDataSourceCustom(ex, source) == AMEDIA_OK && AMediaExtractor_getTrackCount(ex) == 2 &&
                       AMediaExtractor_selectTrack(ex, (size_t)c.track) == AMEDIA_OK;
    check(opened, "an extractor reads a source of the app's own");
    struct decoded d;
    if (opened && decode(&own, kAvc, &d, NULL)) {
        check(d.frames == FRAMES && d.matched == FRAMES, "every frame of the app's own source is the clip's");
        note("own source: %d frames, %d the same, %d reads, %d of them on other threads", d.frames, d.matched, s.reads, s.threads_other);
    } else {
        check(0, "the app's own source decodes");
    }
    AMediaExtractor_delete(ex);
    check(s.reads > 0, "the extractor calls the app's read");
    // The extractor closed the source when it was deleted.
    check(s.closed >= 1, "the extractor closes the app's source");
    AMediaDataSource_delete(source);
    // A source the app deletes as soon as the extractor has it: the extractor keeps what it was given, the callbacks and
    // the context, as on the phone, and reads and closes the source through them.
    struct memory_source early = {.bytes = s.bytes, .size = s.size, .caller = pthread_self()};
    source = AMediaDataSource_new();
    AMediaDataSource_setUserdata(source, &early);
    AMediaDataSource_setReadAt(source, source_read);
    AMediaDataSource_setGetSize(source, source_size);
    AMediaDataSource_setClose(source, source_close);
    ex = AMediaExtractor_new();
    own.ex = ex;
    const int taken = AMediaExtractor_setDataSourceCustom(ex, source) == AMEDIA_OK;
    AMediaDataSource_delete(source);
    const int ran = taken && AMediaExtractor_selectTrack(ex, (size_t)c.track) == AMEDIA_OK && decode(&own, kAvc, &d, NULL);
    check(ran && d.frames == FRAMES && d.matched == FRAMES, "a source the app deleted after the extractor took it still reads");
    AMediaExtractor_delete(ex);
    check(early.closed == 1, "and is closed with the extractor");
    note("source deleted after the extractor took it: %d frames, %d the same, %d reads, closed %d", ran ? d.frames : -1, ran ? d.matched : -1,
         atomic_load(&early.reads), atomic_load(&early.closed));
    free(s.bytes);
    close_clip(&c);
}

// ---- a window of an image reader

static atomic_int images_ready;
static void on_image(void* context, AImageReader* reader) {
    (void)reader;
    if (context == &images_ready) atomic_fetch_add(&images_ready, 1);
}
// The H.264 clip decoded into the window of an image reader: the frame shown read back from the image's planes.
static void reader_window(void) {
    struct clip c;
    AImageReader* reader = NULL;
    ANativeWindow* window = NULL;
    if (!open_clip(&c, "clip.mp4", "video/") || AImageReader_new(W, H, AIMAGE_FORMAT_YUV_420_888, 4, &reader) != AMEDIA_OK ||
        AImageReader_getWindow(reader, &window) != AMEDIA_OK || !window) {
        check(0, "an image reader for the decoder");
        if (reader) AImageReader_delete(reader);
        close_clip(&c);
        return;
    }
    atomic_store(&images_ready, 0);
    AImageReader_ImageListener listener = {&images_ready, on_image};
    check(AImageReader_setImageListener(reader, &listener) == AMEDIA_OK, "an image reader's listener");
    int32_t width = 0, format = 0, most = 0;
    AImageReader_getWidth(reader, &width);
    AImageReader_getFormat(reader, &format);
    AImageReader_getMaxImages(reader, &most);
    check(width == W && format == AIMAGE_FORMAT_YUV_420_888 && most == 4, "an image reader's numbers");
    struct decoded d;
    const int ran = decode(&c, kAvc, &d, window);
    // The one frame that was shown comes to the reader.
    AImage* image = NULL;
    for (int i = 0; i < 300 && !image; i++) {
        if (AImageReader_acquireLatestImage(reader, &image) != AMEDIA_OK) image = NULL, usleep(10000);
    }
    check(ran && image, "a decoded frame reaches an image reader's window");
    if (image) {
        int32_t planes = 0, w = 0, h = 0;
        int64_t time = 0;
        AImageCropRect crop = {0, 0, 0, 0};
        AImage_getNumberOfPlanes(image, &planes);
        AImage_getWidth(image, &w);
        AImage_getHeight(image, &h);
        AImage_getTimestamp(image, &time);
        AImage_getCropRect(image, &crop);
        static uint8_t frame[FRAME_BYTES];
        int read = planes == 3, none = 0;
        uint8_t* data[3] = {NULL, NULL, NULL};
        for (int p = 0; read && p < 3; p++) {
            int length = 0;
            int32_t pixel = 0, row = 0;
            read = AImage_getPlaneData(image, p, &data[p], &length) == AMEDIA_OK && AImage_getPlanePixelStride(image, p, &pixel) == AMEDIA_OK &&
                   AImage_getPlaneRowStride(image, p, &row) == AMEDIA_OK;
            // Qualcomm's decoder may keep the frame in a layout of its own: the phone says that all is well, and gives the
            // color planes no address. An app sees that it cannot read them, and so must one of 32 bits.
            if (read && !data[p]) none++;
            read = read && data[p] && length > 0;
            const int pw = p ? W / 2 : W, ph = p ? H / 2 : H, x0 = p ? crop.left / 2 : crop.left, y0 = p ? crop.top / 2 : crop.top;
            uint8_t* to = frame + (p == 0 ? 0 : p == 1 ? W * H : W * H + W * H / 4);
            for (int y = 0; read && y < ph; y++) {
                for (int x = 0; x < pw; x++) {
                    const long at = (long)(y + y0) * row + (long)(x + x0) * pixel;
                    if (at >= length) {
                        read = 0;
                        break;
                    }
                    to[y * pw + x] = data[p][at];
                }
            }
        }
        // The colour planes of one frame lie where they lie on the phone, the one relative to the other.
        const uint32_t sum = read ? crc32_of(0, frame, FRAME_BYTES) : 0;
        check((read && sum == kAvc[SHOWN]) || none, "the frame in an image reader's window is the clip's");
        if (none) note("image reader: a plane without an address, as the phone's decoder gives it");
        check(time == d.shown_time * 1000, "the image's time is the frame's");
        note("image reader: %d x %d, %d planes, crop %d,%d,%d,%d, %d images ready, colour planes %d bytes apart, checksum %08x", w, h, planes,
             crop.left, crop.top, crop.right, crop.bottom, images_ready, data[1] && data[2] ? (int)(data[2] - data[1]) : 0, sum);
        AImage_delete(image);
    }
    // The listener comes on the reader's own thread, after the frame: later than the frame itself on a slow phone.
    for (int i = 0; i < 200 && images_ready < 1; i++) usleep(10000);
    check(images_ready >= 1, "an image reader calls the app's listener");
    AImageReader_setImageListener(reader, NULL);
    AImageReader_delete(reader);
    close_clip(&c);
}

// ---- a texture of a SurfaceTexture, drawn with OpenGL ES and read back

static GLuint shader(GLenum type, const char* text) {
    GLuint s = glCreateShader(type);
    glShaderSource(s, 1, &text, NULL);
    glCompileShader(s);
    GLint ok = 0;
    glGetShaderiv(s, GL_COMPILE_STATUS, &ok);
    return ok ? s : 0;
}
// BT.601 with the video range, as Android's decoders' output is unless told otherwise.
static int clamp8(double v) { return v < 0 ? 0 : v > 255 ? 255 : (int)(v + 0.5); }
static void rgb_of(const uint8_t* i420, int x, int y, int* rgb) {
    const double Y = 1.164 * (i420[y * W + x] - 16), U = i420[W * H + (y / 2) * (W / 2) + x / 2] - 128.0,
                 V = i420[W * H + W * H / 4 + (y / 2) * (W / 2) + x / 2] - 128.0;
    rgb[0] = clamp8(Y + 1.596 * V);
    rgb[1] = clamp8(Y - 0.813 * V - 0.391 * U);
    rgb[2] = clamp8(Y + 2.018 * U);
}
// The mean difference of each channel between what OpenGL ES read (from the bottom row up) and the frame, the right way
// up or upside down.
static double difference(const uint8_t* read, const uint8_t* i420, int upside_down) {
    double total = 0;
    for (int y = 0; y < H; y++) {
        for (int x = 0; x < W; x++) {
            int rgb[3];
            rgb_of(i420, x, upside_down ? y : H - 1 - y, rgb);
            for (int k = 0; k < 3; k++) total += abs(read[(y * W + x) * 4 + k] - rgb[k]);
        }
    }
    return total / (W * H * 3);
}
// The H.264 clip decoded into a SurfaceTexture's window, its frame drawn from the texture into a pbuffer and read back:
// as the frame decoded into buffers, given the two ways from YUV to RGB, and far from it upside down.
static void texture_window(JNIEnv* e, const uint8_t* reference) {
    EGLDisplay display = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    eglInitialize(display, NULL, NULL);
    const EGLint want[] = {EGL_SURFACE_TYPE, EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT, EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_NONE};
    EGLConfig config;
    EGLint n = 0;
    const EGLint version[] = {EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE}, size[] = {EGL_WIDTH, W, EGL_HEIGHT, H, EGL_NONE};
    if (!eglChooseConfig(display, want, &config, 1, &n) || n < 1) {
        check(0, "a pbuffer for the texture");
        return;
    }
    EGLContext context = eglCreateContext(display, config, EGL_NO_CONTEXT, version);
    EGLSurface pbuffer = eglCreatePbufferSurface(display, config, size);
    eglMakeCurrent(display, pbuffer, pbuffer, context);
    GLuint texture = 0;
    glGenTextures(1, &texture);
    // A SurfaceTexture of the texture, and its Surface's window, as a video player has one.
    jclass st_class = (*e)->FindClass(e, "android/graphics/SurfaceTexture");
    jclass surface_class = (*e)->FindClass(e, "android/view/Surface");
    jobject st = (*e)->NewObject(e, st_class, (*e)->GetMethodID(e, st_class, "<init>", "(I)V"), (jint)texture);
    jobject surface = (*e)->NewObject(e, surface_class, (*e)->GetMethodID(e, surface_class, "<init>", "(Landroid/graphics/SurfaceTexture;)V"), st);
    ANativeWindow* window = surface ? ANativeWindow_fromSurface(e, surface) : NULL;
    jmethodID update = (*e)->GetMethodID(e, st_class, "updateTexImage", "()V");
    jmethodID timestamp = (*e)->GetMethodID(e, st_class, "getTimestamp", "()J");
    jmethodID matrix = (*e)->GetMethodID(e, st_class, "getTransformMatrix", "([F)V");
    struct clip c = {.fd = -1};
    struct decoded d;
    AMediaCodec* codec = NULL;
    const int ran = window && open_clip(&c, "clip.mp4", "video/") && decode_keeping(&c, kAvc, &d, window, &codec);
    check(ran, "a decoder draws into a SurfaceTexture's window");
    // The shown frame, once the texture has it.
    int64_t latched = -1;
    for (int i = 0; ran && i < 300 && latched != d.shown_time * 1000; i++) {
        (*e)->CallVoidMethod(e, st, update);
        if ((*e)->ExceptionCheck(e)) (*e)->ExceptionClear(e);
        latched = (*e)->CallLongMethod(e, st, timestamp);
        if (latched != d.shown_time * 1000) usleep(10000);
    }
    check(ran && latched == d.shown_time * 1000, "the shown frame reaches the texture");
    if (ran && api >= 33) {
        // The codec reports the frame once the texture has it.
        for (int i = 0; i < 100 && !atomic_load(&rendered_frames); i++) usleep(10000);
        check(atomic_load(&rendered_frames) >= 1 && atomic_load(&rendered_time) == d.shown_time, "the codec reports the frame that reached the texture");
        note("frames reported as rendered: %d, the last at %lld us", atomic_load(&rendered_frames), (long long)atomic_load(&rendered_time));
    }
    if (codec) {
        AMediaCodec_stop(codec);
        AMediaCodec_delete(codec);
    }
    if (ran && latched == d.shown_time * 1000) {
        jfloatArray m = (*e)->NewFloatArray(e, 16);
        (*e)->CallVoidMethod(e, st, matrix, m);
        GLfloat transform[16];
        (*e)->GetFloatArrayRegion(e, m, 0, 16, transform);
        GLuint program = glCreateProgram();
        glAttachShader(program, shader(GL_VERTEX_SHADER, "attribute vec2 p; uniform mat4 m; varying vec2 uv;"
                                                         "void main() { uv = (m * vec4((p + 1.0) * 0.5, 0.0, 1.0)).xy; gl_Position = vec4(p, 0.0, 1.0); }"));
        glAttachShader(program, shader(GL_FRAGMENT_SHADER, "#extension GL_OES_EGL_image_external : require\n"
                                                           "precision mediump float; uniform samplerExternalOES t; varying vec2 uv;"
                                                           "void main() { gl_FragColor = texture2D(t, uv); }"));
        glBindAttribLocation(program, 0, "p");
        glLinkProgram(program);
        glUseProgram(program);
        glUniformMatrix4fv(glGetUniformLocation(program, "m"), 1, GL_FALSE, transform);
        glUniform1i(glGetUniformLocation(program, "t"), 0);
        glBindTexture(GL_TEXTURE_EXTERNAL_OES, texture);
        static const GLfloat quad[] = {-1, -1, 1, -1, -1, 1, 1, 1};
        glEnableVertexAttribArray(0);
        glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, quad);
        glViewport(0, 0, W, H);
        glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
        static uint8_t pixels[W * H * 4];
        glReadPixels(0, 0, W, H, GL_RGBA, GL_UNSIGNED_BYTE, pixels);
        const double near = difference(pixels, reference, 0), far = difference(pixels, reference, 1);
        check(glGetError() == GL_NO_ERROR, "no GL error drawing the texture");
        check(near < 12 && far > 2 * near, "the frame in the texture is the one decoded into buffers");
        note("texture: %.1f off the frame decoded into buffers, %.1f off it upside down", near, far);
        glDeleteProgram(program);
        (*e)->DeleteLocalRef(e, m);
    }
    close_clip(&c);
    if (window) ANativeWindow_release(window);
    if (surface) (*e)->CallVoidMethod(e, surface, (*e)->GetMethodID(e, surface_class, "release", "()V"));
    if (st) (*e)->CallVoidMethod(e, st, (*e)->GetMethodID(e, st_class, "release", "()V"));
    if ((*e)->ExceptionCheck(e)) (*e)->ExceptionClear(e);
    glDeleteTextures(1, &texture);
    eglMakeCurrent(display, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    eglDestroySurface(display, pbuffer);
    eglDestroyContext(display, context);
}

// ---- more of a file and of a codec

static void file_more(void) {
    char path[600];
    snprintf(path, sizeof path, "%s/clip.webm", folder);
    AMediaExtractor* by_path = AMediaExtractor_new();
    // By its path, which the runtime gives the phone as the app's own calls would open it. Android 10 and later take only
    // addresses of HTTP there, without the runtime too, and say that the rest is not supported.
    const media_status_t opened = AMediaExtractor_setDataSource(by_path, path);
    check(opened == AMEDIA_OK ? AMediaExtractor_getTrackCount(by_path) == 2 : opened == AMEDIA_ERROR_UNSUPPORTED && api >= 29, "a file by its path");
    note("a file by its path: %s", opened == AMEDIA_OK ? "read" : "not supported by the phone");
    AMediaExtractor_delete(by_path);
    struct clip c;
    if (!open_clip(&c, "clip.webm", "video/")) {
        check(0, "the clip opens for more of a file");
        close_clip(&c);
        return;
    }
    AMediaExtractor* ex = c.ex;
    check(!AMediaExtractor_getPsshInfo(ex), "no PSSH in a clear file");
    AMediaCodecCryptoInfo* crypto = AMediaExtractor_getSampleCryptoInfo(ex);
    check(!crypto, "no crypto info for a clear sample");
    // Half a second in, from the key frame before.
    check(AMediaExtractor_seekTo(ex, 500000, AMEDIAEXTRACTOR_SEEK_PREVIOUS_SYNC) == AMEDIA_OK && AMediaExtractor_getSampleTime(ex) >= 0 &&
              AMediaExtractor_getSampleTime(ex) <= 500000 && (AMediaExtractor_getSampleFlags(ex) & AMEDIAEXTRACTOR_SAMPLE_FLAG_SYNC),
          "a seek to a key frame");
    if (api >= 28) {
        AMediaFormat* file = AMediaExtractor_getFileFormat(ex);
        AMediaFormat* sample = AMediaFormat_new();
        const char* mime = NULL;
        check(file && AMediaFormat_getString(file, AMEDIAFORMAT_KEY_MIME, &mime) && strstr(mime, "webm"), "the file's own format");
        check(AMediaExtractor_getSampleSize(ex) > 0 && AMediaExtractor_getSampleFormat(ex, sample) == AMEDIA_OK, "a sample's size and format");
        AMediaFormat_delete(sample);
        AMediaFormat_delete(file);
        // A codec's name, and a codec made by it.
        AMediaCodec* codec = AMediaCodec_createDecoderByType("video/avc");
        char* name = NULL;
        check(codec && AMediaCodec_getName(codec, &name) == AMEDIA_OK && name && *name, "a codec's name");
        AMediaCodec* again = name ? AMediaCodec_createCodecByName(name) : NULL;
        check(again != NULL, "a codec made by its name");
        note("codec for video/avc: %s", name ? name : "?");
        if (again) AMediaCodec_delete(again);
        if (name) AMediaCodec_releaseName(codec, name);
        if (codec) AMediaCodec_delete(codec);
    }
    close_clip(&c);
}

// A frame of the app's own: a gradient, and a square that moves with the frame's number.
static void synthetic(int n, uint8_t* i420) {
    for (int y = 0; y < H; y++) {
        for (int x = 0; x < W; x++) {
            const int inside = x >= 8 + n * 6 && x < 32 + n * 6 && y >= 16 && y < 40;
            i420[y * W + x] = (uint8_t)(inside ? 220 : 32 + x + y);
        }
    }
    for (int i = 0; i < W * H / 4; i++) i420[W * H + i] = (uint8_t)(96 + i % 48), i420[W * H + W * H / 4 + i] = (uint8_t)(160 - i % 32);
}

// Ten frames of the app's own encoded into H.264 through buffers, then decoded again: what comes back is what went in,
// give or take what the encoder leaves out.
static void encode(void) {
    AMediaCodec* encoder = AMediaCodec_createEncoderByType("video/avc");
    AMediaFormat* f = AMediaFormat_new();
    AMediaFormat_setString(f, AMEDIAFORMAT_KEY_MIME, "video/avc");
    AMediaFormat_setInt32(f, AMEDIAFORMAT_KEY_WIDTH, W);
    AMediaFormat_setInt32(f, AMEDIAFORMAT_KEY_HEIGHT, H);
    AMediaFormat_setInt32(f, AMEDIAFORMAT_KEY_COLOR_FORMAT, 0x7f420888);  // COLOR_FormatYUV420Flexible
    AMediaFormat_setInt32(f, AMEDIAFORMAT_KEY_BIT_RATE, 1000000);
    AMediaFormat_setInt32(f, AMEDIAFORMAT_KEY_FRAME_RATE, 10);
    AMediaFormat_setInt32(f, AMEDIAFORMAT_KEY_I_FRAME_INTERVAL, 1);
    const int started = encoder && AMediaCodec_configure(encoder, f, NULL, NULL, AMEDIACODEC_CONFIGURE_FLAG_ENCODE) == AMEDIA_OK &&
                        AMediaCodec_start(encoder) == AMEDIA_OK;
    AMediaFormat_delete(f);
    check(started, "an H.264 encoder starts");
    if (!started) {
        if (encoder) AMediaCodec_delete(encoder);
        return;
    }
    // How the encoder wants a frame laid out: its own word, where the phone has it, else planar rows of the frame's width.
    struct layout l = {W, H, 19, 0, 0};
    if (api >= 28) {
        AMediaFormat* in = AMediaCodec_getInputFormat(encoder);
        if (in) layout_of(in, &l), AMediaFormat_delete(in);
        if (l.color != 21) l.color = 19;
    }
    // What comes out: the stream's settings first, then the frames, one after the other with their sizes.
    static uint8_t config[256], stream[256 * 1024];
    static int sizes[FRAMES + 4];
    int config_size = 0, used = 0, frames_out = 0, sent = 0, done = 0;
    static uint8_t frame[FRAME_BYTES];
    for (const int64_t end = now_ms() + 5000; !done && now_ms() < end;) {
        if (sent <= FRAMES) {
            const ssize_t i = AMediaCodec_dequeueInputBuffer(encoder, 2000);
            if (i >= 0) {
                size_t room = 0;
                uint8_t* b = AMediaCodec_getInputBuffer(encoder, (size_t)i, &room);
                const size_t need = (size_t)l.stride * l.rows * 3 / 2;
                if (sent == FRAMES || !b || room < need) {
                    AMediaCodec_queueInputBuffer(encoder, (size_t)i, 0, 0, (uint64_t)sent * 100000, AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM);
                } else {
                    // The frame in the encoder's layout.
                    synthetic(sent, frame);
                    for (int y = 0; y < H; y++) memcpy(b + (size_t)y * l.stride, frame + y * W, W);
                    uint8_t* chroma = b + (size_t)l.stride * l.rows;
                    for (int y = 0; y < H / 2; y++) {
                        for (int x = 0; x < W / 2; x++) {
                            const uint8_t u = frame[W * H + y * W / 2 + x], v = frame[W * H + W * H / 4 + y * W / 2 + x];
                            if (l.color == 21) {
                                chroma[(size_t)y * l.stride + x * 2] = u, chroma[(size_t)y * l.stride + x * 2 + 1] = v;
                            } else {
                                chroma[(size_t)y * (l.stride / 2) + x] = u, chroma[(size_t)(l.stride / 2) * (l.rows / 2) + (size_t)y * (l.stride / 2) + x] = v;
                            }
                        }
                    }
                    AMediaCodec_queueInputBuffer(encoder, (size_t)i, 0, need, (uint64_t)sent * 100000, 0);
                }
                sent++;
            }
        }
        AMediaCodecBufferInfo info;
        const ssize_t o = AMediaCodec_dequeueOutputBuffer(encoder, &info, 2000);
        if (o < 0) continue;
        size_t size = 0;
        const uint8_t* b = AMediaCodec_getOutputBuffer(encoder, (size_t)o, &size);
        if (b && info.size > 0) {
            if (info.flags & AMEDIACODEC_BUFFER_FLAG_CODEC_CONFIG) {
                if (config_size + info.size <= (int)sizeof config) memcpy(config + config_size, b + info.offset, (size_t)info.size), config_size += info.size;
            } else if (frames_out < FRAMES + 4 && used + info.size <= (int)sizeof stream) {
                memcpy(stream + used, b + info.offset, (size_t)info.size);
                sizes[frames_out++] = info.size;
                used += info.size;
            }
        }
        if (info.flags & AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM) done = 1;
        AMediaCodec_releaseOutputBuffer(encoder, (size_t)o, false);
    }
    AMediaCodec_stop(encoder);
    AMediaCodec_delete(encoder);
    check(done && config_size > 0 && frames_out == FRAMES, "the encoder gives its settings and every frame");
    // Decoded again: the settings first, then each frame.
    AMediaCodec* decoder = AMediaCodec_createDecoderByType("video/avc");
    f = AMediaFormat_new();
    AMediaFormat_setString(f, AMEDIAFORMAT_KEY_MIME, "video/avc");
    AMediaFormat_setInt32(f, AMEDIAFORMAT_KEY_WIDTH, W);
    AMediaFormat_setInt32(f, AMEDIAFORMAT_KEY_HEIGHT, H);
    const int decoding = decoder && AMediaCodec_configure(decoder, f, NULL, NULL, 0) == AMEDIA_OK && AMediaCodec_start(decoder) == AMEDIA_OK;
    AMediaFormat_delete(f);
    struct layout out = {W, H, 0, 0, 0};
    int fed = -1, at = 0, back = 0;
    double off = 0;
    done = 0;
    for (const int64_t end = now_ms() + 5000; decoding && !done && now_ms() < end;) {
        if (fed <= frames_out) {
            const ssize_t i = AMediaCodec_dequeueInputBuffer(decoder, 2000);
            if (i >= 0) {
                size_t room = 0;
                uint8_t* b = AMediaCodec_getInputBuffer(decoder, (size_t)i, &room);
                const int n = fed < 0 ? config_size : fed < frames_out ? sizes[fed] : 0;
                const uint32_t flags = fed < 0 ? AMEDIACODEC_BUFFER_FLAG_CODEC_CONFIG : fed == frames_out ? AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM : 0;
                if (b && (size_t)n <= room) memcpy(b, fed < 0 ? config : stream + at, (size_t)n);
                AMediaCodec_queueInputBuffer(decoder, (size_t)i, 0, (size_t)n, fed < 0 ? 0 : (uint64_t)fed * 100000, flags);
                if (fed >= 0 && fed < frames_out) at += n;
                fed++;
            }
        }
        AMediaCodecBufferInfo info;
        const ssize_t o = AMediaCodec_dequeueOutputBuffer(decoder, &info, 2000);
        if (o == AMEDIACODEC_INFO_OUTPUT_FORMAT_CHANGED) {
            AMediaFormat* g = AMediaCodec_getOutputFormat(decoder);
            if (g) layout_of(g, &out), AMediaFormat_delete(g);
        }
        if (o < 0) continue;
        size_t size = 0;
        const uint8_t* b = AMediaCodec_getOutputBuffer(decoder, (size_t)o, &size);
        static uint8_t source[FRAME_BYTES];
        if (b && info.size > 0 && back < FRAMES && to_i420(b + info.offset, (size_t)info.size, &out, frame)) {
            // How far the frame's brightness is from what went in.
            synthetic(back++, source);
            long total = 0;
            for (int k = 0; k < W * H; k++) total += abs(frame[k] - source[k]);
            off += (double)total / (W * H);
        }
        if (info.flags & AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM) done = 1;
        AMediaCodec_releaseOutputBuffer(decoder, (size_t)o, false);
    }
    if (decoder) AMediaCodec_stop(decoder), AMediaCodec_delete(decoder);
    check(back == FRAMES && off / FRAMES < 6, "frames encoded and decoded again are what went in");
    note("encoder: %d bytes of settings, %d frames in %d bytes, %.1f off what went in", config_size, frames_out, used, back ? off / back : -1.0);
}

// ---- settings

static void settings(void) {
    AMediaFormat* f = AMediaFormat_new();
    AMediaFormat_setInt32(f, "i32", -7);
    AMediaFormat_setInt64(f, "i64", -(1ll << 40));
    AMediaFormat_setFloat(f, "float", 2.5f);
    AMediaFormat_setString(f, "text", "words");
    static const uint8_t bytes[5] = {1, 2, 3, 4, 5};
    AMediaFormat_setBuffer(f, "bytes", bytes, sizeof bytes);
    int32_t i32 = 0;
    int64_t i64 = 0;
    float fl = 0;
    const char* text = NULL;
    void* data = NULL;
    size_t size = 0;
    check(AMediaFormat_getInt32(f, "i32", &i32) && i32 == -7 && AMediaFormat_getInt64(f, "i64", &i64) && i64 == -(1ll << 40), "whole numbers in settings");
    check(AMediaFormat_getFloat(f, "float", &fl) && fl == 2.5f && !AMediaFormat_getInt32(f, "nothing", &i32), "a float in settings");
    check(AMediaFormat_getString(f, "text", &text) && text && !strcmp(text, "words"), "a string in settings");
#ifndef CODEC_NATIVE
    // The runtime keeps one copy of each string for the guest. The phone's own library makes a new one at each call, which
    // its allocator puts where it likes.
    const char* again = NULL;
    check(AMediaFormat_getString(f, "text", &again) && again == text, "the same string the second time");
#endif
    check(AMediaFormat_getBuffer(f, "bytes", &data, &size) && size == 5 && !memcmp(data, bytes, 5), "bytes in settings");
    const char* all = AMediaFormat_toString(f);
    check(all && strstr(all, "words") && strstr(all, "i32"), "settings as text");
    if (api >= 28) {
        double dbl = 0;
        int32_t l = 0, t = 0, r = 0, b = 0;
        AMediaFormat_setDouble(f, "double", 1.0 / 3);
        AMediaFormat_setRect(f, "rect", 1, 2, 30, 40);
        AMediaFormat_setSize(f, "size", 123456);
        check(AMediaFormat_getDouble(f, "double", &dbl) && dbl == 1.0 / 3, "a double in settings");
        check(AMediaFormat_getRect(f, "rect", &l, &t, &r, &b) && l == 1 && t == 2 && r == 30 && b == 40, "a rectangle in settings");
        check(AMediaFormat_getSize(f, "size", &size) && size == 123456, "a size in settings");
    }
    if (api >= 29) {
        AMediaFormat* copy = AMediaFormat_new();
        check(AMediaFormat_copy(copy, f) == AMEDIA_OK && AMediaFormat_getInt32(copy, "i32", &i32) && i32 == -7, "settings copied");
        AMediaFormat_clear(copy);
        check(!AMediaFormat_getInt32(copy, "i32", &i32), "settings cleared");
        AMediaFormat_delete(copy);
    }
    check(AMediaFormat_delete(f) == AMEDIA_OK, "settings deleted");
    // The names, as the phone has them.
    check(!strcmp(AMEDIAFORMAT_KEY_MIME, "mime") && !strcmp(AMEDIAFORMAT_KEY_DURATION, "durationUs") && !strcmp(AMEDIACODEC_KEY_VIDEO_BITRATE, "video-bitrate"),
          "the names of settings");
}

// ---- writing a file, and reading it again

static void muxer(void) {
    struct clip c;
    char path[600];
    snprintf(path, sizeof path, "%s/muxed-%d.mp4", folder, getpid());
    const int fd = open(path, O_CREAT | O_RDWR | O_TRUNC | O_CLOEXEC, 0600);
    if (fd < 0 || !open_clip(&c, "clip.mp4", "video/")) {
        check(0, "a file for the muxer");
        if (fd >= 0) close(fd), unlink(path);
        return;
    }
    AMediaMuxer* m = AMediaMuxer_new(fd, AMEDIAMUXER_OUTPUT_FORMAT_MPEG_4);
    const ssize_t track = m ? AMediaMuxer_addTrack(m, c.format) : -1;
    check(track == 0, "a track for the muxer");
    if (api >= 31) check(AMediaMuxer_getTrackCount(m) == 1, "the muxer's tracks");
    AMediaMuxer_setOrientationHint(m, 90);
    AMediaMuxer_setLocation(m, 37.5f, 127.0f);
    int written = 0;
    if (track == 0 && AMediaMuxer_start(m) == AMEDIA_OK) {
        static uint8_t sample[65536];
        for (ssize_t n; (n = AMediaExtractor_readSampleData(c.ex, sample, sizeof sample)) >= 0; AMediaExtractor_advance(c.ex)) {
            AMediaCodecBufferInfo info = {0, (int32_t)n, AMediaExtractor_getSampleTime(c.ex),
                                          (AMediaExtractor_getSampleFlags(c.ex) & AMEDIAEXTRACTOR_SAMPLE_FLAG_SYNC) ? 1u : 0u};
            if (AMediaMuxer_writeSampleData(m, (size_t)track, sample, &info) == AMEDIA_OK) written++;
        }
        check(AMediaMuxer_stop(m) == AMEDIA_OK, "the muxer stops");
    }
    if (m) AMediaMuxer_delete(m);
    close_clip(&c);
    close(fd);
    // What the muxer wrote, read again: every sample, the orientation, and the frames as they were.
    struct clip back;
    snprintf(path, sizeof path, "muxed-%d.mp4", getpid());
    struct decoded d;
    int32_t rotation = -1;
    const int read = open_clip(&back, path, "video/");
    if (read) AMediaFormat_getInt32(back.format, AMEDIAFORMAT_KEY_ROTATION, &rotation);
    check(read && written == FRAMES && decode(&back, kAvc, &d, NULL) && d.matched == FRAMES, "a file written by the muxer has every frame");
    check(rotation == 90, "and the orientation");
    close_clip(&back);
    snprintf(path, sizeof path, "%s/muxed-%d.mp4", folder, getpid());
    unlink(path);
}

// ---- protected content

static void protected_content(void) {
    // ClearKey, which Android has for tests where nothing else is there.
    static const uint8_t clearkey[16] = {0xe2, 0x71, 0x9d, 0x58, 0xa9, 0x85, 0xb3, 0xc9, 0x78, 0x1a, 0xb0, 0x30, 0xaf, 0x78, 0xd3, 0x0e};
    static const uint8_t nobody[16] = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16};
    // The phone makes a DRM object for any scheme, whose sessions fail where there is no such scheme.
    AMediaDrm* none = AMediaDrm_createByUUID(nobody);
    AMediaDrmSessionId nothing = {NULL, 0};
    check(!AMediaCrypto_isCryptoSchemeSupported(nobody) && (!none || AMediaDrm_openSession(none, &nothing) != AMEDIA_OK), "no DRM of a scheme nobody has");
    if (none) AMediaDrm_release(none);
    if (!AMediaCrypto_isCryptoSchemeSupported(clearkey)) {
        note("protected content: no ClearKey here");
        return;
    }
    AMediaDrm* drm = AMediaDrm_createByUUID(clearkey);
    AMediaDrmSessionId session = {NULL, 0};
    const char* vendor = NULL;
    check(drm && AMediaDrm_openSession(drm, &session) == AMEDIA_OK && session.ptr && session.length > 0, "a DRM session");
    check(drm && AMediaDrm_getPropertyString(drm, "vendor", &vendor) == AMEDIA_OK && vendor && *vendor, "a DRM property");
    // A key request for a session of ClearKey's, from a PSSH of its own.
    static const uint8_t pssh[] = {0, 0, 0, 0x34, 'p', 's', 's', 'h', 1, 0, 0, 0, 0x10, 0x77, 0xef, 0xec, 0xc0, 0xb2, 0x4d, 0x02, 0xac, 0xe3, 0x3c, 0x1e,
                                   0x52, 0xe2, 0xfb, 0x4b, 0, 0, 0, 1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 0, 0, 0, 0};
    const uint8_t* request = NULL;
    size_t request_size = 0;
    const media_status_t asked = drm && session.ptr ? AMediaDrm_getKeyRequest(drm, &session, pssh, sizeof pssh, "cenc", KEY_TYPE_STREAMING, NULL, 0, &request, &request_size)
                                                     : AMEDIA_ERROR_UNKNOWN;
    check(asked == AMEDIA_OK && request && request_size > 0 && memchr(request, '{', request_size), "a DRM key request");
    AMediaCrypto* crypto = session.ptr ? AMediaCrypto_new(clearkey, session.ptr, session.length) : NULL;
    check(crypto && !AMediaCrypto_requiresSecureDecoderComponent("video/avc"), "a crypto object of the session");
    note("protected content: ClearKey by %s, a session of %d bytes, a key request of %d bytes", vendor ? vendor : "?", (int)session.length, (int)request_size);
    if (crypto) AMediaCrypto_delete(crypto);
    if (session.ptr) check(AMediaDrm_closeSession(drm, &session) == AMEDIA_OK, "the DRM session closes");
    if (drm) AMediaDrm_release(drm);
}

// ---- what is there by name, and what each codec can do

static void by_name(void) {
    void* lib = dlopen("libmediandk.so", RTLD_NOW);
    check(lib && dlsym(lib, "AMediaCodec_createDecoderByType") && dlsym(lib, "AMEDIAFORMAT_KEY_MIME"), "the media library by name");
    // In all libraries at once, the one that does the work, not its stand-in for an older phone.
    check(lib && dlsym(RTLD_DEFAULT, "AMediaCodec_createDecoderByType") == dlsym(lib, "AMediaCodec_createDecoderByType"), "the media library's function in all libraries at once");
    // As the phone's own, by the library's handle and in all libraries at once: Android 9's asynchronous mode, Android 10's
    // copy of settings, Android 13's frame callbacks, Android 14's reader by its data space, Android 16's codec store.
    static const struct {
        const char* name;
        int api;
    } newer[] = {{"AMediaCodec_setAsyncNotifyCallback", 28}, {"AMediaFormat_copy", 29}, {"AMediaCodec_setOnFrameRenderedCallback", 33},
                 {"AImageReader_newWithDataSpace", 34}, {"AMediaCodecStore_getCodecInfo", 36}};
    for (unsigned i = 0; i < sizeof newer / sizeof *newer; i++) {
        char what[160];
        snprintf(what, sizeof what, "%s by name where the phone has it", newer[i].name);
        check(!lib || !!dlsym(lib, newer[i].name) == (api >= newer[i].api), what);
        snprintf(what, sizeof what, "%s in all libraries at once where the phone has it", newer[i].name);
        check(!!dlsym(RTLD_DEFAULT, newer[i].name) == (api >= newer[i].api), what);
    }
    check(dlsym(RTLD_DEFAULT, "AMEDIAFORMAT_KEY_MIME") && !strcmp(*(const char**)dlsym(RTLD_DEFAULT, "AMEDIAFORMAT_KEY_MIME"), "mime"), "a setting's name in all libraries at once");
    // What functions newer than the phone answer when the app's library is linked to them, as on such a phone. Not
    // even there for the program without the runtime, whose NDK is older than some of them.
    if (api < 29) {
        AMediaFormat* f = AMediaFormat_new();
        check(AMediaFormat_copy(f, f) == AMEDIA_ERROR_UNSUPPORTED, "no copy of settings before Android 10");
        check(AMediaDataSource_newUri("file:///nothing", 0, NULL) != NULL, "a source by its address before Android 10 is only a name");
        AMediaFormat_delete(f);
    }
    if (api < 33) {
        AMediaCodec* codec = AMediaCodec_createDecoderByType("video/avc");
        check(codec && AMediaCodec_setOnFrameRenderedCallback(codec, on_rendered, NULL) == AMEDIA_ERROR_UNSUPPORTED, "no frame reports before Android 13");
        if (codec) AMediaCodec_delete(codec);
    }
    if (api < 34 && AImageReader_newWithDataSpace) {
        AImageReader* reader = NULL;
        check(AImageReader_newWithDataSpace(W, H, 3, 2, 0x23, 0, &reader) == AMEDIA_ERROR_UNSUPPORTED && !reader, "no reader by its data space before Android 14");
    }
    if (api < 36 && ACodecPerformancePoint_create) check(ACodecPerformancePoint_create(W, H, 30) != NULL, "a performance point before Android 16 is only what it was made with");
#ifndef CODEC_NATIVE
    // The same from a library loaded now, once they are out of the media library: the linker binds those it refers to to
    // their stand-ins (tests/jni/codec_late.c). The packed app's name of it, which the runtime opens for the usual one.
    char late_path[600];
    snprintf(late_path, sizeof late_path, "%s/libcodeclate.so", folder);
    void* late = dlopen(late_path, RTLD_NOW);
    int (*late_wrong)(int) = late ? (int (*)(int))dlsym(late, "codec_late_wrong") : NULL;
    const int wrong_late = late_wrong ? late_wrong(api) : -1;
    check(wrong_late == 0, "functions newer than the phone answer the same in a library loaded later");
    if (!late) note("library loaded later: %s", dlerror());
    if (late && wrong_late) note("library loaded later: checks %#x wrong", wrong_late);
#endif
    if (!AMediaCodecStore_getCodecInfo) return;
    const AMediaCodecInfo* info = NULL;
    const media_status_t r = AMediaCodecStore_getCodecInfo("c2.android.avc.decoder", &info);
    if (api < 36) {
        check(r == AMEDIA_ERROR_UNSUPPORTED && !info, "no codec store before Android 16");
        return;
    }
    const ACodecVideoCapabilities* caps = NULL;
    AIntRange widths = {0, 0};
    check(r == AMEDIA_OK && info && AMediaCodecInfo_getKind(info) == 1 && !strcmp(AMediaCodecInfo_getMediaType(info), "video/avc"), "a codec's info");
    check(info && AMediaCodecInfo_getVideoCapabilities(info, &caps) == AMEDIA_OK && caps &&
              ACodecVideoCapabilities_getSupportedWidths(caps, &widths) == AMEDIA_OK && widths.mLower <= W && widths.mUpper >= W &&
              ACodecVideoCapabilities_isSizeSupported(caps, W, H),
          "a codec's video capabilities");
    check(!strcmp(AMediaCodecInfo_FEATURE_AdaptivePlayback, "adaptive-playback"), "the names of codecs' features");
    note("codec store: widths %d to %d", widths.mLower, widths.mUpper);
}

// Each clip, each track, into buffers: every video frame the clip's, the sound as long as the clip.
static void buffers(struct decoded* avc) {
    static const struct {
        const char *file, *kind;
        const uint32_t* sums;
    } tracks[] = {{"clip.mp4", "video/", kAvc}, {"clip.webm", "video/", kVp9}, {"clip.mp4", "audio/", NULL}, {"clip.webm", "audio/", NULL}};
    for (unsigned i = 0; i < sizeof tracks / sizeof *tracks; i++) {
        struct clip c;
        struct decoded d;
        char what[128];
        const int ran = open_clip(&c, tracks[i].file, tracks[i].kind) && decode(&c, tracks[i].sums, &d, NULL);
        snprintf(what, sizeof what, "%s of %s decodes", tracks[i].kind, tracks[i].file);
        check(ran && d.eos, what);
        if (ran && tracks[i].sums) {
            snprintf(what, sizeof what, "every frame of %s is the clip's", tracks[i].file);
            check(d.frames == FRAMES && d.matched == FRAMES, what);
            note("%s: %s, %d frames, %d the same", tracks[i].file, c.mime, d.frames, d.matched);
            if (i == 0) *avc = d;
        } else if (ran) {
            // A second of sound, give or take what the encoder and decoder put before it.
            snprintf(what, sizeof what, "a second of sound from %s", tracks[i].file);
            check(d.rate > 0 && d.samples > d.rate * 9 / 10 && d.samples < d.rate * 12 / 10, what);
            note("%s: %s, %ld samples at %d Hz", tracks[i].file, c.mime, d.samples, (int)d.rate);
        }
        close_clip(&c);
    }
}

// Everything above, with Java where there is any (the texture needs it).
static void run_all(JNIEnv* e) {
    static struct decoded avc;
    buffers(&avc);
    async_decode();
    own_source();
    reader_window();
    if (e) texture_window(e, avc.shown);
    file_more();
    encode();
    settings();
    muxer();
    protected_content();
    by_name();
}

// What went wrong, a bar, and the numbers measured, for Java.
static jstring results(JNIEnv* e) {
    char out[sizeof wrong + sizeof said + 2];
    snprintf(out, sizeof out, "%s|%s", wrong, said);
    return (*e)->NewStringUTF(e, out);
}
static void start(JNIEnv* e, jstring where, jint level) {
    wrong[0] = said[0] = 0;
    const char* f = (*e)->GetStringUTFChars(e, where, NULL);
    snprintf(folder, sizeof folder, "%s", f);
    (*e)->ReleaseStringUTFChars(e, where, f);
    api = level;
}
jstring codecs_run(JNIEnv* e, jclass cls, jstring where, jint level) {
    (void)cls;
    start(e, where, level);
    run_all(e);
    return results(e);
}

// ---- many codecs, one after the other

// Entries of a folder of /proc, less . and ..
static int entries(const char* path) {
    DIR* d = opendir(path);
    if (!d) return -1;
    int n = 0;
    for (struct dirent* x; (x = readdir(d));) n += x->d_name[0] != '.';
    closedir(d);
    return n;
}
// The threads of the process, but for those that wait for Android's calls into it: Android starts more of these as calls
// come, up to fifteen, and keeps them ("binder:123_4", with a capital on older ones).
static int threads_of_its_own(void) {
    DIR* d = opendir("/proc/self/task");
    if (!d) return -1;
    int n = 0;
    for (struct dirent* x; (x = readdir(d));) {
        if (x->d_name[0] == '.') continue;
        char path[64], name[32] = "";
        snprintf(path, sizeof path, "/proc/self/task/%.20s/comm", x->d_name);
        // A thread that ended meanwhile has no name, and does not count.
        FILE* f = fopen(path, "re");
        if (!f) continue;
        n += fgets(name, sizeof name, f) && !strstr(name, "inder:");
        fclose(f);
    }
    closedir(d);
    return n;
}
// The descriptors of the process by kind (what their links name, up to a ':' or a digit), with the number of each.
struct kinds {
    char name[128][48];
    int count[128], n;
};
static void descriptor_kinds(struct kinds* k) {
    memset(k, 0, sizeof *k);
    DIR* d = opendir("/proc/self/fd");
    for (struct dirent* x; d && (x = readdir(d));) {
        if (x->d_name[0] == '.') continue;
        char link[128], target[256] = {0};
        snprintf(link, sizeof link, "/proc/self/fd/%s", x->d_name);
        if (readlink(link, target, sizeof target - 1) <= 0) snprintf(target, sizeof target, "?");
        target[strcspn(target, ":0123456789")] = 0;
        int i = 0;
        while (i < k->n && strcmp(k->name[i], target)) i++;
        if (i == k->n && k->n < 128) snprintf(k->name[k->n++], sizeof k->name[0], "%s", target);
        if (i < k->n) k->count[i]++;
    }
    if (d) closedir(d);
}
// The kinds of which there are more after than before, and how many more, as a line.
static void more_kinds(const struct kinds* before, const struct kinds* after, char* out, size_t size) {
    out[0] = 0;
    for (int i = 0; i < after->n; i++) {
        int was = 0;
        for (int j = 0; j < before->n; j++) {
            if (!strcmp(before->name[j], after->name[i])) was = before->count[j];
        }
        if (after->count[i] <= was) continue;
        char part[96];
        snprintf(part, sizeof part, "%s%s +%d", out[0] ? ", " : "", after->name[i], after->count[i] - was);
        if (strlen(out) + strlen(part) + 1 < size) strcat(out, part);
    }
}
// A line's number of /proc/self/status, in KB.
static long status_kb(const char* key) {
    FILE* s = fopen("/proc/self/status", "r");
    char line[256];
    long v = -1;
    while (s && fgets(line, sizeof line, s)) {
        if (!strncmp(line, key, strlen(key))) v = atol(line + strlen(key) + 1);
    }
    if (s) fclose(s);
    return v;
}
// Mappings of the runtime's for codecs in the guest's memory.
static int media_mappings(void) {
    FILE* m = fopen("/proc/self/maps", "r");
    char line[512];
    int n = 0;
    while (m && fgets(line, sizeof line, m)) n += strstr(line, "[media]") != NULL;
    if (m) fclose(m);
    return n;
}
// `cycles` codecs made, started, given two frames, and deleted, every other one in the asynchronous mode, with an
// extractor and formats each: the descriptors, threads, memory and the guest's mappings before and after.
static void churn(int cycles) {
    // One codec first, so that what the media services set up once is there before the count.
    static struct kinds before, after;
    int fds0 = 0, threads0 = 0;
    long rss0 = 0;
    for (int cycle = 0; cycle <= cycles; cycle++) {
        if (cycle == 1) {
            descriptor_kinds(&before);
            fds0 = entries("/proc/self/fd");
            threads0 = threads_of_its_own();
            rss0 = status_kb("VmRSS");
        }
        struct clip c;
        if (!open_clip(&c, "clip.mp4", "video/")) {
            check(0, "the clip opens again and again");
            close_clip(&c);
            break;
        }
        AMediaCodec* codec = AMediaCodec_createDecoderByType(c.mime);
        static struct async_run r;
        async_start(&r);
        int frames = 0, matched = 0;
        const int async = (cycle & 1) && api >= 28;
        if (async) {
            const AMediaCodecOnAsyncNotifyCallback callbacks = {on_input, on_output, on_format, on_error};
            AMediaCodec_setAsyncNotifyCallback(codec, callbacks, &r);
        }
        if (!codec || AMediaCodec_configure(codec, c.format, NULL, NULL, 0) != AMEDIA_OK || AMediaCodec_start(codec) != AMEDIA_OK) {
            check(0, "a codec starts again and again");
            if (codec) AMediaCodec_delete(codec);
            close_clip(&c);
            break;
        }
        if (async) {
            frames = async_run_codec(codec, c.ex, &r, kAvc, 2, &matched);
        } else {
            int out = 0, done = 0;
            for (const int64_t end = now_ms() + 2000; out < 2 && now_ms() < end;) {
                const ssize_t i = done ? -1 : AMediaCodec_dequeueInputBuffer(codec, 2000);
                if (i >= 0) done = feed(codec, c.ex, i);
                AMediaCodecBufferInfo info;
                const ssize_t o = AMediaCodec_dequeueOutputBuffer(codec, &info, 2000);
                if (o >= 0) {
                    size_t size = 0;
                    out += AMediaCodec_getOutputBuffer(codec, (size_t)o, &size) && info.size > 0;
                    AMediaCodec_releaseOutputBuffer(codec, (size_t)o, false);
                } else if (o == AMEDIACODEC_INFO_OUTPUT_FORMAT_CHANGED) {
                    AMediaFormat_delete(AMediaCodec_getOutputFormat(codec));
                }
            }
            frames = out;
        }
        check(frames >= 2, "each codec decodes");
        AMediaCodec_stop(codec);
        AMediaCodec_delete(codec);
        // A format and its copies, made and deleted.
        AMediaFormat* format = AMediaExtractor_getTrackFormat(c.ex, (size_t)c.track);
        void* csd = NULL;
        size_t size = 0;
        const char* text = AMediaFormat_toString(format);
        check(text && AMediaFormat_getBuffer(format, "csd-0", &csd, &size) && size > 4, "a track's settings again and again");
        AMediaFormat_delete(format);
        close_clip(&c);
        async_end(&r);
    }
    // The codecs' threads end soon after them, and the media services let go of what they had of the process's a little
    // later, over binder.
    int threads = 0, fds = 0;
    for (int i = 0; i < 150; i++) {
        threads = threads_of_its_own();
        fds = entries("/proc/self/fd");
        if (threads <= threads0 + 2 && fds <= fds0) break;
        usleep(20000);
    }
    const int mappings = media_mappings();
    const long rss = status_kb("VmRSS");
    check(threads <= threads0 + 2, "no threads left behind by the codecs");
    check(mappings == 0, "no buffers left behind by the codecs");
    check(rss - rss0 < 24 * 1024, "no memory left behind by the codecs");
    note("%d codecs: descriptors %d to %d, threads %d to %d beside %d of binder's, VmRSS %ld to %ld KB, %d buffers left", cycles, fds0, fds, threads0, threads, entries("/proc/self/task") - threads, rss0, rss,
         mappings);
    descriptor_kinds(&after);
    char more[200];
    more_kinds(&before, &after, more, sizeof more);
    if (more[0]) note("descriptors that stayed: %s", more);
}
jstring codec_churn(JNIEnv* e, jclass cls, jstring where, jint cycles, jint level) {
    (void)cls;
    start(e, where, level);
    churn(cycles);
    return results(e);
}

#ifdef CODEC_NATIVE
// The same checks built for the phone itself, without the runtime, in a library of their own for the same Java test: what
// the phone's codecs do there is what the runtime's are measured against (runtime/test.sh), as some keep descriptors of
// the media services' for each codec and extractor, with or without the runtime.
JNIEXPORT jint JNI_OnLoad(JavaVM* vm, void* reserved) {
    (void)reserved;
    JNIEnv* e = NULL;
    if ((*vm)->GetEnv(vm, (void**)&e, JNI_VERSION_1_6) != JNI_OK) return -1;
    jclass c = (*e)->FindClass(e, "Arm32JniTest");
    static const JNINativeMethod methods[] = {
        {"codecs", "(Ljava/lang/String;I)Ljava/lang/String;", (void*)codecs_run},
        {"codecChurn", "(Ljava/lang/String;II)Ljava/lang/String;", (void*)codec_churn},
    };
    if (!c || (*e)->RegisterNatives(e, c, methods, 2) != 0) return -1;
    return JNI_VERSION_1_6;
}
#endif
