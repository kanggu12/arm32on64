// The compressed texture formats of older GPUs that today's phones may not take: PVRTC 1 (PowerVR), ATC (Adreno) and
// S3TC (DXT1, DXT3, DXT5). Where the phone's GPU lacks one, the runtime decodes an app's texture of it to 8-bit RGBA and
// hands that to the driver instead (gl_textures.cpp). This part has nothing of Android's or of OpenGL's, so that the build
// machine can check it (tests/host/texture_decode_test.cpp).
//
// Each decoder is written from the format's public description: S3TC from the extension GL_EXT_texture_compression_s3tc,
// PVRTC 1 from the Khronos Data Format Specification 1.4 (its section on PVRTC, which Imagination wrote) and the sizes of
// GL_IMG_texture_compression_pvrtc, and ATC, whose extension leaves the encoding out, as AMD's own encoder for it,
// Compressonator, reads it.
#pragma once

#include <cstdint>

namespace arm32 {

// The formats, each one of OpenGL ES's: kNone for every other.
enum class TexFormat : std::uint8_t {
    kNone,
    kDxt1Rgb,           // GL_COMPRESSED_RGB_S3TC_DXT1_EXT
    kDxt1Rgba,          // GL_COMPRESSED_RGBA_S3TC_DXT1_EXT
    kDxt3,              // GL_COMPRESSED_RGBA_S3TC_DXT3_EXT
    kDxt5,              // GL_COMPRESSED_RGBA_S3TC_DXT5_EXT
    kAtcRgb,            // GL_ATC_RGB_AMD
    kAtcExplicit,       // GL_ATC_RGBA_EXPLICIT_ALPHA_AMD
    kAtcInterpolated,   // GL_ATC_RGBA_INTERPOLATED_ALPHA_AMD
    kPvrtc4Rgb,         // GL_COMPRESSED_RGB_PVRTC_4BPPV1_IMG
    kPvrtc2Rgb,         // GL_COMPRESSED_RGB_PVRTC_2BPPV1_IMG
    kPvrtc4Rgba,        // GL_COMPRESSED_RGBA_PVRTC_4BPPV1_IMG
    kPvrtc2Rgba,        // GL_COMPRESSED_RGBA_PVRTC_2BPPV1_IMG
};
// How many there are, kNone included: for tables by format.
inline constexpr int kTexFormatCount = 12;

// The format of an OpenGL ES enum (an internal format or the format of a sub-image), kNone for one not decoded here.
TexFormat tex_format(std::uint32_t gl);
// The enum of a format, 0 for kNone.
std::uint32_t tex_gl(TexFormat f);
// Its name for the session log: "PVRTC 4bpp RGBA" and the like.
const char* tex_name(TexFormat f);

// The family a format belongs to, which decides what OpenGL ES allows with it beside a whole 2D image.
bool tex_pvrtc(TexFormat f);
bool tex_atc(TexFormat f);
bool tex_s3tc(TexFormat f);

// The bytes an image of width w and height h takes in format f, as glCompressedTexImage2D's imageSize must be: whole 4x4
// blocks for S3TC and ATC, and for PVRTC at least 8 x 8 pixels (16 x 8 at 2 bits a pixel), as the IMG extension counts.
// -1 for a negative size or kNone.
std::int64_t tex_image_size(TexFormat f, std::int64_t w, std::int64_t h);

// Whether w x h is a size the format has: any for S3TC and ATC, powers of two for PVRTC (which the IMG extension asks for
// in OpenGL ES 2 and later, 0 counting as one).
bool tex_size_allowed(TexFormat f, std::int64_t w, std::int64_t h);

// Decodes rows y0 to y1 - 1 of a w x h image in format f from src, which holds tex_image_size(f, w, h) bytes, into dst:
// four bytes a pixel (red, green, blue, alpha), rows of w pixels one after another, the first of them row y0. A format
// without alpha has 255 there. False, with nothing written, for kNone, a size the format does not allow or rows outside
// the image.
bool tex_decode(TexFormat f, const std::uint8_t* src, std::uint32_t w, std::uint32_t h, std::uint32_t y0, std::uint32_t y1,
                std::uint8_t* dst);

// The whole image, as tex_decode(f, src, w, h, 0, h, dst) gives it. A big one is split into bands of rows decoded side by
// side on up to `threads` threads (the calling one among them), so that it holds up the app's drawing for less time.
bool tex_decode_image(TexFormat f, const std::uint8_t* src, std::uint32_t w, std::uint32_t h, std::uint8_t* dst, unsigned threads);

}  // namespace arm32
