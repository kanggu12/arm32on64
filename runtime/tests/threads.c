// Threads one after another, as a program makes them that gives each short piece of work a thread of its own: the runtime
// lets a new one go on with the translated code of one that ended, and nothing else of it. Every new thread has to look
// like the first: the mask of the thread that made it, no signal stack, no signal left over, thread data at zero, and the
// code as it is now, also where it was replaced while no thread but the main one ran.
#include <errno.h>
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <time.h>
#include <unistd.h>

static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

static __thread int own = 0;
static pthread_key_t key;
static volatile int handled = 0;

static void on_signal(int s) { handled += s == SIGUSR1; }

static char stack_room[65536];

// What a thread finds as it starts, one bit for each thing that is not as it should be.
static int found(void) {
    int wrong = 0;
    sigset_t mask;
    pthread_sigmask(SIG_SETMASK, NULL, &mask);
    if (sigismember(&mask, SIGUSR2)) wrong |= 1;
    stack_t stack;
    // The C library gives each thread a small one of its own; not the one set by the thread before.
    if (sigaltstack(NULL, &stack) != 0 || stack.ss_sp == stack_room) wrong |= 2;
    sigset_t pending;
    if (sigpending(&pending) != 0 || sigismember(&pending, SIGUSR2)) wrong |= 4;
    if (own != 0 || pthread_getspecific(key) != NULL) wrong |= 8;
    return wrong;
}

// Leaves as much behind as a thread can: a blocked signal that is pending, a signal stack, thread data.
static void* untidy(void* arg) {
    (void)arg;
    intptr_t wrong = found();
    sigset_t two;
    sigemptyset(&two);
    sigaddset(&two, SIGUSR2);
    pthread_sigmask(SIG_BLOCK, &two, NULL);
    pthread_kill(pthread_self(), SIGUSR2);
    stack_t stack = {.ss_sp = stack_room, .ss_size = sizeof stack_room, .ss_flags = 0};
    sigaltstack(&stack, NULL);
    own = 7;
    pthread_setspecific(key, &own);
    return (void*)wrong;
}

static int (*volatile fn)(void);

static void* call(void* arg) {
    (void)arg;
    return (void*)(intptr_t)fn();
}

static void* signalled(void* arg) {
    (void)arg;
    pthread_kill(pthread_self(), SIGUSR1);
    return (void*)(intptr_t)handled;
}

// A piece of work with a good deal of different code in it, as a decoder has: the same in every thread.
#define STEP(n) static uint32_t step##n(uint32_t x) { for (int i = 0; i < 3; i++) x = (x ^ (x >> (n % 7 + 3))) * (2654435761u + n * 2u); return x + n; }
#define TEN(n) STEP(n##0) STEP(n##1) STEP(n##2) STEP(n##3) STEP(n##4) STEP(n##5) STEP(n##6) STEP(n##7) STEP(n##8) STEP(n##9)
TEN(1) TEN(2) TEN(3) TEN(4) TEN(5) TEN(6) TEN(7) TEN(8) TEN(9)
#define ROW(n) step##n##0, step##n##1, step##n##2, step##n##3, step##n##4, step##n##5, step##n##6, step##n##7, step##n##8, step##n##9
static uint32_t (*const volatile steps[])(uint32_t) = {ROW(1), ROW(2), ROW(3), ROW(4), ROW(5), ROW(6), ROW(7), ROW(8), ROW(9)};

static void* work(void* arg) {
    uint32_t x = (uint32_t)(uintptr_t)arg;
    char text[64];
    double d = 1.0;
    for (unsigned i = 0; i < sizeof steps / sizeof *steps; i++) {
        x = steps[i](x);
        d = d * 1.0000001 + x % 17;
    }
    snprintf(text, sizeof text, "%08x %.3f", (unsigned)x, d);
    for (const char* p = text; *p; p++) x = x * 31 + (unsigned char)*p;
    return (void*)(uintptr_t)x;
}

// A thread that does nothing: what starting and ending one costs, apart from any work.
static void* idle(void* arg) { return arg; }

static void* run(void* (*f)(void*), void* arg) {
    pthread_t t;
    void* result = (void*)-1;
    if (pthread_create(&t, NULL, f, arg) != 0) return result;
    pthread_join(t, &result);
    return result;
}

// A page holding "mov r0, #value; bx lr" (ARM state), at `at` when given.
static void* put_code(void* at, unsigned value) {
    void* p = mmap(at, 4096, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS | (at ? MAP_FIXED : 0), -1, 0);
    if (p == MAP_FAILED) return NULL;
    const unsigned code[2] = {0xe3a00000u | value, 0xe12fff1eu};
    memcpy(p, code, sizeof code);
    __builtin___clear_cache((char*)p, (char*)p + sizeof code);
    return p;
}

static double ms_now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1e3 + t.tv_nsec / 1e6;
}

// For qsort: the shorter time first.
static int by_time(const void* a, const void* b) {
    const double x = *(const double*)a, y = *(const double*)b;
    return (x > y) - (x < y);
}

// More threads at once than the limit the runner was given (--max-threads): one more than it allows is refused with
// EAGAIN, as a phone does at its own, and once the others are gone there is room again.
static pthread_mutex_t gate = PTHREAD_MUTEX_INITIALIZER;
static void* wait_at_gate(void* arg) {
    pthread_mutex_lock(&gate);
    pthread_mutex_unlock(&gate);
    return arg;
}
static void at_the_limit(int most) {
    pthread_t all[1000];
    pthread_mutex_lock(&gate);
    int made = 0, error = 0;
    while (made < 1000 && !(error = pthread_create(&all[made], NULL, wait_at_gate, &all[made]))) made++;
    pthread_mutex_unlock(&gate);
    int back = 0;
    for (int i = 0; i < made; i++) {
        void* result = NULL;
        back += pthread_join(all[i], &result) == 0 && result == &all[i];
    }
    // The main thread counts.
    CHECK("as many threads as the limit allows", made == most - 1 && back == made);
    CHECK("then EAGAIN", error == EAGAIN);
    CHECK("and room again when they are gone", (int)(intptr_t)run(signalled, NULL) == handled && handled > 0);
}

int main(int argc, char** argv) {
    setvbuf(stdout, NULL, _IONBF, 0);  // show progress even if the test hangs
    pthread_key_create(&key, NULL);
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = on_signal;
    sigaction(SIGUSR1, &sa, NULL);
    // "kept": the runner may take this program's code from the translations of an earlier run (test.sh with --keep-blocks).
    const int kept = argc > 1 && strcmp(argv[1], "kept") == 0;
    if (argc > 1 && !kept) {
        at_the_limit(atoi(argv[1]));
        printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
        return failures ? 1 : 7;
    }
    int wrong = 0;
    for (int i = 0; i < 12; i++) wrong |= (int)(intptr_t)run(untidy, NULL);
    CHECK("a thread after one that ended has its maker's mask", !(wrong & 1));
    CHECK("not its signal stack", !(wrong & 2));
    CHECK("no signal waiting", !(wrong & 4));
    CHECK("and its own data at zero", !(wrong & 8));
    CHECK("a signal reaches it", (int)(intptr_t)run(signalled, NULL) == 1 && (int)(intptr_t)run(signalled, NULL) == 2);
    // Code replaced while only the main thread is there.
    void* page = put_code(NULL, 1);
    fn = (int (*)(void))page;
    int seen = 0;
    for (int i = 1; i <= 8; i++) {
        if (i > 1) put_code(page, (unsigned)i);
        seen += run(call, NULL) == (void*)(intptr_t)i;
    }
    CHECK("a later thread runs the code as it is now", seen == 8);
    // What a thread with no work costs, once the code of a thread's start and end is translated: the one in the middle of
    // a hundred. Where that is slow it is most of the time of a thread that has little to do, and it is left out on both
    // sides below. On the Android 8 emulator it is some 9 ms: the 32-bit C library sets a tracing property twice as a
    // thread ends, which the shell user may do there, and Android 8 takes some 4 ms to answer each. (An app may not, and
    // after the first refusal the runtime answers for the system.)
    run(idle, NULL);
    double bare[100];
    for (int i = 0; i < 100; i++) {
        const double began = ms_now();
        run(idle, NULL);
        bare[i] = ms_now() - began;
    }
    qsort(bare, 100, sizeof *bare, by_time);
    const double start = bare[50];
    // The same work in three hundred threads, each alone.
    const void* first = work((void*)5);
    int same = 0;
    double took[300], at = ms_now();
    for (int i = 0; i < 300; i++) {
        same += run(work, (void*)5) == first;
        const double now = ms_now();
        took[i] = now - at;
        at = now;
    }
    CHECK("the same work gives the same in every thread", same == 300);
    // The first has everything to translate, the others next to nothing: a twentieth of that, and here a third at the most.
    // The one in the middle of the others stands for them: on a machine with other work some wait for a processor longer
    // than any of them works. Code kept by an earlier run the first takes instead, at a fourth to a fifth of what
    // translating it costs: the others then stay under two thirds of the first, where each taking it all again would cost
    // as much as the first.
    const double slow = took[0];
    qsort(took + 1, 299, sizeof *took, by_time);
    const double each = took[150];
    printf("     the first took %.2f ms, one of the others %.2f ms, a thread with no work %.2f ms\n", slow, each, start);
    CHECK("and the later ones do not translate it again", each - start < (slow - start) / (kept ? 1.5 : 3));
    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 7;
}
