// Checks how the runtime reads a controller's mapping and the touches it makes of the controller (src/controller.cpp),
// on the build machine, against the cases in bootstrap/test/controller that the bootstrap's own code is checked against too:
//   c++ -std=c++20 -Isrc tests/host/controller_test.cpp src/controller.cpp -o controller_test && ./controller_test
#include "controller.h"

#include <cmath>
#include <cstdio>
#include <fstream>
#include <sstream>
#include <string>
#include <vector>

namespace {

using namespace arm32::pad;

int g_checks = 0, g_failures = 0;
void check(bool ok, const std::string& what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what.c_str());
}

// The cases' folder, from where this file is: the compiler is given its whole path (runtime/test.sh).
std::string cases(const char* name) {
    std::string here = __FILE__;
    here = here.substr(0, here.rfind('/'));
    return here + "/../../../bootstrap/test/controller/" + name;
}

// The lines of a cases file; none, and a failure, when it is not there.
std::vector<std::string> lines(const char* name) {
    std::ifstream in(cases(name));
    check(static_cast<bool>(in), std::string("the cases file ") + name + " is there");
    std::vector<std::string> out;
    for (std::string l; std::getline(in, l);) out.push_back(l);
    return out;
}

std::string replace_all(std::string s, const std::string& from, const std::string& to) {
    for (std::size_t at = 0; (at = s.find(from, at)) != std::string::npos; at += to.size()) s.replace(at, from.size(), to);
    return s;
}

// A file of a case: | for each line's end, \t and \r for a tab and a carriage return.
std::string unescape(const std::string& s) { return replace_all(replace_all(replace_all(s, "|", "\n"), "\\t", "\t"), "\\r", "\r"); }

std::string trim(const std::string& s) {
    const std::size_t a = s.find_first_not_of(' '), b = s.find_last_not_of(' ');
    return a == std::string::npos ? "" : s.substr(a, b - a + 1);
}

// Words parted by spaces.
std::vector<std::string> split(const std::string& s, const std::string& by) {
    std::vector<std::string> out;
    std::size_t at = 0;
    for (std::size_t to; (to = s.find(by, at)) != std::string::npos; at = to + by.size()) out.push_back(s.substr(at, to - at));
    out.push_back(s.substr(at));
    return out;
}

void mapping_cases() {
    for (const std::string& l : lines("mapping.txt")) {
        if (l.empty() || l[0] == '#') continue;
        const std::size_t arrow = l.find("=>");
        std::string text = l.substr(0, arrow);
        // The space before the arrow parts it from the file.
        if (!text.empty() && text.back() == ' ') text.pop_back();
        const std::string want = trim(l.substr(arrow + 2));
        Mapping m;
        const std::string err = parse(unescape(text), m);
        std::string got;
        if (!err.empty()) {
            got = "error " + err;
        } else {
            // The file as written, after its first line.
            std::string written = format(m);
            written = written.empty() ? "" : written.substr(written.find('\n') + 1);
            if (!written.empty()) written.pop_back();
            got = trim("ok " + replace_all(written, "\n", "|"));
            // What is written reads back as the same mapping.
            Mapping again;
            check(parse(format(m), again).empty() && format(again) == format(m), "the written file reads the same: " + l);
        }
        check(got == want, "mapping " + text + "\n    want " + want + "\n    got  " + got);
    }
}

// A number as the cases write it: whole, or with one decimal.
std::string num(float v) {
    char b[32];
    if (std::fabs(v - std::round(v)) < 0.001f) std::snprintf(b, sizeof b, "%.0f", static_cast<double>(v));
    else std::snprintf(b, sizeof b, "%.1f", static_cast<double>(v));
    return b;
}

const char* const kActions[] = {"down", "up", "move", "cancel", "", "pointer_down", "pointer_up"};

std::string written(const Touch& t) {
    std::string s = std::string(kActions[t.action]) + " " + std::to_string(t.index) + (t.flags & android::kFlagCanceled ? " canceled:" : ":");
    for (const Finger& f : t.fingers) s += " " + std::to_string(f.id) + "@" + num(f.x) + "," + num(f.y);
    return s;
}

// A touch of the screen's as a case writes it: ACTION INDEX: id@x,y ...
Touch touch_of(const std::string& s) {
    Touch t;
    const std::vector<std::string> w = split(s, " ");
    for (int a = 0; a < 7; ++a) {
        if (w[0] == kActions[a]) t.action = a;
    }
    t.index = std::stoi(w[1]);
    for (std::size_t i = 2; i < w.size(); ++i) {
        const std::size_t at = w[i].find('@'), comma = w[i].find(',');
        t.fingers.push_back({std::stoi(w[i].substr(0, at)), std::stof(w[i].substr(at + 1, comma - at - 1)), std::stof(w[i].substr(comma + 1))});
    }
    return t;
}

// The key code of a control's key.
int keycode_of(const std::string& name) {
    for (int k = 0; k < 200; ++k) {
        const int c = control_of_key(k);
        if (c >= 0 && name == kNames[c]) return k;
    }
    return -1;
}

void touch_cases() {
    Pad pad;
    std::string name;
    std::int64_t time = 0;
    for (const std::string& l : lines("touches.txt")) {
        if (l.empty() || l[0] == '#') continue;
        if (l.rfind("case ", 0) == 0) {
            // Each case from nothing.
            pad = Pad{};
            name = l.substr(5);
            continue;
        }
        const std::size_t arrow = l.find(" -> ");
        const std::string step = l.substr(0, arrow);
        std::vector<std::string> want = arrow == std::string::npos ? std::vector<std::string>{} : split(l.substr(arrow + 4), " ; ");
        const std::vector<std::string> w = split(step, " ");
        std::vector<Touch> out;
        std::vector<std::string> got;
        ++time;
        if (w[0] == "map") {
            Mapping m;
            const std::string err = parse(unescape(step.size() > 4 ? step.substr(4) : ""), m);
            check(err.empty(), name + ": the mapping reads: " + err);
            pad.set_mapping(m, time, out);
        } else if (w[0] == "window") {
            pad.set_window(std::stof(w[1]), std::stof(w[2]), time, out);
        } else if (w[0] == "release") {
            // The focus goes: the controller's fingers, and Android's own d-pad keys.
            pad.release(time, out);
            pad.handled();
        } else if (w[0] == "gone") {
            pad.gone(time, out);
        } else if (w[0] == "unplugged") {
            pad.unplugged(std::stoi(w[1]), time, out);
        } else if (w[0] == "key") {
            // The controller's number after "from", 0 without.
            const int device = w.size() > 4 && w[3] == "from" ? std::stoi(w[4]) : 0;
            const bool taken = w[2] == "canceled" ? pad.cancel(keycode_of(w[1]), device, time, out)
                                                  : pad.key(keycode_of(w[1]), w[2] == "down", device, time, out);
            got.push_back(taken ? "taken" : "game");
        } else if (w[0] == "fallback") {
            // A d-pad key Android made, by its direction.
            const int keycode = android::kKeyDpadUp + (w[1] == "up" ? 0 : w[1] == "down" ? 1 : w[1] == "left" ? 2 : 3);
            got.push_back(pad.fallback(keycode, w[2] != "up", w[2] == "repeat") ? "taken" : "game");
        } else if (w[0] == "handled") {
            pad.handled();
        } else if (w[0] == "axes" || w[0] == "unhandled") {
            Axes a;
            // Android's cancel of the motion, with the values after it.
            const bool canceled = w.size() > 1 && w[1] == "canceled";
            // The controller's number after "from", 0 without.
            int device = 0;
            for (std::size_t i = canceled ? 2 : 1; i < w.size(); ++i) {
                if (w[i] == "from") {
                    device = std::stoi(w[i + 1]);
                    break;
                }
                const std::string k = w[i].substr(0, 2);
                const float v = std::stof(w[i].substr(3));
                float* to = k == "lx" ? &a.lx : k == "ly" ? &a.ly : k == "rx" ? &a.rx : k == "ry" ? &a.ry : k == "hx" ? &a.hx : k == "hy" ? &a.hy : k == "lt" ? &a.lt : &a.rt;
                *to = v;
            }
            if (w[0] == "unhandled") {
                pad.unhandled(a);
            } else {
                const unsigned taken = canceled ? pad.axes_canceled(a, device, time, out) : pad.axes(a, device, time, out);
                std::string names;
                const char* const axes[] = {"lx", "ly", "rx", "ry", "hx", "hy", "lt", "rt"};
                for (int i = 0; i < 8; ++i) {
                    if (taken & (1u << i)) names += std::string(names.empty() ? "" : ",") + axes[i];
                }
                got.push_back("takes " + (names.empty() ? std::string("nothing") : names));
            }
        } else if (w[0] == "touch") {
            Touch t = touch_of(step.substr(6));
            t.time = t.down_time = time;
            got.push_back(pad.touch(t, out) ? "taken" : "game");
        } else {
            check(false, name + ": a step this test knows: " + step);
        }
        for (const Touch& t : out) got.push_back(written(t));
        std::string g, wn;
        for (const std::string& s : got) g += (g.empty() ? "" : " ; ") + s;
        for (const std::string& s : want) wn += (wn.empty() ? "" : " ; ") + s;
        check(g == wn, name + ": " + step + "\n    want " + wn + "\n    got  " + g);
    }
}

// A key of a NativeActivity's queue as the runtime reads it (input_bridge.cpp's take): the second copy of a key whose first
// went to the game goes there unread; the mapping reads the rest, and a first copy it leaves to the game waits for its
// second. Whether the game gets it.
bool queued(Pad& pad, Copies& copies, const KeyCopy& k, bool first, std::vector<Touch>& out) {
    if (!first && copies.second(k)) return true;
    // A key's down and up are 0 and 1, as a touch's are.
    const bool taken = pad.key(k.keycode, k.action == android::kDown, k.device, k.time, out);
    if (!taken && first) copies.first(k);
    return !taken;
}

// Both copies of each key, as Android hands them to a NativeActivity's queue where the game does not take the key.
void key_copies() {
    Mapping m;
    parse("landscape\na 0.5 0.5\n", m);
    {
        // X, which has no place, let go just as its controller goes: the notice of its going comes between the two copies
        // of the up, and the game gets the up all the same.
        Pad pad;
        Copies copies;
        std::vector<Touch> out;
        pad.set_mapping(m, 1, out);
        pad.set_window(1000, 500, 2, out);
        const KeyCopy down{3, android::kKeyX, android::kDown, 0, 10, 10}, up{3, android::kKeyX, android::kUp, 0, 10, 20};
        check(queued(pad, copies, down, true, out) && queued(pad, copies, down, false, out), "both copies of an unmapped key's down go to the game");
        check(queued(pad, copies, up, true, out), "the first copy of its up goes to the game");
        pad.unplugged(3, 30, out);
        check(queued(pad, copies, up, false, out), "the up itself, after its controller went, goes to the game");
        check(out.empty(), "and none of it presses anything");
    }
    {
        // A place given to X while it is held, from the computer: its up still goes to the game, and taps nothing.
        Pad pad;
        Copies copies;
        std::vector<Touch> out;
        pad.set_mapping(m, 1, out);
        pad.set_window(1000, 500, 2, out);
        const KeyCopy down{3, android::kKeyX, android::kDown, 0, 10, 10}, up{3, android::kKeyX, android::kUp, 0, 10, 20};
        queued(pad, copies, down, true, out);
        queued(pad, copies, down, false, out);
        Mapping x;
        parse("landscape\na 0.5 0.5\nx 0.9 0.5\n", x);
        pad.set_mapping(x, 15, out);
        check(queued(pad, copies, up, true, out) && queued(pad, copies, up, false, out) && out.empty(),
              "a key whose down went to the game, given a place while held, sends both copies of its up there");
    }
    {
        // A key the mapping takes at its first copy: Android hears it was handled, and no second copy waits.
        Pad pad;
        Copies copies;
        std::vector<Touch> out;
        pad.set_mapping(m, 1, out);
        pad.set_window(1000, 500, 2, out);
        const KeyCopy a{3, android::kKeyA, android::kDown, 0, 10, 10};
        check(!queued(pad, copies, a, true, out) && out.size() == 1, "a key with a place is taken at its first copy");
        check(!copies.second(a), "and no second copy of it waits");
    }
    Copies copies;
    const KeyCopy k{3, android::kKeyX, android::kDown, 0, 10, 10};
    copies.first(k);
    check(!copies.second(KeyCopy{3, android::kKeyX, android::kDown, 1, 10, 60}), "a repeat of a key is no second copy of its down");
    check(!copies.second(KeyCopy{4, android::kKeyX, android::kDown, 0, 10, 10}), "nor is another controller's key");
    check(copies.second(k) && !copies.second(k), "a first copy has one second");
    // The input method took the key: its second copy never comes, and it goes once 16 more wait.
    copies.first(k);
    for (int i = 0; i < 16; ++i) copies.first(KeyCopy{3, android::kKeyY, android::kDown, 0, 100 + i, 100 + i});
    check(!copies.second(k), "a first copy whose second never came is let go");
    copies.first(k);
    copies.clear();
    check(!copies.second(k), "a queue that went leaves none waiting");
}

}  // namespace

int main() {
    mapping_cases();
    touch_cases();
    key_copies();
    // A file longer than any mapping is not read.
    Mapping m;
    check(parse(std::string(kMostText + 1, ' '), m) == "the mapping is longer than 16 KB", "a file over 16 KB is refused");
    check(parse(std::string(kMostText, ' '), m).empty(), "a file of 16 KB is read");
    // Its length goes by bytes: letters of three bytes each in a comment, fewer than 16384 of them, are too many.
    std::string korean = "landscape\na 0.5 0.5 #";
    while (korean.size() <= kMostText) korean += "\xea\xb0\x80";
    check(parse(korean, m) == "the mapping is longer than 16 KB", "a file over 16 KB in bytes is refused");
    // Times: a gesture's first finger, and each event's own.
    Pad pad;
    std::vector<Touch> out;
    parse("landscape\na 0.5 0.5\nb 0.1 0.1\n", m);
    pad.set_mapping(m, 1, out);
    pad.set_window(100, 50, 2, out);
    pad.key(96, true, 0, 10, out);
    pad.key(97, true, 0, 20, out);
    check(out.size() == 2 && out[1].down_time == 10 && out[1].time == 20, "a finger that joins keeps the gesture's first time");
    std::printf("%d checks\n", g_checks);
    if (g_failures == 0) std::printf("ALL CHECKS PASSED\n");
    return g_failures == 0 ? 0 : 1;
}
