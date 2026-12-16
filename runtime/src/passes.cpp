// The passes from the runtime's buffer to the window (passes.h).
#include "passes.h"

#include "host.h"

#include <utility>

namespace arm32 {

namespace {

// Written for OpenGL ES 2, whose shaders every later context takes as well.
constexpr const char* kVertex =
    "attribute vec2 a_pos;\n"
    "uniform vec4 u_from;\n"
    "varying highp vec2 v_at;\n"
    "void main() {\n"
    "  gl_Position = vec4(a_pos * 2.0 - 1.0, 0.0, 1.0);\n"
    "  v_at = u_from.xy + a_pos * u_from.zw;\n"
    "}\n";

// Fragment positions need more than mediump's ten bits on a screen's width; nearly every phone has highp there.
#define ARM32_FRAGMENT_HEAD                  \
    "#ifdef GL_FRAGMENT_PRECISION_HIGH\n"    \
    "precision highp float;\n"               \
    "#else\n"                                \
    "precision mediump float;\n"             \
    "#endif\n"                               \
    "uniform sampler2D u_source;\n"          \
    "uniform vec4 u_size;\n"                 \
    "varying highp vec2 v_at;\n"

// As the texture's own filter gives it.
constexpr const char* kCopy = ARM32_FRAGMENT_HEAD "void main() { gl_FragColor = texture2D(u_source, v_at); }\n";

// To fewer pixels, from one to two source pixels a side for each: the mean of the source under the pixel, each source
// pixel by how much of it is there. Up to three a side, which two linear reads a side take: the first between the pixel
// the area starts in and the next one, the second between that and the one it ends in.
constexpr const char* kReduce = ARM32_FRAGMENT_HEAD
    "uniform vec2 u_area;\n"  // the area's sides, in source pixels
    "void main() {\n"
    "  vec2 low = v_at * u_size.xy - 0.5 * u_area, high = low + u_area;\n"
    "  vec2 middle = floor(low) + 1.0;\n"
    // What the area has of the first pixel, of the second, and of the third.
    "  vec2 first = middle - low, last = max(high - middle - 1.0, 0.0), second = u_area - first - last;\n"
    // The whole second pixel goes with the first; a linear read is at the place between the two that weighs them so.
    "  vec2 near = first + second;\n"
    "  vec2 a = (middle - 0.5 + second / near) * u_size.zw, b = (middle + 1.5) * u_size.zw;\n"
    "  vec2 wa = near / u_area, wb = last / u_area;\n"
    "  gl_FragColor = texture2D(u_source, a) * wa.x * wa.y + texture2D(u_source, vec2(b.x, a.y)) * wb.x * wa.y +\n"
    "                 texture2D(u_source, vec2(a.x, b.y)) * wa.x * wb.y + texture2D(u_source, b) * wb.x * wb.y;\n"
    "}\n";

// Builds a pass's program the first time, its source texture on the first of the runtime's units. Leaves it in use.
bool ready(const GlHost& g, const GlContext& c, PassProgram& p, GlState& now, const char* fragment, const char* name) {
    if (p.failed) return false;
    GlState to = now;
    if (!p.program) {
        p.program = gl_build_program(g, kVertex, fragment, {"a_pos"});
        if (!p.program) {
            p.failed = true;
            log("arm32: picture: the %s pass does not build in this context", name);
            return false;
        }
        p.from = g.GetUniformLocation(p.program, "u_from");
        p.size = g.GetUniformLocation(p.program, "u_size");
        p.area = g.GetUniformLocation(p.program, "u_area");
        to.program = p.program;
        gl_state_change(g, c, now, to);
        g.Uniform1i(g.GetUniformLocation(p.program, "u_source"), static_cast<GLint>(c.first_unit - GL_TEXTURE0));
        return true;
    }
    to.program = p.program;
    gl_state_change(g, c, now, to);
    return true;
}

// Draws with the program in use: `source` over `to` of the framebuffer.
void draw(const GlHost& g, const GlContext& c, const Passes& p, GlState& now, GLuint source, GLuint framebuffer, const FrameBox& to) {
    GlState s = gl_state_plain(now, to.w, to.h);
    s.framebuffer = framebuffer;
    s.viewport[0] = to.x;
    s.viewport[1] = to.y;
    s.vao = p.vao;
    s.texture[0] = source;
    s.sampler[0] = 0;
    gl_state_change(g, c, now, s);
    g.DrawArrays(GL_TRIANGLES, 0, 3);
}

}  // namespace

bool passes_prepare(const GlHost& g, const GlContext& c, Passes& p, GlState& now) {
    if (p.vao) return true;
    if (!gl_has_vertex_arrays(g, c.major)) return false;
    // One triangle that covers all of the output, with nothing along a diagonal drawn twice.
    static const GLfloat corners[] = {0, 0, 2, 0, 0, 2};
    g.GenBuffers(1, &p.vertices);
    c.major >= 3 ? g.GenVertexArrays(1, &p.vao) : g.GenVertexArraysOES(1, &p.vao);
    const GlState before = now;
    GlState to = now;
    to.array_buffer = p.vertices;
    to.vao = p.vao;
    gl_state_change(g, c, now, to);
    g.BufferData(GL_ARRAY_BUFFER, sizeof corners, corners, GL_STATIC_DRAW);
    g.VertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, nullptr);
    g.EnableVertexAttribArray(0);
    gl_state_change(g, c, now, before);
    return true;
}

GLuint passes_texture(const GlHost& g, const GlContext& c, GlState& now, int w, int h, const TextureFormat& format, GLint filter) {
    // Some OpenGL ES 2 apps use texture names they made up, counted from one, and would take this one over: it gets a name
    // far from those.
    GLuint names[512];
    constexpr GLsizei kNames = sizeof names / sizeof names[0];
    g.GenTextures(kNames, names);
    const GLuint name = names[kNames - 1];
    g.DeleteTextures(kNames - 1, names);
    const GlState before = now;
    GlState to = now;
    to.texture[0] = name;
    to.active_texture = c.first_unit;
    gl_state_change(g, c, now, to);
    for (const auto& [what, value] : {std::pair{GL_TEXTURE_MIN_FILTER, filter}, std::pair{GL_TEXTURE_MAG_FILTER, filter},
                                      std::pair{GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE}, std::pair{GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE}}) {
        g.TexParameteri(GL_TEXTURE_2D, static_cast<GLenum>(what), value);
    }
    if (c.major >= 3) g.TexStorage2D(GL_TEXTURE_2D, 1, format.internal, w, h);
    else g.TexImage2D(GL_TEXTURE_2D, 0, static_cast<GLint>(format.format), w, h, 0, format.format, format.type, nullptr);
    gl_state_change(g, c, now, before);
    return name;
}

bool passes_resample(const GlHost& g, const GlContext& c, Passes& p, GlState& now, GLuint source, double x, double y, double w, double h,
                     int source_w, int source_h, GLuint framebuffer, const FrameBox& to, bool smooth) {
    // How many source pixels one of the output's is, a side.
    const double across = w * source_w / to.w, down = h * source_h / to.h;
    const bool reduce = smooth && (across > 1 || down > 1);
    PassProgram& program = reduce ? p.reduce : p.copy;
    if (!ready(g, c, program, now, reduce ? kReduce : kCopy, reduce ? "reducing" : "copying")) return false;
    g.Uniform4f(program.from, static_cast<float>(x), static_cast<float>(y), static_cast<float>(w), static_cast<float>(h));
    if (reduce) {
        g.Uniform4f(program.size, static_cast<float>(source_w), static_cast<float>(source_h), 1 / static_cast<float>(source_w), 1 / static_cast<float>(source_h));
        // A side with no more pixels than the output is mixed linearly: the area of one pixel does that.
        g.Uniform2f(program.area, static_cast<float>(std::max(across, 1.0)), static_cast<float>(std::max(down, 1.0)));
    }
    draw(g, c, p, now, source, framebuffer, to);
    return true;
}

void passes_to_window(const GlHost& g, const GlContext& c, Passes& p, GlState& now, GLuint source, const FrameScale& scale, int w, int h) {
    passes_resample(g, c, p, now, source, 0, 0, 1, 1, scale.w, scale.h, 0, {0, 0, w, h}, true);
}

}  // namespace arm32
