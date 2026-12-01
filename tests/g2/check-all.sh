#!/bin/sh
# Runs the whole QNX runtime suite on the guest and checks every expected
# outcome, including the expected crashes and the preemption/poller negative
# controls.
# Exits with the number of mismatches (or non-zero if fewer than EXPECTED
# checks ran); 0 means every required check ran and behaved as expected.
# Expects run-guest.sh and the test binaries (including netpoll-ee2a) in the
# current directory.
failures=0
executed=0
expected=18
log=check-all.log

report() {
	echo "$1"
	echo "$1" >> "$log"
}

pass_check() {
	executed=$((executed + 1))
	report "ok   $1"
}

fail_check() {
	executed=$((executed + 1))
	failures=$((failures + 1))
	report "FAIL $1"
}

# parse_pidin_sample PID SAMPLE_TEXT:
# Validates a `pidin -p PID times` output strictly and prints `utime + stime`
# (or prints nothing and returns non-zero on any schema, PID, or numeric error).
parse_pidin_sample() {
	_pid=$1
	_txt=$2
	case "$_pid" in
		''|*[!0-9]*) return 1 ;;
	esac
	printf '%s\n' "$_txt" | awk -v want_pid="$_pid" '
		NR == 1 {
			if ($0 !~ /pid/ || $0 !~ /utime/ || $0 !~ /stime/) exit 2
			next
		}
		NR == 2 {
			if (NF < 6) exit 3
			if ($1 != want_pid) exit 4
			u = $(NF - 3)
			s = $(NF - 2)
			if (u !~ /^[0-9]+(\.[0-9]+)?$/ || s !~ /^[0-9]+(\.[0-9]+)?$/) exit 5
			val = u + s
			seen = 1
			next
		}
		{ exit 6 }
		END {
			if (!seen || NR != 2) exit 7
			printf "%.6f\n", val
		}
	'
}

# compute_cpu_delta PID SAMPLE1 SAMPLE2:
# Computes non-negative CPU delta (s2 - s1) formatted to 3 decimal places.
# Returns non-zero and prints nothing on any malformed or decreasing sample.
compute_cpu_delta() {
	_a=$(parse_pidin_sample "$1" "$2") || return 1
	_b=$(parse_pidin_sample "$1" "$3") || return 1
	awk -v a="$_a" -v b="$_b" 'BEGIN {
		if (b + 0 < a + 0) exit 1
		printf "%.3f\n", b - a
	}'
}

# Allow negative-test scripts to source the parser functions without running the suite.
if [ "${CHECK_ALL_LIB_ONLY:-0}" = "1" ]; then
	return 0 2>/dev/null || exit 0
fi

: > "$log"

# expect NAME EXIT PATTERN SECONDS CMD...: CMD must exit with EXIT and print PATTERN.
expect() {
	name=$1 want=$2 pattern=$3 limit=$4
	shift 4
	out=$(./run-guest.sh "$limit" "$@" 2>&1)
	got=$?
	printf '== %s\n%s\n' "$name" "$out" >> "$log"
	if [ "$got" -eq "$want" ] && printf '%s\n' "$out" | grep -q -- "$pattern"; then
		pass_check "$name"
	else
		fail_check "$name (exit $got, want $want; pattern '$pattern')"
	fi
}

expect hello 0 "hello from Go on QNX" 30 ./hello
expect "crash prints a symbolized traceback" 2 "crash/main.go:[0-9]" 30 ./crash
expect rtcheck 0 "RTCHECK PASSED" 300 env RTCHECK_ENV=env-sentinel ./rtcheck argv-sentinel
expect "rtcheck without preemption hangs" 137 "PASS finalizer ran" 60 env RTCHECK_ENV=env-sentinel GODEBUG=asyncpreemptoff=1 ./rtcheck argv-sentinel
expect abi 0 "ABI PASSED" 60 ./abi
for m in munmap sigaction sigaltstack; do
	expect "abi $m failure crashes" 2 "runtime.$m(" 30 ./abi "$m"
done
# sigprocmask runs through asmcgocall_no_g, so the traceback names only the trampoline.
expect "abi sigprocmask failure crashes" 2 "runtime.sigprocmask_trampoline" 30 ./abi sigprocmask
for m in idlegc busy churn; do
	expect "netpoll $m" 0 "NETPOLL PASSED $m" 120 ./netpoll "$m"
done

# A descriptor closed behind the poller's back makes QNX's poll report
# POLLNVAL even with no events requested; an idle process must not spin.
# idle_cpu BIN: runs "BIN closed" and sets $used (empty on any measurement error),
# $got (runner exit status), and $idle_err (reason if measurement failed).
idle_cpu() {
	used=
	idle_err=
	got=1
	rm -f idle.log
	./run-guest.sh 30 "$1" closed > idle.log 2>&1 &
	runner=$!
	i=0
	while ! grep -q CLOSED idle.log 2>/dev/null && [ "$i" -lt 20 ]; do
		sleep 1
		i=$((i + 1))
	done
	if ! grep -q CLOSED idle.log 2>/dev/null; then
		idle_err="CLOSED marker never observed"
		wait "$runner"
		got=$?
		printf '== idle CPU, %s (ERROR: %s)\n%s\n' "$1" "$idle_err" "$(cat idle.log 2>/dev/null)" >> "$log"
		return 1
	fi
	pids=$(pidin -F "%a %N" 2>/dev/null | awk -v b="${1#./}" '$2 == b {print $1}')
	pid_count=$(printf '%s\n' "$pids" | awk 'NF {c++} END {print c+0}')
	if [ "$pid_count" -ne 1 ]; then
		idle_err="expected 1 matching PID for ${1#./}, found $pid_count"
		wait "$runner"
		got=$?
		printf '== idle CPU, %s (ERROR: %s)\n%s\n' "$1" "$idle_err" "$(cat idle.log 2>/dev/null)" >> "$log"
		return 1
	fi
	pid=$(printf '%s\n' "$pids" | awk 'NF {print $1; exit}')
	s1=$(pidin -p "$pid" times 2>&1)
	rc1=$?
	sleep 3
	s2=$(pidin -p "$pid" times 2>&1)
	rc2=$?
	wait "$runner"
	got=$?
	printf '== idle CPU, %s (pid=%s rc1=%s rc2=%s)\n%s\n%s\n%s\n' "$1" "$pid" "$rc1" "$rc2" "$(cat idle.log 2>/dev/null)" "$s1" "$s2" >> "$log"
	if [ "$rc1" -ne 0 ] || [ "$rc2" -ne 0 ]; then
		idle_err="pidin failed (rc1=$rc1, rc2=$rc2)"
		return 1
	fi
	used=$(compute_cpu_delta "$pid" "$s1" "$s2") || {
		used=
		idle_err="malformed or decreasing pidin CPU sample"
		return 1
	}
	return 0
}

if idle_cpu ./netpoll && [ "$got" -eq 0 ] && [ -n "$used" ] && awk -v u="$used" 'BEGIN {exit !(u >= 0 && u < 0.3)}'; then
	pass_check "idle poller with a closed descriptor (CPU ${used}s in 3 s)"
else
	fail_check "idle poller with a closed descriptor (exit $got, CPU '${used}'s in 3 s${idle_err:+, $idle_err})"
fi

# Mandatory negative control: the runtime before 680e1db must spin in the same test.
if [ ! -x ./netpoll-ee2a ]; then
	fail_check "pre-fix runtime negative control missing (./netpoll-ee2a not executable)"
elif idle_cpu ./netpoll-ee2a && [ "$got" -eq 0 ] && [ -n "$used" ] && awk -v u="$used" 'BEGIN {exit !(u >= 0.5)}'; then
	pass_check "pre-fix runtime spins in the same test (CPU ${used}s in 3 s)"
else
	fail_check "negative control did not spin cleanly (exit $got, CPU '${used}'s in 3 s${idle_err:+, $idle_err})"
fi

expect "memory release" 0 "MEMHARNESS PASSED" 120 ./memharness ./mem
expect profiling 0 "PROF PASSED" 120 ./prof

# Out of memory while taking released memory back: oom releases 64 MiB and
# creates oom.released, memhog then takes all but 24 MiB, and the
# reallocation must end in Go's clean fatal error (exit 2), not a fault.
rm -f memhog.ready oom.released
./run-guest.sh 120 ./oom > oom.log 2>&1 &
runner=$!
i=0
while [ ! -f oom.released ] && [ "$i" -lt 60 ]; do sleep 1; i=$((i + 1)); done
./memhog 24 > /dev/null &
hog=$!
wait "$runner"
got=$?
kill "$hog" 2>/dev/null
rm -f memhog.ready oom.released
printf '== oom\n' >> "$log"
cat oom.log >> "$log"
if [ "$got" -eq 2 ] && grep -q "fatal error: runtime: out of memory" oom.log && grep -q "runtime.sysUsedOS" oom.log; then
	pass_check "out of memory on recommit fails cleanly"
else
	fail_check "out of memory on recommit (exit $got)"
fi

rm -f threads.holding threads.release
( i=0; while [ ! -f threads.holding ] && [ "$i" -lt 120 ]; do sleep 1; i=$((i + 1)); done; touch threads.release ) &
expect "500 locked OS threads at once" 0 "THREADS PASSED 500" 180 ./threads 500
rm -f threads.holding threads.release

if [ "$executed" -ne "$expected" ]; then
	report "FAIL incomplete suite: executed $executed of $expected expected checks"
	failures=$((failures + 1))
fi
report "check-all: $executed/$expected executed, $failures mismatch(es); details in $log"
exit "$failures"
