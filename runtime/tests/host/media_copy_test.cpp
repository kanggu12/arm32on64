// Checks the arithmetic of the media bridge's copies (src/media_copy.h) on the build machine: the part of a range inside a
// buffer, the span of an image's planes, and the guest's layout of PSSH info:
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

void spans() {
    const auto span = arm32::media_span({{1000, 600}, {1600, 150}, {1601, 149}});
    check(span.low == 1000 && span.high == 1750, "the planes of NV12 lie in one span");
    const auto planar = arm32::media_span({{4096, 6144}, {10240, 1536}, {11776, 1536}});
    check(planar.low == 4096 && planar.high == 13312, "the planes of I420 too");
    const auto none = arm32::media_span({});
    check(none.low == 0 && none.high == 0, "no planes, no span");
    const auto negative = arm32::media_span({{500, -10}});
    check(negative.low == 500 && negative.high == 500, "a negative length is none");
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
    }
    check(true, "random ranges and entries");
    std::printf("%d random ranges\n", times);
}

}  // namespace

int main() {
    ranges();
    spans();
    pssh();
    if (const char* times = std::getenv("MEDIA_FUZZ")) fuzz(std::atoi(times));
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
