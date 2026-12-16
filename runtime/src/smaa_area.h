// The table that SMAA's second pass looks areas up in (pass_shaders.h), worked out here instead of kept as data. After
// "SMAA: Enhanced Subpixel Morphological Antialiasing" (Jimenez and others, 2012), whose authors' notice is in
// docs/THIRD_PARTY_NOTICES.md. Theirs also has lines along diagonals and shifts of several samples, which are not used
// here. The build machine tests it (tests/host/smaa_area_test.cpp).
#pragma once

#include <cstdint>
#include <vector>

namespace arm32 {

// A side of the table in pixels: five squares of 16, one for each way a line can end there.
inline constexpr int kSmaaAreaSide = 80;

// How much of a pixel the smoothed line covers on either side of the edge it follows. Across: how the line ends at its
// left, 16 times 0 for no crossing edge, 1 for one below, 3 above or 4 for both, and the square root of the distance to
// that end. Down: the same for its right end. Two bytes a pixel: what is covered below the edge and above it, of 255.
std::vector<std::uint8_t> smaa_area_table();

}  // namespace arm32
