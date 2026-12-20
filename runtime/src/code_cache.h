// Translated blocks kept from one start of an app for the next (codecache=on): the files, and what is kept in them.
//
// One cache per process name, in a folder that Android empties when the app or the system is updated and that backups
// leave out (the app's code_cache). Its files:
//   NAME.blocks       the blocks of the earlier starts: a header with the key, an index sorted by location, the blocks
//   NAME.PID.N.log    what a start added: the blocks it translated that the file did not have, and which of the file's
//                     blocks it used
//   NAME.lock         taken while the logs are merged into NAME.blocks
// A start reads NAME.blocks and the logs before it, and writes a log of its own as it goes, on a thread of its own. When
// enough is new, that thread merges the logs into a new NAME.blocks, written beside it and renamed, so that the file is
// always whole. Every block carries a CRC-32C over its location and bytes, and the header one over itself: a block that
// fails its CRC is never given out, a file whose header fails it is left out whole, and so is a file of another key. The key
// names the runtime's build and every setting that changes a translation. No file is changed in place: a start maps them,
// and a mapped file that is cut faults where it was. A descriptor is held only while a log is written and while the logs are
// merged, and the guest cannot close it then (own_fds.h).
//
// No Dynarmic here, so that the host tests build it alone; thread.cpp hands the blocks to Dynarmic.
#pragma once

#include <atomic>
#include <chrono>
#include <condition_variable>
#include <cstddef>
#include <cstdint>
#include <deque>
#include <functional>
#include <memory>
#include <mutex>
#include <span>
#include <string>
#include <thread>
#include <unordered_map>
#include <vector>

namespace arm32 {

// CRC-32C (Castagnoli) of bytes, continuing from `crc` (0 to start).
std::uint32_t crc32c(const void* data, std::size_t size, std::uint32_t crc = 0);

class BlockStore {
public:
    struct Options {
        std::string dir;                    // the folder of the files, made when missing
        std::string name;                   // the process's name, as the files start
        std::string key;                    // what the blocks are good for: another key, and they are not given out
        std::size_t most_bytes = 256 << 20;     // the most that NAME.blocks is, its header and index included
        int ages = 8;                           // a block that so many merges in a row found unused goes
        std::size_t most_log_bytes = 64 << 20;  // the most the logs are together: a start's log takes no block beyond,
                                                // and a start reads them all (more, as two processes can write, it
                                                // does not read, but merges)
        bool threads = true;                // a thread of its own merges and writes; without (tests), the calls below do
        // Called on that thread when nothing was found, used or kept for `quiet` after something was: the start is
        // done, or a part of the app is, and the counts say how it went.
        std::function<void(const BlockStore&)> quiet_report;
        std::chrono::milliseconds quiet{10000};
    };

    // What a start found, for the session log.
    enum class Found { Nothing, Blocks, OtherKey, Damaged, NoFolder };

    // Throws std::system_error when its thread cannot be made (too many threads, or no memory for a stack), and
    // std::bad_alloc without memory for its tables; it then holds nothing open, and the caller goes on without a store.
    explicit BlockStore(Options options);
    ~BlockStore();
    BlockStore(const BlockStore&) = delete;
    BlockStore& operator=(const BlockStore&) = delete;

    // The bytes of the block of a location, the newest there is, or none. They stay readable as long as this object lives.
    std::span<const std::uint8_t> find(std::uint64_t location);
    // A block translated in this start, written to the log. The bytes are the block's whole description: find gives them
    // back as they were.
    void keep(std::uint64_t location, std::vector<std::uint8_t>&& bytes);
    // A block that find gave was used: it stays for the next merges, and counts once however many threads take it.
    void taken(std::uint64_t location);

    // The work of the thread, for tests without it: what is queued into the log; the logs into a new NAME.blocks; and what
    // is done when the start has gone quiet, which merges this start's own log too when it added enough.
    void flush();
    // `done`: a log of this start's that it writes no more and the merge takes in, as the others of this start are not.
    void merge(const std::string& done = "");
    void went_quiet();
    // What the quiet moment does with the files, without its report: writes what waits, merges the logs when that is
    // worth it, else lets go of old logs that only say which blocks were used. For a process that ends before it goes quiet
    // (the command-line runner's programs) too.
    void merge_if_due();

    Found found() const { return found_; }
    std::size_t blocks_found() const { return blocks_found_; }
    std::size_t bytes_found() const { return bytes_found_; }
    std::uint64_t taken_count() const { return taken_count_.load(); }
    std::uint64_t kept_count() const { return kept_count_.load(); }
    std::uint64_t kept_bytes() const { return kept_bytes_.load(); }
    std::uint64_t damaged_count() const { return damaged_.load(); }
    std::uint64_t dropped_count() const { return dropped_.load(); }
    std::uint64_t merge_count() const { return merges_.load(); }
    // How often the writer's thread woke, for the tests: it sleeps when there is nothing to write.
    std::uint64_t writer_wakes() const { return writer_wakes_.load(); }
    // The memory of the table of blocks kept, for the tests: it has a most.
    std::size_t kept_table_bytes() const { return kept_table_bytes_.load(); }

    struct Mapping {
        const std::uint8_t* data = nullptr;
        std::size_t size = 0;
    };
    struct Header;
    struct IndexEntry;

private:
    struct Record {
        std::uint8_t type;
        std::uint64_t location;
        std::vector<std::uint8_t> bytes;
    };

    void open_blocks();
    void open_logs();
    bool merge_is_worth(std::size_t new_bytes, std::size_t logs) const;
    void prune_used_logs();
    void writer_loop();
    // What moves while the start is busy: blocks taken, kept, not written, damaged.
    std::uint64_t activity() const;
    void wake_writer();
    // True when all of it went into the log.
    bool write_records(const std::deque<Record>& records, const std::vector<std::uint64_t>& used);

    const Options options_;
    Found found_ = Found::Nothing;
    std::size_t blocks_found_ = 0, bytes_found_ = 0;

    // NAME.blocks as it was at the start, and its index; the earlier logs and the blocks in them. Nothing changes them
    // after the constructor, so find reads them without a lock.
    Mapping blocks_;
    const IndexEntry* index_ = nullptr;
    std::size_t index_count_ = 0;
    std::size_t data_size_ = 0;
    std::vector<Mapping> logs_;
    struct Logged {
        std::span<const std::uint8_t> bytes;
        std::size_t bit;  // its bit in logged_used_
    };
    std::unordered_map<std::uint64_t, Logged> logged_;
    // Which of the logs' blocks this start used, a bit each, set by any thread: each counted once.
    std::unique_ptr<std::atomic<std::uint64_t>[]> logged_used_;
    // Which of the file's blocks this start used, a bit each, set by any thread; and those already written to the log.
    std::unique_ptr<std::atomic<std::uint64_t>[]> used_;
    std::vector<std::uint64_t> used_written_;

    // What waits to be written to this start's log, and the log. write_lock_ is held while writing, lock_ while queuing.
    std::mutex write_lock_;
    std::mutex lock_;
    // Held through merge_if_due, whose state (merge_wanted_, the earlier logs') is the writer's and an ending thread's.
    std::mutex due_lock_;
    std::condition_variable wake_;
    std::deque<Record> queue_;
    std::size_t queued_bytes_ = 0;
    // The blocks kept in this start, each by a key of its location and the CRC of its bytes: a slot of 8 bytes each, 0 when
    // empty; at most kMostKeptSlots of them (code_cache.cpp). Under lock_.
    std::vector<std::uint64_t> kept_slots_;
    std::size_t kept_used_ = 0;
    bool merge_wanted_ = false, stopping_ = false;
    // The writer sleeps without a time when the start is quiet and reported (asleep_, read without the lock by taken and
    // keep); woken_ is set by a take that wakes it.
    std::atomic<bool> asleep_{false};
    bool woken_ = false;
    // What the earlier logs that this start read hold for a merge: the bytes of their blocks, how many have blocks, and
    // the names of those that only say which blocks were used, oldest first. Under due_lock_ after the constructor.
    std::size_t earlier_new_bytes_ = 0, earlier_block_logs_ = 0;
    std::vector<std::string> used_only_logs_;
    // This start's log, opened for each write: -1 before the first, -2 once it took no more. Written under write_lock_,
    // read by keep on any thread.
    std::atomic<int> log_state_{-1};
    std::string log_path_;
    // Every log this start made: a merge takes none of them in but the one it is told is done. Under write_lock_.
    std::vector<std::string> own_logs_;
    // What the log holds: the writer adds to it, keep looks at it. And what it may hold: the room the logs that were
    // there at the start left, and all of it once a merge took them in.
    std::atomic<std::size_t> log_bytes_{0};
    std::atomic<std::size_t> log_room_{0};
    std::atomic<std::size_t> kept_table_bytes_{4096 * sizeof(std::uint64_t)};
    // What this start kept since its last merge.
    std::atomic<std::size_t> unmerged_bytes_{0};
    std::thread writer_;

    std::atomic<std::uint64_t> taken_count_{0}, kept_count_{0}, kept_bytes_{0}, damaged_{0}, dropped_{0}, merges_{0}, writer_wakes_{0};
};

}  // namespace arm32
