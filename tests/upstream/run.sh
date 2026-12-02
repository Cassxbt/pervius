#!/bin/bash
# Builds Go's own tests for each package and runs them on the QNX guest,
# one package at a time, as go test would: from a copy of the package's
# directory with its sources and testdata.
#   tests/upstream/run.sh [-x expected.txt] os net time:-tags=timetzdata ...
# Results go to tests/upstream/out/<pkg>.txt.
#
# Without -x, any failing test fails the run. With -x, the tests named in
# the file may fail; a listed test that passes fails the run too, unless
# its line is marked "?" (it depends on the network or the guest's disk).
#
# Exit status: 0 if every package ran to the end with no failure beyond
# those expected; 1 if a test failed unexpectedly or an expected failure
# passed; 2 if a build, copy or run did not complete. One run at a time:
# runs share tests/upstream/out.
set -uo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
ssh="${PERVIUS_SSH:-$root/vm/ssh.sh}" # another guest: PERVIUS_SSH=its ssh.sh
src="$root/go/src"
out="$root/tests/upstream/out"
expected=""
usage() { echo "usage: $0 [-x expected.txt] package[:flags]..."; exit 2; }
if [ "${1:-}" = "-x" ]; then
	[ $# -ge 2 ] || usage
	expected="$2"
	shift 2
	[ -r "$expected" ] || { echo "cannot read $expected"; exit 2; }
fi
[ $# -gt 0 ] || usage
mkdir -p "$out"
export COPYFILE_DISABLE=1 # no macOS ._ files in the copied testdata

# Each run stages under its own directory, so runs cannot remove each
# other's files. /tmp is a link to /data/var/tmp; the staging path is the
# real one, because some tests compare a socket's path with the one they made.
stage=$("$ssh" 'mktemp -d /data/var/tmp/upstream.XXXXXX') || { echo "guest unreachable"; exit 2; }
case "$stage" in
/data/var/tmp/upstream.?*) ;;
*) echo "guest gave no staging directory"; exit 2 ;;
esac
mkdir -p "$root/.tmp"
work=$(mktemp -d "$root/.tmp/upstream.XXXXXX")
trap 'rm -rf "$work"; "$ssh" "rm -rf $stage"' EXIT

status=0
worse() { [ "$1" -gt "$status" ] && status=$1; }
infra() { echo "$1: $2"; worse 2; }

for arg in "$@"; do
	pkg="${arg%%:*}"; tags=""
	[[ "$arg" == *:* ]] && tags="${arg#*:}"
	name=$(echo "$pkg" | tr / _)
	bin="$work/$name.test"
	result="$out/$name.txt"
	rm -f "$result"
	(cd "$src" && "$root/scripts/pervius" test -c -vet=off -trimpath $tags -ldflags="-s -w" -o "$bin" "$pkg") || { infra "$pkg" "build failed"; continue; }
	[ -f "$bin" ] || { infra "$pkg" "has no tests"; continue; }

	# The binary, the package directory and 8 MB for the tests' files.
	need=$(( $(du -k "$bin" | cut -f1) + $(du -sk "$src/$pkg" | cut -f1) + 8192 ))
	free=$("$ssh" "rm -rf $stage/* && df -k $stage" | awk 'END { print $4 }')
	[[ "$free" =~ ^[0-9]+$ ]] || { infra "$pkg" "cannot read the guest's free space"; continue; }
	[ "$free" -ge "$need" ] || { infra "$pkg" "guest has ${free} KB free, needs ${need} KB"; continue; }

	dir="$stage/$pkg"
	subdirs=$(cd "$src/$pkg" && find . -mindepth 1 -maxdepth 1 -type d ! -name testdata | tr '\n' ' ')
	"$ssh" "mkdir -p $dir $stage/tmp && cd $dir && mkdir -p . $subdirs" &&
	(cd "$src/$pkg" && tar cf - *.go $([ -d testdata ] && echo testdata)) | "$ssh" "cd $dir && tar xf -" &&
	if [ "$pkg" = net ]; then # sendfile tests read ../testdata
		(cd "$src" && tar cf - testdata) | "$ssh" "cd $stage && tar xf -"
	fi &&
	"$ssh" --put "$bin" "$stage/$name.test" &&
	[ "$("$ssh" "find $stage -name '._*' | wc -l" | tr -d ' ')" = 0 ] || { infra "$pkg" "copy to the guest failed"; continue; }

	"$ssh" "cd $dir && chmod +x $stage/$name.test && TMPDIR=$stage/tmp timeout -s KILL 1800 $stage/$name.test -test.v -test.timeout=25m > $stage/log 2>&1; echo \"exit=\$?\" >> $stage/log" &&
	"$ssh" "cat $stage/log" > "$result" || { infra "$pkg" "run or collection failed"; continue; }
	rm -f "$bin"

	# Top-level results start a line, or follow output a test left
	# without a newline; subtests' are indented.
	failed=$(grep -Eo '(^|[^ ])--- FAIL: [^ ]+' "$result" | sed 's/.*--- FAIL: //')
	pass=$(grep -Ec '(^|[^ ])--- PASS: ' "$result"); skip=$(grep -Ec '(^|[^ ])--- SKIP: ' "$result")
	fail=$(echo "$failed" | sed '/^$/d' | wc -l | tr -d ' ')
	counts="pass=$pass fail=$fail skip=$skip"
	# A run that finished prints PASS and exits 0, or FAIL and exits 1; a
	# TestMain may print more after it (net prints socket statistics).
	# Anything else (a panic, the timeout, a cut-off log) is incomplete.
	ending="$(grep -E '^(PASS|FAIL)$' "$result" | tail -1) $(tail -1 "$result") "
	if [ "$ending" != "PASS exit=0 " ] && [ "$ending" != "FAIL exit=1 " ]; then
		infra "$pkg" "$counts, incomplete (ends: $ending)"
		continue
	fi
	# A failure outside any test, as from TestMain, names no test.
	if { [ "$ending" = "FAIL exit=1 " ] && [ "$fail" -eq 0 ]; } || { [ "$ending" = "PASS exit=0 " ] && [ "$fail" -gt 0 ]; }; then
		echo "$pkg: $counts FAILED outside a named test, or results disagree with the exit status."
		worse 1
		continue
	fi

	listed=""; maybe=""
	if [ -n "$expected" ]; then
		listed=$(awk -v p="$pkg" '$1 == p { print $2 }' "$expected")
		maybe=$(awk -v p="$pkg" '$1 == p && $3 == "?" { print $2 }' "$expected")
	fi
	unexpected=$(comm -23 <(echo "$failed" | sed '/^$/d' | sort) <(echo "$listed" | sed '/^$/d' | sort))
	# A listed test that did not fail: it passed, was skipped or is gone.
	passed=$(comm -13 <(echo "$failed" | sed '/^$/d' | sort) <(echo "$listed" | sed '/^$/d' | sort))
	passed=$(comm -23 <(echo "$passed" | sed '/^$/d') <(echo "$maybe" | sed '/^$/d' | sort))
	note=""
	[ -n "$unexpected" ] && note+=" FAILED: $(echo $unexpected)."
	[ -n "$passed" ] && note+=" EXPECTED TO FAIL BUT DID NOT: $(echo $passed)."
	if [ -n "$note" ]; then
		worse 1
	elif [ "$fail" -gt 0 ]; then
		note=" all failures expected."
	fi
	echo "$pkg: $counts$note"
done
case $status in
0) echo "result: pass" ;;
1) echo "result: unexpected test results" ;;
*) echo "result: incomplete" ;;
esac
exit $status
