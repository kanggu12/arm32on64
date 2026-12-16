// Checks following the display (src/follow.cpp) on the build machine, with a display and an app the test plays:
//   c++ -std=c++20 -Isrc tests/host/follow_test.cpp src/follow.cpp -o follow_test && ./follow_test
//
// A phone's 120 Hz panel steps down to 90, 72 and 60 as it follows what the window asks (3 % of frames late make a
// window short), a panel that stays at 120 Hz goes to 60 and is asked for it, the phone's own word that it is hot steps
// down every half minute, an app that aims lower than the frame rate is not judged, and a display that gives no timing
// ends at 60.
#include "follow.h"

#include <algorithm>
#include <cmath>
#include <cstdarg>
#include <cstdint>
#include <cstdio>
#include <string>
#include <utility>
#include <vector>

// host.h's stats switch and log, which follow.cpp writes to: the log kept, for the checks that read it.
namespace arm32 {
bool g_stats = false;
std::vector<std::string> g_log;
void log(const char* fmt, ...) {
    char line[512];
    va_list ap;
    va_start(ap, fmt);
    std::vsnprintf(line, sizeof line, fmt, ap);
    va_end(ap);
    g_log.push_back(line);
}
}  // namespace arm32

namespace {

using arm32::followed_frame_rate;
using arm32::followed_window_rate;
using arm32::FollowHooks;

constexpr std::int64_t kSecond = 1000000000;

int g_checks = 0, g_failures = 0;

// One check: its name, and what was seen when it did not hold.
void check(bool ok, const std::string& what, const std::string& seen = "") {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s%s%s\n", what.c_str(), seen.empty() ? "" : ": ", seen.c_str());
}

// What the runtime around it answers, as the test sets it: the app aims high; changes of rate counted.
int g_target = 1000;
int g_rate_changes = 0;
bool g_scale_first = false;
const FollowHooks kHooks{
    [] { return g_target; },
    [] { ++g_rate_changes; },
    [](bool) { return g_scale_first; },
};

// A display and an app: frames at the followed rate on the display's refreshes, a share of them shown a refresh late.
// A panel can follow what the window asks, as Android's switch when they have that rate.
struct Play {
    std::int64_t now = 100 * kSecond;  // the monotonic clock, far from 0
    double hz = 60;                    // the display's refresh rate
    bool timing = true;                // the compositor gives the refresh interval
    bool panel_follows = false;        // the panel goes to the rate the window asks for
    int late_per_100 = 0;              // frames shown late, of each hundred
    long frame = 0;
    // Each change of the frame rate and of the window's ask, with when.
    std::vector<std::pair<std::int64_t, float>> rates, asks;

    // `seconds` of frames.
    void run(double seconds) {
        const std::int64_t until = now + static_cast<std::int64_t>(seconds * 1e9);
        while (now < until) {
            const auto interval = static_cast<std::int64_t>(std::llround(1e9 / hz));
            // A frame stays for as many whole refreshes as the rate makes, one at least.
            const long long per = std::max(1LL, std::llround(hz / static_cast<double>(followed_frame_rate())));
            const std::int64_t gap = interval * per;
            now += gap;
            const float rate = followed_frame_rate(), ask = followed_window_rate();
            const bool ask_again = arm32::follow_display(kHooks, now, timing ? interval : 0, gap);
            // Its time on screen came, as a phone's present time says.
            arm32::follow_note_shown(now, frame % 100 < late_per_100);
            ++frame;
            if (followed_frame_rate() != rate) rates.emplace_back(now, followed_frame_rate());
            if (followed_window_rate() != ask) asks.emplace_back(now, followed_window_rate());
            // The window asks the display again: a panel that follows goes there.
            if (ask_again && panel_follows) hz = followed_window_rate();
        }
    }
};

// A run from the state a start finds, the test's answers back at their own.
Play fresh(double hz) {
    arm32::follow_reset();
    arm32::g_log.clear();
    g_target = 1000;
    g_rate_changes = 0;
    g_scale_first = false;
    Play p;
    p.hz = hz;
    return p;
}

// Seconds between two times of the clock.
double seconds(std::int64_t from, std::int64_t to) { return static_cast<double>(to - from) / 1e9; }

std::string rate_text(float r) {
    char text[32];
    std::snprintf(text, sizeof text, "%.2f", static_cast<double>(r));
    return text;
}

// A 120 Hz panel that goes to the rate its window asks for: 120, then 90, 72 and 60, three short windows each.
void panel_follows() {
    Play p = fresh(120);
    p.panel_follows = true;
    // The window asks for 144 at first; the panel stays at 120, which counts once it has held for a second.
    p.run(2);
    check(std::fabs(followed_frame_rate() - 120) < 0.01f && std::fabs(followed_window_rate() - 144) < 0.01f, "120 fps on a 120 Hz panel",
          rate_text(followed_frame_rate()));
    // 2 % late: under the 3 % that makes a window short.
    p.late_per_100 = 2;
    p.run(20);
    check(std::fabs(followed_frame_rate() - 120) < 0.01f, "2 % of frames late: no step down", rate_text(followed_frame_rate()));
    p.late_per_100 = 5;
    // Three windows short at each rate, and a second for the panel's new rate to count.
    p.run(9);
    check(std::fabs(followed_window_rate() - 90) < 0.01f && std::fabs(followed_frame_rate() - 90) < 0.01f, "then 90 asked and followed",
          rate_text(followed_window_rate()) + " asked, " + rate_text(followed_frame_rate()));
    p.run(9);
    check(std::fabs(followed_window_rate() - 72) < 0.01f && std::fabs(followed_frame_rate() - 72) < 0.01f, "then 72",
          rate_text(followed_window_rate()) + " asked, " + rate_text(followed_frame_rate()));
    p.run(9);
    check(std::fabs(followed_window_rate() - 60) < 0.01f && std::fabs(followed_frame_rate() - 60) < 0.01f, "then 60",
          rate_text(followed_window_rate()) + " asked, " + rate_text(followed_frame_rate()));
    // 60 is as low as it goes.
    p.run(30);
    check(std::fabs(followed_frame_rate() - 60) < 0.01f, "nothing below 60", rate_text(followed_frame_rate()));
    // The asks in order: 90, 72, 60, each once.
    std::vector<float> asked;
    for (const auto& a : p.asks) asked.push_back(a.second);
    check(asked == std::vector<float>({90, 72, 60}), "the window asked 90, 72, 60 in turn");
    // Every step down tells the runtime (pacing stops, the app's cap follows), and so does a new panel rate taken up.
    check(g_rate_changes >= 3, "each step down told", std::to_string(g_rate_changes));
}

// A panel that stays at 120 Hz whatever the window asks: 90 asked, which the panel's whole fractions make 60, and then
// the panel asked for 60 itself.
void panel_stays() {
    Play p = fresh(120);
    p.run(2);
    p.late_per_100 = 5;
    p.run(9);
    check(std::fabs(followed_frame_rate() - 60) < 0.01f, "panel at 120: 60 fps after the step", rate_text(followed_frame_rate()));
    check(std::fabs(followed_window_rate() - 60) < 0.01f, "panel at 120: the panel asked for 60", rate_text(followed_window_rate()));
}

// The step after three short windows of 2 s: not sooner, not much later.
void step_timing() {
    Play p = fresh(120);
    p.panel_follows = true;
    p.run(2);
    p.late_per_100 = 5;
    const std::int64_t from = p.now;
    p.run(10);
    check(!p.asks.empty(), "a step down when 5 % are late");
    if (!p.asks.empty()) {
        const double after = seconds(from, p.asks[0].first);
        check(after > 5.9 && after < 8.1, "the step after three windows of 2 s", std::to_string(after) + " s");
    }
}

// Frames with fewer pixels come before a lower rate, for late frames and for heat.
void scale_goes_first() {
    Play p = fresh(120);
    p.panel_follows = true;
    p.run(2);
    g_scale_first = true;
    p.late_per_100 = 5;
    p.run(20);
    check(p.asks.empty(), "the rate stays while the scale can go lower");
    arm32::follow_thermal(3);
    p.run(40);
    check(p.asks.empty(), "hot too");
    arm32::follow_thermal(0);
    // The scale has gone as low as it goes: what came late before that does not count.
    arm32::follow_scaled();
    g_scale_first = false;
    const std::int64_t from = p.now;
    p.run(10);
    check(!p.asks.empty() && seconds(from, p.asks[0].first) > 5.9, "then the rate, after three windows of its own");
}

// The phone hot (thermal status SEVERE): a step down at once and every half minute while it lasts, down to 60.
void hot() {
    Play p = fresh(120);
    p.panel_follows = true;
    p.run(2);
    arm32::follow_thermal(3);
    p.run(100);
    std::vector<float> asked;
    for (const auto& a : p.asks) asked.push_back(a.second);
    check(asked == std::vector<float>({90, 72, 60}), "hot: the window asked 90, 72, 60");
    if (p.asks.size() == 3) {
        const double first = seconds(p.asks[0].first, p.asks[1].first), second = seconds(p.asks[1].first, p.asks[2].first);
        check(first >= 30 && first < 30.1 && second >= 30 && second < 30.1, "hot: a step every 30 s",
              std::to_string(first) + " s, " + std::to_string(second) + " s");
    }
    check(std::fabs(followed_frame_rate() - 60) < 0.01f, "hot: 60 fps at the end", rate_text(followed_frame_rate()));
    // Cool again: nothing steps back up until the app starts again.
    arm32::follow_thermal(0);
    p.run(60);
    check(std::fabs(followed_frame_rate() - 60) < 0.01f, "cool again: stays at 60 until the next start");
}

// The app aiming lower than the frame rate (it steps down by itself, idle): nothing is checked meanwhile.
void app_aims_lower() {
    Play p = fresh(120);
    p.run(2);
    g_target = 60;
    p.late_per_100 = 20;
    p.run(20);
    check(std::fabs(followed_frame_rate() - 120) < 0.01f, "the app aiming at 60: no check, no step", rate_text(followed_frame_rate()));
}

// A compositor that gives no refresh interval: two seconds' worth of swaps, then 60 fps and the window asked for 60.
void no_timing() {
    Play p = fresh(120);
    p.timing = false;
    p.run(3);
    check(std::fabs(followed_frame_rate() - 60) < 0.01f && std::fabs(followed_window_rate() - 60) < 0.01f, "no timing: 60 fps, 60 asked",
          rate_text(followed_frame_rate()) + ", " + rate_text(followed_window_rate()));
}

// A pause (a load) longer than kFollowPause between swaps starts the check over: late frames before it do not add up
// with late frames after it.
void pause_starts_over() {
    Play p = fresh(120);
    p.run(2);
    p.late_per_100 = 5;
    // Two short windows, a pause, then two more: never three in a row.
    p.run(4.1);
    p.now += kSecond;
    p.late_per_100 = 0;
    p.run(2.1);
    p.late_per_100 = 5;
    p.run(4.1);
    check(std::fabs(followed_frame_rate() - 120) < 0.01f, "short windows around a good one do not step down", rate_text(followed_frame_rate()));
}

}  // namespace

int main() {
    panel_follows();
    panel_stays();
    step_timing();
    scale_goes_first();
    hot();
    app_aims_lower();
    no_timing();
    pause_starts_over();
    if (g_failures) {
        std::printf("%d of %d checks FAILED\n", g_failures, g_checks);
        return 1;
    }
    std::printf("%d checks\nALL CHECKS PASSED\n", g_checks);
    return 0;
}
