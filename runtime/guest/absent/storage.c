// The part of libarm32absent.so that answers later, through the app's callback: an expansion file (OBB) is not mounted.
// The system's own file mounts are for its processes; what an app has in such a file it can read as a file.
#include <android/storage_manager.h>

// The note in the log (used.c).
void arm32_absent_used(const char* name);

void AStorageManager_mountObb(AStorageManager* manager, const char* file, const char* key, AStorageManager_obbCallbackFunc done, void* data) {
    (void)manager, (void)key;
    arm32_absent_used("AStorageManager_mountObb");
    if (done) done(file, AOBB_STATE_ERROR_COULD_NOT_MOUNT, data);
}

void AStorageManager_unmountObb(AStorageManager* manager, const char* file, const int force, AStorageManager_obbCallbackFunc done, void* data) {
    (void)manager, (void)force;
    arm32_absent_used("AStorageManager_unmountObb");
    if (done) done(file, AOBB_STATE_ERROR_NOT_MOUNTED, data);
}
