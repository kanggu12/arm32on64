// Following the display's refresh rate (follow.h): the state machine pacing.cpp feeds at each swap.
#include "follow.h"

#include "host.h"

#include <algorithm>
#include <atomic>
#include <cmath>
#include <cstdint>
#include <cstdlib>
#include <vector>

namespace arm32 {

namespace {

using Nanos = std::int64_t;
constexpr Nanos kSecond = 1000000000;

float ms(Nanos n) { return static_cast<float>(static_cast<double>(n) / 1e6); }

// A check window falls short when more than 3 % of its frames stayed on screen a refresh too long: a phone's panel
// switches to the lower rates by itself, so a step down costs little, and an app that keeps its rate shows fewer.
constexpr int kLatePercent = 3;

// The rates the window asks for, highest first: the refresh rates phone panels offer, so that a step down is one the
// panel itself can switch to.
constexpr float kRates[] = {144, 120, 90, 72, 60};
// The pace check judges two seconds of frames at a time, and steps down after three short windows in a row: one short
// window is a hiccup (a load, the collector), three are the app not keeping up.
constexpr Nanos kCheckWindow = 2 * kSecond;
constexpr int kShortWindows = 3;
// ATHERMAL_STATUS_SEVERE: the phone itself says it will throttle.
constexpr int kThermalSevere = 3;
struct Follow {
    float candidate = 0;        // a display rate other than the one in use, seen lately
    Nanos candidate_since = 0;  // since when the display has been at it (0: none)
    std::vector<float> gaps;    // ms between the swaps of the current check window
    Nanos window_start = 0;
    int window_target = 0;      // the app's frame target during the current check window
    int short_windows = 0;      // check windows in a row that fell short
    int timing_misses = 0;      // swaps in a row without the compositor's timing
    int shown = 0;              // frames of the window whose time on screen came
    int shown_late = 0;         // of those, frames that stayed for more than one refresh
};
Follow g_follow;
std::atomic<float> g_followed_rate{60};
// What the window asks the display for: the highest of kRates at first, one lower with each step down.
std::atomic<float> g_window_rate{kRates[0]};
// The phone's own word on its temperature (follow_thermal), and when it last took a step down.
std::atomic<int> g_thermal_status{0};
Nanos g_thermal_step_at = 0;

}  // namespace

// The pace check's window and the wait for a new display rate start over (a new surface, a pause).
void follow_restart() {
    g_follow.gaps.clear();
    g_follow.window_start = 0;
    g_follow.shown = g_follow.shown_late = 0;
    g_follow.candidate_since = 0;
}

namespace {

// The frame rate for a display at `hz` when the window asks for `asked`: the refresh rate or the highest
// whole fraction of it that is not above that, so every frame stays for the same number of refreshes;
// `asked` itself when no such fraction is left at 60 fps or more (it then goes out unpaced).
float rate_for_display(double hz, float asked) {
    for (int n = 1; n <= 6; ++n) {
        const double r = hz / n;
        if (r < 57) break;
        if (r <= static_cast<double>(asked) * 1.03) return std::round(static_cast<float>(r));
    }
    return asked;
}

// The window asks for one step less than the frame rate in use (60 at the end, for good) and the frame
// rate follows at once as far as the panel's rate `hz` allows (0: not known). The caller then has the
// window ask, outside the lock.
bool step_down(const FollowHooks& h, double hz) {
    const float rate = g_followed_rate.load(std::memory_order_relaxed);
    float next = 60;
    for (float r : kRates) {
        if (r < rate) {
            next = r;
            break;
        }
    }
    g_window_rate.store(next, std::memory_order_relaxed);
    g_followed_rate.store(hz > 0 ? rate_for_display(hz, next) : next, std::memory_order_relaxed);
    h.rate_changed();
    g_follow.gaps.clear();
    g_follow.window_start = 0;
    g_follow.short_windows = 0;
    g_follow.shown = g_follow.shown_late = 0;
    g_follow.candidate_since = 0;
    return true;
}

// The pace check of follow_display. Returns true when the window has to ask the display again. Under the caller's
// lock (follow.h).
bool pace_check(const FollowHooks& h, Nanos now, Nanos gap, double hz) {
    Follow& f = g_follow;
    const float rate = g_followed_rate.load(std::memory_order_relaxed);
    // No lower rate to go to at 60 fps.
    const bool floor = rate <= 60;
    // The pace check runs while the app itself aims at least as high as the frame rate: an app that steps its own
    // target down (idle, a menu) makes fewer frames on purpose. A window in which the target changed mixes two paces:
    // it starts over (the count of short windows stays).
    const int target = h.app_target();
    if (target < rate || target != f.window_target) {
        f.gaps.clear();
        f.window_start = 0;
        f.window_target = target;
        return false;
    }
    if (!gap) return false;
    if (!f.window_start) {
        f.window_start = now - gap;
        f.shown = f.shown_late = 0;
    }
    f.gaps.push_back(ms(gap));
    if (now - f.window_start < kCheckWindow) return false;
    const std::size_t frames = f.gaps.size();
    const double fps = static_cast<double>(frames) * 1e9 / static_cast<double>(now - f.window_start);
    const float longest = *std::max_element(f.gaps.begin(), f.gaps.end());
    // Present times came for most of the frames: judge by them, else by the rate.
    const int shown = f.shown, late = f.shown_late;
    const bool seen = static_cast<std::size_t>(shown) * 2 >= frames;
    f.gaps.clear();
    f.window_start = 0;
    f.shown = f.shown_late = 0;
    // (A pause never gets here: it starts the window over, as a frame that stayed longer than kFollowPause does: a scene
    // being loaded is not judged.) Without present times, the rate the same share of late frames leaves.
    const bool fell_short = seen ? late * 100 > shown * kLatePercent : fps < rate * 0.97;
    f.short_windows = fell_short ? f.short_windows + 1 : 0;
    if (g_stats) {
        log("stats: frame rate check at %.0f fps (app target %d): %.1f fps, %d of %d frames shown late, longest %.0f ms%s",
            static_cast<double>(rate), target, fps, late, shown, static_cast<double>(longest), fell_short ? ", short" : "");
    }
    if (floor || f.short_windows < kShortWindows) return false;
    // Fewer pixels come first, where those are what takes the time.
    if (h.scale_first(false)) return false;
    log("arm32: frame rate: %.0f fps not kept (last 2 s: %.1f fps, %d of %d frames shown late); a step down",
        static_cast<double>(rate), fps, late, shown);
    return step_down(h, hz);
}

}  // namespace

// One swap of the window while following the display: `interval` is the display's refresh interval (0 when the
// compositor gave no timing), `gap` the time since the last swap (0 for the first). Returns true when the window has to
// ask the display again. Under the caller's lock (follow.h).
bool follow_display(const FollowHooks& h, Nanos now, Nanos interval, Nanos gap) {
    Follow& f = g_follow;
    const float asked = g_window_rate.load(std::memory_order_relaxed);
    if (!interval) {
        // Nothing to follow for two seconds' worth of swaps: 60 fps, the window asking for 60 Hz.
        if (asked <= 60 || ++f.timing_misses < 120) return false;
        log("arm32: frame rate: no compositor timing; 60 fps from now on");
        g_followed_rate.store(60, std::memory_order_relaxed);
        return step_down(h, 0);
    }
    f.timing_misses = 0;
    if (gap > kFollowPause) {
        follow_restart();
        gap = 0;
    }
    const float rate = g_followed_rate.load(std::memory_order_relaxed);
    const double hz = 1e9 / static_cast<double>(interval);
    // What this refresh rate makes the frame rate. A new one counts once it has held for a second, one
    // outside the usual list after five; below 60 Hz (a panel idling) none does.
    const float display = hz < 57 ? rate : rate_for_display(hz, asked);
    bool listed = false;
    for (float r : kRates) {
        if (std::fabs(display - r) < 0.5f) listed = true;
    }
    if (std::fabs(display - rate) < 0.5f) {
        f.candidate_since = 0;
        // 60 fps is as low as this goes, on a panel that went on refreshing faster than the window asked (it was asked
        // for 90 and stays at 120). Ask for 60 itself: the panel may have that, and every late frame costs less there.
        if (rate <= 60 && asked > 61 && hz > 61) {
            g_window_rate.store(60, std::memory_order_relaxed);
            log("arm32: frame rate: 60 fps on a %.0f Hz panel; asking it for 60 Hz", hz);
            return true;
        }
    } else if (!f.candidate_since || std::fabs(display - f.candidate) >= 0.5f) {
        f.candidate = display;
        f.candidate_since = now;
    } else if (now - f.candidate_since >= (listed ? kSecond : 5 * kSecond)) {
        f.candidate_since = 0;
        g_followed_rate.store(display, std::memory_order_relaxed);
        // Not paced any more at the new rate: the app's cap is the rate again at its next turn (unity.cpp), not twice
        // it for another second.
        h.rate_changed();
        f.gaps.clear();
        f.window_start = 0;
        f.short_windows = 0;
        f.shown = f.shown_late = 0;
        log("arm32: frame rate %.0f fps, the display at %.0f Hz", static_cast<double>(display), hz);
        return false;
    }
    // Hot, as the phone itself says: a step down now and every half minute while that lasts.
    if (rate > 60 && follow_hot() && now - g_thermal_step_at >= 30 * kSecond && !h.scale_first(true)) {
        g_thermal_step_at = now;
        log("arm32: frame rate: the phone reports it is hot; a step down from %.0f fps", static_cast<double>(rate));
        return step_down(h, hz);
    }
    return pace_check(h, now, gap, hz);
}

void follow_note_shown(Nanos at, bool late) {
    // Swapped in the check window that is open, if one is: a frame of a window that started over says nothing of this one.
    if (!g_follow.window_start || at < g_follow.window_start) return;
    ++g_follow.shown;
    if (late) ++g_follow.shown_late;
}

void follow_thermal(int status) { g_thermal_status.store(status, std::memory_order_relaxed); }

bool follow_hot() { return g_thermal_status.load(std::memory_order_relaxed) >= kThermalSevere; }

void follow_scaled() {
    follow_restart();
    g_follow.short_windows = 0;
}

void follow_reset() {
    g_follow = Follow{};
    g_followed_rate.store(60, std::memory_order_relaxed);
    g_window_rate.store(kRates[0], std::memory_order_relaxed);
    g_thermal_status.store(0, std::memory_order_relaxed);
    g_thermal_step_at = 0;
}

float followed_frame_rate() { return g_followed_rate.load(std::memory_order_relaxed); }

float followed_window_rate() { return g_window_rate.load(std::memory_order_relaxed); }

}  // namespace arm32
