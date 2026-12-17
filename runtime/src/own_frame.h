// A buffer of the runtime's own between the app and the screen: the app draws into a framebuffer object where it believes
// its window's framebuffer is, and at the swap the finished frame goes from there to the window (passes.h). So the app can
// draw fewer or more pixels than the window has (setting scale) and the frame can be changed on its way.
//
// The app keeps the window's own size everywhere: what it sets and asks for on framebuffer 0 (the viewport, the scissor
// box, rectangles read, copied and blitted) is converted between the window's pixels and the buffer's on each call, and
// its shaders see the window's pixels (shader_text.h). Framebuffers the app makes itself are left alone.
//
// Windows only: a pbuffer is not shown. Off, with every picture setting at its default, nothing here runs and the calls
// go straight to the driver after one test of g_own_frame. An OpenGL ES 1 context draws into the window as ever.
//
// With scale at "auto" the percent changes while the app runs (scale_follow.h): the buffer is made anew between two frames.
// It is there at 100 percent too, because what the GPU takes for the app can be told apart there: in the window's own
// buffer that time would have the wait for the screen to be done with it.
//
// own_frame.cpp has the surfaces, the contexts and their buffers; own_frame_gl.cpp the app's GL calls.
#pragma once

#include "frame_scale.h"
#include "gl_state.h"
#include "gpu_fence.h"
#include "passes.h"

#include <atomic>
#include <memory>
#include <vector>

namespace arm32 {

// Frames go through a buffer of the runtime's (set at the start, from the settings).
extern bool g_own_frame;

void own_frame_init();

// ---- from the EGL bridge, after the host's call unless said otherwise

void own_frame_context_created(EGLContext c, EGLContext share);
void own_frame_context_destroyed(EGLContext c);
// `asked` is the list of attributes the surface was made with.
void own_frame_window_surface(EGLDisplay d, EGLConfig config, EGLSurface s, const EGLint* asked);
void own_frame_surface_destroyed(EGLSurface s);
// The app said whether it wants to find its colours on `s` again after a swap (EGL_SWAP_BEHAVIOR).
// Whether the app's frames for surface `s` may go through a buffer of the runtime's.
bool own_frame_window(EGLSurface s);
void own_frame_preserve(EGLSurface s, bool preserve);
// The calling thread's context and surfaces are these now. After gl_state_context_current.
void own_frame_current(EGLDisplay d, EGLSurface draw, EGLSurface read, EGLContext c);
// Before the swap of `s`, and before the overlay: the frame goes to the window.
void own_frame_finish(EGLDisplay d, EGLSurface s);
// After it: the window may have another size from here on, and the frames another scale.
void own_frame_swapped(EGLDisplay d, EGLSurface s);
// The end of the app's own part of the frame just finished, for what the GPU took for it: where scale is "auto", and with
// stats on. Empty where there was none.
GpuFence own_frame_drawn();
// Whether the calling thread's frames on `s` take the scale that pacing_render_scale gives (pacing.h).
bool own_frame_follows(EGLSurface s);

// ---- shared by the two source files

// A window surface of the app's.
struct OwnWindow {
    EGLSurface surface = nullptr;
    int red = 8, green = 8, blue = 8, alpha = 8, depth = 0, stencil = 0, samples = 0;  // its configuration's
    bool srgb = false;  // its colours are stored in sRGB
    std::atomic<bool> preserved{false};  // the app asked to find them again after a swap
    bool gone = false;  // destroyed
};

// The buffer one context draws a window's frames in.
struct OwnTarget {
    std::shared_ptr<OwnWindow> window;
    FrameScale scale;
    int percent = 100;        // asked for; the driver may not have buffers so large
    TextureFormat format;     // its colours'
    bool encoded = false;     // they are sRGB, and the passes read and write them as they are stored
    GLuint framebuffer = 0;   // what the app draws to in place of the window
    GLuint colour = 0;        // the texture its colours end up in
    GLuint resolved = 0;      // a framebuffer of `colour` alone, where the one drawn to has renderbuffers with samples; or 0
    GLuint renderbuffers[3] = {};  // colour with samples, depth (and stencil), stencil alone
    bool read_none = false;   // the app's glReadBuffer turned reading off
    // The window's size whatever the scale is, for what the app reads, copies and blits; made when first asked for.
    GLuint copy = 0, copy_framebuffer = 0;
    bool copy_failed = false;  // the driver has no memory for it
    PassBuffers passes;  // what the passes draw in between
};

// One context of the app's.
struct OwnContext {
    GlContext* gl = nullptr;
    unsigned group = 0;      // the contexts it shares its objects with have the same
    bool started = false;    // the fields below have been read from the driver
    bool tried = false;      // the passes have run once (a scale that follows)
    bool usable = true;      // false where nothing can be drawn for it: it draws into its window
    bool current = false;    // on some thread
    bool gone = false;       // destroyed, perhaps while still current
    // What the app set, in its window's pixels, and the framebuffers it bound.
    FrameBox viewport, scissor;
    float line_width = 1;
    GLuint draw_framebuffer = 0, read_framebuffer = 0;
    std::vector<std::unique_ptr<OwnTarget>> targets;
    std::shared_ptr<OwnWindow> window;  // the current surface; null where that is no window
    bool reads = false;         // it is the one read from as well
    OwnTarget* draw = nullptr;  // what its frames are drawn in; null where there is no window or no such buffer
    OwnTarget* read = nullptr;  // the same for reading: the same target, or null
    FrameScale applied;         // the scale the driver's viewport and scissor box are set for
    std::vector<GLuint> deleted_programs;  // deleted by the app while still in use: deleted once they are not
    Passes passes;
};

// A blending and a mask for one draw buffer.
struct IndexedCalls {
    decltype(::glEnablei)* enable;
    decltype(::glDisablei)* disable;
    decltype(::glColorMaski)* mask;
    decltype(::glIsEnabledi)* enabled;
};

// The driver made ready for passes to draw, from its state `now`: transform feedback does not record, as no program can be
// changed while it does, and where the app gave draw buffers a blending or a mask each, the first has none, which is the only
// one drawn to. end() puts the draw buffers back; the feedback goes on with the app's own state (gl_state_change).
class OwnDrawing {
public:
    OwnDrawing(const GlHost& g, const GlContext& c, GlState& now);
    void end();

private:
    const GlContext& c_;
    GlState& now_;
    const IndexedCalls* each_;  // null where the draw buffers have nothing of their own
    GLboolean blended_ = GL_FALSE, mask_[4] = {GL_TRUE, GL_TRUE, GL_TRUE, GL_TRUE};
};

// The calling thread's; null when nothing is current or the context draws into its window.
extern thread_local OwnContext* t_own;

// Frames may have another size than their window, so shaders are to see the window's pixels.
bool own_frame_scales();

// The driver's framebuffer behind the app's current one.
inline GLuint own_drawn(const OwnContext& o) { return o.draw_framebuffer || !o.draw ? o.draw_framebuffer : o.draw->framebuffer; }
inline GLuint own_read(const OwnContext& o) { return o.read_framebuffer || !o.read ? o.read_framebuffer : o.read->framebuffer; }
// Binds those for `target` (GL_FRAMEBUFFER, or one of its two halves).
void own_bind(const GlHost& g, OwnContext& o, GLenum target);
// Sets the driver's viewport, scissor box and line width, and the program's pixels, for the framebuffer drawn to now.
void own_apply(const GlHost& g, OwnContext& o, bool always = false);
// Tells the current program what its pixels are in the app's (own_frame_gl.cpp).
void own_program_pixels(const GlHost& g, OwnContext& o);
// Puts the programs of the context's group back to the window's pixels, for a context that draws into its window again.
void own_programs_plain(const GlHost& g, const OwnContext& o);
// Forgets what is known of a program that is deleted: another one gets its name.
void own_program_gone(const OwnContext& o, GLuint program);
// The target's copy at the window's size, made if need be; false when it cannot be.
bool own_copy(const GlHost& g, OwnContext& o, OwnTarget& t);
// The target's colours without samples, in its texture.
void own_resolve(const GlHost& g, OwnContext& o, OwnTarget& t, GlState& now);
// Whether this context, or one that shares its objects, has program `p` in use.
bool own_program_in_use(const OwnContext& o, GLuint p);
// Deletes the programs the app deleted while they were in use, once they no longer are.
void own_delete_programs(const GlHost& g, OwnContext& o);

}  // namespace arm32
