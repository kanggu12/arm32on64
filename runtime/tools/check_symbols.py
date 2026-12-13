#!/usr/bin/env python3
"""Checks that a 32-bit app finds every function of the C library that its NDK let it link to.

  check_symbols.py NDK_TOOLCHAIN GUEST_LIBRARIES

The NDK has, for each API level, a libc.so, libm.so and libdl.so with the names an app may use, each with the version it
came with (LIBC_N for Android 7). The guest's linker, Android 6's, takes a name only with the version that is asked for,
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
DEPRECATED = "LIBC_DEPRECATED"


def names(readelf, library):
    """The (name, version) pairs a library defines; the version is "" where it has none."""
    out = subprocess.run([readelf, "-W", "--dyn-syms", str(library)], check=True, capture_output=True, text=True).stdout
    for line in out.splitlines():
        field = line.split()
        # Num: Value Size Type Bind Vis Ndx Name@@Version
        if len(field) < 8 or not field[0].endswith(":") or field[6] == "UND" or field[4] == "LOCAL":
            continue
        name, _, version = re.sub("@@?", "@", field[7]).partition("@")
        yield name, version


def main():
    toolchain, guest = map(pathlib.Path, sys.argv[1:3])
    readelf = toolchain / "bin" / "llvm-readelf"
    have = set()
    for library in guest.glob("*.so"):
        have.update(names(readelf, library))
    stubs = toolchain / "sysroot" / "usr" / "lib" / "arm-linux-androideabi"
    wanted = {}
    for api in range(21, LAST_API + 1):
        for library in ("libc.so", "libm.so", "libdl.so"):
            path = stubs / str(api) / library
            # Not every level has its own folder.
            if path.exists():
                for symbol in names(readelf, path):
                    wanted.setdefault(symbol, f"API {api}'s {library}")
    found = {name for name, _ in have}
    missing = [(name, version, where) for (name, version), where in wanted.items()
               if name not in LEFT_OUT and version != DEPRECATED
               # As it is asked for, or in a library without versions; asked for without one, any will do.
               and (name, version) not in have and (name, "") not in have and not (version == "" and name in found)]
    for name, version, where in sorted(missing):
        print(f"not found by the guest's linker: {name}@{version} of {where}", file=sys.stderr)
    # None at all would mean that the folder is not where it was.
    if not wanted:
        print(f"no NDK libraries in {stubs}", file=sys.stderr)
    return 1 if missing or not wanted else 0


if __name__ == "__main__":
    sys.exit(main())
