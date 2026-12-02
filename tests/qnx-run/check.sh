#!/bin/bash
# Checks that scripts/qnx-run hands every argument to the guest program
# byte for byte, and passes its exit status back.
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
bin="$root/.tmp/argv"
trap 'rm -f "$bin" "$root/.tmp/exit7.sh"' EXIT
(cd "$root/tests/qnx-run/argv" && "$root/scripts/pervius" build -ldflags="-s -w" -o "$bin" main.go)
args=("tail"$'\n' "two"$'\n\n' "mid"$'\n'"dle" "it's" "'" "''" "" "a b" '$(echo PWNED)' '`id`' 'x"y' '\' '*' ';echo PWNED' 'a&b<c>' $'\t' -n --)
want=$(python3 -c 'import json, sys; print(json.dumps(sys.argv[1:], separators=(",", ":")))' "${args[@]}")
got=$("$root/scripts/qnx-run" "$bin" "${args[@]}") || { echo "FAIL qnx-run exited $?"; exit 1; }
if [ "$got" != "$want" ]; then
	printf 'FAIL arguments\nwant %s\ngot  %s\n' "$want" "$got"
	exit 1
fi
printf '#!/bin/sh\nexit 7\n' > "$root/.tmp/exit7.sh"
status=0
"$root/scripts/qnx-run" "$root/.tmp/exit7.sh" || status=$?
[ "$status" = 7 ] || { echo "FAIL exit status $status, want 7"; exit 1; }
echo "PASS ${#args[@]} arguments and the exit status"
