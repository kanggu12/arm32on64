// Guest signals: a handler on the same thread, a handler on another thread blocked in a futex,
// floats surviving a handler, a thread ID that names no thread, a thread of another thread group,
// the suspend/resume handshake Boehm GC uses to stop threads, the signals of instructions that cannot run, and those of
// timers.
#include <errno.h>
#include <limits.h>
#include <pthread.h>
#include <semaphore.h>
#include <setjmp.h>
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <sys/syscall.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

static volatile int self_hits = 0;
static volatile pid_t handler_tid = 0;
static void on_usr1(int sig, siginfo_t* info, void* uc) { (void)info; (void)uc; self_hits += sig == SIGUSR1; handler_tid = (pid_t)syscall(__NR_gettid); }

// Boehm-style stop: the suspend handler acknowledges, then sleeps in sigsuspend until the world
// is no longer stopped, checking the shared flag again after every wake-up.
static sem_t ack;
static volatile int resumed = 0;
static volatile int world_stopped = 0;
static void on_suspend(int sig) {
    (void)sig;
    sigset_t wait_mask;
    sigfillset(&wait_mask);
    sigdelset(&wait_mask, SIGUSR2);
    sem_post(&ack);
    while (world_stopped) sigsuspend(&wait_mask);
    sem_post(&ack);
}
static void on_resume(int sig) { (void)sig; resumed++; }

// A handler that stores the value an interrupted LDREX read back into the word: Linux clears the
// exclusive monitor on every return from an exception, so the STREX after the handler must fail
// even though the word holds the value LDREX saw.
static volatile unsigned exclusive_word = 5;
static void on_alarm(int sig) {
    (void)sig;
    exclusive_word = 5;
}

// How a program finds out whether the processor has an instruction: it runs it, with a handler that jumps out. VMULL.P64
// (a carry-less multiply) is one of the cryptography instructions, which the runtime does not have or claim to.
static sigjmp_buf escape;
static volatile int fault_signal = 0;
static void* volatile fault_at = NULL;
static void on_fault(int sig, siginfo_t* info, void* uc) {
    (void)uc;
    fault_signal = sig;
    fault_at = info->si_addr;
    siglongjmp(escape, 1);
}
__attribute__((noinline, target("arm"))) static void no_such_instruction(void) {
    __asm__ volatile(".inst 0xf2a00e00" ::: "d0", "d1");  // vmull.p64 q0, d0, d0
}
// The other way on: the handler moves the saved pc past the instruction, and returns.
__attribute__((target("thumb"))) static int count_past_undefined(void) {
    int n = 1;
    __asm__ volatile("udf #7\n add %0, %0, #1" : "+l"(n) :: "cc");
    return n;
}
static void on_skip(int sig, siginfo_t* info, void* uc) {
    (void)info;
    fault_signal = sig;
    ((ucontext_t*)uc)->uc_mcontext.arm_pc += 2;
}

// A timer's signal tells which timer by the program's own word, and one made to call a function calls it on a thread.
static volatile int timer_hits = 0, timer_told = 0, calls_made = 0;
static void on_timer(int sig, siginfo_t* info, void* uc) {
    (void)uc;
    timer_hits++;
    timer_told = sig == SIGUSR2 && info->si_code == SI_TIMER && info->si_value.sival_int == 1234;
}
static void on_call(union sigval v) { __sync_fetch_and_add((volatile int*)v.sival_ptr, 1); }
static volatile int alarms = 0;
static void on_interval(int sig) { alarms += sig == SIGALRM; }
// Sleeps ms milliseconds, whatever signals come meanwhile.
static void rest(int ms) {
    struct timespec t = {ms / 1000, (ms % 1000) * 1000000L};
    while (nanosleep(&t, &t) != 0 && errno == EINTR) {}
}
static double ms_now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (double)t.tv_sec * 1e3 + (double)t.tv_nsec / 1e6;
}
// How often a timer of 10 ms can have expired since then: a machine with other work may let a rest go on for longer.
static int most_since(double ms) { return (int)((ms_now() - ms) / 10) + 1; }
static void timers(void) {
    struct sigaction sa, usr2_before, alarm_before;
    memset(&sa, 0, sizeof sa);
    sa.sa_sigaction = on_timer;
    sa.sa_flags = SA_SIGINFO | SA_RESTART;
    sigaction(SIGUSR2, &sa, &usr2_before);
    struct sigevent ev;
    memset(&ev, 0, sizeof ev);
    ev.sigev_notify = SIGEV_SIGNAL;
    ev.sigev_signo = SIGUSR2;
    ev.sigev_value.sival_int = 1234;
    timer_t timer;
    int made = timer_create(CLOCK_MONOTONIC, &ev, &timer);
    // Refused, as where the runtime has no thread to wait for timers with (EAGAIN): there is no timer to set or ask.
    if (made != 0) {
        printf("     timer_create: %s\n", strerror(errno));
        CHECK("a timer is made", 0);
        sigaction(SIGUSR2, &usr2_before, NULL);
        return;
    }
    // After 20 ms, then every 10.
    struct itimerspec every = {{0, 10000000}, {0, 20000000}}, now;
    double since = ms_now();
    int set = timer_settime(timer, 0, &every, NULL);
    rest(200);
    int hits = timer_hits, most = most_since(since);
    CHECK("a timer sends its signal again and again", made == 0 && set == 0 && hits >= 5 && hits <= most && timer_told);
    // Asked often enough to hit the moment it expires at: none left would say that it is stopped.
    int told = 0;
    const double until = ms_now() + 100;
    for (told = 1; told && ms_now() < until;)
        told = timer_gettime(timer, &now) == 0 && now.it_interval.tv_nsec == 10000000 && now.it_value.tv_nsec > 0 && now.it_value.tv_nsec <= 10000000;
    if (!told) printf("     interval %ld ns, left %ld ns\n", (long)now.it_interval.tv_nsec, (long)now.it_value.tv_nsec);
    CHECK("a timer tells its interval and the time left", told);
    struct itimerspec still = {{0, 10000000}, {0, 0}};  // an interval, and no time: that stops it as well
    timer_settime(timer, 0, &still, NULL);
    timer_gettime(timer, &now);
    const int is_off = now.it_interval.tv_nsec == 0 && now.it_value.tv_nsec == 0;
    rest(30);
    int stopped = timer_hits;
    rest(50);
    CHECK("a timer that is stopped sends no more", timer_hits == stopped && is_off && timer_delete(timer) == 0);
    sigaction(SIGUSR2, &usr2_before, NULL);

    memset(&ev, 0, sizeof ev);
    ev.sigev_notify = SIGEV_THREAD;
    ev.sigev_notify_function = on_call;
    ev.sigev_value.sival_ptr = (void*)&calls_made;
    made = timer_create(CLOCK_REALTIME, &ev, &timer);
    since = ms_now();
    set = timer_settime(timer, 0, &every, NULL);
    rest(200);
    int calls = calls_made;
    most = most_since(since);
    int gone = timer_delete(timer);
    rest(30);
    int after = calls_made;
    rest(50);
    CHECK("a timer calls its function until it is deleted", made == 0 && set == 0 && calls >= 5 && calls <= most && gone == 0 && calls_made == after);

    memset(&sa, 0, sizeof sa);
    sa.sa_handler = on_interval;
    sigaction(SIGALRM, &sa, &alarm_before);
    struct itimerval in = {{0, 0}, {0, 30000}}, left;
    set = setitimer(ITIMER_REAL, &in, NULL);
    int got = getitimer(ITIMER_REAL, &left);
    rest(100);
    CHECK("the interval timer sends SIGALRM once", set == 0 && got == 0 && left.it_value.tv_usec > 0 && left.it_value.tv_usec <= 30000 && alarms == 1);
    sigaction(SIGALRM, &alarm_before, NULL);
}

static pthread_mutex_t m = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t c = PTHREAD_COND_INITIALIZER;
static volatile int stop = 0;
static volatile pid_t worker_tid = 0;
static volatile double worker_float = 0;

static void* worker(void* arg) {
    (void)arg;
    worker_tid = (pid_t)syscall(__NR_gettid);
    double x = 1.25;
    pthread_mutex_lock(&m);
    while (!stop) pthread_cond_wait(&c, &m);  // blocked in a futex while being signalled
    pthread_mutex_unlock(&m);
    worker_float = x * 2;
    return NULL;
}

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);  // show progress even if the test hangs
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_sigaction = on_usr1;
    sa.sa_flags = SA_SIGINFO | SA_RESTART;
    sigaction(SIGUSR1, &sa, NULL);
    raise(SIGUSR1);
    CHECK("handler on the same thread", self_hits == 1 && handler_tid == (pid_t)syscall(__NR_gettid));

    volatile double f = 3.5;
    raise(SIGUSR1);
    CHECK("floats survive a handler", f * 2 == 7.0 && self_hits == 2);

    // A thread ID of 0 or below names no thread: tgkill and tkill refuse it (EINVAL) and send
    // nothing. The C library passes 0 on for a thread that has ended and is not joined yet, and
    // that signal must not go to another thread of the process instead (here the only one).
    int hits_before = self_hits;
    long r0 = syscall(__NR_tgkill, getpid(), 0, SIGUSR1);
    int e0 = errno;
    long r1 = syscall(__NR_tkill, 0, SIGUSR1);
    int e1 = errno;
    long r2 = syscall(__NR_tgkill, getpid(), -1, SIGUSR1);
    int e2 = errno;
    // A signal sent to the process anyway would have reached this thread by now.
    usleep(20000);
    CHECK("a thread ID of 0 or below names no thread",
          r0 == -1 && e0 == EINVAL && r1 == -1 && e1 == EINVAL && r2 == -1 && e2 == EINVAL && self_hits == hits_before);
    // The checks below count the handler's runs from here, whatever this one found.
    self_hits = hits_before;

    // A thread named with another thread group's ID is none of this process's: tgkill answers ESRCH and sends nothing,
    // for the signal 0 too. A thread there is not is ESRCH whatever the signal, as the kernel looks for the thread before
    // the signal; a signal there is not, to a thread there is, EINVAL. INT_MAX is above every ID Linux hands out (4,194,304
    // at most). The process names itself by getpid(), for tgkill and kill alike, as the C library's raise() and
    // pthread_kill() do: these must still work.
    long me = syscall(__NR_gettid);
    long g0 = syscall(__NR_tgkill, INT_MAX, me, 0);
    int ge0 = errno;
    long g1 = syscall(__NR_tgkill, INT_MAX, me, SIGUSR1);
    int ge1 = errno;
    long g2 = syscall(__NR_tkill, INT_MAX, 65);
    int ge2 = errno;
    long g3 = syscall(__NR_tgkill, getpid(), INT_MAX, 65);
    int ge3 = errno;
    long g4 = syscall(__NR_tgkill, getpid(), me, 65);
    int ge4 = errno;
    long g5 = syscall(__NR_tgkill, getpid(), me, 0);
    int g6 = kill(getpid(), 0);
    // A signal that went anyway would have reached this thread by now.
    usleep(20000);
    CHECK("a thread of another thread group is none of this one's",
          g0 == -1 && ge0 == ESRCH && g1 == -1 && ge1 == ESRCH && self_hits == hits_before);
    CHECK("a thread there is not before a signal there is not",
          g2 == -1 && ge2 == ESRCH && g3 == -1 && ge3 == ESRCH && g4 == -1 && ge4 == EINVAL);
    CHECK("this process by its own ID", g5 == 0 && g6 == 0);
    self_hits = hits_before;

    struct sigaction alarm_action;
    memset(&alarm_action, 0, sizeof alarm_action);
    alarm_action.sa_handler = on_alarm;
    sigaction(SIGALRM, &alarm_action, NULL);
    // Only the bare system call between LDREX and STREX: raise() takes the C library's thread
    // list lock, whose own LDREX/STREX would end the reservation whatever the handler does.
    long pid = getpid(), tid = syscall(__NR_gettid);
    unsigned seen, status;
    __asm__ volatile("ldrex %0, [%1]" : "=r"(seen) : "r"(&exclusive_word) : "memory");
    syscall(__NR_tgkill, pid, tid, SIGALRM);  // the handler runs on the way out of the call
    __asm__ volatile("strex %0, %2, [%1]" : "=&r"(status) : "r"(&exclusive_word), "r"(seen + 1) : "memory");
    CHECK("store-exclusive fails after a signal handler", seen == 5 && status == 1 && exclusive_word == 5);

    struct sigaction fault_action, ill_before, segv_before;
    memset(&fault_action, 0, sizeof fault_action);
    fault_action.sa_sigaction = on_fault;
    fault_action.sa_flags = SA_SIGINFO;
    sigaction(SIGILL, &fault_action, &ill_before);
    sigaction(SIGSEGV, &fault_action, &segv_before);
    int escaped = 0;
    // Twice: siglongjmp puts the signal mask back, so the signal is not blocked the second time.
    for (int i = 0; i < 2; i++) {
        if (sigsetjmp(escape, 1)) escaped++;
        else no_such_instruction();
    }
    CHECK("an instruction the processor lacks raises SIGILL", escaped == 2 && fault_signal == SIGILL && fault_at == (void*)&no_such_instruction);
    void (*volatile nowhere)(void) = (void (*)(void))0x10;
    fault_signal = escaped = 0;
    if (sigsetjmp(escape, 1)) escaped = 1;
    else nowhere();
    CHECK("a call to nowhere raises SIGSEGV", escaped && fault_signal == SIGSEGV && fault_at == (void*)0x10);
    fault_action.sa_sigaction = on_skip;
    sigaction(SIGILL, &fault_action, NULL);
    fault_signal = 0;
    int counted = count_past_undefined();
    CHECK("a SIGILL handler goes on after the instruction", counted == 2 && fault_signal == SIGILL);
    sigaction(SIGILL, &ill_before, NULL);
    sigaction(SIGSEGV, &segv_before, NULL);
    timers();

    pthread_t t;
    pthread_create(&t, NULL, worker, NULL);
    while (!worker_tid) usleep(1000);
    usleep(50000);
    pthread_kill(t, SIGUSR1);
    for (int i = 0; i < 200 && self_hits < 3; i++) usleep(5000);
    CHECK("handler on a thread blocked in a futex", self_hits == 3 && handler_tid == worker_tid);

    sem_init(&ack, 0, 0);
    struct sigaction s1, s2;
    memset(&s1, 0, sizeof s1);
    memset(&s2, 0, sizeof s2);
    s1.sa_handler = on_suspend;
    s1.sa_flags = SA_RESTART;
    // As in Boehm: everything, the resume signal included, is blocked while the handler runs, so
    // the resume signal can only arrive inside sigsuspend, which unblocks it atomically.
    sigfillset(&s1.sa_mask);
    s2.sa_handler = on_resume;
    s2.sa_flags = SA_RESTART;
    sigaction(SIGPWR, &s1, NULL);
    sigaction(SIGUSR2, &s2, NULL);
    world_stopped = 1;
    pthread_kill(t, SIGPWR);
    sem_wait(&ack);  // the worker is stopped now
    world_stopped = 0;
    pthread_kill(t, SIGUSR2);
    sem_wait(&ack);  // and running again
    // The resume handler runs inside sigsuspend, or right after the suspend handler when the
    // world was restarted before the worker got there; either way exactly once.
    for (int i = 0; i < 400 && resumed < 1; i++) usleep(5000);
    usleep(20000);
    CHECK("suspend and resume handshake", resumed == 1);

    pthread_mutex_lock(&m);
    stop = 1;
    pthread_cond_broadcast(&c);
    pthread_mutex_unlock(&m);
    pthread_join(t, NULL);
    CHECK("worker finished with its float intact", worker_float == 2.5);
    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 7;
}
