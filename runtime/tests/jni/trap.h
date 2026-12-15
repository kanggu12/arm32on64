// Reads the code of a function that the runtime has the phone do, for the tests of how it is called.
#pragma once

#include <stdint.h>

// The number the function's code puts in r7 for the runtime (push {r7, lr}; movw r7; movt r7; svc 0), or 0 for other code.
static inline uint32_t trap_number(const void* function) {
    const uint32_t* code = (const uint32_t*)function;
    const uint32_t low = code[1], high = code[2];
    if ((low & 0xfff0f000) != 0xe3007000 || (high & 0xfff0f000) != 0xe3407000) return 0;
    // Each half in two fields of its instruction.
    return ((high >> 4 & 0xf000) | (high & 0xfff)) << 16 | (low >> 4 & 0xf000) | (low & 0xfff);
}

// Whether other threads reach this one while the phone does the call: signals are answered meanwhile, such as the one a
// garbage collector stops every thread with. The call may take as long as it likes then.
static inline int reachable_during(const void* function) { return trap_number(function) >> 16 == 0x20; }
// Whether the call is made on the spot instead, which costs a fraction of it.
static inline int made_at_once(const void* function) { return trap_number(function) >> 16 == 0x10; }
