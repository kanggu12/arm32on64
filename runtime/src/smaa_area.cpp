// SMAA's table of areas (smaa_area.h).
#include "smaa_area.h"

#include <algorithm>
#include <cmath>

namespace arm32 {

namespace {

constexpr int kSquare = 16;  // the distances in one square of the table, each the square of its place

// What is covered below the edge and above it.
struct Area {
    double below = 0, above = 0;
};

Area operator+(const Area& a, const Area& b) { return {a.below + b.below, a.above + b.above}; }

// What the line from (x1, y1) to (x2, y2) covers of the pixel from `x` to x + 1: between it and the edge, y = 0.
Area under(double x1, double y1, double x2, double y2, double x) {
    if (x + 1 <= x1 || x >= x2) return {};
    const double slope = (y2 - y1) / (x2 - x1);
    const double left = y1 + slope * (x - x1), right = y1 + slope * (x + 1 - x1);
    if ((left < 0) == (right < 0) || std::abs(left) < 1e-4 || std::abs(right) < 1e-4) {
        const double mean = (left + right) / 2;
        return mean < 0 ? Area{-mean, 0} : Area{0, mean};
    }
    // It crosses the edge within the pixel, with a triangle on each side; one that only starts or ends there has one.
    const double cross = x1 - y1 / slope;
    const double first = cross > x1 ? left * (cross - x) / 2 : 0, second = cross < x2 ? right * (x + 1 - cross) / 2 : 0;
    return {std::max({-first, -second, 0.0}), std::max({first, second, 0.0})};
}

// A short bump is drawn fuller than its area, so that a line a few pixels long still shows as a curve.
Area fuller(const Area& a, double length) {
    const double p = std::min(length / 32, 1.0);
    const auto one = [&](double v) { return std::sqrt(v * 2) * 0.5 * (1 - p) + v * p; };
    return {one(a.below), one(a.above)};
}

// The pixel `left` pixels from the left end of a line and `right` from its right one. `from` and `to` are where the
// smoothed line starts and ends, half a pixel below the edge (-1), above it (1), or on it where nothing crosses or both
// sides do (0).
Area line(int from, int to, int left, int right) {
    const double length = left + right + 1, middle = length / 2;
    // From one side to the other it runs straight through; else each half goes to the edge's middle.
    if (from * to < 0) return under(0, from * 0.5, length, to * 0.5, left);
    Area a, b;
    // With one end alone the line has only that half, and the pixel in its middle belongs to it.
    if (from && (to || left <= right)) a = under(0, from * 0.5, middle, 0, left);
    if (to && (from || left >= right)) b = under(middle, 0, length, to * 0.5, left);
    return from && to ? fuller(a, length) + fuller(b, length) : a + b;
}

}  // namespace

std::vector<std::uint8_t> smaa_area_table() {
    std::vector<std::uint8_t> table(kSmaaAreaSide * kSmaaAreaSide * 2);
    // What crosses the line at an end, by its square: nothing, an edge below, none of these, one above, both.
    for (int l : {0, 1, 3, 4}) {
        for (int r : {0, 1, 3, 4}) {
            const auto side = [](int end) { return end == 1 ? 1 : end == 3 ? -1 : 0; };
            int from = side(l), to = side(r);
            // An end with both crossing goes on from the other one's side to the opposite one.
            if (l == 4 && r != 4) from = -to;
            if (r == 4 && l != 4) to = -from;
            for (int y = 0; y < kSquare; ++y) {
                for (int x = 0; x < kSquare; ++x) {
                    const Area a = line(from, to, x * x, y * y);
                    const std::size_t at = static_cast<std::size_t>(((r * kSquare + y) * kSmaaAreaSide + l * kSquare + x) * 2);
                    table[at] = static_cast<std::uint8_t>(a.below * 255);
                    table[at + 1] = static_cast<std::uint8_t>(a.above * 255);
                }
            }
        }
    }
    return table;
}

}  // namespace arm32
