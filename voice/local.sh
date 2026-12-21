#!/bin/sh
set -eu
cd "$(dirname "$0")"
exec docker --context desktop-linux run --rm -i --network none --cap-drop ALL --security-opt no-new-privileges --platform linux/arm64 -v "$PWD:/src" -w /src "${IMAGE:-astra-mini-voice:3.24}" "$@"
