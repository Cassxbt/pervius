#!/bin/sh
# Runs on a QNX target built with vm/make-image.sh --secpol=secure, from a
# directory holding the demo's programs. The sensor runs as sensor_t and the
# bridge as bridge_t, which the policy lets connect to the sensor. The same
# clients, started as intruder_t or as the login user, must be refused,
# while the bridge's readings carry on. Exits 1 if any check fails.
cd "$(dirname "$0")" || exit 1
fails=0
say() { echo; echo "== $*"; }
ok() { echo "ok   $*"; }
bad() { echo "FAIL $*"; fails=$((fails + 1)); }

old=$(pidin -f an | awk '$2 ~ /(^|\/)(bridge|sensor|gosensor|mochi)$/ { print $1 }')
[ -n "$old" ] && kill -9 $old
rm -f *.log
sleep 1

say "start Mochi, the sensor as sensor_t and the bridge as bridge_t"
nohup ./mochi > mochi.log 2>&1 &
nohup on -T sensor_t ./sensor > sensor.log 2>&1 &
sleep 1
nohup on -T bridge_t ./bridge > bridge.log 2>&1 &
sleep 3
pidin -f a_n | grep -E "sensor|bridge|mochi"
pidin -f a_n | grep -q "sensor_t .*sensor" && pidin -f a_n | grep -q "bridge_t .*bridge" &&
	ok "the service and the bridge run with their types" || bad "types not applied"

say "allowed: a client as bridge_t"
on -T bridge_t ./sensorctl 2 && ok "bridge_t may connect to the sensor" || bad "bridge_t was refused"

say "denied: the same client as intruder_t, and as the login user"
out=$(on -T intruder_t ./sensorctl 2>&1)
echo "$out"
case "$out" in *"not permitted"*) ok "intruder_t is refused" ;; *) bad "intruder_t was not refused" ;; esac
out=$(./sensorctl 2>&1)
echo "$out"
case "$out" in *"not permitted"*) ok "the login user is refused" ;; *) bad "the login user was not refused" ;; esac
out=$(on -T intruder_t ./sensorctl set 99000 2>&1)
echo "$out"
case "$out" in *"not permitted"*) ok "intruder_t cannot change the setpoint" ;; *) bad "intruder_t changed the setpoint" ;; esac

say "denied: the Go bridge itself, started as intruder_t"
on -T intruder_t ./bridge > intruder.log 2>&1 &
sleep 3
kill $! 2>/dev/null
grep -m1 "operation not permitted" intruder.log && ok "the Go client gets EPERM from msg.Dial" || bad "the Go bridge as intruder_t was not refused"

say "the allowed bridge carried on throughout"
out=$(./watch -for 3s)
echo "$out"
case "$out" in
*" 0 readings"*) bad "no readings" ;;
*"setpoint 20.00 C"*"missing 0, repeated 0"* | *"missing 0, repeated 0"*"setpoint 20.00 C"*) ok "readings flow, nothing missing or repeated, setpoint unchanged" ;;
*) bad "readings missing, repeated or setpoint changed" ;;
esac

old=$(pidin -f an | awk '$2 ~ /(^|\/)(bridge|sensor|mochi)$/ { print $1 }')
[ -n "$old" ] && kill $old
echo
if [ $fails -eq 0 ]; then echo "POLICY DEMO PASSED"; else echo "POLICY DEMO FAILED: $fails"; exit 1; fi
