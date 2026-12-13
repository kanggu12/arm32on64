// The table of handles.h.
#include "handles.h"

#include "host.h"

namespace arm32 {

namespace {
// What every handle has in its upper bits: no address the guest can have, and no small number either.
constexpr std::uint32_t kMark = 0x70000000, kMarkBits = 0xf0000000;
}  // namespace

std::uint32_t HandleTable::put(HandleKind kind, const void* p) {
    if (!p) return 0;
    std::lock_guard<std::mutex> l(lock_);
    auto& ids = ids_[static_cast<std::size_t>(kind)];
    auto it = ids.find(p);
    if (it != ids.end()) return kMark | it->second;
    std::uint32_t i;
    if (!free_.empty()) {
        i = free_.back();
        free_.pop_back();
        entries_[i] = Entry{p, kind};
    } else {
        i = static_cast<std::uint32_t>(entries_.size());
        entries_.push_back(Entry{p, kind});
    }
    ids[p] = i;
    return kMark | i;
}

std::uint32_t HandleTable::find(HandleKind kind, std::uint32_t h) const {
    const std::uint32_t i = h & ~kMarkBits;
    if ((h & kMarkBits) != kMark || i >= entries_.size() || !entries_[i].p) return 0;
    return kind == HandleKind::kAny || entries_[i].kind == kind ? i : 0;
}

void* HandleTable::get(HandleKind kind, std::uint32_t h) {
    if (!h) return nullptr;
    std::lock_guard<std::mutex> l(lock_);
    const std::uint32_t i = find(kind, h);
    if (!i) log("arm32: bad handle %#x", h);
    // The first entry's pointer is null.
    return const_cast<void*>(entries_[i].p);
}

void* HandleTable::part(HandleKind kind, std::uint32_t h) {
    void* p = get(kind, h);
    std::lock_guard<std::mutex> l(lock_);
    auto& ids = ids_[static_cast<std::size_t>(kind)];
    // Parted before, the object may have another handle by now, which stays.
    if (auto it = ids.find(p); p && it != ids.end() && it->second == (h & ~kMarkBits)) ids.erase(it);
    return p;
}

void HandleTable::join(HandleKind kind, std::uint32_t h) {
    std::lock_guard<std::mutex> l(lock_);
    // Unless the object got another handle meanwhile.
    if (const std::uint32_t i = find(kind, h)) ids_[static_cast<std::size_t>(kind)].emplace(entries_[i].p, i);
}

void HandleTable::drop(HandleKind kind, std::uint32_t h) {
    std::lock_guard<std::mutex> l(lock_);
    const std::uint32_t i = find(kind, h);
    if (!i) return;
    auto& ids = ids_[static_cast<std::size_t>(kind)];
    if (auto it = ids.find(entries_[i].p); it != ids.end() && it->second == i) ids.erase(it);
    entries_[i] = Entry{nullptr, HandleKind::kAny};
    free_.push_back(i);
}

HandleTable& handles() {
    static HandleTable table;
    return table;
}

}  // namespace arm32
