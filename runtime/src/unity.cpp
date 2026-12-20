// A Unity app's own frame cap, and the frame rate the app runs at (framerate.h).
//
// A Unity app paces itself by Application.targetFrameRate: most set 30 or 60 and never more, so on a 90 or 120 Hz panel
// they leave the display's extra refreshes unused, and with the runtime pacing their frames their own timer can hold a
// frame back from the refresh it was meant for. With the unityfps setting on, the runtime sets that target itself:
//   - "auto": the frame rate the runtime runs the app at (app_frame_rate: the display's rate as pacing.cpp follows it,
//     or the framerate setting),
//   - a number: that rate,
// in both cases twice that while the runtime paces the frames, so that pacing alone decides when a frame goes out.
// The app may set its target again at any time (a menu, a loading screen): the runtime reads it every tenth render call
// and sets it back while the setting is on.
//
// The target is reached through Unity's own internal calls, which the IL2CPP runtime resolves by name
// (il2cpp_resolve_icall), on Unity's main thread at its native render call, once IL2CPP is up and that thread
// attached to it. No field or class of the app is touched. A Mono build of Unity has no libil2cpp.so: it keeps its cap.
#include "unity.h"

#include "pacing.h"
#include "settings.h"
#include "settings_text.h"

#include <atomic>
#include <dlfcn.h>

namespace arm32 {

namespace {

// Guest handle of libil2cpp.so, once a proxy loaded it or the guest linker has it.
gaddr g_il2cpp = 0;
// Render calls so far, counted on Unity's main thread alone.
unsigned g_renders = 0;
// The IL2CPP API's il2cpp_thread_current and il2cpp_resolve_icall (0: not looked up yet; 1: missing).
gaddr g_thread_current = 0, g_resolve = 0;
// Application.targetFrameRate's internal getter and setter (0: not resolved yet; 1: missing).
gaddr g_getter = 0, g_setter = 0;
// What the target was at the last read, or as the runtime set it after: what the app aims at right now.
std::atomic<int> g_target{0};
// Both internal calls resolved and unityfps on: the runtime sets the cap, and a frame rate may follow the display.
std::atomic<bool> g_ready{false};
// The target the runtime asked for last (0: none yet), and how often the app set another one since the first.
int g_wanted = 0;
int g_overrides = 0;
// Turns since the runtime last set the target, where it cannot read the app's own.
unsigned g_unread = 0;
// Turns on which IL2CPP did not know the setter yet.
unsigned g_resolve_tries = 0;

// A rate setting: `when_unset` for nothing set, `when_auto` for "auto", `when_off` for "off", the rate otherwise, a whole
// number from 0 to 1000 (settings_rate). Anything else (nan, inf, 1e3, 0x3c, -5, 59.94, 5000), which only a system
// property can hold, counts as nothing set, and is logged once by the caller's first read.
float number_setting(const char* key, float when_unset, float when_auto, float when_off) {
    const std::string v = setting(key);
    if (v.empty()) return when_unset;
    if (v == "auto") return when_auto;
    if (v == "off") return when_off;
    int rate = 0;
    if (!settings_rate(v, rate)) {
        log("arm32: settings: %s=%s is not auto, off or a rate; taken as unset", key, v.c_str());
        return when_unset;
    }
    return static_cast<float>(rate);
}

// framerate, read once: -1 for auto (the default), else the rate (0: none).
float framerate_setting() {
    static const float rate = number_setting("framerate", -1, -1, 0);
    return rate;
}

// unityfps, read once: 0 for off (the default: raising an app's own cap is the user's choice), -1 for auto, else the rate.
float unityfps_setting() {
    static const float rate = number_setting("unityfps", 0, -1, 0);
    return rate;
}

// A guest copy of a string, kept for the life of the process (the IL2CPP calls only read them, and they are few).
gaddr guest_string(const char* s) { return Guest::get().strdup(s); }

}  // namespace

bool frame_rate_follows_display() {
    return framerate_setting() < 0 && unityfps_setting() < 0 && g_ready.load(std::memory_order_relaxed);
}

float app_frame_rate() {
    const float set = framerate_setting();
    if (set >= 0) return set;
    if (frame_rate_follows_display()) return followed_frame_rate();
    // A rate for Unity's cap, once the runtime can set it: the app runs at that.
    const float unity = unityfps_setting();
    if (unity > 0 && g_ready.load(std::memory_order_relaxed)) return unity;
    // Otherwise the rate most apps run at, which pacing holds them to.
    return 60.0f;
}

int app_target_frame_rate() { return g_target.load(std::memory_order_relaxed); }

void unity_library_loaded(const std::string& name, gaddr handle) {
    if (name == "libil2cpp.so") g_il2cpp = handle;
}

void unity_render(Thread& th) {
    // Every tenth render call: six times a second at 60 fps, often enough to catch the app setting its own target.
    if (g_renders++ % 10) return;
    Guest& g = Guest::get();
    if (!g_il2cpp) {
        // Unity usually loads libil2cpp.so from its own native code, not through Java: ask the guest linker for it,
        // without loading it, about once a second until it is there.
        if (g_renders % 60 != 1) return;
        g_il2cpp = g.dlopen("libil2cpp.so", RTLD_NOW | RTLD_NOLOAD);
        if (!g_il2cpp) return;
    }
    if (!g_thread_current) {
        g_thread_current = g.dlsym(g_il2cpp, "il2cpp_thread_current");
        g_resolve = g.dlsym(g_il2cpp, "il2cpp_resolve_icall");
        if (!g_thread_current || !g_resolve) {
            log("arm32: unity: libil2cpp.so lacks il2cpp_thread_current or il2cpp_resolve_icall; its frame cap stays");
            g_thread_current = 1;
        }
    }
    if (g_thread_current == 1) return;
    // Before il2cpp_init, or on a thread IL2CPP does not know, its API must not be used: the current IL2CPP thread is
    // null there (a thread-local read, safe at any time).
    if (!th.call(g_thread_current, {})) return;
    if (!g_setter) {
        // The names with their parameters, as IL2CPP's own code asks; it also tries them without.
        const gaddr getter = static_cast<gaddr>(th.call(g_resolve, {guest_string("UnityEngine.Application::get_targetFrameRate()")}));
        const gaddr setter =
            static_cast<gaddr>(th.call(g_resolve, {guest_string("UnityEngine.Application::set_targetFrameRate(System.Int32)")}));
        // Unity registers its internal calls while it starts, which may still be going on at the first frames: asked
        // again on every turn (six times a second) for about ten seconds before the cap is left alone.
        if (!setter && ++g_resolve_tries < 60) return;
        if (g_trace) log("trace: unity: resolved after %u tries, getter %#x, setter %#x", g_resolve_tries, getter, setter);
        g_getter = getter ? getter : 1;
        g_setter = setter ? setter : 1;
        // Unity 2022 and later keep the getter in managed code: with the setter alone the runtime cannot read the app's
        // own target, and sets its own again from time to time instead (below).
        if (!setter) log("arm32: unity: Application.targetFrameRate has no internal setter here; its frame cap stays");
        else if (!getter) log("arm32: unity: Application.targetFrameRate has no internal getter here; set about once a second");
    }
    if (g_setter == 1) return;
    // What the app aims at now, for the pace check of a followed frame rate (follow.cpp); -1 where it cannot be read.
    std::int32_t target = -1;
    if (g_getter != 1) {
        target = static_cast<std::int32_t>(th.call(g_getter, {}));
        if (g_target.exchange(target, std::memory_order_relaxed) != target && g_stats) log("stats: app frame target %d", target);
    }
    const float unity = unityfps_setting();
    if (unity == 0) return;
    if (!g_ready.exchange(true, std::memory_order_relaxed)) {
        // The first turn on which the cap can be set: from now on the frame rate may follow the display, and the window
        // asks for its highest rate instead of 60.
        if (frame_rate_follows_display()) {
            log("arm32: frame rate follows the display");
            request_window_frame_rate();
        }
    }
    // The rate the app should run at, doubled while paced: pacing then decides when each frame goes out.
    const float rate = unity < 0 ? app_frame_rate() : unity;
    const int want = static_cast<int>(rate * (pacing_active() ? 2.0f : 1.0f));
    // A frame rate of 0 (framerate=0 with unityfps=auto) asks for nothing: the app keeps its own cap.
    if (want <= 0 || target == want) return;
    // Without a getter: set when the wish changes, and then on every sixth turn (about once a second at 60 fps), which
    // undoes a target the app set of its own within a second.
    if (target < 0 && want == g_wanted && ++g_unread % 6) return;
    th.call(g_setter, {static_cast<std::uint32_t>(want)});
    g_target.store(want, std::memory_order_relaxed);
    // Logged when the runtime's own wish changes; the app setting its own again, the first few times and with tracing.
    if (want != g_wanted) {
        if (target < 0) log("arm32: unity: Application.targetFrameRate set to %d", want);
        else log("arm32: unity: Application.targetFrameRate %d -> %d", target, want);
        g_wanted = want;
    } else if (target >= 0 && (++g_overrides <= 3 || g_trace)) {
        log("arm32: unity: the app set its frame target to %d; back to %d", target, want);
    }
}

}  // namespace arm32
