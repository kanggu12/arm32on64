// Which of a thread's guest copies of Java direct buffers to give back before it makes a new one (jni_bridge.cpp's
// shadow_for). A copy is idle once the native call that took it has returned; an idle copy is kept for the next call with
// the same buffer (an audio or video callback gets the same one every time), but a Java buffer that is gone never comes
// back, and nothing tells the bridge when it goes. Two rules, both only for idle copies:
// - stale: an idle copy unused for kStaleAfter seconds goes. A buffer still in use is used far more often than that, and
//   one that is not is copied in again at its next use, as an evicted one always was. Without it, a thread that took a new
//   128 KB buffer for each of an app's web requests kept every copy until 16 MB of them, growing all session long in the
//   guest's memory, for each such thread.
// - room: the oldest idle copies go until the idle ones and the new one fit kMostIdle.
// Copies in an open native call, or handed out outside any (the guest may still be using the address), never go here.
#pragma once

#include <algorithm>
#include <cstddef>
#include <cstdint>
#include <vector>

namespace arm32::shadow_cache {

// The idle bytes a thread keeps at the most, the new copy counted in.
constexpr std::size_t kMostIdle = 16 << 20;
// Seconds without a use after which an idle copy goes.
constexpr double kStaleAfter = 10.0;

struct Copy {
    std::size_t size = 0;
    // In an open native call, or handed out outside any: never given back here.
    bool busy = false;
    // Its last use, on the thread's own counter (larger is later), for the room rule's order.
    std::uint64_t last_use = 0;
    // Seconds since its last use.
    double idle_seconds = 0;
};

// The places in `copies` of those to give back before a new copy of `new_size` bytes is made, in no particular order.
inline std::vector<std::size_t> to_drop(const std::vector<Copy>& copies, std::size_t new_size) {
    std::vector<std::size_t> drop;
    // What is idle and kept: its bytes, and the places in it, oldest first for the room rule.
    std::size_t idle = 0;
    std::vector<std::size_t> kept;
    for (std::size_t i = 0; i < copies.size(); ++i) {
        const Copy& c = copies[i];
        if (c.busy) continue;
        // Stale: gone whatever room there is.
        if (c.idle_seconds >= kStaleAfter) {
            drop.push_back(i);
            continue;
        }
        idle += c.size;
        kept.push_back(i);
    }
    std::sort(kept.begin(), kept.end(), [&](std::size_t a, std::size_t b) { return copies[a].last_use < copies[b].last_use; });
    // Room: the oldest of the rest until the idle ones and the new one fit.
    for (std::size_t i = 0; i < kept.size() && idle + new_size > kMostIdle; ++i) {
        idle -= copies[kept[i]].size;
        drop.push_back(kept[i]);
    }
    return drop;
}

}  // namespace arm32::shadow_cache
