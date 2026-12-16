// The render scale that follows the GPU (scale_follow.h).
#include "scale_follow.h"

#include "host.h"

#include <algorithm>
#include <iterator>

namespace arm32 {

namespace {

// The scales, highest first. Each leaves the GPU a quarter to a half fewer pixels than the one before.
constexpr int kSteps[] = {100, 85, 75, 67, 50};

// Of the time a frame has, the share that the GPU's work takes when it holds the frames up, and the most it may take at
// the larger size for a step up. Far enough apart that the same load does not ask for both.
constexpr double kFull = 0.85, kRoom = 0.70;
// And of the time between two frames: an app that keeps a lower rate of its own leaves the GPU idle for longer. A frame
// that missed a refresh waits for the next one, so this is less than the share above.
constexpr double kBusy = 0.65;
// The app's part takes at least this share of a frame's time where fewer pixels are to make a difference.
constexpr double kWorth = 0.35;
// More late frames than this, in percent, make a second one in which frames came late (as follow.cpp has it).
constexpr int kLatePercent = 3;
// Fewer frames than this say nothing: where they take a tenth of a second and more, more than a second is judged.
constexpr int kFewest = 10;

double share(std::int64_t part, std::int64_t of) { return of > 0 ? static_cast<double>(part) / static_cast<double>(of) : 0; }

}  // namespace

void ScaleFollow::restart() {
    start_ = gpu_ = window_ = period_ = gap_ = 0;
    frames_ = late_ = short_ = 0;
    // worth_ stays: until the next second is judged the last one is what is known, and heat goes on waiting for the scale.
    held_up_ = false;
    room_since_ = 0;
}

bool ScaleFollow::step(int to, std::int64_t now) {
    percent_.store(to, std::memory_order_relaxed);
    restart();
    // What was drawn at the old size still comes for a few frames: judged from the next second on.
    start_ = now;
    return true;
}

bool ScaleFollow::frame(const ScaledFrame& f, bool hot) {
    if (!start_) start_ = f.now - f.gap;
    // The least in the second: behind a GPU that is late no buffer is waited for, so this is the work alone.
    window_ = frames_ ? std::min(window_, f.window) : f.window;
    ++frames_;
    gpu_ += f.gpu;
    period_ += f.period;
    gap_ += f.gap;
    if (f.late) ++late_;
    if (f.now - start_ < kSecond || frames_ < kFewest) return false;
    // A second is over.
    const int frames = frames_, late = late_;
    const std::int64_t all = gpu_ + window_ * frames;
    const double of_period = share(all, period_), of_gap = share(all, gap_), drawing = share(gpu_, period_);
    const double gpu_ms = static_cast<double>(all) / frames / 1e6;
    start_ = f.now;
    gpu_ = window_ = period_ = gap_ = 0;
    frames_ = late_ = 0;
    const int at = percent();
    const auto here = std::find(std::begin(kSteps), std::end(kSteps), at);
    // Frames came late, and the GPU was busy for nearly all of the time.
    const bool full = late * 100 > frames * kLatePercent && of_period >= kFull && of_gap >= kBusy;
    worth_ = f.now >= futile_until_ && drawing >= kWorth;
    held_up_ = worth_ && full;
    short_ = held_up_ ? short_ + 1 : 0;
    // The last step down helped: what the GPU takes from now on is another scene's, and nothing to compare with.
    if (!held_up_) before_ = 0;
    if (g_stats) {
        log("stats: render scale %d %%: the GPU took %.1f ms a frame, %.0f %% of its time (%.0f %% for the app's part), %d of %d frames late", at,
            gpu_ms, of_period * 100, drawing * 100, late, frames);
    }
    if (hot) last_hot_ = f.now;
    // Hot: fewer pixels now, and again every half minute while that lasts, whether frames are late or not.
    if (hot && worth_ && at > kLeast && (!hot_at_ || f.now - hot_at_ >= 30 * kSecond)) {
        hot_at_ = f.now;
        before_ = 0;
        log("arm32: picture: the phone reports it is hot; the render scale goes to %d %%", here[1]);
        return step(here[1], f.now);
    }
    if (short_ >= 2 && before_ > 0 && gpu_ms > before_ * 0.97) {
        futile_until_ = f.now + kLongestWait;
        before_ = 0;
        log("arm32: picture: the GPU takes %.1f ms a frame, no less than before; the render scale goes back to %d %%", gpu_ms, here[-1]);
        return step(here[-1], f.now);
    }
    if (short_ >= 2 && at > kLeast) {
        // A step up that did not last: the next one waits longer. One that did: the waits start over.
        if (raised_at_) wait_ = f.now - raised_at_ < 3 * wait_ ? std::min(2 * wait_, kLongestWait) : kWait;
        raised_at_ = 0;
        before_ = gpu_ms;
        log("arm32: picture: the GPU takes %.1f ms a frame and frames come late; the render scale goes to %d %%", gpu_ms, here[1]);
        return step(here[1], f.now);
    }
    if (at >= kSteps[0]) return false;
    // All of the app's part taken to grow with the pixels, which is the most it can. The way to the window does not, and
    // has a wait in it where frames are early: the share that has to be left is for it.
    const double larger = static_cast<double>(here[-1]) / at;
    if (full || drawing * larger * larger > kRoom) {
        room_since_ = 0;
        return false;
    }
    if (!room_since_) room_since_ = f.now;
    if ((last_hot_ && f.now - last_hot_ < 60 * kSecond) || f.now - room_since_ < wait_) return false;
    raised_at_ = f.now;
    before_ = 0;
    log("arm32: picture: the GPU has room; the render scale goes to %d %%", here[-1]);
    return step(here[-1], f.now);
}

}  // namespace arm32
