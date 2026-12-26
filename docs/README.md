<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
    <img alt="arm32on64" src="assets/logo-light.svg" width="360">
  </picture>
</p>

# Guides

New here? The [Quick start](../README.md#quick-start) installs the command, finds the phone and packs a first app.

## Using it

| Guide | For |
|:---:|:---|
| [Setup](setup.md) | installing on Linux and Windows, adb, connecting a phone, the signing key, uninstalling |
| [Container image](container.md) | arm32on64 with Docker, on macOS and in CI too: packing, a phone through the computer's adb or over Wi-Fi, the key's volume, updating |
| [Commands](commands.md) | every command and flag, the interface's way to each, JSON output and exit codes |
| [On the phone](phone-app.md) | the app that packs and installs on the phone itself, its apps' settings and reports, and the key |
| [Settings](settings.md) | what each setting does, the settings panel on the phone, and which value wins |
| [Game controllers](controller.md) | a controller pressing a game's buttons on the screen, its mapping and the file of it |
| [Compatibility](compatibility.md) | phones and Android versions, kinds of apps, the system libraries covered, video and sound, compressed textures |
| [Troubleshooting](troubleshooting.md) | a phone that is not listed, an app that is not packed, installed or moved, or does not run well |

## Understanding it

| Guide | For |
|:---:|:---|
| [How it works](how-it-works.md) | what packing changes in an app, how the runtime runs its code, how frames are paced |
| [Internals](internals.md) | the packages and source files, the tests, how a release is built |
| [Contributing](../.github/CONTRIBUTING.md) | building it, running the tests, what a change needs |
| [Changelog](../CHANGELOG.md) | what changed in each release |
| [Third-party notices](THIRD_PARTY_NOTICES.md) | the license of everything arm32on64 is built from |
