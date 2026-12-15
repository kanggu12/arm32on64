// The code with which the guest calls a host function: its number in r7, then svc (thread.h says which numbers there
// are). The guest's stub libraries are assembled with it (the macro in guest/traps.S); the runtime writes the same here
// for the tables of functions that it makes in guest memory, JNI's and OpenSL's. tests/host/trap_code_test.cpp compares
// the two.
#pragma once

#include <array>
#include <cstdint>
#include <cstring>

namespace arm32 {

constexpr std::array<std::uint32_t, 5> trap_code(std::uint32_t number) {
    // movw and movt take their 16 bits in two fields: the top four above the register, the other twelve at the bottom.
    const auto half = [](std::uint32_t v) { return (v & 0xf000) << 4 | (v & 0xfff); };
    return {
        0xe92d4080,                              // push {r7, lr}
        0xe3007000 | half(number & 0xffff),      // movw r7, #low
        0xe3407000 | half(number >> 16),         // movt r7, #high
        0xef000000,                              // svc 0
        0xe8bd8080,                              // pop {r7, pc}
    };
}
constexpr std::uint32_t kTrapSize = sizeof(trap_code(0));

// Writes it at `at`, the host address of kTrapSize bytes of guest memory.
inline void write_trap(std::uint8_t* at, std::uint32_t number) {
    const auto code = trap_code(number);
    std::memcpy(at, code.data(), sizeof code);
}

}  // namespace arm32
