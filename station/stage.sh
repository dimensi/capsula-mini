#!/bin/bash
# Profile used only by the station builder, in a disposable image.
set -euo pipefail
T=$1
[[ $T == /tmp/?* && ! -L $T ]]
s=/board/station
test "$(wc -c < "$s/noise")" -eq 32
chroot "$T" /bin/busybox addgroup -S astra
chroot "$T" /bin/busybox adduser -S -H -D -s /sbin/nologin -G astra astra
chroot "$T" /bin/busybox addgroup astra pulse-access
install -m755 "$s/astra-mini" "$T/usr/local/bin/"
install -m755 /src/voice/openrc/astra-mini "$T/etc/init.d/"
ln -s /etc/init.d/astra-mini "$T/etc/runlevels/default/astra-mini"
install -m640 "$s/noise" "$T/etc/astra-mini.psk"
install -m640 "$s/profile" "$T/etc/astra-mini.conf"
chroot "$T" /bin/busybox chgrp astra /etc/astra-mini.psk /etc/astra-mini.conf
install -m644 "$s/hostname" "$T/etc/hostname"
install -m600 "$s/marker" "$T/etc/station-id"
python3 - "$T" <<'PY'
from pathlib import Path
import sys
import secrets
etc = Path(sys.argv[1]) / "etc"
room = (etc / "astra-mini.conf").read_text().splitlines()[1]
# The factory overlay gives every USB gadget the same MAC addresses.
with (etc / "conf.d/usbgadget").open("a") as gadget:
    for key in ("dev_mac", "host_mac"):
        gadget.write(f"\n{key}=02:{secrets.token_bytes(5).hex(':')}\n")
for name, old in [('shairport-sync.conf', '"Capsula Mini"'), ('upmpdcli.conf', 'Capsula'),
                  ('bluetooth/main.conf', 'VK Capsula (Alpine)')]:
    f = etc / name
    text = f.read_text()
    if old not in text:
        raise ValueError(name)
    f.write_text(text.replace(old, f'"{room}"' if old.startswith('"') else room))
PY
chroot "$T" /bin/sh -ec 'test -x /usr/bin/pacat; test -x /usr/bin/pactl; test -x /sbin/ss; ldd /usr/local/bin/astra-mini' >/dev/null
grep -q '^set-source-mute micboost_echo_cancel 1' "$T/etc/pulse/lva.pa"
grep -q '^set-source-mute alsa_input.micboost 1' "$T/etc/pulse/lva.pa"

# No shared NQPTP clock in the offline builder. Use a negative control
# to prove this exact parser reached the volume setting before that check.
dir=/usr/local/lib/capsula-airplay
parse_config() {
    timeout 15 chroot "$T" /bin/sh -c 'LD_LIBRARY_PATH="$1" "$1/shairport-sync" -X -c "$2"' sh "$dir" "$1" >/tmp/ap2-check 2>&1 || true
    grep -F "$2" /tmp/ap2-check >/dev/null || { tail -8 /tmp/ap2-check; exit 1; }
}
sed 's/volume_range_db = 60;/volume_range_db = 1;/' "$T/etc/shairport-sync.conf" >"$T/tmp/invalid.conf"
parse_config /tmp/invalid.conf 'Invalid volume range'
rm "$T/tmp/invalid.conf"
parse_config /etc/shairport-sync.conf 'NQPTP service can not be found'
echo 'Shairport accepted the 60 dB profile and rejected the invalid control'
