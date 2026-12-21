// A library that the media test loads once the media library is in, when the functions newer than the phone are out of
// it (tests/jni/codec.c): the linker binds those this one refers to to their stand-ins in libarm32absent.so, which must
// answer as the bridge does for a library loaded with the media library, as on a phone without them. Compiled for
// Android 13, the newest this NDK knows; the newer ones are declared here, weak, as codec.c does.
#include <media/NdkImageReader.h>
#include <media/NdkMediaCodec.h>
#include <media/NdkMediaDataSource.h>
#include <media/NdkMediaFormat.h>
#include <stddef.h>
#include <stdint.h>

// Android 16's codec store and performance points, and Android 14's reader by its data space.
typedef struct AMediaCodecInfo AMediaCodecInfo;
__attribute__((weak)) media_status_t AMediaCodecStore_getCodecInfo(const char* name, const AMediaCodecInfo** info);
typedef struct ACodecPerformancePoint ACodecPerformancePoint;
__attribute__((weak)) ACodecPerformancePoint* ACodecPerformancePoint_create(int32_t width, int32_t height, int32_t rate);
__attribute__((weak)) media_status_t AImageReader_newWithDataSpace(int32_t width, int32_t height, uint64_t usage, int32_t most, uint32_t format,
                                                                   int32_t space, AImageReader** reader);

// A frame report, which no phone without them makes.
static void on_rendered(AMediaCodec* codec, void* data, int64_t time, int64_t when) {
    (void)codec, (void)data, (void)time, (void)when;
}

// The checks that come out wrong on a phone of Android `api`, a bit each; 0 when all are right.
__attribute__((visibility("default"))) int codec_late_wrong(int api) {
    int wrong = 0;
    if (api < 29) {
        // Android 10's copy of settings, and its sources of data by their address, which are only a name before.
        AMediaFormat* f = AMediaFormat_new();
        if (AMediaFormat_copy(f, f) != AMEDIA_ERROR_UNSUPPORTED) wrong |= 1;
        if (!AMediaDataSource_newUri("file:///nothing", 0, NULL)) wrong |= 2;
        AMediaFormat_delete(f);
    }
    if (api < 33) {
        // Android 13's frame reports.
        AMediaCodec* codec = AMediaCodec_createDecoderByType("video/avc");
        if (!codec || AMediaCodec_setOnFrameRenderedCallback(codec, on_rendered, NULL) != AMEDIA_ERROR_UNSUPPORTED) wrong |= 4;
        if (codec) AMediaCodec_delete(codec);
    }
    if (api < 34) {
        // Found (in the stand-ins: not left unbound as a weak symbol nobody has), and with no reader made.
        AImageReader* reader = NULL;
        if (!AImageReader_newWithDataSpace || AImageReader_newWithDataSpace(96, 64, 3, 2, 0x23, 0, &reader) != AMEDIA_ERROR_UNSUPPORTED || reader) wrong |= 8;
    }
    if (api < 36) {
        // The same for Android 16's.
        const AMediaCodecInfo* info = NULL;
        if (!AMediaCodecStore_getCodecInfo || AMediaCodecStore_getCodecInfo("c2.android.avc.decoder", &info) != AMEDIA_ERROR_UNSUPPORTED || info) wrong |= 16;
        if (!ACodecPerformancePoint_create || !ACodecPerformancePoint_create(96, 64, 30)) wrong |= 32;
    }
    return wrong;
}
