// The files of the kept translations (code_cache.h says what is in them and why).
#include "code_cache.h"

#include "own_fds.h"

#include <algorithm>
#include <cerrno>
#include <chrono>
#include <climits>
#include <cstring>
#include <dirent.h>
#include <fcntl.h>
#include <signal.h>
#include <sys/file.h>
#include <sys/mman.h>
#include <sys/resource.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <unistd.h>

#if defined(__aarch64__)
#include <sys/auxv.h>
#endif

// The numbers in the files are in the host's order, which is little-endian on both hosts there are.
static_assert(__BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__, "the cache files are written little-endian");

namespace arm32 {

namespace {

// CRC-32C eight bytes at a time, from tables made once: for hosts without the instruction, and the host tests.
struct Crc32cTables {
    std::uint32_t t[8][256];
    Crc32cTables() {
        for (std::uint32_t n = 0; n < 256; ++n) {
            std::uint32_t c = n;
            // The reflected Castagnoli polynomial.
            for (int k = 0; k < 8; ++k) c = c & 1 ? (c >> 1) ^ 0x82F63B78u : c >> 1;
            t[0][n] = c;
        }
        // Each further table is the one before shifted by a byte more.
        for (std::uint32_t n = 0; n < 256; ++n) {
            for (int k = 1; k < 8; ++k) t[k][n] = (t[k - 1][n] >> 8) ^ t[0][t[k - 1][n] & 0xff];
        }
    }
};

std::uint32_t crc32c_soft(const std::uint8_t* p, std::size_t n, std::uint32_t c) {
    static const Crc32cTables tables;
    const auto& t = tables.t;
    // Eight bytes at a time through the eight tables, the rest one by one.
    for (; n >= 8; n -= 8, p += 8) {
        std::uint64_t v;
        std::memcpy(&v, p, 8);
        v ^= c;
        c = t[7][v & 0xff] ^ t[6][(v >> 8) & 0xff] ^ t[5][(v >> 16) & 0xff] ^ t[4][(v >> 24) & 0xff] ^ t[3][(v >> 32) & 0xff] ^
            t[2][(v >> 40) & 0xff] ^ t[1][(v >> 48) & 0xff] ^ t[0][v >> 56];
    }
    for (; n; --n, ++p) c = (c >> 8) ^ t[0][(c ^ *p) & 0xff];
    return c;
}

#if defined(__aarch64__)
// With the processor's CRC32C instructions, which every arm64 phone has: ten times as fast, and every block taken from the
// file is checked by it on the way.
// The instructions for this function alone, the rest of the library staying ARMv8.0; the two compilers spell it apart.
#if defined(__clang__)
#define ARM32_TARGET_CRC __attribute__((target("crc")))
#else
#define ARM32_TARGET_CRC __attribute__((target("+crc")))
#endif
ARM32_TARGET_CRC std::uint32_t crc32c_hard(const std::uint8_t* p, std::size_t n, std::uint32_t c) {
    for (; n >= 8; n -= 8, p += 8) {
        std::uint64_t v;
        std::memcpy(&v, p, 8);
        // As instructions: the compilers' names for them (arm_acle.h) need the whole file built for them.
        asm("crc32cx %w0, %w0, %x1" : "+r"(c) : "r"(v));
    }
    for (; n; --n, ++p) asm("crc32cb %w0, %w0, %w1" : "+r"(c) : "r"(static_cast<std::uint32_t>(*p)));
    return c;
}

bool has_crc_instructions() {
    static const bool has = (getauxval(AT_HWCAP) & HWCAP_CRC32) != 0;
    return has;
}
#endif

constexpr char kBlocksMagic[8] = {'a', '3', '2', 'o', '6', '4', 'b', 'k'};
constexpr char kLogMagic[8] = {'a', '3', '2', 'o', '6', '4', 'l', 'g'};
// The layout of both files; another one is left out like another key.
constexpr std::uint32_t kFormat = 1;
// What a record in a log is: a block, or the locations of blocks of NAME.blocks that were used.
constexpr std::uint8_t kRecordBlock = 1, kRecordUsed = 2;
// A log record's head: the size of its bytes, its type, the location and the CRC over all of them.
constexpr std::size_t kRecordHead = 4 + 1 + 8 + 4;
// The most bytes that wait for the writer: a translator that outruns the storage drops what comes beyond.
constexpr std::size_t kMostQueued = 32 << 20;
// The writer wakes when this much waits, else twice a second while the start is busy; once it is quiet and reported,
// when something comes.
constexpr std::size_t kWakeBytes = 1 << 20;
// The most slots of the table of blocks kept in a start (8 bytes each, 8 MB): beyond three quarters of them, a block is
// kept without looking whether it was kept before.
constexpr std::size_t kMostKeptSlots = std::size_t{1} << 20;
// No record has bytes this large: a size above says that it is damaged.
constexpr std::uint32_t kMostRecord = 1 << 20;
// A merge rewrites the whole file: not for less new than this, or than a sixteenth of the file.
constexpr std::size_t kLeastMerge = 256 << 10;
// Nor before this many logs wait, which say which blocks were used.
constexpr std::size_t kLogsForMerge = 8;

std::size_t align8(std::size_t n) { return (n + 7) & ~std::size_t{7}; }

template<typename T>
T load(const std::uint8_t* p) {
    T v;
    std::memcpy(&v, p, sizeof v);
    return v;
}

template<typename T>
void append(std::vector<std::uint8_t>& out, T v) {
    const auto* p = reinterpret_cast<const std::uint8_t*>(&v);
    out.insert(out.end(), p, p + sizeof v);
}

// Seven bits a byte, the last without the top bit: the distances between used locations are mostly short.
void append_varint(std::vector<std::uint8_t>& out, std::uint64_t v) {
    for (; v >= 0x80; v >>= 7) out.push_back(static_cast<std::uint8_t>(v | 0x80));
    out.push_back(static_cast<std::uint8_t>(v));
}

bool read_varint(const std::uint8_t*& p, const std::uint8_t* end, std::uint64_t& v) {
    v = 0;
    for (int shift = 0; p < end && shift < 64; shift += 7) {
        const std::uint8_t b = *p++;
        v |= static_cast<std::uint64_t>(b & 0x7f) << shift;
        if (!(b & 0x80)) return true;
    }
    return false;
}

// open and close for the cache's own files, which the guest is kept from (own_fds.h).
int open_own(const std::string& path, int flags, mode_t mode = 0600) {
    int fd = open(path.c_str(), flags | O_CLOEXEC, mode);
    // Moved up at once: open gives the lowest number that is free, which the guest may be about to ask for (it closes 0 and
    // opens /dev/null, say), so the low one is free again two calls later.
    if (const int high = fd >= 0 ? fcntl(fd, F_DUPFD_CLOEXEC, 1000) : -1; high >= 0) {
        close(fd);
        fd = high;
    }
    own_fd(fd, true);
    return fd;
}

void close_own(int fd) {
    if (fd < 0) return;
    // Let go of the number only once it is closed: until then a guest's close of it would close it.
    close(fd);
    own_fd(fd, false);
}

// All of a buffer to a file, through interrupted and partial writes; false when the file takes no more.
bool write_all(int fd, const std::uint8_t* p, std::size_t n) {
    while (n) {
        const ssize_t w = write(fd, p, n);
        if (w < 0 && errno == EINTR) continue;
        if (w <= 0) return false;
        p += w;
        n -= static_cast<std::size_t>(w);
    }
    return true;
}

// The CRC of a block in NAME.blocks: its location, then its bytes.
std::uint32_t record_crc(std::uint64_t location, const std::uint8_t* bytes, std::size_t size) {
    return crc32c(bytes, size, crc32c(&location, sizeof location));
}

// The CRC of a log record: its head without the CRC, then its bytes.
std::uint32_t log_record_crc(std::uint32_t size, std::uint8_t type, std::uint64_t location, const std::uint8_t* bytes) {
    std::uint8_t head[13];
    std::memcpy(head, &size, 4);
    head[4] = type;
    std::memcpy(head + 5, &location, 8);
    return crc32c(bytes, size, crc32c(head, sizeof head));
}

// The flags of every open of a file of the cache: a FIFO of its name would have an open wait for the other end for ever,
// and a link of its name points at what is no file of the cache. Neither is followed or waited for, and what is opened is
// read or written only once fstat says that it is a plain file.
constexpr int kOwnFileFlags = O_NONBLOCK | O_NOFOLLOW;

// Whether a descriptor is of a plain file.
bool plain_file(int fd) {
    struct stat st {};
    return fstat(fd, &st) == 0 && S_ISREG(st.st_mode);
}

BlockStore::Mapping map_file(const std::string& path) {
    BlockStore::Mapping m;
    const int fd = open_own(path, O_RDONLY | kOwnFileFlags);
    if (fd < 0) return m;
    struct stat st {};
    if (fstat(fd, &st) == 0 && S_ISREG(st.st_mode) && st.st_size > 0) {
        // Read-only and private. Nobody changes a file of the cache in place (they are written beside and renamed, or only
        // appended to), so what is mapped stays as it was, also after the file is replaced or removed.
        void* p = mmap(nullptr, static_cast<std::size_t>(st.st_size), PROT_READ, MAP_PRIVATE, fd, 0);
        if (p != MAP_FAILED) m = {static_cast<const std::uint8_t*>(p), static_cast<std::size_t>(st.st_size)};
    }
    close_own(fd);
    return m;
}

void unmap(BlockStore::Mapping& m) {
    if (m.data) munmap(const_cast<std::uint8_t*>(m.data), m.size);
    m = {};
}

// The size of a log's head: magic, format, the key's size, the key, the CRC of those.
std::size_t log_head_size(const std::string& key) { return 8 + 4 + 4 + key.size() + 4; }

// Whether a log is of this layout and key, with its head whole.
bool log_head_good(const BlockStore::Mapping& m, const std::string& key) {
    const std::size_t head = log_head_size(key);
    return m.size >= head && std::memcmp(m.data, kLogMagic, 8) == 0 && load<std::uint32_t>(m.data + 8) == kFormat &&
           load<std::uint32_t>(m.data + 12) == key.size() && std::memcmp(m.data + 16, key.data(), key.size()) == 0 &&
           load<std::uint32_t>(m.data + head - 4) == crc32c(m.data, head - 4);
}

// Whether a log's head is whole and right in itself but is not this key's: a log of another build or other settings,
// or of a runtime that writes another format, which is no damage.
bool log_head_other(const BlockStore::Mapping& m, const std::string& key) {
    if (m.size < 16 || std::memcmp(m.data, kLogMagic, 8) != 0) return false;
    // Another format is another runtime's, whose head this one does not read.
    if (load<std::uint32_t>(m.data + 8) != kFormat) return true;
    // Its own key's length, which says where its CRC is.
    const std::size_t head = 16 + std::size_t{load<std::uint32_t>(m.data + 12)} + 4;
    if (head > m.size || load<std::uint32_t>(m.data + head - 4) != crc32c(m.data, head - 4)) return false;
    return head != log_head_size(key) || std::memcmp(m.data + 16, key.data(), key.size()) != 0;
}

// Each whole record of a log after its head, up to the first that is cut off or fails its CRC: a start that ended while
// writing leaves such a tail, and nothing behind a damaged record is believed either.
template<typename F>
void each_record(const BlockStore::Mapping& m, std::size_t at, F&& each) {
    while (m.size - at >= kRecordHead) {
        const std::uint32_t size = load<std::uint32_t>(m.data + at);
        const std::uint8_t type = m.data[at + 4];
        const std::uint64_t location = load<std::uint64_t>(m.data + at + 5);
        if (size > kMostRecord || size > m.size - at - kRecordHead) return;
        const std::uint8_t* bytes = m.data + at + kRecordHead;
        if (load<std::uint32_t>(m.data + at + 13) != log_record_crc(size, type, location, bytes)) return;
        if (!each(type, location, std::span<const std::uint8_t>(bytes, size))) return;
        at += kRecordHead + size;
    }
}

// The logs of a process name in a folder, oldest first: NAME.<process id>.<n>.log.
std::vector<std::string> find_logs(const std::string& dir, const std::string& name) {
    const std::string prefix = name + ".";
    struct Log {
        std::string path;
        timespec changed;
    };
    std::vector<Log> found;
    if (DIR* d = opendir(dir.c_str())) {
        while (const dirent* e = readdir(d)) {
            const std::string n = e->d_name;
            if (n.size() <= prefix.size() + 4 || n.compare(0, prefix.size(), prefix) != 0 || n.compare(n.size() - 4, 4, ".log") != 0) continue;
            const std::string middle = n.substr(prefix.size(), n.size() - prefix.size() - 4);
            // Digits and the dot between them: not the logs of a process whose name goes on after NAME and a dot.
            if (middle.empty() || middle.find_first_not_of("0123456789.") != std::string::npos) continue;
            struct stat st {};
            const std::string path = dir + "/" + n;
            if (stat(path.c_str(), &st) == 0) found.push_back({path, st.st_mtim});
        }
        closedir(d);
    }
    std::sort(found.begin(), found.end(), [](const Log& a, const Log& b) {
        if (a.changed.tv_sec != b.changed.tv_sec) return a.changed.tv_sec < b.changed.tv_sec;
        if (a.changed.tv_nsec != b.changed.tv_nsec) return a.changed.tv_nsec < b.changed.tv_nsec;
        return a.path < b.path;
    });
    std::vector<std::string> paths;
    for (Log& log : found) paths.push_back(std::move(log.path));
    return paths;
}

// Whether another process still writes a log: the process of the id in its name (NAME.<process id>.<n>.log) is there and
// of this app's user, which is all kill with no signal tells. Such a log is read, but neither merged nor removed: what
// that process writes after would be lost, and a log just made has no head yet. A log of this process's own id that the
// store did not make was left by an earlier process of that id, which has ended. A process of another app's user that
// has the id now says nothing of the log, which is taken as left.
bool written_by_another(const std::string& path, const std::string& name) {
    const std::size_t at = path.rfind('/') + 1 + name.size() + 1;
    const std::size_t dot = path.find('.', at);
    if (dot == std::string::npos || dot == at || dot - at > 9) return false;
    // At most nine digits: a number of a process, never 0 or below, which kill would take for a group or all of them.
    long id = 0;
    for (std::size_t i = at; i < dot; ++i) {
        if (path[i] < '0' || path[i] > '9') return false;
        id = id * 10 + (path[i] - '0');
    }
    return id > 0 && id != static_cast<long>(getpid()) && kill(static_cast<pid_t>(id), 0) == 0;
}

}  // namespace

std::uint32_t crc32c(const void* data, std::size_t size, std::uint32_t crc) {
    const auto* p = static_cast<const std::uint8_t*>(data);
    // Inverted before and after, as the CRC is defined; so it can go on from a CRC that was given back.
    crc = ~crc;
#if defined(__aarch64__)
    if (has_crc_instructions()) return ~crc32c_hard(p, size, crc);
#endif
    return ~crc32c_soft(p, size, crc);
}

// NAME.blocks begins with this, then the key, then the index from index_offset, then the records from data_offset.
struct BlockStore::Header {
    char magic[8];
    std::uint32_t format;
    std::uint32_t key_size;
    std::uint64_t index_offset;
    std::uint64_t count;
    std::uint64_t data_offset;
    std::uint64_t data_size;
    std::uint32_t generation;  // how many merges made the file
    std::uint32_t header_crc;  // over the bytes before it
    std::uint64_t unused;
};

// An entry of the index, which is sorted by location. A record is the location, then the block's bytes; the records lie in
// the order in which they matter, the newest and earliest used first. No CRC over the index: a damaged entry leads to a
// record whose location or CRC is not its own, and so to no block.
struct BlockStore::IndexEntry {
    std::uint64_t location;
    std::uint32_t offset;      // of the record, from data_offset
    std::uint32_t size;        // of the block's bytes
    std::uint32_t crc;         // over the record
    std::uint32_t generation;  // the merge that last found it new or used
};

namespace {

// NAME.blocks, checked as far as a start can afford: the header, and the key in it. The blocks are checked one by one.
struct BlocksFile {
    enum class State { Missing, Good, OtherKey, Damaged } state = State::Missing;
    BlockStore::Mapping map;
    const BlockStore::IndexEntry* index = nullptr;
    std::size_t count = 0;
    const std::uint8_t* data = nullptr;
    std::size_t data_size = 0;
    std::uint32_t generation = 0;

    BlocksFile(const std::string& path, const std::string& key) : map(map_file(path)) {
        if (!map.data) return;
        state = check(key);
        if (state != State::Good) unmap(map);
    }

    State check(const std::string& key) {
        BlockStore::Header h;
        if (map.size < sizeof h) return State::Damaged;
        std::memcpy(&h, map.data, sizeof h);
        if (std::memcmp(h.magic, kBlocksMagic, 8) != 0 || h.header_crc != crc32c(&h, offsetof(BlockStore::Header, header_crc))) {
            return State::Damaged;
        }
        // Another layout, or blocks for another build or other settings.
        if (h.format != kFormat || h.key_size != key.size() || sizeof h + h.key_size > map.size ||
            std::memcmp(map.data + sizeof h, key.data(), h.key_size) != 0) {
            return State::OtherKey;
        }
        // Every part inside the file, the index before the records. Each bound is a subtraction of what an earlier one
        // proved smaller, never a sum or a product of numbers from the file, so none of them can wrap: the count of blocks,
        // which sizes what a start allocates for them, is no more than the bytes of the index can hold.
        if (h.index_offset != align8(sizeof h + h.key_size) || h.index_offset > map.size ||
            // The records begin inside the file and behind the index.
            h.data_offset > map.size || h.data_offset < h.index_offset ||
            // As many entries as there is room for between the two.
            h.count > (h.data_offset - h.index_offset) / sizeof(BlockStore::IndexEntry) ||
            // The records end inside the file.
            h.data_size > map.size - h.data_offset) {
            return State::Damaged;
        }
        index = reinterpret_cast<const BlockStore::IndexEntry*>(map.data + h.index_offset);
        count = h.count;
        data = map.data + h.data_offset;
        data_size = h.data_size;
        generation = h.generation;
        return State::Good;
    }

    // The bytes of an entry's block, or null when the record is not inside the file, not of this location, or fails its CRC.
    const std::uint8_t* bytes(const BlockStore::IndexEntry& e) const {
        if (e.size > kMostRecord || std::uint64_t{e.offset} + 8 + e.size > data_size) return nullptr;
        const std::uint8_t* record = data + e.offset;
        if (load<std::uint64_t>(record) != e.location || record_crc(e.location, record + 8, e.size) != e.crc) return nullptr;
        return record + 8;
    }
};

}  // namespace

BlockStore::BlockStore(Options options) : options_(std::move(options)), kept_slots_(4096, 0) {
    // The layouts on disk, the same for every build.
    static_assert(sizeof(Header) == 64 && sizeof(IndexEntry) == 24);
    // The folder may be new: the app's code_cache is made with the app, the folder in it by the first start.
    if (mkdir(options_.dir.c_str(), 0700) != 0 && errno != EEXIST) {
        found_ = Found::NoFolder;
        return;
    }
    try {
        open_blocks();
        open_logs();
        if (options_.threads) writer_ = std::thread([this] { writer_loop(); });
    } catch (...) {
        // No thread to be had for the writer (too many, or no memory for its stack), or no memory for the tables: the
        // store is not made, and the caller goes on without it. The destructor does not run for an object that was never
        // made, so the files mapped so far are let go here, as it would let them go; none was written or made.
        unmap(blocks_);
        for (Mapping& m : logs_) unmap(m);
        throw;
    }
}

BlockStore::~BlockStore() {
    if (writer_.joinable()) {
        {
            std::lock_guard<std::mutex> g(lock_);
            stopping_ = true;
        }
        wake_.notify_one();
        writer_.join();
    }
    flush();
    unmap(blocks_);
    for (Mapping& m : logs_) unmap(m);
}

void BlockStore::open_blocks() {
    const std::string path = options_.dir + "/" + options_.name + ".blocks";
    BlocksFile file(path, options_.key);
    switch (file.state) {
    case BlocksFile::State::Missing:
        return;
    case BlocksFile::State::OtherKey:
    case BlocksFile::State::Damaged:
        // Never read, and gone: the next merge writes the file anew.
        unlink(path.c_str());
        found_ = file.state == BlocksFile::State::OtherKey ? Found::OtherKey : Found::Damaged;
        return;
    case BlocksFile::State::Good:
        break;
    }
    // Kept for find, which checks each block it gives.
    blocks_ = file.map;
    file.map = {};
    index_ = file.index;
    index_count_ = file.count;
    data_size_ = file.data_size;
    blocks_found_ = file.count;
    bytes_found_ = file.data_size;
    found_ = Found::Blocks;
    // A bit for each of its blocks, for the ones this start uses: no more than the file's size over 24 (BlocksFile::check).
    const std::size_t words = (index_count_ + 63) / 64;
    used_ = std::make_unique<std::atomic<std::uint64_t>[]>(words);
    for (std::size_t i = 0; i < words; ++i) used_[i].store(0, std::memory_order_relaxed);
    used_written_.assign(words, 0);
}

void BlockStore::open_logs() {
    // The good logs' names, in the order of logs_.
    std::vector<std::string> paths;
    std::size_t total = 0;
    for (const std::string& path : find_logs(options_.dir, options_.name)) {
        Mapping m = map_file(path);
        // A log of another key, or with a damaged head, has nothing for this start: it goes, unless another process is
        // still making it (its head may not be written yet).
        if (!log_head_good(m, options_.key)) {
            const bool other = log_head_other(m, options_.key);
            unmap(m);
            if (written_by_another(path, options_.name)) continue;
            unlink(path.c_str());
            if (found_ == Found::Nothing) found_ = other ? Found::OtherKey : Found::Damaged;
            continue;
        }
        total += m.size;
        logs_.push_back(m);
        paths.push_back(path);
    }
    // Too much to read before the guest starts, which would wait for it: merged when this start has gone quiet, and the
    // next start has them in NAME.blocks.
    // The room a log of this start has: what those leave of the logs' share.
    log_room_ = options_.most_log_bytes - std::min(total, options_.most_log_bytes);
    if (total > options_.most_log_bytes) {
        for (Mapping& m : logs_) unmap(m);
        logs_.clear();
        merge_wanted_ = true;
        return;
    }
    for (std::size_t i = 0; i < logs_.size(); ++i) {
        bool blocks = false;
        each_record(logs_[i], log_head_size(options_.key), [&](std::uint8_t type, std::uint64_t location, std::span<const std::uint8_t> bytes) {
            if (type == kRecordBlock && !bytes.empty()) {
                // A later log's block of a location in place of an earlier one's.
                // Each location a bit of its own, for counting it as used once (taken).
                if (const auto [it, added] = logged_.try_emplace(location, Logged{bytes, logged_.size()}); added) ++blocks_found_;
                else it->second.bytes = bytes;
                bytes_found_ += bytes.size();
                earlier_new_bytes_ += bytes.size();
                blocks = true;
            }
            return type == kRecordBlock || type == kRecordUsed;
        });
        // A log with blocks counts towards a merge; one that only says which of the file's blocks were used is kept for
        // the next merge, a few of them (prune_used_logs), when its process has ended.
        if (blocks) ++earlier_block_logs_;
        else if (!written_by_another(paths[i], options_.name)) used_only_logs_.push_back(paths[i]);
    }
    if (!logged_.empty() && found_ == Found::Nothing) found_ = Found::Blocks;
    const std::size_t words = (logged_.size() + 63) / 64;
    logged_used_ = std::make_unique<std::atomic<std::uint64_t>[]>(words);
    for (std::size_t i = 0; i < words; ++i) logged_used_[i].store(0, std::memory_order_relaxed);
}

bool BlockStore::merge_is_worth(std::size_t new_bytes, std::size_t logs) const {
    // A first file whatever its size; then enough new blocks, or enough logs of new blocks, which every start reads.
    return (new_bytes && !index_count_) || new_bytes >= std::max(kLeastMerge, data_size_ / 16) || logs >= kLogsForMerge;
}

std::span<const std::uint8_t> BlockStore::find(std::uint64_t location) {
    // The logs are newer than the file.
    if (const auto it = logged_.find(location); it != logged_.end()) return it->second.bytes;
    if (!index_count_) return {};
    const IndexEntry* end = index_ + index_count_;
    const IndexEntry* e = std::lower_bound(index_, end, location, [](const IndexEntry& a, std::uint64_t l) { return a.location < l; });
    if (e == end || e->location != location) return {};
    // In the records, and its CRC over the location and the bytes right: a damaged block is never given out.
    const Header* h = reinterpret_cast<const Header*>(blocks_.data);
    if (e->size > kMostRecord || std::uint64_t{e->offset} + 8 + e->size > data_size_) {
        damaged_.fetch_add(1, std::memory_order_relaxed);
        return {};
    }
    const std::uint8_t* record = blocks_.data + h->data_offset + e->offset;
    if (load<std::uint64_t>(record) != location || record_crc(location, record + 8, e->size) != e->crc) {
        damaged_.fetch_add(1, std::memory_order_relaxed);
        return {};
    }
    return {record + 8, e->size};
}

namespace {

// splitmix64's finish: every bit of x moves every bit of the result.
std::uint64_t mix(std::uint64_t x) {
    x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9ull;
    x = (x ^ (x >> 27)) * 0x94d049bb133111ebull;
    return x ^ (x >> 31);
}

// A block's key in the table of blocks kept: 64 bits of a mix of its location and the CRC of its bytes, never 0, which
// marks an empty slot. Its low bits place it in the table.
std::uint64_t kept_key(std::uint64_t location, std::uint32_t crc) {
    const std::uint64_t key = mix(location ^ mix(crc));
    return key ? key : 1;
}

// The slot of a key (its own, or the empty one where it would go): linear probing from its low bits.
std::uint64_t* kept_slot(std::vector<std::uint64_t>& slots, std::uint64_t key) {
    const std::size_t mask = slots.size() - 1;
    for (std::size_t i = static_cast<std::size_t>(key) & mask;; i = (i + 1) & mask) {
        if (!slots[i] || slots[i] == key) return &slots[i];
    }
}

}  // namespace

void BlockStore::keep(std::uint64_t location, std::vector<std::uint8_t>&& bytes) {
    if (bytes.empty() || bytes.size() > kMostRecord) return;
    // A log that takes no more (the folder gone, the storage full): nothing of this start reaches the next one, and the
    // session log says so.
    if (log_state_.load(std::memory_order_relaxed) == -2) {
        dropped_.fetch_add(1, std::memory_order_relaxed);
        return;
    }
    // Outside the lock: what tells one translation from another.
    const std::uint32_t crc = crc32c(bytes.data(), bytes.size());
    bool wake = false;
    {
        std::lock_guard<std::mutex> g(lock_);
        // Each thread translates for itself, and the same block comes again from the next one: kept once. A location's
        // other translation, of code that changed, is another block, and kept as well; the newest wins in the merge. Two
        // blocks of one key would look like one, and the second would not be kept: in a start of the table's most
        // blocks, about once in fifty million.
        const std::uint64_t key = kept_key(location, crc);
        std::uint64_t* slot = kept_slot(kept_slots_, key);
        if (*slot) return;
        // Not more than the log has room for, nor than the writer has to catch up with; and not recorded then.
        if (queued_bytes_ + bytes.size() > kMostQueued || log_bytes_ + queued_bytes_ + kRecordHead + bytes.size() > log_room_) {
            dropped_.fetch_add(1, std::memory_order_relaxed);
            return;
        }
        if ((kept_used_ + 1) * 4 > kept_slots_.size() * 3 && kept_slots_.size() < kMostKeptSlots) {
            // Three quarters full: twice the slots, each placed again by its key.
            std::vector<std::uint64_t> grown(kept_slots_.size() * 2, 0);
            for (const std::uint64_t old : kept_slots_) {
                if (old) *kept_slot(grown, old) = old;
            }
            kept_slots_.swap(grown);
            kept_table_bytes_ = kept_slots_.size() * sizeof(std::uint64_t);
            slot = kept_slot(kept_slots_, key);
        }
        // Recorded where there is room; a full table at its most keeps the block without a record of it.
        if ((kept_used_ + 1) * 4 <= kept_slots_.size() * 3) {
            *slot = key;
            ++kept_used_;
        }
        // Counted as kept once it is written (flush).
        queued_bytes_ += kRecordHead + bytes.size();
        queue_.push_back({kRecordBlock, location, std::move(bytes)});
        // Enough to write, or a writer that sleeps until something comes.
        wake = queued_bytes_ >= kWakeBytes || asleep_.load();
    }
    if (wake) wake_.notify_one();
}

void BlockStore::taken(std::uint64_t location) {
    // The bit of the block that find gave, a log's before the file's, as find looks: set by the first thread that takes
    // it, without a lock. The writer collects the file's bits; a log's blocks are new, and the next merge keeps them as such.
    bool first = false;
    if (const auto it = logged_.find(location); it != logged_.end()) {
        const std::size_t i = it->second.bit;
        const std::uint64_t bit = std::uint64_t{1} << (i % 64);
        first = !(logged_used_[i / 64].fetch_or(bit, std::memory_order_relaxed) & bit);
    } else if (index_count_) {
        const IndexEntry* end = index_ + index_count_;
        const IndexEntry* e = std::lower_bound(index_, end, location, [](const IndexEntry& a, std::uint64_t l) { return a.location < l; });
        if (e == end || e->location != location) return;
        const std::size_t i = static_cast<std::size_t>(e - index_);
        const std::uint64_t bit = std::uint64_t{1} << (i % 64);
        first = !(used_[i / 64].fetch_or(bit, std::memory_order_relaxed) & bit);
    }
    // A block counts once, however many threads take it: the session log tells blocks.
    if (!first) return;
    // Counted before asleep_ is looked at, as the writer sets asleep_ before it looks at the counts: one of the two sees
    // the other.
    taken_count_.fetch_add(1);
    if (asleep_.load()) wake_writer();
}

std::uint64_t BlockStore::activity() const { return taken_count_.load() + kept_count_.load() + dropped_.load() + damaged_.load(); }

void BlockStore::wake_writer() {
    std::lock_guard<std::mutex> g(lock_);
    woken_ = true;
    wake_.notify_one();
}

void BlockStore::writer_loop() {
    // Below the app's threads: this is work for when the processor has time.
    setpriority(PRIO_PROCESS, static_cast<id_t>(syscall(SYS_gettid)), 10);
    // No merge before the start has gone quiet (went_quiet): it would read and write the whole file while the app loads.
    // The counts when they last changed, and when that was: a start that has gone quiet is reported once. The first quiet
    // moment comes also to a start whose counts never moved, for the earlier logs it may have to merge.
    std::uint64_t last = 0, reported = ~std::uint64_t{0};
    auto changed = std::chrono::steady_clock::now();
    for (;;) {
        {
            std::unique_lock<std::mutex> lock(lock_);
            if (reported == last && queue_.empty()) {
                // Quiet and reported, and nothing since: asleep until keep or taken wakes it, not twice a second for the
                // life of the process. A count that moved before asleep_ was set woke nobody, so the counts are looked at
                // once more after.
                asleep_ = true;
                if (activity() == last) wake_.wait(lock, [this] { return stopping_ || woken_ || !queue_.empty(); });
                asleep_ = false;
                woken_ = false;
            } else {
                wake_.wait_for(lock, std::chrono::milliseconds(500), [this] { return stopping_ || queued_bytes_ >= kWakeBytes; });
            }
            if (stopping_) return;
        }
        writer_wakes_.fetch_add(1, std::memory_order_relaxed);
        flush();
        const std::uint64_t now = activity();
        const auto at = std::chrono::steady_clock::now();
        if (now != last) {
            last = now;
            changed = at;
        } else if (now != reported && at - changed >= options_.quiet) {
            reported = now;
            went_quiet();
        }
    }
}

void BlockStore::went_quiet() {
    merge_if_due();
    if (options_.quiet_report) options_.quiet_report(*this);
}

void BlockStore::merge_if_due() {
    // One at a time: the writer's quiet moment, and a thread that ends the process.
    std::lock_guard<std::mutex> due(due_lock_);
    flush();
    // The new blocks of the earlier starts' logs and this one's into the file now, when there are enough: the next start
    // then finds them there, without reading logs first. Logs that only say which blocks were used are no reason to write
    // the file again; they wait for a merge that has something new.
    const std::size_t own = unmerged_bytes_.load();
    if (merge_wanted_ || merge_is_worth(earlier_new_bytes_ + own, earlier_block_logs_ + (own ? 1 : 0))) {
        std::string done;
        {
            // A new log for what comes after, should anything: one that a thread ending the process (exit_group) writes
            // while this merges is not this one.
            std::lock_guard<std::mutex> writing(write_lock_);
            done = log_path_;
            if (log_state_ != -2) log_state_ = -1;
            log_path_.clear();
            log_bytes_ = 0;
        }
        merge(done);
        unmerged_bytes_ = 0;
        // The earlier logs are in the file now, or in the hands of another process's merge.
        merge_wanted_ = false;
        earlier_new_bytes_ = earlier_block_logs_ = 0;
        used_only_logs_.clear();
        // Their room is the next log's.
        log_room_ = options_.most_log_bytes;
        // Written no more, it is any merge's to take, also when this one could not (another process held the lock).
        std::lock_guard<std::mutex> writing(write_lock_);
        if (const auto it = std::find(own_logs_.begin(), own_logs_.end(), done); it != own_logs_.end()) own_logs_.erase(it);
    } else {
        prune_used_logs();
    }
}

void BlockStore::prune_used_logs() {
    // The newest few stay, beside this start's own: they tell the next merge which blocks the latest starts used. The
    // older ones go, unless a process of the id in their name is there now (it may have made one of that name since).
    if (used_only_logs_.size() < kLogsForMerge) return;
    const std::size_t old = used_only_logs_.size() - (kLogsForMerge - 1);
    for (std::size_t i = 0; i < old; ++i) {
        if (!written_by_another(used_only_logs_[i], options_.name)) unlink(used_only_logs_[i].c_str());
    }
    used_only_logs_.erase(used_only_logs_.begin(), used_only_logs_.begin() + static_cast<std::ptrdiff_t>(old));
}

void BlockStore::flush() {
    // One writer at a time: the writer's thread, and a thread that ends the process.
    std::lock_guard<std::mutex> writing(write_lock_);
    std::deque<Record> records;
    {
        // Only for taking what waits: the translating threads take this lock.
        std::lock_guard<std::mutex> g(lock_);
        records.swap(queue_);
        queued_bytes_ = 0;
    }
    // The file's blocks used since the last time, by location, in the order of the index.
    std::vector<std::uint64_t> used;
    for (std::size_t w = 0; w < used_written_.size(); ++w) {
        std::uint64_t bits = used_[w].load(std::memory_order_relaxed) & ~used_written_[w];
        used_written_[w] |= bits;
        for (; bits; bits &= bits - 1) used.push_back(index_[w * 64 + static_cast<std::size_t>(__builtin_ctzll(bits))].location);
    }
    if (records.empty() && used.empty()) return;
    const bool written = write_records(records, used);
    // Kept is what reached the log, which the next start reads; the rest is told as not kept.
    for (const Record& r : records) {
        if (r.type != kRecordBlock) continue;
        if (!written) {
            dropped_.fetch_add(1, std::memory_order_relaxed);
            continue;
        }
        kept_count_.fetch_add(1, std::memory_order_relaxed);
        kept_bytes_.fetch_add(r.bytes.size(), std::memory_order_relaxed);
        unmerged_bytes_.fetch_add(r.bytes.size(), std::memory_order_relaxed);
    }
}

bool BlockStore::write_records(const std::deque<Record>& records, const std::vector<std::uint64_t>& used) {
    if (log_state_ == -2) return false;
    std::vector<std::uint8_t> out;
    int fd = -1;
    if (log_state_ == -1) {
        // This start's log, made at its first record under a name no file has: an earlier start's log of the same process
        // id may be there, mapped by this one, and a file that is cut while mapped faults where it was.
        for (int n = 0; fd < 0; ++n) {
            const std::string path = options_.dir + "/" + options_.name + "." + std::to_string(getpid()) + "." + std::to_string(n) + ".log";
            fd = open_own(path, O_WRONLY | O_APPEND | O_CREAT | O_EXCL | kOwnFileFlags);
            if (fd >= 0) {
                log_path_ = path;
                // A merge leaves it alone while this start may write to it.
                own_logs_.push_back(path);
            } else if (errno != EEXIST || n >= 100) {
                log_state_ = -2;
                return false;
            }
        }
        log_state_ = 0;
        // Its head: magic, layout, the key and the CRC of those.
        out.assign(kLogMagic, kLogMagic + 8);
        append(out, kFormat);
        append(out, static_cast<std::uint32_t>(options_.key.size()));
        out.insert(out.end(), options_.key.begin(), options_.key.end());
        append(out, crc32c(out.data(), out.size()));
    } else {
        // Open only while writing: the cache holds no descriptor while the app runs. Something else in its place (a FIFO,
        // a link) ends the log as a missing one does.
        fd = open_own(log_path_, O_WRONLY | O_APPEND | kOwnFileFlags);
        if (fd >= 0 && !plain_file(fd)) {
            close_own(fd);
            fd = -1;
        }
        if (fd < 0) {
            log_state_ = -2;
            return false;
        }
    }
    const auto put = [&out](std::uint8_t type, std::uint64_t location, const std::uint8_t* data, std::uint32_t size) {
        append(out, size);
        out.push_back(type);
        append(out, location);
        append(out, log_record_crc(size, type, location, data));
        out.insert(out.end(), data, data + size);
    };
    for (const Record& r : records) put(r.type, r.location, r.bytes.data(), static_cast<std::uint32_t>(r.bytes.size()));
    // The used ones as distances from the one before, in records of up to 256 KB.
    std::vector<std::uint8_t> list;
    std::uint64_t before = 0;
    for (std::size_t i = 0; i < used.size(); ++i) {
        append_varint(list, used[i] - before);
        before = used[i];
        if (list.size() >= (256 << 10) || i + 1 == used.size()) {
            put(kRecordUsed, 0, list.data(), static_cast<std::uint32_t>(list.size()));
            list.clear();
            before = 0;
        }
    }
    // A full storage: what is in the log stays good up to its last whole record, and nothing more is written. Those
    // whole records are not counted as kept: what counts is what surely went in.
    const bool written = write_all(fd, out.data(), out.size());
    if (written) log_bytes_ += out.size();
    else log_state_ = -2;
    close_own(fd);
    return written;
}

void BlockStore::merge(const std::string& done) {
    // One process at a time: another one of the same name may be merging the same logs.
    const std::string lock_path = options_.dir + "/" + options_.name + ".lock";
    const int lock_fd = open_own(lock_path, O_RDWR | O_CREAT | kOwnFileFlags);
    if (lock_fd < 0) return;
    // A lock of another kind than a plain file is none: no merge, rather than one beside another process's.
    if (!plain_file(lock_fd) || flock(lock_fd, LOCK_EX | LOCK_NB) != 0) {
        close_own(lock_fd);
        return;
    }
    // What a merge that ended halfway left.
    const std::string tmp_prefix = options_.name + ".blocks.";
    if (DIR* d = opendir(options_.dir.c_str())) {
        while (const dirent* e = readdir(d)) {
            const std::string n = e->d_name;
            if (n.size() > tmp_prefix.size() + 4 && n.compare(0, tmp_prefix.size(), tmp_prefix) == 0 && n.compare(n.size() - 4, 4, ".tmp") == 0) {
                unlink((options_.dir + "/" + n).c_str());
            }
        }
        closedir(d);
    }

    // The file and the logs as they are now, which another process may have changed since this one started; but none
    // that a process still writes. The logs are listed before this start's own are looked at, under the lock that its
    // writes hold: a log this start makes after that, while this merges, is not in the list.
    const std::string path = options_.dir + "/" + options_.name + ".blocks";
    BlocksFile file(path, options_.key);
    const std::vector<std::string> found = find_logs(options_.dir, options_.name);
    std::vector<std::string> own;
    {
        std::lock_guard<std::mutex> writing(write_lock_);
        own = own_logs_;
    }
    std::vector<std::string> log_paths;
    std::vector<Mapping> logs;
    for (const std::string& log : found) {
        // This start's, but the one it is done with; and another process's.
        if (log != done && std::find(own.begin(), own.end(), log) != own.end()) continue;
        if (written_by_another(log, options_.name)) continue;
        Mapping m = map_file(log);
        if (!log_head_good(m, options_.key)) {
            unmap(m);
            unlink(log.c_str());
            continue;
        }
        log_paths.push_back(log);
        logs.push_back(m);
    }

    // Every block there is, once a location, with the merge that last found it new or used and the order of that.
    struct Item {
        std::uint64_t location;
        const std::uint8_t* bytes;
        std::uint32_t size;
        std::uint32_t generation;
        std::uint64_t order;
        std::uint32_t crc;
    };
    std::vector<Item> items;
    std::unordered_map<std::uint64_t, std::size_t> at;
    const std::uint32_t now = file.generation + 1;
    // Whether the new file would hold other blocks than the old one: a block added, replaced or dropped. A merge that
    // would only note which blocks were used writes nothing.
    bool changed = false;
    items.reserve(file.count);
    at.reserve(file.count);
    for (std::size_t i = 0; i < file.count; ++i) {
        const IndexEntry& e = file.index[i];
        // A damaged one stays out, and so does a location the index has twice.
        const std::uint8_t* bytes = file.bytes(e);
        if (!bytes || at.count(e.location)) {
            changed = true;
            continue;
        }
        // The records lie in the order in which they mattered: their place keeps it.
        at[e.location] = items.size();
        items.push_back({e.location, bytes, e.size, e.generation, e.offset, e.crc});
    }
    // The logs' blocks belong to this merge, in the order they were translated, after the file's of the same merge.
    std::uint64_t order = std::uint64_t{1} << 32;
    for (const Mapping& m : logs) {
        each_record(m, log_head_size(options_.key), [&](std::uint8_t type, std::uint64_t location, std::span<const std::uint8_t> bytes) {
            if (type == kRecordBlock && !bytes.empty()) {
                const Item item{location, bytes.data(), static_cast<std::uint32_t>(bytes.size()), now, order++, record_crc(location, bytes.data(), bytes.size())};
                if (const auto it = at.find(location); it != at.end()) {
                    Item& old = items[it->second];
                    // The very block there is already (another start kept it too): it was used, and that is all.
                    if (old.size == item.size && old.crc == item.crc && std::memcmp(old.bytes, item.bytes, item.size) == 0) {
                        if (old.generation != now) {
                            old.generation = now;
                            old.order = item.order;
                        }
                        return true;
                    }
                    // A newer translation of a location in place of the older.
                    old = item;
                } else {
                    at[location] = items.size();
                    items.push_back(item);
                }
                changed = true;
                return true;
            }
            if (type == kRecordUsed) {
                // Used: it belongs to this merge too, where it was first used.
                const std::uint8_t* p = bytes.data();
                std::uint64_t location_used = 0, distance = 0;
                while (p < bytes.data() + bytes.size() && read_varint(p, bytes.data() + bytes.size(), distance)) {
                    location_used += distance;
                    if (const auto it = at.find(location_used); it != at.end() && items[it->second].generation != now) {
                        items[it->second].generation = now;
                        items[it->second].order = order++;
                    }
                }
                return true;
            }
            return false;
        });
    }

    // The newest first, and in a merge the earliest used: a start needs those first. What has gone unused for `ages` merges,
    // and what does not fit, stays out.
    std::sort(items.begin(), items.end(), [](const Item& a, const Item& b) { return a.generation != b.generation ? a.generation > b.generation : a.order < b.order; });
    std::vector<IndexEntry> sorted;
    std::vector<std::size_t> chosen;
    sorted.reserve(items.size());
    chosen.reserve(items.size());
    std::uint64_t data_size = 0;
    // The file as a whole at most most_bytes: the header and the key, an entry of the index for each block, the blocks.
    const std::uint64_t head = align8(sizeof(Header) + options_.key.size());
    for (std::size_t i = 0; i < items.size(); ++i) {
        const Item& item = items[i];
        const std::uint64_t whole = head + (sorted.size() + 1) * sizeof(IndexEntry) + data_size + 8 + item.size;
        if (item.generation + static_cast<std::uint32_t>(options_.ages) <= now || whole > options_.most_bytes) {
            changed = true;
            continue;
        }
        sorted.push_back({item.location, static_cast<std::uint32_t>(data_size), item.size, item.crc, item.generation});
        chosen.push_back(i);
        data_size += 8 + item.size;
    }
    std::sort(sorted.begin(), sorted.end(), [](const IndexEntry& a, const IndexEntry& b) { return a.location < b.location; });

    // Nothing to add, replace or drop: the file stays as it is, and the logs are done with, though what they say of the
    // blocks that were used is lost to the ages of those blocks (a merge with nothing new is rare: see went_quiet).
    if (!changed) {
        for (const std::string& log : log_paths) unlink(log.c_str());
        unmap(file.map);
        for (Mapping& m : logs) unmap(m);
        close_own(lock_fd);
        return;
    }

    Header h{};
    std::memcpy(h.magic, kBlocksMagic, 8);
    h.format = kFormat;
    h.key_size = static_cast<std::uint32_t>(options_.key.size());
    h.index_offset = align8(sizeof(Header) + options_.key.size());
    h.count = sorted.size();
    h.data_offset = h.index_offset + sorted.size() * sizeof(IndexEntry);
    h.data_size = data_size;
    h.generation = now;
    h.header_crc = crc32c(&h, offsetof(Header, header_crc));

    // Written beside the file, then renamed: whoever opens NAME.blocks gets the old one or the new one, each whole.
    const std::string tmp = options_.dir + "/" + options_.name + ".blocks." + std::to_string(getpid()) + ".tmp";
    // A new file: whatever had the name was removed above, and anything there now is not written into.
    const int fd = open_own(tmp, O_WRONLY | O_CREAT | O_EXCL | kOwnFileFlags);
    bool ok = fd >= 0;
    std::vector<std::uint8_t> out;
    out.reserve(1 << 20);
    const auto spill = [&] {
        if (ok && !out.empty()) ok = write_all(fd, out.data(), out.size());
        out.clear();
    };
    if (ok) {
        out.insert(out.end(), reinterpret_cast<const std::uint8_t*>(&h), reinterpret_cast<const std::uint8_t*>(&h) + sizeof h);
        out.insert(out.end(), options_.key.begin(), options_.key.end());
        out.resize(h.index_offset, 0);
        const auto* first = reinterpret_cast<const std::uint8_t*>(sorted.data());
        const std::size_t index_bytes = sorted.size() * sizeof(IndexEntry);
        // The index in parts as well: for a large file it is megabytes.
        for (std::size_t done = 0; done < index_bytes;) {
            const std::size_t part = std::min<std::size_t>(index_bytes - done, 1 << 20);
            out.insert(out.end(), first + done, first + done + part);
            done += part;
            spill();
        }
        for (std::size_t i : chosen) {
            const Item& item = items[i];
            append(out, item.location);
            out.insert(out.end(), item.bytes, item.bytes + item.size);
            if (out.size() >= (1 << 20)) spill();
        }
        spill();
    }
    close_own(fd);
    if (ok && rename(tmp.c_str(), path.c_str()) == 0) {
        // What went into it: the logs are done with. The mappings of this start stay, for its own finds.
        for (const std::string& log : log_paths) unlink(log.c_str());
        merges_.fetch_add(1, std::memory_order_relaxed);
    } else {
        unlink(tmp.c_str());
    }
    unmap(file.map);
    for (Mapping& m : logs) unmap(m);
    close_own(lock_fd);
}

}  // namespace arm32
