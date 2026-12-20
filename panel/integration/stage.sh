#!/bin/sh
# Only runs in the disposable build root of dimensi/capsula-mini.
set -eu
cd "$(dirname "$0")"
T=${1:?temporary packaging directory required}
case "$T" in /tmp/?*|*/tmp.*) ;; *) echo 'Expected a temporary directory' >&2; exit 1;; esac
test "$T" != / && test -d "$T/etc/init.d" && test ! -L "$T"
sha256sum -c panel.sha256
grep -q '^command_args="-lva 127.0.0.1:6055 ' "$T/etc/init.d/marusia-d"
grep -q '^command="/usr/bin/shairport-sync"$' "$T/etc/init.d/shairport-sync"
! grep -q 'pcm.capsula_airplay' "$T/etc/asound.conf" || exit 1
! grep -q '^start_pre(' "$T/etc/init.d/shairport-sync" || exit 1
install -m755 panel-arm64 "$T/usr/local/bin/marusia-d"
install -m644 lva.pa "$T/etc/pulse/lva.pa"
install -m644 shairport-sync.conf "$T/etc/shairport-sync.conf"
cat airplay.alsa >> "$T/etc/asound.conf"
sed -i.bak 's/^command_args="-lva /command_args="-panel-v1 -lva /' "$T/etc/init.d/marusia-d"
sed -i.bak '/^depend() {/a\
    after dbus pulseaudio marusia-d' "$T/etc/init.d/shairport-sync"
rm "$T/etc/init.d/marusia-d.bak" "$T/etc/init.d/shairport-sync.bak"
cat >> "$T/etc/init.d/shairport-sync" <<'RC'

start_pre() {
    checkpath --directory --mode 0700 --owner root:root /run/marusia-airplay || return 1
    checkpath --pipe --mode 0600 --owner root:root /run/marusia-airplay/metadata
}
RC
printf '%s\n' 'export PULSE_SERVER="tcp:127.0.0.1:4713"' 'export PULSE_SINK="airplay"' > "$T/etc/conf.d/shairport-sync"
if [ ! -f "$T/etc/conf.d/marusia-d" ]; then
    printf '%s\n' 'export TZ="Europe/Moscow"' > "$T/etc/conf.d/marusia-d"
fi
# Ensure the startup profile cannot install a build lacking the FIFO backend.
grep -aq 'metadata/pipe.c' "$T/usr/bin/shairport-sync"
grep -q 'command_args="-panel-v1 -lva 127.0.0.1:6055 ' "$T/etc/init.d/marusia-d"
sh -n "$T/etc/init.d/shairport-sync"
sh -n "$T/etc/init.d/marusia-d"
