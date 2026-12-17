// The buffer between the app and the screen (own_frame.h): the app's windows, its contexts, and what each context draws
// a window's frames in.
#include "own_frame.h"

#include "host.h"
#include "pacing.h"
#include "settings.h"

#include <EGL/eglext.h>
#include <algorithm>
#include <cstdlib>
#include <mutex>
#include <string>
#include <type_traits>
#include <unordered_map>

namespace arm32 {

bool g_own_frame = false;
thread_local OwnContext* t_own = nullptr;

namespace {

constexpr int kScaleMin = 50, kScaleMax = 200;
Picture g_picture;  // the settings, read once at the start

// The picture's settings, each the default where it is not given or not one of its values.
Picture picture_settings() {
    Picture p;
    const auto percent_setting = [](const char* key, int fallback, int least, int most) {
        const std::string text = setting(key);
        if (text.empty()) return fallback;
        char* end = nullptr;
        const long value = std::strtol(text.c_str(), &end, 10);
        // A property can hold anything, and a word is no 0: brightness=on would leave a black screen.
        if (*end) {
            log("arm32: settings: %s=%s is not a number; taken as unset", key, text.c_str());
            return fallback;
        }
        return static_cast<int>(std::clamp(value, static_cast<long>(least), static_cast<long>(most)));
    };
    p.follows = setting("scale") == "auto";
    if (!p.follows) p.scale = percent_setting("scale", p.scale, kScaleMin, kScaleMax);
    const std::string upscale = setting("upscale"), antialias = setting("antialias");
    if (upscale == "nis") p.upscale = Upscale::kNis;
    if (upscale == "linear") p.upscale = Upscale::kLinear;
    if (antialias == "fxaa") p.antialias = Antialias::kFxaa;
    if (antialias == "smaa") p.antialias = Antialias::kSmaa;
    p.sharpness = percent_setting("sharpness", p.sharpness, 0, 100);
    p.tint = picture_tint(percent_setting("brightness", 100, 0, 200), percent_setting("contrast", 100, 0, 200),
                          percent_setting("saturation", 100, 0, 200));
    return p;
}

// Objects left by a destroyed context whose shared objects live on in others.
struct Orphans {
    unsigned group;
    std::vector<GLuint> textures, renderbuffers, buffers, programs;
};

std::mutex g_lock;  // the three below; what a context holds is its own thread's
// The app's windows by their surfaces. A target keeps its own hold on one, for as long as it has to know that it is gone.
std::unordered_map<EGLSurface, std::shared_ptr<OwnWindow>> g_windows;
// Node-based: a record stays where it is for the threads that point to it. One of a destroyed context starts over when a
// new context takes its address.
std::unordered_map<EGLContext, OwnContext> g_contexts;
std::vector<Orphans> g_orphans;
unsigned g_groups = 0;
// The calling thread's context's record, also where the context draws into its window (t_own is null then).
thread_local OwnContext* t_current = nullptr;
thread_local GpuFence t_drawn;  // own_frame_drawn's

// Under g_lock: a destroyed context's objects, for another context that shares them to delete. Framebuffers and vertex
// arrays are never shared and went with the context, and so did everything else where no other context shares it.
void leave_objects(OwnContext& o) {
    const bool shared = std::any_of(g_contexts.begin(), g_contexts.end(), [&](const auto& entry) {
        return &entry.second != &o && entry.second.group == o.group && !entry.second.gone;
    });
    if (!shared) {
        std::erase_if(g_orphans, [&](const Orphans& x) { return x.group == o.group; });
        o = OwnContext{};
        return;
    }
    Orphans left{o.group, {}, {}, {}, std::move(o.deleted_programs)};
    for (const auto& t : o.targets) {
        for (GLuint name : {t->colour, t->copy}) {
            if (name) left.textures.push_back(name);
        }
        for (const PassTexture& x : t->passes.at) {
            if (x.texture) left.textures.push_back(x.texture);
        }
        for (GLuint name : t->renderbuffers) {
            if (name) left.renderbuffers.push_back(name);
        }
    }
    for (GLuint name : {o.passes.areas, o.passes.filters}) {
        if (name) left.textures.push_back(name);
    }
    if (o.passes.vertices) left.buffers.push_back(o.passes.vertices);
    for (const auto& kind : o.passes.programs) {
        for (const PassProgram& p : kind) {
            if (p.program) left.programs.push_back(p.program);
        }
    }
    g_orphans.push_back(std::move(left));
    o = OwnContext{};
}

// Deletes what contexts that are gone left to this one's group.
void delete_orphans(const GlHost& g, OwnContext& o) {
    std::vector<Orphans> mine;
    {
        std::lock_guard<std::mutex> l(g_lock);
        const auto others = std::stable_partition(g_orphans.begin(), g_orphans.end(), [&](const Orphans& x) { return x.group != o.group; });
        mine.assign(std::make_move_iterator(others), std::make_move_iterator(g_orphans.end()));
        g_orphans.erase(others, g_orphans.end());
    }
    for (const Orphans& x : mine) {
        g.DeleteTextures(static_cast<GLsizei>(x.textures.size()), x.textures.data());
        g.DeleteRenderbuffers(static_cast<GLsizei>(x.renderbuffers.size()), x.renderbuffers.data());
        g.DeleteBuffers(static_cast<GLsizei>(x.buffers.size()), x.buffers.data());
        // At the next swap, and later while one of them is current in a context.
        o.deleted_programs.insert(o.deleted_programs.end(), x.programs.begin(), x.programs.end());
    }
}

void delete_target(const GlHost& g, OwnTarget& t) {
    for (GLuint name : {t.framebuffer, t.resolved, t.copy_framebuffer}) {
        if (name) g.DeleteFramebuffers(1, &name);
    }
    for (GLuint name : {t.colour, t.copy}) {
        if (name) g.DeleteTextures(1, &name);
    }
    g.DeleteRenderbuffers(3, t.renderbuffers);
    for (const PassTexture& x : t.passes.at) {
        if (!x.texture) continue;
        g.DeleteFramebuffers(1, &x.framebuffer);
        g.DeleteTextures(1, &x.texture);
    }
}

// The format the window's colours have, or the nearest one that can be drawn to.
TextureFormat colour_format(const OwnWindow& w, bool exact) {
    if (w.srgb) return {GL_SRGB8_ALPHA8, GL_RGBA, GL_UNSIGNED_BYTE};
    if (exact && !w.alpha && w.green <= 6) return {GL_RGB565, GL_RGB, GL_UNSIGNED_SHORT_5_6_5};
    // Without alpha where the window has none: blending by the window's own alpha then finds 1 there.
    if (exact && !w.alpha) return {GL_RGB8, GL_RGB, GL_UNSIGNED_BYTE};
    return {GL_RGBA8, GL_RGBA, GL_UNSIGNED_BYTE};
}

// A framebuffer with the texture `colour` alone.
GLuint framebuffer_of(const GlHost& g, const GlContext& c, GlState& now, GLuint colour) {
    const GLuint name = gl_far_name(g.GenFramebuffers, g.DeleteFramebuffers);
    GlState to = now;
    to.framebuffer = name;
    gl_state_change(g, c, now, to);
    g.FramebufferTexture2D(c.major >= 3 ? GL_DRAW_FRAMEBUFFER : GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, colour, 0);
    return name;
}

// Fills in the target's objects; false when the driver cannot draw to them.
bool build(const GlHost& g, const GlContext& c, OwnTarget& t, GlState& now, bool exact) {
    const OwnWindow& w = *t.window;
    const GLenum target = c.major >= 3 ? GL_DRAW_FRAMEBUFFER : GL_FRAMEBUFFER;
    t.format = colour_format(w, exact);
    // Of the window's size and unfiltered, each pixel goes to the window as it is: a linear read at its middle is off by a rounding.
    const bool as_it_is = t.scale.same_size() && g_picture.antialias == Antialias::kOff;
    t.colour = passes_texture(g, c, now, t.scale.w, t.scale.h, t.format, as_it_is ? GL_NEAREST : GL_LINEAR);
    t.encoded = w.srgb && c.srgb_as_stored;
    GLint most = 0;
    if (w.samples > 1) g.GetIntegerv(GL_MAX_SAMPLES, &most);
    const GLsizei samples = std::min(w.samples, static_cast<int>(most));
    // Samples that the GPU keeps in its tiles and that never reach memory: as a window's are.
    const bool in_tiles = samples > 1 && g.FramebufferTexture2DMultisampleEXT && g.RenderbufferStorageMultisampleEXT &&
                          gl_has_extension(g, "GL_EXT_multisampled_render_to_texture");
    const bool in_memory = samples > 1 && !in_tiles && c.major >= 3;
    t.framebuffer = framebuffer_of(g, c, now, t.colour);
    GLint bound = 0;
    g.GetIntegerv(GL_RENDERBUFFER_BINDING, &bound);
    const auto attach = [&](GLuint& name, GLenum storage, std::initializer_list<GLenum> points) {
        name = gl_far_name(g.GenRenderbuffers, g.DeleteRenderbuffers);
        g.BindRenderbuffer(GL_RENDERBUFFER, name);
        if (in_tiles) g.RenderbufferStorageMultisampleEXT(GL_RENDERBUFFER, samples, storage, t.scale.w, t.scale.h);
        else if (in_memory) g.RenderbufferStorageMultisample(GL_RENDERBUFFER, samples, storage, t.scale.w, t.scale.h);
        else g.RenderbufferStorage(GL_RENDERBUFFER, storage, t.scale.w, t.scale.h);
        for (GLenum point : points) g.FramebufferRenderbuffer(target, point, GL_RENDERBUFFER, name);
    };
    if (in_tiles) {
        g.FramebufferTexture2DMultisampleEXT(target, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, t.colour, 0, samples);
    } else if (in_memory) {
        // The texture gets the samples' mean from a framebuffer of its own.
        t.resolved = t.framebuffer;
        t.framebuffer = gl_far_name(g.GenFramebuffers, g.DeleteFramebuffers);
        GlState to = now;
        to.framebuffer = t.framebuffer;
        gl_state_change(g, c, now, to);
        attach(t.renderbuffers[0], t.format.internal, {GL_COLOR_ATTACHMENT0});
    }
    // As deep as the window's, and none where it has none: a depth test without a depth buffer passes.
    if (w.depth && w.stencil && (c.major >= 3 || gl_has_extension(g, "GL_OES_packed_depth_stencil"))) {
        attach(t.renderbuffers[1], GL_DEPTH24_STENCIL8, {GL_DEPTH_ATTACHMENT, GL_STENCIL_ATTACHMENT});
    } else {
        const bool deep = w.depth > 16 && (c.major >= 3 || gl_has_extension(g, "GL_OES_depth24"));
        if (w.depth) attach(t.renderbuffers[1], deep ? GL_DEPTH_COMPONENT24 : GL_DEPTH_COMPONENT16, {GL_DEPTH_ATTACHMENT});
        if (w.stencil) attach(t.renderbuffers[2], GL_STENCIL_INDEX8, {GL_STENCIL_ATTACHMENT});
    }
    const bool complete = g.CheckFramebufferStatus(target) == GL_FRAMEBUFFER_COMPLETE;
    g.BindRenderbuffer(GL_RENDERBUFFER, static_cast<GLuint>(bound));
    return complete;
}

// The scale the next frame is to have, in percent.
int wanted_percent() { return g_picture.follows ? pacing_render_scale() : g_picture.scale; }

// The target the context draws `window`'s frames in at a scale of `wanted` percent, made or made again where that or the
// window's size asks for it; null when that cannot be.
OwnTarget* target_for(const GlHost& g, OwnContext& o, const std::shared_ptr<OwnWindow>& window, EGLDisplay d, int wanted) {
    int width = 0, height = 0;
    if (!egl_surface_size(d, window->surface, &width, &height) || width < 1 || height < 1) return nullptr;
    const GlContext& c = *o.gl;
    const auto kept = std::find_if(o.targets.begin(), o.targets.end(), [&](const auto& t) { return t->window == window; });
    if (kept != o.targets.end() && (*kept)->percent == wanted && (*kept)->scale.app_w == width && (*kept)->scale.app_h == height) return kept->get();
    // Never larger than the driver takes.
    GLint most = 2048;
    g.GetIntegerv(GL_MAX_TEXTURE_SIZE, &most);
    const int percent = std::clamp(std::min(wanted, static_cast<int>(100LL * most / std::max(width, height))), kScaleMin, kScaleMax);
    if (kept != o.targets.end()) {
        // Not to be taken for the one made next, which may be at the same address.
        if (o.draw == kept->get()) o.draw = o.read = nullptr;
        delete_target(g, **kept);
        o.targets.erase(kept);
    }
    GlState now = o.gl->app;
    // The framebuffer that was bound may be the one just deleted.
    now.framebuffer = now.read_framebuffer = 0;
    g.BindFramebuffer(GL_FRAMEBUFFER, 0);
    const GlState before = now;
    auto t = std::make_unique<OwnTarget>();
    t->window = window;
    t->percent = wanted;
    t->scale = {width, height, frame_side(width, percent), frame_side(height, percent)};
    bool built = passes_prepare(g, c, o.passes, now) && build(g, c, *t, now, true);
    if (!built && t->colour) {
        // An OpenGL ES 2 driver need not draw to every kind of texture; it does to this one.
        delete_target(g, *t);
        const FrameScale scale = t->scale;
        *t = OwnTarget{};
        t->window = window;
        t->percent = wanted;
        t->scale = scale;
        // The deleted framebuffer was bound.
        now.framebuffer = 0;
        built = build(g, c, *t, now, false);
    }
    gl_state_change(g, c, now, before);
    // The copy of the app's state says what is bound now; own_bind brings back what should be.
    watch_glBindFramebuffer(GL_FRAMEBUFFER, 0);
    // An error of these calls is not one for the app to find.
    for (int i = 0; i < 8 && g.GetError() != GL_NO_ERROR; ++i) {
    }
    if (!built) {
        delete_target(g, *t);
        log("arm32: picture: this OpenGL ES %d context cannot draw to a buffer of the runtime's: its frames stay as they are", c.major);
        o.usable = false;
        own_programs_plain(g, o);
        return nullptr;
    }
    // Not for the one that the passes are tried with.
    if (wanted == wanted_percent()) log("arm32: picture: a window of %d x %d drawn at %d x %d (%d %%) in OpenGL ES %d.%d", width, height, t->scale.w, t->scale.h, percent, c.major, c.minor);
    o.targets.push_back(std::move(t));
    return o.targets.back().get();
}

}  // namespace

// ---- the start

bool own_frame_scales() { return g_picture.follows || g_picture.scale != 100; }

void own_frame_init() {
    g_picture = picture_settings();
    // A test aid (README.md): the frames take the way through the buffer with nothing changed on it.
    g_own_frame = g_picture.follows || !g_picture.plain(g_picture.scale) || setting_on("ownframe", false);
    if (!g_own_frame) return;
    g_gl_watch = g_gl_watch_textures = true;
}

// ---- windows and contexts, from the EGL bridge

void own_frame_window_surface(EGLDisplay d, EGLConfig config, EGLSurface s, const EGLint* asked) {
    if (!g_own_frame || !s) return;
    static auto get = reinterpret_cast<decltype(::eglGetConfigAttrib)*>(gl_proc("eglGetConfigAttrib"));
    auto w = std::make_shared<OwnWindow>();
    w->surface = s;
    const auto read = [&](EGLint what, int& into) {
        EGLint v = 0;
        if (get && get(d, config, what, &v)) into = v;
    };
    read(EGL_RED_SIZE, w->red);
    read(EGL_GREEN_SIZE, w->green);
    read(EGL_BLUE_SIZE, w->blue);
    read(EGL_ALPHA_SIZE, w->alpha);
    read(EGL_DEPTH_SIZE, w->depth);
    read(EGL_STENCIL_SIZE, w->stencil);
    read(EGL_SAMPLES, w->samples);
    for (; asked && asked[0] != EGL_NONE; asked += 2) {
        if (asked[0] == EGL_GL_COLORSPACE_KHR) w->srgb = asked[1] == EGL_GL_COLORSPACE_SRGB_KHR;
    }
    std::lock_guard<std::mutex> l(g_lock);
    g_windows.erase(s);
    if (w->red > 8 || w->green > 8 || w->blue > 8) {
        log("arm32: picture: a window with more than 8 bits a colour: its frames stay as they are");
        return;
    }
    g_windows[s] = std::move(w);
}

void own_frame_surface_destroyed(EGLSurface s) {
    if (!g_own_frame) return;
    std::lock_guard<std::mutex> l(g_lock);
    const auto at = g_windows.find(s);
    if (at == g_windows.end()) return;
    // The contexts that drew to it delete their targets when they are next made current.
    at->second->gone = true;
    g_windows.erase(at);
}

bool own_frame_window(EGLSurface s) {
    if (!g_own_frame) return false;
    std::lock_guard<std::mutex> l(g_lock);
    return g_windows.count(s) != 0;
}

void own_frame_preserve(EGLSurface s, bool preserve) {
    if (!g_own_frame) return;
    std::lock_guard<std::mutex> l(g_lock);
    if (const auto at = g_windows.find(s); at != g_windows.end()) at->second->preserved = preserve;
}

void own_frame_context_created(EGLContext c, EGLContext share) {
    if (!g_own_frame || c == EGL_NO_CONTEXT) return;
    std::lock_guard<std::mutex> l(g_lock);
    const auto with = g_contexts.find(share);
    const unsigned group = share != EGL_NO_CONTEXT && with != g_contexts.end() ? with->second.group : ++g_groups;
    OwnContext& o = g_contexts[c];
    o = OwnContext{};
    o.group = group;
}

void own_frame_context_destroyed(EGLContext c) {
    if (!g_own_frame) return;
    std::lock_guard<std::mutex> l(g_lock);
    const auto at = g_contexts.find(c);
    if (at == g_contexts.end()) return;
    // Still current somewhere, it lives on until it no longer is.
    at->second.gone = true;
    if (!at->second.current) leave_objects(at->second);
}

void own_frame_current(EGLDisplay d, EGLSurface draw, EGLSurface read, EGLContext c) {
    if (!g_own_frame) return;
    std::shared_ptr<OwnWindow> window;
    {
        std::lock_guard<std::mutex> l(g_lock);
        OwnContext* const before = t_current;
        t_current = c == EGL_NO_CONTEXT ? nullptr : &g_contexts[c];
        if (before && before != t_current) {
            before->current = false;
            if (before->gone) leave_objects(*before);
        }
        t_own = nullptr;
        if (!t_current) return;
        t_current->current = true;
        if (const auto at = g_windows.find(draw); at != g_windows.end()) window = at->second;
    }
    const GlHost* g = gl_host();
    OwnContext& o = *t_current;
    o.gl = gl_state_context();
    if (!g || !o.gl || !o.usable) return;
    gl_state_ready(*g, *o.gl);
    if (o.gl->major < 2 || !gl_has_vertex_arrays(*g, o.gl->major)) {
        o.usable = false;
        log("arm32: picture: an OpenGL ES %d context%s: its frames stay as they are", o.gl->major, o.gl->major < 2 ? "" : " without vertex array objects");
        return;
    }
    if (!o.started) {
        o.started = true;
        // What the context began with: the first surface's size.
        const GlState& s = o.gl->app;
        o.viewport = {s.viewport[0], s.viewport[1], s.viewport[2], s.viewport[3]};
        GLint box[4] = {};
        g->GetIntegerv(GL_SCISSOR_BOX, box);
        o.scissor = {box[0], box[1], box[2], box[3]};
        g->GetFloatv(GL_LINE_WIDTH, &o.line_width);
    }
    delete_orphans(*g, o);
    // Targets of windows that are gone, but for one that is still the current surface.
    o.window = window;
    o.draw = o.read = nullptr;
    for (auto at = o.targets.begin(); at != o.targets.end();) {
        if (!(*at)->window->gone) {
            ++at;
            continue;
        }
        delete_target(*g, **at);
        at = o.targets.erase(at);
    }
    if (window && g_picture.follows && !o.tried) {
        // A frame with fewer pixels goes through the passes once, while the app loads and nothing has been drawn: the
        // driver builds their shaders now, and not in the scene that first needs them.
        o.tried = true;
        o.draw = target_for(*g, o, window, d, kScaleMin);
        t_own = &o;
        own_frame_finish(d, draw);
        t_own = nullptr;
    }
    if (window && o.usable) o.draw = target_for(*g, o, window, d, wanted_percent());
    // Reading from another surface than the one drawn to stays with the driver.
    o.reads = read == draw;
    o.read = o.reads ? o.draw : nullptr;
    own_bind(*g, o, GL_FRAMEBUFFER);
    own_apply(*g, o, true);
    if (o.usable) t_own = &o;
}

// ---- a frame's end

void own_frame_finish(EGLDisplay d, EGLSurface s) {
    OwnContext* const o = t_own;
    if (!o || !o->draw || o->draw->window->surface != s) return;
    const GlHost& g = *gl_host();
    GlContext& c = *o->gl;
    OwnTarget& t = *o->draw;
    gl_state_ready(g, c);
    gl_state_check(g, c, "before the picture");
    // The window may have turned since its frame was begun; the frame goes over all of it.
    int w = t.scale.app_w, h = t.scale.app_h;
    egl_surface_size(d, s, &w, &h);
    GlState now = c.app;
    OwnDrawing drawing(g, c, now);
    GlState to = now;
    to.framebuffer = t.framebuffer;
    gl_state_change(g, c, now, to);
    // After a swap the window's own depth and stencil are gone too.
    gl_discard(g, c, {GL_DEPTH_ATTACHMENT, GL_STENCIL_ATTACHMENT});
    own_resolve(g, *o, t, now);
    if (g_picture.follows || g_stats) t_drawn = GpuFence(d);
    // Between the passes the colours keep the precision that their storage has.
    const bool converted = t.format.internal == GL_SRGB8_ALPHA8 && !t.encoded && c.major >= 3;
    const TextureFormat between{converted ? static_cast<GLenum>(GL_SRGB8_ALPHA8) : static_cast<GLenum>(GL_RGBA8), GL_RGBA, GL_UNSIGNED_BYTE};
    passes_to_window(g, c, o->passes, t.passes, now, g_picture, {t.colour, t.scale, between, t.encoded}, w, h);
    drawing.end();
    gl_state_change(g, c, now, c.app);
    // The colours as well, unless the app asked to find them again after the swap.
    if (!t.window->preserved && own_drawn(*o) == t.framebuffer) {
        gl_discard(g, c, {GL_COLOR_ATTACHMENT0});
    }
    gl_state_check(g, c, "after the picture");
}

void own_frame_swapped(EGLDisplay d, EGLSurface s) {
    OwnContext* const o = t_own;
    if (!o || !o->window || o->window->surface != s) return;
    own_delete_programs(*gl_host(), *o);
    OwnTarget* const t = target_for(*gl_host(), *o, o->window, d, wanted_percent());
    if (t && t == o->draw) return;
    // Another size, another buffer, and what was set for the old one again.
    o->draw = t;
    o->read = o->reads ? t : nullptr;
    own_bind(*gl_host(), *o, GL_FRAMEBUFFER);
    own_apply(*gl_host(), *o, true);
    if (!o->usable) t_own = nullptr;
}

GpuFence own_frame_drawn() { return std::move(t_drawn); }

bool own_frame_follows(EGLSurface s) {
    const OwnContext* const o = t_own;
    // An app that asked to find its colours again after a swap would not find them in a new buffer.
    return g_picture.follows && o && o->window && o->window->surface == s && !o->window->preserved;
}

// ---- for the app's calls

namespace {
// The calls that set a blending and a mask for one draw buffer: OpenGL ES 3.2's own, or those of an extension, with its
// letters at their end.
IndexedCalls indexed_calls(const std::string& letters) {
    const auto get = [&](auto*& call, const char* name) { call = reinterpret_cast<std::remove_reference_t<decltype(call)>>(gl_proc((name + letters).c_str())); };
    IndexedCalls x;
    get(x.enable, "glEnablei");
    get(x.disable, "glDisablei");
    get(x.mask, "glColorMaski");
    get(x.enabled, "glIsEnabledi");
    return x;
}

// Those of the current context, which the app has used; null where that cannot be.
const IndexedCalls* indexed_calls(const GlHost& g, const GlContext& c) {
    if (!c.indexed || c.major < 3 || !g.GetIntegeri_v) return nullptr;
    static const IndexedCalls own = indexed_calls("");
    const IndexedCalls* calls = &own;
    if (c.major == 3 && c.minor < 2) {
        static const IndexedCalls added = indexed_calls(gl_has_extension(g, "GL_EXT_draw_buffers_indexed") ? "EXT" : "OES");
        calls = &added;
    }
    return calls->enable && calls->disable && calls->mask && calls->enabled ? calls : nullptr;
}
}  // namespace

OwnDrawing::OwnDrawing(const GlHost& g, const GlContext& c, GlState& now) : c_(c), now_(now), each_(indexed_calls(g, c)) {
    GlState to = now;
    to.feedback = false;
    gl_state_change(g, c, now, to);
    if (!each_) return;
    // Not kept in the copy of the app's state: read here.
    blended_ = each_->enabled(GL_BLEND, 0);
    GLint mask[4] = {1, 1, 1, 1};
    g.GetIntegeri_v(GL_COLOR_WRITEMASK, 0, mask);
    std::transform(mask, mask + 4, mask_, [](GLint on) { return static_cast<GLboolean>(on ? GL_TRUE : GL_FALSE); });
    if (blended_) each_->disable(GL_BLEND, 0);
    each_->mask(0, GL_TRUE, GL_TRUE, GL_TRUE, GL_TRUE);
    // Set for all of them at once, the app's own for the others would be lost.
    now.blend = false;
    std::fill(now.mask, now.mask + 4, static_cast<GLboolean>(GL_TRUE));
}

void OwnDrawing::end() {
    if (!each_) return;
    if (blended_) each_->enable(GL_BLEND, 0);
    each_->mask(0, mask_[0], mask_[1], mask_[2], mask_[3]);
    now_.blend = c_.app.blend;
    std::copy(c_.app.mask, c_.app.mask + 4, now_.mask);
}

void own_bind(const GlHost& g, OwnContext& o, GLenum target) {
    const GLuint drawn = own_drawn(o), read = own_read(o);
    const auto bind = [&](GLenum which, GLuint name) {
        g.BindFramebuffer(which, name);
        watch_glBindFramebuffer(which, name);
    };
    if (target == GL_FRAMEBUFFER && drawn != read && o.gl->major >= 3) {
        bind(GL_DRAW_FRAMEBUFFER, drawn);
        bind(GL_READ_FRAMEBUFFER, read);
    } else {
        bind(target, target == GL_READ_FRAMEBUFFER ? read : drawn);
    }
}

void own_apply(const GlHost& g, OwnContext& o, bool always) {
    const bool scaled = !o.draw_framebuffer && o.draw && !o.draw->scale.same_size();
    const FrameScale to = scaled ? o.draw->scale : FrameScale{};
    if (!always && to == o.applied) return;
    o.applied = to;
    const FrameBox v = to.box(o.viewport), s = to.box(o.scissor);
    g.Viewport(v.x, v.y, v.w, v.h);
    watch_glViewport(v.x, v.y, v.w, v.h);
    g.Scissor(s.x, s.y, s.w, s.h);
    g.LineWidth(o.line_width * static_cast<float>(to.across()));
    own_program_pixels(g, o);
}

void own_resolve(const GlHost& g, OwnContext& o, OwnTarget& t, GlState& now) {
    if (!t.resolved) return;
    const GlState before = now;
    GlState to = now;
    to.read_framebuffer = t.framebuffer;
    to.framebuffer = t.resolved;
    // A blit keeps to the scissor box.
    to.scissor = false;
    gl_state_change(g, *o.gl, now, to);
    if (t.read_none) g.ReadBuffer(GL_COLOR_ATTACHMENT0);
    g.BlitFramebuffer(0, 0, t.scale.w, t.scale.h, 0, 0, t.scale.w, t.scale.h, GL_COLOR_BUFFER_BIT, GL_NEAREST);
    if (t.read_none) g.ReadBuffer(GL_NONE);
    gl_state_change(g, *o.gl, now, before);
}

bool own_copy(const GlHost& g, OwnContext& o, OwnTarget& t) {
    if (t.copy_framebuffer || t.copy_failed) return !t.copy_failed;
    const GlContext& c = *o.gl;
    GlState now = c.app;
    // Of the format the target itself came to have.
    t.copy = passes_texture(g, c, now, t.scale.app_w, t.scale.app_h, t.format, GL_LINEAR);
    t.copy_framebuffer = framebuffer_of(g, c, now, t.copy);
    t.copy_failed = g.CheckFramebufferStatus(c.major >= 3 ? GL_DRAW_FRAMEBUFFER : GL_FRAMEBUFFER) != GL_FRAMEBUFFER_COMPLETE;
    gl_state_change(g, c, now, c.app);
    return !t.copy_failed;
}

bool own_program_in_use(const OwnContext& o, GLuint p) {
    std::lock_guard<std::mutex> l(g_lock);
    return std::any_of(g_contexts.begin(), g_contexts.end(), [&](const auto& entry) {
        const OwnContext& x = entry.second;
        return x.group == o.group && x.gl && (x.current || !x.gone) && x.gl->app.program == p;
    });
}

void own_delete_programs(const GlHost& g, OwnContext& o) {
    auto& waiting = o.deleted_programs;
    waiting.erase(std::remove_if(waiting.begin(), waiting.end(), [&](GLuint p) {
        if (own_program_in_use(o, p)) return false;
        own_program_gone(o, p);
        g.DeleteProgram(p);
        return true;
    }), waiting.end());
}

}  // namespace arm32
