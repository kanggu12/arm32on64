// The app's shaders, changed where they work in pixels (shader_text.h).
#include "shader_text.h"

#include <cctype>
#include <cstddef>

namespace arm32 {

namespace {

bool in_name(char c) { return std::isalnum(static_cast<unsigned char>(c)) || c == '_'; }

// The source with each comment as spaces, so that the words looked for are the program's; as long as the source, with its
// lines where they were.
std::string without_comments(const std::string& source) {
    std::string out = source;
    for (std::size_t i = 0; i + 1 < out.size(); ++i) {
        if (out[i] != '/' || (out[i + 1] != '/' && out[i + 1] != '*')) continue;
        const bool line = out[i + 1] == '/';
        std::size_t end = source.find(line ? "\n" : "*/", i + 2);
        end = end == std::string::npos ? source.size() : line ? end : end + 2;
        for (; i < end; ++i) {
            if (out[i] != '\n') out[i] = ' ';
        }
        --i;
    }
    return out;
}

// Where `name` stands as a whole word at or after `from`; npos when it does not.
std::size_t find_name(const std::string& text, const char* name, std::size_t from = 0) {
    const std::size_t length = std::char_traits<char>::length(name);
    for (std::size_t at = text.find(name, from); at != std::string::npos; at = text.find(name, at + 1)) {
        if ((at == 0 || !in_name(text[at - 1])) && (at + length >= text.size() || !in_name(text[at + length]))) return at;
    }
    return std::string::npos;
}

// Where code may go in: after the last #version or #extension, which nothing may come before, and after the #endif of the
// conditional that one stands in, if any. With `inside`, right after that line also in a conditional.
std::size_t after_header(const std::string& code, bool inside = false) {
    std::size_t at = 0;
    int depth = 0;
    bool wanted = false;
    for (std::size_t start = 0; start < code.size();) {
        std::size_t end = code.find('\n', start);
        end = end == std::string::npos ? code.size() : end + 1;
        std::size_t i = start;
        while (i < end && std::isspace(static_cast<unsigned char>(code[i]))) ++i;
        if (i < end && code[i] == '#') {
            ++i;
            while (i < end && (code[i] == ' ' || code[i] == '\t')) ++i;
            const auto is = [&](const char* word) { return code.compare(i, std::char_traits<char>::length(word), word) == 0; };
            // #if, #ifdef and #ifndef.
            if (is("if")) ++depth;
            else if (is("endif")) --depth;
            else if (is("version") || is("extension")) wanted = true;
            if (wanted && (inside || depth <= 0)) {
                at = end;
                wanted = false;
            }
        }
        start = end;
    }
    return at;
}

}  // namespace

std::string shader_in_app_pixels(const std::string& source, bool fragment) {
    const char* const name = fragment ? "gl_FragCoord" : "gl_PointSize";
    const std::string code = without_comments(source);
    const std::size_t first = find_name(code, name);
    if (first == std::string::npos) return {};
    std::size_t at = after_header(code);
    // The whole shader may stand in the conditional.
    if (first < at) at = after_header(code, true);
    // A last line of the header without a line end gets one.
    const std::string before = source.substr(0, at) + (at && source[at - 1] != '\n' ? "\n" : "");
    if (!fragment) {
        // The app's main under another name, and one that scales the size it left.
        return before + "#define main arm32_main\n" + source.substr(at) + "\n#undef main\nuniform float " + kPointUniform +
               ";\nvoid main() {\n  arm32_main();\n  gl_PointSize *= 1.0 + " + kPointUniform + ";\n}\n";
    }
    std::string out = before;
    // Written ahead of the shader's own default precision, so each has its own.
    out += std::string("#ifdef GL_FRAGMENT_PRECISION_HIGH\n#define ARM32_PRECISION highp\n#else\n#define ARM32_PRECISION mediump\n#endif\n") +
           "uniform ARM32_PRECISION vec2 " + kFragUniform + ";\nARM32_PRECISION vec4 arm32_coord() {\n  return vec4(gl_FragCoord.xy * (1.0 + " +
           kFragUniform + "), gl_FragCoord.zw);\n}\n";
    // Every use of it asks the function. A qualifier on it (invariant, layout) makes that no shader: the caller then goes
    // back to the app's own.
    std::size_t from = at;
    for (std::size_t use = find_name(code, name, at); use != std::string::npos; use = find_name(code, name, from)) {
        out += source.substr(from, use - from) + "arm32_coord()";
        from = use + std::char_traits<char>::length(name);
    }
    return out + source.substr(from);
}

}  // namespace arm32
