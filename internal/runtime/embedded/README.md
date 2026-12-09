# Embedded runtime

`make runtime` copies the runtime bundle here (`bundle.json`, `<abi>/`, `sysroot/`,
`arm32-agent`, `notices/`) and the build embeds it in the binary. Only this file is kept
in the repository.
