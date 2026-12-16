// Frame pacing for the app's window: every frame stays on screen for the same number of refreshes.
//
// An app that holds its frame rate with a timer, as Unity's targetFrameRate does, runs out of step
// with a display that refreshes several times per frame: on a 120 Hz panel a 60 fps frame stays
// for two refreshes or three, which looks like judder. Here the swap paces the frames instead, the
// way Android's frame pacing library (Swappy) does:
//
// - The compositor's timing (EGL_ANDROID_get_frame_timestamps) gives the refresh interval, the
//   next deadline for a buffer to make a composition, and how long a composition takes to reach
//   the screen.
// - Each frame is meant for the refresh n refreshes after the frame before, n being the refresh
//   rate over the app frame rate, and asks the compositor to show it then
//   (EGL_ANDROID_presentation_time), so a frame that is ready early still waits its turn. A frame
//   too late for its refresh takes the next one it can make, and the frames after it follow on
//   from there.
// - After the swap the thread waits until shortly before that frame's composition deadline, so the
//   next frame starts with all of its n refreshes ahead of it and never queues behind another one
//   (which would add latency).
//
// Only n of 2 or more is paced. With one refresh per frame (the window asks the display for the
// app frame rate, and it usually switches) there is nothing to even out: measured on a 120 Hz
// phone, an app's own limiter kept 99.8 % of the frames one refresh apart, at 60 Hz and at 120 Hz.
//
// With the latency setting at "low" the app's thread is held after the swap, of a paced frame for longer than that: the
// next frame starts as late as it can and still be ready for its own deadline (just_in_time.h), so that the app reads its
// input that much later. A frame that was held so has a presentation time, also where it stays for one refresh: should the
// display miss one, the compositor then shows the newest frame that is due, and they do not queue up.
//
// While pacing, swaps use interval 1, so no swap replaces a frame still in the queue; otherwise
// the interval the app asked for stands. A Unity app's own limiter is set above the app frame rate
// meanwhile (unity.cpp), so this is the only one. On Android 13 and later each frame's work time
// goes to the performance hint API (ADPF), which raises the CPU clock before frames run late
// instead of after. For an unpaced frame that is the time between its swaps less what the thread
// slept in nanosleep (the app's own limiter waiting, which is not work).
//
// The frame rate follows the display when the framerate and unityfps settings are both "auto" and
// the app's cap can be set and its target read (framerate.h). The app's window asks for the highest
// rate there is any use for (144 Hz); whatever the panel then runs at decides, once that has held for
// a second (five for a rate outside the usual list), so a short switch (an adaptive panel's) changes
// nothing. The frame rate is the refresh rate, or a whole fraction of it when the window has come to
// ask for less: 72 fps on a panel that stays at 144 Hz. A pause over 100 ms (a load, the app away, a
// new surface) starts the waits over.
//
// Above 60 fps the pace is checked every two seconds while the app itself aims that high (an app
// may step its own target down when idle). It goes by what the screen showed: a window falls short
// when more than 3 % of the frames stayed on screen for more than one refresh (at 110 fps on a
// 120 Hz panel, 7 % did; at 120, 0.1 %). The gaps between swaps say little: on one phone a fifth of
// them were half a refresh off while every frame still got its own refresh. Only a device that does
// not report present times is judged by the rate frames came at (under 97 % falls short). Three
// short windows without a good one between take one step down the list (144, 120, 90, 72, 60): the
// window asks for that, and the panel follows if it can. So does the phone's own word that it is hot
// (thermal status SEVERE or worse), every half minute while that lasts. Nothing steps back up until
// the app starts again, and at 60 fps there is nothing left to check.
//
// The display-following state machine (the frame rate, what the window asks for, the steps down) is
// follow.cpp's, which the build machine tests on its own; this file feeds it each swap and each frame shown.
//
// With the scale setting at "auto" each frame's times also go to scale_follow.cpp, which lowers the render scale before
// the frame rate takes a step down where the GPU is what holds the frames up. What the GPU took for the app's frame is the
// time from the end of its drawing, or from the GPU's last work on the frame before where that came later, to the end of
// the GPU's work on it (gpu_fence.h): less than all of it where the driver gave the GPU some before the frame was done, but
// not where frames queue up for the GPU, which is the case that counts. The work from there to the window is told apart,
// because it may wait for a buffer that the screen is done with.
//
// The pacing setting off turns the pacing off. Three test aids (README.md): adpf=off leaves the
// performance hints out, slowframe=<ms> stretches every frame, to try the steps down as on a
// slower phone, and slowgpu=<ms> does the same as if the GPU took that long, which fewer pixels shorten.
#include "pacing.h"
#include "follow.h"

#include "framerate.h"
#include "host.h"
#include "just_in_time.h"
#include "own_frame.h"
#include "scale_follow.h"
#include "settings.h"

#include <EGL/eglext.h>
#include <algorithm>
#include <atomic>
#include <cerrno>
#include <cmath>
#include <deque>
#include <dlfcn.h>
#include <cstdlib>
#include <mutex>
#include <string>
#include <time.h>
#include <unistd.h>
#include <unordered_set>
#include <utility>
#include <vector>

namespace arm32 {

namespace {

using Nanos = std::int64_t;
constexpr Nanos kSecond = 1000000000;
// How long before a composition deadline a frame has to reach the swap: the swap itself, the GPU
// finishing the frame and the buffer travelling to the compositor.
constexpr Nanos kMargin = 4000000;
// eglPresentationTimeANDROID's value for "no presentation time": the window's
// NATIVE_WINDOW_TIMESTAMP_AUTO, the time of the swap itself.
constexpr EGLnsecsANDROID kAutoTimestamp = INT64_MIN;

Nanos now_ns() {
    timespec ts{};
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return Nanos{ts.tv_sec} * kSecond + ts.tv_nsec;
}

void sleep_until(Nanos t) {
    timespec ts{static_cast<time_t>(t / kSecond), static_cast<long>(t % kSecond)};
    // An absolute time: a signal (the runtime's interrupt) does not stretch the wait.
    while (clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &ts, nullptr) == EINTR) {
    }
}

float ms(Nanos n) { return static_cast<float>(static_cast<double>(n) / 1e6); }

// Host EGL entry points; the frame timestamp ones are extensions.
void* egl_fn(const char* name) {
    static void* lib = dlopen(kHostEgl, RTLD_NOW | RTLD_LOCAL);
    static auto get = reinterpret_cast<void* (*)(const char*)>(lib ? dlsym(lib, "eglGetProcAddress") : nullptr);
    void* f = lib ? dlsym(lib, name) : nullptr;
    return f || !get ? f : get(name);
}

struct Egl {
    EGLint (*get_error)();
    EGLBoolean (*swap)(EGLDisplay, EGLSurface);
    EGLBoolean (*swap_interval)(EGLDisplay, EGLint);
    EGLBoolean (*surface_attrib)(EGLDisplay, EGLSurface, EGLint, EGLint);
    EGLBoolean (*compositor_timing)(EGLDisplay, EGLSurface, EGLint, const EGLint*, EGLnsecsANDROID*);
    EGLBoolean (*presentation_time)(EGLDisplay, EGLSurface, EGLnsecsANDROID);
    EGLBoolean (*next_frame_id)(EGLDisplay, EGLSurface, EGLuint64KHR*);
    EGLBoolean (*frame_timestamps)(EGLDisplay, EGLSurface, EGLuint64KHR, EGLint, const EGLint*, EGLnsecsANDROID*);
};

const Egl& egl() {
    static const Egl e{
        reinterpret_cast<decltype(Egl::get_error)>(egl_fn("eglGetError")),
        reinterpret_cast<decltype(Egl::swap)>(egl_fn("eglSwapBuffers")),
        reinterpret_cast<decltype(Egl::swap_interval)>(egl_fn("eglSwapInterval")),
        reinterpret_cast<decltype(Egl::surface_attrib)>(egl_fn("eglSurfaceAttrib")),
        reinterpret_cast<decltype(Egl::compositor_timing)>(egl_fn("eglGetCompositorTimingANDROID")),
        reinterpret_cast<decltype(Egl::presentation_time)>(egl_fn("eglPresentationTimeANDROID")),
        reinterpret_cast<decltype(Egl::next_frame_id)>(egl_fn("eglGetNextFrameIdANDROID")),
        reinterpret_cast<decltype(Egl::frame_timestamps)>(egl_fn("eglGetFrameTimestampsANDROID")),
    };
    return e;
}

// The performance hint API (libandroid, Android 13 and later), looked up at run time: the runtime
// is built for Android 7.
struct Hints {
    void* (*get_manager)();
    void* (*create_session)(void*, const std::int32_t*, std::size_t, std::int64_t);
    int (*update_target)(void*, std::int64_t);
    int (*report_actual)(void*, std::int64_t);
    void (*close_session)(void*);
};

const Hints& hints() {
    static const Hints h = [] {
        Hints r{};
        void* lib = dlopen("libandroid.so", RTLD_NOW | RTLD_LOCAL);
        if (!lib) return r;
        r.get_manager = reinterpret_cast<decltype(r.get_manager)>(dlsym(lib, "APerformanceHint_getManager"));
        r.create_session = reinterpret_cast<decltype(r.create_session)>(dlsym(lib, "APerformanceHint_createSession"));
        r.update_target = reinterpret_cast<decltype(r.update_target)>(dlsym(lib, "APerformanceHint_updateTargetWorkDuration"));
        r.report_actual = reinterpret_cast<decltype(r.report_actual)>(dlsym(lib, "APerformanceHint_reportActualWorkDuration"));
        r.close_session = reinterpret_cast<decltype(r.close_session)>(dlsym(lib, "APerformanceHint_closeSession"));
        return r;
    }();
    return h;
}

// A swapped frame, until it is known when the GPU was done with it and when it reached the screen.
struct Swapped {
    EGLuint64KHR id;
    Nanos target;    // when it was asked to be shown (0: not paced)
    Nanos interval;  // the refresh interval then
    Nanos period;    // how long it was meant to stay on screen: the refreshes per frame in that interval
    Nanos at;        // when it was swapped
    Nanos gap;       // since the swap before it (0: the first one)
    Nanos start;     // when the app began it (0: not known)
    Nanos deadline;  // the composition that it was swapped for, when latency is "low" (0: not known)
    Nanos latency;   // from a composition to the screen
    bool held;       // its start was held back for a deadline
    Nanos touched;   // a finger came down on the screen then, and the app learned of it in this frame (0: none)
    Nanos slowed;    // what the test aid slowgpu added to it
    GpuFence drawn;  // the end of the app's part of it, where that went into the runtime's buffer
    GpuFence done;   // the end of all of it
};

// The error a call of ours left, read so the app never sees it in its own eglGetError (EGL keeps
// one error per thread, and reading it clears it).
EGLint take_error(const Egl& e) { return e.get_error ? e.get_error() : EGL_SUCCESS; }

struct Pacer {
    EGLSurface surface = nullptr;
    Nanos last_swap = 0;      // when this surface was last swapped
    bool timestamps = false;  // frame timestamps on for this surface
    bool no_present = false;  // the device does not report when frames reach the screen
    bool no_complete = false; // nor when the GPU was done with them
    Nanos logged_interval = -1;  // the refresh interval last logged (-1: nothing logged yet)
    Nanos target = 0;         // when the last frame was asked to be shown
    Nanos frame_start = 0;    // when the current frame's work began: the end of the last wait
    // With latency at "low":
    Nanos stays = 0;          // how long a frame is to stay on the screen
    Nanos refresh = 0;        // and how long a refresh takes
    Nanos began = 0;          // when the app got the thread back and began the current frame
    Nanos due = 0;            // the deadline that its start was held back for (0: it was not)
    Nanos turn = 0;           // how much later than their turn the frames from now on are to be shown
    // Between unpaced swaps: when the last one returned, and the thread's sleep total then.
    Nanos unpaced_start = 0;
    std::int64_t unpaced_slept = 0;
    bool timed = false;       // a presentation time is set on the window
    bool scaled = false;      // the render scale goes by the frames' times
    std::deque<Swapped> swapped;
    Nanos last_shown = 0;     // when the last frame reached the screen
    Nanos last_complete = 0;  // when the GPU was done with the last frame
};

// The performance hint session of the swapping thread; it outlives window surfaces.
struct Session {
    void* handle = nullptr;
    int tid = 0;
    Nanos target = 0;
    bool unavailable = false;
};

// g_lock: the Pacer, the ScaleFollow and the JustInTime below, and follow.cpp's state through the follow_ calls made under
// it (follow_display, follow_note_shown, follow_restart), one thread at a time. paced_swap takes it for its bookkeeping and
// lets it go for the swap, a wait and a call into the system (the window's rate); pacing_surface_destroyed takes it from
// another thread.
// The rates and pacing_active() are atomics, read without it.
std::mutex g_lock;
Pacer g_pacer;
ScaleFollow g_scale;
JustInTime g_start;
// When the finger came down that the app learned of last, until its frame is swapped (0: none). With stats on.
std::atomic<Nanos> g_touched{0};
// The app's window surfaces: the only ones paced. A pbuffer has no window to time, and Android's
// eglPresentationTimeANDROID dereferences a pbuffer's missing window (a crash on Android 11).
std::unordered_set<EGLSurface> g_windows;
Session g_session;
std::atomic<Nanos> g_active_until{0};
// The swap interval the app last asked for (EGL's default until it asks), and the one in place for
// pacing instead (0: none; 1 while paced, so that no swap replaces a frame still in the queue).
std::atomic<EGLint> g_app_interval{1};
std::atomic<EGLint> g_paced_interval{0};

// Tells the system how long this frame's work took, against a target below the frame's budget.
void report_work(Nanos work, Nanos budget) {
    // A test aid (README.md): adpf=off leaves the hints out, to measure what they bring.
    static const bool wanted = setting_on("adpf", true);
    const Hints& h = hints();
    Session& s = g_session;
    if (!wanted || s.unavailable || !h.get_manager || !h.create_session || !h.report_actual || work <= 0) return;
    // Room for the swap and the GPU after the work.
    Nanos target = budget * 8 / 10;
    int tid = static_cast<int>(gettid());
    if (s.handle && s.tid != tid) {
        // Another thread swaps now: a session for that one instead.
        if (h.close_session) h.close_session(s.handle);
        s.handle = nullptr;
    }
    if (!s.handle) {
        void* manager = h.get_manager();
        std::int32_t ids[1] = {tid};
        s.handle = manager ? h.create_session(manager, ids, 1, target) : nullptr;
        if (!s.handle) {
            s.unavailable = true;
            log("arm32: performance hints not available");
            return;
        }
        s.tid = tid;
        s.target = target;
        log("arm32: performance hints for thread %d, %.1f ms of work per frame", tid, static_cast<double>(ms(target)));
    } else if (std::llabs(target - s.target) > s.target / 20 && h.update_target) {
        // A new refresh rate or frame rate (small changes are estimate noise).
        h.update_target(s.handle, target);
        s.target = target;
    }
    h.report_actual(s.handle, work);
}

// What the test aid slowgpu adds to the GPU's work on a frame: so many milliseconds with all of the pixels.
Nanos slow_gpu() {
    static const long slow = std::strtol(setting("slowgpu").c_str(), nullptr, 10);
    return std::max(0L, slow) * 100 * g_scale.percent() * g_scale.percent();
}

// What the GPU took for frame `f`, which it was done with at `complete` and which came `gap` after the one before it. For the
// stats, and for the render scale where it follows.
void note_gpu_time(Pacer& p, const Swapped& f, Nanos complete, Nanos gap) {
    const Nanos before = std::exchange(p.last_complete, complete);
    // After a pause the gap says nothing about a frame.
    if (!before || complete <= before || gap <= 0 || gap > kSecond / 2) return;
    const Nanos drawn = f.drawn.reached();
    if (g_stats && !f.drawn) note_gpu(ms(complete - std::max(f.at, before)), 0);
    if (drawn <= 0) return;
    // Done before its last call came, the GPU was given it early; then it was not what held the frame up.
    const Nanos took = std::max(Nanos{0}, drawn - std::max(f.drawn.at(), before)) + f.slowed;
    if (g_stats) note_gpu(ms(took), ms(complete - drawn));
    if (!p.scaled) return;
    // An app that aims at a lower rate of its own has longer for a frame.
    const int aims = app_target_frame_rate();
    const Nanos period = aims > 0 ? std::max(f.period, kSecond / aims) : f.period;
    if (g_scale.frame({f.at, took, complete - drawn, period, gap, gap > period + f.interval / 2}, follow_hot())) follow_scaled();
}

// What frame `f` says of the frames to come, with latency at "low": the GPU was done with it at `complete`, and the
// compositor took it at `latched`.
void note_start(Pacer& p, const Swapped& f, Nanos complete, Nanos latched) {
    if (complete <= 0) return;
    // Taken by a later composition than it was made for: the GPU was late, or other frames were before it. One that never
    // was taken had the next one in its place.
    const bool waited = latched <= 0 || latched > f.deadline + f.interval / 2;
    if (f.held && waited && complete > f.deadline) g_start.late(f.at - f.start);
    if (f.held && latched > 0 && complete <= f.deadline) {
        p.turn += g_start.turn(static_cast<int>(std::llround(static_cast<double>(latched - f.deadline) / static_cast<double>(f.interval))),
                               static_cast<int>(f.period / f.interval)) * f.interval;
    }
    // The swap alone takes the margin that a paced frame has for it.
    if (latched > 0) g_start.shown(f.at - f.start, std::max(kMargin, complete - f.at + kMargin / 4), waited);
}

// Holds the app's thread after a swap until `until` (0: no longer), or until the next frame, made for the composition after
// `deadline` (0: latency is not "low"), has to start. False: the surface is gone meanwhile.
bool hold_thread(std::unique_lock<std::mutex>& lock, Pacer& p, EGLSurface s, Nanos deadline, Nanos until) {
    p.due = 0;
    const Nanos lead = deadline ? g_start.lead() : 0, next = deadline + p.stays;
    // Only where there is room. A swap that came back late, after a wait for a buffer, may leave enough to start now: the
    // frame then has its deadline as a held one has, and the queue that the swap waited for gets shorter.
    if (lead > 0 && now_ns() < next - g_start.need()) {
        until = std::max(until, next - lead);
        p.due = next;
        // Once, and what it comes to with stats on.
        static bool told = false;
        if (!std::exchange(told, true)) log("arm32: latency: frames start just in time, this one %.1f ms before its composition", static_cast<double>(ms(lead)));
    }
    if (until > now_ns()) {
        lock.unlock();
        sleep_until(until);
        lock.lock();
        if (p.surface != s) return false;
    }
    p.began = now_ns();
    return true;
}

// When the frames swapped a few frames ago were done and reached the screen. The window keeps the timestamps of its last 8
// frames; a frame not on screen by then is given up.
void collect_shown(Pacer& p, EGLDisplay d, EGLSurface s, const Egl& e) {
    static const EGLint kWhat[] = {EGL_RENDERING_COMPLETE_TIME_ANDROID, EGL_COMPOSITION_LATCH_TIME_ANDROID, EGL_DISPLAY_PRESENT_TIME_ANDROID};
    while (p.swapped.size() > 3) {
        EGLnsecsANDROID times[3] = {EGL_TIMESTAMP_INVALID_ANDROID, EGL_TIMESTAMP_INVALID_ANDROID, EGL_TIMESTAMP_INVALID_ANDROID};
        EGLnsecsANDROID &complete = times[0], &latched = times[1], &shown = times[2];
        bool known = e.frame_timestamps(d, s, p.swapped.front().id, p.no_present ? 2 : 3, kWhat, times) == EGL_TRUE;
        // Not on screen yet: ask again after the next frame, while the window keeps its times (it
        // holds the last 8 frames).
        const bool waits = known && (p.no_present ? latched : shown) == EGL_TIMESTAMP_PENDING_ANDROID;
        if (waits && p.swapped.size() <= 7) break;
        const Swapped f = std::move(p.swapped.front());
        p.swapped.pop_front();
        // Given up while its time was still to come (a device that reports late): the gap to the
        // next frame is not known either.
        if (waits) {
            p.last_shown = p.last_complete = 0;
            continue;
        }
        if (!known) {
            EGLint error = take_error(e);
            if (error == EGL_BAD_SURFACE) {
                // Timestamps off (the window was reconnected): on again; the history is gone.
                if (e.surface_attrib && e.surface_attrib(d, s, EGL_TIMESTAMPS_ANDROID, EGL_TRUE) != EGL_TRUE) take_error(e);
                p.swapped.clear();
                p.last_shown = p.last_complete = 0;
                return;
            }
            if (error == EGL_BAD_PARAMETER) {
                // This device keeps no such times: stop asking for them.
                log("arm32: %s: this device does not report when %s", g_stats ? "stats" : "picture",
                    p.no_present ? "the GPU is done with a frame" : "frames reach the screen");
                (p.no_present ? p.no_complete : p.no_present) = true;
                p.swapped.clear();
                return;
            }
            // Out of the window's history: just this frame, and no gap to judge after it.
            p.last_shown = p.last_complete = 0;
            continue;
        }
        // The window's own time may be when the compositor looked at the frame, where nobody looked before.
        if (const Nanos done = f.done.reached(); done > 0) complete = done;
        if (f.start && f.deadline) note_start(p, f, complete, latched);
        // Where the present times are not known, the time that a composition takes to the screen.
        const Nanos seen = shown > 0 ? shown : latched > 0 && f.latency ? latched + f.latency : 0;
        if (g_stats && f.start && seen) note_age(ms(seen - f.start), f.touched ? ms(seen - f.touched) : 0);
        if (p.no_present) {
            // The gaps between the swaps then say which frames stayed for too long.
            if (complete > 0) note_gpu_time(p, f, complete, f.gap);
            continue;
        }
        // Dropped, still not shown, or not reported by this device.
        if (shown <= 0) {
            if (complete > 0) p.last_complete = complete;
            continue;
        }
        if (p.last_shown) {
            const Nanos gap = shown - p.last_shown;
            if (g_stats) note_shown(ms(gap), f.target && shown > f.target + f.interval / 2);
            // For the pace check of a followed frame rate (follow.cpp), if swapped in its open window: late when over its
            // time by half a refresh or more, so that it stayed a refresh too long whatever noise the times have. A
            // frame's time, not a refresh's: at 72 fps on a 144 Hz panel every frame stays for two.
            if (f.interval > 0) follow_note_shown(f.at, gap > f.period + f.interval / 2);
            if (complete > 0) note_gpu_time(p, f, complete, gap);
        } else if (complete > 0) {
            p.last_complete = complete;
        }
        p.last_shown = shown;
    }
}

}  // namespace

bool pacing_enabled() {
    static const bool wanted = setting_on("pacing", true);
    return wanted && app_frame_rate() > 0;
}

void pacing_touched(std::int64_t when) {
    // The first of those that come before a frame.
    Nanos none = 0;
    g_touched.compare_exchange_strong(none, when, std::memory_order_relaxed);
}

int pacing_render_scale() { return g_scale.percent(); }

bool pacing_active() { return now_ns() < g_active_until.load(std::memory_order_relaxed); }

void pacing_thermal_tick() {
    // AThermal_getCurrentThermalStatus is a call into the system: never on the render thread.
    using Acquire = void* (*)();
    using Status = int (*)(void*);
    static void* lib = dlopen("libandroid.so", RTLD_NOW | RTLD_LOCAL);
    static auto acquire = lib ? reinterpret_cast<Acquire>(dlsym(lib, "AThermal_acquireManager")) : nullptr;
    static auto status = lib ? reinterpret_cast<Status>(dlsym(lib, "AThermal_getCurrentThermalStatus")) : nullptr;
    static void* manager = acquire && status ? acquire() : nullptr;
    if (manager) follow_thermal(status(manager));
}

EGLint pacing_swap_interval(EGLint asked) {
    g_app_interval.store(asked, std::memory_order_relaxed);
    const EGLint paced = g_paced_interval.load(std::memory_order_relaxed);
    return paced > 0 ? paced : asked;
}

void pacing_window_surface(EGLSurface s) {
    std::lock_guard<std::mutex> lock(g_lock);
    g_windows.insert(s);
}

void pacing_surface_destroyed(EGLSurface s) {
    // A new surface may get the same address; its window starts with timestamps off again, and
    // with the swap interval the app asks for.
    std::lock_guard<std::mutex> lock(g_lock);
    g_windows.erase(s);
    if (g_pacer.surface == s) {
        g_pacer.surface = nullptr;
        g_paced_interval.store(0, std::memory_order_relaxed);
    }
}

namespace {

// What following the display asks of the runtime (follow.h): the app's own target, and pacing's end at a new rate.
const FollowHooks kFollow{
    app_target_frame_rate,
    [] { g_active_until.store(0, std::memory_order_relaxed); },
    [](bool hot) { return g_pacer.scaled && g_scale.goes_first(hot); },
};

}  // namespace

void pacing_slow_frame() {
    static const long slow = std::strtol(setting("slowframe").c_str(), nullptr, 10);
    const Nanos by = std::max(0L, slow) * 1000000 + slow_gpu();
    if (by > 0) sleep_until(now_ns() + by);
}

EGLBoolean paced_swap(EGLDisplay d, EGLSurface s) {
    const Egl& e = egl();
    if (!e.swap) return EGL_FALSE;
    // No surface: the driver's error to give, nothing to pace.
    if (!s) return e.swap(d, s);
    const bool pace = pacing_enabled() && e.compositor_timing && e.presentation_time;
    // Frames that start just in time (see the top of the file).
    static const bool low = [] {
        if (setting("latency") != "low") return false;
        if (!pacing_enabled()) log("arm32: latency: frames start as they come, as pacing is off");
        return pacing_enabled();
    }();
    const bool times = e.next_frame_id && e.frame_timestamps;
    const bool count = g_stats && times;
    const bool scale = own_frame_follows(s) && times && e.compositor_timing && GpuFence::available(d);
    // Following the display's refresh rate takes the compositor's timing too.
    const bool follow = frame_rate_follows_display() && e.compositor_timing;
    if (!pace && !count && !follow && !scale) return e.swap(d, s);
    std::unique_lock<std::mutex> lock(g_lock);
    // Not a window (a pbuffer): out as it is.
    if (!g_windows.count(s)) {
        lock.unlock();
        return e.swap(d, s);
    }
    Pacer& p = g_pacer;
    const Nanos now = now_ns();
    // One surface is paced: the window. Another one swapped meanwhile (a second surface, another
    // thread) goes out as it is, unless the paced one has not been swapped for a second.
    if (p.surface && p.surface != s && now - p.last_swap < kSecond) {
        lock.unlock();
        return e.swap(d, s);
    }
    // Timestamps are collected per window connection: turned on for each new surface, and again
    // whenever the window has been reconnected under the same surface (queries then fail).
    auto enable_timestamps = [&] {
        if (e.surface_attrib && e.surface_attrib(d, s, EGL_TIMESTAMPS_ANDROID, EGL_TRUE) == EGL_TRUE) return true;
        take_error(e);
        return false;
    };
    if (p.surface != s) {
        // A new window surface (the first one, or the app came back): start over. Its swap interval
        // is whatever the app set for it.
        p = Pacer{};
        p.surface = s;
        p.timestamps = enable_timestamps();
        log("arm32: frame timestamps %s for surface %p", p.timestamps ? "on" : "not available", s);
        // A presentation time or swap interval set while pacing belongs to the window, which an
        // earlier surface may have shared: back to the automatic time and the app's interval.
        if (e.presentation_time && e.presentation_time(d, s, kAutoTimestamp) != EGL_TRUE) take_error(e);
        const EGLint was = g_paced_interval.exchange(0, std::memory_order_relaxed);
        if (was && e.swap_interval && e.swap_interval(d, g_app_interval.load(std::memory_order_relaxed)) != EGL_TRUE) take_error(e);
        follow_restart();
        g_scale.restart();
    }
    const Nanos gap = p.last_swap ? now - p.last_swap : 0;
    p.last_swap = now;
    // Said once, where the scale would go by times that this device does not give.
    static bool said = false;
    if (!said && own_frame_follows(s) && !(scale && p.timestamps && !p.no_complete)) {
        said = true;
        log("arm32: picture: this device does not tell when the GPU is done with a frame; the render scale stays at %d %%", g_scale.percent());
    }
    p.scaled = scale && p.timestamps && !p.no_complete;
    // A pause: what came before it is not judged with what comes after.
    if (gap > kSecond / 2) {
        g_scale.restart();
        p.stays = p.began = p.due = p.turn = 0;
    }
    if (low && !(pace && times && p.timestamps && !p.no_complete)) {
        static bool told = false;
        if (!std::exchange(told, true)) log("arm32: latency: frames start as they come, as this device does not tell when it takes one");
    }
    // This frame's refresh: n refreshes after the last frame's, or the first one it can still make.
    Nanos interval = 0, latency = 0, target = 0, n = 0, made_for = 0;
    bool ask_again = false;
    if ((pace || follow || scale) && p.timestamps) {
        static const EGLint kNames[] = {EGL_COMPOSITE_DEADLINE_ANDROID, EGL_COMPOSITE_INTERVAL_ANDROID,
                                        EGL_COMPOSITE_TO_PRESENT_LATENCY_ANDROID};
        EGLnsecsANDROID t[3] = {};
        auto timing = [&] {
            if (e.compositor_timing(d, s, 3, kNames, t) == EGL_TRUE && t[1] > 0) return EGL_SUCCESS;
            EGLint error = take_error(e);
            return error == EGL_SUCCESS ? EGL_BAD_MATCH : error;
        };
        EGLint error = timing();
        if (error == EGL_BAD_SURFACE && enable_timestamps()) {
            // Reconnected: the frames before are gone from the history too.
            p.swapped.clear();
            p.last_shown = p.last_complete = 0;
            error = timing();
        }
        if (error != EGL_SUCCESS && p.logged_interval) {
            log("arm32: pacing: no compositor timing (error %#x); frames go out unpaced", error);
            p.logged_interval = 0;
        }
        if (error == EGL_SUCCESS) {
            interval = t[1];
            latency = t[2] > 0 ? t[2] : interval;
        }
        if (follow) ask_again = follow_display(kFollow, now, interval, gap);
        if (error == EGL_SUCCESS && pace) {
            // Refreshes per frame; even pacing needs a whole number of them.
            double ratio = 1e9 / (static_cast<double>(app_frame_rate()) * static_cast<double>(interval));
            n = std::llround(ratio);
            if (n < 1 || std::fabs(ratio - static_cast<double>(n)) > 0.1) n = 0;
            // Once per refresh rate (the display may switch when the window asks for one).
            if (std::llabs(interval - p.logged_interval) > interval / 20) {
                log("arm32: pacing: refresh every %.2f ms, on screen %.2f ms after composition, %lld refreshes per frame%s",
                    static_cast<double>(ms(interval)), static_cast<double>(ms(latency)), static_cast<long long>(n),
                    n == 0 ? " (not a whole number: unpaced)" : n == 1 ? " (unpaced: the app's limiter keeps step)" : "");
                p.logged_interval = interval;
            }
            // The next composition deadline far enough ahead.
            Nanos deadline = t[0];
            while (deadline < now + kMargin) deadline += interval;
            const Nanos stays = n * interval;
            // One refresh per frame: nothing to even out (see the top of the file).
            if (n == 1) {
                n = 0;
                // Pacing over (if it ran): the app's cap is the frame rate again at its next turn (unity.cpp).
                g_active_until.store(0, std::memory_order_relaxed);
            }
            if (n) {
                // When that composition shows.
                Nanos earliest = deadline + latency;
                target = earliest;
                if (p.target) {
                    Nanos want = p.target + n * interval;
                    // In time: on the latest estimate of the refresh grid, and never more than a
                    // frame ahead. Late: the first refresh it can make.
                    if (want >= earliest - interval / 2) target = earliest + std::min((want - earliest + interval / 2) / interval, n - 1) * interval;
                }
                if (p.frame_start) report_work(now - p.frame_start, n * interval);
            }
            if (low && stays) {
                made_for = n ? target - latency : deadline;
                // Another rate of the app's or the display's, or a new window: what a frame needs, and has room for, is
                // learned anew.
                if (std::llabs(stays - p.stays) > interval / 20 || std::llabs(interval - p.refresh) > interval / 20) {
                    p.stays = stays;
                    p.refresh = interval;
                    p.due = 0;
                    g_start.restart(stays, interval);
                }
                // Held back, and not here for the composition it was held for.
                if (p.due && !n) target = made_for + latency;
                if (p.due && made_for > p.due + interval / 2) g_start.late(now - p.began);
            }
        }
    } else if (follow) {
        // No frame timestamps on this window: nothing to follow.
        ask_again = follow_display(kFollow, now, 0, gap);
    }
    // Halfway between refreshes, so the compositor shows it at `target` and not one off.
    if (target) {
        if (e.presentation_time(d, s, target - interval / 2) == EGL_TRUE) p.timed = true;
        else take_error(e);
    }
    // Interval 1 while pacing, the app's own otherwise (see the top of the file).
    const bool paced = n > 1;
    // A presentation time stays on the window for every later frame until replaced. Unpaced frames
    // go back to the automatic one: the compositor drops a frame with a time of its own when a
    // newer one is due too. An adaptive 120 Hz panel went to 120 Hz for a second now and then
    // (paced meanwhile), and afterwards 6 to 7 % of the frames never reached the screen.
    if (!target && p.timed) {
        if (e.presentation_time(d, s, kAutoTimestamp) != EGL_TRUE) take_error(e);
        p.timed = false;
    }
    // The swap interval in place while pacing: 1, whatever the app asks; 0 (none) leaves the app's own.
    const EGLint want = paced ? 1 : 0;
    if (want != g_paced_interval.load(std::memory_order_relaxed) && e.swap_interval) {
        const EGLint use = want > 0 ? want : g_app_interval.load(std::memory_order_relaxed);
        if (e.swap_interval(d, use) == EGL_TRUE) {
            g_paced_interval.store(want, std::memory_order_relaxed);
            log("arm32: pacing: swap interval %d (%s)", use, want > 0 ? "paced" : "the app's");
        } else {
            take_error(e);
        }
    }
    EGLuint64KHR id = 0;
    // Present times for the stats, for the pace check of a followed rate above 60, for the render scale, and for frames that
    // start just in time.
    bool tracked = p.timestamps && ((count && !p.no_complete) || (follow && times && followed_frame_rate() > 60 && !p.no_present) ||
                                    (p.scaled && interval > 0) || (made_for && times && !p.no_complete));
    if (tracked && e.next_frame_id(d, s, &id) != EGL_TRUE) {
        take_error(e);
        tracked = false;
    }
    GpuFence done;
    if (tracked && (g_stats || p.scaled || made_for)) done = GpuFence(d);
    // The swap itself without the lock: it may block, and another thread may want to report a
    // destroyed surface meanwhile.
    lock.unlock();
    // A new rate for the window, asked outside the lock (a call into the system).
    if (ask_again) request_window_frame_rate();
    EGLBoolean ok = e.swap(d, s);
    // A failed swap's error is the app's to read: no more EGL calls, no pacing.
    if (ok != EGL_TRUE) return ok;
    lock.lock();
    if (p.surface != s) return ok;
    if (tracked) {
        // Not paced, a frame's time is what the rate says; the app's limiter holds it there.
        const float pace_rate = app_frame_rate();
        const Nanos unpaced = pace_rate > 0 ? static_cast<Nanos>(1e9f / pace_rate) : interval;
        p.swapped.push_back(Swapped{id, target, interval, n ? interval * n : std::max(interval, unpaced), now, gap, p.began, made_for, latency,
                                    p.due != 0, g_touched.exchange(0, std::memory_order_relaxed), slow_gpu(), own_frame_drawn(), std::move(done)});
        collect_shown(p, d, s, e);
    }
    if (!n) {
        // Not paced: the app's own limiter keeps the frame rate.
        p.target = 0;
        p.frame_start = 0;
        // The time since the last swap, without the limiter's sleep, is this frame's work. Not after
        // a pause: that gap says nothing about a frame.
        if (p.unpaced_start && interval > 0 && now - p.unpaced_start < 100000000) {
            const Nanos budget = static_cast<Nanos>(1e9f / app_frame_rate());
            const Nanos slept = t_guest_sleep_ns - p.unpaced_slept;
            const Nanos work = now - p.unpaced_start - slept;
            // Only while the app itself aims at the frame rate: one that aims lower (idle) holds the frames back
            // in ways this thread's sleep does not show (55 ms of "work" per frame at 18 fps), and an app whose
            // target is not known (0) may wait in ways it does not show either. Reported, those would keep the
            // clocks raised for an idle app.
            if (app_target_frame_rate() >= app_frame_rate()) report_work(work, budget);
            if (g_stats) {
                static thread_local Nanos sum = 0;
                static thread_local int count = 0;
                sum += work;
                if (++count == 240) {
                    log("arm32: unpaced work %.2f ms per frame, budget %.2f", static_cast<double>(sum) / count / 1e6, static_cast<double>(budget) / 1e6);
                    sum = 0;
                    count = 0;
                }
            }
        }
        if (!hold_thread(lock, p, s, made_for, 0)) return ok;
        p.unpaced_start = now_ns();
        p.unpaced_slept = t_guest_sleep_ns;
        return ok;
    }
    // To the refreshes that the compositor takes frames at.
    if (const Nanos turn = std::exchange(p.turn, 0)) {
        target += turn;
        made_for += turn;
        log("arm32: latency: frames go %.1f ms later, when this device takes them", static_cast<double>(ms(turn)));
    }
    p.target = target;
    p.unpaced_start = 0;
    g_active_until.store(now + kSecond, std::memory_order_relaxed);
    // The next frame starts shortly before this one's composition deadline: it then has its n
    // refreshes, and this frame is no longer waiting in the queue.
    const Nanos resume = target - latency - kMargin;
    if (hold_thread(lock, p, s, made_for, resume)) p.frame_start = now_ns();
    return ok;
}

}  // namespace arm32
