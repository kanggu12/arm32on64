#!/usr/bin/env python3
"""Adds one library to those a 32-bit shared library says it needs (DT_NEEDED), in place.

  add_needed.py LIBRARY NAME

The guest's libc.so gets libarm32compat.so this way: the linker then loads that library with libc, wherever libc is
loaded, and looks a symbol up in it after libc. The file keeps its size and every address: the name goes into the unused
bytes between the code and the data, and the entry into a spare one at the end of the dynamic section, which the linkers
leave free. A library that has the entry already stays as it is.
"""
import os
import struct
import sys

# From elf.h: the program header types and the dynamic section's tags used here.
PT_LOAD, PT_DYNAMIC, PF_W = 1, 2, 2
DT_NULL, DT_NEEDED, DT_STRTAB, DT_STRSZ = 0, 1, 5, 10


def add_needed(data, name):
    """The library's bytes with `name` needed, or None when it is already. Stops when the library has no room."""
    if data[:6] != b"\x7fELF\x01\x01":
        sys.exit("not a 32-bit little-endian ELF file")
    phoff, = struct.unpack_from("<I", data, 28)
    phentsize, phnum = struct.unpack_from("<HH", data, 42)
    # Each program header: type, offset, vaddr, paddr, filesz, memsz, flags, align.
    headers = [(phoff + i * phentsize, struct.unpack_from("<8I", data, phoff + i * phentsize)) for i in range(phnum)]
    loads = [(at, h) for at, h in headers if h[0] == PT_LOAD]
    _, dynamic = next((at, h) for at, h in headers if h[0] == PT_DYNAMIC)

    def offset_of(vaddr):
        """Where the file holds an address."""
        for _, h in loads:
            if h[2] <= vaddr < h[2] + h[4]:
                return vaddr - h[2] + h[1]
        sys.exit(f"address {vaddr:#x} is not in the file")

    # The dynamic section, as (tag, value) with each entry's place.
    count = dynamic[4] // 8
    entries = [(dynamic[1] + i * 8, *struct.unpack_from("<II", data, dynamic[1] + i * 8)) for i in range(count)]
    end = next(i for i, (_, tag, _) in enumerate(entries) if tag == DT_NULL)
    table = next(v for _, tag, v in entries if tag == DT_STRTAB)
    size_at, _, size = next(e for e in entries if e[1] == DT_STRSZ)
    strings = offset_of(table)
    for _, tag, value in entries[:end]:
        if tag == DT_NEEDED and data[strings + value:].split(b"\0", 1)[0] == name:
            return None
    # The list ends with an empty entry: there must be one after the new one.
    if end + 1 >= count:
        sys.exit("no spare entry in the dynamic section")

    # The segment the string table is in, and the file's next one: between them are bytes that are loaded (memory comes
    # in whole pages) and belong to nothing.
    at, text = next((at, h) for at, h in loads if h[2] <= table < h[2] + h[4])
    if text[6] & PF_W or text[4] != text[5]:
        sys.exit("the string table is not in the read-only segment")
    start = text[1] + text[4]
    limit = min((h[1] for _, h in loads if h[1] >= start), default=0)
    page_end = (start + 4095) // 4096 * 4096
    if start + len(name) + 1 > min(limit, page_end) or any(data[start:start + len(name) + 1]):
        sys.exit("no room for the name after the read-only segment")

    out = bytearray(data)
    out[start:start + len(name)] = name
    # The segment and the string table reach to the name's end; the name's place counts from the table's start.
    grown = text[4] + len(name) + 1
    struct.pack_into("<II", out, at + 16, grown, grown)
    struct.pack_into("<I", out, size_at + 4, start + len(name) + 1 - strings)
    struct.pack_into("<II", out, entries[end][0], DT_NEEDED, start - strings)
    # A program that links to the library (the build's own linker) takes the table's size from its section header.
    shoff, = struct.unpack_from("<I", data, 32)
    shentsize, shnum = struct.unpack_from("<HH", data, 46)
    for at in range(shoff, shoff + shnum * shentsize, shentsize):
        # Each section header: name, type, flags, address, offset, size, and more.
        if struct.unpack_from("<I", data, at + 16)[0] == strings:
            struct.pack_into("<I", out, at + 20, start + len(name) + 1 - strings)
    return bytes(out)


def main(argv):
    if len(argv) != 3:
        sys.exit(__doc__)
    path, name = argv[1], argv[2].encode()
    with open(path, "rb") as f:
        data = f.read()
    out = add_needed(data, name)
    if out is None:
        return
    # Written whole under another name first: a build stopped half way leaves the old library.
    with open(path + ".new", "wb") as f:
        f.write(out)
    os.replace(path + ".new", path)


main(sys.argv)
