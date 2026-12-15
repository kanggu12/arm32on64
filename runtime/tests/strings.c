// The C library's functions over memory and strings give what they always gave, though the host does most of their work. The
// library's own functions are still in it, and what the host declines goes to them; here each is called both ways, with the
// same arguments on the same memory, between pages that cannot be reached. Both have to come to the same end: the same
// value and the same memory after it, or a SIGSEGV at the same address, of the same instruction, with the same registers.
// And a SIGBUS likewise, where what lies behind is a file's and the file has been cut short. Found by name, they are the
// same functions as those the program was linked to.
#include <dlfcn.h>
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
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

typedef unsigned (*function)(unsigned, unsigned, unsigned);

enum { kMemcpy, kMemmove, kMemset, kMemchr, kMemcmp, kStrlen, kStrcmp, kStrncmp, kStrcpy, kStrchr, kFunctions };
#define ENTRY(name) {#name, (function)(void*)name}
static const struct {
    const char* name;
    function linked;
} functions[kFunctions] = {ENTRY(memcpy), ENTRY(memmove), ENTRY(memset), ENTRY(memchr), ENTRY(memcmp),
                           ENTRY(strlen), ENTRY(strcmp),  ENTRY(strncmp), ENTRY(strcpy), ENTRY(strchr)};

// The library's own function behind the few instructions that ask the host: where the branch after their "bxne lr" goes. 0 when
// there are no such instructions.
static function own(function f) {
    const unsigned at = (unsigned)(uintptr_t)f;
    if (at & 1) {
        const unsigned short* h = (const unsigned short*)(uintptr_t)(at & ~1u);
        for (int i = 0; i < 12; i++) {
            if (h[i] != 0x4770) continue;
            // b.w: a sign, ten bits, eleven bits, and two bits that the sign is folded into
            const unsigned a = h[i + 1], b = h[i + 2], s = a >> 10 & 1;
            if (a >> 11 != 0x1e || (b & 0xd000) != 0x9000) return 0;
            const unsigned i1 = !((b >> 13 & 1) ^ s), i2 = !((b >> 11 & 1) ^ s);
            const unsigned far = -s << 24 | i1 << 23 | i2 << 22 | (a & 0x3ff) << 12 | (b & 0x7ff) << 1;
            return (function)(uintptr_t)(((unsigned)(uintptr_t)(h + i + 1) + 4 + far) | 1);
        }
        return 0;
    }
    const unsigned* w = (const unsigned*)(uintptr_t)at;
    for (int i = 0; i < 8; i++) {
        if (w[i] == 0x112fff1e && w[i + 1] >> 24 == 0xea) {
            return (function)(uintptr_t)(at + 4 * (i + 1) + 8 + ((int)(w[i + 1] << 8) >> 6));
        }
    }
    return 0;
}

// How a call ended: with a value, or with a fault and all that a handler is told of it.
struct end {
    unsigned faulted, value, address, code, status, registers[16];  // faulted: the signal
};
static struct end end;
static sigjmp_buf back;

static void on_fault(int sig, siginfo_t* info, void* context) {
    const struct sigcontext* c = (const struct sigcontext*)&((ucontext_t*)context)->uc_mcontext;
    end.faulted = (unsigned)sig;
    end.address = (unsigned)(uintptr_t)info->si_addr;
    end.code = info->si_code;
    end.status = c->error_code;
    memcpy(end.registers, &c->arm_r0, sizeof end.registers);
    // r12 belongs to whoever leads to a function, the linker's table for one, and holds nothing at its start.
    end.registers[12] = 0;
    siglongjmp(back, 1);
}

// Calls f with the registers that no argument is in always the same.
__attribute__((naked, noinline, target("arm"))) static unsigned call(function f, unsigned a, unsigned b, unsigned c) {
    __asm__(".arm\n push {r3-r11, lr}\n mov r12, r0\n mov r0, r1\n mov r1, r2\n mov r2, r3\n"
            "mov r3, #3\n mov r4, #4\n mov r5, #5\n mov r6, #6\n mov r7, #7\n mov r8, #8\n mov r9, #9\n mov r10, #10\n mov r11, #11\n"
            "blx r12\n pop {r3-r11, pc}\n");
}

static struct end ending(function f, unsigned a, unsigned b, unsigned c) {
    memset(&end, 0, sizeof end);
    if (!sigsetjmp(back, 1)) end.value = call(f, a, b, c);
    return end;
}

static unsigned seed = 1;
static unsigned below(unsigned n) {
    seed = seed * 1103515245 + 12345;
    return (seed >> 8) % n;
}

// The room, and the memory before and behind it that cannot be reached, are of 16 KB each and start at a multiple of it: with
// --fastmem only whole pages of the host's can be closed, and those may be that large.
enum { kPage = 4096, kSize = 4 * kPage };
static unsigned char *room, before[kSize], after[kSize];

// Memory with few different bytes and zeros far apart or close: strings of all lengths that are alike for a while.
static void fill(void) {
    const unsigned zeros = 1u << below(14), others = 1 + below(3);
    for (unsigned i = 0; i < kSize; i++) before[i] = below(zeros + 1) == 0 ? 0 : (unsigned char)(below(400) ? 0x41 : 0xc0 + below(others));
    // Sometimes the second half is the first again, so that two long strings are the same to the end.
    if (below(2)) memmove(before + kSize / 2, before, kSize / 2);
}

// A place in the room: anywhere, near the end of a page, near the end of all, or outside.
static unsigned place(void) {
    const unsigned start = (unsigned)(uintptr_t)room;
    switch (below(8)) {
    case 0: return start + kPage * (1 + below(3)) - below(40);
    case 1: return start + kSize - below(300);
    case 2: return start + kSize - 20 + below(60);
    case 3: return start + (below(2) ? kSize / 2 : 0) + below(8);
    case 4: return below(20) ? start - below(40) : below(64);
    default: return start + below(kSize);
    }
}

static unsigned length(void) {
    switch (below(5)) {
    case 0: return below(20);
    case 1: return below(80);
    case 2: return below(6000);
    case 3: return below(50) ? below(600) : 0xffffffffu - below(5);
    default: return below(300);
    }
}

// `behind` names what lies after the room.
static void both_ways(int which, int rounds, const char* behind) {
    const function linked = functions[which].linked, its_own = own(linked);
    char text[120];
    snprintf(text, sizeof text, "%s goes to the host", functions[which].name);
    CHECK(text, its_own != 0);
    if (!its_own) return;
    int wrong = 0, faults = 0;
    for (int i = 0; i < rounds && wrong < 3; i++) {
        if (i % 16 == 0) fill();
        const unsigned a = place(), n = length();
        unsigned b = place();
        if (which == kMemset || which == kMemchr || which == kStrchr) b = below(3) ? 0xc0 + below(3) + (below(4) ? 0 : 0x100) : below(2) * 0x41;
        memcpy(room, before, kSize);
        const struct end mine = ending(linked, a, b, n);
        memcpy(after, room, kSize);
        memcpy(room, before, kSize);
        const struct end want = ending(its_own, a, b, n);
        faults += want.faulted != 0;
        if (memcmp(&mine, &want, sizeof mine) == 0 && memcmp(after, room, kSize) == 0) continue;
        wrong++;
        printf("     %s(%#x, %#x, %#x), memory from %#x: %s %#x, want %s %#x%s\n", functions[which].name, a, b, n,
               (unsigned)(uintptr_t)room, mine.faulted ? "fault at" : "gives", mine.faulted ? mine.address : mine.value,
               want.faulted ? "fault at" : "gives", want.faulted ? want.address : want.value,
               memcmp(after, room, kSize) ? ", other memory" : "");
        for (int r = 0; r < 16; r++) {
            if (mine.registers[r] != want.registers[r]) printf("     r%d %#x, want %#x\n", r, mine.registers[r], want.registers[r]);
        }
    }
    snprintf(text, sizeof text, "%s before %s ends as its own code does, with a fault or without", functions[which].name, behind);
    CHECK(text, wrong == 0 && faults > rounds / 100 && faults < rounds);
}

// More than the host does at a time.
static void much(void) {
    enum { kMuch = 9 << 20 };
    unsigned char* p = mmap(NULL, 2 * kMuch, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    memset(p, 7, kMuch);
    int good = p[0] == 7 && p[kMuch - 1] == 7 && p[kMuch] == 0;
    for (int i = 0; i < kMuch; i += 1000) p[i] = (unsigned char)(i / 1000);
    memcpy(p + kMuch, p, kMuch);
    good = good && memcmp(p, p + kMuch, kMuch) == 0;
    memmove(p + 1, p, 2 * kMuch - 1);
    for (int i = 0; i < kMuch; i += 1000) good = good && p[i + 1] == (unsigned char)(i / 1000) && p[kMuch + i + 1] == (unsigned char)(i / 1000);
    CHECK("nine megabytes at once", good);
    munmap(p, 2 * kMuch);
}

// Code that memcpy writes over code which has run.
static void over_code(void) {
    unsigned code[32];
    for (int i = 0; i < 32; i++) code[i] = 0xe1a00000;  // mov r0, r0
    code[31] = 0xe12fff1e;                              // bx lr
    unsigned* p = mmap(NULL, kPage, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    int good = 1;
    for (unsigned value = 1; value < 5; value++) {
        code[30] = 0xe3a00000 | value;  // mov r0, #value
        memcpy(p, code, sizeof code);
        __builtin___clear_cache((char*)p, (char*)p + sizeof code);
        good = good && ((unsigned (*)(void))(void*)p)() == value;
    }
    CHECK("code written by memcpy runs", good);
}

int main(int argc, char** argv) {
    setvbuf(stdout, NULL, _IONBF, 0);
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_sigaction = on_fault;
    sa.sa_flags = SA_SIGINFO;
    sigaction(SIGSEGV, &sa, NULL);
    sigaction(SIGBUS, &sa, NULL);
    unsigned char* pages = mmap(NULL, 4 * kSize, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    room = (unsigned char*)(((uintptr_t)pages + 2 * kSize - 1) & ~(uintptr_t)(kSize - 1));
    mprotect(room, kSize, PROT_READ | PROT_WRITE);
    // A number on the command line asks for that many calls of each function.
    int rounds = argc > 1 ? 0 : 1500;
    for (const char* c = argc > 1 ? argv[1] : ""; *c; c++) rounds = rounds * 10 + *c - '0';

    void* libc = dlopen("libc.so", RTLD_NOW);
    int same = libc != NULL;
    for (int i = 0; i < kFunctions; i++) {
        Dl_info info;
        same = same && dlsym(libc, functions[i].name) == (void*)functions[i].linked && dlsym(RTLD_DEFAULT, functions[i].name) == (void*)functions[i].linked;
        same = same && dladdr((void*)functions[i].linked, &info) && info.dli_sname && !strcmp(info.dli_sname, functions[i].name);
    }
    CHECK("found by name, they are those that are linked", same);
    for (int i = 0; i < kFunctions; i++) both_ways(i, rounds, "closed memory");
    // The room again, of a file now that went on behind it when it was mapped.
    char name[] = "strings-XXXXXX";
    const int fd = mkstemp(name);
    unlink(name);
    ftruncate(fd, 2 * kSize);
    const int mapped = mmap(room, 2 * kSize, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_FIXED, fd, 0) == room;
    ftruncate(fd, kSize);
    CHECK("a file in the place of the room", mapped);
    for (int i = 0; mapped && i < kFunctions; i++) both_ways(i, rounds, "what a file has lost");
    close(fd);
    much();
    over_code();
    printf(failures ? "SOME CHECKS FAILED\n" : "ALL CHECKS PASSED\n");
    return failures ? 1 : 7;
}
