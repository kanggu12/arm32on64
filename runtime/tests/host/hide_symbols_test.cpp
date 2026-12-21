// Checks how the runtime takes functions out of a loaded 32-bit library and finds symbols (src/hide_symbols.cpp), on the
// build machine, with libraries laid out here byte by byte as a linker loads them: with the SysV hash table, with the GNU
// one alone, at an address other than 0, and damaged in each of their tables:
//   c++ -std=c++20 -Isrc tests/host/hide_symbols_test.cpp src/hide_symbols.cpp -o hide_symbols_test && ./hide_symbols_test
// With HIDE_FUZZ=<times> in the environment it also changes random bytes of such a library before each call (built with
// -fsanitize=address,undefined, that finds a read or write outside it).
#include "hide_symbols.h"

#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <elf.h>
#include <random>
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

// The symbols of the made-up library, in their table's order after the empty one: whether each is defined there.
const char* const kNames[] = {"keep_a", "hide_b", "hide_c", "undef_d", "keep_e"};
const bool kDefined[] = {true, true, true, false, true};
constexpr std::size_t kSymbols = 1 + sizeof kNames / sizeof kNames[0];

template <class T>
void put(std::vector<std::uint8_t>& image, std::size_t at, const T& value) {
    if (image.size() < at + sizeof value) image.resize(at + sizeof value);
    std::memcpy(image.data() + at, &value, sizeof value);
}

// A library as loaded at `base`: its headers, its symbols, their names, a hash table of the kind asked for, and the dynamic
// section, each where the program headers and the dynamic section say.
std::vector<std::uint8_t> library(bool gnu, std::uint32_t base) {
    // Places in the image.
    const std::uint32_t phdrs = sizeof(Elf32_Ehdr), symbols = 256, strings = 384, hash = 512, dynamic = 640, end = 768;
    std::vector<std::uint8_t> image(end);
    Elf32_Ehdr header{};
    std::memcpy(header.e_ident, ELFMAG, SELFMAG);
    header.e_ident[EI_CLASS] = ELFCLASS32;
    header.e_ident[EI_DATA] = ELFDATA2LSB;
    header.e_ident[EI_VERSION] = EV_CURRENT;
    header.e_type = ET_DYN;
    header.e_machine = EM_ARM;
    header.e_version = EV_CURRENT;
    header.e_phoff = phdrs;
    header.e_phentsize = sizeof(Elf32_Phdr);
    header.e_phnum = 2;
    put(image, 0, header);
    Elf32_Phdr load{PT_LOAD, 0, base, base, end, end, PF_R | PF_W, 0x1000};
    const auto dynamic_size = static_cast<std::uint32_t>(6 * sizeof(Elf32_Dyn));
    Elf32_Phdr dyn{PT_DYNAMIC, dynamic, base + dynamic, base + dynamic, dynamic_size, dynamic_size, PF_R, 4};
    put(image, phdrs, load);
    put(image, phdrs + sizeof load, dyn);
    // The names, each after a zero byte.
    std::string table(1, '\0');
    for (std::size_t i = 1; i < kSymbols; ++i) {
        Elf32_Sym symbol{};
        symbol.st_name = static_cast<Elf32_Word>(table.size());
        symbol.st_info = ELF32_ST_INFO(STB_GLOBAL, STT_FUNC);
        symbol.st_shndx = kDefined[i - 1] ? 7 : SHN_UNDEF;
        symbol.st_value = kDefined[i - 1] ? base + 0x100 + static_cast<Elf32_Addr>(i) * 4 : 0;
        put(image, symbols + i * sizeof symbol, symbol);
        table += kNames[i - 1];
        table += '\0';
    }
    std::memcpy(image.data() + strings, table.data(), table.size());
    if (gnu) {
        // One bucket, symbols from 1 on, a filter of one word; its one chain ends at the last symbol.
        const std::uint32_t head[] = {1, 1, 1, 5, 0xffffffff, 1};
        for (std::size_t i = 0; i < 6; ++i) put(image, hash + i * 4, head[i]);
        for (std::size_t i = 1; i < kSymbols; ++i) put(image, hash + 24 + (i - 1) * 4, static_cast<std::uint32_t>(i == kSymbols - 1 ? 1 : 0));
    } else {
        // One bucket, as many chains as symbols.
        put(image, hash, std::uint32_t{1});
        put(image, hash + 4, static_cast<std::uint32_t>(kSymbols));
    }
    const Elf32_Sword tags[] = {DT_SYMTAB, DT_STRTAB, DT_STRSZ, gnu ? DT_GNU_HASH : DT_HASH, DT_SONAME, DT_NULL};
    const Elf32_Word values[] = {static_cast<Elf32_Word>(base + symbols), static_cast<Elf32_Word>(base + strings), static_cast<Elf32_Word>(table.size()),
                                 static_cast<Elf32_Word>(base + hash), 1, 0};
    for (std::size_t i = 0; i < 6; ++i) {
        Elf32_Dyn entry{};
        entry.d_tag = tags[i];
        entry.d_un.d_val = values[i];
        put(image, dynamic + i * sizeof entry, entry);
    }
    return image;
}

// Whether symbol i (from 1) of such a library is defined.
bool defined(const std::vector<std::uint8_t>& image, std::size_t i) {
    Elf32_Sym symbol{};
    std::memcpy(&symbol, image.data() + 256 + i * sizeof symbol, sizeof symbol);
    return symbol.st_shndx != SHN_UNDEF;
}

// Every byte readable as far as `size`, but for those from `hole` to `hole_end`.
arm32::ImageReadable up_to(std::size_t size, std::size_t hole = 0, std::size_t hole_end = 0) {
    return [=](std::uint64_t offset, std::uint64_t length) {
        return offset <= size && length <= size - offset && (offset + length <= hole || offset >= hole_end);
    };
}

const std::set<std::string> kHide = {"hide_b", "hide_c", "undef_d", "not_there"};

void each_kind() {
    for (const bool gnu : {false, true}) {
        for (const std::uint32_t base : {0u, 0x10000u}) {
            std::vector<std::uint8_t> image = library(gnu, base);
            const int taken = arm32::hide_symbols(image.data(), up_to(image.size()), kHide);
            const std::string kind = std::string(gnu ? "GNU" : "SysV") + (base ? " at 0x10000" : " at 0");
            check(taken == 2, (kind + ": two functions taken out").c_str());
            check(defined(image, 1) && !defined(image, 2) && !defined(image, 3) && !defined(image, 4) && defined(image, 5),
                  (kind + ": those named, and no others").c_str());
            // Again: none left to take.
            check(arm32::hide_symbols(image.data(), up_to(image.size()), kHide) == 0, (kind + ": nothing the second time").c_str());
        }
    }
}

// A symbol's place in a library, and the linker's own entry for a function of libdl.
void finding() {
    for (const std::uint32_t base : {0u, 0x10000u}) {
        const std::vector<std::uint8_t> image = library(false, base);
        check(arm32::symbol_place(image.data(), up_to(image.size()), "keep_e") == 0x100 + 5 * 4, "a symbol's place in its library");
        check(arm32::symbol_place(image.data(), up_to(image.size()), "undef_d") == -1, "no place for a symbol the library does not define");
        check(arm32::symbol_place(image.data(), up_to(image.size()), "nothing") == -1, "nor for one it does not have");
        check(arm32::symbol_place(image.data(), up_to(200), "keep_e") == -1, "nor in a library that cannot be read");
    }
    // Words of the linker's data, with the entries of two functions of libdl among them: the one asked for by its address.
    std::vector<std::uint8_t> data(256, 0x5a);
    Elf32_Sym other{7, 0x1234, 0, ELF32_ST_INFO(STB_GLOBAL, STT_NOTYPE), 0, 1};
    Elf32_Sym wanted{15, 0xb000f00d, 0, ELF32_ST_INFO(STB_GLOBAL, STT_NOTYPE), 0, 1};
    Elf32_Sym typed{15, 0xb000f00d, 0, ELF32_ST_INFO(STB_GLOBAL, STT_FUNC), 0, 1};
    put(data, 40, other);
    put(data, 56, typed);
    put(data, 100, wanted);
    check(arm32::linker_symbol_entry(data.data(), data.size(), 0xb000f00d) == 100, "the linker's entry of a function of libdl");
    check(arm32::linker_symbol_entry(data.data(), 110, 0xb000f00d) == -1, "not one cut short");
    check(arm32::linker_symbol_entry(data.data(), data.size(), 0xb000f00e) == -1, "nor one of another address");
}

// A library that is damaged is left as it was, and the answer is -1.
void damaged() {
    const auto refused = [](std::vector<std::uint8_t> image, const arm32::ImageReadable& readable, const char* what) {
        const std::vector<std::uint8_t> before = image;
        const int taken = arm32::hide_symbols(image.data(), readable, kHide);
        check(taken == -1 && image == before, what);
    };
    std::vector<std::uint8_t> image = library(false, 0);
    refused(image, up_to(32), "the header cut short");
    refused(image, up_to(600), "the dynamic section out of reach");
    // The last symbol's entry, after the others have been looked at.
    refused(image, up_to(image.size(), 256 + 5 * 16, 256 + 6 * 16), "a symbol out of reach");
    refused(image, up_to(image.size(), 384, 512), "the names out of reach");
    std::vector<std::uint8_t> other = image;
    other[EI_CLASS] = ELFCLASS64;
    refused(other, up_to(other.size()), "a 64-bit library");
    other = image;
    other[0] = 0;
    refused(other, up_to(other.size()), "no ELF at all");
    // More symbols than there are bytes for.
    other = image;
    put(other, 512 + 4, std::uint32_t{0xffffffff});
    refused(other, up_to(other.size()), "a hash table with too many symbols");
    // The table of symbols before the library's first byte.
    other = library(false, 0x10000);
    Elf32_Dyn entry{};
    entry.d_tag = DT_SYMTAB;
    entry.d_un.d_ptr = 0x100;
    put(other, 640, entry);
    refused(other, up_to(other.size()), "symbols before the library");
    // No hash table of either kind.
    other = image;
    entry.d_tag = DT_SONAME;
    entry.d_un.d_val = 1;
    put(other, 640 + 3 * sizeof entry, entry);
    refused(other, up_to(other.size()), "no hash table");
    // A name past the end of the table of names, and one without its zero: neither is the name looked for.
    other = image;
    Elf32_Sym symbol{};
    std::memcpy(&symbol, other.data() + 256 + 2 * sizeof symbol, sizeof symbol);
    symbol.st_name = 4000;
    put(other, 256 + 2 * sizeof symbol, symbol);
    Elf32_Dyn size{};
    std::memcpy(&size, other.data() + 640 + 2 * sizeof size, sizeof size);
    size.d_un.d_val -= 1;  // the last name's zero outside the table
    put(other, 640 + 2 * sizeof size, size);
    const int taken = arm32::hide_symbols(other.data(), up_to(other.size()), {"hide_b", "keep_e"});
    check(taken == 0 && defined(other, 2) && defined(other, 5), "names outside their table are no names");
}

// Random bytes of a library changed, many times over: every answer is -1 with nothing changed, or a number of symbols, and
// nothing outside the library is touched.
void fuzz(int times) {
    std::mt19937 random(12345);
    for (int time = 0; time < times; ++time) {
        std::vector<std::uint8_t> image = library(time & 1, (time & 2) ? 0x10000 : 0);
        for (int n = 1 + static_cast<int>(random() % 8); n > 0; --n) image[random() % image.size()] = static_cast<std::uint8_t>(random());
        // A buffer of exactly its size, so that a read past it is one past the allocation.
        std::vector<std::uint8_t> exact(image);
        const std::size_t readable = (time % 5 == 0) ? random() % exact.size() : exact.size();
        const int taken = arm32::hide_symbols(exact.data(), up_to(readable), kHide);
        if (taken < 0 && exact != image) {
            check(false, "a refused library is left as it was");
            return;
        }
    }
    check(true, "random damage");
    std::printf("%d libraries damaged at random\n", times);
}

}  // namespace

int main() {
    each_kind();
    finding();
    damaged();
    if (const char* times = std::getenv("HIDE_FUZZ")) fuzz(std::atoi(times));
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures ? 1 : 0;
}
