// The JNI library of the Java test app: one function bound by its Java_ name, two bound by
// RegisterNatives, so that both ways a library meets Java are tested; and one more by its Java_
// name for the screen that loads a copy of the library by its path.
#include <jni.h>
#include <stdint.h>
#include <stdio.h>
#include <android/log.h>

// The CPU the library was built for, which describe() reports.
#if defined(__ARM_ARCH_7A__)
#define BUILT_FOR "armv7-a"
#elif defined(__ARM_ARCH_6__) || defined(__ARM_ARCH_6K__) || defined(__ARM_ARCH_6Z__) || defined(__ARM_ARCH_6ZK__)
#define BUILT_FOR "armv6"
#elif defined(__arm__)
#define BUILT_FOR "32-bit ARM"
#else
#define BUILT_FOR "another CPU"
#endif

// Bound by name: MainActivity.add(int, int).
JNIEXPORT jint JNICALL Java_org_arm32on64_test_jni_MainActivity_add(JNIEnv* env, jclass cls, jint a, jint b) {
    (void)env;
    (void)cls;
    return a + b;
}

// Bound by name: LoadCopy.add(int, int), which answers only where the copy of the library loaded.
JNIEXPORT jint JNICALL Java_org_arm32on64_test_jni_LoadCopy_add(JNIEnv* env, jclass cls, jint a, jint b) {
    (void)env;
    (void)cls;
    return a + b;
}

// Bound by RegisterNatives: what the library is, and how big a pointer is in it.
static jstring describe(JNIEnv* env, jclass cls) {
    (void)cls;
    char text[96];
    snprintf(text, sizeof text, "%s, %d-bit pointers", BUILT_FOR, (int)(sizeof(void*) * 8));
    return (*env)->NewStringUTF(env, text);
}

// Bound by RegisterNatives: the CRC-32 (IEEE) of the first length bytes.
static jint crc32(JNIEnv* env, jclass cls, jbyteArray data, jint length) {
    (void)cls;
    jbyte* bytes = (*env)->GetByteArrayElements(env, data, NULL);
    uint32_t crc = 0xFFFFFFFFu;
    for (jint i = 0; i < length; i++) {
        crc ^= (uint8_t)bytes[i];
        for (int k = 0; k < 8; k++) crc = (crc >> 1) ^ (0xEDB88320u & (0u - (crc & 1u)));
    }
    (*env)->ReleaseByteArrayElements(env, data, bytes, JNI_ABORT);
    return (jint)~crc;
}

// Registers the two functions above when the library loads.
JNIEXPORT jint JNI_OnLoad(JavaVM* vm, void* reserved) {
    (void)reserved;
    JNIEnv* env = NULL;
    if ((*vm)->GetEnv(vm, (void**)&env, JNI_VERSION_1_6) != JNI_OK) return JNI_ERR;
    jclass cls = (*env)->FindClass(env, "org/arm32on64/test/jni/MainActivity");
    if (cls == NULL) return JNI_ERR;
    static const JNINativeMethod methods[] = {
        {"describe", "()Ljava/lang/String;", (void*)describe},
        {"crc32", "([BI)I", (void*)crc32},
    };
    if ((*env)->RegisterNatives(env, cls, methods, 2) != JNI_OK) return JNI_ERR;
    __android_log_print(ANDROID_LOG_INFO, "a32test", "JNI_OnLoad: registered 2 methods");
    return JNI_VERSION_1_6;
}
