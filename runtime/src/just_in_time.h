// When the app's next frame starts while the setting latency is "low": as late as it can and still be ready, so that what
// it reads of the fingers on the screen is as new as it can be (pacing.cpp holds the app's thread until then).
//
// What a frame needs is known from the last ones: the longest that the app took in some seconds, what the GPU takes for
// most of them, and a spare. The GPU's longest does not say it: now and then the GPU waits for a buffer of the window to be
// free, and that wait is counted with its work. The spare stands for the rest. A frame that was held and then came late has
// the next ones start at once. It makes the spare larger too, unless the app just took longer than ever; the spare gets
// smaller again slowly, and the more slowly the more often that went wrong.
//
// No frame starts less than one refresh of the display before it has to be ready: on an emulator the compositor did not take
// some that were ready well before their composition.
//
// A compositor may take frames at some refreshes only, as where the window asks for half of the display's rate. Held frames that
// are made for the refreshes in between wait for the next one, all of them: they are then moved to those that it takes frames at.
//
// An app that fills its time by itself, with work or with a timer of its own, leaves no room to hold it: its frames start at
// once, as without the setting. One that does so only now and then has its frames start a whole refresh before they have to
// be ready, and less and less often when they come late all the same.
//
// An app that only the swap holds back keeps the window's queue full, every frame waits in it for a refresh or two, and
// the GPU for a buffer in most of them. How long the GPU takes is only known once frames are held and the queue is empty:
// until then they start a whole refresh before they have to be ready. The same goes for an app that was too slow before, as
// in its loading, once the GPU's shortest times in a full queue say that there is room.
//
// Apart from pacing.cpp so that the build machine runs it with a display it plays (tests/host/just_in_time_test.cpp). One
// thread at a time, as its caller's lock has it. Times in nanoseconds.
#pragma once

#include <array>
#include <cstddef>
#include <cstdint>

namespace arm32 {

class JustInTime {
public:
    // The app took `app` for a frame and the GPU was done with it `gpu` later. `waited`: it was shown later than it could
    // have been, behind others in the queue.
    void shown(std::int64_t app, std::int64_t gpu, bool waited);
    // A frame that was held, and that the app took `app` for, was not ready in time.
    void late(std::int64_t app);
    // How long before it has to be ready the next frame is to start; 0: at once, and it may queue up behind others.
    std::int64_t lead();
    // After a lead: how long before it has to be ready a frame can start at the latest and most often be ready.
    std::int64_t need() const { return usual(app_, apps_) + gpu() + spare_; }
    // A frame that was held and ready in time, and stays for `stays` refreshes, was taken `by` refreshes after the composition that
    // it was made for (less than 0: before it). How many refreshes later the frames from now on are to be made for; most often 0.
    int turn(int by, int stays);
    // What was learned is forgotten: a pause, a new window, another time that a frame stays on the screen (`period`) or that a
    // refresh takes.
    void restart(std::int64_t period, std::int64_t refresh) {
        *this = JustInTime{};
        period_ = period;
        refresh_ = refresh;
    }

private:
    static constexpr std::int64_t kMs = 1000000;
    static constexpr std::size_t kSeen = 300, kEnough = 60;  // the frames it goes by, and the fewest to go by
    static constexpr int kRest = 30, kLongRest = 36000;      // the frames that start at once after a late one
    static constexpr int kCalm = 600, kLongCalm = 36000;     // the frames in time before the spare gets smaller
    static constexpr int kWaits = 5;                         // frames in a row that waited: the queue has frames in it
    static constexpr int kTurns = 12;                        // frames in a row between refreshes: more than are on their way at once
    static constexpr std::int64_t kLeast = 3 * kMs / 2, kMost = 8 * kMs;  // the spare

    using Times = std::array<std::int64_t, kSeen>;
    // The longest of the app's, and what three of four of the last `count` times keep to.
    std::int64_t longest_app() const;
    static std::int64_t usual(Times times, std::size_t count);
    // What the GPU usually takes: while too little is known of that, what it takes at the least.
    std::int64_t gpu() const { return gpus_ < kEnough ? least_ : usual(gpu_, gpus_); }

    std::int64_t period_ = 0, refresh_ = 0;
    Times app_{}, gpu_{};            // of the last frames, and of the last that did not wait
    std::size_t apps_ = 0, gpus_ = 0;  // how many there were
    int rest_ = 0, next_rest_ = kRest;
    int in_time_ = 0, calm_ = kCalm;
    std::int64_t spare_ = 2 * kMs;
    int waits_ = 0;                  // frames in a row that waited
    std::int64_t least_ = 0;         // the GPU's shortest time in them: it takes no less
    bool tries_ = false;             // frames are held to see what the GPU takes
    int off_ = 0, turns_ = 0;        // how far from its refresh the last frame was taken, and for how many frames in a row
};

}  // namespace arm32
