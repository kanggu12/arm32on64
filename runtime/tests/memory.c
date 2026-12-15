// Memory system calls at their edges: mprotect of no bytes, mremap growing the start of a larger
// mapping, madvise(MADV_DONTNEED) on anonymous and on file memory, mincore over a hole, files mapped
// shared, whose mapping must be the file both ways, also from places that are no multiple of 16 KB, files mapped at a
// fixed address beside other memory, what is mapped, replaced and unmapped in any order, where mmap puts a mapping whose hint is below the lowest guest address the runtime
// hands out, the heap's break growing and shrinking, and what the runtime's own tables of these pages take.
// Prints one line per check.
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <pthread.h>
#include <sched.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#include <unistd.h>

static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

enum { kPage = 4096 };

// True when every page of [p, p + len) lies inside some line of /proc/self/maps (up to 64 pages).
static int listed(uintptr_t p, size_t len) {
    FILE* f = fopen("/proc/self/maps", "r");
    if (!f) return 0;
    size_t pages = len / kPage;
    char seen[64] = {0};
    char line[512];
    while (fgets(line, sizeof line, f)) {
        unsigned long lo, hi;
        if (sscanf(line, "%lx-%lx", &lo, &hi) != 2) continue;
        for (size_t i = 0; i < pages && i < 64; i++) {
            uintptr_t a = p + i * kPage;
            if (a >= lo && a < hi) seen[i] = 1;
        }
    }
    fclose(f);
    for (size_t i = 0; i < pages && i < 64; i++) {
        if (!seen[i]) return 0;
    }
    return 1;
}

// The permissions /proc/self/maps lists for the page at p ("rw-p" and the like), or "" when no line holds it.
static void perms_at(uintptr_t p, char out[5]) {
    out[0] = 0;
    FILE* f = fopen("/proc/self/maps", "r");
    if (!f) return;
    char line[512];
    while (fgets(line, sizeof line, f)) {
        unsigned long lo, hi;
        char perms[5];
        // Only the line whose range holds the page.
        if (sscanf(line, "%lx-%lx %4s", &lo, &hi, perms) == 3 && p >= lo && p < hi) memcpy(out, perms, 5);
    }
    fclose(f);
}

// The program break as the kernel's brk call sets it, without the C library's own bookkeeping in between.
static uintptr_t set_break(uintptr_t to) {
    return (uintptr_t)syscall(SYS_brk, to);
}

// The heap's break grows into free pages only: a page without access, as a guard right above the heap, is not free.
static void heap_guard(void) {
    const uintptr_t start = set_break(0);
    // The first whole page the heap may take.
    const uintptr_t top = (start + kPage - 1) & ~(uintptr_t)(kPage - 1);
    char* guard = mmap((void*)top, kPage, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    const uintptr_t over = set_break(top + kPage);
    char perms[5];
    perms_at(top, perms);
    CHECK("brk does not grow over a page without access", guard == (char*)top && over == start && !strcmp(perms, "---p"));
    munmap(guard, kPage);
}

// The heap's break shrinks too: the pages above it go back, and it never goes below where it started.
static void heap_shrink(void) {
    const uintptr_t start = set_break(0);
    // The first whole page the heap may take.
    const uintptr_t top = (start + kPage - 1) & ~(uintptr_t)(kPage - 1);
    const uintptr_t up = set_break(top + 2 * kPage);
    CHECK("brk grows the heap by two pages", up == top + 2 * kPage && listed(top, 2 * kPage));
    if (up != top + 2 * kPage) return;
    memset((void*)top, 'H', 2 * kPage);
    const uintptr_t down = set_break(top + kPage);
    char perms[5];
    perms_at(top + kPage, perms);
    CHECK("brk shrinks it, and the page above goes", down == top + kPage && perms[0] == 0 && ((char*)top)[0] == 'H');
    // Grown again, the page that went reads as new memory.
    const uintptr_t again = set_break(top + 2 * kPage);
    CHECK("grown again, the page given back reads as zero", again == top + 2 * kPage && ((char*)top)[kPage] == 0 && ((char*)top)[0] == 'H');
    // Below where it started it does not go: the break stays.
    CHECK("brk below its start keeps the break", set_break(start - kPage) == top + 2 * kPage);
    const uintptr_t back = set_break(start);
    perms_at(top, perms);
    CHECK("brk back to its start, the heap's pages gone", back == start && perms[0] == 0);
}

// The process's resident memory in bytes, as /proc/self/statm counts it.
static long resident(void) {
    FILE* f = fopen("/proc/self/statm", "r");
    long size = 0, rss = 0;
    if (f) {
        if (fscanf(f, "%ld %ld", &size, &rss) != 2) rss = 0;
        fclose(f);
    }
    return rss * sysconf(_SC_PAGESIZE);
}

// The memory of the whole process that no file has the contents of, in KB. By this name the file is the kernel's own.
static long anonymous(void) {
    FILE* f = fopen("/proc/self/../self/status", "r");
    long kb = -1;
    char line[256];
    while (f && kb < 0 && fgets(line, sizeof line, f)) sscanf(line, "RssAnon: %ld kB", &kb);
    if (f) fclose(f);
    return kb;
}

// The large mappings of the whole process that are memory and all of it resident, in KB: at its start the program has
// touched none of that size, and the runtime's tables have an entry for every page a 32-bit program can have. The heap is
// left out: what the translator notes of the code it has run fills it, and no table is there.
static long all_resident(void) {
    // By this name the file is the kernel's own, with the runtime's mappings; /proc/self/smaps is the program's.
    FILE* f = fopen("/proc/self/../self/smaps", "r");
    if (!f) return -1;
    long found = 0, size = 0;
    int memory = 0;
    char line[512];
    while (fgets(line, sizeof line, f)) {
        unsigned long long lo, hi;
        char perms[5], path[7] = "";
        long kb;
        if (sscanf(line, "%llx-%llx %4s %*s %*s %*s %6s", &lo, &hi, perms, path) >= 3) {
            // Memory has no name, or one in brackets.
            size = (long)((hi - lo) >> 10);
            memory = perms[1] == 'w' && path[0] != '/' && strcmp(path, "[heap]") != 0;
        } else if (memory && size >= 4096 && sscanf(line, "Rss: %ld kB", &kb) == 1 && kb > size / 4 * 3) {
            printf("     %ld KB of a mapping of %ld KB are resident\n", kb, size);
            found += kb;
        }
    }
    fclose(f);
    return found;
}

// Files mapped MAP_SHARED: the mapping is the file, both ways.
static void shared_files(void) {
    char name[] = "shared-XXXXXX", buf[8] = "";
    int fd = mkstemp(name);
    ftruncate(fd, 8 * kPage);
    char* w = mmap(NULL, 8 * kPage, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    CHECK("a shared mapping reads the file's zeroes", w != MAP_FAILED && w[0] == 0 && w[8 * kPage - 1] == 0);
    if (w == MAP_FAILED) return;
    strcpy(w + 10, "mapped");
    CHECK("what is written to it is in the file", pread(fd, buf, 7, 10) == 7 && !strcmp(buf, "mapped"));
    pwrite(fd, "written", 8, 5 * kPage);
    CHECK("what is written to the file is in it", !strcmp(w + 5 * kPage, "written"));
    // A second mapping through a descriptor that only reads.
    const int in = open(name, O_RDONLY);
    char* r = mmap(NULL, 8 * kPage, PROT_READ, MAP_SHARED, in, 0);
    close(in);
    strcpy(w + 100, "seen");
    CHECK("another mapping of the file, read only, sees it", r != MAP_FAILED && r != w && !strcmp(r + 100, "seen"));
    CHECK("a mapping for writing needs a file open for it",
          mmap(NULL, kPage, PROT_READ | PROT_WRITE, MAP_SHARED, open(name, O_RDONLY), 0) == MAP_FAILED && errno == EACCES);
    CHECK("msync", msync(w, 8 * kPage, MS_SYNC) == 0 && msync(w, kPage, MS_ASYNC) == 0);
    // Closed and opened again, it is still the file.
    mprotect(w, 8 * kPage, PROT_NONE);
    mprotect(w, 8 * kPage, PROT_READ | PROT_WRITE);
    strcpy(w + 200, "again");
    CHECK("still the file after PROT_NONE and back", !strcmp(r + 200, "again"));
    CHECK("the mapping is listed as shared memory is", listed((uintptr_t)w, 8 * kPage));

    // A part of it goes, and memory takes its place: neither changes the file.
    munmap(w + 3 * kPage, kPage);
    char* over = mmap(w + 3 * kPage, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    pwrite(fd, "kept", 5, 3 * kPage);
    const int fresh = over == w + 3 * kPage && over[0] == 0;
    memset(over, 'x', kPage);
    CHECK("memory in the place of a part of it is memory", fresh && pread(fd, buf, 5, 3 * kPage) == 5 && !strcmp(buf, "kept") && !strcmp(r + 3 * kPage, "kept"));
    // All of it goes: what comes in its place is empty, and what was written stays in the file.
    strcpy(w + 7 * kPage, "last");
    munmap(w, 8 * kPage);
    char* fill = mmap(w, 8 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    const int empty = fill == w && fill[10] == 0 && fill[7 * kPage] == 0;
    memset(fill, 'y', 8 * kPage);
    CHECK("after munmap the file keeps what was written", empty && pread(fd, buf, 5, 7 * kPage) == 5 && !strcmp(buf, "last") && !strcmp(r + 10, "mapped"));
    munmap(fill, 8 * kPage);

    // From a place in the file, of a length that is no whole page, and grown with the file, its descriptor closed before.
    char* part = mmap(NULL, kPage + 100, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 4 * kPage);
    CHECK("from an offset", part != MAP_FAILED && !strcmp(part + kPage, "written"));
    ftruncate(fd, 64 * kPage);
    pwrite(fd, "far", 4, 60 * kPage);
    close(fd);
    part = mremap(part, 2 * kPage, 60 * kPage, MREMAP_MAYMOVE);
    CHECK("mremap to more of the file", part != MAP_FAILED && !strcmp(part + kPage, "written") && !strcmp(part + 56 * kPage, "far"));
    if (part != MAP_FAILED) strcpy(part + 56 * kPage, "new");
    const int again = open(name, O_RDONLY);
    CHECK("and it is still the file", pread(again, buf, 4, 60 * kPage) == 4 && !strcmp(buf, "new"));
    close(again);
    munmap(part, 60 * kPage);
    munmap(r, 8 * kPage);
    unlink(name);
}

// A file mapped MAP_SHARED from a place that is no multiple of 16 KB: still the file both ways where the host's pages are
// 16 KB, at an address of the runtime's choice and at a fixed one as far into a 16 KB page as the place is into the file.
static void shared_at_places(void) {
    char name[] = "places-XXXXXX", buf[8] = "";
    int fd = mkstemp(name);
    ftruncate(fd, 16 * kPage);
    // From 4, 8 and 12 KB into a 16 KB page of the file.
    int both = 1;
    for (int into = 1; into < 4; into++) {
        const off_t at = (4 + into) * kPage;
        char* w = mmap(NULL, 2 * kPage, PROT_READ | PROT_WRITE, MAP_SHARED, fd, at);
        both = both && w != MAP_FAILED;
        if (w == MAP_FAILED) continue;
        strcpy(w + 10, "mapped");
        both = both && pread(fd, buf, 7, at + 10) == 7 && !strcmp(buf, "mapped");
        pwrite(fd, "written", 8, at + kPage + 20);
        both = both && !strcmp(w + kPage + 20, "written");
        munmap(w, 2 * kPage);
    }
    CHECK("a shared mapping from a place in the file that is no multiple of 16 KB is the file both ways", both);
    // Through a descriptor that only reads: what is written to the file later shows.
    const int in = open(name, O_RDONLY);
    char* r = mmap(NULL, kPage, PROT_READ, MAP_SHARED, in, kPage);
    close(in);
    pwrite(fd, "later", 6, kPage + 30);
    CHECK("and, read only, sees what is written to the file later", r != MAP_FAILED && !strcmp(r + 30, "later"));
    if (r != MAP_FAILED) munmap(r, kPage);

    // At a fixed address 4 KB into a free 16 KB page, from 4 KB into one of the file.
    char* space = mmap(NULL, 16 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    char* const page = (char*)(((uintptr_t)space + 4 * kPage - 1) & ~(uintptr_t)(4 * kPage - 1));
    munmap(space, 16 * kPage);
    char* f = mmap(page + kPage, 2 * kPage, PROT_READ | PROT_WRITE, MAP_SHARED | MAP_FIXED, fd, 5 * kPage);
    const int placed = f == page + kPage;
    if (placed) strcpy(f + 40, "fixed");
    pwrite(fd, "seen", 5, 6 * kPage + 40);
    CHECK("at a fixed address as far into a 16 KB page, the file both ways",
          placed && pread(fd, buf, 6, 5 * kPage + 40) == 6 && !strcmp(buf, "fixed") && !strcmp(f + kPage + 40, "seen"));
    // Grown to more of the file, wherever it moves.
    pwrite(fd, "far", 4, 12 * kPage);
    char* g = placed ? mremap(f, 2 * kPage, 8 * kPage, MREMAP_MAYMOVE) : MAP_FAILED;
    const int grown = g != MAP_FAILED && !strcmp(g + 7 * kPage, "far") && !strcmp(g + 40, "fixed");
    if (grown) strcpy(g + 7 * kPage, "new");
    CHECK("grown with mremap, still the file", grown && pread(fd, buf, 4, 12 * kPage) == 4 && !strcmp(buf, "new"));
    if (g != MAP_FAILED) munmap(g, 8 * kPage);
    else if (placed) munmap(f, 2 * kPage);
    // All gone: the whole 16 KB page is free again, and new memory there is empty.
    char* again = mmap(page, 4 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    CHECK("nothing of it is left after munmap", again == page && again[0] == 0 && again[kPage + 40] == 0 && again[3 * kPage] == 0);
    if (again != MAP_FAILED) munmap(again, 4 * kPage);
    close(fd);
    unlink(name);
}

// A file mapped MAP_PRIVATE, as apps map their packed data: its pages come in as they are read, what is written stays in
// memory, and a part of it can be replaced.
static void private_files(void) {
    char name[] = "private-XXXXXX", buf[8] = "";
    const size_t size = 64 << 20;
    int fd = mkstemp(name);
    // Real pages rather than a hole, at places all over it.
    ftruncate(fd, (off_t)size);
    for (size_t at = 0; at < size; at += 1 << 20) pwrite(fd, "page", 5, (off_t)(at + 4 * kPage));
    const long before = resident();
    char* m = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_PRIVATE, open(name, O_RDONLY), 0);
    int right = m != MAP_FAILED;
    for (size_t at = 0; right && at < size; at += 1 << 20) right = !strcmp(m + at + 4 * kPage, "page") && m[at] == 0;
    const long after = resident();
    printf("     64 MB of a file mapped: %ld KB more resident\n", (after - before) >> 10);
    CHECK("a private mapping has the file's contents", right);
    CHECK("and takes memory only for what was read", after - before < (long)(size / 4));
    if (!right) return;
    strcpy(m + 4 * kPage, "mine");
    CHECK("what is written to it is not in the file", pread(fd, buf, 5, 4 * kPage) == 5 && !strcmp(buf, "page") && !strcmp(m + 4 * kPage, "mine"));
    mprotect(m, 8 * kPage, PROT_NONE);
    mprotect(m, 8 * kPage, PROT_READ);
    CHECK("still there after PROT_NONE and back", !strcmp(m + 4 * kPage, "mine") && m[5 * kPage] == 0);

    // As the linker lays out a library: the whole range first, then parts of the file at their places in it.
    char* part = mmap(m + (1 << 20) + kPage, 2 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_FIXED, fd, 4 * kPage);
    char* zero = mmap(m + (1 << 20) + 6 * kPage, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    CHECK("another part of the file in the middle of it", part == m + (1 << 20) + kPage && !strcmp(part, "page") && part[kPage] == 0);
    CHECK("the rest as it was", zero && zero[0] == 0 && !strcmp(m + (1 << 20) + 4 * kPage, "page"));
    munmap(m + (2 << 20) + 5 * kPage, kPage);
    char* fill = mmap(m + (2 << 20) + 5 * kPage, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    CHECK("memory in the place of a page of it is empty", fill == m + (2 << 20) + 5 * kPage && fill[0] == 0 && !strcmp(fill - kPage, "page"));
    CHECK("the mapping is listed", listed((uintptr_t)m + (3 << 20), size - (3 << 20)));
    munmap(m, size);
    // From a place in the file that is no multiple of 16 KB.
    char* odd = mmap(NULL, 100, PROT_READ, MAP_PRIVATE, fd, (1 << 20) + 4 * kPage - kPage);
    CHECK("from an offset", odd != MAP_FAILED && odd[0] == 0);
    munmap(odd, 100);

    // The way the linker maps a library's segment: at a fixed address in room it reserved, from any of the file's pages.
    // Where the address is as far into a 16 KB page as the place is into the file, the pages are the file's on every
    // phone, and only those at the two ends may be copies.
    char* room = mmap(NULL, size + 32 * kPage, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    char* at = (char*)(((uintptr_t)room + 8 * kPage) & ~(uintptr_t)(4 * kPage - 1)) + kPage;
    const long memory = anonymous();
    char* text = mmap(at, size - 3 * kPage, PROT_READ | PROT_EXEC, MAP_PRIVATE | MAP_FIXED, fd, kPage);
    // Every page of it read.
    int all = text == at;
    for (size_t k = 0; all && k < size - 3 * kPage; k += kPage) all = !strcmp(text + k, (k + kPage) % (1 << 20) == 4 * kPage ? "page" : "");
    const long copied = anonymous() - memory;
    printf("     64 MB of a file at a fixed address: %ld KB of them copied\n", copied);
    // The runtime's own memory is in the count, and may grow by a few MB between the two readings; a copy is all 64.
    CHECK("a library's segment is its file's pages, not a copy", all && copied < 16384);
    char perms[5];
    perms_at((uintptr_t)text - kPage, perms);
    CHECK("the room before it stays without access", !strcmp(perms, "---p"));
    munmap(room, size + 32 * kPage);

    // Mapped further than the file goes, which then ends inside a 16 KB page, and the part past its end given back: the
    // runtime clears that part, where the host has no page of the file to clear.
    ftruncate(fd, 5 * kPage);
    char* past = mmap(NULL, 8 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE, fd, 0);
    munmap(past + 6 * kPage, 2 * kPage);
    CHECK("a mapping past the file's end loses that part alone", past != MAP_FAILED && !strcmp(past + 4 * kPage, "page") && past[0] == 0);
    munmap(past, 6 * kPage);

    // Memory in the place of one of the file's pages, grown over the three after it, which have gone: all of a 16 KB page
    // is memory then that was the file's, and given back it reads as zeros, not as the file.
    static char filled[kPage];
    memset(filled, 'f', sizeof filled);
    for (int k = 0; k < 8; k++) pwrite(fd, filled, sizeof filled, (off_t)(k * kPage));
    char* whole = mmap(NULL, 8 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE, fd, 0);
    char* one = (char*)(((uintptr_t)whole + 4 * kPage - 1) & ~(uintptr_t)(4 * kPage - 1));
    const int file_there = whole != MAP_FAILED && one[0] == 'f' && one[4 * kPage - 1] == 'f';
    one = mmap(one, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    munmap(one + kPage, 3 * kPage);
    char* four = mremap(one, kPage, 4 * kPage, 0);
    int zeros = file_there && four == one;
    if (zeros) {
        memset(four, 'm', 4 * kPage);
        zeros = madvise(four, 4 * kPage, MADV_DONTNEED) == 0;
        for (size_t k = 0; zeros && k < 4 * kPage; k += 64) zeros = four[k] == 0;
    }
    CHECK("memory grown over a file's pages, given back, reads as zeros", zeros);
    munmap(whole, 8 * kPage);
    close(fd);
    unlink(name);
}

// Parts of a file, memory and holes one over the other in any order, as a linker and an allocator leave them, compared
// after each step with what every page must hold. On hosts with larger pages than the guest's most of them share one.
enum { kPages = 96, kFilePages = 64 };
static struct {
    int there;      // whether it is mapped
    int from;       // the file's page it holds, or -1 for memory
    char marks[2];  // what was written to it, at its start and near its end
} want[kPages];
static int as_wanted(const char* area) {
    for (int p = 0; p < kPages; p++) {
        const char* at = area + p * kPage;
        if (!want[p].there) continue;
        // The file's page k holds its number plus 1 at 1 and at its last byte.
        const char body = (char)(want[p].from < 0 ? 0 : want[p].from + 1);
        if (at[0] == want[p].marks[0] && at[kPage - 2] == want[p].marks[1] && at[1] == body && at[kPage - 1] == body && at[2000] == 0) continue;
        printf("     page %d holds %d %d %d %d, not %d %d and %d\n", p, at[0], at[1], at[kPage - 2], at[kPage - 1], want[p].marks[0],
               want[p].marks[1], body);
        return 0;
    }
    return 1;
}
static void in_any_order(void) {
    char name[] = "order-XXXXXX";
    const int fd = mkstemp(name);
    static char page[4096];
    for (int k = 0; k < kFilePages; k++) {
        page[1] = page[kPage - 1] = (char)(k + 1);
        if (write(fd, page, sizeof page) != (ssize_t)sizeof page) return;
    }
    // Memory on both sides, which nothing here may touch.
    char* outer = mmap(NULL, (kPages + 2) * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    memset(outer, 'K', kPage);
    memset(outer + (kPages + 1) * kPage, 'K', kPage);
    char* area = outer + kPage;
    for (int p = 0; p < kPages; p++) want[p].there = 1, want[p].from = -1;
    unsigned seed = 1;
    int good = 1, step = 0;
    for (; good && step < 4000; step++) {
        // The same numbers in every run.
        seed = seed * 1103515245 + 12345;
        const unsigned r = seed >> 8;
        const int what = r % 7, p = (int)(r >> 3) % kPages, most = kPages - p < 24 ? kPages - p : 24, n = 1 + (int)(r >> 10) % most;
        char* const at = area + p * kPage;
        const size_t length = (size_t)n * kPage;
        if (what == 0 || what == 1) {
            // A part of the file; every other time from a place as far into 16 KB as the address is.
            int k = (int)(r >> 5) % (kFilePages - n + 1);
            if (what == 1) k = (k & ~3) + (int)((uintptr_t)at / kPage % 4);
            if (k + n > kFilePages) continue;
            // Without access at first, at times.
            const int closed = (r >> 17) % 4 == 0;
            good = mmap(at, length, closed ? PROT_NONE : PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_FIXED, fd, k * kPage) == at;
            if (closed) mprotect(at, length, PROT_READ | PROT_WRITE);
            for (int i = p; i < p + n; i++) want[i].there = 1, want[i].from = k + i - p, want[i].marks[0] = want[i].marks[1] = 0;
        } else if (what == 2) {
            good = mmap(at, length, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0) == at;
            for (int i = p; i < p + n; i++) want[i].there = 1, want[i].from = -1, want[i].marks[0] = want[i].marks[1] = 0;
        } else if (what == 3) {
            munmap(at, length);
            for (int i = p; i < p + n; i++) want[i].there = 0;
        } else if (what == 4) {
            for (int i = p; i < p + n; i++) {
                if (!want[i].there) continue;
                area[i * kPage] = want[i].marks[0] = (char)(step | 1);
                area[i * kPage + kPage - 2] = want[i].marks[1] = (char)(step | 2);
            }
        } else if (what == 5) {
            // Closed and open again: the contents stay. Where a page is not there, both stop at it.
            mprotect(at, length, PROT_NONE);
            mprotect(at, length, PROT_READ | PROT_WRITE);
            for (int i = p; i < p + n; i++) mprotect(area + i * kPage, kPage, PROT_READ | PROT_WRITE);
        } else {
            // Memory given back reads as zero; a file's pages would be read again, which is not asked for here.
            int memory = 1;
            for (int i = p; i < p + n; i++) memory = memory && want[i].there && want[i].from < 0;
            if (!memory) continue;
            good = madvise(at, length, MADV_DONTNEED) == 0;
            for (int i = p; i < p + n; i++) want[i].marks[0] = want[i].marks[1] = 0;
        }
        good = good && as_wanted(area) && outer[0] == 'K' && outer[kPage - 1] == 'K' && outer[(kPages + 1) * kPage] == 'K' &&
               outer[(kPages + 2) * kPage - 1] == 'K';
        if (!good) printf("     after step %d: %d at page %d, %d pages\n", step, what, p, n);
    }
    CHECK("mapped, written, closed and unmapped in any order, each page has its own contents", good);
    // Private: the file has what it had.
    int same = 1;
    for (int k = 0; same && k < kFilePages; k++) {
        same = pread(fd, page, sizeof page, k * kPage) == (ssize_t)sizeof page && page[0] == 0 && page[1] == k + 1 && page[kPage - 2] == 0;
    }
    CHECK("and the file is as it was", same);
    munmap(outer, (kPages + 2) * kPage);
    close(fd);
    unlink(name);
}

// A part of a file mapped with MAP_FIXED beside other memory: only the pages asked for change, also where the host's pages
// are larger and the first and the last of them hold other memory of the guest's.
static void beside_others(void) {
    char name[] = "beside-XXXXXX", page[kPage], buf[2];
    const int fd = mkstemp(name);
    for (int i = 0; i < 16; i++) {
        memset(page, 'a' + i, sizeof page);
        write(fd, page, sizeof page);
    }
    for (int shared = 0; shared < 2; shared++) {
        const char* const kind = shared ? "shared" : "private";
        const int flags = MAP_FIXED | (shared ? MAP_SHARED : MAP_PRIVATE);
        char* m = mmap(NULL, 64 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
        memset(m, 0x55, 64 * kPage);
        // Every place of the first page in a host page of 16 KB, and every length of up to two of them: page 4 of the file on.
        int kept = 1, there = 1;
        for (int first = 0; first < 4; first++) {
            for (int pages = 1; pages <= 8; pages++) {
                char* const at = (char*)(((uintptr_t)m + 8 * kPage - 1) & ~(uintptr_t)(4 * kPage - 1)) + first * kPage;
                there = there && mmap(at, pages * kPage, PROT_READ | PROT_WRITE, flags, fd, 4 * kPage) == at;
                for (int i = 0; there && i < pages; i++) there = at[i * kPage] == 'e' + i && at[(i + 1) * kPage - 1] == 'e' + i;
                for (char* p = m; p < m + 64 * kPage; p++) {
                    if (*p != 0x55 && (p < at || p >= at + pages * kPage)) kept = 0;
                }
                // Memory again for the next one.
                mmap(at, pages * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
                memset(m, 0x55, 64 * kPage);
            }
        }
        printf("     a %s mapping at a fixed address\n", kind);
        CHECK("the pages asked for are the file's", there);
        CHECK("the memory on both sides is as it was", kept);

        // The other way round: the file first, with nothing after it, and then something in the pages beside it.
        char* const at = (char*)(((uintptr_t)m + 8 * kPage - 1) & ~(uintptr_t)(4 * kPage - 1));
        munmap(m, 64 * kPage);
        char* one = mmap(at, kPage, PROT_READ | PROT_WRITE, flags, fd, 0);
        const int place = MAP_PRIVATE | MAP_ANONYMOUS | 0x100000 /* MAP_FIXED_NOREPLACE */;
        char* third = mmap(at + 2 * kPage, kPage, PROT_READ | PROT_WRITE, place, -1, 0);
        char* second = mmap(at + kPage, kPage, PROT_READ | PROT_WRITE, flags, fd, 12 * kPage);
        CHECK("another mapping fits beside it", one == at && third == at + 2 * kPage && second == at + kPage);
        CHECK("with its own contents", second[0] == 'm' && third[0] == 0 && third[kPage - 1] == 0);
        memset(third, 'z', kPage);
        CHECK("and the first keeps its own", one[0] == 'a' && one[kPage - 1] == 'a' && second[kPage - 1] == 'm');
        CHECK("the file is as it was", pread(fd, buf, 2, kPage - 1) == 2 && buf[0] == 'a' && buf[1] == 'b' && pread(fd, buf, 1, 2 * kPage) == 1 && buf[0] == 'c');
        munmap(one, kPage);
        CHECK("and the others stay when it goes", second[0] == 'm' && third[0] == 'z');
        munmap(second, kPage);
        munmap(third, kPage);
        // All is free again: the place can be had whole.
        char* again = mmap(at, 4 * kPage, PROT_READ | PROT_WRITE, place, -1, 0);
        CHECK("nothing of them is left after munmap", again == at && again[0] == 0 && again[kPage] == 0 && again[2 * kPage] == 0 && again[3 * kPage] == 0);
        munmap(at, 4 * kPage);
    }
    close(fd);
    unlink(name);
}

// A page of a shared file goes while another thread writes to the next ones: on a host with larger pages they are in one
// page of its own, and what is left of that has to keep all that is written.
enum { kRounds = 400, kSlots = 1024 };
static _Atomic(_Atomic uint32_t*) target;
static _Atomic int idle;
static uint32_t wrote_last[kSlots];
static void* writer(void* arg) {
    (void)arg;
    for (uint32_t n = 1;; n++) {
        _Atomic uint32_t* p = target;
        if (p == (void*)-1) return NULL;
        if (!p) {
            idle = 1;
            continue;
        }
        idle = 0;
        p[n % kSlots] = n;
        wrote_last[n % kSlots] = n;
    }
}
static void partly_unmapped(void) {
    char name[] = "partly-XXXXXX";
    int fd = mkstemp(name), lost = 0;
    ftruncate(fd, 4 * kPage);
    pthread_t t;
    pthread_create(&t, NULL, writer, NULL);
    for (int round = 0; round < kRounds; round++) {
        memset(wrote_last, 0, sizeof wrote_last);
        pwrite(fd, wrote_last, sizeof wrote_last, 0);
        char* m = mmap(NULL, 4 * kPage, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
        target = (_Atomic uint32_t*)m;
        while (idle) sched_yield();
        usleep(50);
        munmap(m + 2 * kPage, kPage);
        usleep(50);
        target = NULL;
        while (!idle) sched_yield();
        lost += memcmp(m, wrote_last, sizeof wrote_last) != 0;
        munmap(m, 4 * kPage);
    }
    target = (void*)-1;
    pthread_join(t, NULL);
    close(fd);
    unlink(name);
    printf("     lost a write in %d of %d rounds\n", lost, kRounds);
    CHECK("nothing written is lost when a page beside goes", lost == 0);
}

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);

    CHECK("the tables of the program's pages take memory only for the pages it has", all_resident() == 0);

    // mprotect of zero bytes changes nothing (Linux returns 0); the mapping stays whole, so no
    // later mmap can be placed over part of it.
    char* m = mmap(NULL, 4 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    int r = mprotect(m + kPage, 0, PROT_READ);
    CHECK("mprotect of no bytes inside a mapping keeps it whole", m != MAP_FAILED && r == 0 && listed((uintptr_t)m, 4 * kPage));

    // Growing the first page of a four-page mapping cannot happen in place (the next page is the
    // mapping's own): with MREMAP_MAYMOVE the page moves, and the other three stay where they are.
    char* a = mmap(NULL, 4 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    memset(a, 0x33, 4 * kPage);
    a[0] = 0x44;
    char* b = mremap(a, kPage, 2 * kPage, MREMAP_MAYMOVE);
    CHECK("mremap growing the start of a mapping moves just that part",
          a != MAP_FAILED && b != MAP_FAILED && b != a && b[0] == 0x44 && listed((uintptr_t)a + kPage, 3 * kPage) && a[kPage] == 0x33);

    // MADV_DONTNEED: private anonymous memory reads as zero afterwards and goes back to the system.
    const size_t big = 16 << 20;
    char* z = mmap(NULL, big, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    long before = 0, after = 0;
    // Twice, and the second counts: code that runs for the first time takes memory of the translator's own, here too.
    for (int round = 0; round < 2; round++) {
        memset(z, 7, big);
        before = resident();
        r = madvise(z, big, MADV_DONTNEED);
        after = resident();
    }
    CHECK("madvise(MADV_DONTNEED) zeroes anonymous memory", z != MAP_FAILED && r == 0 && z[0] == 0 && z[big - 1] == 0);
    printf("     resident before %ld KB, after %ld KB\n", before >> 10, after >> 10);
    CHECK("madvise(MADV_DONTNEED) gives anonymous memory back", before - after >= (long)(big / 2));
    // In pages of the size the program knows, also where the kernel's own are larger.
    CHECK("/proc/self/statm counts all of it", before - after >= (long)(big / 4 * 3) && before - after <= (long)(big / 4 * 5));

    // A private file mapping keeps the file's contents (it reads them again; it never reads zeros).
    int fd = open("madvise.tmp", O_RDWR | O_CREAT | O_TRUNC, 0600);
    char fill[2 * kPage];
    memset(fill, 'F', sizeof fill);
    int wrote = fd >= 0 && write(fd, fill, sizeof fill) == (ssize_t)sizeof fill;
    char* fm = wrote ? mmap(NULL, sizeof fill, PROT_READ, MAP_PRIVATE, fd, 0) : MAP_FAILED;
    r = fm != MAP_FAILED ? madvise(fm, sizeof fill, MADV_DONTNEED) : -1;
    CHECK("madvise(MADV_DONTNEED) keeps a file mapping's contents", fm != MAP_FAILED && r == 0 && fm[0] == 'F' && fm[sizeof fill - 1] == 'F');
    if (fd >= 0) close(fd);
    unlink("madvise.tmp");

    // mincore over a hole fails with ENOMEM, as for any range that is not all mapped.
    unsigned char vec[4];
    char* h = mmap(NULL, 4 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    munmap(h + kPage, kPage);
    int whole = mincore(h, kPage, vec);
    errno = 0;
    int hole = mincore(h, 4 * kPage, vec);
    CHECK("mincore over a hole fails with ENOMEM", h != MAP_FAILED && whole == 0 && hole == -1 && errno == ENOMEM);

    // Guest pointers below 128 MB would read as buffer offsets to the graphics bridge: a hint
    // there is not taken.
    void* low = mmap((void*)0x01000000, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    printf("     mapping hinted at 0x01000000 placed at %p\n", low);
    CHECK("a hint below 0x08000000 is not taken", low != MAP_FAILED && (uintptr_t)low >= 0x08000000);

    // The last page a 32-bit program may map ends at 0xfffff000, as on a phone: a fixed mapping up to it is made, one
    // that reaches 4 GB itself is refused with ENOMEM (its end once wrapped to 0, and the pages under it stayed).
    char* last = mmap((void*)0xffffe000, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    if (last != MAP_FAILED) last[0] = 'L';
    errno = 0;
    void* past = mmap((void*)0xffffe000, 2 * kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
    const int past_errno = errno;
    CHECK("a fixed mapping that ends at 0xfffff000 is made", last == (char*)0xffffe000);
    CHECK("a fixed mapping that reaches 4 GB is refused with ENOMEM, the page under it kept",
          past == MAP_FAILED && past_errno == ENOMEM && last != MAP_FAILED && last[0] == 'L');

    heap_guard();
    heap_shrink();
    shared_files();
    shared_at_places();
    private_files();
    beside_others();
    partly_unmapped();
    in_any_order();

    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 0;
}
