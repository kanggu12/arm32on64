#!/usr/bin/env python3
"""Leads the guest C library's functions over memory and strings to the host's (src/strings.cpp), in place.

  host_strings.py LIBC

The library's symbols memcpy, strlen and so on get a few instructions each to point to, in the unused bytes between the
code and the data:

    cmp  r2, #LEAST     for a function with a length in r2: fewer bytes than a call of the host is worth go
    blo  function       straight to the library's own
    svc  #NUMBER        the host: r12 says whether it did it, and then r0 is the answer
    cmp  r12, #0
    bxne lr
    b    function       it did not (an address that cannot be reached, for one): as if nothing had been

Nothing of the library's own functions changes, and its own calls of them go by the symbols too. The symbols that a
debugger reads (.symtab) keep the functions' places, so a library changed already is changed again to the same.
"""
import os
import struct
import sys

PT_LOAD, PF_W = 1, 2
SHT_SYMTAB, SHT_DYNSYM = 2, 11
FIRST_NUMBER = 0xA0
# Room for all of it.
ROOM = 256

# In the order of src/strings.cpp, with the least length that goes to the host; None for those that take no length. These are
# the lengths from which the host was faster on an arm64 server: a call of it takes some 10 ns whatever the length, and the
# library's own functions take as long for about this many bytes.
FUNCTIONS = [
    ("memcpy", 4), ("memmove", 1), ("memset", 1), ("memchr", 4), ("memcmp", 8),
    ("strlen", None), ("strcmp", None), ("strncmp", 4), ("strcpy", None), ("strchr", None),
]


def arm_stub(at, function, least, number):
    """The instructions in ARM code, for a function in it."""
    def branch(condition, words):
        return condition | 0x0A000000 | (function - (at + 4 * len(words)) - 8) >> 2 & 0xFFFFFF

    words = []
    if least:
        words.append(0xE3520000 | least)            # cmp r2, #least
        words.append(branch(0x30000000, words))     # blo function
    words += [0xEF000000 | number, 0xE35C0000, 0x112FFF1E]  # svc #number; cmp r12, #0; bxne lr
    words.append(branch(0xE0000000, words))         # b function
    return struct.pack(f"<{len(words)}I", *words)


def thumb_stub(at, function, least, number):
    """The same in Thumb code."""
    halves = []

    def distance():
        return function - (at + 2 * len(halves)) - 4

    if least:
        halves.append(0x2A00 | least)               # cmp r2, #least
        d = distance()                              # blo.w function
        halves += [0xF000 | (d >> 20 & 1) << 10 | 3 << 6 | d >> 12 & 0x3F,
                   0x8000 | (d >> 18 & 1) << 13 | (d >> 19 & 1) << 11 | d >> 1 & 0x7FF]
    halves += [0xDF00 | number, 0xF1BC, 0x0F00, 0xBF18, 0x4770]  # svc #number; cmp.w r12, #0; it ne; bxne lr
    d = distance()                                  # b.w function
    sign = d >> 24 & 1
    halves += [0xF000 | sign << 10 | d >> 12 & 0x3FF,
               0x9000 | (~(d >> 23) ^ sign) % 2 << 13 | (~(d >> 22) ^ sign) % 2 << 11 | d >> 1 & 0x7FF]
    return struct.pack(f"<{len(halves)}H", *halves)


def host_strings(data):
    if data[:6] != b"\x7fELF\x01\x01":
        sys.exit("not a 32-bit little-endian ELF file")
    phoff, shoff = struct.unpack_from("<2I", data, 28)
    phentsize, phnum, shentsize, shnum = struct.unpack_from("<4H", data, 42)
    sections = [struct.unpack_from("<10I", data, shoff + i * shentsize) for i in range(shnum)]

    def symbols(kind):
        """Each symbol of a table: its name, with where the file holds it, its address and its section."""
        table = next(s for s in sections if s[1] == kind)
        names = sections[table[6]][4]
        for at in range(table[4], table[4] + table[5], 16):
            name, value, _, _, _, section = struct.unpack_from("<3I2BH", data, at)
            yield data[names + name:data.index(0, names + name)].decode(), at, value, section

    places = {name: value for name, _, value, section in symbols(SHT_SYMTAB) if section}

    # The segment with the code is the first one, and the bytes up to the next one's are loaded with its last page.
    loads = [(phoff + i * phentsize, struct.unpack_from("<8I", data, phoff + i * phentsize)) for i in range(phnum)]
    (text_at, text), (_, following) = [(at, h) for at, h in loads if h[0] == PT_LOAD][:2]
    if text[1] != text[2] or text[6] & PF_W or text[4] != text[5]:
        sys.exit("the first segment is not the code's")
    start = following[1] - ROOM
    end = text[1] + text[4]
    if start // 4096 != (end - 1) // 4096 or start % 4:
        sys.exit("no room after the code")
    # It is there already when the segment reaches to the next one; else nothing may be.
    if end != following[1] and (end > start or any(data[start:following[1]])):
        sys.exit("no room after the code")

    out = bytearray(data)
    code = bytearray()
    stubs = {}
    for number, (name, least) in enumerate(FUNCTIONS):
        function = places[name]
        at = start + len(code)
        thumb = function & 1
        stub = (thumb_stub if thumb else arm_stub)(at, function & ~1, least, FIRST_NUMBER + number)
        stubs[name] = at | thumb, len(stub)
        # A byte at least between two: dladdr counts a function's size from its address with the bit for Thumb code.
        code += stub + bytes(4 - len(stub) % 4)
    if len(code) > ROOM:
        sys.exit("more code than room")
    out[start:following[1]] = code + bytes(ROOM - len(code))
    grown = following[1] - text[1]
    struct.pack_into("<2I", out, text_at + 16, grown, grown)
    for name, at, _, section in symbols(SHT_DYNSYM):
        if section and name in stubs:
            struct.pack_into("<2I", out, at + 4, *stubs.pop(name))
    if stubs:
        sys.exit(f"not in the library: {', '.join(stubs)}")
    return bytes(out)


def main(argv):
    if len(argv) != 2:
        sys.exit(__doc__)
    with open(argv[1], "rb") as f:
        data = f.read()
    out = host_strings(data)
    if out == data:
        return
    # Written whole under another name first: a build stopped half way leaves the old library.
    with open(argv[1] + ".new", "wb") as f:
        f.write(out)
    os.replace(argv[1] + ".new", argv[1])


main(sys.argv)
