#!/bin/bash
# Builds the QNX 8.0 aarch64 QEMU image in vm/aarch64 with QNX's mkqnximage,
# from your own SDP, in the qnx-build container (env/setup-container.sh).
# Writes vm/known_hosts for the image's ssh host keys. The accounts are
# mkqnximage's defaults: a local test VM only.
#   vm/make-image.sh && vm/run-aarch64.sh &
#   vm/ssh.sh uname -a
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
img="$here/aarch64"
for tool in docker qemu-system-aarch64 sshpass; do
	command -v "$tool" >/dev/null || { echo "needs $tool"; exit 1; }
done
docker exec qnx-build bash -c 'test -f ~/qnx800/qnxsdp-env.sh' || { echo "no SDP in the qnx-build container: run env/setup-container.sh"; exit 1; }
[ ! -e "$img" ] || { echo "$img exists: remove it to build a new image"; exit 1; }

mkdir "$img"
trap 'rm -rf "$img"' ERR
trap 'rm -rf "$img"; exit 130' INT TERM HUP
# /data holds the tests' files; Go's os and net tests need more than the
# default 60 MB and 3,000 inodes.
docker exec -w "$img" qnx-build bash -c 'source ~/qnx800/qnxsdp-env.sh >/dev/null &&
	mkqnximage --noprompt --type=qemu --arch=aarch64le --cpu=2 --ram=1G --hostname=qnxgo --ip=dhcp \
		--data-size=256 --data-inodes=20000 --sshd-pregen=yes --ssh-ident=none'
trap - ERR INT TERM HUP
# mkqnximage lists the host keys for any host; the guest is reached on 2222.
keys=$(sed -n 's/^\* /[127.0.0.1]:2222 /p' "$img/local/ssh-ident" 2>/dev/null) && [ -n "$keys" ] ||
	{ echo "no host keys in $img/local/ssh-ident"; exit 1; }
echo "$keys" > "$here/known_hosts"
echo "Built $img. Start it with vm/run-aarch64.sh."
