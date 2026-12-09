## What and why

<!-- What this changes, and the problem it solves. Link the issue: Fixes #123 -->

## How it was tested

<!-- The checks you added or ran. For anything that reaches a device: the emulator image, and the apps tried. -->

## Checklist

- [ ] `make check` passes, and `runtime/test.sh` (host, linux and on an emulator) if this touches the runtime
- [ ] `tests/e2e.sh` passes on an emulator if this touches packing, installing, settings or the bootstrap
- [ ] The new behavior has a check that fails without the change
- [ ] An action added to the command line is in the interface too, through `core.Service`
- [ ] `make notices` after a dependency changed
- [ ] `CHANGELOG.md` says what changed for the people who use arm32on64, under Unreleased
