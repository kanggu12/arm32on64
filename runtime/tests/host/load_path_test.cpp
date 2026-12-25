// Checks what sends an app's loads of its 32-bit libraries by their path to the runtime reads (src/load_path.h) on the
// build machine:
//   c++ -std=c++20 -Isrc tests/host/load_path_test.cpp -o load_path_test && ./load_path_test
// The library whose imports it reads is made up in memory, as Android's linker leaves one: its dynamic section's
// addresses are its own, before the bias. It makes no file.
#include "load_path.h"

#include <cstddef>
#include <cstdio>
#include <cstring>
#include <vector>

// Not linked in the test: what the runtime defines in app.cpp.
bool arm32::runtime_reached() { return false; }

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const char* what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what);
}

// The relocation types of arm64, which the test passes as the runtime does there.
constexpr std::uint32_t kJumpSlot = 1026, kGlobDat = 1025, kRelative = 1027;

// A library's tables, in one block: its load bias is the block's address.
struct Image {
    Elf64_Dyn dynamic[8];
    Elf64_Sym symbols[3];
    char strings[40];
    Elf64_Rela jumps[2];
    Elf64_Rela data[3];
    std::uint64_t got[5];
};

// The first bytes of an ELF file: its class, its byte order and its machine.
std::vector<unsigned char> header(unsigned char elf_class, unsigned char order, unsigned machine, std::size_t size = 52) {
    std::vector<unsigned char> h(size < 20 ? 20 : size, 0);
    std::memcpy(h.data(), ELFMAG, SELFMAG);
    h[EI_CLASS] = elf_class;
    h[EI_DATA] = order;
    h[18] = static_cast<unsigned char>(order == ELFDATA2MSB ? machine >> 8 : machine);
    h[19] = static_cast<unsigned char>(order == ELFDATA2MSB ? machine : machine >> 8);
    h.resize(size);
    return h;
}

bool is_arm32(const std::vector<unsigned char>& h) { return arm32::arm32_elf(h.data(), h.size()); }

}  // namespace

int main() {
    // Which files are 32-bit ARM code, as the bootstrap takes them too.
    check(is_arm32(header(ELFCLASS32, ELFDATA2LSB, EM_ARM)), "32-bit ARM code is taken");
    check(is_arm32(header(ELFCLASS32, ELFDATA2MSB, EM_ARM)), "32-bit ARM code with the high byte first is taken");
    check(is_arm32(header(ELFCLASS32, ELFDATA2LSB, EM_ARM, 20)), "20 bytes say enough");
    check(!is_arm32(header(ELFCLASS32, ELFDATA2LSB, EM_ARM, 19)), "19 bytes are not taken");
    check(!is_arm32(header(ELFCLASS64, ELFDATA2LSB, EM_AARCH64)), "64-bit ARM code is not taken");
    check(!is_arm32(header(ELFCLASS32, ELFDATA2LSB, EM_386)), "32-bit x86 code is not taken");
    check(!is_arm32(header(ELFCLASS32, 3, EM_ARM)), "a byte order that is none is not taken");
    const unsigned char text[] = "not an ELF file at all, but long enough";
    check(!arm32::arm32_elf(text, sizeof text), "text is not taken");

    // A library that imports foo through the PLT, and android_dlopen_ext through the PLT and the GOT.
    static Image image{};
    const auto bias = reinterpret_cast<std::uintptr_t>(&image);
    const auto at = [](std::size_t offset) { return static_cast<Elf64_Addr>(offset); };
    std::memcpy(image.strings, "\0foo\0android_dlopen_ext\0", 24);
    image.symbols[1].st_name = 1;
    image.symbols[2].st_name = 5;
    image.jumps[0] = {at(offsetof(Image, got) + 0), ELF64_R_INFO(1, kJumpSlot), 0};
    image.jumps[1] = {at(offsetof(Image, got) + 8), ELF64_R_INFO(2, kJumpSlot), 0};
    image.data[0] = {at(offsetof(Image, got) + 16), ELF64_R_INFO(2, kGlobDat), 0};
    // A relative relocation at the same symbol's number, and one of no symbol: neither is a call to it.
    image.data[1] = {at(offsetof(Image, got) + 24), ELF64_R_INFO(2, kRelative), 0};
    image.data[2] = {at(offsetof(Image, got) + 32), ELF64_R_INFO(0, kGlobDat), 0};
    image.dynamic[0] = {DT_SYMTAB, {at(offsetof(Image, symbols))}};
    image.dynamic[1] = {DT_STRTAB, {at(offsetof(Image, strings))}};
    image.dynamic[2] = {DT_JMPREL, {at(offsetof(Image, jumps))}};
    image.dynamic[3] = {DT_PLTRELSZ, {sizeof image.jumps}};
    image.dynamic[4] = {DT_RELA, {at(offsetof(Image, data))}};
    image.dynamic[5] = {DT_RELASZ, {sizeof image.data}};
    image.dynamic[6] = {DT_NULL, {0}};
    const std::vector<std::uintptr_t> slots = arm32::import_slots(bias, image.dynamic, "android_dlopen_ext", kJumpSlot, kGlobDat);
    const std::vector<std::uintptr_t> want = {reinterpret_cast<std::uintptr_t>(&image.got[1]), reinterpret_cast<std::uintptr_t>(&image.got[2])};
    check(slots == want, "the PLT's slot and the GOT's for android_dlopen_ext, and no other");
    check(arm32::import_slots(bias, image.dynamic, "foo", kJumpSlot, kGlobDat) ==
              std::vector<std::uintptr_t>{reinterpret_cast<std::uintptr_t>(&image.got[0])},
          "the slot of another import by its name");
    check(arm32::import_slots(bias, image.dynamic, "dlopen", kJumpSlot, kGlobDat).empty(), "a name not imported has no slot");
    // Without a table of names, nothing.
    image.dynamic[1] = {DT_NULL, {0}};
    check(arm32::import_slots(bias, image.dynamic, "android_dlopen_ext", kJumpSlot, kGlobDat).empty(), "no names, no slots");

    std::printf("%d checks\n", g_checks);
    if (g_failures) return 1;
    std::printf("ALL CHECKS PASSED\n");
    return 0;
}
