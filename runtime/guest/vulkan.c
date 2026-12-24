/* The guest's libvulkan.so, besides its stubs (vk_stubs.S, from tools/gen_vk.py): vkGetInstanceProcAddr and
 * vkGetDeviceProcAddr, which answer with the library's own stub of a command once the host says that it has the command
 * for that instance or device, so that an app gets null for a command that is not there and goes another way, as it does
 * on a phone. The host never looks up a guest symbol. Built without a C library. */

/* One command: its name, and the stub or the function of this library behind it. */
struct vk_entry {
    const char* name;
    void* fn;
};

/* This library's own, which the table names too. */
void* vkGetInstanceProcAddr(void* instance, const char* name);
void* vkGetDeviceProcAddr(void* device, const char* name);

/* vk_entries, sorted by name (generated). */
#include "vk_names.h"

/* The stubs that ask the host (vk_stubs.S): whether it has a command for an instance (0: for none) or a device, and where
 * this library keeps the word below. */
unsigned arm32_vk_present(unsigned handle, const char* name, unsigned device);
void arm32_vk_loaded(volatile unsigned* pending);

/* Set by the host while debug messages for the app's callbacks wait; each stub looks at it after its call, and has them
 * handed over then (arm32_vk_deliver). Not exported: the stubs reach it by their distance to it. */
__attribute__((visibility("hidden"))) volatile unsigned arm32_vk_pending;

/* Tells the host where the word is, once the linker has loaded the library. */
__attribute__((constructor)) static void loaded(void) { arm32_vk_loaded(&arm32_vk_pending); }

/* strcmp, which this library has no C library for. */
static int compare(const char* a, const char* b) {
    while (*a && *a == *b) {
        ++a;
        ++b;
    }
    return (unsigned char)*a - (unsigned char)*b;
}

/* The function of a command by its name, by halves of the sorted table; 0 for a name that is none of the scope's. */
static void* find(const char* name) {
    unsigned low = 0, high = VK_ENTRY_COUNT;
    while (low < high) {
        const unsigned middle = (low + high) / 2;
        const int order = compare(vk_entries[middle].name, name);
        if (order == 0) return vk_entries[middle].fn;
        if (order < 0) low = middle + 1;
        else high = middle;
    }
    return 0;
}

void* vkGetInstanceProcAddr(void* instance, const char* name) {
    if (!name) return 0;
    void* fn = find(name);
    if (!fn) return 0;
    return arm32_vk_present((unsigned)instance, name, 0) ? fn : 0;
}

void* vkGetDeviceProcAddr(void* device, const char* name) {
    if (!name || !device) return 0;
    void* fn = find(name);
    if (!fn) return 0;
    return arm32_vk_present((unsigned)device, name, 1) ? fn : 0;
}
