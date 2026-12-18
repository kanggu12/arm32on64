// What the bridges and diagnostics need from the rest of the runtime (log.cpp, diag.cpp, settings.cpp), apart from
// runtime.h so that the host tests can build the pieces that use it with stand-ins.
#pragma once

#include <atomic>
#include <cstdint>
#include <string>

namespace arm32 {

// Performance counters logged every five seconds, on with the stats setting (settings.h).
extern bool g_stats;
// Ends the process at once with `code`, its output flushed, running nothing else: no destructors.
[[noreturn]] void exit_now(int code);
// Opens this session's file in the app's report folder, /sdcard/Android/data/<package>/files/arm32on64, when that
// folder exists, after removing all but the newest sessions there; log() then writes every line there too.
void log_reports_start();

// The host's EGL and GLES libraries: the phone's own on Android; on a Linux host, where the command-line runner and
// the host tests build, the GL vendor-neutral dispatch's, by their run-time names.
// kHostGles1 has the functions only OpenGL ES 1 has (the matrix stack, client arrays, fixed point), which the other
// library does not export.
#ifdef __ANDROID__
inline constexpr const char* kHostEgl = "libEGL.so";
inline constexpr const char* kHostGles = "libGLESv3.so";
inline constexpr const char* kHostGles1 = "libGLESv1_CM.so";
#else
inline constexpr const char* kHostEgl = "libEGL.so.1";
inline constexpr const char* kHostGles = "libGLESv2.so.2";
inline constexpr const char* kHostGles1 = "libGLESv1_CM.so.1";
#endif

// Frames the app has presented (eglSwapBuffers); the hang watch looks for it standing still.
extern std::atomic<std::uint64_t> g_frames;
// Called at each presented frame: counts it and, with stats on, records the time since the last.
void note_frame();
// With stats on, called when a frame is known to have reached the screen: the time since the frame
// before it got there, and whether it came later than the pacing asked for.
void note_shown(float interval_ms, bool late);
// With stats on, what the GPU took for a frame: the app's part, and the way from there to the window, where the frame goes
// through the runtime's buffer (own_frame.h); else all of it, and 0.
void note_gpu(float drawn_ms, float to_window_ms);
// With stats on, how long after the app began a frame it reached the screen, and how long after a finger came down, if the app
// learned of one in it (0: it did not).
void note_age(float from_start_ms, float from_touch_ms);

// How long the calling guest thread has slept in nanosleep and clock_nanosleep, in all. Between two
// swaps that is the app's own frame limiter (pacing.cpp).
extern thread_local std::int64_t t_guest_sleep_ns;

// A GL entry point of the system's library.
void* gl_proc(const char* name);

// Writes a diagnostic line to stderr and the Android log.
void log(const char* fmt, ...) __attribute__((format(printf, 1, 2)));
// Has log() write to this descriptor when stderr is closed: the runner's copy of its stderr, which the guest's C library
// does not close on its way out as it closes its own.
void log_fallback(int fd);

}  // namespace arm32
