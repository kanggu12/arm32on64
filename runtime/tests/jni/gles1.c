// The 32-bit side of the OpenGL ES 1 check: a context of version 1 on a pbuffer, drawn with the fixed-function
// pipeline (matrix stack, client-side arrays, fixed point), as older engines and ports of desktop games draw.
#define EGL_EGLEXT_PROTOTYPES 1
#include <EGL/egl.h>
#include <GLES/gl.h>
#include <GLES/glext.h>
#include <jni.h>
#include <string.h>

// The pixel at the pbuffer's middle, as 0xRRGGBB.
static unsigned middle(void) {
    unsigned char px[4] = {0};
    glReadPixels(32, 32, 1, 1, GL_RGBA, GL_UNSIGNED_BYTE, px);
    return (unsigned)px[0] << 16 | (unsigned)px[1] << 8 | px[2];
}

// A square over the whole pbuffer in the unit projection set below, in client memory (not a buffer object): the
// pointer the driver reads at draw time is guest memory.
static const GLfloat kSquare[] = {0, 0, 1, 0, 0, 1, 1, 1};
static const GLubyte kGreen[] = {0, 255, 0, 255, 0, 255, 0, 255, 0, 255, 0, 255, 0, 255, 0, 255};

// Bits: 1 context made current, 2 client arrays drawn, 4 the matrix stack moves the square away and back, 8 a float
// colour, 16 a fixed-point colour, 32 glGetPointerv gives back the app's own pointer, 64 a buffer object drawn
// through an offset, 128 eglGetProcAddress finds an ES 1 extension the driver lists (or the driver lists none), 256
// no GL error.
jint media_gles1(JNIEnv* e, jclass c) {
    (void)e, (void)c;
    int ok = 0;
    EGLDisplay d = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    eglInitialize(d, NULL, NULL);
    EGLint attrs[] = {EGL_SURFACE_TYPE, EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, EGL_OPENGL_ES_BIT, EGL_RED_SIZE, 8,
                      EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_NONE};
    EGLConfig cfg;
    EGLint n = 0;
    eglChooseConfig(d, attrs, &cfg, 1, &n);
    if (n != 1) return ok;
    EGLint pb[] = {EGL_WIDTH, 64, EGL_HEIGHT, 64, EGL_NONE};
    EGLSurface s = eglCreatePbufferSurface(d, cfg, pb);
    EGLint ctx_attrs[] = {EGL_CONTEXT_CLIENT_VERSION, 1, EGL_NONE};
    EGLContext ctx = eglCreateContext(d, cfg, EGL_NO_CONTEXT, ctx_attrs);
    if (!s || !ctx || !eglMakeCurrent(d, s, s, ctx)) return ok;
    ok |= 1;
    // A unit projection: the square covers the pbuffer.
    glMatrixMode(GL_PROJECTION);
    glLoadIdentity();
    glOrthof(0, 1, 0, 1, -1, 1);
    glMatrixMode(GL_MODELVIEW);
    glLoadIdentity();
    glClearColor(0, 0, 0, 1);
    glClear(GL_COLOR_BUFFER_BIT);
    glEnableClientState(GL_VERTEX_ARRAY);
    glVertexPointer(2, GL_FLOAT, 0, kSquare);
    glEnableClientState(GL_COLOR_ARRAY);
    glColorPointer(4, GL_UNSIGNED_BYTE, 0, kGreen);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    if (middle() == 0x00ff00) ok |= 2;
    // Moved right by three quarters the middle is not covered; popped, it is again.
    glClear(GL_COLOR_BUFFER_BIT);
    glPushMatrix();
    glTranslatef(0.75f, 0, 0);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    unsigned moved = middle();
    glPopMatrix();
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    if (moved == 0 && middle() == 0x00ff00) ok |= 4;
    // One colour for the whole square: float arguments, then 16.16 fixed point.
    glDisableClientState(GL_COLOR_ARRAY);
    glColor4f(1, 0, 0, 1);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    if (middle() == 0xff0000) ok |= 8;
    glColor4x(0, 0x10000, 0x10000, 0x10000);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    if (middle() == 0x00ffff) ok |= 16;
    void* back = NULL;
    glGetPointerv(GL_VERTEX_ARRAY_POINTER, &back);
    if (back == (void*)kSquare) ok |= 32;
    // The same square from a buffer object: the pointer is an offset into it, passed as it is.
    GLuint vbo;
    glGenBuffers(1, &vbo);
    glBindBuffer(GL_ARRAY_BUFFER, vbo);
    glBufferData(GL_ARRAY_BUFFER, sizeof kSquare, kSquare, GL_STATIC_DRAW);
    glVertexPointer(2, GL_FLOAT, 0, (void*)0);
    glColor4f(0, 0, 1, 1);
    glClear(GL_COLOR_BUFFER_BIT);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    if (middle() == 0x0000ff) ok |= 64;
    glBindBuffer(GL_ARRAY_BUFFER, 0);
    glDeleteBuffers(1, &vbo);
    // An extension function only ES 1 has, looked up as engines look up extensions.
    const char* ext = (const char*)glGetString(GL_EXTENSIONS);
    if (!ext || !strstr(ext, "GL_OES_draw_texture") || eglGetProcAddress("glDrawTexiOES")) ok |= 128;
    if (glGetError() == GL_NO_ERROR) ok |= 256;
    eglMakeCurrent(d, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    eglDestroyContext(d, ctx);
    eglDestroySurface(d, s);
    return ok;
}
