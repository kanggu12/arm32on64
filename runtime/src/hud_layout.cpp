// The performance overlay's layout (hud_layout.h).
#include "hud_layout.h"

#include <algorithm>
#include <cmath>
#include <cstdlib>

namespace arm32 {

namespace {

// A 5 by 7 pixel font, one byte a row from the top, the left pixel in bit 4: small enough to draw as a few rectangles
// a character, and every glyph the overlay needs.
struct Glyph {
    char c;
    std::uint8_t rows[7];
};
constexpr Glyph kFont[] = {
    {'0', {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E}}, {'1', {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E}},
    {'2', {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F}}, {'3', {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E}},
    {'4', {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02}}, {'5', {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E}},
    {'6', {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E}}, {'7', {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08}},
    {'8', {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E}}, {'9', {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C}},
    {'.', {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C}}, {'%', {0x18, 0x19, 0x02, 0x04, 0x08, 0x13, 0x03}},
    {' ', {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}}, {'F', {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10}},
    {'P', {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10}}, {'S', {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E}},
    {'M', {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11}}, {'C', {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E}},
    {'U', {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E}},
};

const Glyph* glyph(char c) {
    for (const Glyph& g : kFont) {
        if (g.c == c) return &g;
    }
    return nullptr;
}

// The layout in font pixels ("units"): a padding round the inside, two text lines of 7 with the sparkline between,
// 16 characters of 6 (5 and a gap) across, which is also the sparkline's columns (kHudColumns).
constexpr int kPad = 3, kText = 7, kGap = 3, kSpark = 14, kAdvance = 6, kChars = 16;
constexpr int kContentWidth = kChars * kAdvance - 1;
static_assert(kContentWidth == kHudColumns, "a sparkline column a font pixel");
constexpr int kBoxWidth = kContentWidth + 2 * kPad;
constexpr int kBoxHeight = kPad + kText + kGap + kSpark + kGap + kText + kPad;
// A font pixel is 1.5 density-independent pixels: text about 10 dp high, legible at arm's length on any density. The
// box sits 16 dp right of the left edge or of a camera cut-out there, and 12 dp below the status bar or a cut-out at
// the top (the status bar taken as 24 dp, the usual one, when its height is not known).
constexpr float kUnitDp = 1.5f, kLeftDp = 16, kBelowBarDp = 12, kBarDp = 24;
// The sparkline's full height is a frame of 50 ms (20 fps): a 60 Hz frame fills a third, a dropped one two thirds.
constexpr double kSparkFullMs = 50;

// Colours: a neutral dark box that keeps white text legible on any picture, the frames in white, and the frames that
// took more than half again the target in amber (kHudLate), the only colour, since they are what the overlay is for.
constexpr HudColour kBox{0, 0, 0, 150}, kChart{255, 255, 255, 22}, kInk{255, 255, 255, 240}, kFrame{255, 255, 255, 190},
    kTarget{255, 255, 255, 110};

// Corners in whole pixels (the layout keeps to them); none past the index buffer's size.
void rect(std::vector<HudVertex>& out, float x0, float y0, float x1, float y1, HudColour c) {
    if (out.size() >= static_cast<std::size_t>(kHudMaxRects * kHudCorners)) return;
    const auto px = [](float v) { return static_cast<std::int16_t>(std::lround(v)); };
    out.push_back({px(x0), px(y0), c.r, c.g, c.b, c.a});
    out.push_back({px(x1), px(y0), c.r, c.g, c.b, c.a});
    out.push_back({px(x0), px(y1), c.r, c.g, c.b, c.a});
    out.push_back({px(x1), px(y1), c.r, c.g, c.b, c.a});
}

// A line of text from (x, y), its top-left corner, at `unit` pixels a font pixel: each row's runs of lit pixels as one
// rectangle. Characters the font lacks are left as gaps.
void text(std::vector<HudVertex>& out, const std::string& s, float x, float y, float unit) {
    for (std::size_t i = 0; i < s.size() && i < static_cast<std::size_t>(kChars); ++i) {
        const Glyph* g = glyph(s[i]);
        if (!g) continue;
        const float gx = x + static_cast<float>(i * kAdvance) * unit;
        for (int row = 0; row < 7; ++row) {
            const int bits = g->rows[row];
            for (int col = 0; col < 5;) {
                if (!(bits & (0x10 >> col))) {
                    ++col;
                    continue;
                }
                int end = col;
                while (end < 5 && (bits & (0x10 >> end))) ++end;
                rect(out, gx + static_cast<float>(col) * unit, y + static_cast<float>(row) * unit, gx + static_cast<float>(end) * unit,
                     y + static_cast<float>(row + 1) * unit, kInk);
                col = end;
            }
        }
    }
}

}  // namespace

void HudFrames::add(std::int64_t now) {
    times_.push_back(now);
    // One time before the window stays: the first frame in the window needs its start.
    while (times_.size() > 2 && times_[1] <= now - kWindow) times_.pop_front();
}

int HudFrames::frames(std::int64_t now) const {
    int n = 0;
    for (auto it = times_.rbegin(); it != times_.rend() && *it > now - 1'000'000'000; ++it) ++n;
    return n;
}

double HudFrames::mean_ms(std::int64_t now) const {
    // From the oldest frame in the last second to the newest: n frames are n - 1 intervals.
    std::int64_t first = 0, last = 0;
    int n = 0;
    for (auto it = times_.rbegin(); it != times_.rend() && *it > now - 1'000'000'000; ++it) {
        if (n == 0) last = *it;
        first = *it;
        ++n;
    }
    return n < 2 ? 0 : static_cast<double>(last - first) / 1e6 / (n - 1);
}

long long cpu_ticks_from_stat(const std::string& text) {
    // "pid (name) state ppid ...": utime and stime are the 14th and 15th fields, the 12th and 13th after the name.
    const std::size_t close = text.rfind(')');
    if (close == std::string::npos) return -1;
    const char* p = text.c_str() + close + 1;
    long long utime = -1, stime = -1;
    for (int field = 3; field <= 15; ++field) {
        while (*p == ' ') ++p;
        if (!*p) return -1;
        char* end = nullptr;
        const long long v = std::strtoll(p, &end, 10);
        if (field == 14) utime = v;
        if (field == 15) stime = v;
        // The state (field 3) is a letter, which strtoll does not read: step over the word either way.
        while (*p && *p != ' ') ++p;
    }
    return utime < 0 || stime < 0 ? -1 : utime + stime;
}

double cpu_percent(long long ticks_before, long long ticks_after, std::int64_t elapsed_ns, long ticks_per_second) {
    if (elapsed_ns <= 0 || ticks_per_second <= 0 || ticks_after < ticks_before) return 0;
    return static_cast<double>(ticks_after - ticks_before) / static_cast<double>(ticks_per_second) * 1e9 / static_cast<double>(elapsed_ns) * 100;
}

bool hud_has_glyph(char c) { return glyph(c) != nullptr; }

HudBox hud_layout(const HudInput& in, std::vector<HudVertex>& out) {
    out.clear();
    // Whole pixels a font pixel, so that the letters stay sharp; smaller ones on a surface too small for the box.
    float unit = std::max(1.0f, std::round(kUnitDp * in.px_per_dp));
    const float bar = in.top_inset > 0 ? in.top_inset : kBarDp * in.px_per_dp;
    const float x = std::round(in.left_inset + kLeftDp * in.px_per_dp), y = std::round(bar + kBelowBarDp * in.px_per_dp);
    const auto fits = [&](float u) {
        return x + kBoxWidth * u <= static_cast<float>(in.surface_width) && y + kBoxHeight * u <= static_cast<float>(in.surface_height);
    };
    while (unit > 1 && !fits(unit)) unit -= 1;
    if (!fits(unit)) return HudBox{0, 0, 0, 0, 0, 0};
    const float w = kBoxWidth * unit, h = kBoxHeight * unit;
    rect(out, x, y, x + w, y + h, kBox);
    const float left = x + kPad * unit, width = kContentWidth * unit;
    text(out, in.top, left, y + kPad * unit, unit);
    // The sparkline: a faint field that shows the chart's extent, and a column a font pixel wide for every 21 ms of the
    // last two seconds (now at the right), whose corners the shader raises to the column's height (HudVertex).
    const float chart_top = y + (kPad + kText + kGap) * unit, chart_bottom = chart_top + kSpark * unit;
    rect(out, left, chart_top, left + width, chart_bottom, kChart);
    for (int c = 0; c < kHudColumns; ++c) {
        const float x0 = left + static_cast<float>(c) * unit;
        rect(out, x0, static_cast<float>(-(2 + 2 * c)), x0 + unit, static_cast<float>(-(1 + 2 * c)), kFrame);
    }
    // The target frame time as a thin line across, over the columns.
    if (in.target_ms > 0 && in.target_ms < kSparkFullMs) {
        const float ty = chart_bottom - static_cast<float>(in.target_ms / kSparkFullMs) * kSpark * unit;
        const float thick = std::max(1.0f, std::round(unit / 2));
        const float top = std::round(ty - thick / 2);
        rect(out, left, top, left + width, top + thick, kTarget);
    }
    text(out, in.bottom, left, chart_bottom + kGap * unit, unit);
    return HudBox{x, y, w, h, unit, chart_bottom};
}

void hud_bars(const std::deque<std::int64_t>& times, std::int64_t now, float target_ms, const HudBox& box, float* out) {
    std::fill(out, out + kHudColumns, 0.0f);
    const double start = static_cast<double>(now - HudFrames::kWindow), column = static_cast<double>(HudFrames::kWindow) / kHudColumns;
    for (std::size_t i = 1; i < times.size(); ++i) {
        const double a = static_cast<double>(times[i - 1]), b = static_cast<double>(times[i]);
        if (b <= start) continue;
        // The columns the frame overlaps, from the one it started in to the one it ended in.
        const int c0 = std::clamp(static_cast<int>(std::floor((std::max(a, start) - start) / column)), 0, kHudColumns - 1);
        const int c1 = std::clamp(static_cast<int>(std::ceil((b - start) / column)) - 1, c0, kHudColumns - 1);
        const double ms = (b - a) / 1e6;
        const float h = std::max(1.0f, std::round(static_cast<float>(std::min(ms, kSparkFullMs) / kSparkFullMs) * kSpark * box.unit));
        const bool late = target_ms > 0 && ms > target_ms * 1.5;
        for (int c = c0; c <= c1; ++c) {
            // The longest frame in the column, and late if any of its frames was.
            const bool was_late = out[c] < 0;
            const float tallest = std::max(std::fabs(out[c]), h);
            out[c] = late || was_late ? -tallest : tallest;
        }
    }
}

}  // namespace arm32
