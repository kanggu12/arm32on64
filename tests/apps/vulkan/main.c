// A native app that draws with Vulkan, for the tests: its window cleared to a colour each frame, through a swapchain. It
// links libvulkan.so, as many Vulkan apps do, so packing finds that it cannot start without Vulkan, and the runtime gives
// it Vulkan with the setting at auto. Where the device has no Vulkan driver, it gets no instance or an instance without a
// GPU, and fills its window with the CPU instead: it starts there all the same. Every 120 frames it logs how many it drew and how, under the
// tag "a32vk", and once a window's frame has been cleared it reads it back and says whether it holds the colour.
#define VK_USE_PLATFORM_ANDROID_KHR 1
#include <vulkan/vulkan.h>

#include <android/log.h>
#include <android_native_app_glue.h>
#include <string.h>

// The log tag the tests look for.
#define TAG "a32vk"
#define LOG(...) __android_log_print(ANDROID_LOG_INFO, TAG, __VA_ARGS__)

// The colour of every frame, as floats and as the bytes read back.
static const float kColour[4] = {0.0f, 0.5f, 0.5f, 1.0f};

// What lasts across windows: the instance and the device; and what a window has: its surface and swapchain.
struct app {
    int no_driver;  // vkCreateInstance said there is no Vulkan here: the CPU draws
    VkInstance instance;
    VkPhysicalDevice gpu;
    VkDevice device;
    VkQueue queue;
    uint32_t family;
    VkCommandPool pool;
    VkCommandBuffer cb;
    VkSemaphore acquired, drawn;
    VkFence fence;
    VkSurfaceKHR surface;
    VkSwapchainKHR swapchain;
    VkImage images[8];
    uint32_t count;
    VkExtent2D extent;
    int readable;            // the swapchain's images can be copied out
    int checked;             // a frame of this window was read back
    VkBuffer readback;       // where a frame is copied to, and its memory
    VkDeviceMemory readback_memory;
    ANativeWindow* window;
    int stopped;  // between the activity's stop and its next start: no frames
    long frames;
};

// The instance and the device, once. False with no_driver set where the device has no Vulkan.
static int start(struct app* a) {
    const char* exts[] = {"VK_KHR_surface", "VK_KHR_android_surface"};
    VkApplicationInfo info = {VK_STRUCTURE_TYPE_APPLICATION_INFO, NULL, "vulkan test", 1, NULL, 0, VK_API_VERSION_1_0};
    VkInstanceCreateInfo ii = {VK_STRUCTURE_TYPE_INSTANCE_CREATE_INFO, NULL, 0, &info, 0, NULL, 2, exts};
    VkResult r = vkCreateInstance(&ii, NULL, &a->instance);
    if (r != VK_SUCCESS) {
        a->no_driver = 1;
        LOG("no Vulkan driver here: vkCreateInstance says %d; drawing with the CPU", r);
        return 0;
    }
    uint32_t n = 1;
    vkEnumeratePhysicalDevices(a->instance, &n, &a->gpu);
    // An Android whose loader makes an instance without a driver has no GPU for it.
    if (n == 0 || !a->gpu) {
        a->no_driver = 1;
        LOG("no Vulkan driver here: the instance has no GPU; drawing with the CPU");
        return 0;
    }
    VkQueueFamilyProperties families[16];
    uint32_t nf = 16;
    vkGetPhysicalDeviceQueueFamilyProperties(a->gpu, &nf, families);
    a->family = 0;
    for (uint32_t i = 0; i < nf; ++i) {
        if (families[i].queueFlags & VK_QUEUE_GRAPHICS_BIT) {
            a->family = i;
            break;
        }
    }
    float priority = 1.0f;
    const char* device_exts[] = {"VK_KHR_swapchain"};
    VkDeviceQueueCreateInfo qi = {VK_STRUCTURE_TYPE_DEVICE_QUEUE_CREATE_INFO, NULL, 0, a->family, 1, &priority};
    VkDeviceCreateInfo di = {VK_STRUCTURE_TYPE_DEVICE_CREATE_INFO, NULL, 0, 1, &qi, 0, NULL, 1, device_exts, NULL};
    if (vkCreateDevice(a->gpu, &di, NULL, &a->device) != VK_SUCCESS) {
        LOG("no device");
        return 0;
    }
    vkGetDeviceQueue(a->device, a->family, 0, &a->queue);
    VkCommandPoolCreateInfo pi = {VK_STRUCTURE_TYPE_COMMAND_POOL_CREATE_INFO, NULL, VK_COMMAND_POOL_CREATE_RESET_COMMAND_BUFFER_BIT, a->family};
    vkCreateCommandPool(a->device, &pi, NULL, &a->pool);
    VkCommandBufferAllocateInfo ci = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_ALLOCATE_INFO, NULL, a->pool, VK_COMMAND_BUFFER_LEVEL_PRIMARY, 1};
    vkAllocateCommandBuffers(a->device, &ci, &a->cb);
    VkSemaphoreCreateInfo si = {VK_STRUCTURE_TYPE_SEMAPHORE_CREATE_INFO, NULL, 0};
    vkCreateSemaphore(a->device, &si, NULL, &a->acquired);
    vkCreateSemaphore(a->device, &si, NULL, &a->drawn);
    VkFenceCreateInfo fi = {VK_STRUCTURE_TYPE_FENCE_CREATE_INFO, NULL, VK_FENCE_CREATE_SIGNALED_BIT};
    vkCreateFence(a->device, &fi, NULL, &a->fence);
    // A buffer the host reads, for one pixel row of a frame.
    VkBufferCreateInfo bi = {VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO, NULL, 0, 4 * 4096, VK_BUFFER_USAGE_TRANSFER_DST_BIT, VK_SHARING_MODE_EXCLUSIVE, 0, NULL};
    vkCreateBuffer(a->device, &bi, NULL, &a->readback);
    VkMemoryRequirements req;
    vkGetBufferMemoryRequirements(a->device, a->readback, &req);
    VkPhysicalDeviceMemoryProperties mp;
    vkGetPhysicalDeviceMemoryProperties(a->gpu, &mp);
    uint32_t type = 0;
    for (uint32_t i = 0; i < mp.memoryTypeCount; ++i) {
        const VkMemoryPropertyFlags want = VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT;
        if ((req.memoryTypeBits & (1u << i)) && (mp.memoryTypes[i].propertyFlags & want) == want) {
            type = i;
            break;
        }
    }
    VkMemoryAllocateInfo ai = {VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO, NULL, req.size, type};
    vkAllocateMemory(a->device, &ai, NULL, &a->readback_memory);
    vkBindBufferMemory(a->device, a->readback, a->readback_memory, 0);
    LOG("drawing with Vulkan");
    return 1;
}

static void window_down(struct app* a);

// The surface and the swapchain of a new window. Android 9 lets a stopped activity's window go without a word, and gives
// it a new one when it starts again: what the old one had goes first.
static void window_up(struct app* a, ANativeWindow* window) {
    if (a->window) window_down(a);
    a->window = window;
    a->checked = 0;
    if (a->no_driver || !a->device) return;
    VkAndroidSurfaceCreateInfoKHR si = {VK_STRUCTURE_TYPE_ANDROID_SURFACE_CREATE_INFO_KHR, NULL, 0, window};
    if (vkCreateAndroidSurfaceKHR(a->instance, &si, NULL, &a->surface) != VK_SUCCESS) {
        LOG("no surface");
        return;
    }
    VkBool32 present = VK_FALSE;
    vkGetPhysicalDeviceSurfaceSupportKHR(a->gpu, a->family, a->surface, &present);
    VkSurfaceCapabilitiesKHR caps;
    vkGetPhysicalDeviceSurfaceCapabilitiesKHR(a->gpu, a->surface, &caps);
    VkSurfaceFormatKHR formats[32];
    uint32_t nformats = 32;
    vkGetPhysicalDeviceSurfaceFormatsKHR(a->gpu, a->surface, &nformats, formats);
    VkFormat format = nformats ? formats[0].format : VK_FORMAT_R8G8B8A8_UNORM;
    for (uint32_t i = 0; i < nformats; ++i) {
        if (formats[i].format == VK_FORMAT_R8G8B8A8_UNORM) format = formats[i].format;
    }
    a->readable = (caps.supportedUsageFlags & VK_IMAGE_USAGE_TRANSFER_SRC_BIT) && format == VK_FORMAT_R8G8B8A8_UNORM;
    a->extent = caps.currentExtent;
    VkSwapchainCreateInfoKHR sci = {VK_STRUCTURE_TYPE_SWAPCHAIN_CREATE_INFO_KHR, NULL, 0, a->surface, caps.minImageCount, format,
                                    VK_COLOR_SPACE_SRGB_NONLINEAR_KHR, a->extent, 1,
                                    VK_IMAGE_USAGE_TRANSFER_DST_BIT | (a->readable ? VK_IMAGE_USAGE_TRANSFER_SRC_BIT : 0),
                                    VK_SHARING_MODE_EXCLUSIVE, 0, NULL, caps.currentTransform, VK_COMPOSITE_ALPHA_INHERIT_BIT_KHR,
                                    VK_PRESENT_MODE_FIFO_KHR, VK_TRUE, VK_NULL_HANDLE};
    if (!(caps.supportedCompositeAlpha & VK_COMPOSITE_ALPHA_INHERIT_BIT_KHR)) sci.compositeAlpha = VK_COMPOSITE_ALPHA_OPAQUE_BIT_KHR;
    if (!present || vkCreateSwapchainKHR(a->device, &sci, NULL, &a->swapchain) != VK_SUCCESS) {
        LOG("no swapchain");
        return;
    }
    a->count = 8;
    vkGetSwapchainImagesKHR(a->device, a->swapchain, &a->count, a->images);
    LOG("a window of %u x %u, %u images", a->extent.width, a->extent.height, a->count);
}

// What a window had goes with it; the device stays for the next.
static void window_down(struct app* a) {
    if (a->device) vkDeviceWaitIdle(a->device);
    if (a->swapchain) vkDestroySwapchainKHR(a->device, a->swapchain, NULL);
    if (a->surface) vkDestroySurfaceKHR(a->instance, a->surface, NULL);
    a->swapchain = VK_NULL_HANDLE;
    a->surface = VK_NULL_HANDLE;
    a->window = NULL;
}

// One frame with the CPU, into the window's own buffer.
static void draw_cpu(struct app* a) {
    ANativeWindow_Buffer b;
    ANativeWindow_setBuffersGeometry(a->window, 0, 0, WINDOW_FORMAT_RGBA_8888);
    if (ANativeWindow_lock(a->window, &b, NULL) != 0) return;
    for (int y = 0; y < b.height; ++y) {
        uint32_t* row = (uint32_t*)b.bits + y * b.stride;
        // Magenta, which says at a look that Vulkan was not there.
        for (int x = 0; x < b.width; ++x) row[x] = 0xffff00ffu;
    }
    ANativeWindow_unlockAndPost(a->window);
    if (++a->frames % 120 == 0) LOG("frames %ld with the CPU", a->frames);
}

// One frame with Vulkan: the window's next image cleared to the colour, read back once, and presented.
static void draw_vulkan(struct app* a) {
    vkWaitForFences(a->device, 1, &a->fence, VK_TRUE, 5000000000ull);
    uint32_t at = 0;
    VkResult r = vkAcquireNextImageKHR(a->device, a->swapchain, 5000000000ull, a->acquired, VK_NULL_HANDLE, &at);
    if (r != VK_SUCCESS && r != VK_SUBOPTIMAL_KHR) return;
    vkResetFences(a->device, 1, &a->fence);
    const int check = !a->checked && a->readable && a->frames % 120 == 60;
    VkCommandBufferBeginInfo bi = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO, NULL, VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT, NULL};
    vkBeginCommandBuffer(a->cb, &bi);
    VkImageSubresourceRange range = {VK_IMAGE_ASPECT_COLOR_BIT, 0, 1, 0, 1};
    VkImageMemoryBarrier b = {VK_STRUCTURE_TYPE_IMAGE_MEMORY_BARRIER, NULL, 0, VK_ACCESS_TRANSFER_WRITE_BIT, VK_IMAGE_LAYOUT_UNDEFINED,
                              VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL, VK_QUEUE_FAMILY_IGNORED, VK_QUEUE_FAMILY_IGNORED, a->images[at], range};
    vkCmdPipelineBarrier(a->cb, VK_PIPELINE_STAGE_TOP_OF_PIPE_BIT, VK_PIPELINE_STAGE_TRANSFER_BIT, 0, 0, NULL, 0, NULL, 1, &b);
    VkClearColorValue colour;
    memcpy(colour.float32, kColour, sizeof colour.float32);
    vkCmdClearColorImage(a->cb, a->images[at], VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL, &colour, 1, &range);
    VkImageLayout layout = VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL;
    if (check) {
        // The middle row, copied out after the clear.
        b.srcAccessMask = VK_ACCESS_TRANSFER_WRITE_BIT;
        b.dstAccessMask = VK_ACCESS_TRANSFER_READ_BIT;
        b.oldLayout = layout;
        b.newLayout = layout = VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL;
        vkCmdPipelineBarrier(a->cb, VK_PIPELINE_STAGE_TRANSFER_BIT, VK_PIPELINE_STAGE_TRANSFER_BIT, 0, 0, NULL, 0, NULL, 1, &b);
        const uint32_t width = a->extent.width < 4096 ? a->extent.width : 4096;
        VkBufferImageCopy copy = {0, 0, 0, {VK_IMAGE_ASPECT_COLOR_BIT, 0, 0, 1}, {0, (int32_t)(a->extent.height / 2), 0}, {width, 1, 1}};
        vkCmdCopyImageToBuffer(a->cb, a->images[at], layout, a->readback, 1, &copy);
    }
    b.srcAccessMask = VK_ACCESS_TRANSFER_WRITE_BIT | VK_ACCESS_TRANSFER_READ_BIT;
    b.dstAccessMask = 0;
    b.oldLayout = layout;
    b.newLayout = VK_IMAGE_LAYOUT_PRESENT_SRC_KHR;
    vkCmdPipelineBarrier(a->cb, VK_PIPELINE_STAGE_TRANSFER_BIT, VK_PIPELINE_STAGE_BOTTOM_OF_PIPE_BIT, 0, 0, NULL, 0, NULL, 1, &b);
    vkEndCommandBuffer(a->cb);
    VkPipelineStageFlags wait = VK_PIPELINE_STAGE_TRANSFER_BIT;
    VkSubmitInfo submit = {VK_STRUCTURE_TYPE_SUBMIT_INFO, NULL, 1, &a->acquired, &wait, 1, &a->cb, 1, &a->drawn};
    vkQueueSubmit(a->queue, 1, &submit, a->fence);
    VkPresentInfoKHR present = {VK_STRUCTURE_TYPE_PRESENT_INFO_KHR, NULL, 1, &a->drawn, 1, &a->swapchain, &at, NULL};
    vkQueuePresentKHR(a->queue, &present);
    if (check) {
        vkWaitForFences(a->device, 1, &a->fence, VK_TRUE, 5000000000ull);
        const uint8_t* px = NULL;
        if (vkMapMemory(a->device, a->readback_memory, 0, VK_WHOLE_SIZE, 0, (void**)&px) == VK_SUCCESS) {
            const uint8_t* p = px + 4 * ((a->extent.width < 4096 ? a->extent.width : 4096) / 2);
            const int right = p[0] <= 1 && p[1] >= 126 && p[1] <= 129 && p[2] >= 126 && p[2] <= 129 && p[3] == 255;
            LOG("window %s: %u %u %u %u", right ? "as drawn" : "WRONG", p[0], p[1], p[2], p[3]);
            vkUnmapMemory(a->device, a->readback_memory);
        }
        a->checked = 1;
    }
    if (++a->frames % 120 == 0) LOG("frames %ld with Vulkan", a->frames);
}

static void on_command(struct android_app* state, int32_t cmd) {
    struct app* a = state->userData;
    if (cmd == APP_CMD_INIT_WINDOW && state->window) window_up(a, state->window);
    if (cmd == APP_CMD_TERM_WINDOW) window_down(a);
    // A stopped activity draws nothing, and lets its window go: Android 9 takes it away at the stop without a word, and
    // gives a new one after the next start.
    if (cmd == APP_CMD_STOP) {
        a->stopped = 1;
        window_down(a);
    }
    if (cmd == APP_CMD_START) a->stopped = 0;
}

void android_main(struct android_app* state) {
    static struct app a;
    memset(&a, 0, sizeof a);
    state->userData = &a;
    state->onAppCmd = on_command;
    LOG("started, built for 32-bit ARM");
    start(&a);
    for (;;) {
        int events;
        struct android_poll_source* source;
        // Without a window nothing is drawn, and the loop waits.
        while (ALooper_pollAll(a.window && !a.stopped ? 0 : -1, NULL, &events, (void**)&source) >= 0) {
            if (source) source->process(state, source);
            if (state->destroyRequested) {
                window_down(&a);
                return;
            }
        }
        if (!a.window || a.stopped) continue;
        if (a.swapchain) draw_vulkan(&a);
        else if (a.no_driver) draw_cpu(&a);
    }
}
