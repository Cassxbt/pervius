#!/bin/bash
# Run on the Mac in your own Terminal (it asks for your myQNX password; nothing is stored in this repo):
#   docker exec -it qnx-build bash "$PWD/env/install-sdp.sh"   (from the repository root)
# Syncs your licence, then installs QNX SDP 8.0 (with Linux host tools) into ~/qnx800.
set -euo pipefail

clt="$HOME/qnx/qnxsoftwarecenter/qnxsoftwarecenter_clt"
[ -x "$clt" ] || { echo "no QNX Software Center at $clt: install it first (see the README)"; exit 1; }

read -rp "myQNX email: " user
read -rsp "myQNX password (hidden): " pass
echo

"$clt" -myqnx.user "$user" -myqnx.password "$pass" -syncLicenseKeys -activateAll
"$clt" -myqnx.user "$user" -myqnx.password "$pass" -listLicenseKeys
"$clt" -myqnx.user "$user" -myqnx.password "$pass" -mirror \
  -installBaseline com.qnx.qnx800 -destination "$HOME/qnx800"
unset pass

"$clt" -listInstalledRoots
test -f "$HOME/qnx800/qnxsdp-env.sh" || { echo "FAILED: no SDP at ~/qnx800"; exit 1; }
echo "Done. SDP at ~/qnx800 (on the Mac: $HOME/qnx800 is bind-mounted)."
