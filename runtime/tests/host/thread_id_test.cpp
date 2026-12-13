// Checks when a thread id is told to be too large for the guest's C library (src/thread_id.h) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/thread_id_test.cpp -o thread_id_test && ./thread_id_test
#include "thread_id.h"

#include <cstdio>
#include <thread>
#include <vector>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

void one_thread() {
    using arm32::first_too_large;
    std::atomic<bool> told{false};
    check(!first_too_large(1, told) && !first_too_large(32768, told), "the ids of phones fit");
    check(!first_too_large(65535, told) && !told, "so does the largest of 16 bits, and nothing is told");
    check(first_too_large(65536, told), "the next one does not");
    check(!first_too_large(65536, told) && !first_too_large(4194303, told), "it is told once");
    check(!first_too_large(100, told), "one that fits after that is not told");
}

// Threads start at the same time.
void many_threads() {
    std::atomic<bool> told{false}, go{false};
    std::atomic<int> times{0};
    std::vector<std::thread> all;
    for (int i = 0; i < 8; ++i) {
        all.emplace_back([&, i] {
            while (!go) {}
            if (arm32::first_too_large(70000 + i, told)) ++times;
        });
    }
    go = true;
    for (auto& t : all) t.join();
    check(times == 1, "once among threads that start together");
}

}  // namespace

int main() {
    one_thread();
    many_threads();
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures != 0;
}
