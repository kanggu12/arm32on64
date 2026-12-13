// Guest callbacks the host's loopers call: for descriptors, input queues (input_bridge.cpp) and sensor queues
// (android_bridge.cpp).
//
// A looper takes a copy of all callbacks it is about to call before it calls the first, so one may come after its
// registration is gone. The host gets a number for a guest callback, not its address: a number that is no longer here is
// ignored.
#pragma once

#include "runtime.h"

#include <android/looper.h>

namespace arm32 {

// What to register with the host for a guest callback and its data: without a callback the data alone, which a poll gives
// back as it is.
struct LooperCallback {
    ALooper_callbackFunc fn;
    void* data;
};
LooperCallback add_looper_callback(gaddr fn, gaddr data);
// After the host took it: it belongs to this descriptor of a looper, or to this queue (fd -1), and what did before goes.
void keep_looper_callback(const LooperCallback& cb, const void* owner, int fd);
// The host refused it, or has let go of what the owner registered.
void drop_looper_callback(const LooperCallback& cb);
void drop_looper_callback(const void* owner, int fd);

}  // namespace arm32
