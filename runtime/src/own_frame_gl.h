// The app's GL calls while its frames go through a buffer of the runtime's, for the bridge that takes them
// (tools/gen_gl.py, gl_special.cpp). Only while g_own_frame.
#pragma once

#include "gl_host.h"

#include <string>

namespace arm32 {

extern bool g_own_frame;

// Around a call that reads the app's current framebuffer at that rectangle: where that is the window, what it reads is
// put in front of it. True when own_read_end is due after the call.
bool own_read_begin(GLint x, GLint y, GLsizei w, GLsizei h);
void own_read_end();

// Around a call about what is attached to the framebuffer bound to `target`: the window itself, in its place.
bool own_window_begin(GLenum target);
void own_window_end(GLenum target);

// The answer to glGet for what the app set itself or sees otherwise than the driver: how many values, 0 for a name that
// is the driver's to answer.
int own_get(GLenum what, double* values);

// The text of a shader on its way to the driver, changed where it works in pixels.
void own_shader_source(GLuint shader, std::string& source);

}  // namespace arm32
