// Atomic updates are neither lost nor misordered, whichever way the runtime emulates the exclusive load and store
// (the global exclusive monitor, or with --fast-atomics a compare-and-swap against the value the load saw, and a count of
// the stores).
// Phases, each with a watchdog that fails the test when no thread made progress for four seconds, and an exact final check:
//   counters   threads adding to shared counters: 32-bit adds, compare-and-swap loops, four byte counters packed in
//              one word, 16-bit halves, and 64-bit adds (ldrexd)
//   sem        bionic sem_post / sem_wait / sem_timedwait: producers and consumers with the counts checked
//   spin       a spin lock taken with ldrex/strex and released with a plain store, protecting a plain counter
//   mutex      pthread mutex and condition variables under contention, a counter and a token passed round
//   aba        a stack of recycled nodes pushed and popped with ldrex/strex alone (no tag): correct with an exclusive
//              monitor, where a store between the load and the store-exclusive makes the latter fail; a
//              compare-and-swap of the value alone cannot see such a store when it writes the value that was there
//   exchange   the same with a list that some threads take whole and put back with a plain exchange, at a new address each
//              round: an exchange reads no memory between its load and its store, which a translator may make use of
//   monitor    one load-exclusive and one store-exclusive of each size, and between them, one at a time, what must make
//              the store fail: another thread that writes and puts the old value back, or writes the same value again, a
//              signal whose handler does the same, clrex, another address. And a store-exclusive that faults, after which
//              the word still works
//   barriers   two threads that each store and then load what the other stores: with a full barrier between, at least
//              one of them sees the other's store. ARMv7's instruction, and ARMv6's, a write to coprocessor 15
// Run with a phase name to run that one only.
#include <errno.h>
#include <pthread.h>
#include <sched.h>
#include <semaphore.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <time.h>
#include <unistd.h>

static atomic_long progress;
static const char* volatile phase_name = "start";
static atomic_int failures;

static void tick(void) { atomic_fetch_add(&progress, 1); }

static void check(const char* what, long long got, long long want) {
    if (got != want) {
        printf("FAIL %s: %lld, expected %lld (%lld lost)\n", what, got, want, want - got);
        atomic_fetch_add(&failures, 1);
    } else {
        printf("ok   %s: %lld\n", what, got);
    }
}

static long long now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1000LL + t.tv_nsec / 1000000;
}

static unsigned rnd(unsigned* s) {
    unsigned x = *s ? *s : 2463534242u;
    x ^= x << 13;
    x ^= x >> 17;
    x ^= x << 5;
    return *s = x;
}

// ----------------------------------------------------------------------------------------------------- counters

enum { kThreads = 12, kAdds = 60000 };
static volatile unsigned c_add, c_cas;
static volatile unsigned c_bytes;  // four byte counters
static volatile unsigned short c_half[2] __attribute__((aligned(4)));
static volatile unsigned long long c_wide __attribute__((aligned(8)));

static void* counter_thread(void* arg) {
    int me = (int)(intptr_t)arg;
    for (int i = 0; i < kAdds; i++) {
        __atomic_fetch_add(&c_add, 1, __ATOMIC_SEQ_CST);
        unsigned old = __atomic_load_n(&c_cas, __ATOMIC_RELAXED);
        while (!__atomic_compare_exchange_n(&c_cas, &old, old + 1, 1, __ATOMIC_SEQ_CST, __ATOMIC_RELAXED)) {}
        // Each thread's byte of the packed word: the byte's own counter, wrapping at 256, and every thread's wraps are
        // counted on the other side of the check.
        __atomic_fetch_add((volatile unsigned char*)&c_bytes + (me & 3), 1, __ATOMIC_SEQ_CST);
        __atomic_fetch_add(&c_half[me & 1], 1, __ATOMIC_SEQ_CST);
        __atomic_fetch_add(&c_wide, 3, __ATOMIC_SEQ_CST);
        if ((i & 1023) == 0) tick();
    }
    return NULL;
}

static void run_counters(void) {
    pthread_t t[kThreads];
    for (int i = 0; i < kThreads; i++) pthread_create(&t[i], NULL, counter_thread, (void*)(intptr_t)i);
    for (int i = 0; i < kThreads; i++) pthread_join(t[i], NULL);
    check("32-bit adds", c_add, (long long)kThreads * kAdds);
    check("compare-and-swap loops", c_cas, (long long)kThreads * kAdds);
    // Three threads per byte, each adding kAdds (mod 256 per byte).
    for (int b = 0; b < 4; b++) {
        char name[48];
        snprintf(name, sizeof name, "byte counter %d", b);
        check(name, (c_bytes >> (8 * b)) & 0xff, (3LL * kAdds) & 0xff);
    }
    for (int h = 0; h < 2; h++) {
        char name[48];
        snprintf(name, sizeof name, "16-bit counter %d", h);
        check(name, c_half[h], (6LL * kAdds) & 0xffff);
    }
    check("64-bit adds", (long long)c_wide, 3LL * kThreads * kAdds);
}

// ----------------------------------------------------------------------------------------------------- sem

enum { kProducers = 5, kConsumers = 7, kPosts = 20000 };
static sem_t sem_items;
static atomic_int consumed_total, consumed_timed;
static atomic_int consumers_stop, consumers_alive, wake_posts;

static void* sem_producer(void* arg) {
    unsigned s = (unsigned)(intptr_t)arg * 11 | 1;
    for (int i = 0; i < kPosts; i++) {
        sem_post(&sem_items);
        if (rnd(&s) % 16 == 0) sched_yield();
        if ((i & 255) == 0) tick();
    }
    return NULL;
}
static void* sem_consumer_body(void* arg) {
    int timed = (int)(intptr_t)arg & 1;
    for (;;) {
        int r;
        if (timed) {
            struct timespec ts;
            clock_gettime(CLOCK_REALTIME, &ts);
            ts.tv_nsec += 3000000;
            if (ts.tv_nsec >= 1000000000) { ts.tv_nsec -= 1000000000; ts.tv_sec++; }
            r = sem_timedwait(&sem_items, &ts);
            if (r != 0 && errno == ETIMEDOUT) {
                if (atomic_load(&consumers_stop)) {
                    // The producers are done: what is left is taken without waiting, and an empty sem ends this.
                    if (sem_trywait(&sem_items) == 0) {
                        atomic_fetch_add(&consumed_total, 1);
                        atomic_fetch_add(&consumed_timed, 1);
                        continue;
                    }
                    break;
                }
                continue;
            }
            if (r != 0 && errno == EINTR) continue;
        } else {
            // The plain wait ends when the stop flag is up and the count is empty: a poll with a timeout would do it,
            // so the plain consumers take what is there without blocking once the producers are done.
            if (atomic_load(&consumers_stop)) {
                if (sem_trywait(&sem_items) == 0) {
                    atomic_fetch_add(&consumed_total, 1);
                    continue;
                }
                break;
            }
            r = sem_wait(&sem_items);
            if (r != 0) continue;
            // sem_wait may be the last thing a consumer does before the stop: counted all the same.
        }
        atomic_fetch_add(&consumed_total, 1);
        tick();
    }
    return NULL;
}

static void* sem_consumer(void* arg) {
    sem_consumer_body(arg);
    atomic_fetch_sub(&consumers_alive, 1);
    return NULL;
}

static void run_sem(void) {
    pthread_t p[kProducers], c[kConsumers];
    sem_init(&sem_items, 0, 0);
    atomic_store(&consumers_alive, kConsumers);
    for (int i = 0; i < kConsumers; i++) pthread_create(&c[i], NULL, sem_consumer, (void*)(intptr_t)i);
    for (int i = 0; i < kProducers; i++) pthread_create(&p[i], NULL, sem_producer, (void*)(intptr_t)(i + 1));
    for (int i = 0; i < kProducers; i++) pthread_join(p[i], NULL);
    // Everything posted is waited for before the consumers are told to stop; the plain consumers sleep in sem_wait, so
    // a last post per consumer wakes them to see the flag.
    // No tick here: a post that never reaches a consumer must stop the progress for the watchdog to see.
    while (atomic_load(&consumed_total) < kProducers * kPosts) usleep(2000);
    atomic_store(&consumers_stop, 1);
    // Wake-up posts until every consumer is out: a timed one may take one meant for a sleeper.
    while (atomic_load(&consumers_alive) > 0) {
        sem_post(&sem_items);
        atomic_fetch_add(&wake_posts, 1);
        usleep(20000);
    }
    for (int i = 0; i < kConsumers; i++) pthread_join(c[i], NULL);
    int left = 0;
    sem_getvalue(&sem_items, &left);
    // Every post, the producers' and the wake-up ones, was consumed or is still in the count.
    check("posts consumed plus left", atomic_load(&consumed_total) + left, kProducers * kPosts + atomic_load(&wake_posts));
    printf("     (%d consumed, %d of them by timed waits, %d wake-up posts left)\n", atomic_load(&consumed_total), atomic_load(&consumed_timed), left);
}

// ----------------------------------------------------------------------------------------------------- spin

enum { kSpinThreads = 10, kSpinRounds = 30000 };
static volatile unsigned spin_lock;
static unsigned spin_counter;  // plain: the lock alone protects it

static inline void spin_acquire(volatile unsigned* l) {
    unsigned v, f;
    __asm__ volatile(
        "1: ldrex %0, [%2]\n"
        "   cmp %0, #0\n"
        "   bne 1b\n"
        "   mov %0, #1\n"
        "   strex %1, %0, [%2]\n"
        "   cmp %1, #0\n"
        "   bne 1b\n"
        "   dmb ish\n"
        : "=&r"(v), "=&r"(f)
        : "r"(l)
        : "cc", "memory");
}
static inline void spin_release(volatile unsigned* l) {
    __asm__ volatile("dmb ish" ::: "memory");
    *l = 0;  // a plain store, as the usual unlock
}
static void* spin_thread(void* arg) {
    (void)arg;
    for (int i = 0; i < kSpinRounds; i++) {
        spin_acquire(&spin_lock);
        unsigned v = spin_counter;
        spin_counter = v + 1;
        spin_release(&spin_lock);
        if ((i & 1023) == 0) tick();
    }
    return NULL;
}
static void run_spin(void) {
    pthread_t t[kSpinThreads];
    for (int i = 0; i < kSpinThreads; i++) pthread_create(&t[i], NULL, spin_thread, NULL);
    for (int i = 0; i < kSpinThreads; i++) pthread_join(t[i], NULL);
    check("spin lock counter", spin_counter, (long long)kSpinThreads * kSpinRounds);
}

// ----------------------------------------------------------------------------------------------------- mutex

enum { kMutexThreads = 12, kMutexRounds = 1200 };
static pthread_mutex_t mm = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t mc = PTHREAD_COND_INITIALIZER;
static long m_counter;
static int m_turn;
static void* mutex_thread(void* arg) {
    int me = (int)(intptr_t)arg;
    for (int i = 0; i < kMutexRounds; i++) {
        pthread_mutex_lock(&mm);
        m_counter++;
        pthread_mutex_unlock(&mm);
        // A token passed round the threads: each waits for its turn on the condition variable.
        pthread_mutex_lock(&mm);
        while (m_turn != me) pthread_cond_wait(&mc, &mm);
        m_turn = (m_turn + 1) % kMutexThreads;
        pthread_cond_broadcast(&mc);
        pthread_mutex_unlock(&mm);
        // Every round: the token makes all threads go round together, so a tick every 64 rounds came as twelve at once and
        // then none for 768 passes of the token, seconds on a busy machine, which the watchdog took for a stuck thread.
        tick();
    }
    return NULL;
}
static void run_mutex(void) {
    pthread_t t[kMutexThreads];
    for (int i = 0; i < kMutexThreads; i++) pthread_create(&t[i], NULL, mutex_thread, (void*)(intptr_t)i);
    for (int i = 0; i < kMutexThreads; i++) pthread_join(t[i], NULL);
    check("mutex counter", m_counter, (long long)kMutexThreads * kMutexRounds);
    check("token laps", m_turn, 0);
}

// ----------------------------------------------------------------------------------------------------- aba

enum { kNodes = 6, kAbaThreads = 8, kAbaOps = 60000 };
struct node {
    struct node* next;  // first: the asm reads it at offset 0
    long owner_uses;    // plain: only the thread that popped the node touches it
    long pad[6];
};
static struct node nodes[kNodes];
static struct node* volatile stack_head;

static inline void push_to(struct node* volatile* head, struct node* n) {
    unsigned f;
    struct node* h;
    __asm__ volatile(
        "1: ldrex %0, [%3]\n"
        "   str %0, [%2]\n"
        "   dmb ish\n"
        "   strex %1, %2, [%3]\n"
        "   cmp %1, #0\n"
        "   bne 1b\n"
        : "=&r"(h), "=&r"(f)
        : "r"(n), "r"(head)
        : "cc", "memory");
}
// The pop reads the next pointer between the load-exclusive and the store-exclusive: with a monitor, a push and pop of
// other threads in between make the store-exclusive fail; with a compare-and-swap against the head, it succeeds when
// the head is the same node again, and stores a next that is stale.
static inline struct node* pop_from(struct node* volatile* head) {
    unsigned f;
    struct node *h, *next;
    __asm__ volatile(
        "1: ldrex %0, [%3]\n"
        "   cmp %0, #0\n"
        "   beq 2f\n"
        "   ldr %2, [%0]\n"
        "   strex %1, %2, [%3]\n"
        "   cmp %1, #0\n"
        "   bne 1b\n"
        "   b 3f\n"
        "2: clrex\n"
        "3: dmb ish\n"
        : "=&r"(h), "=&r"(f), "=&r"(next)
        : "r"(head)
        : "cc", "memory");
    return h;
}
static void stack_push(struct node* n) { push_to(&stack_head, n); }
static struct node* stack_pop(void) { return pop_from(&stack_head); }
static atomic_long aba_pops;
static void* aba_thread(void* arg) {
    unsigned s = (unsigned)(intptr_t)arg * 13 | 1;
    for (int i = 0; i < kAbaOps; i++) {
        struct node* n = stack_pop();
        if (!n) {
            sched_yield();
            continue;
        }
        n->owner_uses++;  // two threads owning one node lose counts here
        atomic_fetch_add(&aba_pops, 1);
        if (rnd(&s) % 8 == 0) sched_yield();
        stack_push(n);
        if ((i & 1023) == 0) tick();
    }
    return NULL;
}
static void run_aba(void) {
    for (int i = 0; i < kNodes; i++) {
        nodes[i].owner_uses = 0;
        stack_push(&nodes[i]);
    }
    pthread_t t[kAbaThreads];
    for (int i = 0; i < kAbaThreads; i++) pthread_create(&t[i], NULL, aba_thread, (void*)(intptr_t)(i + 1));
    for (int i = 0; i < kAbaThreads; i++) pthread_join(t[i], NULL);
    // Every node is on the stack exactly once.
    int seen = 0, cyc = 0;
    for (struct node* n = stack_head; n && seen < 100; n = n->next) {
        seen++;
        if (seen > kNodes) cyc = 1;
    }
    check("nodes on the stack at the end", cyc ? 100 : seen, kNodes);
    long total = 0;
    for (int i = 0; i < kNodes; i++) total += nodes[i].owner_uses;
    check("pops counted by the nodes' owners", total, atomic_load(&aba_pops));
}

// ----------------------------------------------------------------------------------------------------- exchange

// Each round has a head of its own, eight bytes from the next, so that what the runtime may remember of an address starts
// anew. They fill 64 KB, aligned: no two share a count of the runtime's.
enum { kHeads = 8192, kListNodes = 3, kTakers = 2, kPoppers = 2, kListOps = 6 };
static struct {
    struct node* volatile head;
    int apart;
} heads[kHeads] __attribute__((aligned(65536)));
static struct node list_nodes[kListNodes];
static atomic_int list_round, list_arrived;
static atomic_long list_uses;

// Counted without an atomic instruction: two threads that have one node at the same time lose counts.
static void use(struct node* n) {
    n->owner_uses++;
    atomic_fetch_add_explicit(&list_uses, 1, memory_order_relaxed);
}

// Both lists as one.
static struct node* joined(struct node* a, struct node* b) {
    if (!a) return b;
    struct node* last = a;
    while (last->next) last = last->next;
    last->next = b;
    return a;
}

static void take_and_put_back(struct node* volatile* head) {
    struct node* list = __atomic_exchange_n(head, NULL, __ATOMIC_ACQ_REL);
    if (!list) return;
    // The second node stays here while the first is back where it was: whoever read "first, then second" before must fail.
    struct node* held = list->next;
    if (held) {
        list->next = held->next;
        held->next = NULL;
        use(held);
    }
    use(list);
    while (list) {
        // What another thread put there meanwhile comes back, and all of it goes there together.
        struct node* there = __atomic_exchange_n(head, list, __ATOMIC_ACQ_REL);
        if (there) there = joined(there, __atomic_exchange_n(head, NULL, __ATOMIC_ACQ_REL));
        list = joined(there, held);
        held = NULL;
    }
}

static void* list_thread(void* arg) {
    const int taker = (int)(intptr_t)arg < kTakers;
    for (int r = 0; r < kHeads; r++) {
        // All begin a round together: the first accesses to its head are what this is about.
        while (atomic_load(&list_round) < r) sched_yield();
        struct node* volatile* head = &heads[r].head;
        for (int i = 0; i < kListOps; i++) {
            if (taker) {
                take_and_put_back(head);
                continue;
            }
            struct node* n = pop_from(head);
            if (!n) continue;
            use(n);
            push_to(head, n);
        }
        if (atomic_fetch_add(&list_arrived, 1) + 1 < kTakers + kPoppers) continue;
        // The last one here checks the round: the nodes are there, each once, and go to the next head.
        unsigned seen = 0;
        int steps = 0;
        for (struct node* n = *head; n && steps < 10; n = n->next, steps++) seen |= 1u << (n - list_nodes);
        if (steps != kListNodes || seen != (1u << kListNodes) - 1) {
            printf("     round %d: %d nodes in the list, of these %x\n", r, steps, seen);
            atomic_fetch_add(&failures, 1);
            for (int i = 0; i < kListNodes; i++) list_nodes[i].next = i + 1 < kListNodes ? &list_nodes[i + 1] : NULL;
            *head = list_nodes;
        }
        if (r + 1 < kHeads) heads[r + 1].head = *head;
        if ((r & 63) == 0) tick();
        atomic_store(&list_arrived, 0);
        atomic_store(&list_round, r + 1);
    }
    return NULL;
}

static void run_exchange(void) {
    const int before = atomic_load(&failures);
    for (int i = 0; i < kListNodes; i++) push_to(&heads[0].head, &list_nodes[i]);
    pthread_t t[kTakers + kPoppers];
    for (int i = 0; i < kTakers + kPoppers; i++) pthread_create(&t[i], NULL, list_thread, (void*)(intptr_t)i);
    for (int i = 0; i < kTakers + kPoppers; i++) pthread_join(t[i], NULL);
    check("rounds that end with a wrong list", atomic_load(&failures) - before, 0);
    long total = 0;
    for (int i = 0; i < kListNodes; i++) total += list_nodes[i].owner_uses;
    check("uses counted by the nodes' owners", total, atomic_load(&list_uses));
}

// ----------------------------------------------------------------------------------------------------- monitor

// What the helper thread does while the other one is between its load-exclusive and its store-exclusive.
enum { kNothing, kWriteTwice, kWriteSame, kTakeAway, kSignal, kEnd };
static volatile int turn;  // one of them while it is the helper's turn, 0 when it has done it
static pthread_t monitor_main;

// The words under test, of each size, and far from them one that no load-exclusive reads.
static struct {
    volatile unsigned char b;
    volatile unsigned short h __attribute__((aligned(8)));
    volatile unsigned w __attribute__((aligned(8)));
    volatile unsigned long long d __attribute__((aligned(8)));
    char apart[4096];
    volatile unsigned other;
} cells __attribute__((aligned(64)));
// A page of 16 KB, as the host's may be: of a smaller one its other pages would keep the host's page open.
enum { kPage = 16384 };
static volatile unsigned* page;  // a word in a page of its own, whose access the helper takes away

// Loads *from exclusively, gives the helper its turn when there is something for it to do, waits for it, and stores to
// *to exclusively: the store's status, 0 when it was done. All in one piece, so that nothing else comes between.
#define PAIR(name, type, load, store)                                                                        \
    __attribute__((noinline)) static int name(volatile type* from, volatile type* to, type value, int what) { \
        type old;                                                                                            \
        int status, left;                                                                                    \
        __asm__ volatile(                                                                                    \
            load "\n"                                                                                        \
            "   cmp %[what], #0\n"                                                                           \
            "   beq 2f\n"                                                                                    \
            "   dmb ish\n"                                                                                   \
            "   str %[what], [%[turn]]\n"                                                                    \
            "1: ldr %[left], [%[turn]]\n"                                                                    \
            "   cmp %[left], #0\n"                                                                           \
            "   bne 1b\n"                                                                                    \
            "   dmb ish\n"                                                                                   \
            "2: " store "\n"                                                                                 \
            : [old] "=&r"(old), [status] "=&r"(status), [left] "=&r"(left)                                   \
            : [from] "r"(from), [to] "r"(to), [value] "r"(value), [what] "r"(what), [turn] "r"(&turn)        \
            : "cc", "memory");                                                                               \
        return status;                                                                                       \
    }
PAIR(pair8, unsigned char, "ldrexb %[old], [%[from]]", "strexb %[status], %[value], [%[to]]")
PAIR(pair16, unsigned short, "ldrexh %[old], [%[from]]", "strexh %[status], %[value], [%[to]]")
PAIR(pair32, unsigned, "ldrex %[old], [%[from]]", "strex %[status], %[value], [%[to]]")
PAIR(pair64, unsigned long long, "ldrexd %[old], %H[old], [%[from]]", "strexd %[status], %[value], %H[value], [%[to]]")

static void* monitor_helper(void* arg) {
    for (;;) {
        const int what = turn;
        if (what == kEnd) return arg;
        if (what == kNothing) {
            sched_yield();
            continue;
        }
        __sync_synchronize();
        if (what == kWriteTwice) {
            // Each word is changed and changed back: the values tell nothing.
            __atomic_fetch_add(&cells.b, 1, __ATOMIC_SEQ_CST), __atomic_fetch_sub(&cells.b, 1, __ATOMIC_SEQ_CST);
            __atomic_fetch_add(&cells.h, 1, __ATOMIC_SEQ_CST), __atomic_fetch_sub(&cells.h, 1, __ATOMIC_SEQ_CST);
            __atomic_fetch_add(&cells.w, 1, __ATOMIC_SEQ_CST), __atomic_fetch_sub(&cells.w, 1, __ATOMIC_SEQ_CST);
            __atomic_fetch_add(&cells.d, 1, __ATOMIC_SEQ_CST), __atomic_fetch_sub(&cells.d, 1, __ATOMIC_SEQ_CST);
        } else if (what == kWriteSame) {
            // Each word is written once, with the value it has.
            __atomic_exchange_n(&cells.b, cells.b, __ATOMIC_SEQ_CST);
            __atomic_exchange_n(&cells.h, cells.h, __ATOMIC_SEQ_CST);
            __atomic_exchange_n(&cells.w, cells.w, __ATOMIC_SEQ_CST);
            __atomic_exchange_n(&cells.d, cells.d, __ATOMIC_SEQ_CST);
        } else if (what == kTakeAway) {
            mprotect((void*)page, kPage, PROT_NONE);
        } else {
            // The handler ends the turn. One signal only: a second would come in the middle of another case.
            pthread_kill(monitor_main, SIGUSR1);
            while (turn == kSignal) sched_yield();
            continue;
        }
        __sync_synchronize();
        turn = kNothing;
    }
}

// The handler writes twice itself, and leaves a load-exclusive of its own open, with the same address and value.
static void monitor_signal(int sig) {
    (void)sig;
    unsigned old;
    __atomic_fetch_add(&cells.w, 1, __ATOMIC_SEQ_CST), __atomic_fetch_sub(&cells.w, 1, __ATOMIC_SEQ_CST);
    __asm__ volatile("ldrex %0, [%1]" : "=&r"(old) : "r"(&cells.w) : "memory");
    __sync_synchronize();
    turn = kNothing;
}

// The page has its access back: the store-exclusive that faulted runs again, and finds no load-exclusive before it.
static volatile int monitor_faults;
static void monitor_fault(int sig, siginfo_t* info, void* context) {
    (void)sig, (void)context;
    if (info->si_addr != (void*)page) _exit(3);
    monitor_faults++;
    mprotect((void*)page, kPage, PROT_READ | PROT_WRITE);
}

// Whether a pair that has to fail stored: its status says so, or the word it stores to changed.
#define STORED(pair, from, to, what)                            \
    ({                                                          \
        const __typeof__(*(to)) held = *(to);                   \
        pair(from, to, 99, what) == 0 || *(to) != held;         \
    })

// Pairs with nothing between them until one is done. A pair may fail for no reason, but not for ever.
#define DONE(call)                                                      \
    ({                                                                  \
        int tries = 1;                                                  \
        while ((call) != 0 && tries < 100000) tries++;                  \
        tries < 100000;                                                 \
    })

static void run_monitor(void) {
    monitor_main = pthread_self();
    page = mmap(NULL, kPage, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    struct sigaction sa, old_usr, old_segv;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = monitor_signal;
    sigaction(SIGUSR1, &sa, &old_usr);
    sa.sa_sigaction = monitor_fault;
    sa.sa_flags = SA_SIGINFO;
    sigaction(SIGSEGV, &sa, &old_segv);
    pthread_t helper;
    pthread_create(&helper, NULL, monitor_helper, NULL);
    int wrong[10] = {0};
    unsigned char b = 0;
    unsigned short h = 0;
    unsigned w = 0, p = 0;
    unsigned long long d = 0;
    for (int i = 0; i < 200; i++) {
        // Writes of another thread that put back what was there.
        wrong[0] += STORED(pair8, &cells.b, &cells.b, kWriteTwice);
        wrong[0] += STORED(pair16, &cells.h, &cells.h, kWriteTwice);
        wrong[0] += STORED(pair32, &cells.w, &cells.w, kWriteTwice);
        wrong[0] += STORED(pair64, &cells.d, &cells.d, kWriteTwice);
        // And one that writes the same value.
        wrong[7] += STORED(pair8, &cells.b, &cells.b, kWriteSame);
        wrong[7] += STORED(pair16, &cells.h, &cells.h, kWriteSame);
        wrong[7] += STORED(pair32, &cells.w, &cells.w, kWriteSame);
        wrong[7] += STORED(pair64, &cells.d, &cells.d, kWriteSame);
        // A signal between the two, whose handler leaves a load-exclusive behind.
        wrong[1] += STORED(pair32, &cells.w, &cells.w, kSignal);
        // Another address than the load's, which processors may allow within a few words of it, and not so far away.
        wrong[2] += STORED(pair32, &cells.w, &cells.other, kNothing);
        int status;
        unsigned old, other = cells.other;
        // The same with nothing between the two, and through the same register, which another address is in by then.
        __asm__ volatile("ldrex %0, [%2]\n strex %1, %4, [%3]" : "=&r"(old), "=&r"(status) : "r"(&cells.w), "r"(&cells.other), "r"(99) : "memory");
        wrong[2] += status == 0 || cells.other != other;
        volatile unsigned* at = &cells.w;
        __asm__ volatile("ldrex %0, [%2]\n add %2, %2, %3\n strex %1, %4, [%2]"
                         : "=&r"(old), "=&r"(status), "+r"(at)
                         : "r"((char*)&cells.other - (char*)&cells.w), "r"(99)
                         : "memory");
        wrong[2] += status == 0 || cells.other != other;
        // A store behind a pair that is complete, and one whose load had another pair behind it.
        int first;
        const unsigned never = 0x99999;
        __asm__ volatile("ldrex %0, [%3]\n add %0, %0, #1\n strex %1, %0, [%3]\n strex %2, %4, [%3]"
                         : "=&r"(old), "=&r"(first), "=&r"(status)
                         : "r"(&cells.w), "r"(never)
                         : "memory");
        wrong[8] += status == 0 || cells.w == never;
        __asm__ volatile("ldrex %0, [%3]\n ldrex %0, [%4]\n add %0, %0, #1\n strex %1, %0, [%4]\n strex %2, %5, [%3]"
                         : "=&r"(old), "=&r"(first), "=&r"(status)
                         : "r"(&cells.w), "r"(&cells.other), "r"(never)
                         : "memory");
        wrong[8] += status == 0 || cells.w == never;
        // A load that clrex took back.
        __asm__ volatile("ldrex %0, [%2]\n clrex\n strex %1, %3, [%2]" : "=&r"(old), "=&r"(status) : "r"(&cells.w), "r"(99) : "memory");
        wrong[3] += status == 0 || cells.w != old;
        // A store without access, which takes the fault, and then fails.
        const int before = monitor_faults;
        wrong[4] += STORED(pair32, page, page, kTakeAway);
        wrong[5] += monitor_faults != before + 1;
        // After all that each word still takes a store.
        wrong[6] += !DONE(pair8(&cells.b, &cells.b, ++b, kNothing)) || cells.b != b;
        wrong[6] += !DONE(pair16(&cells.h, &cells.h, ++h, kNothing)) || cells.h != h;
        wrong[6] += !DONE(pair32(&cells.w, &cells.w, ++w, kNothing)) || cells.w != w;
        wrong[6] += !DONE(pair64(&cells.d, &cells.d, d += 0x100000001ull, kNothing)) || cells.d != d;
        wrong[6] += !DONE(pair32(page, page, ++p, kNothing)) || *page != p;
        tick();
    }
    turn = kEnd;
    pthread_join(helper, NULL);
    sigaction(SIGUSR1, &old_usr, NULL);
    sigaction(SIGSEGV, &old_segv, NULL);
    munmap((void*)page, kPage);
    check("stores done behind two writes of another thread", wrong[0], 0);
    check("stores done behind another thread's write of the same value", wrong[7], 0);
    check("stores done behind a signal", wrong[1], 0);
    check("stores done to another address", wrong[2], 0);
    check("stores done without a load of their own", wrong[8], 0);
    check("stores done after clrex", wrong[3], 0);
    check("stores done where they faulted", wrong[4], 0);
    check("faults that did not come, or came twice", wrong[5], 0);
    check("words that take no store any more", wrong[6], 0);
}

// ----------------------------------------------------------------------------------------------------- barriers

enum { kRounds = 1000000 };
static volatile int stored[2][16] __attribute__((aligned(64)));  // a cache line for each thread, as for what follows
static int loaded[2][16] __attribute__((aligned(64)));
static int done[2][16] __attribute__((aligned(64)));
static int missed;
typedef void (*round_fn)(volatile int* mine, int value, volatile int* other, int* got);
#define ROUND(name, barrier)                                                                                       \
    __attribute__((naked, noinline, target("arm"))) static void name(volatile int* mine, int value, volatile int* other, int* got) { \
        __asm__("mov r12, #0\n str r1, [r0]\n " barrier "\n ldr r1, [r2]\n str r1, [r3]\n bx lr\n");              \
    }
ROUND(round_dmb, "dmb ish")
ROUND(round_cp15_dmb, "mcr p15, 0, r12, c7, c10, 5")
ROUND(round_cp15_dsb, "mcr p15, 0, r12, c7, c10, 4")
static round_fn round_of;
static void* barrier_thread(void* arg) {
    int me = (int)(intptr_t)arg, other = !me;
    for (int i = 1; i <= kRounds; i++) {
        round_of(&stored[me][0], i, &stored[other][0], &loaded[me][0]);
        __atomic_store_n(&done[me][0], i, __ATOMIC_SEQ_CST);
        // The other one is done with this round soon, unless it waits for a processor.
        for (int spins = 0; __atomic_load_n(&done[other][0], __ATOMIC_SEQ_CST) < i; spins++)
            if (spins > 2000) sched_yield();
        // What both loaded stays until both have passed here: the next round writes its own from the side that is done.
        if (me == 0) {
            missed += loaded[0][0] < i && loaded[1][0] < i;
            __atomic_store_n(&done[0][1], i, __ATOMIC_SEQ_CST);
        } else {
            for (int spins = 0; __atomic_load_n(&done[0][1], __ATOMIC_SEQ_CST) < i; spins++)
                if (spins > 2000) sched_yield();
        }
        if ((i & 1023) == 0) tick();
    }
    return NULL;
}
static void run_barriers(void) {
    static const struct {
        const char* name;
        round_fn fn;
    } kinds[] = {{"dmb", round_dmb}, {"mcr p15, 0, r, c7, c10, 5", round_cp15_dmb}, {"mcr p15, 0, r, c7, c10, 4", round_cp15_dsb}};
    for (unsigned k = 0; k < sizeof kinds / sizeof *kinds; k++) {
        memset((void*)stored, 0, sizeof stored);
        memset(done, 0, sizeof done);
        missed = 0;
        round_of = kinds[k].fn;
        pthread_t t[2];
        for (int i = 0; i < 2; i++) pthread_create(&t[i], NULL, barrier_thread, (void*)(intptr_t)i);
        for (int i = 0; i < 2; i++) pthread_join(t[i], NULL);
        char what[80];
        snprintf(what, sizeof what, "rounds in which neither saw the other's store, %s", kinds[k].name);
        check(what, missed, 0);
    }
}

// ----------------------------------------------------------------------------------------------------- driver

static void* watchdog(void* arg) {
    (void)arg;
    long last = -1;
    int still = 0;
    for (;;) {
        usleep(100000);
        long p = atomic_load(&progress);
        if (p != last) {
            last = p;
            still = 0;
            continue;
        }
        if (++still >= 50) {
            printf("FAIL phase %s: no progress for 5 seconds after %ld steps: a thread is stuck\n", phase_name, p);
            printf("SOME CHECKS FAILED\n");
            _exit(1);
        }
    }
}

#define PHASE(name, fn)                                    \
    do {                                                   \
        if (!only || strstr(name, only)) {                 \
            phase_name = name;                             \
            long long t0 = now_ms();                       \
            fn();                                          \
            printf("     %s took %lld ms\n", name, now_ms() - t0); \
        }                                                  \
    } while (0)

int main(int argc, char** argv) {
    const char* only = argc > 1 ? argv[1] : NULL;
    setvbuf(stdout, NULL, _IONBF, 0);
    pthread_t wd;
    pthread_create(&wd, NULL, watchdog, NULL);
    PHASE("counters", run_counters);
    PHASE("sem", run_sem);
    PHASE("spin", run_spin);
    PHASE("mutex", run_mutex);
    PHASE("aba", run_aba);
    PHASE("exchange", run_exchange);
    PHASE("monitor", run_monitor);
    PHASE("barriers", run_barriers);
    if (atomic_load(&failures)) {
        printf("SOME CHECKS FAILED\n");
        return 1;
    }
    printf("ALL CHECKS PASSED\n");
    return 7;
}
