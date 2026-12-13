// More code than the runtime keeps translated at once. When its cache is full it starts over, also in the middle of
// calls: the functions that are waiting for a call to return have to go on as if nothing had been. Run with a small cache
// (--code-cache), as games fill the ordinary one only after hours.
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>

static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

// Functions written here, each with constants of its own: 62 times "add r0, r1, r0, ror #k", then "bx lr".
enum { kFunctions = 12000, kSteps = 62, kWords = kSteps + 2, kEach = 400 };
static uint32_t (*code)[kWords];

static unsigned turn(unsigned function, unsigned step) { return (function * 7 + step * 5 + function / 31) % 31 + 1; }

static void write_code(void) {
    code = mmap(NULL, sizeof *code * kFunctions, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    for (unsigned i = 0; i < kFunctions; i++) {
        for (unsigned s = 0; s < kSteps; s++) code[i][s] = 0xe0810060u | turn(i, s) << 7;
        code[i][kSteps] = 0xe12fff1eu;
        code[i][kSteps + 1] = 0;
    }
    __builtin___clear_cache((char*)code, (char*)(code + kFunctions));
}

// What number i gives, without its code.
static uint32_t expected(unsigned i, uint32_t x, uint32_t y) {
    for (unsigned s = 0; s < kSteps; s++) x = y + (x >> turn(i, s) | x << (32 - turn(i, s)));
    return x;
}

static unsigned next_one;
static int wrong;

// The next few hundred functions, each once.
static uint32_t some_more(uint32_t x) {
    for (int n = 0; n < kEach; n++) {
        const unsigned i = next_one++ % kFunctions;
        const uint32_t got = ((uint32_t (*)(uint32_t, uint32_t))code[i])(x, i);
        if (got != expected(i, x, i)) wrong++;
        x = got;
    }
    return x;
}

// Calls that go deep and do that at the bottom, so that each return is to code which may be gone. Each function has work of
// its own around the call, which comes out wrong if the return goes anywhere else.
#define DEEP(n, next) __attribute__((noinline)) static uint32_t deep##n(uint32_t x) { uint32_t kept = x * (n * 2u + 3); kept ^= next(x + n); return kept + n; }
DEEP(0, some_more) DEEP(1, deep0) DEEP(2, deep1) DEEP(3, deep2) DEEP(4, deep3) DEEP(5, deep4) DEEP(6, deep5) DEEP(7, deep6)

// What deep7 gives for x when some_more gives `bottom`.
static uint32_t way_back(uint32_t x, uint32_t bottom) {
    uint32_t at[8];
    for (int n = 7; n >= 0; x += (uint32_t)n, n--) at[n] = x;
    for (uint32_t n = 0; n < 8; n++) bottom = (at[n] * (n * 2u + 3) ^ bottom) + n;
    return bottom;
}

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);
    write_code();
    int back = 0, rounds = 0;
    uint32_t x = 1;
    // Twice round, so that functions dropped with the cache are translated again.
    while (next_one < 2 * kFunctions) {
        const unsigned from = next_one;
        const uint32_t got = deep7(x);
        // The same again without the calls of calls.
        uint32_t bottom = x + 28;
        for (unsigned i = from; i < from + kEach; i++) bottom = expected(i % kFunctions, bottom, i % kFunctions);
        rounds++;
        back += got == way_back(x, bottom);
        x = got;
    }
    printf("     %u functions in %d rounds of calls, %d wrong\n", next_one, rounds, wrong);
    CHECK("every function gives what its code says", wrong == 0);
    CHECK("and every call returned to where it was made", back == rounds);
    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 0;
}
