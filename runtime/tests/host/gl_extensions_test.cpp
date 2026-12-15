// Checks what the guest is told of the driver's OpenGL ES extensions (src/gl_extensions.cpp) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/gl_extensions_test.cpp src/gl_extensions.cpp -o gl_extensions_test && ./gl_extensions_test
#include "gl_extensions.h"

#include <cstdio>
#include <vector>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

void offered(const char* driver, const char* guest, const char* what) {
    const std::string got = arm32::gl_offered_extensions(driver);
    check(got == guest, what);
    if (got != guest) std::printf("     \"%s\" became \"%s\"\n", driver, got.c_str());
}

void told(const char* driver, const char* guest, const char* what) {
    const std::string got = arm32::egl_offered_extensions(driver);
    check(got == guest, what);
    if (got != guest) std::printf("     \"%s\" became \"%s\"\n", driver, got.c_str());
}

void egl_lists() {
    told("", "", "EGL: an empty list");
    told("EGL_KHR_image_base EGL_KHR_fence_sync", "EGL_KHR_image_base EGL_KHR_fence_sync", "EGL: carried ones stay");
    // Unity's frame pacing calls the functions of a named extension without looking: those the bridge lacks go.
    told("EGL_KHR_image_base EGL_ANDROID_get_frame_timestamps EGL_KHR_fence_sync", "EGL_KHR_image_base EGL_KHR_fence_sync",
         "EGL: frame timestamps go");
    told("EGL_KHR_swap_buffers_with_damage EGL_KHR_partial_update EGL_ANDROID_native_fence_sync EGL_ANDROID_blob_cache "
         "EGL_KHR_debug EGL_KHR_lock_surface3 EGL_ANDROID_get_native_client_buffer",
         "", "EGL: extensions with functions the guest lacks go");
    // A maker's own, or one newer than the list: not told of.
    told("EGL_QCOM_something_new EGL_ANDROID_recordable ", "EGL_ANDROID_recordable ",
         "EGL: unknown ones go, a trailing space stays");
    told("EGL_ANDROID_recordable EGL_QCOM_something_new", "EGL_ANDROID_recordable", "EGL: no space is added at the end");
    // Whole names: one that begins another is not taken for it.
    told("EGL_KHR_image_base_extra EGL_KHR_image", "EGL_KHR_image", "EGL: whole names only");
    check(arm32::egl_offered_extension("EGL_ANDROID_presentation_time"), "EGL: presentation time is carried");
    check(!arm32::egl_offered_extension("EGL_ANDROID_get_frame_timestamps"), "EGL: frame timestamps are not");
}

}  // namespace

// The numbered list (GL_NUM_EXTENSIONS, glGetStringi) of a driver that has these names: how many the guest is told of, and
// the driver's number for each of the guest's, up to one past the last.
void numbered(std::vector<const char*> driver, unsigned count, std::vector<unsigned> numbers, const char* what) {
    const arm32::GlNameAt name = [&](unsigned i) { return i < driver.size() ? driver[i] : nullptr; };
    const auto n = static_cast<unsigned>(driver.size());
    bool right = arm32::gl_offered_count(n, name) == count;
    for (unsigned i = 0; i < numbers.size(); i++) right = right && arm32::gl_driver_index(i, n, name) == numbers[i];
    check(right, what);
}

void numbered_lists() {
    numbered({}, 0, {0}, "numbered: an empty list");
    numbered({"GL_OES_mapbuffer", "GL_EXT_robustness"}, 2, {0, 1, 2}, "numbered: a list without it keeps its numbers");
    numbered({"GL_OES_mapbuffer", "GL_EXT_buffer_storage", "GL_EXT_robustness"}, 2, {0, 2, 3},
             "numbered: those after it move up one");
    numbered({"GL_EXT_buffer_storage", "GL_OES_mapbuffer"}, 1, {1, 2}, "numbered: from the start");
    numbered({"GL_OES_mapbuffer", "GL_EXT_buffer_storage"}, 1, {0, 2}, "numbered: from the end, past it is none");
    numbered({"GL_EXT_buffer_storage"}, 0, {1}, "numbered: the only one");
    // A driver that answers nothing for a number it counted: that name is the guest's too, as the driver gives it.
    numbered({"GL_OES_mapbuffer", nullptr, "GL_EXT_buffer_storage", "GL_EXT_robustness"}, 3, {0, 1, 3, 4},
             "numbered: a missing name stays in its place");
}

int main() {
    egl_lists();
    numbered_lists();
    offered("", "", "an empty list");
    offered("GL_OES_mapbuffer GL_EXT_robustness ", "GL_OES_mapbuffer GL_EXT_robustness ", "a list without it stays as it is");
    offered("GL_OES_mapbuffer GL_EXT_buffer_storage GL_EXT_robustness", "GL_OES_mapbuffer GL_EXT_robustness", "from the middle");
    offered("GL_EXT_buffer_storage GL_OES_mapbuffer", "GL_OES_mapbuffer", "from the start");
    offered("GL_OES_mapbuffer GL_EXT_buffer_storage", "GL_OES_mapbuffer ", "from the end");
    offered("GL_EXT_buffer_storage", "", "the only one");
    offered("GL_EXT_buffer_storage2 XGL_EXT_buffer_storage", "GL_EXT_buffer_storage2 XGL_EXT_buffer_storage", "longer names are others");
    check(arm32::gl_withheld_extension("GL_EXT_buffer_storage"), "the name alone");
    check(!arm32::gl_withheld_extension("GL_EXT_buffer") && !arm32::gl_withheld_extension(""), "and no other");
    check(arm32::gl_withheld_function("glBufferStorageEXT"), "its function");
    check(!arm32::gl_withheld_function("glBufferData"), "and no other function");
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
