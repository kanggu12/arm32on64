// The performance overlay (hud.h). It draws with the app's own context into the app's own frame, so it shows what the
// app's frames cost as the display gets them, and it leaves the context exactly as the app had it.
//
// It knows the app's state without asking the driver for it each frame: the GL bridge reports the app's calls that
// change what the overlay changes (tools/gen_gl.py, WATCHED), and the overlay reads that state from the driver only
// once a context, and again after a call it cannot follow (a value it does not know). Reading it every frame costs a
// round trip that waits for the GPU on some drivers: 4.7 ms a frame on the Android emulator for the twenty reads,
// against the 0.3 ms the overlay may take. It never reads the error flag (glGetError would take the app's error away).
//
// One program, a vertex buffer, an index buffer and a vertex array object of its own per context, made the first time
// it draws there. Each frame: one array of uniforms (the sparkline's 95 columns) and one draw call; the vertices (about
// 250 rectangles) go to the driver only when the text changes, twice a second, since a buffer upload costs another
// 0.1 ms wait on the emulator. 0.03 ms a frame there in all.
#include "hud.h"

#include "framerate.h"
#include "gl_bridge.h"
#include "hud_layout.h"
#include "settings.h"

// gl2ext.h takes its types from gl3.h (or gl2.h): first.
#include <GLES3/gl3.h>
#include <GLES2/gl2ext.h>
#ifdef __ANDROID__
#include <sys/system_properties.h>
#endif
#include <algorithm>
#include <atomic>
#include <chrono>
#include <cstddef>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fcntl.h>
#include <mutex>
#include <new>
#include <unistd.h>
#include <unordered_map>

namespace arm32 {

bool g_gl_watch = false;

namespace {

// The host GL and EGL functions the overlay calls, looked up once.
struct Gl {
    const GLubyte* (*GetString)(GLenum);
    void (*GetIntegerv)(GLenum, GLint*);
    void (*GetBooleanv)(GLenum, GLboolean*);
    GLboolean (*IsEnabled)(GLenum);
    void (*Enable)(GLenum);
    void (*Disable)(GLenum);
    void (*Viewport)(GLint, GLint, GLsizei, GLsizei);
    void (*BlendFuncSeparate)(GLenum, GLenum, GLenum, GLenum);
    void (*BlendEquation)(GLenum);
    void (*BlendEquationSeparate)(GLenum, GLenum);
    void (*ColorMask)(GLboolean, GLboolean, GLboolean, GLboolean);
    void (*BindFramebuffer)(GLenum, GLuint);
    GLuint (*CreateShader)(GLenum);
    void (*ShaderSource)(GLuint, GLsizei, const GLchar* const*, const GLint*);
    void (*CompileShader)(GLuint);
    void (*GetShaderiv)(GLuint, GLenum, GLint*);
    GLuint (*CreateProgram)();
    void (*AttachShader)(GLuint, GLuint);
    void (*BindAttribLocation)(GLuint, GLuint, const GLchar*);
    void (*LinkProgram)(GLuint);
    void (*GetProgramiv)(GLuint, GLenum, GLint*);
    void (*DeleteShader)(GLuint);
    GLint (*GetUniformLocation)(GLuint, const GLchar*);
    void (*UseProgram)(GLuint);
    void (*Uniform1f)(GLint, GLfloat);
    void (*Uniform2f)(GLint, GLfloat, GLfloat);
    void (*Uniform4f)(GLint, GLfloat, GLfloat, GLfloat, GLfloat);
    void (*Uniform4fv)(GLint, GLsizei, const GLfloat*);
    void (*GenBuffers)(GLsizei, GLuint*);
    void (*BindBuffer)(GLenum, GLuint);
    void (*BufferData)(GLenum, GLsizeiptr, const void*, GLenum);
    void (*VertexAttribPointer)(GLuint, GLint, GLenum, GLboolean, GLsizei, const void*);
    void (*EnableVertexAttribArray)(GLuint);
    void (*DrawElements)(GLenum, GLsizei, GLenum, const void*);
    // ES 3.0, or the OES extension on ES 2.0.
    void (*GenVertexArrays)(GLsizei, GLuint*);
    void (*BindVertexArray)(GLuint);
    void (*GenVertexArraysOES)(GLsizei, GLuint*);
    void (*BindVertexArrayOES)(GLuint);
    EGLBoolean (*QuerySurface)(EGLDisplay, EGLSurface, EGLint, EGLint*);
};

template <class F>
void load(F& f, const char* name) { f = reinterpret_cast<F>(gl_proc(name)); }

const Gl* gl() {
    static const Gl g = [] {
        Gl g{};
#define L(name) load(g.name, "gl" #name)
        L(GetString); L(GetIntegerv); L(GetBooleanv); L(IsEnabled); L(Enable); L(Disable); L(Viewport);
        L(BlendFuncSeparate); L(BlendEquation); L(BlendEquationSeparate); L(ColorMask); L(BindFramebuffer);
        L(CreateShader); L(ShaderSource); L(CompileShader); L(GetShaderiv); L(CreateProgram); L(AttachShader);
        L(BindAttribLocation); L(LinkProgram); L(GetProgramiv); L(DeleteShader); L(GetUniformLocation); L(UseProgram);
        L(Uniform1f); L(Uniform2f); L(Uniform4f); L(Uniform4fv); L(GenBuffers); L(BindBuffer); L(BufferData); L(VertexAttribPointer); L(EnableVertexAttribArray);
        L(DrawElements); L(GenVertexArrays); L(BindVertexArray); L(GenVertexArraysOES); L(BindVertexArrayOES);
#undef L
        load(g.QuerySurface, "eglQuerySurface");
        return g;
    }();
    // Every ES 2.0 function and eglQuerySurface are needed; one of the two pairs of vertex array functions too, which
    // prepare() checks for the context.
    static const bool complete = g.GetString && g.GetIntegerv && g.GetBooleanv && g.IsEnabled && g.Enable && g.Disable &&
                                 g.Viewport && g.BlendFuncSeparate && g.BlendEquation && g.BlendEquationSeparate &&
                                 g.ColorMask && g.BindFramebuffer && g.CreateShader && g.ShaderSource && g.CompileShader &&
                                 g.GetShaderiv && g.CreateProgram && g.AttachShader && g.BindAttribLocation &&
                                 g.LinkProgram && g.GetProgramiv && g.DeleteShader && g.GetUniformLocation &&
                                 g.UseProgram && g.Uniform1f && g.Uniform2f && g.Uniform4f && g.Uniform4fv && g.GenBuffers && g.BindBuffer && g.BufferData &&
                                 g.VertexAttribPointer && g.EnableVertexAttribArray && g.DrawElements && g.QuerySurface;
    return complete ? &g : nullptr;
}

// Positions in surface pixels, top-left the origin, turned into clip space by one scale; colours as bytes. A sparkline
// column's corner (y below 0: -(1 + 2 * column + top), hud_layout.h) goes to the baseline or up from it by the column's
// height, four columns a vec4 of u_bars, amber when the height is negative (a late frame).
constexpr int kBarSlots = (kHudColumns + 3) / 4;
constexpr const char* kVertexShader =
    "attribute vec2 a_pos;\n"
    "attribute vec4 a_colour;\n"
    "uniform vec2 u_scale;\n"
    "uniform float u_baseline;\n"
    "uniform vec4 u_late;\n"
    "uniform vec4 u_bars[24];\n"
    "varying vec4 v_colour;\n"
    "void main() {\n"
    "  vec2 p = a_pos;\n"
    "  vec4 c = a_colour;\n"
    "  if (p.y < 0.0) {\n"
    "    float k = -p.y - 1.0;\n"
    "    float column = floor(k * 0.5 + 0.25);\n"
    "    float top = k - 2.0 * column;\n"
    "    float slot = floor(column * 0.25 + 0.0625);\n"
    "    vec4 pick = vec4(equal(vec4(column - 4.0 * slot), vec4(0.0, 1.0, 2.0, 3.0)));\n"
    "    float h = dot(u_bars[int(slot)], pick);\n"
    "    p.y = u_baseline - abs(h) * top;\n"
    "    if (h < 0.0) c = u_late;\n"
    "  }\n"
    "  gl_Position = vec4(p * u_scale + vec2(-1.0, 1.0), 0.0, 1.0);\n"
    "  v_colour = c;\n"
    "}\n";
static_assert(kBarSlots == 24, "u_bars holds every column");
constexpr const char* kFragmentShader =
    "precision mediump float;\n"
    "varying vec4 v_colour;\n"
    "void main() { gl_FragColor = v_colour; }\n";

// The blending the overlay draws with: its colours over the frame by their alpha, the frame's alpha kept (the
// compositor may blend the window with what is under it by that alpha, and the colour mask keeps it anyway).
constexpr GLenum kSrcRgb = GL_SRC_ALPHA, kDstRgb = GL_ONE_MINUS_SRC_ALPHA, kSrcAlpha = GL_ZERO, kDstAlpha = GL_ONE;

// The state the overlay changes, as the app's calls left it.
struct State {
    GLuint program = 0, array_buffer = 0, vao = 0, framebuffer = 0;  // framebuffer: the one drawn to
    GLint viewport[4] = {};
    bool scissor = false, blend = false, depth = false, stencil = false, cull = false, alpha_coverage = false,
         coverage = false, discard = false;
    GLenum src_rgb = GL_ONE, dst_rgb = GL_ZERO, src_alpha = GL_ONE, dst_alpha = GL_ZERO;
    GLenum eq_rgb = GL_FUNC_ADD, eq_alpha = GL_FUNC_ADD;
    GLboolean mask[4] = {GL_TRUE, GL_TRUE, GL_TRUE, GL_TRUE};
    bool feedback = false;  // transform feedback begun (paused or not): it would capture the overlay's triangles
};

// One context of the app's, and the overlay's objects in it (vertex array objects are not shared between contexts).
struct Context {
    State app;
    // `app` has been read from the driver since the context was made, and nothing since was a call the overlay could
    // not follow.
    bool known = false;
    // Held back from switching away from the app's program or array buffer: deleted (here or in a context that shares
    // them) while still in use here, they would go with the switch. Until the app binds another. Atomics: another
    // context's thread sets them.
    std::atomic<bool> program_deleted{false}, buffer_deleted{false};
    // The app gave draw buffers their own blending or colour mask, which the overlay does not keep: not drawn here.
    bool indexed = false;
    int major = 0;          // the context's ES version
    bool failed = false;    // the overlay cannot draw here (logged once)
    bool attributes = false;  // the vertex array object's attributes and index buffer are set
    GLuint program = 0, buffers[2] = {}, vao = 0;  // buffers: the vertices, the indices
    GLint scale = -1, baseline = -1, late = -1, bars = -1;  // the program's uniforms
    // The shapes (g_shapes) this context's buffer and uniforms hold: they go to the driver only when they change.
    unsigned generation = 0;
};

std::mutex g_contexts_lock;
// Node-based: a context's record stays where it is while the map grows, for the threads that point to it. A
// destroyed context's record is kept (a thread may still point to it) and starts over when a new context takes its
// address.
std::unordered_map<EGLContext, Context> g_contexts;
// The calling thread's current context's record.
thread_local Context* t_context = nullptr;

// The overlay's state for a capability glEnable switches; null for one it does not change.
bool* capability(State& s, GLenum cap) {
    switch (cap) {
        case GL_SCISSOR_TEST: return &s.scissor;
        case GL_BLEND: return &s.blend;
        case GL_DEPTH_TEST: return &s.depth;
        case GL_STENCIL_TEST: return &s.stencil;
        case GL_CULL_FACE: return &s.cull;
        case GL_SAMPLE_ALPHA_TO_COVERAGE: return &s.alpha_coverage;
        case GL_SAMPLE_COVERAGE: return &s.coverage;
        case GL_RASTERIZER_DISCARD: return &s.discard;
        default: return nullptr;
    }
}

// Blend factors and equations the overlay knows to be valid where it sets them back; another value (an error of the
// app's, which leaves the state as it was, or an extension's) has the state read again.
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

GLuint compile(const Gl& g, GLenum type, const char* src) {
    GLuint s = g.CreateShader(type);
    g.ShaderSource(s, 1, &src, nullptr);
    g.CompileShader(s);
    GLint ok = 0;
    g.GetShaderiv(s, GL_COMPILE_STATUS, &ok);
    if (!ok) {
        g.DeleteShader(s);
        return 0;
    }
    return s;
}

// The overlay's objects in the current context, made the first time it draws there. None of these calls changes
// state the app sees: shaders, programs, buffers and vertex arrays are made without binding them.
bool prepare(const Gl& g, Context& c) {
    if (c.failed) return false;
    if (c.program) return true;
    c.failed = true;
    const char* version = reinterpret_cast<const char*>(g.GetString(GL_VERSION));
    const char* renderer = reinterpret_cast<const char*>(g.GetString(GL_RENDERER));
    // "OpenGL ES 3.2 ...", or "OpenGL ES-CM 1.1" for the first version, which has no shaders.
    if (!version || std::sscanf(version, "OpenGL ES %d", &c.major) != 1 || c.major < 2) {
        log("arm32: hud: not drawn in an OpenGL ES %s context", version ? version : "?");
        return false;
    }
    const char* ext = reinterpret_cast<const char*>(g.GetString(GL_EXTENSIONS));
    const bool oes_vao = ext && std::strstr(ext, "GL_OES_vertex_array_object") && g.GenVertexArraysOES && g.BindVertexArrayOES;
    // A vertex array object of its own keeps the app's attribute arrays untouched; every ES 3 driver has them and
    // nearly every ES 2 one.
    if (!(c.major >= 3 && g.GenVertexArrays && g.BindVertexArray) && !oes_vao) {
        log("arm32: hud: not drawn: this OpenGL ES %d context has no vertex array objects", c.major);
        return false;
    }
    GLuint vs = compile(g, GL_VERTEX_SHADER, kVertexShader), fs = compile(g, GL_FRAGMENT_SHADER, kFragmentShader);
    GLuint program = 0;
    if (vs && fs) {
        program = g.CreateProgram();
        g.AttachShader(program, vs);
        g.AttachShader(program, fs);
        g.BindAttribLocation(program, 0, "a_pos");
        g.BindAttribLocation(program, 1, "a_colour");
        g.LinkProgram(program);
        GLint linked = 0;
        g.GetProgramiv(program, GL_LINK_STATUS, &linked);
        if (!linked) program = 0;
    }
    // Deleted now, they go with the program.
    if (vs) g.DeleteShader(vs);
    if (fs) g.DeleteShader(fs);
    if (!program) {
        log("arm32: hud: not drawn: its shaders do not build in this context");
        return false;
    }
    c.program = program;
    c.scale = g.GetUniformLocation(program, "u_scale");
    c.baseline = g.GetUniformLocation(program, "u_baseline");
    c.late = g.GetUniformLocation(program, "u_late");
    c.bars = g.GetUniformLocation(program, "u_bars");
    g.GenBuffers(2, c.buffers);
    if (c.major >= 3 && g.GenVertexArrays) g.GenVertexArrays(1, &c.vao);
    else g.GenVertexArraysOES(1, &c.vao);
    c.failed = false;
    log("arm32: hud: drawing with %s, %s", renderer ? renderer : "?", version);
    return true;
}

// The app's state read from the driver: once a context, and after a call the overlay could not follow.
void read_state(const Gl& g, const Context& c, State& s) {
    GLint v = 0;
    g.GetIntegerv(GL_CURRENT_PROGRAM, &v);
    s.program = static_cast<GLuint>(v);
    g.GetIntegerv(GL_ARRAY_BUFFER_BINDING, &v);
    s.array_buffer = static_cast<GLuint>(v);
    // The same number as GL_VERTEX_ARRAY_BINDING_OES, and as GL_FRAMEBUFFER_BINDING on ES 2.
    g.GetIntegerv(GL_VERTEX_ARRAY_BINDING, &v);
    s.vao = static_cast<GLuint>(v);
    g.GetIntegerv(GL_DRAW_FRAMEBUFFER_BINDING, &v);
    s.framebuffer = static_cast<GLuint>(v);
    g.GetIntegerv(GL_VIEWPORT, s.viewport);
    s.scissor = g.IsEnabled(GL_SCISSOR_TEST);
    s.blend = g.IsEnabled(GL_BLEND);
    s.depth = g.IsEnabled(GL_DEPTH_TEST);
    s.stencil = g.IsEnabled(GL_STENCIL_TEST);
    s.cull = g.IsEnabled(GL_CULL_FACE);
    s.alpha_coverage = g.IsEnabled(GL_SAMPLE_ALPHA_TO_COVERAGE);
    s.coverage = g.IsEnabled(GL_SAMPLE_COVERAGE);
    s.discard = c.major >= 3 && g.IsEnabled(GL_RASTERIZER_DISCARD);
    GLint f[6] = {};
    g.GetIntegerv(GL_BLEND_SRC_RGB, &f[0]);
    g.GetIntegerv(GL_BLEND_DST_RGB, &f[1]);
    g.GetIntegerv(GL_BLEND_SRC_ALPHA, &f[2]);
    g.GetIntegerv(GL_BLEND_DST_ALPHA, &f[3]);
    g.GetIntegerv(GL_BLEND_EQUATION_RGB, &f[4]);
    g.GetIntegerv(GL_BLEND_EQUATION_ALPHA, &f[5]);
    s.src_rgb = static_cast<GLenum>(f[0]);
    s.dst_rgb = static_cast<GLenum>(f[1]);
    s.src_alpha = static_cast<GLenum>(f[2]);
    s.dst_alpha = static_cast<GLenum>(f[3]);
    s.eq_rgb = static_cast<GLenum>(f[4]);
    s.eq_alpha = static_cast<GLenum>(f[5]);
    g.GetBooleanv(GL_COLOR_WRITEMASK, s.mask);
    GLboolean feedback = GL_FALSE;
    if (c.major >= 3) g.GetBooleanv(GL_TRANSFORM_FEEDBACK_ACTIVE, &feedback);
    s.feedback = feedback;
}

GLenum draw_target(const Context& c) { return c.major >= 3 ? GL_DRAW_FRAMEBUFFER : GL_FRAMEBUFFER; }
void bind_vao(const Gl& g, const Context& c, GLuint vao) { c.major >= 3 ? g.BindVertexArray(vao) : g.BindVertexArrayOES(vao); }
bool viewport_is(const State& s, int w, int h) { return s.viewport[0] == 0 && s.viewport[1] == 0 && s.viewport[2] == w && s.viewport[3] == h; }
bool blending_is_ours(const State& s) {
    return s.src_rgb == kSrcRgb && s.dst_rgb == kDstRgb && s.src_alpha == kSrcAlpha && s.dst_alpha == kDstAlpha;
}
bool mask_is_ours(const State& s) { return s.mask[0] && s.mask[1] && s.mask[2] && !s.mask[3]; }

// The overlay's state, changing only what differs from the app's (each call is work for the driver).
void set_ours(const Gl& g, const Context& c, const State& a, int w, int h) {
    // The window's own framebuffer, all of it, colour only.
    if (a.framebuffer) g.BindFramebuffer(draw_target(c), 0);
    if (!viewport_is(a, w, h)) g.Viewport(0, 0, w, h);
    if (a.scissor) g.Disable(GL_SCISSOR_TEST);
    if (a.depth) g.Disable(GL_DEPTH_TEST);
    if (a.stencil) g.Disable(GL_STENCIL_TEST);
    if (a.cull) g.Disable(GL_CULL_FACE);
    if (a.alpha_coverage) g.Disable(GL_SAMPLE_ALPHA_TO_COVERAGE);
    if (a.coverage) g.Disable(GL_SAMPLE_COVERAGE);
    if (a.discard) g.Disable(GL_RASTERIZER_DISCARD);
    if (!a.blend) g.Enable(GL_BLEND);
    if (a.eq_rgb != GL_FUNC_ADD || a.eq_alpha != GL_FUNC_ADD) g.BlendEquation(GL_FUNC_ADD);
    if (!blending_is_ours(a)) g.BlendFuncSeparate(kSrcRgb, kDstRgb, kSrcAlpha, kDstAlpha);
    if (!mask_is_ours(a)) g.ColorMask(GL_TRUE, GL_TRUE, GL_TRUE, GL_FALSE);
    g.UseProgram(c.program);
    bind_vao(g, c, c.vao);
}

// The app's state back, exactly what set_ours changed (and the array buffer when the shapes were sent).
void set_app(const Gl& g, const Context& c, const State& a, int w, int h, bool sent) {
    if (sent) g.BindBuffer(GL_ARRAY_BUFFER, a.array_buffer);
    bind_vao(g, c, a.vao);
    g.UseProgram(a.program);
    if (!mask_is_ours(a)) g.ColorMask(a.mask[0], a.mask[1], a.mask[2], a.mask[3]);
    if (!blending_is_ours(a)) g.BlendFuncSeparate(a.src_rgb, a.dst_rgb, a.src_alpha, a.dst_alpha);
    // One equation for both through glBlendEquation, the only call that takes the advanced ones.
    if (a.eq_rgb != GL_FUNC_ADD || a.eq_alpha != GL_FUNC_ADD) {
        a.eq_rgb == a.eq_alpha ? g.BlendEquation(a.eq_rgb) : g.BlendEquationSeparate(a.eq_rgb, a.eq_alpha);
    }
    if (!a.blend) g.Disable(GL_BLEND);
    if (a.discard) g.Enable(GL_RASTERIZER_DISCARD);
    if (a.coverage) g.Enable(GL_SAMPLE_COVERAGE);
    if (a.alpha_coverage) g.Enable(GL_SAMPLE_ALPHA_TO_COVERAGE);
    if (a.cull) g.Enable(GL_CULL_FACE);
    if (a.stencil) g.Enable(GL_STENCIL_TEST);
    if (a.depth) g.Enable(GL_DEPTH_TEST);
    if (a.scissor) g.Enable(GL_SCISSOR_TEST);
    if (!viewport_is(a, w, h)) g.Viewport(a.viewport[0], a.viewport[1], a.viewport[2], a.viewport[3]);
    if (a.framebuffer) g.BindFramebuffer(draw_target(c), a.framebuffer);
}

// ---- what the overlay shows

bool g_on = false;
float g_density = 0;           // the display's pixels per dp (DisplayMetrics.density), 0 when unknown
int g_screen_short = 0;        // the display's shorter side in pixels, 0 when unknown
int g_status_bar = 0;          // the status bar's height in the display's pixels, 0 when unknown
bool g_screen_portrait = true; // the display stood upright when it was read
int g_cutout[4] = {};          // the camera cut-out's safe insets then: left, top, right, bottom
std::mutex g_lock;             // one swap draws at a time (an app may swap on two threads)
HudFrames g_frames_seen;
// The shapes, laid out again when what they show changes (the text twice a second, the surface's size), and their
// generation, which each context's copy is compared with.
HudInput g_shown;
HudBox g_box{};
std::vector<HudVertex> g_vertices;
unsigned g_generation = 0;
std::string g_top, g_bottom;
std::int64_t g_text_at = 0;     // when the text lines were last made
long long g_cpu_ticks = -1;     // the process's CPU ticks then
// The overlay's own cost, for the stats: time on the swapping thread and draws.
std::int64_t g_cost_ns = 0;
int g_cost_frames = 0;

std::int64_t now_ns() {
    return std::chrono::duration_cast<std::chrono::nanoseconds>(std::chrono::steady_clock::now().time_since_epoch()).count();
}

// The process's CPU ticks, from its stat file (a few microseconds, twice a second).
long long cpu_ticks() {
    char buf[1024];
    int fd = open("/proc/self/stat", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    ssize_t n = read(fd, buf, sizeof buf - 1);
    close(fd);
    if (n <= 0) return -1;
    return cpu_ticks_from_stat(std::string(buf, static_cast<std::size_t>(n)));
}

// Twice a second: numbers that change every frame cannot be read.
void update_text(std::int64_t now) {
    if (g_text_at && now - g_text_at < 500'000'000) return;
    char line[32];
    // The rate from the mean frame time: a count of frames in the last second reads 59 or 61 by where it falls.
    const double mean = g_frames_seen.mean_ms(now);
    std::snprintf(line, sizeof line, "%.0f FPS %.1f MS", mean > 0 ? 1000 / mean : 0.0, mean);
    g_top = line;
    const long long ticks = cpu_ticks();
    if (g_cpu_ticks >= 0 && ticks >= 0) {
        std::snprintf(line, sizeof line, "CPU %.0f%%", cpu_percent(g_cpu_ticks, ticks, now - g_text_at, sysconf(_SC_CLK_TCK)));
        g_bottom = line;
    }
    g_cpu_ticks = ticks;
    g_text_at = now;
}

// Surface pixels a display pixel: 1, or another when the app draws at another size than the display's (the compositor
// scales its frames up or down to the screen).
float surface_scale(int width, int height) {
    const int shorter = std::min(width, height);
    return g_screen_short > 0 && shorter > 0 ? static_cast<float>(shorter) / static_cast<float>(g_screen_short) : 1.0f;
}

// Surface pixels per dp: the display's density (from the system property when Java did not give it), scaled to the
// surface.
float px_per_dp(int width, int height) {
    float density = g_density;
#ifdef __ANDROID__
    if (density <= 0) {
        char value[PROP_VALUE_MAX] = "";
        __system_property_get("ro.sf.lcd_density", value);
        density = static_cast<float>(std::atoi(value)) / 160;
    }
#endif
    if (density <= 0) density = 2;
    return density * surface_scale(width, height);
}

// ---- the test aid hudcheck=on: the state the overlay keeps, compared with the driver's before and after each frame

bool g_check = false;
int g_checked = 0, g_differ_before = 0, g_differ_after = 0;
std::string g_first_difference;  // the first difference in the current count, for the log

// The fields that differ between the overlay's copy and the driver's, by name; empty when none does.
std::string differences(const State& a, const State& b) {
    std::string out;
    const auto field = [&](const char* name, bool same) {
        if (!same) out += out.empty() ? name : std::string(", ") + name;
    };
    field("program", a.program == b.program);
    field("array buffer", a.array_buffer == b.array_buffer);
    field("vertex array", a.vao == b.vao);
    field("framebuffer", a.framebuffer == b.framebuffer);
    field("viewport", std::equal(a.viewport, a.viewport + 4, b.viewport));
    field("scissor", a.scissor == b.scissor);
    field("blend", a.blend == b.blend);
    field("depth", a.depth == b.depth);
    field("stencil", a.stencil == b.stencil);
    field("cull", a.cull == b.cull);
    field("alpha coverage", a.alpha_coverage == b.alpha_coverage);
    field("coverage", a.coverage == b.coverage);
    field("discard", a.discard == b.discard);
    field("blend factors", a.src_rgb == b.src_rgb && a.dst_rgb == b.dst_rgb && a.src_alpha == b.src_alpha && a.dst_alpha == b.dst_alpha);
    field("blend equations", a.eq_rgb == b.eq_rgb && a.eq_alpha == b.eq_alpha);
    field("colour mask", std::equal(a.mask, a.mask + 4, b.mask));
    field("transform feedback", a.feedback == b.feedback);
    return out;
}

// Compares the copy with the driver's state; counts and keeps the first difference. Returns the time it took, which
// the overlay's own cost leaves out.
std::int64_t check_state(const Gl& g, const Context& c, int& differ, const char* when) {
    const std::int64_t start = now_ns();
    State driver;
    read_state(g, c, driver);
    const std::string d = differences(c.app, driver);
    if (!d.empty()) {
        ++differ;
        if (g_first_difference.empty()) g_first_difference = std::string(when) + ": " + d;
    }
    return now_ns() - start;
}

bool same(const HudInput& a, const HudInput& b) {
    return a.surface_width == b.surface_width && a.surface_height == b.surface_height && a.px_per_dp == b.px_per_dp &&
           a.left_inset == b.left_inset && a.top_inset == b.top_inset && a.top == b.top && a.bottom == b.bottom && a.target_ms == b.target_ms;
}

// Why the overlay is not drawn, said the first time.
void skipped(bool& said, const char* why) {
    if (said) return;
    said = true;
    log("arm32: hud: not drawn while %s", why);
}

}  // namespace

// ---- the app's calls, as the GL bridge reports them (after the host ran them), on the calling thread's context

void watch_glUseProgram(GLuint p) {
    if (Context* c = t_context) {
        c->app.program = p;
        c->program_deleted = false;
    }
}

void watch_glDeleteProgram(GLuint p) {
    if (!p) return;
    // A program current in a context stays until it is no longer current anywhere: in every context that has it
    // current (here, or one sharing this one's objects), the overlay's switch away would delete it.
    std::lock_guard<std::mutex> l(g_contexts_lock);
    for (auto& [handle, c] : g_contexts) {
        if (c.app.program == p) c.program_deleted = true;
    }
}

void watch_glBindBuffer(GLenum target, GLuint b) {
    Context* c = t_context;
    if (!c || target != GL_ARRAY_BUFFER) return;
    c->app.array_buffer = b;
    c->buffer_deleted = false;
}

void watch_glDeleteBuffers(int n, const unsigned* names) {
    if (!names) return;
    Context* here = t_context;
    std::lock_guard<std::mutex> l(g_contexts_lock);
    for (int i = 0; i < n; ++i) {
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
    if (Context* c = t_context) c->app.vao = v;
}
void watch_glBindVertexArrayOES(GLuint v) { watch_glBindVertexArray(v); }

// Vertex arrays and framebuffers are the context's own: deleting the bound one binds 0.
void watch_glDeleteVertexArrays(GLsizei n, const GLuint* names) {
    Context* c = t_context;
    for (GLsizei i = 0; c && names && i < n; ++i) {
        if (names[i] && names[i] == c->app.vao) c->app.vao = 0;
    }
}
void watch_glDeleteVertexArraysOES(GLsizei n, const GLuint* names) { watch_glDeleteVertexArrays(n, names); }

void watch_glBindFramebuffer(GLenum target, GLuint f) {
    Context* c = t_context;
    // GL_FRAMEBUFFER binds both the drawn and the read one; GL_READ_FRAMEBUFFER is not drawn to.
    if (c && (target == GL_FRAMEBUFFER || target == GL_DRAW_FRAMEBUFFER)) c->app.framebuffer = f;
}

void watch_glDeleteFramebuffers(GLsizei n, const GLuint* names) {
    Context* c = t_context;
    for (GLsizei i = 0; c && names && i < n; ++i) {
        if (names[i] && names[i] == c->app.framebuffer) c->app.framebuffer = 0;
    }
}

void watch_glViewport(GLint x, GLint y, GLsizei w, GLsizei h) {
    Context* c = t_context;
    // A negative size is an error that changes nothing.
    if (!c || w < 0 || h < 0) return;
    c->app.viewport[0] = x;
    c->app.viewport[1] = y;
    c->app.viewport[2] = w;
    c->app.viewport[3] = h;
}

void watch_glEnable(GLenum cap) {
    if (Context* c = t_context) {
        if (bool* b = capability(c->app, cap)) *b = true;
    }
}

void watch_glDisable(GLenum cap) {
    if (Context* c = t_context) {
        if (bool* b = capability(c->app, cap)) *b = false;
    }
}

void watch_glBlendFuncSeparate(GLenum src_rgb, GLenum dst_rgb, GLenum src_alpha, GLenum dst_alpha) {
    Context* c = t_context;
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
    Context* c = t_context;
    if (!c) return;
    if (known_equation(mode) || advanced_equation(mode)) c->app.eq_rgb = c->app.eq_alpha = mode;
    else c->known = false;
}

void watch_glBlendEquationSeparate(GLenum rgb, GLenum alpha) {
    Context* c = t_context;
    if (!c) return;
    if (known_equation(rgb) && known_equation(alpha)) {
        c->app.eq_rgb = rgb;
        c->app.eq_alpha = alpha;
    } else {
        c->known = false;
    }
}

void watch_glColorMask(GLboolean r, GLboolean g, GLboolean b, GLboolean a) {
    if (Context* c = t_context) {
        c->app.mask[0] = r;
        c->app.mask[1] = g;
        c->app.mask[2] = b;
        c->app.mask[3] = a;
    }
}

// Transform feedback: begun until ended, paused or not. A failed begin only keeps the overlay away until the end.
void watch_glBeginTransformFeedback(GLenum) {
    if (Context* c = t_context) c->app.feedback = true;
}
void watch_glEndTransformFeedback() {
    if (Context* c = t_context) c->app.feedback = false;
}
void watch_glPauseTransformFeedback() {}
void watch_glResumeTransformFeedback() {}
// Another transform feedback object, begun or not: read again.
void watch_glBindTransformFeedback(GLenum, GLuint) {
    if (Context* c = t_context) c->known = false;
}

void watch_indexed_state() {
    if (Context* c = t_context) c->indexed = true;
}

// ---- the overlay

namespace {

// After a JNI call that may throw: the exception cleared, since the app's next JNI call must not find it, and false.
bool no_exception(JNIEnv* e) {
    if (!e->ExceptionCheck()) return true;
    e->ExceptionClear();
    return false;
}

// The display's density and size: Resources.getSystem().getDisplayMetrics(), from any thread attached to the VM. And
// the status bar's height, the system's own dimension.
void read_display(JNIEnv* e) {
    jclass resources = e->FindClass("android/content/res/Resources");
    if (!no_exception(e) || !resources) return;
    jmethodID get_system = e->GetStaticMethodID(resources, "getSystem", "()Landroid/content/res/Resources;");
    jmethodID get_metrics = no_exception(e) ? e->GetMethodID(resources, "getDisplayMetrics", "()Landroid/util/DisplayMetrics;") : nullptr;
    jmethodID get_id = no_exception(e) ? e->GetMethodID(resources, "getIdentifier", "(Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;)I") : nullptr;
    jmethodID get_size = no_exception(e) ? e->GetMethodID(resources, "getDimensionPixelSize", "(I)I") : nullptr;
    if (!no_exception(e) || !get_system || !get_metrics || !get_id || !get_size) return;
    jobject system = e->CallStaticObjectMethod(resources, get_system);
    if (!no_exception(e) || !system) return;
    jobject metrics = e->CallObjectMethod(system, get_metrics);
    if (no_exception(e) && metrics) {
        jclass mc = e->GetObjectClass(metrics);
        jfieldID density = e->GetFieldID(mc, "density", "F");
        jfieldID width = no_exception(e) ? e->GetFieldID(mc, "widthPixels", "I") : nullptr;
        jfieldID height = no_exception(e) ? e->GetFieldID(mc, "heightPixels", "I") : nullptr;
        if (no_exception(e) && density && width && height) {
            g_density = e->GetFloatField(metrics, density);
            const int w = e->GetIntField(metrics, width), h = e->GetIntField(metrics, height);
            g_screen_short = std::min(w, h);
            g_screen_portrait = h >= w;
        }
    }
    jstring name = e->NewStringUTF("status_bar_height"), type = e->NewStringUTF("dimen"), package = e->NewStringUTF("android");
    const jint id = name && type && package ? e->CallIntMethod(system, get_id, name, type, package) : 0;
    if (no_exception(e) && id) {
        g_status_bar = e->CallIntMethod(system, get_size, id);
        if (!no_exception(e)) g_status_bar = 0;
    }
}

// The camera cut-out's safe insets (Display.getCutout, Android 10 and later), through the application's window manager:
// the box keeps clear of a cut-out in a top corner, which the status bar's own height does not cover. The application
// comes from ActivityThread.currentApplication, the one way without an activity; where that is refused, the box goes by
// the status bar alone.
void read_cutout(JNIEnv* e) {
    jclass thread = e->FindClass("android/app/ActivityThread");
    if (!no_exception(e) || !thread) return;
    jmethodID current = e->GetStaticMethodID(thread, "currentApplication", "()Landroid/app/Application;");
    if (!no_exception(e) || !current) return;
    jobject app = e->CallStaticObjectMethod(thread, current);
    if (!no_exception(e) || !app) return;
    jclass context = e->FindClass("android/content/Context");
    jmethodID service = no_exception(e) && context ? e->GetMethodID(context, "getSystemService", "(Ljava/lang/String;)Ljava/lang/Object;") : nullptr;
    if (!no_exception(e) || !service) return;
    jstring window = e->NewStringUTF("window");
    jobject manager = window ? e->CallObjectMethod(app, service, window) : nullptr;
    if (!no_exception(e) || !manager) return;
    jclass wm = e->FindClass("android/view/WindowManager");
    jmethodID display_of = no_exception(e) && wm ? e->GetMethodID(wm, "getDefaultDisplay", "()Landroid/view/Display;") : nullptr;
    if (!no_exception(e) || !display_of) return;
    jobject display = e->CallObjectMethod(manager, display_of);
    if (!no_exception(e) || !display) return;
    jclass display_class = e->FindClass("android/view/Display");
    jmethodID cutout_of = no_exception(e) && display_class ? e->GetMethodID(display_class, "getCutout", "()Landroid/view/DisplayCutout;") : nullptr;
    // Before Android 10 there is no getCutout: phones of then have their cut-out inside the status bar.
    if (!no_exception(e) || !cutout_of) return;
    jobject cutout = e->CallObjectMethod(display, cutout_of);
    if (!no_exception(e) || !cutout) return;
    jclass cc = e->GetObjectClass(cutout);
    const char* sides[4] = {"getSafeInsetLeft", "getSafeInsetTop", "getSafeInsetRight", "getSafeInsetBottom"};
    for (int i = 0; i < 4; ++i) {
        jmethodID m = e->GetMethodID(cc, sides[i], "()I");
        if (!no_exception(e) || !m) return;
        g_cutout[i] = e->CallIntMethod(cutout, m);
        if (!no_exception(e)) g_cutout[i] = 0;
    }
}

// The insets the box keeps clear of, at the left and the top, in surface pixels. A cut-out read with the display the
// other way round may be at either side now: the larger inset of the two sides it could have turned to.
void insets(int width, int height, float& left, float& top) {
    const bool turned = (height >= width) != g_screen_portrait;
    const int l = g_cutout[0], t = g_cutout[1], r = g_cutout[2], b = g_cutout[3];
    const float scale = surface_scale(width, height);
    left = static_cast<float>(turned ? std::max(t, b) : std::max(l, r)) * scale;
    top = static_cast<float>(std::max(g_status_bar, turned ? std::max(l, r) : std::max(t, b))) * scale;
}

}  // namespace

void hud_init(JNIEnv* e) {
    g_on = setting_on("hud", false);
    g_gl_watch = g_on;
    // A test aid: costs two reads of the driver's state a frame, the round trips the overlay otherwise avoids.
    g_check = g_on && setting_on("hudcheck", false);
    if (!g_on) return;
    if (e) {
        read_display(e);
        read_cutout(e);
    }
    log("arm32: hud: on (density %.2f, display %d px across, status bar %d px, cut-out insets %d %d %d %d)", static_cast<double>(g_density),
        g_screen_short, g_status_bar, g_cutout[0], g_cutout[1], g_cutout[2], g_cutout[3]);
}

void hud_context_created(EGLContext c) {
    if (!g_on || c == EGL_NO_CONTEXT) return;
    std::lock_guard<std::mutex> l(g_contexts_lock);
    // In place (its atomics cannot be copied), where a thread's pointer may still find it.
    Context& record = g_contexts[c];
    record.~Context();
    new (&record) Context();
}

void hud_context_current(EGLContext c) {
    if (!g_on) return;
    if (c == EGL_NO_CONTEXT) {
        t_context = nullptr;
        return;
    }
    std::lock_guard<std::mutex> l(g_contexts_lock);
    t_context = &g_contexts[c];
}

void hud_before_swap(EGLDisplay d, EGLSurface s) {
    if (!g_on || !s) return;
    const Gl* g = gl();
    Context* c = t_context;
    if (!g || !c) return;
    const std::int64_t start = now_ns();
    std::lock_guard<std::mutex> l(g_lock);
    g_frames_seen.add(start);
    static bool said_indexed = false, said_program = false, said_buffer = false;
    if (c->indexed) return skipped(said_indexed, "the app blends draw buffers each their own way");
    EGLint width = 0, height = 0;
    if (!g->QuerySurface(d, s, EGL_WIDTH, &width) || !g->QuerySurface(d, s, EGL_HEIGHT, &height) || !prepare(*g, *c)) return;
    if (!c->known) {
        read_state(*g, *c, c->app);
        c->known = true;
    }
    // Recording transform feedback would capture the overlay's triangles; a deleted program or buffer would go with
    // the switch to the overlay's. Those frames go without it.
    if (c->app.feedback) return;
    if (c->program_deleted) return skipped(said_program, "the app draws with a program it deleted");
    if (c->buffer_deleted) return skipped(said_buffer, "the app has a deleted buffer bound");
    update_text(start);
    HudInput in;
    in.surface_width = width;
    in.surface_height = height;
    in.px_per_dp = px_per_dp(width, height);
    insets(width, height, in.left_inset, in.top_inset);
    in.top = g_top;
    in.bottom = g_bottom;
    const float rate = app_frame_rate();
    in.target_ms = rate > 0 ? 1000.0f / rate : 0;
    if (!g_generation || !same(in, g_shown)) {
        g_box = hud_layout(in, g_vertices);
        g_shown = in;
        ++g_generation;
    }
    if (g_vertices.empty()) return;
    // The columns' heights, every frame (a 96th float pads the last vec4).
    float bars[kBarSlots * 4] = {};
    hud_bars(g_frames_seen.times(), start, in.target_ms, g_box, bars);
    std::int64_t checking = g_check ? check_state(*g, *c, g_differ_before, "before drawing") : 0;
    set_ours(*g, *c, c->app, width, height);
    const bool send = c->generation != g_generation;
    if (send) {
        // New shapes: the vertices (a new store, so that the driver need not wait for a frame still drawing from the
        // old one) and the uniforms that go with them. The program keeps its uniforms from frame to frame.
        g->BindBuffer(GL_ARRAY_BUFFER, c->buffers[0]);
        g->BufferData(GL_ARRAY_BUFFER, static_cast<GLsizeiptr>(g_vertices.size() * sizeof(HudVertex)), g_vertices.data(), GL_STREAM_DRAW);
        g->Uniform2f(c->scale, 2.0f / static_cast<float>(width), -2.0f / static_cast<float>(height));
        g->Uniform1f(c->baseline, g_box.chart_bottom);
        g->Uniform4f(c->late, kHudLate.r / 255.0f, kHudLate.g / 255.0f, kHudLate.b / 255.0f, kHudLate.a / 255.0f);
        c->generation = g_generation;
    }
    g->Uniform4fv(c->bars, kBarSlots, bars);
    if (!c->attributes) {
        // Kept in the overlay's vertex array object, with the buffers they read from (the first frame in a context
        // sends the shapes, so its buffer is bound): whole pixels as shorts (the shader takes them as floats), colours
        // as bytes in 0..1.
        g->VertexAttribPointer(0, 2, GL_SHORT, GL_FALSE, sizeof(HudVertex), reinterpret_cast<const void*>(offsetof(HudVertex, x)));
        g->VertexAttribPointer(1, 4, GL_UNSIGNED_BYTE, GL_TRUE, sizeof(HudVertex), reinterpret_cast<const void*>(offsetof(HudVertex, r)));
        g->EnableVertexAttribArray(0);
        g->EnableVertexAttribArray(1);
        // Two triangles a rectangle, 0 1 2 and 1 3 2 of its corners, for as many as the layout makes: sent once.
        std::vector<GLushort> indices(static_cast<std::size_t>(kHudMaxRects) * 6);
        for (int r = 0; r < kHudMaxRects; ++r) {
            const auto v = static_cast<GLushort>(r * kHudCorners);
            const GLushort quad[6] = {v, static_cast<GLushort>(v + 1), static_cast<GLushort>(v + 2), static_cast<GLushort>(v + 1),
                                      static_cast<GLushort>(v + 3), static_cast<GLushort>(v + 2)};
            std::copy(quad, quad + 6, indices.begin() + r * 6);
        }
        // The element array binding belongs to the vertex array object bound: the overlay's.
        g->BindBuffer(GL_ELEMENT_ARRAY_BUFFER, c->buffers[1]);
        g->BufferData(GL_ELEMENT_ARRAY_BUFFER, static_cast<GLsizeiptr>(indices.size() * sizeof(GLushort)), indices.data(), GL_STATIC_DRAW);
        c->attributes = true;
    }
    const auto rects = static_cast<GLsizei>(g_vertices.size() / kHudCorners);
    g->DrawElements(GL_TRIANGLES, rects * 6, GL_UNSIGNED_SHORT, nullptr);
    set_app(*g, *c, c->app, width, height, send);
    if (g_check) {
        checking += check_state(*g, *c, g_differ_after, "after drawing");
        if (++g_checked == 600) {
            log("arm32: hud: state check: %d frames, %d with the copy unlike the driver's state before drawing, %d after%s%s", g_checked,
                g_differ_before, g_differ_after, g_first_difference.empty() ? "" : "; first: ", g_first_difference.c_str());
            g_checked = g_differ_before = g_differ_after = 0;
            g_first_difference.clear();
        }
    }
    // With stats on, the overlay's cost on the swapping thread every 600 frames (ten seconds at 60 Hz): what it takes
    // from the app's frame time.
    g_cost_ns += now_ns() - start - checking;
    if (++g_cost_frames == 600) {
        if (g_stats) {
            log("stats: hud %.3f ms a frame on the swapping thread, %zu rectangles, laid out %u times", static_cast<double>(g_cost_ns) / g_cost_frames / 1e6,
                g_vertices.size() / kHudCorners, g_generation);
        }
        g_cost_ns = 0;
        g_cost_frames = 0;
    }
}

}  // namespace arm32
