// Guest address space: 4 GB of host address space, guest address g at host base + g.
//
// The whole range is reserved once with no access. Guest mappings make the host pages under them
// readable and writable; protections are kept in the mapping list and in the page table Dynarmic
// reads, not in the host page tables. That keeps guest pages at 4 KB even when the host pages
// are 16 KB, at the cost of not trapping guest writes to read-only pages (Android code does not
// rely on that). A file mapped private is the file's own pages there as well, as far as whole host
// pages go (map_private). With host_guards (fastmem), a host page whose guest pages are all
// PROT_NONE is closed on the host as well, so guard pages still fault.
//
// Memory of the host's own that the guest is to reach (lend) is only in the page table: its entries lead there. The host
// pages at those guest addresses stay without access, so that translated code which goes to them without the table
// (fastmem) faults once and is then translated to use it.
#include "runtime.h"

#include <algorithm>
#include <cerrno>
#include <cinttypes>
#include <csetjmp>
#include <csignal>
#include <cstdio>
#include <cstring>
#include <fcntl.h>
#include <pthread.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <ucontext.h>
#include <unistd.h>

namespace arm32 {

namespace {
// Where mmap places mappings without a usable hint: top-down below the stack, as on 32-bit ARM Linux.
constexpr gaddr kMmapTop = 0xbe000000;
// Nothing is placed below this unless asked for by address: null-pointer accesses always fault,
// and no guest buffer can be taken for a GL buffer offset by the graphics bridge.
constexpr gaddr kMmapBottom = kLowestGuestPointer;
// The 4 GB guest range plus slack, so host page rounding never reaches outside the reservation.
constexpr std::size_t kReserve = (std::size_t{1} << 32) + (std::size_t{1} << 20);
// One past a mapping's last byte; a mapping that reaches the top of the 4 GB has end 0.
std::uint64_t end_of(const Vma& v) { return v.end ? v.end : std::uint64_t{1} << 32; }

// A table of `bytes` zeros for good, or null: pages straight from the system, which take memory only once something is
// written to them. The tables have an entry for each page of the 4 GB, and a program has few of those.
void* zero_table(std::size_t bytes) {
    void* p = mmap(nullptr, bytes, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    return p == MAP_FAILED ? nullptr : p;
}

// The `size` bytes of a file from `offset` on, as far as it goes: 0, or a negative errno.
int read_file(int fd, std::uint8_t* to, std::uint64_t size, std::uint64_t offset) {
    while (size > 0) {
        const ssize_t n = pread(fd, to, size, static_cast<off_t>(offset));
        if (n < 0 && errno == EINTR) continue;
        if (n < 0) return -errno;
        if (n == 0) break;
        to += n;
        offset += static_cast<std::uint64_t>(n);
        size -= static_cast<std::uint64_t>(n);
    }
    return 0;
}
}  // namespace

bool Memory::init(std::size_t host_page) {
    // The host page size decides the granularity at which host memory can be made accessible.
    host_page_ = std::max(host_page, static_cast<std::size_t>(sysconf(_SC_PAGESIZE)));
    host_shift_ = __builtin_ctzll(host_page_);
    // Reserve the whole guest range without committing memory; pages become accessible on demand.
    void* p = mmap(nullptr, kReserve, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    if (p == MAP_FAILED) {
        log("arm32: cannot reserve 4 GB of address space: %s", strerror(errno));
        return false;
    }
    base_ = static_cast<std::uint8_t*>(p);
    // Every guest page starts unmapped: a null entry makes Dynarmic call back instead of reading.
    page_table_ = static_cast<PageTable*>(zero_table(sizeof(PageTable)));
    // One state per host page of the reservation: released and no file's, which are both 0, to begin with.
    static_assert(kHostReleased == 0 && kNoFile == 0);
    committed_ = static_cast<std::uint8_t*>(zero_table(kReserve / host_page_));
    from_file_ = static_cast<std::uint8_t*>(zero_table(kReserve / host_page_));
    if (page_table_ && committed_ && from_file_) return true;
    log("arm32: no memory for the tables of the 4 GB: %s", strerror(errno));
    return false;
}

std::int64_t Memory::find_free(gaddr hint, std::uint32_t length) const {
    // A hint is honoured when the whole range is free, as Linux does.
    if (hint >= kMmapBottom && std::uint64_t{hint} + length <= kMmapTop) {
        auto next = vmas_.lower_bound(hint);
        bool clear = next == vmas_.end() || next->first >= hint + length;
        if (clear && next != vmas_.begin()) {
            auto prev = std::prev(next);
            clear = prev->second.end <= hint;
        }
        if (clear) return hint;
    }
    // Otherwise take the highest gap below kMmapTop that fits, walking the mappings downwards.
    std::uint64_t top = kMmapTop;
    auto it = vmas_.lower_bound(kMmapTop);
    while (true) {
        // The gap below `top` reaches down to the end of the previous mapping (or the bottom).
        std::uint64_t floor = kMmapBottom;
        if (it != vmas_.begin()) {
            auto prev = std::prev(it);
            floor = std::max<std::uint64_t>(floor, prev->second.end);
            // A mapping that straddles kMmapTop leaves no gap above it.
            if (prev->second.end > top) floor = top;
        }
        if (top >= floor + length) return static_cast<std::int64_t>(top - length);
        if (it == vmas_.begin()) break;
        --it;
        top = it->first;
        if (top <= kMmapBottom) break;
    }
    return -ENOMEM;
}

std::int64_t Memory::find_free_at(gaddr hint, std::uint64_t length, std::uint64_t lead) const {
    if (length + host_page_ > kMmapTop) return -ENOMEM;
    // A hint at such a place, as it is.
    if (hint % host_page_ == lead && find_free(hint, static_cast<std::uint32_t>(length)) == hint) return hint;
    // Room for the range wherever in it the first such place is.
    const std::int64_t at = find_free(hint, static_cast<std::uint32_t>(length + host_page_ - kPageSize));
    if (at < 0) return at;
    const auto into = static_cast<std::uint64_t>(at) % host_page_;
    return at + static_cast<std::int64_t>((lead + host_page_ - into) % host_page_);
}

void Memory::set_host(std::size_t first, std::size_t last, int prot, std::uint8_t state) {
    if (mprotect(base_ + first * host_page_, (last - first) * host_page_, prot) < 0 && prot != PROT_NONE) {
        // A file that is open for reading only among them, which can be opened for no more: page by page then.
        for (std::size_t hp = first; hp < last; ++hp) {
            if (mprotect(base_ + hp * host_page_, host_page_, prot) < 0) mprotect(base_ + hp * host_page_, host_page_, PROT_READ);
        }
    }
    std::fill(committed_ + first, committed_ + last, state);
}

std::uint64_t Memory::held_bytes() const {
    std::lock_guard<std::recursive_mutex> g(lock_);
    std::uint64_t pages = 0;
    for (std::size_t hp = 0; hp < kReserve / host_page_; ++hp) pages += committed_[hp] != kHostReleased && from_file_[hp] == kNoFile;
    return pages * host_page_;
}

std::uint64_t Memory::mapped_bytes() const {
    std::lock_guard<std::recursive_mutex> g(lock_);
    // A few thousand mappings at the most: a moment, every five seconds.
    std::uint64_t bytes = 0;
    for (const auto& [start, v] : vmas_) bytes += end_of(v) - start;
    return bytes;
}

void Memory::commit(gaddr start, gaddr end) {
    // Open every host page under [start, end) that is not open yet, in contiguous runs: released
    // pages come back reading as zero, closed ones keep their contents.
    std::size_t first = start / host_page_;
    std::size_t last = (std::uint64_t{end} + host_page_ - 1) / host_page_;
    std::size_t run = first;
    for (std::size_t hp = first; hp <= last; ++hp) {
        bool stop = hp == last || committed_[hp] == kHostOpen;
        if (stop && run < hp) set_host(run, hp, PROT_READ | PROT_WRITE, kHostOpen);
        if (stop) run = hp + 1;
    }
}

bool Memory::host_page_in_use(std::size_t hp) const {
    // Is any part of this host page still mapped by the guest? The mapping that starts last at or
    // before the page's end is the only one that can reach into it.
    std::uint64_t hp_start = std::uint64_t{hp} * host_page_;
    std::uint64_t hp_end = hp_start + host_page_;
    auto it = vmas_.upper_bound(static_cast<gaddr>(std::min<std::uint64_t>(hp_end - 1, 0xffffffffu)));
    if (it == vmas_.begin()) return false;
    --it;
    return end_of(it->second) > hp_start;
}

namespace {

// Where a thread goes on when an access of the runtime's own finds a page gone.
struct Recovery {
    jmp_buf back;
    const void* volatile at = nullptr;
};

// The thread's, while it is in one. Not a thread_local: in an app the first use of those allocates memory, which a signal's
// handler may not do.
pthread_key_t recovery() {
    static const pthread_key_t key = [] {
        pthread_key_t k;
        pthread_key_create(&k, nullptr);
        return k;
    }();
    return key;
}

struct sigaction g_bus_before;

void on_bus_error(int sig, siginfo_t* info, void* context) {
    auto* const here = static_cast<Recovery*>(pthread_getspecific(recovery()));
    // Positive: the kernel's own, of the instruction. Anybody can send one.
    if (here && info->si_code > 0) {
        here->at = info->si_addr;
        // The signal is blocked while its handler runs, and the handler does not return.
        pthread_sigmask(SIG_SETMASK, &static_cast<ucontext_t*>(context)->uc_sigmask, nullptr);
        _longjmp(here->back, 1);
    }
    // The JIT's: it knows the translated code, and hands on what comes from anywhere else.
    if (g_bus_before.sa_flags & SA_SIGINFO) return g_bus_before.sa_sigaction(sig, info, context);
    // Without one, as if this had never been here: the instruction runs again.
    sigaction(sig, &g_bus_before, nullptr);
}

// Copies whole guest pages, and leaves out those that are gone.
void copy_pages(std::uint8_t* to, const std::uint8_t* from, std::size_t length) {
    for (std::size_t i = 0; i < length; i += kPageSize) bus_error([=] { std::memcpy(to + i, from + i, kPageSize); });
}

}  // namespace

const void* bus_error(void (*access)(void*), void* data) {
    Recovery here;
    pthread_setspecific(recovery(), &here);
    if (!_setjmp(here.back)) access(data);
    pthread_setspecific(recovery(), nullptr);
    return here.at;
}

void take_bus_errors() {
    static const bool taken = [] {
        recovery();
        struct sigaction sa {};
        sa.sa_sigaction = on_bus_error;
        sa.sa_flags = SA_SIGINFO | SA_ONSTACK;
        return sigaction(SIGBUS, &sa, &g_bus_before) == 0;
    }();
    (void)taken;
}

bool Memory::detach(std::size_t hp) {
    // The contents, in a page of memory made elsewhere, then moved over the file's in one step: another thread that reads
    // it finds either. It may write as well, so the page stays as open as it is, and the file's is mapped a second time (from
    // no bytes of a shared mapping the host makes another one) to find what came after the copy was made.
    std::uint8_t* at = base_ + hp * host_page_;
    void* made = mmap(nullptr, host_page_, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    void* file = mremap(at, 0, host_page_, MREMAP_MAYMOVE);
    if (made != MAP_FAILED && file != MAP_FAILED) {
        // Closed when every guest page in it is PROT_NONE.
        mprotect(file, host_page_, PROT_READ);
        copy_pages(static_cast<std::uint8_t*>(made), static_cast<std::uint8_t*>(file), host_page_);
        const std::vector<std::uint8_t> before(static_cast<std::uint8_t*>(made), static_cast<std::uint8_t*>(made) + host_page_);
        const bool closed = committed_[hp] == kHostClosed;
        if (closed) mprotect(made, host_page_, PROT_NONE);
        if (mremap(made, host_page_, host_page_, MREMAP_MAYMOVE | MREMAP_FIXED, at) == at) {
            from_file_[hp] = kNoFile;
            made = MAP_FAILED;
            // No thread reaches the file's page from here on. What was written to it meanwhile follows, where nothing newer is.
            for (std::size_t page = 0; !closed && page < host_page_; page += kPageSize) {
                bus_error([=, &before] {
                    for (std::size_t i = page; i < page + kPageSize; ++i) {
                        const std::uint8_t late = static_cast<const volatile std::uint8_t*>(file)[i];
                        if (late != before[i] && at[i] == before[i]) at[i] = late;
                    }
                });
            }
        }
    }
    if (made != MAP_FAILED) munmap(made, host_page_);
    if (file != MAP_FAILED) munmap(file, host_page_);
    return from_file_[hp] == kNoFile;
}

void Memory::drop_lost(std::size_t hp) {
    if (!(from_file_[hp] & kPrivateFile)) return;
    std::uint8_t* const at = base_ + hp * host_page_;
    bool lost = false;
    for (std::size_t i = 0; i < host_page_; i += kPageSize) lost |= bus_error([=] { (void)*static_cast<volatile std::uint8_t*>(at + i); }) != nullptr;
    if (!lost) return;
    // Zeros in the place of what is gone.
    std::vector<std::uint8_t> kept(host_page_);
    copy_pages(kept.data(), at, host_page_);
    renew(hp, hp + 1, PROT_READ | PROT_WRITE);
    std::memcpy(at, kept.data(), host_page_);
}

void Memory::renew(std::size_t first, std::size_t last, int prot) {
    mmap(base_ + first * host_page_, (last - first) * host_page_, prot, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE | MAP_FIXED, -1, 0);
    std::fill(from_file_ + first, from_file_ + last, std::uint8_t{kNoFile});
}

void Memory::release(gaddr start, gaddr end) {
    // The guest pages must read as zero if mapped again. Host pages no mapping uses any more are
    // given back in contiguous runs, two system calls a run rather than a host page (a 4 MB
    // munmap was 2048 of them); parts of host pages still shared with another mapping are cleared
    // by hand.
    std::size_t first = start / host_page_;
    std::size_t last = (std::uint64_t{end} + host_page_ - 1) / host_page_;
    std::size_t run = first;
    bool in_run = false;
    auto give_back = [&](std::size_t to) {
        if (!in_run) return;
        // With a file's pages among them, all of the run is replaced.
        if (std::any_of(from_file_ + run, from_file_ + to, [](std::uint8_t f) { return f != kNoFile; })) renew(run, to, PROT_NONE);
        else madvise(base_ + run * host_page_, (to - run) * host_page_, MADV_DONTNEED);
        set_host(run, to, PROT_NONE, kHostReleased);
        in_run = false;
    };
    for (std::size_t hp = first; hp < last; ++hp) {
        if (committed_[hp] == kHostReleased) {
            give_back(hp);
            continue;
        }
        if (!host_page_in_use(hp)) {
            if (!in_run) run = hp;
            in_run = true;
            continue;
        }
        give_back(hp);
        // What stays of a file's own host page is memory from here on: clearing the rest of it would clear the file.
        if (from_file_[hp] & kSharedFile && !detach(hp)) continue;
        // Shared: clear only the guest pages of this host page that were released, opening it
        // first when the guest pages left in it are all PROT_NONE (closed).
        if (committed_[hp] == kHostClosed) set_host(hp, hp + 1, PROT_READ | PROT_WRITE, kHostOpen);
        drop_lost(hp);
        std::uint64_t hp_start = std::uint64_t{hp} * host_page_;
        std::uint64_t a = std::max<std::uint64_t>(hp_start, start);
        std::uint64_t b = std::min<std::uint64_t>(hp_start + host_page_, end);
        if (a < b) std::memset(base_ + a, 0, b - a);
    }
    give_back(last);
}

void Memory::sync_host_access(gaddr start, gaddr end) {
    if (!host_guards || std::uint64_t{end} <= start) return;
    // A host page is open when any of its guest pages is accessible (a non-null page table
    // entry), closed when none is. Changes go out as runs, one mprotect each.
    const std::size_t per = host_page_ / kPageSize;
    std::size_t first = start / host_page_;
    std::size_t last = (std::uint64_t{end} + host_page_ - 1) / host_page_;
    std::size_t run = first;
    std::uint8_t run_state = kHostReleased;  // no run
    auto flush = [&](std::size_t to) {
        if (run_state == kHostOpen) set_host(run, to, PROT_READ | PROT_WRITE, kHostOpen);
        if (run_state == kHostClosed) set_host(run, to, PROT_NONE, kHostClosed);
        run_state = kHostReleased;
    };
    for (std::size_t hp = first; hp < last; ++hp) {
        std::uint8_t want = kHostReleased;  // released pages stay as they are
        if (committed_[hp] != kHostReleased) {
            want = kHostClosed;
            for (std::size_t i = 0; i < per; ++i) {
                std::size_t gp = hp * per + i;
                if (gp < kPageCount && (*page_table_)[gp]) {
                    want = kHostOpen;
                    break;
                }
            }
            if (want == committed_[hp]) want = kHostReleased;  // already right
        }
        if (want != run_state) {
            flush(hp);
            run = hp;
            run_state = want;
        }
    }
    flush(last);
}

void Memory::set_access(gaddr start, gaddr end, bool accessible) {
    // Absolute-offset page table: the entry is the host base for every accessible page.
    std::uint8_t* const want = accessible ? base_ : nullptr;
    for (std::uint64_t page = start >> kPageShift; page < (std::uint64_t{end} + kPageSize - 1) >> kPageShift; ++page) {
        // Only what changes is written: room reserved without access would fill its part of the table with the zeros
        // that are there already.
        std::uint8_t*& entry = (*page_table_)[page];
        if (entry != want) entry = want;
    }
}

void Memory::insert(gaddr start, Vma vma) {
    vmas_[start] = std::move(vma);
}

void Memory::erase(gaddr start, gaddr end) {
    // Remove [start, end) from the mapping list, keeping the parts of mappings outside it.
    auto it = vmas_.lower_bound(start);
    if (it != vmas_.begin()) {
        auto prev = std::prev(it);
        if (prev->second.end > start) it = prev;
    }
    std::vector<std::pair<gaddr, Vma>> keep;
    while (it != vmas_.end() && it->first < end) {
        gaddr vstart = it->first;
        Vma v = it->second;
        it = vmas_.erase(it);
        // Left remainder.
        if (vstart < start) {
            Vma left = v;
            left.end = start;
            // What is left of the padding, when only the end of that went.
            left.padding = v.end - start < v.padding ? v.padding - (v.end - start) : 0;
            keep.emplace_back(vstart, left);
        }
        // Right remainder, with its file offset moved along.
        if (v.end > end) {
            Vma right = v;
            right.offset = v.offset + (end - vstart);
            right.padding = std::min<std::uint32_t>(v.padding, v.end - end);
            keep.emplace_back(end, right);
        }
    }
    for (auto& [s, v] : keep) vmas_[s] = v;
}

std::int64_t Memory::map(gaddr hint, std::uint32_t length, int prot, bool fixed, const std::string& name, std::uint64_t offset) {
    std::lock_guard<std::recursive_mutex> g(lock_);
    std::uint64_t len = page_up(length);
    if (len == 0 || len > 0xffffffffull) return -EINVAL;
    std::int64_t start;
    if (fixed) {
        // MAP_FIXED: the range must be page aligned and is replaced, contents and all.
        if (hint & (kPageSize - 1)) return -EINVAL;
        // Past the last page a 32-bit program may map, as a phone's kernel says (its 32-bit tasks end at 0xfffff000, as
        // unmap and mremap here do). One that ended at 4 GB itself had its end wrap to 0: the old pages under it were
        // neither cleared nor taken away.
        if (std::uint64_t{hint} + len > 0xfffff000ull) return -ENOMEM;
        start = hint;
        // From the bytes before a shared file's first page, which go with it.
        const gaddr from = with_head(hint);
        erase(from, static_cast<gaddr>(hint + len));
        set_access(from, static_cast<gaddr>(hint + len), false);
        release(from, static_cast<gaddr>(hint + len));
    } else {
        start = find_free(static_cast<gaddr>(page_down(hint)), static_cast<std::uint32_t>(len));
        if (start < 0) return start;
    }
    gaddr s = static_cast<gaddr>(start);
    gaddr e = static_cast<gaddr>(s + len);
    insert(s, Vma{e, prot, name, offset});
    commit(s, e);
    set_access(s, e, prot != 0);
    sync_host_access(s, e);
    // Code may have lived here before.
    if (on_code_change) on_code_change(s, static_cast<std::uint32_t>(len));
    return s;
}

std::uint64_t Memory::with_padding(std::uint64_t end) const {
    // The mapping the end falls in, if any.
    if (end >= kMmapTop) return end;
    auto it = vmas_.upper_bound(static_cast<gaddr>(end));
    if (it == vmas_.begin()) return end;
    const Vma& v = std::prev(it)->second;
    return v.padding && end < v.end && v.end - end <= v.padding ? v.end : end;
}

gaddr Memory::with_head(gaddr start) const {
    auto it = vmas_.lower_bound(start);
    if (it == vmas_.begin()) return start;
    const auto& [from, v] = *std::prev(it);
    // A mapping that ends right there and is all padding: the bytes of a shared file's first host page before its pages.
    return v.end == start && v.padding && v.padding == v.end - from ? from : start;
}

std::int64_t Memory::map_at(gaddr hint, std::uint64_t lead, std::uint32_t length, int prot, const std::string& name) {
    // No other thread may be given the range between the two.
    std::lock_guard<std::recursive_mutex> g(lock_);
    const std::int64_t at = find_free_at(static_cast<gaddr>(page_down(hint)), page_up(length), lead);
    return at < 0 ? at : map(static_cast<gaddr>(at), length, prot, true, name);
}

namespace {

// Whether this process can cut the file short.
bool can_cut(int fd) {
    // Only a file on a disk or in memory has an end, and one in memory can be sealed against it, as Android does with the
    // memory that apps share.
    struct stat st {};
    if (fstat(fd, &st) == 0 && !S_ISREG(st.st_mode)) return false;
    if (const int seals = fcntl(fd, F_GET_SEALS); seals >= 0 && (seals & F_SEAL_SHRINK)) return false;
    // Opened for writing, it needs nothing more for that.
    if ((fcntl(fd, F_GETFL) & O_ACCMODE) != O_RDONLY) return true;
    char path[32];
    std::snprintf(path, sizeof path, "/proc/self/fd/%d", fd);
    // The file itself, whatever its name is by now. Without an answer it counts as one that can be cut.
    return access(path, W_OK) == 0 || (errno != EACCES && errno != EPERM && errno != EROFS);
}

}  // namespace

void Memory::mark_file(std::size_t first, std::size_t last, std::uint8_t kind, int fd) {
    if (fd < 0 || can_cut(fd)) {
        kind |= kCanVanish;
        some_can_vanish_ = true;
    }
    std::fill(from_file_ + first, from_file_ + last, kind);
}

bool Memory::put_file(std::size_t first, std::size_t last, std::uint64_t offset, int fd) {
    // Writable whatever the file was opened for: what is written to a private mapping stays in it.
    const int access = PROT_READ | PROT_WRITE, flags = MAP_PRIVATE | MAP_NORESERVE;
    // One page somewhere else first: the host takes away what is in a place before it finds that a file cannot be mapped,
    // and until something is there again it could give the place to another of its threads.
    void* const trial = mmap(nullptr, host_page_, access, flags, fd, static_cast<off_t>(offset));
    if (trial == MAP_FAILED) return false;
    munmap(trial, host_page_);
    if (mmap(base_ + first * host_page_, (last - first) * host_page_, access, flags | MAP_FIXED, fd, static_cast<off_t>(offset)) == MAP_FAILED) {
        renew(first, last, access);
        return false;
    }
    mark_file(first, last, kPrivateFile, fd);
    return true;
}

std::int64_t Memory::map_private(gaddr hint, std::uint32_t length, int prot, bool fixed, const std::string& name, std::uint64_t offset, int fd) {
    const int opened = fcntl(fd, F_GETFL);
    if (opened < 0) return -errno;
    // Before anything in the range goes.
    if ((opened & O_ACCMODE) == O_WRONLY) return -EACCES;
    std::lock_guard<std::recursive_mutex> g(lock_);
    const std::uint64_t asked = page_up(length), lead = offset % host_page_;
    std::int64_t at = hint;
    if (!fixed) at = asked ? find_free_at(static_cast<gaddr>(page_down(hint)), asked, lead) : -EINVAL;
    // The range as for memory, readable until the contents are in it: without any access its host pages would be closed
    // (host_guards).
    if (fixed || at >= 0) at = map(static_cast<gaddr>(at), length, prot ? prot : kProtRead, true, name, offset);
    if (at < 0) return at;
    const auto start = static_cast<std::uint64_t>(at), end = start + asked;
    // The host pages that are the file's own, [first, last); none to begin with, so that everything is after them.
    std::uint64_t first = start, last = start;
    if (start % host_page_ == lead) {
        first = std::min(end, (start + host_page_ - 1) / host_page_ * host_page_);
        last = std::max(first, end / host_page_ * host_page_);
        // Not past the page with the file's last byte, where the host raises a signal. With pages of one size the guest gets
        // that signal, as on a phone (Thread::raise_data_abort); with larger ones such a page may hold other memory of the
        // guest's as well, which has to stay. Shared memory has no size to ask for here, and is mapped whole or not at all.
        struct stat st {};
        if (host_page_ > kPageSize && fstat(fd, &st) == 0 && S_ISREG(st.st_mode)) {
            const auto size = static_cast<std::uint64_t>(st.st_size);
            const std::uint64_t ends = page_up(start + (size > offset ? size - offset : 0));
            last = std::clamp(ends / host_page_ * host_page_, first, last);
        }
        if (first < last && !put_file(first / host_page_, last / host_page_, offset + (first - start), fd)) last = first;
    }
    // The contents of the rest, before and after.
    int error = read_file(fd, base_ + start, first - start, offset);
    if (error == 0) error = read_file(fd, base_ + last, end - last, offset + (last - start));
    if (error < 0) {
        unmap(static_cast<gaddr>(at), length);
        return error;
    }
    if (prot == 0) protect(static_cast<gaddr>(at), length, 0);
    return at;
}

std::int64_t Memory::map_shared(gaddr hint, std::uint32_t length, int prot, bool fixed, const std::string& name, std::uint64_t offset, int fd) {
    // A shared mapping starts as far into its first host page as its place is into one of the file's: the host maps whole
    // pages of the file from the one that holds that place, and the guest's part of them is the file itself.
    const std::uint64_t lead = offset % host_page_;
    const std::uint64_t asked = page_up(length), whole = (lead + asked + host_page_ - 1) / host_page_ * host_page_;
    if (asked == 0 || whole > 0xffffffffull) return -EINVAL;
    if (fixed && hint % host_page_ != lead) return -ENOTSUP;
    // No other thread may map anything between what is looked at here and the pages put in their place.
    std::lock_guard<std::recursive_mutex> g(lock_);
    // The first and the last host page reach past a fixed range. What the guest has there is not the file's to take, nor
    // the end of what can be mapped (map).
    if (fixed && (hint - lead + whole > 0xfffff000ull || any_mapped(static_cast<gaddr>(hint + asked), static_cast<std::uint32_t>(whole - lead - asked)) ||
                  any_mapped(static_cast<gaddr>(hint - lead), static_cast<std::uint32_t>(lead)))) {
        return -ENOTSUP;
    }
    // Mapped somewhere else first: a file that cannot be must leave the guest's range as it was.
    // From the start of the host page that holds the place.
    offset -= lead;
    // A file not open for writing is mapped for reading, which shows what others write to it.
    const bool writes = (fcntl(fd, F_GETFL) & O_ACCMODE) == O_RDWR;
    if ((prot & kProtWrite) && !writes) return -EACCES;
    int access = writes ? PROT_READ | PROT_WRITE : PROT_READ;
    void* pages = mmap(nullptr, whole, access, MAP_SHARED, fd, static_cast<off_t>(offset));
    // Open for writing, and yet not to be written: shared memory its maker has closed for writing (ASharedMemory_setProt,
    // a memfd's seals).
    if (pages == MAP_FAILED && writes && (errno == EPERM || errno == EACCES)) {
        if (prot & kProtWrite) return -errno;
        access = PROT_READ;
        pages = mmap(nullptr, whole, access, MAP_SHARED, fd, static_cast<off_t>(offset));
    }
    if (pages == MAP_FAILED) return -ENOTSUP;
    return place_file(pages, fd, access, hint, asked, whole, prot, fixed, name, offset, lead);
}

std::int64_t Memory::place_file(void* pages, int fd, int access, gaddr hint, std::uint64_t asked, std::uint64_t whole, int prot, bool fixed,
                                const std::string& name, std::uint64_t offset, std::uint64_t lead) {
    std::lock_guard<std::recursive_mutex> g(lock_);
    // The host pages start `lead` bytes before the guest's address.
    std::int64_t at = fixed ? static_cast<std::int64_t>(hint - lead) : hint;
    if (!fixed) at = find_free_at(static_cast<gaddr>(page_down(hint)), whole, 0);
    // The range as for memory, and then the file's pages in its place, moved there in one step.
    if (at >= 0) at = map(static_cast<gaddr>(at), static_cast<std::uint32_t>(whole), prot, true, name, offset);
    if (at < 0) {
        munmap(pages, whole);
        return at;
    }
    const bool closed = prot == 0 && host_guards;
    void* const place = base_ + at;
    void* there;
    if (fd >= 0 && host_page_ > kPageSize) {
        // The 16 KB pages of an x86_64 emulator are four of 4 KB, and where the file ends inside one the host keeps the rest
        // as a mapping of its own, which does not move along: the move fails, and until something is there again the host
        // could give the place to another of its threads. A mapping of its own takes the place in one step too.
        there = mmap(place, whole, closed ? PROT_NONE : access, MAP_FIXED | MAP_SHARED, fd, static_cast<off_t>(offset));
        const int error = errno;
        munmap(pages, whole);
        errno = error;
    } else {
        if (closed) mprotect(pages, whole, PROT_NONE);
        there = mremap(pages, whole, whole, MREMAP_MAYMOVE | MREMAP_FIXED, place);
        const int error = errno;
        if (there == MAP_FAILED) munmap(pages, whole);
        errno = error;
    }
    if (there == MAP_FAILED) {
        const int error = errno;
        // The host took the memory away before it failed: fresh memory in its place, or the next mapping the host makes
        // for anyone would land in the middle of the guest's 4 GB.
        renew(static_cast<std::size_t>(at) / host_page_, (static_cast<std::size_t>(at) + whole) / host_page_, PROT_READ | PROT_WRITE);
        unmap(static_cast<gaddr>(at), static_cast<std::uint32_t>(whole));
        return -error;
    }
    mark_file(static_cast<std::uint64_t>(at) / host_page_, (static_cast<std::uint64_t>(at) + whole) / host_page_, kSharedFile, fd);
    Vma& v = vmas_[static_cast<gaddr>(at)];
    v.file = true;
    v.padding = static_cast<std::uint32_t>(whole - asked);
    if (lead) {
        const gaddr start = static_cast<gaddr>(static_cast<std::uint64_t>(at) + lead);
        // The guest's part, after the bytes of the first host page before it.
        Vma part = v;
        part.offset = offset + lead;
        part.padding = static_cast<std::uint32_t>(whole - lead - asked);
        insert(start, part);
        // Those bytes stay a mapping of their own that is all padding: nothing else is put there (find_free), the guest is
        // not shown it (maps_text, any_mapped) and cannot reach it, and it goes when the guest's first page does (unmap).
        Vma& head = vmas_[static_cast<gaddr>(at)];
        head.end = start;
        head.prot = 0;
        head.padding = static_cast<std::uint32_t>(lead);
        set_access(static_cast<gaddr>(at), start, false);
        sync_host_access(static_cast<gaddr>(at), start);
        return start;
    }
    return at;
}

std::int64_t Memory::lend(void* at, std::uint64_t size, const std::string& name) {
    const auto address = reinterpret_cast<std::uintptr_t>(at);
    // Whole host pages, which are there or not as a whole: no other guest page then shares a host page of the 4 GB with
    // these, and the address keeps its place in the page, as alignments need.
    const std::uintptr_t from = address / host_page_ * host_page_;
    const std::uint64_t whole = (address - from + std::max<std::uint64_t>(size, 1) + host_page_ - 1) / host_page_ * host_page_;
    if (whole >= kMmapTop) return -ENOMEM;
    std::lock_guard<std::recursive_mutex> g(lock_);
    const std::int64_t start = find_free_at(0, whole, 0);
    if (start < 0) return start;
    Vma vma{static_cast<gaddr>(static_cast<std::uint64_t>(start) + whole), kProtRead | kProtWrite, name};
    vma.lent = true;
    insert(static_cast<gaddr>(start), vma);
    // One value for all: the page table is in its absolute offset form.
    auto* const entry = reinterpret_cast<std::uint8_t*>(from - static_cast<std::uintptr_t>(start));
    const std::uint64_t first = static_cast<std::uint64_t>(start) >> kPageShift;
    std::fill_n(page_table_->begin() + static_cast<std::ptrdiff_t>(first), whole >> kPageShift, entry);
    return start + static_cast<std::int64_t>(address - from);
}

gaddr Memory::guest(const void* host) const {
    const auto* p = static_cast<const std::uint8_t*>(host);
    if (p >= base_ && p < base_ + (std::uint64_t{1} << 32)) return static_cast<gaddr>(p - base_);
    std::lock_guard<std::recursive_mutex> g(lock_);
    for (const auto& [start, v] : vmas_) {
        if (!v.lent) continue;
        const std::uint8_t* const from = this->host(start);
        if (p >= from && p < from + (v.end - start)) return start + static_cast<gaddr>(p - from);
    }
    return 0;
}

int Memory::sync(gaddr addr, std::uint32_t length, int flags) const {
    std::lock_guard<std::recursive_mutex> g(lock_);
    if (addr & (kPageSize - 1)) return -EINVAL;
    const std::uint64_t end = std::uint64_t{addr} + page_up(length);
    if (!mapped(addr, static_cast<std::uint32_t>(end - addr))) return -ENOMEM;
    for (std::uint64_t p = addr; p < end;) {
        const Vma& v = std::prev(vmas_.upper_bound(static_cast<gaddr>(p)))->second;
        const std::uint64_t to = std::min(end, end_of(v));
        // From the start of the host page; a file mapping begins at one, so this stays inside it.
        const std::uint64_t from = p / host_page_ * host_page_;
        if (v.file && msync(base_ + from, to - from, flags) < 0) return -errno;
        p = to;
    }
    return 0;
}

int Memory::unmap(gaddr addr, std::uint32_t length) {
    std::lock_guard<std::recursive_mutex> g(lock_);
    if (addr & (kPageSize - 1)) return -EINVAL;
    std::uint64_t len = page_up(length);
    if (len == 0) return -EINVAL;
    gaddr end = static_cast<gaddr>(std::min<std::uint64_t>(std::uint64_t{addr} + len, 0xfffff000ull));
    if (end <= addr) return 0;
    end = static_cast<gaddr>(with_padding(end));
    addr = with_head(addr);
    erase(addr, end);
    set_access(addr, end, false);
    release(addr, end);
    // A host page shared with what is left may now hold only PROT_NONE pages.
    sync_host_access(addr, end);
    if (on_code_change) on_code_change(addr, end - addr);
    return 0;
}

int Memory::protect(gaddr addr, std::uint32_t length, int prot) {
    std::lock_guard<std::recursive_mutex> g(lock_);
    if (addr & (kPageSize - 1)) return -EINVAL;
    // No pages: nothing changes (as on Linux). The splitting below would otherwise cut the
    // mapping at addr and put an empty one there, losing the rest of it from the list.
    if (length == 0) return 0;
    std::uint64_t end64 = std::uint64_t{addr} + page_up(length);
    if (end64 > (std::uint64_t{1} << 32)) return -ENOMEM;
    end64 = with_padding(end64);
    gaddr end = static_cast<gaddr>(end64);
    // Every page in the range must be mapped, as for the real mprotect.
    for (std::uint64_t p = addr; p < end64; p += kPageSize) {
        auto it = vmas_.upper_bound(static_cast<gaddr>(p));
        if (it == vmas_.begin() || end_of(std::prev(it)->second) <= p) return -ENOMEM;
    }
    // Split the mappings at the range edges and set the new protection inside.
    std::vector<std::pair<gaddr, Vma>> pieces;
    auto it = vmas_.upper_bound(addr);
    --it;
    while (it != vmas_.end() && it->first < end) {
        // The host's own memory keeps the protection it has.
        if (it->second.lent) return -EACCES;
        pieces.emplace_back(it->first, it->second);
        ++it;
    }
    erase(addr, end);
    for (auto& [s, v] : pieces) {
        gaddr a = std::max(s, addr);
        gaddr b = std::min(v.end, end);
        Vma inner = v;
        inner.end = b;
        inner.prot = prot;
        inner.offset = v.offset + (a - s);
        // The padding only where the mapping's own end is kept.
        if (b != v.end) inner.padding = 0;
        insert(a, inner);
    }
    set_access(addr, end, prot != 0);
    sync_host_access(addr, end);
    if ((prot & kProtExec) && on_code_change) on_code_change(addr, end - addr);
    return 0;
}

std::int64_t Memory::remap(gaddr old_addr, std::uint32_t old_len, std::uint32_t new_len, bool may_move) {
    std::lock_guard<std::recursive_mutex> g(lock_);
    std::uint64_t olen = page_up(old_len), nlen = page_up(new_len);
    if (old_addr & (kPageSize - 1) || nlen == 0 || nlen > 0xfffff000ull) return -EINVAL;
    // The old range must lie inside one mapping, as Linux requires; it may be only part of it.
    auto it = vmas_.upper_bound(old_addr);
    if (it == vmas_.begin()) return -EFAULT;
    --it;
    const gaddr vstart = it->first;
    const Vma v = it->second;
    const std::uint64_t old_end = std::uint64_t{old_addr} + olen;
    if (old_end > end_of(v) || v.lent) return -EFAULT;
    // Shrinking: drop the tail.
    if (nlen <= olen) {
        if (nlen < olen) unmap(static_cast<gaddr>(old_addr + nlen), static_cast<std::uint32_t>(olen - nlen));
        return old_addr;
    }
    // Pages shared with a file: mapped again at the new length, as the pages that come in are the file's too. What the old ones
    // hold is in the file, and so needs no copying.
    if (v.file) {
        if (!may_move) return -ENOMEM;
        // Its pages start as far into a host page as their place into one of the file's (map_shared): the new ones too, from
        // the start of that host page.
        const std::uint64_t lead = old_addr % host_page_;
        const std::uint64_t whole = (lead + nlen + host_page_ - 1) / host_page_ * host_page_;
        // From no bytes of a shared mapping the host makes a second one of the same file at the same place.
        void* pages = mremap(base_ + old_addr - lead, 0, whole, MREMAP_MAYMOVE);
        if (pages == MAP_FAILED) return -errno;
        const std::int64_t at = place_file(pages, -1, 0, 0, nlen, whole, v.prot, false, v.name, v.offset + (old_addr - vstart) - lead, lead);
        if (at >= 0) unmap(old_addr, static_cast<std::uint32_t>(olen));
        return at;
    }
    // Growing in place: only when the range ends where its mapping ends and the pages after it
    // are free. (Growing the start of a larger mapping in place would take over pages that are
    // still the mapping's own and drop them from the list while they stay in use.)
    const std::uint64_t new_end = std::uint64_t{old_addr} + nlen;
    if (old_end == end_of(v)) {
        auto next = std::next(it);
        bool room = new_end <= kMmapTop && (next == vmas_.end() || next->first >= new_end);
        if (room) {
            it->second.end = static_cast<gaddr>(new_end);
            commit(static_cast<gaddr>(old_end), static_cast<gaddr>(new_end));
            set_access(static_cast<gaddr>(old_end), static_cast<gaddr>(new_end), v.prot != 0);
            sync_host_access(static_cast<gaddr>(old_end), static_cast<gaddr>(new_end));
            return old_addr;
        }
    }
    if (!may_move) return -ENOMEM;
    // Moving: a new mapping with the same protection and name, the pages copied over, the old
    // range unmapped (the rest of a larger mapping stays where it is).
    std::int64_t dst = find_free(0, static_cast<std::uint32_t>(nlen));
    if (dst < 0) return dst;
    gaddr d = static_cast<gaddr>(dst);
    insert(d, Vma{static_cast<gaddr>(d + nlen), v.prot, v.name, v.offset + (old_addr - vstart)});
    commit(d, static_cast<gaddr>(d + nlen));
    // A PROT_NONE source may be closed on the host: open it for the copy (it is unmapped next).
    commit(old_addr, static_cast<gaddr>(old_end));
    copy_pages(base_ + d, base_ + old_addr, olen);
    set_access(d, static_cast<gaddr>(d + nlen), v.prot != 0);
    sync_host_access(d, static_cast<gaddr>(d + nlen));
    unmap(old_addr, static_cast<std::uint32_t>(olen));
    return d;
}

bool Memory::mapped(gaddr addr, std::uint32_t length) const {
    std::lock_guard<std::recursive_mutex> g(lock_);
    std::uint64_t p = page_down(addr);
    const std::uint64_t end = std::uint64_t{addr} + length;
    if (end > (std::uint64_t{1} << 32)) return false;
    // Walk the mappings that cover the range one after another; a gap ends the walk.
    while (p < end) {
        auto it = vmas_.upper_bound(static_cast<gaddr>(p));
        if (it == vmas_.begin()) return false;
        --it;
        if (end_of(it->second) <= p) return false;
        p = end_of(it->second);
    }
    return true;
}

int Memory::discard(gaddr addr, std::uint32_t length) {
    std::lock_guard<std::recursive_mutex> g(lock_);
    if (addr & (kPageSize - 1)) return -EINVAL;
    const std::uint64_t end = std::uint64_t{addr} + page_up(length);
    if (end > (std::uint64_t{1} << 32)) return -EINVAL;
    if (!mapped(addr, static_cast<std::uint32_t>(end - addr))) return -ENOMEM;
    // Mapping by mapping: anonymous memory reads as zero afterwards; a private file mapping keeps
    // what it holds, the file's contents unless the guest wrote to its copy (Linux would read the
    // file again, which zeroing here would not do either).
    for (std::uint64_t p = addr; p < end;) {
        auto it = std::prev(vmas_.upper_bound(static_cast<gaddr>(p)));
        const std::uint64_t to = std::min(end, end_of(it->second));
        const std::string& name = it->second.name;
        // Not the host's own memory, whose contents are not the guest's alone.
        if (!it->second.lent && (name.empty() || name[0] == '[')) {
            // Whole host pages go back to the system (they read as zero from then on); the guest
            // pages of a host page shared with other memory are cleared by hand.
            std::uint64_t first = (p + host_page_ - 1) / host_page_ * host_page_;
            std::uint64_t last = to / host_page_ * host_page_;
            if (first < last) {
                // A page that held a part of a file before gives that up first, or it would read as the file again.
                for (std::size_t hp = first / host_page_; hp < last / host_page_; ++hp) {
                    if (from_file_[hp] != kNoFile) renew(hp, hp + 1, committed_[hp] == kHostOpen ? PROT_READ | PROT_WRITE : PROT_NONE);
                }
                madvise(base_ + first, last - first, MADV_DONTNEED);
            } else {
                first = last = to;
            }
            for (auto [a, b] : {std::pair<std::uint64_t, std::uint64_t>{p, first}, {last, to}}) {
                if (a >= b) continue;
                std::size_t hp = a / host_page_;
                if (committed_[hp] == kHostClosed) set_host(hp, hp + 1, PROT_READ | PROT_WRITE, kHostOpen);
                drop_lost(hp);
                std::memset(base_ + a, 0, b - a);
            }
        }
        p = to;
    }
    // Pages opened for clearing close again when all their guest pages are PROT_NONE.
    sync_host_access(addr, static_cast<gaddr>(end));
    return 0;
}

bool Memory::any_mapped(gaddr addr, std::uint32_t length) const {
    std::lock_guard<std::recursive_mutex> g(lock_);
    if (length == 0) return false;
    const std::uint64_t end = page_up(std::uint64_t{addr} + length);
    // From the last mapping that starts before the end of the range, down to the first that does not reach into it.
    for (auto it = vmas_.lower_bound(static_cast<gaddr>(std::min<std::uint64_t>(end, UINT32_MAX))); it != vmas_.begin();) {
        const Vma& v = (--it)->second;
        if (end_of(v) <= page_down(addr)) return false;
        // Its padding is nothing the guest knows of, and a mapping that is all padding is not there for it at all.
        if (end_of(v) - v.padding > page_down(addr) && end_of(v) - v.padding > it->first) return true;
    }
    return false;
}

bool Memory::readable(gaddr addr, std::uint32_t length) const {
    if (length == 0) return true;
    std::uint64_t end = std::uint64_t{addr} + length;
    if (end > (std::uint64_t{1} << 32)) return false;
    for (std::uint64_t p = addr >> kPageShift; p < (end + kPageSize - 1) >> kPageShift; ++p) {
        if (!(*page_table_)[p]) return false;
    }
    return true;
}

bool Memory::constant_code(gaddr addr, std::uint32_t length) const {
    std::lock_guard<std::recursive_mutex> g(lock_);
    auto it = vmas_.upper_bound(addr);
    if (it == vmas_.begin()) return false;
    --it;
    const Vma& v = it->second;
    // Inside one mapping, readable and executable but not writable, and backed by a file (the
    // labels of anonymous mappings start with '[').
    return std::uint64_t{addr} + length <= v.end && (v.prot & kProtRead) && (v.prot & kProtExec) && !(v.prot & kProtWrite) &&
           !v.name.empty() && v.name[0] != '[';
}

std::string Memory::code_location(gaddr addr) const {
    std::lock_guard<std::recursive_mutex> g(lock_);
    // The mapping that starts at or below addr, if addr lies inside it.
    auto it = vmas_.upper_bound(addr);
    if (it == vmas_.begin()) return {};
    --it;
    const Vma& v = it->second;
    if (addr >= v.end || !(v.prot & kProtExec)) return {};
    // File name without the folder, and the offset in the file (which for the first segment of
    // a library is also the address readelf and objdump use).
    std::string file = v.name.empty() ? "anon" : v.name.substr(v.name.rfind('/') + 1);
    char off[24];
    std::snprintf(off, sizeof off, "+%#llx", static_cast<unsigned long long>(addr - it->first + v.offset));
    return file + off;
}

std::string Memory::maps_text() const {
    std::lock_guard<std::recursive_mutex> g(lock_);
    // Same columns as Linux: range, permissions, offset, device, inode, name.
    std::string out;
    char line[512];
    for (auto& [start, v] : vmas_) {
        // All padding: the bytes of a host page before a shared file's pages (place_file), which the guest did not map.
        if (v.padding && v.padding == v.end - start) continue;
        std::snprintf(line, sizeof line, "%08x-%08x %c%c%c%c %08" PRIx64 " 00:00 0          %s\n", start, v.end,
                      (v.prot & kProtRead) ? 'r' : '-', (v.prot & kProtWrite) ? 'w' : '-', (v.prot & kProtExec) ? 'x' : '-',
                      v.file ? 's' : 'p', v.offset, v.name.c_str());
        out += line;
    }
    return out;
}

}  // namespace arm32
