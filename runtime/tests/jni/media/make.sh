#!/bin/sh
# Makes the clips of the codecs' test (../codec.c), and prints the checksums of their decoded frames that it checks. Each
# is a second of FFmpeg's test pattern at 176 x 144 and 10 frames a second, and a tone of 440 Hz: clip.mp4 with H.264 and
# AAC, clip.webm with VP9 and Opus. Phones' own decoders take nothing under 96 x 96, and their encoders not much less than
# this. They are this repository's own, under its license. H.264 and VP9 decode to the same bits
# on every decoder, so the checksums hold on any phone. In a container of its own, which writes the clips as a tar:
#
#   docker run --rm -i alpine:3 sh -s < runtime/tests/jni/media/make.sh | tar x -C runtime/tests/jni/media
set -eu
apk add -q ffmpeg python3 >/dev/null 2>&1
mkdir -p /tmp/clips && cd /tmp/clips
# No encoder's or muxer's version in the files, and no settings of the encoder in the H.264 stream (its SEI units).
common="-hide_banner -loglevel error -f lavfi -i testsrc2=size=176x144:rate=10:duration=1 -f lavfi -i sine=frequency=440:sample_rate=16000:duration=1
  -map 0:v -map 1:a -map_metadata -1 -fflags +bitexact -flags:v +bitexact -flags:a +bitexact -ac 1"
# shellcheck disable=SC2086 # the options are words
ffmpeg $common -c:v libx264 -profile:v baseline -pix_fmt yuv420p -g 5 -crf 30 -bsf:v filter_units=remove_types=6 -c:a aac -b:a 20k \
  -movflags +faststart clip.mp4
# shellcheck disable=SC2086
ffmpeg $common -c:v libvpx-vp9 -b:v 40k -g 5 -deadline good -cpu-used 4 -pix_fmt yuv420p -c:a libopus -b:a 12k clip.webm
# The CRC-32 of each decoded frame, its planes Y, U and V one after the other.
for f in clip.mp4 clip.webm; do
  ffmpeg -hide_banner -loglevel error -i $f -map 0:v -f rawvideo -pix_fmt yuv420p $f.yuv
done
python3 - <<'PY' >&2
import zlib
for name in ("clip.mp4", "clip.webm"):
    frames = open(name + ".yuv", "rb").read()
    size = 176 * 144 * 3 // 2
    print(name, " ".join("0x%08x" % zlib.crc32(frames[i:i + size]) for i in range(0, len(frames), size)))
PY
tar c clip.mp4 clip.webm
