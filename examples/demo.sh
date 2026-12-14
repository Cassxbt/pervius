#!/bin/sh
# Runs on the QNX target, from a directory holding sensor, sensorctl,
# gosensor, bridge, watch and mochi (examples/run-demo.sh puts them there).
# Starts Mochi, the native C sensor service and the Go bridge, then breaks
# each in turn and checks, by process id, that it is gone and that the
# others carry on. Exits 1 if any check fails.
cd "$(dirname "$0")" || exit 1
fails=0
say() { echo; echo "== $*"; }
ok() { echo "ok   $*"; }
bad() { echo "FAIL $*"; fails=$((fails + 1)); }
start() { # name args...: start a program in the background and print its pid
	n=$1; shift
	nohup ./$n "$@" >> $n.log 2>&1 &
	echo $!
}
gone() { # pid name: kill -9, then confirm the process no longer exists
	kill -9 $1
	sleep 1
	if kill -0 $1 2>/dev/null; then bad "$2 (pid $1) still running"; else ok "$2 (pid $1) is gone"; fi
}
watch_ok() { # seconds what: watch, and require steady readings with nothing missing or repeated
	out=$(./watch -for ${1}s)
	echo "$out"
	n=$(echo "$out" | sed -n 's/^watch: \([0-9]*\) readings.*/\1/p')
	if [ "${n:-0}" -lt $(($1 * 3)) ]; then bad "$2: only ${n:-0} readings"; return; fi
	case "$out" in
	*"missing 0, repeated 0"*) ok "$2" ;;
	*) bad "$2: readings missing or repeated" ;;
	esac
}

# Stop any earlier run: processes started as ./name, which slay does not match.
old=$(pidin -f an | awk '$2 ~ /(^|\/)(bridge|sensor|gosensor|mochi)$/ { print $1 }')
[ -n "$old" ] && kill -9 $old
rm -f *.log
sleep 1

say "start Mochi MQTT (unmodified), the C sensor service and the Go bridge"
mochi=$(start mochi); sensor=$(start sensor); sleep 1; bridge=$(start bridge)
echo "mochi $mochi, sensor $sensor, bridge $bridge"
sleep 2
watch_ok 3 "readings flow from the C service through the bridge and MQTT"

say "set the setpoint to 30 C over MQTT; the bridge sends it to the C service"
./watch -for 4s -set 30000
./sensorctl | grep -q "setpoint 30.000" && ok "the service has the new setpoint" || bad "setpoint not applied"

say "the C service hangs for 5 s (SIGUSR1); a new setpoint of 26 C arrives meanwhile"
kill -USR1 $sensor
sleep 1
./watch -for 1s -set 26000 > /dev/null
sleep 6
n=$(grep -c "timed out" bridge.log)
[ "$n" -gt 0 ] && ok "the bridge timed out $n times instead of hanging" || bad "no timeouts seen"
watch_ok 2 "readings resume after the hang"
./sensorctl | grep -q "setpoint 26.000" && ok "the setpoint sent during the hang reached the service" || bad "the setpoint sent during the hang was lost"

say "kill the C service; start the Go implementation of the same service"
gone $sensor "C sensor service"
gosensor=$(start gosensor)
echo "gosensor $gosensor"
sleep 3
grep -q "service restarted: pid $sensor -> $gosensor" bridge.log && ok "the bridge reconnected to the new service" || bad "no reconnect to pid $gosensor"
grep -q "setpoint 26000 restored" bridge.log && ok "the bridge restored the setpoint" || bad "setpoint not restored"
watch_ok 3 "readings flow from the Go service"

say "kill the bridge; the service keeps serving other clients"
gone $bridge "bridge"
./sensorctl 3 && ok "the C client reads from the Go service with the bridge gone" || bad "service stopped serving"
bridge=$(start bridge)
echo "bridge $bridge"
sleep 3
watch_ok 3 "readings flow through the new bridge"

say "kill Mochi; restart it"
gone $mochi "Mochi"
sleep 2
mochi=$(start mochi)
echo "mochi $mochi"
sleep 4
grep -q "lost tcp" bridge.log && ok "the bridge saw the broker go" || bad "the bridge did not notice the broker"
watch_ok 3 "readings flow through the restarted broker"

say "stop everything"
for p in $bridge $gosensor $mochi; do kill $p 2>/dev/null; done
sleep 1
tail -1 bridge.log
echo
if [ $fails -eq 0 ]; then echo "DEMO PASSED"; else echo "DEMO FAILED: $fails"; exit 1; fi
