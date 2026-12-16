// Checks the render scale that follows the GPU (src/scale_follow.cpp) on the build machine, with a GPU and an app that the
// test plays:
//   c++ -std=c++20 -Isrc tests/host/scale_follow_test.cpp src/scale_follow.cpp -o scale_follow_test && ./scale_follow_test
#include "scale_follow.h"

#include <algorithm>
#include <cstdarg>
#include <cstdio>
#include <string>
#include <utility>
#include <vector>

// host.h's stats switch and log, which scale_follow.cpp writes to.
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

constexpr std::int64_t kSecond = 1000000000;

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what, const std::string& seen = "") {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s%s%s\n", what, seen.empty() ? "" : ": ", seen.c_str());
}

// An app and a GPU: the GPU's work on a frame is a part that stays and one that goes with the pixels, the app's a time on
// the CPU, and a frame is out at the first refresh after both are done.
struct Play {
    arm32::ScaleFollow scale;
    std::int64_t now = 100 * kSecond;
    double refresh = 16.667;   // ms
    double period = 16.667;    // ms a frame is meant to stay
    double fixed = 1, pixels = 5, cpu = 4;  // ms; `pixels` at 100 percent
    double filters = 0;        // ms the GPU takes for the frame's way to the window
    double enlarging = 0;      // and more than that for one with fewer pixels
    bool hot = false;
    double hitch = 0;          // a frame stays a refresh longer every so many seconds, for a reason that is not the GPU's
    std::int64_t hitched = 0;
    std::vector<std::pair<std::int64_t, int>> steps;

    void run(double seconds) {
        const std::int64_t until = now + static_cast<std::int64_t>(seconds * 1e9);
        double behind = 0;  // ms the frames are behind their refreshes: the GPU goes from one to the next
        while (now < until) {
            const double size = scale.percent() / 100.0, gpu = fixed + pixels * size * size;
            const double way = filters + (scale.percent() < 100 ? enlarging : 0);
            const double work = std::max(gpu + way, cpu);
            // On time while the work fits; else a refresh more each time that what is missing adds up to one.
            double stays = period;
            if (work > period) behind += work - period;
            bool late = false;
            while (behind >= refresh) {
                behind -= refresh;
                stays += refresh;
                late = true;
            }
            if (hitch > 0 && static_cast<double>(now - hitched) >= hitch * 1e9) {
                hitched = now;
                stays += refresh;
                late = true;
            }
            const auto gap = static_cast<std::int64_t>(stays * 1e6);
            now += gap;
            // A frame that is early waits for a buffer of the window's, until the refresh after.
            const double window = way + (late || behind > 0 ? 0 : refresh);
            if (scale.frame({now, static_cast<std::int64_t>(gpu * 1e6), static_cast<std::int64_t>(window * 1e6), static_cast<std::int64_t>(period * 1e6), gap, late}, hot)) {
                steps.emplace_back(now, scale.percent());
            }
        }
    }
    std::string seen() const {
        std::string s = "at " + std::to_string(scale.percent()) + " after";
        for (const auto& [when, to] : steps) s += " " + std::to_string((when - 100 * kSecond) / 1000000) + "ms:" + std::to_string(to);
        return s;
    }
};

}  // namespace

int main() {
    {
        Play p;
        p.run(60);
        check(p.steps.empty(), "a GPU with room keeps the full size", p.seen());
    }
    {
        // 22 ms a frame at the full size; 15.6 at 85 percent fits.
        Play p;
        p.pixels = 21;
        p.run(1.5);
        check(p.steps.empty() && p.scale.goes_first(false), "one second held up is not enough, and the rate waits", p.seen());
        p.run(20);
        check(p.scale.percent() == 85 && p.steps.size() == 1, "one step where one is enough", p.seen());
        check(!p.steps.empty() && p.steps[0].first - 100 * kSecond < 4 * kSecond, "within four seconds", p.seen());
        check(!p.scale.goes_first(false), "then the rate need not wait");
        p.run(300);
        check(p.steps.size() == 1, "and it stays there: the GPU would not have room at 100", p.seen());
    }
    {
        Play p;
        p.pixels = 60;
        p.run(30);
        check(p.scale.percent() == 50 && p.steps.size() == 4, "down to 50 a step at a time", p.seen());
        p.run(30);
        check(p.scale.percent() == 50 && !p.scale.goes_first(false), "no lower than that, and the rate goes next", p.seen());
        check(p.steps.size() > 1 && p.steps[1].second == 75, "85 and then 75", p.seen());
        // The heavy scene is over.
        p.pixels = 6;
        p.run(9);
        check(p.scale.percent() == 50, "not up at once", p.seen());
        p.run(60);
        check(p.scale.percent() == 100 && p.steps.size() == 8, "up again a step at a time", p.seen());
    }
    {
        // The app's part alone would fit, the filters after it do not.
        Play p;
        p.pixels = 12;
        p.filters = 6;
        p.run(20);
        check(p.scale.percent() == 85, "the filters' work counts", p.seen());
    }
    {
        // A light app whose frames the GPU takes longer to enlarge than to draw.
        Play p;
        p.pixels = 3;
        p.filters = 15;
        p.run(30);
        check(p.steps.empty() && !p.scale.goes_first(false), "fewer pixels do not help the filters", p.seen());
        p.hot = true;
        p.run(30);
        check(p.steps.empty() && !p.scale.goes_first(true), "nor against heat", p.seen());
    }
    {
        // Enlarging takes the GPU longer than the smaller frame saves.
        Play p;
        p.pixels = 18;
        p.enlarging = 8;
        p.run(150);
        check(p.scale.percent() == 100 && p.steps.size() == 2, "a step down that does not help is taken back", p.seen());
        check(!p.scale.goes_first(false), "and the rate goes next");
    }
    {
        // The CPU holds the frames up: 25 ms of it, 6 of the GPU.
        Play p;
        p.cpu = 25;
        p.run(60);
        check(p.steps.empty() && !p.scale.goes_first(false), "fewer pixels do not help a CPU", p.seen());
    }
    {
        // An app that keeps 30 fps of its own on a screen at 60, with 15 ms of work for the GPU.
        Play p;
        p.pixels = 14;
        p.refresh = p.period = 16.667;
        p.cpu = 33;
        p.run(60);
        check(p.steps.empty(), "an app with a lower rate of its own is left alone", p.seen());
    }
    {
        // Paced to two refreshes of 8.3 ms, with 18 ms for the GPU: a frame that misses takes a third one.
        Play p;
        p.refresh = 8.333;
        p.pixels = 17;
        p.run(20);
        check(p.scale.percent() == 85, "a frame paced to two refreshes", p.seen());
    }
    {
        // Heavy now and then: a load that each step up brings back.
        Play p;
        p.pixels = 21;
        p.run(10);
        int ups = 0;
        for (int i = 0; i < 40; ++i) {
            // Light at the smaller size for as long as it takes to go up, and heavy again right after.
            p.pixels = p.scale.percent() == 100 ? 21 : 8;
            const std::size_t before = p.steps.size();
            p.run(15);
            for (std::size_t k = before; k < p.steps.size(); ++k) ups += p.steps[k].second == 100;
        }
        check(ups >= 2 && ups <= 8, "steps up that do not last come further and further apart", std::to_string(ups) + " in ten minutes, " + p.seen());
    }
    {
        Play p;
        p.pixels = 10;
        p.hot = true;
        p.run(1.1);
        check(p.scale.percent() == 85, "hot: a step within a second", p.seen());
        p.run(1.1);
        check(p.scale.goes_first(true) && !p.scale.goes_first(false), "hot: the rate waits for the scale");
        p.run(27);
        check(p.scale.percent() == 85, "hot: the next not before half a minute", p.seen());
        p.run(75);
        check(p.scale.percent() == 67, "hot: down to where the app's part is small", p.seen());
        check(!p.scale.goes_first(true), "hot: the rate goes next");
        p.hot = false;
        p.run(25);
        check(p.scale.percent() == 67, "cool again: not up at once", p.seen());
        p.run(200);
        check(p.scale.percent() == 100, "but in time", p.seen());
    }
    {
        // A step down that helped is compared with nothing later on: the next heavy scene is only heavier.
        Play p;
        p.pixels = 18;
        p.run(30);
        check(p.scale.percent() == 85, "the first scene", p.seen());
        p.pixels = 13;
        p.run(60);
        p.pixels = 27;
        p.run(20);
        check(p.scale.percent() == 75, "a heavier scene takes a step down and none up", p.seen());
    }
    {
        // At 30 fps one late frame is more than three in a hundred of a second's.
        Play p;
        p.period = 33.333;
        p.pixels = 110;
        p.run(40);
        check(p.scale.percent() == 50, "a heavy scene at 30 fps", p.seen());
        p.pixels = 3;
        p.hitch = 8;
        p.run(90);
        check(p.scale.percent() == 100, "up again, though a frame is late now and then", p.seen());
    }
    {
        // Frames that the CPU keeps late all the time say nothing of the GPU's room either.
        Play p;
        p.pixels = 12;
        p.cpu = 22;
        p.hot = true;
        p.run(150);
        check(p.scale.percent() < 100, "heat goes by the GPU's work, also where the CPU is slow", p.seen());
        p.hot = false;
        p.pixels = 3;
        p.run(300);
        check(p.scale.percent() == 100, "and the scale comes back", p.seen());
    }
    {
        // The frame rate waits for the scale in between its steps too, before the next second is judged.
        Play p;
        p.pixels = 10;
        p.hot = true;
        check(p.scale.goes_first(true), "hot from the start: the scale first");
        while (p.steps.empty()) p.run(0.01);
        check(p.scale.goes_first(true), "hot: the rate does not go down right behind the scale");
        p.scale.restart();
        check(p.scale.goes_first(true), "nor after a pause");
    }
    {
        // So slow that a second has only a few frames.
        Play p;
        p.pixels = 400;
        p.run(60);
        check(p.scale.percent() == 50, "six frames a second", p.seen());
    }
    {
        // A pause in the middle of a second that was held up: what came before it does not count.
        Play p;
        p.pixels = 21;
        p.run(1.5);
        p.now += 5 * kSecond;
        p.scale.restart();
        p.run(1.5);
        check(p.steps.empty(), "a pause starts over", p.seen());
    }
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
