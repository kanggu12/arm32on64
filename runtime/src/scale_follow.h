// The render scale while the setting scale is "auto": lower where the GPU holds the frames up or the phone says it is hot,
// and higher again where there is room. pacing.cpp feeds it each frame whose times came, and own_frame.cpp draws the
// frames at the scale it says.
//
// Judged a second of frames at a time, ten frames at least. The GPU holds the frames up when its work on one takes nearly
// all the time that the frame has, while frames come late. An app that the CPU holds up gains nothing from fewer pixels,
// and neither does one that keeps a lower rate of its own, or whose frames are so light that enlarging them costs more.
// Two such seconds in a row take one step down, and heat takes one every half minute. A step up is taken after ten
// seconds in which the GPU held no frames up and would have had room for the larger frame too, and after twice as long
// each time that a step up did not last. Frames that come late for another reason keep the scale neither up nor down.
//
// A smaller frame has to be enlarged, which a slow GPU may take longer for than it saves: where a step down left a frame
// with as much work as before, it is taken back, and no other is tried for a while. Once frames are in time after a step,
// it helped: a heavier scene later on is no reason to take it back.
//
// Apart from pacing.cpp so that the build machine runs it as the state machine it is (tests/host/scale_follow_test.cpp):
// the clock is an argument. One thread at a time, as its caller's lock has it; the scale itself is read by any.
#pragma once

#include <atomic>
#include <cstdint>

namespace arm32 {

// A frame that was shown: all of it in nanoseconds.
struct ScaledFrame {
    std::int64_t now = 0;     // the monotonic clock
    std::int64_t gpu = 0;     // what the GPU took for what the app drew
    std::int64_t window = 0;  // and for its way to the window, with any wait for the screen to be done with the window's buffer
    std::int64_t period = 0;  // how long it was meant to stay on the screen
    std::int64_t gap = 0;     // since the frame before it
    bool late = false;        // it stayed for longer
};

class ScaleFollow {
public:
    // The frame's width and height in percent of the window's.
    int percent() const { return percent_.load(std::memory_order_relaxed); }
    // Counts a frame; true when the scale is another one from here on. `hot`: the phone says that it will slow down.
    bool frame(const ScaledFrame& f, bool hot);
    // Whether the scale goes lower before the frame rate does: while it can, where the GPU held the frames up in the last
    // second, and for heat unless its last second says that fewer pixels would make no difference.
    bool goes_first(bool hot) const { return ((hot && worth_) || held_up_) && percent() > kLeast; }
    // The second being judged starts over (a pause, a new window), the scale stays.
    void restart();

    static constexpr int kLeast = 50;

private:
    bool step(int to, std::int64_t now);

    std::atomic<int> percent_{100};
    // The second being judged.
    std::int64_t start_ = 0, gpu_ = 0, window_ = 0, period_ = 0, gap_ = 0;
    int frames_ = 0, late_ = 0;
    int short_ = 0;                   // seconds in a row in which the GPU held the frames up
    bool held_up_ = false;            // it did in the last one
    bool worth_ = true;               // the app's part took long enough in the last one for fewer pixels to matter, or none was judged
    double before_ = 0;               // what a frame took the GPU before the last step down, in ms (0: there is none to compare)
    std::int64_t futile_until_ = 0;   // no step down until then: the last one did not help
    std::int64_t room_since_ = 0;     // there was room for a larger frame since then (0: there is none)
    std::int64_t wait_ = kWait;       // how long there has to be, before the next step up
    std::int64_t raised_at_ = 0;      // the last step up
    std::int64_t hot_at_ = 0;         // the last step down for heat
    std::int64_t last_hot_ = 0;       // the last second that was hot

    static constexpr std::int64_t kSecond = 1000000000, kWait = 10 * kSecond, kLongestWait = 160 * kSecond;
};

}  // namespace arm32
