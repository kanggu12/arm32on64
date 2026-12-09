// Checks which guest copies of Java direct buffers a thread gives back before a new one (src/shadow_cache.h) on the
// build machine:
//   c++ -std=c++20 -Isrc tests/host/shadow_cache_test.cpp -o shadow_cache_test && ./shadow_cache_test
//
// An app's request threads may take a new 128 KB direct buffer for each web request. Their copies stayed, one a request,
// until a thread held 16 MB of them. An idle copy unused for a while goes; a copy in use, and the room rule, stay.
#include "shadow_cache.h"

#include <algorithm>
#include <cstdio>
#include <string>
#include <vector>

namespace {

namespace sc = arm32::shadow_cache;

int g_checks = 0, g_failures = 0;

void check(bool ok, const std::string& what) {
    ++g_checks;
    if (!ok) ++g_failures;
    std::printf("%s %s\n", ok ? "ok  " : "FAIL", what.c_str());
}

// An idle copy of `size` bytes, used last at `last_use` on the thread's counter and `seconds` ago.
sc::Copy idle(std::size_t size, std::uint64_t last_use, double seconds) { return sc::Copy{size, false, last_use, seconds}; }

// The places given back, in order, for comparing.
std::vector<std::size_t> dropped(const std::vector<sc::Copy>& copies, std::size_t new_size) {
    std::vector<std::size_t> d = sc::to_drop(copies, new_size);
    std::sort(d.begin(), d.end());
    return d;
}

constexpr std::size_t kRequest = 128 << 10;

}  // namespace

int main() {
    // A request thread after twenty requests a minute apart: each copy idle since its request, the newest 60 s ago.
    {
        std::vector<sc::Copy> copies;
        for (int i = 0; i < 20; ++i) copies.push_back(idle(kRequest, static_cast<std::uint64_t>(i + 1), 60.0 * (20 - i)));
        const std::vector<std::size_t> d = dropped(copies, kRequest);
        check(d.size() == 20, "twenty idle 128 KB copies a minute and more old, before the next request's: all " + std::to_string(d.size()) +
                                  " of them given back (want 20; before, none until 16 MB of them)");
    }
    // Copies in use are kept, however old: one in an open native call, one handed out outside any.
    {
        std::vector<sc::Copy> copies = {sc::Copy{kRequest, true, 1, 600.0}, sc::Copy{kRequest, true, 2, 600.0}, idle(kRequest, 3, 600.0)};
        const std::vector<std::size_t> d = dropped(copies, kRequest);
        check((d == std::vector<std::size_t>{2}), "an old copy in a call and one handed out outside any are kept; the old idle one goes");
    }
    // A callback's buffers, used at every call: idle a few milliseconds, kept, so nothing is copied in again.
    {
        std::vector<sc::Copy> copies = {idle(1382400, 10, 0.016), idle(1382400, 11, 0.016), idle(65536, 12, 0.01), idle(847, 13, 0.002)};
        check(dropped(copies, kRequest).empty(), "buffers used a moment ago, under 16 MB with the new one, are all kept");
    }
    // Just under the stale age: kept; at it: given back.
    {
        std::vector<sc::Copy> copies = {idle(kRequest, 1, sc::kStaleAfter - 0.5), idle(kRequest, 2, sc::kStaleAfter)};
        check((dropped(copies, kRequest) == std::vector<std::size_t>{1}), "an idle copy goes at 10 s without a use, not before");
    }
    // The room rule as it was: fresh idle copies over 16 MB with the new one, the oldest go until they fit.
    {
        std::vector<sc::Copy> copies;
        for (int i = 0; i < 6; ++i) copies.push_back(idle(3 << 20, static_cast<std::uint64_t>(10 - i), 1.0));
        // 18 MB idle, 3 MB more to come: the two oldest (last uses 5 and 6, at places 5 and 4) leave 12 + 3 = 15 MB.
        const std::vector<std::size_t> d = dropped(copies, 3 << 20);
        check((d == std::vector<std::size_t>{4, 5}), "fresh copies over 16 MB with the new one: the oldest two go, " + std::to_string(d.size()) + " given back");
    }
    // Stale ones count for room too: going first, they leave room for the fresh ones.
    {
        std::vector<sc::Copy> copies;
        for (int i = 0; i < 4; ++i) copies.push_back(idle(4 << 20, static_cast<std::uint64_t>(i + 1), 30.0));
        copies.push_back(idle(4 << 20, 9, 0.5));
        const std::vector<std::size_t> d = dropped(copies, 4 << 20);
        check((d == std::vector<std::size_t>{0, 1, 2, 3}), "four stale copies of 4 MB go and the fresh one stays, with room for the new one");
    }
    std::printf("%d checks\n", g_checks);
    if (g_failures) {
        std::printf("%d FAILED\n", g_failures);
        return 1;
    }
    std::printf("ALL CHECKS PASSED\n");
    return 0;
}
