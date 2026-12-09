// A GLES2 scene for testing: a triangle that turns and a background that shifts colour,
// drawn as fast as the display takes frames. Every 120 frames it logs the frame count, the
// mean and the longest frame time, under the tag "a32test", so that a test reads from the
// log that the app runs and how smoothly.
#include <EGL/egl.h>
#include <GLES2/gl2.h>
#include <android/log.h>
#include <android_native_app_glue.h>
#include <math.h>
#include <time.h>

// The CPU the library was built for, as the first log line says it.
#if defined(__arm__)
#define BUILT_FOR "32-bit ARM"
#else
#define BUILT_FOR "another CPU"
#endif

// The log tag the tests look for.
#define TAG "a32test"
#define LOG(...) __android_log_print(ANDROID_LOG_INFO, TAG, __VA_ARGS__)

// The display state, made when the window comes and dropped when it goes.
struct scene {
    EGLDisplay display;
    EGLSurface surface;
    EGLContext context;
    GLuint program;
    GLint angle;      // the uniform that turns the triangle
    double start;     // when drawing started, in seconds
    double last;      // when the last frame ended
    double sum, worst; // frame time sum and longest frame since the last log line
    long frames;      // frames since the last log line
    long total;       // frames in all
};

// Monotonic time in seconds.
static double now(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return ts.tv_sec + ts.tv_nsec / 1e9;
}

// A vertex shader that turns the triangle by the angle uniform.
static const char* kVertex =
    "attribute vec2 pos;\n"
    "uniform float angle;\n"
    "varying vec3 colour;\n"
    "void main() {\n"
    "  float c = cos(angle), s = sin(angle);\n"
    "  gl_Position = vec4(c * pos.x - s * pos.y, s * pos.x + c * pos.y, 0.0, 1.0);\n"
    "  colour = vec3(pos.x + 0.5, pos.y + 0.5, 0.8);\n"
    "}\n";

// A fragment shader that paints the interpolated colour.
static const char* kFragment =
    "precision mediump float;\n"
    "varying vec3 colour;\n"
    "void main() { gl_FragColor = vec4(colour, 1.0); }\n";

// Compiles one shader; 0 on failure, which is logged.
static GLuint shader(GLenum type, const char* src) {
    GLuint s = glCreateShader(type);
    glShaderSource(s, 1, &src, NULL);
    glCompileShader(s);
    GLint ok = 0;
    glGetShaderiv(s, GL_COMPILE_STATUS, &ok);
    if (!ok) {
        char msg[512];
        glGetShaderInfoLog(s, sizeof msg, NULL, msg);
        LOG("shader: %s", msg);
        return 0;
    }
    return s;
}

// Makes the EGL context and the program for the window; 0 on success.
static int start(struct scene* sc, ANativeWindow* window) {
    sc->display = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    eglInitialize(sc->display, NULL, NULL);
    const EGLint attrs[] = {EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT, EGL_SURFACE_TYPE, EGL_WINDOW_BIT,
                            EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_NONE};
    EGLConfig config;
    EGLint n = 0;
    if (!eglChooseConfig(sc->display, attrs, &config, 1, &n) || n < 1) {
        LOG("no EGL config");
        return -1;
    }
    sc->surface = eglCreateWindowSurface(sc->display, config, window, NULL);
    const EGLint ctx[] = {EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE};
    sc->context = eglCreateContext(sc->display, config, EGL_NO_CONTEXT, ctx);
    if (sc->surface == EGL_NO_SURFACE || sc->context == EGL_NO_CONTEXT ||
        !eglMakeCurrent(sc->display, sc->surface, sc->surface, sc->context)) {
        LOG("no EGL surface or context: 0x%x", eglGetError());
        return -1;
    }
    GLuint vs = shader(GL_VERTEX_SHADER, kVertex), fs = shader(GL_FRAGMENT_SHADER, kFragment);
    if (!vs || !fs) return -1;
    sc->program = glCreateProgram();
    glAttachShader(sc->program, vs);
    glAttachShader(sc->program, fs);
    glBindAttribLocation(sc->program, 0, "pos");
    glLinkProgram(sc->program);
    sc->angle = glGetUniformLocation(sc->program, "angle");
    sc->start = sc->last = now();
    LOG("started: %s, %s", (const char*)glGetString(GL_RENDERER), (const char*)glGetString(GL_VERSION));
    return 0;
}

// Drops the EGL state when the window goes.
static void stop(struct scene* sc) {
    if (sc->display == EGL_NO_DISPLAY) return;
    eglMakeCurrent(sc->display, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    if (sc->context != EGL_NO_CONTEXT) eglDestroyContext(sc->display, sc->context);
    if (sc->surface != EGL_NO_SURFACE) eglDestroySurface(sc->display, sc->surface);
    eglTerminate(sc->display);
    sc->display = EGL_NO_DISPLAY;
    sc->surface = EGL_NO_SURFACE;
    sc->context = EGL_NO_CONTEXT;
}

// Draws one frame and keeps the frame time numbers.
static void frame(struct scene* sc) {
    double t = now() - sc->start;
    glClearColor(0.1f + 0.1f * sinf((float)t), 0.12f, 0.2f + 0.1f * cosf((float)t), 1.0f);
    glClear(GL_COLOR_BUFFER_BIT);
    static const GLfloat tri[] = {0.0f, 0.6f, -0.5f, -0.4f, 0.5f, -0.4f};
    glUseProgram(sc->program);
    glUniform1f(sc->angle, (float)t);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, tri);
    glEnableVertexAttribArray(0);
    glDrawArrays(GL_TRIANGLES, 0, 3);
    eglSwapBuffers(sc->display, sc->surface);
    double end = now(), ms = (end - sc->last) * 1000.0;
    sc->last = end;
    sc->sum += ms;
    if (ms > sc->worst) sc->worst = ms;
    sc->frames++;
    sc->total++;
    // One line every 120 frames: about two seconds at 60 Hz.
    if (sc->frames == 120) {
        LOG("frames %ld mean %.2f ms worst %.2f ms", sc->total, sc->sum / sc->frames, sc->worst);
        sc->frames = 0;
        sc->sum = sc->worst = 0;
    }
}

// The window's comings and goings.
static void on_command(struct android_app* app, int32_t cmd) {
    struct scene* sc = (struct scene*)app->userData;
    if (cmd == APP_CMD_INIT_WINDOW && app->window) start(sc, app->window);
    if (cmd == APP_CMD_TERM_WINDOW) stop(sc);
}

// The app's main loop: draw whenever there is a window, else wait for events.
void android_main(struct android_app* app) {
    struct scene sc = {EGL_NO_DISPLAY, EGL_NO_SURFACE, EGL_NO_CONTEXT};
    app->userData = &sc;
    app->onAppCmd = on_command;
    LOG("android_main: built for %s", BUILT_FOR);
    for (;;) {
        int events;
        struct android_poll_source* source;
        // Without a window there is nothing to draw: wait; with one, only look.
        while (ALooper_pollAll(sc.display != EGL_NO_DISPLAY ? 0 : -1, NULL, &events, (void**)&source) >= 0) {
            if (source) source->process(app, source);
            if (app->destroyRequested) {
                stop(&sc);
                LOG("stopped after %ld frames", sc.total);
                return;
            }
        }
        if (sc.display != EGL_NO_DISPLAY) frame(&sc);
    }
}
