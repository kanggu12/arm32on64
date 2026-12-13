// The part of libcamera2ndk.so that answers with more than a number: the list of cameras, which is empty.
#include <camera/NdkCameraManager.h>

// The note in the log (used.c).
void arm32_absent_used(const char* name);

camera_status_t ACameraManager_getCameraIdList(ACameraManager* manager, ACameraIdList** list) {
    static ACameraIdList none = {0, NULL};
    arm32_absent_used("ACameraManager_getCameraIdList");
    if (!manager || !list) return ACAMERA_ERROR_INVALID_PARAMETER;
    *list = &none;
    return ACAMERA_OK;
}

// Nothing of it was made for the app.
void ACameraManager_deleteCameraIdList(ACameraIdList* list) { (void)list; }
