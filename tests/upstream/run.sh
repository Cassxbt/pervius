#!/bin/bash
# Builds Go's own tests for each package and runs them on the QNX guest,
# one package at a time: the test binary and the package's sources and
# testdata go under /tmp, and each runs from its package directory as
# go test would. TMPDIR is the real path, because /tmp is a link and some
# tests compare a socket's path with the one they created.
#   tests/upstream/run.sh os net time:-tags=timetzdata ...
# Results go to tests/upstream/out/<pkg>.txt.
set -uo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
ssh="$root/vm/ssh.sh"
src="$root/go/src"
out="$root/tests/upstream/out"
mkdir -p "$out"
for arg in "$@"; do
	pkg="${arg%%:*}"; tags=""
	[[ "$arg" == *:* ]] && tags="${arg#*:}"
	name=$(echo "$pkg" | tr / _)
	bin="$root/.tmp/$name.test"
	(cd "$src" && "$root/scripts/pervius" test -c -vet=off -trimpath $tags -ldflags="-s -w" -o "$bin" "$pkg") || { echo "$pkg: build failed"; continue; }
	dir="/tmp/gotest/$pkg"
	"$ssh" "rm -rf /tmp/gotest; mkdir -p $dir"
	# The tests read their package's own sources as well as testdata.
	(cd "$src/$pkg" && tar cf - *.go $([ -d testdata ] && echo testdata)) | "$ssh" "cd $dir && tar xf -"
	subdirs=$(cd "$src/$pkg" && find . -mindepth 1 -maxdepth 1 -type d ! -name testdata | tr '\n' ' ')
	[ -n "$subdirs" ] && "$ssh" "cd $dir && mkdir -p $subdirs"
	if [ "$pkg" = net ]; then # sendfile tests read ../testdata
		(cd "$src" && tar cf - testdata) | "$ssh" "cd $dir/.. && tar xf -"
	fi
	"$ssh" --put "$bin" "/tmp/$name.test"
	"$ssh" "cd $dir && chmod +x /tmp/$name.test && TMPDIR=/data/var/tmp /tmp/$name.test -test.v -test.timeout=25m > /tmp/gotest.log 2>&1; echo \"exit=\$?\" >> /tmp/gotest.log; rm -f /tmp/$name.test"
	"$ssh" "cat /tmp/gotest.log; rm -rf /tmp/gotest /tmp/gotest.log" > "$out/$name.txt"
	rm -f "$bin"
	pass=$(grep -c '^--- PASS' "$out/$name.txt"); fail=$(grep -c '^--- FAIL' "$out/$name.txt"); skip=$(grep -c '^--- SKIP' "$out/$name.txt")
	echo "$pkg: pass=$pass fail=$fail skip=$skip $(tail -1 "$out/$name.txt")"
done
