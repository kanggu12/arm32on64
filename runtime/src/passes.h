// The passes that take a finished frame from the runtime's buffer to the window (own_frame.cpp): each draws a triangle
// over its whole output, with the app's context, reading the output of the one before. In this order: the stairs on
// slanted edges are smoothed, the frame is brought to the window's size, sharpened, and its colours changed, the last of
// these in whichever pass is the last one.
#pragma once

#include "frame_scale.h"
#include "gl_state.h"
#include "picture.h"

namespace arm32 {

// A texture's format, as a later OpenGL ES names it and as OpenGL ES 2 does.
struct TextureFormat {
    GLenum internal = 0, format = 0, type = 0;
};

// The shaders of pass_shaders.h.
enum class PassKind { kCopy, kReduce, kEasu, kRcas, kFxaa, kSmaaEdges, kSmaaWeights, kSmaaBlend, kNisLight, kNisEdges, kNis, kCount };

// A program of a pass, and where its uniforms are.
struct PassProgram {
    GLuint program = 0;
    bool failed = false;
    GLint from = -1;   // the part of the source drawn: its corner and size, 0 to 1
    GLint size = -1;   // the source's size in pixels and one over it
    GLint area = -1;   // the source pixels that one of the output's stands for, across and down
    GLint sharp = -1;  // how much to sharpen
    GLint tint = -1;   // the change of the colours
};

// What the passes keep in one context.
struct Passes {
    GLuint vertices = 0, vao = 0;
    PassProgram programs[static_cast<int>(PassKind::kCount)][2];  // each without and with a change of the colours
    GLuint areas = 0, filters = 0;  // the tables of SMAA and of Image Scaling
};

// A texture between two passes, with a framebuffer to draw to it.
struct PassTexture {
    GLuint texture = 0, framebuffer = 0;
    int w = 0, h = 0;
    bool failed = false;  // the driver could not give one of this size
};

// Those of one window's frames, each made when a pass first needs it: what SMAA and FXAA put out, SMAA's two, Image
// Scaling's two, all of the frame's size, and what EASU puts out, of the window's.
enum class PassStep { kSmoothed, kEdges, kWeights, kLight, kDirections, kEnlarged, kCount };
struct PassBuffers {
    PassTexture at[static_cast<int>(PassStep::kCount)];
};

// The vertex array the passes draw from and the program that copies, made the first time; false where the context cannot
// have them, so that nothing can be drawn for it.
bool passes_prepare(const GlHost& g, const GlContext& c, Passes& p, GlState& now);

// A texture of that size and format to draw to and to read from, read with `filter` and clamped to its edges.
GLuint passes_texture(const GlHost& g, const GlContext& c, GlState& now, int w, int h, const TextureFormat& format, GLint filter);

// Draws a part of the texture `source`, which is `source_w` x `source_h`, into `to` of a framebuffer. The part is given
// as its corner and its sides in fractions of the source. With `smooth` each pixel is the mean of what it stands for, or
// a linear mix where that is less than a pixel; without, whatever the texture's filter gives at its middle. `now` is the
// driver's state, and is left as it is after the drawing. False when the program does not build.
bool passes_resample(const GlHost& g, const GlContext& c, Passes& p, GlState& now, GLuint source, double x, double y, double w, double h,
                     int source_w, int source_h, GLuint framebuffer, const FrameBox& to, bool smooth, bool encoded);

// A finished frame on its way to the window.
struct PassFrame {
    GLuint texture = 0;
    FrameScale scale;          // its size, and the window's as the app knows it
    TextureFormat between;     // what the textures between the passes have: at least the frame's own precision
    // The frame's colours are stored in sRGB, and the passes read and write them as they are stored: with the conversions
    // off. Where they cannot be turned off this is false, and the filters work in linear light.
    bool encoded = false;
};

// The frame to the window, `w` x `h` now, through the filters that `picture` asks for, or the next simpler one where the
// context lacks what one needs, which the log says once.
void passes_to_window(const GlHost& g, const GlContext& c, Passes& p, PassBuffers& buffers, GlState& now, const Picture& picture,
                      const PassFrame& frame, int w, int h);

}  // namespace arm32
