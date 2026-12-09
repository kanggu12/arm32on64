// Code replaced at an address is seen by every thread, not only by the one that replaced it. A
// second thread runs a function from an executable page; the main thread unmaps the page, maps new
// code at the same address and flushes the cache, as a loader does when it reuses an address. On
// ARM Linux the flush reaches every CPU, so the second thread must run the new code: a stale
// translation of the old page in its own code cache returns the old value. The same with many functions in what is replaced,
// and with one run of code that was entered at many places: none of their translations may stay. And a run of code over a
// page's edge whose second page alone is rewritten: its translation, entered in the first page, goes too.
#include <pthread.h>
#include <semaphore.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

static sem_t go, done;
static int (*volatile fn)(void);
static volatile int result;

// Calls fn whenever told to, so its translation lives in this thread's code cache.
static void* runner(void* arg) {
    (void)arg;
    for (int i = 0; i < 3; i++) {
        sem_wait(&go);
        result = fn();
        sem_post(&done);
    }
    return NULL;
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

static int run_once(void) {
    sem_post(&go);
    sem_wait(&done);
    return result;
}

// ---- many functions in what is replaced

enum { kPages = 3, kEach = 32, kFunctions = kPages * kEach, kApart = 4096 / kEach, kSteps = 24 };
static unsigned char* many;
// What each round finds: functions that gave another value than the code in them says, by the thread that lives through all
// rounds and by a new one each round.
static int stale_lived, stale_new, wanted;
static unsigned char* steps;
static int stale_steps;

// Functions side by side over three pages, number i giving value + i.
static void fill(int value) {
    for (int i = 0; i < kFunctions; i++) {
        const unsigned code[2] = {0xe3a00000u | (unsigned)((value + i) & 255), 0xe12fff1eu};
        memcpy(many + i * kApart, code, sizeof code);
    }
}

static int count_stale(void) {
    int n = 0;
    for (int i = 0; i < kFunctions; i++) n += ((int (*)(void))(many + i * kApart))() != ((wanted + i) & 255);
    return n;
}

// 24 additions of one and a return, the last of them of `last`: entered at any of them, it gives what is left.
static void write_steps(unsigned last) {
    unsigned code[kSteps + 1];
    for (int i = 0; i < kSteps; i++) code[i] = 0xe2800001u;  // add r0, r0, #1
    code[kSteps - 1] = 0xe2800000u | last;
    code[kSteps] = 0xe12fff1eu;
    memcpy(steps, code, sizeof code);
}

// From its end to its beginning, so that each translation covers all those before it, or the other way round.
static int count_stale_steps(int last, int backwards) {
    int n = 0;
    for (int i = 0; i < kSteps; i++) {
        const int at = backwards ? kSteps - 1 - i : i;
        n += ((int (*)(int))(steps + at * 4))(0) != kSteps - 1 - at + last;
    }
    return n;
}

enum { kRounds = 12 };

static void* lives_through(void* arg) {
    (void)arg;
    for (int round = 0; round <= kRounds; round++) {
        sem_wait(&go);
        stale_lived += count_stale();
        stale_steps += count_stale_steps(1 + round, round % 2);
        sem_post(&done);
    }
    return NULL;
}

static void* is_new(void* arg) {
    (void)arg;
    stale_new += count_stale();
    return NULL;
}

static void many_functions(void) {
    const int rwx = PROT_READ | PROT_WRITE | PROT_EXEC, anonymous = MAP_PRIVATE | MAP_ANONYMOUS;
    many = mmap(NULL, kPages * 4096, rwx, anonymous, -1, 0);
    steps = mmap(NULL, 4096, rwx, anonymous, -1, 0);
    if (many == MAP_FAILED || steps == MAP_FAILED) {
        CHECK("pages for many functions", 0);
        return;
    }
    pthread_t lived, born;
    for (int round = 0; round <= kRounds; round++) {
        wanted = round * 7;
        // All of it at once: in place and flushed, or the pages unmapped and others put at their address.
        if (round % 2 == 0) {
            mmap(many, kPages * 4096, rwx, anonymous | MAP_FIXED, -1, 0);
        }
        fill(wanted);
        __builtin___clear_cache((char*)many, (char*)many + kPages * 4096);
        // One instruction of the run, the last but one: in every translation of it, wherever that begins.
        write_steps(1 + round);
        __builtin___clear_cache((char*)steps + (kSteps - 1) * 4, (char*)steps + kSteps * 4);
        if (round == 0) pthread_create(&lived, NULL, lives_through, NULL);
        sem_post(&go);
        sem_wait(&done);
        pthread_create(&born, NULL, is_new, NULL);
        pthread_join(born, NULL);
    }
    pthread_join(lived, NULL);
    printf("     old code run: %d and %d of %d calls, %d of %d into one run of it\n", stale_lived, stale_new, (kRounds + 1) * kFunctions,
           stale_steps, (kRounds + 1) * kSteps);
    CHECK("a thread that lives through it runs none of many replaced functions' old code", stale_lived == 0);
    CHECK("nor does a thread made after it", stale_new == 0);
    CHECK("nor any of the old translations of code entered at many places", stale_steps == 0);
}

// ---- a run of code over a page's edge, only its second page rewritten

enum { kBefore = 4, kAfter = 6 };
static unsigned char* edge_pages;
static int (*volatile across)(int);

static int run_across(void) { return across(0); }

// Additions of one, kBefore of them at the end of the first page and kAfter at the start of the second, then a return: one
// translation from its start covers both pages. Only the second page's last addition is then rewritten, and only that
// range flushed: the translation must go with it, though the page it was entered in did not change.
static void across_pages(void) {
    const int rwx = PROT_READ | PROT_WRITE | PROT_EXEC;
    edge_pages = mmap(NULL, 2 * 4096, rwx, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (edge_pages == MAP_FAILED) {
        CHECK("pages for a run of code over their edge", 0);
        return;
    }
    unsigned* start = (unsigned*)(edge_pages + 4096) - kBefore;
    for (int i = 0; i < kBefore + kAfter; i++) start[i] = 0xe2800001u;  // add r0, r0, #1
    start[kBefore + kAfter] = 0xe12fff1eu;                               // bx lr
    __builtin___clear_cache((char*)start, (char*)(start + kBefore + kAfter + 1));
    across = (int (*)(int))start;
    // Translated by this thread and by another, each from the start.
    fn = run_across;
    pthread_t t;
    pthread_create(&t, NULL, runner, NULL);
    const int first_here = across(0), first_there = run_once();
    CHECK("a run of code over a page's edge runs whole", first_here == kBefore + kAfter && first_there == kBefore + kAfter);
    // Its last addition, in the second page, now adds five: that word alone flushed.
    unsigned* last = start + kBefore + kAfter - 1;
    *last = 0xe2800005u;
    __builtin___clear_cache((char*)last, (char*)(last + 1));
    const int want = kBefore + kAfter - 1 + 5;
    const int again_here = across(0), again_there = run_once();
    printf("     over the edge: %d and %d before, %d and %d after its second page changed (want %d)\n", first_here, first_there, again_here,
           again_there, want);
    CHECK("its second page rewritten alone, the thread that translated it runs the new code", again_here == want);
    CHECK("and so does another thread that had", again_there == want);
    // The third round of the runner, which waits for it.
    run_once();
    pthread_join(t, NULL);
}

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);  // show progress even if the test hangs
    sem_init(&go, 0, 0);
    sem_init(&done, 0, 0);
    void* page = put_code(NULL, 1);
    if (!page) {
        printf("FAIL mmap\nSOME CHECKS FAILED\n");
        return 1;
    }
    fn = (int (*)(void))page;
    pthread_t t;
    pthread_create(&t, NULL, runner, NULL);
    CHECK("another thread runs the code", run_once() == 1);
    // New code at the same address: unmapped, mapped again, written and flushed.
    munmap(page, 4096);
    void* again = put_code(page, 2);
    CHECK("the new mapping is at the same address", again == page);
    CHECK("the other thread runs the replaced code", run_once() == 2);
    // Rewritten in place (writable and executable all along) and flushed.
    const unsigned code3 = 0xe3a00003u;
    memcpy(page, &code3, sizeof code3);
    __builtin___clear_cache((char*)page, (char*)page + 4);
    CHECK("the other thread runs code rewritten in place", run_once() == 3);
    pthread_join(t, NULL);
    many_functions();
    across_pages();
    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 7;
}
