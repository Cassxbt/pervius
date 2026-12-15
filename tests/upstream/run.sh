#!/bin/bash
# Builds Go's own tests for each package and runs them on the QNX guest,
# one package at a time, as go test would: from a copy of the package's
# directory with its sources and testdata.
#   tests/upstream/run.sh [-short] [-x expected.txt] os net time:-tags=timetzdata ...
# Results go to tests/upstream/out: <pkg>.txt is the test's output, and
# <pkg>.json its results as go tool test2json reads them.
#
# Without -x, any failing test or subtest fails the run. With -x, those named
# in the file may fail, and must: a listed test that does not fail fails the
# run, unless its line is marked "?". A "?" test that fails must show the
# error its line gives. A listed test failing for another reason is not
# detected; its output is in the results.
#
# Exit status: 0 if every package ran to the end with no failure beyond
# those expected; 1 if a test failed unexpectedly or an expected failure
# passed; 2 if a build, copy, run or cleanup did not complete; 130, 143 or
# 129 if interrupted. One run at a time: runs share tests/upstream/out.
set -uo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
ssh="${PERVIUS_SSH:-$root/vm/ssh.sh}" # another guest: PERVIUS_SSH=its ssh.sh
src="$root/go/src"
go="$root/go/bin/go"
out="$root/tests/upstream/out"
expected=""
short="" # -short runs the tests as go test -short does
usage() { echo "usage: $0 [-short] [-x expected.txt] package[:flags]..."; exit 2; }
while [ $# -gt 0 ]; do
	case "$1" in
	-short) short=" -test.short"; shift ;;
	-x)
		[ $# -ge 2 ] || usage
		expected="$2"
		shift 2
		[ -f "$expected" ] && [ -r "$expected" ] || { echo "cannot read $expected"; exit 2; }
		;;
	-*) usage ;;
	*) break ;;
	esac
done
[ $# -gt 0 ] || usage
command -v jq >/dev/null || { echo "needs jq"; exit 2; }
[ -x "$go" ] || { echo "no toolchain at $go: run scripts/fetch-go.sh"; exit 2; }
export COPYFILE_DISABLE=1 # no macOS ._ files in the copied testdata

mkdir -p "$out" "$root/.tmp" && work=$(mktemp -d "$root/.tmp/upstream.XXXXXX") || { echo "cannot make a work directory"; exit 2; }
trap 'rm -rf "$work"' EXIT
# Each run stages under its own directory, so runs cannot remove each
# other's files. /tmp is a link to /data/var/tmp; the staging path is the
# real one, because some tests compare a socket's path with the one they made.
stage=$("$ssh" 'mktemp -d /data/var/tmp/upstream.XXXXXX') || { echo "guest unreachable"; exit 2; }
[[ "$stage" =~ ^/data/var/tmp/upstream\.[A-Za-z0-9]{6}$ ]] || { echo "guest gave no staging directory"; exit 2; }
# Tests can leave directories they made unwritable.
clear="chmod -R u+rwx $stage 2>/dev/null; rm -rf $stage"
trap 'rm -rf "$work"; "$ssh" "$clear"' EXIT
# ssh exits 255 on Ctrl-C, which would only move on to the next package.
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

status=0
worse() { [ "$1" -gt "$status" ] && status=$1; }
infra() { echo "$1: $2"; worse 2; }

for arg in "$@"; do
	pkg="${arg%%:*}"; tags=""
	[[ "$arg" == *:* ]] && tags="${arg#*:}"
	name=${pkg//\//_}
	bin="$work/$name.test"
	log="$out/$name.txt"
	events="$out/$name.json"
	rm -f "$log" "$events"
	(cd "$src" && "$root/scripts/pervius" test -c -vet=off -trimpath $tags -ldflags="-s -w" -o "$bin" "$pkg") || { infra "$pkg" "build failed"; continue; }
	[ -f "$bin" ] || { infra "$pkg" "has no tests"; continue; }

	# The binary, the package directory, and room for the tests' files:
	# os's TestLargeCopyViaNetwork alone writes two 10 MiB files.
	binsize=$(du -k "$bin" | cut -f1) && srcsize=$(du -sk "$src/$pkg" | cut -f1) &&
		[[ "$binsize" =~ ^[0-9]+$ && "$srcsize" =~ ^[0-9]+$ ]] ||
		{ infra "$pkg" "cannot measure staging requirements"; continue; }
	need=$((binsize + srcsize + 32768))
	free=$("$ssh" "chmod -R u+rwx $stage 2>/dev/null; rm -rf $stage/* && df -k $stage" | awk 'END { print $4 }') || { infra "$pkg" "cannot clear the staging directory or read the guest's free space"; continue; }
	[[ "$free" =~ ^[0-9]+$ ]] || { infra "$pkg" "cannot read the guest's free space"; continue; }
	[ "$free" -ge "$need" ] || { infra "$pkg" "guest has ${free} KB free, needs ${need} KB"; continue; }

	dir="$stage/$pkg"
	subdirs=$(cd "$src/$pkg" && find . -mindepth 1 -maxdepth 1 -type d ! -name testdata | tr '\n' ' ') || { infra "$pkg" "cannot list package directories"; continue; }
	"$ssh" "mkdir -p $dir $stage/tmp && cd $dir && mkdir -p . $subdirs" &&
	(cd "$src/$pkg" && tar cf - *.go $([ -d testdata ] && echo testdata)) | "$ssh" "cd $dir && tar xf -" &&
	if [ "$pkg" = net ]; then # sendfile tests read ../testdata
		(cd "$src" && tar cf - testdata) | "$ssh" "cd $stage && tar xf -"
	fi &&
	"$ssh" --put "$bin" "$stage/$name.test" &&
	meta=$("$ssh" "find $stage -name '._*'") && [ -z "$meta" ] || { infra "$pkg" "copy to the guest failed"; continue; }

	# -test.v=test2json marks the test framework's own lines, so a test's
	# output cannot be mistaken for a result.
	"$ssh" "cd $dir && chmod +x $stage/$name.test && TMPDIR=$stage/tmp timeout -s KILL 1800 $stage/$name.test -test.v=test2json$short -test.timeout=25m > $stage/log 2>&1; echo \"exit=\$?\" >> $stage/log" &&
	"$ssh" "cat $stage/log" > "$log" || { infra "$pkg" "run or collection failed"; continue; }
	rm -f "$bin"
	sed '$d' "$log" | GOOS= GOARCH= "$go" tool test2json -p "$pkg" > "$events" || { infra "$pkg" "cannot read the results"; continue; }

	# Counts are of top-level tests; failures are compared at every depth.
	counts=$(jq -rs '[.[] | select(.Test and (.Test | contains("/") | not)) | .Action] as $a |
		"pass=\($a | map(select(. == "pass")) | length) fail=\($a | map(select(. == "fail")) | length) skip=\($a | map(select(. == "skip")) | length)"' "$events") || { infra "$pkg" "result extraction failed"; continue; }
	failed=$(jq -r 'select(.Action == "fail" and .Test) | .Test' "$events" | sort -u) || { infra "$pkg" "result extraction failed"; continue; }
	[ "$counts" = "pass=0 fail=0 skip=0" ] && { infra "$pkg" "ran no tests"; continue; }
	# A run that finished prints PASS or FAIL and exits 0 or 1. Anything
	# else (a panic, the timeout, a cut-off log) is incomplete.
	result=$(jq -r 'select(.Test == null and (.Action == "pass" or .Action == "fail")) | .Action' "$events" | tail -1) || { infra "$pkg" "result extraction failed"; continue; }
	code=$(tail -1 "$log" | sed -n 's/^exit=\([01]\)$/\1/p') || { infra "$pkg" "result extraction failed"; continue; }
	if [ -z "$result" ] || [ -z "$code" ]; then
		infra "$pkg" "$counts, incomplete (ends: $result $(tail -1 "$log"))"
		continue
	fi
	# A run that passed names no failed test; one that failed names one,
	# unless it failed outside any test, as from TestMain.
	case "$code $result $([ -n "$failed" ] && echo named)" in
	"0 pass " | "1 fail named") ;;
	*)
		echo "$pkg: $counts FAILED outside a named test, or results disagree with the exit status."
		worse 1
		continue
		;;
	esac

	listed=""; maybe=""
	if [ -n "$expected" ]; then
		listed=$(awk -v p="$pkg" '{ sub(/\r$/, "") } $1 == p { print $2 }' "$expected" | sort -u) || { infra "$pkg" "result extraction failed"; continue; }
		maybe=$(awk -v p="$pkg" '{ sub(/\r$/, "") } $1 == p && $3 == "?" { print $2 }' "$expected" | sort -u) || { infra "$pkg" "result extraction failed"; continue; }
	fi
	# A comparison that fails must not look like an empty set.
	printf '%s\n' "$failed" | sed '/^$/d' > "$work/failed" &&
	printf '%s\n' "$listed" | sed '/^$/d' > "$work/listed" &&
	printf '%s\n' "$maybe" | sed '/^$/d' > "$work/maybe" &&
	unexpected=$(comm -23 "$work/failed" "$work/listed") &&
	comm -13 "$work/failed" "$work/listed" > "$work/absent" &&
	passed=$(comm -23 "$work/absent" "$work/maybe") &&
	comm -12 "$work/failed" "$work/maybe" > "$work/matched" ||
		{ infra "$pkg" "failure comparison failed"; continue; }
	# A "?" test that failed must show its known error, in its own output
	# or a subtest's.
	other=""
	while read -r t; do
		[ -n "$t" ] || continue
		text=$(P="$pkg" T="$t" awk '$1 == ENVIRON["P"] && $2 == ENVIRON["T"] && $3 == "?" { sub(/^[ \t]*[^ \t]+[ \t]+[^ \t]+[ \t]+\?[ \t]*/, ""); sub(/[ \t\r]+$/, ""); print; exit }' "$expected") || { infra "$pkg" "result extraction failed"; continue 2; }
		# jq -j: test2json splits long lines across events. Check extraction separately.
		jq -j --arg t "$t" 'select(.Action == "output" and (.Test == $t or (.Test // "" | startswith($t + "/")))) | .Output' "$events" > "$work/diagnostic" ||
			{ infra "$pkg" "cannot extract diagnostic"; continue 2; }
		if [ -z "$text" ]; then
			other+=" $t"
		elif grep -F -- "$text" "$work/diagnostic" >/dev/null; then
			:
		elif [ "$?" -eq 1 ]; then
			other+=" $t"
		else
			infra "$pkg" "cannot check diagnostic"; continue 2
		fi
	done < "$work/matched"
	note=""
	[ -n "$unexpected" ] && note+=" FAILED: ${unexpected//$'\n'/ }."
	[ -n "$other" ] && note+=" FAILED WITHOUT THE KNOWN ERROR:$other."
	[ -n "$passed" ] && note+=" EXPECTED TO FAIL BUT DID NOT: ${passed//$'\n'/ }."
	if [ -n "$note" ]; then
		worse 1
	elif [ -n "$failed" ]; then
		note=" all failures expected."
	fi
	echo "$pkg: $counts$note"
done

trap - EXIT INT TERM HUP
rm -rf "$work" || { echo "cleanup failed: $work is left on this host"; worse 2; }
"$ssh" "$clear && ! test -e $stage" || { echo "cleanup failed: $stage is left on the guest"; worse 2; }
case $status in
0) echo "result: pass" ;;
1) echo "result: unexpected test results" ;;
*) echo "result: incomplete" ;;
esac
exit $status
