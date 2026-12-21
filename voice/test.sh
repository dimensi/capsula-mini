#!/bin/sh
set -eu
cd "$(dirname "$0")"
umask 077
python3 configure.py test
python3 wire.py
IMAGE=astra-mini-api-test:3.24 ./local.sh sh -ec '
  cmake -G Ninja -S . -B .build/out -DASTRA_DEVICE=OFF -DCMAKE_BUILD_TYPE=MinSizeRel
  cmake --build .build/out -j 4
  timeout 25 python3 -u tests/pulse.py
  timeout 25 python3 -u tests/lab.py
  timeout 25 python3 -u tests/media.py
'
