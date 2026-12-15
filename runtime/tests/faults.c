// Loads and stores that the program may not make: each is a SIGSEGV that tells the address and the instruction, to a
// handler that may jump out, go on behind the instruction, or put things right and have it run again, with every
// register and flag as the instruction found them. The same with SIGBUS for the pages of a file that was cut short since
// it was mapped. Prints one line per check.
#define _GNU_SOURCE
#include <errno.h>
#include <pthread.h>
#include <semaphore.h>
#include <setjmp.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <ucontext.h>
#include <unistd.h>

static int failures = 0;
#define CHECK(name, ok)                               \
    do {                                              \
        int ok_ = (ok);                               \
        printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); \
        if (!ok_) failures++;                         \
    } while (0)

// Two pages, the second of which is closed before each use. `page` is where it starts. They are of 16 KB, so that the
// second is one of the host's wherever this runs: with --fastmem only those can be closed.
static const uintptr_t kPage = 16384;
static char *pages, *page;

// What the last signal told, and how many there were.
static volatile int count, code, signal_number;
static void* volatile address;
static volatile uint32_t pc, context_address, context_error;
// The registers r0 to r3 at it.
static volatile uint32_t held[4];
// Put back when the handler jumps out.
static sigjmp_buf out;
// What the handler does: jump out, open the page, put memory in its place, or go on behind the (4 byte) instruction with
// a value in r0.
static enum { kJump, kOpen, kReplace, kSkip } volatile answer;

static void note(siginfo_t* info, ucontext_t* uc) {
    count++;
    signal_number = info->si_signo;
    code = info->si_code;
    address = info->si_addr;
    pc = uc->uc_mcontext.arm_pc;
    context_address = uc->uc_mcontext.fault_address;
    context_error = uc->uc_mcontext.error_code;
    held[0] = uc->uc_mcontext.arm_r0;
    held[1] = uc->uc_mcontext.arm_r1;
    held[2] = uc->uc_mcontext.arm_r2;
    held[3] = uc->uc_mcontext.arm_r3;
}
static void handler(int sig, siginfo_t* info, void* context) {
    (void)sig;
    ucontext_t* uc = context;
    note(info, uc);
    if (answer == kJump) siglongjmp(out, 1);
    void* at = (void*)((uintptr_t)info->si_addr & ~(kPage - 1));
    if (answer == kOpen) mprotect(at, kPage, PROT_READ | PROT_WRITE);
    else if (answer == kReplace) mmap(at, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    else uc->uc_mcontext.arm_r0 = 1234, uc->uc_mcontext.arm_pc += 4;
}

static void close_page(void) { mprotect(page, kPage, PROT_NONE); count = 0; }

__attribute__((noinline)) static int read_from(volatile int* p) { return *p; }

static void jumping_out(void) {
    answer = kJump;
    count = 0;
    // More than once: code that faulted may be translated anew.
    for (int i = 0; i < 3; i++)
        if (!sigsetjmp(out, 1)) read_from(NULL);
    CHECK("a null read reaches the handler, which jumps out", count == 3 && code == SEGV_MAPERR && address == NULL);
    count = 0;
    if (!sigsetjmp(out, 1)) (void)*(volatile char*)16;
    CHECK("so does one whose value nobody wants", count == 1 && address == (void*)16);
    close_page();
    if (!sigsetjmp(out, 1)) *(volatile int*)(page + 8) = 1;
    CHECK("a store to a page without access", count == 1 && code == SEGV_ACCERR && address == page + 8);
    CHECK("the context tells the address, and that it was a store", context_address == (uint32_t)(uintptr_t)(page + 8) && (context_error & 0x800));
    count = 0;
    if (!sigsetjmp(out, 1)) read_from((int*)(page - 2));
    CHECK("a read into the page tells the first byte it may not read", count <= 1 && (!count || address == page));
    sigset_t now;
    sigprocmask(SIG_BLOCK, NULL, &now);
    CHECK("the signal is not left blocked", !sigismember(&now, SIGSEGV));
}

// The instruction's own address, and the registers it gets on with.
__attribute__((naked, noinline, target("arm"))) static int skipped(void* p, uint32_t* where) {
    __asm__("adr r2, 1f\n str r2, [r1]\n mov r3, #7\n1: ldr r0, [r0]\n add r0, r0, r3\n mov r3, #0\n bx lr\n");
}
// Loads into registers that hold something already, as a program gives a default to a load that may fail.
__attribute__((naked, noinline, target("arm"))) static int kept(void* p) {
    __asm__("mov r1, #5\n ldr r1, [r0]\n mov r0, r1\n bx lr\n");
}
__attribute__((naked, noinline, target("arm"))) static int kept_two(void* p) {
    __asm__("mov r2, #5\n mov r3, #6\n ldrd r2, r3, [r0]\n add r0, r2, r3\n bx lr\n");
}
__attribute__((naked, noinline, target("arm"))) static int kept_vfp(void* p) {
    __asm__("vmov.i32 d16, #3\n vldr d16, [r0]\n mov r2, #4\n vmov s0, r2\n mov r0, #0\n vldr s0, [r0]\n"
            " vmov r0, r1, d16\n vmov r1, s0\n add r0, r0, r1\n bx lr\n");
}
static void going_on(void) {
    answer = kSkip;
    count = 0;
    uint32_t where = 0;
    int got = skipped(NULL, &where);
    CHECK("a handler can go on behind the instruction", count == 1 && pc == where && got == 1241);
    // Without a value of the handler's, a register has the one from before the instruction that would have loaded it.
    int right = 1;
    for (int again = 0; right && again < 3; again++) right = kept(NULL) == 5 && kept_two(NULL) == 5 + 6 && kept_vfp(NULL) == 3 + 4;
    CHECK("the registers of a load that is gone past keep what they held", right);
}

// Each stores or loads across the page's start, so that a part of it is done when it faults, and leaves what the registers
// were in `r`. The base is r0 (the first word's address) and written back.
typedef void access_fn(void* base, uint32_t* r);
__attribute__((naked, noinline, target("arm"))) static void arm_stores(void* base, uint32_t* r) {
    __asm__("push {r4-r8, lr}\n mov r2, #1\n mov r3, #2\n mov r4, #3\n mov r5, #4\n"
            " str r2, [r0], #4\n str r3, [r0], #4\n str r4, [r0, #4]!\n mov r2, #5\n stmia r0!, {r2, r3, r4, r5}\n"
            " mov r3, #6\n mov r4, #7\n stm r1, {r0, r2, r3, r4}\n pop {r4-r8, pc}\n");
}
__attribute__((naked, noinline, target("thumb"))) static void thumb_stores(void* base, uint32_t* r) {
    __asm__("push {r4-r7, lr}\n movs r2, #1\n movs r3, #2\n movs r4, #3\n movs r5, #4\n"
            " str r2, [r0], #4\n str r3, [r0], #4\n str r4, [r0, #4]!\n movs r2, #5\n stmia r0!, {r2, r3, r4, r5}\n"
            " movs r3, #6\n movs r4, #7\n stm r1!, {r0, r2, r3, r4}\n pop {r4-r7, pc}\n");
}
static int stored(access_fn* f) {
    uint32_t r[4] = {0};
    char* base = page - 4;
    memset(page - 64, 0, 64);
    mprotect(page, kPage, PROT_READ | PROT_WRITE);
    memset(page, 0, 64);
    close_page();
    f(base, r);
    static const uint32_t want[] = {1, 2, 0, 5, 2, 3, 4, 0};
    // The third store's word is the first of the four stored together.
    return count == 1 && !memcmp(base, want, sizeof want) && r[0] == (uint32_t)(uintptr_t)(base + 28) && r[1] == 5 && r[2] == 6 && r[3] == 7;
}
// A load of the base register itself, behind one that faults.
__attribute__((naked, noinline, target("arm"))) static uint32_t load_base(void* base) {
    __asm__("push {r4, lr}\n ldmia r0, {r0, r1, r2}\n add r0, r0, r1\n add r0, r0, r2\n pop {r4, pc}\n");
}
// Carry and the other flags set before a load that faults, and read after it.
__attribute__((naked, noinline, target("arm"))) static uint32_t with_carry(void* p) {
    __asm__("mvn r1, #0\n adds r1, r1, #1\n ldr r2, [r0]\n adc r0, r2, #10\n adds r1, r1, #1\n bx lr\n");
}
// The counterparts for VFP and NEON.
__attribute__((naked, noinline, target("arm"))) static void vector_copy(void* to, void* from) {
    __asm__("vpush {d8-d9}\n vld1.32 {d0-d1}, [r1]!\n vmov.i32 q4, #7\n vadd.i32 q0, q0, q4\n vst1.32 {d0-d1}, [r0]!\n"
            " vmov.i32 q4, #1\n vldmia r1!, {d2-d3}\n vadd.i32 q1, q1, q4\n vstmia r0!, {d2-d3}\n vmov.i32 q1, #0\n vpop {d8-d9}\n bx lr\n");
}
// More registers than the host has, all written before a load that faults, read after it and then written again: what they
// held goes back into them before the handler runs, though nothing else would have had to store it.
__attribute__((naked, noinline, target("arm"))) static uint32_t written_again(void* p, uint32_t one) {
    __asm__("push {r4-r11}\n add r4, r1, #4\n add r5, r1, #5\n add r6, r1, #6\n add r7, r1, #7\n add r8, r1, #8\n"
            " add r9, r1, #9\n add r10, r1, #10\n add r11, r1, #11\n mov r12, #100\n ldr r2, [r0]\n add r2, r2, r4\n"
            " mov r4, #0\n add r2, r2, r5\n mov r5, #0\n add r2, r2, r6\n mov r6, #0\n add r2, r2, r7\n mov r7, #0\n"
            " add r2, r2, r8\n mov r8, #0\n add r2, r2, r9\n mov r9, #0\n add r2, r2, r10\n mov r10, #0\n"
            " add r2, r2, r11\n mov r11, #0\n add r2, r2, r12\n mov r12, #0\n add r0, r2, r1\n mov r1, #0\n"
            " pop {r4-r11}\n bx lr\n");
}
// The same for the registers of VFP and NEON: whole ones, halves and quarters.
__attribute__((naked, noinline, target("arm"))) static uint32_t written_again_neon(void* p, uint32_t one) {
    __asm__("vpush {d8-d15}\n vdup.32 q0, r1\n vadd.i32 q1, q0, q0\n vadd.i32 q2, q1, q0\n vadd.i32 q3, q2, q0\n"
            " vadd.i32 q4, q3, q0\n vadd.i32 q5, q4, q0\n vadd.i32 q6, q5, q0\n vadd.i32 q7, q6, q0\n"
            " vadd.i32 q8, q7, q0\n vadd.i32 q9, q8, q0\n vadd.i32 q10, q9, q0\n vadd.i32 q11, q10, q0\n"
            " vadd.i32 q12, q11, q0\n vadd.i32 q13, q12, q0\n vadd.i32 q14, q13, q0\n vadd.i32 q15, q14, q0\n"
            " ldr r2, [r0]\n vadd.i32 q0, q0, q1\n vmov.i32 q1, #0\n vadd.i32 q0, q0, q2\n vmov.i32 q2, #0\n"
            " vadd.i32 q0, q0, q3\n vmov.i32 q3, #0\n vadd.i32 q0, q0, q4\n vmov.i32 q4, #0\n vadd.i32 q0, q0, q5\n"
            " vmov.i32 q5, #0\n vadd.i32 q0, q0, q6\n vmov.i32 q6, #0\n vadd.i32 q0, q0, q7\n vmov.i32 q7, #0\n"
            " vadd.i32 q0, q0, q8\n vmov.i32 q8, #0\n vadd.i32 q0, q0, q9\n vmov.i32 q9, #0\n vadd.i32 q0, q0, q10\n"
            " vmov.i32 q10, #0\n vadd.i32 q0, q0, q11\n vmov.i32 q11, #0\n vadd.i32 q0, q0, q12\n vmov.i32 q12, #0\n"
            " vadd.i32 q0, q0, q13\n vmov.i32 q13, #0\n vadd.i32 q0, q0, q14\n vmov.i32 q14, #0\n"
            " vadd.i32 q0, q0, q15\n vmov.i32 q15, #0\n vmov.32 r3, d1[1]\n add r0, r2, r3\n vpop {d8-d15}\n bx lr\n");
}
__attribute__((naked, noinline, target("arm"))) static uint32_t written_again_vfp(void* p, uint32_t one) {
    __asm__(" vmov s0, r1\n vmov d1, r1, r1\n vmov.i32 d16, #3\n ldr r2, [r0]\n vmov r3, s0\n add r2, r2, r3\n"
            " vmov s0, r0\n vmov r3, r12, d1\n add r2, r2, r3\n add r2, r2, r12\n vmov d1, r0, r0\n"
            " vmov.32 r3, d16[1]\n add r2, r2, r3\n vmov.i32 d16, #0\n mov r0, r2\n bx lr\n");
}
static void put_right(void) {
    answer = kOpen;
    CHECK("stores with a written back address run again (A32)", stored(arm_stores));
    CHECK("stores with a written back address run again (T32)", stored(thumb_stores));
    mprotect(page, kPage, PROT_READ | PROT_WRITE);
    uint32_t* w = (uint32_t*)page - 1;
    w[0] = 100, w[1] = 20, w[2] = 3;
    close_page();
    CHECK("a load of several registers, its base among them", load_base(w) == 123 && count == 1);
    mprotect(page, kPage, PROT_READ | PROT_WRITE);
    *(uint32_t*)page = 30;
    close_page();
    CHECK("the flags from before the instruction", with_carry(page) == 41 && count == 1);
    close_page();
    CHECK("registers that are written again after the load", written_again(page, 1) == 30 + 4 + 5 + 6 + 7 + 8 + 9 + 10 + 11 + 8 + 100 + 1 && count == 1);
    close_page();
    CHECK("NEON registers that are written again after the load", written_again_neon(page, 1) == 30 + 136 && count == 1);
    close_page();
    CHECK("VFP registers that are written again after the load", written_again_vfp(page, 1) == 30 + 6 && count == 1);
    mprotect(page, kPage, PROT_READ | PROT_WRITE);
    uint32_t from[8] = {1, 2, 3, 4, 5, 6, 7, 8}, want[8] = {8, 9, 10, 11, 6, 7, 8, 9};
    close_page();
    vector_copy(page - 8, from);
    int to = count == 1 && !memcmp(page - 8, want, sizeof want);
    memcpy(page - 8, from, sizeof from);
    close_page();
    uint32_t got[8] = {0};
    vector_copy(got, page - 8);
    CHECK("NEON and VFP loads and stores", to && count == 1 && !memcmp(got, want, sizeof want));
    close_page();
    int one = __atomic_add_fetch((int*)(page + 64), 5, __ATOMIC_SEQ_CST);
    int seen = count;
    close_page();
    long long two = __atomic_add_fetch((long long*)(page + 72), 6, __ATOMIC_SEQ_CST);
    CHECK("atomic operations", seen == 1 && one == 5 && count == 1 && two == 6);
}

// The instructions of atomic operations: exclusive, ordered and swapping ones. Each stands at the label, whose address goes to
// seen[0], and what follows it counts in seen[1] how often it was come to: once, when the handler has put things right, and
// not with the value of a load that was not made.
#define LOAD(name, instruction)                                                                                            \
    __attribute__((naked, noinline, target("arm"))) static uint32_t name(void* p, uint32_t* seen) {                        \
        __asm__(".arch armv8-a\n mov r12, r1\n adr r2, 1f\n str r2, [r12]\n mov r3, #7\n mov r1, #0\n1: " instruction     \
                "\n add r3, r3, r0\n add r0, r3, r1\n ldr r2, [r12, #4]\n add r2, r2, #1\n str r2, [r12, #4]\n clrex\n bx lr\n"); \
    }
LOAD(ldrexb, "ldrexb r0, [r0]")
LOAD(ldrexh, "ldrexh r0, [r0]")
LOAD(ldrex, "ldrex r0, [r0]")
LOAD(ldrexd, "ldrexd r0, r1, [r0]")
LOAD(ldaexb, "ldaexb r0, [r0]")
LOAD(ldaexh, "ldaexh r0, [r0]")
LOAD(ldaex, "ldaex r0, [r0]")
LOAD(ldaexd, "ldaexd r0, r1, [r0]")
LOAD(ldab, "ldab r0, [r0]")
LOAD(ldah, "ldah r0, [r0]")
LOAD(lda, "lda r0, [r0]")
// The page is closed (mprotect, 125) between an exclusive load and the store. The value is 55, and 9 is in the register that
// says whether an exclusive store was made: after a signal it is not, as a phone's processor forgets the load then.
#define STORE(name, load, instruction)                                                                                     \
    __attribute__((naked, noinline, target("arm"))) static uint32_t name(void* p, uint32_t* seen) {                        \
        __asm__(".arch armv8-a\n push {r4-r8, lr}\n mov r4, r0\n mov r8, r1\n " load                                       \
                "\n mov r0, r4\n mov r1, #16384\n mov r2, #0\n mov r7, #125\n svc #0\n adr r2, 1f\n str r2, [r8]\n"        \
                " mov r0, #9\n mov r2, #55\n mov r3, #0\n1: " instruction                                                  \
                "\n ldr r1, [r8, #4]\n add r1, r1, #1\n str r1, [r8, #4]\n pop {r4-r8, pc}\n");                           \
    }
STORE(strexb, "ldrexb r2, [r4]", "strexb r0, r2, [r4]")
STORE(strexh, "ldrexh r2, [r4]", "strexh r0, r2, [r4]")
STORE(strex, "ldrex r2, [r4]", "strex r0, r2, [r4]")
STORE(strexd, "ldrexd r2, r3, [r4]", "strexd r0, r2, r3, [r4]")
STORE(stlexb, "ldaexb r2, [r4]", "stlexb r0, r2, [r4]")
STORE(stlexh, "ldaexh r2, [r4]", "stlexh r0, r2, [r4]")
STORE(stlex, "ldaex r2, [r4]", "stlex r0, r2, [r4]")
STORE(stlexd, "ldaexd r2, r3, [r4]", "stlexd r0, r2, r3, [r4]")
STORE(stlb, "", "stlb r2, [r4]")
STORE(stlh, "", "stlh r2, [r4]")
STORE(stl, "", "stl r2, [r4]")
// swp and swpb r0, r2, [r4], which an assembler for this architecture knows no more.
STORE(swp, "", ".inst 0xe1040092")
STORE(swpb, "", ".inst 0xe1440092")
static void atomics(void) {
    answer = kOpen;
    uint32_t* const w = (uint32_t*)page;
    static const struct {
        const char* name;
        uint32_t (*make)(void* p, uint32_t* seen);
        int store;
        uint32_t result, after;  // what it returns, and the first word when it is done
    } all[] = {
        {"ldrexb", ldrexb, 0, 107, 100}, {"ldrexh", ldrexh, 0, 107, 100}, {"ldrex", ldrex, 0, 107, 100}, {"ldrexd", ldrexd, 0, 1107, 100},
        {"ldaexb", ldaexb, 0, 107, 100}, {"ldaexh", ldaexh, 0, 107, 100}, {"ldaex", ldaex, 0, 107, 100}, {"ldaexd", ldaexd, 0, 1107, 100},
        {"ldab", ldab, 0, 107, 100},     {"ldah", ldah, 0, 107, 100},     {"lda", lda, 0, 107, 100},
        {"strexb", strexb, 1, 1, 100},   {"strexh", strexh, 1, 1, 100},   {"strex", strex, 1, 1, 100},   {"strexd", strexd, 1, 1, 100},
        {"stlexb", stlexb, 1, 1, 100},   {"stlexh", stlexh, 1, 1, 100},   {"stlex", stlex, 1, 1, 100},   {"stlexd", stlexd, 1, 1, 100},
        {"stlb", stlb, 1, 9, 55},        {"stlh", stlh, 1, 9, 55},        {"stl", stl, 1, 9, 55},        {"swp", swp, 1, 100, 55},
        {"swpb", swpb, 1, 100, 55},
    };
    for (size_t i = 0; i < sizeof all / sizeof *all; i++) {
        int right = 1;
        // Again, as code that faulted may be translated anew.
        for (int again = 0; again < 2; again++) {
            mprotect(page, kPage, PROT_READ | PROT_WRITE);
            w[0] = 100, w[1] = 1000;
            count = 0;
            // A store closes the page itself.
            if (!all[i].store) close_page();
            uint32_t seen[2] = {0};
            const uint32_t result = all[i].make(page, seen);
            right = right && count == 1 && address == page && code == SEGV_ACCERR && pc == seen[0] && seen[1] == 1 && result == all[i].result &&
                    w[0] == all[i].after && w[1] == 1000;
            // The registers were as before it at the signal.
            right = right && (all[i].store ? held[0] == 9 && held[2] == 55 : held[0] == (uint32_t)(uintptr_t)page && held[3] == 7);
            if (!right) {
                printf("     %s: %d signals, pc %+d, r0 %u r2 %u r3 %u at it, %u times past it, returned %u, the word is %u\n", all[i].name,
                       count, (int)(pc - seen[0]), held[0], held[2], held[3], seen[1], result, w[0]);
                break;
            }
        }
        char name[40];
        snprintf(name, sizeof name, "%s that faults runs again", all[i].name);
        CHECK(name, right);
    }
    w[0] = 0x55667788, w[1] = 0x11223344;
    close_page();
    CHECK("a 64-bit atomic load", __atomic_load_n((uint64_t*)page, __ATOMIC_SEQ_CST) == 0x1122334455667788ull && count == 1);
}

// A stack that runs over ends in the guard page below it; the handler has a stack of its own.
__attribute__((noinline)) static int deeper(int n) {
    volatile char frame[512];
    frame[0] = (char)n;
    return n == 0 ? 0 : deeper(n - 1) + frame[0];
}
static void* run_over(void* unused) {
    (void)unused;
    static char own[32768];
    stack_t alternate = {.ss_sp = own, .ss_size = sizeof own};
    sigaltstack(&alternate, NULL);
    if (!sigsetjmp(out, 1)) deeper(1 << 20);
    else count = -count;
    alternate.ss_flags = SS_DISABLE;
    sigaltstack(&alternate, NULL);
    return NULL;
}
static void overflow(void) {
    answer = kJump;
    count = 0;
    pthread_t thread;
    // A guard that fills one of the host's pages, as above.
    pthread_attr_t attributes;
    pthread_attr_init(&attributes);
    pthread_attr_setguardsize(&attributes, 2 * kPage);
    pthread_create(&thread, &attributes, run_over, NULL);
    pthread_join(thread, NULL);
    CHECK("a stack that runs over reaches a handler on its own stack", count == -1 && code == SEGV_ACCERR);
}

// The last signal was the one for a page that the file no longer has, at p.
static int bus_at(const volatile void* p) { return signal_number == SIGBUS && code == BUS_ADRERR && address == p; }

// A file that is cut short after it was mapped: its pages are still mapped, and nothing is behind them.
static void cut_short(int flags, const char* kind) {
    char name[] = "faults-XXXXXX", text[64];
    const int fd = mkstemp(name);
    unlink(name);
    // Two functions, in the first and the last page: they return at once ("bx lr").
    static const uint32_t bx_lr = 0xe12fff1e;
    ftruncate(fd, (off_t)(5 * kPage));
    pwrite(fd, &bx_lr, 4, 0);
    pwrite(fd, &bx_lr, 4, (off_t)(4 * kPage));
    char* file = mmap(NULL, 5 * kPage, PROT_READ | PROT_WRITE | PROT_EXEC, flags, fd, 0);
    if (file == MAP_FAILED) {
        CHECK(kind, 0);
        return;
    }
    count = 0;
    read_from((int*)(file + kPage));
    ((void (*)(void))file)();
    const int none = count;
    ftruncate(fd, 0);

    answer = kJump;
    int* gone = (int*)(file + kPage + 8);
    int right = 0;
    // More than once: the code that faulted is translated anew.
    for (int i = 0; i < 4; i++) {
        signal_number = 0;
        if (!sigsetjmp(out, 1)) read_from(gone);
        right += bus_at(gone) && !(context_error & 0x800);
    }
    CHECK("a read of it is a SIGBUS at the address", none == 0 && count == 4 && right == 4);
    count = 0;
    if (!sigsetjmp(out, 1)) *(volatile int*)gone = 1;
    CHECK("so is a store, which the context tells", count == 1 && bus_at(gone) && (context_error & 0x800));
    count = right = 0;
    for (int i = 0; i < 2; i++) {
        if (!sigsetjmp(out, 1)) __atomic_fetch_add(gone, 1, __ATOMIC_SEQ_CST);
        right += bus_at(gone);
    }
    CHECK("and an atomic operation", count == 2 && right == 2);
    // Across the start of the first page that is gone, as the C library reads it.
    mmap(file, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    count = 0;
    void* (*volatile copy)(void*, const void*, size_t) = memcpy;  // the compiler would leave out one whose result nobody reads
    if (!sigsetjmp(out, 1)) copy(text, file + kPage - 32, sizeof text);
    CHECK("a copy that runs into it tells where", count == 1 && bus_at(file + kPage));
    count = 0;
    if (!sigsetjmp(out, 1)) read_from((int*)(file + kPage - 2));
    CHECK("and a read across its start", count == 1 && bus_at(file + kPage));
    count = 0;
    if (!sigsetjmp(out, 1)) ((void (*)(void))(file + 4 * kPage))();
    CHECK("code that is gone is a SIGBUS too", count == 1 && bus_at(file + 4 * kPage));

    count = 0;
    int ends[2];
    pipe(ends);
    errno = 0;
    CHECK("a system call answers EFAULT", write(ends[1], gone, 4) == -1 && errno == EFAULT && count == 0);
    close(ends[0]);
    close(ends[1]);

    uint32_t where = 0;
    answer = kSkip;
    CHECK("a handler can go on behind the instruction", skipped(gone, &where) == 1241 && count == 1 && pc == where);
    // The system's smallest pages: with larger ones of the host's, the rest of such a page is the runtime's to keep.
    count = 0;
    CHECK("a part of it can be unmapped", munmap(file + 2 * kPage + 4096, 4096) == 0 && count == 0);
    char* moved = mremap(file + 3 * kPage, 4096, 2 * 4096, MREMAP_MAYMOVE);
    CHECK("and another moved to where it can grow", moved != MAP_FAILED && count == 0);
    munmap(moved, 2 * 4096);
    answer = kReplace;
    CHECK("a handler can put memory there, and the read runs again", read_from(gone) == 0 && count == 1);
    *gone = 5;
    // And the file can grow again.
    ftruncate(fd, (off_t)(5 * kPage));
    CHECK("pages the file has again are read without a signal", read_from((int*)(file + 3 * kPage + 8192)) == 0 && count == 1 && *gone == 5);
    munmap(file, 5 * kPage);
    close(fd);
}

// The same load in many threads at a time, once the threads that ran it first are gone: what they left of its translation,
// and the new threads took over, has to go on in the new threads' own code after a fault.
enum { kCrowd = 8 };
static sem_t turn[kCrowd], taken;
static volatile int crowd_got[kCrowd];
static volatile uint32_t crowd_where[kCrowd];
static void* one_of_crowd(void* arg) {
    const int i = (int)(intptr_t)arg;
    sem_wait(&turn[i]);
    uint32_t where = 0;
    crowd_got[i] = skipped(page, &where);
    crowd_where[i] = where;
    sem_post(&taken);
    // All stay until each had its turn, so that none gets the translator of another that ended.
    sem_wait(&turn[i]);
    return NULL;
}
// How many of them got the value, with as many faults as there should be for each.
static int crowd(int closed, int value) {
    pthread_t threads[kCrowd];
    int right = 0;
    for (int i = 0; i < kCrowd; i++) {
        sem_init(&turn[i], 0, 0);
        pthread_create(&threads[i], NULL, one_of_crowd, (void*)(intptr_t)i);
    }
    for (int i = 0; i < kCrowd; i++) {
        count = 0;
        sem_post(&turn[i]);
        sem_wait(&taken);
        right += crowd_got[i] == value && count == closed && (!closed || pc == crowd_where[i]);
    }
    // They end in the order in which they ran it, so the first ones' translators are the first to go.
    for (int i = 0; i < kCrowd; i++) {
        sem_post(&turn[i]);
        pthread_join(threads[i], NULL);
    }
    return right;
}
static void in_threads(void) {
    answer = kSkip;
    sem_init(&taken, 0, 0);
    mprotect(page, kPage, PROT_READ | PROT_WRITE);
    *(volatile int*)page = 35;
    const int open = crowd(0, 35 + 7);
    close_page();
    const int closed = crowd(1, 1234 + 7);
    printf("     %d and %d of %d threads\n", open, closed, kCrowd);
    CHECK("a load that threads before it made without a fault has its own fault in each new thread", open == kCrowd && closed == kCrowd);
}

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);
    pages = mmap(NULL, 3 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    page = (char*)(((uintptr_t)pages + 2 * kPage - 1) & ~(kPage - 1));
    struct sigaction act;
    memset(&act, 0, sizeof act);
    act.sa_sigaction = handler;
    act.sa_flags = SA_SIGINFO | SA_ONSTACK;
    sigaction(SIGSEGV, &act, NULL);
    jumping_out();
    going_on();
    put_right();
    atomics();
    overflow();
    in_threads();
    sigaction(SIGBUS, &act, NULL);
    printf("     a file mapped private and cut short:\n");
    cut_short(MAP_PRIVATE, "a file mapped private");
    printf("     a file mapped shared and cut short:\n");
    cut_short(MAP_SHARED, "a file mapped shared");
    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 0;
}
