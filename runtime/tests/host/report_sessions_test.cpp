// Checks which session logs of the report folder a start removes (src/report_sessions.h) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/report_sessions_test.cpp -o report_sessions_test && ./report_sessions_test
// It makes no file: the names are made up, and the processes are this one, its parent and one that has ended.
#include "report_sessions.h"

#include <algorithm>
#include <cstdio>
#include <set>
#include <string>
#include <sys/wait.h>
#include <unistd.h>
#include <vector>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

// The name of a session of a process, started at an hour of a day.
std::string session(int hour, long pid) { return "session-20261220-" + std::to_string(1000000 + hour * 10000).substr(1) + "-" + std::to_string(pid); }

// The removed sessions, sorted, for comparing.
template <class F>
std::vector<std::string> removed(const std::set<std::string>& sessions, F still_written) {
    std::vector<std::string> gone = arm32::sessions_to_remove(sessions, 2, still_written);
    std::sort(gone.begin(), gone.end());
    return gone;
}

}  // namespace

int main() {
    check(arm32::session_pid("session-20261220-192020-23674") == 23674, "the process id after the last dash");
    check(arm32::session_pid("session-20261220-192020-") == 0 && arm32::session_pid("session-20261220-192020-12a") == 0 &&
              arm32::session_pid("session") == 0,
          "no id where the name has none");
    check(arm32::session_pid("session-20261220-192020-1234567890") == 0, "no id of ten digits");
    // Five sessions of processes that have ended: the newest two stay for the new one, the three before go.
    const auto none = [](long) { return false; };
    std::set<std::string> five;
    for (int h = 1; h <= 5; ++h) five.insert(session(h, 100 + h));
    check(removed(five, none) == std::vector<std::string>{session(1, 101), session(2, 102), session(3, 103)}, "the oldest of ended ones go");
    check(removed({session(1, 101), session(2, 102)}, none).empty(), "two ended ones stay");
    // The oldest session's process still writes it, as an app's main process does while a second process starts again
    // and again: it stays, and the two newest ended ones stay beside it.
    const auto first_runs = [](long pid) { return pid == 101; };
    check(removed(five, first_runs) == std::vector<std::string>{session(2, 102), session(3, 103)}, "a session still written stays, counted for none");
    // Every one still written: none goes.
    check(removed(five, [](long) { return true; }).empty(), "none goes while each is written");
    // A name without an id is of no process that is there.
    std::set<std::string> odd = five;
    odd.insert("session-20261220-000000-x");
    check(removed(odd, [](long pid) { return pid > 0; }).empty(), "only names with ids are asked about");
    check(removed(odd, none).size() == 4, "a name without an id goes as an ended one");
    // What kill tells: the parent is there, this process's own id is of an earlier process, and an ended child's is gone.
    check(arm32::session_still_written(getppid()), "a process that is there still writes its session");
    check(!arm32::session_still_written(getpid()), "a session of this process's own id was left by an earlier one");
    const pid_t child = fork();
    if (child == 0) _exit(0);
    waitpid(child, nullptr, 0);
    check(!arm32::session_still_written(child), "an ended process writes nothing");
    check(!arm32::session_still_written(0) && !arm32::session_still_written(-1), "no id is no process");
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures != 0;
}
