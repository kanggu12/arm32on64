// What sends an app's loads of its 32-bit libraries by their path to the runtime (load_path.cpp) reads, apart from Android,
// so that a host test checks it: whether a file's first bytes are 32-bit ARM code, and where a loaded 64-bit library keeps
// the address of a function it imports.
#pragma once

#include <cstddef>
#include <cstdint>
#include <cstring>
#include <elf.h>
#include <vector>

namespace arm32 {

// Whether a stand-in has called into the runtime in this process (app.cpp): the bootstrap asks, where it loaded the runtime
// itself to send loads by path to it, and finds the runtime's library in the process whatever the app did.
bool runtime_reached();

// Whether the bytes begin an ELF file of 32-bit ARM code: ELFCLASS32 and EM_ARM, in either byte order (as the bootstrap's
// Libraries.arm32 takes them).
inline bool arm32_elf(const unsigned char* header, std::size_t length) {
    // The magic number, then 1 for 32 bits.
    if (length < 20 || std::memcmp(header, ELFMAG, SELFMAG) != 0 || header[EI_CLASS] != ELFCLASS32) return false;
    // e_machine at byte 18, in the order EI_DATA says.
    const unsigned machine = header[EI_DATA] == ELFDATA2LSB   ? header[18] | header[19] << 8
                             : header[EI_DATA] == ELFDATA2MSB ? header[18] << 8 | header[19]
                                                              : 0;
    return machine == EM_ARM;
}

// The places in a loaded 64-bit library that hold the address of the function `name` for its calls to it: each jump slot
// (jump_slot, the PLT's) and global data entry (glob_dat) of its tables of relocations with addends, DT_JMPREL and
// DT_RELA, whose symbol has that name. bias is where the library was loaded, and dynamic its dynamic section, whose
// addresses are the library's own before the bias, as Android's linker leaves them. A table packed by Android's own scheme
// (DT_ANDROID_RELA) holds relative relocations alone in practice, and is not read.
inline std::vector<std::uintptr_t> import_slots(std::uintptr_t bias, const Elf64_Dyn* dynamic, const char* name, std::uint32_t jump_slot,
                                                std::uint32_t glob_dat) {
    const Elf64_Sym* symbols = nullptr;
    const char* strings = nullptr;
    std::uintptr_t tables[2] = {0, 0};
    std::size_t sizes[2] = {0, 0};
    for (const Elf64_Dyn* d = dynamic; d->d_tag != DT_NULL; ++d) {
        switch (d->d_tag) {
            case DT_SYMTAB: symbols = reinterpret_cast<const Elf64_Sym*>(bias + d->d_un.d_ptr); break;
            case DT_STRTAB: strings = reinterpret_cast<const char*>(bias + d->d_un.d_ptr); break;
            case DT_JMPREL: tables[0] = bias + d->d_un.d_ptr; break;
            case DT_PLTRELSZ: sizes[0] = d->d_un.d_val; break;
            case DT_RELA: tables[1] = bias + d->d_un.d_ptr; break;
            case DT_RELASZ: sizes[1] = d->d_un.d_val; break;
            default: break;
        }
    }
    std::vector<std::uintptr_t> slots;
    // Without names there is nothing to tell the imports apart by.
    if (!symbols || !strings) return slots;
    for (int t = 0; t < 2; ++t) {
        const auto* rela = reinterpret_cast<const Elf64_Rela*>(tables[t]);
        for (std::size_t i = 0; rela && i < sizes[t] / sizeof(Elf64_Rela); ++i) {
            const std::uint32_t type = ELF64_R_TYPE(rela[i].r_info), symbol = ELF64_R_SYM(rela[i].r_info);
            // Only calls through a slot, of a named symbol.
            if ((type != jump_slot && type != glob_dat) || symbol == 0) continue;
            if (std::strcmp(strings + symbols[symbol].st_name, name) == 0) slots.push_back(bias + rela[i].r_offset);
        }
    }
    return slots;
}

}  // namespace arm32
