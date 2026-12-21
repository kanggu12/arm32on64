// A controller's mapping in an app whose 32-bit code reads its input queue (input_bridge.cpp), told by the activity
// (native_activity.cpp) what it alone knows: the window's size and the focus; and by the bootstrap, of a controller that
// went.
#pragma once

#include <jni.h>

namespace arm32 {

// The game's window, in pixels, as its views have it: the space the touches are in, and where it lies on the screen, which
// the raw coordinates of the runtime's touches add. Called on the app's main thread.
void pad_window(int width, int height, int left, int top);

// The window got the focus (the mapping is read again: one made on the phone's settings screen applies as the screen
// closes), or lost it (the controller's fingers lift). Called on the app's main thread.
void pad_focus(bool focused);

// Registers the bootstrap's arm32on64.Pad.controllerGone(int), which the bootstrap calls on the app's main thread as
// Android tells it a device went: the fingers that controller's sticks, d-pad and triggers held lift. The class is looked
// for by `env`'s FindClass, and where that does not see the app's classes (a NativeActivity's start, whose FindClass
// goes by Android's own class), by the class loader of `context`, if there is one. Without the class nothing happens.
void pad_listen(JNIEnv* env, jobject context);

}  // namespace arm32
