# Dynarmic patches

The runtime builds Dynarmic (azahar-emu/dynarmic at the commit `build.sh` names) with these changes, applied in
order of their names, each once. All are against Dynarmic's own sources and keep its license (BSD Zero Clause).

| Patch | What it changes | Why |
| --- | --- | --- |
| `dynarmic-arm64-ignore-standard-fpcr.patch` | arm64 back end: with `Unsafe_IgnoreStandardFPCRValue`, ASIMD float instructions run under the current FPCR instead of switching to the standard value around each one | Two FPCR writes per instruction made NEON float code about twelve times slower; denormals and NaN payloads can differ, and other results only in a program that sets another rounding mode than to nearest |
| `dynarmic-arm64-lockfree-exclusive.patch` | arm64 back end: with `Unsafe_IgnoreGlobalMonitor`, exclusive loads and stores become a compare-and-swap against the value read, without the process-wide monitor lock | A thread preempted while holding that lock stalled every other thread's atomics |
| `dynarmic-arm64-plain-halt-check.patch` | arm64 back end: the halt flag is read with a plain load at the links between blocks | A load-acquire there, in every round of every loop, held back the loads behind it, and orders nothing: the dispatcher, which a halt leads to, reads the flag again with acquire semantics |
| `dynarmic-arm64-prelude-cache.patch` | arm64 back end: a new translator makes the instruction cache forget only the part of its code cache that has code in it | It went through all of its 64 MB, line by line and with a page fault for each page, before a thread ran its first instruction; every block does its own part as it is emitted |
| `dynarmic-arm64-return-stack.patch` | arm64 back end: when the code cache is full and starts over, the return stack buffer is emptied | It kept the addresses of the blocks that were there, so a function waiting for a call to return was entered in the middle of other code |
| `dynarmic-arm64-table-dispatch.patch` | arm64 back end: branches through a register or memory, and returns that the return stack buffer does not know, find the next block in a table (`FastDispatch`, which only the x64 back end had) | Each of them left the translated code for a lookup in C++ |
| `dynarmic-asimd-missing.patch` | A32 decoder: ASIMD instructions it did not decode (VQRSHL, VADDHN, VSUBHN, VQDMLAL, VQDMULL and their scalar forms, among others) | Real apps' NEON code uses them; undecoded, they end the app |
| `dynarmic-block-ranges.patch` | Code invalidation: block ranges kept per page, and a block's range replaced when the block is translated again | Invalidating a range walked every block; stale entries made later invalidations miss blocks |
| `dynarmic-ignore-fpsr.patch` | A new `Unsafe_IgnoreFPSR` optimization: no reading of the host FPSR around every block | Reading it made float loops 2.7 times slower; apps do not read the cumulative flags (`accuracy=exact` turns it off) |
| `dynarmic-memory-abort.patch` | `check_halt_on_memory_access` on A32 leaves the registers as the instruction that aborts found them, with the elimination of register reads and writes still on: an instruction writes a base address back after its last access, a load whose result is unused stays, and a register write that a later one makes needless is done by the accesses that need it, only when they abort: those from which on something reads the register, and the one whose own instruction sets it next, as a handler may go on behind that. The arm64 back end reads the halt reason in its own width, and looks at it after exclusive accesses as well | Upstream turns that elimination off for it on x64 (+21 % instructions in the benchmark loops, against +0.5 % so), and on arm64 the registers were not in their place |
| `dynarmic-thumb-cmp-low-registers.patch` | A32 decoder: with `define_unpredictable_behaviour`, the 16-bit `CMP` meant for high registers runs as a compare when both registers are low | The manual leaves that form UNPREDICTABLE, ARM cores compare, and a Qt library has it: an app that reached it ended |
| `dynarmic-unlinked-halts.patch` | Branches through a register or memory (x64) and returns (both back ends) look at the halt flag before they go on to the next block | A loop made of such branches alone never saw a halt: its thread took no signal and kept running code that another thread had replaced |
| `dynarmic-vanished-file-pages.patch` | The fault handler takes SIGBUS on Linux as well, and an access through the page table can fault as one through fastmem can: it goes on in the callback | Linux raises SIGBUS for a mapped page that its file no longer has, whatever the table says of it; the process ended there, with the app's handler never called |
| `dynarmic-write-counts.patch` | With `Unsafe_IgnoreGlobalMonitor` on A32, exclusive stores to the same eight bytes count themselves (`ExclusiveMonitor::WriteCount`), and one fails when another was done since its load. Both back ends do exclusive accesses inline with fastmem; the arm64 one called the callbacks for each, and on x64 the load is no longer a locked instruction. On arm64 an addition or an exchange counts itself only where that matters ([below](#exclusive-stores-that-do-not-count-themselves)) | The compare-and-swap alone does not see a store that wrote the value that was there, and lock-free lists broke; with the monitor's lock an atomic operation takes many times as long |

## Exclusive stores that do not count themselves

`dynarmic-write-counts.patch` gives each address a count, which every exclusive store to it raises: a store fails when
another was done since its load, also one that put the old value back. But a count is memory that all threads write, and
with several threads on one address it costs as much as the value. So on arm64 a store leaves the count alone when its
load is right before it, with nothing but work on registers in between, as an addition or an exchange has it. Such a
pair needs no count for itself: it might as well have loaded the value in the moment in which it stores. Other pairs, which
may have read memory between their load and their store, still have to notice it. Take such a pair, with its load L and its
store S, and any number of short ones, P:

1. L marks the count, and P looks for the mark: where it is, P counts itself. Without this S misses every P.
2. L marks the count before it reads the value. Otherwise a P may look, find no mark, and store just after L has read.
3. P looks between the two halves of the host's own exclusive pair, whose second half fails when the value was written
   since the first. So of those that store after L has read, only the first can have looked too early: the next one's first
   half comes behind that store, and so behind the mark.
4. A P that stores the value that is there already always counts itself. So the one that looked too early changes the
   value, which S compares. For S to find the old value again a later P has to put it back, and that one counts itself.
5. A store that counts itself first takes the count: it changes it from what its load read to an odd number, or fails when
   it is another, and lets go of it after the store. S does so too. So between S's look at the count and its store there
   is no store that counts itself, and the one that may not have counted is seen by the value.

The mark stays, so that the word of a mutex is counted at every store, as before. An arm64 server with four cores, two
runs, ns for one addition by 1, 2 and 4 threads on one word:

| | 1 | 2 | 4 |
| --- | --- | --- | --- |
| every store counted | 20, 20 | 326, 232 | 771, 763 |
| short pairs not counted | 14, 14 | 85, 60 | 249, 245 |
| no counts at all, which loses entries of lists | 15, 15 | 84, 95 | 293, 225 |

Where the mark is, an addition takes 1 ns longer than before (20 for 19), and a mutex the same time. Two more ideas were
measured and left out. Fetching the value for writing at the load of a short pair gained a fifth with four threads in one
run, and nothing in the other. Having the other loads wait for a store in the middle made compare-and-swap loops of four
threads 1.7 times as fast, but a spin lock or a mutex up to 1.4 times as slow in one of the two runs.

On x86-64 every store counts itself: there is no pair of instructions there whose second half fails after a write.

The phases `exchange` and `monitor` of `tests/atomics.c` test these stores.
