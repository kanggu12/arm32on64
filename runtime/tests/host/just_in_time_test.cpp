// Checks the frames started just in time (src/just_in_time.cpp) on the build machine, with an app and a display the test
// plays:
//   c++ -std=c++20 -Isrc tests/host/just_in_time_test.cpp src/just_in_time.cpp -o just_in_time_test && ./just_in_time_test
#include "just_in_time.h"

#include <algorithm>
#include <cmath>
#include <cstdio>
#include <functional>
#include <random>
#include <string>
#include <vector>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what, const std::string& seen = "") {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s%s%s\n", what, seen.empty() ? "" : ": ", seen.c_str());
}

constexpr double kRefresh = 1000.0 / 60, kMargin = 4;  // ms; the margin as pacing.cpp has it
std::mt19937 g_random(7);
double one() { return std::uniform_real_distribution<double>(0, 1)(g_random); }

std::int64_t ns(double ms) { return static_cast<std::int64_t>(ms * 1e6); }

struct Work {
    double app, gpu;  // ms
};
struct Result {
    double delay = 0;  // ms from a frame's start, where the app reads its input, to the refresh that shows it: the mean
    int repeated = 0;  // refreshes that showed no new frame
    int dropped = 0;   // frames that no refresh showed
    std::string text() const { return std::to_string(delay) + " ms, " + std::to_string(repeated) + " repeated, " + std::to_string(dropped) + " dropped"; }
};

// `frames` frames of an app on a window with three buffers: the screen shows one, and a swap comes back once there is a
// free one. The GPU begins a frame after the one before it, and a frame that it is done with before a refresh is shown at
// that one, if none waits before it; a held frame is dropped where the next is due too. Every `misses` refreshes the display
// does not take a frame (0: it always does). `low`: as pacing.cpp does it with the setting. The first 400 frames are not
// counted.
Result play(int frames, bool low, int misses, const std::function<Work(int)>& work) {
    arm32::JustInTime jit;
    jit.restart(ns(kRefresh), ns(kRefresh));
    Result r;
    double start = 0, due = 0;               // when the frame starts, and when a held one has to be ready (0: not held)
    double done = 0, shown = 0, before = 0;  // the GPU's end of the last frame, the refresh that showed it, the one before
    bool was_held = false;
    int counted = 0;
    for (int i = 0; i < frames; ++i) {
        const Work w = work(i);
        const double at = start + w.app;
        done = std::max(at, done) + w.gpu;
        // The first refresh the frame could be ready for, as pacing.cpp sees it, and the one it gets.
        const double deadline = std::ceil((at + kMargin) / kRefresh) * kRefresh, ready = std::ceil(done / kRefresh);
        const bool held = due > 0, drops = held && was_held && std::max(ready, deadline / kRefresh) <= shown;
        was_held = held;
        if (!drops) before = shown;
        shown = drops ? shown : std::max(ready, shown + 1);
        if (misses && !drops && static_cast<long long>(shown) % misses == 0) ++shown;
        if (i > 400) {
            r.delay += shown * kRefresh - start;
            if (drops) ++r.dropped;
            else r.repeated += static_cast<int>(shown - before) - 1;
            ++counted;
        }
        // The swap comes back when the frame before it is on the screen, and a moment later.
        start = std::max(at, before * kRefresh + 0.3);
        if (!low) continue;
        const bool waited = shown * kRefresh > deadline + kRefresh / 2;
        if (held && (deadline > due + kRefresh / 2 || done > deadline)) jit.late(ns(w.app));
        // One frame in sixteen waited for its buffer, which is free at the refresh.
        const double told = i % 16 == 3 ? std::max(done, deadline - 0.1) : done;
        jit.shown(ns(w.app), ns(std::max(kMargin, told - at + kMargin / 4)), waited);
        due = 0;
        const double lead = static_cast<double>(jit.lead()) / 1e6, next = deadline + kRefresh;
        if (lead <= 0 || start >= next - static_cast<double>(jit.need()) / 1e6) continue;
        due = next;
        start = std::max(start, next - lead);
    }
    r.delay /= counted;
    return r;
}

// The same for frames that stay for `stays` refreshes and are paced: without the setting each starts 4 ms before the one
// before it is taken, and none waits for another. With `halves` the display takes frames at every second refresh only, and the
// first frame is made for one of the others.
Result play_paced(int frames, bool low, int stays, const std::function<Work(int)>& work, bool halves = false) {
    arm32::JustInTime jit;
    jit.restart(ns(stays * kRefresh), ns(kRefresh));
    Result r;
    double start = 0, due = 0, target = 0;  // the last: the refresh that the frame was for, and showed it if it was ready
    int counted = 0;
    for (int i = 0; i < frames; ++i) {
        const Work w = work(i);
        const double at = start + w.app, done = at + w.gpu;
        const double wanted = std::max(target + stays, std::ceil((at + kMargin) / kRefresh)), before = target;
        target = std::max(wanted, std::ceil(done / kRefresh));
        const double taken = halves && std::fmod(target, 2) == 0 ? target + 1 : target;
        if (i > 400) {
            r.delay += taken * kRefresh - start;
            r.repeated += static_cast<int>(target - before) - stays;
            ++counted;
        }
        start = std::max(at, target * kRefresh - kMargin);
        if (!low) continue;
        if (due > 0 && target * kRefresh > due + kRefresh / 2) jit.late(ns(w.app));
        jit.shown(ns(w.app), ns(std::max(kMargin, w.gpu + kMargin / 4)), taken > wanted);
        if (due > 0 && done <= wanted * kRefresh) target += jit.turn(static_cast<int>(taken - wanted), stays);
        due = 0;
        const double lead = static_cast<double>(jit.lead()) / 1e6, next = (target + stays) * kRefresh;
        if (lead <= 0 || start >= next - static_cast<double>(jit.need()) / 1e6) continue;
        due = next;
        start = std::max(start, next - lead);
    }
    r.delay /= counted;
    return r;
}

// Both ways, with the same work.
struct Both {
    Result normal, low;
    std::string text() const { return normal.text() + "; low: " + low.text(); }
};
Both both(int frames, const std::function<Work(int)>& work, int misses = 0) {
    Both b;
    g_random.seed(7);
    b.normal = play(frames, false, misses, work);
    g_random.seed(7);
    b.low = play(frames, true, misses, work);
    return b;
}

}  // namespace

int main() {
    {
        const Both b = both(6000, [](int) { return Work{2 + one(), 3 + one()}; });
        check(b.normal.repeated == 0 && b.low.repeated == 0, "a light app has no refresh without a new frame", b.text());
        check(b.normal.delay > 30 && b.low.delay < 17, "and its frames start a refresh before they are shown", b.text());
    }
    {
        // The compositor misses a refresh every ten seconds, which is nobody's fault.
        const Both b = both(6000, [](int) { return Work{2 + one(), 3 + one()}; }, 601);
        check(b.low.repeated <= b.normal.repeated && b.low.delay < 17, "a refresh that the display misses costs no second one", b.text());
    }
    {
        // Thirty frames a second on the same display, where there is time to wait for.
        Both b;
        const auto work = [](int i) { return Work{i % 200 == 150 ? 12.0 : 5 + one(), 6 + one()}; };
        b.normal = play_paced(6000, false, 2, work);
        b.low = play_paced(6000, true, 2, work);
        check(b.low.repeated <= 1 && b.normal.delay > 37 && b.low.delay < 24, "a frame that stays for two refreshes starts later than paced alone", b.text());
        const auto light = [](int) { return Work{1, 1}; };
        b.low = play_paced(6000, true, 2, light);
        check(b.low.repeated == 0 && b.low.delay > 16 && b.low.delay < 17, "and no later than a refresh before", b.text());
        b.low = play_paced(6000, true, 2, light, true);
        check(b.low.repeated == 0 && b.low.delay > 16 && b.low.delay < 17, "also where the display takes frames at every second refresh", b.text());
    }
    {
        // The app takes longer for a frame in two hundred.
        const Both b = both(6000, [](int i) { return Work{i % 200 == 150 ? 8.0 : 2 + one(), 3 + one()}; });
        check(b.low.repeated <= 1 && b.low.delay < b.normal.delay - 10, "an app that takes longer now and then is late once", b.text());
    }
    {
        // For as long as a refresh, every ten seconds: held frames come late then.
        const Both b = both(36000, [](int i) { return Work{i % 600 == 450 ? 15.0 : 2 + one(), 3 + one()}; });
        check(b.low.repeated <= 6 && b.low.delay <= b.normal.delay, "an app that takes a whole refresh at times is soon let alone", b.text());
    }
    {
        // The GPU does, which is learned from late frames.
        const Both b = both(36000, [](int i) { return Work{2 + one(), i % 200 == 150 ? 8.0 : 3 + one()}; });
        check(b.low.repeated <= 5 && b.low.delay < b.normal.delay - 10, "a GPU that does is late a few times in ten minutes", b.text());
    }
    {
        // The app and the GPU work at the same time, and a frame takes longer than a refresh.
        const Both b = both(6000, [](int) { return Work{11 + one(), 11 + one()}; });
        check(b.low.repeated <= b.normal.repeated && b.low.delay <= b.normal.delay + 0.01, "an app without room is let alone", b.text());
    }
    {
        // Just not enough room, whatever the spare.
        const Both b = both(36000, [](int) { return Work{4 + one(), one() < 0.1 ? 14.0 : 4.0}; });
        check(b.low.repeated <= b.normal.repeated + 12, "one that keeps coming late is held less and less", b.text());
    }
    {
        // The work grows in the middle.
        const Both b = both(6000, [](int i) { return Work{(i < 3000 ? 2 : 5) + one(), (i < 3000 ? 2 : 5) + one()}; });
        check(b.low.repeated <= 3, "a heavier scene costs a frame or two", b.text());
    }
    {
        arm32::JustInTime jit;
        jit.restart(16000000, 1000000);
        const auto frames = [&](int count, std::int64_t app, std::int64_t gpu, bool waited = false) {
            for (int i = 0; i < count; ++i) jit.shown(app, gpu, waited);
        };
        const auto is = [&](std::int64_t wanted, const char* what) {
            const std::int64_t lead = jit.lead();
            check(lead == wanted, what, std::to_string(lead));
        };
        frames(59, 1000000, 4000000);
        is(0, "too little known: at once");
        frames(1, 1000000, 4000000);
        is(7000000, "the app's work, the GPU's and the spare");
        jit.late(1000000);
        for (int i = 0; i < 30; ++i) is(0, "after a late frame thirty start at once");
        is(9000000, "and later ones with more to spare");
        {
            arm32::JustInTime other = jit;
            other.late(3000000);
            other.shown(3000000, 4000000, false);
            for (int i = 0; i < 120; ++i) other.lead();
            const std::int64_t lead = other.lead();
            check(lead == 11000000, "not where the app took longer than ever", std::to_string(lead));
        }
        jit.late(1000000);
        for (int i = 0; i < 120; ++i) is(0, "a hundred and twenty after the next");
        is(11000000, "with more still");
        frames(2400, 1000000, 4000000);
        is(10500000, "less again after a calm time");
        frames(1, 4000000, 4000000);
        is(13500000, "the app's longest counts");
        frames(299, 1000000, 4000000);
        is(13500000, "for three hundred frames");
        frames(1, 1000000, 4000000);
        is(10500000, "and no longer");
        frames(1, 12000000, 4000000);
        is(16000000, "never more than a frame stays");
        frames(300, 1000000, 4000000);
        frames(60, 1000000, 16000000);
        is(10500000, "the GPU's longest do not");
        frames(30, 1000000, 30000000, true);
        is(10500000, "nor do those of frames that waited");
        jit.restart(16000000, 1000000);
        is(0, "nothing known: at once");
        // A full queue from the start.
        frames(59, 1000000, 14000000, true);
        is(0, "a full queue is left alone at first");
        frames(1, 1000000, 4000000, true);
        is(16000000, "then a frame starts a refresh before it has to be ready");
        frames(59, 1000000, 4000000);
        is(16000000, "also with the queue empty");
        frames(1, 1000000, 4000000);
        is(7000000, "until the GPU's work is known");
        jit.restart(16000000, 1000000);
        frames(60, 1000000, 4000000, true);
        jit.late(1000000);
        for (int i = 0; i < 31; ++i) is(0, "a late one ends that");
        jit.restart(16000000, 1000000);
        frames(60, 1000000, 15000000);
        is(0, "a GPU without room");
        frames(59, 1000000, 4000000, true);
        is(0, "has none for a while");
        frames(1, 1000000, 4000000, true);
        is(16000000, "until it turns out to be quicker");
        check(jit.need() == 7000000, "with what it takes at the least", std::to_string(jit.need()));
        jit.restart(16000000, 8000000);
        frames(60, 1000000, 4000000);
        is(8000000, "never less than a refresh");
        jit.restart(16000000, 1000000);
        frames(200, 8000000, 8000000, true);
        is(0, "no room: the queue stays");
    }
    {
        // Which refreshes the frames are made for.
        arm32::JustInTime jit;
        const auto turns = [&](const char* what, int times, int by, int stays, int last) {
            int sum = 0;
            for (int i = 1; i < times; ++i) sum += jit.turn(by, stays);
            const int at = jit.turn(by, stays);
            check(sum == 0 && at == last, what, std::to_string(sum) + " and " + std::to_string(at));
        };
        turns("a frame taken when it was meant to stays there", 100, 0, 2, 0);
        turns("so does one behind a whole other", 100, 2, 2, 0);
        turns("and one of one refresh", 100, 1, 1, 0);
        turns("one between refreshes moves, if the last twelve were", 12, 1, 2, 1);
        turns("and then not again at once", 11, 1, 2, 0);
        turns("one in time starts that over", 1, 0, 2, 0);
        turns("so it stays", 11, 1, 2, 0);
        turns("one taken a refresh early moves to the next", 12, -1, 4, 3);
    }
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
