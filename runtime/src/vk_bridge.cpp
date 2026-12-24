// The Vulkan bridge's hand-written part (vk_bridge.h): the handle table, scratch memory, the host's loader, and the
// commands the generator leaves to it. Those are instance and device creation (extensions and layers checked, dispatch
// tables made, versions capped), the extension lists, device memory, whose mappings are lent to the guest
// (Memory::lend) so that the app writes straight into the driver's memory, command buffers that go with their pool, the
// window surface, and the debug messengers, whose messages reach the app's callbacks.
#include "vk_convert.h"

#include "handles.h"
#include "host.h"
#include "settings.h"
#include "thread.h"

#include <dlfcn.h>

#include <algorithm>
#include <map>
#include <mutex>
#include <set>
#include <string>
#include <tuple>
#include <unordered_map>
#include <vector>

namespace arm32 {

namespace {

// ---- dispatchable handles: an index in this table, with a mark in the upper bits that no guest address has and that
// the other bridges' handles (handles.h) do not use.
constexpr std::uint32_t kMark = 0x60000000, kMarkBits = 0xff000000;
// More than an app has at once: instances, physical devices, devices, queues and command buffers together.
constexpr std::uint32_t kMostObjects = 1u << 16;
VkObject g_objects[kMostObjects];
// Entries given out so far; index 0 stays unused, the null handle.
std::atomic<std::uint32_t> g_object_count{1};
// Held to give out and take back entries; a lookup takes no lock (VkCtx::object), as every vkCmd call makes one.
std::mutex g_objects_lock;
std::vector<std::uint32_t> g_free_objects;
std::unordered_map<const void*, std::uint32_t> g_object_of;

std::uint32_t index_of(const VkObject* o) { return static_cast<std::uint32_t>(o - g_objects); }

// The entry of each queue by what names it, its device's entry, family, index and flags: one handle for it, however many
// handles the driver gives for it (the emulator's gives a new one at each vkGetDeviceQueue).
std::map<std::tuple<std::uint32_t, std::uint32_t, std::uint32_t, std::uint32_t>, std::uint32_t> g_queues;

// Whether an object type (VkObjectType or VkDebugReportObjectTypeEXT) is of a dispatchable object.
bool dispatchable_type(std::uint32_t type) {
    static_assert(VK_OBJECT_TYPE_INSTANCE == 1 && VK_OBJECT_TYPE_PHYSICAL_DEVICE == 2 && VK_OBJECT_TYPE_DEVICE == 3 && VK_OBJECT_TYPE_QUEUE == 4 &&
                  VK_OBJECT_TYPE_COMMAND_BUFFER == 6 && VK_DEBUG_REPORT_OBJECT_TYPE_COMMAND_BUFFER_EXT == 6);
    return (type >= 1 && type <= 4) || type == 6;
}

// The guest handle of a host object that has one, else 0 (the objects a debug message names).
std::uint32_t guest_handle_of(const void* host) {
    std::lock_guard<std::mutex> l(g_objects_lock);
    auto it = g_object_of.find(host);
    return it == g_object_of.end() ? 0 : kMark | it->second;
}

// Forgets every object that belongs to entry `owner` and passes `also`, then, with `self`, the owner's own entry.
// g_objects_lock is not held.
template <class Also>
void forget_children(std::uint32_t owner, Also also) {
    std::lock_guard<std::mutex> l(g_objects_lock);
    const std::uint32_t count = g_object_count.load(std::memory_order_relaxed);
    for (std::uint32_t i = 1; i < count; ++i) {
        VkObject& o = g_objects[i];
        if (o.owner != owner || !o.get() || !also(o)) continue;
        g_object_of.erase(o.get());
        if (o.owns_table) delete o.table;
        o.table = nullptr;
        o.host.store(nullptr, std::memory_order_relaxed);
        o.owner = 0;
        g_free_objects.push_back(i);
    }
}

// ---- scratch memory of the calls on this thread: a stack of 1 MB blocks, given back when the call returns.
struct Scratch {
    std::vector<char*> blocks;
    // Bytes in use, over all blocks, as if they lay one after another.
    std::size_t used = 0;
    // What does not fit in a block, each piece by itself, given back by count.
    std::vector<char*> big;
    static constexpr std::size_t kBlock = 1 << 20;
    ~Scratch() {
        for (char* b : blocks) delete[] b;
        for (char* b : big) delete[] b;
    }
};
// What the calls on a thread keep: its scratch memory, and how many of the bridge's calls run on it now, as a debug message
// that comes during one waits for its end (only a call that leaves the translated code may run the app's code). One
// thread-local object, which a call looks up once: a library's thread-local variables cost a call each to find.
struct ThreadState {
    Scratch scratch;
    int depth = 0;
};
thread_local ThreadState t_state;

// ---- the host's loader, and the table of the commands of no instance (vkCreateInstance and the lists).
PFN_vkGetInstanceProcAddr g_gipa = nullptr;
VkTable g_global;
std::once_flag g_loaded;
// Set once the loader was looked for, whatever came of it.
std::atomic<bool> g_loaded_now{false};
void load() {
    std::call_once(g_loaded, [] {
#ifdef __ANDROID__
        void* lib = dlopen("libvulkan.so", RTLD_NOW | RTLD_LOCAL);
#else
        // A Linux host's loader, by its run-time name (the runner on the build machine, with Mesa's drivers).
        void* lib = dlopen("libvulkan.so.1", RTLD_NOW | RTLD_LOCAL);
#endif
        if (lib) g_gipa = reinterpret_cast<PFN_vkGetInstanceProcAddr>(dlsym(lib, "vkGetInstanceProcAddr"));
        if (g_gipa) {
            // The commands of no instance alone, which the loader gives without one: Android's logs an error for each
            // other command it is asked for so.
            g_global.vkCreateInstance = reinterpret_cast<PFN_vkCreateInstance>(g_gipa(VK_NULL_HANDLE, "vkCreateInstance"));
            g_global.vkEnumerateInstanceExtensionProperties = reinterpret_cast<PFN_vkEnumerateInstanceExtensionProperties>(
                g_gipa(VK_NULL_HANDLE, "vkEnumerateInstanceExtensionProperties"));
            g_global.vkEnumerateInstanceLayerProperties =
                reinterpret_cast<PFN_vkEnumerateInstanceLayerProperties>(g_gipa(VK_NULL_HANDLE, "vkEnumerateInstanceLayerProperties"));
            // A loader of Vulkan 1.0 has none: the app is told 1.0 then.
            g_global.vkEnumerateInstanceVersion =
                reinterpret_cast<PFN_vkEnumerateInstanceVersion>(g_gipa(VK_NULL_HANDLE, "vkEnumerateInstanceVersion"));
        } else {
            log("arm32: vulkan: this device has no Vulkan loader");
        }
        g_loaded_now.store(true, std::memory_order_release);
    });
}

// Whether a line about `what` is the first: some are logged once.
bool first_time(const std::string& what) {
    static std::mutex lock;
    static std::set<std::string> seen;
    std::lock_guard<std::mutex> l(lock);
    return seen.insert(what).second;
}

// The newest Vulkan the bridge was generated for, which the app is told at most: 1.3, with the header's patch.
constexpr std::uint32_t kMostApi = VK_MAKE_API_VERSION(0, 1, 3, VK_HEADER_VERSION);
std::uint32_t capped_api(std::uint32_t v) {
    return VK_API_VERSION_VARIANT(v) == 0 && VK_API_VERSION_MAJOR(v) == 1 && VK_API_VERSION_MINOR(v) <= 3 ? v : kMostApi;
}

// An extension of the scope by its name, or null.
const VkExtension* extension(const char* name) {
    for (const VkExtension& e : kVkExtensions) {
        if (!std::strcmp(e.name, name)) return &e;
    }
    return nullptr;
}

// Writes the extensions of `all` that the app is told of to the guest's array at g, as vkEnumerate*ExtensionProperties
// do, each at the revision the bridge knows at most.
VkResult list_extensions(VkCtx& c, const std::vector<VkExtensionProperties>& all, bool device, std::uint32_t count_at, std::uint32_t g) {
    std::vector<VkExtensionProperties> kept;
    for (VkExtensionProperties e : all) {
        const VkExtension* x = extension(e.extensionName);
        if (!x || !x->offered || x->device != device) continue;
        // A later revision may add structs to chains that the bridge does not convert.
        e.specVersion = std::min(e.specVersion, x->version);
        kept.push_back(e);
    }
    std::uint8_t* count = c.at(count_at);
    if (!g) {
        wr32(count, static_cast<std::uint32_t>(kept.size()));
        return VK_SUCCESS;
    }
    const std::uint32_t room = rd32(count), n = std::min<std::uint32_t>(room, static_cast<std::uint32_t>(kept.size()));
    // VkExtensionProperties is the same in the guest: a name of 256 bytes and a 32-bit version.
    static_assert(sizeof(VkExtensionProperties) == 260);
    std::memcpy(c.at(g), kept.data(), n * sizeof(VkExtensionProperties));
    wr32(count, n);
    return n < kept.size() ? VK_INCOMPLETE : VK_SUCCESS;
}

// The answer to an app that asks for a layer or an extension it was not told of, as the loader gives it: no layer is
// there, and an extension of another kind or one the bridge does not convert is not either.
VkResult check_asked(const char* what, std::uint32_t layers, const char* const* layer_names, std::uint32_t n,
                     const char* const* names, bool device) {
    for (std::uint32_t k = 0; k < layers; ++k) {
        log("arm32: vulkan: the app asked for the layer %s, and no layer is there", layer_names && layer_names[k] ? layer_names[k] : "?");
        // Device layers are left out of the specification, and ignored by the loader.
        if (!device) return VK_ERROR_LAYER_NOT_PRESENT;
    }
    for (std::uint32_t k = 0; k < n; ++k) {
        const char* name = names ? names[k] : nullptr;
        const VkExtension* x = name ? extension(name) : nullptr;
        if (x && x->offered && x->device == device) continue;
        log("arm32: vulkan: the app asked for the %s extension %s, which the bridge does not offer", what, name ? name : "?");
        return VK_ERROR_EXTENSION_NOT_PRESENT;
    }
    return VK_SUCCESS;
}

// ---- device memory: the size of each allocation (a map of VK_WHOLE_SIZE needs it) and where it is lent to the guest.
struct Allocation {
    VkDevice device = VK_NULL_HANDLE;
    VkDeviceSize size = 0;
    // The lent range, whole host pages; 0 while nothing is lent.
    std::uint32_t lent = 0, lent_bytes = 0;
    // The guest address of the mapping's first byte, and the offset in the allocation it has.
    std::uint32_t mapped = 0;
    VkDeviceSize offset = 0;
    // The whole allocation is mapped and lent, and stays so until it is freed, where it is no larger than kKeptMapping: a
    // map again is the same range, and an unmap does nothing, as engines that map every frame would otherwise pay for both
    // each time.
    bool whole = false;
};
// The largest whole mapping that stays lent once the app unmaps it: a larger one gives its room in the guest's 4 GB back
// at the unmap, as a 32-bit driver gives back its address space, so that an app that maps large blocks one after another
// for an upload keeps none of them.
constexpr VkDeviceSize kKeptMapping = VkDeviceSize{16} << 20;
std::mutex g_memory_lock;
std::map<std::uint64_t, Allocation> g_memory;

// Takes back what the guest was lent of an allocation. g_memory_lock is held.
void take_back(Memory& mem, Allocation& a) {
    if (a.lent) mem.unmap(a.lent, a.lent_bytes);
    a.lent = a.lent_bytes = a.mapped = 0;
    a.whole = false;
}

// Lends the driver's mapping at `host`, `bytes` long, to the guest; false when its 4 GB have no room for it.
bool lend(Memory& mem, Allocation& a, void* host, VkDeviceSize bytes, VkDeviceSize offset) {
    // The guest has 4 GB: no mapping of more than it can hold.
    if (bytes >= (VkDeviceSize{1} << 32)) return false;
    const std::int64_t at = mem.lend(host, bytes, "[vulkan memory]");
    if (at < 0) return false;
    // The lent range is whole host pages: where it starts and how long it is, for taking it back.
    const std::size_t page = mem.host_page(), lead = reinterpret_cast<std::uintptr_t>(host) % page;
    a.lent = static_cast<std::uint32_t>(at) - static_cast<std::uint32_t>(lead);
    a.lent_bytes = static_cast<std::uint32_t>((lead + std::max<VkDeviceSize>(bytes, 1) + page - 1) / page * page);
    a.mapped = static_cast<std::uint32_t>(at);
    a.offset = offset;
    return true;
}

// ---- debug messengers: the app's callback and its user data, behind the host's callback of the bridge.
struct GuestCallback {
    std::uint32_t fn = 0, user = 0;
};
std::mutex g_callbacks_lock;
// Made by the converters of a call (post_in_*), taken by the call when it succeeds: a messenger's own, or those an
// instance's chain names, which live as long as it does.
thread_local std::vector<GuestCallback*> t_new_callbacks;
std::map<std::uint64_t, GuestCallback*> g_messengers;
std::multimap<std::uint32_t, GuestCallback*> g_instance_callbacks;

// A message on its way to the app, copied, as the driver's own memory goes when its callback returns.
struct Message {
    bool utils = true;  // VK_EXT_debug_utils, else VK_EXT_debug_report
    std::uint32_t fn = 0, user = 0;
    // Debug utils: the severity, the types, the message's id and text, its labels and objects.
    std::uint32_t severity = 0, types = 0, flags = 0;
    std::int32_t id = 0;
    std::string id_name, text;
    struct Label {
        std::string name;
        float color[4];
    };
    std::vector<Label> queue_labels, buffer_labels;
    struct Object {
        std::uint32_t type;
        std::uint64_t handle;
        std::string name;
        bool named;
    };
    std::vector<Object> objects;
    // Debug report: what it is of, where, its code and the layer that says it.
    std::uint64_t object = 0;
    std::uint32_t object_type = 0, location = 0;
    std::string prefix;
};
// The messages that came during this thread's call, for the app's callbacks once the call is over.
thread_local std::vector<Message> t_messages;
// Where the guest's libvulkan.so keeps its word that messages wait (vk_loaded), in which memory, and how many wait on all
// threads.
std::atomic<std::uint32_t> g_pending_at{0};
std::atomic<Memory*> g_pending_mem{nullptr};
std::mutex g_queue_lock;
std::uint64_t g_queued = 0;

// Sets the guest's word to whether messages wait. g_queue_lock is held.
void set_pending() {
    Memory* mem = g_pending_mem.load(std::memory_order_acquire);
    if (const std::uint32_t at = g_pending_at.load(std::memory_order_relaxed); at && mem) {
        __atomic_store_n(mem->ptr<std::uint32_t>(at), g_queued ? 1u : 0u, __ATOMIC_RELEASE);
    }
}

// Guest memory of this thread's own for the messages it hands over, made once and made larger when a message needs it:
// the command-line runner has no guest heap to ask, and the app's heap is the app's. A block for each delivery that runs
// at once: a callback that calls Vulkan can have a message of that call handed over inside it, while the message it was
// given is still in use.
struct MessageBlock {
    std::uint32_t at = 0, size = 0;
};
thread_local std::vector<MessageBlock> t_message_blocks;
// How many deliveries run on this thread now, one inside the other: the index of the next one's block.
thread_local std::size_t t_delivering = 0;

// At least `bytes` of the block of delivery `level`; 0 when the guest has no room.
std::uint32_t message_memory(Memory& mem, std::size_t level, std::size_t bytes) {
    if (t_message_blocks.size() <= level) t_message_blocks.resize(level + 1);
    MessageBlock& b = t_message_blocks[level];
    if (bytes <= b.size) return b.at;
    const std::uint32_t size = static_cast<std::uint32_t>(std::max<std::size_t>(64 * 1024, (bytes + 0xfff) & ~std::size_t{0xfff}));
    // No delivery has this block now: the ones around this one have the blocks before it.
    if (b.at) mem.unmap(b.at, b.size);
    b = MessageBlock{};
    const std::int64_t at = mem.map(0, size, kProtRead | kProtWrite, false, "[vulkan messages]");
    if (at < 0) return 0;
    b.at = static_cast<std::uint32_t>(at);
    b.size = size;
    return b.at;
}

// A delivery in progress on this thread, from when its block is filled until the app's callback returns.
struct Delivering {
    Delivering() { ++t_delivering; }
    ~Delivering() { --t_delivering; }
    Delivering(const Delivering&) = delete;
    Delivering& operator=(const Delivering&) = delete;
};

// What a message that is not handed to the app at once needs in the guest's memory: the strings and arrays it points at.
std::uint32_t guest_string(std::uint8_t*& p, std::uint32_t& g, const std::string& s) {
    std::memcpy(p, s.c_str(), s.size() + 1);
    const std::uint32_t at = g;
    p += s.size() + 1;
    g += static_cast<std::uint32_t>(s.size() + 1);
    return at;
}

// Hands one message to the app's callback, on guest thread t, in guest memory of the thread's for its strings and arrays.
void deliver(Thread& t, const Message& m) {
    Memory& mem = t.proc.mem;
    std::size_t bytes = 64 + m.id_name.size() + m.text.size() + m.prefix.size();
    if (m.utils) {
        bytes += kGuestSize_VkDebugUtilsMessengerCallbackDataEXT + 8;
        for (const auto& l : m.queue_labels) bytes += kGuestSize_VkDebugUtilsLabelEXT + l.name.size() + 1;
        for (const auto& l : m.buffer_labels) bytes += kGuestSize_VkDebugUtilsLabelEXT + l.name.size() + 1;
        for (const auto& o : m.objects) bytes += kGuestSize_VkDebugUtilsObjectNameInfoEXT + o.name.size() + 1;
    }
    // This delivery's own block, which one inside it (its callback calls Vulkan) leaves alone.
    const std::uint32_t block = message_memory(mem, t_delivering, bytes);
    if (!block) return;
    const Delivering in_use;
    std::uint8_t* base = mem.host(block);
    std::memset(base, 0, bytes);
    if (!m.utils) {
        // PFN_vkDebugReportCallbackEXT(flags, objectType, uint64_t object, size_t location, int32_t messageCode,
        // const char* pLayerPrefix, const char* pMessage, void* pUserData): the object in r2 and r3.
        std::uint8_t* p = base;
        std::uint32_t g = block;
        const std::uint32_t prefix = guest_string(p, g, m.prefix), text = guest_string(p, g, m.text);
        const std::uint32_t args[] = {m.flags, m.object_type, static_cast<std::uint32_t>(m.object), static_cast<std::uint32_t>(m.object >> 32),
                                      m.location, static_cast<std::uint32_t>(m.id), prefix, text, m.user};
        t.call(m.fn, args, sizeof args / sizeof args[0]);
        return;
    }
    // The structs first, 8-aligned (an object's handle is 64 bits), then the strings.
    const std::uint32_t data = block;
    std::uint32_t g = block + ((kGuestSize_VkDebugUtilsMessengerCallbackDataEXT + 7) & ~7u);
    const std::uint32_t objects = g;
    g += static_cast<std::uint32_t>(m.objects.size()) * kGuestSize_VkDebugUtilsObjectNameInfoEXT;
    const std::uint32_t queue_labels = g;
    g += static_cast<std::uint32_t>(m.queue_labels.size()) * kGuestSize_VkDebugUtilsLabelEXT;
    const std::uint32_t buffer_labels = g;
    g += static_cast<std::uint32_t>(m.buffer_labels.size()) * kGuestSize_VkDebugUtilsLabelEXT;
    std::uint8_t* p = mem.host(g);
    const auto label = [&](std::uint32_t at, const Message::Label& l) {
        std::uint8_t* q = mem.host(at);
        wr32(q + kGuestOffset_VkDebugUtilsLabelEXT_sType, VK_STRUCTURE_TYPE_DEBUG_UTILS_LABEL_EXT);
        wr32(q + kGuestOffset_VkDebugUtilsLabelEXT_pLabelName, guest_string(p, g, l.name));
        std::memcpy(q + kGuestOffset_VkDebugUtilsLabelEXT_color, l.color, sizeof l.color);
    };
    for (std::size_t k = 0; k < m.queue_labels.size(); ++k) label(queue_labels + static_cast<std::uint32_t>(k) * kGuestSize_VkDebugUtilsLabelEXT, m.queue_labels[k]);
    for (std::size_t k = 0; k < m.buffer_labels.size(); ++k) label(buffer_labels + static_cast<std::uint32_t>(k) * kGuestSize_VkDebugUtilsLabelEXT, m.buffer_labels[k]);
    for (std::size_t k = 0; k < m.objects.size(); ++k) {
        std::uint8_t* q = mem.host(objects + static_cast<std::uint32_t>(k) * kGuestSize_VkDebugUtilsObjectNameInfoEXT);
        wr32(q + kGuestOffset_VkDebugUtilsObjectNameInfoEXT_sType, VK_STRUCTURE_TYPE_DEBUG_UTILS_OBJECT_NAME_INFO_EXT);
        wr32(q + kGuestOffset_VkDebugUtilsObjectNameInfoEXT_objectType, m.objects[k].type);
        wr64(q + kGuestOffset_VkDebugUtilsObjectNameInfoEXT_objectHandle, m.objects[k].handle);
        if (m.objects[k].named) wr32(q + kGuestOffset_VkDebugUtilsObjectNameInfoEXT_pObjectName, guest_string(p, g, m.objects[k].name));
    }
    std::uint8_t* d = mem.host(data);
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_sType, VK_STRUCTURE_TYPE_DEBUG_UTILS_MESSENGER_CALLBACK_DATA_EXT);
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_flags, m.flags);
    if (!m.id_name.empty()) wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_pMessageIdName, guest_string(p, g, m.id_name));
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_messageIdNumber, static_cast<std::uint32_t>(m.id));
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_pMessage, guest_string(p, g, m.text));
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_queueLabelCount, static_cast<std::uint32_t>(m.queue_labels.size()));
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_pQueueLabels, m.queue_labels.empty() ? 0 : queue_labels);
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_cmdBufLabelCount, static_cast<std::uint32_t>(m.buffer_labels.size()));
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_pCmdBufLabels, m.buffer_labels.empty() ? 0 : buffer_labels);
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_objectCount, static_cast<std::uint32_t>(m.objects.size()));
    wr32(d + kGuestOffset_VkDebugUtilsMessengerCallbackDataEXT_pObjects, m.objects.empty() ? 0 : objects);
    // PFN_vkDebugUtilsMessengerCallbackEXT(severity, types, const VkDebugUtilsMessengerCallbackDataEXT*, void* pUserData);
    // what it answers, whether the call is to be cut short, comes too late here and is left.
    t.call(m.fn, {m.severity, m.types, data, m.user});
}

// A message for the app: handed over at once on a thread of the driver's own, or after the call on the app's thread
// that is in one now (its stub sees the word and asks for them, vk_deliver).
void hand_over(Message&& m) {
    if (!m.fn) return;
    if (t_state.depth == 0) {
        // A thread of the driver's own, in an app: a guest thread of its own, as the sound's callbacks have. The
        // command-line runner has no agent to make one with.
        if (Guest::get().ready) {
            if (Thread* t = Guest::get().try_current()) deliver(*t, m);
        }
        return;
    }
    t_messages.push_back(std::move(m));
    std::lock_guard<std::mutex> l(g_queue_lock);
    ++g_queued;
    set_pending();
}

// Logs a message, the first hundred warnings and errors of a run: what a report of a failing app shows.
void log_message(bool error, const char* text) {
    static std::atomic<int> logged{0};
    if (logged.fetch_add(1) < 100) log("arm32: vulkan: %s: %s", error ? "error" : "warning", text ? text : "");
}

// The host's callbacks of the app's messengers.
VKAPI_ATTR VkBool32 VKAPI_CALL on_utils(VkDebugUtilsMessageSeverityFlagBitsEXT severity, VkDebugUtilsMessageTypeFlagsEXT types,
                                        const VkDebugUtilsMessengerCallbackDataEXT* data, void* user) {
    if (!data) return VK_FALSE;
    if (severity >= VK_DEBUG_UTILS_MESSAGE_SEVERITY_WARNING_BIT_EXT) log_message(severity >= VK_DEBUG_UTILS_MESSAGE_SEVERITY_ERROR_BIT_EXT, data->pMessage);
    const auto* cb = static_cast<const GuestCallback*>(user);
    if (!cb) return VK_FALSE;
    Message m;
    m.fn = cb->fn;
    m.user = cb->user;
    m.severity = severity;
    m.types = types;
    m.flags = data->flags;
    m.id = data->messageIdNumber;
    m.id_name = data->pMessageIdName ? data->pMessageIdName : "";
    m.text = data->pMessage ? data->pMessage : "";
    for (std::uint32_t k = 0; data->pQueueLabels && k < data->queueLabelCount; ++k) {
        Message::Label l{data->pQueueLabels[k].pLabelName ? data->pQueueLabels[k].pLabelName : "", {}};
        std::memcpy(l.color, data->pQueueLabels[k].color, sizeof l.color);
        m.queue_labels.push_back(l);
    }
    for (std::uint32_t k = 0; data->pCmdBufLabels && k < data->cmdBufLabelCount; ++k) {
        Message::Label l{data->pCmdBufLabels[k].pLabelName ? data->pCmdBufLabels[k].pLabelName : "", {}};
        std::memcpy(l.color, data->pCmdBufLabels[k].color, sizeof l.color);
        m.buffer_labels.push_back(l);
    }
    for (std::uint32_t k = 0; data->pObjects && k < data->objectCount; ++k) {
        const VkDebugUtilsObjectNameInfoEXT& o = data->pObjects[k];
        std::uint64_t handle = o.objectHandle;
        // A dispatchable object by the handle the app has of it.
        if (dispatchable_type(static_cast<std::uint32_t>(o.objectType))) {
            handle = guest_handle_of(reinterpret_cast<const void*>(static_cast<std::uintptr_t>(o.objectHandle)));
        }
        m.objects.push_back({static_cast<std::uint32_t>(o.objectType), handle, o.pObjectName ? o.pObjectName : "", o.pObjectName != nullptr});
    }
    hand_over(std::move(m));
    return VK_FALSE;
}

VKAPI_ATTR VkBool32 VKAPI_CALL on_report(VkDebugReportFlagsEXT flags, VkDebugReportObjectTypeEXT type, std::uint64_t object,
                                         std::size_t location, std::int32_t code, const char* prefix, const char* text, void* user) {
    if (flags & (VK_DEBUG_REPORT_ERROR_BIT_EXT | VK_DEBUG_REPORT_WARNING_BIT_EXT)) log_message(flags & VK_DEBUG_REPORT_ERROR_BIT_EXT, text);
    const auto* cb = static_cast<const GuestCallback*>(user);
    if (!cb) return VK_FALSE;
    Message m;
    m.utils = false;
    m.fn = cb->fn;
    m.user = cb->user;
    m.flags = flags;
    m.object_type = static_cast<std::uint32_t>(type);
    m.object = object;
    // A dispatchable object by the handle the app has of it.
    if (dispatchable_type(static_cast<std::uint32_t>(type))) {
        m.object = guest_handle_of(reinterpret_cast<const void*>(static_cast<std::uintptr_t>(object)));
    }
    m.location = static_cast<std::uint32_t>(location);
    m.id = code;
    m.prefix = prefix ? prefix : "";
    m.text = text ? text : "";
    hand_over(std::move(m));
    return VK_FALSE;
}

// The callbacks a call made and did not take: it failed.
void drop_new_callbacks() {
    for (GuestCallback* cb : t_new_callbacks) delete cb;
    t_new_callbacks.clear();
}

// The window the guest's handle stands for (libandroid's, NativeActivity's), null for none.
ANativeWindow* window_of(std::uint32_t h) { return static_cast<ANativeWindow*>(handles().get(HandleKind::kWindow, h)); }

}  // namespace

// ---- VkCtx

VkCtx::VkCtx(Thread& thread) : t(thread), mem(thread.proc.mem), thread_(&t_state) {
    auto* ts = static_cast<ThreadState*>(thread_);
    mark_ = ts->scratch.used;
    big_mark_ = ts->scratch.big.size();
    ++ts->depth;
    // The loader once; after that one look at a flag.
    if (!g_loaded_now.load(std::memory_order_acquire)) load();
}

VkCtx::~VkCtx() {
    auto* ts = static_cast<ThreadState*>(thread_);
    --ts->depth;
    // The scratch memory of this call goes back; that of a call around it stays.
    Scratch& s = ts->scratch;
    s.used = mark_;
    while (s.big.size() > big_mark_) {
        delete[] s.big.back();
        s.big.pop_back();
    }
}

bool VkCtx::readable(std::uint32_t g, std::uint64_t bytes) const {
    if (!g || bytes >= (std::uint64_t{1} << 32)) return false;
    // The page table has an entry for every accessible page: no lock, as the string functions read it.
    return mem.readable(g, static_cast<std::uint32_t>(std::max<std::uint64_t>(bytes, 1)));
}

bool VkCtx::in_memory(std::uint32_t g, std::uint64_t bytes, const char* what) const {
    if (readable(g, bytes)) return true;
    // Where a pointer the app may leave dangling led, memory that is not there is no mistake of the app's.
    if (!careful_ && first_time(std::string("outside ") + what)) log("arm32: vulkan: %s outside the app's memory is left out", what);
    return false;
}

void* VkCtx::alloc_bytes(std::size_t n) {
    Scratch& s = static_cast<ThreadState*>(thread_)->scratch;
    n = (n + 15) & ~std::size_t{15};
    if (n > Scratch::kBlock) {
        // Larger than a block (thousands of structs in one call): memory of its own until the call returns.
        s.big.push_back(new char[n]);
        return s.big.back();
    }
    // The next block when this one has no room left.
    if (s.used % Scratch::kBlock + n > Scratch::kBlock) s.used = (s.used / Scratch::kBlock + 1) * Scratch::kBlock;
    const std::size_t block = s.used / Scratch::kBlock;
    while (s.blocks.size() <= block) s.blocks.push_back(new char[Scratch::kBlock]);
    char* p = s.blocks[block] + s.used % Scratch::kBlock;
    s.used += n;
    return p;
}

const VkObject* VkCtx::object(std::uint32_t h) const {
    const std::uint32_t i = h & ~kMarkBits;
    if ((h & kMarkBits) != kMark || i == 0 || i >= g_object_count.load(std::memory_order_acquire) || !g_objects[i].get()) {
        // Null where the app may give null (an optional handle) is no mistake.
        if (h && first_time("handle " + std::to_string(h))) log("arm32: vulkan: %#x is no handle of the bridge's", h);
        return nullptr;
    }
    return &g_objects[i];
}

std::uint64_t VkCtx::object_in(std::uint32_t type, std::uint64_t handle) const {
    if (!dispatchable_type(type) || handle >> 32) return handle;
    const VkObject* o = object(static_cast<std::uint32_t>(handle));
    return o ? reinterpret_cast<std::uint64_t>(o->get()) : handle;
}

std::uint32_t VkCtx::wrap(const void* host, VkKind kind) { return wrap_with(host, kind, parent ? parent->table : &g_global, false); }

std::uint32_t VkCtx::wrap_with(const void* host, VkKind kind, const VkTable* table, bool owns_table) {
    if (!host) return 0;
    std::lock_guard<std::mutex> l(g_objects_lock);
    // The same object, the same handle (vkGetDeviceQueue, vkEnumeratePhysicalDevices again).
    if (auto it = g_object_of.find(host); it != g_object_of.end()) return kMark | it->second;
    std::uint32_t i;
    if (!g_free_objects.empty()) {
        i = g_free_objects.back();
        g_free_objects.pop_back();
    } else {
        i = g_object_count.load(std::memory_order_relaxed);
        if (i >= kMostObjects) {
            log("arm32: vulkan: more than %u objects with handles", kMostObjects);
            return 0;
        }
    }
    VkObject& o = g_objects[i];
    o.table = table;
    o.owns_table = owns_table;
    o.kind = kind;
    o.pool = 0;
    o.secondary = false;
    o.owner = parent ? index_of(parent) : 0;
    o.host.store(const_cast<void*>(host), std::memory_order_release);
    // Published after its entry is whole.
    if (i == g_object_count.load(std::memory_order_relaxed)) g_object_count.store(i + 1, std::memory_order_release);
    g_object_of[host] = i;
    return kMark | i;
}

void VkCtx::forget(const VkObject* o) {
    if (!o) return;
    std::lock_guard<std::mutex> l(g_objects_lock);
    const std::uint32_t i = index_of(o);
    VkObject& e = g_objects[i];
    if (!e.get()) return;
    g_object_of.erase(e.get());
    if (e.owns_table) delete e.table;
    e.table = nullptr;
    e.owns_table = false;
    e.host.store(nullptr, std::memory_order_relaxed);
    g_free_objects.push_back(i);
}

const VkTable* VkCtx::table() const { return parent ? parent->table : &g_global; }

std::uint64_t VkCtx::bad_handle(const char* name) const {
    if (first_time(std::string("bad handle ") + name)) log("arm32: vulkan: %s with a handle that is none", name);
    return static_cast<std::uint32_t>(VK_ERROR_DEVICE_LOST);
}

std::uint64_t VkCtx::missing(const char* name) const {
    if (first_time(std::string("missing ") + name)) log("arm32: vulkan: %s is not there on this device", name);
    return static_cast<std::uint32_t>(VK_ERROR_EXTENSION_NOT_PRESENT);
}

void VkCtx::unknown_in_chain(VkStructureType type) const {
    if (first_time("chain " + std::to_string(type))) log("arm32: vulkan: a struct of type %d in a pNext chain is left out", static_cast<int>(type));
}

const char* const* VkCtx::strings_in(std::uint32_t g, std::uint32_t n) {
    // No more names than the guest has memory for (handles_in).
    if (!g || (n && !in_memory(g, std::uint64_t{n} * 4, "an array of names"))) return nullptr;
    auto** h = alloc<const char*>(n);
    // Each name's first byte at least, where a dangling pointer led here.
    for (std::uint32_t k = 0; k < n; ++k) h[k] = static_cast<const char*>(ptr_in(rd32(at(g) + 4 * k), 1));
    return h;
}

std::uint64_t vk_not_bridged(const char* name) {
    if (first_time(std::string("not bridged ") + name)) log("arm32: vulkan: %s has nothing behind it here", name);
    return static_cast<std::uint32_t>(VK_ERROR_FEATURE_NOT_PRESENT);
}

// ---- member hooks: what the generator leaves to hand-written code.

// The app's allocator is left out: the host's allocates, at create and destroy alike, as the specification allows.
void* hook_VkAllocationCallbacks_pfnAllocation(VkCtx&, std::uint32_t) { return nullptr; }
void* hook_VkAllocationCallbacks_pfnFree(VkCtx&, std::uint32_t) { return nullptr; }
void* hook_VkAllocationCallbacks_pfnInternalAllocation(VkCtx&, std::uint32_t) { return nullptr; }
void* hook_VkAllocationCallbacks_pfnInternalFree(VkCtx&, std::uint32_t) { return nullptr; }
void* hook_VkAllocationCallbacks_pfnReallocation(VkCtx&, std::uint32_t) { return nullptr; }
void* hook_VkAndroidSurfaceCreateInfoKHR_window(VkCtx&, std::uint32_t g) { return window_of(g); }
// The host's callbacks, which find the app's in their user data (post_in_*).
void* hook_VkDebugReportCallbackCreateInfoEXT_pfnCallback(VkCtx&, std::uint32_t) { return reinterpret_cast<void*>(&on_report); }
void* hook_VkDebugUtilsMessengerCreateInfoEXT_pfnUserCallback(VkCtx&, std::uint32_t) { return reinterpret_cast<void*>(&on_utils); }
// Of extensions the bridge does not offer, whose structs it leaves out of chains: never called.
void* hook_VkDeviceDeviceMemoryReportCreateInfoEXT_pfnUserCallback(VkCtx&, std::uint32_t) { return nullptr; }
void* hook_VkImportAndroidHardwareBufferInfoANDROID_buffer(VkCtx&, std::uint32_t) { return nullptr; }

void post_in_VkDebugUtilsMessengerCreateInfoEXT(VkCtx& c, std::uint32_t g, VkDebugUtilsMessengerCreateInfoEXT* h) {
    auto* cb = new GuestCallback{rd32(c.at(g) + kGuestOffset_VkDebugUtilsMessengerCreateInfoEXT_pfnUserCallback),
                                 rd32(c.at(g) + kGuestOffset_VkDebugUtilsMessengerCreateInfoEXT_pUserData)};
    t_new_callbacks.push_back(cb);
    h->pUserData = cb;
}

void post_in_VkDebugReportCallbackCreateInfoEXT(VkCtx& c, std::uint32_t g, VkDebugReportCallbackCreateInfoEXT* h) {
    auto* cb = new GuestCallback{rd32(c.at(g) + kGuestOffset_VkDebugReportCallbackCreateInfoEXT_pfnCallback),
                                 rd32(c.at(g) + kGuestOffset_VkDebugReportCallbackCreateInfoEXT_pUserData)};
    t_new_callbacks.push_back(cb);
    h->pUserData = cb;
}

// ---- members read only where the specification says that they are used (WHEN in tools/gen_vk.py): an app may leave a
// stale pointer in the others, which can point at memory it has and at garbage there.

// The inheritance of a secondary command buffer, not a primary one's. The struct of vkBeginCommandBuffer, whose command
// buffer is the call's first argument; read, with care, for any other.
bool used_VkCommandBufferBeginInfo_pInheritanceInfo(VkCtx& c, const VkCommandBufferBeginInfo*) {
    return !c.parent || c.parent->kind != VkKind::kCommandBuffer || c.parent->secondary;
}

// The tessellation state of a pipeline with both tessellation shaders.
bool used_VkGraphicsPipelineCreateInfo_pTessellationState(VkCtx&, const VkGraphicsPipelineCreateInfo* h) {
    constexpr VkShaderStageFlags both = VK_SHADER_STAGE_TESSELLATION_CONTROL_BIT | VK_SHADER_STAGE_TESSELLATION_EVALUATION_BIT;
    VkShaderStageFlags stages = 0;
    // The stages are there already: the members of WHEN are read after the others.
    for (std::uint32_t k = 0; h->pStages && k < h->stageCount; ++k) stages |= h->pStages[k].stage;
    return (stages & both) == both;
}

namespace {
// Whether a pipeline rasterizes: its state does not discard everything, or whether it does is set when it draws.
bool rasterizes(const VkGraphicsPipelineCreateInfo* h) {
    if (!h->pRasterizationState || !h->pRasterizationState->rasterizerDiscardEnable) return true;
    const VkPipelineDynamicStateCreateInfo* d = h->pDynamicState;
    for (std::uint32_t k = 0; d && d->pDynamicStates && k < d->dynamicStateCount; ++k) {
        if (d->pDynamicStates[k] == VK_DYNAMIC_STATE_RASTERIZER_DISCARD_ENABLE) return true;
    }
    return false;
}
}  // namespace

// The states that only a pipeline that rasterizes uses. The depth and stencil state and the color blending are not used
// either where the subpass has no such attachments, which the bridge does not keep: they are read where the pipeline
// rasterizes, and what they point at only where the guest has the memory (VkCtx::array_in_checked).
bool used_VkGraphicsPipelineCreateInfo_pViewportState(VkCtx&, const VkGraphicsPipelineCreateInfo* h) { return rasterizes(h); }
bool used_VkGraphicsPipelineCreateInfo_pMultisampleState(VkCtx&, const VkGraphicsPipelineCreateInfo* h) { return rasterizes(h); }
bool used_VkGraphicsPipelineCreateInfo_pDepthStencilState(VkCtx&, const VkGraphicsPipelineCreateInfo* h) { return rasterizes(h); }
bool used_VkGraphicsPipelineCreateInfo_pColorBlendState(VkCtx&, const VkGraphicsPipelineCreateInfo* h) { return rasterizes(h); }

// ---- what the app is told of the device, changed in its own copy once the driver answered.

void fix_VkPhysicalDeviceProperties(VkCtx& c, std::uint32_t g) {
    std::uint8_t* p = c.at(g) + kGuestOffset_VkPhysicalDeviceProperties_apiVersion;
    wr32(p, capped_api(rd32(p)));
}

void fix_VkPhysicalDeviceMemoryProperties(VkCtx& c, std::uint32_t g) {
    // The same layout on both sides: the host's struct describes the guest's.
    std::uint8_t* p = c.at(g);
    const std::uint32_t heaps = std::min<std::uint32_t>(rd32(p + offsetof(VkPhysicalDeviceMemoryProperties, memoryHeapCount)), VK_MAX_MEMORY_HEAPS);
    for (std::uint32_t k = 0; k < heaps; ++k) {
        std::uint8_t* size = p + offsetof(VkPhysicalDeviceMemoryProperties, memoryHeaps) + k * sizeof(VkMemoryHeap) + offsetof(VkMemoryHeap, size);
        wr64(size, std::min(rd64(size), kVkMostHeap));
    }
}

void fix_VkPhysicalDeviceMaintenance3Properties(VkCtx& c, std::uint32_t g) {
    std::uint8_t* p = c.at(g) + kGuestOffset_VkPhysicalDeviceMaintenance3Properties_maxMemoryAllocationSize;
    wr64(p, std::min(rd64(p), kVkMostHeap));
}

void fix_VkPhysicalDeviceVulkan11Properties(VkCtx& c, std::uint32_t g) {
    std::uint8_t* p = c.at(g) + kGuestOffset_VkPhysicalDeviceVulkan11Properties_maxMemoryAllocationSize;
    wr64(p, std::min(rd64(p), kVkMostHeap));
}

void fix_VkPhysicalDeviceMaintenance4Properties(VkCtx& c, std::uint32_t g) {
    std::uint8_t* p = c.at(g) + kGuestOffset_VkPhysicalDeviceMaintenance4Properties_maxBufferSize;
    wr64(p, std::min(rd64(p), kVkMostHeap));
}

// The same limit as Vulkan 1.3's own, which an app asks for in the core's struct.
void fix_VkPhysicalDeviceVulkan13Properties(VkCtx& c, std::uint32_t g) {
    std::uint8_t* p = c.at(g) + kGuestOffset_VkPhysicalDeviceVulkan13Properties_maxBufferSize;
    wr64(p, std::min(rd64(p), kVkMostHeap));
}

// ---- what the runtime does at each frame shown: counts it, for the hang watch and the stats.
void vk_after_present(VkCtx&, VkResult result) {
    if (result == VK_SUCCESS || result == VK_SUBOPTIMAL_KHR) note_frame();
}

// ---- the hand-written commands

// vkEnumerateInstanceVersion(uint32_t*): the host's, at most what the bridge was generated for.
std::uint64_t vk_hand_vkEnumerateInstanceVersion(Thread& t) {
    VkCtx c{t};
    Words w{t};
    std::uint8_t* out = c.at(w.u32());
    if (!out) return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    std::uint32_t version = VK_API_VERSION_1_0;
    // A loader of Vulkan 1.0 has no such command.
    if (g_global.vkEnumerateInstanceVersion && g_global.vkEnumerateInstanceVersion(&version) != VK_SUCCESS) version = VK_API_VERSION_1_0;
    wr32(out, capped_api(version));
    return VK_SUCCESS;
}

// vkCreateInstance(const VkInstanceCreateInfo*, const VkAllocationCallbacks*, VkInstance*)
std::uint64_t vk_hand_vkCreateInstance(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const std::uint32_t info_at = w.u32();
    (void)w.u32();  // the host's own allocator
    const std::uint32_t out = w.u32();
    // No loader, no driver: what the loader says when it finds none.
    if (!g_global.vkCreateInstance) return static_cast<std::uint32_t>(VK_ERROR_INCOMPATIBLE_DRIVER);
    t_new_callbacks.clear();
    VkInstanceCreateInfo* info = c.array_in<VkInstanceCreateInfo>(info_at, 1, kGuestSize_VkInstanceCreateInfo, &in_VkInstanceCreateInfo);
    if (!info || !out) {
        drop_new_callbacks();
        return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    }
    // No layers: the app's own (32-bit validation layers in its package) do not load, and the host's are not offered.
    if (const VkResult r = check_asked("instance", info->enabledLayerCount, info->ppEnabledLayerNames, info->enabledExtensionCount,
                                       info->ppEnabledExtensionNames, false); r != VK_SUCCESS) {
        drop_new_callbacks();
        return static_cast<std::uint32_t>(r);
    }
    VkInstance instance = VK_NULL_HANDLE;
    const VkResult r = g_global.vkCreateInstance(info, nullptr, &instance);
    if (r != VK_SUCCESS) {
        drop_new_callbacks();
        if (first_time("instance " + std::to_string(r))) log("arm32: vulkan: no instance: the driver says %d", static_cast<int>(r));
        return static_cast<std::uint32_t>(r);
    }
    // The instance's own table: its commands, and those of the devices before they have tables of their own.
    auto* table = new VkTable{};
    vk_load_table(*table, g_gipa, instance, nullptr, VK_NULL_HANDLE);
    const std::uint32_t h = c.wrap_with(instance, VkKind::kInstance, table, true);
    if (!h) {
        table->vkDestroyInstance(instance, nullptr);
        delete table;
        drop_new_callbacks();
        return static_cast<std::uint32_t>(VK_ERROR_OUT_OF_HOST_MEMORY);
    }
    {
        // The callbacks of the instance's chain live as long as it does.
        std::lock_guard<std::mutex> l(g_callbacks_lock);
        for (GuestCallback* cb : t_new_callbacks) g_instance_callbacks.emplace(h & ~kMarkBits, cb);
        t_new_callbacks.clear();
    }
    const VkApplicationInfo* app = info->pApplicationInfo;
    if (first_time("instance")) {
        log("arm32: vulkan: an instance for Vulkan %u.%u, of %s (%s)", app ? VK_API_VERSION_MAJOR(app->apiVersion) : 1,
            app ? VK_API_VERSION_MINOR(app->apiVersion) : 0, app && app->pApplicationName ? app->pApplicationName : "an app",
            app && app->pEngineName ? app->pEngineName : "no engine");
    }
    wr32(c.at(out), h);
    return VK_SUCCESS;
}

// vkDestroyInstance(VkInstance, const VkAllocationCallbacks*): the handles of its physical devices go with it, and the
// app's callbacks.
std::uint64_t vk_hand_vkDestroyInstance(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const std::uint32_t h = w.u32();
    const VkObject* o = h ? c.object(h) : nullptr;
    if (!o) return 0;
    o->table->vkDestroyInstance(static_cast<VkInstance>(o->get()), nullptr);
    const std::uint32_t i = index_of(o);
    forget_children(i, [](const VkObject&) { return true; });
    c.forget(o);
    std::lock_guard<std::mutex> l(g_callbacks_lock);
    for (auto [at, end] = g_instance_callbacks.equal_range(i); at != end; ++at) delete at->second;
    g_instance_callbacks.erase(i);
    return 0;
}

// vkCreateDevice(VkPhysicalDevice, const VkDeviceCreateInfo*, const VkAllocationCallbacks*, VkDevice*)
std::uint64_t vk_hand_vkCreateDevice(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* gpu = c.object(w.u32());
    const std::uint32_t info_at = w.u32();
    (void)w.u32();
    const std::uint32_t out = w.u32();
    if (!gpu) return c.bad_handle("vkCreateDevice");
    c.parent = gpu;
    VkDeviceCreateInfo* info = c.array_in<VkDeviceCreateInfo>(info_at, 1, kGuestSize_VkDeviceCreateInfo, &in_VkDeviceCreateInfo);
    if (!info || !out || !gpu->table->vkCreateDevice) return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    if (const VkResult r = check_asked("device", info->enabledLayerCount, info->ppEnabledLayerNames, info->enabledExtensionCount,
                                       info->ppEnabledExtensionNames, true); r != VK_SUCCESS) {
        return static_cast<std::uint32_t>(r);
    }
    // Device layers are a thing of the past, which the loader ignores.
    info->enabledLayerCount = 0;
    info->ppEnabledLayerNames = nullptr;
    VkDevice device = VK_NULL_HANDLE;
    auto* physical = static_cast<VkPhysicalDevice>(gpu->get());
    const VkResult r = gpu->table->vkCreateDevice(physical, info, nullptr, &device);
    if (r != VK_SUCCESS) {
        log("arm32: vulkan: no device: the driver says %d", static_cast<int>(r));
        return static_cast<std::uint32_t>(r);
    }
    // The device's table: the instance's, and its own commands straight from the driver (vkGetDeviceProcAddr).
    auto* table = new VkTable{*gpu->table};
    vk_load_table(*table, g_gipa, VK_NULL_HANDLE, gpu->table->vkGetDeviceProcAddr, device);
    const std::uint32_t h = c.wrap_with(device, VkKind::kDevice, table, true);
    if (!h) {
        table->vkDestroyDevice(device, nullptr);
        delete table;
        return static_cast<std::uint32_t>(VK_ERROR_OUT_OF_HOST_MEMORY);
    }
    if (first_time("device")) {
        VkPhysicalDeviceProperties p{};
        gpu->table->vkGetPhysicalDeviceProperties(physical, &p);
        log("arm32: vulkan: a device on %s, Vulkan %u.%u.%u, driver %#x, with %u extensions", p.deviceName, VK_API_VERSION_MAJOR(p.apiVersion),
            VK_API_VERSION_MINOR(p.apiVersion), VK_API_VERSION_PATCH(p.apiVersion), p.driverVersion, info->enabledExtensionCount);
    }
    wr32(c.at(out), h);
    return VK_SUCCESS;
}

// vkDestroyDevice(VkDevice, const VkAllocationCallbacks*): its memory that the guest was lent, and the handles of its queues
// and command buffers, go with it.
std::uint64_t vk_hand_vkDestroyDevice(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const std::uint32_t h = w.u32();
    const VkObject* o = h ? c.object(h) : nullptr;
    if (!o) return 0;
    auto* device = static_cast<VkDevice>(o->get());
    {
        // Memory the app did not free: the driver frees it with the device.
        std::lock_guard<std::mutex> l(g_memory_lock);
        for (auto it = g_memory.begin(); it != g_memory.end();) {
            if (it->second.device != device) {
                ++it;
                continue;
            }
            take_back(c.mem, it->second);
            it = g_memory.erase(it);
        }
    }
    o->table->vkDestroyDevice(device, nullptr);
    {
        // Its queues go with it.
        std::lock_guard<std::mutex> l(g_objects_lock);
        std::erase_if(g_queues, [&](const auto& q) { return std::get<0>(q.first) == index_of(o); });
    }
    forget_children(index_of(o), [](const VkObject&) { return true; });
    c.forget(o);
    return 0;
}

// vkEnumerateInstanceExtensionProperties(const char* layer, uint32_t* count, VkExtensionProperties*)
std::uint64_t vk_hand_vkEnumerateInstanceExtensionProperties(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const std::uint32_t layer = w.u32(), count = w.u32(), props = w.u32();
    if (!count) return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    // No layers.
    if (layer) return static_cast<std::uint32_t>(VK_ERROR_LAYER_NOT_PRESENT);
    std::vector<VkExtensionProperties> all;
    if (g_global.vkEnumerateInstanceExtensionProperties) {
        std::uint32_t n = 0;
        g_global.vkEnumerateInstanceExtensionProperties(nullptr, &n, nullptr);
        all.resize(n);
        g_global.vkEnumerateInstanceExtensionProperties(nullptr, &n, all.data());
        all.resize(n);
    }
    return static_cast<std::uint32_t>(list_extensions(c, all, false, count, props));
}

// vkEnumerateDeviceExtensionProperties(VkPhysicalDevice, const char* layer, uint32_t* count, VkExtensionProperties*)
std::uint64_t vk_hand_vkEnumerateDeviceExtensionProperties(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* gpu = c.object(w.u32());
    const std::uint32_t layer = w.u32(), count = w.u32(), props = w.u32();
    if (!gpu) return c.bad_handle("vkEnumerateDeviceExtensionProperties");
    if (!count) return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    if (layer) return static_cast<std::uint32_t>(VK_ERROR_LAYER_NOT_PRESENT);
    auto* physical = static_cast<VkPhysicalDevice>(gpu->get());
    std::uint32_t n = 0;
    gpu->table->vkEnumerateDeviceExtensionProperties(physical, nullptr, &n, nullptr);
    std::vector<VkExtensionProperties> all(n);
    gpu->table->vkEnumerateDeviceExtensionProperties(physical, nullptr, &n, all.data());
    all.resize(n);
    return static_cast<std::uint32_t>(list_extensions(c, all, true, count, props));
}

// The layers: none.
std::uint64_t vk_hand_vkEnumerateInstanceLayerProperties(Thread& t) {
    VkCtx c{t};
    Words w{t};
    if (std::uint8_t* count = c.at(w.u32())) wr32(count, 0);
    return VK_SUCCESS;
}
std::uint64_t vk_hand_vkEnumerateDeviceLayerProperties(Thread& t) {
    VkCtx c{t};
    Words w{t};
    (void)w.u32();
    if (std::uint8_t* count = c.at(w.u32())) wr32(count, 0);
    return VK_SUCCESS;
}

// arm32_vk_present(handle, name, device): whether the host has the command for this instance (0: the loader's) or device,
// as vkGetInstanceProcAddr and vkGetDeviceProcAddr of the guest's libvulkan.so ask before they answer with its stub.
std::uint64_t vk_present(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const std::uint32_t h = w.u32();
    const auto* name = static_cast<const char*>(c.ptr(w.u32()));
    const bool device = w.u32() != 0;
    if (!name || !g_gipa) return 0;
    // The commands of the extensions the bridge does not offer are not there.
    for (std::size_t k = 0; k < kVkHiddenCount; ++k) {
        if (!std::strcmp(kVkHidden[k], name)) return 0;
    }
    if (!h) return g_gipa(VK_NULL_HANDLE, name) != nullptr;
    const VkObject* o = c.object(h);
    if (!o) return 0;
    if (device) return o->table->vkGetDeviceProcAddr && o->table->vkGetDeviceProcAddr(static_cast<VkDevice>(o->get()), name) != nullptr;
    return g_gipa(static_cast<VkInstance>(o->get()), name) != nullptr;
}

// arm32_vk_loaded(&arm32_vk_pending): the guest's libvulkan.so was loaded, and keeps its word for waiting messages there.
std::uint64_t vk_loaded(Thread& t) {
    Words w{t};
    g_pending_at.store(w.u32(), std::memory_order_relaxed);
    g_pending_mem.store(&t.proc.mem, std::memory_order_release);
    if (g_trace) log("trace: vulkan: the 32-bit libvulkan.so is loaded");
    return 0;
}

// The messages that came for the app's callbacks during this thread's last call, handed over now that it returned (the
// stub asks once it sees the word set). Reentrant: it runs the app's code.
std::uint64_t vk_deliver(Thread& t) {
    // Taken out first: a callback that calls Vulkan may queue more, which its own stub delivers.
    std::vector<Message> messages;
    messages.swap(t_messages);
    for (const Message& m : messages) deliver(t, m);
    std::lock_guard<std::mutex> l(g_queue_lock);
    g_queued -= std::min<std::uint64_t>(g_queued, messages.size());
    set_pending();
    return 0;
}

// vkAllocateMemory(VkDevice, const VkMemoryAllocateInfo*, const VkAllocationCallbacks*, VkDeviceMemory*): the size kept.
std::uint64_t vk_hand_vkAllocateMemory(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* dev = c.object(w.u32());
    const std::uint32_t info_at = w.u32();
    (void)w.u32();
    const std::uint32_t out = w.u32();
    if (!dev) return c.bad_handle("vkAllocateMemory");
    if (!dev->table->vkAllocateMemory) return c.missing("vkAllocateMemory");
    c.parent = dev;
    const VkMemoryAllocateInfo* info = c.array_in<VkMemoryAllocateInfo>(info_at, 1, kGuestSize_VkMemoryAllocateInfo, &in_VkMemoryAllocateInfo);
    if (!info || !out) return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    auto* device = static_cast<VkDevice>(dev->get());
    VkDeviceMemory memory = VK_NULL_HANDLE;
    const VkResult r = dev->table->vkAllocateMemory(device, info, nullptr, &memory);
    if (r != VK_SUCCESS) return static_cast<std::uint32_t>(r);
    {
        std::lock_guard<std::mutex> l(g_memory_lock);
        Allocation a;
        a.device = device;
        a.size = info->allocationSize;
        g_memory[reinterpret_cast<std::uint64_t>(memory)] = a;
    }
    // Non-dispatchable: the same 64 bits in the guest.
    wr64(c.at(out), reinterpret_cast<std::uint64_t>(memory));
    return VK_SUCCESS;
}

// vkFreeMemory(VkDevice, VkDeviceMemory, const VkAllocationCallbacks*): a mapping goes with it.
std::uint64_t vk_hand_vkFreeMemory(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* dev = c.object(w.u32());
    const std::uint64_t memory = w.u64();
    (void)w.u32();
    if (!dev) return c.bad_handle("vkFreeMemory");
    {
        std::lock_guard<std::mutex> l(g_memory_lock);
        if (auto it = g_memory.find(memory); it != g_memory.end()) {
            take_back(c.mem, it->second);
            g_memory.erase(it);
        }
    }
    dev->table->vkFreeMemory(static_cast<VkDevice>(dev->get()), reinterpret_cast<VkDeviceMemory>(memory), nullptr);
    return 0;
}

// vkMapMemory(VkDevice, VkDeviceMemory, VkDeviceSize offset, VkDeviceSize size, VkMemoryMapFlags, void** ppData): the
// driver's mapping is lent to the guest, which then reads and writes the driver's memory itself, as on a 32-bit phone.
// The whole allocation is mapped at the first map and stays so until it is freed; where the guest's 4 GB have no room for
// all of it, the range asked for alone, which an unmap takes back.
std::uint64_t vk_hand_vkMapMemory(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* dev = c.object(w.u32());
    const std::uint64_t memory = w.u64();
    const VkDeviceSize offset = w.u64(), size = w.u64();
    const VkMemoryMapFlags flags = w.u32();
    const std::uint32_t out = w.u32();
    if (!dev) return c.bad_handle("vkMapMemory");
    if (!out) return static_cast<std::uint32_t>(VK_ERROR_MEMORY_MAP_FAILED);
    auto* device = static_cast<VkDevice>(dev->get());
    auto* handle = reinterpret_cast<VkDeviceMemory>(memory);
    std::lock_guard<std::mutex> l(g_memory_lock);
    auto it = g_memory.find(memory);
    if (it == g_memory.end() || offset > it->second.size) return static_cast<std::uint32_t>(VK_ERROR_MEMORY_MAP_FAILED);
    Allocation& a = it->second;
    if (a.whole) {
        // Mapped since an earlier map: the same memory at the same place.
        wr32(c.at(out), a.mapped + static_cast<std::uint32_t>(offset));
        return VK_SUCCESS;
    }
    // Mapped already by a map of a part (the app has to unmap first).
    if (a.mapped) return static_cast<std::uint32_t>(VK_ERROR_MEMORY_MAP_FAILED);
    void* host = nullptr;
    if (a.size < (VkDeviceSize{1} << 32) && dev->table->vkMapMemory(device, handle, 0, VK_WHOLE_SIZE, flags, &host) == VK_SUCCESS) {
        if (lend(c.mem, a, host, a.size, 0)) {
            a.whole = true;
            wr32(c.at(out), a.mapped + static_cast<std::uint32_t>(offset));
            return VK_SUCCESS;
        }
        dev->table->vkUnmapMemory(device, handle);
    }
    const VkDeviceSize bytes = size == VK_WHOLE_SIZE ? a.size - offset : size;
    const VkResult r = dev->table->vkMapMemory(device, handle, offset, size, flags, &host);
    if (r != VK_SUCCESS) return static_cast<std::uint32_t>(r);
    if (!lend(c.mem, a, host, bytes, offset)) {
        // No room in the guest's 4 GB: as a 32-bit driver that found no address for it.
        dev->table->vkUnmapMemory(device, handle);
        if (first_time("no room to map")) log("arm32: vulkan: no room for a mapping of %llu bytes", static_cast<unsigned long long>(bytes));
        return static_cast<std::uint32_t>(VK_ERROR_MEMORY_MAP_FAILED);
    }
    wr32(c.at(out), a.mapped);
    return VK_SUCCESS;
}

// vkUnmapMemory(VkDevice, VkDeviceMemory): nothing for a small whole allocation, which stays mapped until it is freed.
std::uint64_t vk_hand_vkUnmapMemory(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* dev = c.object(w.u32());
    const std::uint64_t memory = w.u64();
    if (!dev) return c.bad_handle("vkUnmapMemory");
    std::lock_guard<std::mutex> l(g_memory_lock);
    auto it = g_memory.find(memory);
    if (it == g_memory.end() || !it->second.mapped || (it->second.whole && it->second.size <= kKeptMapping)) return 0;
    // The app may not use the pointer after this: what it was lent goes back, and the driver unmaps.
    take_back(c.mem, it->second);
    dev->table->vkUnmapMemory(static_cast<VkDevice>(dev->get()), reinterpret_cast<VkDeviceMemory>(memory));
    return 0;
}

// The guest handle of the queue a call of the device c.parent found: the one it had, where that queue has one, with the
// driver's handle of now.
std::uint32_t queue_handle(VkCtx& c, VkQueue host, std::uint32_t family, std::uint32_t index, std::uint32_t flags) {
    if (!host) return 0;
    const auto key = std::make_tuple(index_of(c.parent), family, index, flags);
    {
        std::lock_guard<std::mutex> l(g_objects_lock);
        if (auto it = g_queues.find(key); it != g_queues.end()) {
            VkObject& o = g_objects[it->second];
            // A new handle of the driver's for it: calls take that one now, and a message that names it finds the entry.
            if (o.get() != host) {
                g_object_of.erase(o.get());
                g_object_of[host] = it->second;
                o.host.store(host, std::memory_order_release);
            }
            return kMark | it->second;
        }
    }
    const std::uint32_t h = c.wrap(host, VkKind::kQueue);
    if (!h) return 0;
    std::lock_guard<std::mutex> l(g_objects_lock);
    // Another thread that asked at the same time has one already: the same for both, and this entry goes with the device.
    return kMark | g_queues.emplace(key, h & ~kMarkBits).first->second;
}

// vkGetDeviceQueue(VkDevice, uint32_t queueFamilyIndex, uint32_t queueIndex, VkQueue*): a queue made without flags.
std::uint64_t vk_hand_vkGetDeviceQueue(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* dev = c.object(w.u32());
    const std::uint32_t family = w.u32(), index = w.u32(), out = w.u32();
    if (!dev) return c.bad_handle("vkGetDeviceQueue");
    if (!dev->table->vkGetDeviceQueue) return c.missing("vkGetDeviceQueue");
    c.parent = dev;
    VkQueue queue = VK_NULL_HANDLE;
    dev->table->vkGetDeviceQueue(static_cast<VkDevice>(dev->get()), family, index, &queue);
    if (out) wr32(c.at(out), queue_handle(c, queue, family, index, 0));
    return 0;
}

// vkGetDeviceQueue2(VkDevice, const VkDeviceQueueInfo2*, VkQueue*): a queue by its flags too.
std::uint64_t vk_hand_vkGetDeviceQueue2(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* dev = c.object(w.u32());
    const std::uint32_t info_at = w.u32(), out = w.u32();
    if (!dev) return c.bad_handle("vkGetDeviceQueue2");
    if (!dev->table->vkGetDeviceQueue2) return c.missing("vkGetDeviceQueue2");
    c.parent = dev;
    const VkDeviceQueueInfo2* info = c.array_in<VkDeviceQueueInfo2>(info_at, 1, kGuestSize_VkDeviceQueueInfo2, &in_VkDeviceQueueInfo2);
    if (!info) return 0;
    VkQueue queue = VK_NULL_HANDLE;
    if (info->flags == 0 && !info->pNext && dev->table->vkGetDeviceQueue) {
        // Without flags it is the queue vkGetDeviceQueue gives, as the specification says. Asked that way: Android 11's
        // emulator driver dies in its own vkGetDeviceQueue2, and the app would with it.
        dev->table->vkGetDeviceQueue(static_cast<VkDevice>(dev->get()), info->queueFamilyIndex, info->queueIndex, &queue);
    } else {
        dev->table->vkGetDeviceQueue2(static_cast<VkDevice>(dev->get()), info, &queue);
    }
    if (out) wr32(c.at(out), queue_handle(c, queue, info->queueFamilyIndex, info->queueIndex, info->flags));
    return 0;
}

// vkAllocateCommandBuffers(VkDevice, const VkCommandBufferAllocateInfo*, VkCommandBuffer*): each one's handle belongs to
// the device and to the pool.
std::uint64_t vk_hand_vkAllocateCommandBuffers(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* dev = c.object(w.u32());
    const std::uint32_t info_at = w.u32(), out = w.u32();
    if (!dev) return c.bad_handle("vkAllocateCommandBuffers");
    c.parent = dev;
    const VkCommandBufferAllocateInfo* info =
        c.array_in<VkCommandBufferAllocateInfo>(info_at, 1, kGuestSize_VkCommandBufferAllocateInfo, &in_VkCommandBufferAllocateInfo);
    if (!info || !out || !dev->table->vkAllocateCommandBuffers) return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    const std::uint32_t n = info->commandBufferCount;
    auto* buffers = c.alloc<VkCommandBuffer>(n);
    const VkResult r = dev->table->vkAllocateCommandBuffers(static_cast<VkDevice>(dev->get()), info, buffers);
    for (std::uint32_t k = 0; k < n; ++k) {
        std::uint32_t h = 0;
        if (r == VK_SUCCESS) {
            h = c.wrap(buffers[k], VkKind::kCommandBuffer);
            // Its pool, whose destruction frees it, and its level, by which vkBeginCommandBuffer reads its inheritance.
            std::lock_guard<std::mutex> l(g_objects_lock);
            if (h) {
                g_objects[h & ~kMarkBits].pool = reinterpret_cast<std::uint64_t>(info->commandPool);
                g_objects[h & ~kMarkBits].secondary = info->level == VK_COMMAND_BUFFER_LEVEL_SECONDARY;
            }
        }
        wr32(c.at(out) + 4 * k, h);
    }
    return static_cast<std::uint32_t>(r);
}

// vkDestroyCommandPool(VkDevice, VkCommandPool, const VkAllocationCallbacks*): the handles of the pool's command buffers
// go with it.
std::uint64_t vk_hand_vkDestroyCommandPool(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* dev = c.object(w.u32());
    const std::uint64_t pool = w.u64();
    (void)w.u32();
    if (!dev) return c.bad_handle("vkDestroyCommandPool");
    dev->table->vkDestroyCommandPool(static_cast<VkDevice>(dev->get()), reinterpret_cast<VkCommandPool>(pool), nullptr);
    if (pool) forget_children(index_of(dev), [pool](const VkObject& o) { return o.kind == VkKind::kCommandBuffer && o.pool == pool; });
    return 0;
}

// vkCreateAndroidSurfaceKHR(VkInstance, const VkAndroidSurfaceCreateInfoKHR*, const VkAllocationCallbacks*, VkSurfaceKHR*):
// the window behind the app's handle. The process that makes one is the one that shows the app (settings_started).
std::uint64_t vk_hand_vkCreateAndroidSurfaceKHR(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* inst = c.object(w.u32());
    const std::uint32_t info_at = w.u32();
    (void)w.u32();
    const std::uint32_t out = w.u32();
    if (!inst) return c.bad_handle("vkCreateAndroidSurfaceKHR");
    c.parent = inst;
    if (!inst->table->vkCreateAndroidSurfaceKHR) return c.missing("vkCreateAndroidSurfaceKHR");
    const VkAndroidSurfaceCreateInfoKHR* info =
        c.array_in<VkAndroidSurfaceCreateInfoKHR>(info_at, 1, kGuestSize_VkAndroidSurfaceCreateInfoKHR, &in_VkAndroidSurfaceCreateInfoKHR);
    if (!info || !out) return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    if (!info->window) {
        log("arm32: vulkan: a surface for %#x, which is no window", rd32(c.at(info_at) + kGuestOffset_VkAndroidSurfaceCreateInfoKHR_window));
        return static_cast<std::uint32_t>(VK_ERROR_NATIVE_WINDOW_IN_USE_KHR);
    }
    VkSurfaceKHR surface = VK_NULL_HANDLE;
    const VkResult r = inst->table->vkCreateAndroidSurfaceKHR(static_cast<VkInstance>(inst->get()), info, nullptr, &surface);
    if (r != VK_SUCCESS) return static_cast<std::uint32_t>(r);
    settings_started();
    if (first_time("surface")) log("arm32: vulkan: drawing to a window");
    wr64(c.at(out), reinterpret_cast<std::uint64_t>(surface));
    return VK_SUCCESS;
}

// vkCreateDebugUtilsMessengerEXT(VkInstance, const VkDebugUtilsMessengerCreateInfoEXT*, const VkAllocationCallbacks*,
// VkDebugUtilsMessengerEXT*): the host's messenger, with the bridge's callback, which hands the messages to the app's.
std::uint64_t vk_hand_vkCreateDebugUtilsMessengerEXT(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* inst = c.object(w.u32());
    const std::uint32_t info_at = w.u32();
    (void)w.u32();
    const std::uint32_t out = w.u32();
    if (!inst) return c.bad_handle("vkCreateDebugUtilsMessengerEXT");
    c.parent = inst;
    if (!inst->table->vkCreateDebugUtilsMessengerEXT) return c.missing("vkCreateDebugUtilsMessengerEXT");
    t_new_callbacks.clear();
    const auto* info = c.array_in<VkDebugUtilsMessengerCreateInfoEXT>(info_at, 1, kGuestSize_VkDebugUtilsMessengerCreateInfoEXT,
                                                                      &in_VkDebugUtilsMessengerCreateInfoEXT);
    if (!info || !out) {
        drop_new_callbacks();
        return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    }
    VkDebugUtilsMessengerEXT messenger = VK_NULL_HANDLE;
    const VkResult r = inst->table->vkCreateDebugUtilsMessengerEXT(static_cast<VkInstance>(inst->get()), info, nullptr, &messenger);
    if (r != VK_SUCCESS) {
        drop_new_callbacks();
        return static_cast<std::uint32_t>(r);
    }
    {
        std::lock_guard<std::mutex> l(g_callbacks_lock);
        g_messengers[reinterpret_cast<std::uint64_t>(messenger)] = t_new_callbacks.empty() ? nullptr : t_new_callbacks.front();
        t_new_callbacks.clear();
    }
    wr64(c.at(out), reinterpret_cast<std::uint64_t>(messenger));
    return VK_SUCCESS;
}

// vkDestroyDebugUtilsMessengerEXT(VkInstance, VkDebugUtilsMessengerEXT, const VkAllocationCallbacks*)
std::uint64_t vk_hand_vkDestroyDebugUtilsMessengerEXT(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* inst = c.object(w.u32());
    const std::uint64_t messenger = w.u64();
    if (!inst || !messenger || !inst->table->vkDestroyDebugUtilsMessengerEXT) return 0;
    inst->table->vkDestroyDebugUtilsMessengerEXT(static_cast<VkInstance>(inst->get()), reinterpret_cast<VkDebugUtilsMessengerEXT>(messenger), nullptr);
    std::lock_guard<std::mutex> l(g_callbacks_lock);
    if (auto it = g_messengers.find(messenger); it != g_messengers.end()) {
        delete it->second;
        g_messengers.erase(it);
    }
    return 0;
}

// vkCreateDebugReportCallbackEXT(VkInstance, const VkDebugReportCallbackCreateInfoEXT*, const VkAllocationCallbacks*,
// VkDebugReportCallbackEXT*): the same for the older extension.
std::uint64_t vk_hand_vkCreateDebugReportCallbackEXT(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* inst = c.object(w.u32());
    const std::uint32_t info_at = w.u32();
    (void)w.u32();
    const std::uint32_t out = w.u32();
    if (!inst) return c.bad_handle("vkCreateDebugReportCallbackEXT");
    c.parent = inst;
    if (!inst->table->vkCreateDebugReportCallbackEXT) return c.missing("vkCreateDebugReportCallbackEXT");
    t_new_callbacks.clear();
    const auto* info = c.array_in<VkDebugReportCallbackCreateInfoEXT>(info_at, 1, kGuestSize_VkDebugReportCallbackCreateInfoEXT,
                                                                      &in_VkDebugReportCallbackCreateInfoEXT);
    if (!info || !out) {
        drop_new_callbacks();
        return static_cast<std::uint32_t>(VK_ERROR_INITIALIZATION_FAILED);
    }
    VkDebugReportCallbackEXT callback = VK_NULL_HANDLE;
    const VkResult r = inst->table->vkCreateDebugReportCallbackEXT(static_cast<VkInstance>(inst->get()), info, nullptr, &callback);
    if (r != VK_SUCCESS) {
        drop_new_callbacks();
        return static_cast<std::uint32_t>(r);
    }
    {
        std::lock_guard<std::mutex> l(g_callbacks_lock);
        g_messengers[reinterpret_cast<std::uint64_t>(callback)] = t_new_callbacks.empty() ? nullptr : t_new_callbacks.front();
        t_new_callbacks.clear();
    }
    wr64(c.at(out), reinterpret_cast<std::uint64_t>(callback));
    return VK_SUCCESS;
}

// vkDestroyDebugReportCallbackEXT(VkInstance, VkDebugReportCallbackEXT, const VkAllocationCallbacks*)
std::uint64_t vk_hand_vkDestroyDebugReportCallbackEXT(Thread& t) {
    VkCtx c{t};
    Words w{t};
    const VkObject* inst = c.object(w.u32());
    const std::uint64_t callback = w.u64();
    if (!inst || !callback || !inst->table->vkDestroyDebugReportCallbackEXT) return 0;
    inst->table->vkDestroyDebugReportCallbackEXT(static_cast<VkInstance>(inst->get()), reinterpret_cast<VkDebugReportCallbackEXT>(callback), nullptr);
    std::lock_guard<std::mutex> l(g_callbacks_lock);
    if (auto it = g_messengers.find(callback); it != g_messengers.end()) {
        delete it->second;
        g_messengers.erase(it);
    }
    return 0;
}

void vk_register() { vk_register_all(); }

}  // namespace arm32
