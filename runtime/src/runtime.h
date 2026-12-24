// arm32 runtime: runs a 32-bit ARM Android program inside a 64-bit process.
//
// The guest is a normal ARM32 Linux user-space process as far as its own code can tell: it gets
// a 4 GB address space, the real 32-bit Android dynamic linker and C library, and the ARM EABI
// system call interface. Underneath, Dynarmic translates its instructions to host code, guest
// memory is a 4 GB block of host address space, and every system call is carried out by the
// host kernel after its arguments are converted from the 32-bit to the 64-bit layout.
#pragma once

#include "host.h"

#include <array>
#include <atomic>
#include <chrono>
#include <cstddef>
#include <cstdint>
#include <ctime>
#include <functional>
#include <map>
#include <memory>
#include <mutex>
#include <string>
#include <vector>

namespace arm32 {

// A guest (32-bit) address.
using gaddr = std::uint32_t;

// ARM32 Linux uses 4 KB pages, whatever the host uses (16 KB on some new phones).
constexpr std::uint32_t kPageSize = 4096;
constexpr std::uint32_t kPageShift = 12;
constexpr std::size_t kPageCount = std::size_t{1} << (32 - kPageShift);

// Round down / up to a guest page boundary.
constexpr std::uint64_t page_down(std::uint64_t v) { return v & ~std::uint64_t{kPageSize - 1}; }
constexpr std::uint64_t page_up(std::uint64_t v) { return (v + kPageSize - 1) & ~std::uint64_t{kPageSize - 1}; }

// Protection bits as the guest passes them (same values as PROT_READ/WRITE/EXEC on Linux).
enum : int { kProtRead = 1, kProtWrite = 2, kProtExec = 4 };

// mmap places nothing below this address unless the guest asks for that exact address
// (MAP_FIXED): the graphics bridge takes smaller non-zero pointer arguments for offsets into GL
// buffers, so a guest buffer down there would reach the host as a raw low address.
constexpr gaddr kLowestGuestPointer = 0x08000000;

// Runs `access`, a few loads and stores of guest memory that may be a file's. Null when all went well. When a page of it is
// gone, as the file was cut short since it was mapped, the host address that found it so: the access stopped there.
const void* bus_error(void (*access)(void*), void* data);
template <class F>
const void* bus_error(F access) {
    return bus_error([](void* f) { (*static_cast<F*>(f))(); }, &access);
}
// Takes the host's signal for that, SIGBUS, once: before the JIT, which takes it as well, for the code it translated.
void take_bus_errors();

// One guest mapping, as /proc/self/maps would list it.
struct Vma {
    gaddr end = 0;            // one past the last byte
    int prot = 0;             // kProt* bits
    std::string name;         // file path or [stack]-style label, empty for anonymous memory
    std::uint64_t offset = 0; // file offset of the first byte
    // A mapping shared with the file (map_shared), rather than memory or a private mapping.
    bool file = false;
    // The bytes at the end nobody asked for: a file is shared by whole host pages, which may be larger than the guest's.
    std::uint32_t padding = 0;
    // Memory of the host's own, shown to the guest (Memory::lend).
    bool lent = false;
};

// The guest's 4 GB address space.
class Memory {
public:
    // Reserves the host address range. False if the host has no 4 GB hole left. `host_page` is for tests: larger host pages
    // than the host's own, as some phones have them.
    bool init(std::size_t host_page = 0);

    // Host address of guest address g. Every guest address has one, mapped or not: the page table's, which for a page the
    // guest was lent lies outside the 4 GB, or the place in them.
    std::uint8_t* host(gaddr g) const {
        std::uint8_t* at = (*page_table_)[g >> kPageShift];
        return (at ? at : base_) + g;
    }
    template <class T>
    T* ptr(gaddr g) const { return reinterpret_cast<T*>(host(g)); }
    std::uint8_t* base() const { return base_; }
    // The unit in which host memory is there or not, or can be made accessible.
    std::size_t host_page() const { return host_page_; }

    // mmap semantics. With fixed set the range is replaced; otherwise a free range is chosen,
    // near hint when possible. Returns the guest address, or a negative errno.
    std::int64_t map(gaddr hint, std::uint32_t length, int prot, bool fixed, const std::string& name,
                     std::uint64_t offset = 0);
    // The same in a free range that starts `lead` bytes into a host page.
    std::int64_t map_at(gaddr hint, std::uint64_t lead, std::uint32_t length, int prot, const std::string& name);
    // mmap of a file with MAP_PRIVATE: its contents, and a page the guest writes to becomes its own. They are the file's own
    // pages, which take memory only as they are read and can be given back, where whole host pages lie in the range and
    // the address is as far into one as the place is into the file; a free range is chosen so. The rest is copied.
    std::int64_t map_private(gaddr hint, std::uint32_t length, int prot, bool fixed, const std::string& name, std::uint64_t offset, int fd);
    // mmap of a file with MAP_SHARED: what the guest writes reaches the file, and what is written to the file any other way
    // shows in the mapping. -ENOTSUP where the host cannot (an offset or a fixed address off its page size, a fixed range
    // whose last host page holds something else as well, a file that cannot be mapped).
    std::int64_t map_shared(gaddr hint, std::uint32_t length, int prot, bool fixed, const std::string& name, std::uint64_t offset, int fd);
    // Shows the guest `size` bytes of the host's own memory, with the pages they lie in, at an address of its own: both
    // see what the other writes, as it is the same memory. It may be taken back with unmap, and has to stay where it is
    // until then, or at least until the guest no longer uses it. The guest address of `at`, or a negative errno.
    std::int64_t lend(void* at, std::uint64_t size, const std::string& name);
    // The guest address of a byte of the host's, in the 4 GB or lent; 0 for any other.
    gaddr guest(const void* host) const;
    // msync: the kernel's, for the files mapped in the range.
    int sync(gaddr addr, std::uint32_t length, int flags) const;
    int unmap(gaddr addr, std::uint32_t length);
    int protect(gaddr addr, std::uint32_t length, int prot);
    // mremap with MREMAP_MAYMOVE; returns the new address or a negative errno.
    std::int64_t remap(gaddr old_addr, std::uint32_t old_len, std::uint32_t new_len, bool may_move);

    // True when every page of [addr, addr + length) is mapped readable.
    bool readable(gaddr addr, std::uint32_t length) const;
    // True when an access of `length` bytes, no more than a page, touches pages of a file: those can be gone (bus_error).
    bool from_file(gaddr addr, std::uint32_t length) const {
        return from_file_[addr / host_page_] != kNoFile || from_file_[(addr + length - 1) / host_page_] != kNoFile;
    }
    // True when the page at addr is a file's that this process can cut short, so that a read of it may find it gone. Such
    // files are an app's own: its libraries and its package are the system's. The string functions of the host's ask for
    // each page they look at (strings.cpp), once there has been any such page.
    bool can_vanish(gaddr addr) const { return from_file_[addr >> host_shift_] & kCanVanish; }
    bool some_can_vanish() const { return some_can_vanish_; }
    // True when every page of [addr, addr + length) belongs to some mapping, inaccessible ones
    // (PROT_NONE) included, as mincore and madvise see it.
    bool mapped(gaddr addr, std::uint32_t length) const;
    // True when any page of it is, other than those a file mapping has at its end without the guest having asked for them.
    bool any_mapped(gaddr addr, std::uint32_t length) const;
    // madvise(MADV_DONTNEED): anonymous memory in the range reads as zero afterwards and its host
    // pages go back to the system; memory copied from a file keeps the file's contents. 0 or a
    // negative errno.
    int discard(gaddr addr, std::uint32_t length);

    // Guest PROT_NONE pages are made inaccessible on the host as well (whole host pages): with
    // fastmem, translated code reaches memory without the page table, and a guard page that the
    // host leaves readable would let a stack overflow run on into the mapping below. Set before
    // anything is mapped.
    bool host_guards = false;

    // Text of /proc/self/maps for the guest.
    std::string maps_text() const;
    // For the stats: the bytes the guest has mapped of its 4 GB, and those of the host pages that hold its contents (open,
    // or closed with them kept) and are no file's: the most of the device's memory the guest takes, apart from the runtime's
    // own and from the pages of a private file mapping that were written to.
    std::uint64_t mapped_bytes() const;
    std::uint64_t held_bytes() const;
    // "file+offset" for an address in executable guest memory, empty for anything else.
    std::string code_location(gaddr addr) const;
    // True when [addr, addr + length) lies in one executable, non-writable mapping of a file:
    // code and the constants beside it, which nothing writes once loaded.
    bool constant_code(gaddr addr, std::uint32_t length) const;

    // Page table in Dynarmic's "absolute offset" form: for an accessible page its host address less its guest address,
    // which is base_ for all but lent ones; null otherwise.
    using PageTable = std::array<std::uint8_t*, kPageCount>;
    PageTable* page_table() { return page_table_; }

    // Program break, for brk().
    gaddr brk_start = 0;
    gaddr brk_end = 0;

    // Called with (address, length) whenever code may have changed there, so JIT caches drop it.
    void (*on_code_change)(gaddr, std::uint32_t) = nullptr;

private:
    std::int64_t find_free(gaddr hint, std::uint32_t length) const;
    // The same for a range that starts `lead` bytes into a host page.
    std::int64_t find_free_at(gaddr hint, std::uint64_t length, std::uint64_t lead) const;
    void commit(gaddr start, gaddr end);
    void release(gaddr start, gaddr end);
    void set_access(gaddr start, gaddr end, bool accessible);
    // With host_guards: the host protection of every host page under [start, end) follows its
    // guest pages, open when any of them is accessible, closed (contents kept) when none is.
    void sync_host_access(gaddr start, gaddr end);
    void set_host(std::size_t first, std::size_t last, int prot, std::uint8_t state);
    bool host_page_in_use(std::size_t hp) const;
    // Puts the file's own pages from `offset` on into host pages [first, last), which are open. False, and they are memory
    // as before, when the host cannot map the file.
    bool put_file(std::size_t first, std::size_t last, std::uint64_t offset, int fd);
    // Fresh memory in the place of host pages [first, last), in one step, so that no other thread of the host can be given
    // the addresses in between. `prot` is the host's protection.
    void renew(std::size_t first, std::size_t last, int prot);
    // Puts `whole` bytes of a file that the host has mapped shared at `pages` into the guest's memory instead, `asked` of
    // them asked for. They are unmapped where they were, also when it fails. `fd` is the file, mapped again with the host's
    // protection `access` where its pages cannot be moved; -1 when there is none. `offset` is the place in the file of the
    // first host page, and the guest's pages start `lead` bytes into it. The guest address, or a negative errno.
    std::int64_t place_file(void* pages, int fd, int access, gaddr hint, std::uint64_t asked, std::uint64_t whole, int prot, bool fixed,
                            const std::string& name, std::uint64_t offset, std::uint64_t lead);
    // Makes a host page of a file an ordinary one with the same contents; false when the host has no memory for it.
    bool detach(std::size_t hp);
    // Makes a host page of a private file mapping memory when a part of it is gone with the file's end, and leaves it as it
    // is otherwise: for a page the runtime is about to clear a part of.
    void drop_lost(std::size_t hp);
    // Where a range that ends with a file mapping's last byte asked for really ends: after its padding.
    std::uint64_t with_padding(std::uint64_t end) const;
    // Where a range that starts with a shared file mapping's first page really starts: with the bytes of its first host page
    // before it (place_file), which go when that page does.
    gaddr with_head(gaddr start) const;
    void insert(gaddr start, Vma vma);
    void erase(gaddr start, gaddr end);

    std::uint8_t* base_ = nullptr;
    std::size_t host_page_ = 4096;
    int host_shift_ = kPageShift;  // the same as a power of two
    std::map<gaddr, Vma> vmas_;  // keyed by start address, never overlapping
    // This and the two tables after it are zeros that the system gives as they are written to (init), kept until the
    // process ends, as the 4 GB are.
    PageTable* page_table_ = nullptr;
    // One state per host page of the reservation: released (no access, no contents), open (read
    // and write) or closed (no access, contents kept: every guest page in it is PROT_NONE).
    enum : std::uint8_t { kHostReleased = 0, kHostOpen = 1, kHostClosed = 2 };
    std::uint8_t* committed_ = nullptr;
    // Whether a host page is a file's: its own (map_shared), which is never cleared, as that would change the file, or a
    // private one (map_private), which can be. Neither is given back as memory is, which would leave the file mapped.
    // Beside either of the two, kCanVanish: the process can cut the file short.
    enum : std::uint8_t { kNoFile = 0, kSharedFile = 1, kPrivateFile = 2, kCanVanish = 4 };
    std::uint8_t* from_file_ = nullptr;
    // Whether any page ever had that.
    bool some_can_vanish_ = false;
    // Marks host pages [first, last) as a file's, with what the process can do to it. No file is told by -1: pages that
    // were only moved (remap), which count as those of one that can be cut.
    void mark_file(std::size_t first, std::size_t last, std::uint8_t kind, int fd);
    mutable std::recursive_mutex lock_;
};

class Thread;

// A guest thread clone as the parent's svc made it: the child's registers (clone returning 0 is
// applied by whoever runs it), its stack, thread pointer and flags.
struct CloneState {
    std::array<std::uint32_t, 16> regs{};
    std::array<std::uint32_t, 64> ext{};
    std::uint32_t cpsr = 0, fpscr = 0, tls = 0;
    std::uint64_t sigmask = 0;
    std::uint32_t flags = 0;
    gaddr ptid = 0, ctid = 0;
};

// What a signal's handler is told beside its number: si_code and the words after it. They are the sender's process and
// user for a signal of a thread, the timer, its overrun and the program's word for one of a timer (SI_TIMER), and the
// address for one of an instruction.
struct SigInfo {
    int code = 0;
    std::array<std::uint32_t, 3> words{};
    // For a load or store that could not be made: the processor's fault status, as the signal's context has it beside the
    // address (bit 11 tells a store). 0 for the rest.
    std::uint32_t fault_status = 0;
};

// Process-wide state shared by every guest thread.
struct Process {
    Memory mem;
    std::string sysroot;   // host folder with bin/linker and lib/*.so of the guest
    std::string exe_path;  // what /proc/self/exe reads as
    std::vector<std::uint32_t> auxv;  // what the program was started with, and /proc/self/auxv reads as
    std::vector<std::string> argv;
    std::vector<std::string> envp;
    std::atomic<bool> exiting{false};
    // Faster floating point: NaN payloads and FPSCR corner cases are not reproduced exactly.
    bool fast_fp = false;
    // Track the FPSCR cumulative exception flags. Off by default: results are the same, only
    // the sticky flags (which Android code does not read) stay clear, and reading the host FPSR
    // at every translated block made float loops 2.7 times slower.
    bool fp_flags = false;
    // NEON float instructions run under the guest's FPSCR instead of switching the host FPCR to
    // the ASIMD standard value (flush-to-zero, default NaN) around each one: two FPCR writes per
    // instruction otherwise. Denormals and NaN payloads can come out differently, and
    // every result where the program rounds another way than to nearest, which the standard value always does.
    bool fast_neon = false;
    // Exclusive loads and stores (LDREX/STREX) without the monitor lock all threads share: the
    // store is a compare-and-swap against the value the load saw, and fails too when another
    // exclusive store counted itself at that address since. With the lock, a thread preempted
    // while holding it stalls every other thread's atomics at once.
    bool fast_atomics = false;
    // Guest memory accesses without the page table lookup.
    bool fastmem = false;
    // Whether the guest finds its libvulkan.so (the vulkan setting): without it an app that links the library does not
    // start, and one that looks for it with dlopen goes on as on a phone without Vulkan.
    bool vulkan = true;
    // The most CPUs the guest is told of (/proc/cpuinfo, /sys/devices/system/cpu, its affinity); 0 for the host's own.
    // An app sizes its worker threads by them: on a host with many cores, Unity's job system made thirty-one, and the
    // main thread spent most of its time waking them all (on a virtual machine each wake-up is costly).
    int max_cpus = 0;
    // The most threads the guest can have at once; one more is refused with EAGAIN. The monitor has room for this many
    // (thread.cpp), so it can only be made less, as a test does.
    std::size_t max_threads = 1024;
    // Room for each thread's translated code; when it is full the thread starts over. A test makes it small.
    std::size_t code_cache = 64 * 1024 * 1024;
    std::atomic<int> exit_code{0};

    // Signal dispositions set by rt_sigaction (handler, flags, restorer, mask), per signal 1..64.
    struct SigAction {
        std::uint32_t handler = 0;
        std::uint32_t flags = 0;
        std::uint32_t restorer = 0;
        std::uint64_t mask = 0;
    };
    std::array<SigAction, 65> sigactions{};
    // What the last timer to send each signal told with it.
    std::array<SigInfo, 65> timer_signals{};
    std::mutex sig_lock;

    // Offered every thread clone first; returns the new thread's id if it took the clone, or 0
    // to have it run on a new host thread as usual.
    int (*clone_hook)(Process&, const CloneState&) = nullptr;

    // Called when no free range is left for a mapping, without any of the runtime's locks held: whether some of what the
    // guest was lent was given back for it.
    bool (*make_room)() = nullptr;

    // Live guest threads by host thread id.
    std::map<int, Thread*> threads;
    std::mutex threads_lock;

    // The process id the guest's C library works with, 0 until its main thread is made. The library
    // takes its main thread's id for the process id at start-up, and in an app the main thread is the
    // agent's own host thread, not the host process's.
    // Calls naming this process (kill, tgkill, /proc/<pid>/) accept both.
    std::atomic<int> guest_pid{0};

    // Maps a guest path to the host path to open (sysroot redirection, virtual /proc files).
    std::string host_path(const std::string& guest_path) const;
    // In an app the guest's files live under other names: path_hook replaces host_path's
    // mapping, name_hook turns a host file name back into the one the guest knows.
    std::function<std::string(const std::string&)> path_hook;
    std::function<std::string(const std::string&)> name_hook;
    // The host file whose contents the guest gets when it reads or looks at the one host_path gives: another where a file
    // only stands for a 32-bit one (content_hook; a symbolic link itself with follow false).
    std::string host_contents(const std::string& guest_path, bool follow = true) const;
    std::function<std::string(const std::string&, bool follow)> content_hook;
    std::string guest_name(const std::string& host) const { return name_hook ? name_hook(host) : host; }

    // Sends signal sig to guest thread tid (or, with tid 0, to any thread that does not block
    // it). Returns 0 or a negative errno. A timer's signal comes with what it tells.
    int send_signal(int tid, int sig, const SigInfo* timer = nullptr);
    // Forgets a timer's signal that thread tid has not taken yet.
    void drop_timer_signal(int tid, int sig);
};

// The guest's timers that end in a signal (timers.cpp). All return 0 or more, or a negative errno.
struct GuestSigevent {
    std::uint32_t value;
    std::int32_t signal;
    std::int32_t notify;
    std::int32_t tid;
};
int guest_timer_create(Process& p, int clock, const GuestSigevent* event, int& id);
int guest_timer_set(int id, int flags, const itimerspec& now, itimerspec& before);
int guest_timer_get(int id, itimerspec& now);
int guest_timer_overrun(int id);
int guest_timer_delete(Process& p, int id);
// setitimer(ITIMER_REAL), or getitimer without `now`.
int guest_interval_timer(Process& p, const itimerspec* now, itimerspec& before);

// Loads the executable and its interpreter, builds the initial stack and returns the entry state.
struct EntryState {
    gaddr pc = 0;
    gaddr sp = 0;
    bool thumb = false;
};
bool load_program(Process& proc, EntryState& entry, std::string& error);

// The number of the guest libmediandk.so's constructor (guest/libmediandk.list, the first of the library's reentrant
// numbers in build.sh): the app's media bridge takes the functions the phone lacks out of the library there, and the
// runner, which has no bridges, answers with nothing.
constexpr std::uint32_t kMediaLoaded = 0x00204000;

// Runs ARM EABI system call `number` for thread t; returns the value for r0.
std::uint32_t do_syscall(Thread& t, std::uint32_t number);

// Host signal used to interrupt a guest thread blocked in a host system call.
constexpr int kInterruptSignal = 23;  // SIGURG: ignored by default, unused by Android runtimes
// Installs the handler of kInterruptSignal (no SA_RESTART, so blocked calls return EINTR), which runs on the thread's
// alternate signal stack: the interrupt may come when the stack pointer is no stack.
void install_interrupt_handler();

// Signal tracing and hang dumps, on with the trace setting (settings.h).
extern bool g_trace;


// With stats on, called after each audio mix that started at `start` (FMOD's fmodProcess, which
// fills one whole buffer for AudioTrack.write, or an OpenSL buffer queue callback): how long it
// took, and how long since the one before.
void note_audio(std::chrono::steady_clock::time_point start);
// With stats on, called for each guest system call: the stats name the busiest numbers.
void note_syscall(std::uint32_t number);
// Called when a guest thread sends signal sig to another: with stats on, times the garbage
// collector's stop-the-world (its suspend and resume signals).
void note_signal(int sig);
// Logs, for every guest thread, the system call or host function it is in, its registers and
// the code addresses found on its stack.
void dump_threads(Process& proc);
// Starts what tracing and stats ask for: with either, a host thread that runs dump_threads once
// whenever no frame was presented for eight seconds (thirty before the first one); with stats, a host
// thread logging frames per second and, per guest thread, CPU use and call counts.
void start_diagnostics(Process& proc);


}  // namespace arm32
