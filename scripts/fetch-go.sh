#!/bin/bash
# Clones the pinned upstream Go release into ./go and applies the Pervius
# patches, then builds the toolchain. Upstream: https://go.googlesource.com/go
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tag=go1.26.4
base=a9ce111d580581fb925ae88f125c69b7d93504ea

if [ ! -d "$root/go/.git" ]; then
	git clone --depth 1 --branch "$tag" https://go.googlesource.com/go "$root/go"
fi
cd "$root/go"
if [ "$(git rev-parse HEAD)" != "$base" ]; then
	echo "fetch-go: $root/go is not at $tag ($base)" >&2
	exit 1
fi
git -c user.name=pervius -c user.email=pervius@localhost am --keep-cr "$root"/patches/*.patch
cd src
GOROOT_BOOTSTRAP="${GOROOT_BOOTSTRAP:-$(go env GOROOT)}" ./make.bash
