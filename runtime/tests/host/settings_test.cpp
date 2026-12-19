// Checks how the runtime reads a settings file and a setting's value (src/settings_text.h) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/settings_test.cpp -o settings_test && ./settings_test
// The bootstrap's SettingsTest and the tool's settingsfile_test.go check the same files the same way.
#include "settings_text.h"

#include <cstdio>
#include <map>
#include <string>

namespace {

using Map = std::map<std::string, std::string>;

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

// A file's settings, each value as a setting takes it.
Map taken(const std::string& text) {
    Map raw, out;
    arm32::settings_parse(text, raw);
    for (const auto& [k, v] : raw) out[k] = arm32::settings_value(v);
    return out;
}

}  // namespace

int main() {
    // Values in capitals, as a person may write them by hand: each is the word the settings screen and the tool show.
    const Map caps = taken("HUD = Yes # mine\nframerate=30\nframerate=OFF\nfoo=bar\naccuracy=Exact\nlatency=Low\nupscale=NIS");
    check(caps.at("accuracy") == "exact", "Exact is exact");
    check(caps.at("framerate") == "off", "OFF is off, and the last line of a key wins");
    check(caps.at("latency") == "low" && caps.at("upscale") == "nis", "Low is low, NIS is nis");
    check(caps.at("hud") == "yes", "a key in capitals, and the comment after a value left out");
    check(caps.at("foo") == "bar", "a key the runtime does not know is read all the same");
    check(arm32::settings_value("  Exact\t") == "exact", "a property's value, trimmed and in lower case");
    check(arm32::settings_value("120") == "120" && arm32::settings_value("") == "", "a number as it is, nothing as nothing");
    check(arm32::settings_lower("CAF\xC9") == "caf\xC9", "only the letters A to Z change");
    // What is no setting.
    const Map none = taken("# hud=on\nhud\n=on\n  # comment\n");
    check(none.empty(), "a comment, a line without =, an empty key");
    const Map empty = taken("hud=on\nhud=\n");
    check(empty.at("hud").empty(), "an empty value is the key's last line, and says nothing");
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
