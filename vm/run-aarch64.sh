#!/bin/bash
# Boots the QNX 8.0 aarch64 image (built by mkqnximage in vm/aarch64) with QEMU on the Mac.
# Serial console goes to vm/aarch64/console.log; SSH is forwarded to 127.0.0.1:2222.
set -euo pipefail
cd "$(dirname "$0")/aarch64"

# mkqnximage's default machine for --aarch64-version=8 is virt-4.2, which QEMU 11 no longer ships;
# virt-6.2 with GICv2 presents the same board to QNX.
exec qemu-system-aarch64 \
  -machine virt-6.2,gic-version=2 -cpu cortex-a57 -smp 2 -m 1G \
  -kernel output/ifs.bin \
  -drive file=output/disk-qemu.vmdk,if=none,id=drv0 -device virtio-blk-device,drive=drv0 \
  -netdev user,id=net0,hostfwd=tcp:127.0.0.1:2222-:22 -device virtio-net-device,netdev=net0 \
  -object rng-random,filename=/dev/urandom,id=rng0 -device virtio-rng-device,rng=rng0 \
  -display none -monitor none -serial file:console.log
