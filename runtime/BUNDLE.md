# The runtime bundle

`runtime/bundle.sh` collects everything a packer adds to an app into one folder, `build/runtime/bundle`. A packer reads
`bundle.json` first and installs the files it lists; it needs nothing else from this directory.

## Layout

```
build/runtime/bundle/
  bundle.json                  the manifest (below); written last, so a bundle that has one is whole
  arm64-v8a/libarm32.so        the runtime, for each host ABI built (stripped)
  arm64-v8a/libarm32proxy.so   the proxy that stands in for each 32-bit JNI library
  x86_64/libarm32.so           the same for x86-64 (emulators)
  x86_64/libarm32proxy.so
  sysroot/bin/linker           the guest's dynamic linker (Android 6.0, 32-bit ARM)
  sysroot/lib/*.so             the guest's system libraries and the runtime's stub libraries
  arm32-agent                  the guest program that serves the runtime's requests
  notices/NOTICES.txt          the licenses of all of the above
  notices/android-NOTICE.html.gz
  notices/ndk-NOTICE.gz
```

The guest files (`sysroot/`, `arm32-agent`) are 32-bit ARM and the same for every host ABI.

## What goes where in an APK

For each host ABI `{abi}` the app is packed for, and each 32-bit library `{name}` in the app's `lib/armeabi-v7a/`:

| Bundle file | Role | In the APK |
| --- | --- | --- |
| `{abi}/libarm32.so` | `runtime` | `lib/{abi}/libarm32.so` |
| `{abi}/libarm32proxy.so` | `proxy` | `lib/{abi}/{name}`, once per 32-bit library |
| `sysroot/bin/linker` | `guest-linker` | `lib/{abi}/libarm32s-linker.so` |
| `sysroot/lib/{lib}` | `guest-system` or `guest-stub` | `lib/{abi}/libarm32s-{lib}` |
| `arm32-agent` | `guest-agent` | `lib/{abi}/libarm32s-arm32-agent.so` |
| `notices/{file}` | `notice` | `assets/arm32on64/{file}` |

The proxy exports `JNI_OnLoad`, for libraries Java loads, and `ANativeActivity_onCreate`, for the library an
activity of the class `android.app.NativeActivity` opens (its `android.app.lib_name` meta-data). An activity that
names another function in `android.app.func_name` cannot start through the proxy.

The packer also adds, from the app itself and from the user's choices:

| What | In the APK |
| --- | --- |
| each 32-bit library, unchanged | `lib/{abi}/libarm32g-{name}` |
| the settings file (README.md, "Settings"), in every packed app: comments that say what packed it, and the settings chosen | `lib/{abi}/libarm32on64-settings.so` |

The runtime also reads the app's saved settings, `files/arm32on64/settings` in the app's private data folder, in the
same `key=value` format: the packed app's own code writes them there (its bootstrap, on `arm32on64 set`), and they come
before the baked file (README.md, "Settings").

Every name ends in `.so` and sits in `lib/{abi}/` so that the package installer extracts it with the libraries; the
app must therefore extract native libraries (`android:extractNativeLibs="true"`). The runtime finds all of them next
to itself by these names.

## bundle.json

```json
{
  "format": 1,
  "runtime_version": "0.1.0",
  "dynarmic_commit": "<40 hex digits>",
  "source_commit": "<git describe of this repository, -dirty when built from changes not committed>",
  "host_abis": ["arm64-v8a", "x86_64"],
  "guest_abi": "armeabi-v7a",
  "app_files": {
    "guest_library": "lib/{abi}/libarm32g-{name}",
    "settings": "lib/{abi}/libarm32on64-settings.so"
  },
  "files": [
    {"path": "arm64-v8a/libarm32.so", "role": "runtime", "install_as": "lib/arm64-v8a/libarm32.so", "size": 0, "sha256": "<hex>"}
  ]
}
```

- `format` changes only when a field changes meaning or a field a packer needs is added; a packer refuses a format it
  does not know.
- `files` lists every file in the bundle but `bundle.json`, sorted by path. `install_as` uses the placeholders of the
  tables above: `{abi}` for each host ABI packed, `{name}` for each 32-bit library. A packer checks each file's
  `sha256` before using it.
- `host_abis` names the ABIs that have a runtime in this bundle.
