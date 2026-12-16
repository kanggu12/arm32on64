// Checks the table of areas of the SMAA passes (src/smaa_area.h) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/smaa_area_test.cpp src/smaa_area.cpp -o smaa_area_test && ./smaa_area_test
#include "smaa_area.h"

#include <cstdio>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

}  // namespace

int main() {
    const std::vector<std::uint8_t> table = arm32::smaa_area_table();
    const int side = arm32::kSmaaAreaSide;
    check(table.size() == static_cast<std::size_t>(side * side * 2), "two bytes a pixel");
    const auto at = [&](int x, int y, int c) { return static_cast<int>(table[static_cast<std::size_t>((y * side + x) * 2 + c)]); };
    // A line with no crossing edge at either end is straight: nothing to smooth.
    bool none = true;
    for (int y = 0; y < 16; ++y) {
        for (int x = 0; x < 16; ++x) none = none && at(x, y, 0) == 0 && at(x, y, 1) == 0;
    }
    check(none, "a straight line covers nothing more");
    // The same line seen from its other end covers the same.
    bool even = true;
    for (int y = 0; y < side; ++y) {
        for (int x = 0; x < side; ++x) even = even && at(x, y, 0) == at(y, x, 0) && at(x, y, 1) == at(y, x, 1);
    }
    check(even, "its ends count alike");
    // All of it against the table its authors publish, the part for edges along rows and columns: the sum (FNV-1a) of that
    // part's bytes, row by row.
    std::uint32_t sum = 2166136261u;
    for (const std::uint8_t b : table) sum = (sum ^ b) * 16777619u;
    if (sum != 0xbee51d39u) std::printf("the sum is 0x%08xu\n", sum);
    check(sum == 0xbee51d39u, "the published table, to the last bit");
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
