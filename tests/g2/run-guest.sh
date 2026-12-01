#!/bin/sh
# Runs a command on the QNX guest with a process-group watchdog:
#   run-guest.sh SECONDS CMD...
# Contract:
# - Uses QNX's native toybox `timeout -s KILL`, which places CMD in a new process
#   group and sends SIGKILL to the entire process group on timeout.
# - Returns promptly when CMD exits (no orphaned sleep subshell).
# - Prints CMD's output followed by "exit=N" and exits with N (137 on timeout).
if [ "$#" -lt 2 ]; then
	echo "usage: run-guest.sh SECONDS CMD..." >&2
	exit 2
fi
limit=$1
shift
timeout -s KILL "$limit" "$@"
status=$?
echo "exit=$status"
exit "$status"
