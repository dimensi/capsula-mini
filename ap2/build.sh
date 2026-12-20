#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
archive() {
    local name=$1 url=$2 pin=$3
    git init -q "$tmp/$name"
    git -C "$tmp/$name" fetch --depth=1 "$url" "$pin"
    git -C "$tmp/$name" archive --prefix="$name/" "$pin" > "$tmp/$name.tar"
}
archive src "${SHAIRPORT_REPO:-https://github.com/mikebrady/shairport-sync.git}" 28b969a4137090d59c7fc8c18c2e1665d6ef7822
archive nq "${NQPTP_REPO:-https://github.com/mikebrady/nqptp.git}" ab8fb67483411640fd7f1e193889482f2421c37c
cp compile.sh classic-volume.patch "$tmp/"
docker build --platform linux/arm64 -t capsula-local:ap2 - < Dockerfile
mkdir "$tmp/out"
docker run --platform linux/arm64 --rm --network none --user "$(id -u):$(id -g)" \
    -v "$tmp:/src:ro" -v "$tmp/out:/out" capsula-local:ap2 sh /src/compile.sh
cp expected.sha256 "$tmp/out/"
(cd "$tmp/out" && sha256sum -c expected.sha256)
mkdir -p out
cp "$tmp"/out/{shairport-sync,nqptp,lib*.so.*} out/
