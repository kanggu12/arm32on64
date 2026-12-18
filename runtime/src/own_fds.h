// File descriptors that the runtime holds for itself: the guest's close, dup2 and dup3 leave them alone (syscalls.cpp),
// as numbers that are not open. Guest descriptors are the host's, so without this a guest that closes a number twice, or
// all numbers, closes one of these, and the file it opens next may get the number: the runtime would then write into the
// guest's file. Only the first 1024 are looked after, which is where the runtime's are.
#pragma once

#include <atomic>
#include <cstdint>

namespace arm32 {

// A bit for each descriptor.
inline std::atomic<std::uint64_t> g_own_fds[16];

// Marks a descriptor as the runtime's (after opening it), or no longer (after closing it).
inline void own_fd(int fd, bool own) {
    if (fd < 0 || fd >= 1024) return;
    const std::uint64_t bit = std::uint64_t{1} << (fd % 64);
    if (own) g_own_fds[fd / 64].fetch_or(bit);
    else g_own_fds[fd / 64].fetch_and(~bit);
}

inline bool is_own_fd(int fd) { return fd >= 0 && fd < 1024 && ((g_own_fds[fd / 64].load() >> (fd % 64)) & 1) != 0; }

}  // namespace arm32
