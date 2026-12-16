// The passes that take a finished frame from the runtime's buffer to the window (own_frame.cpp): each draws a triangle
// over its whole output, with the app's context, reading the output of the one before.
#pragma once

#include "frame_scale.h"
#include "gl_state.h"

namespace arm32 {

// A texture's format, as a later OpenGL ES names it and as OpenGL ES 2 does.
struct TextureFormat {
    GLenum internal = 0, format = 0, type = 0;
};

// A program of a pass, and where its uniforms are.
struct PassProgram {
    GLuint program = 0;
    bool failed = false;
    GLint from = -1;  // the part of the source drawn: its corner and size, 0 to 1
    GLint size = -1;  // the source's size in pixels and one over it
    GLint area = -1;  // the source pixels that one of the output's stands for, across and down
};

// What the passes keep in one context.
struct Passes {
    GLuint vertices = 0, vao = 0;
    PassProgram copy, reduce;
};

// The vertex array the passes draw from, made the first time; false where the context cannot have one.
bool passes_prepare(const GlHost& g, const GlContext& c, Passes& p, GlState& now);

// A texture of that size and format to draw to and to read from, read with `filter` and clamped to its edges.
GLuint passes_texture(const GlHost& g, const GlContext& c, GlState& now, int w, int h, const TextureFormat& format, GLint filter);

// Draws a part of the texture `source`, which is `source_w` x `source_h`, into `to` of a framebuffer. The part is given
// as its corner and its sides in fractions of the source. With `smooth` each pixel is the mean of what it stands for, or
// a linear mix where that is less than a pixel; without, whatever the texture's filter gives at its middle. `now` is the
// driver's state, and is left as it is after the drawing. False when the program does not build.
bool passes_resample(const GlHost& g, const GlContext& c, Passes& p, GlState& now, GLuint source, double x, double y, double w, double h,
                     int source_w, int source_h, GLuint framebuffer, const FrameBox& to, bool smooth);

// The finished frame, in the texture `source` of the size in `scale`, to the window, `w` x `h` now.
void passes_to_window(const GlHost& g, const GlContext& c, Passes& p, GlState& now, GLuint source, const FrameScale& scale, int w, int h);

}  // namespace arm32
