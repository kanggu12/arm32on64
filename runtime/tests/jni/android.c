// The 32-bit side of the check for the less used functions of libandroid.
#include <android/asset_manager.h>
#include <android/asset_manager_jni.h>
#include <android/configuration.h>
#include <android/sensor.h>
#include <android/looper.h>
#include <dlfcn.h>
#include <jni.h>
#include <pthread.h>
#include <string.h>
#include <unistd.h>

// The rest of Android 6's libandroid, with the system's own assets. Bits: 1 a folder's names again after a rewind, 2
// an asset that says how it is held and reads the same either way, 4 a configuration's numbers and letters set and read
// back, 8 the default sensor's details (or no sensor), 16 the trace functions.
jint android_rest(JNIEnv* e, jclass c, jobject assets) {
    (void)c;
    int ok = 0;
    AAssetManager* m = AAssetManager_fromJava(e, assets);
    AAssetDir* d = m ? AAssetManager_openDir(m, "images") : NULL;
    if (!d) return 0;
    char first[128] = "";
    int names = 0, again = 0;
    for (const char* n; (n = AAssetDir_getNextFileName(d)); names++)
        if (!names) strncpy(first, n, sizeof first - 1);
    AAssetDir_rewind(d);
    const char* n = AAssetDir_getNextFileName(d);
    int same = n && !strcmp(n, first);
    for (; n; n = AAssetDir_getNextFileName(d)) again++;
    AAssetDir_close(d);
    if (names > 0 && again == names && same) ok |= 1;
    char path[160] = "images/";
    strncat(path, first, sizeof path - 8);
    AAsset* a = AAssetManager_open(m, path, AASSET_MODE_BUFFER);
    if (a) {
        int held = AAsset_isAllocated(a);
        const unsigned char* whole = AAsset_getBuffer(a);
        unsigned char start[8];
        if ((held == 0 || held == 1) && whole && AAsset_read(a, start, 8) == 8 && !memcmp(start, whole, 8)) ok |= 2;
        AAsset_close(a);
    }
    AConfiguration* k = AConfiguration_new();
    AConfiguration_setDensity(k, 320);
    AConfiguration_setScreenWidthDp(k, 411);
    AConfiguration_setUiModeNight(k, ACONFIGURATION_UI_MODE_NIGHT_YES);
    AConfiguration_setLanguage(k, "ko");
    AConfiguration_setCountry(k, "KR");
    char lang[2], country[2];
    AConfiguration_getLanguage(k, lang);
    AConfiguration_getCountry(k, country);
    if (AConfiguration_getDensity(k) == 320 && AConfiguration_getScreenWidthDp(k) == 411 &&
        AConfiguration_getUiModeNight(k) == ACONFIGURATION_UI_MODE_NIGHT_YES && !memcmp(lang, "ko", 2) && !memcmp(country, "KR", 2)) ok |= 4;
    AConfiguration_delete(k);
    const ASensor* s = ASensorManager_getDefaultSensorEx(ASensorManager_getInstance(), ASENSOR_TYPE_ACCELEROMETER, false);
    if (!s || (!ASensor_isWakeUpSensor(s) && !strcmp(ASensor_getStringType(s), "android.sensor.accelerometer") &&
               ASensor_getReportingMode(s) == AREPORTING_MODE_CONTINUOUS && ASensor_getFifoMaxEventCount(s) >= ASensor_getFifoReservedEventCount(s))) ok |= 8;
    // Looked up, as apps built for phones older than Android 6 do.
    void* lib = dlopen("libandroid.so", RTLD_NOW);
    void (*begin)(const char*) = (void (*)(const char*))dlsym(lib, "ATrace_beginSection");
    void (*end)(void) = (void (*)(void))dlsym(lib, "ATrace_endSection");
    unsigned char (*enabled)(void) = (unsigned char (*)(void))dlsym(lib, "ATrace_isEnabled");
    if (begin && end && enabled) {
        begin("arm32 test");
        end();
        // False unless someone is tracing this process; either is an answer.
        if (enabled() <= 1) ok |= 16;
    }
    return ok;
}

// ---- callbacks of loopers. Every one is given its descriptor's entry in here, and has to find itself there.
enum { kPipes = 24 };
static struct entry { int fd[2]; int added, calls; } pipes[kPipes];
static int misdirected;

static int on_pipe(int fd, int events, void* data) {
    struct entry* self = data;
    if (self < pipes || self >= pipes + kPipes || self->fd[0] != fd || !(events & ALOOPER_EVENT_INPUT)) {
        misdirected++;
        return 0;
    }
    char byte;
    read(fd, &byte, 1);
    self->calls++;
    // The others go, though the looper found them readable in the same poll, and as many new ones come: one that the looper
    // calls still has to be given its own entry, not what has taken its place.
    ALooper* looper = ALooper_forThread();
    for (struct entry* p = pipes; p < pipes + kPipes; p++) {
        if (p != self && p->added) ALooper_removeFd(looper, p->fd[0]);
        else if (p != self) ALooper_addFd(looper, p->fd[0], ALOOPER_POLL_CALLBACK, ALOOPER_EVENT_INPUT, on_pipe, p);
        if (p != self) p->added = !p->added;
    }
    return 1;
}

static int sensor_calls, sensor_events;
static int on_sensor(int fd, int events, void* data) {
    (void)fd;
    ASensorEventQueue* q = *(ASensorEventQueue**)data;
    ASensorEvent ev;
    sensor_calls++;
    while (events & ALOOPER_EVENT_INPUT && ASensorEventQueue_getEvents(q, &ev, 1) > 0) sensor_events += ev.type == ASENSOR_TYPE_ACCELEROMETER;
    return 1;
}

static void* loopers(void* arg) {
    int* ok = arg;
    ALooper* looper = ALooper_prepare(ALOOPER_PREPARE_ALLOW_NON_CALLBACKS);
    for (int i = 0; i < kPipes; i++) {
        pipe(pipes[i].fd);
        pipes[i].added = i < kPipes / 2;
        if (pipes[i].added) ALooper_addFd(looper, pipes[i].fd[0], ALOOPER_POLL_CALLBACK, ALOOPER_EVENT_INPUT, on_pipe, &pipes[i]);
    }
    int calls = 0;
    for (int round = 0; round < 200; round++) {
        for (int i = 0; i < kPipes; i++) write(pipes[i].fd[1], "x", 1);
        ALooper_pollOnce(1000, NULL, NULL, NULL);
    }
    for (int i = 0; i < kPipes; i++) {
        if (pipes[i].added) ALooper_removeFd(looper, pipes[i].fd[0]);
        close(pipes[i].fd[0]);
        close(pipes[i].fd[1]);
        calls += pipes[i].calls;
    }
    if (calls >= 200 && !misdirected) *ok |= 1;

    // A sensor queue with a callback: called by the poll, with the data it was made with; and one without, whose data the
    // poll gives back.
    ASensorManager* m = ASensorManager_getInstance();
    const ASensor* s = ASensorManager_getDefaultSensor(m, ASENSOR_TYPE_ACCELEROMETER);
    if (!s) {
        *ok |= 2 | 4;
        return NULL;
    }
    ASensorEventQueue* q = NULL;
    q = ASensorManager_createEventQueue(m, looper, 0, on_sensor, &q);
    ASensorEventQueue_enableSensor(q, s);
    for (int i = 0; i < 50 && sensor_events < 3; i++) ALooper_pollOnce(100, NULL, NULL, NULL);
    ASensorEventQueue_disableSensor(q, s);
    ASensorManager_destroyEventQueue(m, q);
    if (sensor_calls > 0 && sensor_events >= 3) *ok |= 2;
    int mine = 0;
    void* back = NULL;
    q = ASensorManager_createEventQueue(m, looper, 7, NULL, &mine);
    ASensorEventQueue_enableSensor(q, s);
    int ident = 0;
    for (int i = 0; i < 50 && ident != 7; i++) ident = ALooper_pollOnce(100, NULL, NULL, &back);
    ASensorEventQueue_disableSensor(q, s);
    ASensorManager_destroyEventQueue(m, q);
    if (ident == 7 && back == &mine) *ok |= 4;
    return NULL;
}

// Bits: 1 callbacks of descriptors that come and go during a poll, 2 a sensor queue's callback, 4 its data without one.
jint android_loopers(JNIEnv* e, jclass c) {
    (void)e, (void)c;
    int ok = 0;
    pthread_t t;
    // A thread of its own: the looper is the thread's.
    pthread_create(&t, NULL, loopers, &ok);
    pthread_join(t, NULL);
    return ok;
}
