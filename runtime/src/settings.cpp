// The runtime's settings (settings.h): the environment, the per-app and device-wide system properties, the app's saved
// settings and the baked file.
#include "settings.h"

#include "runtime.h"

#ifdef __ANDROID__
#include <sys/system_properties.h>
#endif
#include <cctype>
#include <cstdlib>
#include <cstring>
#include <fcntl.h>
#include <map>
#include <sys/stat.h>
#include <unistd.h>

namespace arm32 {

namespace {

// The key=value pairs of the app's saved settings and of the baked file; written once by settings_load before any guest
// thread runs, read-only after.
std::map<std::string, std::string> g_saved, g_file;

// Every key the runtime reads, for the log line of the settings in effect: the settings a user sets (README.md), then the
// test aids that only measurements and bug hunts turn (README.md, "Test aids").
constexpr const char* kKeys[] = {"framerate", "pacing", "latency", "unityfps", "scale", "upscale", "sharpness", "antialias", "brightness",
                                 "contrast", "saturation", "hud", "accuracy", "codecache", "stats", "trace",
                                 // test aids
                                 "adpf", "slowframe", "slowgpu", "fastmem", "fastneon", "fastatomics", "glcheck", "ownframe", "texdecode"};

// Spaces and tabs off both ends: a hand-written file may have them around the = or at a line's end, and a carriage
// return too when it was written on Windows.
std::string trim(const std::string& s) {
    std::size_t a = 0, b = s.size();
    while (a < b && std::isspace(static_cast<unsigned char>(s[a]))) ++a;
    while (b > a && std::isspace(static_cast<unsigned char>(s[b - 1]))) --b;
    return s.substr(a, b - a);
}

// A file's whole text through open and read, which an app's library folder allows; "" when it cannot be read.
std::string read_file(const std::string& path) {
    std::string text;
    int fd = open(path.c_str(), O_RDONLY | O_CLOEXEC);
    if (fd < 0) return text;
    char buf[4096];
    // Capped at 64 KB: a settings file has a few lines, and a wrong file named so must not fill the memory.
    for (ssize_t n; text.size() < 65536 && (n = read(fd, buf, sizeof buf)) > 0;) text.append(buf, static_cast<std::size_t>(n));
    close(fd);
    return text;
}

// A system property's value, "" when unset. Names longer than 31 bytes are only found on Android 8 and later, which
// lifted the old limit; the per-app ones of long package names are left unread on older systems.
std::string property(const std::string& name) {
#ifdef __ANDROID__
    char value[PROP_VALUE_MAX] = "";
    __system_property_get(name.c_str(), value);
    return value;
#else
    // A Linux host (the command-line runner on the build machine) has no system properties.
    (void)name;
    return {};
#endif
}

// The package name from /proc/self/cmdline: its first string up to a ':', when that looks like a package (letters,
// digits, '_' and '.', with at least one dot); a path or a plain program name is no package.
std::string find_package() {
    std::string name = read_file("/proc/self/cmdline");
    name = name.substr(0, name.find('\0'));
    name = name.substr(0, name.find(':'));
    if (name.find('.') == std::string::npos) return {};
    for (char c : name) {
        if (!std::isalnum(static_cast<unsigned char>(c)) && c != '_' && c != '.') return {};
    }
    return name;
}

// key=value lines into `out`: a comment runs from # to the line's end; a line without = is ignored, as is an empty key.
// Keys are matched without case, as a hand-written file may spell them otherwise.
void parse(const std::string& text, std::map<std::string, std::string>& out) {
    std::size_t start = 0;
    while (start < text.size()) {
        std::size_t end = text.find('\n', start);
        if (end == std::string::npos) end = text.size();
        std::string line = text.substr(start, end - start);
        start = end + 1;
        line = trim(line.substr(0, line.find('#')));
        const std::size_t eq = line.find('=');
        if (eq == std::string::npos) continue;
        std::string key = trim(line.substr(0, eq));
        for (char& c : key) c = static_cast<char>(std::tolower(static_cast<unsigned char>(c)));
        if (!key.empty()) out[key] = trim(line.substr(eq + 1));
    }
}

// The app's saved settings file, in its private data folder: /data/user/<user>/<package>, the user being the app's uid
// divided by 100000 as Android numbers them, or /data/data/<package>, the older name of user 0's. The app's own
// process can read it and the device's shell user cannot, so it is written for the app (the packed app's bootstrap
// does, on `arm32on64 set`) and kept across starts and updates, unlike a property, which a restart clears.
std::string saved_settings_text(const std::string& package) {
    const std::string tail = "/" + package + "/files/arm32on64/settings";
    std::string text = read_file("/data/user/" + std::to_string(getuid() / 100000) + tail);
    if (text.empty()) text = read_file("/data/data" + tail);
    return text;
}

// The app's private data folder, /data/user/<user>/<package> as Android names it since 4.2, or /data/data/<package>, the
// older name of user 0's; "" when neither can be written.
std::string data_folder(const std::string& package) {
    for (const std::string& base : {"/data/user/" + std::to_string(getuid() / 100000) + "/" + package, "/data/data/" + package}) {
        if (access(base.c_str(), W_OK) == 0) return base;
    }
    return {};
}

// A setting and where it came from, for the log: "env", "app", "device", "saved", "file", or "" for none.
std::string lookup(const char* key, const char** from) {
    std::string upper = "ARM32ON64_";
    for (const char* k = key; *k; ++k) upper += static_cast<char>(std::toupper(static_cast<unsigned char>(*k)));
    if (const char* e = std::getenv(upper.c_str()); e && *e) {
        *from = "env";
        return e;
    }
    const std::string& package = app_package();
    if (!package.empty()) {
        std::string v = property("debug.arm32on64." + package + "." + key);
        if (!v.empty()) {
            *from = "app";
            return v;
        }
    }
    std::string v = property(std::string("debug.arm32on64.") + key);
    if (!v.empty()) {
        *from = "device";
        return v;
    }
    if (auto it = g_saved.find(key); it != g_saved.end() && !it->second.empty()) {
        *from = "saved";
        return it->second;
    }
    if (auto it = g_file.find(key); it != g_file.end() && !it->second.empty()) {
        *from = "file";
        return it->second;
    }
    *from = "";
    return {};
}

// What the runtime started with, for the settings screen on the phone (the bootstrap's Panel): it tells from this which
// choices made since then wait for the app's next start. Written beside the saved settings, files/arm32on64/started:
// the process's id on the first line, so that the screen knows it is this run's, then key=value for each setting with a
// value, as read here. Through a file renamed over it, so that the screen never reads half of one. Nothing is said when
// it cannot be written: the screen then goes by what the settings were when the app's process started.
void write_started(const std::string& package) {
    const std::string base = data_folder(package);
    if (base.empty()) return;
    // The folders the bootstrap makes when it first saves a setting, there already in most apps.
    const std::string files = base + "/files", own = files + "/arm32on64";
    mkdir(files.c_str(), 0700);
    mkdir(own.c_str(), 0700);
    std::string text = std::to_string(static_cast<int>(getpid())) + "\n";
    for (const char* key : kKeys) {
        const char* from = nullptr;
        const std::string v = lookup(key, &from);
        // A line each: a value that would run onto the next one is left out, and is the default to the screen.
        if (!v.empty() && v.find_first_of("\r\n") == std::string::npos) text += std::string(key) + "=" + v + "\n";
    }
    const std::string part = own + "/started.part", path = own + "/started";
    // Only this app reads it: the runtime runs as the app.
    const int fd = open(part.c_str(), O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0600);
    if (fd < 0) return;
    const bool whole = write(fd, text.data(), text.size()) == static_cast<ssize_t>(text.size());
    close(fd);
    if (!whole || rename(part.c_str(), path.c_str()) != 0) unlink(part.c_str());
}

}  // namespace

const std::string& app_package() {
    // Read once: a process keeps its name, and the lookups above ask for it at every setting.
    static const std::string package = find_package();
    return package;
}

std::string setting(const char* key) {
    const char* from = nullptr;
    return lookup(key, &from);
}

bool setting_on(const char* key, bool fallback) {
    std::string v = setting(key);
    for (char& c : v) c = static_cast<char>(std::tolower(static_cast<unsigned char>(c)));
    if (v == "on" || v == "1" || v == "true" || v == "yes") return true;
    if (v == "off" || v == "0" || v == "false" || v == "no") return false;
    return fallback;
}

void settings_load(const std::string& lib_dir) {
    // Both files only in an app (a library folder given): the command-line runner reads the environment alone.
    if (!lib_dir.empty()) {
        parse(read_file(lib_dir + "/libarm32on64-settings.so"), g_file);
        if (!app_package().empty()) parse(saved_settings_text(app_package()), g_saved);
    }
    // The switches that diagnostics read as globals at every call, set from the settings now that the file is known.
    g_trace = setting_on("trace", false);
    g_stats = setting_on("stats", false);
    // One line for the report: every setting that is not its default, and where it came from.
    std::string line;
    for (const char* key : kKeys) {
        const char* from = nullptr;
        const std::string v = lookup(key, &from);
        if (!v.empty()) line += std::string(line.empty() ? "" : ", ") + key + "=" + v + " (" + from + ")";
    }
    // The command-line runner says nothing when nothing is set: its output is what the tests read.
    if (!line.empty() || !lib_dir.empty()) log("arm32: settings: %s", line.empty() ? "all defaults" : line.c_str());
    // In an app, for its settings screen: what this run goes by.
    if (!lib_dir.empty() && !app_package().empty()) write_started(app_package());
}

}  // namespace arm32
