// Checks the colour changes of the picture settings (src/picture.h) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/picture_test.cpp -o picture_test && ./picture_test
#include "picture.h"

#include <cmath>
#include <cstdio>

namespace {

using arm32::Picture;
using arm32::picture_tint;
using arm32::PictureTint;

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

// Whether a change makes one colour of another, before the screen's own limits.
bool makes(const PictureTint& t, float r, float g, float b, float to_r, float to_g, float to_b) {
    const float want[3] = {to_r, to_g, to_b};
    for (int i = 0; i < 3; ++i) {
        const float got = t.rows[i][0] * r + t.rows[i][1] * g + t.rows[i][2] * b + t.rows[i][3];
        if (std::fabs(got - want[i]) > 0.001f) return false;
    }
    return true;
}

}  // namespace

int main() {
    // As the app draws means exactly that: no pass is added for it.
    check(picture_tint(100, 100, 100) == PictureTint{}, "100 percent of each is no change, to the last bit");
    check(Picture{}.plain(), "the defaults leave the picture as it is");
    Picture p;
    p.sharpness = 0;
    p.upscale = arm32::Upscale::kNis;
    check(p.plain(), "how a frame is enlarged changes nothing at the window's size");
    p.scale = 99;
    check(!p.plain(), "another size does");
    Picture tinted;
    tinted.tint = picture_tint(100, 101, 100);
    check(tinted.tinted() && !tinted.plain(), "so does a change of the colours");
    Picture smooth;
    smooth.antialias = arm32::Antialias::kFxaa;
    check(!smooth.plain() && !smooth.tinted(), "so does anti-aliasing");
    check(makes(picture_tint(50, 100, 100), 1, 0.5f, 0, 0.5f, 0.25f, 0), "half as bright");
    check(makes(picture_tint(0, 100, 100), 1, 0.5f, 0.2f, 0, 0, 0), "no brightness is black");
    check(makes(picture_tint(100, 0, 100), 1, 0, 0.3f, 0.5f, 0.5f, 0.5f), "no contrast is the middle grey");
    check(makes(picture_tint(100, 200, 100), 0.5f, 0.75f, 0.25f, 0.5f, 1, 0), "twice the contrast, the middle in place");
    check(makes(picture_tint(100, 100, 0), 1, 0, 0, 0.2126f, 0.2126f, 0.2126f), "no saturation is grey, as bright as the colour");
    check(makes(picture_tint(100, 100, 0), 1, 1, 1, 1, 1, 1), "and white stays white");
    check(makes(picture_tint(100, 100, 200), 0.6f, 0.6f, 0.6f, 0.6f, 0.6f, 0.6f), "a grey has no saturation to raise");
    check(makes(picture_tint(50, 200, 0), 1, 1, 1, 0.5f, 0.5f, 0.5f), "the brightness first, then the contrast");
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
