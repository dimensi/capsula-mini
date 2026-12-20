#!/bin/sh
# In a temporary rootfs only, after the panel and PulseAudio profile.
set -eu
T=${1:?temporary build root required}
case "$T" in /tmp/?*) ;; *) echo 'Expected temporary rootfs' >&2; exit 1;; esac
test ! -L "$T" && test -d "$T/etc/init.d"
grep -q '^export PULSE_SINK="airplay"$' "$T/etc/conf.d/shairport-sync"
cd "$(dirname "$0")"
(cd out && sha256sum -c ../expected.sha256)
for user in shairport-sync nqptp; do
    grep -q "^$user:" "$T/etc/group" || chroot "$T" /bin/busybox addgroup -S "$user"
    grep -q "^$user:" "$T/etc/passwd" || chroot "$T" /bin/busybox adduser -S -H -D -h /var/empty -s /sbin/nologin -G "$user" "$user"
done
dir=/usr/local/lib/capsula-airplay
install -d -m755 "$T$dir"
install -m755 out/nqptp out/shairport-sync "$T$dir/"
while read -r digest name; do
    case "$name" in lib*.so.*) install -m644 "out/$name" "$T$dir/" ;; esac
done < expected.sha256
install -m755 nqptp.init "$T/etc/init.d/nqptp"
install -m755 shairport.init "$T/etc/init.d/shairport-sync"
install -m644 shairport-sync.conf "$T/etc/"
ln -sfn /etc/init.d/nqptp "$T/etc/runlevels/default/nqptp"
chroot "$T" "$dir/nqptp" -V 2>&1 | grep -F 'smi11'
chroot "$T" /bin/sh -c 'LD_LIBRARY_PATH="$1" "$1/shairport-sync" -V' sh "$dir" 2>&1 | grep -F '5.8.2-AirPlay2-smi11'
