// A table that only grows and whose entries never move: any thread reads an entry by its number without a lock, and
// may keep a pointer to it for good. The JNI bridge's method and field IDs are looked at on every call into Java.
#pragma once

#include <array>
#include <atomic>
#include <cstddef>
#include <cstdint>
#include <utility>

namespace arm32 {

template <class T>
class GrowingTable {
public:
    GrowingTable() = default;
    GrowingTable(const GrowingTable&) = delete;
    GrowingTable& operator=(const GrowingTable&) = delete;
    ~GrowingTable() {
        for (auto& block : blocks_) delete[] block.load(std::memory_order_relaxed);
    }

    // The entry with that number; null for 0 and for numbers not given out yet.
    const T* at(std::uint32_t number) const {
        // Counted after the entry was written (add), so a number below the count has its entry whole.
        if (number == 0 || number > count_.load(std::memory_order_acquire)) return nullptr;
        const auto [block, place] = where(number - 1);
        return blocks_[block].load(std::memory_order_relaxed) + place;
    }

    // Adds an entry and gives its number, from 1 on. One thread at a time: the callers hold a lock already, to look
    // whether the entry is new.
    std::uint32_t add(T value) {
        const std::uint32_t before = count_.load(std::memory_order_relaxed);
        const auto [block, place] = where(before);
        T* entries = blocks_[block].load(std::memory_order_relaxed);
        if (!entries) {
            entries = new T[kFirst << block];
            blocks_[block].store(entries, std::memory_order_relaxed);
        }
        entries[place] = std::move(value);
        count_.store(before + 1, std::memory_order_release);
        return before + 1;
    }

private:
    // Entries in blocks, each twice as large as the one before: what is there stays where it is as the table grows.
    static constexpr std::size_t kFirst = 64;
    // Enough for every number of 28 bits, which is what a handle has beside its tag.
    static constexpr std::size_t kBlocks = 23;

    struct Place {
        std::size_t block, place;
    };
    static Place where(std::uint32_t index) {
        // Block b begins at kFirst * (2^b - 1).
        const std::uint64_t shifted = std::uint64_t{index} + kFirst;
        // The highest bit set (the Android NDK's library has no std::bit_width yet).
        const auto block = static_cast<std::size_t>(63 - __builtin_clzll(shifted / kFirst));
        return {block, shifted - (kFirst << block)};
    }

    std::array<std::atomic<T*>, kBlocks> blocks_{};
    std::atomic<std::uint32_t> count_{0};
};

}  // namespace arm32
