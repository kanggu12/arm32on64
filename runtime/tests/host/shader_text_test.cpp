// Checks how an app's shaders are changed for a render scale (src/shader_text.cpp) on the build machine; that the result
// compiles and draws is checked on the device (tests/jni):
//   c++ -std=c++20 -Isrc tests/host/shader_text_test.cpp src/shader_text.cpp -o shader_text_test && ./shader_text_test
#include "shader_text.h"

#include <cstdio>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what, const std::string& text = {}) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n%s\n", what, text.c_str());
}

bool has(const std::string& text, const std::string& part) { return text.find(part) != std::string::npos; }
bool starts(const std::string& text, const std::string& part) { return text.compare(0, part.size(), part) == 0; }
int count(const std::string& text, const std::string& part) {
    int n = 0;
    for (std::size_t at = text.find(part); at != std::string::npos; at = text.find(part, at + 1)) ++n;
    return n;
}
// How the lines that go into a fragment shader begin.
const std::string kStart = "#ifndef ARM32_PRECISION\n";
std::string frag(const std::string& s) { return arm32::shader_in_app_pixels(s, true); }
std::string vert(const std::string& s) { return arm32::shader_in_app_pixels(s, false); }

}  // namespace

int main() {
    check(frag("void main() { gl_FragColor = vec4(1.0); }").empty(), "a shader without it is left alone");
    check(frag("// gl_FragCoord\nvoid main() { /* gl_FragCoord */ }").empty(), "one that names it in comments only too");
    check(frag("void main() { my_gl_FragCoord = gl_FragCoords; }").empty(), "and one with longer names");
    check(vert("void main() { gl_Position = a; }").empty(), "a vertex shader without a point size too");

    std::string s = frag("precision mediump float;\nvoid main() { vec2 p = gl_FragCoord.xy + gl_FragCoord.zw; }");
    check(starts(s, kStart), "without a header, at the start", s);
    check(has(s, "vec2 p = arm32_coord().xy + arm32_coord().zw;"), "every use", s);
    check(has(s, "uniform ARM32_PRECISION vec2 arm32_frag;"), "the uniform", s);

    s = frag("#version 300 es\n#extension GL_EXT_x : enable\nprecision highp float;\nout vec4 c;\nvoid main() { c = gl_FragCoord; }");
    check(starts(s, "#version 300 es\n#extension GL_EXT_x : enable\n" + kStart), "after the header", s);
    s = frag("#version 300 es");
    check(s.empty(), "a header alone");
    s = frag("#ifdef GL_ES\n#extension GL_EXT_x : enable\n#endif\nvoid main() { gl_FragCoord; }");
    check(starts(s, "#ifdef GL_ES\n#extension GL_EXT_x : enable\n#endif\n" + kStart) && count(s, kStart) == 1, "after the condition an extension is in", s);
    s = frag("#ifdef GL_ES\n#extension GL_EXT_x : enable\nvoid main() { gl_FragCoord; }\n#endif\n");
    check(starts(s, "#ifdef GL_ES\n#extension GL_EXT_x : enable\n" + kStart) && has(s, "{ arm32_coord(); }\n#endif"), "all of it in the condition", s);
    s = frag("#ifdef A\n#extension GL_EXT_x : enable\nvec4 f() { return gl_FragCoord; }\n#else\nvec4 f() { return vec4(0); }\n#endif\nvoid main() { gl_FragCoord; }\n#ifdef B\nint b;\n#endif");
    check(has(s, "enable\n" + kStart) && has(s, "#else\n" + kStart) && has(s, "#endif\n" + kStart) && count(s, kStart) == 3,
          "on each way through a condition, and no more after it", s);
    s = frag("#define A 1 + \\\n  2\n#extension GL_EXT_x : enable\nvoid main() { gl_FragCoord; }");
    check(starts(s, "#define A 1 + \\\n  2\n#extension GL_EXT_x : enable\n" + kStart) && count(s, kStart) == 1, "a directive of two lines is not cut", s);
    s = frag("/* a\n comment */ void main() { gl_FragCoord; }");
    check(starts(s, "/* a\n comment */ \n" + kStart) && has(s, "#endif\nvoid main()"), "a comment that ends on the line of the code", s);
    s = frag("#define AT gl_FragCoord.xy\nvoid main() { AT; }");
    check(starts(s, "#define AT arm32_coord().xy\n" + kStart), "a use in a macro", s);
    s = frag("/* #version 100 */ void main() { gl_FragCoord; }");
    check(starts(s, "/* #version 100 */ \n" + kStart), "a version in a comment is none", s);
    s = frag("  # version 100\n// it's a / comment * /\nvoid main() { gl_FragCoord; }");
    check(starts(s, "  # version 100\n// it's a / comment * /\n" + kStart), "spaces in a directive", s);
    s = frag("void main() { /* gl_FragCoord */ gl_FragCoord; }");
    check(has(s, "/* gl_FragCoord */ arm32_coord();"), "a comment keeps its words", s);

    s = vert("#version 100\nvoid main() { gl_PointSize = 4.0; }");
    check(starts(s, "#version 100\n#define main arm32_main\nvoid main() { gl_PointSize = 4.0; }\n#undef main\n"), "the app's main by another name", s);
    check(has(s, "gl_PointSize *= 1.0 + arm32_point;"), "and the size scaled after it", s);
    s = vert("#version 100\nvoid main() { gl_PointSize = 4.0; } // end");
    check(has(s, "// end\n#undef main"), "a comment at the end does not take the rest with it", s);
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
