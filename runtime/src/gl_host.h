// The phone's own GL functions that the runtime calls for itself, past the bridge: to draw the performance overlay
// (hud.cpp), to keep the app's frame in a buffer of the runtime's own (own_frame.cpp) and to put the app's state back
// after either (gl_state.cpp).
#pragma once

#include <EGL/egl.h>
#include <initializer_list>
#define GL_GLEXT_PROTOTYPES 1
#include <GLES3/gl32.h>
// Takes its types from the header above: after it.
#include <GLES2/gl2ext.h>

namespace arm32 {

// What every OpenGL ES 2 driver has.
#define ARM32_GL_ES2(X)                                                                                              \
    X(ActiveTexture) X(AttachShader) X(BindAttribLocation) X(BindBuffer) X(BindFramebuffer) X(BindRenderbuffer)      \
    X(BindTexture) X(BlendEquation) X(BlendEquationSeparate) X(BlendFuncSeparate) X(BufferData)                      \
    X(CheckFramebufferStatus) X(Clear) X(ClearColor) X(ColorMask) X(CompileShader) X(CreateProgram) X(CreateShader)  \
    X(DeleteBuffers) X(DeleteFramebuffers) X(DeleteProgram) X(DeleteRenderbuffers) X(DeleteShader) X(DeleteTextures) X(Disable)       \
    X(DrawArrays) X(DrawElements) X(Enable) X(EnableVertexAttribArray) X(FramebufferRenderbuffer)                    \
    X(FramebufferTexture2D) X(GenBuffers) X(GenFramebuffers) X(GenRenderbuffers) X(GenTextures) X(GetBooleanv)       \
    X(GetError) X(GetFloatv) X(GetIntegerv) X(GetProgramiv) X(GetShaderiv) X(GetString) X(GetUniformLocation) X(IsEnabled)       \
    X(LineWidth) X(LinkProgram) X(PixelStorei) X(RenderbufferStorage) X(Scissor) X(ShaderSource) X(TexImage2D)       \
    X(TexParameteri) X(Uniform1f) X(Uniform1i) X(Uniform2f) X(Uniform4f) X(Uniform4fv) X(UseProgram)                 \
    X(VertexAttribPointer) X(Viewport)
// What a newer version or an extension adds: null where the phone lacks it.
#define ARM32_GL_LATER(X)                                                                                            \
    X(BindSampler) X(BindVertexArray) X(BindVertexArrayOES) X(BlitFramebuffer) X(ColorMaski)                         \
    X(DiscardFramebufferEXT) X(FramebufferTexture2DMultisampleEXT) X(GenVertexArrays)         \
    X(GenVertexArraysOES) X(GetIntegeri_v) X(InvalidateFramebuffer) X(PauseTransformFeedback)          \
    X(ReadBuffer)                                                                                                    \
    X(RenderbufferStorageMultisample) X(RenderbufferStorageMultisampleEXT) X(ResumeTransformFeedback) X(TexStorage2D)    \
    X(TexSubImage2D)

struct GlHost {
#define ARM32_FIELD(name) decltype(::gl##name)* name;
    ARM32_GL_ES2(ARM32_FIELD)
    ARM32_GL_LATER(ARM32_FIELD)
#undef ARM32_FIELD
};

// The functions, looked up once; null on a phone that lacks one of OpenGL ES 2, where the runtime draws nothing.
const GlHost* gl_host();

// Whether the current context has the extension `name`, a whole word of its list. Walks the list: not for every frame.
bool gl_has_extension(const GlHost& g, const char* name);

// Whether a context of OpenGL ES `major` has vertex array objects: its own, or those of the extension for ES 2.
bool gl_has_vertex_arrays(const GlHost& g, int major);
// Takes the errors of the runtime's own calls away, which are none for the app to find; true when one of them was that there
// is no memory.
bool gl_clear_errors(const GlHost& g);
// A name for an object of the runtime's own, from glGenBuffers or one of its kind and the call that deletes. Some OpenGL ES 2
// apps use names they made up, counted from one, and would take the object over: this one is far from those.
GLuint gl_far_name(decltype(::glGenBuffers)* make, decltype(::glDeleteBuffers)* drop);
// A program of the two shaders, their attributes numbered as they are listed; 0 when it does not build. Changes no state.
GLuint gl_build_program(const GlHost& g, const char* vertex, const char* fragment, std::initializer_list<const char*> attributes);

// The size of surface `s` in pixels; false when EGL does not say.
bool egl_surface_size(EGLDisplay d, EGLSurface s, int* width, int* height);

}  // namespace arm32
