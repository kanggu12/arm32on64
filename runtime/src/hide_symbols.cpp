// The symbols of a loaded 32-bit library taken out (hide_symbols.h), from the library's own tables: its program headers
// lead to its dynamic section, and that to the table of dynamic symbols, their names and a hash table, whose size is the
// number of symbols. Every byte is read through `readable` first, so that a damaged library is refused, not followed.
#include "hide_symbols.h"

#include <cstring>
#include <elf.h>
#include <vector>

namespace arm32 {

namespace {

// Reads a T from `at` in the image into `out`, when those bytes may be read.
template <class T>
bool read(const std::uint8_t* image, const ImageReadable& readable, std::uint64_t at, T& out) {
    if (!readable(at, sizeof(T))) return false;
    std::memcpy(&out, image + at, sizeof(T));
    return true;
}

// How many symbols a GNU hash table covers: as many as up to the end of the chain of the highest bucket. 0 when the table
// cannot be read.
std::uint32_t gnu_hash_count(const std::uint8_t* image, const ImageReadable& readable, std::uint64_t table) {
    // Its head: the number of buckets, the index of the first symbol it covers, and the size of its filter in words.
    std::uint32_t head[4];
    if (!read(image, readable, table, head)) return 0;
    const std::uint32_t buckets = head[0], first = head[1], filter_words = head[2];
    // The buckets follow the filter, whose words are of the library's own size.
    const std::uint64_t bucket_at = table + sizeof head + std::uint64_t{filter_words} * 4;
    std::uint32_t last = 0;
    for (std::uint32_t i = 0; i < buckets; ++i) {
        std::uint32_t bucket = 0;
        if (!read(image, readable, bucket_at + std::uint64_t{i} * 4, bucket)) return 0;
        if (bucket > last) last = bucket;
    }
    // No symbol in any bucket: only those before the first it covers.
    if (last < first) return first;
    // The chains follow the buckets, one word for each symbol from the first covered; the last of a chain has its lowest
    // bit set.
    const std::uint64_t chain_at = bucket_at + std::uint64_t{buckets} * 4;
    for (std::uint64_t i = last;; ++i) {
        std::uint32_t link = 0;
        if (!read(image, readable, chain_at + (i - first) * 4, link)) return 0;
        if (link & 1) return static_cast<std::uint32_t>(i + 1);
        // More symbols than 32 bits number: a damaged table.
        if (i >= UINT32_MAX - 1) return 0;
    }
}

}  // namespace

int hide_symbols(std::uint8_t* image, const ImageReadable& readable, const std::set<std::string>& names) {
    Elf32_Ehdr header{};
    if (!read(image, readable, 0, header)) return -1;
    // A shared library for 32-bit ARM, as the guest's linker loads them, with program headers of the usual size.
    if (std::memcmp(header.e_ident, ELFMAG, SELFMAG) != 0 || header.e_ident[EI_CLASS] != ELFCLASS32 ||
        header.e_ident[EI_DATA] != ELFDATA2LSB || header.e_type != ET_DYN || header.e_machine != EM_ARM ||
        header.e_phentsize != sizeof(Elf32_Phdr)) {
        return -1;
    }
    // The address of the first loaded segment's page, which is where the image starts, and the dynamic section.
    std::uint64_t start = UINT64_MAX;
    Elf32_Phdr dynamic{};
    bool has_dynamic = false;
    for (unsigned i = 0; i < header.e_phnum; ++i) {
        Elf32_Phdr program{};
        if (!read(image, readable, header.e_phoff + std::uint64_t{i} * sizeof program, program)) return -1;
        if (program.p_type == PT_LOAD && (program.p_vaddr & ~0xfffu) < start) start = program.p_vaddr & ~0xfffu;
        if (program.p_type == PT_DYNAMIC) {
            dynamic = program;
            has_dynamic = true;
        }
    }
    if (start == UINT64_MAX || !has_dynamic) return -1;
    // An address of the library as a place in the image; one before its start, as a damaged table may have, is a place
    // so far off that nothing there can be read.
    const auto at = [start](std::uint64_t address) { return address >= start ? address - start : UINT64_MAX / 2; };
    // The tables the dynamic section names, up to its end.
    std::uint64_t symbols = 0, strings = 0, strings_size = 0, hash = 0, gnu_hash = 0;
    for (std::uint64_t offset = 0; offset + sizeof(Elf32_Dyn) <= dynamic.p_memsz; offset += sizeof(Elf32_Dyn)) {
        Elf32_Dyn entry{};
        if (!read(image, readable, at(dynamic.p_vaddr) + offset, entry)) return -1;
        if (entry.d_tag == DT_NULL) break;
        if (entry.d_tag == DT_SYMTAB) symbols = entry.d_un.d_ptr;
        if (entry.d_tag == DT_STRTAB) strings = entry.d_un.d_ptr;
        if (entry.d_tag == DT_STRSZ) strings_size = entry.d_un.d_val;
        if (entry.d_tag == DT_HASH) hash = entry.d_un.d_ptr;
        if (entry.d_tag == DT_GNU_HASH) gnu_hash = entry.d_un.d_ptr;
    }
    if (!symbols || !strings || (!hash && !gnu_hash)) return -1;
    // The number of symbols: the SysV hash table's chains, one for each, or the GNU one's.
    std::uint32_t count = 0;
    if (hash) {
        if (!read(image, readable, at(hash) + 4, count)) return -1;
    } else {
        count = gnu_hash_count(image, readable, at(gnu_hash));
        if (!count) return -1;
    }
    // Those to change, found first: a table that cannot be read to its end leaves the library as it was.
    std::vector<std::uint64_t> taken;
    // The first symbol is always the empty one.
    for (std::uint32_t i = 1; i < count; ++i) {
        const std::uint64_t place = at(symbols) + std::uint64_t{i} * sizeof(Elf32_Sym);
        Elf32_Sym symbol{};
        if (!read(image, readable, place, symbol)) return -1;
        // Defined here, with a name inside the table of names.
        if (symbol.st_shndx == SHN_UNDEF || symbol.st_name >= strings_size) continue;
        // The name up to its end or the table's, whichever is first.
        const std::uint64_t name_at = at(strings) + symbol.st_name, room = strings_size - symbol.st_name;
        if (!readable(name_at, room)) return -1;
        const char* const name = reinterpret_cast<const char*>(image + name_at);
        const std::size_t length = strnlen(name, static_cast<std::size_t>(room));
        if (length < room && names.count(std::string(name, length))) taken.push_back(place);
    }
    for (const std::uint64_t place : taken) {
        Elf32_Sym symbol{};
        std::memcpy(&symbol, image + place, sizeof symbol);
        // Undefined: the linker looks for a symbol elsewhere then, as it does for one a library only uses.
        symbol.st_shndx = SHN_UNDEF;
        std::memcpy(image + place, &symbol, sizeof symbol);
    }
    return static_cast<int>(taken.size());
}

}  // namespace arm32
