// The runtime's settings (settings.h): the environment, the per-app and device-wide system properties, the app's saved
// settings and the baked file.
#include "settings.h"

#include "runtime.h"
#include "settings_text.h"

#ifdef __ANDROID__
#include <sys/system_properties.h>
#endif
#include <algorithm>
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
// The facts of the baked file's comments (packed_fact), written with them.
std::map<std::string, std::string> g_facts;

// Every key the runtime reads, for the log line of the settings in effect: the settings a user sets (README.md), then the
// test aids that only measurements and bug hunts turn (README.md, "Test aids").
constexpr const char* kKeys[] = {"framerate", "pacing", "latency", "unityfps", "scale", "upscale", "sharpness", "antialias", "brightness",
                                 "contrast", "saturation", "hud", "accuracy", "codecache", "stats", "trace", "vulkan",
                                 // test aids
                                 "adpf", "slowframe", "slowgpu", "fastmem", "fastneon", "fastatomics", "glcheck", "ownframe", "texdecode"};

// A file's whole text through open and read, which an app's library folder allows; "" when it cannot be read.
std::string read_file(const std::string& path) {
    std::string text;
    int fd = open(path.c_str(), O_RDONLY | O_CLOEXEC);
    if (fd < 0) return text;
    char buf[4096];
    // The first 64 KB and no more (settings_text.h): a settings file has a few lines, and a wrong file named so must not
    // fill the memory. The bootstrap and the tool stop at the same byte.
    for (ssize_t n; text.size() < kSettingsMax && (n = read(fd, buf, std::min(sizeof buf, kSettingsMax - text.size()))) > 0;) {
        text.append(buf, static_cast<std::size_t>(n));
    }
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

// key=value lines into `out`, by the rules of settings_text.h.
void parse(const std::string& text, std::map<std::string, std::string>& out) { settings_parse(text, out); }

// The app's saved settings file, in its private data folder (app_data_folders). The app's own process can read it and
// the device's shell user cannot, so it is written for the app (the packed app's bootstrap does, on `arm32on64 set`) and
// kept across starts and updates, unlike a property, which a restart clears.
std::string saved_settings_text() {
    for (const std::string& folder : app_data_folders()) {
        std::string text = read_file(folder + "/files/arm32on64/settings");
        if (!text.empty()) return text;
    }
    return {};
}

// The app's private data folder that can be written: the one Android gave the bootstrap first (app_data_folders, which
// finds an app on a volume adopted as internal storage too), then /data/user/<user>/<package> as Android names it since
// 4.2, or /data/data/<package>, the older name of user 0's; "" when none can be written.
std::string data_folder(const std::string& package) {
    for (const std::string& base : app_data_folders()) {
        if (access(base.c_str(), W_OK) == 0) return base;
    }
    // The package asked for, where the runtime has none of its own yet.
    for (const std::string& base : {"/data/user/" + std::to_string(getuid() / 100000) + "/" + package, "/data/data/" + package}) {
        if (access(base.c_str(), W_OK) == 0) return base;
    }
    return {};
}

// A setting and where it came from, for the log: "env", "app", "device", "saved", "file", or "" for none. Each source's
// value as the setting takes it (settings_value): trimmed and in lower case, as the settings screen and the tool show
// it; one that is blank then says nothing, and the next source is asked.
std::string lookup(const char* key, const char** from) {
    std::string upper = "ARM32ON64_";
    for (const char* k = key; *k; ++k) upper += static_cast<char>(std::toupper(static_cast<unsigned char>(*k)));
    if (const char* e = std::getenv(upper.c_str()); e) {
        if (std::string v = settings_value(e); !v.empty()) {
            *from = "env";
            return v;
        }
    }
    const std::string& package = app_package();
    if (!package.empty()) {
        if (std::string v = settings_value(property("debug.arm32on64." + package + "." + key)); !v.empty()) {
            *from = "app";
            return v;
        }
    }
    if (std::string v = settings_value(property(std::string("debug.arm32on64.") + key)); !v.empty()) {
        *from = "device";
        return v;
    }
    // The files' values are kept as written (parse), and taken here the same way.
    if (auto it = g_saved.find(key); it != g_saved.end()) {
        if (std::string v = settings_value(it->second); !v.empty()) {
            *from = "saved";
            return v;
        }
    }
    if (auto it = g_file.find(key); it != g_file.end()) {
        if (std::string v = settings_value(it->second); !v.empty()) {
            *from = "file";
            return v;
        }
    }
    *from = "";
    return {};
}

// What the runtime started with, for the settings screen on the phone (the bootstrap's Panel), as settings_load read it:
// the process's id on the first line, so that the screen knows it is this run's, then key=value for each setting with a
// value. settings_started writes it once the app draws to a window; "" in a process that is no app's.
std::string g_started_text;

// The text of the file above, from the settings as they are now.
std::string started_text() {
    std::string text = std::to_string(static_cast<int>(getpid())) + "\n";
    for (const char* key : kKeys) {
        const char* from = nullptr;
        const std::string v = lookup(key, &from);
        // A line each: a value that would run onto the next one is left out, and is the default to the screen.
        if (!v.empty() && v.find_first_of("\r\n") == std::string::npos) text += std::string(key) + "=" + v + "\n";
    }
    return text;
}

// The screen tells from the file which choices made since the start wait for the app's next start. Written beside the
// saved settings, files/arm32on64/started, through a file of this process's own renamed over it, so that the screen never
// reads half of one and two processes writing at once do not cut each other's. Nothing is said when it cannot be
// written: the screen then goes by what the settings were when the app's process started.
void write_started(const std::string& package, const std::string& text) {
    const std::string base = data_folder(package);
    if (base.empty()) return;
    // The folders the bootstrap makes when it first saves a setting, there already in most apps.
    const std::string files = base + "/files", own = files + "/arm32on64";
    mkdir(files.c_str(), 0700);
    mkdir(own.c_str(), 0700);
    const std::string part = own + "/started." + std::to_string(static_cast<int>(getpid())) + ".part", path = own + "/started";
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

std::vector<std::string> app_data_folders() {
    std::vector<std::string> folders;
    const std::string& package = app_package();
    if (package.empty()) return folders;
    // The folder the bootstrap was given, when it names one of this package's: a whole path, ending in the package.
    const char* given = std::getenv("ARM32ON64_APP_DATA");
    const std::string told = given ? given : "";
    const bool ours = told.size() > package.size() + 1 && told[0] == '/' &&
                      told.compare(told.size() - package.size() - 1, std::string::npos, "/" + package) == 0;
    // Then where Android keeps it on internal storage: the user is the app's uid divided by 100000, and /data/data is the
    // older name of user 0's.
    for (const std::string& folder : {ours ? told : std::string(), "/data/user/" + std::to_string(getuid() / 100000) + "/" + package, "/data/data/" + package}) {
        struct stat st {};
        if (!folder.empty() && stat(folder.c_str(), &st) == 0 && S_ISDIR(st.st_mode) &&
            std::find(folders.begin(), folders.end(), folder) == folders.end()) {
            folders.push_back(folder);
        }
    }
    return folders;
}

std::string setting(const char* key) {
    const char* from = nullptr;
    return lookup(key, &from);
}

std::string packed_fact(const char* name) {
    auto it = g_facts.find(name);
    return it == g_facts.end() ? std::string() : it->second;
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
        const std::string baked = read_file(lib_dir + "/libarm32on64-settings.so");
        parse(baked, g_file);
        settings_facts(baked, g_facts);
        if (!app_package().empty()) parse(saved_settings_text(), g_saved);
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
    // In an app, for its settings screen: what this run goes by, as read now, written once it draws (settings_started).
    if (!lib_dir.empty() && !app_package().empty()) g_started_text = started_text();
}

void settings_started() {
    // Once a process: the first window it draws to, of however many threads draw.
    static std::atomic<bool> written{false};
    if (g_started_text.empty() || written.exchange(true)) return;
    write_started(app_package(), g_started_text);
}

}  // namespace arm32
