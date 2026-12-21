// What the C library gained after Android 6, for the guest's, which is Android 6's: an app built for a newer Android
// links to these functions, and the linker refuses a library with a symbol it cannot find.
//
// They are in a library of their own, libarm32compat.so, which the guest's libc.so names as one it needs
// (tools/add_needed.py), so every lookup that reaches libc goes on to it: an app's own function of the same name still
// comes first, as it does before a phone's libc. Nothing here runs before it is called (no constructors): the linker
// starts this library before libc itself.
//
// compat.map lists what the library offers. The larger parts that need nothing but the C library (glob, iconv,
// getifaddrs and others) are the NDK's own objects, linked in by build.sh; the rest is written here, over what the
// Android 6 library has. Functions an app's process may not use on a phone either (System V IPC, starting programs by
// posix_spawn) are there to be linked to, and fail as they do there.
#define _GNU_SOURCE
// The long double functions under their own names, not as the double ones the headers make of them here.
#define __BIONIC_LP32_USE_LONG_DOUBLE 1
// The C11 threads of the header as functions: without the definition they are only declared.
#define __BIONIC_THREADS_INLINE
#include <bits/threads_inlines.h>
// The same for swab().
#define __BIONIC_SWAB_INLINE
#include <bits/swab.h>

#include <android/fdsan.h>
#include <android/log.h>
#include <android/set_abort_message.h>
#include <assert.h>
#include <complex.h>
#include <ctype.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <grp.h>
#include <limits.h>
#include <malloc.h>
#include <math.h>
#include <mntent.h>
#include <net/if.h>
#include <netdb.h>
#include <netinet/in.h>
#include <poll.h>
#include <pthread.h>
#include <pwd.h>
#include <sched.h>
#include <semaphore.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdio_ext.h>
#include <stdlib.h>
#include <string.h>
#include <sys/epoll.h>
#include <sys/ipc.h>
#include <sys/mman.h>
#include <sys/msg.h>
#include <sys/prctl.h>
#include <sys/quota.h>
#include <sys/random.h>
#include <sys/resource.h>
#include <sys/sem.h>
#include <sys/shm.h>
#include <sys/signalfd.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/sysinfo.h>
#include <sys/sysmacros.h>
#include <sys/system_properties.h>
#include <sys/time.h>
#include <sys/timex.h>
#include <sys/uio.h>
#include <sys/utsname.h>
#include <threads.h>
#include <time.h>
#include <unistd.h>
#include <wchar.h>
#include <wctype.h>

// Functions of the Android 6 library the newer headers do not declare.
int pthread_cond_timedwait_monotonic_np(pthread_cond_t* cond, pthread_mutex_t* mutex, const struct timespec* until);
int fpurge(FILE* fp);
unsigned int __system_property_serial(const prop_info* pi);

// A failure as the C library reports one: errno, and -1.
static int fail(int error) {
    errno = error;
    return -1;
}

// ---------------------------------------------------------------------------------------------------------------------
// What the NDK's objects (build.sh) use of the newer library beyond what it exports. None of it is exported here.

// They are C++, and allocate so.
__attribute__((visibility("hidden"))) void* cxx_new(size_t n) __asm__("_Znwj");
void* cxx_new(size_t n) {
    void* p = malloc(n ? n : 1);
    // new never gives NULL without exceptions: the program ends, as theirs would.
    if (!p) abort();
    return p;
}
__attribute__((visibility("hidden"))) void* cxx_new_array(size_t n) __asm__("_Znaj");
void* cxx_new_array(size_t n) { return cxx_new(n); }
__attribute__((visibility("hidden"))) void cxx_delete(void* p) __asm__("_ZdlPv");
void cxx_delete(void* p) { free(p); }
__attribute__((visibility("hidden"))) void cxx_delete_array(void* p) __asm__("_ZdaPv");
void cxx_delete_array(void* p) { free(p); }

// Their notes to the log (an unexpected netlink message) are of no use to anyone here.
__attribute__((visibility("hidden"))) int async_safe_format_log(int priority, const char* tag, const char* format, ...);
int async_safe_format_log(int priority, const char* tag, const char* format, ...) {
    (void)priority, (void)tag, (void)format;
    return 0;
}

// Only posix_spawn asks for it, in the child it never gets here. Absent from the kernel it would be ENOSYS, as now.
__attribute__((visibility("hidden"))) int close_range(unsigned int first, unsigned int last, int flags);
int close_range(unsigned int first, unsigned int last, int flags) {
    (void)first, (void)last, (void)flags;
    return fail(ENOSYS);
}

// ---------------------------------------------------------------------------------------------------------------------
// Functions the Android 6 library has for itself alone. Android 7 gave them to everyone, under the version LIBC_N, so a
// library built for it or later asks for that version, and the linker here finds none of that name with it.

// The ARM compiler's names for memcpy and the like: it calls them for copies in the code's own sight, so nearly every
// library built for Android 7 has one. In assembly, as the compiler would make a call of one of them out of C. Each jumps
// to the C library's function with the arguments where that has them; the endings 4 and 8 only promise an alignment.
#define AEABI(name, arguments, function) \
    __asm__(".pushsection .text\n.syntax unified\n.arm\n.balign 4\n" \
            ".globl " name "\n.type " name ", %function\n" \
            ".globl " name "4\n.type " name "4, %function\n" \
            ".globl " name "8\n.type " name "8, %function\n" \
            name ":\n" name "4:\n" name "8:\n" arguments "b " function "\n.popsection\n")
AEABI("__aeabi_memcpy", "", "memcpy");
AEABI("__aeabi_memmove", "", "memmove");
// The length second and the byte third, where memset has them the other way round.
AEABI("__aeabi_memset", "mov r3, r1\nmov r1, r2\nmov r2, r3\n", "memset");
AEABI("__aeabi_memclr", "mov r2, r1\nmov r1, #0\n", "memset");

// A C++ object's destructor for the end of the program or of its library, the object named first.
int __cxa_atexit(void (*destroy)(void*), void* object, void* library);
int __aeabi_atexit(void* object, void (*destroy)(void*), void* library) { return __cxa_atexit(destroy, object, library); }

// Where the tables are that an exception finds its way by, for the code at an address.
uintptr_t dl_unwind_find_exidx(uintptr_t pc, int* count);
uintptr_t __gnu_Unwind_Find_exidx(uintptr_t pc, int* count) { return dl_unwind_find_exidx(pc, count); }

// The Android version the app says it is made for, by which the linker keeps to older ways: this one knows only Android 6's.
int android_get_application_target_sdk_version(void) { return 23; }

// Android 8 moved these two to LIBC_O. The first is signal by its old name.
#undef bsd_signal
sighandler_t bsd_signal(int sig, sighandler_t handler) { return signal(sig, handler); }
void endpwent(void) {}

// ---------------------------------------------------------------------------------------------------------------------
// Checked versions the compiler calls in place of the plain ones when it knows a buffer's size (_FORTIFY_SOURCE).

// A call that would pass its buffer's end ends the program, with the reason where a crash report shows it.
static _Noreturn void overflow(const char* function) {
    // __assert2 logs it and aborts; "file" and "line" are only text in its message.
    __assert2("libc", 0, function, "FORTIFY: the call goes past the end of its buffer");
}

size_t __fread_chk(void* buf, size_t size, size_t count, FILE* fp, size_t room) {
    size_t total;
    // A product that does not fit is past any buffer.
    if (__builtin_mul_overflow(size, count, &total) || total > room) overflow("fread");
    return fread(buf, size, count, fp);
}
size_t __fwrite_chk(const void* buf, size_t size, size_t count, FILE* fp, size_t room) {
    size_t total;
    if (__builtin_mul_overflow(size, count, &total) || total > room) overflow("fwrite");
    return fwrite(buf, size, count, fp);
}
ssize_t __write_chk(int fd, const void* buf, size_t count, size_t room) {
    if (count > room) overflow("write");
    return write(fd, buf, count);
}
ssize_t __pwrite_chk(int fd, const void* buf, size_t count, off_t offset, size_t room) {
    if (count > room) overflow("pwrite");
    return pwrite(fd, buf, count, offset);
}
ssize_t __pwrite64_chk(int fd, const void* buf, size_t count, off64_t offset, size_t room) {
    if (count > room) overflow("pwrite64");
    return pwrite64(fd, buf, count, offset);
}
ssize_t __sendto_chk(int fd, const void* buf, size_t count, size_t room, int flags, const struct sockaddr* to, socklen_t len) {
    if (count > room) overflow("sendto");
    return sendto(fd, buf, count, flags, to, len);
}
char* __getcwd_chk(char* buf, size_t size, size_t room) {
    if (size > room) overflow("getcwd");
    return getcwd(buf, size);
}
void* __mempcpy_chk(void* dst, const void* src, size_t count, size_t room) {
    if (count > room) overflow("mempcpy");
    return (char*)memcpy(dst, src, count) + count;
}
int __ppoll64_chk(struct pollfd* fds, nfds_t count, const struct timespec* timeout, const sigset64_t* mask, size_t room) {
    if (room / sizeof *fds < count) overflow("ppoll64");
    return ppoll64(fds, count, timeout, mask);
}

// ---------------------------------------------------------------------------------------------------------------------
// Streams past 2 GB. The Android 6 library keeps a stream's position in 32 bits; these go to the file itself.

// Its FILE, whose fields the newer headers hide. The library is always the same one, so the layout holds.
struct Stream {
    unsigned char* p;     // the next byte in the buffer
    int r;                // bytes left to read in it
    int w;                // room left to write in it
    short flags;
    short file;
    unsigned char* base;  // the buffer, and its size
    int size;
    int lbfsize;
    void* cookie;         // what the functions below are called with: the stream itself, when it is a file's
    int (*close)(void*);
    int (*read)(void*, char*, int);
    fpos_t (*seek)(void*, fpos_t, int);
    int (*write)(void*, const char*, int);
    struct Extra { unsigned char* ungot; int ungot_size; }* extra;  // the buffer of ungetc, first in what it points to
    int extra_size;
    unsigned char* up;    // where reading goes on after the characters put back
    int ur;               // the bytes left there
    unsigned char ubuf[3];
    unsigned char nbuf[1];
    unsigned char* line;
    int line_size;
    int blksize;
    int offset;
};
_Static_assert(sizeof(struct Stream) == 84, "the FILE of the Android 6 library");
enum { kReading = 0x0004, kWriting = 0x0008, kAtEnd = 0x0020, kFailed = 0x0040, kAppends = 0x0100, kOffsetKnown = 0x1000 };

// Whether the stream reads and writes a file itself, rather than through an app's functions (funopen).
static bool is_file(const struct Stream* s) { return s->cookie == s && s->file >= 0; }

off64_t ftello64(FILE* fp) {
    struct Stream* s = (struct Stream*)fp;
    // An app's own functions know 32-bit positions only.
    if (!is_file(s)) return ftello(fp);
    flockfile(fp);
    // Appended bytes go to the file's end, which is known only once they are there.
    if ((s->flags & kAppends) && (s->flags & kWriting)) fflush(fp);
    off64_t at = lseek64(s->file, 0, SEEK_CUR);
    if (at >= 0) {
        if (s->flags & kWriting) {
            // What waits in the buffer comes after the file's position.
            if (s->p) at += s->p - s->base;
        } else {
            // What was read ahead is before it. After ungetc the rest of the buffer is counted in `ur`.
            at -= s->r;
            if (s->extra && s->extra->ungot) at -= s->ur;
        }
    }
    funlockfile(fp);
    return at;
}

int fseeko64(FILE* fp, off64_t offset, int whence) {
    struct Stream* s = (struct Stream*)fp;
    if (!is_file(s)) return offset == (off_t)offset ? fseeko(fp, (off_t)offset, whence) : fail(EOVERFLOW);
    flockfile(fp);
    int result = -1;
    // From the reader's position, not the file's: the buffer is ahead of one and behind the other.
    if (whence == SEEK_CUR) {
        const off64_t at = ftello64(fp);
        if (at < 0) goto done;
        offset += at;
        whence = SEEK_SET;
    }
    if ((s->flags & kWriting) && fflush(fp)) goto done;
    if (lseek64(s->file, offset, whence) < 0) goto done;
    // Nothing of the buffer belongs to the new place, nor do characters put back.
    fpurge(fp);
    // A stream that reads has no room to write until it turns to writing.
    if (s->flags & kReading) s->w = 0;
    // The end is no longer reached, and the position the library remembers no longer true.
    s->flags &= ~(kAtEnd | kOffsetKnown);
    result = 0;
done:
    funlockfile(fp);
    return result;
}

int fgetpos64(FILE* fp, fpos64_t* at) {
    *at = ftello64(fp);
    return *at < 0 ? -1 : 0;
}
int fsetpos64(FILE* fp, const fpos64_t* at) { return fseeko64(fp, *at, SEEK_SET); }

// The runtime opens every file for 64-bit offsets, so the plain ones do.
FILE* fopen64(const char* path, const char* mode) { return fopen(path, mode); }
FILE* freopen64(const char* path, const char* mode, FILE* fp) { return freopen(path, mode, fp); }
FILE* tmpfile64(void) { return tmpfile(); }

// A stream over an app's functions, whose seek takes a 64-bit position: called through one that takes 32 bits, as the
// library's own streams reach no further.
struct Cookie64 {
    void* cookie;
    int (*read)(void*, char*, int);
    int (*write)(void*, const char*, int);
    fpos64_t (*seek)(void*, fpos64_t, int);
    int (*close)(void*);
};
static int cookie_read(void* c, char* buf, int n) { return ((struct Cookie64*)c)->read(((struct Cookie64*)c)->cookie, buf, n); }
static int cookie_write(void* c, const char* buf, int n) { return ((struct Cookie64*)c)->write(((struct Cookie64*)c)->cookie, buf, n); }
static fpos_t cookie_seek(void* c, fpos_t at, int whence) {
    const fpos64_t r = ((struct Cookie64*)c)->seek(((struct Cookie64*)c)->cookie, at, whence);
    return r == (fpos_t)r ? (fpos_t)r : (fpos_t)fail(EOVERFLOW);
}
static int cookie_close(void* c) {
    struct Cookie64 k = *(struct Cookie64*)c;
    // The stream ends here whatever the app's function answers.
    free(c);
    return k.close ? k.close(k.cookie) : 0;
}
FILE* funopen64(const void* cookie, int (*read)(void*, char*, int), int (*write)(void*, const char*, int),
                fpos64_t (*seek)(void*, fpos64_t, int), int (*close)(void*)) {
    struct Cookie64* c = malloc(sizeof *c);
    if (!c) return NULL;
    *c = (struct Cookie64){(void*)cookie, read, write, seek, close};
    // A function left out stays out: the library tells reading and writing streams apart by them.
    FILE* fp = funopen(c, read ? cookie_read : NULL, write ? cookie_write : NULL, seek ? cookie_seek : NULL, cookie_close);
    if (!fp) free(c);
    return fp;
}

int __freading(FILE* fp) { return (((struct Stream*)fp)->flags & kReading) != 0; }
int __fwriting(FILE* fp) { return (((struct Stream*)fp)->flags & kWriting) != 0; }
void __fseterr(FILE* fp) { ((struct Stream*)fp)->flags |= kFailed; }

// "Unlocked" lets a caller that holds the lock skip it; taking it again does no harm.
int fflush_unlocked(FILE* fp) { return fflush(fp); }
int fgetc_unlocked(FILE* fp) { return getc_unlocked(fp); }
int fputc_unlocked(int c, FILE* fp) { return putc_unlocked(c, fp); }
char* fgets_unlocked(char* buf, int size, FILE* fp) { return fgets(buf, size, fp); }
int fputs_unlocked(const char* s, FILE* fp) { return fputs(s, fp); }
size_t fread_unlocked(void* buf, size_t size, size_t count, FILE* fp) { return fread(buf, size, count, fp); }
size_t fwrite_unlocked(const void* buf, size_t size, size_t count, FILE* fp) { return fwrite(buf, size, count, fp); }
int fileno_unlocked(FILE* fp) { return fileno(fp); }

// ---------------------------------------------------------------------------------------------------------------------
// Files.

// Scattered reads and writes at a place in the file: the kernel's calls, the offset in two halves.
ssize_t preadv64(int fd, const struct iovec* iov, int count, off64_t at) {
    return syscall(__NR_preadv, fd, iov, count, (long)at, (long)(at >> 32));
}
ssize_t pwritev64(int fd, const struct iovec* iov, int count, off64_t at) {
    return syscall(__NR_pwritev, fd, iov, count, (long)at, (long)(at >> 32));
}
ssize_t preadv(int fd, const struct iovec* iov, int count, off_t at) { return preadv64(fd, iov, count, at); }
ssize_t pwritev(int fd, const struct iovec* iov, int count, off_t at) { return pwritev64(fd, iov, count, at); }

int lockf64(int fd, int what, off64_t length) {
    // From the current position on, as fcntl's locks count with SEEK_CUR.
    struct flock64 lock = {.l_type = F_WRLCK, .l_whence = SEEK_CUR, .l_len = length};
    switch (what) {
    case F_ULOCK:
        lock.l_type = F_UNLCK;
        return fcntl(fd, F_SETLK64, &lock);
    case F_LOCK:
        return fcntl(fd, F_SETLKW64, &lock);
    case F_TLOCK:
        return fcntl(fd, F_SETLK64, &lock);
    case F_TEST:
        if (fcntl(fd, F_GETLK64, &lock) < 0) return -1;
        // Free, or this process's own.
        return lock.l_type == F_UNLCK || lock.l_pid == getpid() ? 0 : fail(EACCES);
    default:
        return fail(EINVAL);
    }
}
int lockf(int fd, int what, off_t length) { return lockf64(fd, what, length); }

// Everything fstatat knows. The kernel's own call is newer than some phones the runtime runs on, where an app that
// makes a call the system does not expect is ended; the creation time it would add is optional.
static void to_statx_time(struct statx_timestamp* to, const struct timespec* from) {
    to->tv_sec = from->tv_sec;
    to->tv_nsec = (uint32_t)from->tv_nsec;
}
int statx(int dir, const char* path, int flags, unsigned mask, struct statx* out) {
    (void)mask;  // more than was asked for is allowed
    struct stat64 st;
    // An empty path with AT_EMPTY_PATH is the descriptor itself. The rest of the flags but "do not follow links" only
    // say how fresh the answer must be.
    const int r = (flags & AT_EMPTY_PATH) && !*path ? fstat64(dir, &st) : fstatat64(dir, path, &st, flags & AT_SYMLINK_NOFOLLOW);
    if (r < 0) return -1;
    memset(out, 0, sizeof *out);
    out->stx_mask = STATX_BASIC_STATS;
    out->stx_blksize = (uint32_t)st.st_blksize;
    out->stx_nlink = st.st_nlink;
    out->stx_uid = st.st_uid;
    out->stx_gid = st.st_gid;
    out->stx_mode = (uint16_t)st.st_mode;
    out->stx_ino = st.st_ino;
    out->stx_size = (uint64_t)st.st_size;
    out->stx_blocks = (uint64_t)st.st_blocks;
    to_statx_time(&out->stx_atime, &st.st_atim);
    to_statx_time(&out->stx_mtime, &st.st_mtim);
    to_statx_time(&out->stx_ctime, &st.st_ctim);
    out->stx_rdev_major = major(st.st_rdev);
    out->stx_rdev_minor = minor(st.st_rdev);
    out->stx_dev_major = major(st.st_dev);
    out->stx_dev_minor = minor(st.st_dev);
    return 0;
}

int renameat2(int from_dir, const char* from, int to_dir, const char* to, unsigned flags) {
    // With no flags it is the old call; with them the kernel's, which the caller has to expect to be missing.
    return flags ? (int)syscall(__NR_renameat2, from_dir, from, to_dir, to, flags) : renameat(from_dir, from, to_dir, to);
}

int memfd_create(const char* name, unsigned flags) { return (int)syscall(__NR_memfd_create, name, flags); }

// Set in microseconds; a missing pair means now.
static int set_times(int dir, const char* path, const struct timeval tv[2], int flags) {
    struct timespec ts[2];
    for (int i = 0; tv && i < 2; i++) {
        if (tv[i].tv_usec < 0 || tv[i].tv_usec >= 1000000) return fail(EINVAL);
        ts[i].tv_sec = tv[i].tv_sec;
        ts[i].tv_nsec = tv[i].tv_usec * 1000;
    }
    return path ? utimensat(dir, path, tv ? ts : NULL, flags) : futimens(dir, tv ? ts : NULL);
}
int futimes(int fd, const struct timeval tv[2]) { return set_times(fd, NULL, tv, 0); }
int lutimes(const char* path, const struct timeval tv[2]) { return set_times(AT_FDCWD, path, tv, AT_SYMLINK_NOFOLLOW); }
int futimesat(int dir, const char* path, const struct timeval tv[2]) { return set_times(dir, path, tv, 0); }

// The whole file system of the descriptor: all of them.
int syncfs(int fd) {
    if (fcntl(fd, F_GETFD) < 0) return -1;
    sync();
    return 0;
}
// A part of the file, or all of it: the caller asked for no less than what is done here.
int sync_file_range(int fd, off64_t from, off64_t length, unsigned flags) {
    (void)from, (void)length, (void)flags;
    return fdatasync(fd);
}

char* ctermid(char* out) { return out ? strcpy(out, "/dev/tty") : (char*)"/dev/tty"; }

// Whether a mount's options name one, alone or with a value.
char* hasmntopt(const struct mntent* mount, const char* option) {
    const size_t n = strlen(option);
    for (char* at = mount->mnt_opts; at && *at;) {
        if (!strncmp(at, option, n) && (!at[n] || at[n] == ',' || at[n] == '=')) return at;
        at = strchr(at, ',');
        if (at) at++;
    }
    return NULL;
}

int quotactl(int op, const char* special, int id, char* addr) { return (int)syscall(__NR_quotactl, op, special, id, addr); }

// ---------------------------------------------------------------------------------------------------------------------
// Memory and strings.

void* aligned_alloc(size_t alignment, size_t size) {
    // A power of two that divides the size: anything else is an error rather than a surprise.
    if (!alignment || (alignment & (alignment - 1)) || (size & (alignment - 1))) {
        errno = EINVAL;
        return NULL;
    }
    return memalign(alignment, size);
}
void* reallocarray(void* p, size_t count, size_t size) {
    size_t total;
    if (__builtin_mul_overflow(count, size, &total)) {
        errno = ENOMEM;
        return NULL;
    }
    return realloc(p, total);
}
// The allocator's settings are not this one's: none is taken.
int mallopt(int what, int value) {
    (void)what, (void)value;
    return 0;
}
int mlock2(const void* at, size_t size, int flags) { return flags ? (int)syscall(__NR_mlock2, at, size, flags) : mlock(at, size); }

char* strchrnul(const char* s, int c) {
    while (*s && *s != (char)c) s++;
    return (char*)s;
}

// Every locale's numbers, case and dates are the C one's, as in the newer library.
double strtod_l(const char* s, char** end, locale_t l) { (void)l; return strtod(s, end); }
float strtof_l(const char* s, char** end, locale_t l) { (void)l; return strtof(s, end); }
long strtol_l(const char* s, char** end, int base, locale_t l) { (void)l; return strtol(s, end, base); }
unsigned long strtoul_l(const char* s, char** end, int base, locale_t l) { (void)l; return strtoul(s, end, base); }
double wcstod_l(const wchar_t* s, wchar_t** end, locale_t l) { (void)l; return wcstod(s, end); }
float wcstof_l(const wchar_t* s, wchar_t** end, locale_t l) { (void)l; return wcstof(s, end); }
long wcstol_l(const wchar_t* s, wchar_t** end, int base, locale_t l) { (void)l; return wcstol(s, end, base); }
unsigned long wcstoul_l(const wchar_t* s, wchar_t** end, int base, locale_t l) { (void)l; return wcstoul(s, end, base); }
char* strptime_l(const char* s, const char* format, struct tm* tm, locale_t l) { (void)l; return strptime(s, format, tm); }
size_t wcsftime_l(wchar_t* out, size_t n, const wchar_t* format, const struct tm* tm, locale_t l) { (void)l; return wcsftime(out, n, format, tm); }

// The two changes of case there are, by the numbers wctrans gives them.
wctrans_t wctrans(const char* name) {
    if (!strcmp(name, "tolower")) return (wctrans_t)1;
    if (!strcmp(name, "toupper")) return (wctrans_t)2;
    errno = EINVAL;
    return 0;
}
wint_t towctrans(wint_t c, wctrans_t what) {
    if ((uintptr_t)what == 1) return towlower(c);
    if ((uintptr_t)what == 2) return towupper(c);
    errno = EINVAL;
    return 0;
}
wctrans_t wctrans_l(const char* name, locale_t l) { (void)l; return wctrans(name); }
wint_t towctrans_l(wint_t c, wctrans_t what, locale_t l) { (void)l; return towctrans(c, what); }

// ---------------------------------------------------------------------------------------------------------------------
// Random numbers and the machine.

ssize_t getrandom(void* buf, size_t size, unsigned flags) { return syscall(__NR_getrandom, buf, size, flags); }
int getentropy(void* buf, size_t size) {
    if (size > 256) return fail(EIO);
    for (size_t done = 0; done < size;) {
        const ssize_t n = getrandom((char*)buf + done, size - done, 0);
        if (n > 0) done += (size_t)n;
        else if (errno != EINTR) return -1;
    }
    return 0;
}
unsigned __res_randomid(void) { return arc4random() & 0xffff; }

// The Android release the app runs on: the phone's, as its properties say.
int android_get_device_api_level(void) {
    char value[PROP_VALUE_MAX] = "";
    if (__system_property_get("ro.build.version.sdk", value) < 1) return -1;
    const int level = atoi(value);
    return level > 0 ? level : -1;
}

// The Android 6 library's property: a serial number, the value, then the name up to its end. Its own function to read
// one copies the name into 32 bytes, and names are longer now.
void __system_property_read_callback(const prop_info* pi, void (*callback)(void*, const char*, const char*, uint32_t), void* cookie) {
    char value[PROP_VALUE_MAX];
    __system_property_read(pi, NULL, value);
    callback(cookie, (const char*)pi + sizeof(uint32_t) + PROP_VALUE_MAX, value, __system_property_serial(pi));
}
bool __system_property_wait(const prop_info* pi, uint32_t old_serial, uint32_t* new_serial, const struct timespec* timeout) {
    // The guest's properties are a copy made at the start: none changes, so the wait is the timeout, or for good.
    if (pi) {
        const uint32_t now = __system_property_serial(pi);
        if (now != old_serial) {
            *new_serial = now;
            return true;
        }
    }
    struct timespec left = timeout ? *timeout : (struct timespec){0, 0};
    if (!timeout)
        for (;;) pause();
    while (nanosleep(&left, &left) < 0 && errno == EINTR) {}
    return false;
}

int getloadavg(double averages[], int n) {
    if (n < 0) return -1;
    if (n > 3) n = 3;
    struct sysinfo info;
    if (sysinfo(&info) < 0) return -1;
    // The kernel's averages have 16 bits after the point.
    for (int i = 0; i < n; i++) averages[i] = info.loads[i] / 65536.0;
    return n;
}

int getdomainname(char* out, size_t size) {
    struct utsname name;
    if (uname(&name) < 0) return -1;
    if (strlen(name.domainname) >= size) return fail(EINVAL);
    strcpy(out, name.domainname);
    return 0;
}
// Only root may, which an app never is.
int setdomainname(const char* name, size_t size) {
    (void)name, (void)size;
    return fail(EPERM);
}
int adjtimex(struct timex* t) {
    (void)t;
    return fail(EPERM);
}
int clock_adjtime(clockid_t clock, struct timex* t) {
    (void)clock, (void)t;
    return fail(EPERM);
}

// The limits of 64 bits in 32: one that does not fit has none.
static rlim_t narrow(uint64_t v) { return v > RLIM_INFINITY ? RLIM_INFINITY : (rlim_t)v; }
static uint64_t widen(rlim_t v) { return v == RLIM_INFINITY ? RLIM64_INFINITY : v; }
int prlimit(pid_t pid, int what, const struct rlimit* set, struct rlimit* old) {
    struct rlimit64 set64, old64;
    if (set) set64 = (struct rlimit64){widen(set->rlim_cur), widen(set->rlim_max)};
    if (prlimit64(pid, what, set ? &set64 : NULL, old ? &old64 : NULL) < 0) return -1;
    if (old) *old = (struct rlimit){narrow(old64.rlim_cur), narrow(old64.rlim_max)};
    return 0;
}

// ---------------------------------------------------------------------------------------------------------------------
// Users, groups and network names.

// Copies a group the library keeps per thread into the caller's buffer: the name, then the members it lists.
static int copy_group(const struct group* from, struct group* out, char* buf, size_t size, struct group** result) {
    *result = NULL;
    // No such group is no error.
    if (!from) return 0;
    size_t members = 0, need = strlen(from->gr_name) + 1;
    while (from->gr_mem && from->gr_mem[members]) need += strlen(from->gr_mem[members++]) + 1;
    // The list of pointers first, aligned for them.
    const size_t skip = -(uintptr_t)buf & (sizeof(char*) - 1);
    const size_t table = (members + 1) * sizeof(char*);
    if (size < skip + table + need) return ERANGE;
    out->gr_mem = (char**)(buf + skip);
    char* at = buf + skip + table;
    for (size_t i = 0; i < members; i++) {
        out->gr_mem[i] = at;
        at = stpcpy(at, from->gr_mem[i]) + 1;
    }
    out->gr_mem[members] = NULL;
    out->gr_name = at;
    strcpy(at, from->gr_name);
    out->gr_passwd = NULL;
    out->gr_gid = from->gr_gid;
    *result = out;
    return 0;
}
int getgrgid_r(gid_t id, struct group* out, char* buf, size_t size, struct group** result) {
    return copy_group(getgrgid(id), out, buf, size, result);
}
int getgrnam_r(const char* name, struct group* out, char* buf, size_t size, struct group** result) {
    return copy_group(getgrnam(name), out, buf, size, result);
}

int getlogin_r(char* out, size_t size) {
    const char* name = getlogin();
    if (!name) return ENXIO;
    return strlcpy(out, name, size) < size ? 0 : ERANGE;
}

// Android has no files of users, groups, networks or protocols to go through.
struct passwd* getpwent(void) { return NULL; }
void setpwent(void) {}
struct group* getgrent(void) { return NULL; }
void setgrent(void) {}
void endgrent(void) {}
void sethostent(int stay) { (void)stay; }
void endhostent(void) {}
struct netent* getnetent(void) { return NULL; }
void setnetent(int stay) { (void)stay; }
void endnetent(void) {}
struct protoent* getprotoent(void) { return NULL; }
void setprotoent(int stay) { (void)stay; }
void endprotoent(void) {}

const struct in6_addr in6addr_any = IN6ADDR_ANY_INIT;
const struct in6_addr in6addr_loopback = IN6ADDR_LOOPBACK_INIT;

// ---------------------------------------------------------------------------------------------------------------------
// System V IPC: no Android kernel has it.

int msgctl(int id, int op, struct msqid_ds* buf) { (void)id, (void)op, (void)buf; return fail(ENOSYS); }
int msgget(key_t key, int flags) { (void)key, (void)flags; return fail(ENOSYS); }
ssize_t msgrcv(int id, void* msg, size_t size, long type, int flags) { (void)id, (void)msg, (void)size, (void)type, (void)flags; return fail(ENOSYS); }
int msgsnd(int id, const void* msg, size_t size, int flags) { (void)id, (void)msg, (void)size, (void)flags; return fail(ENOSYS); }
int semctl(int id, int n, int op, ...) { (void)id, (void)n, (void)op; return fail(ENOSYS); }
int semget(key_t key, int n, int flags) { (void)key, (void)n, (void)flags; return fail(ENOSYS); }
int semop(int id, struct sembuf* ops, size_t n) { (void)id, (void)ops, (void)n; return fail(ENOSYS); }
int semtimedop(int id, struct sembuf* ops, size_t n, const struct timespec* t) { (void)id, (void)ops, (void)n, (void)t; return fail(ENOSYS); }
void* shmat(int id, const void* at, int flags) { (void)id, (void)at, (void)flags; return (void*)(intptr_t)fail(ENOSYS); }
int shmctl(int id, int op, struct shmid_ds* buf) { (void)id, (void)op, (void)buf; return fail(ENOSYS); }
int shmdt(const void* at) { (void)at; return fail(ENOSYS); }
int shmget(key_t key, size_t size, int flags) { (void)key, (void)size, (void)flags; return fail(ENOSYS); }

// ---------------------------------------------------------------------------------------------------------------------
// Signals past 32. sigset_t has 32 bits on 32-bit ARM; sigset64_t has the kernel's 64, in two words.

static bool bad_signal(int sig) { return sig < 1 || sig > 64; }
int sigemptyset64(sigset64_t* set) { memset(set, 0, sizeof *set); return 0; }
int sigfillset64(sigset64_t* set) { memset(set, 0xff, sizeof *set); return 0; }
int sigaddset64(sigset64_t* set, int sig) {
    if (bad_signal(sig)) return fail(EINVAL);
    ((uint32_t*)set)[(sig - 1) / 32] |= 1u << ((sig - 1) % 32);
    return 0;
}
int sigdelset64(sigset64_t* set, int sig) {
    if (bad_signal(sig)) return fail(EINVAL);
    ((uint32_t*)set)[(sig - 1) / 32] &= ~(1u << ((sig - 1) % 32));
    return 0;
}
int sigismember64(const sigset64_t* set, int sig) {
    if (bad_signal(sig)) return fail(EINVAL);
    return (((const uint32_t*)set)[(sig - 1) / 32] >> ((sig - 1) % 32)) & 1;
}

// The kernel's calls, which have always taken 64 bits.
int sigprocmask64(int how, const sigset64_t* set, sigset64_t* old) { return (int)syscall(__NR_rt_sigprocmask, how, set, old, sizeof *set); }
int pthread_sigmask64(int how, const sigset64_t* set, sigset64_t* old) {
    // The thread functions return the error and leave errno alone.
    const int before = errno;
    const int error = sigprocmask64(how, set, old) < 0 ? errno : 0;
    errno = before;
    return error;
}
int sigaction64(int sig, const struct sigaction64* set, struct sigaction64* old) {
    // The kernel's structure on 32-bit ARM, field for field.
    _Static_assert(sizeof *set == 20, "the kernel's struct sigaction");
    return (int)syscall(__NR_rt_sigaction, sig, set, old, sizeof(sigset64_t));
}
int sigpending64(sigset64_t* set) { return (int)syscall(__NR_rt_sigpending, set, sizeof *set); }
int sigsuspend64(const sigset64_t* mask) { return (int)syscall(__NR_rt_sigsuspend, mask, sizeof *mask); }
int sigtimedwait64(const sigset64_t* set, siginfo_t* info, const struct timespec* timeout) {
    return (int)syscall(__NR_rt_sigtimedwait, set, info, timeout, sizeof *set);
}
int sigwaitinfo64(const sigset64_t* set, siginfo_t* info) { return sigtimedwait64(set, info, NULL); }
int sigwait64(const sigset64_t* set, int* sig) {
    const int before = errno;
    siginfo_t info;
    // Cut short by a signal outside the set, it goes on waiting.
    while ((*sig = sigwaitinfo64(set, &info)) < 0 && errno == EINTR) {}
    const int error = *sig < 0 ? errno : 0;
    errno = before;
    return error;
}
int signalfd64(int fd, const sigset64_t* set, int flags) { return (int)syscall(__NR_signalfd4, fd, set, sizeof *set, flags); }

int ppoll64(struct pollfd* fds, nfds_t count, const struct timespec* timeout, const sigset64_t* mask) {
    // The kernel counts the timeout it is given down; the caller's stays.
    struct timespec left;
    if (timeout) left = *timeout;
    return (int)syscall(__NR_ppoll, fds, count, timeout ? &left : NULL, mask, sizeof *mask);
}
int pselect64(int n, fd_set* in, fd_set* out, fd_set* except, const struct timespec* timeout, const sigset64_t* mask) {
    struct timespec left;
    if (timeout) left = *timeout;
    // The call takes six arguments: the mask and its size go by pointer.
    const struct { const void* mask; size_t size; } with = {mask, sizeof *mask};
    return (int)syscall(__NR_pselect6, n, in, out, except, timeout ? &left : NULL, &with);
}
int epoll_pwait64(int fd, struct epoll_event* events, int max, int timeout, const sigset64_t* mask) {
    return (int)syscall(__NR_epoll_pwait, fd, events, max, timeout, mask, sizeof *mask);
}

// System V's way to handle signals, over the newer one.
static int change_mask(int how, int sig) {
    sigset64_t set;
    sigemptyset64(&set);
    return sigaddset64(&set, sig) < 0 ? -1 : sigprocmask64(how, &set, NULL);
}
int sighold(int sig) { return change_mask(SIG_BLOCK, sig); }
int sigrelse(int sig) { return change_mask(SIG_UNBLOCK, sig); }
int sigignore(int sig) {
    struct sigaction64 act = {.sa_handler = SIG_IGN};
    return sigaction64(sig, &act, NULL);
}
int sigpause(int sig) {
    sigset64_t mask;
    if (sigprocmask64(SIG_SETMASK, NULL, &mask) < 0 || sigdelset64(&mask, sig) < 0) return -1;
    return sigsuspend64(&mask);
}
sighandler_t sigset(int sig, sighandler_t handler) {
    sigset64_t old_mask;
    struct sigaction64 act = {.sa_handler = handler}, old;
    const bool hold = handler == SIG_HOLD;
    // Holding a signal leaves its handler as it is; any other sets it and lets the signal in.
    if (sigaction64(sig, hold ? NULL : &act, &old) < 0) return SIG_ERR;
    sigset64_t set;
    sigemptyset64(&set);
    if (sigaddset64(&set, sig) < 0 || sigprocmask64(hold ? SIG_BLOCK : SIG_UNBLOCK, &set, &old_mask) < 0) return SIG_ERR;
    return sigismember64(&old_mask, sig) ? SIG_HOLD : old.sa_handler;
}

// ---------------------------------------------------------------------------------------------------------------------
// Threads.

// The same moment by another clock: `until` on clock `from`, as a time on clock `to`.
static struct timespec by_clock(const struct timespec* until, clockid_t from, clockid_t to) {
    if (from == to) return *until;
    struct timespec now_from, now_to;
    clock_gettime(from, &now_from);
    clock_gettime(to, &now_to);
    // In 64 bits: a moment far off by one clock can lie past the last second that time_t has by the other.
    int64_t sec = (int64_t)until->tv_sec - now_from.tv_sec + now_to.tv_sec;
    long nsec = until->tv_nsec - now_from.tv_nsec + now_to.tv_nsec;
    // The nanoseconds came to between -1 and 2 seconds.
    if (nsec < 0) nsec += 1000000000, sec--;
    if (nsec >= 1000000000) nsec -= 1000000000, sec++;
    // A moment long past is still past, but negative it would be refused. One too far off is the last there is.
    if (sec < 0) return (struct timespec){0, 0};
    return (struct timespec){sec > INT32_MAX ? INT32_MAX : (time_t)sec, nsec};
}
static bool bad_clock(clockid_t clock) { return clock != CLOCK_MONOTONIC && clock != CLOCK_REALTIME; }
// A time that is none. The Android 6 library does not look: newer ones have no wait end by it, but what can be had at once
// is had.
static bool bad_time(const struct timespec* until) { return until->tv_nsec < 0 || until->tv_nsec >= 1000000000; }
static int unless_busy(int error) { return error == EBUSY ? EINVAL : error; }

int pthread_cond_clockwait(pthread_cond_t* cond, pthread_mutex_t* mutex, clockid_t clock, const struct timespec* until) {
    if (bad_clock(clock) || bad_time(until)) return EINVAL;
    const struct timespec at = by_clock(until, clock, CLOCK_MONOTONIC);
    return pthread_cond_timedwait_monotonic_np(cond, mutex, &at);
}
// Locks and semaphores wait by the real time in the Android 6 library.
int pthread_mutex_clocklock(pthread_mutex_t* mutex, clockid_t clock, const struct timespec* until) {
    if (bad_clock(clock)) return EINVAL;
    if (bad_time(until)) return unless_busy(pthread_mutex_trylock(mutex));
    const struct timespec at = by_clock(until, clock, CLOCK_REALTIME);
    return pthread_mutex_timedlock(mutex, &at);
}
int pthread_mutex_timedlock_monotonic_np(pthread_mutex_t* mutex, const struct timespec* until) {
    return pthread_mutex_clocklock(mutex, CLOCK_MONOTONIC, until);
}
int pthread_rwlock_clockrdlock(pthread_rwlock_t* lock, clockid_t clock, const struct timespec* until) {
    if (bad_clock(clock)) return EINVAL;
    if (bad_time(until)) return unless_busy(pthread_rwlock_tryrdlock(lock));
    const struct timespec at = by_clock(until, clock, CLOCK_REALTIME);
    return pthread_rwlock_timedrdlock(lock, &at);
}
int pthread_rwlock_clockwrlock(pthread_rwlock_t* lock, clockid_t clock, const struct timespec* until) {
    if (bad_clock(clock)) return EINVAL;
    if (bad_time(until)) return unless_busy(pthread_rwlock_trywrlock(lock));
    const struct timespec at = by_clock(until, clock, CLOCK_REALTIME);
    return pthread_rwlock_timedwrlock(lock, &at);
}
int pthread_rwlock_timedrdlock_monotonic_np(pthread_rwlock_t* lock, const struct timespec* until) {
    return pthread_rwlock_clockrdlock(lock, CLOCK_MONOTONIC, until);
}
int pthread_rwlock_timedwrlock_monotonic_np(pthread_rwlock_t* lock, const struct timespec* until) {
    return pthread_rwlock_clockwrlock(lock, CLOCK_MONOTONIC, until);
}
int sem_clockwait(sem_t* sem, clockid_t clock, const struct timespec* until) {
    if (bad_clock(clock)) return fail(EINVAL);
    if (bad_time(until)) return sem_trywait(sem) == 0 ? 0 : fail(EINVAL);
    const struct timespec at = by_clock(until, clock, CLOCK_REALTIME);
    return sem_timedwait(sem, &at);
}
int sem_timedwait_monotonic_np(sem_t* sem, const struct timespec* until) { return sem_clockwait(sem, CLOCK_MONOTONIC, until); }

// A barrier in the 32 bytes the header gives it: threads wait under a lock until enough have come.
struct Barrier {
    pthread_mutex_t lock;
    pthread_cond_t changed;
    unsigned count;   // how many make a full round
    unsigned came;    // how many came to this round
    unsigned rounds;  // rounds that were full: a waiting thread goes on when its own is over
    unsigned inside;  // threads in pthread_barrier_wait, which must leave before the barrier goes
};
_Static_assert(sizeof(struct Barrier) <= sizeof(pthread_barrier_t), "a barrier fits the header's type");

int pthread_barrier_init(pthread_barrier_t* barrier, const pthread_barrierattr_t* attr, unsigned count) {
    struct Barrier* b = (struct Barrier*)barrier;
    if (!count) return EINVAL;
    // Between processes when asked: the attribute is the number pthread_barrierattr_setpshared takes.
    const int shared = attr ? *(const int*)attr : PTHREAD_PROCESS_PRIVATE;
    memset(b, 0, sizeof *b);
    b->count = count;
    pthread_mutexattr_t lock_attr;
    pthread_mutexattr_init(&lock_attr);
    pthread_mutexattr_setpshared(&lock_attr, shared);
    pthread_mutex_init(&b->lock, &lock_attr);
    pthread_mutexattr_destroy(&lock_attr);
    pthread_condattr_t cond_attr;
    pthread_condattr_init(&cond_attr);
    pthread_condattr_setpshared(&cond_attr, shared);
    pthread_cond_init(&b->changed, &cond_attr);
    pthread_condattr_destroy(&cond_attr);
    return 0;
}
int pthread_barrier_wait(pthread_barrier_t* barrier) {
    struct Barrier* b = (struct Barrier*)barrier;
    int result = 0;
    pthread_mutex_lock(&b->lock);
    b->inside++;
    if (++b->came == b->count) {
        // The last to come opens it, begins the next round and is the one told apart.
        b->came = 0;
        b->rounds++;
        result = PTHREAD_BARRIER_SERIAL_THREAD;
        pthread_cond_broadcast(&b->changed);
    } else {
        const unsigned mine = b->rounds;
        while (b->rounds == mine) pthread_cond_wait(&b->changed, &b->lock);
    }
    // The last to leave lets a thread that destroys the barrier go on.
    if (--b->inside == 0) pthread_cond_broadcast(&b->changed);
    pthread_mutex_unlock(&b->lock);
    return result;
}
int pthread_barrier_destroy(pthread_barrier_t* barrier) {
    struct Barrier* b = (struct Barrier*)barrier;
    pthread_mutex_lock(&b->lock);
    // Waiting for a round that is not full yet: in use. Those of a round that is over are on their way out.
    if (b->came) {
        pthread_mutex_unlock(&b->lock);
        return EBUSY;
    }
    while (b->inside) pthread_cond_wait(&b->changed, &b->lock);
    pthread_mutex_unlock(&b->lock);
    pthread_cond_destroy(&b->changed);
    pthread_mutex_destroy(&b->lock);
    return 0;
}
int pthread_barrierattr_init(pthread_barrierattr_t* attr) { *(int*)attr = PTHREAD_PROCESS_PRIVATE; return 0; }
int pthread_barrierattr_destroy(pthread_barrierattr_t* attr) { *(int*)attr = -1; return 0; }
int pthread_barrierattr_getpshared(const pthread_barrierattr_t* attr, int* shared) { *shared = *(const int*)attr; return 0; }
int pthread_barrierattr_setpshared(pthread_barrierattr_t* attr, int shared) {
    if (shared != PTHREAD_PROCESS_PRIVATE && shared != PTHREAD_PROCESS_SHARED) return EINVAL;
    *(int*)attr = shared;
    return 0;
}

// A lock that does not sleep: one word, 1 while it is held.
int pthread_spin_init(pthread_spinlock_t* lock, int shared) {
    (void)shared;  // it works between processes as it is
    __atomic_store_n((int*)lock, 0, __ATOMIC_RELAXED);
    return 0;
}
int pthread_spin_destroy(pthread_spinlock_t* lock) { return __atomic_load_n((int*)lock, __ATOMIC_RELAXED) ? EBUSY : 0; }
int pthread_spin_trylock(pthread_spinlock_t* lock) { return __atomic_exchange_n((int*)lock, 1, __ATOMIC_ACQUIRE) ? EBUSY : 0; }
int pthread_spin_lock(pthread_spinlock_t* lock) {
    for (int tries = 0; pthread_spin_trylock(lock); tries++) {
        // Its holder may be waiting for this CPU: after a few looks it gets a turn.
        while (__atomic_load_n((int*)lock, __ATOMIC_RELAXED))
            if (++tries > 100) sched_yield();
    }
    return 0;
}
int pthread_spin_unlock(pthread_spinlock_t* lock) {
    __atomic_store_n((int*)lock, 0, __ATOMIC_RELEASE);
    return 0;
}

int pthread_getname_np(pthread_t thread, char* out, size_t size) {
    // The kernel's names are 15 characters and their end.
    if (size < 16) return ERANGE;
    if (pthread_equal(thread, pthread_self())) return prctl(PR_GET_NAME, out) < 0 ? errno : 0;
    const pid_t tid = pthread_gettid_np(thread);
    if (tid <= 0) return ENOENT;
    char path[64];
    snprintf(path, sizeof path, "/proc/self/task/%d/comm", tid);
    const int fd = open(path, O_RDONLY | O_CLOEXEC);
    if (fd < 0) return errno;
    const ssize_t n = read(fd, out, size - 1);
    const int error = n < 0 ? errno : 0;
    close(fd);
    if (error) return error;
    // The file ends the name with a new line.
    out[n > 0 && out[n - 1] == '\n' ? n - 1 : n] = 0;
    return 0;
}

int pthread_setschedprio(pthread_t thread, int priority) {
    int policy;
    struct sched_param param;
    const int error = pthread_getschedparam(thread, &policy, &param);
    if (error) return error;
    param.sched_priority = priority;
    return pthread_setschedparam(thread, policy, &param);
}

// Two settings the Android 6 library does not act on: kept in bits of the attribute it leaves alone, for the caller to
// read back. Threads there start with what the attribute says, and no lock lends its holder a priority.
enum { kExplicitSched = 0x20000, kInheritPriority = 0x100 };
int pthread_attr_setinheritsched(pthread_attr_t* attr, int inherit) {
    if (inherit != PTHREAD_INHERIT_SCHED && inherit != PTHREAD_EXPLICIT_SCHED) return EINVAL;
    attr->flags = (attr->flags & ~(uint32_t)kExplicitSched) | (inherit == PTHREAD_EXPLICIT_SCHED ? kExplicitSched : 0);
    return 0;
}
int pthread_attr_getinheritsched(const pthread_attr_t* attr, int* inherit) {
    *inherit = attr->flags & kExplicitSched ? PTHREAD_EXPLICIT_SCHED : PTHREAD_INHERIT_SCHED;
    return 0;
}
int pthread_mutexattr_setprotocol(pthread_mutexattr_t* attr, int protocol) {
    if (protocol != PTHREAD_PRIO_NONE && protocol != PTHREAD_PRIO_INHERIT) return EINVAL;
    *attr = (*attr & ~(long)kInheritPriority) | (protocol == PTHREAD_PRIO_INHERIT ? kInheritPriority : 0);
    return 0;
}
int pthread_mutexattr_getprotocol(const pthread_mutexattr_t* attr, int* protocol) {
    *protocol = *attr & kInheritPriority ? PTHREAD_PRIO_INHERIT : PTHREAD_PRIO_NONE;
    return 0;
}

int pthread_sigqueue(pthread_t thread, int sig, const union sigval value) {
    siginfo_t info;
    memset(&info, 0, sizeof info);
    info.si_signo = sig;
    info.si_code = SI_QUEUE;
    info.si_pid = getpid();
    info.si_uid = getuid();
    info.si_value = value;
    const int before = errno;
    const int error = syscall(__NR_rt_tgsigqueueinfo, getpid(), pthread_gettid_np(thread), sig, &info) < 0 ? errno : 0;
    errno = before;
    return error;
}

int timespec_get(struct timespec* out, int base) { return base == TIME_UTC && clock_gettime(CLOCK_REALTIME, out) == 0 ? base : 0; }

int fexecve(int fd, char* const* argv, char* const* env) {
    char path[32];
    snprintf(path, sizeof path, "/proc/self/fd/%d", fd);
    return execve(path, argv, env);
}

// ---------------------------------------------------------------------------------------------------------------------
// The descriptor sanitizer: every owner is taken at its word, as with the checks off.

uint64_t android_fdsan_create_owner_tag(enum android_fdsan_owner_type type, uint64_t tag) {
    // The type in the top byte, the tag's low bits in the rest.
    return tag ? (uint64_t)type << 56 | (tag & ((1ull << 56) - 1)) : 0;
}
const char* android_fdsan_get_tag_type(uint64_t tag) {
    (void)tag;
    return "descriptor owner";
}
uint64_t android_fdsan_get_tag_value(uint64_t tag) { return tag & ((1ull << 56) - 1); }
void android_fdsan_exchange_owner_tag(int fd, uint64_t expected, uint64_t tag) { (void)fd, (void)expected, (void)tag; }
uint64_t android_fdsan_get_owner_tag(int fd) { (void)fd; return 0; }
int android_fdsan_close_with_tag(int fd, uint64_t tag) { (void)tag; return close(fd); }
enum android_fdsan_error_level android_fdsan_get_error_level(void) { return ANDROID_FDSAN_ERROR_LEVEL_DISABLED; }
enum android_fdsan_error_level android_fdsan_set_error_level(enum android_fdsan_error_level level) {
    (void)level;
    return ANDROID_FDSAN_ERROR_LEVEL_DISABLED;
}

// ---------------------------------------------------------------------------------------------------------------------
// The dynamic linker's additions.

// No library of the Android 6 linker has two versions of a symbol to choose from. The jump keeps the caller's address,
// which RTLD_NEXT goes by.
void* dlvsym(void* handle, const char* symbol, const char* version) {
    (void)version;
    __attribute__((musttail)) return ((void* (*)(void*, const char*, const char*))(void*)dlsym)(handle, symbol, version);
}

// Every name of the guest's libmediandk.so, sorted (made from guest/libmediandk.list by tools/gen_stubs.py).
#include "media_names.h"

static int name_order(const void* a, const void* b) { return strcmp(*(const char* const*)a, *(const char* const*)b); }

// dlsym for the libraries an app loads: the runtime has the linker give them this function under that name
// (src/media_bridge.cpp). A function or name of the media library, asked for in all libraries at once (RTLD_DEFAULT), is
// looked up in that library alone, as on a phone, where no other has it: libarm32absent.so, which the C library brought
// along before any library of the app's, has a stand-in of each, which only the linker is to find for an app linked to
// one, and a function newer than the phone is then not found at all. Anything else goes to the linker's own dlsym, by a
// jump that keeps the caller's address, which RTLD_DEFAULT and RTLD_NEXT go by.
void* arm32_dlsym(void* handle, const char* symbol) {
    if (handle == RTLD_DEFAULT && symbol &&
        bsearch(&symbol, arm32_library_names, sizeof arm32_library_names / sizeof *arm32_library_names, sizeof *arm32_library_names, name_order)) {
        // Loaded at the first such question, if the app had not loaded it, and kept: a phone's process has it.
        static void* _Atomic media;
        void* library = atomic_load(&media);
        if (!library) {
            library = dlopen("libmediandk.so", RTLD_NOW);
            atomic_store(&media, library);
        }
        if (library) return dlsym(library, symbol);
    }
    __attribute__((musttail)) return dlsym(handle, symbol);
}

// Control flow integrity between libraries: the shadow says which library checks its own calls, and without one every
// call is let through, as on a phone into a library built without it.
size_t __cfi_shadow_size(void) { return 0; }
void __cfi_slowpath(uint64_t type, void* target) { (void)type, (void)target; }
void __cfi_slowpath_diag(uint64_t type, void* target, void* data) { (void)type, (void)target, (void)data; }

// ---------------------------------------------------------------------------------------------------------------------
// Complex numbers (the maths library's share). long double is double on 32-bit ARM.

double complex clog(double complex z) {
    const double x = fabs(creal(z)), y = fabs(cimag(z)), r = hypot(x, y);
    const double big = x > y ? x : y, small = x > y ? y : x;
    // Near 1 the logarithm of the length loses its digits; the square's distance from 1 keeps them.
    const double log_r = r > 0.5 && r < 2 ? 0.5 * log1p((big - 1) * (big + 1) + small * small) : log(r);
    return CMPLX(log_r, carg(z));
}
float complex clogf(float complex z) {
    const double complex r = clog(CMPLX(crealf(z), cimagf(z)));
    return CMPLXF((float)creal(r), (float)cimag(r));
}
double complex cpow(double complex a, double complex z) {
    const double r = cabs(a), x = creal(z), y = cimag(z);
    // Zero to any power but 0 is 0; to 0 it is 1, as pow has it.
    if (r == 0) return x == 0 && y == 0 ? 1 : 0;
    const double angle = carg(a);
    double length = pow(r, x), turn = x * angle;
    if (y != 0) {
        length *= exp(-y * angle);
        turn += y * log(r);
    }
    return CMPLX(length * cos(turn), length * sin(turn));
}
float complex cpowf(float complex a, float complex z) {
    const double complex r = cpow(CMPLX(crealf(a), cimagf(a)), CMPLX(crealf(z), cimagf(z)));
    return CMPLXF((float)creal(r), (float)cimag(r));
}
long double complex clogl(long double complex z) { return clog(z); }
long double complex cpowl(long double complex a, long double complex z) { return cpow(a, z); }
long double complex cexpl(long double complex z) { return cexp(z); }
long double complex csinl(long double complex z) { return csin(z); }
long double complex ccosl(long double complex z) { return ccos(z); }
long double complex ctanl(long double complex z) { return ctan(z); }
long double complex csinhl(long double complex z) { return csinh(z); }
long double complex ccoshl(long double complex z) { return ccosh(z); }
long double complex ctanhl(long double complex z) { return ctanh(z); }
long double complex casinhl(long double complex z) { return casinh(z); }
long double complex casinl(long double complex z) { return casin(z); }
long double complex cacoshl(long double complex z) { return cacosh(z); }
long double complex cacosl(long double complex z) { return cacos(z); }
long double complex catanhl(long double complex z) { return catanh(z); }
long double complex catanl(long double complex z) { return catan(z); }

// ---------------------------------------------------------------------------------------------------------------------
// The log's functions of Android 11, over those of the Android 6 library, which an app that calls these has loaded. What
// is set here holds for the messages written and asked about through here, not for the older functions.

// The Android 6 library's own, by name: this library brings no other along.
static void* log_function(const char* name) {
    void* log = dlopen("liblog.so", RTLD_NOW);
    return log ? dlsym(log, name) : NULL;
}

static _Atomic(__android_logger_function) logger;
static _Atomic(__android_aborter_function) aborter;
static atomic_int least_priority = ANDROID_LOG_DEFAULT;
static char default_tag[128];
static pthread_mutex_t tag_lock = PTHREAD_MUTEX_INITIALIZER;

int32_t __android_log_set_minimum_priority(int32_t priority) { return atomic_exchange(&least_priority, priority); }
int32_t __android_log_get_minimum_priority(void) { return atomic_load(&least_priority); }

void __android_log_set_default_tag(const char* tag) {
    pthread_mutex_lock(&tag_lock);
    strlcpy(default_tag, tag ? tag : "", sizeof default_tag);
    pthread_mutex_unlock(&tag_lock);
}

// The lower of what the property log.tag.<tag> and the program ask for, or else what the caller does.
int __android_log_is_loggable_len(int priority, const char* tag, size_t length, int otherwise) {
    char name[PROP_NAME_MAX], value[PROP_VALUE_MAX] = "";
    int least = atomic_load(&least_priority);
    // Android 6 has names of 31 letters, and none longer is set.
    if (tag && length && snprintf(name, sizeof name, "log.tag.%.*s", (int)length, tag) < (int)sizeof name) __system_property_get(name, value);
    static const char letters[] = "VDIWEFS";  // from ANDROID_LOG_VERBOSE, 2
    const char* found = value[0] ? strchr(letters, toupper((unsigned char)value[0])) : NULL;
    const int asked = found ? (int)(found - letters) + ANDROID_LOG_VERBOSE : ANDROID_LOG_DEFAULT;
    if (least == ANDROID_LOG_DEFAULT || (asked != ANDROID_LOG_DEFAULT && asked < least)) least = asked;
    return priority >= (least == ANDROID_LOG_DEFAULT ? otherwise : least);
}

// The message as the log has it: its place in the source before it, when it has one.
static const char* log_text(const struct __android_log_message* m, char* out, size_t size) {
    if (!m->file) return m->message;
    snprintf(out, size, "%s:%u] %s", m->file, m->line, m->message);
    return out;
}
void __android_log_logd_logger(const struct __android_log_message* m) {
    int (*write_to)(int, int, const char*, const char*) = (int (*)(int, int, const char*, const char*))log_function("__android_log_buf_write");
    char text[4096];
    if (write_to) write_to(m->buffer_id == LOG_ID_DEFAULT ? LOG_ID_MAIN : m->buffer_id, m->priority, m->tag, log_text(m, text, sizeof text));
}
void __android_log_stderr_logger(const struct __android_log_message* m) {
    static const char letters[] = "??VDIWEFS";
    char text[4096];
    fprintf(stderr, "%s %c %s\n", m->tag ? m->tag : "nullptr", m->priority >= 0 && m->priority < 9 ? letters[m->priority] : '?', log_text(m, text, sizeof text));
}
void __android_log_set_logger(__android_logger_function function) { atomic_store(&logger, function); }
void __android_log_write_log_message(struct __android_log_message* m) {
    char tag[sizeof default_tag];
    if (!m->tag) {
        pthread_mutex_lock(&tag_lock);
        strlcpy(tag, default_tag[0] ? default_tag : getprogname(), sizeof tag);
        pthread_mutex_unlock(&tag_lock);
        m->tag = tag;
    }
    const __android_logger_function to = atomic_load(&logger);
    (to ? to : __android_log_logd_logger)(m);
    // The tag above goes with this call.
    if (m->tag == tag) m->tag = NULL;
}

// android_set_abort_message puts the reason where a crash report shows it.
void __android_log_default_aborter(const char* message) {
    if (message) android_set_abort_message(message);
    abort();
}
void __android_log_set_aborter(__android_aborter_function function) { atomic_store(&aborter, function); }
void __android_log_call_aborter(const char* message) {
    const __android_aborter_function to = atomic_load(&aborter);
    (to ? to : __android_log_default_aborter)(message);
}
