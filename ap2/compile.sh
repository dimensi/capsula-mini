#!/bin/sh
set -eu
export CFLAGS="-Os -ffunction-sections -fdata-sections" LDFLAGS="-Wl,--gc-sections -Wl,--as-needed" LC_ALL=C
tar xf /src/nq.tar
cd nq
autoreconf -fi
./configure --prefix=/usr
make -j2
install -m755 -s nqptp /out/nqptp
cd ..
tar xf /src/src.tar
cd src
patch -p1 < /src/classic-volume.patch
autoreconf -fi
./configure --prefix=/usr --sysconfdir=/etc --with-alsa --with-soxr --with-avahi --with-ssl=openssl --with-airplay-2 --with-dbus-interface --with-mpris-interface --with-metadata-pipe
make -j2
install -m755 -s shairport-sync /out/shairport-sync
cd /out
for lib in libswresample.so.6 libgcrypt.so.20 libgpg-error.so.0 libplist-2.0.so.4 libsodium.so.26; do
  install -m755 "/usr/lib/$lib" "$lib"
done
./nqptp -V
./shairport-sync -V
