// Compressed textures in formats the phone's GPU does not take: PVRTC 1, ATC and S3TC, decoded to 8-bit RGBA on their way
// to the driver (gl_textures.cpp, texture_decode.h). The bridge sends every call that uploads or sets aside a compressed
// texture there (tools/gen_gl.py, TEXTURES), and declares those calls itself.
#pragma once

#include <EGL/egl.h>

namespace arm32 {

// A context the app made through the bridge: what is known of another context that had its address goes (which formats
// the GPU takes there, and which were logged as decoded).
void textures_context_created(EGLContext c);

}  // namespace arm32
