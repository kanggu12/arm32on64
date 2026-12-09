// A Unity app's own frame cap, Application.targetFrameRate, read and set through the IL2CPP API (see unity.cpp).
#pragma once

#include "framerate.h"
#include "guest.h"

#include <string>

namespace arm32 {

// Tells which guest library a proxy loaded: libil2cpp.so is the one whose API the frame cap goes through.
void unity_library_loaded(const std::string& name, gaddr handle);
// Called on Unity's main thread before each native render call (UnityPlayer.nativeRender): reads the app's frame target
// and, with the unityfps setting on, sets it.
void unity_render(Thread& thread);

}  // namespace arm32
