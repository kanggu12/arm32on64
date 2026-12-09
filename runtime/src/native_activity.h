// NativeActivity apps (native_activity.cpp): the guest's ANativeActivity_onCreate behind the proxy's.
#pragma once

#include "guest.h"

#include <cstddef>

struct ANativeActivity;

namespace arm32 {

// Gives the guest an ANativeActivity of its own for the host's, points every host callback at the guest's, and calls
// the guest's ANativeActivity_onCreate (on_create) with it and a copy of the saved state. Call on the thread the host
// called the proxy on (the app's main thread), after the guest has started. False when the guest could not be given
// one (no guest thread, no guest memory): the activity then runs without native code.
bool native_activity_create(ANativeActivity* host, gaddr on_create, const void* saved, std::size_t saved_size);

}  // namespace arm32
