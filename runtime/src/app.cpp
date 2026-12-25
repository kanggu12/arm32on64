// The runtime inside an Android app.
//
// The APK's lib/<abi> holds, next to the runtime, the guest's files under names the package
// installer extracts and the host linker never confuses with its own: libarm32s-<name> for the
// guest system (linker, C library, agent) and libarm32g-<name> for the app's 32-bit libraries.
// In their place under their own names are proxy libraries: Java loads a proxy, whose
// JNI_OnLoad starts the guest once, loads the 32-bit library of the same name in it and runs
// that library's JNI_OnLoad; Android's NativeActivity opens one and calls its
// ANativeActivity_onCreate, which does the same with the 32-bit library's. Each proxy ends in the
// name of the library it stands for, so that a copy under another name or in another folder, as
// Qt's apps make of their plugins, still stands for it. The settings the app was packed with are
// libarm32on64-settings.so beside them (settings.h).
#include "gl_bridge.h"
#include "hud.h"
#include "jni_bridge.h"
#include "load_path.h"
#include "native_activity.h"
#include "own_frame.h"
#include "pad_input.h"
#include "settings.h"
#include "unity.h"

#include <algorithm>
#include <atomic>
#include <cctype>
#include <android/native_activity.h>
#include <climits>
#include <cstdlib>
#include <dlfcn.h>
#include <fcntl.h>
#include <mutex>
#include <string_view>
#include <sys/stat.h>
#include <unistd.h>

namespace arm32 {

namespace {

std::once_flag g_start_once;
bool g_started = false;
// Whether a stand-in has called in (runtime_reached).
std::atomic<bool> g_reached{false};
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

// What a proxy ends in, before the name: after the library itself, where no linker looks. The packer writes it
// (internal/pack).
constexpr std::string_view kProxyMark = "\narm32on64 proxy for ";

// The name of the 32-bit library that the file at `path` stands for; empty when it is no proxy, or one without a name.
// A symbolic link is followed only with follow.
std::string stands_for(const std::string& path, bool follow) {
    // Not waiting, should the name be a pipe's.
    const int fd = open(path.c_str(), O_RDONLY | O_CLOEXEC | O_NONBLOCK | (follow ? 0 : O_NOFOLLOW));
    if (fd < 0) return "";
    // The mark and the longest name a file can have.
    char end[kProxyMark.size() + NAME_MAX];
    struct stat st {};
    ssize_t n = 0;
    if (fstat(fd, &st) == 0 && S_ISREG(st.st_mode)) n = pread(fd, end, sizeof end, std::max<off_t>(0, st.st_size - static_cast<off_t>(sizeof end)));
    close(fd);
    if (n <= 0) return "";
    const std::string_view text(end, static_cast<std::size_t>(n));
    const std::size_t at = text.rfind(kProxyMark);
    if (at == std::string_view::npos) return "";
    const std::string_view name = text.substr(at + kProxyMark.size());
    return name.find('/') == std::string_view::npos ? std::string(name) : "";
}

// The 32-bit library instead of a proxy for it, wherever that is: in a folder of the app's, or in the library folder by
// its other name (/data/data/<package>/lib). Other files are themselves.
std::string app_contents(const std::string& host, bool follow) {
    // Only what is named as a library, so that every other file is opened but once; the runtime's own are known.
    if (host.find(".so", host.rfind('/') + 1) == std::string::npos || host.rfind(g_dir + "/libarm32", 0) == 0) return host;
    const std::string name = stands_for(host, follow);
    if (name.empty()) return host;
    const std::string guest = g_dir + "/libarm32g-" + name;
    return exists(guest) ? guest : host;
}

// The names those files have for the guest (in /proc/self/maps and readlink).
std::string app_name(const std::string& host) {
    std::string g = g_dir + "/libarm32g-", s = g_dir + "/libarm32s-";
    if (host.rfind(g, 0) == 0) return g_dir + "/" + host.substr(g.size());
    if (host.rfind(s, 0) == 0) return "/system/lib/" + host.substr(s.size());
    return host;
}

// The app's code_cache folder, in its data folder (app_data_folders): Android empties it when the app or the system is
// updated, and leaves it out of backups. "" when there is none.
std::string app_code_cache() {
    for (const std::string& data : app_data_folders()) {
        const std::string folder = data + "/code_cache";
        struct stat st {};
        if (stat(folder.c_str(), &st) == 0 && S_ISDIR(st.st_mode)) return folder;
    }
    return {};
}

// This process's name as a file name: an app's second process ("<package>:<name>") runs other code than its first.
std::string process_file_name() {
    char buffer[256] = {};
    const int fd = open("/proc/self/cmdline", O_RDONLY | O_CLOEXEC);
    if (fd >= 0) {
        // The first argument, up to its zero.
        (void)!read(fd, buffer, sizeof buffer - 1);
        close(fd);
    }
    std::string name = buffer;
    // Only letters, digits, dots, dashes and underscores: no slash, and no colon either.
    for (char& c : name) {
        if (!std::isalnum(static_cast<unsigned char>(c)) && c != '.' && c != '-' && c != '_') c = '_';
    }
    return name.empty() ? app_package() : name;
}

// A variable of the process's environment as Java has it, copied into this library's environment. They are one and the
// same, but not under a translator (an arm64 runtime on an x86-64 phone): there this library has a C library of its own,
// whose environment was copied from the process's when it began, before the bootstrap set the variable with Os.setenv.
void copy_java_env(JavaVM* vm, const char* name) {
    JNIEnv* env = nullptr;
    // A thread that Java does not know has none to ask: the guesses of app_data_folders stand.
    if (vm->GetEnv(reinterpret_cast<void**>(&env), JNI_VERSION_1_6) != JNI_OK) return;
    // android.system.Os.getenv reads the C library that Os.setenv wrote to; System.getenv keeps what the process began with.
    jclass os = env->FindClass("android/system/Os");
    jmethodID get = os ? env->GetStaticMethodID(os, "getenv", "(Ljava/lang/String;)Ljava/lang/String;") : nullptr;
    if (!get) {
        env->ExceptionClear();
        if (os) env->DeleteLocalRef(os);
        return;
    }
    jstring key = env->NewStringUTF(name);
    auto value = static_cast<jstring>(env->CallStaticObjectMethod(os, get, key));
    if (env->ExceptionCheck()) {
        env->ExceptionClear();
        value = nullptr;
    }
    if (value) {
        if (const char* text = env->GetStringUTFChars(value, nullptr)) {
            setenv(name, text, 1);
            env->ReleaseStringUTFChars(value, text);
        }
        env->DeleteLocalRef(value);
    }
    env->DeleteLocalRef(key);
    env->DeleteLocalRef(os);
}

// Starts the runtime once, from the first proxy called: settings, the guest, the bridges. True when the guest runs.
bool start(JavaVM* vm) {
    std::call_once(g_start_once, [&] {
        // The runtime is always in the app's library folder; the proxy may be a copy somewhere else.
        Dl_info here{};
        dladdr(reinterpret_cast<const void*>(&app_path), &here);
        const std::string self = here.dli_fname ? here.dli_fname : "";
        g_dir = self.substr(0, self.rfind('/'));
        // The session's file in the app's report folder first, so that it holds every line from here on, then the
        // settings, which the rest of the start reads.
        log_reports_start();
        // Where the app's data is, as the bootstrap was told by Android (settings.h), before the settings read it.
        copy_java_env(vm, "ARM32ON64_APP_DATA");
        settings_load(g_dir);
        Guest& g = Guest::get();
        g.proc.path_hook = app_path;
        g.proc.name_hook = app_name;
        g.proc.content_hook = app_contents;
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
        // Whether the guest finds its libvulkan.so. With vulkan at auto, its default, only an app that cannot start without
        // it does, as packing found (a library of the app links it, or its engine has no OpenGL ES to fall back to): the
        // rest draw with OpenGL ES as before, with the runtime's picture settings, its HUD and its pacing.
        const std::string vulkan = setting("vulkan"), needs = packed_fact("vulkan");
        g.proc.vulkan = vulkan == "on" || (vulkan != "off" && !needs.empty());
        if (vulkan == "on" || vulkan == "off") log("arm32: vulkan: %s (vulkan=%s)", g.proc.vulkan ? "offered" : "not offered", vulkan.c_str());
        else if (g.proc.vulkan) log("arm32: vulkan: offered, as the app needs it: %s", needs.c_str());
        // Translations kept from the earlier starts of this process, before the guest's own start translates the first
        // (codecache=on; check is a test aid).
        const bool check = setting("codecache") == "check";
        if (check || setting_on("codecache", true)) {
            const std::string folder = app_code_cache();
            if (!folder.empty()) open_kept_blocks(g.proc, folder + "/arm32on64", process_file_name(), check);
            // The session log says why a start translated everything anew.
            else log("arm32: code cache: off, the app has no code_cache folder");
        } else {
            log("arm32: code cache: off (codecache=off)");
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
        // libjnigraphics, libOpenSLES, libaaudio, libmediandk and libvulkan.
        gl_register();
        vk_register();
        egl_register();
        android_register();
        android_newer_register();
        input_register();
        native_activity_register();
        opensl_register();
        pixels_register();
        aaudio_register();
        media_register();
        // Hang dumps with tracing, performance counters with stats.
        start_diagnostics(g.proc);
        // The watch thread (Unity's focus, the phone's temperature); here FindClass still sees the app's classes.
        JNIEnv* env = nullptr;
        if (vm->GetEnv(reinterpret_cast<void**>(&env), JNI_VERSION_1_6) == JNI_OK) {
            focus_watch_start(vm, env);
            // A controller that goes, as the bootstrap hears of it.
            pad_listen(env, nullptr);
            // The overlay's display density, read here on a Java thread before the app's first frame.
            hud_init(env);
        }
        // Whether the app's frames go through a buffer of the runtime's, before its first EGL call.
        own_frame_init();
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

// The 32-bit library that the proxy at `self` stands for: the one it names, or else the one of the file's own name.
std::string library_of(const char* self) {
    const std::string path = self ? self : "";
    const std::string name = stands_for(path, true);
    return name.empty() ? path.substr(path.rfind('/') + 1) : name;
}

}  // namespace

bool runtime_reached() { return g_reached.load(); }

}  // namespace arm32

// Called by every proxy's JNI_OnLoad with the proxy's own path.
extern "C" __attribute__((visibility("default"))) jint arm32_proxy_onload(JavaVM* vm, const char* self_path) {
    using namespace arm32;
    // A library of the app reached the runtime, whatever comes of it.
    g_reached.store(true);
    const std::string name = library_of(self_path);
    if (!start(vm)) return JNI_ERR;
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
    g_reached.store(true);
    const std::string name = library_of(self_path);
    gaddr h = start(activity->vm) ? load(name) : 0;
    gaddr on_create = h ? Guest::get().dlsym(h, "ANativeActivity_onCreate") : 0;
    if (h && !on_create) log("arm32: the 32-bit %s has no ANativeActivity_onCreate", name.c_str());
    if (h) unity_library_loaded(name, h);
    if (g_trace && on_create) log("trace: starting the native activity of the 32-bit %s", name.c_str());
    if (!on_create || !native_activity_create(activity, on_create, saved, saved_size)) {
        log("arm32: the native activity of %s cannot start", name.c_str());
        ANativeActivity_finish(activity);
    }
}
