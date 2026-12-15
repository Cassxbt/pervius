#!/bin/sh
# Runs on a QNX target built with vm/make-image.sh --secpol=secure, from a
# directory of its own holding the demo's programs (examples/run-demo.sh
# --policy makes one). The sensor runs as sensor_t and the bridge as
# bridge_t, which the policy lets connect to the sensor's channel. The same
# client, with the same request, is allowed as bridge_t and refused with
# EPERM as intruder_t or as the login user, and the sensor's own state shows
# each refused write had no effect. An observer subscribed throughout must
# end cleanly having seen the allowed bridge's readings carry on, with the
# only gaps in the sensor's numbering being this run's permitted native
# reads. Exits 0 if every check passes, 1 if any fails, and 2 if the run
# could not start.
. "$(dirname "$0")/demolib.sh"
reader="on -T bridge_t $run/sensorctl"
denied="sensorctl: name_open pervius-sensor: Operation not permitted"

type_of() { # pid
	pidin -f a_n | awk -v p="$1" '$1 == p { print $2 }'
}

as() { # type command...: run a native client as type, bounded
	type=$1
	shift
	timeout 5 on -T "$type" "$@"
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
mochi=$(start mochi "$run/mochi") || die "Mochi did not start"
sensor=$(start sensor on -T sensor_t "$run/sensor") || die "the sensor did not start"
sleep 1
bridge=$(start bridge on -T bridge_t "$run/bridge") || die "the bridge did not start"
echo "mochi $mochi, sensor $sensor, bridge $bridge"
sleep 3
[ "$(type_of "$sensor")" = sensor_t ] && [ "$(type_of "$bridge")" = bridge_t ] &&
	ok "the service runs as sensor_t and the bridge as bridge_t" || die "types not applied: $(type_of "$sensor") $(type_of "$bridge")"

say "an observer subscribes for the whole comparison"
# Its exit status is kept: a summary line alone does not mean it succeeded.
rm -f observer.log observer.status
observer=$(start watch sh -c '"$0" -for 16s > "$1/observer.log" 2>&1; echo $? > "$1/observer.status"' "$run/watch" "$run") ||
	die "the observer did not start"
end=$((SECONDS + 10))
until grep -qx "watch: subscribed" observer.log 2>/dev/null || [ $SECONDS -ge $end ]; do
	sleep 0.1
done
grep -qx "watch: subscribed" observer.log 2>/dev/null || die "the observer did not subscribe"

say "allowed: the client as bridge_t reads, and sets 25 C"
out=$(as bridge_t "$run/sensorctl" 2) && [ "$(echo "$out" | grep -c "pid $sensor ")" -eq 2 ] &&
	ok "bridge_t reads the service" || bad "bridge_t could not read: $out"
reads=$((reads + 2))
echo "$out"
as bridge_t "$run/sensorctl" set 25000 && ok "bridge_t sets 25 C" || bad "bridge_t could not set 25 C"
wait_state "$sensor" 25.000 "the service has the allowed setpoint"

say "denied: the same client as intruder_t, and as the login user"
refused "intruder_t setting 99 C" as intruder_t "$run/sensorctl" set 99000
refused "intruder_t reading" as intruder_t "$run/sensorctl"
refused "the login user reading" timeout 5 "$run/sensorctl"
wait_state "$sensor" 25.000 "the refused write left the setpoint at 25 C"

say "allowed: the same 99 C request as bridge_t"
as bridge_t "$run/sensorctl" set 99000 && ok "bridge_t sets 99 C" || bad "bridge_t could not set 99 C"
wait_state "$sensor" 99.000 "the service has the setpoint only the allowed type could set"

say "denied: the Go bridge itself, started as intruder_t"
intruder=$(start bridge on -T intruder_t "$run/bridge") || die "the intruder bridge did not start"
end=$((SECONDS + 5))
until grep -qF "msg: dial pervius-sensor: operation not permitted" bridge.log || [ $SECONDS -ge $end ]; do
	sleep 0.2
done
grep -qF "msg: dial pervius-sensor: operation not permitted" bridge.log &&
	ok "the Go client gets EPERM from msg.Dial" || bad "the Go bridge as intruder_t was not refused"
[ "$(type_of "$intruder")" = intruder_t ] || bad "the intruder bridge did not run as intruder_t"
kill_ours "$intruder" "the intruder bridge"

say "allowed again: bridge_t still reads"
wait_state "$sensor" 99.000 "bridge_t reads the service after the refusals"

say "what the observer saw"
end=$((SECONDS + 30))
until [ -s observer.status ] || [ $SECONDS -ge $end ]; do
	sleep 0.2
done
if [ ! -s observer.status ]; then
	kill_ours "$observer" "the observer, overdue"
	bad "the observer did not finish within its time"
fi
cat observer.log
status=$(cat observer.status 2>/dev/null)
summary=$(grep -c "^watch: [0-9]* readings" observer.log)
n=$(sed -n 's/^watch: \([0-9]*\) readings.*/\1/p' observer.log)
missing=$(sed -n 's/^watch: .*, missing \([0-9]*\), repeated.*/\1/p' observer.log)
[ "$status" = 0 ] && [ "$summary" -eq 1 ] && ! grep -q "malformed" observer.log &&
	ok "the observer ended cleanly with one summary" || bad "the observer failed: exit ${status:-none}, $summary summaries"
case "$(cat observer.log)" in
*"service pids [$sensor]"*"repeated 0"*) ;;
*) bad "the observer saw another service or repeated readings" ;;
esac
[ "${n:-0}" -ge 45 ] && ok "the allowed bridge published $n readings in 16 s" || bad "only ${n:-0} readings in 16 s"
[ "${missing:-x}" = "$reads" ] &&
	ok "every gap in the stream ($missing) is one of this run's $reads permitted native reads" ||
	bad "gaps in the stream (${missing:-?}) differ from this run's permitted native reads ($reads)"

finish "POLICY DEMO"
