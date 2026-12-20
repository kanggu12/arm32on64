// Which session logs of the report folder go when a session starts (log.cpp): one place, which its host test checks.
//
// A session's log is session-<date>-<time>-<pid>.log (and .log.1, its older part), so that the names sort by when the
// sessions started. A start keeps the newest few sessions of processes that have ended, and every session of a process of
// the app that is still there: an app's second process starts the runtime too, now and then, and would otherwise remove
// the log that the app's main process is still writing, which the report then lacks.
#pragma once

#include <csignal>
#include <cstddef>
#include <set>
#include <string>
#include <unistd.h>
#include <vector>

namespace arm32 {

// The process id in a session's name: the number after its last '-', or 0 where there is none. At most nine digits,
// never 0 or below, which kill would take for a group or every process.
inline long session_pid(const std::string& name) {
    const std::size_t dash = name.rfind('-');
    if (dash == std::string::npos || dash + 1 == name.size() || name.size() - dash - 1 > 9) return 0;
    long id = 0;
    for (std::size_t i = dash + 1; i < name.size(); ++i) {
        // Anything but a digit: no process's.
        if (name[i] < '0' || name[i] > '9') return 0;
        id = id * 10 + (name[i] - '0');
    }
    return id;
}

// Whether the process of a session is still there and of this app's user, which is all kill with no signal tells (as the
// code cache asks of its logs). A session of this process's own id was left by an earlier process of that id, which has
// ended. A process of another app's user that has the id now says nothing of the session, which is taken as ended.
inline bool session_still_written(long pid) {
    return pid > 0 && pid != static_cast<long>(getpid()) && kill(static_cast<pid_t>(pid), 0) == 0;
}

// The sessions (their names without .log) to remove so that `keep` sessions of ended processes stay beside the new one:
// the oldest of those. A session that `still_written` says a process still writes stays, and counts for none of them.
template <class StillWritten>
std::vector<std::string> sessions_to_remove(const std::set<std::string>& sessions, std::size_t keep, StillWritten still_written) {
    std::vector<std::string> gone;
    std::size_t kept = 0;
    // Newest first: the names sort by when the sessions started.
    for (auto it = sessions.rbegin(); it != sessions.rend(); ++it) {
        if (still_written(session_pid(*it))) continue;
        // One of the newest of the ended ones: kept.
        if (kept < keep) {
            ++kept;
            continue;
        }
        gone.push_back(*it);
    }
    return gone;
}

}  // namespace arm32
