// Diagnostics: stderr for the command-line runner, the Android log in an app, and in an app whose report folder exists
// a file there for each session, which a user can hand over with a bug report.
#include "own_fds.h"
#include "report_sessions.h"
#include "runtime.h"
#include "settings.h"

#ifdef __ANDROID__
#include <android/log.h>
#include <sys/system_properties.h>
#endif
#include <algorithm>
#include <atomic>
#include <cerrno>
#include <cstdarg>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <ctime>
#include <dirent.h>
#include <fcntl.h>
#include <mutex>
#include <set>
#include <sys/uio.h>  // writev
#include <unistd.h>  // _exit

namespace arm32 {

namespace {

// The report folder's session file (log_reports_start), -1 while there is none; its path, and how much of the current
// part is written. The lock keeps lines whole and in order across threads, and a part's switch in one piece.
std::atomic<int> g_report_fd{-1};
// Where log() writes its lines when stderr is closed: the runner's own copy of it (log_fallback), -1 for none.
std::atomic<int> g_log_fallback{-1};
std::string g_report_path;
std::size_t g_report_size = 0;
std::mutex g_report_lock;
// A session's log is at most two parts of 2 MB: the part that fills up becomes <name>.1, replacing the one before it,
// so a session keeps its last 2 to 4 MB, enough for some minutes of stats and every hang dump of them.
constexpr std::size_t kReportPart = 2u << 20;
// Sessions kept in the folder, this one included: older ones are removed at a start.
constexpr int kReportSessions = 3;

// A system property's value, "" when unset or on a Linux host.
std::string property(const char* name) {
#ifdef __ANDROID__
    char value[PROP_VALUE_MAX] = "";
    __system_property_get(name, value);
    return value;
#else
    (void)name;
    return {};
#endif
}

// The first lines of each part: what ran where, without anything that names a person or a device (no serial, no
// account, no user): the runtime's version, its host architecture, the Android release and the phone's model.
void write_header(int fd) {
    char line[512];
    const int n = std::snprintf(line, sizeof line, "arm32on64 runtime %s, %s, Android %s (SDK %s), %s %s\n", ARM32ON64_VERSION,
#if defined(__aarch64__)
                                "arm64-v8a",
#else
                                "x86_64",
#endif
                                property("ro.build.version.release").c_str(), property("ro.build.version.sdk").c_str(),
                                property("ro.product.manufacturer").c_str(), property("ro.product.model").c_str());
    if (n > 0) g_report_size += static_cast<std::size_t>(write(fd, line, std::min(static_cast<std::size_t>(n), sizeof line - 1)));
}

// One line into the session file with its wall-clock time, the part switched when full. Under g_report_lock.
void report_line(const char* text, std::size_t length) {
    timespec now{};
    clock_gettime(CLOCK_REALTIME, &now);
    tm local{};
    localtime_r(&now.tv_sec, &local);
    char stamp[32];
    const int n = std::snprintf(stamp, sizeof stamp, "%02d:%02d:%02d.%03ld ", local.tm_hour, local.tm_min, local.tm_sec, now.tv_nsec / 1000000);
    // Time, text and the line's end in one system call: one append, however many threads log.
    iovec parts[3] = {{stamp, n > 0 ? static_cast<std::size_t>(n) : 0}, {const_cast<char*>(text), length}, {const_cast<char*>("\n"), 1}};
    g_report_size += static_cast<std::size_t>(std::max<ssize_t>(0, writev(g_report_fd.load(), parts, 3)));
    if (g_report_size < kReportPart) return;
    // Full: this part becomes the older one, and a new part starts with the header again, so each part says what ran.
    close(g_report_fd.load());
    own_fd(g_report_fd.load(), false);
    rename(g_report_path.c_str(), (g_report_path + ".1").c_str());
    const int fd = open(g_report_path.c_str(), O_WRONLY | O_CREAT | O_TRUNC | O_APPEND | O_CLOEXEC, 0600);
    // The runtime's own, which the guest cannot close (own_fds.h).
    own_fd(fd, true);
    g_report_size = 0;
    if (fd >= 0) write_header(fd);
    g_report_fd.store(fd);
}

}  // namespace

// Off until settings_load reads the settings: a line written before that is not worth a property lookup per call.
bool g_trace = false;
bool g_stats = false;

void log_reports_start() {
    const std::string& package = app_package();
    if (package.empty()) return;
    // The app's own folder on the shared storage, which it may write without any permission; the runtime writes there
    // only when the folder was made for it, so an app packed without reports leaves nothing behind.
    const std::string dir = "/sdcard/Android/data/" + package + "/files/arm32on64";
    DIR* d = opendir(dir.c_str());
    if (!d) return;
    // The sessions there now, by name: session-<date>-<time>-<pid>.log, so that the names sort by when they started.
    std::set<std::string> sessions;
    while (dirent* e = readdir(d)) {
        const std::string name = e->d_name;
        if (name.rfind("session-", 0) != 0) continue;
        sessions.insert(name.substr(0, name.find(".log")));
    }
    closedir(d);
    // Room for this one: every session of an ended process but the newest kReportSessions - 1 goes, with both its parts.
    // A session that another process of the app still writes stays, the app's main process's while a second one starts.
    for (const std::string& old : sessions_to_remove(sessions, static_cast<std::size_t>(kReportSessions - 1), session_still_written)) {
        unlink((dir + "/" + old + ".log").c_str());
        unlink((dir + "/" + old + ".log.1").c_str());
    }
    const std::time_t now = std::time(nullptr);
    tm local{};
    localtime_r(&now, &local);
    char name[64];
    std::snprintf(name, sizeof name, "/session-%04d%02d%02d-%02d%02d%02d-%d.log", local.tm_year + 1900, local.tm_mon + 1, local.tm_mday,
                  local.tm_hour, local.tm_min, local.tm_sec, static_cast<int>(getpid()));
    std::lock_guard<std::mutex> lock(g_report_lock);
    g_report_path = dir + name;
    const int fd = open(g_report_path.c_str(), O_WRONLY | O_CREAT | O_TRUNC | O_APPEND | O_CLOEXEC, 0600);
    if (fd < 0) {
        // Only the Android log then; it says why, once.
        const int error = errno;
        g_report_path.clear();
#ifdef __ANDROID__
        __android_log_print(ANDROID_LOG_WARN, "arm32", "arm32: no session log in the report folder: %s", std::strerror(error));
#else
        (void)error;
#endif
        return;
    }
    g_report_size = 0;
    own_fd(fd, true);
    write_header(fd);
    // Published last: log() starts writing here once the header is in.
    g_report_fd.store(fd);
}

void exit_now(int code) {
    std::fflush(stdout);
    std::fflush(stderr);
    // _exit: no destructors and no atexit handlers, which could wait for a lock another thread holds in guest code.
    _exit(code);
}

void log_fallback(int fd) { g_log_fallback.store(fd); }

void log(const char* fmt, ...) {
    // A caller may still read errno after logging, and a write to a closed stderr sets it.
    const int saved_errno = errno;
    // One more than a line has, for its end.
    char buf[1024 + 1];
    va_list ap;
    va_start(ap, fmt);
    std::vsnprintf(buf, sizeof buf - 1, fmt, ap);
    va_end(ap);
    // The line and its end in one write: two could interleave with another thread's.
    const std::size_t length = std::strlen(buf);
    buf[length] = '\n';
    // To stderr, wherever the guest has led it (it shares the number); when the guest has closed it, to the copy.
    if (write(2, buf, length + 1) < 0 && errno == EBADF) {
        if (const int fallback = g_log_fallback.load(std::memory_order_relaxed); fallback >= 0) (void)!write(fallback, buf, length + 1);
    }
    buf[length] = 0;
#ifdef __ANDROID__
    __android_log_write(ANDROID_LOG_INFO, "arm32", buf);
#endif
    // The session file, when the report folder has one: checked without the lock first, as every line asks.
    if (g_report_fd.load(std::memory_order_relaxed) >= 0) {
        std::lock_guard<std::mutex> lock(g_report_lock);
        if (g_report_fd.load() >= 0) report_line(buf, length);
    }
    errno = saved_errno;
}

}  // namespace arm32
