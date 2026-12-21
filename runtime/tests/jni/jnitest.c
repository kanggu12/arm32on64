// The 32-bit side of Arm32JniTest: native methods registered from JNI_OnLoad, and a few the
// VM finds by name.
#include <dlfcn.h>
#include <fcntl.h>
#include <jni.h>
#include <malloc.h>
#include <math.h>
#include <pthread.h>
#include <semaphore.h>
#include <setjmp.h>
#include <signal.h>
#include <stdarg.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include "trap.h"

jint media_gl(JNIEnv* e, jclass c);
jint media_audio(JNIEnv* e, jclass c, jint want);
jstring media_calls(JNIEnv* e, jclass c);
jstring media_players(JNIEnv* e, jclass c, jstring where);
jint media_hud(JNIEnv* e, jclass c);
jstring picture_run(JNIEnv* e, jclass c, jobject surface, jint es, jint samples, jintArray colours);
jint media_gles1(JNIEnv* e, jclass c);
jstring textures_run(JNIEnv* e, jclass c, jobject surface, jint es);
jint pixels_bitmap(JNIEnv* e, jclass c, jobject bitmap);
jint pixels_window(JNIEnv* e, jclass c, jobject surface);
jint android_rest(JNIEnv* e, jclass c, jobject assets);
jint android_newer(JNIEnv* e, jclass c, jobject surface);
jint android_loopers(JNIEnv* e, jclass c);
jint aaudio_play(JNIEnv* e, jclass c, jint want, jboolean record);
jint aaudio_write(JNIEnv* e, jclass c);
jstring codecs_run(JNIEnv* e, jclass c, jstring folder, jint api);
jstring codec_churn(JNIEnv* e, jclass c, jstring folder, jint cycles, jint api);

static JavaVM* vm;
static jclass test_class;

static jint add(JNIEnv* e, jclass c, jint a, jint b) {
    (void)e, (void)c;
    return a + b;
}

static jlong mix(JNIEnv* e, jclass c, jint a, jlong b, jint cc, jdouble d, jfloat f, jlong g, jbyte h, jshort i, jchar j, jboolean k) {
    (void)e, (void)c;
    return (jlong)a + b + cc + (jlong)d + (jlong)f + g + h + i + j + (k ? 1 : 0);
}

static jdouble average(JNIEnv* e, jclass c, jdoubleArray values) {
    (void)c;
    jsize n = (*e)->GetArrayLength(e, values);
    jdouble* v = (*e)->GetDoubleArrayElements(e, values, NULL);
    double s = 0;
    for (int i = 0; i < n; i++) s += v[i];
    (*e)->ReleaseDoubleArrayElements(e, values, v, JNI_ABORT);
    return n ? s / n : 0;
}

static jstring greet(JNIEnv* e, jclass c, jstring name) {
    (void)c;
    const char* s = (*e)->GetStringUTFChars(e, name, NULL);
    char buf[128];
    snprintf(buf, sizeof buf, "hello %s from arm32", s);
    (*e)->ReleaseStringUTFChars(e, name, s);
    return (*e)->NewStringUTF(e, buf);
}

static jint instance_sum(JNIEnv* e, jobject self, jint extra) {
    jclass cls = (*e)->GetObjectClass(e, self);
    jfieldID base = (*e)->GetFieldID(e, cls, "base", "I");
    jmethodID twice = (*e)->GetMethodID(e, cls, "twice", "(I)I");
    jint b = (*e)->GetIntField(e, self, base);
    (*e)->SetIntField(e, self, base, b + 1);
    return (*e)->CallIntMethod(e, self, twice, b + extra);
}

static jlong call_va(JNIEnv* e, jclass c, jmethodID m, ...) {
    va_list ap;
    va_start(ap, m);
    jlong r = (*e)->CallStaticLongMethodV(e, c, m, ap);
    va_end(ap);
    return r;
}

static jint callbacks(JNIEnv* e, jclass c) {
    int ok = 0;
    jmethodID mixm = (*e)->GetStaticMethodID(e, c, "staticMix", "(IJFDLjava/lang/String;)J");
    jstring s = (*e)->NewStringUTF(e, "abcd");
    jlong want = 7 + ((jlong)1 << 40) + 3 + 9 + 4;
    if ((*e)->CallStaticLongMethod(e, c, mixm, 7, (jlong)1 << 40, 3.5f, 9.75, s) == want) ok++;
    jvalue v[5];
    v[0].i = 7;
    v[1].j = (jlong)1 << 40;
    v[2].f = 3.5f;
    v[3].d = 9.75;
    v[4].l = s;
    if ((*e)->CallStaticLongMethodA(e, c, mixm, v) == want) ok++;
    if (call_va(e, c, mixm, 7, (jlong)1 << 40, 3.5f, 9.75, s) == want) ok++;
    jmethodID concat = (*e)->GetStaticMethodID(e, c, "concat", "(Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;");
    jstring r = (jstring)(*e)->CallStaticObjectMethod(e, c, concat, s, s);
    const char* rs = (*e)->GetStringUTFChars(e, r, NULL);
    if (strcmp(rs, "abcdabcd") == 0) ok++;
    (*e)->ReleaseStringUTFChars(e, r, rs);
    return ok;
}

static jintArray reverse(JNIEnv* e, jclass c, jintArray in) {
    (void)c;
    jsize n = (*e)->GetArrayLength(e, in);
    jint* buf = malloc((size_t)n * sizeof(jint));
    (*e)->GetIntArrayRegion(e, in, 0, n, buf);
    jintArray out = (*e)->NewIntArray(e, n);
    jint* o = (*e)->GetIntArrayElements(e, out, NULL);
    for (int i = 0; i < n; i++) o[i] = buf[n - 1 - i];
    (*e)->ReleaseIntArrayElements(e, out, o, 0);
    free(buf);
    return out;
}

static void fill(JNIEnv* e, jclass c, jobject buf, jbyte value) {
    (void)c;
    unsigned char* p = (*e)->GetDirectBufferAddress(e, buf);
    memset(p, value, (size_t)(*e)->GetDirectBufferCapacity(e, buf));
}

static unsigned char guest_bytes[16] = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16};

static jobject wrap(JNIEnv* e, jclass c) {
    (void)c;
    return (*e)->NewDirectByteBuffer(e, guest_bytes, sizeof guest_bytes);
}

static void raise_exception(JNIEnv* e, jclass c, jstring message) {
    (void)c;
    jclass ex = (*e)->FindClass(e, "java/lang/IllegalStateException");
    const char* m = (*e)->GetStringUTFChars(e, message, NULL);
    (*e)->ThrowNew(e, ex, m);
    (*e)->ReleaseStringUTFChars(e, message, m);
}

static jobject echo(JNIEnv* e, jclass c, jobject o) {
    (void)c;
    jobject g = (*e)->NewGlobalRef(e, o);
    jobject l = (*e)->NewLocalRef(e, g);
    (*e)->DeleteGlobalRef(e, g);
    return l;
}

static void* worker(void* arg) {
    (void)arg;
    JNIEnv* e;
    (*vm)->AttachCurrentThread(vm, &e, NULL);
    jmethodID bump = (*e)->GetStaticMethodID(e, test_class, "bump", "()V");
    for (int i = 0; i < 100; i++) (*e)->CallStaticVoidMethod(e, test_class, bump);
    (*vm)->DetachCurrentThread(vm);
    return NULL;
}

static jint threads(JNIEnv* e, jclass c, jint n) {
    (void)e, (void)c;
    pthread_t t[16];
    for (int i = 0; i < n && i < 16; i++) pthread_create(&t[i], NULL, worker, NULL);
    for (int i = 0; i < n && i < 16; i++) pthread_join(t[i], NULL);
    return n;
}

// Found by name: the short form, and two overloads in the long form.
JNIEXPORT jint JNICALL Java_Arm32JniTest_byName(JNIEnv* e, jclass c, jint v) {
    (void)e, (void)c;
    return v + 1;
}
JNIEXPORT jint JNICALL Java_Arm32JniTest_over__I(JNIEnv* e, jclass c, jint v) {
    (void)e, (void)c;
    return v * 2;
}
JNIEXPORT jint JNICALL Java_Arm32JniTest_over__Ljava_lang_String_2(JNIEnv* e, jclass c, jstring s) {
    (void)c;
    return (*e)->GetStringUTFLength(e, s);
}

static sigjmp_buf out_of_cut;
static volatile int bus_code;
static void on_bus(int sig, siginfo_t* info, void* context) {
    (void)sig, (void)context;
    bus_code = info->si_code;
    siglongjmp(out_of_cut, 1);
}
// Reads a page of a file in `folder` that has been cut short since it was mapped, three times, with a handler for SIGBUS in
// place: the VM has signal handlers of its own in the process. How many of the reads reached it.
JNIEXPORT jint JNICALL Java_Arm32JniTest_readCutFile(JNIEnv* e, jclass c, jstring folder) {
    (void)c;
    char name[256];
    const char* text = (*e)->GetStringUTFChars(e, folder, NULL);
    snprintf(name, sizeof name, "%s/cut", text);
    (*e)->ReleaseStringUTFChars(e, folder, text);
    const int fd = open(name, O_RDWR | O_CREAT | O_TRUNC, 0600);
    unlink(name);
    ftruncate(fd, 65536);
    volatile char* file = mmap(NULL, 65536, PROT_READ, MAP_PRIVATE, fd, 0);
    if (file == MAP_FAILED) return -1;
    ftruncate(fd, 0);
    struct sigaction sa, before;
    memset(&sa, 0, sizeof sa);
    sa.sa_sigaction = on_bus;
    sa.sa_flags = SA_SIGINFO;
    sigaction(SIGBUS, &sa, &before);
    volatile int reached = 0;
    for (volatile int i = 0; i < 3; i++) {
        bus_code = 0;
        if (!sigsetjmp(out_of_cut, 1)) (void)file[32768];
        reached += bus_code == BUS_ADRERR;
    }
    sigaction(SIGBUS, &before, NULL);
    munmap((void*)file, 65536);
    close(fd);
    return reached;
}

// Calls f of a plugin's class: of class A it takes an int, of B a long, a double and a string. Its ID comes from its name,
// or from the method as reflection has it. What it returned, and the ID.
JNIEXPORT jintArray JNICALL Java_Arm32JniTest_plugged(JNIEnv* e, jclass c, jclass plugin, jobject reflected, jboolean a) {
    (void)c;
    const jmethodID m = reflected ? (*e)->FromReflectedMethod(e, reflected)
                                  : (*e)->GetStaticMethodID(e, plugin, "f", a ? "(I)I" : "(JDLjava/lang/String;)I");
    jint r[2] = {-1, (jint)(intptr_t)m};
    if (m && a) r[0] = (*e)->CallStaticIntMethod(e, plugin, m, 7);
    if (m && !a) r[0] = (*e)->CallStaticIntMethod(e, plugin, m, (jlong)3 << 32 | 1, 4.0, (*e)->NewStringUTF(e, "hello"));
    const jintArray out = (*e)->NewIntArray(e, 2);
    (*e)->SetIntArrayRegion(e, out, 0, 2, r);
    return out;
}

// Qt's reader of a picture's table by its address, which the runtime does in the app's place: this one is never called.
JNIEXPORT jintArray JNICALL Java_Arm32JniTest_extractNativeChunkInfo20(JNIEnv* e, jclass c, jlong address) {
    (void)e, (void)c, (void)address;
    return NULL;
}

// Names that begin with '_', which JNI writes as "_1", one of them overloaded: "__1over__I" is a separator, "_1", "over",
// and then the arguments. An array's argument begins with "_3".
JNIEXPORT jint JNICALL Java_Arm32JniTestNewer__1plain(JNIEnv* e, jclass c, jint v) {
    (void)e, (void)c;
    return v + 3;
}
JNIEXPORT jint JNICALL Java_Arm32JniTestNewer__1over__I(JNIEnv* e, jclass c, jint v) {
    (void)e, (void)c;
    return v * 3;
}
JNIEXPORT jint JNICALL Java_Arm32JniTestNewer__1over___3I(JNIEnv* e, jclass c, jintArray a) {
    (void)c;
    return (*e)->GetArrayLength(e, a);
}
// Both names of one method: ART looks for the short one first.
JNIEXPORT jint JNICALL Java_Arm32JniTestNewer__1both(JNIEnv* e, jclass c, jint v) {
    (void)e, (void)c;
    return v + 5;
}
JNIEXPORT jint JNICALL Java_Arm32JniTestNewer__1both__I(JNIEnv* e, jclass c, jint v) {
    (void)e, (void)c;
    return v + 6;
}
// A thousand names more for the test's class, none of which it declares: a library for all of a program's versions has
// such.
#define OLD(n) \
    JNIEXPORT void JNICALL Java_Arm32JniTest_old##n(JNIEnv* e, jclass c) { (void)e, (void)c; }
#define OLD10(n) OLD(n##0) OLD(n##1) OLD(n##2) OLD(n##3) OLD(n##4) OLD(n##5) OLD(n##6) OLD(n##7) OLD(n##8) OLD(n##9)
#define OLD100(n) OLD10(n##0) OLD10(n##1) OLD10(n##2) OLD10(n##3) OLD10(n##4) OLD10(n##5) OLD10(n##6) OLD10(n##7) OLD10(n##8) OLD10(n##9)
OLD100(0) OLD100(1) OLD100(2) OLD100(3) OLD100(4) OLD100(5) OLD100(6) OLD100(7) OLD100(8) OLD100(9)

// Never called: its parameter's class is not there.
JNIEXPORT jint JNICALL Java_Arm32JniTestNewer_missing(JNIEnv* e, jclass c, jobject m) {
    (void)e, (void)c, (void)m;
    return 0;
}

// A signal for a thread that is in Java between native calls, the way the garbage collector
// stops the world: the handler acknowledges, waits in sigsuspend for the restart signal, and
// acknowledges again.
static sem_t ack;
static pthread_t prepared;
static volatile int handled_tid;

static void on_restart(int sig) { (void)sig; }

static void on_suspend(int sig) {
    (void)sig;
    handled_tid = gettid();
    sem_post(&ack);
    sigset_t m;
    sigfillset(&m);
    sigdelset(&m, SIGUSR1);
    sigsuspend(&m);
    sem_post(&ack);
}

static void prepare_signal(JNIEnv* e, jclass c) {
    (void)e, (void)c;
    sem_init(&ack, 0, 0);
    prepared = pthread_self();
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    // As the collector does: the restart signal stays blocked in the suspend handler until
    // sigsuspend lets it in, so it cannot be taken before the handler waits for it.
    sigemptyset(&sa.sa_mask);
    sigaddset(&sa.sa_mask, SIGUSR1);
    sa.sa_handler = on_suspend;
    sigaction(SIGUSR2, &sa, NULL);
    sigemptyset(&sa.sa_mask);
    sa.sa_handler = on_restart;
    sigaction(SIGUSR1, &sa, NULL);
}

static int wait_ack(void) {
    struct timespec ts;
    clock_gettime(CLOCK_REALTIME, &ts);
    ts.tv_sec += 5;
    return sem_timedwait(&ack, &ts);
}

// Run on another thread while the prepared one waits in Java: 1, or which step failed.
static jint signal_prepared(JNIEnv* e, jclass c, jint tid) {
    (void)e, (void)c;
    if (pthread_kill(prepared, SIGUSR2) != 0) return -1;
    if (wait_ack() != 0) return -2;
    if (handled_tid != tid) return -3;
    if (pthread_kill(prepared, SIGUSR1) != 0) return -4;
    if (wait_ack() != 0) return -5;
    return 1;
}

// Asks the VM what a thread knows itself, over and over, between calls that go into Java, until it is told to end; the
// rounds it made, or a negative number when an answer was wrong.
static atomic_int asking;
static void* keep_asking(void* arg) {
    (void)arg;
    JNIEnv *e = NULL, *again = NULL;
    // Not attached: GetEnv says so, and gives no JNIEnv.
    if ((*vm)->GetEnv(vm, (void**)&e, JNI_VERSION_1_6) != JNI_EDETACHED || e) return (void*)-1;
    if ((*vm)->AttachCurrentThread(vm, &e, NULL) != JNI_OK) return (void*)-2;
    jfieldID counter = (*e)->GetStaticFieldID(e, test_class, "counter", "I");
    jclass illegal = (*e)->FindClass(e, "java/lang/IllegalStateException");
    intptr_t rounds = 0;
    atomic_store(&asking, 1);
    while (atomic_load(&asking) && rounds >= 0) {
        (*e)->GetStaticIntField(e, test_class, counter);
        // The exception is the VM's, and asking leaves it pending.
        const int none = !(*e)->ExceptionCheck(e);
        (*e)->ThrowNew(e, illegal, "asked for");
        const int pending = (*e)->ExceptionCheck(e) && (*e)->ExceptionCheck(e);
        (*e)->ExceptionClear(e);
        const int cleared = !(*e)->ExceptionCheck(e) && (*e)->GetVersion(e) >= JNI_VERSION_1_6;
        const int same = (*vm)->GetEnv(vm, (void**)&again, JNI_VERSION_1_6) == JNI_OK && again == e;
        rounds = none && pending && cleared && same ? rounds + 1 : -3;
    }
    (*vm)->DetachCurrentThread(vm);
    return (void*)rounds;
}

// How often a thread that calls the VM all the time was stopped by a signal and went on, as a garbage collector does
// with it, of `times`; -1 when a call the runtime can answer itself sends the thread out of its code first, or one that
// may wait does not.
static jint asked_and_stopped(JNIEnv* e, jclass c, jint times) {
    (void)c;
    const struct JNINativeInterface* env = *e;
    if (!made_at_once(env->ExceptionCheck) || !made_at_once(env->GetVersion) || !made_at_once(env->GetJavaVM) ||
        !made_at_once(env->GetObjectRefType) || !made_at_once((*vm)->GetEnv)) return -1;
    if (!reachable_during(env->GetIntField) || !reachable_during(env->CallIntMethod) || !reachable_during(env->ExceptionOccurred) ||
        !reachable_during(env->MonitorEnter) || !reachable_during((*vm)->AttachCurrentThread)) return -1;
    pthread_t t;
    atomic_store(&asking, 0);
    if (pthread_create(&t, NULL, keep_asking, NULL)) return -2;
    while (!atomic_load(&asking)) usleep(1000);
    jint stopped = 0;
    while (stopped < times) {
        // Stopped in its handler, then let go, each with its answer.
        if (pthread_kill(t, SIGUSR2) != 0 || wait_ack() != 0 || pthread_kill(t, SIGUSR1) != 0 || wait_ack() != 0) break;
        stopped++;
    }
    atomic_store(&asking, 0);
    void* rounds = NULL;
    pthread_join(t, &rounds);
    return (intptr_t)rounds > 0 ? stopped : (jint)(intptr_t)rounds - 10;
}

// 1 when pthread_getattr_np's stack holds the caller's stack pointer. Called on the process's main
// thread (thread id = process id, like an app's UI thread). The guest C library takes a thread
// for the main one when its id equals getpid(), and then reads the "[stack]" line of
// /proc/self/maps; its getpid() is the agent's thread id, so this thread must get its own stack.
// Its size in KB, or what is wrong with it.
static jint stack_check(JNIEnv* e, jclass c) {
    (void)e, (void)c;
    pthread_attr_t attr;
    if (pthread_getattr_np(pthread_self(), &attr) != 0) return -1;
    void* base = NULL;
    size_t size = 0;
    pthread_attr_getstack(&attr, &base, &size);
    pthread_attr_destroy(&attr);
    char here;
    uintptr_t p = (uintptr_t)&here;
    if (p < (uintptr_t)base || p >= (uintptr_t)base + size) return -2;
    return (jint)(size >> 10);
}

// The plugin library binds its weak reference to this only if this library is global.
int arm32_global_probe(void) { return 1; }

// 1 when the plugin at `plugin`, loaded after this library, does not bind to its symbols, as with
// System.loadLibrary's RTLD_LOCAL. -1 when the plugin cannot be loaded.
static jint local_symbols(JNIEnv* e, jclass c, jstring plugin) {
    (void)c;
    const char* path = (*e)->GetStringUTFChars(e, plugin, NULL);
    void* h = dlopen(path, RTLD_NOW);
    (*e)->ReleaseStringUTFChars(e, plugin, path);
    int (*bound)(void) = h ? (int (*)(void))dlsym(h, "plugin_global_probe") : NULL;
    if (!bound) return -1;
    return bound() ? 0 : 1;
}

// What a library's file is to 32-bit code, at `path`: 1 when reading it finds a 32-bit library, with the size that stat
// tells, 0 when it finds a 64-bit one, -1 on any error. With `remove` the file is deleted after.
static jint library_file(JNIEnv* e, jclass c, jstring where, jboolean remove_it) {
    (void)c;
    const char* path = (*e)->GetStringUTFChars(e, where, NULL);
    unsigned char ident[5] = "";
    struct stat by_name, opened;
    int fd = open(path, O_RDONLY | O_CLOEXEC);
    jint r = -1;
    if (fd >= 0 && read(fd, ident, sizeof ident) == sizeof ident && memcmp(ident, "\177ELF", 4) == 0 && fstat(fd, &opened) == 0 &&
        stat(path, &by_name) == 0 && by_name.st_size == opened.st_size && access(path, R_OK) == 0) r = ident[4] == 1;
    if (fd >= 0) close(fd);
    if (remove_it && unlink(path) != 0) r = -1;
    (*e)->ReleaseStringUTFChars(e, where, path);
    return r;
}

// Whether `path` is a symbolic link to 32-bit code too: lstat and readlink look at the link itself.
static jboolean is_link(JNIEnv* e, jclass c, jstring where) {
    (void)c;
    const char* path = (*e)->GetStringUTFChars(e, where, NULL);
    struct stat st;
    char target[512];
    jboolean r = lstat(path, &st) == 0 && S_ISLNK(st.st_mode) && readlink(path, target, sizeof target) > 0;
    (*e)->ReleaseStringUTFChars(e, where, path);
    return r;
}

// The value of a new local reference (it grows with the number the thread holds), then a local
// frame pushed and left open.
static jint frame_probe(JNIEnv* e, jclass c) {
    jobject probe = (*e)->NewLocalRef(e, c);
    jint v = (jint)(intptr_t)probe;
    if ((*e)->PushLocalFrame(e, 4) == 0) (*e)->NewStringUTF(e, "left in an open frame");
    return v;
}

// Every element of a direct float buffer set to v, as many as its capacity says.
static void fill_floats(JNIEnv* e, jclass c, jobject buf, jfloat v) {
    (void)c;
    float* p = (*e)->GetDirectBufferAddress(e, buf);
    jlong n = (*e)->GetDirectBufferCapacity(e, buf);
    for (jlong i = 0; p && i < n; i++) p[i] = v;
}

// The float at a direct buffer's position, found as Android's own libraries find it, and set to v. Not a number when the
// buffer has no such place.
static jfloat swap_at_position(JNIEnv* e, jclass c, jobject buf, jfloat v) {
    (void)c;
    jclass access = (*e)->FindClass(e, "java/nio/NIOAccess");
    jmethodID pointer = access ? (*e)->GetStaticMethodID(e, access, "getBasePointer", "(Ljava/nio/Buffer;)J") : NULL;
    // As they do: a 64-bit number that holds an address of 32 bits.
    float* p = pointer ? (float*)(uintptr_t)(*e)->CallStaticLongMethod(e, access, pointer, buf) : NULL;
    if (!p) return NAN;
    float was = *p;
    *p = v;
    return was;
}

// The addresses of direct buffers, kept for later calls.
static char* kept[500];
static void keep_buffer(JNIEnv* e, jclass c, jint slot, jobject buf) {
    (void)c;
    kept[slot] = (*e)->GetDirectBufferAddress(e, buf);
}
static jint kept_swap(JNIEnv* e, jclass c, jint slot, jint at, jint v) {
    (void)e, (void)c;
    jint was;
    memcpy(&was, kept[slot] + at, 4);
    memcpy(kept[slot] + at, &v, 4);
    return was;
}
// Whether the program can have that many addresses in pieces of 256 MB.
static jboolean room_for(JNIEnv* e, jclass c, jint megabytes) {
    (void)e, (void)c;
    enum { kPiece = 256 << 20, kMost = 12 };
    void* pieces[kMost];
    int n = 0;
    while (n < kMost && n * (kPiece >> 20) < megabytes) {
        pieces[n] = mmap(NULL, kPiece, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
        if (pieces[n] == MAP_FAILED) break;
        n++;
    }
    const jboolean all = n * (kPiece >> 20) >= megabytes;
    while (n > 0) munmap(pieces[--n], kPiece);
    return all;
}
// The int at `at` copied 8 bytes on by the kernel, then counted up in one step; and a 5 put 16 bytes on by another thread.
static void* put_five(void* p) {
    *(volatile int*)p = 5;
    return NULL;
}
static jboolean kept_elsewhere(JNIEnv* e, jclass c, jint slot, jint at) {
    (void)e, (void)c;
    int ends[2];
    if (pipe(ends) < 0) return 0;
    jboolean ok = write(ends[1], kept[slot] + at, 4) == 4 && read(ends[0], kept[slot] + at + 8, 4) == 4;
    close(ends[0]), close(ends[1]);
    __atomic_add_fetch((int*)(kept[slot] + at), 1, __ATOMIC_SEQ_CST);
    pthread_t t;
    if (pthread_create(&t, NULL, put_five, kept[slot] + at + 16)) return 0;
    pthread_join(t, NULL);
    return ok;
}

// Bytes the guest heap has handed out.
static jint heap_in_use(JNIEnv* e, jclass c) {
    (void)e, (void)c;
    struct mallinfo m = mallinfo();
    return (jint)m.uordblks;
}

JNIEXPORT jint JNI_OnLoad(JavaVM* v, void* reserved) {
    (void)reserved;
    vm = v;
    JNIEnv* e;
    if ((*vm)->GetEnv(vm, (void**)&e, JNI_VERSION_1_6) != JNI_OK) return -1;
    jclass c = (*e)->FindClass(e, "Arm32JniTest");
    test_class = (*e)->NewGlobalRef(e, c);
    static const JNINativeMethod methods[] = {
        {"add", "(II)I", (void*)add},
        {"mix", "(IJIDFJBSCZ)J", (void*)mix},
        {"average", "([D)D", (void*)average},
        {"greet", "(Ljava/lang/String;)Ljava/lang/String;", (void*)greet},
        {"instanceSum", "(I)I", (void*)instance_sum},
        {"callbacks", "()I", (void*)callbacks},
        {"reverse", "([I)[I", (void*)reverse},
        {"fill", "(Ljava/nio/ByteBuffer;B)V", (void*)fill},
        {"wrap", "()Ljava/nio/ByteBuffer;", (void*)wrap},
        {"raise", "(Ljava/lang/String;)V", (void*)raise_exception},
        {"echo", "(Ljava/lang/Object;)Ljava/lang/Object;", (void*)echo},
        {"threads", "(I)I", (void*)threads},
        {"gl", "()I", (void*)media_gl},
        {"audio", "(I)I", (void*)media_audio},
        {"wrongCalls", "()Ljava/lang/String;", (void*)media_calls},
        {"players", "(Ljava/lang/String;)Ljava/lang/String;", (void*)media_players},
        {"hud", "()I", (void*)media_hud},
        {"picture", "(Landroid/view/Surface;II[I)Ljava/lang/String;", (void*)picture_run},
        {"gles1", "()I", (void*)media_gles1},
        {"textures", "(Landroid/view/Surface;I)Ljava/lang/String;", (void*)textures_run},
        {"codecs", "(Ljava/lang/String;I)Ljava/lang/String;", (void*)codecs_run},
        {"codecChurn", "(Ljava/lang/String;II)Ljava/lang/String;", (void*)codec_churn},
        {"bitmap", "(Landroid/graphics/Bitmap;)I", (void*)pixels_bitmap},
        {"window", "(Landroid/view/Surface;)I", (void*)pixels_window},
        {"androidRest", "(Landroid/content/res/AssetManager;)I", (void*)android_rest},
        {"androidLoopers", "()I", (void*)android_loopers},
        {"androidNewer", "(Landroid/view/Surface;)I", (void*)android_newer},
        {"aaudioPlay", "(IZ)I", (void*)aaudio_play},
        {"aaudioWrite", "()I", (void*)aaudio_write},
        {"prepareSignal", "()V", (void*)prepare_signal},
        {"signalPrepared", "(I)I", (void*)signal_prepared},
        {"askedAndStopped", "(I)I", (void*)asked_and_stopped},
        {"stackCheck", "()I", (void*)stack_check},
        {"localSymbols", "(Ljava/lang/String;)I", (void*)local_symbols},
        {"libraryFile", "(Ljava/lang/String;Z)I", (void*)library_file},
        {"isLink", "(Ljava/lang/String;)Z", (void*)is_link},
        {"frameProbe", "()I", (void*)frame_probe},
        {"fillFloats", "(Ljava/nio/FloatBuffer;F)V", (void*)fill_floats},
        {"keepBuffer", "(ILjava/nio/ByteBuffer;)V", (void*)keep_buffer},
        {"keptSwap", "(III)I", (void*)kept_swap},
        {"keptElsewhere", "(II)Z", (void*)kept_elsewhere},
        {"roomFor", "(I)Z", (void*)room_for},
        {"swapAtPosition", "(Ljava/nio/FloatBuffer;F)F", (void*)swap_at_position},
        {"heapInUse", "()I", (void*)heap_in_use},
    };
    if ((*e)->RegisterNatives(e, c, methods, sizeof methods / sizeof methods[0]) != 0) return -1;
    return JNI_VERSION_1_6;
}
