#!/bin/bash
# Builds the demo's programs for QNX, copies them into a new directory on
# the guest and runs examples/demo.sh there, or with --policy
# examples/policy-demo.sh (on an image built with
# vm/make-image.sh --secpol=secure). The demo signals only the processes it
# starts; if this script is interrupted, it stops them and removes the
# directory. Exits with the demo's status: 0 passed, 1 failed, 2 incomplete;
# 130 or 143 if interrupted.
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

# Named here, not by the guest, so the traps know it before it exists.
run=/tmp/pervius-demo.$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
trap 'pkill -P $$ 2>/dev/null || true
	"$ssh" "if [ -x $run/$demo ]; then $run/$demo stop; fi; rm -rf $run" || echo "could not clean up $run on the guest"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
"$ssh" "mkdir $run" || { echo "cannot make $run on the guest"; exit 2; }
for f in "$out"/*; do
	"$ssh" --put "$f" "$run/$(basename "$f")" || { echo "cannot copy $f to the guest"; exit 2; }
done
# A copy cut short can still report success: compare the sizes.
want=$(cd "$out" && for f in *; do echo "$f $(wc -c < "$f" | tr -d ' ')"; done)
got=$("$ssh" "cd $run && for f in *; do echo \"\$f \$(wc -c < \$f | tr -d ' ')\"; done") || { echo "cannot list $run on the guest"; exit 2; }
[ "$want" = "$got" ] || { echo "the copy to the guest is incomplete"; exit 2; }
# In the background, so that a signal here is handled at once.
"$ssh" "chmod +x $run/* && $run/$demo" | tee "$out/run.log" &
status=0
wait $! || status=$?
# Only the demo's own last line says how it ended: ssh can also exit 0 or 1
# when it is cut off, and exits 255 when it loses the guest.
case "$status:$(grep -E '(DEMO) (PASSED|FAILED)' "$out/run.log" | tail -1)" in
0:*PASSED) ;;
1:*FAILED*) ;;
*) status=2 ;;
esac
exit $status
