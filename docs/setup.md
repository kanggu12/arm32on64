# Setting up arm32on64

1. [Requirements](#requirements)
2. [Install](#install)
3. [adb](#adb)
4. [Connect a phone](#connect-a-phone)
5. [The signing key](#the-signing-key)
6. [Environment variables](#environment-variables)
7. [Upgrade and uninstall](#upgrade-and-uninstall)

## Requirements

| For | It needs |
|:---:|:---|
| Computer | Linux or Windows, on x64 or arm64; anything Docker runs on, macOS included, with the [container image](container.md) |
| adb | 1.0.39 or later, for everything that talks to a phone; `inspect` and `pack` work without it |
| Phone | 64-bit ARM with Android 7.0 or later ([which phones gain what](compatibility.md#phones)) |
| Interface | a terminal of at least 60 by 18 cells |
| Install script | `curl` and `tar`; on Windows, PowerShell 5.1 or later |

The executable is one file with the runtime in it. It needs neither Java nor the Android SDK.

## Install

The [Quick start](../README.md#quick-start) has the command for each system. The installer downloads the release's
archive for your system and machine, checks it against the release's SHA-256 sums and puts the executable in
`~/.local/bin`, or on Windows in `%LOCALAPPDATA%\Programs\arm32on64`. The Windows installer adds that folder to your
`PATH`: open a new terminal after it. On Linux, when the folder is not on your `PATH` yet, the installer prints the line
that puts it there for your shell.

These variables change what it does, set on `sh` (`curl -fsSL URL | ARM32ON64_BIN_DIR=~/bin sh`) or in PowerShell
before the command (`$env:ARM32ON64_BIN_DIR = 'D:\tools'`):

| Variable | Default | Effect |
|:---:|:---|:---|
| `ARM32ON64_VERSION` | the script's release | install another release |
| `ARM32ON64_BIN_DIR` | `~/.local/bin`, `%LOCALAPPDATA%\Programs\arm32on64` | where the executable goes |
| `ARM32ON64_BASE_URL` | GitHub releases | download from a mirror, which holds the files under `vX.Y.Z/` |

The installer needs no other variable, so it runs in a container or a CI step: without `HOME` set, name the folder in
`ARM32ON64_BIN_DIR`.

On macOS, whose builds ended with 0.7.0, or where nothing is to be installed, Docker runs the release's Linux program
from the [container image](container.md), with adb, through the computer's adb server or one of its own.

### The release's files

To install by hand, take the archive for your system from the
[releases page](https://github.com/kanggu12/arm32on64/releases), unpack it and put the executable on your `PATH`.
`x64` is what `uname -m` calls `x86_64`.

| File | What it is |
|:---:|:---|
| `arm32on64-0.8.1-linux-x64.tar.gz`, `-linux-arm64.tar.gz` | Linux |
| `arm32on64-0.8.1-windows-x64.zip`, `-windows-arm64.zip` | Windows |
| `arm32on64-0.8.1-linux-installer.sh`, `-windows-installer.ps1` | the installers |
| `arm32on64-0.8.1-android.apk` | the app for the phone, which packs without a computer ([On the phone](phone-app.md)) |
| `arm32on64-0.8.1-checksums.txt` | the SHA-256 of every file above |

Each archive holds a folder with the executable, the README, the changelog and the licenses. A release is built by
GitHub Actions, which signs a record of where each file came from, including the app:

```sh
gh attestation verify arm32on64-0.8.1-linux-x64.tar.gz --repo kanggu12/arm32on64
```

### From source

[CONTRIBUTING.md](../.github/CONTRIBUTING.md#build-and-try-it) has the commands: Docker builds the runtime, Go the
executable.

## adb

`adb` is Android's own tool for talking to a phone, part of the SDK's platform tools. Without it, `arm32on64 devices`
prints the command for your system:

| System | Command |
|:---:|:---|
| Debian, Ubuntu | `sudo apt install adb` |
| Fedora | `sudo dnf install android-tools` |
| Windows | `winget install Google.PlatformTools` |

Google also has it [as a download](https://developer.android.com/tools/releases/platform-tools). arm32on64 takes the
first adb it finds: the one `ARM32ON64_ADB` names, the one on `PATH`, then the SDK of `ANDROID_HOME` or
`ANDROID_SDK_ROOT`, and then where Android Studio and winget put it.

## Connect a phone

1. Turn on the developer options: in the phone's Settings, under About phone, tap **Build number** seven times.
2. In the developer options, turn on **USB debugging**.
3. Plug the phone in, and allow this computer in the prompt the phone shows.
4. `arm32on64 devices` lists it:

```
SERIAL       STATE   MODEL             ANDROID      32-BIT  PACKS FOR  ABIS
R5CX10ABCDE  device  Example Phone X9  17 (SDK 37)  no      arm64-v8a  arm64-v8a
```

`no` under 32-BIT is a phone that runs 64-bit code only.

Without a cable, on Android 11 and later: turn on **Wireless debugging** in the developer options, choose
**Pair device with pairing code**, and give adb the address and the code it shows, then the address of the wireless
debugging page itself:

```sh
adb pair 192.0.2.10:37123
adb connect 192.0.2.10:41235
```

With several devices connected, commands take one with `-s SERIAL` or from `ANDROID_SERIAL`.

## The signing key

Android installs only signed apps, and updates an app only with one signed by the same key. The first `pack` or
`install` makes a key for you, RSA 3072 with a self-signed certificate, and every app packed on this computer is signed
with it:

| System | Kept at |
|:---:|:---|
| Linux | `~/.config/arm32on64/signing-key.pem`, or under `$XDG_CONFIG_HOME` when that is set |
| Windows | `%AppData%\arm32on64\signing-key.pem` |

After the first pack in the interface, the last page names the new key and offers to keep a copy of it:

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/screen-new-key-dark.png">
    <img alt="The interface's last page after the first pack: the app is installed, with the list of what packing changed and the expansion file copied to the device, and under New signing key the key's file and that updates of the apps it signs need the same key. The choices are to start the app, keep a copy of the key, pack another app, or go back to the devices." src="assets/screen-new-key-light.png" width="100%">
  </picture>
</p>

Each app gets a certificate of its own, made from the key alone and named for the app's package, the same on any
computer.
Android takes apps with one certificate for one publisher's: they share their `signature` permissions, and one can run
as the other and read its data (`sharedUserId`). With a certificate each, two apps you packed stay apart as their
publishers made them, and the key is still all there is to keep.

arm32on64 0.4.0 and earlier do not make these certificates: they cannot update an app that 0.4.1 or later installed,
and say that it was packed with another key and should be uninstalled, which would lose its data. Use 0.4.1 or later on
every computer that packs for that phone: `arm32on64 update` brings it.

Apps packed by arm32on64 0.4.0 and earlier have the key's own certificate, which their updates need again:

- `install`, `refresh`, `restore` and `move` sign an app as the one on the phone is signed, which they read from the
  app's APK there. Once it is uninstalled, the next install gives it a certificate of its own.
- `pack`, which sees no phone, keeps the key's own certificate for a file packed with it, packed again, and for a newer
  version written over such a packed file (`-o` naming it, or the default name beside the app), as long as that file's
  signature by your key holds: the certificate itself is in every app you packed, and anybody can copy it. To update
  such an app from any other file, install it with `arm32on64 install`.

The changes that `pack` and `install` list end with the certificate the app was signed in.

`arm32on64 key show` prints the key's fingerprint, that of its own certificate. An app packed with another key does not
update the one on the phone, so take the key along to a new computer:

```sh
arm32on64 key export arm32on64-signing-key.json     # on the old one; asks for a password
arm32on64 key import arm32on64-signing-key.json     # on the new one
```

The exported file is encrypted with the password. The [commands](commands.md#the-signing-key) have the details.

## Environment variables

| Variable | Effect |
|:---:|:---|
| `ARM32ON64_ADB` | the adb to run |
| `ARM32ON64_KEY` | the signing key's file, instead of the one above |
| `ARM32ON64_KEY_PASSWORD` | the password for `key export` and `key import` |
| `ARM32ON64_NO_UPDATE_CHECK` | any value: no looking for new releases, except when `update` is asked to |
| `ARM32ON64_IMAGE` | set by the [container image](container.md) to its name: `update` names the image of a newer release to pull, and replaces nothing |
| `ANDROID_SERIAL` | the device to use when `-s` does not say |
| `ANDROID_HOME`, `ANDROID_SDK_ROOT` | where to look for adb when it is not on `PATH` |
| `NO_COLOR` | any value: the interface without colors |

adb reads its own, such as `ANDROID_ADB_SERVER_PORT`, as usual. Two of them put adb's server on another computer, or
on the one a container runs on: `ADB_SERVER_SOCKET=tcp:HOST:PORT`, or `ANDROID_ADB_SERVER_ADDRESS=HOST` with the port.
arm32on64 then tries that server before the first command that needs it, and says at once when it does not answer,
where adb would wait for two minutes. Neither adb nor arm32on64 starts a server there.

## Upgrade and uninstall

```sh
arm32on64 update       # the newest release, in place of the one you have
arm32on64 refresh      # its runtime, for the packed apps on the phone
```

`update` replaces the executable where it is, whichever way it got there; the installer of a newer release does too. The
signing key and the apps on the phone stay as they are until `refresh`, which keeps their data. A new release is
announced once a day at most ([how, and how to turn it off](commands.md#arm32on64-itself)).

To remove arm32on64, delete the executable (`~/.local/bin/arm32on64`, or the `arm32on64` folder under
`%LOCALAPPDATA%\Programs`, with the entry for it in your `PATH`), the folder of the signing key, and the `arm32on64`
folder in your cache folder, which remembers the newest release and holds the lock of a running restore
(`~/.cache` or `%LOCALAPPDATA%`). Packed apps go on working without it, and are uninstalled on the phone like any other
app.
