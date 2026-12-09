// The performance overlay's numbers and shapes (hud.cpp draws them): frame rate, a frame-time sparkline of the last two
// seconds, and the process's CPU use, laid out as coloured rectangles in the surface's pixels. No GL here, so that the
// host tests can check it (tests/host/hud_test.cpp).
//
// The shapes change only when the text does (twice a second) or the surface's size; what changes every frame is the
// sparkline's column heights, which go to the shader as one uniform array. Sending vertices every frame costs a wait
// for the GPU on some drivers (0.1 ms a frame on the Android emulator); a uniform array does not.
#pragma once

#include <cstddef>
#include <cstdint>
#include <deque>
#include <string>
#include <vector>

namespace arm32 {

// One corner of a rectangle: a position in whole surface pixels, the top-left corner the origin, and a colour. A
// sparkline column's corners carry, in place of y, -(1 + 2 * column + top): the shader puts them at the column's
// height (hud_bars), the top ones up from the chart's bottom.
struct HudVertex {
    std::int16_t x, y;
    std::uint8_t r, g, b, a;
};
// The vertices of a rectangle, in hud_layout's output: top-left, top-right, bottom-left, bottom-right (two triangles,
// 0 1 2 and 1 3 2, through an index buffer).
constexpr int kHudCorners = 4;
// At most this many rectangles (the box, the sparkline's columns, two lines of text): the index buffer's size.
// hud_layout stops adding there.
constexpr int kHudMaxRects = 1024;
// The sparkline's columns, one font pixel wide each across the box's inside: one every 21 ms of the two seconds.
constexpr int kHudColumns = 95;

// A colour, 0 to 255 a channel, alpha last.
struct HudColour {
    std::uint8_t r, g, b, a;
};
// The columns of frames that took more than half again the target: amber, the overlay's only colour, since they are
// what it is for (the shader takes it as a uniform; every other colour is in the vertices).
constexpr HudColour kHudLate{255, 168, 48, 240};

// The frame timing the overlay shows: when each frame was handed to the display, over the last two seconds.
class HudFrames {
public:
    // How far back the sparkline reaches.
    static constexpr std::int64_t kWindow = 2'000'000'000;
    // A frame swapped at `now` (nanoseconds on a steady clock).
    void add(std::int64_t now);
    // Frames in the second before `now`.
    int frames(std::int64_t now) const;
    // Their mean time in milliseconds (0 with fewer than two).
    double mean_ms(std::int64_t now) const;
    // The swap times kept: the last two seconds' and the one before them, oldest first.
    const std::deque<std::int64_t>& times() const { return times_; }

private:
    std::deque<std::int64_t> times_;
};

// The process's CPU time (user and system) in clock ticks from the text of /proc/self/stat; -1 when the text is not
// such a line. The process's name, in parentheses, may itself hold spaces and parentheses: the fields are counted from
// the last ')'.
long long cpu_ticks_from_stat(const std::string& text);
// CPU use in percent of one core between two readings of ticks, `elapsed_ns` apart (100 is one core busy; more on several).
double cpu_percent(long long ticks_before, long long ticks_after, std::int64_t elapsed_ns, long ticks_per_second);

// What the overlay shows, apart from the frames.
struct HudInput {
    int surface_width = 0, surface_height = 0;  // pixels
    float px_per_dp = 1;                        // surface pixels per density-independent pixel
    float left_inset = 0;                       // surface pixels a camera cut-out takes at the left
    float top_inset = 0;                        // surface pixels the status bar or a cut-out covers at the top (0: not known)
    std::string top, bottom;                    // the text lines: frame rate, CPU use
    float target_ms = 0;                        // the frame time aimed at, drawn as a line (0: none)
};

// Where the overlay is, in surface pixels.
struct HudBox {
    float x, y, width, height;
    float unit;          // pixels per font pixel
    float chart_bottom;  // the sparkline's baseline, which its columns rise from
};

// Lays the overlay out into `out` (cleared first), as rectangles of kHudCorners vertices; returns its box. Nothing (an
// empty box) for a surface too small to hold it.
HudBox hud_layout(const HudInput& in, std::vector<HudVertex>& out);

// The sparkline's column heights in pixels for the frames swapped at `times` (HudFrames::times) in the two seconds
// before `now`, into `out` (kHudColumns of them, the newest at the right): each column as high as the longest frame
// that overlaps it took (a 50 ms frame the full height), negative when a frame in it took more than half again
// `target_ms`; 0 where no frame was.
void hud_bars(const std::deque<std::int64_t>& times, std::int64_t now, float target_ms, const HudBox& box, float* out);

// The characters the overlay's font has: digits, space, '.', '%' and the capitals of FPS, MS and CPU.
bool hud_has_glyph(char c);

}  // namespace arm32
