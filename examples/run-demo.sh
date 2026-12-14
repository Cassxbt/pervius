#!/bin/bash
# Builds the demo's programs for QNX, copies them to the guest and runs
# examples/demo.sh there, or with --policy examples/policy-demo.sh (on an
# image built with vm/make-image.sh --secpol=secure).
#   examples/run-demo.sh [--policy]
set -euo pipefail
demo=demo.sh
case "${1:-}" in
"") ;;
--policy) demo=policy-demo.sh ;;
*) echo "usage: $0 [--policy]"; exit 2 ;;
esac
root="$(cd "$(dirname "$0")/.." && pwd)"
ssh="${PERVIUS_SSH:-$root/vm/ssh.sh}"
out="$root/.tmp/demo"
mkdir -p "$out"
cd "$root/examples"
for p in bridge gosensor watch; do
	../scripts/pervius build -ldflags="-s -w" -o "$out/$p" ./$p
done
../scripts/pervius build -ldflags="-s -w" -o "$out/mochi" github.com/mochi-mqtt/server/v2/cmd
for p in sensor sensorctl; do
	../scripts/qnx-cc -Wall -Wextra -O2 -o "$out/$p" sensor/$p.c
done
cp demo.sh policy-demo.sh "$out/"
"$ssh" 'mkdir -p /tmp/pervius-demo'
for f in "$out"/*; do
	"$ssh" --put "$f" "/tmp/pervius-demo/$(basename "$f")"
done
"$ssh" "chmod +x /tmp/pervius-demo/* && /tmp/pervius-demo/$demo"
