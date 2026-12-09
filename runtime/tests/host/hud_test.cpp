// Checks the performance overlay's numbers and layout (src/hud_layout.cpp) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/hud_test.cpp src/hud_layout.cpp -o hud_test && ./hud_test
//
// The CPU ticks come out of a stat line whose process name holds spaces and parentheses, the frame rate and mean of a
// steady 60 Hz run, the box sits at its margins (below the status bar, clear of a camera cut-out) in whole pixels a
// font pixel on phones of several densities and stays inside the surface, every rectangle lies in the box and the
// sparkline's columns on its baseline, a long frame makes the only late columns, a steady run at 60 or 1000 Hz makes
// even ones, and a surface too small for the box gets none.
#include "hud_layout.h"

#include <cmath>
#include <cstdint>
#include <cstdio>
#include <string>
#include <vector>

namespace {

using arm32::HudBox;
using arm32::HudFrames;
using arm32::HudInput;
using arm32::HudVertex;

constexpr std::int64_t kMs = 1000000;

int g_checks = 0, g_failures = 0;

// One check: its name, and what was seen when it did not hold.
void check(bool ok, const std::string& what, const std::string& seen = "") {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s%s%s\n", what.c_str(), seen.empty() ? "" : ": ", seen.c_str());
}

std::string num(double v) {
    char b[32];
    std::snprintf(b, sizeof b, "%.3f", v);
    return b;
}

void stat_lines() {
    // utime 1200 and stime 34 are the 14th and 15th fields; a name such as "a) b (c" must not shift them.
    const std::string line = "4563 (a) b (c) S 1 0 0 0 -1 4194624 5 0 0 0 1200 34 0 0 20 0 30 0 99 0\n";
    check(arm32::cpu_ticks_from_stat("4563 (my app) S 1 0 0 0 -1 4194624 5 0 0 0 1200 34 0 0 20 0 30 0") == 1234, "plain stat line");
    check(arm32::cpu_ticks_from_stat(line) == 1234, "process name with spaces and parentheses",
          std::to_string(arm32::cpu_ticks_from_stat(line)));
    check(arm32::cpu_ticks_from_stat("") == -1, "empty text");
    check(arm32::cpu_ticks_from_stat("4563 (app) S 1 2") == -1, "line cut short");
    // 50 ticks of 100 a second in one second is half a core; two cores' worth reads 200.
    check(std::fabs(arm32::cpu_percent(1000, 1050, 1000 * kMs, 100) - 50) < 1e-9, "half a core");
    check(std::fabs(arm32::cpu_percent(1000, 1100, 500 * kMs, 100) - 200) < 1e-9, "two cores");
    check(arm32::cpu_percent(1000, 990, 1000 * kMs, 100) == 0, "ticks going back (a new process) read as none");
    check(arm32::cpu_percent(1000, 1050, 0, 100) == 0, "no time elapsed");
}

void frames() {
    HudFrames f;
    // Five seconds at 60 Hz, starting well after 0 on the clock.
    const std::int64_t start = 1000 * 1000 * kMs;
    std::int64_t now = start;
    for (int i = 0; i < 300; ++i) {
        now = start + static_cast<std::int64_t>(std::llround(i * 1e9 / 60));
        f.add(now);
    }
    check(f.frames(now) == 60, "60 frames in the last second", std::to_string(f.frames(now)));
    check(std::fabs(f.mean_ms(now) - 1000.0 / 60) < 0.01, "mean frame time", num(f.mean_ms(now)));
    // Two seconds and the one frame before them: 121 or 122 times kept, not five seconds' worth.
    const std::size_t kept = f.times().size();
    check(kept >= 121 && kept <= 122, "only the sparkline's two seconds kept", std::to_string(kept));
    check(f.times().front() <= now - HudFrames::kWindow && f.times()[1] > now - HudFrames::kWindow, "the frame before the window kept");
    // One frame: no mean.
    HudFrames one;
    one.add(start);
    check(one.frames(start) == 1 && one.mean_ms(start) == 0, "a single frame");
    // Nothing for a second: nothing in the last second.
    check(f.frames(now + 1500 * kMs) == 0, "a stopped app reads no frames");
}

// The overlay on a surface, at a density, below a status bar.
struct Laid {
    HudBox box;
    std::vector<HudVertex> v;
};
Laid lay(int width, int height, float px_per_dp, float top_inset = 0, float left_inset = 0) {
    HudInput in;
    in.surface_width = width;
    in.surface_height = height;
    in.px_per_dp = px_per_dp;
    in.top_inset = top_inset;
    in.left_inset = left_inset;
    in.top = "60 FPS 16.7 MS";
    in.bottom = "CPU 37%";
    in.target_ms = 1000.0f / 60;
    Laid l;
    l.box = arm32::hud_layout(in, l.v);
    return l;
}

// The sparkline's columns for three seconds at `hz`, the one frame 50 ms when `long_frame`.
std::vector<float> bars(const HudBox& box, int hz, bool long_frame) {
    HudFrames f;
    std::int64_t t = 5000 * kMs;
    for (int i = 0; i < 3 * hz; ++i) {
        t += (long_frame && i == 2 * hz) ? 50 * kMs : 1000 * kMs / hz;
        f.add(t);
    }
    std::vector<float> out(arm32::kHudColumns);
    arm32::hud_bars(f.times(), t, 1000.0f / 60, box, out.data());
    return out;
}

void layout() {
    // Phones' densities: 1.0 (mdpi), 2.0, 2.75 (the emulator's 440 dpi), 3.5: the box 16 dp from the left and 12 dp
    // below a status bar of 24 dp when its height is not known, a font pixel round(1.5 dp) whole pixels, the box 101 by
    // 40 of them.
    for (float d : {1.0f, 2.0f, 2.75f, 3.5f}) {
        const int w = static_cast<int>(std::lround(411 * d)), h = static_cast<int>(std::lround(869 * d));
        Laid l = lay(w, h, d);
        const std::string at = " at density " + num(d);
        const float unit = std::round(1.5f * d);
        check(l.box.unit == unit, "whole pixels a font pixel" + at, num(l.box.unit));
        check(l.box.x == std::round(16 * d) && l.box.y == std::round(36 * d), "margins" + at, num(l.box.x) + "," + num(l.box.y));
        check(l.box.width == 101 * unit && l.box.height == 40 * unit, "box size" + at, num(l.box.width) + "x" + num(l.box.height));
        check(!l.v.empty() && l.v.size() % arm32::kHudCorners == 0, "four corners a rectangle" + at, std::to_string(l.v.size()));
        // Every corner in the box, but the columns', which name their column and end (top or bottom) in y: one a font
        // pixel wide, side by side across the chart.
        bool inside = true, columns = true;
        int column_corners = 0;
        for (const HudVertex& p : l.v) {
            if (p.y < 0) {
                const int k = -p.y - 1, column = k / 2;
                const float left = l.box.x + 3 * unit + static_cast<float>(column) * unit;
                columns = columns && column < arm32::kHudColumns && (p.x == left || p.x == left + unit);
                ++column_corners;
                continue;
            }
            inside = inside && p.x >= l.box.x && p.x <= l.box.x + l.box.width && p.y >= l.box.y && p.y <= l.box.y + l.box.height;
        }
        check(inside, "every rectangle in the box" + at);
        check(columns && column_corners == arm32::kHudColumns * arm32::kHudCorners, "the sparkline's columns" + at,
              std::to_string(column_corners));
        check(l.box.chart_bottom > l.box.y && l.box.chart_bottom < l.box.y + l.box.height, "the baseline in the box" + at);
        // The box first, in neutral black at 59 %: the frame shows through, and white text reads on any picture. No
        // colour in the vertices: amber is the shader's, for late columns.
        check(l.v[0].r == 0 && l.v[0].g == 0 && l.v[0].b == 0 && l.v[0].a == 150, "neutral translucent box" + at);
        int coloured = 0;
        for (const HudVertex& p : l.v) coloured += !(p.r == p.g && p.g == p.b);
        check(coloured == 0, "grey vertices" + at, std::to_string(coloured));
        // Few rectangles, whatever the frames: the vertices go to the driver only when the text changes.
        check(l.v.size() / arm32::kHudCorners < 300, "rectangles" + at, std::to_string(l.v.size() / arm32::kHudCorners));
    }
    // The sparkline's columns: a steady 60 Hz run is even, a third of the chart high (16.7 of 50 ms), none late; the one
    // 50 ms frame makes the 2 to 4 columns it overlaps late and full height; 1000 Hz is as even, and low.
    {
        Laid l = lay(1080, 2280, 2.75f);
        const float full = 14 * l.box.unit, third = std::round(full / 3);
        std::vector<float> steady = bars(l.box, 60, false);
        bool even = true;
        for (float h : steady) even = even && h == third;
        check(even, "steady 60 Hz columns", num(steady[0]) + " .. " + num(steady[50]));
        std::vector<float> once = bars(l.box, 60, true);
        int late = 0;
        bool late_full = true;
        for (float h : once) {
            if (h < 0) {
                ++late;
                late_full = late_full && -h == full;
            }
        }
        check(late >= 2 && late <= 4 && late_full, "one long frame, its columns late", std::to_string(late));
        std::vector<float> fast = bars(l.box, 1000, false);
        bool low = true;
        for (float h : fast) low = low && h == 1;
        check(low, "steady 1000 Hz columns at the least height", num(fast[0]));
        // No frames: no columns.
        std::vector<float> none(arm32::kHudColumns, 5);
        arm32::hud_bars({}, 5000 * kMs, 16.7f, l.box, none.data());
        bool empty = true;
        for (float h : none) empty = empty && h == 0;
        check(empty, "no frames, no columns");
    }
    // Below the status bar or a cut-out at the top when its height is known (12 dp under it), and right of a cut-out at
    // the left (16 dp from it), as on a phone turned on its side with its camera there.
    {
        Laid l = lay(1080, 2340, 2.75f, 136);
        check(l.box.y == std::round(136 + 12 * 2.75f), "under a known status bar", num(l.box.y));
        Laid side = lay(2340, 1080, 2.75f, 66, 136);
        check(side.box.x == std::round(136 + 16 * 2.75f) && side.box.y == std::round(66 + 12 * 2.75f), "beside a cut-out at the left",
              num(side.box.x) + "," + num(side.box.y));
    }
    // A surface drawn smaller than the display (a game at 720 lines on a 1080 one) gets the box scaled down to it, and
    // one too small for even one pixel a font pixel gets none at all.
    {
        Laid l = lay(720, 1520, 2.75f * 720 / 1080);
        check(l.box.unit == std::round(1.5f * 2.75f * 720 / 1080), "scaled with the surface", num(l.box.unit));
        Laid narrow = lay(200, 2000, 2.75f);
        check(narrow.box.x + narrow.box.width <= 200 && narrow.box.unit >= 1, "narrow surface: smaller font pixels",
              num(narrow.box.unit));
        Laid tiny = lay(60, 40, 2.75f);
        check(tiny.box.width == 0 && tiny.v.empty(), "no room: nothing drawn");
    }
    // Every character the overlay writes has a glyph.
    for (char c : std::string("0123456789 .%FPSMCU")) check(arm32::hud_has_glyph(c), std::string("glyph ") + c);
    check(!arm32::hud_has_glyph('Z'), "no glyph for a letter it never writes");
}

}  // namespace

int main() {
    stat_lines();
    frames();
    layout();
    std::printf("%d checks\n", g_checks);
    if (g_failures) {
        std::printf("%d FAILED\n", g_failures);
        return 1;
    }
    std::printf("ALL CHECKS PASSED\n");
    return 0;
}
