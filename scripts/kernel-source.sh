#!/bin/bash
set -euo pipefail
pin=75b2a27a2bd6853eceffbd47fcac05cc063525ae
mkdir -p inputs
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
git init -q "$dir"
git -C "$dir" fetch --depth=1 "${KERNEL_REPO:-https://github.com/tantra35/vk-capsula-mini-a113x-linux.git}" "$pin"
git -C "$dir" archive "$pin" >inputs/kernel.tar.tmp
test "$(git get-tar-commit-id <inputs/kernel.tar.tmp)" = "$pin"
mv inputs/kernel.tar.tmp inputs/kernel.tar
