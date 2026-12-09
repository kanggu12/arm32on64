// The frame rate the app runs at, which pacing.cpp holds frames to, window_rate.cpp asks the display for and unity.cpp
// sets a Unity app's own cap to.
#pragma once

struct ANativeWindow;

namespace arm32 {

// The frame rate the app runs at:
//   - the framerate setting when it is a number (0: none; the app keeps its own pace, nothing is paced or asked),
//   - otherwise ("auto", the default) the display's refresh rate as pacing.cpp follows it, when the runtime can raise
//     the app's own cap to it (frame_rate_follows_display),
//   - otherwise the unityfps setting when it is a number,
//   - otherwise 60.
float app_frame_rate();
// True when the frame rate follows the display: framerate and unityfps both "auto", and a Unity (IL2CPP) app whose
// Application.targetFrameRate the runtime can read and set (unity.cpp). 60 until then.
bool frame_rate_follows_display();
// Asks the app's window for its rate again, after it changed (window_rate.cpp).
void request_window_frame_rate();
// Called when the app makes an EGL window surface on `window`: the window the frame rate is asked of from then on
// (window_rate.cpp).
void app_window_surface(ANativeWindow* window);
// The app's own frame target (Unity's Application.targetFrameRate) as last read on its main thread; 0 until known, and
// for an app that is not a Unity one.
int app_target_frame_rate();

}  // namespace arm32
