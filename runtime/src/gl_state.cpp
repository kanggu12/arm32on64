// The app's GL state, as its own calls left it (gl_state.h).
#include "gl_state.h"

#include "host.h"
#include "settings.h"

#include <algorithm>
#include <chrono>
#include <cstdio>
#include <mutex>
#include <new>
#include <unordered_map>

namespace arm32 {

bool g_gl_watch = false;
bool g_gl_watch_textures = false;

namespace {

// GL_FRAMEBUFFER_SRGB_EXT, which only a desktop header names without the extension's letters.
constexpr GLenum kSrgbWrite = GL_FRAMEBUFFER_SRGB_EXT;

std::mutex g_contexts_lock;
// Node-based: a context's record stays where it is while the map grows, for the threads that point to it. A
// destroyed context's record is kept (a thread may still point to it) and starts over when a new context takes its
// address.
std::unordered_map<EGLContext, GlContext> g_contexts;
// The calling thread's current context's record.
thread_local GlContext* t_context = nullptr;
// How often a program was linked or deleted, here or in another context.
std::atomic<unsigned> g_links{0};
// Contexts made so far, for their serials.
unsigned g_serial = 0;

// The state for a capability glEnable switches; null for one that is not kept.
bool* capability(GlState& s, GLenum cap) {
    switch (cap) {
        case GL_SCISSOR_TEST: return &s.scissor;
        case GL_BLEND: return &s.blend;
        case GL_DEPTH_TEST: return &s.depth;
        case GL_STENCIL_TEST: return &s.stencil;
        case GL_CULL_FACE: return &s.cull;
        case GL_SAMPLE_ALPHA_TO_COVERAGE: return &s.alpha_coverage;
        case GL_SAMPLE_COVERAGE: return &s.coverage;
        case GL_SAMPLE_MASK: return &s.sample_mask;
        case GL_RASTERIZER_DISCARD: return &s.discard;
        case kSrgbWrite: return &s.srgb_write;
        default: return nullptr;
    }
}

// Blend factors and equations known to be valid where they are set back; another value (an error of the app's, which
// leaves the state as it was, or an extension's) has the state read again.
bool known_factor(GLenum f) {
    switch (f) {
        case GL_ZERO: case GL_ONE: case GL_SRC_COLOR: case GL_ONE_MINUS_SRC_COLOR: case GL_DST_COLOR:
        case GL_ONE_MINUS_DST_COLOR: case GL_SRC_ALPHA: case GL_ONE_MINUS_SRC_ALPHA: case GL_DST_ALPHA:
        case GL_ONE_MINUS_DST_ALPHA: case GL_CONSTANT_COLOR: case GL_ONE_MINUS_CONSTANT_COLOR: case GL_CONSTANT_ALPHA:
        case GL_ONE_MINUS_CONSTANT_ALPHA:
            return true;
        default:
            return false;
    }
}
bool known_equation(GLenum e) {
    return e == GL_FUNC_ADD || e == GL_FUNC_SUBTRACT || e == GL_FUNC_REVERSE_SUBTRACT || e == GL_MIN || e == GL_MAX;
}
// KHR_blend_equation_advanced's: valid in glBlendEquation only, so set back through it.
bool advanced_equation(GLenum e) { return (e >= 0x9294 && e <= 0x92A0) || (e >= 0x92AD && e <= 0x92B0); }

// Whether the context has the sample mask, which came with OpenGL ES 3.1: asking an older one is an error.
bool has_sample_mask(const GlContext& c) { return c.major > 3 || (c.major == 3 && c.minor >= 1); }

GLuint get_name(const GlHost& g, GLenum what) {
    GLint v = 0;
    g.GetIntegerv(what, &v);
    return static_cast<GLuint>(v);
}

// The state read from the driver.
void read_state(const GlHost& g, const GlContext& c, GlState& s) {
    s.program = get_name(g, GL_CURRENT_PROGRAM);
    s.array_buffer = get_name(g, GL_ARRAY_BUFFER_BINDING);
    // The same number as GL_VERTEX_ARRAY_BINDING_OES, and as GL_FRAMEBUFFER_BINDING on ES 2.
    s.vao = get_name(g, GL_VERTEX_ARRAY_BINDING);
    s.framebuffer = get_name(g, GL_DRAW_FRAMEBUFFER_BINDING);
    s.read_framebuffer = c.major >= 3 ? get_name(g, GL_READ_FRAMEBUFFER_BINDING) : s.framebuffer;
    g.GetIntegerv(GL_VIEWPORT, s.viewport);
    s.scissor = g.IsEnabled(GL_SCISSOR_TEST);
    s.blend = g.IsEnabled(GL_BLEND);
    s.depth = g.IsEnabled(GL_DEPTH_TEST);
    s.stencil = g.IsEnabled(GL_STENCIL_TEST);
    s.cull = g.IsEnabled(GL_CULL_FACE);
    s.alpha_coverage = g.IsEnabled(GL_SAMPLE_ALPHA_TO_COVERAGE);
    s.coverage = g.IsEnabled(GL_SAMPLE_COVERAGE);
    s.sample_mask = has_sample_mask(c) && g.IsEnabled(GL_SAMPLE_MASK);
    s.discard = c.major >= 3 && g.IsEnabled(GL_RASTERIZER_DISCARD);
    s.srgb_write = !c.has_srgb_write || g.IsEnabled(kSrgbWrite);
    s.src_rgb = get_name(g, GL_BLEND_SRC_RGB);
    s.dst_rgb = get_name(g, GL_BLEND_DST_RGB);
    s.src_alpha = get_name(g, GL_BLEND_SRC_ALPHA);
    s.dst_alpha = get_name(g, GL_BLEND_DST_ALPHA);
    s.eq_rgb = get_name(g, GL_BLEND_EQUATION_RGB);
    s.eq_alpha = get_name(g, GL_BLEND_EQUATION_ALPHA);
    g.GetBooleanv(GL_COLOR_WRITEMASK, s.mask);
    GLboolean active = GL_FALSE, paused = GL_FALSE;
    if (c.major >= 3) {
        g.GetBooleanv(GL_TRANSFORM_FEEDBACK_ACTIVE, &active);
        g.GetBooleanv(GL_TRANSFORM_FEEDBACK_PAUSED, &paused);
    }
    s.feedback = active && !paused;
    if (!g_gl_watch_textures) return;
    // The bindings of a unit are asked for with that unit the active one.
    s.active_texture = get_name(g, GL_ACTIVE_TEXTURE);
    for (int i = 0; i < kGlUnits; ++i) {
        g.ActiveTexture(c.first_unit + static_cast<GLenum>(i));
        s.texture[i] = get_name(g, GL_TEXTURE_BINDING_2D);
        s.sampler[i] = c.major >= 3 ? get_name(g, GL_SAMPLER_BINDING) : 0;
    }
    g.ActiveTexture(s.active_texture);
}

// Whether the driver took program `p` into use: not one that is not linked, nor any while transform feedback records, and
// then the one before stays. Asked once for each, as an app changes its program hundreds of times a frame.
bool took_program(GlContext& c, GLuint p) {
    const GlHost* g = gl_host();
    const auto took = [&] { return !g || get_name(*g, GL_CURRENT_PROGRAM) == p; };
    if (c.app.feedback) return took();
    const unsigned links = g_links.load(std::memory_order_acquire);
    if (c.links != links) {
        c.links = links;
        c.taken.clear();
    }
    if (!p || (p < c.taken.size() && c.taken[p])) return true;
    if (!took()) return false;
    // A driver may count its names from anywhere.
    constexpr GLuint kMost = 1 << 16;
    if (p >= kMost) return true;
    if (p >= c.taken.size()) c.taken.resize(p + 1);
    c.taken[p] = true;
    return true;
}

// The runtime's unit that the app's unit `index` is, or -1.
int own_unit(const GlContext& c, GLuint index) {
    const GLuint first = c.first_unit - GL_TEXTURE0;
    return c.first_unit && index >= first && index < first + kGlUnits ? static_cast<int>(index - first) : -1;
}

// The fields that differ between two states, by name; empty when none does.
std::string differences(const GlState& a, const GlState& b) {
    std::string out;
    const auto field = [&](const char* name, bool same) {
        if (!same) out += out.empty() ? name : std::string(", ") + name;
    };
    field("program", a.program == b.program);
    field("array buffer", a.array_buffer == b.array_buffer);
    field("vertex array", a.vao == b.vao);
    field("framebuffer", a.framebuffer == b.framebuffer);
    field("read framebuffer", a.read_framebuffer == b.read_framebuffer);
    field("viewport", std::equal(a.viewport, a.viewport + 4, b.viewport));
    field("scissor", a.scissor == b.scissor);
    field("blend", a.blend == b.blend);
    field("depth", a.depth == b.depth);
    field("stencil", a.stencil == b.stencil);
    field("cull", a.cull == b.cull);
    field("alpha coverage", a.alpha_coverage == b.alpha_coverage);
    field("coverage", a.coverage == b.coverage);
    field("sample mask", a.sample_mask == b.sample_mask);
    field("discard", a.discard == b.discard);
    field("sRGB write", a.srgb_write == b.srgb_write);
    field("blend factors", a.src_rgb == b.src_rgb && a.dst_rgb == b.dst_rgb && a.src_alpha == b.src_alpha && a.dst_alpha == b.dst_alpha);
    field("blend equations", a.eq_rgb == b.eq_rgb && a.eq_alpha == b.eq_alpha);
    field("colour mask", std::equal(a.mask, a.mask + 4, b.mask));
    field("active texture", a.active_texture == b.active_texture);
    field("textures", std::equal(a.texture, a.texture + kGlUnits, b.texture));
    field("samplers", std::equal(a.sampler, a.sampler + kGlUnits, b.sampler));
    field("transform feedback", a.feedback == b.feedback);
    return out;
}

}  // namespace

// ---- contexts

void gl_state_context_created(EGLContext c) {
    if (!g_gl_watch || c == EGL_NO_CONTEXT) return;
    std::lock_guard<std::mutex> l(g_contexts_lock);
    // In place (its atomics cannot be copied), where a thread's pointer may still find it.
    GlContext& record = g_contexts[c];
    record.~GlContext();
    new (&record) GlContext();
    record.serial = ++g_serial;
}

void gl_state_context_current(EGLContext c) {
    if (!g_gl_watch) return;
    if (c == EGL_NO_CONTEXT) {
        t_context = nullptr;
        return;
    }
    std::lock_guard<std::mutex> l(g_contexts_lock);
    t_context = &g_contexts[c];
}

GlContext* gl_state_context() { return t_context; }

void gl_state_ready(const GlHost& g, GlContext& c) {
    if (!c.major) {
        const char* version = reinterpret_cast<const char*>(g.GetString(GL_VERSION));
        // "OpenGL ES 3.2 ...", or "OpenGL ES-CM 1.1" for the first version, which has no shaders.
        if (!version || std::sscanf(version, "OpenGL ES %d.%d", &c.major, &c.minor) < 1) c.major = 1;
        // Nothing is drawn in such a context, and most of the state is not there to be read.
        if (c.major < 2) return;
        c.has_srgb_write = gl_has_extension(g, "GL_EXT_sRGB_write_control");
        c.srgb_as_stored = c.major >= 3 && c.has_srgb_write && gl_has_extension(g, "GL_EXT_texture_sRGB_decode");
        c.has_discard = g.DiscardFramebufferEXT && gl_has_extension(g, "GL_EXT_discard_framebuffer");
        // Eight units at the least (OpenGL ES 2).
        GLint units = 8;
        g.GetIntegerv(GL_MAX_COMBINED_TEXTURE_IMAGE_UNITS, &units);
        c.first_unit = GL_TEXTURE0 + static_cast<GLenum>(std::max(units, kGlUnits) - kGlUnits);
    }
    if (c.known || c.major < 2) return;
    read_state(g, c, c.app);
    c.known = true;
}

void gl_discard(const GlHost& g, const GlContext& c, std::initializer_list<GLenum> what) {
    const auto count = static_cast<GLsizei>(what.size());
    if (c.major >= 3) g.InvalidateFramebuffer(GL_DRAW_FRAMEBUFFER, count, what.begin());
    else if (c.has_discard) g.DiscardFramebufferEXT(GL_FRAMEBUFFER, count, what.begin());
}

// ---- from one state to another

GlState gl_state_plain(const GlState& app, int w, int h) {
    GlState s = app;
    s.framebuffer = 0;
    s.viewport[0] = s.viewport[1] = 0;
    s.viewport[2] = w;
    s.viewport[3] = h;
    s.scissor = s.blend = s.depth = s.stencil = s.cull = s.alpha_coverage = s.coverage = s.sample_mask = s.discard = s.feedback = false;
    std::fill(s.mask, s.mask + 4, static_cast<GLboolean>(GL_TRUE));
    return s;
}

void gl_state_change(const GlHost& g, const GlContext& c, GlState& now, const GlState& to) {
    // First, and last when it goes on again: with it recording, a program cannot be changed.
    if (now.feedback && !to.feedback && g.PauseTransformFeedback) g.PauseTransformFeedback();
    const auto toggle = [&](GLenum cap, bool was, bool is) {
        if (was != is) is ? g.Enable(cap) : g.Disable(cap);
    };
    if (c.major >= 3) {
        if (now.framebuffer != to.framebuffer) g.BindFramebuffer(GL_DRAW_FRAMEBUFFER, to.framebuffer);
        if (now.read_framebuffer != to.read_framebuffer) g.BindFramebuffer(GL_READ_FRAMEBUFFER, to.read_framebuffer);
    } else if (now.framebuffer != to.framebuffer) {
        // One binding for both.
        g.BindFramebuffer(GL_FRAMEBUFFER, to.framebuffer);
    }
    if (!std::equal(now.viewport, now.viewport + 4, to.viewport)) g.Viewport(to.viewport[0], to.viewport[1], to.viewport[2], to.viewport[3]);
    toggle(GL_SCISSOR_TEST, now.scissor, to.scissor);
    toggle(GL_DEPTH_TEST, now.depth, to.depth);
    toggle(GL_STENCIL_TEST, now.stencil, to.stencil);
    toggle(GL_CULL_FACE, now.cull, to.cull);
    toggle(GL_SAMPLE_ALPHA_TO_COVERAGE, now.alpha_coverage, to.alpha_coverage);
    toggle(GL_SAMPLE_COVERAGE, now.coverage, to.coverage);
    toggle(GL_SAMPLE_MASK, now.sample_mask, to.sample_mask);
    toggle(GL_RASTERIZER_DISCARD, now.discard, to.discard);
    toggle(GL_BLEND, now.blend, to.blend);
    if (c.has_srgb_write) toggle(kSrgbWrite, now.srgb_write, to.srgb_write);
    if (now.eq_rgb != to.eq_rgb || now.eq_alpha != to.eq_alpha) {
        // One equation for both through glBlendEquation, the only call that takes the advanced ones.
        to.eq_rgb == to.eq_alpha ? g.BlendEquation(to.eq_rgb) : g.BlendEquationSeparate(to.eq_rgb, to.eq_alpha);
    }
    if (now.src_rgb != to.src_rgb || now.dst_rgb != to.dst_rgb || now.src_alpha != to.src_alpha || now.dst_alpha != to.dst_alpha) {
        g.BlendFuncSeparate(to.src_rgb, to.dst_rgb, to.src_alpha, to.dst_alpha);
    }
    if (!std::equal(now.mask, now.mask + 4, to.mask)) g.ColorMask(to.mask[0], to.mask[1], to.mask[2], to.mask[3]);
    // The textures, each with its unit the active one for as long as that takes.
    GLenum active = now.active_texture;
    for (int i = 0; i < kGlUnits; ++i) {
        const GLenum unit = c.first_unit + static_cast<GLenum>(i);
        if (now.texture[i] != to.texture[i]) {
            if (active != unit) g.ActiveTexture(unit);
            active = unit;
            g.BindTexture(GL_TEXTURE_2D, to.texture[i]);
        }
        if (now.sampler[i] != to.sampler[i]) g.BindSampler(unit - GL_TEXTURE0, to.sampler[i]);
    }
    if (active != to.active_texture) g.ActiveTexture(to.active_texture);
    if (now.array_buffer != to.array_buffer) g.BindBuffer(GL_ARRAY_BUFFER, to.array_buffer);
    if (now.vao != to.vao) c.major >= 3 ? g.BindVertexArray(to.vao) : g.BindVertexArrayOES(to.vao);
    if (now.program != to.program) g.UseProgram(to.program);
    if (!now.feedback && to.feedback && g.ResumeTransformFeedback) g.ResumeTransformFeedback();
    now = to;
}

// ---- the test aid glcheck=on: the copy compared with the driver's state

bool gl_state_checking() {
    static const bool on = setting_on("glcheck", false);
    return on;
}

long long gl_state_check(const GlHost& g, const GlContext& c, const char* when) {
    if (!gl_state_checking()) return 0;
    static std::mutex lock;
    static int checks = 0, unlike = 0;
    const auto start = std::chrono::steady_clock::now();
    GlState driver;
    read_state(g, c, driver);
    const std::string d = differences(c.app, driver);
    std::lock_guard<std::mutex> l(lock);
    // The first of a count at once: a short test ends before the count does.
    if (!d.empty() && !unlike++) log("arm32: glcheck: the copy is unlike the driver's state %s: %s", when, d.c_str());
    // Every ten seconds or so at 60 fps, with a check before and one after the drawing.
    if (++checks == 1200) {
        log("arm32: glcheck: 1200 checks, %d with the copy unlike the driver's state", unlike);
        checks = unlike = 0;
    }
    return std::chrono::duration_cast<std::chrono::nanoseconds>(std::chrono::steady_clock::now() - start).count();
}

// ---- the app's calls, as the GL bridge reports them (after the host ran them), on the calling thread's context

void watch_glUseProgram(GLuint p) {
    GlContext* c = t_context;
    if (!c || !took_program(*c, p)) return;
    c->app.program = p;
    c->program_deleted = false;
}

void watch_glLinkProgram(GLuint) { g_links.fetch_add(1, std::memory_order_release); }
void watch_glProgramBinary(GLuint, GLenum, const void*, GLsizei) { watch_glLinkProgram(0); }
void watch_glProgramBinaryOES(GLuint, GLenum, const void*, GLint) { watch_glLinkProgram(0); }

void watch_glDeleteProgram(GLuint p) {
    if (!p) return;
    // Another program may get its name.
    g_links.fetch_add(1, std::memory_order_release);
    // A program current in a context stays until it is no longer current anywhere: in every context that has it
    // current (here, or one sharing this one's objects), the switch away to the runtime's own would delete it.
    std::lock_guard<std::mutex> l(g_contexts_lock);
    for (auto& [handle, c] : g_contexts) {
        if (c.app.program == p) c.program_deleted = true;
    }
}

void watch_glBindBuffer(GLenum target, GLuint b) {
    GlContext* c = t_context;
    if (!c || target != GL_ARRAY_BUFFER) return;
    c->app.array_buffer = b;
    c->buffer_deleted = false;
}

void watch_glDeleteBuffers(GLsizei n, const GLuint* names) {
    if (!names) return;
    GlContext* here = t_context;
    std::lock_guard<std::mutex> l(g_contexts_lock);
    for (GLsizei i = 0; i < n; ++i) {
        if (!names[i]) continue;
        for (auto& [handle, c] : g_contexts) {
            if (c.app.array_buffer != names[i]) continue;
            // Here it is unbound; a context sharing it keeps it bound, and alive only while it stays so.
            if (&c == here) c.app.array_buffer = 0;
            else c.buffer_deleted = true;
        }
    }
}

void watch_glBindVertexArray(GLuint v) {
    if (GlContext* c = t_context) c->app.vao = v;
}
void watch_glBindVertexArrayOES(GLuint v) { watch_glBindVertexArray(v); }

// Vertex arrays and framebuffers are the context's own: deleting the bound one binds 0.
void watch_glDeleteVertexArrays(GLsizei n, const GLuint* names) {
    GlContext* c = t_context;
    for (GLsizei i = 0; c && names && i < n; ++i) {
        if (names[i] && names[i] == c->app.vao) c->app.vao = 0;
    }
}
void watch_glDeleteVertexArraysOES(GLsizei n, const GLuint* names) { watch_glDeleteVertexArrays(n, names); }

void watch_glBindFramebuffer(GLenum target, GLuint f) {
    GlContext* c = t_context;
    if (!c) return;
    // GL_FRAMEBUFFER binds both the drawn and the read one.
    if (target == GL_FRAMEBUFFER || target == GL_DRAW_FRAMEBUFFER) c->app.framebuffer = f;
    if (target == GL_FRAMEBUFFER || target == GL_READ_FRAMEBUFFER) c->app.read_framebuffer = f;
}

void watch_glDeleteFramebuffers(GLsizei n, const GLuint* names) {
    GlContext* c = t_context;
    for (GLsizei i = 0; c && names && i < n; ++i) {
        if (names[i] && names[i] == c->app.framebuffer) c->app.framebuffer = 0;
        if (names[i] && names[i] == c->app.read_framebuffer) c->app.read_framebuffer = 0;
    }
}

void watch_glViewport(GLint x, GLint y, GLsizei w, GLsizei h) {
    GlContext* c = t_context;
    // A negative size is an error that changes nothing.
    if (!c || w < 0 || h < 0) return;
    c->app.viewport[0] = x;
    c->app.viewport[1] = y;
    c->app.viewport[2] = w;
    c->app.viewport[3] = h;
}

void watch_glEnable(GLenum cap) {
    if (GlContext* c = t_context) {
        if (bool* b = capability(c->app, cap)) *b = true;
    }
}

void watch_glDisable(GLenum cap) {
    if (GlContext* c = t_context) {
        if (bool* b = capability(c->app, cap)) *b = false;
    }
}

void watch_glBlendFuncSeparate(GLenum src_rgb, GLenum dst_rgb, GLenum src_alpha, GLenum dst_alpha) {
    GlContext* c = t_context;
    if (!c) return;
    if (known_factor(src_rgb) && known_factor(dst_rgb) && known_factor(src_alpha) && known_factor(dst_alpha)) {
        c->app.src_rgb = src_rgb;
        c->app.dst_rgb = dst_rgb;
        c->app.src_alpha = src_alpha;
        c->app.dst_alpha = dst_alpha;
    } else {
        c->known = false;
    }
}
void watch_glBlendFunc(GLenum src, GLenum dst) { watch_glBlendFuncSeparate(src, dst, src, dst); }

void watch_glBlendEquation(GLenum mode) {
    GlContext* c = t_context;
    if (!c) return;
    if (known_equation(mode) || advanced_equation(mode)) c->app.eq_rgb = c->app.eq_alpha = mode;
    else c->known = false;
}

void watch_glBlendEquationSeparate(GLenum rgb, GLenum alpha) {
    GlContext* c = t_context;
    if (!c) return;
    if (known_equation(rgb) && known_equation(alpha)) {
        c->app.eq_rgb = rgb;
        c->app.eq_alpha = alpha;
    } else {
        c->known = false;
    }
}

void watch_glColorMask(GLboolean r, GLboolean g, GLboolean b, GLboolean a) {
    if (GlContext* c = t_context) {
        // Any number but 0 is true, and the driver gives it back as 1.
        c->app.mask[0] = r != 0;
        c->app.mask[1] = g != 0;
        c->app.mask[2] = b != 0;
        c->app.mask[3] = a != 0;
    }
}

// Transform feedback records from its begin to its end, but for a pause. Another object of it can only be bound while
// none records, and does not record by that.
void watch_glBeginTransformFeedback(GLenum) {
    if (GlContext* c = t_context) c->app.feedback = true;
}
void watch_glEndTransformFeedback() {
    if (GlContext* c = t_context) c->app.feedback = false;
}
void watch_glPauseTransformFeedback() { watch_glEndTransformFeedback(); }
void watch_glResumeTransformFeedback() { watch_glBeginTransformFeedback(GL_POINTS); }

void watch_indexed_state() {
    if (GlContext* c = t_context) c->indexed = true;
}

// ---- texture units, only for what draws with textures (g_gl_watch_textures)

void watch_glActiveTexture(GLenum unit) {
    GlContext* c = t_context;
    // A number past the last unit is an error that changes nothing.
    if (c && (!c->first_unit || (unit >= GL_TEXTURE0 && unit < c->first_unit + kGlUnits))) c->app.active_texture = unit;
}

void watch_glBindTexture(GLenum target, GLuint texture) {
    GlContext* c = t_context;
    if (!c || target != GL_TEXTURE_2D) return;
    const int i = own_unit(*c, c->app.active_texture - GL_TEXTURE0);
    if (i >= 0) c->app.texture[i] = texture;
}

void watch_glDeleteTextures(GLsizei n, const GLuint* names) {
    GlContext* c = t_context;
    for (GLsizei i = 0; c && names && i < n; ++i) {
        // Deleting a texture unbinds it here.
        for (GLuint& t : c->app.texture) {
            if (names[i] && t == names[i]) t = 0;
        }
    }
}

void watch_glBindSampler(GLuint unit, GLuint sampler) {
    GlContext* c = t_context;
    const int i = c ? own_unit(*c, unit) : -1;
    if (i >= 0) c->app.sampler[i] = sampler;
}

void watch_glDeleteSamplers(GLsizei n, const GLuint* names) {
    GlContext* c = t_context;
    for (GLsizei i = 0; c && names && i < n; ++i) {
        for (GLuint& s : c->app.sampler) {
            if (names[i] && s == names[i]) s = 0;
        }
    }
}

}  // namespace arm32
