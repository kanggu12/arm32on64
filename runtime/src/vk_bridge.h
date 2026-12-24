// The Vulkan bridge (tools/gen_vk.py writes most of it, vk_bridge.cpp has the rest): what the generated converters and
// thunks stand on. Guest pointers become host pointers through the guest's page table. Dispatchable handles (pointers on
// both sides, 32 bits in the guest) are numbers in a table of the bridge's, each with the dispatch table of its instance
// or device. Non-dispatchable handles are the same 64 bits on both sides and pass as they are.
#pragma once

// The Android structs too (the surface's, the hardware buffer's): ANativeWindow and AHardwareBuffer stay opaque here, so
// this builds on a Linux host as well.
#ifndef VK_USE_PLATFORM_ANDROID_KHR
#define VK_USE_PLATFORM_ANDROID_KHR 1
#endif
#include <vulkan/vulkan.h>

#include "gl_bridge.h"  // Words, as_float

#include <atomic>
#include <cstddef>
#include <cstdint>
#include <cstring>

namespace arm32 {

// Guest memory, read and written a word at a time at any alignment.
inline std::uint32_t rd32(const std::uint8_t* p) {
    std::uint32_t v;
    std::memcpy(&v, p, 4);
    return v;
}
inline std::uint64_t rd64(const std::uint8_t* p) {
    std::uint64_t v;
    std::memcpy(&v, p, 8);
    return v;
}
inline void wr32(std::uint8_t* p, std::uint32_t v) { std::memcpy(p, &v, 4); }
inline void wr64(std::uint8_t* p, std::uint64_t v) { std::memcpy(p, &v, 8); }

// What a dispatchable handle stands for.
enum class VkKind : std::uint8_t { kInstance, kPhysicalDevice, kDevice, kQueue, kCommandBuffer };

struct VkTable;
// One dispatchable object: the host's handle, the table its commands go through (its instance's or its device's), and
// what it belongs to, so that its handle goes with that: a physical device with its instance, a queue or a command buffer
// with its device, a command buffer also with its pool.
struct VkObject {
    // Written before the handle is given out (the table's count is published after it), cleared when the object goes.
    std::atomic<void*> host{nullptr};
    const VkTable* table = nullptr;
    std::uint64_t pool = 0;    // a command buffer's pool
    std::uint32_t owner = 0;   // the entry of the instance or device it belongs to, 0 for none
    VkKind kind = VkKind::kInstance;
    // The table is this object's own, made at its creation (an instance's or a device's), and goes with it.
    bool owns_table = false;
    // A secondary command buffer, the one kind whose vkBeginCommandBuffer reads its inheritance.
    bool secondary = false;
    void* get() const { return host.load(std::memory_order_relaxed); }
};

// One call: its thread, the guest's memory, the object of its first argument, and scratch memory that the converted
// structs live in until the call returns.
struct VkCtx {
    explicit VkCtx(Thread& thread);
    ~VkCtx();
    VkCtx(const VkCtx&) = delete;
    VkCtx& operator=(const VkCtx&) = delete;

    Thread& t;
    Memory& mem;
    // The object of the call's first argument: new dispatchable handles get its table, and belong to it.
    const VkObject* parent = nullptr;

    std::uint8_t* at(std::uint32_t g) const { return g ? mem.host(g) : nullptr; }
    void* ptr(std::uint32_t g) const { return g ? mem.host(g) : nullptr; }
    // A pointer the specification lets an app leave dangling where it is not used (noautovalidity): the host's only
    // where the guest has every page of `bytes` from g, and null otherwise, which no driver reads.
    void* ptr_checked(std::uint32_t g, std::uint64_t bytes) const { return readable(g, bytes) ? ptr(g) : nullptr; }
    // A pointer in a struct that goes to the driver as it is: checked as above in a struct that such a dangling pointer
    // led to, whose own pointers are garbage where it is stale; as it is otherwise.
    void* ptr_in(std::uint32_t g, std::uint64_t bytes) const { return careful_ ? ptr_checked(g, bytes) : ptr(g); }
    bool readable(std::uint32_t g, std::uint64_t bytes) const;
    // readable, and once in the log where it is not and no dangling pointer led there: the app then gave a pointer to
    // memory that is not there, and `what` is left out.
    bool in_memory(std::uint32_t g, std::uint64_t bytes, const char* what) const;

    void* alloc_bytes(std::size_t n);
    // n zeroed values of T in the call's scratch memory (one at least).
    template <class T>
    T* alloc(std::size_t n) {
        auto* p = static_cast<T*>(alloc_bytes(sizeof(T) * (n ? n : 1)));
        std::memset(static_cast<void*>(p), 0, sizeof(T) * (n ? n : 1));
        return p;
    }

    // The object of a guest handle; null, logged, for a handle that is none of the bridge's.
    const VkObject* object(std::uint32_t h) const;
    template <class T>
    T handle(std::uint32_t h) const {
        const VkObject* o = object(h);
        return o ? static_cast<T>(o->get()) : VK_NULL_HANDLE;
    }
    // An array of guest handles as the host's; null where the guest has no memory for all of it, so that a count that is
    // garbage costs nothing here.
    template <class T>
    const T* handles_in(std::uint32_t g, std::uint32_t n) {
        if (!g || (n && !in_memory(g, std::uint64_t{n} * 4, "an array of handles"))) return nullptr;
        T* h = alloc<T>(n);
        for (std::uint32_t k = 0; k < n; ++k) h[k] = handle<T>(rd32(at(g) + 4 * k));
        return h;
    }
    // The same where the pointer may be left dangling (noautovalidity): null without a word where it is not there.
    template <class T>
    const T* handles_in_checked(std::uint32_t g, std::uint32_t n) {
        ++careful_;
        const T* h = handles_in<T>(g, n);
        --careful_;
        return h;
    }
    // An array of guest structs as the host's, each through its converter; null where the guest has no memory for all of
    // it, as above.
    template <class T>
    T* array_in(std::uint32_t g, std::uint32_t n, std::uint32_t guest_size, void (*in)(VkCtx&, std::uint32_t, T*)) {
        if (!g || (n && !in_memory(g, std::uint64_t{n} * guest_size, "an array of structs"))) return nullptr;
        T* h = alloc<T>(n);
        for (std::uint32_t k = 0; k < n; ++k) in(*this, g + k * guest_size, &h[k]);
        return h;
    }
    // The same where the pointer may be left dangling: a stale one can point at memory the guest has, so what these
    // structs point at in turn is checked too (careful_), and none of it is followed where it is not there.
    template <class T>
    T* array_in_checked(std::uint32_t g, std::uint32_t n, std::uint32_t guest_size, void (*in)(VkCtx&, std::uint32_t, T*)) {
        ++careful_;
        T* h = array_in<T>(g, n, guest_size, in);
        --careful_;
        return h;
    }
    // An array of guest strings (layer and extension names) as the host's, null as above.
    const char* const* strings_in(std::uint32_t g, std::uint32_t n);
    const char* const* strings_in_checked(std::uint32_t g, std::uint32_t n) {
        ++careful_;
        const char* const* h = strings_in(g, n);
        --careful_;
        return h;
    }

    // An object an app names by its type and a 64-bit handle (VkObjectType, or VkDebugReportObjectTypeEXT, whose numbers
    // of the dispatchable kinds are the same): the host's handle of a dispatchable one, the others as they are.
    std::uint64_t object_in(std::uint32_t type, std::uint64_t handle) const;

    // The guest handle of a host object this call made or found, with the parent's table and belonging to it; the same
    // object, the same handle.
    std::uint32_t wrap(const void* host, VkKind kind);
    std::uint32_t wrap_with(const void* host, VkKind kind, const VkTable* table, bool owns_table);
    // The object is gone: its handle may be given to another.
    void forget(const VkObject* o);

    // The table of the call: its first argument's, or the loader's for the commands of no instance.
    const VkTable* table() const;

    // The answers of a call that cannot be made: a handle that is none, a command the driver lacks.
    std::uint64_t bad_handle(const char* name) const;
    std::uint64_t missing(const char* name) const;
    // A struct of a type the bridge does not know in a pNext chain: left out, logged once for each type.
    void unknown_in_chain(VkStructureType type) const;

private:
    friend class VkChainLevel;
    // The calling thread's own state (vk_bridge.cpp), found once a call; where its scratch memory stood when it began.
    void* thread_;
    std::size_t mark_ = 0, big_mark_ = 0;
    // Above 0 while structs that a pointer the app may leave dangling led to are read: their own pointers are then
    // followed, and given to the driver, only where the guest has the memory.
    int careful_ = 0;
    // How deep in pNext chains the reading is (VkChainLevel).
    int chain_depth_ = 0;
};

// One struct of a pNext chain that the bridge knows, whose converter reads the rest of the chain through its own pNext:
// no deeper than 64 such structs, so that a chain that loops ends.
class VkChainLevel {
public:
    explicit VkChainLevel(VkCtx& c) : c_(c) { ++c_.chain_depth_; }
    ~VkChainLevel() { --c_.chain_depth_; }
    VkChainLevel(const VkChainLevel&) = delete;
    VkChainLevel& operator=(const VkChainLevel&) = delete;
    bool too_deep() const { return c_.chain_depth_ > 64; }

private:
    VkCtx& c_;
};

// A command the bridge has nothing behind: logged once, and the app is told that the feature is not there.
std::uint64_t vk_not_bridged(const char* name);

// Registers every Vulkan command's host function. The guest's libvulkan.so has a stub for each.
void vk_register();

// The most a memory heap or a single allocation is said to hold, to the app: half of its 4 GB, all a 32-bit app could
// map at once, and no more than a 32-bit size can hold. A phone with more memory has larger heaps, and an old app that
// budgets by them, or keeps them in a 32-bit size, takes on too much.
constexpr std::uint64_t kVkMostHeap = std::uint64_t{2} << 30;

}  // namespace arm32
