// Sizes and rectangles between the window as the app knows it and the buffer its frame is drawn in (own_frame.cpp).
// Plain arithmetic, which the build machine tests (tests/host/frame_scale_test.cpp).
#pragma once

#include <algorithm>
#include <cmath>

namespace arm32 {

// x, y, width and height from the bottom left, as glViewport has them.
struct FrameBox {
    int x = 0, y = 0, w = 0, h = 0;
    bool operator==(const FrameBox&) const = default;
};

// A side of the buffer: `percent` of the window's, at least a pixel.
inline int frame_side(int window, int percent) {
    return std::max(1, static_cast<int>(std::lround(static_cast<double>(window) * percent / 100)));
}

struct FrameScale {
    int app_w = 1, app_h = 1;  // the window, as the app knows it
    int w = 1, h = 1;          // the buffer
    bool operator==(const FrameScale&) const = default;
    bool same_size() const { return app_w == w && app_h == h; }
    // How many buffer pixels one of the app's is, across and down.
    double across() const { return static_cast<double>(w) / app_w; }
    double down() const { return static_cast<double>(h) / app_h; }
    // A coordinate of the app's in the buffer. Both edges of a rectangle go through this, so two that touch in the window
    // still touch in the buffer, with neither a gap nor an overlap.
    int x(int v) const { return static_cast<int>(std::lround(v * across())); }
    int y(int v) const { return static_cast<int>(std::lround(v * down())); }
    // A rectangle of the app's in the buffer. One that is there at all keeps a pixel.
    FrameBox box(const FrameBox& b) const {
        if (same_size()) return b;
        FrameBox r{x(b.x), y(b.y), 0, 0};
        r.w = b.w > 0 ? std::max(1, x(b.x + b.w) - r.x) : b.w;
        r.h = b.h > 0 ? std::max(1, y(b.y + b.h) - r.y) : b.h;
        return r;
    }
};

// What two rectangles have in common; empty (no width, no height) when that is nothing.
inline FrameBox frame_common(const FrameBox& a, const FrameBox& b) {
    const int x0 = std::max(a.x, b.x), y0 = std::max(a.y, b.y);
    const int x1 = std::min(a.x + a.w, b.x + b.w), y1 = std::min(a.y + a.h, b.y + b.h);
    if (x1 <= x0 || y1 <= y0) return {};
    return {x0, y0, x1 - x0, y1 - y0};
}

}  // namespace arm32
