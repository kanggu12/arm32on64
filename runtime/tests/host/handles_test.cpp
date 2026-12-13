// Checks the table of 32-bit handles for host objects (src/handles.cpp) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/handles_test.cpp src/handles.cpp -o handles_test && ./handles_test
//
// What matters is the moment an object is freed: an allocator may hand its address to another thread's new object before
// the thread that freed it gets to say so here. First step by step, then with threads and an allocator that always hands
// out the address freed last.
#include "handles.h"

#include <atomic>
#include <cstdarg>
#include <cstdio>
#include <thread>

// The runtime's log, which the table writes bad handles to.
namespace arm32 {
std::atomic<int> g_logged{0};
void log(const char*, ...) { ++g_logged; }
}  // namespace arm32

namespace {

using arm32::HandleKind;
using arm32::HandleTable;

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

void step_by_step() {
    HandleTable table;
    int a = 0, b = 0;
    const auto kind = HandleKind::kAsset;
    check(table.put(kind, nullptr) == 0 && table.get(kind, 0) == nullptr, "null is handle 0");
    const std::uint32_t h = table.put(kind, &a);
    check(h != 0 && table.put(kind, &a) == h && table.get(kind, h) == &a, "one object, one handle");
    check(table.put(HandleKind::kAssetDir, &a) != h, "kinds have handles of their own");
    check(table.get(HandleKind::kWindow, h) == nullptr && table.part(HandleKind::kWindow, h) == nullptr, "a handle of another kind is null");
    check(table.get(HandleKind::kAny, h) == &a, "any kind");
    table.drop(HandleKind::kWindow, h);
    check(table.get(kind, h) == &a, "and is not dropped by it");

    // Freed, and the address taken by a new object before the old one's handle is dropped.
    check(table.part(kind, h) == &a, "the object of a handle");
    const std::uint32_t taken = table.put(kind, &a);
    check(taken != h && table.get(kind, h) == &a && table.get(kind, taken) == &a, "a new object at the address gets a handle of its own");
    table.drop(kind, h);
    check(table.get(kind, h) == nullptr && table.get(kind, taken) == &a && table.put(kind, &a) == taken, "and keeps it when the old one goes");

    // Not freed after all.
    const std::uint32_t kept = table.put(kind, &b);
    table.part(kind, kept);
    table.join(kind, kept);
    check(table.put(kind, &b) == kept && table.get(kind, kept) == &b, "an object the host did not free keeps its handle");
    table.part(kind, kept);
    const std::uint32_t second = table.put(kind, &b);
    table.join(kind, kept);
    check(table.put(kind, &b) == second, "or has the one it was given meanwhile");
    table.drop(kind, kept);
    check(table.get(kind, second) == &b, "which then stays");
    // Twice, as a program may do by mistake.
    table.drop(kind, kept);
    check(table.part(kind, kept) == nullptr && table.get(kind, second) == &b, "a handle that is gone stays gone");
}

// Memory for objects, of which the last one freed is the next one given out.
struct Allocator {
    std::mutex lock;
    std::vector<int*> free;
    int storage[8] = {};
    Allocator() {
        for (int& s : storage) free.push_back(&s);
    }
    int* take() {
        std::lock_guard<std::mutex> l(lock);
        int* p = free.back();
        free.pop_back();
        return p;
    }
    void give(int* p) {
        std::lock_guard<std::mutex> l(lock);
        free.push_back(p);
    }
};

void threads() {
    HandleTable table;
    Allocator allocator;
    std::atomic<int> lost{0};
    const int before = arm32::g_logged;
    std::vector<std::thread> all;
    for (int i = 0; i < 4; ++i) {
        all.emplace_back([&] {
            for (int n = 0; n < 200000; ++n) {
                int* p = allocator.take();
                const std::uint32_t h = table.put(HandleKind::kAsset, p);
                if (table.get(HandleKind::kAsset, h) != p) ++lost;
                allocator.give(static_cast<int*>(table.part(HandleKind::kAsset, h)));
                table.drop(HandleKind::kAsset, h);
            }
        });
    }
    for (auto& t : all) t.join();
    check(lost == 0 && arm32::g_logged == before, "no object loses its handle to another thread's");
}

}  // namespace

int main() {
    step_by_step();
    threads();
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures != 0;
}
