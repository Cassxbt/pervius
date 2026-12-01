#!/bin/sh
# Negative and contract tests for the G2 guest test harness (check-all.sh + run-guest.sh).
# Runs directly on the QNX 8.0 guest in the same directory as check-all.sh and run-guest.sh.
failures=0

ok() { echo "ok   $1"; }
fail() { echo "FAIL $1"; failures=$((failures + 1)); }

# 1. CPU parser adversarial negative tests (sourced directly from check-all.sh)
CHECK_ALL_LIB_ONLY=1 . ./check-all.sh

good1="     pid name                             sid  start time   utime  stime cutime cstime
14888983 ./netpoll                    14061587 Nov 30 21:33  0.032  0.000  0.000  0.000"
good2="     pid name                             sid  start time   utime  stime cutime cstime
14888983 ./netpoll                    14061587 Nov 30 21:33  1.763  0.000  0.000  0.000"

delta=$(compute_cpu_delta 14888983 "$good1" "$good2")
if [ $? -eq 0 ] && [ "$delta" = "1.731" ]; then
	ok "cpu parser accepts valid pidin times (delta=$delta)"
else
	fail "cpu parser rejected valid sample (got '$delta')"
fi

# Adversarial case 1: two-line process-query error
adv1="pidin: unable to query process
No such process"
if out=$(compute_cpu_delta 14888983 "$adv1" "$adv1"); then
	fail "cpu parser accepted process-query error (got '$out')"
else
	ok "cpu parser rejects process-query error"
fi

# Adversarial case 2: header followed by non-numeric CPU data
adv2="header pid utime stime
not numeric CPU data"
if out=$(compute_cpu_delta 14888983 "$adv2" "$adv2"); then
	fail "cpu parser accepted non-numeric data (got '$out')"
else
	ok "cpu parser rejects non-numeric CPU data"
fi

# Adversarial case 3: wrong PID on matching header
adv3="pid name sid start time utime stime cutime cstime
123 netpoll 0 0 0 0 0 0 0"
if out=$(compute_cpu_delta 14888983 "$adv3" "$adv3"); then
	fail "cpu parser accepted mismatched PID (got '$out')"
else
	ok "cpu parser rejects mismatched PID"
fi

# Adversarial case 4: decreasing CPU counter
if out=$(compute_cpu_delta 14888983 "$good2" "$good1"); then
	fail "cpu parser accepted decreasing counter (got '$out')"
else
	ok "cpu parser rejects decreasing CPU counter"
fi

# 2. Watchdog (run-guest.sh) contract tests on QNX
t0=$(date +%s)
out=$(./run-guest.sh 5 sh -c 'exit 0')
rc=$?
t1=$(date +%s)
dt=$((t1 - t0))
if [ "$rc" -eq 0 ] && [ "$dt" -le 2 ]; then
	ok "run-guest immediate exit 0 completes promptly (${dt}s)"
else
	fail "run-guest immediate exit 0 (rc=$rc, dt=${dt}s, out='$out')"
fi

out=$(./run-guest.sh 5 sh -c 'exit 7')
rc=$?
if [ "$rc" -eq 7 ]; then
	ok "run-guest preserves exit 7"
else
	fail "run-guest exit 7 (rc=$rc)"
fi

out=$(./run-guest.sh 1 sh -c 'sleep 10')
rc=$?
if [ "$rc" -eq 137 ]; then
	ok "run-guest genuine timeout returns 137"
else
	fail "run-guest genuine timeout (rc=$rc)"
fi

out=$(./run-guest.sh 1 sh -c 'sleep 25 & wait')
rc=$?
sleep 1
leftovers=$(pidin -F "%a %N %A" | grep -E "sleep 25|timeout -s KILL" | grep -v grep)
if [ "$rc" -eq 137 ] && [ -z "$leftovers" ]; then
	ok "run-guest kills descendant process tree with no surviving sleep/timeout"
else
	fail "run-guest descendant cleanup (rc=$rc, leftovers='$leftovers')"
fi

echo "harness-negative: $failures failure(s)"
exit "$failures"
