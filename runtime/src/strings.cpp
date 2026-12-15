// The C library's functions over memory and strings, done by the host's. The guest's own look at a byte or a word in each
// round of a loop, and every round of them is translated code that keeps its registers in memory; the host's take 16 bytes
// and more at a time.
//
// The guest's libc.so leads to them by its symbols (tools/host_strings.py): memcpy and the others stand for a few
// instructions each that come here with an svc, and go on to the library's own function when the answer is that the host
// did nothing. So whoever finds the function by its name gets the same one as before, a library with functions of its own
// keeps those, and all that the host cannot do as the guest's function does is left to that: above all an address that
// cannot be reached, whose SIGSEGV comes from the instruction it always came from, with the registers of that moment.
// Likewise the SIGBUS of a page that its file no longer has, which only an access finds out: where a file can be cut
// short the host's function runs ready for that (bus_error). It costs nothing until such a file is mapped; from then on
// each call asks of its pages whether they are that file's, which takes about a nanosecond.
//
// They run inside the JIT's callback (thread.h, kHostBase): they call no guest code and wait for nothing.
#include <algorithm>
#include <cstring>

#include "thread.h"

namespace arm32 {
namespace {

using Bytes = std::uint8_t*;
using Registers = std::array<std::uint32_t, 16>;

// No signal reaches the thread while one of them runs, so one that writes does no more than this at a time, which takes
// about a millisecond. For more than this the guest's own is nearly as fast: memory is what it waits for.
constexpr std::uint32_t kMost = 8u << 20;

// What a function does about pages that can vanish (Memory::can_vanish). There are none, as in most programs, and it spends
// no time on them. Or it leaves a call that comes to one to the guest, as with one that cannot be reached. Or it runs under
// bus_error, and finds out of each whether it is gone.
enum class Files { kNone, kLeft, kTried };

// The page table's entry for a page, null when the host's function is not to touch it. Each function looks up a page before
// it touches it, and all that it writes to or copies before it writes the first byte.
template <Files kFiles>
Bytes entry_of(Memory& mem, std::uint32_t page) {
    const Bytes entry = (*mem.page_table())[page];
    if (kFiles != Files::kNone && entry && mem.can_vanish(page << kPageShift)) {
        if (kFiles == Files::kLeft) return nullptr;
        // A page that is gone shows here, with nothing written yet.
        (void)*static_cast<const volatile std::uint8_t*>(entry + (page << kPageShift));
    }
    return entry;
}

// Where a guest address is on the host, and in `length` how much of what was asked for lies behind it in the same page.
// Null for a page that cannot be reached.
template <Files kFiles>
Bytes in_page(Memory& mem, gaddr at, std::uint32_t& length) {
    const Bytes base = entry_of<kFiles>(mem, at >> kPageShift);
    if (!base) return nullptr;
    length = std::min<std::uint32_t>(length, kPageSize - at % kPageSize);
    return base + at;
}

// Where `length` bytes of guest memory are on the host, when all can be reached and they lie there one after another, as
// all but lent memory does (Memory::lend). Null otherwise.
template <Files kFiles>
Bytes whole(Memory& mem, gaddr at, std::uint32_t length) {
    if (!length) return nullptr;
    const std::uint64_t last = std::uint64_t{at} + length - 1;
    if (last >> 32) return nullptr;
    const std::uint32_t first = at >> kPageShift, end = static_cast<std::uint32_t>(last >> kPageShift);
    const Bytes base = entry_of<kFiles>(mem, first);
    if (!base) return nullptr;
    for (std::uint32_t page = first + 1; page <= end; ++page) {
        if (entry_of<kFiles>(mem, page) != base) return nullptr;
    }
    return base + at;
}

// Whether `length` bytes can all be reached.
template <Files kFiles>
bool there(Memory& mem, gaddr at, std::uint32_t length) {
    if (!length) return true;
    const std::uint64_t last = std::uint64_t{at} + length - 1;
    if (last >> 32) return false;
    for (std::uint32_t page = at >> kPageShift; page <= last >> kPageShift; ++page) {
        if (!entry_of<kFiles>(mem, page)) return false;
    }
    return true;
}

// The first of n bytes in which a and b differ, or, with `ends`, in which a string in a ends; n when there is none.
// Inline in each version of compare: as a function of its own it makes a comparison of 256 bytes up to a third slower.
[[gnu::always_inline]] inline std::uint32_t first_difference(const std::uint8_t* a, const std::uint8_t* b, std::uint32_t n, bool ends) {
    std::uint32_t i = 0;
    // Eight bytes at a time, up to `end`. True when i is the place.
    const auto words = [&](std::uint32_t end) {
        for (; i + 8 <= end; i += 8) {
            std::uint64_t x, y;
            std::memcpy(&x, a + i, sizeof x);
            std::memcpy(&y, b + i, sizeof y);
            std::uint64_t found = x ^ y;
            // The top bit of each byte that is zero. A byte above a zero one may have it as well: the lowest counts.
            if (ends) found |= (x - 0x0101010101010101u) & ~x & 0x8080808080808080u;
            if (found) {
                i += static_cast<std::uint32_t>(__builtin_ctzll(found)) / 8;
                return true;
            }
        }
        return false;
    };
    // Most strings end here, before a call of a function is worth it.
    if (words(std::min<std::uint32_t>(n, 64))) return i;
    constexpr std::uint32_t kStep = 256;
    while (n - i >= kStep && !std::memcmp(a + i, b + i, kStep) && !(ends && std::memchr(a + i, 0, kStep))) i += kStep;
    if (words(n)) return i;
    while (i < n && a[i] == b[i] && !(ends && !a[i])) ++i;
    return i;
}

// Compares up to n bytes page by page: what lies behind the difference need not be there. The answer is the difference of
// the two bytes, as the guest's functions give it.
template <Files kFiles>
bool compare(Memory& mem, Registers& r, std::uint32_t n, bool ends) {
    gaddr a = r[0], b = r[1];
    while (n) {
        std::uint32_t here = n;
        const Bytes at_a = in_page<kFiles>(mem, a, here);
        const Bytes at_b = in_page<kFiles>(mem, b, here);
        if (!at_a || !at_b) return false;
        const std::uint32_t i = first_difference(at_a, at_b, here, ends);
        if (i < here) {
            r[0] = static_cast<std::uint32_t>(at_a[i] - at_b[i]);
            return true;
        }
        a += here, b += here, n -= here;
    }
    r[0] = 0;
    return true;
}

// The length of the string at `at`; false when it runs into a page that cannot be reached.
template <Files kFiles>
bool length_of(Memory& mem, gaddr at, std::uint32_t& length) {
    for (gaddr from = at;;) {
        std::uint32_t here = kPageSize;
        const Bytes bytes = in_page<kFiles>(mem, from, here);
        if (!bytes) return false;
        if (const void* end = std::memchr(bytes, 0, here)) {
            length = from - at + static_cast<std::uint32_t>(static_cast<const std::uint8_t*>(end) - bytes);
            return true;
        }
        from += here;
    }
}

// Copies between places that do not overlap. What the guest's function makes of two that do is its own affair.
template <Files kFiles>
bool copy(Memory& mem, gaddr to, gaddr from, std::uint32_t n) {
    if (n > kMost) return false;
    const Bytes out = whole<kFiles>(mem, to, n), in = whole<kFiles>(mem, from, n);
    if (!out || !in || (out < in + n && in < out + n)) return false;
    std::memcpy(out, in, n);
    return true;
}

template <Files kFiles>
bool do_memcpy(Memory& mem, Registers& r) { return copy<kFiles>(mem, r[0], r[1], r[2]); }

template <Files kFiles>
bool do_memmove(Memory& mem, Registers& r) {
    if (r[2] > kMost) return false;
    const Bytes out = whole<kFiles>(mem, r[0], r[2]), in = whole<kFiles>(mem, r[1], r[2]);
    if (!out || !in) return false;
    std::memmove(out, in, r[2]);
    return true;
}

template <Files kFiles>
bool do_memset(Memory& mem, Registers& r) {
    if (r[2] > kMost) return false;
    const Bytes out = whole<kFiles>(mem, r[0], r[2]);
    if (!out) return false;
    std::memset(out, static_cast<int>(r[1] & 0xff), r[2]);
    return true;
}

// Page by page: a program may give a length beyond what is there when it knows that the byte comes before that.
template <Files kFiles>
bool do_memchr(Memory& mem, Registers& r) {
    gaddr at = r[0];
    for (std::uint32_t n = r[2]; n;) {
        std::uint32_t here = n;
        const Bytes bytes = in_page<kFiles>(mem, at, here);
        if (!bytes) return false;
        if (const void* found = std::memchr(bytes, static_cast<int>(r[1] & 0xff), here)) {
            r[0] = at + static_cast<std::uint32_t>(static_cast<const std::uint8_t*>(found) - bytes);
            return true;
        }
        at += here, n -= here;
    }
    r[0] = 0;
    return true;
}

// The guest's reads on behind the first difference, and may fault there: so all has to be there.
template <Files kFiles>
bool do_memcmp(Memory& mem, Registers& r) {
    return there<kFiles>(mem, r[0], r[2]) && there<kFiles>(mem, r[1], r[2]) && compare<kFiles>(mem, r, r[2], false);
}

template <Files kFiles>
bool do_strlen(Memory& mem, Registers& r) { return length_of<kFiles>(mem, r[0], r[0]); }

template <Files kFiles>
bool do_strcmp(Memory& mem, Registers& r) { return compare<kFiles>(mem, r, ~0u, true); }

template <Files kFiles>
bool do_strncmp(Memory& mem, Registers& r) { return compare<kFiles>(mem, r, r[2], true); }

template <Files kFiles>
bool do_strcpy(Memory& mem, Registers& r) {
    std::uint32_t length;
    return length_of<kFiles>(mem, r[1], length) && copy<kFiles>(mem, r[0], r[1], length + 1);
}

template <Files kFiles>
bool do_strchr(Memory& mem, Registers& r) {
    for (gaddr at = r[0];;) {
        // In steps: a search line by line through a long text does not look at the whole page each time.
        std::uint32_t here = 256;
        const Bytes bytes = in_page<kFiles>(mem, at, here);
        if (!bytes) return false;
        const auto* end = static_cast<const std::uint8_t*>(std::memchr(bytes, 0, here));
        // The zero at the end counts: it is what a search for zero finds.
        const std::uint32_t n = end ? static_cast<std::uint32_t>(end - bytes) + 1 : here;
        if (const void* found = std::memchr(bytes, static_cast<int>(r[1] & 0xff), n)) {
            r[0] = at + static_cast<std::uint32_t>(static_cast<const std::uint8_t*>(found) - bytes);
            return true;
        }
        if (end) {
            r[0] = 0;
            return true;
        }
        at += here;
    }
}

using Function = bool(Memory&, Registers&);

// With pages about that can vanish: a call that was left, maybe for one of them, is tried. Nothing is written by then.
template <Function* kLeft, Function* kTried>
bool left_or_tried(Memory& mem, Registers& r) {
    if (kLeft(mem, r)) return true;
    bool done = false;
    return !bus_error([&] { done = kTried(mem, r); }) && done;
}

// In the order of tools/host_strings.py: while there is no page that can vanish, and from the first one on.
#define BOTH(name) {name<Files::kNone>, left_or_tried<name<Files::kLeft>, name<Files::kTried>>}
constexpr Function* kFunctions[][2] = {BOTH(do_memcpy), BOTH(do_memmove), BOTH(do_memset), BOTH(do_memchr),  BOTH(do_memcmp),
                                       BOTH(do_strlen), BOTH(do_strcmp),  BOTH(do_strncmp), BOTH(do_strcpy), BOTH(do_strchr)};
#undef BOTH

}  // namespace

bool string_function(Thread& t, std::uint32_t number) {
    constexpr std::uint32_t kFirst = 0xa0;  // in an svc of Thumb code there is room for eight bits
    if (number < kFirst || number - kFirst >= std::size(kFunctions)) return false;
    auto& r = t.jit().Regs();
    // A program may make its system calls with any number in the instruction. Ours are followed by a comparison of r12 with
    // zero, in ARM or Thumb code.
    std::uint32_t next;
    std::memcpy(&next, t.proc.mem.host(r[15]), sizeof next);
    if (next != 0xe35c0000u && next != 0x0f00f1bcu) return false;
    // r12 is free at the start of a function, and tells the stub whether r0 is the answer.
    r[12] = kFunctions[number - kFirst][t.proc.mem.some_can_vanish()](t.proc.mem, r);
    return true;
}

}  // namespace arm32
