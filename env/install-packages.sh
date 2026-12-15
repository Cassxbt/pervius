#!/bin/bash
# Installs extra QNX packages into ~/qnx800. Downloads need your myQNX login each run.
# PACKAGES lists package ids, comma-separated. An id with a version must give
# the full version, as qnxsoftwarecenter_clt -listInstalled shows it.
# Run on the Mac in your own Terminal:
#   docker exec -it qnx-build bash "$PWD/env/install-packages.sh"   (from the repository root)
set -uo pipefail

clt="$HOME/qnx/qnxsoftwarecenter/qnxsoftwarecenter_clt"
packages="${PACKAGES-com.qnx.qnx800.target.qemuvirt}" # set but empty names nothing, and is refused
log="$(cd "$(dirname "$0")" && pwd)/install-packages.log"
[ -x "$clt" ] || { echo "no QNX Software Center at $clt: install it first (see the README)"; exit 1; }
set -f
list=(${packages//,/ })
set +f
[ ${#list[@]} -gt 0 ] || { echo "FAILED: no packages named"; exit 1; }

read -rp "myQNX email: " user
read -rsp "myQNX password (hidden, then Enter): " pass
echo

"$clt" -myqnx.user "$user" -myqnx.password "$pass" \
  -installPackage "$packages" -destination "$HOME/qnx800" > "$log" 2>&1
rc=$?
unset pass

if grep -q -i "authentication failed" "$log"; then
  echo "FAILED: myQNX rejected the email or password. Run this again and retype the password."
  exit 1
fi
if [ $rc -ne 0 ] || grep -q "^Error" "$log"; then
  echo "FAILED (exit $rc): see $log"
  exit 1
fi
# The installer can report success without installing: check each package,
# by id, or by id and version when one was given.
installed=$("$clt" -listInstalled -destination "$HOME/qnx800" 2>/dev/null | grep -v '^Info:') || { echo "FAILED: cannot list installed packages"; exit 1; }
for p in "${list[@]}"; do
  if [[ "$p" == */* ]]; then
    grep -qxF -- "$p" <<< "$installed"
  else
    cut -d/ -f1 <<< "$installed" | grep -qxF -- "$p"
  fi || { echo "FAILED: $p is not installed; see $log"; exit 1; }
done
echo "Done: $packages"
