// Frame pacing for the app's window (see pacing.cpp).
#pragma once

#include <EGL/egl.h>

#include <atomic>
#include <cstdint>

namespace arm32 {

// Whether frames are to be paced: the pacing setting (on unless "off") and an app frame rate (framerate.h).
bool pacing_enabled();
// True while the swaps are being paced; the app's own frame limiter then has to stay above the
// app frame rate, or the two fight (unity.cpp doubles a Unity app's cap meanwhile).
bool pacing_active();
// The swap interval for the app's eglSwapInterval(asked): its own, except while frames are paced,
// which needs 1 (no swap may replace a queued frame). `asked` is kept for when pacing stops.
EGLint pacing_swap_interval(EGLint asked);
// While the frame rate follows the display (framerate.h): the rate in use, 60 until the display's
// refresh rate is known, then that rate, one step lower each time frames did not keep up with it.
float followed_frame_rate();
// The rate the app's window asks the display for while following: 144, lower after each step down.
float followed_window_rate();
// The render scale while it goes by what the GPU manages (the setting scale at "auto", scale_follow.h): 100 at the start.
int pacing_render_scale();
// With stats on, called when the app is handed a finger coming down on the screen, at `when` on the monotonic clock.
void pacing_touched(std::int64_t when);
// Reads the phone's thermal status for the frame rate's next check. A call into the system: from a
// thread of its own, every few seconds.
void pacing_thermal_tick();
// Called when the app makes a window surface: only those are paced.
void pacing_window_surface(EGLSurface surface);
// Called when the app destroys a surface: a new one at the same address starts over.
void pacing_surface_destroyed(EGLSurface surface);
// Holds a frame up as the test aids slowframe and slowgpu ask. Before the frame is finished.
void pacing_slow_frame();
// eglSwapBuffers with pacing: the frame is shown a whole number of refreshes after the one before,
// and the call returns when the next frame should start.
EGLBoolean paced_swap(EGLDisplay display, EGLSurface surface);

}  // namespace arm32
