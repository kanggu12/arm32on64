// The app's GL calls while its frames go through a buffer of the runtime's (own_frame.h). The generated bridge
// (tools/gen_gl.py, REPLACED) comes here with the driver's function and the app's arguments, in place of calling it.
// Without a context of the app's that is drawn this way (t_own is null), each is the plain call.
#include "own_frame_gl.h"

#include "host.h"
#include "own_frame.h"
#include "shader_text.h"

#include <algorithm>
#include <cstring>
#include <mutex>
#include <unordered_map>
#include <utility>

namespace arm32 {

namespace {

// Names the contexts of a group share, as the key of a map.
std::uint64_t shared_name(const OwnContext& o, GLuint name) { return (std::uint64_t{o.group} << 32) | name; }

// A program's uniforms for the size of a pixel (shader_text.h), and what they were last set to.
struct ProgramPixels {
    GLint frag = -1, point = -1;
    FrameScale set;
};
std::mutex g_lock;  // the two below
std::unordered_map<std::uint64_t, ProgramPixels> g_programs;
// The app's own text of each changed shader until it is compiled.
std::unordered_map<std::uint64_t, std::string> g_shaders;

// The scaled target behind the app's framebuffer 0, for drawing or for reading; null where there is nothing to convert.
OwnTarget* scaled_drawn(const OwnContext* o) { return o && o->draw && !o->draw_framebuffer && !o->draw->scale.same_size() ? o->draw : nullptr; }
OwnTarget* scaled_read(const OwnContext* o) { return o && o->read && !o->read_framebuffer && !o->read->scale.same_size() ? o->read : nullptr; }
// Whether the app's framebuffer for `target` is the window, drawn to a buffer of the runtime's.
bool is_own(const OwnContext* o, GLenum target) {
    if (!o) return false;
    return target == GL_READ_FRAMEBUFFER ? o->read && !o->read_framebuffer : o->draw && !o->draw_framebuffer;
}

// The window's parts are named apart from those of a framebuffer object, whose names the driver refuses for a window: they
// become one that it refuses here.
GLenum own_part(GLenum part) {
    switch (part) {
        case GL_COLOR: return GL_COLOR_ATTACHMENT0;
        case GL_DEPTH: return GL_DEPTH_ATTACHMENT;
        case GL_STENCIL: return GL_STENCIL_ATTACHMENT;
        default: return GL_NONE;
    }
}
// The buffer an app names to draw its window's colours to, or to read them from.
GLenum own_buffer(GLenum buffer) { return buffer == GL_BACK ? GL_COLOR_ATTACHMENT0 : buffer; }
std::vector<GLenum> own_list(GLsizei n, const GLenum* names, GLenum (*own)(GLenum)) {
    std::vector<GLenum> out(names, names + (names && n > 0 ? n : 0));
    std::transform(out.begin(), out.end(), out.begin(), own);
    return out;
}

// A rectangle given by two corners, in either order, with its corner nearest to 0 first.
FrameBox from_corners(GLint x0, GLint y0, GLint x1, GLint y1) {
    return {std::min(x0, x1), std::min(y0, y1), std::abs(x1 - x0), std::abs(y1 - y0)};
}

// Puts the part `box` of the target's frame, in the window's pixels, into its copy of the window's size.
bool fill_copy(const GlHost& g, OwnContext& o, OwnTarget& t, const FrameBox& box) {
    const FrameBox part = frame_common(box, {0, 0, t.scale.app_w, t.scale.app_h});
    if (!part.w || !own_copy(g, o, t)) return false;
    GlContext& c = *o.gl;
    gl_state_ready(g, c);
    GlState now = c.app;
    OwnDrawing drawing(g, c, now);
    own_resolve(g, o, t, now);
    // A few pixels are asked for to know what is there (a colour that stands for an object, say): as they are, not mixed.
    const bool few = part.w <= 16 && part.h <= 16;
    GLint filter = GL_LINEAR;
    const auto set_filter = [&](GLint to) {
        GlState with = now;
        with.texture[0] = t.colour;
        with.active_texture = c.first_unit;
        gl_state_change(g, c, now, with);
        g.TexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, to);
        g.TexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, to);
        filter = to;
    };
    if (few) set_filter(GL_NEAREST);
    const double app_w = t.scale.app_w, app_h = t.scale.app_h;
    const bool done = passes_resample(g, c, o.passes, now, t.colour, part.x / app_w, part.y / app_h, part.w / app_w, part.h / app_h, t.scale.w,
                                      t.scale.h, t.copy_framebuffer, part, !few, t.encoded);
    if (filter != GL_LINEAR) set_filter(GL_LINEAR);
    drawing.end();
    gl_state_change(g, c, now, c.app);
    return done;
}

}  // namespace

// ---- framebuffers

void own_glBindFramebuffer(void (*fn)(GLenum, GLuint), GLenum target, GLuint f) {
    OwnContext* const o = t_own;
    const bool drawn = target == GL_FRAMEBUFFER || target == GL_DRAW_FRAMEBUFFER, read = target == GL_FRAMEBUFFER || target == GL_READ_FRAMEBUFFER;
    if (!o || (!drawn && !read)) {
        fn(target, f);
        watch_glBindFramebuffer(target, f);
        return;
    }
    if (drawn) o->draw_framebuffer = f;
    if (read) o->read_framebuffer = f;
    own_bind(*gl_host(), *o, target);
    if (drawn) own_apply(*gl_host(), *o);
}

void own_glDeleteFramebuffers(void (*fn)(GLsizei, const GLuint*), GLsizei n, const GLuint* names) {
    fn(n, names);
    watch_glDeleteFramebuffers(n, names);
    OwnContext* const o = t_own;
    if (!o || !names) return;
    // Deleting the one bound binds the window.
    bool drawn = false, read = false;
    for (GLsizei i = 0; i < n; ++i) {
        drawn = drawn || (names[i] && names[i] == o->draw_framebuffer);
        read = read || (names[i] && names[i] == o->read_framebuffer);
    }
    if (drawn) o->draw_framebuffer = 0;
    if (read) o->read_framebuffer = 0;
    if (drawn || read) own_bind(*gl_host(), *o, GL_FRAMEBUFFER);
    if (drawn) own_apply(*gl_host(), *o);
}

// The calls on what is attached to a framebuffer: the window has nothing an app could change, and the driver says so and
// answers for the window itself with the real one bound.
bool own_window_begin(GLenum target) {
    if (!is_own(t_own, target)) return false;
    gl_host()->BindFramebuffer(target, 0);
    return true;
}
void own_window_end(GLenum target) { own_bind(*gl_host(), *t_own, target); }

void own_glInvalidateFramebuffer(void (*fn)(GLenum, GLsizei, const GLenum*), GLenum target, GLsizei n, const GLenum* parts) {
    if (!is_own(t_own, target)) return fn(target, n, parts);
    fn(target, n, own_list(n, parts, own_part).data());
}
void own_glDiscardFramebufferEXT(void (*fn)(GLenum, GLsizei, const GLenum*), GLenum target, GLsizei n, const GLenum* parts) {
    own_glInvalidateFramebuffer(fn, target, n, parts);
}
void own_glInvalidateSubFramebuffer(void (*fn)(GLenum, GLsizei, const GLenum*, GLint, GLint, GLsizei, GLsizei), GLenum target, GLsizei n, const GLenum* parts,
                                    GLint x, GLint y, GLsizei w, GLsizei h) {
    // For the window, no more than a hint, and at another scale one whose edge may be inside a pixel: not passed on.
    if (!is_own(t_own, target)) fn(target, n, parts, x, y, w, h);
}

void own_glDrawBuffers(void (*fn)(GLsizei, const GLenum*), GLsizei n, const GLenum* buffers) {
    if (!is_own(t_own, GL_DRAW_FRAMEBUFFER)) return fn(n, buffers);
    fn(n, own_list(n, buffers, own_buffer).data());
}
void own_glReadBuffer(void (*fn)(GLenum), GLenum buffer) {
    if (!is_own(t_own, GL_READ_FRAMEBUFFER)) return fn(buffer);
    fn(own_buffer(buffer));
    if (buffer == GL_NONE || own_buffer(buffer) == GL_COLOR_ATTACHMENT0) t_own->read->read_none = buffer == GL_NONE;
}

// ---- the window's pixels

void own_glViewport(void (*fn)(GLint, GLint, GLsizei, GLsizei), GLint x, GLint y, GLsizei w, GLsizei h) {
    OwnContext* const o = t_own;
    FrameBox b{x, y, w, h};
    // A negative size changes nothing, here as in the driver.
    if (o && w >= 0 && h >= 0) {
        o->viewport = b;
        b = o->applied.box(b);
    }
    fn(b.x, b.y, b.w, b.h);
    watch_glViewport(b.x, b.y, b.w, b.h);
}

void own_glScissor(void (*fn)(GLint, GLint, GLsizei, GLsizei), GLint x, GLint y, GLsizei w, GLsizei h) {
    OwnContext* const o = t_own;
    FrameBox b{x, y, w, h};
    if (o && w >= 0 && h >= 0) {
        o->scissor = b;
        b = o->applied.box(b);
    }
    fn(b.x, b.y, b.w, b.h);
}

void own_glLineWidth(void (*fn)(GLfloat), GLfloat width) {
    OwnContext* const o = t_own;
    if (!o || !(width > 0)) return fn(width);
    o->line_width = width;
    fn(width * static_cast<float>(o->applied.across()));
}

void own_glStartTilingQCOM(void (*fn)(GLuint, GLuint, GLuint, GLuint, GLbitfield), GLuint x, GLuint y, GLuint w, GLuint h, GLbitfield keep) {
    const OwnTarget* const t = scaled_drawn(t_own);
    if (!t) return fn(x, y, w, h, keep);
    const FrameBox b = t->scale.box({static_cast<int>(x), static_cast<int>(y), static_cast<int>(w), static_cast<int>(h)});
    fn(static_cast<GLuint>(b.x), static_cast<GLuint>(b.y), static_cast<GLuint>(b.w), static_cast<GLuint>(b.h), keep);
}

bool own_read_begin(GLint x, GLint y, GLsizei w, GLsizei h) {
    OwnContext* const o = t_own;
    if (!o || !o->read || o->read_framebuffer) return false;
    OwnTarget& t = *o->read;
    const GlHost& g = *gl_host();
    GLuint from = t.framebuffer;
    if (!t.scale.same_size()) {
        if (w <= 0 || h <= 0 || !fill_copy(g, *o, t, {x, y, w, h})) return false;
        from = t.copy_framebuffer;
    } else if (t.resolved) {
        // Samples cannot be read, only their mean.
        GlState now = o->gl->app;
        own_resolve(g, *o, t, now);
        from = t.resolved;
    }
    if (from == t.framebuffer) return false;
    g.BindFramebuffer(o->gl->major >= 3 ? GL_READ_FRAMEBUFFER : GL_FRAMEBUFFER, from);
    return true;
}
void own_read_end() { own_bind(*gl_host(), *t_own, t_own->gl->major >= 3 ? GL_READ_FRAMEBUFFER : GL_FRAMEBUFFER); }

void own_glBlitFramebuffer(void (*fn)(GLint, GLint, GLint, GLint, GLint, GLint, GLint, GLint, GLbitfield, GLenum), GLint sx0, GLint sy0, GLint sx1,
                           GLint sy1, GLint dx0, GLint dy0, GLint dx1, GLint dy1, GLbitfield mask, GLenum filter) {
    OwnContext* const o = t_own;
    OwnTarget* const from = scaled_read(o);
    OwnTarget* const to = scaled_drawn(o);
    if (!from && !to) return fn(sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1, mask, filter);
    const GlHost& g = *gl_host();
    GlContext& c = *o->gl;
    gl_state_ready(g, c);
    const GLbitfield colour = mask & GL_COLOR_BUFFER_BIT;
    // The colours by way of the copy at the window's size, where the app's own rectangles and filter hold, and samples may
    // be resolved. Only one side of a blit can have that: the window to itself goes the way of the rest.
    if (colour && !from != !to && c.major >= 3) {
        mask &= ~colour;
        OwnTarget& t = from ? *from : *to;
        const FrameBox window{0, 0, t.scale.app_w, t.scale.app_h};
        if (from && fill_copy(g, *o, t, from_corners(sx0, sy0, sx1, sy1))) {
            g.BindFramebuffer(GL_READ_FRAMEBUFFER, t.copy_framebuffer);
            fn(sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1, colour, filter);
            own_bind(g, *o, GL_READ_FRAMEBUFFER);
        } else if (to && own_copy(g, *o, t)) {
            FrameBox part = frame_common(from_corners(dx0, dy0, dx1, dy1), window);
            if (c.app.scissor) part = frame_common(part, o->scissor);
            GlState now = c.app;
            OwnDrawing drawing(g, c, now);
            GlState with = now;
            with.framebuffer = t.copy_framebuffer;
            with.scissor = false;
            gl_state_change(g, c, now, with);
            fn(sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1, colour, filter);
            if (part.w) {
                const double w = window.w, h = window.h;
                passes_resample(g, c, o->passes, now, t.copy, part.x / w, part.y / h, part.w / w, part.h / h, window.w, window.h, t.framebuffer,
                                t.scale.box(part), true, t.encoded);
            }
            drawing.end();
            gl_state_change(g, c, now, c.app);
        }
    }
    if (!mask) return;
    const auto corner = [](const OwnTarget* t, GLint& x, GLint& y) {
        if (!t) return;
        x = t->scale.x(x);
        y = t->scale.y(y);
    };
    corner(from, sx0, sy0);
    corner(from, sx1, sy1);
    corner(to, dx0, dy0);
    corner(to, dx1, dy1);
    // Depth and stencil only go over as they are.
    fn(sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1, mask, mask & (GL_DEPTH_BUFFER_BIT | GL_STENCIL_BUFFER_BIT) ? GL_NEAREST : GL_LINEAR);
}

int own_get(GLenum what, double* values) {
    const OwnContext* const o = t_own;
    if (!o) return 0;
    const auto box = [&](const FrameBox& b) {
        values[0] = b.x;
        values[1] = b.y;
        values[2] = b.w;
        values[3] = b.h;
        return 4;
    };
    switch (what) {
        case GL_VIEWPORT: return box(o->viewport);
        case GL_SCISSOR_BOX: return box(o->scissor);
        case GL_LINE_WIDTH: values[0] = o->line_width; return 1;
        // The same number as GL_FRAMEBUFFER_BINDING.
        case GL_DRAW_FRAMEBUFFER_BINDING: values[0] = o->draw_framebuffer; return 1;
        case GL_READ_FRAMEBUFFER_BINDING:
            if (o->gl->major < 3) return 0;
            values[0] = o->read_framebuffer;
            return 1;
        case GL_DRAW_BUFFER0:
        case GL_READ_BUFFER: {
            if (o->gl->major < 3 || !is_own(o, what == GL_READ_BUFFER ? GL_READ_FRAMEBUFFER : GL_DRAW_FRAMEBUFFER)) return 0;
            GLint is = 0;
            gl_host()->GetIntegerv(what, &is);
            values[0] = is == GL_COLOR_ATTACHMENT0 ? GL_BACK : is;
            return 1;
        }
        default: return 0;
    }
}

void own_glGetFloatv(void (*fn)(GLenum, GLfloat*), GLenum what, GLfloat* out) {
    double values[4];
    const int n = out ? own_get(what, values) : 0;
    if (!n) return fn(what, out);
    std::transform(values, values + n, out, [](double v) { return static_cast<GLfloat>(v); });
}

// ---- programs and shaders

void own_program_pixels(const GlHost& g, OwnContext& o) {
    const GLuint program = o.gl->app.program;
    if (!program || !own_frame_scales()) return;
    std::lock_guard<std::mutex> l(g_lock);
    const auto [at, first] = g_programs.try_emplace(shared_name(o, program));
    ProgramPixels& p = at->second;
    if (first) {
        p.frag = g.GetUniformLocation(program, kFragUniform);
        p.point = g.GetUniformLocation(program, kPointUniform);
    }
    if (p.set == o.applied) return;
    p.set = o.applied;
    const double across = o.applied.across(), down = o.applied.down();
    if (p.frag >= 0) g.Uniform2f(p.frag, static_cast<float>(1 / across - 1), static_cast<float>(1 / down - 1));
    if (p.point >= 0) g.Uniform1f(p.point, static_cast<float>(across - 1));
}

void own_programs_plain(const GlHost& g, const OwnContext& o) {
    std::lock_guard<std::mutex> l(g_lock);
    for (auto& [name, p] : g_programs) {
        if (name >> 32 != o.group || p.set == FrameScale{}) continue;
        p.set = FrameScale{};
        if (p.frag < 0 && p.point < 0) continue;
        g.UseProgram(static_cast<GLuint>(name));
        // One that cannot be used any more needs nothing.
        GLint used = 0;
        g.GetIntegerv(GL_CURRENT_PROGRAM, &used);
        if (static_cast<GLuint>(used) != static_cast<GLuint>(name)) continue;
        if (p.frag >= 0) g.Uniform2f(p.frag, 0, 0);
        if (p.point >= 0) g.Uniform1f(p.point, 0);
        g.UseProgram(o.gl->app.program);
    }
    gl_clear_errors(g);
}

void own_program_gone(const OwnContext& o, GLuint program) {
    std::lock_guard<std::mutex> l(g_lock);
    g_programs.erase(shared_name(o, program));
}

void own_glUseProgram(void (*fn)(GLuint), GLuint program) {
    fn(program);
    watch_glUseProgram(program);
    OwnContext* const o = t_own;
    if (!o) return;
    own_program_pixels(*gl_host(), *o);
    if (!o->deleted_programs.empty()) own_delete_programs(*gl_host(), *o);
}

void own_glDeleteProgram(void (*fn)(GLuint), GLuint program) {
    // In use, it stays until it no longer is; the passes' own programs taking its place would be the end of it.
    if (OwnContext* const o = t_own; o && program && own_program_in_use(*o, program)) {
        auto& waiting = o->deleted_programs;
        if (std::find(waiting.begin(), waiting.end(), program) == waiting.end()) waiting.push_back(program);
        return;
    }
    if (t_own) own_program_gone(*t_own, program);
    fn(program);
    watch_glDeleteProgram(program);
}

namespace {

// A program linked again has new uniforms, at zero.
void linked_again(GLuint program) {
    OwnContext* const o = t_own;
    if (!o || !own_frame_scales()) return;
    {
        std::lock_guard<std::mutex> l(g_lock);
        g_programs.erase(shared_name(*o, program));
    }
    // In use already, it is not going to be asked for again.
    if (o->gl->app.program == program) own_program_pixels(*gl_host(), *o);
}

}  // namespace

void own_glLinkProgram(void (*fn)(GLuint), GLuint program) {
    fn(program);
    watch_glLinkProgram(program);
    linked_again(program);
}
void own_glProgramBinary(void (*fn)(GLuint, GLenum, const void*, GLsizei), GLuint program, GLenum format, const void* binary, GLsizei length) {
    if (t_own && own_frame_scales()) {
        // Kept from a start without a render scale, it has the app's own shaders, which would work in the buffer's pixels,
        // and nothing tells. So it does not load, as after an update of the phone's driver: the program stays without a link,
        // and the app compiles its shaders.
        GLint linked = 0;
        gl_host()->GetProgramiv(program, GL_LINK_STATUS, &linked);
        if (!linked) {
            static bool told = false;
            if (!std::exchange(told, true)) log("arm32: picture: the app compiles its shaders anew, as at a render scale those it kept are not loaded");
            return;
        }
    }
    fn(program, format, binary, length);
    watch_glProgramBinary(program, format, binary, length);
    linked_again(program);
}
void own_glProgramBinaryOES(void (*fn)(GLuint, GLenum, const void*, GLint), GLuint program, GLenum format, const void* binary, GLint length) {
    own_glProgramBinary(fn, program, format, binary, length);
}

GLint own_glGetUniformLocation(GLint (*fn)(GLuint, const GLchar*), GLuint program, const GLchar* name) {
    // An app that goes through all of a program's uniforms finds the runtime's among them. What it sets at no place is
    // ignored, where a zero would turn the pixels back into the buffer's.
    if (name && (!std::strcmp(name, kFragUniform) || !std::strcmp(name, kPointUniform))) return -1;
    return fn(program, name);
}

void own_shader_source(GLuint shader, std::string& source) {
    const OwnContext* const o = t_own;
    if (!o || !own_frame_scales()) return;
    GLint type = 0;
    gl_host()->GetShaderiv(shader, GL_SHADER_TYPE, &type);
    if (type != GL_VERTEX_SHADER && type != GL_FRAGMENT_SHADER) return;
    std::string changed = shader_in_app_pixels(source, type == GL_FRAGMENT_SHADER);
    std::lock_guard<std::mutex> l(g_lock);
    if (changed.empty()) {
        g_shaders.erase(shared_name(*o, shader));
        return;
    }
    g_shaders[shared_name(*o, shader)] = std::move(source);
    source = std::move(changed);
}

void own_glCompileShader(void (*fn)(GLuint), GLuint shader) {
    fn(shader);
    const OwnContext* const o = t_own;
    if (!o || !own_frame_scales()) return;
    std::string original;
    {
        std::lock_guard<std::mutex> l(g_lock);
        const auto at = g_shaders.find(shared_name(*o, shader));
        if (at == g_shaders.end()) return;
        original = std::move(at->second);
        g_shaders.erase(at);
    }
    const GlHost& g = *gl_host();
    GLint ok = 0;
    g.GetShaderiv(shader, GL_COMPILE_STATUS, &ok);
    if (ok) return;
    // The app's own text then, whose errors are the app's to read.
    const char* text = original.c_str();
    g.ShaderSource(shader, 1, &text, nullptr);
    fn(shader);
}

}  // namespace arm32
