#!/bin/bash
# Build the optional panel from a pinned source archive in a clean directory.
set -euo pipefail
pin=4c1683cc28d2dd24643b0b9e754d1c6acf817771
root=$PWD
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git init -q "$tmp"
git -C "$tmp" fetch --depth=1 "${MARUSIA_REPO:-https://github.com/tantra35/marusia-d.git}" "$pin"
git -C "$tmp" checkout -q --detach "$pin"
git -C "$tmp" apply "$root/patches/marusia-d-v1.patch"
cp -R panel/internal/. "$tmp/internal/"
cp panel/*.go "$tmp/"
(
    cd "$tmp"
    export GOWORK=off GOTOOLCHAIN=go1.26.0
    go mod download
    go mod verify
    export GOPROXY=off
    go test -race ./...
    go vet ./...
    export GOOS=linux GOARCH=arm64 CGO_ENABLED=0
    go vet ./...
    go build -mod=readonly -buildvcs=false -trimpath -ldflags='-s -w -buildid=' -o panel-arm64 .
    cp "$root"/panel/integration/{airplay.alsa,lva.pa,shairport-sync.conf,stage.sh,panel.sha256} .
    sha256sum -c panel.sha256
)
install -m755 "$tmp/panel-arm64" panel/integration/panel-arm64
