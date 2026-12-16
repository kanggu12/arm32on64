// The settings of the picture: what the passes between the app's frame and the window do (passes.h). Plain values and
// arithmetic, which the build machine tests (tests/host/picture_test.cpp).
#pragma once

#include <algorithm>

namespace arm32 {

// What a frame with fewer pixels than the window is enlarged with.
enum class Upscale { kLinear, kFsr, kNis };
// What smooths the stairs on slanted edges.
enum class Antialias { kOff, kFxaa, kSmaa };

// A change of the colours: each of the new red, green and blue is a sum of the old three, by a row's first three values,
// and its fourth.
struct PictureTint {
    float rows[3][4] = {{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}};
    bool operator==(const PictureTint&) const = default;
};

// Brightness, then contrast around the middle grey, then saturation, each in percent of what the app drew.
inline PictureTint picture_tint(int brightness, int contrast, int saturation) {
    // How bright red, green and blue are to the eye, as the standard for screens of this kind has it (BT.709).
    constexpr float kLight[3] = {0.2126f, 0.7152f, 0.0722f};
    const float gain = static_cast<float>(brightness) * static_cast<float>(contrast) / 10000;
    const float lift = 0.5f - 0.5f * static_cast<float>(contrast) / 100;
    const float s = static_cast<float>(saturation) / 100;
    PictureTint t;
    for (int to = 0; to < 3; ++to) {
        // Between the grey that is as bright (none) and the colour itself (all), and beyond it above 100 percent.
        for (int from = 0; from < 3; ++from) t.rows[to][from] = gain * ((1 - s) * kLight[from] + (to == from ? s : 0));
        t.rows[to][3] = lift;
    }
    return t;
}

struct Picture {
    int scale = 100;  // the frame's sides in percent of the window's
    bool follows = false;  // the scale starts at 100 and goes by what the GPU manages (scale_follow.h)
    Upscale upscale = Upscale::kFsr;
    int sharpness = 50;  // 0 to 100
    Antialias antialias = Antialias::kOff;
    PictureTint tint;
    bool tinted() const { return !(tint == PictureTint{}); }
    // A frame drawn at `percent` comes out as the app draws it: nothing to do.
    bool plain(int percent) const { return percent == 100 && antialias == Antialias::kOff && !tinted(); }
};

}  // namespace arm32
