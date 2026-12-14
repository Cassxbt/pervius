#!/bin/sh
# Runs on a QNX target built with vm/make-image.sh --secpol=secure, from a
# directory of its own holding the demo's programs (examples/run-demo.sh
# --policy makes one). The sensor runs as sensor_t and the bridge as
# bridge_t, which the policy lets connect to the sensor's channel. The same
# client, started as intruder_t or as the login user, must be refused with
# EPERM, and refused requests must never reach the service: an observer
# subscribed throughout counts every reading the allowed bridge publishes,
# and the sensor numbers each request it answers, so the gaps it sees must
# equal the native reads this run made. Exits 0 if every check passes, 1
# if any fails, and 2 if the run could not start.
. "$(dirname "$0")/demolib.sh"
reader="on -T bridge_t ./sensorctl"
denied="sensorctl: name_open pervius-sensor: Operation not permitted"

type_of() { # pid
	pidin -f a_n | awk -v p="$1" '$1 == p { print $2 }'
}

refused() { # what command...: the command must fail with exactly the EPERM message
	what=$1
	shift
	if out=$("$@" 2>&1); then
		bad "$what was allowed: $out"
	elif [ "$out" = "$denied" ]; then
		ok "$what is refused: $out"
	else
		bad "$what failed for another reason: $out"
	fi
}

say "start Mochi, the sensor as sensor_t and the bridge as bridge_t"
mochi=$(start mochi ./mochi) || die "Mochi did not start"
sensor=$(start sensor on -T sensor_t ./sensor) || die "the sensor did not start"
sleep 1
bridge=$(start bridge on -T bridge_t ./bridge) || die "the bridge did not start"
echo "mochi $mochi, sensor $sensor, bridge $bridge"
sleep 3
[ "$(type_of "$sensor")" = sensor_t ] && [ "$(type_of "$bridge")" = bridge_t ] &&
	ok "the service runs as sensor_t and the bridge as bridge_t" || die "types not applied: $(type_of "$sensor") $(type_of "$bridge")"

say "an observer subscribes for the whole comparison"
./watch -for 16s > observer.log 2>&1 &
sleep 1

say "allowed: the client as bridge_t reads, and sets 25 C"
out=$(on -T bridge_t ./sensorctl 2) && [ "$(echo "$out" | grep -c "pid $sensor ")" -eq 2 ] &&
	ok "bridge_t reads the service" || bad "bridge_t could not read: $out"
reads=$((reads + 2))
echo "$out"
on -T bridge_t ./sensorctl set 25000 && ok "bridge_t sets the setpoint" || bad "bridge_t could not set the setpoint"
wait_state "$sensor" 25.000 "the service has the allowed setpoint"

say "denied: the same client as intruder_t, and as the login user"
refused "intruder_t setting 99 C" on -T intruder_t ./sensorctl set 99000
refused "intruder_t reading" on -T intruder_t ./sensorctl
refused "the login user reading" ./sensorctl
wait_state "$sensor" 25.000 "the refused write left the setpoint at 25 C"

say "denied: the Go bridge itself, started as intruder_t"
intruder=$(start bridge on -T intruder_t ./bridge) || die "the intruder bridge did not start"
i=0
until grep -qF "msg: dial pervius-sensor: operation not permitted" bridge.log || [ $i -ge 25 ]; do
	sleep 0.2
	i=$((i + 1))
done
grep -qF "msg: dial pervius-sensor: operation not permitted" bridge.log &&
	ok "the Go client gets EPERM from msg.Dial" || bad "the Go bridge as intruder_t was not refused"
[ "$(type_of "$intruder")" = intruder_t ] || bad "the intruder bridge did not run as intruder_t"
kill_ours "$intruder" "the intruder bridge"

say "allowed again: bridge_t still reads"
wait_state "$sensor" 25.000 "bridge_t reads the service after the refusals"

say "what the observer saw"
i=0
while ! grep -q "^watch:" observer.log && [ $i -lt 100 ]; do
	sleep 0.2
	i=$((i + 1))
done
cat observer.log
n=$(sed -n 's/^watch: \([0-9]*\) readings.*/\1/p' observer.log)
missing=$(sed -n 's/.*, missing \([0-9]*\), repeated.*/\1/p' observer.log)
case "$(cat observer.log)" in
*"service pids [$sensor]"*"repeated 0"*) ;;
*) bad "the observer saw another service or repeated readings" ;;
esac
[ "${n:-0}" -ge 45 ] && ok "the allowed bridge published $n readings in 16 s" || bad "only ${n:-0} readings in 16 s"
[ "${missing:-x}" = "$reads" ] &&
	ok "the gaps in the stream ($missing) are exactly this run's $reads native reads: no refused request reached the service" ||
	bad "gaps in the stream (${missing:-?}) differ from this run's native reads ($reads)"

finish "POLICY DEMO"
