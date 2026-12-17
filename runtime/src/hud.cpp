// The performance overlay (hud.h). It draws with the app's own context into the app's own frame, so it shows what the
// app's frames cost as the display gets them, and it leaves the context exactly as the app had it.
//
// The app's state it knows from the app's own calls (gl_state.h). It never reads the error flag (glGetError would take
// the app's error away).
//
// One program, a vertex buffer, an index buffer and a vertex array object of its own per context, made the first time
// it draws there. Each frame: one array of uniforms (the sparkline's 95 columns) and one draw call; the vertices (about
// 250 rectangles) go to the driver only when the text changes, twice a second, since a buffer upload costs another
// 0.1 ms wait on the emulator. 0.03 ms a frame there in all.
#include "hud.h"

#include "framerate.h"
#include "gl_bridge.h"
#include "gl_state.h"
#include "hud_layout.h"
#include "settings.h"

#ifdef __ANDROID__
#include <sys/system_properties.h>
#endif
#include <algorithm>
#include <chrono>
#include <cstddef>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fcntl.h>
#include <mutex>
#include <unistd.h>
#include <unordered_map>

namespace arm32 {

namespace {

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

// The overlay's objects in one context of the app's (vertex array objects are not shared between contexts).
struct Objects {
    unsigned serial = 0;      // the context's (gl_state.h): another one, and these are gone with the one before
    bool failed = false;      // the overlay cannot draw here (logged once)
    bool attributes = false;  // the vertex array object's attributes and index buffer are set
    GLuint program = 0, buffers[2] = {}, vao = 0;  // buffers: the vertices, the indices
    GLint scale = -1, baseline = -1, late = -1, bars = -1;  // the program's uniforms
    // The shapes (g_shapes) this context's buffer and uniforms hold: they go to the driver only when they change.
    unsigned generation = 0;
};
std::unordered_map<const GlContext*, Objects> g_objects;  // under g_lock

// The overlay's objects in the current context, made the first time it draws there. None of these calls changes
// state the app sees: shaders, programs, buffers and vertex arrays are made without binding them.
bool prepare(const GlHost& g, const GlContext& c, Objects& o) {
    if (o.failed) return false;
    if (o.program) return true;
    o.failed = true;
    const char* version = reinterpret_cast<const char*>(g.GetString(GL_VERSION));
    const char* renderer = reinterpret_cast<const char*>(g.GetString(GL_RENDERER));
    if (c.major < 2) {
        log("arm32: hud: not drawn in an OpenGL ES %s context", version ? version : "?");
        return false;
    }
    // A vertex array object of its own keeps the app's attribute arrays untouched; every ES 3 driver has them and
    // nearly every ES 2 one.
    if (!gl_has_vertex_arrays(g, c.major)) {
        log("arm32: hud: not drawn: this OpenGL ES %d context has no vertex array objects", c.major);
        return false;
    }
    const GLuint program = gl_build_program(g, kVertexShader, kFragmentShader, {"a_pos", "a_colour"});
    if (!program) {
        log("arm32: hud: not drawn: its shaders do not build in this context");
        return false;
    }
    o.program = program;
    o.scale = g.GetUniformLocation(program, "u_scale");
    o.baseline = g.GetUniformLocation(program, "u_baseline");
    o.late = g.GetUniformLocation(program, "u_late");
    o.bars = g.GetUniformLocation(program, "u_bars");
    for (GLuint& name : o.buffers) name = gl_far_name(g.GenBuffers, g.DeleteBuffers);
    c.major >= 3 ? g.GenVertexArrays(1, &o.vao) : g.GenVertexArraysOES(1, &o.vao);
    o.failed = false;
    log("arm32: hud: drawing with %s, %s", renderer ? renderer : "?", version);
    return true;
}

// The state the overlay draws in, from the app's: over the whole window by its colours' alpha, the window's own kept.
GlState drawing_state(const GlState& app, const Objects& o, int w, int h) {
    GlState s = gl_state_plain(app, w, h);
    s.blend = true;
    s.eq_rgb = s.eq_alpha = GL_FUNC_ADD;
    s.src_rgb = kSrcRgb;
    s.dst_rgb = kDstRgb;
    s.src_alpha = kSrcAlpha;
    s.dst_alpha = kDstAlpha;
    s.mask[3] = GL_FALSE;
    s.program = o.program;
    s.vao = o.vao;
    return s;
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
    if (!g_on) return;
    g_gl_watch = true;
    if (e) {
        read_display(e);
        read_cutout(e);
    }
    log("arm32: hud: on (density %.2f, display %d px across, status bar %d px, cut-out insets %d %d %d %d)", static_cast<double>(g_density),
        g_screen_short, g_status_bar, g_cutout[0], g_cutout[1], g_cutout[2], g_cutout[3]);
}

void hud_before_swap(EGLDisplay d, EGLSurface s) {
    if (!g_on || !s) return;
    const GlHost* g = gl_host();
    GlContext* c = gl_state_context();
    if (!g || !c) return;
    const std::int64_t start = now_ns();
    std::lock_guard<std::mutex> l(g_lock);
    g_frames_seen.add(start);
    static bool said_indexed = false, said_program = false, said_buffer = false;
    if (c->indexed) return skipped(said_indexed, "the app blends draw buffers each their own way");
    int width = 0, height = 0;
    if (!egl_surface_size(d, s, &width, &height)) return;
    gl_state_ready(*g, *c);
    Objects& o = g_objects[c];
    if (o.serial != c->serial) o = Objects{c->serial};
    if (!prepare(*g, *c, o)) return;
    // A deleted program or buffer would go with the switch to the overlay's. Those frames go without it.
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
    long long checking = gl_state_check(*g, *c, "before the overlay");
    GlState now = c->app;
    GlState ours = drawing_state(now, o, width, height);
    const bool send = o.generation != g_generation;
    // The array buffer too when the shapes are sent.
    if (send) ours.array_buffer = o.buffers[0];
    gl_state_change(*g, *c, now, ours);
    if (send) {
        // New shapes: the vertices (a new store, so that the driver need not wait for a frame still drawing from the
        // old one) and the uniforms that go with them. The program keeps its uniforms from frame to frame.
        g->BufferData(GL_ARRAY_BUFFER, static_cast<GLsizeiptr>(g_vertices.size() * sizeof(HudVertex)), g_vertices.data(), GL_STREAM_DRAW);
        g->Uniform2f(o.scale, 2.0f / static_cast<float>(width), -2.0f / static_cast<float>(height));
        g->Uniform1f(o.baseline, g_box.chart_bottom);
        g->Uniform4f(o.late, kHudLate.r / 255.0f, kHudLate.g / 255.0f, kHudLate.b / 255.0f, kHudLate.a / 255.0f);
        o.generation = g_generation;
    }
    g->Uniform4fv(o.bars, kBarSlots, bars);
    if (!o.attributes) {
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
        g->BindBuffer(GL_ELEMENT_ARRAY_BUFFER, o.buffers[1]);
        g->BufferData(GL_ELEMENT_ARRAY_BUFFER, static_cast<GLsizeiptr>(indices.size() * sizeof(GLushort)), indices.data(), GL_STATIC_DRAW);
        o.attributes = true;
    }
    const auto rects = static_cast<GLsizei>(g_vertices.size() / kHudCorners);
    g->DrawElements(GL_TRIANGLES, rects * 6, GL_UNSIGNED_SHORT, nullptr);
    gl_state_change(*g, *c, now, c->app);
    checking += gl_state_check(*g, *c, "after the overlay");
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
