// Checks the table whose entries never move (src/growing_table.h) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/growing_table_test.cpp -o growing_table_test && ./growing_table_test
//
// First step by step, then with threads that read by number while another adds.
#include "growing_table.h"

#include <cstdio>
#include <string>
#include <thread>
#include <vector>

namespace {

using arm32::GrowingTable;

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

// What entry n holds, long enough to be in memory of its own.
std::string text(std::uint32_t n) { return "the entry with the number " + std::to_string(n); }

void step_by_step() {
    GrowingTable<std::string> table;
    check(!table.at(0) && !table.at(1) && !table.at(~0u), "an empty table has no entries");
    check(table.add(text(1)) == 1, "numbers start at 1");
    const std::string* first = table.at(1);
    check(first && *first == text(1) && !table.at(2), "an entry by its number, and none after it");
    // Through several blocks.
    bool in_order = true;
    for (std::uint32_t n = 2; n <= 10000; ++n) in_order = in_order && table.add(text(n)) == n;
    check(in_order, "numbers follow one another");
    bool right = true;
    for (std::uint32_t n = 1; n <= 10000; ++n) right = right && table.at(n) && *table.at(n) == text(n);
    check(right, "each number has its own entry");
    check(table.at(1) == first, "the first entry is where it was");
    check(!table.at(10001) && !table.at(0), "a number not given out has no entry");
}

void with_threads() {
    GrowingTable<std::string> table;
    constexpr std::uint32_t kEntries = 50000;
    std::atomic<std::uint32_t> newest{0};
    std::atomic<int> wrong{0};
    std::vector<std::thread> readers;
    for (int i = 0; i < 4; ++i) {
        readers.emplace_back([&] {
            // The newest entry as soon as its number is known, one far from it, and the next, which is there or not.
            for (std::uint32_t n = 0; n < kEntries;) {
                n = newest.load(std::memory_order_acquire);
                for (std::uint32_t k : {n, n / 2, n + 1}) {
                    const std::string* s = table.at(k);
                    if (s ? *s != text(k) : k != 0 && k <= n) ++wrong;
                }
            }
        });
    }
    for (std::uint32_t n = 1; n <= kEntries; ++n) newest.store(table.add(text(n)), std::memory_order_release);
    for (auto& t : readers) t.join();
    check(wrong == 0, "threads find whole entries while another adds");
}

}  // namespace

int main() {
    step_by_step();
    with_threads();
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures != 0;
}
