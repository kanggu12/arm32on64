// Stand-in for a 32-bit JNI library, installed under its name: loading it loads the 32-bit
// library of the same name in the guest and runs that library's JNI_OnLoad. Under the name a
// NativeActivity opens, its ANativeActivity_onCreate starts the 32-bit library's.
#include <cstddef>
#include <dlfcn.h>
#include <jni.h>

struct ANativeActivity;

extern "C" jint arm32_proxy_onload(JavaVM* vm, const char* self_path);
extern "C" void arm32_proxy_native_activity(ANativeActivity* activity, void* saved, std::size_t saved_size, const char* self_path);

// The path this copy of the proxy was loaded from: each 32-bit library has a copy under its own name, which the packer
// also writes at its end, and that says which 32-bit library to load.
static const char* self_path(const void* symbol) {
    Dl_info info{};
    dladdr(symbol, &info);
    return info.dli_fname;
}

extern "C" JNIEXPORT jint JNI_OnLoad(JavaVM* vm, void*) {
    return arm32_proxy_onload(vm, self_path(reinterpret_cast<const void*>(&JNI_OnLoad)));
}

// Android's NativeActivity opens the library and calls this by name, on the app's main thread.
extern "C" JNIEXPORT void ANativeActivity_onCreate(ANativeActivity* activity, void* saved, std::size_t saved_size) {
    arm32_proxy_native_activity(activity, saved, saved_size, self_path(reinterpret_cast<const void*>(&ANativeActivity_onCreate)));
}
