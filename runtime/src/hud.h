// The performance overlay (setting hud): frame rate, a frame-time sparkline and the process's CPU use, drawn into the
// app's own frame just before it is swapped (hud.cpp; the layout in hud_layout.h).
#pragma once

#include <EGL/egl.h>
#include <jni.h>

namespace arm32 {

// Reads the setting and the display's density and size (through Java's DisplayMetrics, on a thread attached to the VM).
// Call once at the start, before the app makes its first context.
void hud_init(JNIEnv* env);

// The app made context c (a new one, perhaps at the address of one it destroyed): the overlay starts over in it.
void hud_context_created(EGLContext c);
// The calling thread's current context is now c (EGL_NO_CONTEXT: none).
void hud_context_current(EGLContext c);

// Draws the overlay into surface s with the calling thread's current context, when the setting is on; call right
// before the app's eglSwapBuffers. Every piece of GL state it changes is put back as it was.
void hud_before_swap(EGLDisplay d, EGLSurface s);

// True while the overlay is on: the GL bridge then reports the app's calls that change the state the overlay changes
// (tools/gen_gl.py, WATCHED), so that it knows that state without asking the driver for it every frame.
extern bool g_gl_watch;
// The one reported from gl_special.cpp (GLsizei and GLuint are int and unsigned int).
void watch_glDeleteBuffers(int n, const unsigned* names);

}  // namespace arm32
