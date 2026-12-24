/* Vulkan through the runtime's bridge (src/vk_bridge.cpp): a 32-bit program that uses the host's driver, and the same
 * program built for the host, which runtime/test.sh runs too and compares with: the lines that start with "same " must be
 * the same in both, the picture drawn among them, byte for byte. Prints ALL CHECKS PASSED when every check held.
 *
 *   vulkan [--dangling] [--bench]
 *
 * It covers the loader's commands and its lists, an instance with an extension, physical devices (the same handles
 * twice), properties whose guest layout differs (a size_t in VkPhysicalDeviceLimits), a pNext chain out with a struct no
 * driver knows in its middle, and one in (vkCreateDevice), queues, buffers, device memory mapped into the guest (written
 * and read by the guest's own code, at an offset, again after an unmap), command buffers recorded on four threads at
 * once, a barrier, a submit and a fence, a drawing (a pipeline with a specialization constant, a render pass, a
 * descriptor set, a push constant) read back, the debug messengers of both debug extensions where the host has them (one
 * with a callback that calls Vulkan), and, with --dangling, pointers the specification lets an app leave dangling where
 * they are not used, never mapped or stale (memory the app has, with garbage there), and a pipeline that rasterizes
 * nothing with its unused states stale (a driver that reads them all the same, as the emulator's does, ends there
 * natively too). With --bench it also times calls. */
#include <vulkan/vulkan.h>

#include <pthread.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "vulkan_shaders.h"

static int failures;
#define CHECK(cond, ...)                                   \
    do {                                                   \
        if (!(cond)) {                                     \
            printf("FAIL line %d: %s: ", __LINE__, #cond); \
            printf(__VA_ARGS__);                           \
            printf("\n");                                  \
            ++failures;                                    \
        }                                                  \
    } while (0)

static double now(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return ts.tv_sec + ts.tv_nsec * 1e-9;
}

static int power_of_two(uint64_t v) { return v && !(v & (v - 1)); }

/* FNV-1a of some bytes: the picture's in one number, the same for the same bytes on any machine. */
static uint32_t fnv(const void* data, size_t n) {
    uint32_t h = 2166136261u;
    for (size_t i = 0; i < n; ++i) h = (h ^ ((const uint8_t*)data)[i]) * 16777619u;
    return h;
}

/* A struct of a type no driver knows, in the middle of a chain. */
struct unknown {
    VkStructureType sType;
    void* pNext;
    uint32_t payload[4];
};

static uint32_t memory_type(const VkPhysicalDeviceMemoryProperties* mp, uint32_t bits, VkMemoryPropertyFlags want) {
    for (uint32_t i = 0; i < mp->memoryTypeCount; ++i) {
        if ((bits & (1u << i)) && (mp->memoryTypes[i].propertyFlags & want) == want) return i;
    }
    return UINT32_MAX;
}

/* The bytes of the guest's address space lent to Vulkan mappings: the runtime names them so in the guest's
 * /proc/self/maps; built for the host, there is no such line, and none are counted. */
static unsigned long long lent_bytes(void) {
    FILE* f = fopen("/proc/self/maps", "r");
    unsigned long long total = 0, from, to;
    char line[512];
    while (f && fgets(line, sizeof line, f)) {
        if (strstr(line, "[vulkan memory]") && sscanf(line, "%llx-%llx", &from, &to) == 2) total += to - from;
    }
    if (f) fclose(f);
    return total;
}

/* What a debug callback saw, and on which thread. */
static struct {
    int utils, report;
    char text[256];
    uint64_t object;
    uint32_t severity, object_count;
    pthread_t thread;
    void* user;
} seen;

static VKAPI_ATTR VkBool32 VKAPI_CALL on_utils(VkDebugUtilsMessageSeverityFlagBitsEXT severity, VkDebugUtilsMessageTypeFlagsEXT types,
                                               const VkDebugUtilsMessengerCallbackDataEXT* data, void* user) {
    (void)types;
    /* The loader's own messages about the instance come too: only the test's message counts. */
    if (!data || !data->pMessage || strncmp(data->pMessage, "from the test", 13)) return VK_FALSE;
    seen.utils++;
    snprintf(seen.text, sizeof seen.text, "%s", data->pMessage);
    seen.severity = severity;
    seen.object_count = data->objectCount;
    seen.object = data->objectCount ? data->pObjects[0].objectHandle : 0;
    seen.thread = pthread_self();
    seen.user = user;
    return VK_FALSE;
}

static VKAPI_ATTR VkBool32 VKAPI_CALL on_report(VkDebugReportFlagsEXT flags, VkDebugReportObjectTypeEXT type, uint64_t object,
                                                size_t location, int32_t code, const char* prefix, const char* text, void* user) {
    (void)flags, (void)type, (void)prefix;
    if (!text || strncmp(text, "from the test", 13)) return VK_FALSE;
    seen.report++;
    seen.object = object;
    seen.severity = (uint32_t)location + (uint32_t)code;
    seen.user = user;
    return VK_FALSE;
}

/* A callback that calls Vulkan, whose call raises a message of its own, longer than any before: the message the callback
 * was given stays as it was while the inner one is handed over and after. */
static PFN_vkSubmitDebugUtilsMessageEXT nested_submit;
static VkInstance nested_instance;
static char nested_text[70000];
static struct {
    int outer, inner, kept;
} nested;

static VKAPI_ATTR VkBool32 VKAPI_CALL on_nested(VkDebugUtilsMessageSeverityFlagBitsEXT severity, VkDebugUtilsMessageTypeFlagsEXT types,
                                                const VkDebugUtilsMessengerCallbackDataEXT* data, void* user) {
    (void)severity, (void)types, (void)user;
    if (!data || !data->pMessage) return VK_FALSE;
    if (!strcmp(data->pMessage, "from the test: outer")) {
        nested.outer++;
        VkDebugUtilsMessengerCallbackDataEXT inner = {VK_STRUCTURE_TYPE_DEBUG_UTILS_MESSENGER_CALLBACK_DATA_EXT, NULL, 0, "inner", 8, nested_text};
        nested_submit(nested_instance, VK_DEBUG_UTILS_MESSAGE_SEVERITY_WARNING_BIT_EXT, VK_DEBUG_UTILS_MESSAGE_TYPE_GENERAL_BIT_EXT, &inner);
        nested.kept = !strcmp(data->pMessage, "from the test: outer") && data->pMessageIdName && !strcmp(data->pMessageIdName, "outer");
    } else if (!strncmp(data->pMessage, "from the test: inner", 20) && strlen(data->pMessage) == sizeof nested_text - 1) {
        nested.inner++;
    }
    return VK_FALSE;
}

/* Four threads record into command buffers of their own pools at once: the bridge's handles are looked up without a
 * lock, and each thread has scratch memory of its own. */
struct recorder {
    VkDevice device;
    uint32_t family;
    VkBuffer buffer;
    uint32_t index;
    VkCommandPool pool;
    VkCommandBuffer cb;
    int ok;
};

static void* record(void* arg) {
    struct recorder* r = arg;
    VkCommandPoolCreateInfo pool_info = {VK_STRUCTURE_TYPE_COMMAND_POOL_CREATE_INFO, NULL, 0, r->family};
    VkCommandBufferAllocateInfo cb_info = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_ALLOCATE_INFO, NULL, VK_NULL_HANDLE, VK_COMMAND_BUFFER_LEVEL_PRIMARY, 1};
    VkCommandBufferBeginInfo begin = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO, NULL, VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT, NULL};
    if (vkCreateCommandPool(r->device, &pool_info, NULL, &r->pool) != VK_SUCCESS) return NULL;
    cb_info.commandPool = r->pool;
    if (vkAllocateCommandBuffers(r->device, &cb_info, &r->cb) != VK_SUCCESS || vkBeginCommandBuffer(r->cb, &begin) != VK_SUCCESS) return NULL;
    /* Each thread's own 4 KB of the buffer, filled word by word over many calls: the last one wins. */
    for (uint32_t i = 0; i < 20000; ++i) vkCmdFillBuffer(r->cb, r->buffer, r->index * 4096 + (i % 1024) * 4, 4, r->index * 1000000u + i);
    r->ok = vkEndCommandBuffer(r->cb) == VK_SUCCESS;
    return NULL;
}

/* Four recorders into four pools, their threads at once or one after another, their work submitted together: how many of
 * the 4096 words of b hold what each recorded last. */
static uint32_t four_recorders(VkDevice device, uint32_t family, VkBuffer b, VkQueue queue, VkFence fence, const uint32_t* rb, int at_once, int* all) {
    struct recorder rec[4];
    pthread_t threads[4];
    for (uint32_t i = 0; i < 4; ++i) {
        rec[i] = (struct recorder){device, family, b, i, VK_NULL_HANDLE, VK_NULL_HANDLE, 0};
        pthread_create(&threads[i], NULL, record, &rec[i]);
        if (!at_once) pthread_join(threads[i], NULL);
    }
    VkCommandBuffer recorded[4];
    *all = 1;
    for (uint32_t i = 0; i < 4; ++i) {
        if (at_once) pthread_join(threads[i], NULL);
        *all &= rec[i].ok;
        recorded[i] = rec[i].cb;
    }
    VkSubmitInfo four = {VK_STRUCTURE_TYPE_SUBMIT_INFO, NULL, 0, NULL, NULL, 4, recorded, 0, NULL};
    uint32_t right = 0;
    if (*all && vkResetFences(device, 1, &fence) == VK_SUCCESS && vkQueueSubmit(queue, 1, &four, fence) == VK_SUCCESS &&
        vkWaitForFences(device, 1, &fence, VK_TRUE, 5000000000ull) == VK_SUCCESS) {
        for (uint32_t t = 0; rb && t < 4; ++t) {
            for (uint32_t w = 0; w < 1024; ++w) {
                /* The last i below 20000 with i % 1024 == w. */
                const uint32_t last = (20000 - 1 - w) / 1024 * 1024 + w;
                right += rb[t * 1024 + w] == t * 1000000u + last;
            }
        }
    }
    for (uint32_t i = 0; i < 4; ++i) vkDestroyCommandPool(device, rec[i].pool, NULL);
    return right;
}

int main(int argc, char** argv) {
    int bench = 0, dangling_ok = 0, lost_at_once_ok = 0;
    for (int i = 1; i < argc; ++i) {
        if (!strcmp(argv[i], "--bench")) bench = 1;
        if (!strcmp(argv[i], "--dangling")) dangling_ok = 1;
        /* Given to the guest where the host's own program found its driver losing work recorded at once (runtime/test.sh). */
        if (!strcmp(argv[i], "--driver-loses-work-at-once")) lost_at_once_ok = 1;
    }
    setvbuf(stdout, NULL, _IONBF, 0);
    /* A pointer never mapped, where the specification lets one dangle; null without --dangling. */
    const void* dangling = dangling_ok ? (const void*)(uintptr_t)0x1000 : NULL;
    /* A stale one: memory the app has, as old stack contents are, with garbage there and a pNext that points at nothing,
     * which no struct that is not used may be followed to; null without --dangling. */
    static uint64_t stale_bytes[32];
    memset(stale_bytes, 0x11, sizeof stale_bytes);
    const void* nothing = (const void*)(uintptr_t)0x1000;
    memcpy((char*)stale_bytes + offsetof(VkBaseInStructure, pNext), &nothing, sizeof nothing);
    const void* stale = dangling_ok ? (const void*)stale_bytes : NULL;
    printf("pointer size %u\n", (unsigned)sizeof(void*));

    /* The loader. */
    PFN_vkEnumerateInstanceVersion version_fn = (PFN_vkEnumerateInstanceVersion)vkGetInstanceProcAddr(NULL, "vkEnumerateInstanceVersion");
    CHECK(version_fn != NULL, "no vkEnumerateInstanceVersion");
    CHECK(vkGetInstanceProcAddr(NULL, "vkNoSuchCommand") == NULL, "a command that is not there");
    uint32_t version = 0;
    if (version_fn) version_fn(&version);
    printf("instance version %u.%u.%u\n", VK_VERSION_MAJOR(version), VK_VERSION_MINOR(version), VK_VERSION_PATCH(version));
    CHECK(version >= VK_API_VERSION_1_1, "version %#x", version);
    /* The bridge says at most the version it was generated for (1.3); a host's own loader may be newer, Android 17's is 1.4. */
    if (sizeof(void*) == 4) CHECK(VK_VERSION_MINOR(version) <= 3, "version %#x", version);
    uint32_t layers = 99;
    CHECK(vkEnumerateInstanceLayerProperties(&layers, NULL) == VK_SUCCESS, "layers");
    printf("instance layers: %u\n", layers);
    uint32_t n = 0;
    CHECK(vkEnumerateInstanceExtensionProperties(NULL, &n, NULL) == VK_SUCCESS, "count");
    VkExtensionProperties* ext = calloc(n + 1, sizeof *ext);
    uint32_t got = n;
    CHECK(vkEnumerateInstanceExtensionProperties(NULL, &got, ext) == VK_SUCCESS, "list");
    int has_props2 = 0, has_utils = 0, has_report = 0;
    printf("instance extensions: %u:", got);
    for (uint32_t i = 0; i < got; ++i) {
        printf(" %s", ext[i].extensionName);
        has_props2 |= !strcmp(ext[i].extensionName, "VK_KHR_get_physical_device_properties2");
        has_utils |= !strcmp(ext[i].extensionName, "VK_EXT_debug_utils");
        has_report |= !strcmp(ext[i].extensionName, "VK_EXT_debug_report");
    }
    printf("\n");
    if (n > 1) {
        uint32_t fewer = 1;
        CHECK(vkEnumerateInstanceExtensionProperties(NULL, &fewer, ext) == VK_INCOMPLETE && fewer == 1, "fewer: %u", fewer);
    }

    /* An instance, with the debug extensions where they are there, and a messenger in its chain. */
    VkApplicationInfo app = {VK_STRUCTURE_TYPE_APPLICATION_INFO, NULL, "vulkan test", 1, "none", 1, VK_API_VERSION_1_1};
    const char* names[3];
    uint32_t asked = 0;
    if (has_props2) names[asked++] = "VK_KHR_get_physical_device_properties2";
    if (has_utils) names[asked++] = "VK_EXT_debug_utils";
    if (has_report) names[asked++] = "VK_EXT_debug_report";
    VkDebugUtilsMessengerCreateInfoEXT chained = {VK_STRUCTURE_TYPE_DEBUG_UTILS_MESSENGER_CREATE_INFO_EXT, NULL, 0,
                                                  VK_DEBUG_UTILS_MESSAGE_SEVERITY_ERROR_BIT_EXT, VK_DEBUG_UTILS_MESSAGE_TYPE_GENERAL_BIT_EXT,
                                                  on_utils, NULL};
    VkInstanceCreateInfo info = {VK_STRUCTURE_TYPE_INSTANCE_CREATE_INFO, has_utils ? &chained : NULL, 0, &app, 0, NULL, asked, names};
    VkInstance instance = VK_NULL_HANDLE;
    /* An extension nobody offers: refused, as the loader refuses it. */
    const char* nonsense[] = {"VK_EXT_no_such_extension"};
    VkInstanceCreateInfo wrong = {VK_STRUCTURE_TYPE_INSTANCE_CREATE_INFO, NULL, 0, &app, 0, NULL, 1, nonsense};
    CHECK(vkCreateInstance(&wrong, NULL, &instance) == VK_ERROR_EXTENSION_NOT_PRESENT, "an extension that is not there");
    VkResult r = vkCreateInstance(&info, NULL, &instance);
    if (r == VK_ERROR_INCOMPATIBLE_DRIVER) {
        /* A device without Vulkan, as runtime/test.sh expects on it. */
        printf("no Vulkan driver here\n");
        return 3;
    }
    CHECK(r == VK_SUCCESS && instance, "vkCreateInstance %d", r);
    if (r != VK_SUCCESS) return 1;

    /* Physical devices, twice: the same handles. An Android whose loader makes an instance without a driver has none. */
    uint32_t gpus_n = 0;
    CHECK(vkEnumeratePhysicalDevices(instance, &gpus_n, NULL) == VK_SUCCESS, "physical devices");
    if (gpus_n == 0) {
        printf("no Vulkan driver here: the instance has no GPU\n");
        vkDestroyInstance(instance, NULL);
        return failures ? 1 : 3;
    }
    VkPhysicalDevice gpus[8], again[8];
    if (gpus_n > 8) gpus_n = 8;
    uint32_t again_n = gpus_n;
    CHECK(vkEnumeratePhysicalDevices(instance, &gpus_n, gpus) >= 0, "list");
    CHECK(vkEnumeratePhysicalDevices(instance, &again_n, again) >= 0 && again[0] == gpus[0], "not the same handle");
    VkPhysicalDevice gpu = gpus[0];

    /* Properties: VkPhysicalDeviceLimits has a size_t, so everything after it moves in the guest. */
    VkPhysicalDeviceProperties props;
    memset(&props, 0xee, sizeof props);
    vkGetPhysicalDeviceProperties(gpu, &props);
    const VkPhysicalDeviceLimits* l = &props.limits;
    printf("device: %s, api %u.%u.%u, vendor %#x, type %d\n", props.deviceName, VK_VERSION_MAJOR(props.apiVersion),
           VK_VERSION_MINOR(props.apiVersion), VK_VERSION_PATCH(props.apiVersion), props.vendorID, props.deviceType);
    /* What both runs must see alike, the members after the size_t among them. */
    printf("same device %s %#x %#x %d %u %u %zu %llu %llu %.2f %.1f-%.1f %.3f %u %u\n", props.deviceName, props.vendorID, props.deviceID,
           props.deviceType, fnv(props.pipelineCacheUUID, VK_UUID_SIZE), l->maxImageDimension2D, l->minMemoryMapAlignment,
           (unsigned long long)l->minTexelBufferOffsetAlignment, (unsigned long long)l->nonCoherentAtomSize, l->maxSamplerAnisotropy,
           l->pointSizeRange[0], l->pointSizeRange[1], l->timestampPeriod, l->maxColorAttachments,
           props.sparseProperties.residencyStandard2DBlockShape);
    if (sizeof(void*) == 4) CHECK(VK_VERSION_MINOR(props.apiVersion) <= 3, "api %#x", props.apiVersion);
    CHECK(strlen(props.deviceName) > 0 && strlen(props.deviceName) < 256, "name");
    CHECK(l->maxImageDimension2D >= 4096, "%u", l->maxImageDimension2D);
    CHECK(power_of_two(l->minMemoryMapAlignment) && l->minMemoryMapAlignment >= 64, "%zu", l->minMemoryMapAlignment);
    CHECK(power_of_two(l->nonCoherentAtomSize) && l->nonCoherentAtomSize <= 256, "%llu", (unsigned long long)l->nonCoherentAtomSize);
    CHECK(l->pointSizeRange[0] <= 1.0f && l->pointSizeRange[1] >= 1.0f, "points");
    CHECK(props.sparseProperties.residencyStandard2DBlockShape <= 1, "a VkBool32 after the limits");

    /* The same through vkGetPhysicalDeviceProperties2, a chain out: one struct the bridge does not know between two it does. */
    PFN_vkGetPhysicalDeviceProperties2 props2_fn = (PFN_vkGetPhysicalDeviceProperties2)vkGetInstanceProcAddr(instance, "vkGetPhysicalDeviceProperties2");
    CHECK(props2_fn != NULL, "no vkGetPhysicalDeviceProperties2");
    VkPhysicalDeviceIDProperties id = {VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_ID_PROPERTIES};
    struct unknown unknown = {(VkStructureType)0x7fff1234, &id, {1, 2, 3, 4}};
    VkPhysicalDeviceMaintenance3Properties m3 = {VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_MAINTENANCE_3_PROPERTIES, &unknown};
    /* Filled as props was before its call, so that the padding between members, which nobody writes, is the same. */
    VkPhysicalDeviceProperties2 p2;
    memset(&p2, 0xee, sizeof p2);
    p2.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PROPERTIES_2;
    p2.pNext = &m3;
    if (props2_fn) props2_fn(gpu, &p2);
    /* Byte for byte in the guest, where the bridge writes the members alone. A host's driver may write the padding too,
     * as the emulator's of Android 17 does (byte 292, before the limits): there it says nothing of the bridge. */
    size_t first = 0;
    while (first < sizeof props && ((const unsigned char*)&p2.properties)[first] == ((const unsigned char*)&props)[first]) ++first;
    if (sizeof(void*) == 4) CHECK(first == sizeof props, "properties2 differ from properties at byte %zu of %zu", first, sizeof props);
    CHECK(m3.maxMemoryAllocationSize > 0 && m3.maxPerSetDescriptors > 0, "maintenance3: %llu", (unsigned long long)m3.maxMemoryAllocationSize);
    CHECK(unknown.pNext == &id && unknown.payload[0] == 1 && unknown.payload[3] == 4, "the unknown struct was changed");
    /* The same UUID asked for without the unknown struct, which both sides print: the emulator's driver of Android 17
     * stops at a struct it does not know, where the bridge leaves it out and fills what follows. */
    VkPhysicalDeviceIDProperties id_alone = {VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_ID_PROPERTIES};
    VkPhysicalDeviceProperties2 p2_alone = {VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PROPERTIES_2, &id_alone};
    if (props2_fn) props2_fn(gpu, &p2_alone);
    /* Android 17's emulator driver gives a UUID of zeros: whatever it is, the same in the guest. */
    if (sizeof(void*) == 4) CHECK(!memcmp(id.deviceUUID, id_alone.deviceUUID, VK_UUID_SIZE), "no device UUID after the unknown struct");
    printf("same uuid %u\n", fnv(id_alone.deviceUUID, VK_UUID_SIZE));
    printf("maintenance3: maxMemoryAllocationSize %llu maxPerSetDescriptors %u\n", (unsigned long long)m3.maxMemoryAllocationSize,
           m3.maxPerSetDescriptors);

    /* Features through a chain, given back to vkCreateDevice: a chain in. */
    PFN_vkGetPhysicalDeviceFeatures2 features2_fn = (PFN_vkGetPhysicalDeviceFeatures2)vkGetInstanceProcAddr(instance, "vkGetPhysicalDeviceFeatures2");
    VkPhysicalDevice16BitStorageFeatures storage16 = {VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_16BIT_STORAGE_FEATURES};
    VkPhysicalDeviceFeatures2 f2 = {VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_FEATURES_2, &storage16};
    if (features2_fn) features2_fn(gpu, &f2);
    printf("same features %u %u %u\n", f2.features.robustBufferAccess, f2.features.samplerAnisotropy, storage16.storageBuffer16BitAccess);

    uint32_t families = 0;
    vkGetPhysicalDeviceQueueFamilyProperties(gpu, &families, NULL);
    VkQueueFamilyProperties qf[16];
    if (families > 16) families = 16;
    vkGetPhysicalDeviceQueueFamilyProperties(gpu, &families, qf);
    uint32_t family = UINT32_MAX;
    for (uint32_t i = 0; i < families; ++i) {
        if (qf[i].queueFlags & VK_QUEUE_GRAPHICS_BIT) {
            family = i;
            break;
        }
    }
    CHECK(family != UINT32_MAX, "no queue family that draws");
    if (family == UINT32_MAX) return 1;
    VkPhysicalDeviceMemoryProperties mp;
    vkGetPhysicalDeviceMemoryProperties(gpu, &mp);
    printf("memory: %u types, %u heaps, heap 0 %llu MB\n", mp.memoryTypeCount, mp.memoryHeapCount,
           (unsigned long long)(mp.memoryHeaps[0].size >> 20));
    /* In the guest no heap is larger than a 32-bit app can map (vk_bridge.h, kVkMostHeap). */
    if (sizeof(void*) == 4) {
        for (uint32_t i = 0; i < mp.memoryHeapCount; ++i) CHECK(mp.memoryHeaps[i].size <= (2ull << 30), "heap %u: %llu", i, (unsigned long long)mp.memoryHeaps[i].size);
        CHECK(m3.maxMemoryAllocationSize <= (2ull << 30), "the largest allocation: %llu", (unsigned long long)m3.maxMemoryAllocationSize);
    }

    /* A device, with the features chained in and pEnabledFeatures null. */
    float priority = 1.0f;
    VkDeviceQueueCreateInfo queue_info = {VK_STRUCTURE_TYPE_DEVICE_QUEUE_CREATE_INFO, NULL, 0, family, 1, &priority};
    storage16.pNext = NULL;
    VkDeviceCreateInfo device_info = {VK_STRUCTURE_TYPE_DEVICE_CREATE_INFO, &storage16, 0, 1, &queue_info, 0, NULL, 0, NULL, NULL};
    VkDevice device = VK_NULL_HANDLE;
    r = vkCreateDevice(gpu, &device_info, NULL, &device);
    CHECK(r == VK_SUCCESS && device, "vkCreateDevice %d", r);
    if (r != VK_SUCCESS) return 1;
    VkQueue queue = VK_NULL_HANDLE, queue2 = VK_NULL_HANDLE;
    vkGetDeviceQueue(device, family, 0, &queue);
    vkGetDeviceQueue(device, family, 0, &queue2);
    /* Some drivers give a new handle of the same queue each time (the emulator's does): both must be there, and through
     * the bridge (in the guest) they are one, also by vkGetDeviceQueue2. */
    CHECK(queue && queue2, "queues %p %p", (void*)queue, (void*)queue2);
    VkDeviceQueueInfo2 queue_info2 = {VK_STRUCTURE_TYPE_DEVICE_QUEUE_INFO_2, NULL, 0, family, 0};
    VkQueue queue3 = VK_NULL_HANDLE;
    /* Vulkan 1.1's, which Android's library exports from Android 9 on: by its address, as an app for older ones takes it. */
    /* In the guest alone: Android 11's emulator driver dies in its own vkGetDeviceQueue2, which the bridge does not call
     * for a queue without flags. */
    PFN_vkGetDeviceQueue2 queue2_fn = (PFN_vkGetDeviceQueue2)vkGetDeviceProcAddr(device, "vkGetDeviceQueue2");
    if (sizeof(void*) == 4) {
        if (queue2_fn) queue2_fn(device, &queue_info2, &queue3);
        CHECK(queue3 != VK_NULL_HANDLE, "a queue by vkGetDeviceQueue2");
        CHECK(queue == queue2 && queue == queue3, "one handle for one queue: %p %p %p", (void*)queue, (void*)queue2, (void*)queue3);
    }
    CHECK(vkGetDeviceProcAddr(device, "vkCmdFillBuffer") != NULL, "no vkCmdFillBuffer for the device");
    CHECK(vkGetDeviceProcAddr(device, "vkNoSuchCommand") == NULL, "a device command that is not there");
    /* A device extension's command, without the extension: not there. */
    CHECK(vkGetDeviceProcAddr(device, "vkCreateSwapchainKHR") == NULL, "a command of an extension the device was not made with");

    /* The debug messengers: one made for itself, and the one of the instance's chain, each with a message of the app's own
     * that names the device. The callbacks run in the app's code, on the thread that sent the message, by the time the
     * call returns. */
    if (has_utils) {
        PFN_vkCreateDebugUtilsMessengerEXT create = (PFN_vkCreateDebugUtilsMessengerEXT)vkGetInstanceProcAddr(instance, "vkCreateDebugUtilsMessengerEXT");
        PFN_vkDestroyDebugUtilsMessengerEXT destroy = (PFN_vkDestroyDebugUtilsMessengerEXT)vkGetInstanceProcAddr(instance, "vkDestroyDebugUtilsMessengerEXT");
        PFN_vkSubmitDebugUtilsMessageEXT submit = (PFN_vkSubmitDebugUtilsMessageEXT)vkGetInstanceProcAddr(instance, "vkSubmitDebugUtilsMessageEXT");
        CHECK(create && destroy && submit, "debug utils commands");
        VkDebugUtilsMessengerCreateInfoEXT mi = {VK_STRUCTURE_TYPE_DEBUG_UTILS_MESSENGER_CREATE_INFO_EXT, NULL, 0,
                                                 VK_DEBUG_UTILS_MESSAGE_SEVERITY_WARNING_BIT_EXT | VK_DEBUG_UTILS_MESSAGE_SEVERITY_ERROR_BIT_EXT,
                                                 VK_DEBUG_UTILS_MESSAGE_TYPE_GENERAL_BIT_EXT, on_utils, (void*)&seen};
        VkDebugUtilsMessengerEXT messenger = VK_NULL_HANDLE;
        CHECK(create && create(instance, &mi, NULL, &messenger) == VK_SUCCESS && messenger, "a messenger");
        VkDebugUtilsObjectNameInfoEXT object = {VK_STRUCTURE_TYPE_DEBUG_UTILS_OBJECT_NAME_INFO_EXT, NULL, VK_OBJECT_TYPE_DEVICE,
                                                (uint64_t)(uintptr_t)device, "the device"};
        VkDebugUtilsMessengerCallbackDataEXT data = {VK_STRUCTURE_TYPE_DEBUG_UTILS_MESSENGER_CALLBACK_DATA_EXT, NULL, 0, "test", 7,
                                                     "from the test: a warning", 0, NULL, 0, NULL, 1, &object};
        memset(&seen, 0, sizeof seen);
        if (submit) submit(instance, VK_DEBUG_UTILS_MESSAGE_SEVERITY_WARNING_BIT_EXT, VK_DEBUG_UTILS_MESSAGE_TYPE_GENERAL_BIT_EXT, &data);
        CHECK(seen.utils == 1 && !strcmp(seen.text, "from the test: a warning"), "the messenger's callback: %d, %s", seen.utils, seen.text);
        CHECK(seen.object_count == 1 && seen.object == (uint64_t)(uintptr_t)device, "the object: %llx", (unsigned long long)seen.object);
        CHECK(seen.user == &seen && pthread_equal(seen.thread, pthread_self()), "its user data and thread");
        data.pMessage = "from the test: an error";
        memset(&seen, 0, sizeof seen);
        if (submit) submit(instance, VK_DEBUG_UTILS_MESSAGE_SEVERITY_ERROR_BIT_EXT, VK_DEBUG_UTILS_MESSAGE_TYPE_GENERAL_BIT_EXT, &data);
        /* The messenger takes errors too; the one of the instance's chain is for the instance's creation alone. */
        CHECK(seen.utils == 1 && seen.severity == VK_DEBUG_UTILS_MESSAGE_SEVERITY_ERROR_BIT_EXT, "the callback of an error: %d", seen.utils);
        if (destroy) destroy(instance, messenger, NULL);
        memset(&seen, 0, sizeof seen);
        if (submit) submit(instance, VK_DEBUG_UTILS_MESSAGE_SEVERITY_WARNING_BIT_EXT, VK_DEBUG_UTILS_MESSAGE_TYPE_GENERAL_BIT_EXT, &data);
        CHECK(seen.utils == 0, "a warning after the messenger went: %d", seen.utils);
        printf("debug utils: messages reached the callbacks\n");
        /* A callback that calls Vulkan, with a message of that call handed over inside it (on_nested). The specification
         * forbids Vulkan calls in a callback, and neither Android's loader nor the desktop's returns from one made there:
         * the program built for the host would wait for ever. Only the guest tries it, where the bridge hands messages
         * over after the driver's call returned, so that an app that does it anyway keeps its messages whole. */
        if (sizeof(void*) == 4) {
            mi.pfnUserCallback = on_nested;
            mi.pUserData = NULL;
            CHECK(create && create(instance, &mi, NULL, &messenger) == VK_SUCCESS && messenger, "a messenger for a callback that calls Vulkan");
            memset(nested_text, 'x', sizeof nested_text - 1);
            memcpy(nested_text, "from the test: inner", 20);
            nested_submit = submit;
            nested_instance = instance;
            VkDebugUtilsMessengerCallbackDataEXT outer = {VK_STRUCTURE_TYPE_DEBUG_UTILS_MESSENGER_CALLBACK_DATA_EXT, NULL, 0, "outer", 9,
                                                          "from the test: outer"};
            if (submit) submit(instance, VK_DEBUG_UTILS_MESSAGE_SEVERITY_WARNING_BIT_EXT, VK_DEBUG_UTILS_MESSAGE_TYPE_GENERAL_BIT_EXT, &outer);
            CHECK(nested.outer == 1 && nested.inner == 1 && nested.kept, "a message inside a callback: outer %d, inner %d, kept %d", nested.outer,
                  nested.inner, nested.kept);
            if (destroy) destroy(instance, messenger, NULL);
            printf("debug utils: a callback's own call had its message handed over inside it\n");
        }
    }
    if (has_report) {
        PFN_vkCreateDebugReportCallbackEXT create = (PFN_vkCreateDebugReportCallbackEXT)vkGetInstanceProcAddr(instance, "vkCreateDebugReportCallbackEXT");
        PFN_vkDestroyDebugReportCallbackEXT destroy = (PFN_vkDestroyDebugReportCallbackEXT)vkGetInstanceProcAddr(instance, "vkDestroyDebugReportCallbackEXT");
        PFN_vkDebugReportMessageEXT message = (PFN_vkDebugReportMessageEXT)vkGetInstanceProcAddr(instance, "vkDebugReportMessageEXT");
        CHECK(create && destroy && message, "debug report commands");
        VkDebugReportCallbackCreateInfoEXT ci = {VK_STRUCTURE_TYPE_DEBUG_REPORT_CALLBACK_CREATE_INFO_EXT, NULL, VK_DEBUG_REPORT_WARNING_BIT_EXT,
                                                 on_report, (void*)&seen};
        VkDebugReportCallbackEXT callback = VK_NULL_HANDLE;
        CHECK(create && create(instance, &ci, NULL, &callback) == VK_SUCCESS && callback, "a report callback");
        memset(&seen, 0, sizeof seen);
        if (message) message(instance, VK_DEBUG_REPORT_WARNING_BIT_EXT, VK_DEBUG_REPORT_OBJECT_TYPE_DEVICE_EXT, (uint64_t)(uintptr_t)device, 40, 2, "test",
                             "from the test: a report");
        /* At least once: a desktop loader hands it to the callback again through each of its layers. */
        CHECK(seen.report >= 1 && seen.object == (uint64_t)(uintptr_t)device && seen.severity == 42 && seen.user == &seen, "the report: %d", seen.report);
        if (destroy) destroy(instance, callback, NULL);
        printf("debug report: the message reached the callback\n");
    }

    /* Two buffers of 1 MB in memory the host sees. pQueueFamilyIndices is ignored with VK_SHARING_MODE_EXCLUSIVE. */
    const VkDeviceSize size = 1 << 20;
    VkBufferCreateInfo buffer_info = {VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO, NULL, 0, size,
                                      VK_BUFFER_USAGE_TRANSFER_SRC_BIT | VK_BUFFER_USAGE_TRANSFER_DST_BIT, VK_SHARING_MODE_EXCLUSIVE, 0, dangling};
    VkBuffer a = VK_NULL_HANDLE, b = VK_NULL_HANDLE;
    CHECK(vkCreateBuffer(device, &buffer_info, NULL, &a) == VK_SUCCESS, "buffer a");
    CHECK(vkCreateBuffer(device, &buffer_info, NULL, &b) == VK_SUCCESS, "buffer b");
    VkMemoryRequirements req;
    vkGetBufferMemoryRequirements(device, a, &req);
    const uint32_t type = memory_type(&mp, req.memoryTypeBits, VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    CHECK(type != UINT32_MAX, "no host-visible memory");
    VkMemoryAllocateInfo alloc = {VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO, NULL, req.size, type};
    VkDeviceMemory ma = VK_NULL_HANDLE, mb = VK_NULL_HANDLE;
    CHECK(vkAllocateMemory(device, &alloc, NULL, &ma) == VK_SUCCESS, "memory a");
    CHECK(vkAllocateMemory(device, &alloc, NULL, &mb) == VK_SUCCESS, "memory b");
    CHECK(vkBindBufferMemory(device, a, ma, 0) == VK_SUCCESS, "bind a");
    CHECK(vkBindBufferMemory(device, b, mb, 0) == VK_SUCCESS, "bind b");

    /* Map a, write it with the program's own code, unmap, map again and read it back. */
    void* pa = NULL;
    CHECK(vkMapMemory(device, ma, 0, VK_WHOLE_SIZE, 0, &pa) == VK_SUCCESS && pa, "map a");
    printf("mapped at %p\n", pa);
    CHECK(((uintptr_t)pa % l->minMemoryMapAlignment) == 0, "alignment of %p", pa);
    uint32_t* wa = pa;
    for (uint32_t i = 0; i < size / 4; ++i) wa[i] = i * 2654435761u;
    vkUnmapMemory(device, ma);
    CHECK(vkMapMemory(device, ma, 0, VK_WHOLE_SIZE, 0, &pa) == VK_SUCCESS && pa, "map a again");
    wa = pa;
    uint32_t wrong_words = 0;
    for (uint32_t i = 0; i < size / 4; ++i) wrong_words += wa[i] != i * 2654435761u;
    CHECK(wrong_words == 0, "%u words differ after a second map", wrong_words);
    vkUnmapMemory(device, ma);
    /* At an offset: the pointer is the byte at that offset. */
    void* at = NULL;
    CHECK(vkMapMemory(device, ma, 65536 + 256, 1024, 0, &at) == VK_SUCCESS && at, "map at an offset");
    if (at) CHECK(*(uint32_t*)at == ((65536 + 256) / 4) * 2654435761u, "the word at the offset: %#x", *(uint32_t*)at);
    vkUnmapMemory(device, ma);
    /* A large allocation gives its room in the guest's address space back at its unmap, as a 32-bit driver does, where a
     * small one like a stays lent from one map to the next (lent_bytes: none built for the host). */
    {
        const VkDeviceSize big_size = (VkDeviceSize)32 << 20;
        VkMemoryAllocateInfo big_alloc = {VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO, NULL, big_size, type};
        VkDeviceMemory big = VK_NULL_HANDLE;
        void* pbig = NULL;
        CHECK(vkAllocateMemory(device, &big_alloc, NULL, &big) == VK_SUCCESS && big, "32 MB of memory");
        CHECK(big && vkMapMemory(device, big, 0, VK_WHOLE_SIZE, 0, &pbig) == VK_SUCCESS && pbig, "map 32 MB");
        if (pbig) ((volatile uint8_t*)pbig)[big_size - 1] = 1;
        const unsigned long long mapped = lent_bytes();
        if (pbig) vkUnmapMemory(device, big);
        const unsigned long long unmapped = lent_bytes();
        if (sizeof(void*) == 4) CHECK(mapped >= unmapped + big_size && unmapped >= size, "lent with 32 MB mapped %llu, after its unmap %llu", mapped, unmapped);
        if (big) vkFreeMemory(device, big, NULL);
        printf("a large mapping went back at its unmap\n");
    }

    /* Commands: fill the first 4 KB of b, copy the rest from a, a barrier before the host reads. The inheritance info is
     * ignored for a primary command buffer. */
    VkCommandPoolCreateInfo pool_info = {VK_STRUCTURE_TYPE_COMMAND_POOL_CREATE_INFO, NULL, VK_COMMAND_POOL_CREATE_RESET_COMMAND_BUFFER_BIT, family};
    VkCommandPool pool = VK_NULL_HANDLE;
    CHECK(vkCreateCommandPool(device, &pool_info, NULL, &pool) == VK_SUCCESS, "pool");
    VkCommandBufferAllocateInfo cb_info = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_ALLOCATE_INFO, NULL, pool, VK_COMMAND_BUFFER_LEVEL_PRIMARY, 2};
    VkCommandBuffer cbs[2] = {VK_NULL_HANDLE, VK_NULL_HANDLE};
    CHECK(vkAllocateCommandBuffers(device, &cb_info, cbs) == VK_SUCCESS && cbs[0] && cbs[1] && cbs[0] != cbs[1], "command buffers");
    /* A primary command buffer's inheritance is not used: stale with --dangling. */
    VkCommandBufferBeginInfo begin = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO, NULL, VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT, stale};
    CHECK(vkBeginCommandBuffer(cbs[0], &begin) == VK_SUCCESS, "begin");
    vkCmdFillBuffer(cbs[0], b, 0, 4096, 0x5a5a5a5au);
    VkBufferCopy region = {4096, 4096, size - 4096};
    vkCmdCopyBuffer(cbs[0], a, b, 1, &region);
    VkMemoryBarrier barrier = {VK_STRUCTURE_TYPE_MEMORY_BARRIER, NULL, VK_ACCESS_TRANSFER_WRITE_BIT, VK_ACCESS_HOST_READ_BIT};
    vkCmdPipelineBarrier(cbs[0], VK_PIPELINE_STAGE_TRANSFER_BIT, VK_PIPELINE_STAGE_HOST_BIT, 0, 1, &barrier, 0, NULL, 0, NULL);
    CHECK(vkEndCommandBuffer(cbs[0]) == VK_SUCCESS, "end");
    VkFenceCreateInfo fence_info = {VK_STRUCTURE_TYPE_FENCE_CREATE_INFO};
    VkFence fence = VK_NULL_HANDLE;
    CHECK(vkCreateFence(device, &fence_info, NULL, &fence) == VK_SUCCESS, "fence");
    VkSubmitInfo submit = {VK_STRUCTURE_TYPE_SUBMIT_INFO, NULL, 0, NULL, NULL, 1, &cbs[0], 0, NULL};
    CHECK(vkQueueSubmit(queue, 1, &submit, fence) == VK_SUCCESS, "submit");
    CHECK(vkWaitForFences(device, 1, &fence, VK_TRUE, 5000000000ull) == VK_SUCCESS, "wait");
    void* pb = NULL;
    CHECK(vkMapMemory(device, mb, 0, VK_WHOLE_SIZE, 0, &pb) == VK_SUCCESS && pb, "map b");
    const uint32_t* rb = pb;
    wrong_words = 0;
    for (uint32_t i = 0; rb && i < 1024; ++i) wrong_words += rb[i] != 0x5a5a5a5au;
    for (uint32_t i = 1024; rb && i < size / 4; ++i) wrong_words += rb[i] != i * 2654435761u;
    CHECK(wrong_words == 0, "%u words of b differ", wrong_words);
    printf("the GPU filled and copied: %s\n", wrong_words ? "wrong" : "right");

    /* Four threads record at once, into four pools, and their work is submitted together. Android 11's emulator driver
     * loses some of it in the program built for the host: there the same work, recorded one thread after another, must
     * come right, and the guest is let off the same loss alone (--driver-loses-work-at-once). */
    {
        int all = 0;
        const uint32_t right = four_recorders(device, family, b, queue, fence, rb, 1, &all);
        CHECK(all, "four threads recording");
        if (right != 4096 && (sizeof(void*) == 8 || lost_at_once_ok)) {
            const uint32_t one_by_one = four_recorders(device, family, b, queue, fence, rb, 0, &all);
            CHECK(one_by_one == 4096, "%u of 4096 words as four threads recorded them one after another", one_by_one);
            printf("the driver loses work recorded at once: %u of 4096 words right\n", right);
        } else {
            CHECK(right == 4096, "%u of 4096 words as the four threads recorded them", right);
        }
        printf("four threads recorded 80000 commands: %s\n", right == 4096 ? "right" : "wrong");
    }

    /* Drawing: a specialization constant (VkSpecializationMapEntry has a size_t), a uniform buffer, a push constant, and,
     * with --dangling, pointers the specification lets an app leave dangling (tessellation, stale, viewports that are
     * dynamic, the image infos of a uniform buffer's descriptor, the immutable samplers of one). The triangle covers the
     * upper left half of a 64 x 64 image; the rest keeps the clear color. */
    {
        const uint32_t side = 64;
        VkImageCreateInfo image_info = {VK_STRUCTURE_TYPE_IMAGE_CREATE_INFO, NULL, 0, VK_IMAGE_TYPE_2D, VK_FORMAT_R8G8B8A8_UNORM,
                                        {side, side, 1}, 1, 1, VK_SAMPLE_COUNT_1_BIT, VK_IMAGE_TILING_OPTIMAL,
                                        VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSFER_SRC_BIT, VK_SHARING_MODE_EXCLUSIVE,
                                        0, dangling, VK_IMAGE_LAYOUT_UNDEFINED};
        VkImage image = VK_NULL_HANDLE;
        CHECK(vkCreateImage(device, &image_info, NULL, &image) == VK_SUCCESS, "image");
        VkMemoryRequirements ireq;
        vkGetImageMemoryRequirements(device, image, &ireq);
        VkMemoryAllocateInfo ialloc = {VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO, NULL, ireq.size, memory_type(&mp, ireq.memoryTypeBits, 0)};
        VkDeviceMemory imem = VK_NULL_HANDLE;
        CHECK(vkAllocateMemory(device, &ialloc, NULL, &imem) == VK_SUCCESS, "image memory");
        CHECK(vkBindImageMemory(device, image, imem, 0) == VK_SUCCESS, "bind image");
        VkImageViewCreateInfo view_info = {VK_STRUCTURE_TYPE_IMAGE_VIEW_CREATE_INFO, NULL, 0, image, VK_IMAGE_VIEW_TYPE_2D,
                                           VK_FORMAT_R8G8B8A8_UNORM, {0}, {VK_IMAGE_ASPECT_COLOR_BIT, 0, 1, 0, 1}};
        VkImageView view = VK_NULL_HANDLE;
        CHECK(vkCreateImageView(device, &view_info, NULL, &view) == VK_SUCCESS, "view");
        VkAttachmentDescription color = {0, VK_FORMAT_R8G8B8A8_UNORM, VK_SAMPLE_COUNT_1_BIT, VK_ATTACHMENT_LOAD_OP_CLEAR,
                                         VK_ATTACHMENT_STORE_OP_STORE, VK_ATTACHMENT_LOAD_OP_DONT_CARE, VK_ATTACHMENT_STORE_OP_DONT_CARE,
                                         VK_IMAGE_LAYOUT_UNDEFINED, VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL};
        VkAttachmentReference ref = {0, VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL};
        VkSubpassDescription subpass = {0, VK_PIPELINE_BIND_POINT_GRAPHICS, 0, NULL, 1, &ref, NULL, NULL, 0, NULL};
        VkSubpassDependency dependency = {0, VK_SUBPASS_EXTERNAL, VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT,
                                          VK_PIPELINE_STAGE_TRANSFER_BIT, VK_ACCESS_COLOR_ATTACHMENT_WRITE_BIT, VK_ACCESS_TRANSFER_READ_BIT, 0};
        VkRenderPassCreateInfo pass_info = {VK_STRUCTURE_TYPE_RENDER_PASS_CREATE_INFO, NULL, 0, 1, &color, 1, &subpass, 1, &dependency};
        VkRenderPass pass = VK_NULL_HANDLE;
        CHECK(vkCreateRenderPass(device, &pass_info, NULL, &pass) == VK_SUCCESS, "render pass");
        VkFramebufferCreateInfo fb_info = {VK_STRUCTURE_TYPE_FRAMEBUFFER_CREATE_INFO, NULL, 0, pass, 1, &view, side, side, 1};
        VkFramebuffer fb = VK_NULL_HANDLE;
        CHECK(vkCreateFramebuffer(device, &fb_info, NULL, &fb) == VK_SUCCESS, "framebuffer");

        VkShaderModuleCreateInfo vs_info = {VK_STRUCTURE_TYPE_SHADER_MODULE_CREATE_INFO, NULL, 0, sizeof tri_vert, tri_vert};
        VkShaderModuleCreateInfo fs_info = {VK_STRUCTURE_TYPE_SHADER_MODULE_CREATE_INFO, NULL, 0, sizeof tri_frag, tri_frag};
        VkShaderModule vs = VK_NULL_HANDLE, fs = VK_NULL_HANDLE;
        CHECK(vkCreateShaderModule(device, &vs_info, NULL, &vs) == VK_SUCCESS, "vertex shader");
        CHECK(vkCreateShaderModule(device, &fs_info, NULL, &fs) == VK_SUCCESS, "fragment shader");
        VkDescriptorSetLayoutBinding binding = {0, VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER, 1, VK_SHADER_STAGE_FRAGMENT_BIT, dangling};
        VkDescriptorSetLayoutCreateInfo set_info = {VK_STRUCTURE_TYPE_DESCRIPTOR_SET_LAYOUT_CREATE_INFO, NULL, 0, 1, &binding};
        VkDescriptorSetLayout set_layout = VK_NULL_HANDLE;
        CHECK(vkCreateDescriptorSetLayout(device, &set_info, NULL, &set_layout) == VK_SUCCESS, "set layout");
        VkPushConstantRange push = {VK_SHADER_STAGE_FRAGMENT_BIT, 0, 4};
        VkPipelineLayoutCreateInfo layout_info = {VK_STRUCTURE_TYPE_PIPELINE_LAYOUT_CREATE_INFO, NULL, 0, 1, &set_layout, 1, &push};
        VkPipelineLayout layout = VK_NULL_HANDLE;
        CHECK(vkCreatePipelineLayout(device, &layout_info, NULL, &layout) == VK_SUCCESS, "pipeline layout");
        const float red = 1.0f;
        VkSpecializationMapEntry entry = {0, 0, sizeof red};
        VkSpecializationInfo spec = {1, &entry, sizeof red, &red};
        VkPipelineShaderStageCreateInfo stages[2] = {
            {VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO, NULL, 0, VK_SHADER_STAGE_VERTEX_BIT, vs, "main", NULL},
            {VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO, NULL, 0, VK_SHADER_STAGE_FRAGMENT_BIT, fs, "main", &spec}};
        VkPipelineVertexInputStateCreateInfo vertex = {VK_STRUCTURE_TYPE_PIPELINE_VERTEX_INPUT_STATE_CREATE_INFO};
        VkPipelineInputAssemblyStateCreateInfo assembly = {VK_STRUCTURE_TYPE_PIPELINE_INPUT_ASSEMBLY_STATE_CREATE_INFO, NULL, 0,
                                                           VK_PRIMITIVE_TOPOLOGY_TRIANGLE_LIST, VK_FALSE};
        VkPipelineViewportStateCreateInfo viewport = {VK_STRUCTURE_TYPE_PIPELINE_VIEWPORT_STATE_CREATE_INFO, NULL, 0, 1, dangling, 1, dangling};
        VkPipelineRasterizationStateCreateInfo raster = {VK_STRUCTURE_TYPE_PIPELINE_RASTERIZATION_STATE_CREATE_INFO, NULL, 0, VK_FALSE, VK_FALSE,
                                                         VK_POLYGON_MODE_FILL, VK_CULL_MODE_NONE, VK_FRONT_FACE_COUNTER_CLOCKWISE,
                                                         VK_FALSE, 0, 0, 0, 1.0f};
        VkPipelineMultisampleStateCreateInfo multisample = {VK_STRUCTURE_TYPE_PIPELINE_MULTISAMPLE_STATE_CREATE_INFO, NULL, 0, VK_SAMPLE_COUNT_1_BIT};
        VkPipelineColorBlendAttachmentState blend_one = {VK_FALSE, 0, 0, 0, 0, 0, 0, 0xf};
        VkPipelineColorBlendStateCreateInfo blend = {VK_STRUCTURE_TYPE_PIPELINE_COLOR_BLEND_STATE_CREATE_INFO, NULL, 0, VK_FALSE,
                                                     VK_LOGIC_OP_COPY, 1, &blend_one, {0, 0, 0, 0}};
        VkDynamicState dynamic_states[2] = {VK_DYNAMIC_STATE_VIEWPORT, VK_DYNAMIC_STATE_SCISSOR};
        VkPipelineDynamicStateCreateInfo dynamic = {VK_STRUCTURE_TYPE_PIPELINE_DYNAMIC_STATE_CREATE_INFO, NULL, 0, 2, dynamic_states};
        VkGraphicsPipelineCreateInfo pipe_info = {VK_STRUCTURE_TYPE_GRAPHICS_PIPELINE_CREATE_INFO, NULL, 0, 2, stages, &vertex, &assembly,
                                                  stale, &viewport, &raster, &multisample, NULL, &blend, &dynamic, layout, pass, 0,
                                                  VK_NULL_HANDLE, -1};
        VkPipeline pipeline = VK_NULL_HANDLE;
        CHECK(vkCreateGraphicsPipelines(device, VK_NULL_HANDLE, 1, &pipe_info, NULL, &pipeline) == VK_SUCCESS, "pipeline");
        /* With --dangling, one that rasterizes nothing: the vertex shader alone, and its viewport, multisample, depth and
         * stencil, and color blend states stale, as they are not used. */
        if (dangling_ok) {
            VkPipelineRasterizationStateCreateInfo discard = raster;
            discard.rasterizerDiscardEnable = VK_TRUE;
            VkGraphicsPipelineCreateInfo nothing_info = pipe_info;
            nothing_info.stageCount = 1;
            nothing_info.pViewportState = stale;
            nothing_info.pRasterizationState = &discard;
            nothing_info.pMultisampleState = stale;
            nothing_info.pDepthStencilState = stale;
            nothing_info.pColorBlendState = stale;
            nothing_info.pDynamicState = NULL;
            VkPipeline nothing = VK_NULL_HANDLE;
            CHECK(vkCreateGraphicsPipelines(device, VK_NULL_HANDLE, 1, &nothing_info, NULL, &nothing) == VK_SUCCESS, "pipeline that rasterizes nothing");
            vkDestroyPipeline(device, nothing, NULL);
        }

        /* The uniform buffer: green 0.5, written through a mapping. */
        VkBufferCreateInfo ubo_info = {VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO, NULL, 0, 256, VK_BUFFER_USAGE_UNIFORM_BUFFER_BIT,
                                       VK_SHARING_MODE_EXCLUSIVE, 0, NULL};
        VkBuffer ubo = VK_NULL_HANDLE;
        CHECK(vkCreateBuffer(device, &ubo_info, NULL, &ubo) == VK_SUCCESS, "uniform buffer");
        VkMemoryRequirements ureq;
        vkGetBufferMemoryRequirements(device, ubo, &ureq);
        VkMemoryAllocateInfo ualloc = {VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO, NULL, ureq.size,
                                       memory_type(&mp, ureq.memoryTypeBits, VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT)};
        VkDeviceMemory umem = VK_NULL_HANDLE;
        CHECK(vkAllocateMemory(device, &ualloc, NULL, &umem) == VK_SUCCESS, "uniform memory");
        CHECK(vkBindBufferMemory(device, ubo, umem, 0) == VK_SUCCESS, "bind uniform");
        float* colors = NULL;
        CHECK(vkMapMemory(device, umem, 0, VK_WHOLE_SIZE, 0, (void**)&colors) == VK_SUCCESS && colors, "map uniform");
        if (colors) {
            colors[0] = 0.0f;
            colors[1] = 0.5f;
            colors[2] = 0.0f;
            colors[3] = 1.0f;
        }
        VkDescriptorPoolSize pool_size = {VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER, 1};
        VkDescriptorPoolCreateInfo dpool_info = {VK_STRUCTURE_TYPE_DESCRIPTOR_POOL_CREATE_INFO, NULL, 0, 1, 1, &pool_size};
        VkDescriptorPool dpool = VK_NULL_HANDLE;
        CHECK(vkCreateDescriptorPool(device, &dpool_info, NULL, &dpool) == VK_SUCCESS, "descriptor pool");
        VkDescriptorSetAllocateInfo set_alloc = {VK_STRUCTURE_TYPE_DESCRIPTOR_SET_ALLOCATE_INFO, NULL, dpool, 1, &set_layout};
        VkDescriptorSet set = VK_NULL_HANDLE;
        CHECK(vkAllocateDescriptorSets(device, &set_alloc, &set) == VK_SUCCESS, "descriptor set");
        VkDescriptorBufferInfo ubo_range = {ubo, 0, 16};
        VkWriteDescriptorSet write = {VK_STRUCTURE_TYPE_WRITE_DESCRIPTOR_SET, NULL, set, 0, 0, 1, VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER,
                                      dangling, &ubo_range, dangling};
        vkUpdateDescriptorSets(device, 1, &write, 0, NULL);

        /* Where the pixels go: a buffer the host reads. */
        VkBufferCreateInfo out_info = {VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO, NULL, 0, side * side * 4, VK_BUFFER_USAGE_TRANSFER_DST_BIT,
                                       VK_SHARING_MODE_EXCLUSIVE, 0, NULL};
        VkBuffer pixels = VK_NULL_HANDLE;
        CHECK(vkCreateBuffer(device, &out_info, NULL, &pixels) == VK_SUCCESS, "pixel buffer");
        VkMemoryRequirements preq;
        vkGetBufferMemoryRequirements(device, pixels, &preq);
        VkMemoryAllocateInfo palloc = {VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO, NULL, preq.size,
                                       memory_type(&mp, preq.memoryTypeBits, VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT)};
        VkDeviceMemory pmem = VK_NULL_HANDLE;
        CHECK(vkAllocateMemory(device, &palloc, NULL, &pmem) == VK_SUCCESS, "pixel memory");
        CHECK(vkBindBufferMemory(device, pixels, pmem, 0) == VK_SUCCESS, "bind pixels");

        VkCommandBufferBeginInfo draw_begin = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO, NULL, VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT, NULL};
        vkResetCommandBuffer(cbs[0], 0);
        CHECK(vkBeginCommandBuffer(cbs[0], &draw_begin) == VK_SUCCESS, "begin drawing");
        VkClearValue clear = {.color = {.float32 = {0.0f, 0.0f, 1.0f, 1.0f}}};
        VkRenderPassBeginInfo rp_begin = {VK_STRUCTURE_TYPE_RENDER_PASS_BEGIN_INFO, NULL, pass, fb, {{0, 0}, {side, side}}, 1, &clear};
        vkCmdBeginRenderPass(cbs[0], &rp_begin, VK_SUBPASS_CONTENTS_INLINE);
        vkCmdBindPipeline(cbs[0], VK_PIPELINE_BIND_POINT_GRAPHICS, pipeline);
        VkViewport vp = {0, 0, (float)side, (float)side, 0, 1};
        VkRect2D sc = {{0, 0}, {side, side}};
        vkCmdSetViewport(cbs[0], 0, 1, &vp);
        vkCmdSetScissor(cbs[0], 0, 1, &sc);
        vkCmdBindDescriptorSets(cbs[0], VK_PIPELINE_BIND_POINT_GRAPHICS, layout, 0, 1, &set, 0, NULL);
        const float blue = 0.25f;
        vkCmdPushConstants(cbs[0], layout, VK_SHADER_STAGE_FRAGMENT_BIT, 0, 4, &blue);
        vkCmdDraw(cbs[0], 3, 1, 0, 0);
        vkCmdEndRenderPass(cbs[0]);
        VkBufferImageCopy copy = {0, 0, 0, {VK_IMAGE_ASPECT_COLOR_BIT, 0, 0, 1}, {0, 0, 0}, {side, side, 1}};
        vkCmdCopyImageToBuffer(cbs[0], image, VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL, pixels, 1, &copy);
        vkCmdPipelineBarrier(cbs[0], VK_PIPELINE_STAGE_TRANSFER_BIT, VK_PIPELINE_STAGE_HOST_BIT, 0, 1, &barrier, 0, NULL, 0, NULL);
        CHECK(vkEndCommandBuffer(cbs[0]) == VK_SUCCESS, "end drawing");
        CHECK(vkResetFences(device, 1, &fence) == VK_SUCCESS, "reset fence");
        CHECK(vkQueueSubmit(queue, 1, &submit, fence) == VK_SUCCESS, "submit drawing");
        CHECK(vkWaitForFences(device, 1, &fence, VK_TRUE, 5000000000ull) == VK_SUCCESS, "wait drawing");
        const uint8_t* px = NULL;
        CHECK(vkMapMemory(device, pmem, 0, VK_WHOLE_SIZE, 0, (void**)&px) == VK_SUCCESS && px, "map pixels");
        if (px) {
            const uint8_t* in = px + (8 * side + 8) * 4;
            const uint8_t* out = px + (56 * side + 56) * 4;
            printf("drawn pixel %u %u %u %u, cleared pixel %u %u %u %u\n", in[0], in[1], in[2], in[3], out[0], out[1], out[2], out[3]);
            CHECK(in[0] == 255 && (in[1] == 127 || in[1] == 128) && (in[2] == 63 || in[2] == 64) && in[3] == 255, "the triangle's color");
            CHECK(out[0] == 0 && out[1] == 0 && out[2] == 255 && out[3] == 255, "the clear color");
            /* The whole picture, to the native run's, byte for byte. */
            printf("same picture %u\n", fnv(px, side * side * 4));
        }
        vkUnmapMemory(device, pmem);
        vkUnmapMemory(device, umem);
        vkDestroyPipeline(device, pipeline, NULL);
        vkDestroyPipelineLayout(device, layout, NULL);
        vkDestroyDescriptorPool(device, dpool, NULL);
        vkDestroyDescriptorSetLayout(device, set_layout, NULL);
        vkDestroyShaderModule(device, vs, NULL);
        vkDestroyShaderModule(device, fs, NULL);
        vkDestroyFramebuffer(device, fb, NULL);
        vkDestroyRenderPass(device, pass, NULL);
        vkDestroyImageView(device, view, NULL);
        vkDestroyImage(device, image, NULL);
        vkDestroyBuffer(device, ubo, NULL);
        vkDestroyBuffer(device, pixels, NULL);
        vkFreeMemory(device, imem, NULL);
        vkFreeMemory(device, umem, NULL);
        vkFreeMemory(device, pmem, NULL);
    }

    if (bench) {
        /* What the bridge costs: the same calls here and in a build of this program for the host. */
        const int calls = 200000;
        VkCommandBufferBeginInfo again_begin = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO, NULL, 0, NULL};
        vkResetCommandBuffer(cbs[1], 0);
        vkBeginCommandBuffer(cbs[1], &again_begin);
        double t0 = now();
        for (int i = 0; i < calls; ++i) vkCmdFillBuffer(cbs[1], b, 0, 256, (uint32_t)i);
        double t1 = now();
        for (int i = 0; i < calls; ++i) vkCmdPipelineBarrier(cbs[1], VK_PIPELINE_STAGE_TRANSFER_BIT, VK_PIPELINE_STAGE_TRANSFER_BIT, 0, 1, &barrier, 0, NULL, 0, NULL);
        double t2 = now();
        vkEndCommandBuffer(cbs[1]);
        for (int i = 0; i < calls / 10; ++i) vkGetPhysicalDeviceProperties(gpu, &props);
        double t3 = now();
        for (int i = 0; i < calls; ++i) vkGetDeviceQueue(device, family, 0, &queue2);
        double t4 = now();
        /* As many times as an app asks for its queue in a long game, and still the one handle in the guest. */
        if (sizeof(void*) == 4) CHECK(queue2 == queue, "the queue after %d calls: %p, at first %p", calls, (void*)queue2, (void*)queue);
        for (int i = 0; i < calls / 10; ++i) {
            vkMapMemory(device, ma, 0, VK_WHOLE_SIZE, 0, &pa);
            vkUnmapMemory(device, ma);
        }
        double t5 = now();
        printf("bench fill %.1f ns\n", (t1 - t0) / calls * 1e9);
        printf("bench barrier %.1f ns\n", (t2 - t1) / calls * 1e9);
        printf("bench properties %.1f ns\n", (t3 - t2) / (calls / 10) * 1e9);
        printf("bench queue %.1f ns\n", (t4 - t3) / calls * 1e9);
        printf("bench map %.1f ns\n", (t5 - t4) / (calls / 10) * 1e9);
    }

    vkUnmapMemory(device, mb);
    vkDestroyFence(device, fence, NULL);
    vkFreeCommandBuffers(device, pool, 2, cbs);
    vkDestroyCommandPool(device, pool, NULL);
    vkDestroyBuffer(device, a, NULL);
    vkDestroyBuffer(device, b, NULL);
    vkFreeMemory(device, ma, NULL);
    vkFreeMemory(device, mb, NULL);
    vkDestroyDevice(device, NULL);
    vkDestroyInstance(instance, NULL);
    free(ext);
    if (failures) {
        printf("%d CHECKS FAILED\n", failures);
        return 1;
    }
    printf("ALL CHECKS PASSED\n");
    return 0;
}
