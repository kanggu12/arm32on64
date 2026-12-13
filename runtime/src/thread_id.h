// The ids of the threads that run guest code, which are the host's. Android 6's C library keeps the thread that holds a
// recursive mutex in 16 bits: one with a larger id does not know its own mutex again and waits for itself. Phones give ids
// up to 32768, as the kernel does without being told, but a maker may raise that (kernel.pid_max).
#pragma once

#include <atomic>

namespace arm32 {

// The largest id the guest's library can keep.
constexpr int kMostThreadId = 0xffff;

// Whether `tid` is the first id that does not fit, `told` being false until then: for one line in the log, of use when a
// thread hangs much later.
inline bool first_too_large(int tid, std::atomic<bool>& told) { return tid > kMostThreadId && !told.exchange(true); }

}  // namespace arm32
