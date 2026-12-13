// OpenGL ES extensions the guest is not told of, whatever the phone's driver has.
//
// GL_EXT_buffer_storage lets an app keep a buffer mapped while the GPU reads it, and write to it at any time. A mapping is
// a copy here, which reaches the driver when it is unmapped or flushed (gl_special.cpp): what the app writes to one that
// stays mapped would never arrive. Many phones lack the extension, so apps that can use it can do without.
#pragma once

#include <string>

namespace arm32 {

// Whether the name is one of those extensions, or of a function that comes with one.
bool gl_withheld_extension(const char* name);
bool gl_withheld_function(const char* name);
// The driver's list (GL_EXTENSIONS, names apart by spaces) without them.
std::string gl_offered_extensions(const char* list);

}  // namespace arm32
