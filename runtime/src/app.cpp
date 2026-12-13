// The runtime inside an Android app.
//
// The APK's lib/<abi> holds, next to the runtime, the guest's files under names the package
// installer extracts and the host linker never confuses with its own: libarm32s-<name> for the
// guest system (linker, C library, agent) and libarm32g-<name> for the app's 32-bit libraries.
// In their place under their own names are proxy libraries: Java loads a proxy, whose
// JNI_OnLoad starts the guest once, loads the 32-bit library of the same name in it and runs
// that library's JNI_OnLoad; Android's NativeActivity opens one and calls its
// ANativeActivity_onCreate, which does the same with the 32-bit library's. The settings the app
// was packed with are libarm32on64-settings.so beside them (settings.h).
#include "gl_bridge.h"
#include "hud.h"
#include "jni_bridge.h"
#include "native_activity.h"
#include "settings.h"
#include "unity.h"

#include <android/native_activity.h>
#include <dlfcn.h>
#include <mutex>
#include <unistd.h>

namespace arm32 {

namespace {

std::once_flag g_start_once;
bool g_started = false;
std::string g_dir;  // the app's native library folder

bool exists(const std::string& p) { return access(p.c_str(), F_OK) == 0; }

// Where the guest's files are in the app's library folder.
std::string app_path(const std::string& path) {
    if (path.rfind("/system/bin/", 0) == 0) return g_dir + "/libarm32s-" + path.substr(12) + ".so";
    if (path.rfind("/system/lib/", 0) == 0) return g_dir + "/libarm32s-" + path.substr(12);
    // The guest's library search path.
    if (path.rfind("/arm32/lib/", 0) == 0) return g_dir + "/libarm32g-" + path.substr(11);
    // Guest code opening a library in the app folder by full path means the 32-bit one.
    if (path.size() > g_dir.size() + 1 && path.compare(0, g_dir.size() + 1, g_dir + "/") == 0) {
        std::string file = path.substr(g_dir.size() + 1);
        if (file.find('/') == std::string::npos && file.rfind("libarm32", 0) != 0) {
            std::string guest = g_dir + "/libarm32g-" + file;
            if (exists(guest)) return guest;
        }
    }
    return path;
}

// The names those files have for the guest (in /proc/self/maps and readlink).
std::string app_name(const std::string& host) {
    std::string g = g_dir + "/libarm32g-", s = g_dir + "/libarm32s-";
    if (host.rfind(g, 0) == 0) return g_dir + "/" + host.substr(g.size());
    if (host.rfind(s, 0) == 0) return "/system/lib/" + host.substr(s.size());
    return host;
}

// Starts the runtime once, from the first proxy called (`self` its path): settings, the guest, the bridges. True when
// the guest runs.
bool start(JavaVM* vm, const std::string& self) {
    std::call_once(g_start_once, [&] {
        g_dir = self.substr(0, self.rfind('/'));
        // The session's file in the app's report folder first, so that it holds every line from here on, then the
        // settings, which the rest of the start reads.
        log_reports_start();
        settings_load(g_dir);
        Guest& g = Guest::get();
        g.proc.path_hook = app_path;
        g.proc.name_hook = app_name;
        // accuracy=exact turns every speed-up off that trades exactness for speed: what to try first when an app
        // behaves differently here than on a 32-bit phone.
        const bool exact = setting("accuracy") == "exact";
        // Guest loads and stores straight to base + address, without the page table: a fifth less
        // CPU on an app's main thread. The test aid fastmem=off turns it alone off.
        g.proc.fastmem = !exact && setting_on("fastmem", true);
        // Without the page table in the way, guard pages fault only if the host closes them too.
        g.proc.mem.host_guards = g.proc.fastmem;
        // NEON float instructions without an FPCR switch around each one (the standard FPCR value ignored): twelve
        // times faster NEON maths (Unity's vectors, audio mixing). The test aid fastneon=off.
        g.proc.fast_neon = !exact && setting_on("fastneon", true);
        // Atomics without the monitor lock all threads share. The test aid fastatomics=off.
        g.proc.fast_atomics = !exact && setting_on("fastatomics", true);
        // Exact FPSCR sticky flags (cumulative exception bits), which apps almost never read; see Process::fp_flags.
        g.proc.fp_flags = exact;
        if (exact || !g.proc.fastmem || !g.proc.fast_neon || !g.proc.fast_atomics) {
            log("arm32: accuracy: fastmem %s, fast NEON %s, fast atomics %s, FPSCR flags %s", g.proc.fastmem ? "on" : "off",
                g.proc.fast_neon ? "on" : "off", g.proc.fast_atomics ? "on" : "off", g.proc.fp_flags ? "exact" : "ignored");
        }
        std::string error;
        g_started = g.start(g_dir, "/system/bin/arm32-agent",
                            {"PATH=/system/bin", "ANDROID_ROOT=/system", "ANDROID_DATA=/data", "LD_LIBRARY_PATH=/arm32/lib"}, error);
        if (!g_started) {
            log("arm32: cannot start the guest: %s", error.c_str());
            return;
        }
        jni_init(vm);
        // The system API bridges behind the guest's libEGL, libGLESv1_CM, libGLESv2/3, libandroid,
        // libjnigraphics, libOpenSLES and libaaudio.
        gl_register();
        egl_register();
        android_register();
        android_newer_register();
        input_register();
        native_activity_register();
        opensl_register();
        pixels_register();
        aaudio_register();
        // Hang dumps with tracing, performance counters with stats.
        start_diagnostics(g.proc);
        // The watch thread (Unity's focus, the phone's temperature); here FindClass still sees the app's classes.
        JNIEnv* env = nullptr;
        if (vm->GetEnv(reinterpret_cast<void**>(&env), JNI_VERSION_1_6) == JNI_OK) {
            focus_watch_start(vm, env);
            // The overlay's display density, read here on a Java thread before the app's first frame.
            hud_init(env);
        }
    });
    return g_started;
}

// Loads the 32-bit library `name` in the guest (again: the guest linker gives a loaded one's handle); 0, logged, when it
// cannot.
gaddr load(const std::string& name) {
    Guest& g = Guest::get();
    if (g_trace) log("trace: loading the 32-bit %s", name.c_str());
    gaddr h = g.dlopen(g_dir + "/" + name, RTLD_NOW);
    if (!h) log("arm32: cannot load the 32-bit %s: %s", name.c_str(), g.dlerror().c_str());
    return h;
}

// The file name in a path.
std::string file_name(const std::string& path) { return path.substr(path.rfind('/') + 1); }

}  // namespace

}  // namespace arm32

// Called by every proxy's JNI_OnLoad with the proxy's own path.
extern "C" __attribute__((visibility("default"))) jint arm32_proxy_onload(JavaVM* vm, const char* self_path) {
    using namespace arm32;
    const std::string self = self_path ? self_path : "";
    const std::string name = file_name(self);
    if (!start(vm, self)) return JNI_ERR;
    Guest& g = Guest::get();
    gaddr h = load(name);
    if (!h) return JNI_ERR;
    // Native methods the library implements by name rather than registering them.
    JNIEnv* env = nullptr;
    if (vm->GetEnv(reinterpret_cast<void**>(&env), JNI_VERSION_1_6) == JNI_OK) jni_bind_exports(env, h, g_dir + "/libarm32g-" + name);
    unity_library_loaded(name, h);
    gaddr onload = g.dlsym(h, "JNI_OnLoad");
    jint version = onload ? jni_call_onload(onload) : JNI_VERSION_1_6;
    if (g_trace) log("trace: %s loaded, JNI_OnLoad returned %#x", name.c_str(), version);
    return version;
}

// Called by a proxy's ANativeActivity_onCreate, when Android's NativeActivity opened it (`self_path`) for the app's
// activity. Without a 32-bit ANativeActivity_onCreate to call the activity is finished, as there is nothing to run it.
extern "C" __attribute__((visibility("default"))) void arm32_proxy_native_activity(ANativeActivity* activity, void* saved,
                                                                                std::size_t saved_size, const char* self_path) {
    using namespace arm32;
    const std::string self = self_path ? self_path : "";
    const std::string name = file_name(self);
    gaddr h = start(activity->vm, self) ? load(name) : 0;
    gaddr on_create = h ? Guest::get().dlsym(h, "ANativeActivity_onCreate") : 0;
    if (h && !on_create) log("arm32: the 32-bit %s has no ANativeActivity_onCreate", name.c_str());
    if (h) unity_library_loaded(name, h);
    if (g_trace && on_create) log("trace: starting the native activity of the 32-bit %s", name.c_str());
    if (!on_create || !native_activity_create(activity, on_create, saved, saved_size)) {
        log("arm32: the native activity of %s cannot start", name.c_str());
        ANativeActivity_finish(activity);
    }
}
