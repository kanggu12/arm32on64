// The 32-bit side of the Vulkan window check (src/vk_bridge.cpp): a surface on the window of an ImageReader, a
// swapchain, and frames cleared to colours of their own and presented, which the Java side reads back from the reader.
// The library is opened by name and every command taken from vkGetInstanceProcAddr and vkGetDeviceProcAddr, as engines
// do: where the runtime does not offer it (vulkan off, or at auto in an app that does not need it) the open fails, as on
// a phone without Vulkan, and the test says so.
#define VK_USE_PLATFORM_ANDROID_KHR 1
#include <vulkan/vulkan.h>

#include <android/native_window_jni.h>
#include <dlfcn.h>
#include <jni.h>
#include <stdio.h>
#include <string.h>

// What went wrong, the first thing; empty when nothing did.
static char wrong[512];
#define FAIL(...)                                                                \
    do {                                                                         \
        if (!wrong[0]) snprintf(wrong, sizeof wrong, __VA_ARGS__);               \
    } while (0)

// A command of the instance or the device, by its name.
#define I(name) PFN_##name name = (PFN_##name)gipa(instance, #name)
#define D(name) PFN_##name name = (PFN_##name)gdpa(device, #name)

// The colours of the frames, in order, as bytes: the last one is the one the reader keeps.
static const float kColours[3][4] = {{0.0f, 1.0f, 0.0f, 1.0f}, {0.0f, 0.0f, 1.0f, 1.0f}, {1.0f, 0.5f, 0.25f, 1.0f}};

// Draws the frames; "absent" where there is no libvulkan.so to open, "no driver" where the instance says there is no
// Vulkan, else what went wrong ("" for nothing) and the frames presented.
JNIEXPORT jstring JNICALL Java_Arm32JniTest_vulkan(JNIEnv* env, jclass cls, jobject surface) {
    (void)cls;
    wrong[0] = 0;
    void* lib = dlopen("libvulkan.so", RTLD_NOW);
    if (!lib) return (*env)->NewStringUTF(env, "absent");
    PFN_vkGetInstanceProcAddr gipa = (PFN_vkGetInstanceProcAddr)dlsym(lib, "vkGetInstanceProcAddr");
    VkInstance instance = VK_NULL_HANDLE;
    if (!gipa) return (*env)->NewStringUTF(env, "no vkGetInstanceProcAddr");
    I(vkCreateInstance);
    const char* instance_exts[] = {"VK_KHR_surface", "VK_KHR_android_surface"};
    VkApplicationInfo app = {VK_STRUCTURE_TYPE_APPLICATION_INFO, NULL, "window test", 1, NULL, 0, VK_API_VERSION_1_0};
    VkInstanceCreateInfo ii = {VK_STRUCTURE_TYPE_INSTANCE_CREATE_INFO, NULL, 0, &app, 0, NULL, 2, instance_exts};
    VkResult r = vkCreateInstance(&ii, NULL, &instance);
    if (r == VK_ERROR_INCOMPATIBLE_DRIVER) return (*env)->NewStringUTF(env, "no driver");
    if (r != VK_SUCCESS) {
        FAIL("vkCreateInstance: %d", r);
        return (*env)->NewStringUTF(env, wrong);
    }
    I(vkDestroyInstance);
    I(vkEnumeratePhysicalDevices);
    I(vkGetPhysicalDeviceQueueFamilyProperties);
    I(vkCreateAndroidSurfaceKHR);
    I(vkDestroySurfaceKHR);
    I(vkGetPhysicalDeviceSurfaceSupportKHR);
    I(vkGetPhysicalDeviceSurfaceCapabilitiesKHR);
    I(vkGetPhysicalDeviceSurfaceFormatsKHR);
    I(vkCreateDevice);
    I(vkGetDeviceProcAddr);
    PFN_vkGetDeviceProcAddr gdpa = vkGetDeviceProcAddr;
    char frames[64] = "";
    // The surface on the reader's window, through the window's guest handle.
    ANativeWindow* window = ANativeWindow_fromSurface(env, surface);
    VkAndroidSurfaceCreateInfoKHR si = {VK_STRUCTURE_TYPE_ANDROID_SURFACE_CREATE_INFO_KHR, NULL, 0, window};
    VkSurfaceKHR vs = VK_NULL_HANDLE;
    if (!window || vkCreateAndroidSurfaceKHR(instance, &si, NULL, &vs) != VK_SUCCESS) {
        FAIL("no surface on the window");
        vkDestroyInstance(instance, NULL);
        return (*env)->NewStringUTF(env, wrong);
    }
    // The first GPU and its first queue family that draws and presents to the surface.
    uint32_t n = 1;
    VkPhysicalDevice gpu = VK_NULL_HANDLE;
    vkEnumeratePhysicalDevices(instance, &n, &gpu);
    // An Android whose loader makes an instance without a driver has no GPU for it.
    if (n == 0 || !gpu) {
        vkDestroySurfaceKHR(instance, vs, NULL);
        vkDestroyInstance(instance, NULL);
        ANativeWindow_release(window);
        return (*env)->NewStringUTF(env, "no driver");
    }
    VkQueueFamilyProperties families[16];
    uint32_t nf = 16, family = UINT32_MAX;
    if (gpu) vkGetPhysicalDeviceQueueFamilyProperties(gpu, &nf, families);
    for (uint32_t i = 0; gpu && i < nf && family == UINT32_MAX; ++i) {
        VkBool32 present = VK_FALSE;
        vkGetPhysicalDeviceSurfaceSupportKHR(gpu, i, vs, &present);
        if (present && (families[i].queueFlags & VK_QUEUE_GRAPHICS_BIT)) family = i;
    }
    VkDevice device = VK_NULL_HANDLE;
    float priority = 1.0f;
    const char* device_exts[] = {"VK_KHR_swapchain"};
    VkDeviceQueueCreateInfo qi = {VK_STRUCTURE_TYPE_DEVICE_QUEUE_CREATE_INFO, NULL, 0, family, 1, &priority};
    VkDeviceCreateInfo di = {VK_STRUCTURE_TYPE_DEVICE_CREATE_INFO, NULL, 0, 1, &qi, 0, NULL, 1, device_exts, NULL};
    if (family == UINT32_MAX || vkCreateDevice(gpu, &di, NULL, &device) != VK_SUCCESS) {
        FAIL("no device that presents to the window");
    } else {
        D(vkDestroyDevice);
        D(vkGetDeviceQueue);
        D(vkCreateSwapchainKHR);
        D(vkDestroySwapchainKHR);
        D(vkGetSwapchainImagesKHR);
        D(vkAcquireNextImageKHR);
        D(vkQueuePresentKHR);
        D(vkCreateCommandPool);
        D(vkDestroyCommandPool);
        D(vkAllocateCommandBuffers);
        D(vkBeginCommandBuffer);
        D(vkEndCommandBuffer);
        D(vkCmdPipelineBarrier);
        D(vkCmdClearColorImage);
        D(vkQueueSubmit);
        D(vkCreateSemaphore);
        D(vkDestroySemaphore);
        D(vkCreateFence);
        D(vkDestroyFence);
        D(vkWaitForFences);
        D(vkResetFences);
        D(vkDeviceWaitIdle);
        VkQueue queue = VK_NULL_HANDLE;
        vkGetDeviceQueue(device, family, 0, &queue);
        // The window's own size, and a format of 8-bit RGBA, which the reader takes.
        VkSurfaceCapabilitiesKHR caps;
        vkGetPhysicalDeviceSurfaceCapabilitiesKHR(gpu, vs, &caps);
        VkSurfaceFormatKHR formats[32];
        uint32_t nformats = 32;
        vkGetPhysicalDeviceSurfaceFormatsKHR(gpu, vs, &nformats, formats);
        VkFormat format = VK_FORMAT_UNDEFINED;
        for (uint32_t i = 0; i < nformats; ++i) {
            if (formats[i].format == VK_FORMAT_R8G8B8A8_UNORM) format = formats[i].format;
        }
        if (format == VK_FORMAT_UNDEFINED || !(caps.supportedUsageFlags & VK_IMAGE_USAGE_TRANSFER_DST_BIT)) {
            FAIL("no RGBA format to clear: %u formats, usage %#x", nformats, caps.supportedUsageFlags);
        }
        VkSwapchainCreateInfoKHR sci = {VK_STRUCTURE_TYPE_SWAPCHAIN_CREATE_INFO_KHR, NULL, 0, vs, caps.minImageCount, format,
                                        VK_COLOR_SPACE_SRGB_NONLINEAR_KHR, caps.currentExtent, 1,
                                        VK_IMAGE_USAGE_TRANSFER_DST_BIT | VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT, VK_SHARING_MODE_EXCLUSIVE,
                                        0, NULL, VK_SURFACE_TRANSFORM_IDENTITY_BIT_KHR, VK_COMPOSITE_ALPHA_INHERIT_BIT_KHR,
                                        VK_PRESENT_MODE_FIFO_KHR, VK_TRUE, VK_NULL_HANDLE};
        if (!(caps.supportedCompositeAlpha & VK_COMPOSITE_ALPHA_INHERIT_BIT_KHR)) sci.compositeAlpha = VK_COMPOSITE_ALPHA_OPAQUE_BIT_KHR;
        if (!(caps.supportedTransforms & VK_SURFACE_TRANSFORM_IDENTITY_BIT_KHR)) sci.preTransform = caps.currentTransform;
        VkSwapchainKHR swapchain = VK_NULL_HANDLE;
        if (!wrong[0] && vkCreateSwapchainKHR(device, &sci, NULL, &swapchain) != VK_SUCCESS) FAIL("no swapchain");
        VkImage images[8];
        uint32_t nimages = 8;
        if (swapchain) vkGetSwapchainImagesKHR(device, swapchain, &nimages, images);
        VkCommandPool pool = VK_NULL_HANDLE;
        VkCommandPoolCreateInfo pi = {VK_STRUCTURE_TYPE_COMMAND_POOL_CREATE_INFO, NULL, VK_COMMAND_POOL_CREATE_RESET_COMMAND_BUFFER_BIT, family};
        vkCreateCommandPool(device, &pi, NULL, &pool);
        VkCommandBuffer cb = VK_NULL_HANDLE;
        VkCommandBufferAllocateInfo ci = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_ALLOCATE_INFO, NULL, pool, VK_COMMAND_BUFFER_LEVEL_PRIMARY, 1};
        vkAllocateCommandBuffers(device, &ci, &cb);
        VkSemaphoreCreateInfo semi = {VK_STRUCTURE_TYPE_SEMAPHORE_CREATE_INFO, NULL, 0};
        VkSemaphore acquired = VK_NULL_HANDLE, drawn = VK_NULL_HANDLE;
        vkCreateSemaphore(device, &semi, NULL, &acquired);
        vkCreateSemaphore(device, &semi, NULL, &drawn);
        VkFenceCreateInfo fi = {VK_STRUCTURE_TYPE_FENCE_CREATE_INFO, NULL, 0};
        VkFence fence = VK_NULL_HANDLE;
        vkCreateFence(device, &fi, NULL, &fence);
        int presented = 0;
        // Three frames, each cleared to its colour and presented.
        for (int f = 0; swapchain && !wrong[0] && f < 3; ++f) {
            uint32_t at = 0;
            r = vkAcquireNextImageKHR(device, swapchain, 5000000000ull, acquired, VK_NULL_HANDLE, &at);
            if (r != VK_SUCCESS && r != VK_SUBOPTIMAL_KHR) {
                FAIL("vkAcquireNextImageKHR: %d", r);
                break;
            }
            VkCommandBufferBeginInfo bi = {VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO, NULL, VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT, NULL};
            vkBeginCommandBuffer(cb, &bi);
            VkImageSubresourceRange range = {VK_IMAGE_ASPECT_COLOR_BIT, 0, 1, 0, 1};
            VkImageMemoryBarrier to_clear = {VK_STRUCTURE_TYPE_IMAGE_MEMORY_BARRIER, NULL, 0, VK_ACCESS_TRANSFER_WRITE_BIT,
                                             VK_IMAGE_LAYOUT_UNDEFINED, VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL,
                                             VK_QUEUE_FAMILY_IGNORED, VK_QUEUE_FAMILY_IGNORED, images[at], range};
            vkCmdPipelineBarrier(cb, VK_PIPELINE_STAGE_TOP_OF_PIPE_BIT, VK_PIPELINE_STAGE_TRANSFER_BIT, 0, 0, NULL, 0, NULL, 1, &to_clear);
            VkClearColorValue colour;
            memcpy(colour.float32, kColours[f], sizeof colour.float32);
            vkCmdClearColorImage(cb, images[at], VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL, &colour, 1, &range);
            VkImageMemoryBarrier to_present = to_clear;
            to_present.srcAccessMask = VK_ACCESS_TRANSFER_WRITE_BIT;
            to_present.dstAccessMask = 0;
            to_present.oldLayout = VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL;
            to_present.newLayout = VK_IMAGE_LAYOUT_PRESENT_SRC_KHR;
            vkCmdPipelineBarrier(cb, VK_PIPELINE_STAGE_TRANSFER_BIT, VK_PIPELINE_STAGE_BOTTOM_OF_PIPE_BIT, 0, 0, NULL, 0, NULL, 1, &to_present);
            vkEndCommandBuffer(cb);
            VkPipelineStageFlags wait = VK_PIPELINE_STAGE_TRANSFER_BIT;
            VkSubmitInfo submit = {VK_STRUCTURE_TYPE_SUBMIT_INFO, NULL, 1, &acquired, &wait, 1, &cb, 1, &drawn};
            vkResetFences(device, 1, &fence);
            if (vkQueueSubmit(queue, 1, &submit, fence) != VK_SUCCESS) FAIL("vkQueueSubmit");
            VkPresentInfoKHR present = {VK_STRUCTURE_TYPE_PRESENT_INFO_KHR, NULL, 1, &drawn, 1, &swapchain, &at, NULL};
            r = vkQueuePresentKHR(queue, &present);
            if (r != VK_SUCCESS && r != VK_SUBOPTIMAL_KHR) FAIL("vkQueuePresentKHR: %d", r);
            else presented++;
            vkWaitForFences(device, 1, &fence, VK_TRUE, 5000000000ull);
        }
        snprintf(frames, sizeof frames, "%d frames of %ux%u", presented, caps.currentExtent.width, caps.currentExtent.height);
        vkDeviceWaitIdle(device);
        vkDestroyFence(device, fence, NULL);
        vkDestroySemaphore(device, acquired, NULL);
        vkDestroySemaphore(device, drawn, NULL);
        vkDestroyCommandPool(device, pool, NULL);
        if (swapchain) vkDestroySwapchainKHR(device, swapchain, NULL);
        vkDestroyDevice(device, NULL);
    }
    vkDestroySurfaceKHR(instance, vs, NULL);
    vkDestroyInstance(instance, NULL);
    ANativeWindow_release(window);
    char out[600];
    snprintf(out, sizeof out, "%s|%s", wrong, frames);
    return (*env)->NewStringUTF(env, out);
}
