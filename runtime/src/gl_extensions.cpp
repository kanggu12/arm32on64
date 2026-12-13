// The OpenGL ES extensions the guest is not told of (gl_extensions.h). Without anything of Android's, so that the build
// machine can check it (tests/host/gl_extensions_test.cpp).
#include "gl_extensions.h"

#include <string_view>

namespace arm32 {

namespace {
constexpr std::string_view kExtensions[] = {"GL_EXT_buffer_storage"};
// The second comes with GL_EXT_direct_state_access, where a driver has both.
constexpr std::string_view kFunctions[] = {"glBufferStorageEXT", "glNamedBufferStorageEXT"};
}  // namespace

bool gl_withheld_extension(const char* name) {
    for (std::string_view e : kExtensions) {
        if (e == name) return true;
    }
    return false;
}

bool gl_withheld_function(const char* name) {
    for (std::string_view f : kFunctions) {
        if (f == name) return true;
    }
    return false;
}

std::string gl_offered_extensions(const char* list) {
    std::string offered;
    const std::string_view all(list);
    for (std::size_t at = 0; at < all.size();) {
        std::size_t end = all.find(' ', at);
        if (end == std::string_view::npos) end = all.size();
        const std::string name(all.substr(at, end - at));
        // Whole names only: one may be the beginning of another. The space after a name stays with it, as drivers differ in
        // whether the last has one.
        if (!gl_withheld_extension(name.c_str())) offered += all.substr(at, end + 1 - at);
        at = end + 1;
    }
    return offered;
}

}  // namespace arm32
