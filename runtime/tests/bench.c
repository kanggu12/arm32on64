// Speed of translated code against native: integer work (sieve), float work (matrix multiply),
// memory bandwidth (memcpy), atomic increments (LDREX/STREX, as in locks and reference counts)
// and clock_gettime (a system call in the guest, which has no vDSO). Then what translation makes
// dear and loops like those do not show: calls through pointers, the C library's string functions
// on little and on much, code that a new thread runs for the first time, and calls of the runtime's
// own functions, as every call of OpenGL or JNI is one. Build it for the guest and for the host and
// compare.
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#if defined(__ARM_NEON) || defined(__ARM_NEON__)
#include <arm_neon.h>
#else
// An x86-64 host's native build: the same 4-wide float operations as the compiler's vectors, which SSE runs, so that the
// NEON line compares like with like.
typedef float float32x4_t __attribute__((vector_size(16)));
static inline float32x4_t vdupq_n_f32(float x) { return (float32x4_t){x, x, x, x}; }
static inline float32x4_t vld1q_f32(const float* p) { float32x4_t r; memcpy(&r, p, 16); return r; }
static inline void vst1q_f32(float* p, float32x4_t v) { memcpy(p, &v, 16); }
static inline float32x4_t vmlaq_f32(float32x4_t a, float32x4_t b, float32x4_t c) { return a + b * c; }
static inline float32x4_t vmulq_n_f32(float32x4_t a, float b) { return a * b; }
#endif

static double now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec + t.tv_nsec / 1e9;
}

// Four threads increment one counter; each keeps its slowest single increment, where a stall
// (a thread preempted while holding a lock all threads need) shows.
static volatile int shared_counter;
static void* hammer(void* arg) {
    double* worst = arg;
    for (int i = 0; i < 1000000; i++) {
        double a = now();
        __atomic_fetch_add(&shared_counter, 1, __ATOMIC_SEQ_CST);
        double d = now() - a;
        if (d > *worst) *worst = d;
    }
    return NULL;
}

// Eight functions called through a table, as virtual functions and callbacks are.
typedef int (*step)(int);
#define STEP(n) __attribute__((noinline)) static int step##n(int x) { __asm__ volatile(""); return x + n; }
STEP(1) STEP(2) STEP(3) STEP(4) STEP(5) STEP(6) STEP(7) STEP(8)
static step volatile steps[8] = {step1, step2, step3, step4, step5, step6, step7, step8};

static double calls(int* sum) {
    const int n = 4000000;
    const double start = now();
    // The order changes every eight calls, so that a processor does not learn it by heart.
    for (int i = 0; i < n; i++) *sum = steps[(i ^ i >> 3) & 7](*sum);
    return (now() - start) / n * 1e9;
}

// Functions of the runtime that do nothing (src/main.cpp), called as the stub libraries call theirs: one that runs inside
// the translated code's call, as most of OpenGL, and one for which the thread leaves the translated code first, as JNI.
#ifdef __arm__
#define HOST(name, high) \
    __attribute__((naked, noinline, target("arm"))) static int name(void) { \
        __asm__("push {r7, lr}\n movw r7, #0xfff0\n movt r7, #" high "\n svc #0\n pop {r7, pc}"); \
    }
HOST(host_inside, "0x10")
HOST(host_outside, "0x20")
#else
// Natively both are the call of a function.
__attribute__((noinline)) static int host_inside(void) { __asm__ volatile(""); return 0; }
__attribute__((noinline)) static int host_outside(void) { __asm__ volatile(""); return 0; }
#endif

static double host_calls(int (*fn)(void)) {
    int (*volatile call)(void) = fn;
    const int n = 1000000;
    const double start = now();
    for (int i = 0; i < n; i++) call();
    return (now() - start) / n * 1e9;
}

// The string functions, each by itself on so many bytes. Through pointers the compiler knows nothing of: the calls stay.
static const char* const string_names[] = {"memcpy", "memmove", "memset", "memchr", "memcmp", "strlen", "strcmp", "strncmp", "strcpy", "strchr"};
enum { kStringFunctions = sizeof string_names / sizeof *string_names };
static const int string_sizes[] = {1, 4, 16, 64, 256, 1024, 4096};
enum { kStringSizes = sizeof string_sizes / sizeof *string_sizes };
static void* (*volatile p_memcpy)(void*, const void*, size_t) = memcpy;
static void* (*volatile p_memmove)(void*, const void*, size_t) = memmove;
static void* (*volatile p_memset)(void*, int, size_t) = memset;
static void* (*volatile p_memchr)(const void*, int, size_t) = (void* (*)(const void*, int, size_t))memchr;
static int (*volatile p_memcmp)(const void*, const void*, size_t) = memcmp;
static size_t (*volatile p_strlen)(const char*) = strlen;
static int (*volatile p_strcmp)(const char*, const char*) = strcmp;
static int (*volatile p_strncmp)(const char*, const char*, size_t) = strncmp;
static char* (*volatile p_strcpy)(char*, const char*) = strcpy;
static char* (*volatile p_strchr)(const char*, int) = (char* (*)(const char*, int))strchr;
static char one[8192] __attribute__((aligned(16))), two[8192] __attribute__((aligned(16)));

// Nanoseconds a call of function `which` takes on `size` bytes, all of which it has to look at.
static double string_call(int which, int size) {
    memset(one, 'a', sizeof one);
    memset(two, 'a', sizeof two);
    one[size] = two[size] = 0;
    const int n = size > 256 ? 2000 : 20000;
    uintptr_t seen = 0;
    const double start = now();
#define REPEAT(call) for (int i = 0; i < n; i++) seen += (uintptr_t)(call); break
    switch (which) {
        case 0: REPEAT(p_memcpy(two, one, (size_t)size));
        // Up by two words, as an element put in at the front of a vector moves the others.
        case 1: REPEAT(p_memmove(one + 8, one, (size_t)size));
        case 2: REPEAT(p_memset(two, 1, (size_t)size));
        case 3: REPEAT(p_memchr(one, 'b', (size_t)size));
        case 4: REPEAT(p_memcmp(one, two, (size_t)size));
        case 5: REPEAT(p_strlen(one));
        case 6: REPEAT(p_strcmp(one, two));
        case 7: REPEAT(p_strncmp(one, two, sizeof one));
        case 8: REPEAT(p_strcpy(two, one));
        default: REPEAT(p_strchr(one, 'b'));
    }
#undef REPEAT
    const double took = (now() - start) / n * 1e9;
    __asm__ volatile("" : : "r"(seen));
    return took;
}

// What a thread may do first: numbers into text and back, a sort, memory.
static int by_value(const void* a, const void* b) { return *(const int*)a - *(const int*)b; }
static void* errands(void* arg) {
    char text[200];
    for (int i = 0; i < 3; i++) {
        snprintf(text, sizeof text, "%d %f %s %g", i, i * 0.5, "x", i * 3.3);
        double back = strtod(text, NULL);
        int values[50];
        for (int k = 0; k < 50; k++) values[k] = k * 7919 % 50;
        qsort(values, 50, sizeof *values, by_value);
        free(malloc(1000 + i));
        __asm__ volatile("" : : "r"(text), "r"(values), "r"(&back) : "memory");
    }
    return arg;
}

// Twelve threads at once, more than the runtime keeps from before: from the first one's start to the last one's end.
static double new_threads(void) {
    pthread_t t[12];
    const double start = now();
    for (int i = 0; i < 12; i++) pthread_create(&t[i], NULL, errands, NULL);
    for (int i = 0; i < 12; i++) pthread_join(t[i], NULL);
    return (now() - start) * 1e3;
}

static void more(void) {
    int sum = 0;
    const double through_pointers = calls(&sum);
    printf("call   %.2f ns per call through a pointer (%d)\n", through_pointers, sum);
    printf("host   %.1f ns per call of a runtime function\n", host_calls(host_inside));
    printf("leave  %.1f ns per call of one outside the translated code\n", host_calls(host_outside));
    printf("first  %.2f ms for 12 new threads with the same small work\n", new_threads());
    // Means over the functions, of sixteen bytes and of four kilobytes, and a line for each.
    double took[kStringFunctions][kStringSizes], little = 0, much = 0;
    for (int f = 0; f < kStringFunctions; f++) {
        for (int s = 0; s < kStringSizes; s++) took[f][s] = string_call(f, string_sizes[s]);
        little += took[f][2] / kStringFunctions;
        much += took[f][kStringSizes - 1] / kStringFunctions;
    }
    printf("short  %.1f ns per string function on 16 bytes\nlong   %.1f ns on 4096\n", little, much);
    printf("bytes ");
    for (int s = 0; s < kStringSizes; s++) printf(" %d", string_sizes[s]);
    for (int f = 0; f < kStringFunctions; f++) {
        printf("\n%s", string_names[f]);
        for (int s = 0; s < kStringSizes; s++) printf(" %.1f", took[f][s]);
    }
    printf("\n");
}

int main(void) {
    double t0 = now();
    int n = 20000000, count = 0;
    char* sieve = calloc(n, 1);
    for (int i = 2; i < n; i++) {
        if (sieve[i]) continue;
        count++;
        for (long long j = (long long)i * i; j < n; j += i) sieve[j] = 1;
    }
    double t1 = now();
    int N = 300;
    float *a = malloc(N * N * 4), *b = malloc(N * N * 4), *r = malloc(N * N * 4);
    for (int i = 0; i < N * N; i++) { a[i] = (i % 7) * 0.5f; b[i] = (i % 5) * 0.25f; }
    for (int i = 0; i < N; i++)
        for (int j = 0; j < N; j++) {
            float acc = 0;
            for (int k = 0; k < N; k++) acc += a[i * N + k] * b[k * N + j];
            r[i * N + j] = acc;
        }
    double t2 = now();
    size_t size = 64 << 20;
    char *x = malloc(size), *y = malloc(size);
    memset(x, 1, size);
    for (int i = 0; i < 10; i++) {
        memcpy(y, x, size);
        // The copy is read, as far as the compiler knows: without this it sees that only one byte of it is ever used and
        // copies nothing (clang for the guest did).
        __asm__ volatile("" : : "r"(y), "r"(x) : "memory");
    }
    double t3 = now();
    static volatile int counter;
    int m = 5000000;
    for (int i = 0; i < m; i++) __atomic_fetch_add(&counter, 1, __ATOMIC_SEQ_CST);
    double t4 = now();
    int c = 200000;
    for (int i = 0; i < c; i++) now();
    double t5 = now();
    // NEON float multiply-adds over an array, as audio mixing and vector maths do.
    int len = 4096, reps = 20000;
    float *v = malloc(len * 4), *w = malloc(len * 4);
    for (int i = 0; i < len; i++) { v[i] = i * 0.001f; w[i] = 1.0001f; }
    float32x4_t acc = vdupq_n_f32(0);
    for (int rep = 0; rep < reps; rep++) {
        for (int i = 0; i < len; i += 4) {
            float32x4_t a4 = vld1q_f32(v + i);
            acc = vmlaq_f32(acc, a4, vld1q_f32(w + i));
            vst1q_f32(v + i, vmulq_n_f32(a4, 0.9999f));
        }
    }
    double t6 = now();
    pthread_t th[4];
    double worst[4] = {0, 0, 0, 0};
    for (int i = 0; i < 4; i++) pthread_create(&th[i], NULL, hammer, &worst[i]);
    for (int i = 0; i < 4; i++) pthread_join(th[i], NULL);
    double t7 = now(), longest = 0;
    for (int i = 0; i < 4; i++) if (worst[i] > longest) longest = worst[i];
    float lanes[4];
    vst1q_f32(lanes, acc);
    double sum = lanes[0] + lanes[1] + lanes[2] + lanes[3];
    for (int i = 0; i < N * N; i++) sum += r[i];
    printf("sieve  %.3f s (%d primes)\nmatmul %.3f s (sum %.1f)\nmemcpy %.3f s (%d)\n", t1 - t0, count, t2 - t1, sum, t3 - t2, y[size - 1]);
    printf("atomic %.1f ns per increment\nclock  %.0f ns per clock_gettime\n", (t4 - t3) / m * 1e9, (t5 - t4) / c * 1e9);
    printf("shared %.3f s for 4 x 1M increments (%d), longest single increment %.2f ms\n", t7 - t6, shared_counter, longest * 1e3);
    printf("neon   %.3f s (%.1f ns per 4-wide multiply-add and multiply)\n", t6 - t5, (t6 - t5) / ((double)reps * len / 4) * 1e9);
    // After the lines above, which keep what they measure and so can be compared with older runs.
    more();
    return 0;
}
