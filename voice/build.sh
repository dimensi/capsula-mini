#!/bin/sh
set -eu
cd "$(dirname "$0")"
umask 077
python3 configure.py "${ASTRA_MODE:-device}"
python3 wire.py
./local.sh sh -ec '
  test "$(uname -m)" = aarch64
  cmake -G Ninja -S . -B .build/production -DASTRA_DEVICE=ON -DCMAKE_BUILD_TYPE=MinSizeRel
  cmake --build .build/production -j 4
  strip -o dist/astra-mini .build/production/astra-mini
  chmod 700 dist/astra-mini
  readelf -l dist/astra-mini | grep /lib/ld-musl-aarch64.so.1
  ldd dist/astra-mini
  sha256sum dist/astra-mini > dist/SHA256SUMS
'
