// The 32-bit side of the AAudio checks: a stream that asks for its sound through a callback on the audio thread, and
// one the app writes to.
#include <aaudio/AAudio.h>
#include <jni.h>
#include <stdatomic.h>
#include <stddef.h>
#include <stdint.h>
#include <string.h>
#include <unistd.h>

static AAudioStream* playing;           // the stream whose callback is expected
static atomic_int data_calls, data_bad;  // callbacks, and those whose arguments were not the stream's

// Fills each buffer with silence (a recording one is only read, its samples within range). The context and the stream
// must be the app's own, and the buffer memory it can reach.
static int recording;
static aaudio_data_callback_result_t on_data(AAudioStream* s, void* context, void* audio, int32_t frames) {
    if (s != playing || context != &playing || !audio || frames <= 0) atomic_fetch_add(&data_bad, 1);
    else if (!recording) memset(audio, 0, (size_t)frames * 2 * sizeof(float));
    else
        for (int i = 0; i < frames * 2; i++)
            // Written so that a NaN counts as out of range too.
            if (!(((float*)audio)[i] >= -8 && ((float*)audio)[i] <= 8)) atomic_fetch_add(&data_bad, 1);
    atomic_fetch_add(&data_calls, 1);
    return AAUDIO_CALLBACK_RESULT_CONTINUE;
}

static void on_error(AAudioStream* s, void* context, aaudio_result_t error) { (void)s, (void)context, (void)error; }

// The callbacks received while a float stereo stream plays (or records), or a negative step number; -2 is a stream the
// device does not give, as for recording without a microphone or the permission.
jint aaudio_play(JNIEnv* e, jclass c, jint want, jboolean record) {
    (void)e, (void)c;
    AAudioStreamBuilder* b = NULL;
    AAudioStream* s = NULL;
    atomic_store(&data_calls, 0);
    atomic_store(&data_bad, 0);
    if (AAudio_createStreamBuilder(&b) != AAUDIO_OK || !b) return -1;
    recording = record;
    AAudioStreamBuilder_setDirection(b, record ? AAUDIO_DIRECTION_INPUT : AAUDIO_DIRECTION_OUTPUT);
    AAudioStreamBuilder_setChannelCount(b, 2);
    AAudioStreamBuilder_setFormat(b, AAUDIO_FORMAT_PCM_FLOAT);
    AAudioStreamBuilder_setPerformanceMode(b, AAUDIO_PERFORMANCE_MODE_LOW_LATENCY);
    AAudioStreamBuilder_setDataCallback(b, on_data, &playing);
    AAudioStreamBuilder_setErrorCallback(b, on_error, &playing);
    aaudio_result_t opened = AAudioStreamBuilder_openStream(b, &s);
    AAudioStreamBuilder_delete(b);
    if (opened != AAUDIO_OK || !s) return -2;
    playing = s;
    if (AAudioStream_getChannelCount(s) != 2 || AAudioStream_getFormat(s) != AAUDIO_FORMAT_PCM_FLOAT || AAudioStream_getSampleRate(s) < 8000) return -3;
    if (AAudioStream_requestStart(s) != AAUDIO_OK) {
        AAudioStream_close(s);
        // Android may refuse to record as late as here: the first time after a start of Android 11, for the shell.
        return record ? -2 : -4;
    }
    for (int i = 0; i < 300 && atomic_load(&data_calls) < want; i++) usleep(10000);
    if (AAudioStream_requestStop(s) != AAUDIO_OK) return -5;
    if (AAudioStream_close(s) != AAUDIO_OK) return -6;
    // None after the close, which waited for the last one.
    int calls = atomic_load(&data_calls);
    usleep(50000);
    if (atomic_load(&data_calls) != calls) return -7;
    return atomic_load(&data_bad) ? -8 : calls;
}

// A quarter of a second of 16-bit silence written with blocking writes. Bits: 1 the states' names, 2 started and the
// wait for it answered, 4 every frame taken, 8 the count of frames written in 64 bits, 16 closed.
jint aaudio_write(JNIEnv* e, jclass c) {
    (void)e, (void)c;
    int ok = 0;
    const char* text = AAudio_convertResultToText(AAUDIO_ERROR_TIMEOUT);
    const char* state = AAudio_convertStreamStateToText(AAUDIO_STREAM_STATE_STARTED);
    if (text && strstr(text, "TIMEOUT") && state && strstr(state, "STARTED")) ok |= 1;
    AAudioStreamBuilder* b = NULL;
    AAudioStream* s = NULL;
    if (AAudio_createStreamBuilder(&b) != AAUDIO_OK) return ok;
    AAudioStreamBuilder_setChannelCount(b, 1);
    AAudioStreamBuilder_setSampleRate(b, 48000);
    AAudioStreamBuilder_setFormat(b, AAUDIO_FORMAT_PCM_I16);
    aaudio_result_t opened = AAudioStreamBuilder_openStream(b, &s);
    AAudioStreamBuilder_delete(b);
    if (opened != AAUDIO_OK) return ok;
    aaudio_stream_state_t next = AAUDIO_STREAM_STATE_UNINITIALIZED;
    if (AAudioStream_requestStart(s) == AAUDIO_OK) {
        // Started, or not yet: a phone now and then says nothing for more than a second (a Galaxy S26 did so in 2 of 24
        // starts of its own code), and then the answer is that the time is over and the stream still starting.
        const aaudio_result_t waited = AAudioStream_waitForStateChange(s, AAUDIO_STREAM_STATE_STARTING, &next, 1000000000ll);
        if ((waited == AAUDIO_OK && next == AAUDIO_STREAM_STATE_STARTED) || (waited == AAUDIO_ERROR_TIMEOUT && next == AAUDIO_STREAM_STATE_STARTING)) ok |= 2;
    }
    static const int16_t silence[480];
    int taken = 0;
    for (int i = 0; i < 25; i++) {
        aaudio_result_t n = AAudioStream_write(s, silence, 480, 1000000000ll);
        if (n > 0) taken += n;
    }
    if (taken == 25 * 480) ok |= 4;
    if (AAudioStream_getFramesWritten(s) == taken) ok |= 8;
    AAudioStream_requestStop(s);
    if (AAudioStream_close(s) == AAUDIO_OK) ok |= 16;
    return ok;
}
