// The functions of libEGL.so that take more than a jump to another (libEGL.list).
#include <EGL/egl.h>
#include <EGL/eglext.h>

// Android's is the only platform there is.
EGLDisplay eglGetPlatformDisplay(EGLenum platform, void* display, const EGLAttrib* attributes) {
    (void)attributes;
    return platform == EGL_PLATFORM_ANDROID_KHR ? eglGetDisplay((EGLNativeDisplayType)display) : EGL_NO_DISPLAY;
}

// The part of the surface the app is going to draw: with it or without, the frame is the same.
EGLBoolean eglSetDamageRegionKHR(EGLDisplay display, EGLSurface surface, EGLint* rectangles, EGLint count) {
    (void)display, (void)surface, (void)rectangles, (void)count;
    return EGL_TRUE;
}
