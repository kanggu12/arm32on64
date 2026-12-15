// Checks that the code the runtime writes for a call into itself (src/trap_code.h) is the one the guest's stub libraries
// are assembled with (guest/traps.S), on the build machine:
//   c++ -std=c++20 -Isrc tests/host/trap_code_test.cpp -o trap_code_test && ./trap_code_test
#include "trap_code.h"

#include <cstdio>
#include <fstream>
#include <string>
#include <vector>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

// The instructions of the macro `trap`, one a line as they are written there.
std::vector<std::string> macro() {
    const std::string here = __FILE__;
    std::ifstream file(here.substr(0, here.rfind('/')) + "/../../guest/traps.S");
    std::vector<std::string> lines;
    bool inside = false;
    for (std::string line; std::getline(file, line);) {
        if (line.rfind(".macro trap ", 0) == 0) inside = true;
        else if (line == ".endm") break;
        // Not the label and the directives, which make no code.
        else if (inside && line.rfind("    ", 0) == 0 && line[4] != '.') lines.push_back(line.substr(4));
    }
    return lines;
}

// What the ARM architecture's manual gives for each of them, for a number. 0 for any other instruction: the macro has
// changed then, and src/trap_code.h has to as well.
std::uint32_t assembled(const std::string& line, std::uint32_t number) {
    const std::uint32_t low = number & 0xffff, high = number >> 16;
    if (line == "push {r7, lr}") return 0xe92d4080;
    if (line == "movw r7, #(\\number & 0xffff)") return 0xe3007000 + (low >> 12) * 0x10000 + low % 0x1000;
    if (line == "movt r7, #(\\number >> 16)") return 0xe3407000 + (high >> 12) * 0x10000 + high % 0x1000;
    if (line == "svc #0") return 0xef000000;
    if (line == "pop {r7, pc}") return 0xe8bd8080;
    return 0;
}

}  // namespace

int main() {
    const auto lines = macro();
    check(lines.size() * 4 == arm32::kTrapSize, "as many instructions as the macro has");
    // Numbers of the simple and the reentrant functions, and one with every bit of both halves.
    for (const std::uint32_t number : {0x00100000u, 0x00103123u, 0x00202abcu, 0x00f0f001u, 0xffffffffu}) {
        const auto code = arm32::trap_code(number);
        bool same = lines.size() == code.size();
        for (std::size_t i = 0; same && i < code.size(); ++i) same = code[i] == assembled(lines[i], number);
        check(same, "the same code as the macro's");
    }
    std::uint8_t written[arm32::kTrapSize + 1] = {};
    arm32::write_trap(written, 0x00201234);
    check(written[0] == 0x80 && written[3] == 0xe9 && written[arm32::kTrapSize] == 0, "written whole, and no byte after it");
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures != 0;
}
