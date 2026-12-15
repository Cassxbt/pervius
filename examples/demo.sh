#!/bin/sh
# Runs on the QNX target, from a directory of its own holding sensor,
# sensorctl, gosensor, bridge, watch and mochi (examples/run-demo.sh makes
# one). Starts Mochi, the native C sensor service and the Go bridge, then
# breaks each in turn and checks, by process id, that it is gone, that its
# replacement is running, and that the others carry on. The native client
# reads the service's state directly, so a log line or an acknowledgement
# never stands in for it. Exits 0 if every check passes, 1 if any fails,
# and 2 if the run could not start.
. "$(dirname "$0")/demolib.sh"

say "start Mochi MQTT (unmodified), the C sensor service and the Go bridge"
mochi=$(start mochi "$run/mochi") || die "Mochi did not start"
if ! sensor=$(start sensor "$run/sensor"); then
	grep -q "Permission denied\|not permitted" sensor.log &&
		die "this image enforces a security policy, which refuses the login user: run examples/run-demo.sh --policy on it"
	die "the sensor did not start"
fi
sleep 1
bridge=$(start bridge "$run/bridge") || die "the bridge did not start"
echo "mochi $mochi, sensor $sensor, bridge $bridge"
sleep 2
watch_ok 3 "readings flow from the C service through the bridge and MQTT"

say "set the setpoint to 30 C over MQTT; the bridge sends it to the C service"
timeout 15 "$run/watch" -for 1s -set 30000 > /dev/null || bad "could not publish the setpoint"
wait_state "$sensor" 30.000 "the C service reports the new setpoint"

say "the C service stops answering for 5 s (SIGUSR1, a pause before its next receive); a setpoint of 26 C arrives meanwhile"
owned "$sensor" && kill -USR1 "$sensor" || bad "could not signal the sensor"
sleep 1
timeout 15 "$run/watch" -for 1s -set 26000 > /dev/null || bad "could not publish the setpoint"
sleep 6
n=$(grep -c "timed out" bridge.log)
[ "${n:-0}" -gt 0 ] && ok "the bridge timed out $n times instead of hanging" || bad "no timeouts seen"
watch_ok 2 "readings resume after the pause"
wait_state "$sensor" 26.000 "the setpoint sent during the pause reached the C service"

say "kill the C service; start the Go implementation of the same service"
kill_ours "$sensor" "C sensor service"
gosensor=$(start gosensor "$run/gosensor") || die "the Go service did not start"
echo "gosensor $gosensor"
i=0
until grep -q "service restarted: pid $sensor -> $gosensor" bridge.log || [ $i -ge 25 ]; do
	sleep 0.2
	i=$((i + 1))
done
grep -q "service restarted: pid $sensor -> $gosensor" bridge.log && ok "the bridge reconnected to the new service" || bad "no reconnect to pid $gosensor"
wait_state "$gosensor" 26.000 "the native client reads the restored setpoint from the Go service"
watch_ok 3 "readings flow from the Go service"

say "kill the bridge; the service keeps serving other clients"
kill_ours "$bridge" "bridge"
out=$(timeout 5 "$run/sensorctl" 3) && [ "$(echo "$out" | grep -c "pid $gosensor ")" -eq 3 ] &&
	ok "the C client reads from the Go service with the bridge gone" || bad "the service stopped serving: $out"
echo "$out"
bridge=$(start bridge "$run/bridge") || die "the bridge did not restart"
echo "bridge $bridge"
sleep 3
watch_ok 3 "readings flow through the new bridge"

say "kill Mochi; start it again"
kill_ours "$mochi" "Mochi"
sleep 2
mochi=$(start mochi "$run/mochi") || die "Mochi did not restart"
echo "mochi $mochi"
sleep 4
grep -q "lost tcp" bridge.log && ok "the bridge saw the broker go" || bad "the bridge did not notice the broker"
watch_ok 3 "readings flow through the restarted broker"

say "stop everything"
owned "$bridge" && kill "$bridge"
sleep 1
tail -1 bridge.log
finish DEMO
