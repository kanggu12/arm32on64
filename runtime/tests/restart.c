// What a signal handler does to the call it interrupts, as on Linux:
//   - with SA_RESTART a blocked read goes on after the handler, and so does an open that waits for a pipe's other end;
//   - a call that does not wait never returns EINTR, whatever the handler: one that a signal comes just before is made
//     after the handler;
//   - sleeps, polls and timed waits are never restarted (they return EINTR, or a timed wait keeps
//     its deadline), so a stream of signals cannot postpone them;
//   - sigtimedwait gives way to an unblocked signal outside its set (EINTR, the handler runs);
//   - a signal whose action is to ignore it is dropped when sent: it interrupts no call and does
//     not end sigsuspend;
//   - a signal the thread blocks cuts no wait short;
//   - pselect, ppoll and epoll_pwait wait with the mask they are given.
#include <errno.h>
#include <fcntl.h>
#include <linux/futex.h>
#include <poll.h>
#include <pthread.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/epoll.h>
#include <sys/select.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

static atomic_int handled;
static void on_usr1(int sig) {
    (void)sig;
    atomic_fetch_add(&handled, 1);
}

static long now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1000 + t.tv_nsec / 1000000;
}

// Sends sig to the target every interval_ms for duration_ms, from a thread of its own.
struct Stream {
    pthread_t target;
    int sig, interval_ms, duration_ms;
    pthread_t thread;
};
static void* stream_main(void* arg) {
    struct Stream* s = arg;
    for (long end = now_ms() + s->duration_ms; now_ms() < end;) {
        usleep((useconds_t)s->interval_ms * 1000);
        pthread_kill(s->target, s->sig);
    }
    return NULL;
}
static void stream_start(struct Stream* s, int sig, int interval_ms, int duration_ms) {
    s->target = pthread_self();
    s->sig = sig;
    s->interval_ms = interval_ms;
    s->duration_ms = duration_ms;
    pthread_create(&s->thread, NULL, stream_main, s);
}
static void stream_end(struct Stream* s) { pthread_join(s->thread, NULL); }

// Sends SIGUSR1 to the thread given without a pause, until told to stop.
static atomic_int flooding;
static void* flood(void* arg) {
    while (atomic_load(&flooding)) pthread_kill(*(pthread_t*)arg, SIGUSR1);
    return NULL;
}

// The pipe a reader blocks on, and a writer that fills it after a delay.
static int pipe_fds[2];
static void* write_later(void* arg) {
    usleep((useconds_t)(long)arg * 1000);
    char c = 'x';
    write(pipe_fds[1], &c, 1);
    return NULL;
}

// Opens the writing end of a named pipe after half a second, and writes to it.
static void* open_later(void* name) {
    usleep(500000);
    const int fd = open(name, O_WRONLY);
    write(fd, "x", 1);
    close(fd);
    return NULL;
}

static pthread_mutex_t m = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t c = PTHREAD_COND_INITIALIZER;

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);  // show progress even if the test hangs
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = on_usr1;
    sa.sa_flags = SA_RESTART;  // the calls Linux restarts are restarted; the others are not
    sigemptyset(&sa.sa_mask);
    sigaction(SIGUSR1, &sa, NULL);
    pipe(pipe_fds);

    // A read blocked on an empty pipe goes on through the handlers and returns the byte.
    {
        struct Stream s;
        int before = atomic_load(&handled);
        pthread_t w;
        pthread_create(&w, NULL, write_later, (void*)500L);
        stream_start(&s, SIGUSR1, 20, 300);
        char ch = 0;
        long n = read(pipe_fds[0], &ch, 1);
        stream_end(&s);
        pthread_join(w, NULL);
        CHECK("read restarted after handlers (SA_RESTART)", n == 1 && ch == 'x' && atomic_load(&handled) > before);
    }

    // Opening a named pipe waits until somebody opens its other end, and goes on through the handlers as the read does.
    unlink("restart.fifo");
    if (mkfifo("restart.fifo", 0600) != 0) {
        // Android does not let its shell user make one; an app can, in its own folders.
        printf("skip opening a named pipe: %s\n", strerror(errno));
    } else {
        struct Stream s;
        int before = atomic_load(&handled);
        pthread_t w;
        pthread_create(&w, NULL, open_later, "restart.fifo");
        stream_start(&s, SIGUSR1, 20, 300);
        const long t0 = now_ms();
        const int fd = open("restart.fifo", O_RDONLY);
        const int e = errno;
        const long took = now_ms() - t0;
        stream_end(&s);
        char ch = 0;
        // The writer waits for this end too.
        const int late = fd < 0 ? open("restart.fifo", O_RDONLY) : fd;
        long n = read(late, &ch, 1);
        pthread_join(w, NULL);
        close(late);
        unlink("restart.fifo");
        printf("     (open gave %s after %ld ms)\n", fd < 0 ? strerror(e) : "a descriptor", took);
        CHECK("opening a pipe goes on after handlers (SA_RESTART)", fd >= 0 && took >= 400 && n == 1 && ch == 'x' && atomic_load(&handled) > before);
    }

    // The calls on an ordinary file never wait, so that no signal cuts them short, even with a handler without SA_RESTART:
    // programs do not expect EINTR from them, and the C library's streams take it for an error.
    {
        struct sigaction plain = sa;
        plain.sa_flags = 0;
        sigaction(SIGUSR1, &plain, NULL);
        char name[] = "restart-XXXXXX", text[8];
        const int fd = mkstemp(name);
        write(fd, "ordinary", 8);
        const int before = atomic_load(&handled);
        pthread_t me = pthread_self(), sender;
        atomic_store(&flooding, 1);
        pthread_create(&sender, NULL, flood, &me);
        int calls = 0, cut = 0;
        for (long end = now_ms() + 1000; now_ms() < end; calls += 4) {
            cut += pread(fd, text, 8, 0) != 8;
            cut += pwrite(fd, "ordinary", 8, 0) != 8;
            const int again = open(name, O_RDONLY);
            cut += again < 0;
            cut += read(again, text, 8) != 8;
            close(again);
        }
        atomic_store(&flooding, 0);
        pthread_join(sender, NULL);
        printf("     (%d calls under %d signals, %d cut short)\n", calls, atomic_load(&handled) - before, cut);
        CHECK("reading, writing and opening a file is cut short by no signal", cut == 0);
        close(fd);
        unlink(name);
        sigaction(SIGUSR1, &sa, NULL);
    }

    // Sleeps and polls return EINTR at the first handler instead of starting over: with a signal
    // every 30 ms for two seconds, a one-second call that restarted would end only after them.
    {
        struct Stream s;
        stream_start(&s, SIGUSR1, 30, 2000);
        struct timespec req = {1, 0}, rem = {0, 0};
        long t0 = now_ms();
        int r = nanosleep(&req, &rem);
        int e = errno;
        long took = now_ms() - t0;
        CHECK("nanosleep returns EINTR at a handler", r == -1 && e == EINTR && took < 800 && rem.tv_sec * 1000 + rem.tv_nsec / 1000000 > 100);

        t0 = now_ms();
        r = poll(NULL, 0, 1000);
        e = errno;
        took = now_ms() - t0;
        CHECK("poll returns EINTR at a handler", r == -1 && e == EINTR && took < 800);

        int ep = epoll_create1(0);
        struct epoll_event ev;
        t0 = now_ms();
        r = epoll_wait(ep, &ev, 1, 1000);
        e = errno;
        took = now_ms() - t0;
        close(ep);
        CHECK("epoll_wait returns EINTR at a handler", r == -1 && e == EINTR && took < 800);

        // A futex wait with a relative timeout, as an app's runtime makes them: Linux returns
        // EINTR at a handler; made again with the same arguments it would start over at each one.
        static int word = 0;
        struct timespec rel = {1, 0};
        t0 = now_ms();
        r = (int)syscall(__NR_futex, &word, FUTEX_WAIT_PRIVATE, 0, &rel, NULL, 0);
        e = errno;
        took = now_ms() - t0;
        CHECK("timed futex wait returns EINTR at a handler", r == -1 && e == EINTR && took < 800);

        // A timed condition wait keeps its deadline under handlers (this C library waits for an
        // absolute time, which comes back unchanged with a call made again).
        struct timespec deadline;
        clock_gettime(CLOCK_REALTIME, &deadline);
        deadline.tv_nsec += 400 * 1000000L;
        if (deadline.tv_nsec >= 1000000000L) {
            deadline.tv_sec += 1;
            deadline.tv_nsec -= 1000000000L;
        }
        t0 = now_ms();
        pthread_mutex_lock(&m);
        int tr = 0;
        while ((tr = pthread_cond_timedwait(&c, &m, &deadline)) == 0) {
        }
        pthread_mutex_unlock(&m);
        took = now_ms() - t0;
        stream_end(&s);
        printf("     (timed wait took %ld ms for 400)\n", took);
        CHECK("timed condition wait ends on schedule under handlers", tr == ETIMEDOUT && took < 1200);
    }

    // sigtimedwait for a blocked SIGUSR2 returns EINTR when the unblocked SIGUSR1 arrives, and the
    // handler of SIGUSR1 runs, rather than sleeping out its two seconds.
    {
        sigset_t set, old;
        sigemptyset(&set);
        sigaddset(&set, SIGUSR2);
        pthread_sigmask(SIG_BLOCK, &set, &old);
        struct Stream s;
        int before = atomic_load(&handled);
        stream_start(&s, SIGUSR1, 50, 60);
        // The system call takes the kernel's 64-bit signal set (sigtimedwait() itself needs API 23).
        unsigned long long set64 = 1ull << (SIGUSR2 - 1);
        struct timespec two = {2, 0};
        siginfo_t info;
        long t0 = now_ms();
        long r = syscall(__NR_rt_sigtimedwait, &set64, &info, &two, 8);
        int e = errno;
        long took = now_ms() - t0;
        stream_end(&s);
        pthread_sigmask(SIG_SETMASK, &old, NULL);
        CHECK("sigtimedwait gives way to an unblocked signal", r == -1 && e == EINTR && took < 1000 && atomic_load(&handled) > before);
    }

    // An ignored signal is dropped when it is sent: it does not cut a blocked read short ...
    {
        // Without SA_RESTART (signal() would add it), so an interrupted read would show as EINTR.
        struct sigaction ign;
        memset(&ign, 0, sizeof ign);
        ign.sa_handler = SIG_IGN;
        sigemptyset(&ign.sa_mask);
        sigaction(SIGUSR2, &ign, NULL);
        struct Stream s;
        pthread_t w;
        pthread_create(&w, NULL, write_later, (void*)300L);
        stream_start(&s, SIGUSR2, 20, 200);
        char ch = 0;
        long n = read(pipe_fds[0], &ch, 1);
        int e = errno;
        stream_end(&s);
        pthread_join(w, NULL);
        printf("     (read returned %ld, errno %d)\n", n, n < 0 ? e : 0);
        CHECK("an ignored signal does not interrupt a read", n == 1 && ch == 'x');
    }

    // ... and does not end sigsuspend, which returns only for the handled SIGUSR1 sent after it,
    // with the thread's mask as it was before.
    {
        sigset_t before_mask, after_mask, wait_mask;
        pthread_sigmask(SIG_SETMASK, NULL, &before_mask);
        sigfillset(&wait_mask);
        sigdelset(&wait_mask, SIGUSR1);
        sigdelset(&wait_mask, SIGUSR2);
        struct Stream ignored, handled_one;
        stream_start(&ignored, SIGUSR2, 10, 100);
        stream_start(&handled_one, SIGUSR1, 300, 300);
        long t0 = now_ms();
        sigsuspend(&wait_mask);
        long took = now_ms() - t0;
        stream_end(&ignored);
        stream_end(&handled_one);
        pthread_sigmask(SIG_SETMASK, NULL, &after_mask);
        printf("     (sigsuspend returned after %ld ms)\n", took);
        CHECK("an ignored signal does not end sigsuspend", took >= 250 && memcmp(&before_mask, &after_mask, sizeof before_mask) == 0);
    }

    // A signal the thread blocks stays pending and cuts no wait short: a futex wait, an epoll wait and a sleep run to their
    // ends while it comes again and again, and its handler runs once the thread unblocks it.
    {
        sigset_t set, old;
        sigemptyset(&set);
        sigaddset(&set, SIGUSR1);
        pthread_sigmask(SIG_BLOCK, &set, &old);
        // A pipe of its own, which nothing is written to.
        int quiet[2];
        pipe(quiet);
        int ep = epoll_create1(0);
        struct epoll_event ev = {EPOLLIN, {.fd = quiet[0]}};
        epoll_ctl(ep, EPOLL_CTL_ADD, quiet[0], &ev);
        int word = 0;
        struct timespec wait = {0, 300 * 1000000L};
        struct Stream s;
        int before = atomic_load(&handled);
        stream_start(&s, SIGUSR1, 20, 900);
        long t0 = now_ms();
        long f = syscall(SYS_futex, &word, FUTEX_WAIT_PRIVATE, 0, &wait, NULL, 0);
        int fe = errno;
        long t1 = now_ms();
        int n = epoll_wait(ep, &ev, 1, 300);
        int ne = errno;
        long t2 = now_ms();
        int z = nanosleep(&wait, NULL);
        long t3 = now_ms();
        stream_end(&s);
        printf("     (futex %ld errno %d after %ld ms, epoll_wait %d errno %d after %ld ms, nanosleep %d after %ld ms)\n", f, fe, t1 - t0,
               n, n < 0 ? ne : 0, t2 - t1, z, t3 - t2);
        CHECK("a blocked signal does not end a futex wait", f == -1 && fe == ETIMEDOUT && t1 - t0 >= 280);
        CHECK("a blocked signal does not end an epoll wait", n == 0 && t2 - t1 >= 280);
        CHECK("a blocked signal does not end a sleep", z == 0 && t3 - t2 >= 280);
        CHECK("and its handler has not run", atomic_load(&handled) == before);
        pthread_sigmask(SIG_SETMASK, &old, NULL);
        CHECK("it runs once the signal is unblocked", atomic_load(&handled) > before);
        close(ep);
        close(quiet[0]);
        close(quiet[1]);
    }

    // pselect, ppoll and epoll_pwait wait with the mask they are given, and the thread's own is back afterwards: a signal
    // the thread blocks and the mask lets in ends the wait and its handler runs, one the thread lets in and the mask
    // blocks waits until the call is over.
    {
        int quiet[2];
        pipe(quiet);
        int ep = epoll_create1(0);
        struct epoll_event ev = {EPOLLIN, {.fd = quiet[0]}};
        epoll_ctl(ep, EPOLL_CTL_ADD, quiet[0], &ev);
        struct pollfd pfd = {quiet[0], POLLIN, 0};
        sigset_t usr1, none, old, after;
        sigemptyset(&usr1);
        sigaddset(&usr1, SIGUSR1);
        sigemptyset(&none);
        static const char* const names[] = {"pselect", "ppoll", "epoll_pwait"};
        for (int call = 0; call < 3; call++) {
            for (int let_in = 1; let_in >= 0; let_in--) {
                // Blocked by the thread and let in by the call's mask, or the other way round.
                pthread_sigmask(SIG_SETMASK, let_in ? &usr1 : &none, &old);
                const sigset_t* during = let_in ? &none : &usr1;
                struct Stream s;
                int before = atomic_load(&handled);
                stream_start(&s, SIGUSR1, 50, let_in ? 60 : 200);
                // Two seconds where the signal is to end the wait, 300 ms where it is to run out.
                struct timespec limit = {let_in ? 2 : 0, let_in ? 0 : 300 * 1000000L};
                long t0 = now_ms();
                int r;
                if (call == 0) {
                    r = pselect(0, NULL, NULL, NULL, &limit, during);
                } else if (call == 1) {
                    r = ppoll(&pfd, 1, &limit, during);
                } else {
                    r = epoll_pwait(ep, &ev, 1, let_in ? 2000 : 300, during);
                }
                int e = errno;
                long took = now_ms() - t0;
                // What ran during the call; the thread's mask now, before it is set back.
                int ran = atomic_load(&handled) - before;
                pthread_sigmask(SIG_SETMASK, NULL, &after);
                const int kept = sigismember(&after, SIGUSR1) == let_in;
                stream_end(&s);
                pthread_sigmask(SIG_SETMASK, &old, NULL);
                char name[96];
                printf("     (%s returned %d, errno %d, after %ld ms)\n", names[call], r, r < 0 ? e : 0, took);
                if (let_in) {
                    snprintf(name, sizeof name, "%s's mask lets in a signal the thread blocks", names[call]);
                    CHECK(name, r == -1 && e == EINTR && took < 1000 && ran > 0 && kept);
                } else {
                    snprintf(name, sizeof name, "%s's mask keeps out a signal the thread lets in", names[call]);
                    CHECK(name, r == 0 && took >= 280 && kept);
                }
            }
        }
        close(ep);
        close(quiet[0]);
        close(quiet[1]);
    }

    // A signal that waits blocked and whose action is to ignore it, let in by a wait's own mask: no handler runs, and
    // the thread's own mask is back after the call all the same.
    {
        struct pollfd none_ready = {-1, 0, 0};
        sigset_t winch, none, old, after;
        sigemptyset(&winch);
        sigaddset(&winch, SIGWINCH);
        sigemptyset(&none);
        pthread_sigmask(SIG_SETMASK, &winch, &old);
        // SIGWINCH is ignored when nothing handles it, and kept pending while it is blocked.
        raise(SIGWINCH);
        struct timespec limit = {0, 100 * 1000000L};
        int r = ppoll(&none_ready, 1, &limit, &none);
        int e = errno;
        pthread_sigmask(SIG_SETMASK, NULL, &after);
        const int kept = sigismember(&after, SIGWINCH) == 1;
        pthread_sigmask(SIG_SETMASK, &old, NULL);
        printf("     (ppoll returned %d, errno %d)\n", r, r < 0 ? e : 0);
        CHECK("the thread's mask is back after a wait for an ignored signal", (r == 0 || (r == -1 && e == EINTR)) && kept);
    }

    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 7;
}
