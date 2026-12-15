// System calls whose 32-bit forms the runtime converts: select (the C library makes it pselect6),
// sched_getaffinity with the C library's 4-byte CPU set, fcntl locks and owners with 32-bit
// structures, the old stat call's 64-byte structure, output pointers that are NULL, which must
// fail with EFAULT instead of bringing the process down, the auxiliary vector read as a file,
// the process's own memory read through the kernel, the calls with 64-bit times that newer
// kernels have, named pipes, and what the log says of calls it does not know. Prints one line per check.
#define _GNU_SOURCE
#include <elf.h>
#include <errno.h>
#include <fcntl.h>
#include <linux/futex.h>
#include <poll.h>
#include <sched.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <signal.h>
#include <sys/auxv.h>
#include <sys/epoll.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/prctl.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/system_properties.h>
#include <sys/time.h>
#include <sys/uio.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

enum { kPage = 4096 };
static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

static long ms_since(const struct timespec* t0) {
    struct timespec t1;
    clock_gettime(CLOCK_MONOTONIC, &t1);
    return (t1.tv_sec - t0->tv_sec) * 1000 + (t1.tv_nsec - t0->tv_nsec) / 1000000;
}

// What sigaltstack says of the thread's stack for signals, from a handler that runs on it and from one that does not.
static stack_t in_handler;
static int change_there;
static void on_alternate(int sig) {
    (void)sig;
    stack_t none = {.ss_flags = SS_DISABLE};
    sigaltstack(NULL, &in_handler);
    errno = 0;
    change_there = sigaltstack(&none, NULL) == -1 && errno == EPERM;
}

static void signal_calls(void) {
    static char room[32768];
    stack_t old, now, mine = {.ss_sp = room, .ss_size = sizeof room};
    // The same structure for the new one and the old one: the new one is read before the old one is written.
    sigaltstack(NULL, &old);
    int r = sigaltstack(&mine, &mine);
    int same = !memcmp(&mine, &old, sizeof old);
    sigaltstack(NULL, &now);
    CHECK("sigaltstack reads back as set", r == 0 && same && now.ss_sp == room && now.ss_flags == 0 && now.ss_size == sizeof room);
    struct sigaction sa, before;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = on_alternate;
    sa.sa_flags = SA_ONSTACK;
    sigaction(SIGUSR1, &sa, &before);
    raise(SIGUSR1);
    CHECK("as in use while a handler is on it, when it cannot be changed", in_handler.ss_flags == SS_ONSTACK && in_handler.ss_sp == room && change_there);
    stack_t small = {.ss_sp = room, .ss_size = 100}, off = {.ss_flags = SS_DISABLE};
    errno = 0;
    r = sigaltstack(&small, NULL);
    int why = errno;
    sigaltstack(&off, NULL);
    sigaltstack(NULL, &now);
    CHECK("too small a one is refused, and none is SS_DISABLE", r == -1 && why == ENOMEM && now.ss_flags == SS_DISABLE);
    sigaltstack(&old, NULL);

    // sigaction in place, as with the stack.
    sa = before;
    sigaction(SIGUSR1, &sa, &sa);
    CHECK("sigaction in place", sa.sa_handler == on_alternate);
    sigaction(SIGUSR1, NULL, &sa);
    CHECK("and the new one is set", sa.sa_handler == before.sa_handler);

    // Pointers nothing is at.
    void* bad = mmap(NULL, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    munmap(bad, kPage);
    uint64_t set = 0;
    struct timespec soon = {0, 1000000};
    int wrong = 0;
#define FAULTS(call) do { errno = 0; if ((call) != -1 || errno != EFAULT) wrong++, printf("     not EFAULT: %s\n", #call); } while (0)
    FAULTS(syscall(__NR_rt_sigpending, bad, 8));
    FAULTS(syscall(__NR_rt_sigprocmask, SIG_BLOCK, bad, NULL, 8));
    FAULTS(syscall(__NR_rt_sigprocmask, SIG_BLOCK, &set, bad, 8));
    FAULTS(syscall(__NR_rt_sigaction, SIGUSR1, bad, NULL, 8));
    FAULTS(syscall(__NR_rt_sigaction, SIGUSR1, NULL, bad, 8));
    FAULTS(syscall(__NR_sigaltstack, bad, NULL));
    FAULTS(syscall(__NR_sigaltstack, NULL, bad));
    FAULTS(syscall(__NR_rt_sigsuspend, bad, 8));
    FAULTS(syscall(__NR_rt_sigtimedwait, bad, NULL, &soon, 8));
    const int s = socket(AF_UNIX, SOCK_STREAM, 0);
    FAULTS(bind(s, bad, 20));
    FAULTS(connect(s, bad, 20));
    close(s);
    CHECK("signal calls and socket addresses with a pointer to nothing", wrong == 0);
    errno = 0;
    struct sigaction ignore = {.sa_handler = SIG_IGN};
    CHECK("SIGKILL has no handler", syscall(__NR_rt_sigaction, SIGKILL, &ignore, NULL, 8) == -1 && errno == EINVAL);
}

// A named pipe made as `how` (the C library's way, the calls behind it), and a byte through it. Where the device's rules
// keep this program from making one, as they do for a shell's, the answer is theirs.
static int named_pipe(int how) {
    const char* const name = "calls.fifo";
    unlink(name);
    errno = 0;
    const int made = how == 0 ? mkfifo(name, 0600)
                     : how == 1 ? (int)syscall(__NR_mknod, name, S_IFIFO | 0600, 0)
                                : (int)syscall(__NR_mknodat, AT_FDCWD, name, S_IFIFO | 0600, 0);
    if (made != 0) {
        printf("     not made: %s\n", strerror(errno));
        return errno == EACCES || errno == EPERM;
    }
    struct stat st;
    const int fifo = stat(name, &st) == 0 && S_ISFIFO(st.st_mode) && (st.st_mode & 0777) == 0600;
    // For reading and writing at once, which waits for no other end.
    const int fd = open(name, O_RDWR | O_CLOEXEC);
    char c = 0;
    const int through = write(fd, "p", 1) == 1 && read(fd, &c, 1) == 1 && c == 'p';
    close(fd);
    errno = 0;
    const int twice = mkfifo(name, 0600) == -1 && errno == EEXIST;
    unlink(name);
    return fifo && through && twice;
}

// How many lines of the log speak of `what` after this program made a call the runtime does not know many times. The
// runtime logs to the process's own standard error, which is a file meanwhile.
static int lines_about(const char* what, int (*call)(void)) {
    const int before = dup(2), file = open("calls.log", O_RDWR | O_CREAT | O_TRUNC | O_APPEND, 0600);
    dup2(file, 2);
    int refused = 1;
    for (int i = 0; i < 100; i++) refused = refused && call() == -1;
    dup2(before, 2);
    close(before);
    char text[8192];
    lseek(file, 0, SEEK_SET);
    const ssize_t n = read(file, text, sizeof text - 1);
    close(file);
    unlink("calls.log");
    text[n > 0 ? n : 0] = 0;
    int lines = 0;
    for (const char* at = text; (at = strstr(at, what)); at++) lines++;
    return refused ? lines : -1;
}
static int odd_ioctl(void) { return ioctl(1, 0x5a5a, NULL); }
static int odd_fcntl(void) { return fcntl(1, 0x5a5a, 0); }
static int odd_prctl(void) { return prctl(0x5a5a, 0, 0, 0, 0); }
static int odd_call(void) { return (int)syscall(0x5a5a); }

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);
    signal_calls();
    CHECK("mkfifo, mknod and mknodat make a named pipe", named_pipe(0) & named_pipe(1) & named_pipe(2));
    // A program may ask over and over, and the report keeps only so many lines.
    const int told[4] = {lines_about("unhandled ioctl 0x5a5a", odd_ioctl), lines_about("unhandled fcntl 23130", odd_fcntl),
                         lines_about("unhandled prctl 23130", odd_prctl), lines_about("unhandled system call 23130", odd_call)};
    printf("     lines for 100 calls each: ioctl %d, fcntl %d, prctl %d, a system call %d\n", told[0], told[1], told[2], told[3]);
    CHECK("the log names a call it does not know once", told[0] == 1 && told[1] == 1 && told[2] == 1 && told[3] == 1);

    // More events than any program has descriptors: a program gives the room it has, however much.
    {
        static struct epoll_event events[5000];
        const int ep = epoll_create1(0);
        int ends[2];
        pipe(ends);
        struct epoll_event want = {.events = EPOLLIN, .data.u64 = 0x1122334455667788};
        epoll_ctl(ep, EPOLL_CTL_ADD, ends[0], &want);
        write(ends[1], "x", 1);
        const int n = epoll_wait(ep, events, 5000, 1000);
        CHECK("epoll_wait with room for 5000", n == 1 && events[0].data.u64 == want.data.u64);
        close(ep), close(ends[0]), close(ends[1]);
    }

    // A range reserved with no access is taken as any other.
    {
        char* reserved = mmap(NULL, 4 * kPage, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
        munmap(reserved, kPage);
        errno = 0;
        void* at = mmap(reserved, 2 * kPage, PROT_READ, MAP_PRIVATE | MAP_ANONYMOUS | 0x100000 /* MAP_FIXED_NOREPLACE */, -1, 0);
        const int taken = at == MAP_FAILED && errno == EEXIST;
        errno = 0;
        at = mmap(reserved, 2 * kPage, PROT_READ, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED | 0x100000, -1, 0);
        const int still = at == MAP_FAILED && errno == EEXIST;
        at = mmap(reserved, kPage, PROT_READ, MAP_PRIVATE | MAP_ANONYMOUS | 0x100000, -1, 0);
        CHECK("MAP_FIXED_NOREPLACE keeps a reservation, and takes what is free", taken && still && at == reserved);
        munmap(reserved, 4 * kPage);
    }

    // select with nothing to watch is a sleep: it times out and counts the timeout down.
    struct timeval tv = {0, 30000};
    struct timespec t0;
    clock_gettime(CLOCK_MONOTONIC, &t0);
    int r = select(0, NULL, NULL, NULL, &tv);
    long ms = ms_since(&t0);
    CHECK("select times out", r == 0 && ms >= 20 && tv.tv_sec == 0 && tv.tv_usec < 30000);

    // select on a pipe with a byte in it.
    int p[2];
    pipe(p);
    write(p[1], "x", 1);
    fd_set rd;
    FD_ZERO(&rd);
    FD_SET(p[0], &rd);
    struct timeval tv2 = {1, 0};
    r = select(p[0] + 1, &rd, NULL, NULL, &tv2);
    CHECK("select sees a readable pipe", r == 1 && FD_ISSET(p[0], &rd));

    // The 32-bit C library's CPU set is 4 bytes; the 64-bit kernel wants multiples of 8.
    cpu_set_t set;
    CPU_ZERO(&set);
    r = sched_getaffinity(0, sizeof set, &set);
    CHECK("sched_getaffinity with the 4-byte cpu_set_t", r == 0 && CPU_COUNT(&set) > 0);

    // A record lock through the 32-bit struct flock, and the lock query that finds no conflict
    // (a process does not conflict with its own locks).
    int fd = open("calls.tmp", O_RDWR | O_CREAT | O_TRUNC, 0600);
    write(fd, "0123456789abcdef", 16);
    struct flock fl;
    memset(&fl, 0, sizeof fl);
    fl.l_type = F_WRLCK;
    fl.l_whence = SEEK_SET;
    fl.l_len = 8;
    r = fcntl(fd, F_SETLK, &fl);
    struct flock q;
    memset(&q, 0, sizeof q);
    q.l_type = F_WRLCK;
    q.l_whence = SEEK_SET;
    q.l_len = 8;
    int r2 = fcntl(fd, F_GETLK, &q);
    CHECK("fcntl F_SETLK and F_GETLK with the 32-bit struct flock", r == 0 && r2 == 0 && q.l_type == F_UNLCK);

    // F_GETOWN_EX writes a structure through a pointer, which must be a guest address.
    struct f_owner_ex owner = {-1, -1};
    r = fcntl(fd, F_GETOWN_EX, &owner);
    CHECK("fcntl F_GETOWN_EX writes its structure", r == 0 && owner.pid == 0);

    // The old stat call (106) fills the 64-byte struct stat, not the 104-byte struct stat64.
    struct {
        unsigned char data[64];
        unsigned char canary[48];
    } st;
    memset(&st, 0xab, sizeof st);
    r = syscall(106, "calls.tmp", &st);
    uint32_t size = 0;
    memcpy(&size, st.data + 20, sizeof size);
    CHECK("old stat fills a 64-byte structure", r == 0 && size == 16 && st.canary[0] == 0xab && st.canary[39] == 0xab);
    close(fd);
    unlink("calls.tmp");

    // The guest's own property area: an Android 6 C library cannot read a newer system's.
    char abi[PROP_VALUE_MAX] = "";
    __system_property_get("ro.product.cpu.abi", abi);
    char sdk[PROP_VALUE_MAX] = "";
    __system_property_get("ro.build.version.sdk", sdk);
    printf("     ro.product.cpu.abi=%s ro.build.version.sdk=%s\n", abi, sdk);
    CHECK("system properties for a 32-bit ARM process", strcmp(abi, "armeabi-v7a") == 0 && sdk[0] != 0);

    // NULL output pointers: EFAULT from the call, as the kernel answers. These ran the host into a
    // null pointer before, so they come last.
    errno = 0;
    long c = syscall(__NR_getcwd, NULL, 128);
    CHECK("getcwd into NULL fails with EFAULT", c == -1 && errno == EFAULT);
    errno = 0;
    c = syscall(__NR_clock_gettime, CLOCK_MONOTONIC, NULL);
    CHECK("clock_gettime into NULL fails with EFAULT", c == -1 && errno == EFAULT);

    // The C library checks the random device it opens before the first of these, and ends the process if it fails.
    const unsigned random[3] = {arc4random(), arc4random(), arc4random()};
    CHECK("arc4random", random[0] != random[1] || random[1] != random[2]);

    // A language runtime loaded as a library finds the page size and the processor's features in this file: pairs of
    // 32-bit words here, whatever the host's are.
    uint32_t aux[64];
    int aux_fd = open("/proc/self/auxv", O_RDONLY | O_CLOEXEC);
    ssize_t aux_size = read(aux_fd, aux, sizeof aux);
    close(aux_fd);
    uint32_t page = 0, hwcap = 0, ended = 0;
    for (int i = 0; i + 1 < aux_size / 4 && !ended; i += 2) {
        if (aux[i] == AT_PAGESZ) page = aux[i + 1];
        if (aux[i] == AT_HWCAP) hwcap = aux[i + 1];
        ended = aux[i] == AT_NULL;
    }
    CHECK("/proc/self/auxv tells what the program was started with", page == 4096 && hwcap == getauxval(AT_HWCAP) && ended);

    // How a crash handler or an unwinder reads memory that may not be there.
    char* half = mmap(NULL, 8192, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    munmap(half + 4096, 4096);
    strcpy(half + 4090, "there");
    char copy[8] = "";
    struct iovec here = {copy, 6}, there = {half + 4090, 6};
    long whole = syscall(__NR_process_vm_readv, getpid(), &here, 1, &there, 1, 0);
    there = (struct iovec){half + 4096, 6};
    errno = 0;
    long none = syscall(__NR_process_vm_readv, getpid(), &here, 1, &there, 1, 0);
    CHECK("process_vm_readv reads memory, and fails where there is none", whole == 6 && strcmp(copy, "there") == 0 && none == -1 && errno == EFAULT);

    // Programs make these themselves where uname tells of Linux 5.1 or later.
    struct { int64_t sec, nsec; } wide, wide_left, wait64 = {0, 30000000 | 5LL << 32};  // the upper half of nsec is padding
    struct timespec narrow;
    clock_gettime(CLOCK_REALTIME, &narrow);
    long r64 = syscall(__NR_clock_gettime64, CLOCK_REALTIME, &wide);
    CHECK("clock_gettime64 tells the same time", r64 == 0 && wide.sec - narrow.tv_sec >= 0 && wide.sec - narrow.tv_sec <= 1 && wide.nsec >= 0 && wide.nsec < 1000000000);
    int word = 1;
    clock_gettime(CLOCK_MONOTONIC, &t0);
    errno = 0;
    r64 = syscall(__NR_futex_time64, &word, FUTEX_WAIT_PRIVATE, 1, &wait64, NULL, 0);
    ms = ms_since(&t0);
    CHECK("futex_time64 waits for its time", r64 == -1 && errno == ETIMEDOUT && ms >= 20 && ms < 2000 && syscall(__NR_futex_time64, &word, FUTEX_WAKE_PRIVATE, 1, NULL, NULL, 0) == 0);
    clock_gettime(CLOCK_MONOTONIC, &t0);
    r64 = syscall(__NR_clock_nanosleep_time64, CLOCK_MONOTONIC, 0, &wait64, NULL);
    long polled = syscall(__NR_ppoll_time64, NULL, 0, &wait64, NULL, 0);
    wide_left.sec = 0, wide_left.nsec = 30000000;
    long selected = syscall(__NR_pselect6_time64, 0, NULL, NULL, NULL, &wide_left, NULL);
    ms = ms_since(&t0);
    CHECK("the sleep, poll and select with 64-bit times", r64 == 0 && polled == 0 && selected == 0 && ms >= 80 && ms < 5000 && wide_left.sec == 0 && wide_left.nsec == 0);

    // A file moved only where there is none, or the answer that this cannot be done.
    close(open("calls.from", O_WRONLY | O_CREAT | O_CLOEXEC, 0600));
    close(open("calls.to", O_WRONLY | O_CREAT | O_CLOEXEC, 0600));
    errno = 0;
    long kept = syscall(__NR_renameat2, AT_FDCWD, "calls.from", AT_FDCWD, "calls.to", 1 /* RENAME_NOREPLACE */);
    int why = errno;
    long moved = syscall(__NR_renameat2, AT_FDCWD, "calls.from", AT_FDCWD, "calls.to", 0);
    CHECK("renameat2", kept == -1 && (why == EEXIST || why == EINVAL) && moved == 0 && access("calls.from", F_OK) == -1);
    unlink("calls.to");

    int status;
    errno = 0;
    CHECK("a process without children has none to wait for", waitpid(-1, &status, WNOHANG) == -1 && errno == ECHILD);

    printf("%s\n", failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return failures ? 1 : 0;
}
