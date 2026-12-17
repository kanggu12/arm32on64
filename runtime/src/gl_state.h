// The app's GL state, as its own calls left it. What the runtime draws for itself, the performance overlay (hud.cpp) and
// the passes over the app's frame (passes.cpp), it draws with the app's own context at the swap, and has to leave the
// context exactly as the app had it.
//
// The state is known without asking the driver for it each frame: the GL bridge reports the app's calls that change it
// (tools/gen_gl.py, WATCHED), and it is read from the driver only once a context, and again after a call that cannot be
// followed (a value not known here). Reading it every frame costs a round trip that waits for the GPU on some drivers:
// 4.7 ms a frame on the Android emulator for twenty reads.
#pragma once

#include "gl_host.h"

#include <atomic>
#include <string>
#include <vector>

namespace arm32 {

// The texture units the runtime draws with: a context's last four, which an app has the least use for.
inline constexpr int kGlUnits = 4;

// The state the runtime changes, as the driver has it.
struct GlState {
    GLuint program = 0, array_buffer = 0, vao = 0;
    GLuint framebuffer = 0, read_framebuffer = 0;  // the one drawn to, and the one read from (the same one on ES 2)
    GLint viewport[4] = {};
    bool scissor = false, blend = false, depth = false, stencil = false, cull = false, alpha_coverage = false,
         coverage = false, sample_mask = false, discard = false;
    bool srgb_write = true;  // colours converted for an sRGB framebuffer (GL_EXT_sRGB_write_control turns it off)
    GLenum src_rgb = GL_ONE, dst_rgb = GL_ZERO, src_alpha = GL_ONE, dst_alpha = GL_ZERO;
    GLenum eq_rgb = GL_FUNC_ADD, eq_alpha = GL_FUNC_ADD;
    GLboolean mask[4] = {GL_TRUE, GL_TRUE, GL_TRUE, GL_TRUE};
    GLenum active_texture = GL_TEXTURE0;
    GLuint texture[kGlUnits] = {}, sampler[kGlUnits] = {};  // on the runtime's units: the 2D texture and the sampler
    bool feedback = false;  // transform feedback recording (begun and not paused): it would record the runtime's triangles
};

// One context of the app's.
struct GlContext {
    GlState app;
    // `app` has been read from the driver since the context was made, and nothing since was a call that could not be
    // followed.
    bool known = false;
    // Held back from switching away from the app's program or array buffer: deleted (here or in a context that shares
    // them) while still in use here, they would go with the switch. Until the app binds another. Atomics: another
    // context's thread sets them.
    std::atomic<bool> program_deleted{false}, buffer_deleted{false};
    // The app gave draw buffers their own blending or colour mask, which are not kept here.
    bool indexed = false;
    unsigned serial = 0;         // another one for each context made, also at the address of one that is gone
    int major = 0, minor = 0;    // the context's ES version; 0 until gl_state_ready
    bool has_srgb_write = false; // GL_EXT_sRGB_write_control
    bool srgb_as_stored = false; // sRGB colours can be read and written without a conversion: that one, and the one to read
    bool has_discard = false;    // GL_EXT_discard_framebuffer, on OpenGL ES 2
    GLenum first_unit = 0;       // the first of the runtime's texture units, as GL_TEXTURE0 and on
    // The programs, by name, that the driver took into use since one was last linked or deleted, as its count then was.
    std::vector<bool> taken;
    unsigned links = 0;
};

// Reports of the app's calls are wanted (tools/gen_gl.py): set at the start by whatever draws.
extern bool g_gl_watch;
// Of those about texture units too, which an app makes in the thousands: only what draws with textures needs them.
extern bool g_gl_watch_textures;

// The app made context c (a new one, perhaps at the address of one it destroyed): its state starts over.
void gl_state_context_created(EGLContext c);
// The calling thread's current context is now c (EGL_NO_CONTEXT: none).
void gl_state_context_current(EGLContext c);
// The calling thread's context; null when none is current or nothing is watched.
GlContext* gl_state_context();
// Makes c.app the driver's state, reading it where it is not known. The version and the like are read the first time.
void gl_state_ready(const GlHost& g, GlContext& c);
// The state to draw colours over the whole window in, `w` x `h`, from the app's: its own framebuffer, no test and no
// blending. The program and what it reads are the caller's to add.
GlState gl_state_plain(const GlState& app, int w, int h);
// Takes the driver from state `now` to state `to`, calling it only for what differs, and leaves `now` the same as `to`.
void gl_state_change(const GlHost& g, const GlContext& c, GlState& now, const GlState& to);

// Lets the driver drop what the framebuffer drawn to has in `what`, its attachments: nobody reads that any more. A GPU that
// draws in tiles then neither writes it to memory nor reads it back.
void gl_discard(const GlHost& g, const GlContext& c, std::initializer_list<GLenum> what);

// Whether the test aid glcheck is on: the copy is compared with the driver's state before and after the runtime draws.
bool gl_state_checking();
// That comparison for the calling thread's context; `when` says at which point. Returns the nanoseconds it took, which a
// measurement of the drawing leaves out. 0 without the test aid.
long long gl_state_check(const GlHost& g, const GlContext& c, const char* when);

// Reported from gl_special.cpp, and by own_frame_gl.cpp for the calls it makes in the app's place.
void watch_glDeleteBuffers(GLsizei n, const GLuint* names);
void watch_glBindFramebuffer(GLenum target, GLuint framebuffer);
void watch_glDeleteFramebuffers(GLsizei n, const GLuint* names);
void watch_glViewport(GLint x, GLint y, GLsizei w, GLsizei h);
void watch_glUseProgram(GLuint program);
void watch_glDeleteProgram(GLuint program);
void watch_glLinkProgram(GLuint program);
void watch_glProgramBinary(GLuint program, GLenum format, const void* binary, GLsizei length);

}  // namespace arm32
