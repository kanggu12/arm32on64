// The guest's timers that end in a signal: timer_create and the interval timer of setitimer (ITIMER_REAL).
//
// Each is a timer descriptor of the host's, which has the same clocks, intervals and absolute times, tells the time left
// the same way, and counts the expirations nobody read yet. One thread of the runtime's waits on all of them and sends the
// guest the signal of the one that expired. (A timer of the host kernel's own would send a host thread a signal that
// Android's runtime may use itself.)
#include "runtime.h"

#include <cerrno>
#include <csignal>
#include <map>
#include <memory>
#include <mutex>
#include <sys/epoll.h>
#include <sys/timerfd.h>
#include <thread>
#include <unistd.h>

namespace arm32 {

namespace {

// What a timer does when it expires (sigev_notify): a signal to the process, nothing (the program asks for the time
// left), or a signal to one thread, which is how the C library makes the timers that call a function.
constexpr int kSigevSignal = 0, kSigevNone = 1, kSigevThreadId = 4;

struct GuestTimer {
    int fd = -1;
    int notify = kSigevSignal;
    int signal = 0;
    int tid = 0;              // the thread signalled, 0 for any of the process
    std::uint32_t value = 0;  // the program's own word, handed to the handler
    std::uint32_t overrun = 0;
};

// Never destroyed: the waiting thread uses them until the process ends.
struct Timers {
    std::mutex lock;
    std::map<int, GuestTimer> by_id;
    int next_id = 1;
    int epoll = -1;
};
Timers& timers() {
    static auto* t = new Timers;
    return *t;
}

// The interval timer's place among the others: timer_create gives numbers from 1 up.
constexpr int kIntervalTimer = 0;

// The thread that waits for the timers and sends their signals.
void wait_for_timers(Process* p, int epoll) {
    pthread_setname_np(pthread_self(), "arm32 timers");
    for (;;) {
        epoll_event ev[8];
        const int n = epoll_wait(epoll, ev, 8, -1);
        for (int i = 0; i < n; ++i) {
            const auto id = static_cast<int>(ev[i].data.u32);
            GuestTimer fired;
            {
                std::lock_guard<std::mutex> l(timers().lock);
                auto it = timers().by_id.find(id);
                // Deleted meanwhile, or set again, which empties the descriptor.
                std::uint64_t times = 0;
                if (it == timers().by_id.end() || read(it->second.fd, &times, sizeof times) != sizeof times) continue;
                it->second.overrun = static_cast<std::uint32_t>(times - 1);
                fired = it->second;
            }
            if (fired.notify == kSigevNone) continue;
            // SI_TIMER with the timer, its overrun and the program's word; SI_KERNEL for the interval timer.
            const SigInfo info = id == kIntervalTimer ? SigInfo{0x80, {0, 0, 0}}
                                                      : SigInfo{-2, {static_cast<std::uint32_t>(id), fired.overrun, fired.value}};
            // A thread that has ended gets none, as on Linux.
            p->send_signal(fired.tid, fired.signal, &info);
        }
    }
}

// Sets a descriptor (when now is given) and tells what it was set to before, as the kernel's own timers answer.
int set_or_tell(int fd, int flags, const itimerspec* now, itimerspec& before) {
    itimerspec next{};
    if (now) next = *now;
    // Stopped, a timer has no interval either; the descriptor would keep it.
    if (next.it_value.tv_sec == 0 && next.it_value.tv_nsec == 0) next.it_interval = {};
    if ((now ? timerfd_settime(fd, flags, &next, &before) : timerfd_gettime(fd, &before)) < 0) return -errno;
    // One that runs again and again and has just expired has a moment left, not none, which would say that it is stopped.
    const bool repeats = before.it_interval.tv_sec != 0 || before.it_interval.tv_nsec != 0;
    if (repeats && before.it_value.tv_sec == 0 && before.it_value.tv_nsec == 0) before.it_value.tv_nsec = 1000;  // seen in microseconds too
    return 0;
}

// Makes the descriptor of a timer and has it waited for. Called with the lock held; 0 or a negative errno.
int add_timer(Process& p, int id, int clock, GuestTimer timer) {
    Timers& all = timers();
    if (all.epoll < 0) {
        const int epoll = epoll_create1(EPOLL_CLOEXEC);
        if (epoll < 0) return -errno;
        try {
            std::thread(wait_for_timers, &p, epoll).detach();
        } catch (const std::system_error& e) {
            // No thread to wait with (the process or the user at their most threads, or no memory for a stack): no timer,
            // as the kernel answers when it has no room for one, which a program can handle; the next one tries again.
            log("arm32: no thread for the guest's timers: %s", e.what());
            close(epoll);
            return -EAGAIN;
        }
        // Kept once its thread waits on it.
        all.epoll = epoll;
    }
    // Not blocking: the wait is the epoll's, and an expiration read by nobody else is gone when the timer is set again.
    timer.fd = timerfd_create(clock, TFD_NONBLOCK | TFD_CLOEXEC);
    if (timer.fd < 0) return -errno;
    epoll_event ev{};
    ev.events = EPOLLIN;
    ev.data.u32 = static_cast<std::uint32_t>(id);
    all.by_id[id] = timer;
    if (epoll_ctl(all.epoll, EPOLL_CTL_ADD, timer.fd, &ev) < 0) {
        const int e = errno;
        close(timer.fd);
        all.by_id.erase(id);
        return -e;
    }
    return 0;
}

}  // namespace

int guest_timer_create(Process& p, int clock, const GuestSigevent* event, int& id) {
    Timers& all = timers();
    std::lock_guard<std::mutex> l(all.lock);
    id = all.next_id;
    GuestTimer timer;
    if (event) {
        timer.notify = event->notify;
        timer.signal = event->signal;
        timer.value = event->value;
        if (timer.notify == kSigevThreadId) timer.tid = event->tid;
        else if (timer.notify != kSigevSignal && timer.notify != kSigevNone) return -EINVAL;
        if (timer.notify != kSigevNone && (timer.signal < 1 || timer.signal > 64)) return -EINVAL;
    } else {
        // Without one: SIGALRM to the process, with the timer's number.
        timer.signal = SIGALRM;
        timer.value = static_cast<std::uint32_t>(id);
    }
    const int r = add_timer(p, id, clock, timer);
    if (r == 0) ++all.next_id;
    return r;
}

int guest_timer_set(int id, int flags, const itimerspec& now, itimerspec& before) {
    Timers& all = timers();
    std::lock_guard<std::mutex> l(all.lock);
    auto it = all.by_id.find(id);
    if (it == all.by_id.end()) return -EINVAL;
    // TIMER_ABSTIME and TFD_TIMER_ABSTIME are the same 1.
    return set_or_tell(it->second.fd, flags & TFD_TIMER_ABSTIME, &now, before);
}

int guest_timer_get(int id, itimerspec& now) {
    Timers& all = timers();
    std::lock_guard<std::mutex> l(all.lock);
    auto it = all.by_id.find(id);
    if (it == all.by_id.end()) return -EINVAL;
    return set_or_tell(it->second.fd, 0, nullptr, now);
}

int guest_timer_overrun(int id) {
    Timers& all = timers();
    std::lock_guard<std::mutex> l(all.lock);
    auto it = all.by_id.find(id);
    return it == all.by_id.end() ? -EINVAL : static_cast<int>(it->second.overrun);
}

int guest_timer_delete(Process& p, int id) {
    Timers& all = timers();
    GuestTimer gone;
    {
        std::lock_guard<std::mutex> l(all.lock);
        auto it = all.by_id.find(id);
        if (it == all.by_id.end()) return -EINVAL;
        gone = it->second;
        // The descriptor leaves the epoll as it closes.
        close(gone.fd);
        all.by_id.erase(it);
    }
    // A signal of a timer that calls a function, sent and not taken yet, goes too: its thread is the timer's own, and the
    // function must not run once the timer is gone.
    if (gone.notify == kSigevThreadId) p.drop_timer_signal(gone.tid, gone.signal);
    return 0;
}

int guest_interval_timer(Process& p, const itimerspec* now, itimerspec& before) {
    Timers& all = timers();
    std::lock_guard<std::mutex> l(all.lock);
    if (!all.by_id.count(kIntervalTimer)) {
        // Never set: nothing to tell.
        before = itimerspec{};
        if (!now) return 0;
        GuestTimer timer;
        timer.signal = SIGALRM;
        // The system's clock, whatever the time of day is set to.
        const int r = add_timer(p, kIntervalTimer, CLOCK_MONOTONIC, timer);
        if (r < 0) return r;
    }
    return set_or_tell(all.by_id[kIntervalTimer].fd, 0, now, before);
}

}  // namespace arm32
