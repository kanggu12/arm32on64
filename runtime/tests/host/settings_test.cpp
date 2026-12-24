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
    // Line ends of every kind make lines: Windows, and old Mac's carriage return alone.
    const Map cr = taken("hud=on\rstats=on\r");
    check(cr.size() == 2 && cr.at("hud") == "on" && cr.at("stats") == "on", "carriage returns alone end lines");
    const Map crlf = taken("hud=on\r\nstats=on\r\n");
    check(crlf.size() == 2 && crlf.at("hud") == "on" && crlf.at("stats") == "on", "Windows line ends");
    // A NUL or another control byte at an end is trimmed, as a space is; one inside stays.
    static const char kControls[] = "hud=on\0\n\x01stats=on\nfps\x01x=1\n";
    const Map nul = taken(std::string(kControls, sizeof kControls - 1));
    check(nul.at("hud") == "on" && nul.at("stats") == "on", "control bytes at the ends of a key and a value");
    check(nul.count("fps\x01x") == 1, "a control byte inside a key stays in it");
    check(arm32::settings_value("\v\fOn\x7f") == "on\x7f", "vertical tab and form feed off, DEL kept");
    // Past 64 KB nothing is read: a line that runs over the end is cut there.
    const std::string longer = std::string(65524, 'x') + "\nframerate=120\nhud=on\n";
    const Map cut = taken(longer);
    check(cut.at("framerate") == "1" && cut.count("hud") == 0, "a file past 64 KB is read to its 64th KB");
    check(taken(std::string(65524, 'x') + "\nframerate=1").at("framerate") == "1", "a file of exactly 64 KB is read whole");
    // Rates (framerate, unityfps): whole numbers from 0 to 1000 as the settings panel and the tool write them, and nothing
    // else a reader of numbers would take.
    int rate = -1;
    check(arm32::settings_rate("0", rate) && rate == 0, "0 is a rate");
    check(arm32::settings_rate("60", rate) && rate == 60 && arm32::settings_rate("1000", rate) && rate == 1000, "60 and 1000 are rates");
    rate = 7;
    bool refused = true;
    for (const char* v : {"", "nan", "inf", "infinity", "-inf", "1e3", "0x3c", "-5", "+60", "59.94", "60.", ".5", "060", "00", "1001",
                          "5000", "99999999999", "6 0", "60fps", "auto", "off"}) {
        refused = refused && !arm32::settings_rate(v, rate);
    }
    check(refused && rate == 7, "no sign, fraction, exponent, hexadecimal, nan, inf, leading zero, or rate past 1000, and nothing set then");
    // The facts the packer writes in comments: the one of Vulkan the runtime takes, by its name in any case; a comment
    // after a setting, and one without a colon, is none.
    Map facts;
    arm32::settings_facts("# app: Game\r\n#  Vulkan : libgame.so links libvulkan.so \nhud=on # engine: none\n# words alone\n", facts);
    check(facts.size() == 2 && facts.at("app") == "Game" && facts.at("vulkan") == "libgame.so links libvulkan.so",
          "the facts of the comments, by their names in any case, and no other comment");
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
