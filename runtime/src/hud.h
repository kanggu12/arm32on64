// The performance overlay (setting hud): frame rate, a frame-time sparkline and the process's CPU use, drawn into the
// app's own frame just before it is swapped (hud.cpp; the layout in hud_layout.h).
#pragma once

#include <EGL/egl.h>
#include <jni.h>

namespace arm32 {

// Reads the setting and the display's density and size (through Java's DisplayMetrics, on a thread attached to the VM).
// Call once at the start, before the app makes its first context.
void hud_init(JNIEnv* env);

// Draws the overlay into surface s with the calling thread's current context, when the setting is on; call right
// before the app's eglSwapBuffers. Every piece of GL state it changes is put back as it was.
void hud_before_swap(EGLDisplay d, EGLSurface s);

}  // namespace arm32
