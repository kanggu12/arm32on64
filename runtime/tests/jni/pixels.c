// The 32-bit side of the checks for pixels drawn with the CPU: a Java bitmap's and a locked window's.
#include <android/bitmap.h>
#include <android/native_window.h>
#include <android/native_window_jni.h>
#include <jni.h>
#include <stdint.h>
#include <string.h>

// A 16 by 8 ARGB_8888 bitmap, which Java filled with opaque red: bits 1 its size and format, 2 the pixels read as Java
// drew them, 4 a second lock gives the same address, 8 both unlocks work. The pixels are left as a gradient for Java to
// check.
jint pixels_bitmap(JNIEnv* e, jclass c, jobject bitmap) {
    (void)c;
    int ok = 0;
    AndroidBitmapInfo info;
    memset(&info, 0, sizeof info);
    if (AndroidBitmap_getInfo(e, bitmap, &info) != ANDROID_BITMAP_RESULT_SUCCESS) return -1;
    if (info.width == 16 && info.height == 8 && info.stride >= 64 && info.format == ANDROID_BITMAP_FORMAT_RGBA_8888) ok |= 1;
    void *p = NULL, *again = NULL;
    if (AndroidBitmap_lockPixels(e, bitmap, &p) != ANDROID_BITMAP_RESULT_SUCCESS || !p) return -2;
    int red = 1;
    for (uint32_t y = 0; y < info.height; y++)
        for (uint32_t x = 0; x < info.width; x++) red &= ((uint32_t*)((char*)p + y * info.stride))[x] == 0xff0000ffu;
    if (red) ok |= 2;
    if (AndroidBitmap_lockPixels(e, bitmap, &again) == ANDROID_BITMAP_RESULT_SUCCESS && again == p) ok |= 4;
    // In memory order R, G, B, A: the column in red, the row in green.
    for (uint32_t y = 0; y < info.height; y++)
        for (uint32_t x = 0; x < info.width; x++) ((uint32_t*)((char*)p + y * info.stride))[x] = 0xff000000u | y << 8 | x;
    if (AndroidBitmap_unlockPixels(e, bitmap) == ANDROID_BITMAP_RESULT_SUCCESS &&
        AndroidBitmap_unlockPixels(e, bitmap) == ANDROID_BITMAP_RESULT_SUCCESS) ok |= 8;
    return ok;
}

// Draws one frame into a window with the CPU: the whole of it blue, its top left 4 by 4 pixels white. Bits: 1 the
// window behind the surface, 2 its size and format set, 4 locked with a buffer of that size, 8 the dirty rectangle
// widened or kept inside the buffer, 16 posted, 32 locked twice is refused.
jint pixels_window(JNIEnv* e, jclass c, jobject surface) {
    (void)c;
    int ok = 0;
    ANativeWindow* w = ANativeWindow_fromSurface(e, surface);
    if (!w) return 0;
    ok |= 1;
    if (ANativeWindow_setBuffersGeometry(w, 64, 32, WINDOW_FORMAT_RGBA_8888) == 0) ok |= 2;
    ANativeWindow_Buffer b;
    memset(&b, 0, sizeof b);
    ARect dirty = {0, 0, 64, 32};
    if (ANativeWindow_lock(w, &b, &dirty) != 0 || !b.bits) return ok;
    if (b.width == 64 && b.height == 32 && b.stride >= 64 && b.format == WINDOW_FORMAT_RGBA_8888) ok |= 4;
    if (dirty.left <= 0 && dirty.top <= 0 && dirty.right >= 64 && dirty.bottom >= 32) ok |= 8;
    ANativeWindow_Buffer second;
    if (ANativeWindow_lock(w, &second, NULL) != 0) ok |= 32;
    for (int y = 0; y < b.height; y++)
        for (int x = 0; x < b.width; x++) ((uint32_t*)b.bits)[y * b.stride + x] = x < 4 && y < 4 ? 0xffffffffu : 0xffff0000u;
    if (ANativeWindow_unlockAndPost(w) == 0) ok |= 16;
    ANativeWindow_release(w);
    return ok;
}
