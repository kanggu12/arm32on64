// A GLES2 scene for testing: arm32on64's mark as two solid blocks under a lamp, turning, with the
// small one rising from its seat in the large one and settling again, drawn as fast as the display
// takes frames. Every 120 frames it logs the frame count, the mean and the longest frame time,
// under the tag "a32test", so that a test reads from the log that the app runs and how smoothly,
// and whether the window has the pixels it drew and the state it set was still there after the swap. It logs every
// touch, key and controller move it gets too.
#include <EGL/egl.h>
#include <GLES2/gl2.h>
#include <android/log.h>
#include <android_native_app_glue.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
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

// The most corner points an outline may have, and the floats of a vertex: place and normal.
#define POINTS 64
#define FLOATS 6

// A solid block: its vertices in a buffer, and how many.
struct block {
    GLuint buffer;
    GLsizei count;
};

// The display state, made when the window comes and dropped when it goes.
struct scene {
    EGLDisplay display;
    EGLSurface surface;
    EGLContext context;
    GLuint solid, flat;        // the programs: lit blocks, and what lies behind and under them
    GLint u_matrix, u_turn, u_colour; // of solid: to the screen, the normals' turn, the block's colour
    GLint u_place, u_kind;     // of flat: where its square is, and whether it is the ground or the shadow
    struct block slab, tile;   // the 64-bit register with its seat, and the 32-bit one
    GLuint square;             // two triangles from -1 to 1
    double start;     // when drawing started, in seconds
    double last;      // when the last frame ended
    double sum, worst; // frame time sum and longest frame since the last log line
    long frames;      // frames since the last log line
    long total;       // frames in all
    long sized;       // frames since the window had its size
    EGLint w, h;      // that size
};

// Monotonic time in seconds.
static double now(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return ts.tv_sec + ts.tv_nsec / 1e9;
}

// The blocks: each corner to the screen, its normal turned with the block.
static const char* kSolidVertex =
    "attribute vec3 pos;\n"
    "attribute vec3 normal;\n"
    "uniform mat4 matrix;\n"
    "uniform mat4 turn;\n"
    "varying vec3 n;\n"
    "void main() {\n"
    "  gl_Position = matrix * vec4(pos, 1.0);\n"
    "  n = mat3(turn[0].xyz, turn[1].xyz, turn[2].xyz) * normal;\n"
    "}\n";

// A lamp at the upper left, a little light from all around, and a highlight where a face looks between lamp and eye.
static const char* kSolidFragment =
    "precision mediump float;\n"
    "uniform vec3 colour;\n"
    "varying vec3 n;\n"
    "void main() {\n"
    "  vec3 m = normalize(n), lamp = normalize(vec3(-0.35, 0.62, 0.78));\n"
    "  float light = 0.36 + 0.74 * max(dot(m, lamp), 0.0);\n"
    "  float shine = pow(max(dot(m, normalize(lamp + vec3(0.0, 0.0, 1.0))), 0.0), 40.0);\n"
    "  gl_FragColor = vec4(min(colour * light, 1.0) + 0.16 * shine, 1.0);\n"
    "}\n";

// A square at a place on the screen: center and half its width and height.
static const char* kFlatVertex =
    "attribute vec2 pos;\n"
    "uniform vec4 place;\n"
    "varying vec2 at;\n"
    "void main() { at = pos; gl_Position = vec4(place.xy + pos * place.zw, 0.0, 1.0); }\n";

// The ground, lighter in the middle, or the blocks' soft shadow on it.
static const char* kFlatFragment =
    "precision mediump float;\n"
    "uniform float kind;\n"
    "varying vec2 at;\n"
    "void main() {\n"
    "  float far = length(at);\n"
    "  vec3 ground = mix(vec3(0.175, 0.195, 0.225), vec3(0.072, 0.08, 0.092), min(far * 0.8, 1.0));\n"
    "  if (kind < 0.5) gl_FragColor = vec4(ground, 1.0);\n"
    "  else gl_FragColor = vec4(0.0, 0.0, 0.0, 0.5 * smoothstep(1.0, 0.0, far));\n"
    "}\n";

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

// Links two shaders, with the attributes at the places the buffers are read to; 0 on failure.
static GLuint program(const char* vertex, const char* fragment) {
    GLuint vs = shader(GL_VERTEX_SHADER, vertex), fs = shader(GL_FRAGMENT_SHADER, fragment);
    if (!vs || !fs) return 0;
    GLuint p = glCreateProgram();
    glAttachShader(p, vs);
    glAttachShader(p, fs);
    glBindAttribLocation(p, 0, "pos");
    glBindAttribLocation(p, 1, "normal");
    glLinkProgram(p);
    return p;
}

// A corner of an outline in the mark's units, of which the slab is 8 wide.
struct corner {
    float x, y;
};

// Rounds an outline's corners, each with a few points on an arc, and returns how many points there are then.
static int rounded(const struct corner* in, int n, float r, struct corner* out) {
    int count = 0;
    for (int i = 0; i < n; i++) {
        struct corner a = in[(i + n - 1) % n], b = in[i], c = in[(i + 1) % n];
        // The outline is all of level and upright lines: the arc begins r before the corner and ends r after it.
        float ab = hypotf(b.x - a.x, b.y - a.y), bc = hypotf(c.x - b.x, c.y - b.y);
        struct corner from = {b.x - (b.x - a.x) / ab * r, b.y - (b.y - a.y) / ab * r};
        struct corner to = {b.x + (c.x - b.x) / bc * r, b.y + (c.y - b.y) / bc * r};
        for (int k = 0; k <= 6; k++) {
            // A curve with the corner as its middle point is close enough to a quarter of a circle.
            float t = k / 6.0f, u = 1 - t;
            out[count].x = u * u * from.x + 2 * u * t * b.x + t * t * to.x;
            out[count++].y = u * u * from.y + 2 * u * t * b.y + t * t * to.y;
        }
    }
    return count;
}

// Makes a block of an outline: two faces, each a fan around `middle`, which sees all of the outline, and the rim.
static struct block extrude(const struct corner* in, int n, struct corner middle) {
    struct corner p[POINTS];
    static GLfloat v[POINTS * 12 * FLOATS];
    const float depth = 1.3f;
    int points = rounded(in, n, 0.55f, p), at = 0;
#define VERTEX(px, py, pz, nx, ny, nz)                                                    \
    do {                                                                                  \
        /* The mark's middle is the scene's. */                                           \
        const GLfloat one[FLOATS] = {(px) - 4, (py) - 4, (pz), (nx), (ny), (nz)};         \
        for (int f = 0; f < FLOATS; f++) v[at++] = one[f];                                \
    } while (0)
    for (int i = 0; i < points; i++) {
        struct corner a = p[i], b = p[(i + 1) % points];
        // The front and the back.
        for (int side = 1; side >= -1; side -= 2) {
            VERTEX(middle.x, middle.y, side * depth, 0, 0, side);
            VERTEX(a.x, a.y, side * depth, 0, 0, side);
            VERTEX(b.x, b.y, side * depth, 0, 0, side);
        }
        // The rim between them, looking away from the outline, which goes round against the clock.
        float length = hypotf(b.x - a.x, b.y - a.y);
        if (length < 1e-4f) length = 1;
        float nx = (b.y - a.y) / length, ny = (a.x - b.x) / length;
        VERTEX(a.x, a.y, depth, nx, ny, 0);
        VERTEX(a.x, a.y, -depth, nx, ny, 0);
        VERTEX(b.x, b.y, -depth, nx, ny, 0);
        VERTEX(a.x, a.y, depth, nx, ny, 0);
        VERTEX(b.x, b.y, -depth, nx, ny, 0);
        VERTEX(b.x, b.y, depth, nx, ny, 0);
    }
#undef VERTEX
    struct block made = {0, at / FLOATS};
    glGenBuffers(1, &made.buffer);
    glBindBuffer(GL_ARRAY_BUFFER, made.buffer);
    glBufferData(GL_ARRAY_BUFFER, at * (GLsizeiptr)sizeof(GLfloat), v, GL_STATIC_DRAW);
    return made;
}

// Makes the EGL context, the programs and the blocks for the window; 0 on success.
static int start(struct scene* sc, ANativeWindow* window) {
    sc->display = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    eglInitialize(sc->display, NULL, NULL);
    EGLConfig config;
    EGLint n = 0;
    // Smooth edges where the display has them.
    for (EGLint samples = 4; n < 1; samples = 0) {
        const EGLint attrs[] = {EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT, EGL_SURFACE_TYPE, EGL_WINDOW_BIT,
                                EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_DEPTH_SIZE, 16,
                                EGL_SAMPLES, samples, EGL_NONE};
        if (!eglChooseConfig(sc->display, attrs, &config, 1, &n)) n = 0;
        if (n < 1 && !samples) {
            LOG("no EGL config");
            return -1;
        }
    }
    sc->surface = eglCreateWindowSurface(sc->display, config, window, NULL);
    const EGLint ctx[] = {EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE};
    sc->context = eglCreateContext(sc->display, config, EGL_NO_CONTEXT, ctx);
    if (sc->surface == EGL_NO_SURFACE || sc->context == EGL_NO_CONTEXT ||
        !eglMakeCurrent(sc->display, sc->surface, sc->surface, sc->context)) {
        LOG("no EGL surface or context: 0x%x", eglGetError());
        return -1;
    }
    sc->solid = program(kSolidVertex, kSolidFragment);
    sc->flat = program(kFlatVertex, kFlatFragment);
    if (!sc->solid || !sc->flat) return -1;
    sc->u_matrix = glGetUniformLocation(sc->solid, "matrix");
    sc->u_turn = glGetUniformLocation(sc->solid, "turn");
    sc->u_colour = glGetUniformLocation(sc->solid, "colour");
    sc->u_place = glGetUniformLocation(sc->flat, "place");
    sc->u_kind = glGetUniformLocation(sc->flat, "kind");
    // Against the clock from the lower left, with y going up.
    static const struct corner slab[] = {{0, 0}, {8, 0}, {8, 2.3f}, {3.69f, 2.3f}, {3.69f, 4.9f}, {0, 4.9f}};
    static const struct corner tile[] = {{4.31f, 2.92f}, {8, 2.92f}, {8, 8}, {4.31f, 8}};
    sc->slab = extrude(slab, 6, (struct corner){1.8f, 1.1f});
    sc->tile = extrude(tile, 4, (struct corner){6.15f, 5.5f});
    static const GLfloat square[] = {-1, -1, 1, -1, -1, 1, 1, 1};
    glGenBuffers(1, &sc->square);
    glBindBuffer(GL_ARRAY_BUFFER, sc->square);
    glBufferData(GL_ARRAY_BUFFER, sizeof square, square, GL_STATIC_DRAW);
    glBlendFunc(GL_SRC_ALPHA, GL_ONE_MINUS_SRC_ALPHA);
    sc->start = sc->last = now();
    sc->sized = 0;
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

// Draws one of the flat things: the ground (kind 0) or the shadow (1).
static void draw_flat(struct scene* sc, float kind, float x, float y, float w, float h) {
    glUseProgram(sc->flat);
    glUniform4f(sc->u_place, x, y, w, h);
    glUniform1f(sc->u_kind, kind);
    glBindBuffer(GL_ARRAY_BUFFER, sc->square);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, NULL);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
}

// Draws a block, turned as `turn` says, `lift` above its place, in a window `wide` times as wide as it is high.
static void draw_block(struct scene* sc, const struct block* b, const GLfloat* turn, float lift, float wide,
                       float red, float green, float blue) {
    // The eye is 22 units away and sees 7 above and below the middle, and in a narrow window as much to each side.
    const float eye = 22, zoom = 3.1f * (wide < 1 ? wide : 1), near = 8, far = 40;
    GLfloat m[16];
    for (int column = 0; column < 4; column++) {
        // The block's axis after the turn; the last column is where its middle goes.
        float x = turn[column * 4], y = turn[column * 4 + 1], z = turn[column * 4 + 2], w = column == 3;
        if (column == 3) {
            // Up as the block sees it.
            x = turn[4] * lift;
            y = turn[5] * lift - 0.5f;
            z = turn[6] * lift - eye;
        }
        // The projection: nearer is larger.
        m[column * 4] = x * zoom / wide;
        m[column * 4 + 1] = y * zoom;
        m[column * 4 + 2] = (-z * (far + near) - w * 2 * far * near) / (far - near);
        m[column * 4 + 3] = -z;
    }
    glUseProgram(sc->solid);
    glUniformMatrix4fv(sc->u_matrix, 1, GL_FALSE, m);
    glUniformMatrix4fv(sc->u_turn, 1, GL_FALSE, turn);
    glUniform3f(sc->u_colour, red, green, blue);
    glBindBuffer(GL_ARRAY_BUFFER, b->buffer);
    glVertexAttribPointer(0, 3, GL_FLOAT, GL_FALSE, FLOATS * sizeof(GLfloat), NULL);
    glVertexAttribPointer(1, 3, GL_FLOAT, GL_FALSE, FLOATS * sizeof(GLfloat), (const void*)(3 * sizeof(GLfloat)));
    glEnableVertexAttribArray(1);
    glDrawArrays(GL_TRIANGLES, 0, b->count);
    glDisableVertexAttribArray(1);
}

// Says when a corner of the window has not the colour that the ground has there.
static const char* wrong_pixels(int w, int h) {
    const int corners[4][2] = {{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}};
    for (int i = 0; i < 4; i++) {
        unsigned char p[4] = {0};
        glReadPixels(corners[i][0], corners[i][1], 1, 1, GL_RGBA, GL_UNSIGNED_BYTE, p);
        // What kFlatFragment makes of a corner, in 255ths.
        if (abs(p[0] - 20) > 4 || abs(p[1] - 22) > 4 || abs(p[2] - 25) > 4) return "pixels";
    }
    return NULL;
}

// Says which part of the state that the app set has changed over the swap.
static const char* wrong_state(const struct scene* sc, int w, int h) {
    GLint v[4] = {0};
    glGetIntegerv(GL_VIEWPORT, v);
    if (v[0] || v[1] || v[2] != w || v[3] != h) return "viewport";
    glGetIntegerv(GL_CURRENT_PROGRAM, v);
    if ((GLuint)v[0] != sc->solid) return "program";
    glGetIntegerv(GL_ARRAY_BUFFER_BINDING, v);
    if ((GLuint)v[0] != sc->tile.buffer) return "buffer";
    glGetIntegerv(GL_FRAMEBUFFER_BINDING, v);
    if (v[0]) return "framebuffer";
    glGetVertexAttribiv(0, GL_VERTEX_ATTRIB_ARRAY_STRIDE, v);
    if (v[0] != FLOATS * (int)sizeof(GLfloat)) return "attribute";
    glGetIntegerv(GL_BLEND_SRC_RGB, v);
    if (v[0] != GL_SRC_ALPHA || glIsEnabled(GL_BLEND) || !glIsEnabled(GL_DEPTH_TEST)) return "blending or depth test";
    return glGetError() ? "with a GL error" : NULL;
}

// Draws one frame and keeps the frame time numbers.
static void frame(struct scene* sc) {
    float t = (float)(now() - sc->start);
    EGLint w = 1, h = 1;
    eglQuerySurface(sc->display, sc->surface, EGL_WIDTH, &w);
    eglQuerySurface(sc->display, sc->surface, EGL_HEIGHT, &h);
    if (w != sc->w || h != sc->h) sc->sized = 0;
    sc->w = w;
    sc->h = h;
    glViewport(0, 0, w, h);
    float wide = (float)w / (float)h;
    glClear(GL_COLOR_BUFFER_BIT | GL_DEPTH_BUFFER_BIT);
    glEnableVertexAttribArray(0);
    // What lies behind is drawn first, without depth.
    glDisable(GL_DEPTH_TEST);
    draw_flat(sc, 0, 0, 0, 1.2f, 1.2f);
    glEnable(GL_BLEND);
    float size = wide < 1 ? wide : 1;
    draw_flat(sc, 1, 0, -0.74f * size, 0.95f * size / wide, 0.17f * size);
    glDisable(GL_BLEND);
    glEnable(GL_DEPTH_TEST);
    // Swinging from side to side, seen a little from above.
    float side = -0.3f + 0.3f * sinf(t * 0.8f), down = 0.28f;
    float cs = cosf(side), ss = sinf(side), cd = cosf(down), sd = sinf(down);
    const GLfloat turn[16] = {cs, sd * ss, -cd * ss, 0, 0, cd, sd, 0, ss, -sd * cs, cd * cs, 0, 0, 0, 0, 1};
    // The tile rises once in a while, and rests in its seat in between.
    float rise = sinf(t * 1.1f);
    rise = rise > 0 ? rise * rise * (3 - 2 * rise) : 0;
    draw_block(sc, &sc->slab, turn, 0, wide, 0.90f, 0.91f, 0.93f);
    draw_block(sc, &sc->tile, turn, 1.3f * rise, wide, 0.30f, 0.64f, 1.0f);
    // Looked at soon after the window got its size, and once in a while: asking the GPU makes it finish first, which costs
    // time.
    const int look = sc->sized++ % 120 == 5;
    const char* wrong = look ? wrong_pixels(w, h) : NULL;
    eglSwapBuffers(sc->display, sc->surface);
    if (look && !wrong) wrong = wrong_state(sc, w, h);
    if (look) LOG("window %d x %d: %s%s", w, h, wrong ? "WRONG " : "as drawn", wrong ? wrong : "");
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

// A motion action's name, as the tests read it.
static const char* action_name(int32_t action) {
    switch (action) {
    case AMOTION_EVENT_ACTION_DOWN: return "down";
    case AMOTION_EVENT_ACTION_UP: return "up";
    case AMOTION_EVENT_ACTION_MOVE: return "move";
    case AMOTION_EVENT_ACTION_CANCEL: return "cancel";
    case AMOTION_EVENT_ACTION_POINTER_DOWN: return "pointer_down";
    case AMOTION_EVENT_ACTION_POINTER_UP: return "pointer_up";
    }
    return "other";
}

// Every touch, key and controller move the app gets, in a line each, so that a test sees what reached it: a touch with its
// action, the finger it is about, the window's size, each finger as id@x,y and the first finger's place on the screen. Touches are taken; the rest is left to
// Android, as an app that does not know a controller leaves it.
static int32_t on_input(struct android_app* app, AInputEvent* e) {
    if (AInputEvent_getType(e) == AINPUT_EVENT_TYPE_KEY) {
        LOG("input key %d %s", AKeyEvent_getKeyCode(e), AKeyEvent_getAction(e) == AKEY_EVENT_ACTION_DOWN ? "down" : "up");
        return 0;
    }
    if (AInputEvent_getSource(e) & AINPUT_SOURCE_CLASS_JOYSTICK) {
        LOG("input joystick x=%.2f y=%.2f z=%.2f rz=%.2f hat=%.0f,%.0f", AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_X, 0),
            AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_Y, 0), AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_Z, 0),
            AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_RZ, 0), AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_HAT_X, 0),
            AMotionEvent_getAxisValue(e, AMOTION_EVENT_AXIS_HAT_Y, 0));
        return 0;
    }
    char line[512];
    const int32_t action = AMotionEvent_getAction(e);
    int n = snprintf(line, sizeof line, "input touch %s %d %dx%d:", action_name(action & AMOTION_EVENT_ACTION_MASK),
                     (action & AMOTION_EVENT_ACTION_POINTER_INDEX_MASK) >> AMOTION_EVENT_ACTION_POINTER_INDEX_SHIFT,
                     app->window ? ANativeWindow_getWidth(app->window) : 0, app->window ? ANativeWindow_getHeight(app->window) : 0);
    for (size_t i = 0; i < AMotionEvent_getPointerCount(e) && n > 0 && n < (int)sizeof line - 64; i++) {
        n += snprintf(line + n, sizeof line - n, " %d@%.0f,%.0f", AMotionEvent_getPointerId(e, i), AMotionEvent_getX(e, i), AMotionEvent_getY(e, i));
    }
    // The first finger's place on the screen, and whether a finger went without being lifted (FLAG_CANCELED).
    if (n > 0 && n < (int)sizeof line - 64) {
        n += snprintf(line + n, sizeof line - n, " raw %.0f,%.0f%s", AMotionEvent_getRawX(e, 0), AMotionEvent_getRawY(e, 0),
                      AMotionEvent_getFlags(e) & 0x20 ? " canceled" : "");
    }
    LOG("%s", line);
    return 1;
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
    app->onInputEvent = on_input;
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
