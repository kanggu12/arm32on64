// The function of libcamera2ndk.so that answers with more than a number: the list of cameras, which is empty.
#include "used.h"

#include <camera/NdkCameraManager.h>

camera_status_t ACameraManager_getCameraIdList(ACameraManager* manager, ACameraIdList** list) {
    static ACameraIdList none = {0, NULL};
    static atomic_int told;
    arm32_absent_used("ACameraManager_getCameraIdList", &told);
    if (!manager || !list) return ACAMERA_ERROR_INVALID_PARAMETER;
    *list = &none;
    return ACAMERA_OK;
}

// Nothing of it was made for the app.
void ACameraManager_deleteCameraIdList(ACameraIdList* list) { (void)list; }
