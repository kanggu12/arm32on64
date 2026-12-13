// The 32-bit side of the check for the less used functions of libandroid.
#include <android/asset_manager.h>
#include <android/asset_manager_jni.h>
#include <android/configuration.h>
#include <android/sensor.h>
#include <dlfcn.h>
#include <jni.h>
#include <string.h>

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
