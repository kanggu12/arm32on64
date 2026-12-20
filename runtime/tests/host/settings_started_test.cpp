// Checks which process of an app writes what the runtime started with, and when (src/settings.cpp: settings_load and
// settings_started, which the bridges call when the app first draws to a window), on the build machine:
//   c++ -std=c++20 -Isrc tests/host/settings_started_test.cpp src/settings.cpp -o settings_started_test && ./settings_started_test
// It runs itself again as an app's processes: under the package's process name, which is how the runtime knows the app,
// with the app's data folder told in ARM32ON64_APP_DATA, as the packed app's bootstrap tells it. That folder is one of its
// own under TMPDIR (or /tmp), which it removes at the end.
#include "runtime.h"
#include "settings.h"

#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <dirent.h>
#include <string>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>
#include <vector>

// What settings.cpp needs of the rest of the runtime: the log goes nowhere here.
namespace arm32 {
bool g_trace = false;
bool g_stats = false;
void log(const char*, ...) {}
}  // namespace arm32

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const std::string& what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what.c_str());
}

std::string g_top, g_lib, g_own;
const char* const kPackage = "com.example.game";

// A file's text, "" when there is none.
std::string read(const std::string& path) {
    std::string text;
    if (FILE* f = std::fopen(path.c_str(), "rb")) {
        for (int c; (c = std::fgetc(f)) != EOF;) text += static_cast<char>(c);
        std::fclose(f);
    }
    return text;
}

// The files in the runtime's folder of the app's data.
std::vector<std::string> files() {
    std::vector<std::string> out;
    if (DIR* d = opendir(g_own.c_str())) {
        while (const dirent* e = readdir(d)) {
            if (std::strcmp(e->d_name, ".") && std::strcmp(e->d_name, "..")) out.push_back(e->d_name);
        }
        closedir(d);
    }
    return out;
}

// A process of the app, named `name`, doing `what` (load: the runtime loads and nothing draws to a window; draw: it
// draws to one; late: a setting changes between the load and the drawing), with hud set as a property would set it, or
// not. Its process id.
pid_t run(const char* name, const char* what, bool hud) {
    std::fflush(stdout);
    const pid_t child = fork();
    if (child == 0) {
        // As the bootstrap tells the runtime where the app's data is; hud from the environment, the runner's source.
        setenv("ARM32ON64_APP_DATA", (g_top + "/data/" + kPackage).c_str(), 1);
        if (hud) setenv("ARM32ON64_HUD", "on", 1);
        else unsetenv("ARM32ON64_HUD");
        char self[4096];
        const ssize_t n = readlink("/proc/self/exe", self, sizeof self - 1);
        if (n <= 0) _exit(2);
        self[n] = 0;
        // The process's name, which /proc/self/cmdline gives the runtime, is its first argument.
        char* args[] = {const_cast<char*>(name), const_cast<char*>(what), nullptr};
        execv(self, args);
        _exit(3);
    }
    int status = 0;
    waitpid(child, &status, 0);
    check(WIFEXITED(status) && WEXITSTATUS(status) == 0, std::string(name) + " " + what + " ran");
    return child;
}

// The part of a process of the app: what it does is its second argument.
int as_process(const std::string& what) {
    arm32::settings_load(g_lib);
    // Nothing is written before it draws to a window: the file there is an earlier process's, if any.
    if (read(g_own + "/started").rfind(std::to_string(getpid()) + "\n", 0) == 0) return 4;
    if (what == "load") return 0;
    // A setting changed after the load: the file says what was read then.
    if (what == "late") setenv("ARM32ON64_HUD", "on", 1);
    // The first window it draws to, and the frames after, which the runtime tells it of as well.
    arm32::settings_started();
    if (what == "draw-again") unsetenv("ARM32ON64_HUD");
    arm32::settings_started();
    return 0;
}

}  // namespace

int main(int argc, char** argv) {
    const char* tmp = std::getenv("TMPDIR");
    if (argc == 2) {
        g_top = std::getenv("ARM32ON64_APP_DATA");
        g_top = g_top.substr(0, g_top.rfind("/data/"));
        g_lib = g_top + "/lib";
        g_own = g_top + "/data/" + kPackage + "/files/arm32on64";
        return as_process(argv[1]);
    }
    std::string pattern = std::string(tmp && *tmp ? tmp : "/tmp") + "/settings_started_test.XXXXXX";
    std::vector<char> name(pattern.begin(), pattern.end());
    name.push_back('\0');
    if (!mkdtemp(name.data())) {
        std::printf("no folder for the test\n");
        return 1;
    }
    g_top = name.data();
    g_lib = g_top + "/lib";
    g_own = g_top + "/data/" + kPackage + "/files/arm32on64";
    // The app's library folder with the settings packed into it, and its data folder, which Android makes.
    mkdir(g_lib.c_str(), 0700);
    mkdir((g_top + "/data").c_str(), 0700);
    mkdir((g_top + "/data/" + kPackage).c_str(), 0700);
    if (FILE* f = std::fopen((g_lib + "/libarm32on64-settings.so").c_str(), "w")) {
        std::fputs("stats=on\n", f);
        std::fclose(f);
    }
    const std::string started = g_own + "/started";

    // A process that loads the runtime and draws to no window writes nothing.
    run(kPackage, "load", false);
    check(read(started).empty(), "no file from a process that does not draw");
    // The game's process draws: its id, and what it read.
    const pid_t game = run(kPackage, "draw", false);
    const std::string by_game = read(started);
    check(by_game == std::to_string(game) + "\nstats=on\n", "the process that draws writes its id and settings: " + by_game);
    // A second process of the app, started with another setting, that loads a library and draws nothing: the file stays
    // the game's.
    run((std::string(kPackage) + ":second").c_str(), "load", true);
    check(read(started) == by_game, "a second process that does not draw leaves the game's file");
    // The settings read at the start, not those of the drawing; written once, whatever changes after.
    const pid_t late = run(kPackage, "late", false);
    check(read(started) == std::to_string(late) + "\nstats=on\n", "what was read at the start, not when it drew");
    const pid_t again = run(kPackage, "draw-again", true);
    check(read(started) == std::to_string(again) + "\nhud=on\nstats=on\n", "written once");
    // No part file left behind: each process writes its own and renames it.
    bool parts = false;
    for (const std::string& f : files()) parts = parts || f.find(".part") != std::string::npos;
    check(!parts && files().size() == 1, "only the file itself in the folder");

    // The folders, empty again.
    unlink(started.c_str());
    rmdir(g_own.c_str());
    rmdir((g_top + "/data/" + kPackage + "/files").c_str());
    rmdir((g_top + "/data/" + kPackage).c_str());
    rmdir((g_top + "/data").c_str());
    unlink((g_lib + "/libarm32on64-settings.so").c_str());
    rmdir(g_lib.c_str());
    rmdir(g_top.c_str());
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures != 0;
}
