// How the runtime reads the text of a settings file and a setting's value (settings.cpp): one place, which its host test
// checks. The packed app's bootstrap (bootstrap/src/arm32on64/Store.java) and the tool on the computer
// (internal/pack/settingsfile.go) read a settings file by the same rules, so that the settings screen and `arm32on64
// list` show what the runtime goes by:
//   - a line ends at a line feed;
//   - a comment runs from # to the line's end;
//   - key=value, with white space off both ends of each;
//   - a key in any case; a value in any case too: it is taken in lower case, as every value is a word or a number;
//   - the last line of a key wins; a line without = or with an empty key is no setting.
#pragma once

#include <cctype>
#include <cstddef>
#include <map>
#include <string>

namespace arm32 {

// Spaces and tabs off both ends: a hand-written file may have them around the = or at a line's end, and a carriage
// return too when it was written on Windows.
inline std::string settings_trim(const std::string& s) {
    std::size_t a = 0, b = s.size();
    while (a < b && std::isspace(static_cast<unsigned char>(s[a]))) ++a;
    while (b > a && std::isspace(static_cast<unsigned char>(s[b - 1]))) --b;
    return s.substr(a, b - a);
}

// The letters A to Z in lower case, every other byte as it is: what a key or value spelled otherwise is taken as.
inline std::string settings_lower(std::string s) {
    for (char& c : s) {
        if (c >= 'A' && c <= 'Z') c = static_cast<char>(c - 'A' + 'a');
    }
    return s;
}

// A value as a setting takes it, from any source: trimmed and in lower case, so `Exact` is exact and `OFF` is off, as
// the settings screen and the tool show them.
inline std::string settings_value(const std::string& s) { return settings_lower(settings_trim(s)); }

// The key=value lines of a settings file's text into `out`, by the rules above; the values as written, trimmed.
inline void settings_parse(const std::string& text, std::map<std::string, std::string>& out) {
    std::size_t start = 0;
    while (start < text.size()) {
        std::size_t end = text.find('\n', start);
        if (end == std::string::npos) end = text.size();
        std::string line = text.substr(start, end - start);
        start = end + 1;
        // The comment off first: a # in it is no value.
        line = line.substr(0, line.find('#'));
        const std::size_t eq = line.find('=');
        if (eq == std::string::npos) continue;
        const std::string key = settings_lower(settings_trim(line.substr(0, eq)));
        if (!key.empty()) out[key] = settings_trim(line.substr(eq + 1));
    }
}

}  // namespace arm32
