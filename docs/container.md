# The container image

`ghcr.io/kanggu12/arm32on64` is arm32on64 in a container: the Linux program of a release, unchanged from its archive,
with Debian's `adb`. It is built for linux/amd64 and linux/arm64, which Docker runs on Linux, macOS and Windows.

1. [When to use it](#when-to-use-it)
2. [Pack an app](#pack-an-app)
3. [With a phone, through the computer's adb](#with-a-phone-through-the-computers-adb)
4. [Wireless debugging, with adb in a container](#wireless-debugging-with-adb-in-a-container)
5. [The key and what is kept](#the-key-and-what-is-kept)
6. [Files and their owner](#files-and-their-owner)
7. [Updating](#updating)
8. [In CI](#in-ci)
9. [What is inside](#what-is-inside)
10. [Troubleshooting](#troubleshooting)

## When to use it

| Where | Why the image |
|:---:|:---|
| A Mac | The builds for macOS ended with 0.7.0. Docker Desktop runs the image's arm64 build on Apple silicon and its amd64 build on an Intel Mac. |
| CI | One `docker run` packs an app, with the job's key, and nothing is installed on the machine. |
| A computer to keep as it is | Nothing goes on it but the image and a volume with the key. |

`pack` and `inspect` need nothing else. Commands that talk to a phone (`devices`, `install`, `move` and the rest, and
the interface) need an adb server: the computer's own, or one in a container of its own for a phone's wireless
debugging. A command run without a terminal says nothing of new releases; the interface needs `docker run -it`, which
`docker compose run` gives.

## Pack an app

In the folder of the app:

```sh
docker run --rm -u "$(id -u):$(id -g)" -v "$PWD:/work" -v arm32on64-home:/home/arm32on64 \
  ghcr.io/kanggu12/arm32on64 pack game.apk
```

In PowerShell, with Docker Desktop, which gives the files to you whatever the user in the container:

```powershell
docker run --rm -v "${PWD}:/work" -v arm32on64-home:/home/arm32on64 ghcr.io/kanggu12/arm32on64 pack game.apk
```

The packed app, `game-arm32on64.apk`, lands beside `game.apk`. The first pack makes the signing key in the volume
`arm32on64-home`, and every later run with that volume signs with it.

For a folder of apps, [docker/compose.yaml](../docker/compose.yaml) has a service that packs each app file in its
folder:

```sh
curl -fsSLO https://raw.githubusercontent.com/kanggu12/arm32on64/main/docker/compose.yaml
echo "ARM32ON64_USER=$(id -u):$(id -g)" > .env     # on Linux, once: the packed apps are yours
docker compose run --rm pack
```

## With a phone, through the computer's adb

The phone is connected to the computer as for arm32on64 itself ([Connect a phone](setup.md#connect-a-phone)), and the
computer's adb server talks to it. In the container, `ADB_SERVER_SOCKET` names that server, and arm32on64 and adb
reach it there, and start none of their own. The compose file does this for any command, from the folder it is in:

```sh
docker compose run --rm arm32on64                     # the interface
docker compose run --rm arm32on64 devices
docker compose run --rm arm32on64 install game.apk
```

Without compose, the same command for the interface:

```sh
docker run --rm -it -u "$(id -u):$(id -g)" -v "$PWD:/work" -v arm32on64-home:/home/arm32on64 \
  --add-host host.docker.internal:host-gateway -e ADB_SERVER_SOCKET=tcp:host.docker.internal:5037 \
  ghcr.io/kanggu12/arm32on64
```

What the computer's adb server needs:

| Docker | The computer's adb server |
|:---:|:---|
| Docker Desktop, on macOS or Windows | nothing more: `adb devices` on the computer starts it, and the container reaches it at `host.docker.internal` |
| Docker on Linux | nothing more when the container shares the computer's network, as below. Through `host.docker.internal`, as the compose file reaches it, the server has to listen on every network the computer is on: `adb kill-server && adb -a start-server`. adb asks nobody to sign in, so anyone on those networks can then use the phone over adb. |

On Linux, share the computer's network, and the container reaches the server as it is, on `127.0.0.1`, where nothing
else on the network does:

```sh
docker run --rm -it --network host -u "$(id -u):$(id -g)" -v "$PWD:/work" -v arm32on64-home:/home/arm32on64 \
  -e ADB_SERVER_SOCKET=tcp:127.0.0.1:5037 ghcr.io/kanggu12/arm32on64
```

adb starts a server of its own only for a socket on `localhost`, so `127.0.0.1` here keeps it from starting one in the
container when the computer's is not running.

A phone on USB can also go into the container itself, on Linux: the `adb` service of the compose file has the lines
for it, which are commented out. They give it the computer's USB devices (`devices:`, never `--privileged`) and the
group that owns their files (`group_add:`). The computer's own adb server must be stopped first, as only one server can
hold a phone, and the phone plugged in before the container starts; one plugged in again later needs a new container,
`docker compose up -d --force-recreate adb`.

## Wireless debugging, with adb in a container

With Android 11 and later, adb reaches a phone over Wi-Fi, and that adb can be in a container of its own, which the
compose file starts. Turn on **Wireless debugging** in the phone's developer options, then:

```sh
docker compose up -d adb                                  # adb's server, in a container of its own
docker compose exec adb adb pair 192.0.2.10:37123         # Pair device with pairing code: its address, then its code
docker compose exec adb adb connect 192.0.2.10:41235      # the address on the Wireless debugging page
ARM32ON64_ADB_SERVER=tcp:adb:5037 docker compose run --rm arm32on64
docker compose down adb                                   # when you are done
```

The server listens only to the other containers of the compose file. Its key, which the phone remembers once paired,
stays in the volume, so the next time `connect` is enough. The phone has to be on a network the computer reaches.

## The key and what is kept

The image's home folder, `/home/arm32on64`, holds all that is kept between runs:

| Path | What it is |
|:---:|:---|
| `.config/arm32on64/signing-key.pem` | the signing key, which the first pack makes ([The signing key](setup.md#the-signing-key)) |
| `.cache/arm32on64/` | the newest release known, and the lock of a running restore |
| `.android/` | adb's own key, when adb runs in the container |

The compose file and the commands above keep it in the volume `arm32on64-home`; `ARM32ON64_HOME=/path/to/folder` has
compose keep it in a folder of yours, which has to be there first (`mkdir -p /path/to/folder`): Docker makes a missing
one as root, where the container's user cannot write. To use the key of an arm32on64 installed on the same Linux computer, put its
folder in the key's place, `-v ~/.config/arm32on64:/home/arm32on64/.config/arm32on64`. From another computer, take it
along with `key export` and `key import`; the file goes in the folder of the apps:

```sh
arm32on64 key export arm32on64-signing-key.json                                  # where the key is
docker compose run --rm arm32on64 key import arm32on64-signing-key.json          # into the volume
```

`docker volume rm arm32on64-home` removes the key with the volume. The apps signed with it are then updated only by a
copy of it: `key export` makes one.

## Files and their owner

The container writes into your folder as its user. On Linux that user has to be you, or the packed app and the key in a
folder of yours belong to the image's user, 10001: `-u "$(id -u):$(id -g)"` with `docker run`, and for compose, once,
in the folder of the compose file:

```sh
echo "ARM32ON64_USER=$(id -u):$(id -g)" > .env
```

The image's home folder takes any user id, in a new volume too. Docker Desktop gives every file in a folder of yours to
you, whatever the user in the container.

## Updating

```sh
docker pull ghcr.io/kanggu12/arm32on64
```

| Tag | What it is |
|:---:|:---|
| `latest` | the newest release, which a pull without a tag takes |
| `X.Y` | the newest release of X.Y, with its fixes |
| `X.Y.Z` | that release, as it was published |

A program in a container cannot replace itself: `arm32on64 update` in the image names the pull that brings the newer
release, this one or `docker compose pull` beside the compose file, and its `X.Y.Z` tag for those who keep to one
release; it replaces nothing. When a newer release is out, a command in a terminal says the same in one line, once a day at most as the
volume remembers when it looked; `ARM32ON64_NO_UPDATE_CHECK=1` turns it off. After the pull, `refresh` gives the packed
apps on the phone the new runtime, as with the installed command ([Upgrade](setup.md#upgrade-and-uninstall)).

Each release's image is built by GitHub Actions from the release's own archives, which signs a record of where it came
from:

```sh
gh attestation verify oci://ghcr.io/kanggu12/arm32on64:X.Y.Z --repo kanggu12/arm32on64
```

## In CI

A step of GitHub Actions that packs an app with the key kept in the repository's secret `ARM32ON64_KEY`, the contents
of `signing-key.pem`:

```yaml
- name: pack
  env:
    KEY: ${{ secrets.ARM32ON64_KEY }}
  run: |
    (umask 077 && printf '%s\n' "$KEY" >"$RUNNER_TEMP/key.pem")
    docker run --rm -u "$(id -u):$(id -g)" -v "$PWD:/work" -v "$RUNNER_TEMP/key.pem:/key.pem:ro" \
      -e ARM32ON64_KEY=/key.pem ghcr.io/kanggu12/arm32on64:X.Y pack game.apk
```

`ARM32ON64_KEY` names the key's file in place of the one in the home folder. `--json` gives what `pack` did, for the
steps after it ([In scripts](commands.md#in-scripts)).

## What is inside

| Part | What it is |
|:---:|:---|
| `/usr/local/bin/arm32on64` | the program of the release's Linux archive for the image's processor, unchanged, the runtime in it |
| `/usr/share/doc/arm32on64/` | that archive's license, changelog, README and third-party notices, with the runtime's |
| `adb` | Debian's own, which Debian builds from Android's source, under Apache-2.0 |
| the system | Debian 13 slim, with the certificates GitHub is checked with |
| the user | `arm32on64`, id 10001, which is not root, in `/work` |
| `HOME` | `/home/arm32on64`, for any user id |
| `ARM32ON64_IMAGE` | the image's name, which `update` names a tag of |

The image has no default command: without one it opens the interface. Every Debian package's license is in the image,
in `/usr/share/doc/PACKAGE/copyright`, and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md#the-container-image) names
what the image adds to the program.

## Troubleshooting

| It says | What to do |
|:---:|:---|
| `ADB_SERVER_SOCKET names adb's server at host.docker.internal:5037, which refuses the connection` | No adb server listens there for the container. On Linux, share the computer's network ([as above](#with-a-phone-through-the-computers-adb)), or start the server with `adb -a start-server`, which anyone on the computer's networks can then use; on Docker Desktop, start it with `adb devices` on the computer. |
| `... which has a name that no address was found for` | Docker on Linux knows `host.docker.internal` only with `--add-host host.docker.internal:host-gateway`, which the compose file has. |
| `... which does not answer within 5 seconds` | A firewall on the computer drops what comes from Docker's networks: let them reach the server's port, 5037. |
| `nothing can be written in . (permission denied)` | The container's user may not write in your folder: run it as you ([Files and their owner](#files-and-their-owner)). |
| `the signing key ... cannot be read (permission denied)` | Another user id made the key in the volume: run as that one, which is the image's own (10001) when no `-u` and no `.env` were given. |
| `no command given, and no terminal for the interface` | The interface needs a terminal: `docker run -it`, or `docker compose run`. |
| `no permissions`, for a phone on USB in the container | The container's user lacks the group of the phone's device file: give it with `group_add:`. |
