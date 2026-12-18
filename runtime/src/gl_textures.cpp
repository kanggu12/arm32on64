// Compressed textures in formats the phone's GPU does not take (gl_textures.h).
//
// The app's call names a format. One that is none of PVRTC 1, ATC and S3TC, or one of them that the GPU takes (listed in
// its GL_COMPRESSED_TEXTURE_FORMATS or named by its extensions), goes on to the driver as it came. One the GPU lacks is
// checked as its extension and OpenGL ES ask, decoded (texture_decode.h) and handed to the driver as an ordinary 8-bit
// RGBA image of the same size, level and place, past whatever unpack state the app set. The texture then takes four bytes
// a pixel: eight times what PVRTC 4bpp, DXT1 and ATC RGB took, sixteen times PVRTC 2bpp, four times the others. The
// formats are not added to what the GPU reports: an app that asks still finds them missing and may choose another.
#include "gl_textures.h"

#include "gl_bridge.h"
#include "gl_host.h"
#include "host.h"
#include "runtime.h"
#include "settings.h"
#include "texture_decode.h"

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cstdio>
#include <cstring>
#include <dlfcn.h>
#include <memory>
#include <mutex>
#include <new>
#include <string>
#include <thread>
#include <unordered_map>
#include <vector>

namespace arm32 {

namespace {

// ---- the driver

// The driver's functions used here, looked up once; one of a later version or an extension is null on a phone without it.
struct Fns {
    decltype(::glGetString)* GetString;
    decltype(::glGetIntegerv)* GetIntegerv;
    decltype(::glPixelStorei)* PixelStorei;
    decltype(::glBindBuffer)* BindBuffer;
    decltype(::glTexImage2D)* TexImage2D;
    decltype(::glTexSubImage2D)* TexSubImage2D;
    decltype(::glLineWidth)* LineWidth;
    decltype(::glTexImage3D)* TexImage3D;
    decltype(::glTexSubImage3D)* TexSubImage3D;
    decltype(::glTexImage3DOES)* TexImage3DOES;
    decltype(::glTexSubImage3DOES)* TexSubImage3DOES;
    decltype(::glGetBufferParameteriv)* GetBufferParameteriv;
    decltype(::glMapBufferRange)* MapBufferRange;
    decltype(::glUnmapBuffer)* UnmapBuffer;
    decltype(::glMapBufferRangeEXT)* MapBufferRangeEXT;
    decltype(::glUnmapBufferOES)* UnmapBufferOES;
    decltype(::glGetTexLevelParameteriv)* GetTexLevelParameteriv;
    EGLContext (*GetCurrentContext)();
};

const Fns& fns() {
    static const Fns g = [] {
        Fns g{};
#define ARM32_LOAD(name) g.name = reinterpret_cast<decltype(g.name)>(gl_proc("gl" #name));
        ARM32_LOAD(GetString) ARM32_LOAD(GetIntegerv) ARM32_LOAD(PixelStorei) ARM32_LOAD(BindBuffer) ARM32_LOAD(TexImage2D)
        ARM32_LOAD(TexSubImage2D) ARM32_LOAD(LineWidth) ARM32_LOAD(TexImage3D) ARM32_LOAD(TexSubImage3D) ARM32_LOAD(TexImage3DOES)
        ARM32_LOAD(TexSubImage3DOES) ARM32_LOAD(GetBufferParameteriv) ARM32_LOAD(MapBufferRange) ARM32_LOAD(UnmapBuffer)
        ARM32_LOAD(MapBufferRangeEXT) ARM32_LOAD(UnmapBufferOES) ARM32_LOAD(GetTexLevelParameteriv)
#undef ARM32_LOAD
        // The phone's own, from its EGL library: the bridge's eglGetCurrentContext answers with the guest's handles.
        void* egl = dlopen(kHostEgl, RTLD_NOW | RTLD_LOCAL);
        g.GetCurrentContext = egl ? reinterpret_cast<EGLContext (*)()>(dlsym(egl, "eglGetCurrentContext")) : nullptr;
        return g;
    }();
    return g;
}

// The GL errors of checks the driver never sees, raised by a call of the driver's own that fails in the same way and so
// changes nothing: a line width of 0, and an image whose format is not its internal format (which OpenGL ES 1 and 2
// refuse as such, and OpenGL ES 3 as a pair its table of formats does not have).
void invalid_value(const Fns& g) { g.LineWidth(0.0f); }
void invalid_operation(const Fns& g) { g.TexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, 1, 1, 0, GL_RGB, GL_UNSIGNED_BYTE, nullptr); }

// ---- what each context has

// A format's bit in a set of formats.
constexpr std::uint32_t bit(TexFormat f) { return 1u << static_cast<unsigned>(f); }
// The formats of each family, as their extensions name them together.
constexpr std::uint32_t kPvrtcAll = bit(TexFormat::kPvrtc4Rgb) | bit(TexFormat::kPvrtc2Rgb) | bit(TexFormat::kPvrtc4Rgba) | bit(TexFormat::kPvrtc2Rgba);
constexpr std::uint32_t kAtcAll = bit(TexFormat::kAtcRgb) | bit(TexFormat::kAtcExplicit) | bit(TexFormat::kAtcInterpolated);
constexpr std::uint32_t kDxt1 = bit(TexFormat::kDxt1Rgb) | bit(TexFormat::kDxt1Rgba);
constexpr std::uint32_t kS3tcAll = kDxt1 | bit(TexFormat::kDxt3) | bit(TexFormat::kDxt5);

// What is known of a context, read on its first texture of these formats.
struct Context {
    // Its handle, and its GL_VERSION when this was read: a context Java made at the address of one gone, which the bridge
    // did not see made, is told apart by it where the two have different versions.
    EGLContext self = EGL_NO_CONTEXT;
    std::string version;
    // OpenGL ES major.minor.
    int major = 0, minor = 0;
    // The formats the GPU takes, and those already logged as decoded here.
    std::uint32_t takes = 0, logged = 0;
    // Whether the unpack state has a row length, rows and pixels skipped (OpenGL ES 3, or GL_EXT_unpack_subimage), and an
    // unpack buffer (OpenGL ES 3, or GL_NV_pixel_buffer_object).
    bool row_length = false, unpack_buffer = false;
    // The largest width or height, and depth or count of layers, a texture may have: no larger image is decoded.
    GLint max_size = 0, max_depth = 0;
    bool read = false;
};

std::mutex g_lock;
// By context, under g_lock. Node-based: an entry stays where it is while the map grows.
std::unordered_map<EGLContext, Context> g_contexts;

// Whether `name` is a whole word of the extension list `all`.
bool has(const char* all, const char* name) {
    const std::size_t length = std::strlen(name);
    for (const char* at = all; at && (at = std::strstr(at, name)); at += length) {
        // A whole word: one name may start another.
        if ((at == all || at[-1] == ' ') && (at[length] == ' ' || !at[length])) return true;
    }
    return false;
}

// Reads what the current context has into c.
void read_context(const Fns& g, Context& c, EGLContext self, const char* text) {
    c = Context{};
    c.self = self;
    c.version = text;
    c.read = true;
    // "OpenGL ES 3.2 ..." or, naming its profile, "OpenGL ES-CM 1.1 ...": the first number after the name.
    const char* at = std::strstr(text, "OpenGL ES");
    for (at = at ? at + 9 : text; *at && (*at < '0' || *at > '9'); ++at) {}
    // A text without one is taken for OpenGL ES 2, the version every phone the runtime runs on has.
    if (std::sscanf(at, "%d.%d", &c.major, &c.minor) != 2) c.major = 2, c.minor = 0;
    // The formats the GPU lists as its compressed ones.
    GLint count = 0;
    g.GetIntegerv(GL_NUM_COMPRESSED_TEXTURE_FORMATS, &count);
    std::vector<GLint> listed(static_cast<std::size_t>(std::max(count, 0)));
    if (!listed.empty()) g.GetIntegerv(GL_COMPRESSED_TEXTURE_FORMATS, listed.data());
    for (GLint v : listed) {
        if (const TexFormat f = tex_format(static_cast<std::uint32_t>(v)); f != TexFormat::kNone) c.takes |= bit(f);
    }
    // And those its extensions name, which some drivers leave out of that list.
    const char* ext = reinterpret_cast<const char*>(g.GetString(GL_EXTENSIONS));
    if (has(ext, "GL_IMG_texture_compression_pvrtc")) c.takes |= kPvrtcAll;
    // Qualcomm's older name for ATC has the same three formats.
    if (has(ext, "GL_AMD_compressed_ATC_texture") || has(ext, "GL_ATI_texture_compression_atitc")) c.takes |= kAtcAll;
    if (has(ext, "GL_EXT_texture_compression_s3tc") || has(ext, "GL_NV_texture_compression_s3tc")) c.takes |= kS3tcAll;
    // ANGLE names each S3TC format on its own.
    if (has(ext, "GL_EXT_texture_compression_dxt1")) c.takes |= kDxt1;
    if (has(ext, "GL_ANGLE_texture_compression_dxt3")) c.takes |= bit(TexFormat::kDxt3);
    if (has(ext, "GL_ANGLE_texture_compression_dxt5")) c.takes |= bit(TexFormat::kDxt5);
    c.row_length = c.major >= 3 || has(ext, "GL_EXT_unpack_subimage");
    c.unpack_buffer = c.major >= 3 || has(ext, "GL_NV_pixel_buffer_object");
    g.GetIntegerv(GL_MAX_TEXTURE_SIZE, &c.max_size);
    if (c.major >= 3) {
        GLint three_d = 0, layers = 0;
        g.GetIntegerv(GL_MAX_3D_TEXTURE_SIZE, &three_d);
        g.GetIntegerv(GL_MAX_ARRAY_TEXTURE_LAYERS, &layers);
        c.max_depth = std::max(three_d, layers);
    } else if (has(ext, "GL_OES_texture_3D")) {
        g.GetIntegerv(GL_MAX_3D_TEXTURE_SIZE_OES, &c.max_depth);
    }
    // A driver that does not say: the largest any phone has, which still bounds the memory a decode takes.
    if (c.max_size <= 0) c.max_size = 16384;
    if (c.max_depth <= 0) c.max_depth = 2048;
}

// What is known of the current context, read on its first use.
Context current(const Fns& g) {
    const EGLContext self = g.GetCurrentContext ? g.GetCurrentContext() : EGL_NO_CONTEXT;
    const auto* version = reinterpret_cast<const char*>(g.GetString(GL_VERSION));
    const char* text = version ? version : "";
    std::lock_guard<std::mutex> l(g_lock);
    Context& c = g_contexts[self];
    if (!c.read || c.version != text) read_context(g, c, self, text);
    // A copy: the decode that follows needs no lock.
    return c;
}

// The test aid texdecode: `all` decodes the formats the GPU takes too (to compare the two pictures), `off` decodes none.
enum class Mode { kAuto, kAll, kOff };
Mode mode() {
    // Read once: properties are set before the app starts.
    static const Mode m = [] {
        const std::string v = setting("texdecode");
        return v == "all" ? Mode::kAll : v == "off" ? Mode::kOff : Mode::kAuto;
    }();
    return m;
}

// Whether format f is decoded in context c.
bool decoded(const Context& c, TexFormat f) { return mode() == Mode::kAll || !(c.takes & bit(f)); }

// The session log's line for the first texture of format f decoded in context c, with how long it took.
void tell(const Context& c, TexFormat f, GLsizei w, GLsizei h, double ms) {
    {
        std::lock_guard<std::mutex> l(g_lock);
        const auto at = g_contexts.find(c.self);
        // Once per format and context: the bit is kept in the context's own entry, not the copy.
        if (at == g_contexts.end() || (at->second.logged & bit(f))) return;
        at->second.logged |= bit(f);
    }
    if (c.takes & bit(f)) {
        log("arm32: gl: decoded %s textures to 8-bit RGBA, though the GPU takes them (texdecode=all); the first, %d x %d, in %.1f ms",
            tex_name(f), w, h, ms);
    } else {
        log("arm32: gl: decoded %s textures the GPU does not take to 8-bit RGBA; the first, %d x %d, in %.1f ms", tex_name(f), w, h, ms);
    }
}

// ---- reading and writing

// The app's unpack state, set aside around the runtime's upload of tightly packed RGBA rows from its own memory and put
// back after: an alignment above 4 (rows of four-byte pixels fit any up to that), rows and pixels to skip, a row length
// or image height of the app's, and an unpack buffer bound, from which the upload would read instead. Each is a question
// to the driver, which on some (an emulator's, a Chromebook's) goes to another process: only those that can matter are asked.
class PlainUnpack {
  public:
    // three_d: the upload is of a 3D image, which the image height and images to skip apply to (a 2D one ignores them).
    // buffer: the unpack buffer bound, as Source found it, or -1 where it was not asked yet.
    PlainUnpack(const Fns& g, const Context& c, bool three_d, GLint buffer = -1) : g_(g) {
        g.GetIntegerv(GL_UNPACK_ALIGNMENT, &alignment_);
        if (alignment_ > 4) g.PixelStorei(GL_UNPACK_ALIGNMENT, 4);
        // The first three where the context has them, the other two in OpenGL ES 3 alone, and for a 3D image.
        const int count = c.major >= 3 ? (three_d ? 5 : 3) : c.row_length ? 3 : 0;
        for (int i = 0; i < count; ++i) {
            g.GetIntegerv(kNames[i], &values_[i]);
            if (values_[i]) g.PixelStorei(kNames[i], 0);
        }
        if (c.unpack_buffer) {
            // Asked only where Source did not already.
            if (buffer < 0) g.GetIntegerv(GL_PIXEL_UNPACK_BUFFER_BINDING, &buffer);
            buffer_ = buffer;
            if (buffer_) g.BindBuffer(GL_PIXEL_UNPACK_BUFFER, 0);
        }
    }
    ~PlainUnpack() {
        // Only what was changed: a call fewer for each value the app had left as it starts.
        if (alignment_ > 4) g_.PixelStorei(GL_UNPACK_ALIGNMENT, alignment_);
        for (int i = 0; i < 5; ++i) {
            if (values_[i]) g_.PixelStorei(kNames[i], values_[i]);
        }
        if (buffer_) g_.BindBuffer(GL_PIXEL_UNPACK_BUFFER, static_cast<GLuint>(buffer_));
    }
    PlainUnpack(const PlainUnpack&) = delete;
    PlainUnpack& operator=(const PlainUnpack&) = delete;

  private:
    static constexpr GLenum kNames[5] = {GL_UNPACK_ROW_LENGTH, GL_UNPACK_SKIP_ROWS, GL_UNPACK_SKIP_PIXELS, GL_UNPACK_IMAGE_HEIGHT,
                                         GL_UNPACK_SKIP_IMAGES};
    const Fns& g_;
    GLint alignment_ = 4, values_[5] = {}, buffer_ = 0;
};

// The compressed bytes of an upload: at `data` in the app's memory, or, with an unpack buffer bound, at that offset in the
// buffer, mapped for reading while they are decoded.
class Source {
  public:
    // False, with the driver's error raised, where the bytes cannot be read: they run past the buffer's end, or the
    // buffer is mapped already.
    bool open(const Fns& g, const Context& c, const void* data, std::int64_t size) {
        GLint& buffer = buffer_;
        if (c.unpack_buffer) g.GetIntegerv(GL_PIXEL_UNPACK_BUFFER_BINDING, &buffer);
        if (!buffer) {
            // A guest pointer, which the bridge made a host one, far above the small numbers it lets through as offsets
            // (gl_ptr). Null, or such a number with no buffer to be an offset in, points at nothing: the level is only set
            // aside, where the driver would have read whatever is at that address.
            if (reinterpret_cast<std::uintptr_t>(data) >= kLowestGuestPointer) bytes_ = static_cast<const std::uint8_t*>(data);
            return true;
        }
        // The offset as the app gave it: one as large as a guest pointer was turned into one by the bridge.
        std::uintptr_t offset = reinterpret_cast<std::uintptr_t>(data);
        if (offset >= kLowestGuestPointer) offset = guest_addr(data);
        GLint length = 0, mapped = 0;
        g.GetBufferParameteriv(GL_PIXEL_UNPACK_BUFFER, GL_BUFFER_SIZE, &length);
        // OpenGL ES 2 has no such question; mapping the buffer fails instead.
        if (c.major >= 3) g.GetBufferParameteriv(GL_PIXEL_UNPACK_BUFFER, GL_BUFFER_MAPPED, &mapped);
        // As OpenGL ES 3 says of an upload from a buffer, and before a byte is read.
        if (mapped || offset + static_cast<std::uint64_t>(size) > static_cast<std::uint64_t>(std::max(length, 0))) {
            invalid_operation(g);
            return false;
        }
        // Nothing to read for an image without pixels, and a map of none is an error.
        if (size == 0) return true;
        auto* map = c.major >= 3 ? g.MapBufferRange : g.MapBufferRangeEXT;
        unmap_ = c.major >= 3 ? g.UnmapBuffer : g.UnmapBufferOES;
        if (!map || !unmap_) {
            invalid_operation(g);
            return false;
        }
        void* at = map(GL_PIXEL_UNPACK_BUFFER, static_cast<GLintptr>(offset), static_cast<GLsizeiptr>(size), GL_MAP_READ_BIT);
        // The driver raised its own error.
        if (!at) return false;
        bytes_ = static_cast<const std::uint8_t*>(at);
        mapped_ = true;
        return true;
    }
    const std::uint8_t* bytes() const { return bytes_; }
    // The unpack buffer bound as open found it (0 for none), for PlainUnpack not to ask again.
    GLint buffer() const { return buffer_; }
    // The buffer unmapped, before an upload that unbinds it for a moment.
    void close() {
        if (mapped_) unmap_(GL_PIXEL_UNPACK_BUFFER);
        mapped_ = false;
        bytes_ = nullptr;
    }
    ~Source() { close(); }

  private:
    const std::uint8_t* bytes_ = nullptr;
    GLint buffer_ = 0;
    GLboolean (*unmap_)(GLenum) = nullptr;
    bool mapped_ = false;
};

// Threads a big texture is decoded on: four at the most, the phone's other cores being the app's.
unsigned decode_threads() {
    static const unsigned n = std::clamp(std::thread::hardware_concurrency(), 1u, 4u);
    return n;
}

// The pixels of `depth` images of w x h in format f, one after another at `src`; null with no bytes to decode, or no
// memory for the pixels (logged once).
std::unique_ptr<std::uint8_t[]> decode_all(TexFormat f, const std::uint8_t* src, std::uint32_t w, std::uint32_t h, std::uint32_t depth) {
    const std::uint64_t pixels = static_cast<std::uint64_t>(w) * h;
    if (!src || !pixels || !depth) return nullptr;
    std::unique_ptr<std::uint8_t[]> out(new (std::nothrow) std::uint8_t[pixels * depth * 4]);
    if (!out) {
        static std::atomic<bool> told{false};
        if (!told.exchange(true)) log("arm32: gl: no memory to decode a %s texture of %u x %u x %u", tex_name(f), w, h, depth);
        return nullptr;
    }
    const auto slice = static_cast<std::size_t>(tex_image_size(f, w, h));
    for (std::uint32_t z = 0; z < depth; ++z) tex_decode_image(f, src + z * slice, w, h, out.get() + z * pixels * 4, decode_threads());
    return out;
}

// Milliseconds since `t0`.
double since(std::chrono::steady_clock::time_point t0) {
    return std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t0).count();
}

// Whether a sub-image of format f may go at (x, y) with size w x h in that level, as the formats' extensions say. The
// level's size is asked of the driver where it can tell (OpenGL ES 3.1 and later); elsewhere the region is taken as
// fitting, and the driver still refuses one past the level's edge.
bool sub_fits(const Fns& g, const Context& c, TexFormat f, GLenum target, GLint level, GLint x, GLint y, GLsizei w, GLsizei h) {
    GLint lw = -1, lh = -1;
    if ((c.major > 3 || (c.major == 3 && c.minor >= 1)) && g.GetTexLevelParameteriv) {
        g.GetTexLevelParameteriv(target, level, GL_TEXTURE_WIDTH, &lw);
        g.GetTexLevelParameteriv(target, level, GL_TEXTURE_HEIGHT, &lh);
    }
    if (tex_pvrtc(f)) {
        // A whole level from its corner: the IMG extension allows nothing less.
        if (x != 0 || y != 0) return false;
        return lw >= 0 ? w == lw && h == lh : tex_size_allowed(f, w, h);
    }
    // S3TC, and ATC as S3TC: its extension refuses sub-images, which would leave a texture set aside by glTexStorage with
    // no way to be filled. Whole blocks, but for those at the level's right and bottom edges.
    if (x % 4 || y % 4) return false;
    return lw < 0 || ((w % 4 == 0 || x + w == lw) && (h % 4 == 0 || y + h == lh));
}

// The internal format a glTexStorage call hands the driver: 8-bit RGBA for a format decoded here, which the decoded images
// then fill, so that GL_TEXTURE_IMMUTABLE_FORMAT is set as the app expects; 0 where the call is refused here, with the
// error raised. In 3D (target_3d not 0) S3TC goes in 2D arrays alone, and PVRTC in nothing (the driver says so).
GLenum storage_format(GLenum internalformat, GLsizei w, GLsizei h, GLenum target_3d) {
    const TexFormat f = tex_format(internalformat);
    if (f == TexFormat::kNone || mode() == Mode::kOff || (target_3d && tex_pvrtc(f))) return internalformat;
    const Fns& g = fns();
    const Context c = current(g);
    if (!decoded(c, f)) return internalformat;
    if (tex_s3tc(f) && target_3d == GL_TEXTURE_3D) {
        invalid_operation(g);
        return 0;
    }
    // PVRTC's powers of two; a negative size is the driver's to refuse.
    if (w >= 0 && h >= 0 && !tex_size_allowed(f, w, h)) {
        invalid_value(g);
        return 0;
    }
    return GL_RGBA8;
}

// A whole 2D or 3D image (depth 1 for 2D, three_d for a 3D call) of a format decoded here: checked, decoded and handed to
// the driver.
template <class Put, class Refuse>
void put_image(const Fns& g, const Context& c, bool three_d, TexFormat f, GLsizei w, GLsizei h, GLsizei depth, GLint level, GLint border,
               GLsizei imageSize, const void* data, Put put, Refuse refuse) {
    // A border, which the S3TC extension refuses as an operation (OpenGL ES itself as a value, below).
    if (border != 0 && tex_s3tc(f)) return invalid_operation(g);
    // What no image may be: a negative size or level, a border, or larger than the GPU takes. The driver says so for an
    // RGBA image of the same, which it refuses as it would this one, before a byte is read.
    if (w < 0 || h < 0 || depth < 0 || level < 0 || border != 0 || w > c.max_size || h > c.max_size || depth > c.max_depth) {
        PlainUnpack plain(g, c, three_d);
        return refuse();
    }
    // PVRTC's powers of two (the IMG extension, OpenGL ES 2 and later; OpenGL ES 1 asks it of every texture).
    if (!tex_size_allowed(f, w, h)) return invalid_value(g);
    // The bytes the format has for that size, which are all that is read.
    if (imageSize != tex_image_size(f, w, h) * depth) return invalid_value(g);
    Source source;
    if (!source.open(g, c, data, imageSize)) return;
    const auto t0 = std::chrono::steady_clock::now();
    const auto pixels = decode_all(f, source.bytes(), static_cast<std::uint32_t>(w), static_cast<std::uint32_t>(h), static_cast<std::uint32_t>(depth));
    const double ms = since(t0);
    source.close();
    {
        PlainUnpack plain(g, c, three_d, source.buffer());
        // Null where there were no bytes: the level is set aside, as the app's call would have.
        put(pixels.get());
    }
    if (pixels) tell(c, f, w, h, ms);
}

// A sub-image (depth 1 for 2D, three_d for a 3D call) of a format decoded here: checked, its blocks decoded and handed to
// the driver.
template <class Put>
void put_sub_image(const Fns& g, const Context& c, bool three_d, TexFormat f, GLenum target, GLint level, GLint x, GLint y, GLint z, GLsizei w,
                   GLsizei h, GLsizei depth, GLsizei imageSize, const void* data, Put put) {
    // A negative place or size, or one larger than any level: no region of a texture.
    if (x < 0 || y < 0 || z < 0 || w < 0 || h < 0 || depth < 0 || level < 0 || w > c.max_size || h > c.max_size || depth > c.max_depth) {
        return invalid_value(g);
    }
    if (!sub_fits(g, c, f, target, level, x, y, w, h)) return invalid_operation(g);
    if (imageSize != tex_image_size(f, w, h) * depth) return invalid_value(g);
    Source source;
    if (!source.open(g, c, data, imageSize)) return;
    const auto t0 = std::chrono::steady_clock::now();
    const auto pixels = decode_all(f, source.bytes(), static_cast<std::uint32_t>(w), static_cast<std::uint32_t>(h), static_cast<std::uint32_t>(depth));
    const double ms = since(t0);
    source.close();
    // No bytes, no change: the driver would have read the region from nowhere.
    if (!pixels) return;
    {
        PlainUnpack plain(g, c, three_d, source.buffer());
        put(pixels.get());
    }
    tell(c, f, w, h, ms);
}

}  // namespace

void textures_context_created(EGLContext c) {
    std::lock_guard<std::mutex> l(g_lock);
    g_contexts.erase(c);
}

// ---- the calls (tools/gen_gl.py, TEXTURES)

void tex_glCompressedTexImage2D(void (*fn)(GLenum, GLint, GLenum, GLsizei, GLsizei, GLint, GLsizei, const void*), GLenum target,
                                GLint level, GLenum internalformat, GLsizei width, GLsizei height, GLint border, GLsizei imageSize,
                                const void* data) {
    const TexFormat f = tex_format(internalformat);
    // Every other format as the app sent it, at the cost of a switch, and these too where the GPU takes them.
    if (f == TexFormat::kNone || mode() == Mode::kOff) return fn(target, level, internalformat, width, height, border, imageSize, data);
    const Fns& g = fns();
    const Context c = current(g);
    if (!decoded(c, f)) return fn(target, level, internalformat, width, height, border, imageSize, data);
    put_image(g, c, false, f, width, height, 1, level, border, imageSize, data,
              [&](const std::uint8_t* pixels) { g.TexImage2D(target, level, GL_RGBA, width, height, 0, GL_RGBA, GL_UNSIGNED_BYTE, pixels); },
              [&] { g.TexImage2D(target, level, GL_RGBA, width, height, border, GL_RGBA, GL_UNSIGNED_BYTE, nullptr); });
}

void tex_glCompressedTexSubImage2D(void (*fn)(GLenum, GLint, GLint, GLint, GLsizei, GLsizei, GLenum, GLsizei, const void*), GLenum target,
                                   GLint level, GLint xoffset, GLint yoffset, GLsizei width, GLsizei height, GLenum format,
                                   GLsizei imageSize, const void* data) {
    const TexFormat f = tex_format(format);
    if (f == TexFormat::kNone || mode() == Mode::kOff) return fn(target, level, xoffset, yoffset, width, height, format, imageSize, data);
    const Fns& g = fns();
    const Context c = current(g);
    if (!decoded(c, f)) return fn(target, level, xoffset, yoffset, width, height, format, imageSize, data);
    put_sub_image(g, c, false, f, target, level, xoffset, yoffset, 0, width, height, 1, imageSize, data, [&](const std::uint8_t* pixels) {
        g.TexSubImage2D(target, level, xoffset, yoffset, width, height, GL_RGBA, GL_UNSIGNED_BYTE, pixels);
    });
}

namespace {

// The 3D calls of OpenGL ES 3 and of GL_OES_texture_3D, alike but for the driver's functions they end in: S3TC goes in 2D
// array textures alone, ATC in those and 3D textures, PVRTC in neither (the driver says so).
void image_3d(void (*fn)(GLenum, GLint, GLenum, GLsizei, GLsizei, GLsizei, GLint, GLsizei, const void*), bool oes, GLenum target,
              GLint level, GLenum internalformat, GLsizei width, GLsizei height, GLsizei depth, GLint border, GLsizei imageSize,
              const void* data) {
    const TexFormat f = tex_format(internalformat);
    if (f == TexFormat::kNone || mode() == Mode::kOff || tex_pvrtc(f)) {
        return fn(target, level, internalformat, width, height, depth, border, imageSize, data);
    }
    const Fns& g = fns();
    const Context c = current(g);
    // The driver's 3D image of the same kind (the two differ in the type of their internal format alone), with a border.
    const auto image = [&](GLint edge, const std::uint8_t* pixels) {
        if (oes) g.TexImage3DOES(target, level, GL_RGBA, width, height, depth, edge, GL_RGBA, GL_UNSIGNED_BYTE, pixels);
        else g.TexImage3D(target, level, GL_RGBA, width, height, depth, edge, GL_RGBA, GL_UNSIGNED_BYTE, pixels);
    };
    const bool there = oes ? g.TexImage3DOES != nullptr : g.TexImage3D != nullptr;
    if (!decoded(c, f) || !there) return fn(target, level, internalformat, width, height, depth, border, imageSize, data);
    // As the S3TC extension has it for OpenGL ES 3: a 3D texture is no place for these formats. A cube map array, which came
    // after the extension, is taken, as glTexStorage3D takes one, and as a driver with S3TC and cube map arrays does.
    if (tex_s3tc(f) && target == GL_TEXTURE_3D) return invalid_operation(g);
    put_image(g, c, true, f, width, height, depth, level, border, imageSize, data, [&](const std::uint8_t* pixels) { image(0, pixels); },
              [&] { image(border, nullptr); });
}

void sub_image_3d(void (*fn)(GLenum, GLint, GLint, GLint, GLint, GLsizei, GLsizei, GLsizei, GLenum, GLsizei, const void*), bool oes,
                  GLenum target, GLint level, GLint xoffset, GLint yoffset, GLint zoffset, GLsizei width, GLsizei height, GLsizei depth,
                  GLenum format, GLsizei imageSize, const void* data) {
    const TexFormat f = tex_format(format);
    if (f == TexFormat::kNone || mode() == Mode::kOff || tex_pvrtc(f)) {
        return fn(target, level, xoffset, yoffset, zoffset, width, height, depth, format, imageSize, data);
    }
    const Fns& g = fns();
    const Context c = current(g);
    auto* sub = oes ? g.TexSubImage3DOES : g.TexSubImage3D;
    if (!decoded(c, f) || !sub) return fn(target, level, xoffset, yoffset, zoffset, width, height, depth, format, imageSize, data);
    put_sub_image(g, c, true, f, target, level, xoffset, yoffset, zoffset, width, height, depth, imageSize, data, [&](const std::uint8_t* pixels) {
        sub(target, level, xoffset, yoffset, zoffset, width, height, depth, GL_RGBA, GL_UNSIGNED_BYTE, pixels);
    });
}

}  // namespace

void tex_glCompressedTexImage3D(void (*fn)(GLenum, GLint, GLenum, GLsizei, GLsizei, GLsizei, GLint, GLsizei, const void*), GLenum target,
                                GLint level, GLenum internalformat, GLsizei width, GLsizei height, GLsizei depth, GLint border,
                                GLsizei imageSize, const void* data) {
    image_3d(fn, false, target, level, internalformat, width, height, depth, border, imageSize, data);
}

void tex_glCompressedTexImage3DOES(void (*fn)(GLenum, GLint, GLenum, GLsizei, GLsizei, GLsizei, GLint, GLsizei, const void*), GLenum target,
                                   GLint level, GLenum internalformat, GLsizei width, GLsizei height, GLsizei depth, GLint border,
                                   GLsizei imageSize, const void* data) {
    image_3d(fn, true, target, level, internalformat, width, height, depth, border, imageSize, data);
}

void tex_glCompressedTexSubImage3D(void (*fn)(GLenum, GLint, GLint, GLint, GLint, GLsizei, GLsizei, GLsizei, GLenum, GLsizei, const void*),
                                   GLenum target, GLint level, GLint xoffset, GLint yoffset, GLint zoffset, GLsizei width, GLsizei height,
                                   GLsizei depth, GLenum format, GLsizei imageSize, const void* data) {
    sub_image_3d(fn, false, target, level, xoffset, yoffset, zoffset, width, height, depth, format, imageSize, data);
}

void tex_glCompressedTexSubImage3DOES(void (*fn)(GLenum, GLint, GLint, GLint, GLint, GLsizei, GLsizei, GLsizei, GLenum, GLsizei, const void*),
                                      GLenum target, GLint level, GLint xoffset, GLint yoffset, GLint zoffset, GLsizei width,
                                      GLsizei height, GLsizei depth, GLenum format, GLsizei imageSize, const void* data) {
    sub_image_3d(fn, true, target, level, xoffset, yoffset, zoffset, width, height, depth, format, imageSize, data);
}

// glTexStorage and its extension's spellings, with or without the texture named: the format changed, if at all, and on.
void tex_glTexStorage2D(void (*fn)(GLenum, GLsizei, GLenum, GLsizei, GLsizei), GLenum target, GLsizei levels, GLenum internalformat,
                        GLsizei width, GLsizei height) {
    if (const GLenum used = storage_format(internalformat, width, height, 0)) fn(target, levels, used, width, height);
}

void tex_glTexStorage2DEXT(void (*fn)(GLenum, GLsizei, GLenum, GLsizei, GLsizei), GLenum target, GLsizei levels, GLenum internalformat,
                           GLsizei width, GLsizei height) {
    if (const GLenum used = storage_format(internalformat, width, height, 0)) fn(target, levels, used, width, height);
}

void tex_glTextureStorage2DEXT(void (*fn)(GLuint, GLenum, GLsizei, GLenum, GLsizei, GLsizei), GLuint texture, GLenum target, GLsizei levels,
                               GLenum internalformat, GLsizei width, GLsizei height) {
    if (const GLenum used = storage_format(internalformat, width, height, 0)) fn(texture, target, levels, used, width, height);
}

void tex_glTexStorage3D(void (*fn)(GLenum, GLsizei, GLenum, GLsizei, GLsizei, GLsizei), GLenum target, GLsizei levels, GLenum internalformat,
                        GLsizei width, GLsizei height, GLsizei depth) {
    if (const GLenum used = storage_format(internalformat, width, height, target)) fn(target, levels, used, width, height, depth);
}

void tex_glTexStorage3DEXT(void (*fn)(GLenum, GLsizei, GLenum, GLsizei, GLsizei, GLsizei), GLenum target, GLsizei levels,
                           GLenum internalformat, GLsizei width, GLsizei height, GLsizei depth) {
    if (const GLenum used = storage_format(internalformat, width, height, target)) fn(target, levels, used, width, height, depth);
}

void tex_glTextureStorage3DEXT(void (*fn)(GLuint, GLenum, GLsizei, GLenum, GLsizei, GLsizei, GLsizei), GLuint texture, GLenum target,
                               GLsizei levels, GLenum internalformat, GLsizei width, GLsizei height, GLsizei depth) {
    if (const GLenum used = storage_format(internalformat, width, height, target)) fn(texture, target, levels, used, width, height, depth);
}

}  // namespace arm32
