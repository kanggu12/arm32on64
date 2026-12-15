// OpenGL ES extensions the guest is not told of, whatever the phone's driver has.
//
// GL_EXT_buffer_storage lets an app keep a buffer mapped while the GPU reads it, and write to it at any time. A mapping is
// a copy here, which reaches the driver when it is unmapped or flushed (gl_special.cpp): what the app writes to one that
// stays mapped would never arrive. Many phones lack the extension, so apps that can use it can do without.
#pragma once

#include <functional>
#include <string>

namespace arm32 {

// Whether the name is one of those extensions, or of a function that comes with one.
bool gl_withheld_extension(const char* name);
bool gl_withheld_function(const char* name);
// The driver's list (GL_EXTENSIONS, names apart by spaces) without them.
std::string gl_offered_extensions(const char* list);
// The same list by number (GL_NUM_EXTENSIONS, glGetStringi), so that both ways of asking give the guest the same names in
// the same order. name gives the driver's name at one of its numbers, count is how many it has.
using GlNameAt = std::function<const char*(unsigned)>;
// How many of the driver's count the guest is told of.
unsigned gl_offered_count(unsigned count, const GlNameAt& name);
// The driver's number of the guest's index-th name: count when the guest has no such index, which the driver then refuses
// as it would have refused the guest's.
unsigned gl_driver_index(unsigned index, unsigned count, const GlNameAt& name);

// The EGL extensions the guest is told of: of the phone's (EGL_EXTENSIONS, names apart by spaces), only those whose
// functions the guest's libEGL has, or that bring no function at all. An app takes a named extension as the promise that
// eglGetProcAddress gives its functions, and calls them without looking: one the bridge does not carry would be a call to
// address 0. Unity's frame pacing (Swappy) does that with EGL_ANDROID_get_frame_timestamps.
std::string egl_offered_extensions(const char* list);
// Whether the guest is told of one EGL extension.
bool egl_offered_extension(const char* name);

}  // namespace arm32
