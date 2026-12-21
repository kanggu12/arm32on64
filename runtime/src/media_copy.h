// The arithmetic of the media bridge's copies (media_bridge.cpp, media_more.cpp), apart from Android, so that the host tests
// can check it: what of a range lies inside a buffer, where an image's planes lie together, and the guest's layout of a
// file's PSSH info.
#pragma once

#include <algorithm>
#include <cstdint>
#include <cstring>
#include <utility>
#include <vector>

namespace arm32 {

// [begin, end) of `size` bytes from `offset` on, in a buffer of `capacity` bytes: what of a range that a codec or the app
// gave lies inside it. A negative offset or size counts as 0, and a range past the end is cut there.
inline std::pair<std::size_t, std::size_t> media_inside(std::int64_t offset, std::int64_t size, std::size_t capacity) {
    const auto most = static_cast<std::int64_t>(std::min<std::size_t>(capacity, INT64_MAX / 4));
    const std::int64_t begin = std::clamp<std::int64_t>(offset, 0, most);
    // Each part no larger than the buffer first, so that the sum cannot overflow.
    const std::int64_t end = std::clamp<std::int64_t>(begin + std::clamp<std::int64_t>(size, 0, most), begin, most);
    return {static_cast<std::size_t>(begin), static_cast<std::size_t>(end)};
}

// The addresses all planes of an image cover: the lowest of their starts and the highest of their ends. A plane's length
// below 0 counts as 0. {0, 0} for none.
struct MediaSpan {
    std::uintptr_t low = 0, high = 0;
};
inline MediaSpan media_span(const std::vector<std::pair<std::uintptr_t, std::int64_t>>& planes) {
    if (planes.empty()) return {};
    MediaSpan span{planes[0].first, planes[0].first};
    for (const auto& [at, length] : planes) {
        span.low = std::min(span.low, at);
        span.high = std::max(span.high, at + static_cast<std::uintptr_t>(std::max<std::int64_t>(length, 0)));
    }
    return span;
}

// One entry of a file's PSSH info: its scheme's UUID, and its bytes.
struct MediaPssh {
    const std::uint8_t* uuid;
    const std::uint8_t* data;
    std::size_t size;
};
// The guest's layout of PSSH info, in one block: the count, then each entry's UUID, size and the address of its bytes
// (24 bytes each), then the bytes. The addresses are places in the block until media_pssh_at adds the block's address.
// At most `most` entries, and `most_bytes` of each.
inline std::vector<std::uint8_t> media_pssh_block(const std::vector<MediaPssh>& entries, std::size_t most, std::size_t most_bytes) {
    const std::size_t n = std::min(entries.size(), most);
    std::vector<std::uint8_t> block(4 + n * 24);
    const auto count = static_cast<std::uint32_t>(n);
    std::memcpy(block.data(), &count, 4);
    for (std::size_t i = 0; i < n; ++i) {
        const MediaPssh& e = entries[i];
        const std::size_t size = e.data ? std::min(e.size, most_bytes) : 0;
        std::memcpy(block.data() + 4 + i * 24, e.uuid, 16);
        const auto size32 = static_cast<std::uint32_t>(size);
        std::memcpy(block.data() + 4 + i * 24 + 16, &size32, 4);
        const auto place = static_cast<std::uint32_t>(block.size());
        std::memcpy(block.data() + 4 + i * 24 + 20, &place, 4);
        block.insert(block.end(), e.data, e.data + size);
    }
    return block;
}
// The block's places made addresses, once it lies at `base` in the guest's memory (`block` points at it there).
inline void media_pssh_at(std::uint8_t* block, std::uint32_t base) {
    std::uint32_t n = 0;
    std::memcpy(&n, block, 4);
    for (std::uint32_t i = 0; i < n; ++i) {
        std::uint32_t place = 0;
        std::memcpy(&place, block + 4 + i * 24 + 20, 4);
        place += base;
        std::memcpy(block + 4 + i * 24 + 20, &place, 4);
    }
}

}  // namespace arm32
