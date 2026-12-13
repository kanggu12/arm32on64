// The note in the log when an app uses a part of Android that has nothing behind it here (tools/gen_absent.py), so that
// a report tells why its camera or its video stays away.
#include <dlfcn.h>
#include <stdatomic.h>

// Called by each such function with its name, before it answers.
__attribute__((visibility("hidden"))) void arm32_absent_used(const char* name) {
    static atomic_flag told = ATOMIC_FLAG_INIT;
    // Once for each library: after its first function an app tends to ask for more.
    if (atomic_flag_test_and_set(&told)) return;
    // By name, as the library is one that every other brings along: it should not bring the log along itself.
    void* log = dlopen("liblog.so", RTLD_NOW);
    int (*print)(int, const char*, const char*, ...) = log ? (int (*)(int, const char*, const char*, ...))dlsym(log, "__android_log_print") : 0;
    // 5 is ANDROID_LOG_WARN.
    if (print) print(5, "arm32", "arm32: the app calls %s, which has nothing behind it here", name);
}
