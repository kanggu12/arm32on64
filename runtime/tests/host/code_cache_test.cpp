// Checks the files of the kept translations (src/code_cache.cpp) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/code_cache_test.cpp src/code_cache.cpp -o code_cache_test && ./code_cache_test
// It makes, damages and removes files in a folder of its own under TMPDIR (or /tmp), which it removes at the end.
#include "code_cache.h"
#include "own_fds.h"

#include <algorithm>
#include <atomic>
#include <cstddef>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <dirent.h>
#include <fcntl.h>
#include <pthread.h>
#include <random>
#include <string>
#include <sys/resource.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <system_error>
#include <unistd.h>
#include <vector>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const std::string& what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what.c_str());
}

std::string g_dir;
const std::string kKey = "runtime test build 1, fastmem neon atomics";

// A block's bytes as Dynarmic would give them: anything, of a size, made from the location and a version.
std::vector<std::uint8_t> bytes_of(std::uint64_t location, int version = 0, std::size_t size = 0) {
    if (!size) size = 40 + location % 200;
    std::vector<std::uint8_t> b(size);
    for (std::size_t i = 0; i < size; ++i) b[i] = static_cast<std::uint8_t>(location * 31 + i * 7 + version * 13);
    return b;
}

bool same(std::span<const std::uint8_t> got, const std::vector<std::uint8_t>& want) {
    return got.size() == want.size() && std::memcmp(got.data(), want.data(), want.size()) == 0;
}

arm32::BlockStore::Options options(std::string key = kKey) {
    arm32::BlockStore::Options o;
    o.dir = g_dir;
    o.name = "com.example.game";
    o.key = std::move(key);
    o.threads = false;
    return o;
}

std::string path_of(const std::string& file) { return g_dir + "/" + file; }
bool exists(const std::string& file) { return access(path_of(file).c_str(), F_OK) == 0; }

std::vector<std::string> files() {
    std::vector<std::string> out;
    if (DIR* d = opendir(g_dir.c_str())) {
        while (const dirent* e = readdir(d)) {
            if (std::strcmp(e->d_name, ".") && std::strcmp(e->d_name, "..")) out.push_back(e->d_name);
        }
        closedir(d);
    }
    return out;
}

// The logs there are now.
std::vector<std::string> logs() {
    std::vector<std::string> out;
    for (const std::string& f : files()) {
        if (f.size() > 4 && f.compare(f.size() - 4, 4, ".log") == 0) out.push_back(f);
    }
    return out;
}

std::vector<std::uint8_t> read_file(const std::string& file) {
    std::vector<std::uint8_t> out;
    if (FILE* f = std::fopen(path_of(file).c_str(), "rb")) {
        int c;
        while ((c = std::fgetc(f)) != EOF) out.push_back(static_cast<std::uint8_t>(c));
        std::fclose(f);
    }
    return out;
}

void write_file(const std::string& file, const std::vector<std::uint8_t>& data) {
    if (FILE* f = std::fopen(path_of(file).c_str(), "wb")) {
        if (!data.empty()) std::fwrite(data.data(), 1, data.size(), f);
        std::fclose(f);
    }
}

void clear() {
    for (const std::string& f : files()) unlink(path_of(f).c_str());
}

// What a log takes of a run of blocks: a log is written by one store, then read and merged by the next.
void write_blocks(std::uint64_t first, std::uint64_t count, int version = 0) {
    arm32::BlockStore s(options());
    for (std::uint64_t l = first; l < first + count; ++l) s.keep(l, bytes_of(l, version));
    s.flush();
}

void crc() {
    // The check value of CRC-32C.
    check(arm32::crc32c("123456789", 9) == 0xE3069283u, "CRC-32C of 123456789");
    // In parts as at once.
    check(arm32::crc32c("56789", 5, arm32::crc32c("1234", 4)) == 0xE3069283u, "CRC-32C in two parts");
    std::vector<std::uint8_t> big(100000);
    for (std::size_t i = 0; i < big.size(); ++i) big[i] = static_cast<std::uint8_t>(i * 131 + 7);
    check(arm32::crc32c(big.data(), big.size()) == arm32::crc32c(big.data() + 3, big.size() - 3, arm32::crc32c(big.data(), 3)), "CRC-32C of a long run in parts");
}

void first_starts() {
    clear();
    {
        arm32::BlockStore s(options());
        check(s.found() == arm32::BlockStore::Found::Nothing, "an empty folder has nothing");
        check(s.find(0x1000).empty(), "nothing is found in an empty folder");
        for (std::uint64_t l = 0x1000; l < 0x1000 + 300; l += 4) s.keep(l, bytes_of(l));
        // The same again, as another thread translates them: not kept twice.
        for (std::uint64_t l = 0x1000; l < 0x1000 + 300; l += 4) s.keep(l, bytes_of(l));
        check(s.kept_count() == 0, "nothing counted as kept before it is written");
        s.flush();
        check(s.kept_count() == 75, "75 blocks kept, each once");
    }
    check(logs().size() == 1 && !exists("com.example.game.blocks"), "the first start leaves a log alone");
    {
        // The second finds them in the log, uses some, and translates others.
        arm32::BlockStore s(options());
        check(s.found() == arm32::BlockStore::Found::Blocks && s.blocks_found() == 75, "the second start finds 75 blocks in the log");
        bool all = true;
        for (std::uint64_t l = 0x1000; l < 0x1000 + 300; l += 4) all = all && same(s.find(l), bytes_of(l));
        check(all, "each block of the log as it was kept");
        check(s.find(0x1002).empty(), "no block where none was kept");
        s.taken(0x1000);
        s.keep(0x9000, bytes_of(0x9000));
        s.merge();
        check(exists("com.example.game.blocks"), "the merge writes the file");
        check(logs().empty(), "the merge removes the log it took in");
        // Still found after the merge: this start keeps what it read.
        check(same(s.find(0x1004), bytes_of(0x1004)), "a block of the merged log is still found by the start that merged it");
        s.flush();
    }
    check(logs().size() == 1, "the second start leaves its own log");
    {
        arm32::BlockStore s(options());
        check(s.blocks_found() == 76, "the third start finds 75 blocks in the file and 1 in the log");
        bool all = true;
        for (std::uint64_t l = 0x1000; l < 0x1000 + 300; l += 4) all = all && same(s.find(l), bytes_of(l));
        check(all, "each block of the file as it was kept");
        check(same(s.find(0x9000), bytes_of(0x9000)), "the block of the newer log");
        s.merge();
    }
    {
        arm32::BlockStore s(options());
        check(s.blocks_found() == 76 && logs().empty(), "the fourth start finds all 76 in the file");
        check(same(s.find(0x9000), bytes_of(0x9000)) && same(s.find(0x1000), bytes_of(0x1000)), "both kinds after two merges");
    }
}

void newer_wins() {
    clear();
    write_blocks(0x2000, 10, 0);
    { arm32::BlockStore s(options()); s.merge(); }
    // A later start translated a location again: its code had changed.
    write_blocks(0x2004, 1, 5);
    {
        arm32::BlockStore s(options());
        check(same(s.find(0x2004), bytes_of(0x2004, 5)), "the newer translation of a location, from the log, before the file's");
        check(same(s.find(0x2003), bytes_of(0x2003, 0)), "the others from the file");
        s.merge();
    }
    arm32::BlockStore s(options());
    check(same(s.find(0x2004), bytes_of(0x2004, 5)) && s.blocks_found() == 10, "the newer one alone after the merge");
}

void other_key() {
    clear();
    write_blocks(0x3000, 20);
    { arm32::BlockStore s(options()); s.merge(); }
    write_blocks(0x3100, 5);
    arm32::BlockStore s(options("runtime test build 2, fastmem neon atomics"));
    check(s.found() == arm32::BlockStore::Found::OtherKey, "a file of another build is told apart");
    check(s.find(0x3000).empty() && s.find(0x3100).empty(), "and nothing of it, or of its logs, is given");
    check(!exists("com.example.game.blocks") && logs().empty(), "the files of the other build are removed");
    // Logs alone, of another build whose key is as long: told apart too, and from a log whose head is damaged.
    write_blocks(0x3200, 5);
    {
        arm32::BlockStore t(options("runtime test build 2, fastmem neon atomics"));
        check(t.found() == arm32::BlockStore::Found::OtherKey, "a log of another build is told apart, its key as long");
    }
    write_blocks(0x3300, 5);
    {
        const std::string log = logs().at(0);
        std::vector<std::uint8_t> head = read_file(log);
        // A byte of the key: the head's CRC fails.
        head[20] ^= 1;
        write_file(log, head);
        arm32::BlockStore t(options());
        check(t.found() == arm32::BlockStore::Found::Damaged, "a log whose head fails its CRC is damaged, not another build's");
    }
}

// Every place of a file of 100 blocks damaged and cut, one at a time: each block is found as it was, or not at all.
void damage() {
    clear();
    write_blocks(0x4000, 100);
    { arm32::BlockStore s(options()); s.merge(); }
    const std::vector<std::uint8_t> whole = read_file("com.example.game.blocks");
    check(!whole.empty(), "a file to damage");
    int wrong = 0, found = 0, damaged_files = 0;
    std::mt19937 random(7);
    const auto try_file = [&](const std::vector<std::uint8_t>& file) {
        write_file("com.example.game.blocks", file);
        arm32::BlockStore s(options());
        if (s.found() == arm32::BlockStore::Found::Damaged) ++damaged_files;
        for (std::uint64_t l = 0x4000; l < 0x4000 + 100; ++l) {
            const auto got = s.find(l);
            if (got.empty()) continue;
            ++found;
            if (!same(got, bytes_of(l))) ++wrong;
        }
    };
    // Every byte of the head, the key and the index flipped; bytes of the records at random places.
    const std::size_t index_end = 64 + ((kKey.size() + 7) & ~std::size_t{7}) + 100 * 24;
    for (std::size_t at = 0; at < whole.size(); at += at < index_end ? 1 : 1 + random() % 97) {
        std::vector<std::uint8_t> file = whole;
        file[at] ^= static_cast<std::uint8_t>(1 + random() % 255);
        try_file(file);
    }
    // Cut at every length up to the records, and at some within them.
    for (std::size_t size = 0; size < whole.size(); size += size < index_end ? 7 : 1 + random() % 211) {
        try_file(std::vector<std::uint8_t>(whole.begin(), whole.begin() + static_cast<std::ptrdiff_t>(size)));
    }
    check(wrong == 0, "no damaged or cut file gives a block other than the one kept (" + std::to_string(found) + " found right)");
    check(damaged_files > 0, "damage in the head leaves the whole file out");
    // One block's record damaged: that one is not given, the others are, and the next merge leaves it out.
    {
        std::vector<std::uint8_t> file = whole;
        file[whole.size() - 3] ^= 0x40;
        write_file("com.example.game.blocks", file);
        arm32::BlockStore s(options());
        int good = 0;
        for (std::uint64_t l = 0x4000; l < 0x4000 + 100; ++l) good += same(s.find(l), bytes_of(l));
        check(good == 99 && s.damaged_count() == 1, "a damaged record is left out alone");
        s.keep(0x5000, bytes_of(0x5000));
        s.flush();
    }
    {
        arm32::BlockStore s(options());
        s.merge();
    }
    arm32::BlockStore s(options());
    check(s.blocks_found() == 100, "the merge writes the file again without the damaged record");
}

// NAME.blocks's header, as code_cache.cpp lays it out.
struct Header {
    char magic[8];
    std::uint32_t format, key_size;
    std::uint64_t index_offset, count, data_offset, data_size;
    std::uint32_t generation, header_crc;
    std::uint64_t unused;
};
static_assert(sizeof(Header) == 64);

// A file whose header passes its CRC and has the key, with the numbers given: what someone with the app's rights could
// write, as random damage does not pass the CRC.
void write_header(std::uint64_t index_offset, std::uint64_t count, std::uint64_t data_offset, std::uint64_t data_size, std::size_t file_size) {
    Header h{};
    std::memcpy(h.magic, "a32o64bk", 8);
    h.format = 1;
    h.key_size = static_cast<std::uint32_t>(kKey.size());
    h.index_offset = index_offset;
    h.count = count;
    h.data_offset = data_offset;
    h.data_size = data_size;
    h.generation = 1;
    h.header_crc = arm32::crc32c(&h, offsetof(Header, header_crc));
    std::vector<std::uint8_t> file(reinterpret_cast<const std::uint8_t*>(&h), reinterpret_cast<const std::uint8_t*>(&h) + sizeof h);
    file.insert(file.end(), kKey.begin(), kKey.end());
    // Zeros after the key, as far as the file goes.
    file.resize(std::max(file.size(), file_size), 0);
    write_file("com.example.game.blocks", file);
}

// Headers right in themselves whose numbers point outside the file or wrap when added: the start leaves the file out as
// damaged, allocates nothing by them, and gives no block.
void hostile_headers() {
    // The key's length is not a multiple of 8, so the index starts past the end of a file just as long as header and key.
    const std::uint64_t key_end = sizeof(Header) + kKey.size();
    const std::uint64_t index = (key_end + 7) & ~std::uint64_t{7};
    check(index > key_end, "the test's key leaves room before the index");
    // A count whose 24-byte entries, added to the index's place, wrap around to a small number: the place given for the
    // records then passes a bound that adds them (a 77-byte file that stopped a start, made for this key).
    std::uint64_t wrap = 0, wraps_to = 0;
    for (std::uint64_t t = 0; t < 24; ++t) {
        if ((std::uint64_t{0} - index + t) % 24 == 0) {
            wraps_to = t;
            wrap = (std::uint64_t{0} - index + t) / 24;
            break;
        }
    }
    check(index + wrap * 24 == wraps_to, "a count that wraps");
    const std::uint64_t big[] = {0, 1, 8, index, key_end, 1000, std::uint64_t{1} << 32, std::uint64_t{1} << 63, ~std::uint64_t{0}, wrap, wrap + 1};
    int cases = 0, given = 0, not_damaged = 0;
    const auto try_header = [&](std::uint64_t io, std::uint64_t count, std::uint64_t doff, std::uint64_t dsize, std::size_t size) {
        clear();
        write_header(io, count, doff, dsize, size);
        ++cases;
        arm32::BlockStore s(options());
        // A file of a header and nothing else is no good file either way.
        if (s.found() != arm32::BlockStore::Found::Damaged) ++not_damaged;
        for (std::uint64_t l = 0; l < 64; ++l) given += !s.find(l).empty();
        // The merge reads the file too.
        s.keep(0x1000, bytes_of(0x1000));
        s.flush();
        s.merge();
    };
    // That file: header and key alone, the index past its end, the count wrapping, the records where it wraps to.
    try_header(index, wrap, wraps_to, 0, key_end);
    check(not_damaged == 0 && given == 0, "a header whose count wraps past the file is damage, and gives nothing");
    // Every mix of those numbers for count, records and their size, at the index's right place, in a file of the header and
    // the key and in one somewhat longer.
    for (std::size_t size : {static_cast<std::size_t>(key_end), static_cast<std::size_t>(index + 48)}) {
        for (std::uint64_t count : big) {
            for (std::uint64_t doff : big) {
                for (std::uint64_t dsize : big) try_header(index, count, doff, dsize, size);
            }
        }
    }
    // And the index out of its place.
    for (std::uint64_t io : big) try_header(io, 1, index + 24, 0, static_cast<std::size_t>(index + 48));
    check(given == 0, "no block from " + std::to_string(cases) + " hostile headers");
    // The merges after them wrote a good file of the one block kept.
    arm32::BlockStore s(options());
    check(s.found() == arm32::BlockStore::Found::Blocks && same(s.find(0x1000), bytes_of(0x1000)), "and a good file written after them");
}

// Files under the cache's names that are no plain files: a FIFO, which an open for reading would wait at for a writer for
// ever, and a link. The start and the merge go on past them; an alarm ends the test where they would wait.
void special_files() {
    clear();
    write_blocks(0x3400, 10);
    // The file and a log as FIFOs, beside a good log.
    check(mkfifo(path_of("com.example.game.blocks").c_str(), 0600) == 0, "a FIFO for the file");
    check(mkfifo(path_of("com.example.game.77.0.log").c_str(), 0600) == 0, "a FIFO for a log");
    alarm(60);
    {
        arm32::BlockStore s(options());
        check(same(s.find(0x3400), bytes_of(0x3400)), "a start beside FIFOs reads the good log");
        s.keep(0x3500, bytes_of(0x3500));
        s.flush();
        s.merge();
    }
    {
        // The merge put a file in the FIFO's place.
        arm32::BlockStore s(options());
        check(s.found() == arm32::BlockStore::Found::Blocks && same(s.find(0x3400), bytes_of(0x3400)) && same(s.find(0x3500), bytes_of(0x3500)),
              "a merge beside FIFOs writes the file in their place");
    }
    // The lock a FIFO: no merge, and no wait.
    unlink(path_of("com.example.game.lock").c_str());
    check(mkfifo(path_of("com.example.game.lock").c_str(), 0600) == 0, "a FIFO for the lock");
    write_blocks(0x3600, 5);
    {
        const std::size_t before = logs().size();
        arm32::BlockStore s(options());
        check(same(s.find(0x3600), bytes_of(0x3600)), "a start beside a FIFO for the lock");
        s.merge();
        check(s.merge_count() == 0 && logs().size() == before, "a lock that is no file stops the merge, not the start");
    }
    unlink(path_of("com.example.game.lock").c_str());
    // The file a link to a good file elsewhere: not followed, so not read.
    { arm32::BlockStore s(options()); s.merge(); }
    rename(path_of("com.example.game.blocks").c_str(), path_of("elsewhere").c_str());
    check(symlink(path_of("elsewhere").c_str(), path_of("com.example.game.blocks").c_str()) == 0, "a link for the file");
    {
        arm32::BlockStore s(options());
        check(s.find(0x3400).empty(), "a link in the file's place is not followed");
    }
    alarm(0);
    unlink(path_of("elsewhere").c_str());
}

// What a start says it kept is what reached its log: once the log is gone (another process's merge took it, the folder
// was emptied), the blocks after are told as not written, and none of them is counted as kept.
void kept_counts() {
    clear();
    arm32::BlockStore s(options());
    for (std::uint64_t l = 0; l < 100; ++l) s.keep(0x3800 + l * 4, bytes_of(0x3800 + l * 4));
    s.flush();
    check(s.kept_count() == 100 && s.dropped_count() == 0, "100 blocks kept and written");
    clear();
    for (std::uint64_t l = 0; l < 1000; ++l) s.keep(0x9800 + l * 4, bytes_of(0x9800 + l * 4));
    s.flush();
    // And after the log has stopped, at once.
    for (std::uint64_t l = 0; l < 50; ++l) s.keep(0xf800 + l * 4, bytes_of(0xf800 + l * 4));
    s.flush();
    check(s.kept_count() == 100 && s.kept_bytes() < 100 * 240 && s.dropped_count() == 1050 && files().empty(),
          "blocks the log did not take are not counted as kept: " + std::to_string(s.kept_count()) + " kept, " + std::to_string(s.dropped_count()) + " not");
}

// A merge never takes in a log that is still written: not one of the start's own but the one it was told is done, nor one of
// another process that is there (the parent of this test stands for one), which a start also leaves when its head is not
// written yet.
void logs_still_written() {
    clear();
    write_blocks(0x3a00, 10);
    const std::string live = "com.example.game." + std::to_string(getppid()) + ".0.log";
    rename(path_of(logs().at(0)).c_str(), path_of(live).c_str());
    {
        arm32::BlockStore s(options());
        check(same(s.find(0x3a00), bytes_of(0x3a00)), "a log of a process that is there is read");
        // This start's own log, and the quiet moment that merges it as done.
        for (std::uint64_t l = 0; l < 2000; ++l) s.keep(0x3b000 + l * 4, bytes_of(0x3b000 + l * 4));
        s.went_quiet();
        check(s.merge_count() == 1 && exists(live), "the quiet merge takes the start's log in, not the other process's");
        // A second log of this start's, which a merge not told it is done leaves.
        s.keep(0x50000, bytes_of(0x50000));
        s.flush();
        const std::size_t before = logs().size();
        write_blocks(0x3d00, 5);
        s.merge();
        check(s.merge_count() == 2 && logs().size() == before, "a merge leaves the log the start still writes, and the other process's");
    }
    {
        arm32::BlockStore s(options());
        check(same(s.find(0x3d00), bytes_of(0x3d00)) && same(s.find(0x3b000), bytes_of(0x3b000)), "what was merged is in the file");
    }
    // A log of that process with no head yet, as it is between being made and written: left where it is.
    clear();
    write_file(live, {});
    { arm32::BlockStore s(options()); }
    check(exists(live), "a start leaves a log of a process that is there whose head is not written yet");
    // The same name with no process of that id is a log left by one that ended: it goes.
    const std::string gone = "com.example.game.999999999.0.log";
    rename(path_of(live).c_str(), path_of(gone).c_str());
    { arm32::BlockStore s(options()); }
    check(!exists(gone), "a headless log of a process that ended goes");
}

// The logs together take no more than their share: a start's log stops taking blocks at the room those before it left,
// and has all of it again once a merge took them in.
void log_room() {
    clear();
    arm32::BlockStore::Options o = options();
    o.most_log_bytes = 100 * 1024;
    {
        arm32::BlockStore s(o);
        for (std::uint64_t l = 0; l < 200; ++l) s.keep(0x80000 + l * 2, bytes_of(0x80000 + l * 2, 0, 1000));
        s.flush();
        check(s.kept_count() > 90 && s.kept_count() <= 100 && s.kept_count() + s.dropped_count() == 200,
              "a log takes what its room holds: " + std::to_string(s.kept_count()) + " blocks");
    }
    std::size_t total = 0;
    for (const std::string& log : logs()) total += read_file(log).size();
    check(total <= o.most_log_bytes, "the logs within their share: " + std::to_string(total) + " bytes");
    {
        arm32::BlockStore s(o);
        s.keep(0x90000, bytes_of(0x90000, 0, 1000));
        s.flush();
        check(s.kept_count() == 0 && s.dropped_count() == 1, "no room for a log beside a full one");
        // The quiet moment merges that log: its room is this start's again.
        s.went_quiet();
        s.keep(0x90004, bytes_of(0x90004, 0, 1000));
        s.flush();
        check(s.merge_count() == 1 && s.kept_count() == 1, "room again once the logs are merged");
    }
}

// The bytes of all logs there are.
std::size_t log_bytes() {
    std::size_t total = 0;
    for (const std::string& log : logs()) total += read_file(log).size();
    return total;
}

// Once a start is quiet and reported, the writer's thread sleeps until a block is kept or taken: it does not wake twice a
// second for the life of the process.
void writer_sleeps() {
    clear();
    write_blocks(0xe000, 100);
    { arm32::BlockStore s(options()); s.merge(); }
    std::atomic<int> reports{0};
    arm32::BlockStore::Options o = options();
    o.threads = true;
    o.quiet = std::chrono::milliseconds(300);
    o.quiet_report = [&](const arm32::BlockStore&) { ++reports; };
    arm32::BlockStore s(o);
    s.keep(0xe800, bytes_of(0xe800));
    usleep(1500 * 1000);
    const std::uint64_t wakes = s.writer_wakes();
    usleep(2000 * 1000);
    check(reports == 1 && s.writer_wakes() <= wakes + 1, "asleep once quiet: woke " + std::to_string(s.writer_wakes() - wakes) + " times in 2 s");
    // A block kept wakes it: written, and reported once quiet again.
    s.keep(0xe900, bytes_of(0xe900));
    usleep(1500 * 1000);
    check(s.kept_count() == 2 && reports == 2, "a block kept wakes it");
    // So does a block taken: which of the file's blocks were used reaches the log.
    const std::size_t before = log_bytes();
    check(same(s.find(0xe010), bytes_of(0xe010)), "a block of the file");
    s.taken(0xe010);
    usleep(1500 * 1000);
    check(reports == 3 && log_bytes() > before, "a block taken wakes it");
}

// The table of the blocks a start kept, which keeps a block from being kept twice, has a most however many are kept:
// beyond it a block is kept without a record. Those recorded are kept once, and another translation of one is kept.
void kept_table() {
    clear();
    arm32::BlockStore::Options o = options();
    o.most_log_bytes = std::size_t{256} << 20;
    arm32::BlockStore s(o);
    const std::uint64_t n = 1200000;
    for (std::uint64_t l = 0; l < n; ++l) {
        s.keep(0x1000000 + l * 4, {static_cast<std::uint8_t>(l), 1});
        if (l % 100000 == 99999) s.flush();
    }
    s.flush();
    check(s.kept_count() == n && s.dropped_count() == 0, "1200000 blocks kept");
    check(s.kept_table_bytes() <= (std::size_t{8} << 20), "the table of them at most 8 MB: " + std::to_string(s.kept_table_bytes()) + " bytes");
    s.keep(0x1000000, {0, 1});
    s.flush();
    check(s.kept_count() == n, "one of the first again is not kept twice");
    s.keep(0x1000000, {9, 1});
    s.flush();
    check(s.kept_count() == n + 1, "another translation of it is kept");
    clear();
}

// A block counts as used once however many threads take it, the file's and a log's alike: the session log tells blocks.
void taken_counts() {
    clear();
    write_blocks(0x3e00, 10);
    { arm32::BlockStore s(options()); s.merge(); }
    write_blocks(0x3f00, 10);
    arm32::BlockStore s(options());
    for (int thread = 0; thread < 4; ++thread) {
        for (std::uint64_t l : {0x3e00, 0x3e01, 0x3f00}) {
            if (!s.find(l).empty()) s.taken(l);
        }
    }
    check(s.taken_count() == 3, "three blocks taken by four threads count three: " + std::to_string(s.taken_count()));
}

// The file's (inode) number, which a rewrite changes.
ino_t file_number() {
    struct stat st {};
    return stat(path_of("com.example.game.blocks").c_str(), &st) == 0 ? st.st_ino : 0;
}

// Starts that only use blocks of the file write the file no more: their logs wait for a merge with something new, the
// newest seven of them beside the start's own. Eight logs with new blocks, or enough new, are merged at the quiet moment.
void merges_with_something_new() {
    clear();
    write_blocks(0x60000, 2000);
    { arm32::BlockStore s(options()); s.merge(); }
    const ino_t first = file_number();
    bool kept = true, few = true;
    for (int start = 0; start < 12; ++start) {
        arm32::BlockStore s(options());
        for (std::uint64_t l = 0; l < 2000; l += 3) {
            if (!s.find(0x60000 + l).empty()) s.taken(0x60000 + l);
        }
        s.went_quiet();
        kept = kept && s.merge_count() == 0 && file_number() == first;
        few = few && logs().size() <= 8;
    }
    check(kept, "starts that only use blocks write the file no more");
    check(few && logs().size() == 8, "the logs of what they used stay, eight of them at most");
    // A merge with nothing new to put in leaves the file as it is too, and is done with those logs.
    {
        arm32::BlockStore s(options());
        s.merge();
        check(s.merge_count() == 0 && file_number() == first && logs().empty(), "a merge with nothing new writes nothing");
    }
    // Eight logs of a few new blocks each: merged when the start that finds them has gone quiet.
    for (int start = 0; start < 8; ++start) write_blocks(0x70000 + static_cast<std::uint64_t>(start) * 16, 2);
    {
        arm32::BlockStore s(options());
        check(file_number() == first, "not at the start");
        s.went_quiet();
        check(s.merge_count() == 1 && file_number() != first && logs().empty(), "eight logs of new blocks merged at the quiet moment");
    }
    arm32::BlockStore s(options());
    check(same(s.find(0x70000 + 7 * 16), bytes_of(0x70000 + 7 * 16)) && same(s.find(0x60000), bytes_of(0x60000)), "with all their blocks");
}

// A log cut within a record, or damaged in one: the records before it count, none after.
void damaged_log() {
    clear();
    write_blocks(0x6000, 50);
    const std::string log = logs().at(0);
    const std::vector<std::uint8_t> whole = read_file(log);
    int wrong = 0;
    std::size_t last_count = 0;
    bool grows = true;
    for (std::size_t size = 0; size <= whole.size(); size += 1 + size % 13) {
        write_file(log, std::vector<std::uint8_t>(whole.begin(), whole.begin() + static_cast<std::ptrdiff_t>(size)));
        arm32::BlockStore s(options());
        std::size_t count = 0;
        for (std::uint64_t l = 0x6000; l < 0x6000 + 50; ++l) {
            const auto got = s.find(l);
            if (got.empty()) continue;
            ++count;
            if (!same(got, bytes_of(l))) ++wrong;
        }
        grows = grows && count >= last_count;
        last_count = count;
        // The store removes a log whose head is damaged: it is written again for the next length.
        if (!exists(log)) write_file(log, whole);
    }
    check(wrong == 0 && grows && last_count == 50, "a cut log gives the whole records before the cut, the uncut one all 50");
    std::vector<std::uint8_t> flipped = whole;
    flipped[whole.size() / 2] ^= 0x10;
    write_file(log, flipped);
    arm32::BlockStore s(options());
    std::size_t count = 0;
    for (std::uint64_t l = 0x6000; l < 0x6000 + 50; ++l) {
        const auto got = s.find(l);
        if (got.empty()) continue;
        count += same(got, bytes_of(l));
        wrong += !same(got, bytes_of(l));
    }
    check(wrong == 0 && count > 0 && count < 50, "a damaged log record ends what is read of it there");
}

void size_and_age() {
    clear();
    // 200 blocks of 1000 bytes and a limit of 100 KB: the first ones translated stay.
    {
        arm32::BlockStore s(options());
        for (std::uint64_t l = 0; l < 200; ++l) s.keep(0x7000 + l, bytes_of(0x7000 + l, 0, 1000));
        s.flush();
    }
    arm32::BlockStore::Options small = options();
    small.most_bytes = 100 * 1024;
    {
        arm32::BlockStore s(small);
        s.merge();
    }
    struct stat st {};
    stat(path_of("com.example.game.blocks").c_str(), &st);
    // The whole file, its header and index too, within the limit.
    check(st.st_size > 0 && static_cast<std::size_t>(st.st_size) <= small.most_bytes, "the file within its limit: " + std::to_string(st.st_size) + " bytes");
    {
        arm32::BlockStore s(small);
        check(s.blocks_found() > 90 && s.blocks_found() < 100, "the file holds what fits: " + std::to_string(s.blocks_found()) + " blocks");
        check(!s.find(0x7000).empty() && s.find(0x7000 + 199).empty(), "the blocks translated first are the ones kept");
    }
    // Blocks that no start uses go after `ages` merges; one that is used stays.
    clear();
    write_blocks(0x8000, 10);
    arm32::BlockStore::Options o = options();
    o.ages = 3;
    for (int merge = 0; merge < 5; ++merge) {
        arm32::BlockStore s(o);
        if (merge > 0) s.taken(0x8000);
        // Something new each time, for there to be a log to merge.
        s.keep(0x8100 + static_cast<std::uint64_t>(merge), bytes_of(0x8100));
        s.merge();
        s.flush();
    }
    arm32::BlockStore s(o);
    check(!s.find(0x8000).empty(), "a block used at every start stays");
    check(s.find(0x8005).empty(), "a block not used for three merges goes");
}

// A start that has gone quiet merges its own log when it added enough, and the next start reads no log.
void quiet_merge() {
    clear();
    {
        arm32::BlockStore s(options());
        for (std::uint64_t l = 0; l < 2000; ++l) s.keep(0xd000 + l * 4, bytes_of(0xd000 + l * 4));
        s.went_quiet();
        check(s.merge_count() == 1 && exists("com.example.game.blocks") && logs().empty(), "the quiet start merged its own log");
        // What comes after goes to a new log.
        s.keep(0x20000, bytes_of(0x20000));
        s.flush();
        check(logs().size() == 1, "a new log after the merge");
    }
    {
        arm32::BlockStore s(options());
        check(s.blocks_found() == 2001 && same(s.find(0xd000), bytes_of(0xd000)) && same(s.find(0x20000), bytes_of(0x20000)), "the next start finds all");
        // Too little that is new for a merge: the file stays as it was.
        s.keep(0x20004, bytes_of(0x20004));
        s.went_quiet();
        check(s.merge_count() == 0, "no merge for one block");
    }
    // Logs too large to read at the start are merged, not read; the start after finds their blocks in the file.
    arm32::BlockStore::Options o = options();
    o.most_log_bytes = 100;
    {
        arm32::BlockStore s(o);
        check(s.find(0x20000).empty() && same(s.find(0xd000), bytes_of(0xd000)), "logs too large are not read at the start");
        s.merge();
    }
    arm32::BlockStore s(o);
    check(logs().empty() && same(s.find(0x20000), bytes_of(0x20000)) && same(s.find(0x20004), bytes_of(0x20004)), "but merged into the file");
}

// Which blocks a start used is told by location, so it counts also when another start has rewritten the file meanwhile.
void used_across_merges() {
    clear();
    write_blocks(0xf000, 10);
    arm32::BlockStore::Options o = options();
    o.ages = 2;
    { arm32::BlockStore s(o); s.merge(); }  // the file, made by merge 1
    {
        arm32::BlockStore first(o);
        first.taken(0xf000);
        {
            // Another start of the same app merges in between: merge 2.
            write_blocks(0xf100, 1);
            arm32::BlockStore second(o);
            second.merge();
        }
        first.flush();
    }
    // Merge 3: 0xf000 was used, the others of the file not since merge 1.
    { arm32::BlockStore s(o); s.merge(); }
    arm32::BlockStore s(o);
    check(!s.find(0xf000).empty(), "a block used is kept, though the file it was used from was replaced");
    check(s.find(0xf001).empty() && !s.find(0xf100).empty(), "the unused ones of two merges ago go, the newer one stays");
}

// The cache holds no descriptor while the app runs, and none it holds is a low number.
void descriptors() {
    clear();
    const auto open_count = [] {
        int n = 0;
        if (DIR* d = opendir("/proc/self/fd")) {
            while (readdir(d)) ++n;
            closedir(d);
        }
        return n;
    };
    const int before = open_count();
    arm32::BlockStore s(options());
    for (std::uint64_t l = 0; l < 100; ++l) s.keep(0x30000 + l, bytes_of(0x30000 + l));
    s.flush();
    s.merge();
    s.keep(0x40000, bytes_of(0x40000));
    s.flush();
    bool none = true;
    for (int fd = 0; fd < 1024; ++fd) none = none && !arm32::is_own_fd(fd);
    check(none && open_count() == before, "no descriptor held between writes");
}

// A log left by an earlier process of the same id as this one: this start writes beside it, and both count.
void same_process_id() {
    clear();
    write_blocks(0xb000, 30);
    const std::string mine = "com.example.game." + std::to_string(getpid()) + ".0.log";
    rename(path_of(logs().at(0)).c_str(), path_of(mine).c_str());
    {
        arm32::BlockStore s(options());
        check(s.blocks_found() == 30, "the leftover log is read");
        s.keep(0xc000, bytes_of(0xc000));
        s.flush();
        // The leftover's blocks are still there to read: its file was not cut.
        check(same(s.find(0xb010), bytes_of(0xb010)), "a block of the leftover log after this start wrote its own");
    }
    check(logs().size() == 2, "this start's log is another file");
    arm32::BlockStore s(options());
    check(same(s.find(0xb000), bytes_of(0xb000)) && same(s.find(0xc000), bytes_of(0xc000)), "both logs read by the next start");
}

void writer_thread() {
    clear();
    int reports = 0;
    std::uint64_t reported_kept = 0;
    {
        arm32::BlockStore::Options o = options();
        o.threads = true;
        o.quiet = std::chrono::milliseconds(300);
        o.quiet_report = [&](const arm32::BlockStore& s) {
            ++reports;
            reported_kept = s.kept_count();
        };
        arm32::BlockStore s(o);
        for (std::uint64_t l = 0; l < 5000; ++l) s.keep(0xa000 + l * 4, bytes_of(0xa000 + l * 4));
        // Quiet for long enough to be reported once, and only once.
        usleep(2000 * 1000);
    }
    check(reports == 1 && reported_kept == 5000, "one report when the start went quiet, with what it kept");
    {
        arm32::BlockStore::Options o = options();
        o.threads = true;
        o.quiet = std::chrono::milliseconds(300);
        arm32::BlockStore s(o);
        bool all = true;
        for (std::uint64_t l = 0; l < 5000; ++l) all = all && same(s.find(0xa000 + l * 4), bytes_of(0xa000 + l * 4));
        check(all, "5000 blocks written by the writer's thread, found by the next start");
    }
    // A log worth merging, of a start that ended before it went quiet: not merged while the next start starts, but once
    // that start has gone quiet.
    clear();
    write_blocks(0xa000, 5000);
    {
        arm32::BlockStore::Options o = options();
        o.threads = true;
        o.quiet = std::chrono::milliseconds(300);
        arm32::BlockStore s(o);
        usleep(100 * 1000);
        check(!exists("com.example.game.blocks"), "no merge at the start");
        usleep(1500 * 1000);
        check(exists("com.example.game.blocks") && logs().empty(), "the writer's thread merges the earlier log when the start has gone quiet");
    }
}

// Whether a file of the test's folder is mapped in this process.
bool folder_mapped() {
    FILE* f = std::fopen("/proc/self/maps", "r");
    if (!f) return true;
    char line[4096];
    bool mapped = false;
    while (std::fgets(line, sizeof line, f)) mapped = mapped || std::strstr(line, g_dir.c_str()) != nullptr;
    std::fclose(f);
    return mapped;
}

// The writer's thread cannot be made, as in an app at its most threads or without memory for a stack: the store is not
// made, the caller hears why (the runtime then starts without the cache), the files it had mapped are let go, and the
// folder stays as it was for the next start. In a process of its own whose address space has no room for a thread's
// stack, a limit that holds for every user, the superuser too.
void no_thread() {
    clear();
    write_blocks(0xd000, 40);
    { arm32::BlockStore s(options()); s.merge(); }
    // A log beside the file, so that both kinds are mapped.
    write_blocks(0xe000, 10);
    const std::vector<std::string> before = files();
    std::fflush(stdout);
    const pid_t child = fork();
    if (child == 0) {
        // What the address space is now, and a megabyte more: room for the store's tables and maps, none for a stack.
        long size_kb = 0;
        if (FILE* f = std::fopen("/proc/self/status", "r")) {
            char line[256];
            while (std::fgets(line, sizeof line, f)) {
                if (std::strncmp(line, "VmSize:", 7) == 0) size_kb = std::strtol(line + 7, nullptr, 10);
            }
            std::fclose(f);
        }
        const rlimit most{static_cast<rlim_t>(size_kb) * 1024 + (1 << 20), static_cast<rlim_t>(size_kb) * 1024 + (1 << 20)};
        if (size_kb <= 0 || setrlimit(RLIMIT_AS, &most) != 0) _exit(2);
        // A thread made all the same: the limit cannot be had here, and the case is left out.
        pthread_t t;
        if (pthread_create(&t, nullptr, [](void*) -> void* { return nullptr; }, nullptr) == 0) {
            pthread_join(t, nullptr);
            _exit(2);
        }
        int code = 0;
        try {
            arm32::BlockStore::Options o = options();
            o.threads = true;
            arm32::BlockStore s(o);
            code = 3;
        } catch (const std::system_error&) {
            code = folder_mapped() ? 4 : 0;
        } catch (...) {
            code = 5;
        }
        _exit(code);
    }
    int status = 0;
    const int code = child > 0 && waitpid(child, &status, 0) == child && WIFEXITED(status) ? WEXITSTATUS(status) : -1;
    if (code == 2) {
        std::printf("skipped: a thread could be made under the address space limit here\n");
        return;
    }
    check(code != 3 && code != 5 && code != -1, "a store whose thread cannot be made is not made, and says why (" + std::to_string(code) + ")");
    check(code != 4, "the files it mapped are let go with it");
    std::vector<std::string> after = files();
    check(after == before, "the folder as it was: nothing made, nothing removed");
    arm32::BlockStore s(options());
    check(s.blocks_found() == 50 && same(s.find(0xd000), bytes_of(0xd000)) && same(s.find(0xe000), bytes_of(0xe000)),
          "the next start, with its thread, finds every block");
}

}  // namespace

int main() {
    const char* tmp = std::getenv("TMPDIR");
    std::string pattern = std::string(tmp && *tmp ? tmp : "/tmp") + "/code_cache_test.XXXXXX";
    std::vector<char> name(pattern.begin(), pattern.end());
    name.push_back('\0');
    if (!mkdtemp(name.data())) {
        std::printf("no folder for the test\n");
        return 1;
    }
    // The store's own folder, which it makes itself.
    const std::string top = name.data();
    g_dir = top + "/arm32on64";
    crc();
    // First, while this process has made no thread: the C library keeps the stacks of ended ones for new threads, which
    // would need no room then.
    no_thread();
    first_starts();
    newer_wins();
    other_key();
    damage();
    hostile_headers();
    special_files();
    kept_counts();
    logs_still_written();
    damaged_log();
    size_and_age();
    same_process_id();
    descriptors();
    quiet_merge();
    merges_with_something_new();
    log_room();
    writer_sleeps();
    kept_table();
    taken_counts();
    used_across_merges();
    writer_thread();
    clear();
    rmdir(g_dir.c_str());
    rmdir(top.c_str());
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures != 0;
}
