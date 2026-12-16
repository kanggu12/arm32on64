// The 32-bit side of the picture checks (src/own_frame.h): an app draws to a window whose frames go through a buffer of
// the runtime's, at whatever scale and with whatever filters the settings of the run ask for, and must find its own
// pixels, its own state and its own answers at every turn. What it checks holds with the settings at their defaults as
// well, where its calls go to the driver.
//
// The window is an ImageReader's, so that the frame as it was handed over can be looked at too.
#define EGL_EGLEXT_PROTOTYPES 1
#include <EGL/egl.h>
#include <EGL/eglext.h>
#include <GLES3/gl3.h>
#include <GLES2/gl2ext.h>
#include <android/native_window_jni.h>
#include <jni.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

enum { W = 320, H = 240 };

static char wrong[4096];
static void check(int ok, const char* what) {
    if (!ok && strlen(wrong) + strlen(what) + 3 < sizeof wrong) strcat(strcat(wrong, what), "; ");
}

static GLuint program(const char* vertex, const char* fragment) {
    GLuint p = glCreateProgram();
    const char* text[2] = {vertex, fragment};
    for (int i = 0; i < 2; i++) {
        GLuint s = glCreateShader(i ? GL_FRAGMENT_SHADER : GL_VERTEX_SHADER);
        glShaderSource(s, 1, &text[i], NULL);
        glCompileShader(s);
        glAttachShader(p, s);
        glDeleteShader(s);
    }
    glBindAttribLocation(p, 0, "a_pos");
    glLinkProgram(p);
    GLint linked = 0;
    glGetProgramiv(p, GL_LINK_STATUS, &linked);
    return linked ? p : 0;
}

static int near(int a, int b) { return abs(a - b) <= 3; }

// Whether the framebuffer read from has that colour at a pixel.
static int at(int x, int y, int r, int g, int b) {
    unsigned char px[4] = {9, 9, 9, 9};
    glReadPixels(x, y, 1, 1, GL_RGBA, GL_UNSIGNED_BYTE, px);
    return near(px[0], r) && near(px[1], g) && near(px[2], b);
}

static void clear_to(float r, float g, float b) {
    glClearColor(r, g, b, 1);
    glClear(GL_COLOR_BUFFER_BIT | GL_DEPTH_BUFFER_BIT);
}

// The frame last handed over, its rows from the top, one int a pixel as Java has them (alpha, red, green, blue).
static JNIEnv* env;
static jclass java;
static jint shown[W * H];
static int take(int w, int h) {
    static jmethodID frame;
    if (!frame) frame = (*env)->GetStaticMethodID(env, java, "frame", "()[I");
    jintArray a = (*env)->CallStaticObjectMethod(env, java, frame);
    if (!a || (*env)->GetArrayLength(env, a) != w * h || w * h > W * H) return 0;
    (*env)->GetIntArrayRegion(env, a, 0, w * h, shown);
    (*env)->DeleteLocalRef(env, a);
    return 1;
}

// The run's brightness, contrast and saturation, in percent: the runtime changes only what the screen gets by them.
static jint colours[3];

// Whether the frame handed over has the app's colour at a pixel, changed as the run asks.
static int shows(int w, int h, int x, int y, int r, int g, int b) {
    const jint p = shown[(h - 1 - y) * w + x];
    float v[3] = {(float)r / 255, (float)g / 255, (float)b / 255};
    const float gain = (float)colours[0] / 100, contrast = (float)colours[1] / 100, saturation = (float)colours[2] / 100;
    // Brighter or darker, then away from the middle grey or towards it, then away from the grey as bright or towards it.
    for (int i = 0; i < 3; i++) v[i] = (v[i] * gain - 0.5f) * contrast + 0.5f;
    const float grey = 0.2126f * v[0] + 0.7152f * v[1] + 0.0722f * v[2];
    for (int i = 0; i < 3; i++) v[i] = 255 * fminf(1, fmaxf(0, grey + (v[i] - grey) * saturation));
    return near(p >> 16 & 255, (int)(v[0] + 0.5f)) && near(p >> 8 & 255, (int)(v[1] + 0.5f)) && near(p & 255, (int)(v[2] + 0.5f));
}

static GLuint quad, plain, half, dot;
static void set_up(void) {
    static const float corners[] = {-1, -1, 1, -1, -1, 1, 1, 1};
    glGenBuffers(1, &quad);
    glBindBuffer(GL_ARRAY_BUFFER, quad);
    glBufferData(GL_ARRAY_BUFFER, sizeof corners, corners, GL_STATIC_DRAW);
    const char* vs = "attribute vec2 a_pos;\nvoid main() { gl_Position = vec4(a_pos, 0.0, 1.0); }\n";
    plain = program(vs, "precision mediump float;\nuniform vec4 u_colour;\nvoid main() { gl_FragColor = u_colour; }\n");
    // Green left of the window's middle and below 200, red elsewhere: by the pixel's own place.
    half = program(vs, "precision mediump float;\n// gl_FragCoord is the pixel\nvoid main() {\n"
                       "  gl_FragColor = gl_FragCoord.x < 160.0 && gl_FragCoord.y < 200.0 ? vec4(0, 1, 0, 1) : vec4(1, 0, 0, 1); }\n");
    dot = program("attribute vec2 a_pos;\nvoid main() { gl_Position = vec4(a_pos * 0.0, 0.0, 1.0); gl_PointSize = 40.0; }\n",
                  "precision mediump float;\nvoid main() { gl_FragColor = vec4(0, 0, 1, 1); }\n");
}
static void use_quad(void) {
    glBindBuffer(GL_ARRAY_BUFFER, quad);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, NULL);
    glEnableVertexAttribArray(0);
}
static void fill(float r, float g, float b) {
    glUseProgram(plain);
    glUniform4f(glGetUniformLocation(plain, "u_colour"), r, g, b, 1);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
}

static int box_is(GLenum what, int x, int y, int w, int h) {
    GLint v[4] = {-9, -9, -9, -9};
    GLfloat f[4] = {-9, -9, -9, -9};
    glGetIntegerv(what, v);
    glGetFloatv(what, f);
    return v[0] == x && v[1] == y && v[2] == w && v[3] == h && f[0] == x && f[3] == h;
}
static GLint get(GLenum what) {
    GLint v = -9;
    glGetIntegerv(what, &v);
    return v;
}

// Every piece of state that drawing over the frame changes, as glGet reads it.
struct state {
    GLint program, array_buffer, vao, framebuffer, read_framebuffer, renderbuffer, viewport[4], scissor_box[4], src_rgb, dst_rgb, src_alpha, dst_alpha,
        eq_rgb, eq_alpha, active, texture[16], cube[16], sampler[16], alignment, row_length, unpack_buffer;
    GLboolean scissor, blend, depth, stencil, cull, coverage, alpha_coverage, discard, restart, feedback, paused, mask[4], depth_mask;
    GLfloat clear[4], line;
};
static void read_state(struct state* s, int es) {
    memset(s, 0, sizeof *s);
    s->program = get(GL_CURRENT_PROGRAM);
    s->array_buffer = get(GL_ARRAY_BUFFER_BINDING);
    s->framebuffer = get(GL_FRAMEBUFFER_BINDING);
    s->renderbuffer = get(GL_RENDERBUFFER_BINDING);
    glGetIntegerv(GL_VIEWPORT, s->viewport);
    glGetIntegerv(GL_SCISSOR_BOX, s->scissor_box);
    s->src_rgb = get(GL_BLEND_SRC_RGB);
    s->dst_rgb = get(GL_BLEND_DST_RGB);
    s->src_alpha = get(GL_BLEND_SRC_ALPHA);
    s->dst_alpha = get(GL_BLEND_DST_ALPHA);
    s->eq_rgb = get(GL_BLEND_EQUATION_RGB);
    s->eq_alpha = get(GL_BLEND_EQUATION_ALPHA);
    s->alignment = get(GL_UNPACK_ALIGNMENT);
    s->scissor = glIsEnabled(GL_SCISSOR_TEST);
    s->blend = glIsEnabled(GL_BLEND);
    s->depth = glIsEnabled(GL_DEPTH_TEST);
    s->stencil = glIsEnabled(GL_STENCIL_TEST);
    s->cull = glIsEnabled(GL_CULL_FACE);
    s->coverage = glIsEnabled(GL_SAMPLE_COVERAGE);
    s->alpha_coverage = glIsEnabled(GL_SAMPLE_ALPHA_TO_COVERAGE);
    glGetBooleanv(GL_COLOR_WRITEMASK, s->mask);
    glGetBooleanv(GL_DEPTH_WRITEMASK, &s->depth_mask);
    glGetFloatv(GL_COLOR_CLEAR_VALUE, s->clear);
    glGetFloatv(GL_LINE_WIDTH, &s->line);
    if (es == 3) {
        s->vao = get(GL_VERTEX_ARRAY_BINDING);
        s->read_framebuffer = get(GL_READ_FRAMEBUFFER_BINDING);
        s->row_length = get(GL_UNPACK_ROW_LENGTH);
        s->unpack_buffer = get(GL_PIXEL_UNPACK_BUFFER_BINDING);
        s->discard = glIsEnabled(GL_RASTERIZER_DISCARD);
        s->restart = glIsEnabled(GL_PRIMITIVE_RESTART_FIXED_INDEX);
        glGetBooleanv(GL_TRANSFORM_FEEDBACK_ACTIVE, &s->feedback);
        glGetBooleanv(GL_TRANSFORM_FEEDBACK_PAUSED, &s->paused);
    }
    s->active = get(GL_ACTIVE_TEXTURE);
    const int units = get(GL_MAX_COMBINED_TEXTURE_IMAGE_UNITS);
    for (int i = 0; i < 16 && i < units; i++) {
        // The last sixteen, where the runtime's own are.
        glActiveTexture(GL_TEXTURE0 + units - 1 - i);
        s->texture[i] = get(GL_TEXTURE_BINDING_2D);
        s->cube[i] = get(GL_TEXTURE_BINDING_CUBE_MAP);
        if (es == 3) s->sampler[i] = get(GL_SAMPLER_BINDING);
    }
    glActiveTexture(s->active);
}

// State of every kind, odd in every field, over a swap.
static void odd_state(EGLDisplay d, EGLSurface s, int es) {
    GLuint names[32], texture[3], fbo, cubes[3];
    glGenTextures(3, texture);
    glGenTextures(3, cubes);
    glGenFramebuffers(1, &fbo);
    const int units = get(GL_MAX_COMBINED_TEXTURE_IMAGE_UNITS);
    glBindTexture(GL_TEXTURE_2D, texture[0]);
    glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, 64, 64, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
    for (int i = 0; i < 3; i++) {
        glActiveTexture(GL_TEXTURE0 + units - 1 - i);
        glBindTexture(GL_TEXTURE_2D, texture[i]);
        glBindTexture(GL_TEXTURE_CUBE_MAP, cubes[i]);
    }
    glActiveTexture(GL_TEXTURE0 + units - 2);
    glBindFramebuffer(GL_FRAMEBUFFER, fbo);
    glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, texture[0], 0);
    glUseProgram(plain);
    use_quad();
    glViewport(3, 4, 50, 60);
    glScissor(5, 6, 7, 8);
    glEnable(GL_SCISSOR_TEST);
    glEnable(GL_DEPTH_TEST);
    glEnable(GL_STENCIL_TEST);
    glEnable(GL_CULL_FACE);
    glEnable(GL_BLEND);
    glEnable(GL_SAMPLE_COVERAGE);
    glEnable(GL_SAMPLE_ALPHA_TO_COVERAGE);
    glBlendFuncSeparate(GL_ONE, GL_ZERO, GL_DST_ALPHA, GL_ONE_MINUS_SRC_COLOR);
    glBlendEquationSeparate(GL_FUNC_SUBTRACT, GL_FUNC_REVERSE_SUBTRACT);
    glColorMask(GL_TRUE, GL_FALSE, GL_TRUE, GL_FALSE);
    glDepthMask(GL_FALSE);
    glClearColor(0.25f, 0.5f, 0.75f, 0.125f);
    glPixelStorei(GL_UNPACK_ALIGNMENT, 2);
    glLineWidth(1);
    GLuint vao = 0, sampler = 0, buffer = 0, record = 0;
    if (es == 3) {
        glGenVertexArrays(1, &vao);
        glBindVertexArray(vao);
        glGenSamplers(1, &sampler);
        glBindSampler(units - 1, sampler);
        glBindSampler(units - 3, sampler);
        glEnable(GL_RASTERIZER_DISCARD);
        glEnable(GL_PRIMITIVE_RESTART_FIXED_INDEX);
        glPixelStorei(GL_UNPACK_ROW_LENGTH, 77);
        glGenBuffers(1, &buffer);
        glBindBuffer(GL_PIXEL_UNPACK_BUFFER, buffer);
        glBindFramebuffer(GL_READ_FRAMEBUFFER, 0);
    }
    struct state want, got;
    read_state(&want, es);
    eglSwapBuffers(d, s);
    read_state(&got, es);
    check(!memcmp(&want, &got, sizeof want), "state over a swap");
    eglSwapBuffers(d, s);
    read_state(&got, es);
    check(!memcmp(&want, &got, sizeof want), "state over another swap");
    if (es == 3) {
        // Recording vertices while the frame is handed over: none of the runtime's may be among them.
        const char* what = "v_at";
        GLuint p = glCreateProgram();
        const char* text[2] = {"#version 300 es\nin vec2 a_pos;\nout vec4 v_at;\nvoid main() { v_at = vec4(a_pos, 7, 7); gl_Position = v_at; }\n",
                               "#version 300 es\nprecision mediump float;\nout vec4 c;\nvoid main() { c = vec4(1); }\n"};
        for (int i = 0; i < 2; i++) {
            GLuint x = glCreateShader(i ? GL_FRAGMENT_SHADER : GL_VERTEX_SHADER);
            glShaderSource(x, 1, &text[i], NULL);
            glCompileShader(x);
            glAttachShader(p, x);
        }
        glTransformFeedbackVaryings(p, 1, &what, GL_INTERLEAVED_ATTRIBS);
        glLinkProgram(p);
        glUseProgram(p);
        glGenBuffers(1, &record);
        glBindBufferBase(GL_TRANSFORM_FEEDBACK_BUFFER, 0, record);
        glBufferData(GL_TRANSFORM_FEEDBACK_BUFFER, 1024, NULL, GL_DYNAMIC_READ);
        use_quad();
        // With this one on, a software driver was seen to record nothing at all.
        glDisable(GL_SAMPLE_COVERAGE);
        GLuint query, wrote = 0;
        glGenQueries(1, &query);
        glBeginTransformFeedback(GL_POINTS);
        glBeginQuery(GL_TRANSFORM_FEEDBACK_PRIMITIVES_WRITTEN, query);
        glDrawArrays(GL_POINTS, 0, 2);
        read_state(&want, es);
        eglSwapBuffers(d, s);
        // The emulator's driver answers the first question after such a swap with an error, in a program of its own kind
        // too, when the recording was paused for drawing with another program: one question to spare.
        get(GL_CURRENT_PROGRAM);
        glGetError();
        read_state(&got, es);
        check(!memcmp(&want, &got, sizeof want), "state over a swap while recording");
        glDrawArrays(GL_POINTS, 0, 2);
        glEndQuery(GL_TRANSFORM_FEEDBACK_PRIMITIVES_WRITTEN);
        glEndTransformFeedback();
        glGetQueryObjectuiv(query, GL_QUERY_RESULT, &wrote);
        check(wrote == 4, "the vertices recorded over a swap");
        glDeleteQueries(1, &query);
        glDeleteProgram(p);
        glDisable(GL_RASTERIZER_DISCARD);
        glDisable(GL_PRIMITIVE_RESTART_FIXED_INDEX);
        glPixelStorei(GL_UNPACK_ROW_LENGTH, 0);
        glBindBuffer(GL_PIXEL_UNPACK_BUFFER, 0);
        glBindVertexArray(0);
        glDeleteVertexArrays(1, &vao);
        glDeleteSamplers(1, &sampler);
    }
    check(glGetError() == GL_NO_ERROR, "no GL error from the swaps");
    glDisable(GL_SCISSOR_TEST);
    glDisable(GL_DEPTH_TEST);
    glDisable(GL_STENCIL_TEST);
    glDisable(GL_CULL_FACE);
    glDisable(GL_BLEND);
    glDisable(GL_SAMPLE_COVERAGE);
    glDisable(GL_SAMPLE_ALPHA_TO_COVERAGE);
    glColorMask(GL_TRUE, GL_TRUE, GL_TRUE, GL_TRUE);
    glDepthMask(GL_TRUE);
    glBindFramebuffer(GL_FRAMEBUFFER, 0);
    glDeleteFramebuffers(1, &fbo);
    glDeleteTextures(3, texture);
    glDeleteTextures(3, cubes);
    glActiveTexture(GL_TEXTURE0);
    // Names the app counts for itself, as OpenGL ES 2 lets it, are not the runtime's.
    if (es == 2) {
        for (int i = 0; i < 32; i++) {
            names[i] = (GLuint)i + 1;
            glBindTexture(GL_TEXTURE_2D, names[i]);
            glTexImage2D(GL_TEXTURE_2D, 0, GL_RGB, 1, 1, 0, GL_RGB, GL_UNSIGNED_BYTE, NULL);
        }
        glBindTexture(GL_TEXTURE_2D, 0);
        glDeleteTextures(32, names);
    }
    use_quad();
}

// What an app draws to, reads from and asks of its window.
static void window(int es) {
    glViewport(0, 0, W, H);
    check(box_is(GL_VIEWPORT, 0, 0, W, H), "the viewport as set");
    check(get(GL_FRAMEBUFFER_BINDING) == 0, "the window's framebuffer is 0");
    check(get(GL_DEPTH_BITS) >= 16 && get(GL_RED_BITS) == 8, "the window's bits");
    check(glCheckFramebufferStatus(GL_FRAMEBUFFER) == GL_FRAMEBUFFER_COMPLETE, "the window's framebuffer is complete");
    clear_to(1, 0, 0);
    // A scissor box to the window's middle, and a viewport of its lower right quarter.
    glEnable(GL_SCISSOR_TEST);
    glScissor(0, 0, W / 2, H);
    clear_to(0, 1, 0);
    check(box_is(GL_SCISSOR_BOX, 0, 0, W / 2, H), "the scissor box as set");
    glDisable(GL_SCISSOR_TEST);
    glViewport(W / 2, 0, W / 2, H / 2);
    use_quad();
    fill(0, 0, 1);
    glViewport(0, 0, W, H);
    check(at(150, 20, 0, 255, 0) && at(150, 230, 0, 255, 0) && at(170, 130, 255, 0, 0) && at(170, 110, 0, 0, 255) && at(310, 5, 0, 0, 255),
          "pixels read where they were drawn");
    // Sixteen rows at once: each where it belongs.
    static unsigned char all[W * H * 4];
    glReadPixels(0, 0, W, H, GL_RGBA, GL_UNSIGNED_BYTE, all);
    const unsigned char *a = all + (10 * W + 10) * 4, *b = all + (230 * W + 310) * 4, *c = all + (10 * W + 310) * 4;
    check(near(a[1], 255) && near(b[0], 255) && near(c[2], 255), "the whole window read");
    // Copied to a texture, and from that texture's framebuffer read again.
    GLuint texture, fbo;
    glGenTextures(1, &texture);
    glBindTexture(GL_TEXTURE_2D, texture);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
    glCopyTexImage2D(GL_TEXTURE_2D, 0, GL_RGB, W / 2 - 20, H / 2 - 20, 40, 40, 0);
    glGenFramebuffers(1, &fbo);
    glBindFramebuffer(GL_FRAMEBUFFER, fbo);
    glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, texture, 0);
    check(get(GL_FRAMEBUFFER_BINDING) == (GLint)fbo, "the app's own framebuffer");
    if (glCheckFramebufferStatus(GL_FRAMEBUFFER) == GL_FRAMEBUFFER_COMPLETE) {
        check(at(5, 5, 0, 255, 0) && at(35, 5, 0, 0, 255) && at(35, 35, 255, 0, 0), "copied to a texture");
    }
    // The app's own framebuffer has its own pixels, whatever the window's are.
    glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, 40, 40, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
    glViewport(0, 0, 40, 40);
    clear_to(0, 0, 0);
    glViewport(20, 20, 20, 20);
    fill(1, 1, 1);
    check(at(19, 19, 0, 0, 0) && at(20, 20, 255, 255, 255) && at(39, 39, 255, 255, 255), "a framebuffer of the app's is not scaled");
    glUseProgram(half);
    glViewport(0, 0, 40, 40);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    check(at(39, 39, 0, 255, 0), "nor is a pixel's place in it");
    glBindFramebuffer(GL_FRAMEBUFFER, 0);
    check(box_is(GL_VIEWPORT, 0, 0, 40, 40), "the viewport stays over a change of framebuffer");
    glViewport(0, 0, W, H);
    // The same program in the window: its pixels are the window's.
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    check(at(155, 10, 0, 255, 0) && at(165, 10, 255, 0, 0) && at(155, 195, 0, 255, 0) && at(155, 205, 255, 0, 0), "a shader that asks for its pixel");
    // Deleting the bound framebuffer binds the window.
    glBindFramebuffer(GL_FRAMEBUFFER, fbo);
    glDeleteFramebuffers(1, &fbo);
    clear_to(1, 1, 0);
    check(get(GL_FRAMEBUFFER_BINDING) == 0 && at(300, 200, 255, 255, 0), "the window after the app's framebuffer is gone");
    glDeleteTextures(1, &texture);
    // A point is as large as the app says, in the window's pixels.
    glUseProgram(dot);
    glDrawArrays(GL_POINTS, 0, 1);
    check(at(W / 2 + 16, H / 2, 0, 0, 255) && at(W / 2, H / 2 - 16, 0, 0, 255) && at(W / 2 + 25, H / 2, 255, 255, 0), "a point's size");
    if (es == 3) {
        // Blits: the window to a framebuffer, one with samples to the window, and a window's part to another size.
        GLuint fb[2], rb[2];
        glGenFramebuffers(2, fb);
        glGenRenderbuffers(2, rb);
        for (int i = 0; i < 2; i++) {
            glBindRenderbuffer(GL_RENDERBUFFER, rb[i]);
            glRenderbufferStorageMultisample(GL_RENDERBUFFER, i ? 4 : 0, GL_RGBA8, W, H);
            glBindFramebuffer(GL_FRAMEBUFFER, fb[i]);
            glFramebufferRenderbuffer(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_RENDERBUFFER, rb[i]);
        }
        glBindFramebuffer(GL_DRAW_FRAMEBUFFER, 0);
        glBindFramebuffer(GL_READ_FRAMEBUFFER, 0);
        glEnable(GL_SCISSOR_TEST);
        glScissor(0, 0, W, H / 2);
        clear_to(0, 1, 1);
        glDisable(GL_SCISSOR_TEST);
        glBindFramebuffer(GL_DRAW_FRAMEBUFFER, fb[0]);
        check(get(GL_READ_FRAMEBUFFER_BINDING) == 0 && get(GL_DRAW_FRAMEBUFFER_BINDING) == (GLint)fb[0], "the two bindings");
        glBlitFramebuffer(0, 0, W, H, 0, 0, W, H, GL_COLOR_BUFFER_BIT, GL_NEAREST);
        glBindFramebuffer(GL_READ_FRAMEBUFFER, fb[0]);
        check(at(50, 110, 0, 255, 255) && at(50, 130, 255, 255, 0), "the window blitted to a framebuffer");
        glBindFramebuffer(GL_DRAW_FRAMEBUFFER, fb[1]);
        clear_to(1, 0, 1);
        glBindFramebuffer(GL_READ_FRAMEBUFFER, fb[1]);
        glBindFramebuffer(GL_DRAW_FRAMEBUFFER, 0);
        glBlitFramebuffer(0, 0, W / 2, H, 0, 0, W / 2, H, GL_COLOR_BUFFER_BIT, GL_NEAREST);
        glBindFramebuffer(GL_READ_FRAMEBUFFER, 0);
        // Only into a window without samples of its own: else it is an error, the app's.
        if (get(GL_SAMPLE_BUFFERS) == 0) {
            check(at(150, 130, 255, 0, 255) && at(170, 110, 0, 255, 255) && at(170, 200, 255, 255, 0), "samples blitted to the window");
        } else {
            glGetError();
        }
        GLenum part = GL_COLOR;
        GLint type = 0;
        glGetFramebufferAttachmentParameteriv(GL_DRAW_FRAMEBUFFER, GL_BACK, GL_FRAMEBUFFER_ATTACHMENT_OBJECT_TYPE, &type);
        check(type == GL_FRAMEBUFFER_DEFAULT, "what the window's framebuffer is made of");
        check(get(GL_READ_BUFFER) == GL_BACK && get(GL_DRAW_BUFFER0) == GL_BACK, "the window's buffer");
        part = GL_BACK;
        glDrawBuffers(1, &part);
        glReadBuffer(GL_BACK);
        part = GL_DEPTH;
        glInvalidateFramebuffer(GL_FRAMEBUFFER, 1, &part);
        glDeleteFramebuffers(2, fb);
        glDeleteRenderbuffers(2, rb);
    }
    check(glGetError() == GL_NO_ERROR, "no GL error in the window");
}

// A frame with a line at every place and slope, in colours that go from one to the next: the same numbers whichever way
// it goes to the window at the window's own size.
static void busy(int n) {
    static GLuint p;
    glBindFramebuffer(GL_FRAMEBUFFER, 0);
    glViewport(0, 0, W, H);
    clear_to(0.1f, 0.2f, 0.3f);
    if (n == 0) {
        p = program("attribute vec2 a_pos;\nuniform vec4 u_turn;\nvarying vec2 v_at;\nvoid main() { v_at = a_pos * 0.5 + 0.5;\n"
                    "  gl_Position = vec4(a_pos.x * u_turn.x - a_pos.y * u_turn.y + u_turn.z, a_pos.x * u_turn.y + a_pos.y * u_turn.x + u_turn.w, 0.0, 1.0); }\n",
                    "precision mediump float;\nvarying vec2 v_at;\nuniform vec4 u_tint;\nvoid main() { gl_FragColor = vec4(v_at, 1.0 - v_at.x, 1.0) * u_tint; }\n");
    }
    glUseProgram(p);
    use_quad();
    for (int i = 0; i < 40; i++) {
        const float turn = (float)i * 0.37f + (float)n;
        glUniform4f(glGetUniformLocation(p, "u_turn"), 0.02f + 0.2f * cosf(turn), 0.2f * sinf(turn), 0.8f * sinf((float)i * 1.7f), 0.8f * cosf((float)i * 2.3f));
        glUniform4f(glGetUniformLocation(p, "u_tint"), 1, (float)(i % 5) / 4, (float)(i % 3) / 2, 1);
        glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    }
}

// An engine that goes through a program's uniforms and sets each, to zero where it has no value for it: what the runtime
// added to the shader must stay as it is.
static void every_uniform(void) {
    glUseProgram(half);
    GLint count = 0;
    glGetProgramiv(half, GL_ACTIVE_UNIFORMS, &count);
    for (GLint i = 0; i < count; i++) {
        char name[64];
        GLint size = 0;
        GLenum type = 0;
        glGetActiveUniform(half, (GLuint)i, sizeof name, NULL, &size, &type, name);
        const GLint place = glGetUniformLocation(half, name);
        if (type == GL_FLOAT_VEC2) glUniform2f(place, 0, 0);
        if (type == GL_FLOAT) glUniform1f(place, 0);
    }
    clear_to(0, 0, 0);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    check(at(150, 190, 0, 255, 0) && at(170, 10, 255, 0, 0) && glGetError() == GL_NO_ERROR, "a program whose uniforms are all set to zero");
}

// The checks for an OpenGL ES 2 or 3 context, its window with `samples` a pixel. What failed, then a number for the pixels
// of a few frames as they were handed over, for a run with other settings to compare; null when the device has no such
// window.
jstring picture_run(JNIEnv* e, jclass c, jobject surface, jint es, jint samples, jintArray percents) {
    env = e;
    java = c;
    wrong[0] = 0;
    (*e)->GetIntArrayRegion(e, percents, 0, 3, colours);
    EGLDisplay d = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    eglInitialize(d, NULL, NULL);
    const EGLint attrs[] = {EGL_SURFACE_TYPE, EGL_WINDOW_BIT | EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, es == 3 ? EGL_OPENGL_ES3_BIT_KHR : EGL_OPENGL_ES2_BIT,
                            EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_ALPHA_SIZE, 8, EGL_DEPTH_SIZE, 16, EGL_STENCIL_SIZE, 8,
                            EGL_SAMPLES, samples, EGL_NONE};
    EGLConfig cfg;
    EGLint n = 0;
    if (!eglChooseConfig(d, attrs, &cfg, 1, &n) || n < 1) return NULL;
    ANativeWindow* w = ANativeWindow_fromSurface(e, surface);
    ANativeWindow_setBuffersGeometry(w, W, H, WINDOW_FORMAT_RGBA_8888);
    EGLSurface s = eglCreateWindowSurface(d, cfg, w, NULL);
    const EGLint version[] = {EGL_CONTEXT_CLIENT_VERSION, es, EGL_NONE};
    EGLContext ctx = eglCreateContext(d, cfg, EGL_NO_CONTEXT, version);
    if (!s || !ctx || !eglMakeCurrent(d, s, s, ctx)) return (*e)->NewStringUTF(e, "no window");
    EGLint width = 0, height = 0;
    eglQuerySurface(d, s, EGL_WIDTH, &width);
    eglQuerySurface(d, s, EGL_HEIGHT, &height);
    check(width == W && height == H, "the window's size");
    check(box_is(GL_VIEWPORT, 0, 0, W, H) && box_is(GL_SCISSOR_BOX, 0, 0, W, H), "the first viewport and scissor box");
    set_up();
    check(plain && half && dot, "the shaders");
    window(es);
    // What was drawn is what is shown, each part in its place.
    clear_to(1, 0, 0);
    glUseProgram(half);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    check(eglSwapBuffers(d, s), "a swap");
    check(take(W, H), "a frame handed over");
    check(shows(W, H, 10, 10, 0, 255, 0) && shows(W, H, 150, 190, 0, 255, 0) && shows(W, H, 170, 10, 255, 0, 0) && shows(W, H, 10, 210, 255, 0, 0),
          "what the screen gets");
    every_uniform();
    odd_state(d, s, es);
    take(W, H);
    // A program deleted while in use draws on, over a swap too.
    GLuint p = program("attribute vec2 a_pos;\nvoid main() { gl_Position = vec4(a_pos, 0.0, 1.0); }\n",
                       "precision mediump float;\nvoid main() { gl_FragColor = vec4(0, 1, 1, 1); }\n");
    glUseProgram(p);
    glDeleteProgram(p);
    glViewport(0, 0, W, H);
    clear_to(0, 0, 0);
    eglSwapBuffers(d, s);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    check(at(100, 100, 0, 255, 255), "a deleted program still in use");
    glUseProgram(plain);
    check(!glIsProgram(p) && glGetError() == GL_NO_ERROR, "and gone when it no longer is");
    take(W, H);
    // A number for a few busy frames.
    unsigned hash = 2166136261u;
    for (int i = 0; i < 3; i++) {
        busy(i);
        eglSwapBuffers(d, s);
        check(take(W, H), "a busy frame");
        for (int k = 0; k < W * H; k++) hash = (hash ^ (unsigned)shown[k]) * 16777619u;
    }
    // A second context that shares the first one's objects, in the same window.
    EGLContext other = eglCreateContext(d, cfg, ctx, version);
    check(other && eglMakeCurrent(d, s, s, other), "a context that shares");
    glViewport(0, 0, W / 2, H);
    clear_to(0, 0, 0);
    use_quad();
    fill(0, 1, 0);
    check(at(150, 100, 0, 255, 0) && at(170, 100, 0, 0, 0), "its drawing");
    eglSwapBuffers(d, s);
    check(take(W, H) && shows(W, H, 150, 100, 0, 255, 0) && shows(W, H, 170, 100, 0, 0, 0), "its frame");
    // A pbuffer for a while, and the window again: what was set for each is in place.
    const EGLint small[] = {EGL_WIDTH, 64, EGL_HEIGHT, 64, EGL_NONE};
    EGLSurface pb = eglCreatePbufferSurface(d, cfg, small);
    check(eglMakeCurrent(d, pb, pb, other), "a pbuffer");
    glViewport(0, 0, 32, 64);
    clear_to(0, 0, 0);
    fill(1, 0, 0);
    check(at(31, 60, 255, 0, 0) && at(33, 60, 0, 0, 0), "drawing to it");
    eglMakeCurrent(d, s, s, other);
    check(box_is(GL_VIEWPORT, 0, 0, 32, 64), "the viewport back in the window");
    clear_to(0, 0, 0);
    fill(1, 0, 0);
    check(at(30, 60, 255, 0, 0) && at(34, 60, 0, 0, 0) && at(30, 66, 0, 0, 0), "drawing in it again");
    // The first context lost its window meanwhile, as on a pause: a new surface for the same window.
    eglMakeCurrent(d, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    eglDestroyContext(d, other);
    eglDestroySurface(d, pb);
    eglDestroySurface(d, s);
    s = eglCreateWindowSurface(d, cfg, w, NULL);
    check(s && eglMakeCurrent(d, s, s, ctx), "a new surface");
    glViewport(0, 0, W, H / 2);
    clear_to(0, 0, 0);
    use_quad();
    fill(0, 0, 1);
    eglSwapBuffers(d, s);
    check(take(W, H) && shows(W, H, 10, 110, 0, 0, 255) && shows(W, H, 10, 130, 0, 0, 0), "a frame in it");
    // The window turned: another size from the next frame on.
    ANativeWindow_setBuffersGeometry(w, H, W, WINDOW_FORMAT_RGBA_8888);
    for (int i = 0; i < 2; i++) {
        clear_to(0, 0, 0);
        eglSwapBuffers(d, s);
        take(H, W);
    }
    eglQuerySurface(d, s, EGL_WIDTH, &width);
    eglQuerySurface(d, s, EGL_HEIGHT, &height);
    check(width == H && height == W, "the turned window's size");
    glViewport(0, 0, H / 2, W);
    clear_to(1, 1, 1);
    fill(0, 0, 1);
    check(at(110, 300, 0, 0, 255) && at(130, 300, 255, 255, 255), "drawing in it turned");
    eglSwapBuffers(d, s);
    check(take(H, W) && shows(H, W, 110, 300, 0, 0, 255) && shows(H, W, 130, 10, 255, 255, 255), "a frame in it turned");
    check(glGetError() == GL_NO_ERROR, "no GL error at the end");
    eglMakeCurrent(d, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    eglDestroyContext(d, ctx);
    eglDestroySurface(d, s);
    ANativeWindow_release(w);
    static char out[sizeof wrong + 32];
    snprintf(out, sizeof out, "%s|%08x", wrong, hash);
    return (*e)->NewStringUTF(e, out);
}
