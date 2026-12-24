# Build environment for the arm32on64 runtime: CMake, Ninja, Boost headers, a host C++ compiler for the Linux runner,
# the tools that unpack the guest system libraries, a JDK for the JNI test's Java side, and the Vulkan loader with Mesa's
# drivers, whose software one (lavapipe) the Vulkan test of the Linux runner draws with. The Android NDK is mounted at
# /ndk, the SDK (when there is one) at /sdk.
FROM ubuntu:22.04 AS dev
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      cmake ninja-build python3 git file make g++ libboost-dev ca-certificates curl unzip e2fsprogs \
      openjdk-17-jdk-headless libvulkan1 mesa-vulkan-drivers && \
    rm -rf /var/lib/apt/lists/* && \
    mkdir -p /opt/boost/include && ln -s /usr/include/boost /opt/boost/include/boost
WORKDIR /r

# The same with a compiler for arm64 Linux, which only the runner of that system needs (build.sh linux-arm64): an image of
# its own, so that nobody else fetches it.
FROM dev AS arm64
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends g++-aarch64-linux-gnu && \
    rm -rf /var/lib/apt/lists/*
