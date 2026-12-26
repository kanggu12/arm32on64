# arm32on64's container image: the Linux program of a release, with Debian's adb, for a Mac, a CI job, or a computer
# where nothing is to be installed (docs/container.md).
#
# It is built from the files a release is made of, not from the source: the folder that make dist writes is its
# context, and the program in the image is the very one in the release's archive for the image's processor.
#
#   make dist
#   docker build -f docker/Dockerfile --build-arg VERSION=X.Y.Z -t arm32on64:local dist/release
#
# .github/workflows/release.yml builds it so for linux/amd64 and linux/arm64, from the archives it publishes, and pushes
# it to ghcr.io/kanggu12/arm32on64.

# The archive is checked and unpacked on the builder's own platform: nothing of it runs here, so an image for another
# processor needs no emulation for this part.
FROM --platform=$BUILDPLATFORM debian:trixie-slim AS release
# The release, as the archives' names have it. It has no default: the image is of the release it says it is.
ARG VERSION
# The image's processor in Docker's words, which the builder gives: a default here would take the place of its value.
ARG TARGETARCH
WORKDIR /release
# Dockerfile.dockerignore lets only the Linux archives and the checksums into the build.
COPY . .
# A missing VERSION is said in words, not as an archive that is not there. amd64 is x64 in the release's names. The
# archive is the one the release's checksums name, unchanged, and its folder is split into the program and its papers.
RUN set -eu; \
    [ -n "${VERSION:-}" ] || { echo "--build-arg VERSION=X.Y.Z names the release whose files are here" >&2; exit 1; }; \
    case "$TARGETARCH" in \
      amd64) arch=x64 ;; \
      arm64) arch=arm64 ;; \
      *) echo "a release has no Linux program for $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    name="arm32on64-$VERSION-linux-$arch"; \
    grep " $name.tar.gz\$" "arm32on64-$VERSION-checksums.txt" >this.sha256; \
    sha256sum -c this.sha256; \
    tar -xzf "$name.tar.gz"; \
    mkdir /out; \
    mv "$name/arm32on64" /out/arm32on64; \
    mv "$name" /out/papers

FROM debian:trixie-slim
ARG VERSION
# The image's own name, which update names with a newer release's version to pull. A fork's workflow gives its own.
ARG IMAGE=ghcr.io/kanggu12/arm32on64

# Debian's adb, which Debian builds from Android's source (Apache-2.0), and the certificates GitHub's are checked with
# when the program looks for a new release. Nothing they only recommend, and no package lists left behind. Not pinned
# to versions: each build takes Debian's current ones, with their security fixes.
# hadolint ignore=DL3008
RUN apt-get update \
    && apt-get install -y --no-install-recommends adb ca-certificates \
    && rm -rf /var/lib/apt/lists/*

# A user who is not root, with a fixed id. Its home, empty, holds the signing key, adb's own key and what the program
# keeps between runs: the folder a volume goes on. It, and /work, where the apps are, may be written by any user id, as
# `docker run --user` and compose's user: give the person's own, so that what lands in a folder of theirs is theirs. A
# new named volume takes the folder's mode with it.
RUN useradd --uid 10001 --user-group --home-dir /home/arm32on64 --no-create-home --shell /usr/sbin/nologin arm32on64 \
    && install -d -m 1777 -o 10001 -g 10001 /home/arm32on64 \
    && install -d -m 1777 /work

# The program where any shell finds it, and the papers of its archive (the license, the notices of everything built
# in, the changelog and the README) where Debian keeps every package's.
COPY --from=release /out/arm32on64 /usr/local/bin/arm32on64
COPY --from=release /out/papers/ /usr/share/doc/arm32on64/

# HOME for any user id, whether or not it has a name here. ARM32ON64_IMAGE tells the program that it is in this image.
# A terminal of 256 colors for the interface, unless docker run is given another.
ENV HOME=/home/arm32on64 \
    ARM32ON64_IMAGE=$IMAGE \
    TERM=xterm-256color

# What registries and `docker inspect` show. The release workflow adds the commit and the time it was built.
LABEL org.opencontainers.image.title="arm32on64" \
      org.opencontainers.image.description="Run 32-bit Android apps on phones that only run 64-bit code: the arm32on64 command, with adb" \
      org.opencontainers.image.source="https://github.com/kanggu12/arm32on64" \
      org.opencontainers.image.documentation="https://github.com/kanggu12/arm32on64/blob/main/docs/container.md" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="$VERSION"

USER 10001:10001
WORKDIR /work
# Any command of the program, and with none its interface, which needs `docker run -it`.
ENTRYPOINT ["arm32on64"]
