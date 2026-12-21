#!/bin/bash
# Called in a disposable, network-isolated container with /src read-only.
set -euo pipefail
export LC_ALL=C
cd /src
K=6.18.56-vk-mini-a113x
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
test -d /out
if [[ "${VERIFY_ONLY:-0}" == 1 ]] && [[ -e /board/authorized_keys || -e /board/bad-pebs.txt ]] ; then
    echo 'Test builds require an empty board directory' >&2
    exit 1
fi
test ! -e /out/rootfs.ubi
sha256sum -c locks/base.sha256
python3 scripts/packages.py "$T"
# mktemp creates mode 0700. Non-root services must be able to traverse /.
chown 0:0 "$T"
chmod 0755 "$T"
chroot "$T" /bin/busybox echo 'aarch64 execution works'
install -m644 locks/world "$T/etc/apk/world"
printf 'https://dl-cdn.alpinelinux.org/alpine/v3.24/%s\n' main community > "$T/etc/apk/repositories"

# Merge the hardware profile, preserving APK-created accounts and system dirs.
rm -rf "$T/etc/runlevels"
tar -C template --exclude=etc/passwd --exclude=etc/group --exclude=etc/shadow \
  --exclude=etc/machine-id --exclude='etc/ssh/ssh_host_*' --exclude=lib/modules \
  --exclude=etc/local.d/rc.local.start --owner=0 --group=0 --mode=go-w -cf - etc usr lib |
  tar -C "$T" --no-overwrite-dir -xf -
: > "$T/etc/machine-id"
echo capsula > "$T/etc/hostname"
grep -qx ttyAML0 "$T/etc/securetty" || echo ttyAML0 >> "$T/etc/securetty"
test -c "$T/dev/kmsg" || mknod -m600 "$T/dev/kmsg" c 1 11
find "$T/etc/init.d" "$T/usr/local/bin" "$T/usr/local/sbin" -type f -exec chmod 755 {} +
for svc in avahi-daemon shairport-sync; do
    ln -sfn "/etc/init.d/$svc" "$T/etc/runlevels/default/$svc"
done
for svc in klogd sendspin-cli; do
    grep -q "^$svc:" "$T/etc/group" || chroot "$T" /bin/busybox addgroup -S "$svc"
    home=/dev/null
    if [[ "$svc" == sendspin-cli ]]; then home=/var/lib/sendspin-cli; fi
    grep -q "^$svc:" "$T/etc/passwd" || chroot "$T" /bin/busybox adduser -S -H -D -h "$home" -s /sbin/nologin -G "$svc" "$svc"
done
sed -i -E 's/^(pulse-access:[^:]*:[^:]*:).*/\1root,mpd/' "$T/etc/group"
install -d -m711 "$T/var/empty"
install -d -m700 "$T/root" "$T/root/.ssh"
# The station management identity contributes only its public key.
if [[ -e /board/authorized_keys ]]; then
    test ! -L /board/authorized_keys
    grep -qE 'BEGIN .*PRIVATE|PRIVATE KEY' /board/authorized_keys && exit 1
    ssh-keygen -lf /board/authorized_keys >/dev/null
    install -m600 /board/authorized_keys "$T/root/.ssh/"
else
    test "${VERIFY_ONLY:-0}" = 1 || { echo 'Missing public SSH key' >&2; exit 1; }
fi
install -d -m700 "$T/var/lib/iwd"
for f in /board/*.psk; do
    [[ -f "$f" ]] || continue
    test "${VERIFY_ONLY:-0}" != 1
    test ! -L "$f"
    install -m600 "$f" "$T/var/lib/iwd/"
done
# A password field of '*' permits key authentication on Alpine without a password.
sed -i 's/^root:[^:]*:/root:*:/' "$T/etc/shadow"
chmod 640 "$T/etc/shadow"
sed -i -E '/^(PermitRootLogin|PasswordAuthentication|KbdInteractiveAuthentication)[[:space:]]/d' "$T/etc/ssh/sshd_config"
sed -i '1iPermitRootLogin prohibit-password\nPasswordAuthentication no\nKbdInteractiveAuthentication no' "$T/etc/ssh/sshd_config"

install -m644 config/{upmpdcli,shairport-sync}.conf "$T/etc/"
echo 'export PULSE_SERVER="tcp:127.0.0.1:4713"' > "$T/etc/conf.d/shairport-sync"
install -m600 config/asound.state "$T/var/lib/alsa/"
install -m644 template/etc/asound.conf.webrtc "$T/etc/asound.conf"
sed 's/^load-module module-native-protocol-tcp .*/load-module module-native-protocol-tcp listen=127.0.0.1 auth-ip-acl=127.0.0.1/' \
    template/etc/pulse/lva.pa.webrtc > "$T/etc/pulse/lva.pa"
# Keep peripheral control local until a trusted voice bridge is explicitly set up.
sed -i 's/^command_args="/command_args="-lva 127.0.0.1:6055 /' "$T/etc/init.d/marusia-d"

# Never copy the previous /lib/modules tree from the upstream overlay.
if [[ "${SOURCE_MODULES:-0}" == 1 ]]; then
    cp -a "/scratch/modules/lib/modules" "$T/lib/"
    radio=w1
else
    cp -a inputs/modules "$T/lib/"
    cp -a inputs/radio/lib/modules/. "$T/lib/modules/"
    radio=radio
fi
install -m644 inputs/w1_bt_fw_uart.bin "$T/lib/firmware/aml/"
(cd "$T" && sha256sum -c "/src/locks/$radio.sha256")
chown 0:0 "$T/lib"
chmod 755 "$T/lib"
chown -hR 0:0 "$T/lib/modules"
find "$T/lib/modules" "$T/lib/firmware/aml" "$T/etc/runlevels" -type d -exec chmod 755 {} +
find "$T/lib/modules" -type f -exec chmod 644 {} +
depmod -b "$T" -a "$K"
case "${PANEL:-stock}" in
    stock) ;;
    v1|ap2)
        sh /src/panel/integration/stage.sh "$T"
        if [[ "$PANEL" == ap2 ]]; then sh /src/ap2/stage.sh "$T"; fi
        ;;
    *) echo 'Unknown panel profile' >&2; exit 1 ;;
esac
if [[ -d /board/station ]]; then
    [[ "$PANEL" == ap2 && ! -e /board/bad-pebs.txt ]]
    bash /src/station/stage.sh "$T"
fi
python3 scripts/verify.py "$T"
# Exercise sshd syntax on disposable host keys only, never include them.
chroot "$T" /usr/bin/ssh-keygen -A >/dev/null
chroot "$T" /usr/sbin/sshd -t
effective=$(chroot "$T" /usr/sbin/sshd -T)
grep -Eq '^permitrootlogin (prohibit-password|without-password)$' <<< "$effective"
grep -qx 'passwordauthentication no' <<< "$effective"
rm -f "$T"/etc/ssh/ssh_host_*
if [[ "${VERIFY_ONLY:-0}" != 1 ]]; then test -s "$T/root/.ssh/authorized_keys"; fi
# A freshly generated per-device key pins the first Wi-Fi connection.
if [[ -d /board/station ]]; then
    install -m600 /board/station/ssh_host_ed25519_key "$T/etc/ssh/"
    chroot "$T" /usr/sbin/sshd -t
fi
mkdir -p /out
mkfs.ubifs -r "$T" -m 2048 -e 126976 -c 1600 -x zstd -o /tmp/rootfs.ubifs
cat >/tmp/ubinize.ini <<INI
[rootfs]
mode=ubi
image=/tmp/rootfs.ubifs
vol_id=0
vol_type=dynamic
vol_name=rootfs
vol_flags=autoresize
vol_alignment=1
INI
ubinize -o /tmp/rootfs.ubi -m 2048 -p 131072 /tmp/ubinize.ini
python3 scripts/ubi.py /tmp/rootfs.ubi /board/bad-pebs.txt
install -m600 firmware/{Image,vk-mini-a113x.dtb} /tmp/rootfs.ubi /out/
(cd /out && sha256sum Image vk-mini-a113x.dtb rootfs.ubi > SHA256SUMS && sha256sum -c SHA256SUMS)
if [[ "${VERIFY_ONLY:-0}" == 1 ]]; then echo 'Validation only, do not flash' > /out/TEST-ONLY; fi
