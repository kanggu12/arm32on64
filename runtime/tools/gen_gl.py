#!/usr/bin/env python3
"""Generates the OpenGL ES bridge from the NDK headers.

Writes three files into the output folder:
  gl_stubs.S    32-bit ARM stubs, one per OpenGL ES 2/3 function, each trapping with its host number;
                assembled into the guest's libGLESv2.so and libGLESv3.so.
  gl1_stubs.S   the same for OpenGL ES 1 (libGLESv1_CM.so): a function ES 2/3 has too traps with the
                same number, so both libraries reach one host function, which calls the host's
                function of that name in whatever context is current.
  gl_thunks.cpp host functions: read the guest arguments, translate pointers, call the host's
                GL function, and a table of names for eglGetProcAddress.

Functions that need more than argument conversion (strings returned, buffers mapped, sync
objects, arrays of pointers, debug callbacks) are only declared here; gl_special.cpp has them.

  gen_gl.py <NDK sysroot include folder> <output folder>
"""
import os
import re
import sys

import traps

# Host numbers: kHostBase + GL_BASE + index, or kReentrantBase + GL_WAITS_BASE + index for the
# functions in WAITS.
GL_BASE = 0x1000
GL_WAITS_BASE = 0x2000

# Implemented by hand in gl_special.cpp.
SPECIAL = {
    "glGetString", "glGetStringi", "glGetIntegerv", "glGetInteger64v", "glMapBufferRange", "glMapBufferRangeEXT", "glMapBufferOES",
    "glUnmapBuffer", "glUnmapBufferOES", "glFlushMappedBufferRange", "glFlushMappedBufferRangeEXT",
    "glGetBufferPointerv", "glGetBufferPointervOES", "glGetPointerv", "glGetPointervKHR",
    "glGetVertexAttribPointerv", "glShaderSource", "glTransformFeedbackVaryings",
    "glGetUniformIndices", "glCreateShaderProgramv", "glCreateShaderProgramvEXT",
    "glFenceSync", "glFenceSyncAPPLE", "glDeleteSync", "glDeleteSyncAPPLE", "glIsSync", "glIsSyncAPPLE",
    "glClientWaitSync", "glClientWaitSyncAPPLE", "glWaitSync", "glWaitSyncAPPLE",
    "glGetSynciv", "glGetSyncivAPPLE", "glDebugMessageCallback", "glDebugMessageCallbackKHR",
    "glEGLImageTargetTexture2DOES", "glEGLImageTargetRenderbufferStorageOES", "glDeleteBuffers",
    "glMultiDrawElementsEXT", "glMultiDrawElementsBaseVertexEXT", "glExtGetBufferPointervQCOM",
}
# Calls that can wait for the GPU, which makes them reentrant (src/thread.h, kReentrantBase), by the names they have
# without an extension's letters: glReadnPixels is glReadnPixelsEXT and glReadnPixelsKHR too.
WAITS = {
    "glFinish", "glClientWaitSync", "glFinishFence",
    # They read what the GPU draws, or write where it may still read.
    "glReadPixels", "glReadnPixels", "glExtGetTexSubImage", "glMapBuffer", "glMapBufferRange",
    # A query's result, once the GPU is past it.
    "glGetQueryObjectiv", "glGetQueryObjectuiv", "glGetQueryObjecti64v", "glGetQueryObjectui64v", "glGetPerfQueryData",
}
EXTENSION = re.compile(r"(OES|EXT|KHR|APPLE|NV|INTEL|QCOM|AMD|ARM|IMG|ANGLE)$")
# Calls that change GL state which the runtime's own drawing changes too (src/gl_state.h): while something draws, each is
# reported after it ran (watch_<name>), so that the app's state is known without asking the driver every frame, which on
# some drivers waits for the GPU. glDeleteBuffers, a special one, reports in gl_special.cpp.
WATCHED = {
    "glUseProgram", "glLinkProgram", "glProgramBinary", "glProgramBinaryOES", "glDeleteProgram", "glBindBuffer", "glBindVertexArray", "glBindVertexArrayOES",
    "glDeleteVertexArrays", "glDeleteVertexArraysOES", "glBindFramebuffer", "glDeleteFramebuffers", "glViewport",
    "glEnable", "glDisable", "glBlendFunc", "glBlendFuncSeparate", "glBlendEquation", "glBlendEquationSeparate",
    "glColorMask", "glBeginTransformFeedback", "glEndTransformFeedback", "glPauseTransformFeedback",
    "glResumeTransformFeedback",
}
# The same for texture units, which only what draws with textures wants to know (g_gl_watch_textures).
WATCHED_TEXTURES = {"glActiveTexture", "glBindTexture", "glDeleteTextures", "glBindSampler", "glDeleteSamplers"}
# Calls that give each draw buffer its own blending or colour mask, which are not kept (watch_indexed_state).
WATCHED_INDEXED = {
    f"gl{f}{suffix}" for f in ("Enablei", "Disablei", "BlendFunci", "BlendFuncSeparatei", "BlendEquationi",
                               "BlendEquationSeparatei", "ColorMaski") for suffix in ("", "OES", "EXT")
}

# Calls on what may be the window, which the runtime draws in a buffer of its own while a picture setting asks for that
# (src/own_frame.h). These go to src/own_frame_gl.cpp, with the host's function as the first argument, under the name given
# (an extension's spelling of a call goes with the call).
REPLACED = {
    name: name for name in (
        "glBindFramebuffer", "glDeleteFramebuffers", "glInvalidateFramebuffer", "glInvalidateSubFramebuffer",
        "glDiscardFramebufferEXT", "glDrawBuffers", "glReadBuffer", "glViewport", "glScissor", "glLineWidth",
        "glStartTilingQCOM", "glBlitFramebuffer", "glGetFloatv", "glUseProgram", "glDeleteProgram", "glLinkProgram",
        "glProgramBinary", "glProgramBinaryOES", "glCompileShader", "glGetUniformLocation")
} | {
    "glBlitFramebufferANGLE": "glBlitFramebuffer", "glBlitFramebufferNV": "glBlitFramebuffer",
    "glDrawBuffersEXT": "glDrawBuffers", "glDrawBuffersNV": "glDrawBuffers", "glReadBufferNV": "glReadBuffer",
}
# Calls that upload or set aside compressed textures, which go to src/gl_textures.cpp as tex_<name>, with the host's
# function as the first argument: a format the GPU does not take is decoded there, and the others go on to the driver.
TEXTURES = {
    "glCompressedTexImage2D", "glCompressedTexSubImage2D", "glCompressedTexImage3D", "glCompressedTexImage3DOES",
    "glCompressedTexSubImage3D", "glCompressedTexSubImage3DOES", "glTexStorage2D", "glTexStorage2DEXT", "glTexStorage3D",
    "glTexStorage3DEXT", "glTextureStorage2DEXT", "glTextureStorage3DEXT",
}
# Calls that read the current framebuffer, and the first of the four arguments that say where (x, y, width, height).
READS = {
    "glReadPixels": 0, "glReadnPixels": 0, "glReadnPixelsEXT": 0, "glReadnPixelsKHR": 0, "glCopyTexImage2D": 3,
    "glCopyTexSubImage2D": 4, "glCopyTexSubImage3D": 5, "glCopyTexSubImage3DOES": 5,
}
# Calls about what is attached to a framebuffer, their first argument the target it is bound to.
ATTACHED = {
    "glFramebufferTexture2D", "glFramebufferTextureLayer", "glFramebufferTexture", "glFramebufferTextureEXT",
    "glFramebufferTextureOES", "glFramebufferTexture3DOES", "glFramebufferTexture2DMultisampleEXT",
    "glFramebufferTexture2DMultisampleIMG", "glFramebufferRenderbuffer", "glFramebufferParameteri",
    "glGetFramebufferAttachmentParameteriv", "glGetFramebufferParameteriv",
}

# Types passed as 64-bit values (an aligned register pair or 8 stack bytes in the guest).
U64 = {"GLint64", "GLuint64", "GLint64EXT", "GLuint64EXT"}
# Pointer-sized integers: 32-bit in the guest, sign-extended for the host.
INTPTR = {"GLintptr", "GLsizeiptr", "GLintptrEXT", "GLsizeiptrEXT"}
FLOAT = {"GLfloat", "GLclampf"}

# ES 2/3 headers declare functions with GL_APICALL, the ES 1 headers with GL_API.
PROTO = re.compile(r"GL_API(?:CALL)?\s+(.+?)\s*GL_APIENTRY\s+(\w+)\s*\((.*?)\)\s*;")


def parse(paths):
    seen, funcs = set(), []
    for path in paths:
        for line in open(path):
            m = PROTO.search(line)
            if not m:
                continue
            ret, name, params = m.group(1).strip(), m.group(2), m.group(3).strip()
            if name in seen:
                continue
            seen.add(name)
            args = [] if params in ("", "void") else [split_param(p) for p in params.split(",")]
            funcs.append((name, ret, args))
    return funcs


def split_param(p):
    """'const GLchar *const*string' -> ('const GLchar *const*', 'string')."""
    p = p.strip()
    # An array parameter ('GLuint baseAndCount[2]') is a pointer.
    array = re.match(r"(.*\w)\s*\[\w*\]$", p)
    if array:
        p = array.group(1)
        m = re.match(r"(.*?)(\w+)$", p)
        return m.group(1).strip() + " *", m.group(2)
    m = re.match(r"(.*?)(\w+)$", p)
    ctype, pname = m.group(1).strip(), m.group(2)
    if not ctype:  # a bare type such as 'GLenum' without a name
        ctype, pname = pname, "arg"
    return ctype, pname


def base_type(ctype):
    return ctype.replace("const", "").replace("*", "").strip()


def reader(ctype):
    """C++ expression reading one guest argument of this type from Words w."""
    if ctype.count("*") > 1:
        return None  # special: the guest's pointers are half as wide as the host's
    if "*" in ctype:
        return f"reinterpret_cast<{ctype}>(gl_ptr(w.u32()))"
    b = base_type(ctype)
    if b in U64:
        return f"static_cast<{ctype}>(w.u64())"
    if b in INTPTR:
        return f"static_cast<{ctype}>(static_cast<std::int32_t>(w.u32()))"
    if b in FLOAT:
        return "as_float(w.u32())"
    if b in ("GLsync", "GLeglImageOES", "GLDEBUGPROC", "GLDEBUGPROCKHR", "GLeglClientBufferEXT", "GLVULKANPROCNV"):
        return None  # special
    return f"static_cast<{ctype}>(w.u32())"


def result(ret, call):
    b = base_type(ret)
    if ret == "void":
        return f"    {call};\n    return 0;\n"
    if "*" in ret or b in ("GLsync", "GLVULKANPROCNV", "GLeglClientBufferEXT"):
        return None
    if b in U64:
        return f"    return static_cast<std::uint64_t>({call});\n"
    if b in FLOAT:
        return f"    return float_bits({call});\n"
    return f"    return static_cast<std::uint32_t>({call});\n"


def main():
    inc, out = sys.argv[1], sys.argv[2]
    os.makedirs(out, exist_ok=True)
    funcs = parse([os.path.join(inc, "GLES3/gl32.h"), os.path.join(inc, "GLES2/gl2ext.h")])
    # ES 2/3 keep their numbers (the first ones); the functions only ES 1 has come after them.
    es23 = len(funcs)
    es1 = parse([os.path.join(inc, "GLES/gl.h"), os.path.join(inc, "GLES/glext.h")])
    known = {name for name, _, _ in funcs}
    funcs += [f for f in es1 if f[0] not in known]
    es1_names = {name for name, _, _ in es1}

    header = traps.header("gen_gl.py", "the NDK GLES headers")
    # One copy of the header per library: ES 2/3 and ES 1.
    stubs, stubs1 = list(header), list(header)
    thunks = [
        "// Generated by runtime/tools/gen_gl.py from the NDK GLES headers. Do not edit.",
        '#include "gl_bridge.h"',
        '#include "own_frame_gl.h"',
        "",
        "// The one ES 1 type the ES 2/3 headers lack (GLES/gl.h is not included: it redefines their macros).",
        "typedef GLfixed GLclampx;",
        "",
        "namespace arm32 {",
        "namespace {",
    ]
    names, registrations = [], []
    waiting = set()
    # The watch functions (gl_state.cpp), declared outside the file's anonymous namespace.
    watches = ["extern bool g_gl_watch, g_gl_watch_textures;", "void watch_indexed_state();"]
    for index, (name, ret, args) in enumerate(funcs):
        plain_name = EXTENSION.sub("", name)
        if plain_name in WAITS:
            waiting.add(plain_name)
            base, offset = "kReentrantBase", GL_WAITS_BASE + index
            number = 0x00200000 + offset
        else:
            base, offset = "kHostBase", GL_BASE + index
            number = 0x00100000 + offset
        # A function both have is in both libraries; one only ES 1 has, in libGLESv1_CM.so alone.
        if index < es23:
            stubs.append(f"    trap {name}, {number:#x}")
        if name in es1_names:
            stubs1.append(f"    trap {name}, {number:#x}")
        names.append(name)
        if name in SPECIAL:
            registrations.append(f"    register_host_fn({base} + {offset:#x}, &gl_special_{name});")
            continue
        readers = [reader(ctype) for ctype, _ in args]
        sig = ", ".join(ctype for ctype, _ in args) or ""
        params = ", ".join(f"a{i}" for i in range(len(args)))
        call = "fn(" + params + ")"
        body = result(ret, call)
        # Reported after the call, so that the copy changes only once the host's state has.
        if name in WATCHED | WATCHED_TEXTURES and ret == "void":
            watches.append(f"void watch_{name}({sig});")
            wanted = "g_gl_watch_textures" if name in WATCHED_TEXTURES else "g_gl_watch"
            body = f"    {call};\n    if ({wanted}) watch_{name}({params});\n    return 0;\n"
        elif name in WATCHED_INDEXED and ret == "void":
            body = f"    {call};\n    if (g_gl_watch) watch_indexed_state();\n    return 0;\n"
        elif name in TEXTURES and ret == "void":
            # The hand-written function calls the host's itself, with the app's arguments or decoded ones.
            watches.append(f"void tex_{name}(void (*fn)({sig}), {sig});")
            body = f"    tex_{name}(fn, {params});\n    return 0;\n"
        if name in REPLACED:
            own = f"own_{REPLACED[name]}"
            if REPLACED[name] == name:
                watches.append(f"{ret} {own}({ret} (*fn)({sig}), {sig});")
            answer = result(ret, f"{own}(fn, {params})").replace("    ", "        ")
            body = f"    if (g_own_frame) {{\n{answer}    }}\n{body}"
        elif name in READS:
            box = ", ".join(f"a{READS[name] + i}" for i in range(4))
            body = (f"    const bool own = g_own_frame && own_read_begin({box});\n    {call};\n"
                    f"    if (own) own_read_end();\n    return 0;\n")
        elif name in ATTACHED:
            body = (f"    const bool own = g_own_frame && own_window_begin(a0);\n    {call};\n"
                    f"    if (own) own_window_end(a0);\n    return 0;\n")
        if body is None or any(r is None for r in readers):
            # Rare extensions with types the bridge does not convert: the guest learns they are
            # missing (eglGetProcAddress returns null for them anyway).
            print(f"gen_gl: {name}: unsupported prototype, reported as missing", file=sys.stderr)
            thunks.append(f'std::uint64_t gl_{name}(Thread&) {{ return gl_missing("{name}"); }}')
            registrations.append(f"    register_host_fn({base} + {offset:#x}, &gl_{name});")
            continue
        lines = [f"std::uint64_t gl_{name}(Thread& t) {{",
                 f'    static auto fn = reinterpret_cast<{ret} (*)({sig})>(gl_proc("{name}"));',
                 f'    if (!fn) return gl_missing("{name}");',
                 "    Words w{t};" if args else "    (void)t;"]
        for i, r in enumerate(readers):
            lines.append(f"    auto a{i} = {r};")
        thunks.extend(lines)
        thunks.append(body + "}")
        registrations.append(f"    register_host_fn({base} + {offset:#x}, &gl_{name});")

    # A name that is none of OpenGL ES marks nothing.
    unknown = (REPLACED.keys() | READS.keys() | ATTACHED | TEXTURES) - set(names)
    if unknown:
        sys.exit(f"gen_gl: no such functions: {sorted(unknown)}")
    if waiting != WAITS:
        sys.exit(f"gen_gl: no such functions: {sorted(WAITS - waiting)}")
    thunks.append("}  // namespace")
    thunks.append("")
    # Before the anonymous namespace that holds the thunks.
    at = thunks.index("namespace {")
    thunks[at:at] = watches + [""]
    thunks.append(f"const char* const kGlNames[{len(names)}] = {{")
    thunks.extend(f'    "{n}",' for n in names)
    thunks.append("};")
    thunks.append(f"const std::size_t kGlCount = {len(names)};")
    thunks.append("")
    thunks.append("void gl_register() {")
    thunks.extend(registrations)
    thunks.append("}")
    thunks.append("")
    thunks.append("}  // namespace arm32")
    stubs.append("    .section .note.GNU-stack, \"\", %progbits")
    stubs1.append("    .section .note.GNU-stack, \"\", %progbits")

    open(os.path.join(out, "gl_stubs.S"), "w").write("\n".join(stubs) + "\n")
    open(os.path.join(out, "gl1_stubs.S"), "w").write("\n".join(stubs1) + "\n")
    open(os.path.join(out, "gl_thunks.cpp"), "w").write("\n".join(thunks) + "\n")
    print(f"gen_gl: {len(funcs)} functions, {len(es1)} of them in ES 1, {len(funcs) - es23} only there")


if __name__ == "__main__":
    main()
