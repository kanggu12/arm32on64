// How the runtime reads the text of a settings file and a setting's value (settings.cpp): one place, which its host test
// checks. The packed app's bootstrap (bootstrap/src/arm32on64/Store.java) and the tool on the computer
// (internal/pack/settingsfile.go) read a settings file by the same rules, so that the settings screen and `arm32on64
// list` show what the runtime goes by:
//   - at most the first 64 KB of the file;
//   - a line ends at a line feed or a carriage return, so Unix, Windows and old Mac line ends all make lines;
//   - a comment runs from # to the line's end;
//   - key=value, with the bytes up to the space (spaces, tabs, NUL and the other control bytes) off both ends of each;
//   - a key in any case; a value in any case too: it is taken in lower case, as every value is a word or a number;
//   - the last line of a key wins; a line without = or with an empty key is no setting.
#pragma once

#include <cstddef>
#include <map>
#include <string>

namespace arm32 {

// The most of a settings file that is read: a settings file has a few lines, and a wrong file named so must not fill
// the memory. What lies past it is not read, by the runtime nor by the others.
inline constexpr std::size_t kSettingsMax = 65536;

// A byte trimmed off the ends of a key or a value: the space and every control byte below it, as Java's String.trim
// does, so that a NUL or a stray control byte at a value's end leaves the value as it reads.
inline bool settings_blank(char c) { return static_cast<unsigned char>(c) <= 0x20; }

// The bytes up to the space off both ends.
inline std::string settings_trim(const std::string& s) {
    std::size_t a = 0, b = s.size();
    while (a < b && settings_blank(s[a])) ++a;
    while (b > a && settings_blank(s[b - 1])) --b;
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
    // Past 64 KB nothing is read, even where the caller read more.
    const std::size_t size = text.size() < kSettingsMax ? text.size() : kSettingsMax;
    std::size_t start = 0;
    while (start < size) {
        // A line ends at either line end; the empty line between a CR and its LF is no setting.
        std::size_t end = text.find_first_of("\r\n", start);
        if (end == std::string::npos || end > size) end = size;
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

// The facts the packer wrote in comments of the baked file, "# name: value" (internal/pack/settingsfile.go), into `out`:
// the name trimmed and in lower case, the value trimmed. The settings panel and the tool read them too; the runtime
// takes one, whether the app needs its Vulkan library (vulkan).
inline void settings_facts(const std::string& text, std::map<std::string, std::string>& out) {
    const std::size_t size = text.size() < kSettingsMax ? text.size() : kSettingsMax;
    std::size_t start = 0;
    while (start < size) {
        std::size_t end = text.find_first_of("\r\n", start);
        if (end == std::string::npos || end > size) end = size;
        const std::string line = settings_trim(text.substr(start, end - start));
        start = end + 1;
        // Only a line that is a comment from its start; a comment after a setting is no fact.
        if (line.empty() || line[0] != '#') continue;
        const std::size_t colon = line.find(':');
        if (colon == std::string::npos) continue;
        const std::string name = settings_lower(settings_trim(line.substr(1, colon - 1)));
        if (!name.empty()) out[name] = settings_trim(line.substr(colon + 1));
    }
}

// The most a rate (framerate, unityfps) may be: what the settings panel and the tool allow.
inline constexpr int kMostRate = 1000;

// A rate as framerate and unityfps take it, into `rate`: a whole number of frames a second from 0 to 1000, in plain
// decimal digits without a leading zero, as the settings panel and the tool write one. False for anything else, which a
// reader of numbers would take too: a sign, a fraction, an exponent (1e3), hexadecimal (0x3c), nan, inf, or a number
// past 1000.
inline bool settings_rate(const std::string& value, int& rate) {
    // One to four digits, and none before a nonzero one.
    if (value.empty() || value.size() > 4 || (value[0] == '0' && value.size() > 1)) return false;
    int n = 0;
    for (char c : value) {
        if (c < '0' || c > '9') return false;
        n = n * 10 + (c - '0');
    }
    if (n > kMostRate) return false;
    rate = n;
    return true;
}

}  // namespace arm32
