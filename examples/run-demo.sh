#!/bin/bash
# Builds the demo's programs for QNX, copies them into a new directory on
# the guest and runs examples/demo.sh there, or with --policy
# examples/policy-demo.sh (on an image built with
# vm/make-image.sh --secpol=secure). The demo signals only the processes it
# starts; if this script is interrupted, it stops them and removes the
# directory. Exits with the demo's status: 0 passed, 1 failed, 2 incomplete
# (including a run it could not clean up); 129, 130 or 143 if interrupted.
#   examples/run-demo.sh [--policy]
set -euo pipefail
demo=demo.sh
label=DEMO
case "${1:-}" in
"") ;;
--policy) label="POLICY DEMO"; demo=policy-demo.sh ;;
*) echo "usage: $0 [--policy]"; exit 2 ;;
esac
[ $# -le 1 ] || { echo "usage: $0 [--policy]"; exit 2; }
root="$(cd "$(dirname "$0")/.." && pwd)"
ssh="${PERVIUS_SSH:-$root/vm/ssh.sh}"
out="$root/.tmp/demo"
# One run at a time: they share the host build directory.
mkdir -p "$root/.tmp"
lock="$out.lock"
mkdir "$lock" 2>/dev/null || { echo "another run-demo.sh is using $out (if none is running, remove $lock)"; exit 2; }
trap 'rmdir "$lock"' EXIT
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

# Named here, not by the guest, and marked as this run's once made: the
# cleanup removes only a directory that carries this run's mark.
run=/tmp/pervius-demo.$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')
mark=$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')
[[ "$mark" =~ ^[a-f0-9]{16}$ && "$run" =~ ^/tmp/pervius-demo\.[a-f0-9]{12}$ ]] || exit 2
made=
status=2
# A directory without this run's mark may belong to someone else: it is left
# intact and reported. No directory at all needs no cleanup.
# Bounded: a hung connection must not keep this script waiting.
cleanup() {
	"$ssh" "if [ \"\$(cat $run/.mark 2>/dev/null)\" = $mark ]; then { [ ! -x $run/$demo ] || $run/$demo stop; } && rm -rf $run; elif [ -e $run ]; then exit 2; fi" &
	c=$!
	for _ in $(seq 600); do
		kill -0 $c 2>/dev/null || break
		sleep 0.1
	done
	kill -9 $c 2>/dev/null || true
	wait $c
}
finish() {
	trap '' INT TERM HUP
	pkill -P $$ 2>/dev/null || true
	if [ -n "$made" ] && ! cleanup; then
		echo "could not stop the run and remove $run on the guest"
		[ $status -gt 2 ] || status=2
	fi
	rmdir "$lock"
	exit $status
}
trap finish EXIT
trap 'status=130; exit' INT
trap 'status=143; exit' TERM
trap 'status=129; exit' HUP
made=1
"$ssh" "mkdir $run && echo $mark > $run/.mark" || { echo "cannot make $run on the guest"; exit; }
for f in "$out"/*; do
	"$ssh" --put "$f" "$run/$(basename "$f")" || { echo "cannot copy $f to the guest"; exit; }
done
# A copy cut short can still report success: compare the sizes, listed in
# one collation on both sides.
want=$(cd "$out" && for f in *; do echo "$f $(wc -c < "$f" | tr -d ' ')"; done | LC_ALL=C sort)
got=$("$ssh" "cd $run && for f in *; do echo \"\$f \$(wc -c < \$f | tr -d ' ')\"; done" | LC_ALL=C sort) ||
	{ echo "cannot list $run on the guest"; exit; }
[ "$want" = "$got" ] || { echo "the copy to the guest is incomplete"; exit; }
# In the background, so that a signal here is handled at once. ssh's own
# status is kept apart from tee's.
rm -f "$out/ssh.status"
{ rc=0; "$ssh" "chmod +x $run/* && $run/$demo" || rc=$?; echo $rc > "$out/ssh.status"; } | tee "$out/run.log" &
tee=0
wait $! || tee=$?
ran=$(cat "$out/ssh.status" 2>/dev/null || echo none)
# Only the demo's own last line says how it ended: ssh can also exit 0 or 1
# when it is cut off, and exits 255 when it loses the guest.
last=$(tail -1 "$out/run.log") || exit 2
if [ "$tee:$ran:$last" = "0:0:$label PASSED" ]; then
    status=0
elif [ "$tee:$ran" = 0:1 ] && [[ "$last" =~ ^"$label FAILED: "[1-9][0-9]*$ ]]; then
    status=1
else
    status=2
fi
exit
