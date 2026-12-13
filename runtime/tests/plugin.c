// A guest library for the dlopen test and the app bridge tests.
#include <pthread.h>
#include <signal.h>
#include <sys/syscall.h>
#include <sys/uio.h>
#include <unistd.h>

static int calls = 0;
int plugin_add(int a, int b) { calls++; return a + b + 1000; }
int plugin_calls(void) { return calls; }

// Defined by the JNI test's library and by nothing this library depends on: the reference binds
// to that definition only when its library was loaded RTLD_GLOBAL (the linker looks in global
// libraries first), else it stays null. 1 when bound.
extern int arm32_global_probe(void) __attribute__((weak));
int plugin_global_probe(void) { return arm32_global_probe != 0; }

// Creates and joins n short threads. The bridge test runs it on several host threads at once, so
// guest threads are being created while other host threads are still being given guest threads
// of their own: each new thread must run its own start routine, not end up on a host thread that
// asked for a guest thread.
static void* echo_thread(void* arg) { return arg; }
int plugin_spawn(int n) {
    int done = 0;
    for (int i = 0; i < n; i++) {
        pthread_t t;
        if (pthread_create(&t, NULL, echo_thread, (void*)(long)i) != 0) break;
        void* r = 0;
        pthread_join(t, &r);
        if ((long)r == i) done++;
    }
    return done;
}

// In an app the id that the C library took for the process is not the host process's. The system calls that name the
// process by it have to know it, and a signal the process sends itself has to come from it. 42 when they do.
static volatile int sender;
static void note_sender(int sig, siginfo_t* info, void* context) {
    (void)sig, (void)context;
    sender = info->si_pid;
}
int plugin_knows_itself(void) {
    int from = 40, to = 0, right = 0;
    struct iovec here = {&to, sizeof to}, there = {&from, sizeof from};
    if (syscall(__NR_process_vm_readv, getpid(), &here, 1, &there, 1, 0) == sizeof to) right += to;
    from = 1;
    if (syscall(__NR_process_vm_writev, getpid(), &there, 1, &here, 1, 0) == sizeof to) right += to;
    struct sigaction act = {.sa_sigaction = note_sender, .sa_flags = SA_SIGINFO};
    sigaction(SIGUSR2, &act, NULL);
    raise(SIGUSR2);
    return right + (kill(getpid(), 0) == 0 && sender == getpid());
}
