#!/bin/bash
# ssh/scp into the QEMU QNX guest as qnxuser (local test VM; mkqnximage default account).
# Usage: vm/ssh.sh <command...>     vm/ssh.sh --put <local> <remote>
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
# Commands share one logged-in connection: the guest's sshd refuses some
# logins when several arrive at once. Keep fewer than 10 running at once;
# sshd allows 10 sessions on a connection.
opts=(-o UserKnownHostsFile="\"${here//%/%%}/known_hosts\"" -o StrictHostKeyChecking=yes -o LogLevel=ERROR
	-o ControlMaster=auto -o ControlPath="~/.ssh/pervius-%p" -o ControlPersist=120)
mkdir -p -m 700 "$HOME/.ssh"
if [ "${1:-}" = "--put" ]; then
  exec sshpass -p qnxuser scp -P 2222 "${opts[@]}" -- "$2" qnxuser@127.0.0.1:"$3"
fi
exec sshpass -p qnxuser ssh -p 2222 "${opts[@]}" qnxuser@127.0.0.1 "$@"
