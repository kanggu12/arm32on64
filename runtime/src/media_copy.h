// The arithmetic of the media bridge's copies (media_bridge.cpp, media_more.cpp), apart from Android, so that the host tests
// can check it: what of a range lies inside a buffer, where an image's planes go in the guest's copy of them, and the
// guest's layout of a file's PSSH info.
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

// Where each plane of an image goes in the guest's copy of them, and how large the copy is. Planes that lie in one stretch
// of memory, apart by no more than `gap` bytes, keep their places relative to one another (an app may find that the colour
// planes of a frame lie in one another, NV12 and NV21, by their addresses), and start as far into a page of `page` bytes
// as they do on the phone. Each other stretch goes after, at a page of its own. Only the planes' own bytes are copied:
// what lies between them may be no memory at all, as planes in buffers of their own are. A length below 0 counts as 0.
struct MediaPlane {
    std::uintptr_t at;
    std::int64_t length;
};
struct MediaPlaces {
    std::vector<std::uint64_t> offset;  // each plane's place in the copy, in the planes' order
    std::uint64_t size = 0;             // the copy's size
};
inline MediaPlaces media_places(const std::vector<MediaPlane>& planes, std::uint64_t gap, std::uint64_t page) {
    MediaPlaces places;
    places.offset.resize(planes.size());
    // The planes by their addresses.
    std::vector<std::size_t> order(planes.size());
    for (std::size_t i = 0; i < order.size(); ++i) order[i] = i;
    std::sort(order.begin(), order.end(), [&](std::size_t a, std::size_t b) { return planes[a].at < planes[b].at; });
    // One past a plane's last byte, at most the last address there is.
    const auto end_of = [&](std::size_t i) {
        const auto length = static_cast<std::uintptr_t>(std::max<std::int64_t>(planes[i].length, 0));
        return planes[i].at + std::min(length, UINTPTR_MAX - planes[i].at);
    };
    for (std::size_t k = 0; k < order.size();) {
        // One stretch: the planes from here on that start no more than `gap` after the end of those before.
        const std::uintptr_t first = planes[order[k]].at;
        std::uintptr_t last = end_of(order[k]);
        std::size_t next = k + 1;
        while (next < order.size() && (planes[order[next]].at <= last || planes[order[next]].at - last <= gap)) {
            last = std::max(last, end_of(order[next++]));
        }
        // At the next page, as far into it as the stretch's first byte is into its own.
        const std::uint64_t base = (places.size + page - 1) / page * page + first % page;
        for (std::size_t j = k; j < next; ++j) places.offset[order[j]] = base + (planes[order[j]].at - first);
        places.size = base + (last - first);
        k = next;
    }
    return places;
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
