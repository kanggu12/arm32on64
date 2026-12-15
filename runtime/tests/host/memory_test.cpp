// The guest's address space (memory.cpp): what the stats say of it, and which pages can be gone with a file's end. With host
// pages of 16 KB, as some phones have them.
#include "runtime.h"

#include <cstdarg>
#include <cstdio>
#include <cstdlib>
#include <fcntl.h>
#include <sys/mman.h>
#include <unistd.h>

namespace arm32 {
// The runtime's log, which a failing check here is told by.
void log(const char* format, ...) {
    va_list args;
    va_start(args, format);
    std::vprintf(format, args);
    va_end(args);
    std::printf("\n");
}
}  // namespace arm32

static int checks = 0, failures = 0;
static void check(const char* name, bool ok) {
    ++checks;
    if (ok) return;
    ++failures;
    std::printf("FAIL %s\n", name);
}

int main() {
    using namespace arm32;
    constexpr std::uint32_t kHost = 16384;
    Memory memory;
    if (!memory.init(kHost)) return 1;
    check("nothing is held at first", memory.held_bytes() == 0);
    const auto own = static_cast<gaddr>(memory.map(0, 4 * kHost, kProtRead | kProtWrite, false, ""));
    check("memory is held", memory.held_bytes() == 4 * kHost);

    char name[] = "/tmp/memory-XXXXXX";
    const int fd = mkstemp(name);
    unlink(name);
    if (ftruncate(fd, 64 * kHost) != 0) return 1;
    const auto file = static_cast<gaddr>(memory.map_private(0, 64 * kHost, kProtRead, false, "file", 0, fd));
    check("the pages of a file mapped private are not", memory.held_bytes() == 4 * kHost);
    const auto shared = static_cast<gaddr>(memory.map_shared(0, 64 * kHost, kProtRead, false, "file", 0, fd));
    check("nor are those of one mapped shared", memory.held_bytes() == 4 * kHost);
    check("all of it is mapped", memory.mapped_bytes() == 132 * kHost);
    // Four guest pages of memory in the place of the file's first ones: one host page.
    memory.map(file, kHost, kProtRead | kProtWrite, true, "");
    check("memory in the place of a part of the file is", memory.held_bytes() == 5 * kHost);
    // A part of a host page: the rest of a shared file's becomes memory with the same contents (detach).
    memory.unmap(shared, kPageSize);
    check("so is what is left of a page of it", memory.held_bytes() == 6 * kHost);
    memory.protect(own, 4 * kHost, 0);
    check("memory without access keeps its contents", memory.held_bytes() == 6 * kHost);
    memory.unmap(own, 4 * kHost);
    memory.unmap(file, 64 * kHost);
    memory.unmap(shared + kPageSize, 64 * kHost - kPageSize);
    check("nothing is held when all has gone", memory.held_bytes() == 0 && memory.mapped_bytes() == 0);

    // Which pages can vanish, where no file was mapped yet.
    Memory files;
    if (!files.init(kHost)) return 1;
    // A file of this process's own, opened for writing or not.
    char own_name[] = "/tmp/memory-XXXXXX";
    const int writing = mkstemp(own_name), reading = open(own_name, O_RDONLY);
    unlink(own_name);
    if (ftruncate(writing, 4 * kHost) != 0) return 1;
    const auto mapped = [&files](int file, bool with_others) {
        const std::int64_t at = with_others ? files.map_shared(0, 2 * kHost, kProtRead, false, "file", 0, file)
                                            : files.map_private(0, 2 * kHost, kProtRead, false, "file", 0, file);
        return static_cast<gaddr>(at);
    };
    const auto memory_of_its_own = static_cast<gaddr>(files.map(0, kHost, kProtRead | kProtWrite, false, ""));
    // Of the system's, and of one in memory that nobody can make shorter.
    const int system = open("/bin/sh", O_RDONLY);
    const bool system_is_ours = access("/bin/sh", W_OK) == 0;
    const int sealed = memfd_create("sealed", MFD_ALLOW_SEALING), open_ended = memfd_create("open", 0);
    if (ftruncate(sealed, 4 * kHost) != 0 || ftruncate(open_ended, 4 * kHost) != 0 || fcntl(sealed, F_ADD_SEALS, F_SEAL_SHRINK) != 0) return 1;
    for (const bool with_others : {false, true}) {
        check("a file of the system's cannot vanish", files.can_vanish(mapped(system, with_others)) == system_is_ours);
        check("nor can one that is sealed", !files.can_vanish(mapped(sealed, with_others)));
    }
    check("no page can so far", files.some_can_vanish() == system_is_ours);
    for (const bool with_others : {false, true}) {
        check("a file opened for writing can vanish", files.can_vanish(mapped(writing, with_others)));
        check("so can one that could be", files.can_vanish(mapped(reading, with_others)));
        check("and one in memory without a seal", files.can_vanish(mapped(open_ended, with_others)));
    }
    check("memory cannot", files.some_can_vanish() && !files.can_vanish(memory_of_its_own));
    const gaddr moving = mapped(writing, true);
    const auto moved = static_cast<gaddr>(files.remap(moving, 2 * kHost, 3 * kHost, true));
    check("a shared file's pages still can after a move", files.can_vanish(moved) && files.can_vanish(moved + 2 * kHost));
    files.unmap(moved, 3 * kHost);
    check("what is unmapped cannot", !files.can_vanish(moved));
    std::printf("%d checks\n%s\n", checks, failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 0;
}
