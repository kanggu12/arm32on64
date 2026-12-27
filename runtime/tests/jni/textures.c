// The 32-bit side of the compressed texture checks (src/gl_textures.h): textures of PVRTC, ATC and S3TC uploaded as old
// apps upload them, drawn with each texel over 8 x 8 pixels, and read back. In a context of each OpenGL ES version on a
// pbuffer, and of versions 2 and 3 in a window, whose frames a picture setting may send through a buffer of the
// runtime's. The pixels expected are those the formats' descriptions give, worked out by hand as in
// tests/host/texture_decode_test.cpp: the same whether the GPU decodes a format or the runtime does.
#define EGL_EGLEXT_PROTOTYPES 1
#include <EGL/egl.h>
#include <EGL/eglext.h>
#include <GLES3/gl3.h>
#include <GLES2/gl2ext.h>
#include <android/native_window_jni.h>
#include <jni.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// What OpenGL ES 1 has beside the functions it shares with OpenGL ES 2 and 3, whose header cannot be included with theirs.
GL_APICALL void GL_APIENTRY glEnableClientState(GLenum array);
GL_APICALL void GL_APIENTRY glVertexPointer(GLint size, GLenum type, GLsizei stride, const void* pointer);
GL_APICALL void GL_APIENTRY glTexCoordPointer(GLint size, GLenum type, GLsizei stride, const void* pointer);
GL_APICALL void GL_APIENTRY glTexEnvi(GLenum target, GLenum pname, GLint param);
enum { kVertexArray = 0x8074, kTexCoordArray = 0x8078, kTextureEnv = 0x2300, kTextureEnvMode = 0x2200 };

// The pbuffer's size, and the window's.
enum { PW = 128, PH = 64, W = 320, H = 240 };
// Each texel is drawn over this many pixels across and down.
enum { kCell = 8 };

static char wrong[4096];
static void check(int ok, const char* what) {
    if (!ok && strlen(wrong) + strlen(what) + 3 < sizeof wrong) strcat(strcat(wrong, what), "; ");
}

// What a pixel may differ by: nothing on a pbuffer; in a window, what a frame of another size, scaled back, may change.
static int slack;
// A number for every pixel read on a pbuffer, which the run with every format decoded must match.
static unsigned hash;
// The formats this context's GPU takes, their names between commas. A GPU rounds the colors between a block's two as it
// likes (the format leaves it open, and Adreno's are 1 off the runtime's here and there), so a texel of such a format may be
// kRounding off; `rounded` says that one was, and the number above is then of no use to the other run.
static char takes[512];
enum { kRounding = 2 };
static int rounded;

// A texel: red, green, blue, alpha.
struct px {
    int r, g, b, a;
};

// Little-endian numbers into a block.
static void put16(unsigned char* b, unsigned v) {
    b[0] = (unsigned char)v;
    b[1] = (unsigned char)(v >> 8);
}
static void put32(unsigned char* b, unsigned v) {
    for (int i = 0; i < 4; i++) b[i] = (unsigned char)(v >> (8 * i));
}

// An S3TC or ATC color block: two colors, and pixel i's 2-bit code i % 4 (each row has codes 0, 1, 2, 3 from the left).
static void ramp_block(unsigned char* b, unsigned c0, unsigned c1) {
    put16(b, c0);
    put16(b + 2, c1);
    put32(b + 4, 0xe4e4e4e4u);
}
// One color all over: the first, code 0 everywhere.
static void solid_block(unsigned char* b, unsigned c0) {
    put16(b, c0);
    put16(b + 2, 0);
    put32(b + 4, 0);
}
// Explicit alpha, pixel i having i (i x 17 in 8 bits).
static void explicit_alpha(unsigned char* b) {
    put32(b, 0x76543210u);
    put32(b + 4, 0xfedcba98u);
}
// Interpolated alpha between a0 and a1, pixel i having code i % 8.
static void interpolated_alpha(unsigned char* b, unsigned a0, unsigned a1) {
    b[0] = (unsigned char)a0;
    b[1] = (unsigned char)a1;
    unsigned long long codes = 0;
    for (int i = 0; i < 16; i++) codes |= (unsigned long long)(i % 8) << (3 * i);
    for (int i = 0; i < 6; i++) b[2 + i] = (unsigned char)(codes >> (8 * i));
}
// PVRTC words all alike: the codes, then the colors (A in the lower half, its bit 0 the modulation flag; B in the upper).
static void words(unsigned char* d, int count, unsigned codes, unsigned colors) {
    for (int i = 0; i < count; i++) {
        put32(d + 8 * i, codes);
        put32(d + 8 * i + 4, colors);
    }
}
enum { kRedA = 0x8000 | 31 << 10, kGreenA = 0x8000 | 31 << 5 };
#define kBlueB (0x80000000u | 31u << 16)
#define kGreenB (0x80000000u | 31u << 21)

// The pixels each format gives for the blocks above: the color by column, alpha by place in the block.
static const struct px kRampRedBlue[4] = {{255, 0, 0, 255}, {0, 0, 255, 255}, {170, 0, 85, 255}, {85, 0, 170, 255}};
static const struct px kThreeBlueRed[4] = {{0, 0, 255, 255}, {255, 0, 0, 255}, {128, 0, 128, 255}, {0, 0, 0, 0}};
static const struct px kFourBlueRed[4] = {{0, 0, 255, 255}, {255, 0, 0, 255}, {85, 0, 170, 255}, {170, 0, 85, 255}};
static const struct px kAtcRedBlue[4] = {{255, 0, 0, 255}, {159, 0, 95, 255}, {95, 0, 159, 255}, {0, 0, 255, 255}};
static const struct px kAtcGray[4] = {{0, 0, 0, 255}, {69, 69, 69, 255}, {132, 132, 132, 255}, {255, 255, 255, 255}};
static const struct px kPunch[4] = {{255, 0, 0, 255}, {127, 0, 127, 255}, {127, 0, 127, 0}, {0, 0, 255, 255}};
static const int kEight[8] = {255, 0, 219, 182, 146, 109, 73, 36};
static const int kSix[8] = {0, 255, 51, 102, 153, 204, 0, 255};

// What texel (x, y) of each test image is: by its number below (11: ATC's other encoding, gray).
static struct px expected(int which, int x, int y) {
    const int i = (y % 4) * 4 + x % 4;
    struct px p;
    switch (which) {
        case 0: return kRampRedBlue[x % 4];
        case 1: return kThreeBlueRed[x % 4];
        case 2: p = kFourBlueRed[x % 4]; p.a = i * 17; return p;
        case 3: p = kFourBlueRed[x % 4]; p.a = kEight[i % 8]; return p;
        case 4: return kAtcRedBlue[x % 4];
        case 5: p = kAtcRedBlue[x % 4]; p.a = i * 17; return p;
        case 6: p = kAtcRedBlue[x % 4]; p.a = kSix[i % 8]; return p;
        case 7: return kAtcRedBlue[x % 4];
        case 8: return kPunch[x % 4];
        case 9: return x % 2 ? (struct px){0, 0, 255, 255} : (struct px){255, 0, 0, 255};
        case 11: return kAtcGray[x % 4];
        default:
            // From neighbors where x + y is odd: half of each. Else image B on even rows and A on odd ones.
            if ((x + y) % 2) return (struct px){127, 0, 127, 255};
            return y % 2 ? (struct px){255, 0, 0, 255} : (struct px){0, 0, 255, 255};
    }
}

// The test images: format, size and bytes, made by make_images.
struct image {
    GLenum format;
    int w, h, size;
    const char* name;
    unsigned char data[64];
};
static struct image images[11];

static void make_images(void) {
    const struct {
        GLenum format;
        int w;
        const char* name;
    } kinds[11] = {
        {GL_COMPRESSED_RGB_S3TC_DXT1_EXT, 8, "DXT1 RGB"}, {GL_COMPRESSED_RGBA_S3TC_DXT1_EXT, 8, "DXT1 RGBA"},
        {GL_COMPRESSED_RGBA_S3TC_DXT3_EXT, 8, "DXT3"}, {GL_COMPRESSED_RGBA_S3TC_DXT5_EXT, 8, "DXT5"},
        {GL_ATC_RGB_AMD, 8, "ATC RGB"}, {GL_ATC_RGBA_EXPLICIT_ALPHA_AMD, 8, "ATC RGBA with explicit alpha"},
        {GL_ATC_RGBA_INTERPOLATED_ALPHA_AMD, 8, "ATC RGBA with interpolated alpha"},
        {GL_COMPRESSED_RGB_PVRTC_4BPPV1_IMG, 8, "PVRTC 4bpp RGB"}, {GL_COMPRESSED_RGBA_PVRTC_4BPPV1_IMG, 8, "PVRTC 4bpp RGBA"},
        {GL_COMPRESSED_RGB_PVRTC_2BPPV1_IMG, 16, "PVRTC 2bpp RGB"}, {GL_COMPRESSED_RGBA_PVRTC_2BPPV1_IMG, 16, "PVRTC 2bpp RGBA"},
    };
    for (int k = 0; k < 11; k++) {
        struct image* m = &images[k];
        m->format = kinds[k].format;
        m->w = kinds[k].w;
        m->h = 8;
        m->name = kinds[k].name;
        // Four blocks of 4 x 4, or four PVRTC words: the same one each time.
        const int block = k == 0 || k == 1 || k == 4 || k >= 7 ? 8 : 16;
        m->size = 4 * block;
        for (int b = 0; b < 4; b++) {
            unsigned char* at = m->data + b * block;
            switch (k) {
                case 0: ramp_block(at, 0xf800, 0x001f); break;
                case 1: ramp_block(at, 0x001f, 0xf800); break;
                case 2: explicit_alpha(at); ramp_block(at + 8, 0x001f, 0xf800); break;
                case 3: interpolated_alpha(at, 255, 0); ramp_block(at + 8, 0x001f, 0xf800); break;
                case 4: ramp_block(at, 0x7c00, 0x001f); break;
                case 5: explicit_alpha(at); ramp_block(at + 8, 0x7c00, 0x001f); break;
                case 6: interpolated_alpha(at, 0, 255); ramp_block(at + 8, 0x7c00, 0x001f); break;
                case 7: words(at, 1, 0xe4e4e4e4u, kBlueB | kRedA); break;
                case 8: words(at, 1, 0xe4e4e4e4u, kBlueB | kRedA | 1); break;
                case 9: words(at, 1, 0xaaaaaaaau, kBlueB | kRedA); break;
                default: words(at, 1, 0x00ff00feu, kBlueB | kRedA | 1); break;
            }
        }
    }
}

// ---- drawing

static int es_version;
static GLuint flat, layered;
static GLint flat_alpha, layered_alpha;
static const GLfloat kQuad[] = {-1, -1, 1, -1, -1, 1, 1, 1};
static const GLfloat kCorners[] = {0, 0, 1, 0, 0, 1, 1, 1};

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

// The texture bound, over the viewport: its colors (alpha ignored), or its alpha as gray, which any framebuffer keeps.
// From layer 1 of a 2D array texture where `layer` is set.
static void draw(int alpha, int layer) {
    glDisable(GL_BLEND);
    glDisable(GL_DITHER);
    if (es_version == 1) {
        glEnable(GL_TEXTURE_2D);
        glEnableClientState(kVertexArray);
        glEnableClientState(kTexCoordArray);
        glVertexPointer(2, GL_FLOAT, 0, kQuad);
        glTexCoordPointer(2, GL_FLOAT, 0, kCorners);
        glTexEnvi(kTextureEnv, kTextureEnvMode, GL_REPLACE);
        if (alpha) {
            // The texture's alpha as gray: white, times the alpha drawn over it (the fixed-function pipeline's way, which
            // every OpenGL ES 1 has).
            glClearColor(1, 1, 1, 1);
            glClear(GL_COLOR_BUFFER_BIT);
            glEnable(GL_BLEND);
            glBlendFunc(GL_ZERO, GL_SRC_ALPHA);
        }
        glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
        glDisable(GL_BLEND);
        return;
    }
    glUseProgram(layer ? layered : flat);
    glUniform1f(layer ? layered_alpha : flat_alpha, alpha ? 1.0f : 0.0f);
    glBindBuffer(GL_ARRAY_BUFFER, 0);
    glEnableVertexAttribArray(0);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, kQuad);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
}

// Nearest texels, no mipmaps unless asked, and edges clamped (OpenGL ES 2 samples a texture of another size than a power
// of two only so).
static void sampling(GLenum target, GLenum min) {
    glTexParameteri(target, GL_TEXTURE_MIN_FILTER, min);
    glTexParameteri(target, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
    glTexParameteri(target, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
    glTexParameteri(target, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
}

static int near(int a, int b, int by) { return abs(a - b) <= by; }

// Whether the GPU takes the format whose name `name` begins with.
static int gpu_takes(const char* name) {
    char list[sizeof takes];
    snprintf(list, sizeof list, "%s", takes);
    for (char* f = strtok(list, ","); f; f = strtok(NULL, ",")) {
        if (!strncmp(name, f, strlen(f))) return 1;
    }
    return 0;
}

// Draws the texture bound, w x h texels, and compares each texel's middle pixel with what `want` says: colors, then
// alpha. False on the first that differs, which is told.
static int texels_are(const char* name, int w, int h, int layer, struct px (*want)(int which, int x, int y), int which) {
    static unsigned char seen[PW * PH * 4];
    const int most = !slack && gpu_takes(name) ? kRounding : slack;
    glViewport(0, 0, w * kCell, h * kCell);
    for (int pass = 0; pass < 2; pass++) {
        glClearColor(0.2f, 0.2f, 0.2f, 1);
        glClear(GL_COLOR_BUFFER_BIT);
        draw(pass, layer);
        glReadPixels(0, 0, w * kCell, h * kCell, GL_RGBA, GL_UNSIGNED_BYTE, seen);
        for (int y = 0; y < h; y++) {
            for (int x = 0; x < w; x++) {
                const unsigned char* p = seen + ((y * kCell + kCell / 2) * w * kCell + x * kCell + kCell / 2) * 4;
                const struct px e = want(which, x, y);
                const int r = pass ? e.a : e.r, g = pass ? e.a : e.g, b = pass ? e.a : e.b;
                const int ok = near(p[0], r, most) && near(p[1], g, most) && near(p[2], b, most);
                if (ok && !(near(p[0], r, slack) && near(p[1], g, slack) && near(p[2], b, slack))) rounded = 1;
                if (!slack) hash = (hash ^ (unsigned)(p[0] | p[1] << 8 | p[2] << 16)) * 16777619u;
                if (!ok) {
                    char what[160];
                    snprintf(what, sizeof what, "%s: texel (%d, %d) %s %d %d %d, not %d %d %d", name, x, y, pass ? "alpha" : "color", p[0], p[1],
                             p[2], pass ? e.a : e.r, pass ? e.a : e.g, pass ? e.a : e.b);
                    check(0, what);
                    return 0;
                }
            }
        }
    }
    return 1;
}

// For an image made of the test images' blocks and others: what replaced or added ones have, by quarter.
static struct px quarters[4];
static int quarter_of(int x, int y) { return (y >= 4) * 2 + (x >= 4); }
static struct px by_quarter(int which, int x, int y) {
    // A quarter not set has the test image's texel.
    const struct px q = quarters[quarter_of(x, y)];
    return q.a >= 0 ? q : expected(which, x, y);
}
static void no_quarters(void) {
    for (int i = 0; i < 4; i++) quarters[i] = (struct px){0, 0, 0, -1};
}

// Whether the next GL error is `error`, and then none.
static int error_is(GLenum error) {
    const GLenum first = glGetError();
    return first == error && glGetError() == GL_NO_ERROR;
}

// ---- the checks

static void each_format(void) {
    for (int k = 0; k < 11; k++) {
        const struct image* m = &images[k];
        GLuint t;
        glGenTextures(1, &t);
        glBindTexture(GL_TEXTURE_2D, t);
        sampling(GL_TEXTURE_2D, GL_NEAREST);
        glCompressedTexImage2D(GL_TEXTURE_2D, 0, m->format, m->w, m->h, 0, m->size, m->data);
        char what[96];
        snprintf(what, sizeof what, "%s uploaded", m->name);
        check(glGetError() == GL_NO_ERROR, what);
        texels_are(m->name, m->w, m->h, 0, expected, k);
        glDeleteTextures(1, &t);
    }
}

static void s3tc_parts(void) {
    GLuint t;
    glGenTextures(1, &t);
    glBindTexture(GL_TEXTURE_2D, t);
    sampling(GL_TEXTURE_2D, GL_NEAREST);
    // A block of the image replaced: the top right one, green.
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[0].format, 8, 8, 0, images[0].size, images[0].data);
    unsigned char green[8];
    solid_block(green, 0x07e0);
    glCompressedTexSubImage2D(GL_TEXTURE_2D, 0, 4, 4, 4, 4, images[0].format, 8, green);
    check(glGetError() == GL_NO_ERROR, "DXT1 RGB: a block replaced");
    no_quarters();
    quarters[3] = (struct px){0, 255, 0, 255};
    texels_are("DXT1 RGB with a block replaced", 8, 8, 0, by_quarter, 0);
    // 6 x 6: blocks cut at the right and the top, each of its own color. OpenGL ES 1 has only powers of two. In a texture of
    // its own: Adreno refuses to make an 8 x 8 one into it, also when the phone's own code asks.
    if (es_version >= 2) {
        glDeleteTextures(1, &t);
        glGenTextures(1, &t);
        glBindTexture(GL_TEXTURE_2D, t);
        sampling(GL_TEXTURE_2D, GL_NEAREST);
        unsigned char d[32];
        ramp_block(d, 0xf800, 0x001f);
        solid_block(d + 8, 0x07e0);
        solid_block(d + 16, 0xffff);
        solid_block(d + 24, 0x001f);
        glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[0].format, 6, 6, 0, 32, d);
        check(glGetError() == GL_NO_ERROR, "DXT1 RGB of 6 x 6 uploaded");
        no_quarters();
        quarters[1] = (struct px){0, 255, 0, 255};
        quarters[2] = (struct px){255, 255, 255, 255};
        quarters[3] = (struct px){0, 0, 255, 255};
        texels_are("DXT1 RGB of 6 x 6", 6, 6, 0, by_quarter, 0);
    }
    glDeleteTextures(1, &t);
}

// A PVRTC texture with all its levels, the first of the test image and the others green: drawn at half its size, it
// shows the second.
static void pvrtc_levels(void) {
    GLuint t;
    glGenTextures(1, &t);
    glBindTexture(GL_TEXTURE_2D, t);
    sampling(GL_TEXTURE_2D, GL_NEAREST_MIPMAP_NEAREST);
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[7].format, 8, 8, 0, 32, images[7].data);
    unsigned char g[32];
    words(g, 4, 0, kGreenB | kGreenA);
    // The smallest levels take as many bytes as 8 x 8 does.
    for (int level = 1, size = 4; size >= 1; level++, size /= 2) glCompressedTexImage2D(GL_TEXTURE_2D, level, images[7].format, size, size, 0, 32, g);
    check(glGetError() == GL_NO_ERROR, "PVRTC 4bpp RGB levels uploaded");
    unsigned char seen[4 * 4 * 4];
    glViewport(0, 0, 4, 4);
    glClear(GL_COLOR_BUFFER_BIT);
    draw(0, 0);
    glReadPixels(0, 0, 4, 4, GL_RGBA, GL_UNSIGNED_BYTE, seen);
    int all = 1;
    for (int i = 0; i < 16; i++) all &= near(seen[i * 4], 0, slack) && near(seen[i * 4 + 1], 255, slack) && near(seen[i * 4 + 2], 0, slack);
    check(all, "PVRTC 4bpp RGB: the second level at half the size");
    glDeleteTextures(1, &t);
}

// Calls a driver with these formats refuses, and the errors it gives.
static void refused(void) {
    GLuint t;
    glGenTextures(1, &t);
    glBindTexture(GL_TEXTURE_2D, t);
    sampling(GL_TEXTURE_2D, GL_NEAREST);
    while (glGetError() != GL_NO_ERROR) {}
    // Bytes that do not make the size: a value, before a byte is read.
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[0].format, 8, 8, 0, 31, images[0].data);
    check(error_is(GL_INVALID_VALUE), "DXT1 with a byte too few");
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[4].format, 8, 8, 0, 33, images[4].data);
    check(error_is(GL_INVALID_VALUE), "ATC with a byte too many");
    // PVRTC's powers of two.
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[7].format, 12, 8, 0, 48, images[7].data);
    check(error_is(GL_INVALID_VALUE), "PVRTC of 12 x 8");
    // A sub-image off the blocks, and one of PVRTC smaller than its level.
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[3].format, 8, 8, 0, images[3].size, images[3].data);
    glCompressedTexSubImage2D(GL_TEXTURE_2D, 0, 2, 0, 4, 4, images[3].format, 16, images[3].data);
    check(error_is(GL_INVALID_OPERATION), "DXT5 at x 2");
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[8].format, 8, 8, 0, 32, images[8].data);
    glCompressedTexSubImage2D(GL_TEXTURE_2D, 0, 4, 0, 4, 4, images[8].format, 32, images[8].data);
    check(error_is(GL_INVALID_OPERATION), "PVRTC at x 4");
    // And the texture is as it was.
    texels_are("PVRTC 4bpp RGBA after a refused sub-image", 8, 8, 0, expected, 8);
    glDeleteTextures(1, &t);
}

// OpenGL ES 3: an upload from an unpack buffer with the app's unpack state, which the runtime's own upload must not use
// and must leave as it was; levels set aside with glTexStorage2D and filled by sub-images; a 2D array.
static void es3(void) {
    GLuint t, buffer;
    glGenTextures(1, &t);
    glBindTexture(GL_TEXTURE_2D, t);
    sampling(GL_TEXTURE_2D, GL_NEAREST);
    unsigned char bytes[48];
    memset(bytes, 0x5a, 16);
    memcpy(bytes + 16, images[1].data, 32);
    glGenBuffers(1, &buffer);
    glBindBuffer(GL_PIXEL_UNPACK_BUFFER, buffer);
    glBufferData(GL_PIXEL_UNPACK_BUFFER, sizeof bytes, bytes, GL_STATIC_DRAW);
    glPixelStorei(GL_UNPACK_ALIGNMENT, 8);
    glPixelStorei(GL_UNPACK_ROW_LENGTH, 3);
    glPixelStorei(GL_UNPACK_SKIP_ROWS, 1);
    glPixelStorei(GL_UNPACK_SKIP_PIXELS, 1);
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[1].format, 8, 8, 0, 32, (const void*)16);
    check(glGetError() == GL_NO_ERROR, "DXT1 RGBA from an unpack buffer");
    // The bytes past the buffer's end: an operation.
    glCompressedTexImage2D(GL_TEXTURE_2D, 0, images[1].format, 8, 8, 0, 32, (const void*)17);
    check(error_is(GL_INVALID_OPERATION), "DXT1 RGBA from past the buffer's end");
    GLint v[5] = {0};
    glGetIntegerv(GL_UNPACK_ALIGNMENT, &v[0]);
    glGetIntegerv(GL_UNPACK_ROW_LENGTH, &v[1]);
    glGetIntegerv(GL_UNPACK_SKIP_ROWS, &v[2]);
    glGetIntegerv(GL_UNPACK_SKIP_PIXELS, &v[3]);
    glGetIntegerv(GL_PIXEL_UNPACK_BUFFER_BINDING, &v[4]);
    check(v[0] == 8 && v[1] == 3 && v[2] == 1 && v[3] == 1 && v[4] == (GLint)buffer, "the app's unpack state after it");
    glPixelStorei(GL_UNPACK_ALIGNMENT, 4);
    glPixelStorei(GL_UNPACK_ROW_LENGTH, 0);
    glPixelStorei(GL_UNPACK_SKIP_ROWS, 0);
    glPixelStorei(GL_UNPACK_SKIP_PIXELS, 0);
    glBindBuffer(GL_PIXEL_UNPACK_BUFFER, 0);
    glDeleteBuffers(1, &buffer);
    texels_are("DXT1 RGBA from an unpack buffer", 8, 8, 0, expected, 1);
    glDeleteTextures(1, &t);
    // Set aside, then filled: a whole PVRTC level, and DXT5 a block at a time.
    for (int k = 8; k >= 3; k -= 5) {
        const struct image* m = &images[k];
        glGenTextures(1, &t);
        glBindTexture(GL_TEXTURE_2D, t);
        sampling(GL_TEXTURE_2D, GL_NEAREST);
        glTexStorage2D(GL_TEXTURE_2D, 1, m->format, 8, 8);
        GLint fixed = 0;
        glGetTexParameteriv(GL_TEXTURE_2D, GL_TEXTURE_IMMUTABLE_FORMAT, &fixed);
        if (k == 8) {
            glCompressedTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, 8, 8, m->format, m->size, m->data);
        } else {
            for (int b = 0; b < 4; b++) glCompressedTexSubImage2D(GL_TEXTURE_2D, 0, b % 2 * 4, b / 2 * 4, 4, 4, m->format, 16, m->data + 16 * b);
        }
        char what[96];
        snprintf(what, sizeof what, "%s set aside and filled", m->name);
        check(fixed == GL_TRUE && glGetError() == GL_NO_ERROR, what);
        texels_are(what, 8, 8, 0, expected, k);
        glDeleteTextures(1, &t);
    }
    // Two layers of ATC: the test image, and gray in the other encoding. The second one drawn.
    unsigned char layers[64];
    memcpy(layers, images[4].data, 32);
    for (int b = 0; b < 4; b++) ramp_block(layers + 32 + 8 * b, 0x8000 | 16 << 10 | 16 << 5 | 16, 0xffff);
    glGenTextures(1, &t);
    glBindTexture(GL_TEXTURE_2D_ARRAY, t);
    sampling(GL_TEXTURE_2D_ARRAY, GL_NEAREST);
    glCompressedTexImage3D(GL_TEXTURE_2D_ARRAY, 0, images[4].format, 8, 8, 2, 0, 64, layers);
    check(glGetError() == GL_NO_ERROR, "ATC RGB in a 2D array");
    texels_are("ATC RGB, the second layer", 8, 8, 1, expected, 11);
    glBindTexture(GL_TEXTURE_2D_ARRAY, 0);
    glDeleteTextures(1, &t);
}

// The formats the GPU takes, by the names the runtime logs them by, as it finds them: listed among its compressed
// formats, or named by its extensions.
static void what_it_takes(char* out, size_t room) {
    int takes[11] = {0};
    GLint count = 0;
    glGetIntegerv(GL_NUM_COMPRESSED_TEXTURE_FORMATS, &count);
    GLint* listed = calloc(count > 0 ? (size_t)count : 1, sizeof *listed);
    if (count > 0) glGetIntegerv(GL_COMPRESSED_TEXTURE_FORMATS, listed);
    for (int i = 0; i < count; i++) {
        for (int k = 0; k < 11; k++) takes[k] |= (GLenum)listed[i] == images[k].format;
    }
    free(listed);
    // The whole word only: one name may start another.
    const char* ext = (const char*)glGetString(GL_EXTENSIONS);
    const char* names[8] = {"GL_IMG_texture_compression_pvrtc", "GL_AMD_compressed_ATC_texture", "GL_ATI_texture_compression_atitc",
                            "GL_EXT_texture_compression_s3tc", "GL_NV_texture_compression_s3tc", "GL_EXT_texture_compression_dxt1",
                            "GL_ANGLE_texture_compression_dxt3", "GL_ANGLE_texture_compression_dxt5"};
    // Which test images each one covers, by their numbers' bits.
    const int covers[8] = {0x780, 0x70, 0x70, 0xf, 0xf, 0x3, 0x4, 0x8};
    for (int n = 0; n < 8; n++) {
        const size_t length = strlen(names[n]);
        for (const char* at = ext; at && (at = strstr(at, names[n])); at += length) {
            if ((at == ext || at[-1] == ' ') && (at[length] == ' ' || !at[length])) {
                for (int k = 0; k < 11; k++) takes[k] |= covers[n] >> k & 1;
            }
        }
    }
    out[0] = 0;
    for (int k = 0; k < 11; k++) {
        if (takes[k] && strlen(out) + strlen(images[k].name) + 2 < room) strcat(strcat(out, images[k].name), ",");
    }
}

// In a window: frames as a game draws them at its start, each with a texture of another format uploaded (decoded or not),
// one refused for its size, a draw and a swap. A picture setting or the HUD draws at each swap, and glcheck compares the
// runtime's copy of the app's GL state with the driver's there, so that this is what proves the uploads leave that copy
// right. Every frame must reach the window's reader, and each refusal give the driver's error.
static void frames(JNIEnv* e, jclass c, EGLDisplay d, EGLSurface s) {
    enum { kFrames = 120 };
    // Arm32JniTest.frame takes each frame from the reader, whose queue of three would otherwise hold the next swap up.
    jmethodID frame = (*e)->GetStaticMethodID(e, c, "frame", "()[I");
    check(frame != NULL, "the reader of the window's frames");
    if (!frame) return;
    GLuint t;
    glGenTextures(1, &t);
    glBindTexture(GL_TEXTURE_2D, t);
    sampling(GL_TEXTURE_2D, GL_NEAREST);
    glViewport(0, 0, W, H);
    int shown = 0, errors = 0;
    for (int f = 0; f < kFrames; f++) {
        // Each format in turn: the decoded ones and, on a GPU that takes some, those passed through.
        const struct image* m = &images[f % 11];
        glCompressedTexImage2D(GL_TEXTURE_2D, 0, m->format, m->w, m->h, 0, m->size, m->data);
        if (glGetError() != GL_NO_ERROR) errors++;
        // A byte short: refused before a byte is read, with the driver's error for a wrong size.
        glCompressedTexImage2D(GL_TEXTURE_2D, 0, m->format, m->w, m->h, 0, m->size - 1, m->data);
        if (glGetError() != GL_INVALID_VALUE) errors++;
        glClearColor(0.2f, 0.2f, 0.2f, 1);
        glClear(GL_COLOR_BUFFER_BIT);
        draw(0, 0);
        eglSwapBuffers(d, s);
        jobject a = (*e)->CallStaticObjectMethod(e, c, frame);
        if (a) {
            shown++;
            (*e)->DeleteLocalRef(e, a);
        }
    }
    glDeleteTextures(1, &t);
    char what[120];
    snprintf(what, sizeof what, "%d frames with uploads, each shown (%d were), and each refusal the driver's error (%d were not)", kFrames,
             shown, errors);
    check(shown == kFrames && errors == 0, what);
}

// Every check in a context of OpenGL ES `es`, on a pbuffer or in the window of `surface`. What went wrong (empty when
// nothing did), the number for the pixels (or "rounded") and the formats the GPU takes, between bars; null without such a
// context.
jstring textures_run(JNIEnv* e, jclass c, jobject surface, jint es) {
    wrong[0] = 0;
    hash = 2166136261u;
    es_version = es;
    slack = surface ? 3 : 0;
    rounded = 0;
    EGLDisplay d = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    eglInitialize(d, NULL, NULL);
    const EGLint type = es == 1 ? EGL_OPENGL_ES_BIT : es == 2 ? EGL_OPENGL_ES2_BIT : EGL_OPENGL_ES3_BIT_KHR;
    const EGLint attrs[] = {EGL_SURFACE_TYPE, surface ? EGL_WINDOW_BIT : EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, type, EGL_RED_SIZE, 8,
                            EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_ALPHA_SIZE, 8, EGL_NONE};
    EGLConfig cfg;
    EGLint n = 0;
    if (!eglChooseConfig(d, attrs, &cfg, 1, &n) || n < 1) return NULL;
    ANativeWindow* w = NULL;
    EGLSurface s;
    if (surface) {
        w = ANativeWindow_fromSurface(e, surface);
        ANativeWindow_setBuffersGeometry(w, W, H, WINDOW_FORMAT_RGBA_8888);
        s = eglCreateWindowSurface(d, cfg, w, NULL);
    } else {
        const EGLint size[] = {EGL_WIDTH, PW, EGL_HEIGHT, PH, EGL_NONE};
        s = eglCreatePbufferSurface(d, cfg, size);
    }
    const EGLint version[] = {EGL_CONTEXT_CLIENT_VERSION, es, EGL_NONE};
    EGLContext ctx = eglCreateContext(d, cfg, EGL_NO_CONTEXT, version);
    if (!s || !ctx || !eglMakeCurrent(d, s, s, ctx)) return (*e)->NewStringUTF(e, "no context|0|");
    make_images();
    what_it_takes(takes, sizeof takes);
    if (es >= 2) {
        flat = program("attribute vec2 a_pos;\nvarying vec2 v;\nvoid main() { v = a_pos * 0.5 + 0.5; gl_Position = vec4(a_pos, 0.0, 1.0); }\n",
                       "precision mediump float;\nuniform sampler2D u_tex;\nuniform float u_alpha;\nvarying vec2 v;\n"
                       "void main() { vec4 t = texture2D(u_tex, v); gl_FragColor = vec4(mix(t.rgb, t.aaa, u_alpha), 1.0); }\n");
        flat_alpha = glGetUniformLocation(flat, "u_alpha");
        check(flat != 0, "the shader");
    }
    if (es >= 3) {
        layered = program("#version 300 es\nin vec2 a_pos;\nout vec2 v;\nvoid main() { v = a_pos * 0.5 + 0.5; gl_Position = vec4(a_pos, 0.0, 1.0); }\n",
                          "#version 300 es\nprecision mediump float;\nuniform mediump sampler2DArray u_tex;\nuniform float u_alpha;\nin vec2 v;\n"
                          "out vec4 o;\nvoid main() { vec4 t = texture(u_tex, vec3(v, 1.0)); o = vec4(mix(t.rgb, t.aaa, u_alpha), 1.0); }\n");
        layered_alpha = glGetUniformLocation(layered, "u_alpha");
        check(layered != 0, "the shader of 2D arrays");
    }
    each_format();
    s3tc_parts();
    pvrtc_levels();
    refused();
    if (es >= 3) es3();
    // The frames last: their swaps change no pixel the checks above read.
    if (surface) frames(e, c, d, s);
    check(glGetError() == GL_NO_ERROR, "no GL error at the end");
    if (es >= 2) glDeleteProgram(flat);
    if (es >= 3) glDeleteProgram(layered);
    eglMakeCurrent(d, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    eglDestroyContext(d, ctx);
    eglDestroySurface(d, s);
    if (w) ANativeWindow_release(w);
    static char out[sizeof wrong + 600];
    char pixels[16];
    snprintf(pixels, sizeof pixels, rounded ? "rounded" : "%08x", hash);
    snprintf(out, sizeof out, "%s|%s|%s", wrong, pixels, takes);
    return (*e)->NewStringUTF(e, out);
}
