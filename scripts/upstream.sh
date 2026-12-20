#!/bin/bash
set -euo pipefail
pin=0d2c0ca6881bf6562edd05b48e2dea5c9909cefe
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
for item in build template firmware; do
    [[ ! -e "$item" ]] || { echo "Use clean checkout ($item exists)" >&2; exit 1; }
done
git init -q "$dir"
git -C "$dir" fetch --depth=1 "${ROOTFS_REPO:-https://github.com/tantra35/mailru-marusia-rootfs.git}" "$pin"
git -C "$dir" archive "$pin" template/etc template/usr template/lib/firmware firmware build/sbin/apk.static build/custom-repo | tar xf -
sha256sum -c locks/base.sha256
