// Many small libraries of different sizes, loaded one after the other by the guest's linker: every one lies beside the ones
// before it, and none may change them. On hosts with larger pages than the guest's they share host pages.
//
//   libraries FOLDER     FOLDER holds lib0.so, lib1.so and so on (library.c)
#include <dlfcn.h>
#include <elf.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

// More than are there, and more than the file of any of them has bytes.
enum { kMost = 64, kFile = 1 << 20 };
static struct {
    uintptr_t base;  // where the linker put it
    int (*id)(void);
    char* data;      // its data_pages
} lib[kMost];
static unsigned char file[kFile];

static void name_of(char* path, size_t size, const char* folder, int i) { snprintf(path, size, "%s/lib%d.so", folder, i); }

// Compares a library in memory with its file: the segment that is only read, which nothing but its loading writes to.
static int whole(const char* folder, int i) {
    char path[256];
    name_of(path, sizeof path, folder, i);
    const int fd = open(path, O_RDONLY);
    const ssize_t size = read(fd, file, sizeof file);
    close(fd);
    if (size < (ssize_t)sizeof(Elf32_Ehdr)) return 0;
    const Elf32_Ehdr* eh = (const void*)file;
    const Elf32_Phdr* ph = (const void*)(file + eh->e_phoff);
    for (int k = 0; k < eh->e_phnum; k++) {
        if (ph[k].p_type != PT_LOAD || (ph[k].p_flags & PF_W)) continue;
        const unsigned char* at = (const void*)(lib[i].base + ph[k].p_vaddr);
        for (Elf32_Word n = 0; n < ph[k].p_filesz; n++) {
            if (at[n] == file[ph[k].p_offset + n]) continue;
            printf("     lib%d.so is not its file any more at +%#x\n", i, (unsigned)(ph[k].p_vaddr + n));
            return 0;
        }
    }
    // The data too, which starts with a 2, or with what is written below.
    return lib[i].id() == i && (lib[i].data[0] == 2 || lib[i].data[0] == 3);
}

int main(int argc, char** argv) {
    setvbuf(stdout, NULL, _IONBF, 0);  // show progress even if the test hangs
    const char* folder = argc > 1 ? argv[1] : "./libraries";
    int n = 0, good = 1;
    while (n < kMost) {
        char path[256];
        name_of(path, sizeof path, folder, n);
        struct stat st;
        if (stat(path, &st) < 0) break;
        void* h = dlopen(path, RTLD_NOW);
        if (!h) {
            printf("FAIL dlopen: %s\n", dlerror());
            return 1;
        }
        Dl_info info;
        lib[n].id = (int (*)(void))dlsym(h, "id");
        lib[n].data = dlsym(h, "data_pages");
        if (!lib[n].id || !lib[n].data || !dladdr((void*)lib[n].id, &info)) {
            printf("FAIL dlsym: %s\n", dlerror());
            return 1;
        }
        lib[n].base = (uintptr_t)info.dli_fbase;
        n++;
        // Each of them after every one that came.
        for (int i = 0; i < n && good; i++) good = whole(folder, i);
        if (!good) break;
        // What it writes is its own.
        lib[n - 1].data[0] = 3;
    }
    printf("%s %d libraries loaded, each as its file has it\n", good && n ? "ok  " : "FAIL", n);
    printf("%s\n", good && n ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
    return good && n ? 0 : 1;
}
