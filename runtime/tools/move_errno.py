#!/usr/bin/env python3
"""Moves errno's place in each thread's storage, in the guest's C library and linker, in place.

  move_errno.py FILE...

Android 6 keeps errno in the third word of the thread's storage. Since Android 10 that word is the app's own
(TLS_SLOT_APP): a program that finds it runs on such an Android keeps its thread's state there, and each failed call would
write an error number over it. Errno goes to the fifth word, which was for the OpenGL libraries of the time; the guest's
are stubs that do not use it.

Both files have errno in one place, the function __errno, whose four instructions are in no other. A file changed already
stays as it is.
"""
import sys

# __errno in Thumb code: mrc p15, 0, r0, c13, c0, 3 (the thread's storage); adds r0, #8; bx lr.
BEFORE = bytes.fromhex("1dee700f 0830 7047")
# The same with adds r0, #16.
AFTER = bytes.fromhex("1dee700f 1030 7047")

for path in sys.argv[1:]:
    with open(path, "rb") as f:
        data = f.read()
    if data.count(AFTER) == 1 and BEFORE not in data:
        continue
    if data.count(BEFORE) != 1 or AFTER in data:
        sys.exit(f"{path}: not one __errno where this expects it")
    with open(path, "r+b") as f:
        f.seek(data.index(BEFORE))
        f.write(AFTER)
