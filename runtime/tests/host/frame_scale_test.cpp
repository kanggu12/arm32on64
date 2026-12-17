// Checks the sizes and rectangles of the render scale (src/frame_scale.h) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/frame_scale_test.cpp -o frame_scale_test && ./frame_scale_test
#include "frame_scale.h"

#include <cstdio>

namespace {

using arm32::FrameBox;
using arm32::FrameScale;

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

FrameScale scale(int w, int h, int percent) { return {w, h, arm32::frame_side(w, percent), arm32::frame_side(h, percent)}; }

}  // namespace

int main() {
    check(arm32::frame_side(1080, 50) == 540 && arm32::frame_side(1080, 200) == 2160, "a side by its percent");
    check(arm32::frame_side(1, 50) == 1, "a side keeps a pixel");
    for (int percent : {50, 67, 75, 85, 110, 150, 200}) {
        const FrameScale s = scale(1080, 2340, percent);
        check(s.box({0, 0, 1080, 2340}) == FrameBox{0, 0, s.w, s.h}, "the whole window is the whole buffer");
        // Tiles of a window, as an app that draws a map or a split screen sets them.
        bool touch = true;
        int end = 0;
        for (int x = 0; x < 1080; x += 27) {
            const FrameBox b = s.box({x, 0, 27, 10});
            touch = touch && b.x == end;
            end = b.x + b.w;
        }
        check(touch && end == s.w, "tiles that touch still touch, and end where the buffer does");
    }
    const FrameScale half = scale(1000, 1000, 50), same = scale(1000, 1000, 100);
    check(same.same_size() && same.box({-7, 3, 0, 5000}) == FrameBox{-7, 3, 0, 5000}, "the same size changes nothing");
    check(half.box({10, 20, 1, 1}) == FrameBox{5, 10, 1, 1}, "a pixel stays one");
    check(half.box({10, 20, 0, 0}) == FrameBox{5, 10, 0, 0}, "an empty rectangle stays empty");
    check(half.box({-100, -50, 200, 100}) == FrameBox{-50, -25, 100, 50}, "from outside the window");
    check(half.box({0, 0, -1, 4}).w == -1, "a negative size stays the error it is");
    constexpr int kMost = 2147483647;
    check(half.box({0, 0, kMost, kMost}).w >= 500 && scale(1000, 1000, 200).box({0, 0, kMost, kMost}).h >= 2000, "no limit stays none");
    check(scale(1000, 1000, 200).box({-kMost, 0, kMost, 1}).w > 0, "from far outside the window");
    check(arm32::frame_common({0, 0, 10, 10}, {5, 5, kMost, kMost}) == FrameBox{5, 5, 5, 5}, "what a rectangle shares with one without a limit");
    check(arm32::frame_common({0, 0, 10, 10}, {5, 6, 10, 10}) == FrameBox{5, 6, 5, 4}, "what two rectangles share");
    check(arm32::frame_common({0, 0, 5, 5}, {5, 0, 5, 5}) == FrameBox{}, "two that only touch share nothing");
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
