// The host signal that interrupts a guest thread lands safely wherever that thread is. For each signal sent to a guest
// thread that runs, the runtime sends its host thread a signal of its own, which can arrive in any instruction of the
// runtime, of Dynarmic or of the host's C library. One thread reads four bytes across the end of a page of a file mapping,
// again and again, while the main thread signals it as fast as it can. Without the speed-ups each such read is a call into
// the runtime, which reads files through setjmp (a page of a file can be gone), and the setjmp of older x86-64 Android
// versions (Android 11, not 15) scrambles the stack pointer itself for a few instructions: a signal whose frame goes on
// that stack ends the process.
// With the speed-ups the reads stay in translated code, and the test checks the signals all the same.
#include <fcntl.h>
#include <pthread.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <time.h>
#include <unistd.h>

enum { kPage = 4096, kFloodMs = 3000 };

// A file of two pages, made in the current folder, as the other tests make theirs.
static const char kFile[] = "landing.data";
static const uint8_t* map;
static atomic_int handled, stop;
static atomic_uint reads, wrong;

static void on_signal(int sig) {
    (void)sig;
    atomic_fetch_add(&handled, 1);
}

// Reads the four bytes at the end of the first page and the start of the second, which the file holds as 1 2 3 4.
static void* reader(void* arg) {
    (void)arg;
    const uint8_t* at = map + kPage - 2;
    while (!atomic_load(&stop)) {
        uint32_t v;
        // One load instruction, unaligned, across the page end: not split by the compiler into loads of its own.
        __asm__ volatile("ldr %0, [%1]" : "=r"(v) : "r"(at) : "memory");
        if (v != 0x04030201u) atomic_fetch_add(&wrong, 1);
        atomic_fetch_add(&reads, 1);
    }
    return NULL;
}

static long ms_since(const struct timespec* t) {
    struct timespec now;
    clock_gettime(CLOCK_MONOTONIC, &now);
    return (now.tv_sec - t->tv_sec) * 1000 + (now.tv_nsec - t->tv_nsec) / 1000000;
}

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);  // show what was done even if the process ends
    // The file: zeros, with 1 2 3 4 across the page end.
    static uint8_t bytes[2 * kPage];
    bytes[kPage - 2] = 1;
    bytes[kPage - 1] = 2;
    bytes[kPage] = 3;
    bytes[kPage + 1] = 4;
    int fd = open(kFile, O_RDWR | O_CREAT | O_TRUNC, 0600);
    if (fd < 0 || write(fd, bytes, sizeof bytes) != (ssize_t)sizeof bytes) {
        printf("FAIL could not write %s\n", kFile);
        printf("SOME CHECKS FAILED\n");
        return 1;
    }
    map = mmap(NULL, sizeof bytes, PROT_READ, MAP_PRIVATE, fd, 0);
    close(fd);
    // The mapping keeps the file's pages: the name can go now, so that nothing is left behind.
    unlink(kFile);
    if (map == MAP_FAILED) {
        printf("FAIL could not map the file\n");
        printf("SOME CHECKS FAILED\n");
        return 1;
    }
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = on_signal;
    sigemptyset(&sa.sa_mask);
    sigaction(SIGUSR1, &sa, NULL);
    pthread_t t;
    pthread_create(&t, NULL, reader, NULL);
    // Signals as fast as they go, for three seconds.
    int sent = 0;
    struct timespec began;
    clock_gettime(CLOCK_MONOTONIC, &began);
    while (ms_since(&began) < kFloodMs) {
        pthread_kill(t, SIGUSR1);
        sent++;
    }
    atomic_store(&stop, 1);
    // The reader never blocks, so it sees stop at its next read.
    pthread_join(t, NULL);
    int failures = 0;
    if (atomic_load(&wrong)) {
        printf("FAIL %u of %u reads across the page end found other bytes\n", atomic_load(&wrong), atomic_load(&reads));
        failures++;
    }
    // Standard signals do not queue, so fewer are handled than sent, but a flood that the thread takes none of is wrong.
    if (!atomic_load(&handled) || !atomic_load(&reads)) {
        printf("FAIL %d signals handled and %u reads made\n", atomic_load(&handled), atomic_load(&reads));
        failures++;
    }
    if (!failures) printf("ok   %u reads across a page end with %d signals sent to the reader (%d handled)\n", atomic_load(&reads), sent, atomic_load(&handled));
    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 7;
}
