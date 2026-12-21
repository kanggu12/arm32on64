// Checks the arithmetic of the media bridge's copies (src/media_copy.h) on the build machine: the part of a range inside a
// buffer, where an image's planes go in the guest's copy, and the guest's layout of PSSH info:
//   c++ -std=c++20 -Isrc tests/host/media_copy_test.cpp -o media_copy_test && ./media_copy_test
// With MEDIA_FUZZ=<times> in the environment it also tries random ranges and entries (built with
// -fsanitize=address,undefined, that finds a read or write outside a buffer, and arithmetic that overflows).
#include "media_copy.h"

#include <cstdio>
#include <cstdlib>
#include <random>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

using arm32::media_inside;

void ranges() {
    check(media_inside(10, 20, 100) == std::pair<std::size_t, std::size_t>{10, 30}, "a range inside");
    check(media_inside(90, 20, 100) == std::pair<std::size_t, std::size_t>{90, 100}, "a range past the end, cut there");
    check(media_inside(120, 20, 100) == std::pair<std::size_t, std::size_t>{100, 100}, "a range after the end, empty");
    check(media_inside(-5, 20, 100) == std::pair<std::size_t, std::size_t>{0, 20}, "a negative offset is 0");
    check(media_inside(10, -5, 100) == std::pair<std::size_t, std::size_t>{10, 10}, "a negative size is 0");
    check(media_inside(INT64_MAX, INT64_MAX, 100) == std::pair<std::size_t, std::size_t>{100, 100}, "the largest numbers");
    check(media_inside(0, 50, 0) == std::pair<std::size_t, std::size_t>{0, 0}, "no buffer");
}

using arm32::MediaPlane;

// Copies planes of the host's to their places, as the media bridge does, and checks that each plane's bytes are where
// its place says: from buffers of each plane's own size, so that a read past one is one past its allocation.
bool copied(const std::vector<std::vector<std::uint8_t>>& buffers, const std::vector<MediaPlane>& planes) {
    const auto places = arm32::media_places(planes, 1 << 20, 4096);
    std::vector<std::uint8_t> copy(places.size);
    for (std::size_t i = 0; i < planes.size(); ++i) {
        if (places.offset[i] + static_cast<std::uint64_t>(planes[i].length) > places.size) return false;
        if (planes[i].length) std::memcpy(copy.data() + places.offset[i], reinterpret_cast<const void*>(planes[i].at), static_cast<std::size_t>(planes[i].length));
    }
    for (std::size_t i = 0; i < planes.size(); ++i) {
        if (planes[i].length && std::memcmp(copy.data() + places.offset[i], reinterpret_cast<const void*>(planes[i].at), static_cast<std::size_t>(planes[i].length))) return false;
    }
    (void)buffers;
    return true;
}

void planes() {
    // I420 in one buffer: the planes keep their places, as far into a page as on the phone.
    auto places = arm32::media_places({{4096 + 100, 6144}, {4096 + 100 + 6144, 1536}, {4096 + 100 + 7680, 1536}}, 1 << 20, 4096);
    check(places.offset == std::vector<std::uint64_t>{100, 6244, 7780} && places.size == 9316, "the planes of I420 keep their places");
    // NV12: the colour planes in one another, one byte apart.
    places = arm32::media_places({{8192, 6144}, {8192 + 6144, 1535}, {8192 + 6145, 1535}}, 1 << 20, 4096);
    check(places.offset == std::vector<std::uint64_t>{0, 6144, 6145} && places.size == 7680, "the planes of NV12 lie in one another");
    // Padding rows between planes of one buffer stay, uncopied.
    places = arm32::media_places({{0, 1000}, {65536, 500}}, 1 << 20, 4096);
    check(places.offset == std::vector<std::uint64_t>{0, 65536} && places.size == 66036, "rows of padding between planes");
    // Buffers of their own, far apart, in either order: each at a page of its own after the one before, nothing between.
    places = arm32::media_places({{0x7f0000001010, 6144}, {0x10000200, 1536}, {0x20000300, 1536}}, 1 << 20, 4096);
    check(places.offset == std::vector<std::uint64_t>{8192 + 0x10, 0x200, 4096 + 0x300} && places.size == 8192 + 0x10 + 6144,
          "planes in buffers of their own, far apart");
    places = arm32::media_places({}, 1 << 20, 4096);
    check(places.offset.empty() && places.size == 0, "no planes, no copy");
    places = arm32::media_places({{500, -10}}, 1 << 20, 4096);
    check(places.offset == std::vector<std::uint64_t>{500} && places.size == 500, "a negative length is none");
    places = arm32::media_places({{UINTPTR_MAX - 10, 100}}, 1 << 20, 4096);
    check(places.size <= 4096 + 10 + 4096, "a plane that would run past the last address");
    // Real copies from buffers of their own (with the address and undefined behaviour checks, a read between them would
    // be one outside an allocation).
    std::vector<std::vector<std::uint8_t>> buffers = {std::vector<std::uint8_t>(6144, 1), std::vector<std::uint8_t>(1536, 2), std::vector<std::uint8_t>(1536, 3)};
    std::vector<MediaPlane> own;
    for (const auto& b : buffers) own.push_back({reinterpret_cast<std::uintptr_t>(b.data()), static_cast<std::int64_t>(b.size())});
    check(copied(buffers, own), "planes in buffers of their own copied without what lies between");
    std::vector<std::vector<std::uint8_t>> nv12 = {std::vector<std::uint8_t>(6144 + 1536)};
    for (std::size_t i = 0; i < nv12[0].size(); ++i) nv12[0][i] = static_cast<std::uint8_t>(i * 7);
    const auto base = reinterpret_cast<std::uintptr_t>(nv12[0].data());
    check(copied(nv12, {{base, 6144}, {base + 6144, 1535}, {base + 6145, 1535}}), "the planes of NV12 copied in one another");
}

void pssh() {
    const std::uint8_t uuid_a[16] = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, uuid_b[16] = {0xff};
    const std::uint8_t bytes_a[3] = {7, 8, 9}, bytes_b[5] = {1, 1, 2, 3, 5};
    std::vector<std::uint8_t> block = arm32::media_pssh_block({{uuid_a, bytes_a, 3}, {uuid_b, bytes_b, 5}, {uuid_a, nullptr, 9}}, 16, 1024);
    check(block.size() == 4 + 3 * 24 + 3 + 5, "the block's size: the count, three entries, eight bytes");
    arm32::media_pssh_at(block.data(), 0x10000);
    std::uint32_t count = 0, size = 0, at = 0;
    std::memcpy(&count, block.data(), 4);
    check(count == 3, "the count");
    std::memcpy(&size, block.data() + 4 + 16, 4);
    std::memcpy(&at, block.data() + 4 + 20, 4);
    check(!std::memcmp(block.data() + 4, uuid_a, 16) && size == 3 && at == 0x10000 + 76 && !std::memcmp(block.data() + 76, bytes_a, 3), "the first entry");
    std::memcpy(&size, block.data() + 28 + 16, 4);
    std::memcpy(&at, block.data() + 28 + 20, 4);
    check(block[28] == 0xff && size == 5 && at == 0x10000 + 79 && !std::memcmp(block.data() + 79, bytes_b, 5), "the second entry");
    std::memcpy(&size, block.data() + 52 + 16, 4);
    check(size == 0, "an entry without bytes has none");
    // Fewer entries and bytes than there are, when asked.
    block = arm32::media_pssh_block({{uuid_a, bytes_a, 3}, {uuid_b, bytes_b, 5}}, 1, 2);
    std::memcpy(&count, block.data(), 4);
    std::memcpy(&size, block.data() + 4 + 16, 4);
    check(count == 1 && size == 2 && block.size() == 4 + 24 + 2, "at most so many entries and bytes");
}

void fuzz(int times) {
    std::mt19937_64 random(54321);
    for (int time = 0; time < times; ++time) {
        const auto offset = static_cast<std::int64_t>(random()), size = static_cast<std::int64_t>(random());
        const std::size_t capacity = random() % 4096;
        // The answer is a range of the buffer, used as one.
        std::vector<std::uint8_t> buffer(capacity), from(capacity, 1);
        const auto [begin, end] = media_inside(time & 1 ? offset : offset % 5000, time & 2 ? size : size % 5000, capacity);
        if (begin > end || end > capacity) {
            check(false, "a range outside its buffer");
            return;
        }
        if (end > begin) std::memcpy(buffer.data() + begin, from.data() + begin, end - begin);
        std::vector<arm32::MediaPssh> entries;
        std::vector<std::vector<std::uint8_t>> data;
        static const std::uint8_t uuid[16] = {};
        for (int n = static_cast<int>(random() % 4); n > 0; --n) {
            data.emplace_back(random() % 64, 3);
            entries.push_back({uuid, data.back().data(), data.back().size()});
        }
        std::vector<std::uint8_t> block = arm32::media_pssh_block(entries, random() % 5, random() % 80);
        arm32::media_pssh_at(block.data(), static_cast<std::uint32_t>(random()));
        // Planes in buffers of their own, or in one another within one, copied to their places.
        std::vector<std::vector<std::uint8_t>> buffers;
        std::vector<MediaPlane> planes;
        for (int n = 1 + static_cast<int>(random() % 4); n > 0; --n) {
            buffers.emplace_back(random() % 4096, static_cast<std::uint8_t>(n));
            const auto at = reinterpret_cast<std::uintptr_t>(buffers.back().data());
            const std::size_t size = buffers.back().size();
            if (size > 2 && random() % 2) {
                // Two planes in one another, as NV12's colour planes.
                planes.push_back({at, static_cast<std::int64_t>(size - 1)});
                planes.push_back({at + 1, static_cast<std::int64_t>(size - 1)});
            } else {
                planes.push_back({at, static_cast<std::int64_t>(size)});
            }
        }
        if (!copied(buffers, planes)) {
            check(false, "planes copied to their places");
            return;
        }
    }
    check(true, "random ranges, entries and planes");
    std::printf("%d random ranges\n", times);
}

}  // namespace

int main() {
    ranges();
    planes();
    pssh();
    if (const char* times = std::getenv("MEDIA_FUZZ")) fuzz(std::atoi(times));
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
