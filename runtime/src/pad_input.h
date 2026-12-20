// A controller's mapping in an app whose 32-bit code reads its input queue (input_bridge.cpp), told by the activity
// (native_activity.cpp) what it alone knows: the window's size and the focus.
#pragma once

namespace arm32 {

// The game's window, in pixels, as its views have it: the space the touches are in. Called on the app's main thread.
void pad_window(int width, int height);

// The window got the focus (the mapping is read again: one made on the phone's settings screen applies as the screen
// closes), or lost it (the controller's fingers lift). Called on the app's main thread.
void pad_focus(bool focused);

}  // namespace arm32
