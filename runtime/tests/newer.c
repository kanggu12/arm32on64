// Functions the C library gained after Android 6, which the guest's is: built as an app for Android 11 is, so that the
// linker meets what it meets in one, each function is called for what it is documented to do. A symbol that is missing
// ends the program before its first line. Prints one line per check.
#define _GNU_SOURCE
#include <android/fdsan.h>
#include <arpa/inet.h>
#include <complex.h>
#include <dirent.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <glob.h>
#include <grp.h>
#include <iconv.h>
#include <ifaddrs.h>
#include <langinfo.h>
#include <locale.h>
#include <math.h>
#include <net/if.h>
#include <netinet/in.h>
#include <poll.h>
#include <pthread.h>
#include <pwd.h>
#include <search.h>
#include <semaphore.h>
#include <signal.h>
#include <spawn.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdio_ext.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/ipc.h>
#include <sys/mman.h>
#include <sys/random.h>
#include <sys/resource.h>
#include <sys/shm.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/system_properties.h>
#include <sys/uio.h>
#include <threads.h>
#include <time.h>
#include <unistd.h>
#include <wchar.h>
#include <wctype.h>

static int failures = 0;
#define CHECK(name, cond) do { int ok_ = (cond); printf("%s %s\n", ok_ ? "ok  " : "FAIL", name); if (!ok_) failures++; } while (0)

// The checked versions the compiler calls with _FORTIFY_SOURCE, declared only with it.
size_t __fread_chk(void*, size_t, size_t, FILE*, size_t);
size_t __fwrite_chk(const void*, size_t, size_t, FILE*, size_t);
ssize_t __write_chk(int, const void*, size_t, size_t);

// What the ARM compiler calls for copies in the code's own sight, and for a destructor at the end of the program.
void __aeabi_memcpy(void*, const void*, size_t), __aeabi_memcpy4(void*, const void*, size_t), __aeabi_memcpy8(void*, const void*, size_t);
void __aeabi_memmove(void*, const void*, size_t), __aeabi_memmove4(void*, const void*, size_t), __aeabi_memmove8(void*, const void*, size_t);
void __aeabi_memset(void*, size_t, int), __aeabi_memset4(void*, size_t, int), __aeabi_memset8(void*, size_t, int);
void __aeabi_memclr(void*, size_t), __aeabi_memclr4(void*, size_t), __aeabi_memclr8(void*, size_t);
int __aeabi_atexit(void*, void (*)(void*), void*);
uintptr_t __gnu_Unwind_Find_exidx(uintptr_t, int*);
int android_get_application_target_sdk_version(void);
// Gone from the headers with Android 8, but not from the library.
sighandler_t bsd_signal(int, sighandler_t);

static char dir[256];
// A path in the test's own folder.
static const char* in_dir(const char* name) {
    static char path[512];
    snprintf(path, sizeof path, "%s/%s", dir, name);
    return path;
}

// Streams past 2 GB: a sparse file with a few bytes at 3 GB.
static void big_streams(void) {
    const off64_t far = 3ll << 30;
    char buf[8] = "";
    FILE* fp = fopen64(in_dir("big"), "w+");
    CHECK("fopen64", fp != NULL);
    if (!fp) return;
    CHECK("fseeko64 past 2 GB", fseeko64(fp, far, SEEK_SET) == 0 && ftello64(fp) == far);
    CHECK("ftello64 counts what is still in the buffer", fputs("abcdef", fp) >= 0 && ftello64(fp) == far + 6);
    struct stat64 st;
    CHECK("the bytes are where they were meant", fflush(fp) == 0 && fstat64(fileno(fp), &st) == 0 && st.st_size == far + 6);
    fpos64_t at;
    CHECK("fsetpos64 and read", fseeko64(fp, -4, SEEK_END) == 0 && fgetpos64(fp, &at) == 0 && fread(buf, 1, 2, fp) == 2 && !memcmp(buf, "cd", 2) &&
                                    ftello64(fp) == far + 4 && fsetpos64(fp, &at) == 0 && getc(fp) == 'c');
    CHECK("SEEK_CUR from the reader's place", fseeko64(fp, 1, SEEK_CUR) == 0 && getc(fp) == 'e');
    CHECK("ungetc is counted", ungetc('x', fp) == 'x' && ftello64(fp) == far + 4 && getc(fp) == 'x' && ftello64(fp) == far + 5);
    // Back where the library's own functions reach, and from reading to writing.
    CHECK("and back to the start", fseeko64(fp, 0, SEEK_SET) == 0 && ftell(fp) == 0 && fputs("start", fp) >= 0 && ftello64(fp) == 5);
    rewind(fp);
    CHECK("written there", fread(buf, 1, 5, fp) == 5 && !memcmp(buf, "start", 5) && getc_unlocked(fp) == 0);
    CHECK("__freading, __fwriting", __freading(fp) && !__fwriting(fp));
    fclose(fp);
    unlink(in_dir("big"));
}

// A stream over functions of the program's, with 64-bit seeks.
static char memory[16] = "0123456789";
static off64_t memory_at;
static int memory_read(void* c, char* buf, int n) {
    (void)c;
    if (n > 10 - memory_at) n = (int)(10 - memory_at);
    memcpy(buf, memory + memory_at, (size_t)n);
    memory_at += n;
    return n;
}
static fpos64_t memory_seek(void* c, fpos64_t at, int whence) {
    (void)c;
    return memory_at = whence == SEEK_SET ? at : whence == SEEK_CUR ? memory_at + at : 10 + at;
}
static int memory_close(void* c) { return c == memory ? 0 : -1; }

static void files(void) {
    big_streams();
    FILE* fp = funopen64(memory, memory_read, NULL, memory_seek, memory_close);
    CHECK("funopen64", fp && fseek(fp, 4, SEEK_SET) == 0 && getc(fp) == '4' && fseek(fp, -1, SEEK_END) == 0 && getc(fp) == '9' && fclose(fp) == 0);

    char a[4] = "", b[4] = "";
    struct iovec iov[2] = {{"abc", 3}, {"def", 3}}, in[2] = {{a, 3}, {b, 3}};
    const int fd = open(in_dir("v"), O_RDWR | O_CREAT | O_TRUNC, 0600);
    const off64_t far = (5ll << 30) + 1;
    CHECK("pwritev64, preadv64 past 4 GB", pwritev64(fd, iov, 2, far) == 6 && preadv64(fd, in, 2, far) == 6 && !strcmp(a, "abc") && !strcmp(b, "def"));
    CHECK("lockf", lockf(fd, F_LOCK, 4) == 0 && lockf(fd, F_TEST, 4) == 0 && lockf(fd, F_ULOCK, 4) == 0);
    struct statx sx;
    CHECK("statx", statx(AT_FDCWD, in_dir("v"), 0, STATX_SIZE, &sx) == 0 && sx.stx_size == (uint64_t)far + 6 && S_ISREG(sx.stx_mode));
    CHECK("statx of a descriptor", statx(fd, "", AT_EMPTY_PATH, STATX_SIZE, &sx) == 0 && sx.stx_size == (uint64_t)far + 6);
    CHECK("sync_file_range, syncfs", sync_file_range(fd, 0, 0, 0) == 0 && syncfs(fd) == 0);
    const struct timeval tv[2] = {{1000, 5}, {2000, 7}};
    struct stat st;
    CHECK("futimes", futimes(fd, tv) == 0 && fstat(fd, &st) == 0 && st.st_mtim.tv_sec == 2000 && st.st_mtim.tv_nsec == 7000);
    close(fd);
    char from[512];
    strcpy(from, in_dir("v"));
    CHECK("renameat2", renameat2(AT_FDCWD, from, AT_FDCWD, in_dir("w1"), 0) == 0 && access(in_dir("w1"), F_OK) == 0);

    const int mem = memfd_create("test", MFD_CLOEXEC);
    CHECK("memfd_create", mem >= 0 && ftruncate(mem, 4096) == 0 && mmap(NULL, 4096, PROT_READ | PROT_WRITE, MAP_SHARED, mem, 0) != MAP_FAILED);
    close(mem);

    close(open(in_dir("w2"), O_CREAT | O_WRONLY, 0600));
    glob_t g;
    CHECK("glob", glob(in_dir("w?"), 0, NULL, &g) == 0 && g.gl_pathc == 2 && strstr(g.gl_pathv[0], "/w1") && strstr(g.gl_pathv[1], "/w2"));
    globfree(&g);
    CHECK("glob with no match", glob(in_dir("z*"), 0, NULL, &g) == GLOB_NOMATCH);
    globfree(&g);
    struct dirent** list;
    const int top = open(dir, O_RDONLY | O_DIRECTORY);
    CHECK("scandirat", scandirat(top, ".", &list, NULL, alphasort) == 4 && !strcmp(list[2]->d_name, "w1"));
    close(top);
    unlink(in_dir("w1"));
    unlink(in_dir("w2"));

    // The checked calls pass what fits.
    int p[2];
    char buf[8] = "";
    pipe(p);
    fp = fdopen(p[0], "r");
    CHECK("__write_chk, __fread_chk", __write_chk(p[1], "hello", 5, 6) == 5 && __fread_chk(buf, 1, 5, fp, sizeof buf) == 5 && !strcmp(buf, "hello"));
    fclose(fp);
    close(p[1]);
}

static void text(void) {
    CHECK("strchrnul", *strchrnul("abc", 'x') == 0 && *strchrnul("abc", 'b') == 'b');
    char swapped[4] = "";
    swab("badc", swapped, 4);
    CHECK("swab", !memcmp(swapped, "abcd", 4));
    const locale_t c = newlocale(LC_ALL_MASK, "C", 0);
    char* end;
    CHECK("strtod_l, strtol_l", strtod_l("1.5x", &end, c) == 1.5 && *end == 'x' && strtol_l("-12", NULL, 10, c) == -12);
    CHECK("wcstod_l, towctrans", wcstod_l(L"2.25", NULL, c) == 2.25 && towctrans(L'a', wctrans("toupper")) == L'A');
    CHECK("nl_langinfo", !strcmp(nl_langinfo(RADIXCHAR), ".") && nl_langinfo(CODESET)[0]);
    char* const tokens[] = {"ro", "rsize", NULL};
    char options[] = "ro,rsize=32,other", *at = options, *value = NULL;
    const int first = getsubopt(&at, tokens, &value), second = getsubopt(&at, tokens, &value);
    CHECK("getsubopt", first == 0 && second == 1 && value && !strcmp(value, "32") && getsubopt(&at, tokens, &value) == -1);

    // Two Korean syllables and a character outside the basic plane, there and back.
    const char utf8[] = "\xea\xb0\x95\xec\xa7\x84\xf0\x9f\x8e\xae";
    char utf16[16], back[16];
    char *in = (char*)utf8, *out = utf16;
    size_t in_left = strlen(utf8), out_left = sizeof utf16;
    iconv_t cd = iconv_open("UTF-16LE", "UTF-8");
    CHECK("iconv to UTF-16", cd != (iconv_t)-1 && iconv(cd, &in, &in_left, &out, &out_left) == 0 && in_left == 0 && sizeof utf16 - out_left == 8 &&
                                 !memcmp(utf16, "\x15\xac\xc4\xc9\x3c\xd8\xae\xdf", 8));
    iconv_close(cd);
    cd = iconv_open("UTF-8", "UTF-16LE");
    in = utf16, out = back, in_left = 8, out_left = sizeof back;
    CHECK("iconv back", iconv(cd, &in, &in_left, &out, &out_left) == 0 && !memcmp(back, utf8, strlen(utf8)));
    iconv_close(cd);
    CHECK("iconv of an unknown encoding", iconv_open("UTF-8", "NO-SUCH") == (iconv_t)-1 && errno == EINVAL);

    ENTRY e = {"key", "data"}, *found = NULL;
    CHECK("hsearch", hcreate(10) && hsearch(e, ENTER) && (found = hsearch((ENTRY){"key", NULL}, FIND)) && !strcmp(found->data, "data"));
    hdestroy();

    void* p = aligned_alloc(64, 128);
    CHECK("aligned_alloc", p && ((uintptr_t)p & 63) == 0 && aligned_alloc(3, 3) == NULL && errno == EINVAL);
    free(p);
    CHECK("reallocarray", reallocarray(NULL, SIZE_MAX / 2, 4) == NULL && errno == ENOMEM && (p = reallocarray(NULL, 4, 4)));
    free(p);
}

// The phone's properties, read with no limit on a name.
static void saw_property(void* cookie, const char* name, const char* value, uint32_t serial) {
    (void)serial;
    snprintf(cookie, 128, "%s=%s", name, value);
}

static void machine(void) {
    unsigned char r[2][16] = {{0}};
    CHECK("getentropy, getrandom", getentropy(r[0], 16) == 0 && getrandom(r[1], 16, 0) == 16 && memcmp(r[0], r[1], 16));
    CHECK("getentropy of too much", getentropy(r, 257) == -1 && errno == EIO);
    char plain[PROP_VALUE_MAX] = "", seen[128] = "", want[128];
    const prop_info* pi = __system_property_find("ro.build.version.sdk");
    if (pi) {
        __system_property_get("ro.build.version.sdk", plain);
        __system_property_read_callback(pi, saw_property, seen);
        snprintf(want, sizeof want, "ro.build.version.sdk=%s", plain);
        CHECK("__system_property_read_callback", plain[0] && !strcmp(seen, want));
    } else {
        // No Android beneath: no properties either.
        printf("skip __system_property_read_callback (no properties here)\n");
    }
    CHECK("android_get_device_api_level", android_get_device_api_level() == (pi ? atoi(plain) : -1));
    double averages[3] = {-1, -1, -1};
    CHECK("getloadavg", getloadavg(averages, 3) == 3 && averages[0] >= 0 && averages[2] >= 0);
    struct rlimit plain_limit, limit;
    CHECK("prlimit", prlimit(0, RLIMIT_NOFILE, NULL, &limit) == 0 && getrlimit(RLIMIT_NOFILE, &plain_limit) == 0 && limit.rlim_cur == plain_limit.rlim_cur);
    struct timespec now;
    CHECK("timespec_get", timespec_get(&now, TIME_UTC) == TIME_UTC && now.tv_sec > 1000000000);
    struct group group, *found = NULL;
    char names[256];
    CHECK("getgrgid_r", getgrgid_r(0, &group, names, sizeof names, &found) == 0 && found == &group && !strcmp(group.gr_name, "root"));
    CHECK("getgrgid_r with no room", getgrgid_r(0, &group, names, 4, &found) == ERANGE && !found);
    // Calls an app cannot make on a phone: they say so.
    CHECK("shmget", shmget(IPC_PRIVATE, 4096, 0600) == -1 && errno == ENOSYS);
    char* const argv[] = {"true", NULL};
    pid_t pid;
    CHECK("posix_spawn", posix_spawn(&pid, "/system/bin/true", NULL, NULL, argv, NULL) != 0);
    CHECK("fdsan", android_fdsan_get_error_level() == ANDROID_FDSAN_ERROR_LEVEL_DISABLED && android_fdsan_close_with_tag(dup(0), 1) == 0);
    CHECK("dlvsym", dlvsym(RTLD_DEFAULT, "malloc", "LIBC") != NULL);
}

static void network(void) {
    CHECK("in6addr_loopback", IN6_IS_ADDR_LOOPBACK(&in6addr_loopback) && IN6_IS_ADDR_UNSPECIFIED(&in6addr_any));
    struct ifaddrs* list = NULL;
    int loopback = 0;
    if (getifaddrs(&list) == 0) {
        for (struct ifaddrs* i = list; i; i = i->ifa_next)
            if (i->ifa_addr && i->ifa_addr->sa_family == AF_INET && ((struct sockaddr_in*)i->ifa_addr)->sin_addr.s_addr == htonl(INADDR_LOOPBACK) &&
                !strcmp(i->ifa_name, "lo"))
                loopback = 1;
        freeifaddrs(list);
    }
    CHECK("getifaddrs finds 127.0.0.1", loopback);
    // The older way to the same list, by the kernel's calls on a socket.
    struct ifreq req[16];
    struct ifconf conf = {.ifc_len = sizeof req, .ifc_req = req};
    const int s = socket(AF_INET, SOCK_DGRAM, 0);
    loopback = 0;
    if (ioctl(s, SIOCGIFCONF, &conf) == 0)
        for (size_t i = 0; i < conf.ifc_len / sizeof *req; i++)
            if (((struct sockaddr_in*)&req[i].ifr_addr)->sin_addr.s_addr == htonl(INADDR_LOOPBACK) && !strcmp(req[i].ifr_name, "lo")) loopback = 1;
    CHECK("SIOCGIFCONF finds it too", loopback);
    struct ifreq one = {.ifr_name = "lo"};
    CHECK("SIOCGIFFLAGS", ioctl(s, SIOCGIFFLAGS, &one) == 0 && (one.ifr_flags & IFF_LOOPBACK) && (one.ifr_flags & IFF_UP));
    close(s);
    char name[IF_NAMESIZE] = "";
    CHECK("if_indextoname", if_indextoname(if_nametoindex("lo"), name) && !strcmp(name, "lo"));
}

static void handler(int sig) { (void)sig; }
static atomic_int handled;
static void on_usr1(int sig) { if (sig == SIGUSR1) atomic_fetch_add(&handled, 1); }

static void signals(void) {
    sigset64_t set, old, now;
    const int realtime = SIGRTMIN + 2;  // past 32, where sigset_t ends
    sigemptyset64(&set);
    CHECK("sigaddset64 past 32", sigaddset64(&set, realtime) == 0 && sigismember64(&set, realtime) == 1 && sigismember64(&set, SIGUSR1) == 0);
    CHECK("sigprocmask64", sigprocmask64(SIG_BLOCK, &set, &old) == 0 && sigprocmask64(SIG_BLOCK, NULL, &now) == 0 && sigismember64(&now, realtime) == 1);
    int got = 0;
    CHECK("sigwait64", raise(realtime) == 0 && sigwait64(&set, &got) == 0 && got == realtime);
    sigprocmask64(SIG_SETMASK, &old, NULL);
    struct sigaction64 act = {.sa_handler = on_usr1}, was;
    CHECK("sigaction64", sigaction64(SIGUSR1, &act, NULL) == 0 && raise(SIGUSR1) == 0 && handled == 1 && sigaction64(SIGUSR1, NULL, &was) == 0 && was.sa_handler == on_usr1);
    CHECK("sigset, sighold", sigset(SIGUSR2, handler) != SIG_ERR && sighold(SIGUSR2) == 0 && sigset(SIGUSR2, SIG_HOLD) == SIG_HOLD && sigrelse(SIGUSR2) == 0);
    struct pollfd none = {-1, 0, 0};
    const struct timespec soon = {0, 1000000};
    CHECK("ppoll64", ppoll64(&none, 1, &soon, NULL) == 0);
}

// Threads that meet at a barrier over and over: none may pass before all have come, and one each time is told apart.
enum { kThreads = 4, kRounds = 500 };
static pthread_barrier_t barrier;
static pthread_spinlock_t spin;
static int counted;  // under the spin lock
static atomic_int serial, early;
static void* meet(void* arg) {
    (void)arg;
    for (int i = 0; i < kRounds; i++) {
        pthread_spin_lock(&spin);
        counted++;
        pthread_spin_unlock(&spin);
        if (pthread_barrier_wait(&barrier) == PTHREAD_BARRIER_SERIAL_THREAD) serial++;
        // Everyone has counted this round, and nobody the next one until the second meeting.
        if (counted != (i + 1) * kThreads) early++;
        pthread_barrier_wait(&barrier);
    }
    return NULL;
}

static int thread_main(void* arg) { return *(int*)arg; }
static once_flag once = ONCE_FLAG_INIT;
static int once_calls;
static void once_main(void) { once_calls++; }
static void* sleeper(void* arg) {
    // Waits until the main thread has read its name.
    sem_wait(arg);
    return NULL;
}
static void* by_name(void* arg) {
    pthread_setname_np(pthread_self(), "renamed");
    return sleeper(arg);
}

// How long ago a time was, in milliseconds.
static long since_ms(const struct timespec* t0) {
    struct timespec t1;
    clock_gettime(CLOCK_MONOTONIC, &t1);
    return (t1.tv_sec - t0->tv_sec) * 1000 + (t1.tv_nsec - t0->tv_nsec) / 1000000;
}

static void threads(void) {
    pthread_t t[kThreads];
    pthread_barrier_init(&barrier, NULL, kThreads);
    pthread_spin_init(&spin, PTHREAD_PROCESS_PRIVATE);
    for (int i = 0; i < kThreads; i++) pthread_create(&t[i], NULL, meet, NULL);
    for (int i = 0; i < kThreads; i++) pthread_join(t[i], NULL);
    CHECK("pthread_barrier, pthread_spin", counted == kThreads * kRounds && serial == kRounds && early == 0);
    CHECK("pthread_barrier_destroy", pthread_barrier_destroy(&barrier) == 0 && pthread_spin_destroy(&spin) == 0);

    thrd_t thread;
    int value = 42, result = 0;
    mtx_t lock;
    cnd_t cond;
    CHECK("thrd_create, thrd_join", thrd_create(&thread, thread_main, &value) == thrd_success && thrd_join(thread, &result) == thrd_success && result == 42);
    CHECK("mtx_lock, cnd_signal", mtx_init(&lock, mtx_plain) == thrd_success && mtx_lock(&lock) == thrd_success && cnd_init(&cond) == thrd_success &&
                                      cnd_signal(&cond) == thrd_success && mtx_unlock(&lock) == thrd_success);
    call_once(&once, once_main);
    call_once(&once, once_main);
    CHECK("call_once", once_calls == 1);

    // Each wait ends 50 ms on, by the clock it was given.
    struct timespec t0, until;
    pthread_mutex_t m = PTHREAD_MUTEX_INITIALIZER;
    pthread_cond_t c = PTHREAD_COND_INITIALIZER;
    sem_t sem;
    sem_init(&sem, 0, 0);
    for (int i = 0; i < 2; i++) {
        const clockid_t clock = i ? CLOCK_REALTIME : CLOCK_MONOTONIC;
        clock_gettime(CLOCK_MONOTONIC, &t0);
        clock_gettime(clock, &until);
        until.tv_nsec += 50000000;
        if (until.tv_nsec >= 1000000000) until.tv_nsec -= 1000000000, until.tv_sec++;
        pthread_mutex_lock(&m);
        const int error = pthread_cond_clockwait(&c, &m, clock, &until);
        long ms = since_ms(&t0);
        CHECK(i ? "pthread_cond_clockwait, real time" : "pthread_cond_clockwait, monotonic", error == ETIMEDOUT && ms >= 49 && ms < 2000);
        // Held already, by this thread: the time is over and it stays held.
        CHECK("pthread_mutex_clocklock", pthread_mutex_clocklock(&m, clock, &until) == ETIMEDOUT);
        pthread_mutex_unlock(&m);
        CHECK("sem_clockwait", sem_clockwait(&sem, clock, &until) == -1 && errno == ETIMEDOUT);
    }

    char name[16] = "";
    pthread_t named;
    pthread_create(&named, NULL, by_name, &sem);
    // Its name changes as it starts.
    for (int i = 0; i < 200 && strcmp(name, "renamed"); i++) {
        usleep(5000);
        if (pthread_getname_np(named, name, sizeof name)) break;
    }
    CHECK("pthread_getname_np of another thread", !strcmp(name, "renamed"));
    sem_post(&sem);
    pthread_join(named, NULL);
    pthread_setname_np(pthread_self(), "main thread");
    CHECK("pthread_getname_np of this one", pthread_getname_np(pthread_self(), name, sizeof name) == 0 && !strcmp(name, "main thread"));

    pthread_attr_t attr;
    int inherit = -1, protocol = -1;
    pthread_attr_init(&attr);
    CHECK("pthread_attr_setinheritsched", pthread_attr_setinheritsched(&attr, PTHREAD_EXPLICIT_SCHED) == 0 &&
                                              pthread_attr_getinheritsched(&attr, &inherit) == 0 && inherit == PTHREAD_EXPLICIT_SCHED);
    pthread_mutexattr_t mutex_attr;
    pthread_mutexattr_init(&mutex_attr);
    CHECK("pthread_mutexattr_setprotocol", pthread_mutexattr_setprotocol(&mutex_attr, PTHREAD_PRIO_INHERIT) == 0 &&
                                               pthread_mutexattr_getprotocol(&mutex_attr, &protocol) == 0 && protocol == PTHREAD_PRIO_INHERIT);
    pthread_mutex_t with;
    CHECK("a lock with that attribute", pthread_mutex_init(&with, &mutex_attr) == 0 && pthread_mutex_lock(&with) == 0 && pthread_mutex_unlock(&with) == 0);
}

// What each wait below is for. Another thread has all of it for a while and then lets go.
static pthread_mutex_t held_mutex = PTHREAD_MUTEX_INITIALIZER;
static pthread_rwlock_t held_lock = PTHREAD_RWLOCK_INITIALIZER;
static sem_t held_sem;
static atomic_int holding, changed;
static void* hold(void* signal_to) {
    pthread_mutex_lock(&held_mutex);
    pthread_rwlock_wrlock(&held_lock);
    holding = 1;
    usleep(100000);
    pthread_mutex_unlock(&held_mutex);
    pthread_rwlock_unlock(&held_lock);
    sem_post(&held_sem);
    // Whoever waits on it holds the lock until then.
    pthread_mutex_lock(&held_mutex);
    changed = 1;
    pthread_cond_signal(signal_to);
    pthread_mutex_unlock(&held_mutex);
    return NULL;
}
static int cond_wait_until(clockid_t clock, const struct timespec* until) {
    static pthread_cond_t cond;
    pthread_cond_init(&cond, NULL);
    changed = 0;
    pthread_t t;
    int error = 0;
    pthread_mutex_lock(&held_mutex);
    pthread_create(&t, NULL, hold, &cond);
    while (!changed && !error) error = pthread_cond_clockwait(&cond, &held_mutex, clock, until);
    pthread_mutex_unlock(&held_mutex);
    pthread_join(t, NULL);
    while (sem_trywait(&held_sem) == 0) {}
    return error;
}
static int mutex_wait_until(clockid_t clock, const struct timespec* until) {
    const int error = pthread_mutex_clocklock(&held_mutex, clock, until);
    if (!error) pthread_mutex_unlock(&held_mutex);
    return error;
}
static int read_wait_until(clockid_t clock, const struct timespec* until) {
    const int error = pthread_rwlock_clockrdlock(&held_lock, clock, until);
    if (!error) pthread_rwlock_unlock(&held_lock);
    return error;
}
static int write_wait_until(clockid_t clock, const struct timespec* until) {
    const int error = pthread_rwlock_clockwrlock(&held_lock, clock, until);
    if (!error) pthread_rwlock_unlock(&held_lock);
    return error;
}
static int sem_wait_until(clockid_t clock, const struct timespec* until) { return sem_clockwait(&held_sem, clock, until) ? errno : 0; }
// The same without a clock to choose.
static int mutex_np(clockid_t clock, const struct timespec* until) {
    (void)clock;
    const int error = pthread_mutex_timedlock_monotonic_np(&held_mutex, until);
    if (!error) pthread_mutex_unlock(&held_mutex);
    return error;
}
static int read_np(clockid_t clock, const struct timespec* until) {
    (void)clock;
    const int error = pthread_rwlock_timedrdlock_monotonic_np(&held_lock, until);
    if (!error) pthread_rwlock_unlock(&held_lock);
    return error;
}
static int write_np(clockid_t clock, const struct timespec* until) {
    (void)clock;
    const int error = pthread_rwlock_timedwrlock_monotonic_np(&held_lock, until);
    if (!error) pthread_rwlock_unlock(&held_lock);
    return error;
}
static int sem_np(clockid_t clock, const struct timespec* until) {
    (void)clock;
    return sem_timedwait_monotonic_np(&held_sem, until) ? errno : 0;
}
// A program that means to wait for ever names a moment as far off as it can: the wait ends when the thing is there, by
// either clock, and not at once. One that names none (a nanosecond past the second) is told so.
static void distant(void) {
    static const struct {
        const char* name;
        int (*wait)(clockid_t clock, const struct timespec* until);
    } all[] = {
        {"pthread_mutex_clocklock", mutex_wait_until}, {"pthread_rwlock_clockrdlock", read_wait_until}, {"pthread_rwlock_clockwrlock", write_wait_until},
        {"sem_clockwait", sem_wait_until}, {"pthread_mutex_timedlock_monotonic_np", mutex_np}, {"pthread_rwlock_timedrdlock_monotonic_np", read_np},
        {"pthread_rwlock_timedwrlock_monotonic_np", write_np}, {"sem_timedwait_monotonic_np", sem_np},
    };
    static const time_t ends[] = {INT32_MAX, INT32_MAX - 1000000000, 400000000};
    sem_init(&held_sem, 0, 0);
    for (size_t i = 0; i < sizeof all / sizeof *all; i++) {
        int error = 0, refused = 0;
        for (size_t k = 0; k < sizeof ends / sizeof *ends && !error; k++) {
            pthread_cond_t nobody = PTHREAD_COND_INITIALIZER;
            pthread_t t;
            holding = 0;
            pthread_create(&t, NULL, hold, &nobody);
            while (!holding) usleep(1000);
            const struct timespec until = {ends[k], 999999999}, none = {ends[k], 1000000000};
            refused = all[i].wait(CLOCK_MONOTONIC, &none);
            error = all[i].wait(CLOCK_MONOTONIC, &until);
            pthread_join(t, NULL);
            while (sem_trywait(&held_sem) == 0) {}
            if (error) printf("     until %ld s: %s\n", (long)ends[k], strerror(error));
        }
        char name[80];
        snprintf(name, sizeof name, "%s to a distant moment", all[i].name);
        CHECK(name, error == 0 && refused == EINVAL);
    }
    const struct timespec last = {INT32_MAX, 999999999};
    CHECK("pthread_cond_clockwait to a distant moment", cond_wait_until(CLOCK_MONOTONIC, &last) == 0 && cond_wait_until(CLOCK_REALTIME, &last) == 0);
}

// The word of its storage that a thread has for itself since Android 10 (TLS_SLOT_APP): language runtimes keep their
// state there, through every call of the C library.
static void* own_word(void* unused) {
    (void)unused;
    void** word;
    __asm__("mrc p15, 0, %0, c13, c0, 3" : "=r"(word));  // the thread's storage
    word += 2;
    *word = &word;
    errno = 0;
    int failed = open("/no/such/file", O_RDONLY);
    dlopen("no_such_library.so", RTLD_NOW);
    return failed == -1 && errno != 0 && *word == &word ? word : NULL;
}
static void storage(void) {
    void* result = NULL;
    pthread_t thread;
    if (pthread_create(&thread, NULL, own_word, NULL) == 0) pthread_join(thread, &result);
    CHECK("the app's word of a thread's storage", own_word(NULL) && result);
}

static int near(double complex a, double complex b) { return cabs(a - b) < 1e-12; }
static void maths(void) {
    CHECK("clog", near(clog(CMPLX(-1, 0)), CMPLX(0, M_PI)) && near(clog(CMPLX(3, 4)), CMPLX(log(5), atan2(4, 3))));
    // A length of 1 + 5e-17, which log(hypot()) takes for 1.
    CHECK("clog near 1", fabs(creal(clog(CMPLX(1, 1e-8))) - 5e-17) < 1e-24);
    CHECK("cpow", near(cpow(CMPLX(0, 1), 2), -1) && near(cpow(M_E, CMPLX(0, M_PI)), -1) && cpow(0, 2) == 0 && cpow(0, 0) == 1);
}

// Ends the test instead of main: the last line is printed only when the destructor runs, with its object.
static void at_the_end(void* failed) { printf("%s\n", *(int*)failed ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED"); }

// Functions the Android 6 library has under a version of its own, so that the name alone does not find them.
static void compiler(void) {
    static void (*const copies[])(void*, const void*, size_t) = {__aeabi_memcpy, __aeabi_memcpy4, __aeabi_memcpy8, __aeabi_memmove, __aeabi_memmove4, __aeabi_memmove8};
    static void (*const sets[])(void*, size_t, int) = {__aeabi_memset, __aeabi_memset4, __aeabi_memset8};
    static void (*const clears[])(void*, size_t) = {__aeabi_memclr, __aeabi_memclr4, __aeabi_memclr8};
    _Alignas(8) char from[40], to[40];
    for (int i = 0; i < 40; ++i) from[i] = (char)(i + 1);
    int right = 1;
    for (int i = 0; i < 6; ++i) {
        memset(to, 0, sizeof to);
        copies[i](to, from, 33);
        right &= memcmp(to, from, 33) == 0 && to[33] == 0;
    }
    CHECK("__aeabi_memcpy and __aeabi_memmove", right);
    memcpy(to, from, sizeof to);
    __aeabi_memmove(to + 1, to, 30);
    CHECK("__aeabi_memmove within itself", memcmp(to + 1, from, 30) == 0 && to[31] == 32);
    for (int i = 0; i < 3; ++i) {
        memset(to, 1, sizeof to);
        sets[i](to, 33, 7);
        right &= to[0] == 7 && to[32] == 7 && to[33] == 1;
        clears[i](to, 32);
        right &= to[0] == 0 && to[31] == 0 && to[32] == 7;
    }
    CHECK("__aeabi_memset and __aeabi_memclr", right);
    int count = 0;
    CHECK("__gnu_Unwind_Find_exidx", __gnu_Unwind_Find_exidx((uintptr_t)&compiler, &count) != 0 && count > 0);
    CHECK("android_get_application_target_sdk_version", android_get_application_target_sdk_version() >= 23);
    CHECK("bsd_signal", bsd_signal(SIGUSR2, SIG_IGN) == SIG_DFL && bsd_signal(SIGUSR2, SIG_DFL) == SIG_IGN);
    endpwent();
}

int main(int argc, char** argv) {
    setvbuf(stdout, NULL, _IONBF, 0);  // what was reached shows even if the program ends early
    // A folder of its own in the one given, or in the current one.
    snprintf(dir, sizeof dir, "%s/newer-XXXXXX", argc > 2 ? argv[2] : ".");
    if (!mkdtemp(dir)) { printf("FAIL no folder to work in (%s)\n", strerror(errno)); return 1; }
    compiler();
    files();
    text();
    machine();
    network();
    signals();
    threads();
    distant();
    maths();
    storage();
    // Found by name too, as libraries look for functions they can do without; and what nobody has stays missing.
    void* libc = dlopen("libc.so", RTLD_NOW);
    CHECK("dlsym(RTLD_DEFAULT)", dlsym(RTLD_DEFAULT, "getrandom") != NULL);
    CHECK("dlsym(libc)", libc && dlsym(libc, "getrandom") && !dlsym(libc, "no_such_function") && !dlsym(libc, "async_safe_format_log"));
    void* own = dlopen(argc > 1 ? argv[1] : "./libnewer.so", RTLD_NOW);
    char* (*call)(void) = own ? (char* (*)(void))dlsym(own, "own_strchrnul") : NULL;
    CHECK("a library's own function comes first", call && !strcmp(call(), "own"));
    rmdir(dir);
    if (__aeabi_atexit(&failures, at_the_end, NULL) != 0) printf("FAIL __aeabi_atexit\n");
    return failures ? 1 : 0;
}
