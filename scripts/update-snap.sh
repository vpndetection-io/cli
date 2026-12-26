#!/bin/bash

# Packs a release as a snap for each architecture and publishes it to the Snap
# Store's `stable` channel.
#
#   ./scripts/update-snap.sh <version>          # pack and publish
#   ./scripts/update-snap.sh <version> --pack   # pack into build/snap alone
#
# The snap holds the release's own linux archives, so the release must be up
# before this runs. An upload never changes the icon on the store page;
# `snapcraft upload-metadata --force <file>.snap` does.

set -euo pipefail

cd "$(dirname "$0")/.."

VSN="${1:?usage: update-snap.sh <version> [--pack]}"
MODE="${2:-}"
# By digest, because the upload hands it the store's credentials.
IMAGE="ghcr.io/canonical/snapcraft:8_core24@sha256:f51fc5081f844bece0bb69d7b19a9c543f4666685da630dd9f9f7d0fb74e08f5"
DIR="build/snap"

if [ "$MODE" != --pack ] ; then
    : "${SNAPCRAFT_STORE_CREDENTIALS:?an exported Snap Store login is required}"
fi

rm -rf "$DIR"
for arch in amd64 arm64 ; do
    # A tree per architecture: destructive mode builds in place, and the second
    # build would start from what the first one staged.
    mkdir -p "$DIR/$arch"
    sed "s|@VSN@|${VSN}|g" snap/snapcraft.yaml.tmpl > "$DIR/$arch/snapcraft.yaml"
    cp snap/icon.png "$DIR/$arch/icon.png"
    echo "==> Packing ${VSN} for ${arch}..."
    docker run --rm -v "$PWD/$DIR/$arch:/project" -w /project "$IMAGE" \
        pack --destructive-mode --build-for "$arch"
    ls "$DIR/$arch/vpndetection_${VSN}_${arch}.snap"
done

if [ "$MODE" = --pack ] ; then
    exit 0
fi

for arch in amd64 arm64 ; do
    echo "==> Publishing ${VSN} for ${arch}..."
    docker run --rm -e SNAPCRAFT_STORE_CREDENTIALS -e SNAPCRAFT_STORE_AUTH=candid \
        -v "$PWD/$DIR/$arch:/project" -w /project "$IMAGE" \
        upload --release=stable "vpndetection_${VSN}_${arch}.snap"
done
echo "==> The Snap Store has ${VSN} on stable, for amd64 and arm64"
