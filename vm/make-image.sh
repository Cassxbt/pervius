#!/bin/bash
# Builds the QNX 8.0 aarch64 QEMU image in vm/aarch64 with QNX's mkqnximage,
# from your own SDP, in the qnx-build container (env/setup-container.sh).
# Writes vm/known_hosts for the image's ssh host keys. The accounts are
# mkqnximage's defaults: a local test VM only.
#   vm/make-image.sh [--secpol=open|secure] && vm/run-aarch64.sh &
#   vm/ssh.sh --wait
# With --secpol=secure the image enforces vm/secpol/policy.txt; with open it
# denies nothing and records the rules it would need (vm/secpol/base.txt).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
policy=()
case "$#:${1:-}" in
0:) ;;
1:--secpol=open) policy=(--secpol=open "--policy=$here/secpol/base.txt") ;;
1:--secpol=secure) policy=(--secpol=secure "--policy=$here/secpol/policy.txt") ;;
*) echo "usage: $0 [--secpol=open|secure]"; exit 2 ;;
esac
img="$here/aarch64"
for tool in docker qemu-system-aarch64 sshpass; do
	command -v "$tool" >/dev/null || { echo "needs $tool"; exit 1; }
done
[ "$(docker inspect -f '{{.State.Running}}' qnx-build 2>/dev/null)" = true ] || { echo "the qnx-build container is not running: start it (docker start qnx-build) or run env/setup-container.sh"; exit 1; }
docker exec qnx-build bash -c 'test -f ~/qnx800/qnxsdp-env.sh' || { echo "no SDP in the qnx-build container: run env/install-sdp.sh in it"; exit 1; }
[ ! -e "$img" ] || { echo "$img exists: remove it to build a new image"; exit 1; }

mkdir "$img"
# docker exec returns on Ctrl-C while the command goes on in the container,
# so mkqnximage runs in a process group of its own, recorded here, and is
# stopped before the image is removed. The image is removed unless it is
# built and its host keys are written. Signals are ignored meanwhile, so a
# second Ctrl-C cannot leave half of it.
group="/tmp/pervius-make-image.$$"
stop_build() {
	docker exec qnx-build bash -c 'f=$1; [ -s "$f" ] || exit 0; g=$(cat "$f")
		kill -TERM -- -"$g" 2>/dev/null
		for i in $(seq 100); do kill -0 -- -"$g" 2>/dev/null || { rm -f "$f"; exit 0; }; sleep 0.1; done
		kill -KILL -- -"$g" 2>/dev/null; sleep 1; rm -f "$f"' _ "$group" ||
		echo "could not stop mkqnximage in the qnx-build container"
}
trap 'trap "" INT TERM HUP; stop_build; rm -rf "$img"' EXIT
trap 'exit 130' INT; trap 'exit 143' TERM; trap 'exit 129' HUP
# /data holds the tests' files; Go's os and net tests need more than the
# default 60 MB and 3,000 inodes. mkqnximage orders its start-up snippets by
# name and expects C collation: "~30" must sort after "60".
docker exec -e LC_ALL=C -w "$img" qnx-build setsid -w bash -c 'echo $$ > "$0" && source ~/qnx800/qnxsdp-env.sh >/dev/null &&
	mkqnximage --noprompt --type=qemu --arch=aarch64le --cpu=2 --ram=1G --hostname=qnxgo --ip=dhcp \
		--data-size=256 --data-inodes=20000 --sshd-pregen=yes --ssh-ident=none "$@"; rc=$?; rm -f "$0"; exit $rc' "$group" ${policy[@]+"${policy[@]}"}
# mkqnximage lists the host keys for any host; the guest is reached on 2222.
keys=$(sed -n 's/^\* /[127.0.0.1]:2222 /p' "$img/local/ssh-ident" 2>/dev/null) && [ -n "$keys" ] ||
	{ echo "no host keys in $img/local/ssh-ident"; exit 1; }
echo "$keys" > "$here/known_hosts"
trap - EXIT
echo "Built $img. Start it with vm/run-aarch64.sh."
