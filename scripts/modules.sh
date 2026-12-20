#!/bin/bash
# Compile modules only for deployment. Never export the intermediate Image.
set -euo pipefail
cd /src
sha256sum -c locks/base.sha256
test -d /scratch
test ! -e /scratch/modules
cd /scratch
tar xf /src/inputs/kernel.tar
patch -p1 < /src/patches/vk-mini-7448.patch
cp /src/config/kernel.config .config
export ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu- LOCALVERSION=
export KBUILD_BUILD_USER=builder KBUILD_BUILD_HOST=capsula
unset MODPOST
make olddefconfig
test "$(make -s kernelrelease)" = 6.18.56-vk-mini-a113x
# EXTRA_FIRMWARE is for built-in amplifier blobs, unavailable as source.
# Keep the real shipped Image. Only the intermediate link omits these blobs.
make -j"${JOBS:-4}" CONFIG_EXTRA_FIRMWARE= Image modules
test -s Module.symvers
python3 /src/scripts/abi.py /src/firmware/Image --build .
make CONFIG_EXTRA_FIRMWARE= modules_install INSTALL_MOD_PATH=/scratch/modules INSTALL_MOD_STRIP=1
rm -f modules/lib/modules/*/{build,source}
test "$(find modules -name '*.ko.zst' | wc -l)" -eq 1282
