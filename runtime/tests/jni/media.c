// The 32-bit side of the graphics and audio checks: EGL and OpenGL ES on a pbuffer, and an
// OpenSL ES buffer queue player whose callbacks run on the host's audio thread.
#define EGL_EGLEXT_PROTOTYPES 1
#include <EGL/egl.h>
#include <EGL/eglext.h>
#include <GLES2/gl2.h>
#include <GLES3/gl3.h>
#include <SLES/OpenSLES.h>
#include <SLES/OpenSLES_Android.h>
#include <android/bitmap.h>
#include <android/native_window_jni.h>
#include <jni.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

#include "trap.h"

static GLuint shader(GLenum type, const char** parts, int n) {
    GLuint s = glCreateShader(type);
    glShaderSource(s, n, parts, NULL);  // several strings: the bridge converts the array
    glCompileShader(s);
    GLint ok = 0;
    glGetShaderiv(s, GL_COMPILE_STATUS, &ok);
    return ok ? s : 0;
}

static int pixel_is(int r, int g, int b) {
    unsigned char px[4] = {0};
    glReadPixels(32, 32, 1, 1, GL_RGBA, GL_UNSIGNED_BYTE, px);
    return px[0] == r && px[1] == g && px[2] == b;
}

// A map that fails for want of addresses leaves the buffer as if it had not been asked for: the app writes to it the
// other way then, which a mapped buffer refuses.
static int map_without_room(void) {
    // Larger than the copies the runtime keeps for later maps, so that this one needs addresses of its own.
    enum { kLarge = 16 << 20, kPieces = 512 };
    static void* pieces[kPieces];
    static size_t sizes[kPieces];
    GLuint b;
    glGenBuffers(1, &b);
    glBindBuffer(GL_ARRAY_BUFFER, b);
    glBufferData(GL_ARRAY_BUFFER, kLarge, NULL, GL_DYNAMIC_DRAW);
    // Every stretch of addresses of that length taken, the largest pieces first.
    int n = 0;
    for (size_t size = 512 << 20; size >= kLarge / 4; size /= 2) {
        while (n < kPieces) {
            void* p = mmap(NULL, size, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
            if (p == MAP_FAILED) break;
            pieces[n] = p;
            sizes[n++] = size;
        }
    }
    while (glGetError() != GL_NO_ERROR) {}
    void* none = glMapBufferRange(GL_ARRAY_BUFFER, 0, kLarge, GL_MAP_WRITE_BIT | GL_MAP_INVALIDATE_BUFFER_BIT);
    while (n > 0) --n, munmap(pieces[n], sizes[n]);
    // What an app does with the null: it writes the bytes through the driver.
    const unsigned char bytes[4] = {9, 8, 7, 6};
    glBufferSubData(GL_ARRAY_BUFFER, 0, sizeof bytes, bytes);
    const int written = glGetError() == GL_NO_ERROR;
    // With room again the same buffer maps, and has them.
    unsigned char* back = glMapBufferRange(GL_ARRAY_BUFFER, 0, sizeof bytes, GL_MAP_READ_BIT);
    const int same = back && !memcmp(back, bytes, sizeof bytes);
    glUnmapBuffer(GL_ARRAY_BUFFER);
    glBindBuffer(GL_ARRAY_BUFFER, 0);
    glDeleteBuffers(1, &b);
    return !none && written && same;
}

// OpenGL ES 3 checks of mapped buffers and fences, bits 512 to 4096, and 16384.
static int es3_checks(EGLDisplay d) {
    int ok = 0;
    if (map_without_room()) ok |= 16384;
    GLuint b[3];
    glGenBuffers(3, b);
    // A write-only map without an invalidate flag keeps the bytes the guest does not write.
    unsigned char init[64];
    for (int i = 0; i < 64; i++) init[i] = (unsigned char)i;
    glBindBuffer(GL_ARRAY_BUFFER, b[0]);
    glBufferData(GL_ARRAY_BUFFER, sizeof init, init, GL_DYNAMIC_DRAW);
    unsigned char* w = glMapBufferRange(GL_ARRAY_BUFFER, 0, sizeof init, GL_MAP_WRITE_BIT);
    if (w) w[10] = 0xee;
    glUnmapBuffer(GL_ARRAY_BUFFER);
    unsigned char* r = glMapBufferRange(GL_ARRAY_BUFFER, 0, sizeof init, GL_MAP_READ_BIT);
    if (w && r && r[10] == 0xee && r[0] == 0 && r[11] == 11 && r[63] == 63) ok |= 512;
    glUnmapBuffer(GL_ARRAY_BUFFER);
    // Two buffers mapped at once through one target: each keeps what was written to it.
    for (int k = 1; k < 3; k++) {
        glBindBuffer(GL_COPY_WRITE_BUFFER, b[k]);
        glBufferData(GL_COPY_WRITE_BUFFER, 32, NULL, GL_DYNAMIC_DRAW);
    }
    glBindBuffer(GL_COPY_WRITE_BUFFER, b[1]);
    unsigned char* m1 = glMapBufferRange(GL_COPY_WRITE_BUFFER, 0, 32, GL_MAP_WRITE_BIT | GL_MAP_INVALIDATE_BUFFER_BIT);
    glBindBuffer(GL_COPY_WRITE_BUFFER, b[2]);
    unsigned char* m2 = glMapBufferRange(GL_COPY_WRITE_BUFFER, 0, 32, GL_MAP_WRITE_BIT | GL_MAP_INVALIDATE_BUFFER_BIT);
    if (m1) memset(m1, 0x11, 32);
    if (m2) memset(m2, 0x22, 32);
    glUnmapBuffer(GL_COPY_WRITE_BUFFER);  // b[2], bound last
    glBindBuffer(GL_COPY_WRITE_BUFFER, b[1]);
    glUnmapBuffer(GL_COPY_WRITE_BUFFER);  // b[1]
    int both = m1 && m2;
    for (int k = 1; k < 3; k++) {
        glBindBuffer(GL_COPY_READ_BUFFER, b[k]);
        unsigned char* rk = glMapBufferRange(GL_COPY_READ_BUFFER, 0, 32, GL_MAP_READ_BIT);
        unsigned char want = k == 1 ? 0x11 : 0x22;
        both = both && rk && rk[0] == want && rk[31] == want;
        glUnmapBuffer(GL_COPY_READ_BUFFER);
    }
    if (both) ok |= 1024;
    // The copy behind a mapping is kept for the next one: the same address comes back although
    // other memory was mapped meanwhile (a fresh guest mapping per map cost system calls per page).
    glBindBuffer(GL_ARRAY_BUFFER, b[0]);
    void* p1 = glMapBufferRange(GL_ARRAY_BUFFER, 0, sizeof init, GL_MAP_WRITE_BIT | GL_MAP_INVALIDATE_BUFFER_BIT);
    glUnmapBuffer(GL_ARRAY_BUFFER);
    void* other = mmap(NULL, 1 << 20, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    void* p2 = glMapBufferRange(GL_ARRAY_BUFFER, 0, sizeof init, GL_MAP_WRITE_BIT | GL_MAP_INVALIDATE_BUFFER_BIT);
    glUnmapBuffer(GL_ARRAY_BUFFER);
    if (other != MAP_FAILED) munmap(other, 1 << 20);
    if (p1 && p1 == p2) ok |= 2048;
    // Waits for the GPU run detached from the guest, so a collector's stop-the-world does not wait
    // with them; they still return what the driver says.
    GLsync f = glFenceSync(GL_SYNC_GPU_COMMANDS_COMPLETE, 0);
    GLenum gw = f ? glClientWaitSync(f, GL_SYNC_FLUSH_COMMANDS_BIT, 1000000000ull) : 0;
    if (f) glDeleteSync(f);
    EGLSyncKHR es = eglCreateSyncKHR(d, EGL_SYNC_FENCE_KHR, NULL);
    EGLint ew = es != EGL_NO_SYNC_KHR ? eglClientWaitSyncKHR(d, es, EGL_SYNC_FLUSH_COMMANDS_BIT_KHR, 1000000000ull) : EGL_CONDITION_SATISFIED_KHR;
    if (es != EGL_NO_SYNC_KHR) eglDestroySyncKHR(d, es);
    if ((gw == GL_ALREADY_SIGNALED || gw == GL_CONDITION_SATISFIED) && ew == EGL_CONDITION_SATISFIED_KHR) ok |= 4096;
    glBindBuffer(GL_ARRAY_BUFFER, 0);
    glDeleteBuffers(3, b);
    return ok;
}

// The names of the extensions one by one, in context after context: the same as in the one list, whatever context it is.
// Each context has strings of its own, and a new one's may be where an old one's were.
static int same_names(EGLDisplay d, EGLConfig cfg, EGLSurface s) {
    const EGLint attrs[] = {EGL_CONTEXT_CLIENT_VERSION, 3, EGL_NONE};
    int right = 1;
    for (int k = 0; k < 40 && right; k++) {
        // Other versions have other lists, so that the strings do not fall into the places of the same ones again.
        EGLint two[] = {EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE};
        EGLContext other = k % 2 ? eglCreateContext(d, cfg, EGL_NO_CONTEXT, two) : EGL_NO_CONTEXT;
        if (other) eglMakeCurrent(d, s, s, other);
        EGLContext ctx = eglCreateContext(d, cfg, EGL_NO_CONTEXT, attrs);
        if (!ctx) return 1;  // no OpenGL ES 3 here, no such names
        eglMakeCurrent(d, s, s, ctx);
        if (other) eglDestroyContext(d, other);
        const char* at = (const char*)glGetString(GL_EXTENSIONS);
        GLint count = 0;
        glGetIntegerv(GL_NUM_EXTENSIONS, &count);
        for (GLint i = 0; i < count && right; i++) {
            const char* name = (const char*)glGetStringi(GL_EXTENSIONS, (GLuint)i);
            const size_t n = name ? strlen(name) : 0;
            right = n && at && !strncmp(at, name, n) && (at[n] == ' ' || !at[n]);
            if (right) at += n + (at[n] == ' ');
        }
        eglMakeCurrent(d, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
        eglDestroyContext(d, ctx);
    }
    return right;
}

// Bit per check; 32767 when all pass.
jint media_gl(JNIEnv* e, jclass c) {
    (void)e, (void)c;
    int ok = 0;
    EGLDisplay d = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    eglInitialize(d, NULL, NULL);
    EGLint attrs[] = {EGL_SURFACE_TYPE, EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT, EGL_RED_SIZE, 8,
                      EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_ALPHA_SIZE, 8, EGL_NONE};
    EGLConfig cfg;
    EGLint n = 0;
    eglChooseConfig(d, attrs, &cfg, 1, &n);
    EGLint pb[] = {EGL_WIDTH, 64, EGL_HEIGHT, 64, EGL_NONE};
    EGLSurface s = eglCreatePbufferSurface(d, cfg, pb);
    EGLint ctx_attrs[] = {EGL_CONTEXT_CLIENT_VERSION, 3, EGL_NONE};
    EGLContext ctx = eglCreateContext(d, cfg, EGL_NO_CONTEXT, ctx_attrs);
    if (!ctx) {
        ctx_attrs[1] = 2;
        ctx = eglCreateContext(d, cfg, EGL_NO_CONTEXT, ctx_attrs);
    }
    if (n == 1 && s && ctx && eglMakeCurrent(d, s, s, ctx)) ok |= 1;
    else return ok;
    const char* version = (const char*)glGetString(GL_VERSION);
    if (version && version[0]) ok |= 2;
    glClearColor(1, 0, 0, 1);
    glClear(GL_COLOR_BUFFER_BIT);
    if (pixel_is(255, 0, 0)) ok |= 4;
    const char* vs[] = {"attribute vec2 p;\n", "void main() { gl_Position = vec4(p, 0.0, 1.0); }\n"};
    const char* fs[] = {"precision mediump float;\n", "void main() { gl_FragColor = vec4(0.0, 1.0, 0.0, 1.0); }\n"};
    GLuint prog = glCreateProgram();
    glAttachShader(prog, shader(GL_VERTEX_SHADER, vs, 2));
    glAttachShader(prog, shader(GL_FRAGMENT_SHADER, fs, 2));
    glBindAttribLocation(prog, 0, "p");
    glLinkProgram(prog);
    glUseProgram(prog);
    float tri[] = {-1, -1, 3, -1, -1, 3};
    GLuint vbo;
    glGenBuffers(1, &vbo);
    glBindBuffer(GL_ARRAY_BUFFER, vbo);
    glBufferData(GL_ARRAY_BUFFER, sizeof tri, tri, GL_STATIC_DRAW);
    glEnableVertexAttribArray(0);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, (void*)0);  // an offset into the buffer
    glClear(GL_COLOR_BUFFER_BIT);
    glDrawArrays(GL_TRIANGLES, 0, 3);
    if (pixel_is(0, 255, 0)) ok |= 8;
    glBindBuffer(GL_ARRAY_BUFFER, 0);
    glClearColor(0, 0, 1, 1);
    glClear(GL_COLOR_BUFFER_BIT);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, tri);  // a real pointer: client memory
    glDrawArrays(GL_TRIANGLES, 0, 3);
    if (pixel_is(0, 255, 0)) ok |= 16;
    if (ctx_attrs[1] == 3) {
        glBindBuffer(GL_ARRAY_BUFFER, vbo);
        glBufferData(GL_ARRAY_BUFFER, sizeof tri, NULL, GL_DYNAMIC_DRAW);
        float* m = glMapBufferRange(GL_ARRAY_BUFFER, 0, sizeof tri, GL_MAP_WRITE_BIT | GL_MAP_INVALIDATE_BUFFER_BIT);
        if (m) memcpy(m, tri, sizeof tri);
        glUnmapBuffer(GL_ARRAY_BUFFER);
        glClear(GL_COLOR_BUFFER_BIT);
        glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, (void*)0);
        glDrawArrays(GL_TRIANGLES, 0, 3);
        if (m && pixel_is(0, 255, 0)) ok |= 32;
    } else {
        ok |= 32;
    }
    void (*clear)(GLbitfield) = (void (*)(GLbitfield))eglGetProcAddress("glClear");
    if (clear) ok |= 64;
    if (glGetError() == GL_NO_ERROR) ok |= 128;
    // Handles are per kind: a sync call handed the display's handle must leave the display alone.
    // (Android's display is 1, and so is the first fence of some drivers: with one table keyed by
    // value they shared a handle, and deleting that fence lost the display.)
    glDeleteSync((GLsync)d);
    if (eglQueryString(d, EGL_VENDOR) != NULL) ok |= 256;
    glGetError();  // what the stray delete left
    ok |= ctx_attrs[1] == 3 ? es3_checks(d) : 512 | 1024 | 2048 | 4096 | 16384;
    eglMakeCurrent(d, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    eglDestroyContext(d, ctx);
    if (same_names(d, cfg, s)) ok |= 8192;
    eglDestroySurface(d, s);
    return ok;
}

// The state the performance overlay changes, as glGet reads it, against what the app set.
struct state {
    GLint program, array_buffer, vao, framebuffer, viewport[4], src_rgb, dst_rgb, src_alpha, dst_alpha, eq_rgb, eq_alpha;
    GLboolean scissor, blend, depth, stencil, cull, coverage, discard, mask[4];
};

static void read_state(struct state* s) {
    memset(s, 0, sizeof *s);
    glGetIntegerv(GL_CURRENT_PROGRAM, &s->program);
    glGetIntegerv(GL_ARRAY_BUFFER_BINDING, &s->array_buffer);
    glGetIntegerv(GL_VERTEX_ARRAY_BINDING, &s->vao);
    glGetIntegerv(GL_DRAW_FRAMEBUFFER_BINDING, &s->framebuffer);
    glGetIntegerv(GL_VIEWPORT, s->viewport);
    glGetIntegerv(GL_BLEND_SRC_RGB, &s->src_rgb);
    glGetIntegerv(GL_BLEND_DST_RGB, &s->dst_rgb);
    glGetIntegerv(GL_BLEND_SRC_ALPHA, &s->src_alpha);
    glGetIntegerv(GL_BLEND_DST_ALPHA, &s->dst_alpha);
    glGetIntegerv(GL_BLEND_EQUATION_RGB, &s->eq_rgb);
    glGetIntegerv(GL_BLEND_EQUATION_ALPHA, &s->eq_alpha);
    s->scissor = glIsEnabled(GL_SCISSOR_TEST);
    s->blend = glIsEnabled(GL_BLEND);
    s->depth = glIsEnabled(GL_DEPTH_TEST);
    s->stencil = glIsEnabled(GL_STENCIL_TEST);
    s->cull = glIsEnabled(GL_CULL_FACE);
    s->coverage = glIsEnabled(GL_SAMPLE_COVERAGE);
    s->discard = glIsEnabled(GL_RASTERIZER_DISCARD);
    glGetBooleanv(GL_COLOR_WRITEMASK, s->mask);
}

// The performance overlay (setting hud) on a pbuffer: it draws into the frame at the swap, and leaves every piece of
// the state it changes as the app set it, through calls of every kind the runtime follows. Bit per check, 15 when all
// pass; run with hud=on (Arm32JniTest hud).
jint media_hud(JNIEnv* e, jclass c) {
    (void)e, (void)c;
    int ok = 0;
    EGLDisplay d = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    eglInitialize(d, NULL, NULL);
    EGLint attrs[] = {EGL_SURFACE_TYPE, EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, EGL_OPENGL_ES3_BIT_KHR, EGL_RED_SIZE, 8,
                      EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_ALPHA_SIZE, 8, EGL_DEPTH_SIZE, 16, EGL_STENCIL_SIZE, 8, EGL_NONE};
    EGLConfig cfg;
    EGLint n = 0;
    eglChooseConfig(d, attrs, &cfg, 1, &n);
    EGLint pb[] = {EGL_WIDTH, 512, EGL_HEIGHT, 512, EGL_NONE};
    EGLSurface s = n == 1 ? eglCreatePbufferSurface(d, cfg, pb) : EGL_NO_SURFACE;
    EGLint ctx_attrs[] = {EGL_CONTEXT_CLIENT_VERSION, 3, EGL_NONE};
    EGLContext ctx = n == 1 ? eglCreateContext(d, cfg, EGL_NO_CONTEXT, ctx_attrs) : EGL_NO_CONTEXT;
    if (!s || !ctx || !eglMakeCurrent(d, s, s, ctx)) return 0;
    // A white frame, swapped: the overlay's dark box covers part of it (1).
    glClearColor(1, 1, 1, 1);
    glClear(GL_COLOR_BUFFER_BIT);
    eglSwapBuffers(d, s);
    static unsigned char px[512 * 512 * 4];
    glReadPixels(0, 0, 512, 512, GL_RGBA, GL_UNSIGNED_BYTE, px);
    int dark = 0;
    for (int i = 0; i < 512 * 512; i++) dark += px[i * 4] < 128 && px[i * 4 + 3] == 255;
    if (dark > 1000) ok |= 1;
    // State of every kind the overlay changes, set after it has read the context once: it knows it from these calls.
    const char* vs[] = {"attribute vec2 p;\n", "void main() { gl_Position = vec4(p, 0.0, 1.0); }\n"};
    const char* fs[] = {"precision mediump float;\n", "void main() { gl_FragColor = vec4(1.0); }\n"};
    GLuint prog = glCreateProgram();
    glAttachShader(prog, shader(GL_VERTEX_SHADER, vs, 2));
    glAttachShader(prog, shader(GL_FRAGMENT_SHADER, fs, 2));
    glLinkProgram(prog);
    GLuint vbo[2], vao, fbo, rb;
    glGenBuffers(2, vbo);
    glGenVertexArrays(1, &vao);
    glGenFramebuffers(1, &fbo);
    glGenRenderbuffers(1, &rb);
    glBindRenderbuffer(GL_RENDERBUFFER, rb);
    glRenderbufferStorage(GL_RENDERBUFFER, GL_RGBA8, 64, 64);
    glBindFramebuffer(GL_FRAMEBUFFER, fbo);
    glFramebufferRenderbuffer(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_RENDERBUFFER, rb);
    glUseProgram(prog);
    glBindVertexArray(vao);
    glBindBuffer(GL_ARRAY_BUFFER, vbo[0]);
    glViewport(3, 4, 50, 60);
    glEnable(GL_SCISSOR_TEST);
    glEnable(GL_DEPTH_TEST);
    glEnable(GL_STENCIL_TEST);
    glEnable(GL_CULL_FACE);
    glEnable(GL_SAMPLE_COVERAGE);
    glDisable(GL_BLEND);
    glBlendFuncSeparate(GL_ONE, GL_ZERO, GL_DST_ALPHA, GL_ONE_MINUS_SRC_COLOR);
    glBlendEquationSeparate(GL_FUNC_SUBTRACT, GL_MAX);
    glColorMask(GL_TRUE, GL_FALSE, GL_TRUE, GL_FALSE);
    struct state want, got;
    read_state(&want);
    eglSwapBuffers(d, s);
    read_state(&got);
    if (!memcmp(&want, &got, sizeof want)) ok |= 2;
    // Other calls for the same state: single blend function and equation, a deleted bound buffer and vertex array (both
    // unbind), the default framebuffer, rasterizer discard on, blending on.
    glBlendFunc(GL_SRC_COLOR, GL_ONE);
    glBlendEquation(GL_FUNC_REVERSE_SUBTRACT);
    glEnable(GL_BLEND);
    glDisable(GL_DEPTH_TEST);
    glEnable(GL_RASTERIZER_DISCARD);
    glDeleteBuffers(1, &vbo[0]);
    glDeleteVertexArrays(1, &vao);
    glBindFramebuffer(GL_DRAW_FRAMEBUFFER, 0);
    glColorMask(GL_FALSE, GL_TRUE, GL_FALSE, GL_TRUE);
    read_state(&want);
    eglSwapBuffers(d, s);
    read_state(&got);
    if (!memcmp(&want, &got, sizeof want) && want.array_buffer == 0 && want.vao == 0) ok |= 4;
    // And the overlay leaves the app's error flag alone: nothing set by the swaps.
    if (glGetError() == GL_NO_ERROR) ok |= 8;
    eglMakeCurrent(d, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    eglDestroyContext(d, ctx);
    eglDestroySurface(d, s);
    return ok;
}

// The functions that are called the wrong way, by name: those that may wait for the GPU, for the window or sound system
// or for Java must leave their thread free to answer a signal, as a garbage collector stops every thread with one and
// waits for the answer. The ones a frame makes in the thousands must be made on the spot.
jstring media_calls(JNIEnv* e, jclass c) {
    (void)c;
    static char wrong[2048];
    wrong[0] = 0;
#define WAITS(name, function) \
    if (!reachable_during((const void*)(function))) strcat(wrong, name " ")
#define AT_ONCE(name, function) \
    if (!made_at_once((const void*)(function))) strcat(wrong, name " ")
    WAITS("glFinish", glFinish);
    WAITS("glReadPixels", glReadPixels);
    WAITS("glMapBufferRange", glMapBufferRange);
    WAITS("glClientWaitSync", glClientWaitSync);
    WAITS("glGetQueryObjectuiv", glGetQueryObjectuiv);
    // The same by their extensions' names, those that the phone has.
    static const char* const same[] = {"glMapBufferOES", "glMapBufferRangeEXT", "glReadnPixels", "glReadnPixelsEXT", "glReadnPixelsKHR",
                                       "glGetQueryObjectuivEXT", "glGetQueryObjectui64vEXT", "glClientWaitSyncAPPLE", "glFinishFenceNV"};
    for (unsigned i = 0; i < sizeof same / sizeof same[0]; i++) {
        const void* f = (const void*)eglGetProcAddress(same[i]);
        if (f && !reachable_during(f)) strcat(strcat(wrong, same[i]), " ");
    }
    WAITS("eglSwapBuffers", eglSwapBuffers);
    WAITS("eglWaitGL", eglWaitGL);
    WAITS("eglWaitClient", eglWaitClient);
    WAITS("ANativeWindow_lock", ANativeWindow_lock);
    WAITS("ANativeWindow_unlockAndPost", ANativeWindow_unlockAndPost);
    WAITS("ANativeWindow_fromSurface", ANativeWindow_fromSurface);
    WAITS("AndroidBitmap_lockPixels", AndroidBitmap_lockPixels);
    AT_ONCE("glDrawArrays", glDrawArrays);
    AT_ONCE("glUniform4fv", glUniform4fv);
    AT_ONCE("glBindTexture", glBindTexture);
    AT_ONCE("eglGetCurrentContext", eglGetCurrentContext);
    // OpenSL's functions are in the tables of its objects.
    SLObjectItf engine = NULL;
    if (slCreateEngine(&engine, 0, NULL, 0, NULL, NULL) == SL_RESULT_SUCCESS) {
        WAITS("Realize", (*engine)->Realize);
        WAITS("Resume", (*engine)->Resume);
        WAITS("Destroy", (*engine)->Destroy);
        AT_ONCE("GetState", (*engine)->GetState);
        (*engine)->Destroy(engine);
    }
#undef WAITS
#undef AT_ONCE
    return (*e)->NewStringUTF(e, wrong);
}

static volatile int callbacks = 0;
static short buffers[2][480];  // silence

static void on_buffer(SLAndroidSimpleBufferQueueItf q, void* context) {
    (void)context;
    callbacks++;
    (*q)->Enqueue(q, buffers[callbacks & 1], sizeof buffers[0]);
}

// Number of buffer queue callbacks received while playing silence, or a negative step number.
jint media_audio(JNIEnv* e, jclass c, jint want) {
    (void)e, (void)c;
    SLObjectItf engine, mix, player;
    SLEngineItf eng;
    SLPlayItf play;
    SLAndroidSimpleBufferQueueItf q;
    callbacks = 0;
    if (slCreateEngine(&engine, 0, NULL, 0, NULL, NULL) != SL_RESULT_SUCCESS) return -1;
    if ((*engine)->Realize(engine, SL_BOOLEAN_FALSE) != SL_RESULT_SUCCESS) return -2;
    if ((*engine)->GetInterface(engine, SL_IID_ENGINE, &eng) != SL_RESULT_SUCCESS) return -3;
    if ((*eng)->CreateOutputMix(eng, &mix, 0, NULL, NULL) != SL_RESULT_SUCCESS) return -4;
    (*mix)->Realize(mix, SL_BOOLEAN_FALSE);
    SLDataLocator_AndroidSimpleBufferQueue loc = {SL_DATALOCATOR_ANDROIDSIMPLEBUFFERQUEUE, 2};
    SLDataFormat_PCM fmt = {SL_DATAFORMAT_PCM, 1, SL_SAMPLINGRATE_48, SL_PCMSAMPLEFORMAT_FIXED_16, SL_PCMSAMPLEFORMAT_FIXED_16,
                            SL_SPEAKER_FRONT_CENTER, SL_BYTEORDER_LITTLEENDIAN};
    SLDataSource src = {&loc, &fmt};
    SLDataLocator_OutputMix out = {SL_DATALOCATOR_OUTPUTMIX, mix};
    SLDataSink snk = {&out, NULL};
    const SLInterfaceID ids[] = {SL_IID_ANDROIDSIMPLEBUFFERQUEUE};
    const SLboolean required[] = {SL_BOOLEAN_TRUE};
    if ((*eng)->CreateAudioPlayer(eng, &player, &src, &snk, 1, ids, required) != SL_RESULT_SUCCESS) return -5;
    if ((*player)->Realize(player, SL_BOOLEAN_FALSE) != SL_RESULT_SUCCESS) return -6;
    if ((*player)->GetInterface(player, SL_IID_PLAY, &play) != SL_RESULT_SUCCESS) return -7;
    if ((*player)->GetInterface(player, SL_IID_ANDROIDSIMPLEBUFFERQUEUE, &q) != SL_RESULT_SUCCESS) return -8;
    (*q)->RegisterCallback(q, on_buffer, NULL);
    (*q)->Enqueue(q, buffers[0], sizeof buffers[0]);
    (*play)->SetPlayState(play, SL_PLAYSTATE_PLAYING);
    for (int i = 0; i < 300 && callbacks < want; i++) usleep(10000);
    (*play)->SetPlayState(play, SL_PLAYSTATE_STOPPED);
    (*player)->Destroy(player);
    (*mix)->Destroy(mix);
    (*engine)->Destroy(engine);
    return callbacks;
}
