#!/usr/bin/env python3
"""Checks that a 32-bit app finds every function of Android that its NDK let it link to.

  check_symbols.py NDK_TOOLCHAIN GUEST_LIBRARIES            the check
  check_symbols.py NDK_TOOLCHAIN GUEST_LIBRARIES API OUT.S  code that refers to every name of one API level, for a test

The NDK has, for each API level, the system's libraries with the names an app may use, those of the C library each with
the version it came with (LIBC_N for Android 7). A library with a name that is not found cannot be loaded. The guest's linker, Android 6's, takes a name only with the version that is asked for,
unless the library it is in has no versions at all. So a name can be there and still not be found: this looks at both.
Prints what would not be found, and exits 1 when there is any beyond what is left out on purpose.
"""
import pathlib
import re
import subprocess
import sys

# The last API level looked at: compat.map says why.
LAST_API = 30
# Left out on purpose. The malloc hooks (Android 9) only a debugging allocator calls, the thread-local storage of newer
# linkers (Android 10) Android 6's does not set up, and what is called deprecated was never for apps.
LEFT_OUT = {"__free_hook", "__malloc_hook", "__memalign_hook", "__realloc_hook", "__aeabi_read_tp", "__tls_get_addr"}
# zlib's inner parts, which its header does not name and which Android exports by an old oversight.
LEFT_OUT |= {"_dist_code", "_length_code", "_tr_align", "_tr_flush_bits", "_tr_flush_block", "_tr_init", "_tr_stored_block", "_tr_tally"}
DEPRECATED = "LIBC_DEPRECATED"
# Libraries left out whole, as docs/compatibility.md says: an app that can do without them finds out by dlopen.
LEFT_OUT_LIBRARIES = {"libvulkan.so", "libneuralnetworks.so", "libbinder_ndk.so"}
# No library but a script for the NDK's own linker.
SCRIPTS = {"libc++.so"}


def names(readelf, library):
    """The (name, version) pairs a library defines; the version is "" where it has none."""
    out = subprocess.run([readelf, "-W", "--dyn-syms", str(library)], check=True, capture_output=True, text=True).stdout
    for line in out.splitlines():
        field = line.split()
        # Num: Value Size Type Bind Vis Ndx Name@@Version
        if len(field) < 8 or not field[0][:-1].isdigit() or field[6] == "UND" or field[4] == "LOCAL":
            continue
        name, _, version = re.sub("@@?", "@", field[7]).partition("@")
        yield name, version


def ndk_libraries(toolchain, api):
    """The libraries an API level has for apps, without those left out. Not every level has a folder of its own."""
    folder = toolchain / "sysroot" / "usr" / "lib" / "arm-linux-androideabi" / str(api)
    return sorted(path for path in folder.glob("*.so") if path.name not in LEFT_OUT_LIBRARIES | SCRIPTS)


def wanted_of(readelf, library):
    """The (name, version) pairs of one NDK library that the guest has to have."""
    return [(name, version) for name, version in names(readelf, library) if name not in LEFT_OUT and version != DEPRECATED]


def references(toolchain, readelf, api, target):
    """Writes an assembly file that refers to every name of an API level: linked to its libraries, the library it makes
    is loaded only if the guest's linker finds them all."""
    found = sorted({name for library in ndk_libraries(toolchain, api) for name, _ in wanted_of(readelf, library)})
    with open(target, "w", encoding="utf-8") as f:
        f.write("    .data\n    .balign 4\n" + "".join(f"    .word {name}\n" for name in found) + '    .section .note.GNU-stack, "", %progbits\n')


def main():
    toolchain, guest = map(pathlib.Path, sys.argv[1:3])
    readelf = toolchain / "bin" / "llvm-readelf"
    if len(sys.argv) > 3:
        references(toolchain, readelf, sys.argv[3], sys.argv[4])
        return 0
    have = set()
    for library in guest.glob("*.so"):
        have.update(names(readelf, library))
    found = {name for name, _ in have}
    wanted, absent = {}, set()
    for api in range(21, LAST_API + 1):
        for library in ndk_libraries(toolchain, api):
            if not (guest / library.name).exists():
                absent.add(library.name)
            for symbol in wanted_of(readelf, library):
                wanted.setdefault(symbol, f"API {api}'s {library.name}")
    missing = [(name, version, where) for (name, version), where in wanted.items()
               # As it is asked for, or in a library without versions; asked for without one, any will do.
               if (name, version) not in have and (name, "") not in have and not (version == "" and name in found)]
    for name, version, where in sorted(missing):
        print(f"not found by the guest's linker: {name}@{version} of {where}", file=sys.stderr)
    for name in sorted(absent):
        print(f"no {name} for the guest", file=sys.stderr)
    # None at all would mean that the folder is not where it was.
    if not wanted:
        print(f"no NDK libraries under {toolchain}", file=sys.stderr)
    return 1 if missing or absent or not wanted else 0


if __name__ == "__main__":
    sys.exit(main())
