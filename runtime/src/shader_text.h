// The app's shaders, changed where they work in pixels: gl_FragCoord and gl_PointSize count the pixels of the buffer drawn
// in, which is not the window's size at a render scale (own_frame.cpp). Text in, text out, which the build machine tests
// (tests/host/shader_text_test.cpp).
#pragma once

#include <string>

namespace arm32 {

// The uniforms a changed shader has. Zero, as a program starts with them, leaves the shader as it was written:
// kFragUniform (a vec2) is how much more than one of the app's pixels a pixel of the buffer is, kPointUniform (a float) how
// much more than one of the buffer's a pixel of the app's is.
inline constexpr const char* kFragUniform = "arm32_frag";
inline constexpr const char* kPointUniform = "arm32_point";

// The fragment shader `source` with its gl_FragCoord in the window's pixels, or the vertex shader with its gl_PointSize in
// the buffer's. Empty when there is nothing to change: the shader names neither.
std::string shader_in_app_pixels(const std::string& source, bool fragment);

}  // namespace arm32
