// The decoders of the compressed texture formats that today's phones may not take (texture_decode.h).
#include "texture_decode.h"

#include <pthread.h>

#include <algorithm>
#include <bit>
#include <cstddef>
#include <csignal>
#include <cstring>
#include <system_error>
#include <thread>
#include <vector>

namespace arm32 {

namespace {

// Pixels are written as 32-bit words with red in the lowest byte, which is the byte order of RGBA only on a little-endian
// machine: every phone and computer the runtime is built for is one.
static_assert(std::endian::native == std::endian::little, "pixels are written as little-endian words");

// A pixel as the driver reads 8-bit RGBA from memory.
constexpr std::uint32_t rgba(unsigned r, unsigned g, unsigned b, unsigned a) { return r | g << 8 | b << 16 | a << 24; }

// Little-endian numbers of 16, 32 and 64 bits from bytes that need not be aligned.
std::uint32_t le16(const std::uint8_t* p) { return p[0] | static_cast<std::uint32_t>(p[1]) << 8; }
std::uint32_t le32(const std::uint8_t* p) {
    std::uint32_t v;
    std::memcpy(&v, p, 4);
    return v;
}
std::uint64_t le64(const std::uint8_t* p) {
    std::uint64_t v;
    std::memcpy(&v, p, 8);
    return v;
}

// A channel of 5 or 6 bits widened to 8 by repeating its top bits, as every format here (and the GPUs) widen them: 31
// becomes 255 and 0 stays 0.
constexpr unsigned wide5(unsigned v) { return v << 3 | v >> 2; }
constexpr unsigned wide6(unsigned v) { return v << 2 | v >> 4; }

// An 8-bit color without alpha.
struct Rgb {
    unsigned r, g, b;
};
// A color of 5, 6 and 5 bits (red at the top), as S3TC and ATC store their second color.
Rgb rgb565(std::uint32_t c) { return {wide5(c >> 11 & 31), wide6(c >> 5 & 63), wide5(c & 31)}; }
// The pixel of an 8-bit color, alpha given.
std::uint32_t pixel(const Rgb& c, unsigned a) { return rgba(c.r, c.g, c.b, a); }

// ---- S3TC and ATC: 4x4 blocks that each decode alone

// The four colors a block's 2-bit codes pick, for an S3TC color block (8 bytes: two 5:6:5 colors, then the codes).
// `four` keeps the four-color encoding whatever the order of the two colors, as DXT3 and DXT5 do; `opaque` gives the
// transparent code of the three-color encoding alpha 1, as DXT1 without alpha has it (it is black in both).
void s3tc_colors(const std::uint8_t* b, bool four, bool opaque, std::uint32_t out[4]) {
    const std::uint32_t c0 = le16(b), c1 = le16(b + 2);
    const Rgb e0 = rgb565(c0), e1 = rgb565(c1);
    out[0] = pixel(e0, 255);
    out[1] = pixel(e1, 255);
    // The extension's (2 * RGB0 + RGB1) / 3 and (RGB0 + RGB1) / 2 on the widened colors, rounded to the nearest.
    if (four || c0 > c1) {
        out[2] = rgba((2 * e0.r + e1.r + 1) / 3, (2 * e0.g + e1.g + 1) / 3, (2 * e0.b + e1.b + 1) / 3, 255);
        out[3] = rgba((e0.r + 2 * e1.r + 1) / 3, (e0.g + 2 * e1.g + 1) / 3, (e0.b + 2 * e1.b + 1) / 3, 255);
    } else {
        out[2] = rgba((e0.r + e1.r + 1) / 2, (e0.g + e1.g + 1) / 2, (e0.b + e1.b + 1) / 2, 255);
        // Black, and transparent where the format has alpha.
        out[3] = rgba(0, 0, 0, opaque ? 255 : 0);
    }
}

// The same for an ATC color block: the first color is 5:5:5 with the encoding in its top bit, the second 5:6:5, and the
// codes run from the darkest to the brightest. Encoding 0 places two colors at 3/8 and 5/8 between them, which is not
// where S3TC places its own; encoding 1 has black, the first color less a quarter of the second, the first, the second.
void atc_colors(const std::uint8_t* b, std::uint32_t out[4]) {
    const std::uint32_t c0 = le16(b), c1 = le16(b + 2);
    const Rgb e0{wide5(c0 >> 10 & 31), wide5(c0 >> 5 & 31), wide5(c0 & 31)}, e1 = rgb565(c1);
    if (c0 & 0x8000) {
        out[0] = rgba(0, 0, 0, 255);
        // A channel goes no lower than 0: the quarter is taken of the widened second color, rounded down.
        const auto less = [](unsigned v, unsigned quarter) { return v > quarter ? v - quarter : 0u; };
        out[1] = rgba(less(e0.r, e1.r >> 2), less(e0.g, e1.g >> 2), less(e0.b, e1.b >> 2), 255);
        out[2] = pixel(e0, 255);
    } else {
        out[0] = pixel(e0, 255);
        // In eighths, rounded down.
        out[1] = rgba((5 * e0.r + 3 * e1.r) >> 3, (5 * e0.g + 3 * e1.g) >> 3, (5 * e0.b + 3 * e1.b) >> 3, 255);
        out[2] = rgba((3 * e0.r + 5 * e1.r) >> 3, (3 * e0.g + 5 * e1.g) >> 3, (3 * e0.b + 5 * e1.b) >> 3, 255);
    }
    out[3] = pixel(e1, 255);
}

// Alpha of 4 bits for each of the 16 pixels (DXT3, ATC with explicit alpha): 8 bytes, pixel i in bits 4i to 4i + 3.
void explicit_alpha(const std::uint8_t* b, unsigned out[16]) {
    const std::uint64_t v = le64(b);
    // 15 is 255: each 4-bit value times 17.
    for (int i = 0; i < 16; ++i) out[i] = static_cast<unsigned>(v >> (4 * i) & 15) * 17;
}

// Alpha from two 8-bit values and 3-bit codes (DXT5, ATC with interpolated alpha): with the first above the second, six
// steps between them; else four, and 0 and 255. Rounded to the nearest, as the extension's sevenths and fifths of the two
// are fractions.
void interpolated_alpha(const std::uint8_t* b, unsigned out[16]) {
    const unsigned a0 = b[0], a1 = b[1];
    unsigned ramp[8] = {a0, a1};
    if (a0 > a1) {
        for (unsigned k = 1; k < 7; ++k) ramp[k + 1] = ((7 - k) * a0 + k * a1 + 3) / 7;
    } else {
        for (unsigned k = 1; k < 5; ++k) ramp[k + 1] = ((5 - k) * a0 + k * a1 + 2) / 5;
        ramp[6] = 0;
        ramp[7] = 255;
    }
    // The 48 bits of codes after the two values, pixel i in bits 3i to 3i + 2.
    const std::uint64_t codes = le64(b) >> 16;
    for (int i = 0; i < 16; ++i) out[i] = ramp[codes >> (3 * i) & 7];
}

// The 16 pixels of one block, row by row.
void decode_block(TexFormat f, const std::uint8_t* b, std::uint32_t out[16]) {
    std::uint32_t colors[4];
    // Zero to begin with, which the compiler cannot otherwise tell is never read for a format without an alpha block.
    unsigned alpha[16] = {};
    // The formats with alpha have its 8 bytes first, then the 8 of the colors.
    const bool has_alpha_block = f == TexFormat::kDxt3 || f == TexFormat::kDxt5 || f == TexFormat::kAtcExplicit || f == TexFormat::kAtcInterpolated;
    const std::uint8_t* color = has_alpha_block ? b + 8 : b;
    switch (f) {
        case TexFormat::kDxt1Rgb: s3tc_colors(color, false, true, colors); break;
        case TexFormat::kDxt1Rgba: s3tc_colors(color, false, false, colors); break;
        // DXT3 and DXT5 read their color codes as if the first color were the larger.
        case TexFormat::kDxt3: case TexFormat::kDxt5: s3tc_colors(color, true, true, colors); break;
        default: atc_colors(color, colors); break;
    }
    if (f == TexFormat::kDxt3 || f == TexFormat::kAtcExplicit) explicit_alpha(b, alpha);
    if (f == TexFormat::kDxt5 || f == TexFormat::kAtcInterpolated) interpolated_alpha(b, alpha);
    // The 2-bit codes, pixel i in bits 2i and 2i + 1 of the color block's last four bytes.
    const std::uint32_t codes = le32(color + 4);
    for (int i = 0; i < 16; ++i) {
        const std::uint32_t c = colors[codes >> (2 * i) & 3];
        // The alpha block's value in place of the color's own.
        out[i] = has_alpha_block ? (c & 0x00ffffffu) | static_cast<std::uint32_t>(alpha[i]) << 24 : c;
    }
}

// Rows y0 to y1 - 1 of a w x h image of 4x4 blocks, stored row by row of blocks.
void decode_blocks(TexFormat f, const std::uint8_t* src, std::uint32_t w, std::uint32_t y0, std::uint32_t y1, std::uint8_t* dst) {
    const std::size_t block = f == TexFormat::kDxt1Rgb || f == TexFormat::kDxt1Rgba || f == TexFormat::kAtcRgb ? 8 : 16;
    const std::uint32_t across = (w + 3) / 4;
    std::uint32_t px[16];
    for (std::uint32_t by = y0 / 4; by * 4 < y1; ++by) {
        // The block rows' pixel rows that are asked for.
        const std::uint32_t top = std::max(by * 4, y0), bottom = std::min(by * 4 + 4, y1);
        for (std::uint32_t bx = 0; bx < across; ++bx) {
            decode_block(f, src + (static_cast<std::size_t>(by) * across + bx) * block, px);
            // A block at the right edge has columns past the image, which are left out.
            const std::uint32_t cols = std::min(4u, w - bx * 4);
            for (std::uint32_t y = top; y < bottom; ++y) {
                std::memcpy(dst + ((static_cast<std::size_t>(y - y0) * w) + bx * 4) * 4, px + (y - by * 4) * 4, cols * 4);
            }
        }
    }
}

// ---- PVRTC 1: two images of a pixel per word, enlarged bilinearly and mixed pixel by pixel

// A color's four channels in one number, 16 bits each (red lowest, then green, blue and alpha): a weighted sum of four
// such colors is four sums at once, as none grows past 16 bits (31 x 32 at the most).
using Lanes = std::uint64_t;
constexpr Lanes lanes(unsigned r, unsigned g, unsigned b, unsigned a) {
    return r | static_cast<Lanes>(g) << 16 | static_cast<Lanes>(b) << 32 | static_cast<Lanes>(a) << 48;
}
// One lane back.
constexpr unsigned lane(Lanes v, int i) { return static_cast<unsigned>(v >> (16 * i) & 0xffff); }

// A bilinear sum of four colors made 8-bit, lane by lane. The sums are fixed-point numbers with 4 bits after the point
// (5 at 2 bits a pixel, where the weights count to 32 rather than 16), and the description makes them 8-bit with shifts:
// the color channels, which had 5 bits, as (C >> 1) + (C >> 6) (and (C >> 2) + (C >> 7)), alpha, which had 4, as
// C + (C >> 4) (and (C >> 1) + (C >> 5)). Each shift is masked to its lane, so that no bit of the lane above comes in.
template <bool kTwo>
constexpr Lanes to8(Lanes c) {
    constexpr Lanes kColor = 0x0000ffffffffffffull;
    const Lanes rgb = kTwo ? (c >> 2 & 0x3fff3fff3fff3fffull) + (c >> 7 & 0x01ff01ff01ff01ffull)
                           : (c >> 1 & 0x7fff7fff7fff7fffull) + (c >> 6 & 0x03ff03ff03ff03ffull);
    const unsigned a = lane(c, 3);
    const unsigned a8 = kTwo ? (a >> 1) + (a >> 5) : a + (a >> 4);
    return (rgb & kColor) | static_cast<Lanes>(a8) << 48;
}

// A 3- or 4-bit color channel widened to 5 bits, and a 3-bit alpha to 4, as the description says: by repeating its top
// bits, and alpha by a 0 after it.
constexpr unsigned wide3to5(unsigned v) { return v << 2 | v >> 1; }
constexpr unsigned wide4to5(unsigned v) { return v << 1 | v >> 3; }

// Color A of a word, from the lower half of its color bits (bit 0 is the modulation flag): opaque 5:5:4, or 3 bits of
// alpha and 4:4:3. Red, green and blue in 5 bits, alpha in 4.
Lanes pvr_color_a(std::uint32_t c) {
    if (c & 0x8000) return lanes(c >> 10 & 31, c >> 5 & 31, wide4to5(c >> 1 & 15), 15);
    return lanes(wide4to5(c >> 8 & 15), wide4to5(c >> 4 & 15), wide3to5(c >> 1 & 7), (c >> 12 & 7) << 1);
}
// Color B, from the upper half: opaque 5:5:5, or 3 bits of alpha and 4:4:4.
Lanes pvr_color_b(std::uint32_t c) {
    if (c & 0x80000000u) return lanes(c >> 26 & 31, c >> 21 & 31, c >> 16 & 31, 15);
    return lanes(wide4to5(c >> 24 & 15), wide4to5(c >> 20 & 15), wide4to5(c >> 16 & 15), (c >> 28 & 7) << 1);
}

// The place of word (x, y) in the data: the bits of x and y interleaved, y's in the lower of each pair, as far as the
// smaller of the two counts goes, and the larger one's other bits above them. Both counts are powers of two.
std::uint32_t morton(std::uint32_t x, std::uint32_t y, std::uint32_t across, std::uint32_t down) {
    const std::uint32_t smaller = std::min(across, down);
    std::uint32_t at = 0, shift = 0;
    for (std::uint32_t bit = 1; bit < smaller; bit <<= 1, ++shift) at |= ((y & bit) | (x & bit) << 1) << shift;
    // One of x and y has no bits left; the other's go on top.
    return at | ((x | y) >> shift) << (2 * shift);
}

// The weights for the modulation codes: of the standard encoding (and of 2-bit codes at 2 bits a pixel), and of the
// punch-through one at 4 bits a pixel, whose code 2 is half of each with alpha 0.
constexpr std::uint8_t kStandard[4] = {0, 3, 5, 8};
constexpr std::uint8_t kPunch[4] = {0, 4, 4, 8};
// Marks a weight as punch-through (alpha 0), above the weight's own bits.
constexpr std::uint8_t kPunchedOut = 16;
// Marks a pixel of a word whose weight comes from its neighbors (2 bits a pixel, interpolated encoding).
constexpr std::uint8_t kFromNeighbors = 0xff;

// How a pixel without a code of its own takes its neighbors' weights (2 bits a pixel).
enum class Infill : std::uint8_t { kAll, kAcross, kDown };

template <bool kTwo>
void decode_pvrtc(const std::uint8_t* src, std::uint32_t w, std::uint32_t h, std::uint32_t y0, std::uint32_t y1, bool alpha, std::uint8_t* dst) {
    // A word holds the codes of 4 x 4 pixels, or 8 x 4 at 2 bits a pixel; the colors it holds are those of the pixel at the
    // middle of that area.
    constexpr int kW = kTwo ? 8 : 4, kH = 4;
    // The data covers at least 2 x 2 words, of which a smaller image is the top left part.
    const std::uint32_t across = std::max(w, static_cast<std::uint32_t>(2 * kW)) / kW, down = std::max(h, static_cast<std::uint32_t>(2 * kH)) / kH;
    // Word (x, y), its place wrapping around at the edges as the description has it (the counts are powers of two).
    const auto word = [&](int x, int y) {
        return src + 8 * static_cast<std::size_t>(morton(static_cast<std::uint32_t>(x) & (across - 1), static_cast<std::uint32_t>(y) & (down - 1), across, down));
    };
    // Rounded down for negative numbers too.
    const auto floor_div = [](int a, int b) { return a >= 0 ? a / b : -((-a + b - 1) / b); };
    // The pixels are taken an area at a time whose four corner words do not change: from the middle of word (X, Y) to the
    // middle of word (X + 1, Y + 1), which also holds the codes of all its pixels and, at 2 bits a pixel, those of their
    // neighbors. The first and last areas lie half outside the image.
    const int first = floor_div(static_cast<int>(y0) - kH / 2, kH), last = floor_div(static_cast<int>(y1) - 1 - kH / 2, kH);
    for (int Y = first; Y <= last; ++Y) {
        for (int X = -1; X < static_cast<int>(across); ++X) {
            const int left = X * kW + kW / 2, top = Y * kH + kH / 2;
            // Areas with no pixel asked for.
            if (left + kW <= 0 || left >= static_cast<int>(w)) continue;
            // The four words: P at the top left, Q right of it, R below it, S below Q.
            const std::uint8_t* corner[4] = {word(X, Y), word(X + 1, Y), word(X, Y + 1), word(X + 1, Y + 1)};
            Lanes ca[4], cb[4];
            std::uint32_t codes[4], colors[4];
            for (int k = 0; k < 4; ++k) {
                codes[k] = le32(corner[k]);
                colors[k] = le32(corner[k] + 4);
                ca[k] = pvr_color_a(colors[k]);
                cb[k] = pvr_color_b(colors[k]);
            }
            // The weights of the four words' pixels, laid out as the words lie: P's at the top left. Only those of the
            // area's pixels are needed, and at 2 bits a pixel those of their neighbors: one more all around.
            std::uint8_t weight[2 * kH][2 * kW];
            Infill infill[4] = {};
            constexpr int kMargin = kTwo ? 1 : 0;
            for (int k = 0; k < 4; ++k) {
                const int ox = (k & 1) * kW, oy = (k >> 1) * kH;
                const bool flag = colors[k] & 1;
                // The part of this word's pixels within the area and its margin, in the word's own places.
                const int x_from = std::max(0, kW / 2 - kMargin - ox), x_to = std::min(kW, kW / 2 + kW + kMargin - ox);
                const int y_from = std::max(0, kH / 2 - kMargin - oy), y_to = std::min(kH, kH / 2 + kH + kMargin - oy);
                for (int y = y_from; y < y_to; ++y) {
                    for (int x = x_from; x < x_to; ++x) {
                        std::uint8_t& out = weight[oy + y][ox + x];
                        if (!kTwo) {
                            // 2 bits a pixel, in the standard or the punch-through encoding.
                            const unsigned v = codes[k] >> (2 * (y * 4 + x)) & 3;
                            out = flag ? static_cast<std::uint8_t>(kPunch[v] | (v == 2 ? kPunchedOut : 0)) : kStandard[v];
                        } else if (!flag) {
                            // One bit a pixel: image A or image B.
                            out = (codes[k] >> (y * 8 + x) & 1) ? 8 : 0;
                        } else if ((x + y) & 1) {
                            // Half of the pixels, those of a checkerboard, have 2 bits of their own; the others are made
                            // from their neighbors further on.
                            out = kFromNeighbors;
                        } else {
                            const unsigned at = 2 * static_cast<unsigned>(y * 4 + x / 2);
                            unsigned v = codes[k] >> at & 3;
                            // Bit 0 is a flag, and so is bit 20 when bit 0 is set: the first pixel, and the one at (4, 2),
                            // have one bit, which counts as two of the same.
                            if (at == 0 || (at == 20 && (codes[k] & 1))) v = (codes[k] >> (at + 1) & 1) ? 3 : 0;
                            out = kStandard[v];
                        }
                    }
                }
                // How the pixels without codes of this word take their neighbors'.
                if (kTwo && flag) infill[k] = !(codes[k] & 1) ? Infill::kAll : (codes[k] >> 20 & 1) ? Infill::kDown : Infill::kAcross;
            }
            // The area's rows that are asked for and in the image (a word may cover more), and its columns in the image.
            const int yr_from = std::max(0, static_cast<int>(y0) - top), yr_to = std::min(kH, static_cast<int>(std::min(y1, h)) - top);
            const int xr_from = std::max(0, -left), xr_to = std::min(kW, static_cast<int>(w) - left);
            for (int yr = yr_from; yr < yr_to; ++yr) {
                std::uint8_t* row = dst + static_cast<std::size_t>(top + yr - static_cast<int>(y0)) * w * 4;
                for (int xr = xr_from; xr < xr_to; ++xr) {
                    const int x = left + xr;
                    // The pixel's place among the four words' pixels.
                    const int mx = kW / 2 + xr, my = kH / 2 + yr;
                    unsigned m = weight[my][mx];
                    if (kTwo && m == kFromNeighbors) {
                        // The word the pixel is in says how; its neighbors are within the four words, having codes of
                        // their own (or being of a word with one bit a pixel).
                        const auto at = [&](int ax, int ay) { return static_cast<unsigned>(weight[ay][ax]); };
                        switch (infill[(my >= kH) * 2 + (mx >= kW)]) {
                            case Infill::kAll: m = (at(mx - 1, my) + at(mx + 1, my) + at(mx, my - 1) + at(mx, my + 1) + 2) / 4; break;
                            case Infill::kAcross: m = (at(mx - 1, my) + at(mx + 1, my) + 1) / 2; break;
                            case Infill::kDown: m = (at(mx, my - 1) + at(mx, my + 1) + 1) / 2; break;
                        }
                    }
                    const bool punched = m & kPunchedOut;
                    m &= 15;
                    // The bilinear weights of the four words' colors: those of P fall from the full count at P's middle
                    // to none at Q's and R's.
                    const unsigned wp = (kW - xr) * (kH - yr), wq = xr * (kH - yr), wr = (kW - xr) * yr, ws = xr * yr;
                    const Lanes a = to8<kTwo>(ca[0] * wp + ca[1] * wq + ca[2] * wr + ca[3] * ws);
                    const Lanes b = to8<kTwo>(cb[0] * wp + cb[1] * wq + cb[2] * wr + cb[3] * ws);
                    // Image A's and image B's pixel mixed in eighths, rounded down, all four channels at once: no sum
                    // passes 255 x 8, and the bits that the shift moves in from the lane above are masked off.
                    const Lanes mixed = (a * (8 - m) + b * m) >> 3 & 0x00ff00ff00ff00ffull;
                    // The lanes' low bytes side by side.
                    std::uint32_t p = static_cast<std::uint32_t>((mixed & 0xff) | (mixed >> 8 & 0xff00) | (mixed >> 16 & 0xff0000) | (mixed >> 24 & 0xff000000));
                    // Punch-through is transparent, and a format without alpha has none to show.
                    if (!alpha) p |= 0xff000000u;
                    else if (punched) p &= 0x00ffffffu;
                    std::memcpy(row + static_cast<std::size_t>(x) * 4, &p, 4);
                }
            }
        }
    }
}

// Whether v is 0 or a power of two.
constexpr bool power_of_two(std::int64_t v) { return v >= 0 && (v & (v - 1)) == 0; }

}  // namespace

TexFormat tex_format(std::uint32_t gl) {
    switch (gl) {
        case 0x83F0: return TexFormat::kDxt1Rgb;
        case 0x83F1: return TexFormat::kDxt1Rgba;
        case 0x83F2: return TexFormat::kDxt3;
        case 0x83F3: return TexFormat::kDxt5;
        case 0x8C92: return TexFormat::kAtcRgb;
        case 0x8C93: return TexFormat::kAtcExplicit;
        case 0x87EE: return TexFormat::kAtcInterpolated;
        case 0x8C00: return TexFormat::kPvrtc4Rgb;
        case 0x8C01: return TexFormat::kPvrtc2Rgb;
        case 0x8C02: return TexFormat::kPvrtc4Rgba;
        case 0x8C03: return TexFormat::kPvrtc2Rgba;
        default: return TexFormat::kNone;
    }
}

std::uint32_t tex_gl(TexFormat f) {
    // In the order of the enum.
    constexpr std::uint32_t kGl[kTexFormatCount] = {0, 0x83F0, 0x83F1, 0x83F2, 0x83F3, 0x8C92, 0x8C93, 0x87EE, 0x8C00, 0x8C01, 0x8C02, 0x8C03};
    return kGl[static_cast<int>(f)];
}

const char* tex_name(TexFormat f) {
    constexpr const char* kNames[kTexFormatCount] = {
        "none", "DXT1 RGB", "DXT1 RGBA", "DXT3", "DXT5", "ATC RGB", "ATC RGBA with explicit alpha", "ATC RGBA with interpolated alpha",
        "PVRTC 4bpp RGB", "PVRTC 2bpp RGB", "PVRTC 4bpp RGBA", "PVRTC 2bpp RGBA"};
    return kNames[static_cast<int>(f)];
}

bool tex_pvrtc(TexFormat f) { return f >= TexFormat::kPvrtc4Rgb && f <= TexFormat::kPvrtc2Rgba; }
bool tex_atc(TexFormat f) { return f >= TexFormat::kAtcRgb && f <= TexFormat::kAtcInterpolated; }
bool tex_s3tc(TexFormat f) { return f >= TexFormat::kDxt1Rgb && f <= TexFormat::kDxt5; }

std::int64_t tex_image_size(TexFormat f, std::int64_t w, std::int64_t h) {
    if (f == TexFormat::kNone || w < 0 || h < 0) return -1;
    // The IMG extension's formulas, whose smallest image is 2 x 2 words of 8 bytes.
    if (f == TexFormat::kPvrtc4Rgb || f == TexFormat::kPvrtc4Rgba) return (std::max<std::int64_t>(w, 8) * std::max<std::int64_t>(h, 8) * 4 + 7) / 8;
    if (f == TexFormat::kPvrtc2Rgb || f == TexFormat::kPvrtc2Rgba) return (std::max<std::int64_t>(w, 16) * std::max<std::int64_t>(h, 8) * 2 + 7) / 8;
    // Blocks of 8 bytes for the formats of 4 bits a pixel, 16 for those of 8.
    const std::int64_t block = f == TexFormat::kDxt1Rgb || f == TexFormat::kDxt1Rgba || f == TexFormat::kAtcRgb ? 8 : 16;
    return (w + 3) / 4 * ((h + 3) / 4) * block;
}

bool tex_size_allowed(TexFormat f, std::int64_t w, std::int64_t h) {
    if (f == TexFormat::kNone || w < 0 || h < 0) return false;
    return !tex_pvrtc(f) || (power_of_two(w) && power_of_two(h));
}

bool tex_decode(TexFormat f, const std::uint8_t* src, std::uint32_t w, std::uint32_t h, std::uint32_t y0, std::uint32_t y1, std::uint8_t* dst) {
    if (!tex_size_allowed(f, w, h) || y0 > y1 || y1 > h) return false;
    // No pixel at all: nothing to read or write.
    if (w == 0 || y0 == y1) return true;
    switch (f) {
        case TexFormat::kPvrtc4Rgb: decode_pvrtc<false>(src, w, h, y0, y1, false, dst); break;
        case TexFormat::kPvrtc4Rgba: decode_pvrtc<false>(src, w, h, y0, y1, true, dst); break;
        case TexFormat::kPvrtc2Rgb: decode_pvrtc<true>(src, w, h, y0, y1, false, dst); break;
        case TexFormat::kPvrtc2Rgba: decode_pvrtc<true>(src, w, h, y0, y1, true, dst); break;
        default: decode_blocks(f, src, w, y0, y1, dst); break;
    }
    return true;
}

bool tex_decode_image(TexFormat f, const std::uint8_t* src, std::uint32_t w, std::uint32_t h, std::uint8_t* dst, unsigned threads) {
    if (!tex_size_allowed(f, w, h)) return false;
    // A band for each 256K pixels, which take a few milliseconds on a phone: below that a thread costs more than it saves.
    constexpr std::uint64_t kBandPixels = 256 * 1024;
    const std::uint64_t pixels = static_cast<std::uint64_t>(w) * h;
    const unsigned bands = static_cast<unsigned>(std::clamp<std::uint64_t>(pixels / kBandPixels, 1, std::max(threads, 1u)));
    if (bands == 1) return tex_decode(f, src, w, h, 0, h, dst);
    // Bands of whole 4-row blocks (and PVRTC words), so that none decodes a block or word another does too; one block
    // high at the least, for an image wide enough to be split and fewer rows high than there are bands. The rows are
    // rounded up, so that the bands cover the image in no more than bands of them.
    const std::uint32_t rows = std::max(4u, ((h + bands - 1) / bands + 3) & ~3u);
    std::vector<std::thread> helpers;
    helpers.reserve(bands - 1);
    // Every band but the first on a thread of its own; past the last row there is none.
    for (std::uint32_t y0 = rows; y0 < h; y0 += rows) {
        const std::uint32_t y1 = std::min(h, y0 + rows);
        std::uint8_t* out = dst + static_cast<std::size_t>(y0) * w * 4;
        try {
            helpers.emplace_back([=] {
                // Nothing to do with the app's or the guest's signals: they go to the app's own threads.
                sigset_t all;
                sigfillset(&all);
                pthread_sigmask(SIG_BLOCK, &all, nullptr);
                tex_decode(f, src, w, h, y0, y1, out);
            });
        } catch (const std::system_error&) {
            // No thread to be had (too many, or no memory for its stack): this band here, as a small image would be.
            tex_decode(f, src, w, h, y0, y1, out);
        }
    }
    // The first band here, then the others as they finish.
    tex_decode(f, src, w, h, 0, std::min(h, rows), dst);
    for (auto& t : helpers) t.join();
    return true;
}

}  // namespace arm32
