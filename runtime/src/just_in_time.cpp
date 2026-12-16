// When the app's next frame starts (just_in_time.h).
#include "just_in_time.h"

#include <algorithm>

namespace arm32 {

std::int64_t JustInTime::longest_app() const {
    return *std::max_element(app_.begin(), app_.begin() + static_cast<std::ptrdiff_t>(std::min(apps_, kSeen)));
}

std::int64_t JustInTime::usual(Times times, std::size_t count) {
    const auto seen = std::min(count, kSeen), most = seen * 3 / 4;
    const auto begin = times.begin();
    std::nth_element(begin, begin + static_cast<std::ptrdiff_t>(most), begin + static_cast<std::ptrdiff_t>(seen));
    return times[most];
}

void JustInTime::shown(std::int64_t app, std::int64_t gpu, bool waited) {
    app_[apps_++ % kSeen] = app;
    if (waited) {
        least_ = waits_ ? std::min(least_, gpu) : gpu;
        ++waits_;
        // What the GPU took before leaves no room, but that was a while ago.
        if (static_cast<std::size_t>(waits_) >= kEnough && need() >= period_) gpus_ = 0;
        // An app without room keeps its queue.
        if (waits_ >= kWaits && apps_ >= kEnough && gpus_ < kEnough && need() < period_) tries_ = true;
        return;
    }
    waits_ = 0;
    gpu_[gpus_++ % kSeen] = gpu;
    if (++in_time_ < calm_) return;
    // A calm time: half a millisecond less to spare, and a late frame counts as the first again.
    in_time_ = 0;
    spare_ = std::max(kLeast, spare_ - kMs / 2);
    next_rest_ = kRest;
}

void JustInTime::late(std::int64_t app) {
    tries_ = false;
    // Each time longer, as frames that keep coming late are not to be held at all.
    rest_ = next_rest_;
    next_rest_ = std::min(kLongRest, next_rest_ * 4);
    in_time_ = 0;
    calm_ = std::min(kLongCalm, calm_ * 2);
    // Longer than the app ever took is known from now on.
    if (!apps_ || app <= longest_app()) spare_ = std::min(kMost, spare_ + 2 * kMs);
}

int JustInTime::turn(int by, int stays) {
    // By whole frames, others were before it in the queue.
    const int off = (by % stays + stays) % stays;
    turns_ = off && off == off_ ? turns_ + 1 : 1;
    off_ = off;
    if (!off || turns_ < kTurns) return 0;
    turns_ = 0;
    return off;
}

std::int64_t JustInTime::lead() {
    if (rest_) {
        --rest_;
        return 0;
    }
    if (gpus_ < kEnough) return tries_ ? period_ : 0;
    return need() < period_ ? std::min(period_, std::max(refresh_, longest_app() + gpu() + spare_)) : 0;
}

}  // namespace arm32
