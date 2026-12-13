# Dynarmic patches

The runtime builds Dynarmic (azahar-emu/dynarmic at the commit `build.sh` names) with these changes, applied in
order of their names, each once. All are against Dynarmic's own sources and keep its license (BSD Zero Clause).

| Patch | What it changes | Why |
| --- | --- | --- |
| `dynarmic-arm64-ignore-standard-fpcr.patch` | arm64 back end: with `Unsafe_IgnoreStandardFPCRValue`, ASIMD float instructions run under the current FPCR instead of switching to the standard value around each one | Two FPCR writes per instruction made NEON float code about twelve times slower; denormals and NaN payloads can differ, and other results only in a program that sets another rounding mode than to nearest |
| `dynarmic-arm64-lockfree-exclusive.patch` | arm64 back end: with `Unsafe_IgnoreGlobalMonitor`, exclusive loads and stores become a compare-and-swap against the value read, without the process-wide monitor lock | A thread preempted while holding that lock stalled every other thread's atomics |
| `dynarmic-arm64-return-stack.patch` | arm64 back end: when the code cache is full and starts over, the return stack buffer is emptied | It kept the addresses of the blocks that were there, so a function waiting for a call to return was entered in the middle of other code |
| `dynarmic-asimd-missing.patch` | A32 decoder: ASIMD instructions it did not decode (VQRSHL, VADDHN, VSUBHN, VQDMLAL, VQDMULL and their scalar forms, among others) | Real apps' NEON code uses them; undecoded, they end the app |
| `dynarmic-block-ranges.patch` | Code invalidation: block ranges kept per page, and a block's range replaced when the block is translated again | Invalidating a range walked every block; stale entries made later invalidations miss blocks |
| `dynarmic-ignore-fpsr.patch` | A new `Unsafe_IgnoreFPSR` optimization: no reading of the host FPSR around every block | Reading it made float loops 2.7 times slower; apps do not read the cumulative flags (`accuracy=exact` turns it off) |
| `dynarmic-memory-abort.patch` | `check_halt_on_memory_access` on A32 leaves the registers as the instruction that aborts found them, with the elimination of register reads and writes still on: an instruction writes a base address back after its last access, a load whose result is unused stays, and a register write that a later one makes needless is done by the accesses that need it, only when they abort: those from which on something reads the register, and the one whose own instruction sets it next, as a handler may go on behind that. The arm64 back end reads the halt reason in its own width | Upstream turns that elimination off for it on x64 (+21 % instructions in the benchmark loops, against +0.5 % so), and on arm64 the registers were not in their place |
