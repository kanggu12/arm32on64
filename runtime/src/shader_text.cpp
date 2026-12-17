// The app's shaders, changed where they work in pixels (shader_text.h).
#include "shader_text.h"

#include <cctype>
#include <cstddef>
#include <vector>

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

// What the lines of a shader are to what goes into it.
struct Lines {
    std::size_t version = 0;         // the end of the #version line, which nothing may come before
    std::vector<std::size_t> first;  // where the code starts that can be the first one the compiler sees
};

// The compiler leaves out what its conditionals tell it to, and wants every #extension ahead of the first code. So what is
// needed there goes before the first line of code on each way through them: the first line after any directive, until one
// that stands in no conditional, which every way passes.
Lines lines_of(const std::string& code) {
    Lines lines;
    int depth = 0;
    bool after_directive = true, goes_on = false;
    for (std::size_t start = 0; start < code.size();) {
        std::size_t end = code.find('\n', start);
        end = end == std::string::npos ? code.size() : end + 1;
        std::size_t i = start, last = end;
        while (i < end && std::isspace(static_cast<unsigned char>(code[i]))) ++i;
        while (last > i && std::isspace(static_cast<unsigned char>(code[last - 1]))) --last;
        // A directive whose line ends in a backslash has the next line too.
        const bool directive = goes_on || (i < end && code[i] == '#');
        if (directive) {
            if (!goes_on) {
                ++i;
                while (i < end && (code[i] == ' ' || code[i] == '\t')) ++i;
                const auto is = [&](const char* word) { return code.compare(i, std::char_traits<char>::length(word), word) == 0; };
                // #if, #ifdef and #ifndef.
                if (is("if")) ++depth;
                else if (is("endif")) --depth;
                else if (is("version")) lines.version = end;
            }
            goes_on = last > start && code[last - 1] == '\\';
            after_directive = true;
        } else if (i < end) {
            if (after_directive) lines.first.push_back(i);
            if (depth <= 0) break;
            after_directive = false;
        }
        start = end;
    }
    return lines;
}

}  // namespace

std::string shader_in_app_pixels(const std::string& source, bool fragment) {
    const char* const name = fragment ? "gl_FragCoord" : "gl_PointSize";
    const std::string code = without_comments(source);
    if (find_name(code, name) == std::string::npos) return {};
    const Lines lines = lines_of(code);
    if (!fragment) {
        // The app's main under another name, and one that scales the size it left. A last line without its end gets one.
        const std::string version = source.substr(0, lines.version);
        return version + (version.empty() || version.back() == '\n' ? "" : "\n") + "#define main arm32_main\n" + source.substr(lines.version) +
               "\n#undef main\nuniform float " + kPointUniform + ";\nvoid main() {\n  arm32_main();\n  gl_PointSize *= 1.0 + " + kPointUniform +
               ";\n}\n";
    }
    // Once on each way. Written ahead of the shader's own default precision, so each has its own.
    const std::string coord = std::string("#ifndef ARM32_PRECISION\n#ifdef GL_FRAGMENT_PRECISION_HIGH\n#define ARM32_PRECISION highp\n#else\n") +
                              "#define ARM32_PRECISION mediump\n#endif\nuniform ARM32_PRECISION vec2 " + kFragUniform +
                              ";\nARM32_PRECISION vec4 arm32_coord() {\n  return vec4(gl_FragCoord.xy * (1.0 + " + kFragUniform +
                              "), gl_FragCoord.zw);\n}\n#endif\n";
    std::string out;
    std::size_t from = 0;
    auto first = lines.first.begin();
    // Every use of it asks the function. A qualifier on it (invariant, layout) makes that no shader: the caller then goes
    // back to the app's own.
    for (std::size_t use = find_name(code, name);; use = find_name(code, name, from)) {
        for (; first != lines.first.end() && *first <= use; ++first) {
            out += source.substr(from, *first - from);
            // A comment can end on the line, or the code be set in.
            if (!out.empty() && out.back() != '\n') out += '\n';
            out += coord;
            from = *first;
        }
        if (use == std::string::npos) return out + source.substr(from);
        out += source.substr(from, use - from) + "arm32_coord()";
        from = use + std::char_traits<char>::length(name);
    }
}

}  // namespace arm32
