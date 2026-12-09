#!/usr/bin/env python3
"""Writes bundle.json, the manifest of a runtime bundle (BUNDLE.md describes the format).

  bundle_manifest.py BUNDLE_DIR RUNTIME_VERSION DYNARMIC_COMMIT SOURCE_COMMIT

Every file in the bundle is listed with its size, SHA-256 and role, and where a packer puts it in an APK; the manifest is
written last, so a bundle with one is whole.
"""
import hashlib
import json
import os
import sys

# The guest system libraries that come from the Android image, as opposed to the stub libraries the build makes.
SYSTEM_LIBS = {"libc.so", "libm.so", "libdl.so", "libstdc++.so", "libz.so", "liblog.so", "libc++.so"}
# The host ABIs a bundle can hold, each a folder of its own.
HOST_ABIS = ("arm64-v8a", "x86_64")


def sha256(path):
    """The file's SHA-256, read in 1 MB pieces (the libraries are a few MB)."""
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def role_of(rel):
    """A bundle file's role and where it goes in an APK ("{abi}": each host ABI's library folder; "{name}": each 32-bit
    library's own name). None for a file that is not part of the contract."""
    parts = rel.split("/")
    if len(parts) == 2 and parts[0] in HOST_ABIS:
        abi, name = parts
        if name == "libarm32.so":
            return "runtime", f"lib/{abi}/libarm32.so"
        if name == "libarm32proxy.so":
            return "proxy", f"lib/{abi}/{{name}}"
    if rel == "sysroot/bin/linker":
        return "guest-linker", "lib/{abi}/libarm32s-linker.so"
    if len(parts) == 3 and parts[:2] == ["sysroot", "lib"]:
        role = "guest-system" if parts[2] in SYSTEM_LIBS else "guest-stub"
        return role, "lib/{abi}/libarm32s-" + parts[2]
    if rel == "arm32-agent":
        return "guest-agent", "lib/{abi}/libarm32s-arm32-agent.so"
    if len(parts) == 2 and parts[0] == "notices":
        return "notice", "assets/arm32on64/" + parts[1]
    return None


def main(argv):
    if len(argv) != 5:
        sys.exit(__doc__)
    bundle, version, dynarmic, source = argv[1:]
    files = []
    for top, dirs, names in os.walk(bundle):
        dirs.sort()
        for name in sorted(names):
            path = os.path.join(top, name)
            rel = os.path.relpath(path, bundle).replace(os.sep, "/")
            if rel == "bundle.json":
                continue
            found = role_of(rel)
            if found is None:
                sys.exit(f"bundle_manifest: {rel} has no role in a bundle")
            role, install = found
            files.append({"path": rel, "role": role, "install_as": install, "size": os.path.getsize(path), "sha256": sha256(path)})
    abis = sorted(abi for abi in HOST_ABIS if os.path.isfile(os.path.join(bundle, abi, "libarm32.so")))
    if not abis:
        sys.exit("bundle_manifest: no host ABI has a runtime in " + bundle)
    manifest = {
        "format": 1,
        "runtime_version": version,
        "dynarmic_commit": dynarmic,
        "source_commit": source,
        "host_abis": abis,
        "guest_abi": "armeabi-v7a",
        # What a packer adds to an APK besides the bundle's files: the app's own 32-bit libraries under a prefix, and the
        # settings file the runtime reads (README.md, "Settings").
        "app_files": {
            "guest_library": "lib/{abi}/libarm32g-{name}",
            "settings": "lib/{abi}/libarm32on64-settings.so",
        },
        "files": files,
    }
    with open(os.path.join(bundle, "bundle.json"), "w", encoding="utf-8") as f:
        json.dump(manifest, f, indent=2)
        f.write("\n")
    print(f"bundle.json: {len(files)} files, host ABIs {', '.join(abis)}")


if __name__ == "__main__":
    main(sys.argv)
