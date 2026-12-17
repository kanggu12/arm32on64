// The passes from the runtime's buffer to the window (passes.h).
#include "passes.h"

#include "host.h"
#include "nis_filters.h"
#include "pass_shaders.h"
#include "smaa_area.h"

#include <GLES2/gl2ext.h>
#include <atomic>
#include <string>
#include <utility>

namespace arm32 {

namespace {

// What is known of each pass before its program is built, in the order of PassKind.
struct PassSource {
    const char* name;
    const char* body;
    bool later;  // only in the language of OpenGL ES 3
};
constexpr PassSource kSources[] = {
    {"copying", kCopy, false},           {"reducing", kReduce, false},          {"FSR", kEasu, false},
    {"sharpening", kRcas, false},        {"FXAA", kFxaa, false},                {"SMAA edge", kSmaaEdges, true},
    {"SMAA weight", kSmaaWeights, true}, {"SMAA", kSmaaBlend, true},            {"brightness", kNisLight, true},
    {"direction", kNisEdges, true},      {"Image Scaling", kNis, true},
};
static_assert(std::size(kSources) == static_cast<std::size_t>(PassKind::kCount));

// Says once in the process what the frames go without.
void say_once(std::atomic<bool>& said, const char* text, int major) {
    if (!said.exchange(true)) log("arm32: picture: %s in this OpenGL ES %d context", text, major);
}

// A pass's program, built the first time and left in use; null when it does not build.
PassProgram* use(const GlHost& g, const GlContext& c, Passes& passes, GlState& now, PassKind kind, const PictureTint* tint = nullptr) {
    PassProgram& p = passes.programs[static_cast<int>(kind)][tint ? 1 : 0];
    if (p.failed) return nullptr;
    GlState to = now;
    if (!p.program) {
        const PassSource& source = kSources[static_cast<int>(kind)];
        const bool newer = c.major >= 3;
        const std::string text = std::string(newer ? kHead3 : kHead) + kSource + (tint ? kPutTinted : kPut) + source.body;
        if (newer || !source.later) p.program = gl_build_program(g, newer ? kVertex3 : kVertex, text.c_str(), {"a_pos"});
        if (!p.program) {
            p.failed = true;
            log("arm32: picture: the %s pass does not build in this OpenGL ES %d context", source.name, c.major);
            return nullptr;
        }
        p.from = g.GetUniformLocation(p.program, "u_from");
        p.size = g.GetUniformLocation(p.program, "u_size");
        p.area = g.GetUniformLocation(p.program, "u_area");
        p.sharp = g.GetUniformLocation(p.program, "u_sharp");
        p.tint = g.GetUniformLocation(p.program, "u_tint");
        to.program = p.program;
        gl_state_change(g, c, now, to);
        // What it reads is on the runtime's texture units, from the first on.
        GLint unit = static_cast<GLint>(c.first_unit - GL_TEXTURE0);
        for (const char* name : {"u_source", "u_second", "u_third", "u_fourth"}) g.Uniform1i(g.GetUniformLocation(p.program, name), unit++);
        // The colours' change is the same for every frame.
        if (tint) g.Uniform4fv(p.tint, 3, tint->rows[0]);
    } else {
        to.program = p.program;
        gl_state_change(g, c, now, to);
    }
    return &p;
}

// Says which part of a source of that size to draw.
void set_source(const GlHost& g, const PassProgram& p, int w, int h, double x = 0, double y = 0, double across = 1, double down = 1) {
    g.Uniform4f(p.from, static_cast<float>(x), static_cast<float>(y), static_cast<float>(across), static_cast<float>(down));
    g.Uniform4f(p.size, static_cast<float>(w), static_cast<float>(h), 1 / static_cast<float>(w), 1 / static_cast<float>(h));
}

// Draws with the program in use over `to` of the framebuffer, reading `sources`.
void draw(const GlHost& g, const GlContext& c, const Passes& p, GlState& now, std::initializer_list<GLuint> sources, GLuint framebuffer,
          const FrameBox& to, bool encoded) {
    GlState s = gl_state_plain(now, to.w, to.h);
    s.framebuffer = framebuffer;
    s.viewport[0] = to.x;
    s.viewport[1] = to.y;
    s.srgb_write = !encoded;
    s.vao = p.vao;
    int unit = 0;
    for (GLuint source : sources) {
        s.texture[unit] = source;
        s.sampler[unit++] = 0;
    }
    gl_state_change(g, c, now, s);
    g.DrawArrays(GL_TRIANGLES, 0, 3);
}

// A texture between two passes, made or made again for that size, as the one drawn to; null where the driver has no memory
// for it, or does not draw to such a one.
const PassTexture* between(const GlHost& g, const GlContext& c, GlState& now, PassBuffers& buffers, PassStep step, int w, int h,
                           const TextureFormat& format) {
    PassTexture& t = buffers.at[static_cast<int>(step)];
    const auto drop = [&] {
        // Not while it is bound.
        if (now.framebuffer == t.framebuffer) {
            GlState to = now;
            to.framebuffer = 0;
            gl_state_change(g, c, now, to);
        }
        g.DeleteFramebuffers(1, &t.framebuffer);
        g.DeleteTextures(1, &t.texture);
        t = PassTexture{};
    };
    if (t.w != w || t.h != h) {
        if (t.texture) drop();
        t = PassTexture{};
    }
    // Not asked for again in every frame.
    if (t.failed) return nullptr;
    const GLenum target = c.major >= 3 ? GL_DRAW_FRAMEBUFFER : GL_FRAMEBUFFER;
    if (!t.texture) {
        t.texture = passes_texture(g, c, now, w, h, format, GL_LINEAR);
        t.framebuffer = gl_far_name(g.GenFramebuffers, g.DeleteFramebuffers);
        GlState to = now;
        to.framebuffer = t.framebuffer;
        gl_state_change(g, c, now, to);
        g.FramebufferTexture2D(target, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, t.texture, 0);
        const bool complete = g.CheckFramebufferStatus(target) == GL_FRAMEBUFFER_COMPLETE;
        if (!complete) {
            drop();
            t.failed = true;
            gl_clear_errors(g);
            static std::atomic<bool> said{false};
            if (!said.exchange(true)) log("arm32: picture: no memory for a texture of %d x %d: the frames go without what needs it", w, h);
        }
        t.w = w;
        t.h = h;
        return complete ? &t : nullptr;
    }
    GlState to = now;
    to.framebuffer = t.framebuffer;
    gl_state_change(g, c, now, to);
    // All of it is drawn over: a GPU that draws in tiles need not read back what was there.
    gl_discard(g, c, {GL_COLOR_ATTACHMENT0});
    return &t;
}

// A texture with the values of a table, for OpenGL ES 3: `w` x `h` texels; 0 where the driver has no memory for it.
GLuint table(const GlHost& g, const GlContext& c, GlState& now, int w, int h, const TextureFormat& format, const void* values) {
    const GLuint name = passes_texture(g, c, now, w, h, format, GL_LINEAR);
    const GlState before = now;
    GlState to = now;
    to.texture[0] = name;
    to.active_texture = c.first_unit;
    gl_state_change(g, c, now, to);
    // How the app last had pixels read for its own textures, which would hold for these.
    constexpr GLenum kUnpack[] = {GL_UNPACK_ALIGNMENT, GL_UNPACK_ROW_LENGTH, GL_UNPACK_SKIP_ROWS, GL_UNPACK_SKIP_PIXELS};
    GLint was[std::size(kUnpack)] = {}, buffer = 0;
    for (std::size_t i = 0; i < std::size(kUnpack); ++i) {
        g.GetIntegerv(kUnpack[i], &was[i]);
        g.PixelStorei(kUnpack[i], i ? 0 : 1);
    }
    g.GetIntegerv(GL_PIXEL_UNPACK_BUFFER_BINDING, &buffer);
    if (buffer) g.BindBuffer(GL_PIXEL_UNPACK_BUFFER, 0);
    g.TexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, w, h, format.format, format.type, values);
    if (buffer) g.BindBuffer(GL_PIXEL_UNPACK_BUFFER, static_cast<GLuint>(buffer));
    for (std::size_t i = 0; i < std::size(kUnpack); ++i) g.PixelStorei(kUnpack[i], was[i]);
    gl_state_change(g, c, now, before);
    if (gl_clear_errors(g)) {
        g.DeleteTextures(1, &name);
        return 0;
    }
    return name;
}

// One frame's way through the passes.
struct Way {
    const GlHost& g;
    const GlContext& c;
    Passes& p;
    PassBuffers& buffers;
    GlState& now;
    const Picture& picture;
    const PassFrame& frame;
    int w, h;  // the window's
    GLuint from;  // where the frame is now, of its own size

    const PictureTint* tint() const { return picture.tinted() ? &picture.tint : nullptr; }
    FrameBox window() const { return {0, 0, w, h}; }
    FrameBox own() const { return {0, 0, frame.scale.w, frame.scale.h}; }

    // Smooths the edges, into the window when `last`; false where that cannot be, with the frame as it was.
    bool smooth(bool last) {
        static std::atomic<bool> said{false};
        const PassTexture* const out = last ? nullptr : between(g, c, now, buffers, PassStep::kSmoothed, frame.scale.w, frame.scale.h, frame.between);
        if (!last && !out) return false;
        bool smaa = picture.antialias == Antialias::kSmaa;
        if (smaa && !edge_weights(last)) {
            smaa = false;
            say_once(said, "FXAA in place of SMAA", c.major);
        }
        const PassProgram* program = use(g, c, p, now, smaa ? PassKind::kSmaaBlend : PassKind::kFxaa, last ? tint() : nullptr);
        if (!program) return false;
        set_source(g, *program, frame.scale.w, frame.scale.h);
        const GLuint into = last ? 0 : out->framebuffer;
        if (smaa) draw(g, c, p, now, {from, buffers.at[static_cast<int>(PassStep::kWeights)].texture}, into, own(), frame.encoded);
        else draw(g, c, p, now, {from}, into, own(), frame.encoded);
        if (!last) from = out->texture;
        return true;
    }

    // SMAA's first two passes, which find the edges and how much of its neighbours each pixel takes; false where the context
    // cannot have them, or the third.
    bool edge_weights(bool last) {
        if (c.major < 3 || !use(g, c, p, now, PassKind::kSmaaEdges) || !use(g, c, p, now, PassKind::kSmaaWeights) ||
            !use(g, c, p, now, PassKind::kSmaaBlend, last ? tint() : nullptr)) {
            return false;
        }
        const int sw = frame.scale.w, sh = frame.scale.h;
        const PassTexture* const edges = between(g, c, now, buffers, PassStep::kEdges, sw, sh, {GL_RG8, GL_RG, GL_UNSIGNED_BYTE});
        const PassTexture* const weights = edges ? between(g, c, now, buffers, PassStep::kWeights, sw, sh, {GL_RGBA8, GL_RGBA, GL_UNSIGNED_BYTE}) : nullptr;
        if (!weights) return false;
        if (!p.areas) p.areas = table(g, c, now, kSmaaAreaSide, kSmaaAreaSide, {GL_RG8, GL_RG, GL_UNSIGNED_BYTE}, smaa_area_table().data());
        if (!p.areas) return false;
        set_source(g, *use(g, c, p, now, PassKind::kSmaaEdges), sw, sh);
        draw(g, c, p, now, {from}, edges->framebuffer, own(), frame.encoded);
        set_source(g, *use(g, c, p, now, PassKind::kSmaaWeights), sw, sh);
        draw(g, c, p, now, {edges->texture, p.areas}, weights->framebuffer, own(), frame.encoded);
        return true;
    }

    // To a larger window along the frame's edges, and sharpened; false where the context cannot do that.
    bool enlarge() {
        static std::atomic<bool> said_nis{false}, said_fsr{false};
        if (picture.upscale == Upscale::kNis) {
            if (c.major >= 3 && scale_image()) return true;
            say_once(said_nis, "FSR in place of Image Scaling", c.major);
        }
        if (super_resolution()) return true;
        say_once(said_fsr, "linear scaling in place of FSR", c.major);
        return false;
    }

    bool scale_image() {
        const PassProgram *light = use(g, c, p, now, PassKind::kNisLight), *edges = light ? use(g, c, p, now, PassKind::kNisEdges) : nullptr;
        if (!edges || !use(g, c, p, now, PassKind::kNis, tint())) return false;
        const int sw = frame.scale.w, sh = frame.scale.h;
        const PassTexture* const bright = between(g, c, now, buffers, PassStep::kLight, sw, sh, {GL_R8, GL_RED, GL_UNSIGNED_BYTE});
        const PassTexture* const ways = bright ? between(g, c, now, buffers, PassStep::kDirections, sw, sh, {GL_RGBA8, GL_RGBA, GL_UNSIGNED_BYTE}) : nullptr;
        if (!ways) return false;
        if (!p.filters) p.filters = table(g, c, now, 4, 64, {GL_RGBA16F, GL_RGBA, GL_FLOAT}, kNisFilters);
        if (!p.filters) return false;
        set_source(g, *use(g, c, p, now, PassKind::kNisLight), sw, sh);
        draw(g, c, p, now, {from}, bright->framebuffer, own(), frame.encoded);
        set_source(g, *use(g, c, p, now, PassKind::kNisEdges), sw, sh);
        draw(g, c, p, now, {bright->texture}, ways->framebuffer, own(), frame.encoded);
        const PassProgram& program = *use(g, c, p, now, PassKind::kNis, tint());
        set_source(g, program, sw, sh);
        // The sharpening's strength and limit in bright parts, and what they grow by in dark ones, from the setting as the
        // published one has it: 0 to 1, of which the upper half goes in larger steps.
        const float s = static_cast<float>(picture.sharpness) / 100 - 0.5f;
        const bool upper = s >= 0;
        const float least = std::max(0.0f, 0.4f + s * (upper ? 1.25f : 1.0f) * 1.2f), most = 1.6f + s * (upper ? 1.25f : 1.75f) * 1.8f;
        const float limit = std::max(0.1f, 0.14f + s * (upper ? 1.25f : 1.0f) * 0.32f), limit_most = 0.5f + s * (upper ? 1.25f : 1.0f) * 0.6f;
        g.Uniform4f(program.sharp, least, most - least, limit, limit_most - limit);
        draw(g, c, p, now, {from, bright->texture, ways->texture, p.filters}, 0, window(), frame.encoded);
        return true;
    }

    bool super_resolution() {
        const PassTexture* large = nullptr;
        if (picture.sharpness > 0 && use(g, c, p, now, PassKind::kRcas, tint())) large = between(g, c, now, buffers, PassStep::kEnlarged, w, h, frame.between);
        // Without a texture of the window's size it goes there at once, and unsharpened.
        const PassProgram* const enlarging = use(g, c, p, now, PassKind::kEasu, large ? nullptr : tint());
        if (!enlarging) return false;
        set_source(g, *enlarging, frame.scale.w, frame.scale.h);
        draw(g, c, p, now, {from}, large ? large->framebuffer : 0, window(), frame.encoded);
        if (!large) return true;
        const PassProgram& program = *use(g, c, p, now, PassKind::kRcas, tint());
        set_source(g, program, w, h);
        g.Uniform1f(program.sharp, static_cast<float>(picture.sharpness) / 100);
        draw(g, c, p, now, {large->texture}, 0, window(), frame.encoded);
        return true;
    }
};

// passes_resample, with a change of the colours or without.
bool resample(const GlHost& g, const GlContext& c, Passes& p, GlState& now, GLuint source, double x, double y, double w, double h,
              int source_w, int source_h, GLuint framebuffer, const FrameBox& to, bool smooth, bool encoded, const PictureTint* tint) {
    // How many source pixels one of the output's is, a side.
    const double across = w * source_w / to.w, down = h * source_h / to.h;
    const bool reduce = smooth && (across > 1 || down > 1);
    const PassProgram* program = use(g, c, p, now, reduce ? PassKind::kReduce : PassKind::kCopy, tint);
    if (!program) return false;
    set_source(g, *program, source_w, source_h, x, y, w, h);
    // A side with no more pixels than the output is mixed linearly: the area of one pixel does that.
    if (reduce) g.Uniform2f(program->area, static_cast<float>(std::max(across, 1.0)), static_cast<float>(std::max(down, 1.0)));
    draw(g, c, p, now, {source}, framebuffer, to, encoded);
    return true;
}

}  // namespace

bool passes_prepare(const GlHost& g, const GlContext& c, Passes& p, GlState& now) {
    if (p.vao) return true;
    if (!gl_has_vertex_arrays(g, c.major)) return false;
    const GlState before = now;
    const bool built = use(g, c, p, now, PassKind::kCopy) != nullptr;
    if (built) {
        // One triangle that covers all of the output, with nothing along a diagonal drawn twice.
        static const GLfloat corners[] = {0, 0, 2, 0, 0, 2};
        p.vertices = gl_far_name(g.GenBuffers, g.DeleteBuffers);
        c.major >= 3 ? g.GenVertexArrays(1, &p.vao) : g.GenVertexArraysOES(1, &p.vao);
        GlState to = now;
        to.array_buffer = p.vertices;
        to.vao = p.vao;
        gl_state_change(g, c, now, to);
        g.BufferData(GL_ARRAY_BUFFER, sizeof corners, corners, GL_STATIC_DRAW);
        g.VertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, nullptr);
        g.EnableVertexAttribArray(0);
    }
    gl_state_change(g, c, now, before);
    return built;
}

GLuint passes_texture(const GlHost& g, const GlContext& c, GlState& now, int w, int h, const TextureFormat& format, GLint filter) {
    const GLuint name = gl_far_name(g.GenTextures, g.DeleteTextures);
    const GlState before = now;
    GlState to = now;
    to.texture[0] = name;
    to.active_texture = c.first_unit;
    gl_state_change(g, c, now, to);
    for (const auto& [what, value] : {std::pair{GL_TEXTURE_MIN_FILTER, filter}, std::pair{GL_TEXTURE_MAG_FILTER, filter},
                                      std::pair{GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE}, std::pair{GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE}}) {
        g.TexParameteri(GL_TEXTURE_2D, static_cast<GLenum>(what), value);
    }
    // Read as it is stored, where that can be had and the writing can be too (gl_state.h).
    if (format.internal == GL_SRGB8_ALPHA8 && c.srgb_as_stored) g.TexParameteri(GL_TEXTURE_2D, GL_TEXTURE_SRGB_DECODE_EXT, GL_SKIP_DECODE_EXT);
    if (c.major >= 3) g.TexStorage2D(GL_TEXTURE_2D, 1, format.internal, w, h);
    else g.TexImage2D(GL_TEXTURE_2D, 0, static_cast<GLint>(format.format), w, h, 0, format.format, format.type, nullptr);
    gl_state_change(g, c, now, before);
    return name;
}

bool passes_resample(const GlHost& g, const GlContext& c, Passes& p, GlState& now, GLuint source, double x, double y, double w, double h,
                     int source_w, int source_h, GLuint framebuffer, const FrameBox& to, bool smooth, bool encoded) {
    return resample(g, c, p, now, source, x, y, w, h, source_w, source_h, framebuffer, to, smooth, encoded, nullptr);
}

void passes_to_window(const GlHost& g, const GlContext& c, Passes& p, PassBuffers& buffers, GlState& now, const Picture& picture,
                      const PassFrame& frame, int w, int h) {
    const FrameScale& scale = frame.scale;
    Way way{g, c, p, buffers, now, picture, frame, w, h, frame.texture};
    const bool same = scale.w == w && scale.h == h;
    if (picture.antialias != Antialias::kOff && way.smooth(same) && same) return;
    // Larger both ways, as it is but for a frame the window turned under.
    if (!same && w >= scale.w && h >= scale.h && picture.upscale != Upscale::kLinear && way.enlarge()) return;
    const auto last = [&](const PictureTint* tint) {
        return resample(g, c, p, now, way.from, 0, 0, 1, 1, scale.w, scale.h, 0, {0, 0, w, h}, true, frame.encoded, tint);
    };
    // Without the change of the colours rather than without the frame.
    if (!way.tint() || !last(way.tint())) last(nullptr);
}

}  // namespace arm32
