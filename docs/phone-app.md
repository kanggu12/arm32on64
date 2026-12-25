# arm32on64 on the phone

arm32on64's app packs an app on the phone itself, without a computer, and installs it there. It is the same command a
computer runs, built for the phone and carried inside the app: it reads and packs an app file as on a computer, and signs
it with a key the app keeps. The app around it takes the file, shows what it is, installs the packed app through
Android's installer, and lists, opens and reports on the apps packed on the phone.

1. [Install the app](#install-the-app)
2. [Bring an app in](#bring-an-app-in)
3. [Pack and install](#pack-and-install)
4. [The apps on the phone](#the-apps-on-the-phone)
5. [The signing key](#the-signing-key)
6. [A phone that runs 32-bit code](#a-phone-that-runs-32-bit-code)
7. [What the app asks of Android](#what-the-app-asks-of-android)
8. [The same on a computer](#the-same-on-a-computer)

<table>
  <tr>
    <td width="33%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="assets/phone-home-dark.png">
        <img alt="The app's first page: the arm32on64 mark with the version 0.8.1 beside it, a blue dot and the line that the phone runs 64-bit code only, a Settings button, four packed test apps as cards with their icons, names and versions and a blue dot saying that each runs with the runtime, and the Import app button at the foot." src="assets/phone-home-light.png" width="100%">
      </picture>
    </td>
    <td width="33%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="assets/phone-import-dark.png">
        <img alt="The sheet of an app file brought in, over the blurred first page: GLES Test, version 1.0 (1), its package, its size, its native code armeabi-v7a and that it is made with native code, then a blue dot and Needs packing, as it has 32-bit ARM code only, and the buttons Save packed file and Pack and install." src="assets/phone-import-light.png" width="100%">
      </picture>
    </td>
    <td width="33%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="assets/phone-done-dark.png">
        <img alt="The same sheet once the app is installed: a green check and Installed, then what packing changed, from the runtime 0.8.1 it added to the key it was signed with, and the buttons Done and Open." src="assets/phone-done-light.png" width="100%">
      </picture>
    </td>
  </tr>
  <tr>
    <td align="center">The apps on the phone</td>
    <td align="center">An app file brought in</td>
    <td align="center">Packed and installed</td>
  </tr>
</table>

<i>Real captures of a test build on an Android 17 emulator, which packs for x86_64; on a phone it packs for
arm64-v8a.</i>

## Install the app

Download `arm32on64-X.Y.Z-android.apk` from the [releases](https://github.com/kanggu12/arm32on64/releases) on the phone
and open it. Android asks once whether the browser or file manager it came through may install apps.

| For | It needs |
|:---:|:---|
| Phone | 64-bit ARM (arm64-v8a) with Android 12 or later |
| Room | about 40 MB for the app, and for each pack the app file twice over while it works |

A phone with an older Android refuses to install it; the computer's command packs for Android 7.0 and later.

Every release of the app is signed with the same key, so the APK of a newer release installs over the app the same
way, and the app keeps its signing key and any earlier ones. The app has no network access and does not look for a
newer release itself. The certificate's SHA-256 is in [app/release-certificate.txt](../app/release-certificate.txt),
and the release's checksums file has the SHA-256 of the APK file itself:

```sh
apksigner verify --print-certs arm32on64-X.Y.Z-android.apk     # Signer #1 certificate SHA-256 digest: 0f0e9898...
```

## Bring an app in

Three ways bring an app file in:

- **Import app**, the button at the foot of the first page, opens Android's file picker.
- **Share** a file to arm32on64 from another app.
- **Open with** arm32on64, from a file manager.

It takes an `.apk`, a bundle (`.apks`, `.xapk`, `.apkm`), or the APKs of one app picked together, which it puts into a
bundle. Expansion files (`.obb`) picked with an app, under their store names (`main.12.com.example.game.obb`), come with
it, as those a bundle carries do. The file is read into the app's own folder first, so the app it came from may close.
A file of up to 8 GB is read, and a file that is no app file by its name not at all; Close stops a reading. While a file
is read, packed or installed, another one handed over waits: the app says so, and takes it once you hand it over again.
Of `file://` addresses it reads only files of the shared storage.

The command reads it and the sheet shows what it is: its name, version, package, size, native code, the engine it was
made with, its APKs and expansion files, and what packing means for it.

| It says | When | The sheet offers |
|:---:|:---|:---|
| Needs packing | the app has 32-bit ARM code only | Pack and install, Save packed file |
| Packed already | arm32on64 packed it; packing it again gives it this version's runtime | Pack and install, Save packed file |
| Runs as it is | it has 64-bit code, or no native code | Install as it is |
| Cannot be packed | it has no ARM code, or it is the base of an app in several APKs without the others | nothing |
| A backup | `arm32on64 backup` made it, which `arm32on64 restore` on a computer puts on a phone | nothing |

When the app is installed already, the sheet says whether this phone's key signed it: then packing it again updates it
with its data, and otherwise Android refuses the update until that key is [imported](#the-signing-key).

## Pack and install

**Pack and install** packs the app, installs it, and copies its expansion files. The sheet shows each step as it goes:
Reading, Adding the runtime, Signing, Installing, and Copying expansion files where there are any. **Stop** ends a pack
that runs, and the sheet is back where it was.

- **Android asks once** whether arm32on64 may install apps: the sheet leads to Android's own setting for it, and the
  pack goes on when you are back, for that file, only once it is allowed. An app installed as it is with expansion files
  has arm32on64 start itself again first: Android lets it into other apps' folders of expansion files only from its next
  start after it was allowed. A packed app takes its files itself.
- **Android asks again** for each install, in its own words, with the app's name and icon: one tap on Install or Update.
  Left unanswered, the question is there again when you come back to arm32on64; **Close** gives the install up, at
  any moment. An update is asked about like a first install.
- **The packed app is the computer's**: the same changes, the same runtime and the same kind of signature. The sheet
  lists the changes at the end, as `arm32on64 pack` prints them, with **Open**.

**Save packed file** packs the app into a file you pick, as `arm32on64 pack` does on a computer, to install on another
phone. A packed app runs on any 64-bit phone with Android 7.0 or later, with or without 32-bit support.

## The apps on the phone

The first page lists every packed app on the phone, also those a computer installed. A dot says how each runs here:

| Dot | It means |
|:---:|:---|
| With the runtime | the runtime runs its 32-bit code |
| Natively | the phone runs its 32-bit code itself |
| Older runtime | an arm32on64 before 0.6.0 packed it: it runs as before, and this app cannot open its settings or reports until it is packed again |

A tap on an app opens its sheet: its package, the version of arm32on64 that packed it, how it runs, and which key signed
it, with these:

- **Open** starts it.
- **Settings** opens the app's own [settings panel](settings.md#on-the-phone), the one its icon's long press opens.
- **Report** collects its session logs into a zip, with a summary of the app and the phone and with e-mail addresses
  taken out, and hands it to Android's sharing. A report made on the phone has no device log: only a computer may read
  that, and `arm32on64 report` adds it.
- **Uninstall** has Android remove it, with its data, after its own question.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/phone-app-ko-dark.png">
    <img alt="The sheet of an installed app, in Korean: GLES Test 1.0, its package, the version of arm32on64 that packed it, 0.8.1, a blue dot saying that it runs with the runtime, signed with this phone's key, and the rows Settings, Report and Uninstall, with Open at the foot." src="assets/phone-app-ko-light.png" width="260">
  </picture>
</p>

Settings and Report open for an app that this phone's key signed. A packed app lets in only whoever holds the key it is
signed with, which the app shows it by signing a question the packed app asks;
[Internals](internals.md#the-bootstrap) says how. Whoever holds that key could install an update over the app anyway.

## The signing key

The first pack makes the key, in the app's own files, where no other app reads it. Android updates an app only with one
signed by the same key, so the key is what keeps the apps packed here updatable. **Settings** shows its SHA-256 and since
when it is here, made or imported, and:

- **Export** asks for a password of 8 characters or more, then for the file, and writes the key into it sealed with the
  password. The file is the one `arm32on64 key export` writes on a computer.
- **Import** takes such a file, from this phone, another one or a computer, and makes its key the one new apps are
  signed with. Before the password, it names the apps the key in use signed. That key stays in the app as an earlier
  key: an app installed with it is packed with it again, and its settings and reports open with it.
- **Earlier keys** lists each key an import replaced, with the apps it signs, and exports it.

So one key can pack on the phone and on a computer: export it on one, import it on the other, and either updates the
apps the other installed. Android's own backups leave the app out, and its transfer of apps and data to a new phone
leaves the keys out: uninstalling the app, or a new phone, loses the keys unless they were exported.

**Language** follows the phone's, English or Korean; on Android 13 and later the row opens Android's choice of a language
for this app alone.

## A phone that runs 32-bit code

Phones made before 2023 mostly run 32-bit ARM code themselves. The app says so at the top of its first page, and still
packs and installs: the packed app runs its own 32-bit code there, without the runtime, and the same file runs on a
phone without 32-bit support. A packed app installed now updates with the same key on the next phone, and **Save packed
file** gives the file to carry over.

## What the app asks of Android

| It asks for | For |
|:---:|:---|
| Installing apps (`REQUEST_INSTALL_PACKAGES`) | installing the packed app; Android asks you once, and again for each install |
| Uninstalling apps (`REQUEST_DELETE_PACKAGES`) | Uninstall; Android asks you each time |

It sees the apps that have a screen to start, as every packed app has, and those it installed; it does not ask to see
every app. It has no network access, and sends nothing anywhere.

## The same on a computer

Each thing the app does has its command, which the app runs or matches:

| On the phone | On a computer |
|:---:|:---|
| the sheet of an app file | `arm32on64 inspect FILE` |
| Pack and install | `arm32on64 install FILE` |
| Save packed file | `arm32on64 pack FILE -o OUT` |
| the progress | `arm32on64 pack FILE --json --steps`, which the app reads ([In scripts](commands.md#in-scripts)) |
| the list | `arm32on64 list` |
| Settings of an app | `arm32on64 set`, or the panel itself |
| Report | `arm32on64 report` |
| Export and Import | `arm32on64 key export`, `arm32on64 key import` |
