// A thread in a loop that never calls the system still takes a signal at once, and runs the new code when another thread
// rewrites the loop, whichever instructions lead round it. Translated code looks for what another thread wants of it only
// at some branches, and a loop can be made of one kind alone: an interpreter that jumps from each operation to the next
// through a table has no other. Direct branches, with and without a condition; branches through a register or through
// memory; calls and returns; in ARM and in Thumb state.
#include <pthread.h>
#include <semaphore.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <time.h>
#include <ucontext.h>
#include <unistd.h>

static int failures;
static sem_t entered, left;

// Every loop keeps its stack pointer in r11, and is left by a jump to leave_loop with whatever else it holds. `state` is the
// one of the code behind the label "1", where a loop is round.
#define LOOP(name, setup, state, body)                                       \
    __attribute__((naked, noinline, target("arm"))) static void name(void) { \
        __asm__(                                                             \
            ".arm\n push {r4-r11, lr}\n mov r11, sp\n mov r0, #0\n"          \
            "adr r4, 1f\n adr r5, 2f\n" setup                                \
            ".balign 4\n" state "1:\n" body                                  \
            /* what the loops that call something call */                    \
            ".balign 4\n 2: add r0, r0, #1\n bx lr\n .arm\n");               \
    }
__attribute__((naked, noinline, target("arm"), used)) static void leave_loop(void) {
    __asm__(".arm\n mov sp, r11\n pop {r4-r11, pc}\n");
}

// The call is made more often than a processor, or a translator, remembers where calls return to: each of the returns that
// follow then goes where one of the calls was made, and that is to the return itself. It runs once before the calls, so that
// what is remembered is its translation.
LOOP(arm_bx_lr, "mov r6, #100\n mov lr, r4\n b 4f\n", ".arm\n", "bl 3f\n 4: bx lr\n 3: subs r6, r6, #1\n bne 1b\n bx lr\n")
#define TO_THUMB "orr r4, r4, #1\n orr r5, r5, #1\n bx r4\n"
LOOP(arm_b, "", ".arm\n", "add r0, r0, #1\n b 1b\n")
LOOP(arm_bne, "", ".arm\n", "adds r0, r0, #1\n bne 1b\n b 1b\n")
LOOP(arm_bx, "", ".arm\n", "add r0, r0, #1\n bx r4\n")
LOOP(arm_mov_pc, "", ".arm\n", "add r0, r0, #1\n mov pc, r4\n")
LOOP(arm_ldr_pc, "push {r4, r5}\n", ".arm\n", "add r0, r0, #1\n ldr pc, [sp]\n")
LOOP(arm_pop_pc, "", ".arm\n", "push {r4}\n pop {pc}\n")
LOOP(arm_bl, "", ".arm\n", "bl 2f\n bl 2f\n b 1b\n")
LOOP(arm_blx_bx, "", ".arm\n", "blx r5\n bx r4\n")
LOOP(thumb_b, TO_THUMB, ".thumb\n", "adds r0, #1\n b 1b\n")
LOOP(thumb_bx, TO_THUMB, ".thumb\n", "adds r0, #1\n bx r4\n")
LOOP(thumb_blx_bx, TO_THUMB, ".thumb\n", "blx r5\n bx r4\n")
LOOP(thumb_pop_pc, TO_THUMB, ".thumb\n", "push {r4}\n pop {pc}\n")
LOOP(thumb_ldr_pc, "orr r4, r4, #1\n push {r4, r5}\n bx r4\n", ".thumb\n", "adds r0, #1\n ldr.w pc, [sp]\n")

static const struct {
    const char* name;
    void (*loop)(void);
} loops[] = {
    {"b", arm_b}, {"bne", arm_bne}, {"bx", arm_bx}, {"mov pc", arm_mov_pc}, {"ldr pc", arm_ldr_pc}, {"pop {pc}", arm_pop_pc},
    {"bl and bx lr", arm_bl}, {"blx and bx", arm_blx_bx}, {"bx lr", arm_bx_lr}, {"b, Thumb", thumb_b}, {"bx, Thumb", thumb_bx},
    {"blx and bx, Thumb", thumb_blx_bx}, {"pop {pc}, Thumb", thumb_pop_pc}, {"ldr pc, Thumb", thumb_ldr_pc},
};

// The handler sends its thread out of the loop.
static void on_signal(int sig, siginfo_t* info, void* context) {
    (void)sig, (void)info;
    ucontext_t* c = context;
    c->uc_mcontext.arm_pc = (uintptr_t)leave_loop;
    c->uc_mcontext.arm_cpsr &= ~0x20u;  // leave_loop is ARM code
}

static void* run(void* loop) {
    sem_post(&entered);
    ((void (*)(void))loop)();
    sem_post(&left);
    return NULL;
}

// Whether the thread left its loop within three seconds. One that did not stays in it, and the test goes on beside it.
static int has_left(const char* what, const char* name) {
    struct timespec until;
    clock_gettime(CLOCK_REALTIME, &until);
    until.tv_sec += 3;
    if (sem_timedwait(&left, &until) == 0) {
        printf("ok   %s: %s\n", what, name);
        return 1;
    }
    printf("FAIL %s: %s: the thread is still in its loop\n", what, name);
    failures++;
    // It may leave later: not through the count of the loops after this one.
    sem_init(&left, 0, 0);
    return 0;
}

static void signals(void) {
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_sigaction = on_signal;
    sa.sa_flags = SA_SIGINFO;
    sigaction(SIGUSR1, &sa, NULL);
    for (unsigned i = 0; i < sizeof loops / sizeof *loops; i++) {
        pthread_t t;
        pthread_create(&t, NULL, run, (void*)loops[i].loop);
        sem_wait(&entered);
        usleep(30000);  // into the loop, and round it until all of it is translated and joined up
        pthread_kill(t, SIGUSR1);
        if (has_left("a signal in a loop of", loops[i].name)) pthread_join(t, NULL);
    }
}

// The same loops as data: r4 is where the loop starts, as above, and r10 what its first instruction jumps to once it is
// rewritten.
static void rewritten(void) {
    static const struct {
        const char* name;
        unsigned code[3];
    } kinds[] = {
        {"b", {0xe2800001, 0xeafffffd}},       // add r0, r0, #1; b back
        {"bx", {0xe2800001, 0xe12fff14}},      // add r0, r0, #1; bx r4
        {"mov pc", {0xe2800001, 0xe1a0f004}},  // add r0, r0, #1; mov pc, r4
    };
    // push {r4-r11, lr}; mov r11, sp; adr r4, loop; ldr r10, out; loop is at offset 32, out at 64
    static const unsigned enter[4] = {0xe92d4ff0, 0xe1a0b00d, 0xe28f4010, 0xe59fa02c};
    for (unsigned i = 0; i < sizeof kinds / sizeof *kinds; i++) {
        unsigned* p = mmap(NULL, 4096, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
        for (int k = 0; k < 4; k++) p[k] = enter[k];
        for (int k = 4; k < 8; k++) p[k] = 0xe1a00000;  // mov r0, r0
        memcpy(p + 8, kinds[i].code, sizeof kinds[i].code);
        p[16] = (unsigned)(uintptr_t)leave_loop;
        __builtin___clear_cache((char*)p, (char*)p + 4096);
        pthread_t t;
        pthread_create(&t, NULL, run, p);
        sem_wait(&entered);
        usleep(30000);
        p[8] = 0xe12fff1a;  // bx r10
        __builtin___clear_cache((char*)(p + 8), (char*)(p + 9));
        if (has_left("new code in a loop of", kinds[i].name)) pthread_join(t, NULL);
        // The page stays: a thread that did not leave is in it.
    }
}

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);
    sem_init(&entered, 0, 0);
    sem_init(&left, 0, 0);
    signals();
    rewritten();
    if (failures) {
        printf("SOME CHECKS FAILED\n");
        _exit(1);  // without waiting for the threads still in their loops
    }
    printf("ALL CHECKS PASSED\n");
    return 7;
}
