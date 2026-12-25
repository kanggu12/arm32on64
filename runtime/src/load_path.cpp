// Sends an app's loads of its 32-bit libraries by their path to the runtime.
//
// Java loads a library it names by its path (System.load) through libnativeloader, which calls android_dlopen_ext with
// the app's linker namespace, from Android 7 to 17 alike; a 32-bit file fails there in this 64-bit process. An app that
// copies its libraries and loads the copies so never reaches the stand-ins in its library folder, and the runtime never
// starts. Where the bootstrap asks for it (Libraries.redirect: packing found the app made with a toolchain that does this,
// or an earlier start found such copies in its data folder), the address of android_dlopen_ext in libnativeloader's table
// of imports becomes load_by_path's. That calls what was there before, and where it fails for a 32-bit ARM file named as
// one of the app's packed libraries, loads the stand-in of that name from the library folder in its place, in the same
// namespace. ART gets the stand-in's handle and runs its JNI_OnLoad, as for System.loadLibrary, and the runtime starts.
// Nothing else is changed, and nothing is put back: the change ends with the process.
#include "load_path.h"
#include "runtime.h"

#include <android/dlext.h>
#include <atomic>
#include <cstring>
#include <dlfcn.h>
#include <fcntl.h>
#include <jni.h>
#include <link.h>
#include <mutex>
#include <string>
#include <sys/mman.h>
#include <unistd.h>

namespace arm32 {

namespace {

using DlopenExt = void* (*)(const char*, int, const android_dlextinfo*);

// What libnativeloader called before the change: Android's own android_dlopen_ext, or whatever stood in its place.
std::atomic<DlopenExt> g_before{nullptr};
// The app's library folder, where the runtime and the stand-ins are.
std::string g_dir;

// The relocations by which a 64-bit library calls a function of another: through the PLT, or through the GOT.
#if defined(__aarch64__)
constexpr std::uint32_t kJumpSlot = R_AARCH64_JUMP_SLOT, kGlobDat = R_AARCH64_GLOB_DAT;
#else
constexpr std::uint32_t kJumpSlot = R_X86_64_JUMP_SLOT, kGlobDat = R_X86_64_GLOB_DAT;
#endif

// Whether the file at path begins as 32-bit ARM code.
bool arm32_file(const char* path) {
    // Not waiting, should the path be a pipe's.
    const int fd = open(path, O_RDONLY | O_CLOEXEC | O_NONBLOCK);
    if (fd < 0) return false;
    unsigned char header[20];
    const ssize_t n = pread(fd, header, sizeof header, 0);
    close(fd);
    return n > 0 && arm32_elf(header, static_cast<std::size_t>(n));
}

// android_dlopen_ext as libnativeloader calls it from now on.
void* load_by_path(const char* path, int flags, const android_dlextinfo* info) {
    const DlopenExt before = g_before.load();
    void* handle = before(path, flags, info);
    // Loaded, or not a path: as before. A failure leaves dlerror's text as it is, for the caller, which reads it.
    if (handle || !path || path[0] != '/') return handle;
    const char* slash = std::strrchr(path, '/');
    const std::string name = slash + 1;
    // A file of the library folder itself, or one of the runtime's own: there is nowhere else to send it.
    if (name.empty() || name.rfind("libarm32", 0) == 0 || std::string(path, slash) == g_dir) return handle;
    // Only a packed library's name, and only for 32-bit ARM code, which no 64-bit process loads.
    if (access((g_dir + "/libarm32g-" + name).c_str(), F_OK) != 0 || !arm32_file(path)) return handle;
    // The stand-in, in the namespace the app's own load asked for.
    void* proxy = before((g_dir + "/" + name).c_str(), flags, info);
    // Each time, in the log. A stand-in that fails leaves its own text for dlerror.
    if (proxy) log("arm32: %s, loaded by its path, goes through the runtime as %s", path, name.c_str());
    else log("arm32: %s, loaded by its path, could not go through the runtime as %s", path, name.c_str());
    return proxy;
}

// libnativeloader, as the linker lists it: where it was loaded, and its program headers.
struct Loader {
    ElfW(Addr) bias = 0;
    const ElfW(Phdr)* headers = nullptr;
    ElfW(Half) count = 0;
};

// Picks libnativeloader out of the loaded libraries by its file name, whatever its folder: /system/lib64 up to Android
// 10, the ART module's from Android 11 on.
int find_loader(dl_phdr_info* info, std::size_t, void* out) {
    constexpr const char kName[] = "libnativeloader.so";
    const std::size_t want = sizeof kName - 1;
    const std::size_t length = info->dlpi_name ? std::strlen(info->dlpi_name) : 0;
    if (length < want || std::strcmp(info->dlpi_name + length - want, kName) != 0) return 0;
    // That name alone, or after a slash: not libmynativeloader.so.
    if (length > want && info->dlpi_name[length - want - 1] != '/') return 0;
    auto* loader = static_cast<Loader*>(out);
    loader->bias = info->dlpi_addr;
    loader->headers = info->dlpi_phdr;
    loader->count = info->dlpi_phnum;
    return 1;
}

// Has libnativeloader's slots for android_dlopen_ext hold load_by_path; how many hold it.
int redirect() {
    Loader loader;
    if (!dl_iterate_phdr(find_loader, &loader)) return 0;
    const auto page = static_cast<std::uintptr_t>(getpagesize());
    const ElfW(Dyn)* dynamic = nullptr;
    std::uintptr_t relro_start = 0, relro_end = 0;
    for (ElfW(Half) i = 0; i < loader.count; ++i) {
        const ElfW(Phdr)& h = loader.headers[i];
        if (h.p_type == PT_DYNAMIC) dynamic = reinterpret_cast<const ElfW(Dyn)*>(loader.bias + h.p_vaddr);
        // What the linker made read-only once it had filled it in, on whole pages, as it did.
        if (h.p_type == PT_GNU_RELRO) {
            relro_start = (loader.bias + h.p_vaddr) & ~(page - 1);
            relro_end = (loader.bias + h.p_vaddr + h.p_memsz + page - 1) & ~(page - 1);
        }
    }
    if (!dynamic) return 0;
    int holding = 0;
    for (const std::uintptr_t slot : import_slots(loader.bias, dynamic, "android_dlopen_ext", kJumpSlot, kGlobDat)) {
        auto* word = reinterpret_cast<DlopenExt*>(slot);
        const DlopenExt was = __atomic_load_n(word, __ATOMIC_ACQUIRE);
        // Changed by an earlier call already.
        if (was == load_by_path) {
            ++holding;
            continue;
        }
        // What load_by_path calls, set before the slot changes, so that no call finds it empty.
        DlopenExt none = nullptr;
        g_before.compare_exchange_strong(none, was);
        const bool read_only = slot >= relro_start && slot < relro_end;
        void* at = reinterpret_cast<void*>(slot & ~(page - 1));
        if (read_only && mprotect(at, page, PROT_READ | PROT_WRITE) != 0) continue;
        // One aligned word: a thread that calls through it meanwhile takes the old address or the new one.
        __atomic_store_n(word, load_by_path, __ATOMIC_RELEASE);
        if (read_only) mprotect(at, page, PROT_READ);
        ++holding;
    }
    return holding;
}

}  // namespace

}  // namespace arm32

// The bootstrap's Libraries.nativeRedirect: has libnativeloader send loads of the app's 32-bit libraries by their path to
// their stand-ins, from now on in this process; whether it does.
extern "C" JNIEXPORT jboolean JNICALL Java_arm32on64_Libraries_nativeRedirect(JNIEnv*, jclass) {
    using namespace arm32;
    static std::once_flag once;
    static bool done = false;
    std::call_once(once, [] {
        // The runtime is in the app's library folder, as are the stand-ins.
        Dl_info here{};
        dladdr(reinterpret_cast<const void*>(&load_by_path), &here);
        const std::string self = here.dli_fname ? here.dli_fname : "";
        g_dir = self.substr(0, self.rfind('/'));
        done = !g_dir.empty() && redirect() > 0;
        // Said where it cannot: an Android whose loader is not where this looks, or a runtime under a translator.
        if (!done) log("arm32: loads by path cannot go through the runtime here: no libnativeloader.so with android_dlopen_ext");
    });
    return done ? JNI_TRUE : JNI_FALSE;
}

// The bootstrap's Libraries.nativeReached: whether a stand-in has called into the runtime in this process.
extern "C" JNIEXPORT jboolean JNICALL Java_arm32on64_Libraries_nativeReached(JNIEnv*, jclass) {
    return arm32::runtime_reached() ? JNI_TRUE : JNI_FALSE;
}
