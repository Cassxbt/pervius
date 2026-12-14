#!/bin/bash
# Builds the qnx800-slim image and creates the qnx-build container.
# Mounts only what the build needs: the SDP, the Software Center, and the project folder.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/.." && pwd)"

# Not ~/qnx/qnxsoftwarecenter: its installer refuses a directory that exists.
mkdir -p "$HOME/qnx800" "$HOME/qnx" "$HOME/.qnx"

docker build --platform linux/amd64 -t qnx800-slim \
  --build-arg USER_NAME="$(id -un)" \
  --build-arg USER_ID="$(id -u)" \
  --build-arg GROUP_ID="$(id -g)" \
  "$here"

docker rm -f qnx-build >/dev/null 2>&1 || true
docker create -it --name qnx-build --platform linux/amd64 \
  -v "$HOME/qnx800:/home/$(id -un)/qnx800" \
  -v "$HOME/qnx:/home/$(id -un)/qnx" \
  -v "$HOME/.qnx:/home/$(id -un)/.qnx" \
  -v "$root:$root" \
  qnx800-slim /bin/bash
docker start qnx-build
docker exec qnx-build uname -m
