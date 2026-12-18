// Checks the decoders of the compressed texture formats (src/texture_decode.cpp) on the build machine, against blocks
// whose pixels are worked out by hand from the formats' descriptions:
//   c++ -std=c++20 -Isrc tests/host/texture_decode_test.cpp src/texture_decode.cpp -o texture_decode_test && ./texture_decode_test
// With TEXTURE_FUZZ=<rounds> in the environment it also feeds the decoders random blocks and sizes (built with
// -fsanitize=address,undefined, that finds a read or write past a buffer).
#include "texture_decode.h"

#include <chrono>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <random>
#include <string>
#include <vector>

using arm32::TexFormat;

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const std::string& what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what.c_str());
}

// A pixel as the decoders write it, for comparing: red, green, blue, alpha.
struct Px {
    int r, g, b, a;
};

// The whole w x h image decoded.
std::vector<std::uint8_t> decode(TexFormat f, const std::vector<std::uint8_t>& data, std::uint32_t w, std::uint32_t h) {
    std::vector<std::uint8_t> out(static_cast<std::size_t>(w) * h * 4, 0xcd);
    check(arm32::tex_decode(f, data.data(), w, h, 0, h, out.data()), std::string(arm32::tex_name(f)) + ": decoded");
    return out;
}

// Whether pixel (x, y) of an image w pixels wide is p, and what it is when not.
void is(const std::vector<std::uint8_t>& img, std::uint32_t w, std::uint32_t x, std::uint32_t y, Px p, const std::string& what) {
    const std::uint8_t* q = &img[(static_cast<std::size_t>(y) * w + x) * 4];
    const bool same = q[0] == p.r && q[1] == p.g && q[2] == p.b && q[3] == p.a;
    check(same, what + " at (" + std::to_string(x) + ", " + std::to_string(y) + ")");
    if (!same) std::printf("     %d %d %d %d, not %d %d %d %d\n", q[0], q[1], q[2], q[3], p.r, p.g, p.b, p.a);
}

// Little-endian numbers into a block.
void put16(std::vector<std::uint8_t>& b, std::size_t at, unsigned v) {
    b[at] = static_cast<std::uint8_t>(v);
    b[at + 1] = static_cast<std::uint8_t>(v >> 8);
}
void put32(std::vector<std::uint8_t>& b, std::size_t at, std::uint32_t v) {
    for (int i = 0; i < 4; ++i) b[at + i] = static_cast<std::uint8_t>(v >> (8 * i));
}
void put64(std::vector<std::uint8_t>& b, std::size_t at, std::uint64_t v) {
    for (int i = 0; i < 8; ++i) b[at + i] = static_cast<std::uint8_t>(v >> (8 * i));
}

// A color block of S3TC or ATC at `at`: two colors, and the 2-bit code of each pixel (row by row).
void color_block(std::vector<std::uint8_t>& b, std::size_t at, unsigned c0, unsigned c1, const int codes[16]) {
    put16(b, at, c0);
    put16(b, at + 2, c1);
    std::uint32_t bits = 0;
    for (int i = 0; i < 16; ++i) bits |= static_cast<std::uint32_t>(codes[i]) << (2 * i);
    put32(b, at + 4, bits);
}
// Code i % 4 for pixel i: each row has codes 0, 1, 2, 3 from the left.
constexpr int kRamp[16] = {0, 1, 2, 3, 0, 1, 2, 3, 0, 1, 2, 3, 0, 1, 2, 3};

// The four pixels of row y of a 4x4 image, which each row repeats here.
void row_is(const std::vector<std::uint8_t>& img, std::uint32_t y, Px a, Px b, Px c, Px d, const std::string& what) {
    is(img, 4, 0, y, a, what + ", code 0");
    is(img, 4, 1, y, b, what + ", code 1");
    is(img, 4, 2, y, c, what + ", code 2");
    is(img, 4, 3, y, d, what + ", code 3");
}

void dxt1() {
    // Red (5:6:5 0xf800) over blue (0x001f): the four-color encoding, codes 2 and 3 at a third and two thirds, of the
    // widened 255 and 0 rounded: (2 x 255 + 0) / 3 = 170, (255 + 0) / 3 = 85.
    std::vector<std::uint8_t> b(8);
    color_block(b, 0, 0xf800, 0x001f, kRamp);
    for (TexFormat f : {TexFormat::kDxt1Rgb, TexFormat::kDxt1Rgba}) {
        const auto img = decode(f, b, 4, 4);
        for (std::uint32_t y = 0; y < 4; ++y) {
            row_is(img, y, {255, 0, 0, 255}, {0, 0, 255, 255}, {170, 0, 85, 255}, {85, 0, 170, 255}, std::string(arm32::tex_name(f)) + " four colors");
        }
    }
    // Blue over red: the three-color encoding, code 2 the mean (127.5 rounded up) and code 3 black, transparent with alpha.
    color_block(b, 0, 0x001f, 0xf800, kRamp);
    auto img = decode(TexFormat::kDxt1Rgb, b, 4, 4);
    row_is(img, 0, {0, 0, 255, 255}, {255, 0, 0, 255}, {128, 0, 128, 255}, {0, 0, 0, 255}, "DXT1 RGB three colors");
    img = decode(TexFormat::kDxt1Rgba, b, 4, 4);
    row_is(img, 3, {0, 0, 255, 255}, {255, 0, 0, 255}, {128, 0, 128, 255}, {0, 0, 0, 0}, "DXT1 RGBA three colors");
    // Equal colors count as the second one being larger.
    color_block(b, 0, 0x07e0, 0x07e0, kRamp);
    img = decode(TexFormat::kDxt1Rgba, b, 4, 4);
    row_is(img, 1, {0, 255, 0, 255}, {0, 255, 0, 255}, {0, 255, 0, 255}, {0, 0, 0, 0}, "DXT1 RGBA equal colors");
    // A widened 5:6:5 color: 0x8410 is red 16, green 32, blue 16, which become 132, 130 and 132.
    color_block(b, 0, 0x8410, 0x0000, kRamp);
    img = decode(TexFormat::kDxt1Rgb, b, 4, 4);
    is(img, 4, 0, 0, {132, 130, 132, 255}, "DXT1 widened 5:6:5");
    // (2 x 132 + 0 + 1) / 3 = 88, (2 x 130 + 1) / 3 = 87; (132 + 1) / 3 = 44, (130 + 1) / 3 = 43.
    is(img, 4, 2, 0, {88, 87, 88, 255}, "DXT1 a third of a widened color");
    is(img, 4, 3, 0, {44, 43, 44, 255}, "DXT1 two thirds");
}

void dxt3_dxt5() {
    std::vector<std::uint8_t> b(16);
    // Alpha 4 bits a pixel, pixel i having i: i x 17. The colors blue over red, which in DXT3 still use four colors:
    // code 3 is (0 + 2 x 255) / 3 = 170 red, (255 + 0) / 3 = 85 blue, not black.
    put64(b, 0, 0xfedcba9876543210ull);
    color_block(b, 8, 0x001f, 0xf800, kRamp);
    auto img = decode(TexFormat::kDxt3, b, 4, 4);
    for (int i = 0; i < 16; ++i) {
        const Px colors[4] = {{0, 0, 255, 0}, {255, 0, 0, 0}, {85, 0, 170, 0}, {170, 0, 85, 0}};
        Px p = colors[i % 4];
        p.a = i * 17;
        is(img, 4, i % 4, i / 4, p, "DXT3");
    }
    // DXT5 with 255 over 0: six steps between, (6 x 255 + 3) / 7 = 219 and on, rounded to the nearest of 218.57, 182.14,
    // 145.71, 109.29, 72.86 and 36.43. Pixel i has code i % 8.
    b[0] = 255;
    b[1] = 0;
    std::uint64_t codes = 0;
    for (int i = 0; i < 16; ++i) codes |= static_cast<std::uint64_t>(i % 8) << (3 * i);
    for (int i = 0; i < 6; ++i) b[2 + i] = static_cast<std::uint8_t>(codes >> (8 * i));
    color_block(b, 8, 0xffff, 0xffff, kRamp);
    img = decode(TexFormat::kDxt5, b, 4, 4);
    const int eight[8] = {255, 0, 219, 182, 146, 109, 73, 36};
    for (int i = 0; i < 16; ++i) is(img, 4, i % 4, i / 4, {255, 255, 255, eight[i % 8]}, "DXT5 eight alphas");
    // 0 under 255: four steps of 51, then 0 and 255.
    b[0] = 0;
    b[1] = 255;
    img = decode(TexFormat::kDxt5, b, 4, 4);
    const int six[8] = {0, 255, 51, 102, 153, 204, 0, 255};
    for (int i = 0; i < 16; ++i) is(img, 4, i % 4, i / 4, {255, 255, 255, six[i % 8]}, "DXT5 six alphas");
    // Its colors use four too: code 3 of blue over red as in DXT3 (with alpha code 3 of the six-step ramp).
    color_block(b, 8, 0x001f, 0xf800, kRamp);
    img = decode(TexFormat::kDxt5, b, 4, 4);
    is(img, 4, 3, 0, {170, 0, 85, 102}, "DXT5 colors, four of them");
}

void atc() {
    std::vector<std::uint8_t> b(8);
    // Encoding 0, red (5:5:5 0x7c00) to blue (5:6:5 0x001f) in code order: code 1 at 3/8, (5 x 255) >> 3 = 159 and
    // (3 x 255) >> 3 = 95; code 2 at 5/8; code 3 the second color. S3TC would have the second color at code 1.
    color_block(b, 0, 0x7c00, 0x001f, kRamp);
    auto img = decode(TexFormat::kAtcRgb, b, 4, 4);
    row_is(img, 2, {255, 0, 0, 255}, {159, 0, 95, 255}, {95, 0, 159, 255}, {0, 0, 255, 255}, "ATC encoding 0");
    // Encoding 1 (the top bit): black, the first color less a quarter of the second, the first, the second. Gray 16 in
    // 5 bits is 132; white's quarter is 255 >> 2 = 63.
    color_block(b, 0, 0x8000 | 16 << 10 | 16 << 5 | 16, 0xffff, kRamp);
    img = decode(TexFormat::kAtcRgb, b, 4, 4);
    row_is(img, 0, {0, 0, 0, 255}, {69, 69, 69, 255}, {132, 132, 132, 255}, {255, 255, 255, 255}, "ATC encoding 1");
    // No channel goes below 0: green alone less a quarter of white.
    color_block(b, 0, 0x8000 | 31 << 5, 0xffff, kRamp);
    img = decode(TexFormat::kAtcRgb, b, 4, 4);
    is(img, 4, 1, 0, {0, 192, 0, 255}, "ATC encoding 1 at 0");
    // The 5:5:5 color's green has 5 bits, not 6: 0x03e0 is green 31, 255.
    color_block(b, 0, 0x03e0, 0x0000, kRamp);
    img = decode(TexFormat::kAtcRgb, b, 4, 4);
    is(img, 4, 0, 0, {0, 255, 0, 255}, "ATC 5:5:5 green");
    // With alpha: 8 bytes of it before the colors, as in DXT3 and DXT5.
    std::vector<std::uint8_t> a(16);
    put64(a, 0, 0xfedcba9876543210ull);
    color_block(a, 8, 0x7c00, 0x001f, kRamp);
    img = decode(TexFormat::kAtcExplicit, a, 4, 4);
    is(img, 4, 1, 1, {159, 0, 95, 5 * 17}, "ATC explicit alpha");
    is(img, 4, 3, 3, {0, 0, 255, 255}, "ATC explicit alpha, the last pixel");
    a[0] = 0;
    a[1] = 255;
    std::uint64_t codes = 0;
    for (int i = 0; i < 16; ++i) codes |= static_cast<std::uint64_t>(i % 8) << (3 * i);
    for (int i = 0; i < 6; ++i) a[2 + i] = static_cast<std::uint8_t>(codes >> (8 * i));
    img = decode(TexFormat::kAtcInterpolated, a, 4, 4);
    is(img, 4, 2, 0, {95, 0, 159, 51}, "ATC interpolated alpha");
    is(img, 4, 2, 1, {95, 0, 159, 0}, "ATC interpolated alpha, code 6");
}

void block_edges() {
    // 5 x 3: two blocks across, one down; of the second block only its first column is in the image.
    std::vector<std::uint8_t> b(16);
    constexpr int kZero[16] = {};
    color_block(b, 0, 0xf800, 0xf800, kZero);
    color_block(b, 8, 0x001f, 0x07e0, kZero);
    const auto img = decode(TexFormat::kDxt1Rgb, b, 5, 3);
    for (std::uint32_t y = 0; y < 3; ++y) {
        is(img, 5, 3, y, {255, 0, 0, 255}, "an edge block's left neighbor");
        is(img, 5, 4, y, {0, 0, 255, 255}, "a block at the edge");
    }
    // Rows asked for alone, from the middle of a block on.
    std::vector<std::uint8_t> part(5 * 4, 0xcd);
    check(arm32::tex_decode(TexFormat::kDxt1Rgb, b.data(), 5, 3, 2, 3, part.data()), "a row alone");
    check(std::memcmp(part.data(), &img[2 * 5 * 4], 5 * 4) == 0, "the same as in the whole image");
    // One pixel.
    std::vector<std::uint8_t> one(8);
    color_block(one, 0, 0x07e0, 0, kRamp);
    is(decode(TexFormat::kDxt1Rgba, one, 1, 1), 1, 0, 0, {0, 255, 0, 255}, "a 1 x 1 image");
}

// ---- PVRTC

// The color bits of a word: color A in the lower half (its bit 0 the modulation flag), B in the upper.
constexpr std::uint32_t kRedA = 0x8000 | 31 << 10;         // opaque 5:5:4 red
constexpr std::uint32_t kBlackA = 0x8000;                  // opaque black
constexpr std::uint32_t kBlueB = 0x80000000u | 31u << 16;  // opaque 5:5:5 blue
constexpr std::uint32_t kGreenB = 0x80000000u | 31u << 21; // opaque green

// An image of words all the same.
std::vector<std::uint8_t> words(std::size_t count, std::uint32_t codes, std::uint32_t colors) {
    std::vector<std::uint8_t> d(count * 8);
    for (std::size_t i = 0; i < count; ++i) {
        put32(d, i * 8, codes);
        put32(d, i * 8 + 4, colors);
    }
    return d;
}

void pvrtc_modulation() {
    // All words alike: the enlarged images are the words' colors everywhere, red (A) and blue (B). Each row of a word has
    // codes 0, 1, 2, 3, which in the standard encoding are 0, 3, 5 and 8 eighths of B: (255 x 5) >> 3 = 159,
    // (255 x 3) >> 3 = 95.
    auto d = words(4, 0xe4e4e4e4, kBlueB | kRedA);
    for (TexFormat f : {TexFormat::kPvrtc4Rgb, TexFormat::kPvrtc4Rgba}) {
        const auto img = decode(f, d, 8, 8);
        for (std::uint32_t y = 0; y < 8; ++y) {
            const std::string what = std::string(arm32::tex_name(f)) + " standard";
            is(img, 8, 4, y, {255, 0, 0, 255}, what);
            is(img, 8, 5, y, {159, 0, 95, 255}, what);
            is(img, 8, 6, y, {95, 0, 159, 255}, what);
            is(img, 8, 7, y, {0, 0, 255, 255}, what);
        }
    }
    // Punch-through (the flag set): codes 1 and 2 are both half and half, (255 x 4) >> 3 = 127, and code 2 has alpha 0, in
    // the format with alpha.
    d = words(4, 0xe4e4e4e4, kBlueB | kRedA | 1);
    auto img = decode(TexFormat::kPvrtc4Rgba, d, 8, 8);
    is(img, 8, 0, 0, {255, 0, 0, 255}, "PVRTC punch-through, code 0");
    is(img, 8, 1, 0, {127, 0, 127, 255}, "PVRTC punch-through, code 1");
    is(img, 8, 2, 0, {127, 0, 127, 0}, "PVRTC punch-through, code 2");
    is(img, 8, 3, 0, {0, 0, 255, 255}, "PVRTC punch-through, code 3");
    img = decode(TexFormat::kPvrtc4Rgb, d, 8, 8);
    is(img, 8, 2, 0, {127, 0, 127, 255}, "PVRTC RGB has no punch-through alpha");
    // Translucent colors: A with alpha 7 (as 14 of 15: 238) and red 15 of 4 bits (31 of 5), B with alpha 3 (6 of 15:
    // 102) and blue 15. Code 1, 3 eighths of B: alpha (238 x 5 + 102 x 3) >> 3 = 187.
    d = words(4, 0x55555555, 0x300f0000 | 0x7f00);
    img = decode(TexFormat::kPvrtc4Rgba, d, 8, 8);
    is(img, 8, 3, 5, {159, 0, 95, 187}, "PVRTC translucent colors");
    // A's 3-bit blue 5 (101) becomes 10110 in 5 bits, 181 in 8; 4-bit green 9 (1001) becomes 10011, 156.
    d = words(4, 0, 0x7000 | 9 << 4 | 5 << 1);
    img = decode(TexFormat::kPvrtc4Rgba, d, 8, 8);
    is(img, 8, 1, 1, {0, 156, 181, 238}, "PVRTC translucent channels widened");
    // Opaque A's 4-bit blue 9 becomes 19 of 5 bits, 156.
    d = words(4, 0, 0x8000 | 9 << 1);
    img = decode(TexFormat::kPvrtc4Rgba, d, 8, 8);
    is(img, 8, 6, 2, {0, 0, 156, 255}, "PVRTC opaque blue widened");
}

void pvrtc_bilinear() {
    // 8 x 8 at 4 bits a pixel is 2 x 2 words, at places 0 (0, 0), 1 (0, 1), 2 (1, 0) and 3 (1, 1): the reflected
    // Morton order puts y in the lower bit. Only word (0, 0) is red in image A; all codes are 0, so image A is drawn.
    auto d = words(4, 0, kGreenB | kBlackA);
    put32(d, 4, kGreenB | kRedA);
    auto img = decode(TexFormat::kPvrtc4Rgba, d, 8, 8);
    // At the word's middle, (2, 2), its own color; to the right a quarter less each pixel: 31 x 12 = 372 in 5.4 bits is
    // (372 >> 1) + (372 >> 6) = 191, then 31 x 8 = 248 is 127, 31 x 4 = 124 is 63.
    is(img, 8, 2, 2, {255, 0, 0, 255}, "PVRTC bilinear, a word's middle");
    is(img, 8, 3, 2, {191, 0, 0, 255}, "PVRTC bilinear, a quarter on");
    is(img, 8, 4, 2, {127, 0, 0, 255}, "PVRTC bilinear, half way");
    is(img, 8, 5, 2, {63, 0, 0, 255}, "PVRTC bilinear, three quarters");
    is(img, 8, 6, 2, {0, 0, 0, 255}, "PVRTC bilinear, the next word's middle");
    // Past it the image wraps: word (0, 0) is also the one right of word (1, 0).
    is(img, 8, 7, 2, {63, 0, 0, 255}, "PVRTC bilinear, wrapping right");
    is(img, 8, 0, 2, {127, 0, 0, 255}, "PVRTC bilinear, wrapping left");
    is(img, 8, 1, 2, {191, 0, 0, 255}, "PVRTC bilinear, wrapping left, nearer");
    // Both ways: (3, 3) has 3 x 3 = 9 of 16 of the red word, 279: 139 + 4.
    is(img, 8, 3, 3, {143, 0, 0, 255}, "PVRTC bilinear, both ways");
    // The corner takes a quarter from each corner word, the red one among them: 124, 63.
    is(img, 8, 0, 0, {63, 0, 0, 255}, "PVRTC bilinear, the corner");
    is(img, 8, 2, 7, {63, 0, 0, 255}, "PVRTC bilinear, wrapping down");
    // At 2 bits a pixel the words are 8 pixels wide: 16 x 8 is 2 x 2 words, the middle of (0, 0) at (4, 2), and a pixel to
    // its right has 7 x 4 = 28 of 32: 31 x 28 = 868 in 5.5 bits is (868 >> 2) + (868 >> 7) = 223.
    img = decode(TexFormat::kPvrtc2Rgba, d, 16, 8);
    is(img, 16, 4, 2, {255, 0, 0, 255}, "PVRTC 2bpp bilinear, the middle");
    is(img, 16, 5, 2, {223, 0, 0, 255}, "PVRTC 2bpp bilinear, a pixel on");
    is(img, 16, 8, 2, {127, 0, 0, 255}, "PVRTC 2bpp bilinear, half way");
}

void pvrtc_order() {
    // 16 x 8 is 4 x 2 words: y's one bit lowest, then x's first bit, then x's second, so word (2, 0) is at 4.
    auto d = words(8, 0, kGreenB | kBlackA);
    put32(d, 4 * 8 + 4, kGreenB | kRedA);
    auto img = decode(TexFormat::kPvrtc4Rgba, d, 16, 8);
    is(img, 16, 10, 2, {255, 0, 0, 255}, "PVRTC order, wider than high");
    // 8 x 16 is 2 x 4 words: y's second bit on top, so word (0, 2) is at 4.
    img = decode(TexFormat::kPvrtc4Rgba, d, 8, 16);
    is(img, 8, 2, 10, {255, 0, 0, 255}, "PVRTC order, higher than wide");
    // 16 x 16, 4 x 4 words: (1, 2) is y0 x0 y1 x1 = 0 1 1 0, 6.
    d = words(16, 0, kGreenB | kBlackA);
    put32(d, 6 * 8 + 4, kGreenB | kRedA);
    img = decode(TexFormat::kPvrtc4Rgba, d, 16, 16);
    is(img, 16, 6, 10, {255, 0, 0, 255}, "PVRTC order, square");
    // The description's example: in 64 x 16, 16 x 4 words, word (13, 2) is at 54.
    d = words(64, 0, kGreenB | kBlackA);
    put32(d, 54 * 8 + 4, kGreenB | kRedA);
    img = decode(TexFormat::kPvrtc4Rgba, d, 64, 16);
    is(img, 64, 54, 10, {255, 0, 0, 255}, "PVRTC order, the description's example");
}

void pvrtc_two_bits() {
    // One bit a pixel (flag 0): A for 0, B for 1; odd columns have 1.
    auto d = words(4, 0xaaaaaaaa, kBlueB | kRedA);
    auto img = decode(TexFormat::kPvrtc2Rgba, d, 16, 8);
    is(img, 16, 0, 0, {255, 0, 0, 255}, "PVRTC 2bpp, bit 0");
    is(img, 16, 1, 0, {0, 0, 255, 255}, "PVRTC 2bpp, bit 1");
    is(img, 16, 15, 7, {0, 0, 255, 255}, "PVRTC 2bpp, bit 1 at the end");
    // The flag set: the pixels of a checkerboard have 2 bits, rows 0 and 2 all code 3 (B), rows 1 and 3 all 0 (A). Bit 0
    // is a flag (0: from all four neighbors), so the first pixel's one bit, bit 1, counts twice. A pixel between has
    // two B and two A neighbors above and below: (8 + 8 + 0 + 0 + 2) / 4 = 4, half and half.
    d = words(4, 0x00ff00fe, kBlueB | kRedA | 1);
    img = decode(TexFormat::kPvrtc2Rgba, d, 16, 8);
    is(img, 16, 0, 0, {0, 0, 255, 255}, "PVRTC 2bpp, the first pixel's one bit");
    is(img, 16, 1, 1, {255, 0, 0, 255}, "PVRTC 2bpp, a pixel with a code");
    is(img, 16, 1, 0, {127, 0, 127, 255}, "PVRTC 2bpp, from four neighbors, the one above in the word above");
    is(img, 16, 0, 1, {127, 0, 127, 255}, "PVRTC 2bpp, from four neighbors, the one left in the word left");
    // Bit 0 set and bit 20 clear: from the left and right neighbors alone, B for row 0, A for row 1.
    d = words(4, 0x00ef00ff, kBlueB | kRedA | 1);
    img = decode(TexFormat::kPvrtc2Rgba, d, 16, 8);
    is(img, 16, 1, 0, {0, 0, 255, 255}, "PVRTC 2bpp, across");
    is(img, 16, 0, 1, {255, 0, 0, 255}, "PVRTC 2bpp, across, wrapping");
    is(img, 16, 4, 2, {0, 0, 255, 255}, "PVRTC 2bpp, pixel (4, 2) by bit 21");
    // Bit 20 set: from above and below, A for row 0, B for row 1; pixel (4, 2) has bit 21 alone, 0 here: A, not the 3
    // eighths that bits 21 and 20 together would give.
    d = words(4, 0x00df00ff, kBlueB | kRedA | 1);
    img = decode(TexFormat::kPvrtc2Rgba, d, 16, 8);
    is(img, 16, 1, 0, {255, 0, 0, 255}, "PVRTC 2bpp, down");
    is(img, 16, 0, 1, {0, 0, 255, 255}, "PVRTC 2bpp, down, between two B");
    is(img, 16, 4, 2, {255, 0, 0, 255}, "PVRTC 2bpp, pixel (4, 2) by bit 21 alone");
    // Neighbors in a word of one bit a pixel: words (0, y) interpolate with all codes 0, words (1, y) have all bits 1.
    // Pixel (7, 0) has three A neighbors and B right of it: (8 + 2) / 4 = 2 eighths of B, (255 x 6) >> 3 = 191 and
    // (255 x 2) >> 3 = 63. So has (0, 1), whose left neighbor is across the edge, in word (1, 0).
    d = words(4, 0xffffffff, kBlueB | kRedA);
    put32(d, 0, 0);
    put32(d, 4, kBlueB | kRedA | 1);
    put32(d, 8, 0);
    put32(d, 12, kBlueB | kRedA | 1);
    img = decode(TexFormat::kPvrtc2Rgba, d, 16, 8);
    is(img, 16, 7, 0, {191, 0, 63, 255}, "PVRTC 2bpp, a neighbor in a word of one bit a pixel");
    is(img, 16, 0, 1, {191, 0, 63, 255}, "PVRTC 2bpp, the same across the edge");
    is(img, 16, 1, 0, {255, 0, 0, 255}, "PVRTC 2bpp, neighbors all A");
    is(img, 16, 9, 0, {0, 0, 255, 255}, "PVRTC 2bpp, the word of one bit a pixel");
}

void pvrtc_small() {
    // Images smaller than 2 x 2 words are their top left part: the pixels of the 8 x 8 (16 x 8) image there.
    const auto d4 = words(4, 0xe4e4e4e4, kBlueB | kRedA);
    const auto big = decode(TexFormat::kPvrtc4Rgba, d4, 8, 8);
    for (std::uint32_t w : {1u, 2u, 4u, 8u}) {
        for (std::uint32_t h : {1u, 2u, 4u, 8u}) {
            const auto img = decode(TexFormat::kPvrtc4Rgba, d4, w, h);
            bool same = true;
            for (std::uint32_t y = 0; y < h; ++y) same &= std::memcmp(&img[y * w * 4], &big[y * 8 * 4], w * 4) == 0;
            check(same, "PVRTC 4bpp " + std::to_string(w) + " x " + std::to_string(h) + " is the top left of 8 x 8");
        }
    }
    const auto big2 = decode(TexFormat::kPvrtc2Rgba, d4, 16, 8);
    const auto one = decode(TexFormat::kPvrtc2Rgba, d4, 1, 1);
    check(std::memcmp(one.data(), big2.data(), 4) == 0, "PVRTC 2bpp 1 x 1 is the top left of 16 x 8");
}

void sizes() {
    using arm32::tex_image_size;
    check(tex_image_size(TexFormat::kDxt1Rgb, 4, 4) == 8 && tex_image_size(TexFormat::kDxt1Rgba, 5, 3) == 16 &&
              tex_image_size(TexFormat::kDxt1Rgb, 1, 1) == 8 && tex_image_size(TexFormat::kDxt1Rgb, 0, 4) == 0,
          "DXT1 sizes: whole blocks of 8 bytes");
    check(tex_image_size(TexFormat::kDxt3, 8, 8) == 64 && tex_image_size(TexFormat::kDxt5, 6, 6) == 64 && tex_image_size(TexFormat::kAtcRgb, 6, 6) == 32 &&
              tex_image_size(TexFormat::kAtcExplicit, 1, 9) == 48 && tex_image_size(TexFormat::kAtcInterpolated, 4, 4) == 16,
          "DXT3, DXT5 and ATC sizes");
    check(tex_image_size(TexFormat::kPvrtc4Rgb, 1, 1) == 32 && tex_image_size(TexFormat::kPvrtc4Rgba, 8, 8) == 32 &&
              tex_image_size(TexFormat::kPvrtc4Rgb, 16, 16) == 128 && tex_image_size(TexFormat::kPvrtc4Rgb, 32, 8) == 128 &&
              tex_image_size(TexFormat::kPvrtc4Rgb, 1024, 1024) == 512 * 1024,
          "PVRTC 4bpp sizes, 32 bytes at the least");
    check(tex_image_size(TexFormat::kPvrtc2Rgb, 1, 1) == 32 && tex_image_size(TexFormat::kPvrtc2Rgba, 8, 8) == 32 &&
              tex_image_size(TexFormat::kPvrtc2Rgba, 16, 8) == 32 && tex_image_size(TexFormat::kPvrtc2Rgb, 32, 32) == 256,
          "PVRTC 2bpp sizes");
    check(tex_image_size(TexFormat::kDxt1Rgb, -1, 4) == -1 && tex_image_size(TexFormat::kPvrtc4Rgb, 4, -4) == -1 &&
              tex_image_size(TexFormat::kNone, 4, 4) == -1,
          "no size for a negative one or no format");
    // The largest sizes stay exact in 64 bits.
    check(tex_image_size(TexFormat::kDxt5, 1 << 30, 1 << 30) == (std::int64_t{1} << 60), "the largest sizes");
    check(arm32::tex_size_allowed(TexFormat::kPvrtc4Rgb, 64, 8) && arm32::tex_size_allowed(TexFormat::kPvrtc2Rgba, 0, 16) &&
              !arm32::tex_size_allowed(TexFormat::kPvrtc4Rgb, 12, 16) && !arm32::tex_size_allowed(TexFormat::kPvrtc2Rgb, 16, 6),
          "PVRTC: powers of two only, not square only");
    check(arm32::tex_size_allowed(TexFormat::kDxt1Rgb, 7, 13) && !arm32::tex_size_allowed(TexFormat::kAtcRgb, -1, 4), "S3TC and ATC: any size");
    std::vector<std::uint8_t> d(64), out(16 * 4);
    check(!arm32::tex_decode(TexFormat::kPvrtc4Rgb, d.data(), 12, 8, 0, 8, out.data()), "a size PVRTC does not have is not decoded");
    check(!arm32::tex_decode(TexFormat::kDxt1Rgb, d.data(), 4, 4, 0, 5, out.data()) && !arm32::tex_decode(TexFormat::kDxt1Rgb, d.data(), 4, 4, 3, 2, out.data()),
          "nor rows outside the image");
    check(!arm32::tex_decode(TexFormat::kNone, d.data(), 4, 4, 0, 4, out.data()), "nor a format of none");
    check(arm32::tex_decode(TexFormat::kDxt1Rgb, d.data(), 0, 4, 0, 4, out.data()) && arm32::tex_decode(TexFormat::kPvrtc4Rgb, d.data(), 8, 0, 0, 0, out.data()),
          "an image without pixels writes nothing");
    check(arm32::tex_format(0x8c02) == TexFormat::kPvrtc4Rgba && arm32::tex_format(0x87ee) == TexFormat::kAtcInterpolated &&
              arm32::tex_format(0x83f0) == TexFormat::kDxt1Rgb && arm32::tex_format(0x8d64) == TexFormat::kNone && arm32::tex_format(0) == TexFormat::kNone,
          "formats by their enums, ETC1 not among them");
    bool own = true;
    for (int i = 1; i < arm32::kTexFormatCount; ++i) own &= arm32::tex_format(arm32::tex_gl(static_cast<TexFormat>(i))) == static_cast<TexFormat>(i);
    check(own, "each format's enum is its own");
}

// Random bytes of the size a format asks for.
std::vector<std::uint8_t> noise(std::mt19937& rng, std::size_t n) {
    std::vector<std::uint8_t> v(n);
    for (auto& b : v) b = static_cast<std::uint8_t>(rng());
    return v;
}

void bands() {
    // Any band of rows is the same as those rows of the whole image, for every format.
    std::mt19937 rng(7);
    for (int i = 1; i < arm32::kTexFormatCount; ++i) {
        const auto f = static_cast<TexFormat>(i);
        const std::uint32_t w = arm32::tex_pvrtc(f) ? 32 : 13, h = arm32::tex_pvrtc(f) ? 16 : 11;
        const auto data = noise(rng, static_cast<std::size_t>(arm32::tex_image_size(f, w, h)));
        const auto whole = decode(f, data, w, h);
        bool same = true;
        for (std::uint32_t y0 = 0; y0 < h; y0 += 3) {
            const std::uint32_t y1 = std::min(h, y0 + 3);
            std::vector<std::uint8_t> band(static_cast<std::size_t>(w) * (y1 - y0) * 4);
            same &= arm32::tex_decode(f, data.data(), w, h, y0, y1, band.data()) && std::memcmp(band.data(), &whole[y0 * w * 4], band.size()) == 0;
        }
        check(same, std::string(arm32::tex_name(f)) + ": bands of three rows are the whole image's");
    }
}

void threads() {
    // Split into bands on threads, a big image is the same as decoded in one go: for each format, at a size with a
    // part-block (for PVRTC, a word grid) at the bottom of no band but the last.
    std::mt19937 rng(3);
    for (int i = 1; i < arm32::kTexFormatCount; ++i) {
        const auto f = static_cast<TexFormat>(i);
        const std::uint32_t w = arm32::tex_pvrtc(f) ? 1024 : 1023, h = arm32::tex_pvrtc(f) ? 1024 : 1021;
        const auto data = noise(rng, static_cast<std::size_t>(arm32::tex_image_size(f, w, h)));
        const auto whole = decode(f, data, w, h);
        bool same = true;
        for (unsigned n : {2u, 3u, 4u, 7u}) {
            std::vector<std::uint8_t> out(whole.size(), 0xcd);
            same &= arm32::tex_decode_image(f, data.data(), w, h, out.data(), n) && out == whole;
        }
        check(same, std::string(arm32::tex_name(f)) + ": the same on threads");
    }
    // Wide enough for four bands and only one or two rows high: bands of a block each, the rest left to none.
    for (std::uint32_t h : {1u, 2u}) {
        const std::uint32_t w = (1u << 20) / h;
        const auto data = noise(rng, static_cast<std::size_t>(arm32::tex_image_size(TexFormat::kDxt1Rgb, w, h)));
        const auto whole = decode(TexFormat::kDxt1Rgb, data, w, h);
        std::vector<std::uint8_t> out(whole.size(), 0xcd);
        check(arm32::tex_decode_image(TexFormat::kDxt1Rgb, data.data(), w, h, out.data(), 4) && out == whole,
              "threads: " + std::to_string(w) + " x " + std::to_string(h));
    }
    std::vector<std::uint8_t> d(64), out(64);
    check(!arm32::tex_decode_image(TexFormat::kPvrtc4Rgb, d.data(), 6, 8, out.data(), 4), "threads: a size PVRTC does not have");
    check(arm32::tex_decode_image(TexFormat::kDxt5, d.data(), 4, 4, out.data(), 0), "threads: none asked for is one");
}

// Random formats, sizes and bands, each read from a buffer of exactly its size: a sanitizer build finds any byte read or
// written outside.
void fuzz(int rounds) {
    std::mt19937 rng(12345);
    for (int r = 0; r < rounds; ++r) {
        const auto f = static_cast<TexFormat>(1 + rng() % (arm32::kTexFormatCount - 1));
        std::uint32_t w = rng() % 70, h = rng() % 70;
        if (arm32::tex_pvrtc(f)) {
            // Powers of two (and 0) mostly, sometimes another size, which must be refused.
            w = rng() % 8 ? (w ? 1u << (w % 8) : 0) : w;
            h = rng() % 8 ? (h ? 1u << (h % 8) : 0) : h;
        }
        const std::int64_t size = arm32::tex_image_size(f, w, h);
        const auto data = noise(rng, static_cast<std::size_t>(size));
        const std::uint32_t y0 = h ? rng() % (h + 1) : 0, y1 = y0 + (h > y0 ? rng() % (h - y0 + 1) : 0);
        std::vector<std::uint8_t> out(static_cast<std::size_t>(w) * (y1 - y0) * 4);
        const bool ok = arm32::tex_decode(f, data.data(), w, h, y0, y1, out.data());
        if (ok != arm32::tex_size_allowed(f, w, h)) {
            check(false, "fuzz: decoded exactly the sizes allowed");
            return;
        }
    }
    check(true, "fuzz: " + std::to_string(rounds) + " rounds");
}

// Milliseconds a megapixel for each format on this machine, from a 1024 x 1024 image decoded whole.
void speed() {
    std::mt19937 rng(1);
    for (int i = 1; i < arm32::kTexFormatCount; ++i) {
        const auto f = static_cast<TexFormat>(i);
        const auto data = noise(rng, static_cast<std::size_t>(arm32::tex_image_size(f, 1024, 1024)));
        std::vector<std::uint8_t> out(1024 * 1024 * 4);
        double best = 1e9;
        for (int k = 0; k < 5; ++k) {
            const auto t0 = std::chrono::steady_clock::now();
            arm32::tex_decode(f, data.data(), 1024, 1024, 0, 1024, out.data());
            best = std::min(best, std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t0).count());
        }
        // The same on four threads, as the runtime decodes a big texture.
        double four = 1e9;
        for (int k = 0; k < 5; ++k) {
            const auto t0 = std::chrono::steady_clock::now();
            arm32::tex_decode_image(f, data.data(), 1024, 1024, out.data(), 4);
            four = std::min(four, std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t0).count());
        }
        std::printf("speed %-34s %6.2f ms a megapixel, %5.2f on four threads\n", arm32::tex_name(f), best * 1e6 / (1024.0 * 1024.0),
                    four * 1e6 / (1024.0 * 1024.0));
    }
}

}  // namespace

int main() {
    dxt1();
    dxt3_dxt5();
    atc();
    block_edges();
    pvrtc_modulation();
    pvrtc_bilinear();
    pvrtc_order();
    pvrtc_two_bits();
    pvrtc_small();
    sizes();
    bands();
    threads();
    if (const char* rounds = std::getenv("TEXTURE_FUZZ")) fuzz(std::atoi(rounds));
    if (std::getenv("TEXTURE_SPEED")) speed();
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
