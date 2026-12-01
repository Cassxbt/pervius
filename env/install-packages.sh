#!/bin/bash
# Installs extra QNX packages into ~/qnx800. Downloads need your myQNX login each run.
# Run on the Mac in your own Terminal:
#   docker exec -it qnx-build bash "$PWD/env/install-packages.sh"   (from the repository root)
set -uo pipefail

clt="$HOME/qnx/qnxsoftwarecenter/qnxsoftwarecenter_clt"
packages="${PACKAGES:-com.qnx.qnx800.target.qemuvirt}"
log="$(cd "$(dirname "$0")" && pwd)/install-packages.log"

read -rp "myQNX email: " user
read -rsp "myQNX password (hidden, then Enter): " pass
echo

"$clt" -myqnx.user "$user" -myqnx.password "$pass" \
  -installPackage "$packages" -destination "$HOME/qnx800" > "$log" 2>&1
unset pass

if grep -q -i "authentication failed" "$log"; then
  echo "FAILED: myQNX rejected the email or password. Run this again and retype the password."
  exit 1
fi
if grep -q "^Error" "$log"; then
  echo "FAILED: see $log"
  exit 1
fi
"$clt" -listInstalled 2>/dev/null | grep -i -E "virtio|qemuvirt"
echo "Done."
