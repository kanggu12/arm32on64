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
std::string frag(const std::string& s) { return arm32::shader_in_app_pixels(s, true); }
std::string vert(const std::string& s) { return arm32::shader_in_app_pixels(s, false); }

}  // namespace

int main() {
    check(frag("void main() { gl_FragColor = vec4(1.0); }").empty(), "a shader without it is left alone");
    check(frag("// gl_FragCoord\nvoid main() { /* gl_FragCoord */ }").empty(), "one that names it in comments only too");
    check(frag("void main() { my_gl_FragCoord = gl_FragCoords; }").empty(), "and one with longer names");
    check(vert("void main() { gl_Position = a; }").empty(), "a vertex shader without a point size too");

    std::string s = frag("precision mediump float;\nvoid main() { vec2 p = gl_FragCoord.xy + gl_FragCoord.zw; }");
    check(starts(s, "#ifdef GL_FRAGMENT_PRECISION_HIGH"), "without a header, at the start", s);
    check(has(s, "vec2 p = arm32_coord().xy + arm32_coord().zw;"), "every use", s);
    check(has(s, "uniform ARM32_PRECISION vec2 arm32_frag;"), "the uniform", s);

    s = frag("#version 300 es\n#extension GL_EXT_x : enable\nprecision highp float;\nout vec4 c;\nvoid main() { c = gl_FragCoord; }");
    check(starts(s, "#version 300 es\n#extension GL_EXT_x : enable\n#ifdef GL_FRAGMENT_PRECISION_HIGH"), "after the header", s);
    s = frag("#version 300 es");
    check(s.empty(), "a header alone");
    s = frag("#ifdef GL_ES\n#extension GL_EXT_x : enable\n#endif\nvoid main() { gl_FragCoord; }");
    check(starts(s, "#ifdef GL_ES\n#extension GL_EXT_x : enable\n#endif\n#ifdef GL_FRAG"), "after the condition an extension is in", s);
    s = frag("#ifdef GL_ES\n#extension GL_EXT_x : enable\nvoid main() { gl_FragCoord; }\n#endif\n");
    check(starts(s, "#ifdef GL_ES\n#extension GL_EXT_x : enable\n#ifdef GL_FRAG") && has(s, "{ arm32_coord(); }\n#endif"), "all of it in the condition", s);
    s = frag("/* #version 100 */ void main() { gl_FragCoord; }");
    check(starts(s, "#ifdef GL_FRAG"), "a version in a comment is none", s);
    s = frag("  # version 100\n// it's a / comment * /\nvoid main() { gl_FragCoord; }");
    check(starts(s, "  # version 100\n#ifdef GL_FRAG"), "spaces in a directive", s);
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
