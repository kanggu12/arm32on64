// The phone's own GL functions (gl_host.h).
#include "gl_host.h"

#include "host.h"

#include <cstring>

namespace arm32 {

const GlHost* gl_host() {
    static const GlHost g = [] {
        GlHost g{};
#define ARM32_LOAD(name) g.name = reinterpret_cast<decltype(g.name)>(gl_proc("gl" #name));
        ARM32_GL_ES2(ARM32_LOAD)
        ARM32_GL_LATER(ARM32_LOAD)
#undef ARM32_LOAD
        return g;
    }();
#define ARM32_THERE(name) &&g.name
    static const bool complete = true ARM32_GL_ES2(ARM32_THERE);
#undef ARM32_THERE
    return complete ? &g : nullptr;
}

bool gl_has_extension(const GlHost& g, const char* name) {
    const char* all = reinterpret_cast<const char*>(g.GetString(GL_EXTENSIONS));
    const std::size_t length = std::strlen(name);
    for (const char* at = all; at && (at = std::strstr(at, name)); at += length) {
        // The whole word, as one name is the start of another.
        if ((at == all || at[-1] == ' ') && (at[length] == ' ' || !at[length])) return true;
    }
    return false;
}

bool gl_has_vertex_arrays(const GlHost& g, int major) {
    if (major >= 3) return g.GenVertexArrays && g.BindVertexArray;
    return g.GenVertexArraysOES && g.BindVertexArrayOES && gl_has_extension(g, "GL_OES_vertex_array_object");
}

bool gl_clear_errors(const GlHost& g) {
    bool memory = false;
    // Not for ever: a context that is lost has one at every turn.
    for (int i = 0; i < 8; ++i) {
        const GLenum error = g.GetError();
        if (error == GL_NO_ERROR) break;
        memory = memory || error == GL_OUT_OF_MEMORY;
    }
    return memory;
}

GLuint gl_far_name(decltype(::glGenBuffers)* make, decltype(::glDeleteBuffers)* drop) {
    GLuint names[512];
    constexpr GLsizei kNames = sizeof names / sizeof names[0];
    make(kNames, names);
    drop(kNames - 1, names);
    return names[kNames - 1];
}

GLuint gl_build_program(const GlHost& g, const char* vertex, const char* fragment, std::initializer_list<const char*> attributes) {
    const GLuint program = g.CreateProgram();
    bool built = true;
    const char* const text[2] = {vertex, fragment};
    for (int i = 0; i < 2; ++i) {
        const GLuint shader = g.CreateShader(i ? GL_FRAGMENT_SHADER : GL_VERTEX_SHADER);
        g.ShaderSource(shader, 1, &text[i], nullptr);
        g.CompileShader(shader);
        GLint ok = 0;
        g.GetShaderiv(shader, GL_COMPILE_STATUS, &ok);
        // One that does not build is not given to the program: that is an error an app would find.
        if (ok) g.AttachShader(program, shader);
        else built = false;
        // Deleted now, it goes with the program.
        g.DeleteShader(shader);
    }
    GLint linked = 0;
    if (built) {
        GLuint at = 0;
        for (const char* name : attributes) g.BindAttribLocation(program, at++, name);
        g.LinkProgram(program);
        g.GetProgramiv(program, GL_LINK_STATUS, &linked);
    }
    if (linked) return program;
    g.DeleteProgram(program);
    return 0;
}

bool egl_surface_size(EGLDisplay d, EGLSurface s, int* width, int* height) {
    // gl_proc finds EGL's functions too, through eglGetProcAddress.
    static auto query = reinterpret_cast<decltype(::eglQuerySurface)*>(gl_proc("eglQuerySurface"));
    EGLint w = 0, h = 0;
    if (!query || !query(d, s, EGL_WIDTH, &w) || !query(d, s, EGL_HEIGHT, &h)) return false;
    *width = w;
    *height = h;
    return true;
}

}  // namespace arm32
