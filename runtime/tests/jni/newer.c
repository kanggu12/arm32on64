// The 32-bit side of the check for what libandroid gained after Android 6: shared memory, the choreographer, a window's
// Surface, and tracing. Compiled for Android 11, the last version with 32-bit apps' functions here.
#include <android/choreographer.h>
#include <android/configuration.h>
#include <android/looper.h>
#include <android/native_window_jni.h>
#include <android/sharedmem.h>
#include <android/trace.h>
#include <jni.h>
#include <pthread.h>
#include <stdint.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/system_properties.h>
#include <stdlib.h>
#include <unistd.h>

// What the frame callbacks saw. Each asks for the next until there were enough.
struct frames {
    AChoreographer* choreographer;
    int wide, narrow;
    int64_t first, last;
    int backwards;
    int64_t period;
};
static void on_frame64(int64_t time, void* data) {
    struct frames* f = data;
    // Two callbacks of one frame get the same time.
    if (time < f->last) f->backwards = 1;
    if (!f->first) f->first = time;
    f->last = time;
    if (++f->wide < 5) AChoreographer_postFrameCallback64(f->choreographer, on_frame64, data);
}
static void on_frame(long time, void* data) {
    (void)time;  // the low 32 bits of it: no time to speak of
    struct frames* f = data;
    f->narrow++;
}
static void on_rate(int64_t period, void* data) { ((struct frames*)data)->period = period; }

// A thread of its own with a looper: the choreographer is each thread's.
static void* choreographer_thread(void* arg) {
    struct frames* f = arg;
    ALooper_prepare(0);
    f->choreographer = AChoreographer_getInstance();
    if (!f->choreographer) return NULL;
    AChoreographer_registerRefreshRateCallback(f->choreographer, on_rate, f);
    AChoreographer_postFrameCallback64(f->choreographer, on_frame64, f);
    AChoreographer_postFrameCallbackDelayed64(f->choreographer, on_frame64, f, 20);
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    AChoreographer_postFrameCallback(f->choreographer, on_frame, f);
    AChoreographer_postFrameCallbackDelayed(f->choreographer, on_frame, f, 30);
#pragma clang diagnostic pop
    for (int i = 0; i < 300 && (f->wide < 5 || f->narrow < 2 || !f->period); i++) ALooper_pollOnce(20, NULL, NULL, NULL);
    AChoreographer_unregisterRefreshRateCallback(f->choreographer, on_rate, f);
    return NULL;
}

// Bits: 1 shared memory of a size, seen through two mappings, 2 no longer writable once that is taken away, 4 frame
// callbacks in order, each for one frame, 8 the older kind too, 16 the display's refresh rate (or an Android without it),
// 32 a window's Surface leads back to the window, 64 the trace functions.
jint android_newer(JNIEnv* e, jclass c, jobject surface) {
    (void)c;
    int ok = 0;
    char version[PROP_VALUE_MAX] = "";
    __system_property_get("ro.build.version.sdk", version);
    const int sdk = atoi(version);

    int fd = ASharedMemory_create("arm32 test", 10000);
    // Whole pages may be what is told.
    size_t size = fd >= 0 ? ASharedMemory_getSize(fd) : 0;
    char* a = mmap(NULL, 10000, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    char* b = mmap(NULL, 10000, PROT_READ, MAP_SHARED, fd, 0);
    if (fd >= 0 && size >= 10000 && size <= 12288 && a != MAP_FAILED && b != MAP_FAILED) {
        strcpy(a + 9000, "shared");
        if (!strcmp(b + 9000, "shared")) ok |= 1;
        munmap(a, 10000);
        munmap(b, 10000);
        a = MAP_FAILED;
        if (ASharedMemory_setProt(fd, PROT_READ) == 0) a = mmap(NULL, 10000, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
        b = mmap(NULL, 10000, PROT_READ, MAP_SHARED, fd, 0);
        if (a == MAP_FAILED && b != MAP_FAILED && !strcmp(b + 9000, "shared")) ok |= 2;
    }
    close(fd);

    struct frames f;
    memset(&f, 0, sizeof f);
    pthread_t t;
    pthread_create(&t, NULL, choreographer_thread, &f);
    pthread_join(t, NULL);
    // Five callbacks, or six as two of them wait at a time, in four frames or more: three times 4 ms at least (240 Hz).
    if (f.wide >= 5 && f.wide <= 6 && !f.backwards && f.last - f.first >= 3 * 4000000LL && f.last - f.first < 5000000000LL) ok |= 4;
    if (f.narrow == 2) ok |= 8;
    if (sdk < 30 || (f.period > 2000000 && f.period < 100000000)) ok |= 16;

    ANativeWindow* w = ANativeWindow_fromSurface(e, surface);
    jobject s = w ? ANativeWindow_toSurface(e, w) : NULL;
    ANativeWindow* again = s ? ANativeWindow_fromSurface(e, s) : NULL;
    if (again && ANativeWindow_getWidth(again) == ANativeWindow_getWidth(w)) ok |= 32;
    if (again) ANativeWindow_release(again);
    if (w) ANativeWindow_release(w);

    ATrace_beginAsyncSection("arm32 test", 7);
    ATrace_setCounter("arm32 counter", 5000000000LL);
    ATrace_endAsyncSection("arm32 test", 7);
    ok |= 64;
    return ok;
}
