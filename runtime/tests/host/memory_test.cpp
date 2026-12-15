// The guest's address space (memory.cpp): what the stats say of it. With host pages of 16 KB, as some phones have them.
#include "runtime.h"

#include <cstdarg>
#include <cstdio>
#include <cstdlib>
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
    std::printf("%d checks\n%s\n", checks, failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 0;
}
