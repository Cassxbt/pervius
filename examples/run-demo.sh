#!/bin/bash
# Builds the demo's programs for QNX, copies them into a new directory on
# the guest and runs examples/demo.sh there, or with --policy
# examples/policy-demo.sh (on an image built with
# vm/make-image.sh --secpol=secure). The demo signals only the processes it
# starts; if this script is interrupted, it stops them and removes the
# directory. Exits with the demo's status: 0 passed, 1 failed, 2 incomplete.
#   examples/run-demo.sh [--policy]
set -euo pipefail
demo=demo.sh
case "${1:-}" in
"") ;;
--policy) demo=policy-demo.sh ;;
*) echo "usage: $0 [--policy]"; exit 2 ;;
esac
[ $# -le 1 ] || { echo "usage: $0 [--policy]"; exit 2; }
root="$(cd "$(dirname "$0")/.." && pwd)"
ssh="${PERVIUS_SSH:-$root/vm/ssh.sh}"
out="$root/.tmp/demo"
rm -rf "$out"
mkdir -p "$out"
cd "$root/examples"
for p in bridge gosensor watch; do
	../scripts/pervius build -ldflags="-s -w" -o "$out/$p" ./$p
done
../scripts/pervius build -ldflags="-s -w" -o "$out/mochi" github.com/mochi-mqtt/server/v2/cmd
for p in sensor sensorctl; do
	../scripts/qnx-cc -Wall -Wextra -O2 -o "$out/$p" sensor/$p.c
done
cp demo.sh policy-demo.sh demolib.sh "$out/"

run=$("$ssh" 'mktemp -d /tmp/pervius-demo.XXXXXX') || { echo "cannot reach the guest"; exit 2; }
[[ "$run" =~ ^/tmp/pervius-demo\.[A-Za-z0-9]{6}$ ]] || { echo "the guest gave no run directory"; exit 2; }
trap '"$ssh" "$run/$demo stop; rm -rf $run" || echo "could not clean up $run on the guest"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
for f in "$out"/*; do
	"$ssh" --put "$f" "$run/$(basename "$f")" || { echo "cannot copy $f to the guest"; exit 2; }
done
status=0
"$ssh" "chmod +x $run/* && $run/$demo" || status=$?
# ssh exits 255 when it loses the guest: the run did not complete.
[ $status -ne 255 ] || status=2
exit $status
