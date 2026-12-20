#!/bin/bash
# Check a directory returned by ubireader_extract_files, without running its binaries.
set -euo pipefail
root=$(realpath "${1:?unpacked rootfs directory}")
test "$(stat -c '%u:%g:%a' "$root")" = 0:0:755
test "$(stat -c '%u:%g:%a' "$root/root/.ssh")" = 0:0:700
python3 scripts/packages.py "$root" check
(cd "$root"; sha256sum -c -) < locks/w1.sha256
if [[ "${2:-}" == --offline ]]; then (cd "$root"; sha256sum -c -) < locks/radio.sha256; fi
test "$(find "$root/lib/modules" -name '*.ko.zst' | wc -l)" -eq 1282
for service in usbgadget sshd iwd bluetooth marusia-d shairport-sync pulseaudio; do
    test -x "$root/etc/init.d/$service"
done
test ! -e "$root/etc/ssh/ssh_host_ed25519_key"
grep -q '^set-default-source micboost_echo_cancel$' "$root/etc/pulse/lva.pa"
grep -q '^load-module module-native-protocol-tcp listen=127.0.0.1 ' "$root/etc/pulse/lva.pa"
test "$(stat -c %u "$root/lib")" = 0
test -z "$(find "$root/lib/modules" ! -uid 0 -print -quit)"
echo 'Readback checks passed'
