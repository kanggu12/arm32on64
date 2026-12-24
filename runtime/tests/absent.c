// What an app may link to on Android 5 to 11 is there, whatever it is: the libraries in the folder given each refer to
// every function of one version. Those with nothing behind them here answer as on a phone without the part, and an app
// that looks for one by name does not find it. Prints one line per check.
#include <OMXAL/OpenMAXAL.h>
#include <android/hardware_buffer.h>
#include <android/log.h>
#include <camera/NdkCameraManager.h>
#include <dlfcn.h>
#include <media/NdkMediaFormat.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <zlib.h>

static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

// The last message a logger of the program's own was given.
static char logged[64], logged_tag[32];
static int logged_line;
static void keep(const struct __android_log_message* m) {
    snprintf(logged, sizeof logged, "%s", m->message);
    snprintf(logged_tag, sizeof logged_tag, "%s", m->tag ? m->tag : "");
    logged_line = (int)m->line;
}

static void linked(const char* folder) {
    static const int levels[] = {21, 24, 26, 28, 29, 30};
    for (unsigned i = 0; i < sizeof levels / sizeof *levels; ++i) {
        char path[512], name[64];
        snprintf(path, sizeof path, "%s/liblinked%d.so", folder, levels[i]);
        snprintf(name, sizeof name, "every function of API %d is found", levels[i]);
        void* h = dlopen(path, RTLD_NOW);
        if (!h) printf("%s\n", dlerror());
        CHECK(name, h != NULL);
    }
}

static void camera(void) {
    ACameraManager* manager = ACameraManager_create();
    ACameraIdList* list = NULL;
    CHECK("no cameras", manager && ACameraManager_getCameraIdList(manager, &list) == ACAMERA_OK && list && list->numCameras == 0);
    ACameraManager_deleteCameraIdList(list);
    ACameraMetadata* about = NULL;
    CHECK("no camera of a name", ACameraManager_getCameraCharacteristics(manager, "0", &about) == ACAMERA_ERROR_INVALID_PARAMETER && !about);
    ACameraManager_delete(manager);
    void* cameras = dlopen("libcamera2ndk.so", RTLD_NOW);
    CHECK("no cameras by name", cameras && !dlsym(cameras, "ACameraManager_create"));
}

// The codecs are the phone's (src/media_bridge.cpp), which this program has not: only what needs no phone is checked here,
// and OpenMAX AL, which has nothing behind it.
static void media(void) {
    CHECK("the names of settings", !strcmp(AMEDIAFORMAT_KEY_MIME, "mime") && !strcmp(AMEDIAFORMAT_KEY_DURATION, "durationUs"));
    XAObjectItf engine = NULL;
    CHECK("no media engine", xaCreateEngine(&engine, 0, NULL, 0, NULL, NULL) == XA_RESULT_FEATURE_UNSUPPORTED);
    // By name it is not there, so that an app that has another way, through Java, takes that one.
    void* engines = dlopen("libOpenMAXAL.so", RTLD_NOW);
    CHECK("no media engine by name", engines && !dlsym(engines, "xaCreateEngine"));
    CHECK("an interface ID of its own each", XA_IID_ENGINE && XA_IID_ENGINE != XA_IID_PLAY && memcmp(XA_IID_ENGINE, XA_IID_PLAY, sizeof *XA_IID_PLAY));
}

static void system_parts(void) {
    AHardwareBuffer* buffer = NULL;
    const AHardwareBuffer_Desc shape = {.width = 16, .height = 16, .layers = 1, .format = AHARDWAREBUFFER_FORMAT_R8G8B8A8_UNORM};
    CHECK("no hardware buffers", !AHardwareBuffer_isSupported(&shape) && AHardwareBuffer_allocate(&shape, &buffer) < 0 && !buffer);
    // By name in the library that has them on a phone: not there, so that an app takes its way for an older Android.
    void* android = dlopen("libandroid.so", RTLD_NOW);
    CHECK("and none by name", android && dlsym(android, "ANativeWindow_getWidth") && !dlsym(android, "AHardwareBuffer_allocate"));
    // The windows under their other name.
    void* window = dlopen("libnativewindow.so", RTLD_NOW);
    CHECK("libnativewindow", window && dlsym(window, "ANativeWindow_getWidth") == dlsym(android, "ANativeWindow_getWidth"));
    // Vulkan, which the runner offers unless vulkan=off says otherwise (the run with "without-vulkan" below).
    void* vulkan = dlopen("libvulkan.so", RTLD_NOW);
    CHECK("Vulkan to open, with its proc address query", vulkan && dlsym(vulkan, "vkGetInstanceProcAddr"));
}

static void newer_log(void) {
    CHECK("the least priority", __android_log_get_minimum_priority() == ANDROID_LOG_DEFAULT &&
                                        __android_log_set_minimum_priority(ANDROID_LOG_ERROR) == ANDROID_LOG_DEFAULT &&
                                        !__android_log_is_loggable_len(ANDROID_LOG_WARN, "absent", 6, ANDROID_LOG_INFO) &&
                                        __android_log_is_loggable_len(ANDROID_LOG_ERROR, "absent", 6, ANDROID_LOG_FATAL));
    __android_log_set_minimum_priority(ANDROID_LOG_DEFAULT);
    CHECK("the caller's otherwise", __android_log_is_loggable_len(ANDROID_LOG_WARN, "absent", 6, ANDROID_LOG_INFO) &&
                                            !__android_log_is_loggable_len(ANDROID_LOG_DEBUG, NULL, 0, ANDROID_LOG_INFO));
    __android_log_set_logger(keep);
    __android_log_set_default_tag("by default");
    struct __android_log_message m = {sizeof m, LOG_ID_MAIN, ANDROID_LOG_INFO, NULL, "absent.c", 12, "a line"};
    __android_log_write_log_message(&m);
    CHECK("a logger of the program's own", !strcmp(logged, "a line") && !strcmp(logged_tag, "by default") && logged_line == 12 && !m.tag);
    __android_log_set_logger(__android_log_stderr_logger);
    __android_log_write_log_message(&m);
    __android_log_set_logger(NULL);
    __android_log_write_log_message(&m);
}

// zlib, with a function newer than Android 6 and the checksums of any length.
static void compression(void) {
    static unsigned char text[20000], small[21000], back[20000];
    for (unsigned i = 0; i < sizeof text; ++i) text[i] = (unsigned char)((i * i >> 5) % 61);
    uLongf size = sizeof small, whole = sizeof back;
    uLong used = sizeof small;
    CHECK("compress2", compress2(small, &size, text, sizeof text, 9) == Z_OK && size < sizeof text);
    used = size;
    CHECK("uncompress2", uncompress2(back, &whole, small, &used) == Z_OK && whole == sizeof text && used == size && !memcmp(back, text, sizeof text));
    CHECK("crc32_z and adler32_z", crc32_z(0, (const unsigned char*)"123456789", 9) == 0xcbf43926 && adler32_z(1, (const unsigned char*)"123456789", 9) == 0x091e01de);
}

int main(int argc, char** argv) {
    setvbuf(stdout, NULL, _IONBF, 0);  // what was reached shows even if the program ends early
    // With vulkan=off: the library is not there to open, as on a phone without Vulkan, and nothing else is looked at (the
    // libraries of the linked folder link it).
    if (argc > 2 && !strcmp(argv[2], "without-vulkan")) {
        CHECK("no Vulkan to open", !dlopen("libvulkan.so", RTLD_NOW));
        printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
        return failures ? 1 : 0;
    }
    linked(argc > 1 ? argv[1] : "linked");
    camera();
    media();
    system_parts();
    newer_log();
    compression();
    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 0;
}
