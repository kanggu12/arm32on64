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

unsigned gl_offered_count(unsigned count, const GlNameAt& name) {
    unsigned offered = 0;
    // Every name is asked for: a driver may have the withheld one anywhere in its list, or not at all.
    for (unsigned i = 0; i < count; i++) {
        const char* at = name(i);
        if (!at || !gl_withheld_extension(at)) offered++;
    }
    return offered;
}

unsigned gl_driver_index(unsigned index, unsigned count, const GlNameAt& name) {
    // Walked up to the index-th offered name: those before a withheld one keep their numbers, those after it move up one.
    // An app asks for its names once, at start, so walking the list again for each costs little.
    unsigned seen = 0;
    for (unsigned i = 0; i < count; i++) {
        const char* at = name(i);
        if (at && gl_withheld_extension(at)) continue;
        if (seen++ == index) return i;
    }
    return count;
}

bool gl_withheld_function(const char* name) {
    for (std::string_view f : kFunctions) {
        if (f == name) return true;
    }
    return false;
}

namespace {
// EGL extensions that bring functions, all of which are in the guest's libEGL (guest/libEGL.list), and those that only
// name attributes, values or behaviour. Anything else, a maker's own or one newer than this list, is not told of: an app
// that wants it does without, as on a phone that lacks it.
constexpr std::string_view kEglOffered[] = {
    // With functions the bridge carries.
    "EGL_KHR_image", "EGL_KHR_image_base", "EGL_KHR_fence_sync", "EGL_KHR_reusable_sync", "EGL_KHR_wait_sync",
    "EGL_KHR_lock_surface", "EGL_KHR_lock_surface2", "EGL_ANDROID_presentation_time", "EGL_NV_system_time",
    // Attributes, values and behaviour only.
    "EGL_KHR_config_attribs", "EGL_KHR_create_context", "EGL_KHR_create_context_no_error", "EGL_KHR_no_config_context",
    "EGL_KHR_surfaceless_context", "EGL_KHR_get_all_proc_addresses", "EGL_KHR_client_get_all_proc_addresses",
    "EGL_KHR_gl_texture_2D_image", "EGL_KHR_gl_texture_3D_image", "EGL_KHR_gl_texture_cubemap_image",
    "EGL_KHR_gl_renderbuffer_image", "EGL_KHR_gl_colorspace", "EGL_KHR_mutable_render_buffer",
    "EGL_KHR_context_flush_control", "EGL_EXT_create_context_robustness", "EGL_EXT_buffer_age",
    "EGL_EXT_pixel_format_float", "EGL_EXT_protected_content", "EGL_EXT_image_gl_colorspace", "EGL_EXT_gl_colorspace_scrgb",
    "EGL_EXT_gl_colorspace_scrgb_linear", "EGL_EXT_gl_colorspace_display_p3", "EGL_EXT_gl_colorspace_display_p3_linear",
    "EGL_EXT_gl_colorspace_display_p3_passthrough", "EGL_EXT_gl_colorspace_bt2020_linear", "EGL_EXT_gl_colorspace_bt2020_pq",
    "EGL_EXT_surface_SMPTE2086_metadata", "EGL_EXT_surface_CTA861_3_metadata", "EGL_IMG_context_priority",
    "EGL_ANDROID_recordable", "EGL_ANDROID_framebuffer_target", "EGL_ANDROID_front_buffer_auto_refresh",
    "EGL_ANDROID_image_native_buffer",
};
}  // namespace

bool egl_offered_extension(const char* name) {
    for (std::string_view e : kEglOffered) {
        if (e == name) return true;
    }
    return false;
}

std::string egl_offered_extensions(const char* list) {
    std::string offered;
    const std::string_view all(list);
    for (std::size_t at = 0; at < all.size();) {
        std::size_t end = all.find(' ', at);
        if (end == std::string_view::npos) end = all.size();
        const std::string name(all.substr(at, end - at));
        // Whole names only, each with the space after it, as in gl_offered_extensions.
        if (egl_offered_extension(name.c_str())) offered += all.substr(at, end + 1 - at);
        at = end + 1;
    }
    // No trailing space where the list had none at its end.
    if (!offered.empty() && offered.back() == ' ' && (all.empty() || all.back() != ' ')) offered.pop_back();
    return offered;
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
