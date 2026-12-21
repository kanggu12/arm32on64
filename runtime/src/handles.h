// 32-bit handles for host objects, whose addresses the guest cannot hold.
#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <mutex>
#include <unordered_map>
#include <vector>

namespace arm32 {

// The kinds of host object a guest handle can stand for. Each kind has handles of its own:
// drivers hand out small integers for some objects (Android's EGL display is 1, and so is the
// first fence of a driver that numbers its fences), and with one table keyed by value a fence
// and the display shared a handle, so deleting the fence lost the display.
enum class HandleKind : std::uint8_t {
    kAny,  // get() only: whatever the handle stands for
    kEglDisplay, kEglConfig, kEglContext, kEglSurface, kEglImage, kEglSync, kGlSync,
    kWindow, kAssetManager, kAsset, kAssetDir, kConfiguration, kInputEvent, kInputQueue, kLooper,
    kSensorManager, kSensor, kSensorQueue, kChoreographer, kAudioBuilder, kAudioStream,
    // The media library's (media_bridge.cpp, media_more.cpp).
    kMediaFormat, kMediaCodec, kCryptoInfo, kMediaExtractor, kDataSource, kMediaMuxer, kMediaCrypto, kMediaDrm,
    kImageReader, kImage, kHardwareBuffer, kCodecInfo, kAudioCaps, kVideoCaps, kEncoderCaps, kPerformancePoint,
    kCount
};

// The same pointer of a kind always gets the same handle; 0 stands for null. Every function checks the handle's kind: a
// handle of another kind is null to get() and part(), and left alone by the others.
//
// An object that is to be freed is parted from its handle first. Once it is freed, another thread may be given a new one
// at the same address, and that one needs a handle of its own: with the old one, it would lose it when that is dropped.
//   void* object = handles().part(kind, h);
//   free(object);
//   handles().drop(kind, h);
class HandleTable {
public:
    std::uint32_t put(HandleKind kind, const void* p);
    void* get(HandleKind kind, std::uint32_t h);
    // The object, which from now on does not have this handle, though the handle still has the object.
    void* part(HandleKind kind, std::uint32_t h);
    // After part(), when the host refused to free the object: as before.
    void join(HandleKind kind, std::uint32_t h);
    // The handle goes; its number may be given to another object.
    void drop(HandleKind kind, std::uint32_t h);

private:
    struct Entry {
        const void* p;
        HandleKind kind;
    };
    // The place in entries_ of a live handle of this kind, or 0. A stale or foreign one (a fence call handed the display)
    // has none. lock_ is held.
    std::uint32_t find(HandleKind kind, std::uint32_t h) const;

    std::mutex lock_;
    std::array<std::unordered_map<const void*, std::uint32_t>, static_cast<std::size_t>(HandleKind::kCount)> ids_;
    std::vector<Entry> entries_{Entry{nullptr, HandleKind::kAny}};
    std::vector<std::uint32_t> free_;
};
HandleTable& handles();

}  // namespace arm32
