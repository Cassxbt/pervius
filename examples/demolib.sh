# Shared by demo.sh and policy-demo.sh, which source it. A run lives in its
# own directory (run-demo.sh makes one) and signals only the processes it
# started: each is found by name when it appears, recorded in $run/pids, and
# checked again by pid and name before it is signalled. On QNX a background
# job's $! is the shell that spawns the program, not the program.

run=$(cd "$(dirname "$0")" && pwd)
cd "$run" || exit 2
pids="$run/pids"
fails=0
touch "$pids"

say() { echo; echo "== $*"; }
ok() { echo "ok   $*"; }
bad() { echo "FAIL $*"; fails=$((fails + 1)); }
die() { echo "INCOMPLETE $*"; exit 2; }

running() { # name: pids of processes named ./name
	pidin -f an | awk -v n="./$1" '$2 == n { print $1 }'
}

owned() { # pid: true if this run started pid and it is still that program
	n=$(awk -v p="$1" '$1 == p { print $2 }' "$pids")
	[ -n "$n" ] && running "$n" | grep -qx "$1"
}

start() { # name command...: start a program of ours and print its pid
	name=$1
	shift
	[ -e "$run/stopped" ] && return 1
	before=$(running "$name")
	"$@" >> "$run/$name.log" 2>&1 &
	# The shell can show a short-lived process of that name while it starts
	# the program, so take the new pid only once it is the only one and has
	# held for three looks in a row.
	last=
	seen=0
	i=0
	while [ $i -lt 100 ]; do
		new=$(running "$name" | grep -vxF "$before")
		if [ -n "$new" ] && [ "$(echo "$new" | wc -l)" -eq 1 ] && [ "$new" = "$last" ]; then
			seen=$((seen + 1))
		else
			seen=0
		fi
		last=$new
		if [ $seen -ge 2 ]; then
			echo "$new $name" >> "$pids"
			echo "$new"
			return 0
		fi
		sleep 0.1
		i=$((i + 1))
	done
	# Whatever did appear is ours, and goes at cleanup.
	for p in $new; do echo "$p $name" >> "$pids"; done
	echo "$name: expected one new process, found: $(echo $new)" >&2
	tail -3 "$run/$name.log" >&2
	return 1
}

kill_ours() { # pid what: kill a process of ours and confirm it is gone
	if ! owned "$1"; then
		bad "$2 (pid $1) is not running, or not ours"
		return
	fi
	kill -9 "$1" || { bad "could not signal $2 (pid $1)"; return; }
	i=0
	while owned "$1" && [ $i -lt 50 ]; do
		sleep 0.1
		i=$((i + 1))
	done
	if owned "$1"; then bad "$2 (pid $1) still running"; else ok "$2 (pid $1) is gone"; fi
}

names="sensor gosensor bridge mochi" # the long-running programs

strays() { # processes with a demo name that appeared during the run and were never recorded
	for n in $names; do
		for p in $(running "$n"); do
			grep -qx "$p $n" "$run/before" "$pids" 2>/dev/null || echo "$p $n"
		done
	done
}

cleanup() {
	trap - EXIT HUP INT TERM PIPE
	while read -r p n; do
		owned "$p" && kill -9 "$p" 2>/dev/null
	done < "$pids"
	[ -f "$run/before" ] && strays | while read -r p n; do kill -9 "$p" 2>/dev/null; done
}

identity() { # pid: its pid, name, session and start time, to tell it from a later process given the same pid
	pidin -p "$1" times 2>/dev/null | awk -v p="$1" '$1 == p { print $1, $2, $3, $4, $5, $6 }'
}

# "stop" ends a run in this directory, as run-demo.sh does when it is
# interrupted or loses the guest. The run may still be going, or about to
# start: the stopped mark keeps it from starting anything, the run itself is
# stopped so its traps clean up what it started, and then whatever it
# recorded is stopped here too.
if [ "${1:-}" = stop ]; then
	: > "$run/stopped"
	id=$(cat "$run/demo.pid" 2>/dev/null)
	p=${id%% *}
	if [ -n "$id" ] && [ "$(identity "$p")" = "$id" ]; then
		kill -TERM "$p" 2>/dev/null
		end=$((SECONDS + 30))
		while kill -0 "$p" 2>/dev/null && [ $SECONDS -lt $end ]; do
			sleep 0.1
		done
		[ "$(identity "$p")" = "$id" ] && kill -KILL "$p" 2>/dev/null
	fi
	cleanup
	exit 0
fi
[ -e "$run/stopped" ] && die "this run was stopped before it began"
[ -s "$pids" ] && die "this directory already holds a run; use a new one"
identity $$ > "$run/demo.pid.new" && mv "$run/demo.pid.new" "$run/demo.pid"
# What was running before: never ours, never signalled. Written whole, so a
# stop never reads half of it.
for n in $names; do
	for p in $(running "$n"); do echo "$p $n"; done
done > "$run/before.new" && mv "$run/before.new" "$run/before"

trap cleanup EXIT
trap 'cleanup; exit 129' HUP
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM
trap 'cleanup; exit 141' PIPE

# Refuse to run beside another sensor service or broker: this run could
# not tell their traffic from its own.
[ -e /dev/name/local/pervius-sensor ] && die "another pervius-sensor service is running"
./watch -for 0s > /dev/null 2>&1 && die "another MQTT broker is listening on 127.0.0.1:1883"

reads=0 # native reads this run has made of the service
reader=./sensorctl # how this run reads the service; the policy demo needs a permitted type

sensor_state() { # pid setpoint: one native read from the service with pid, showing setpoint
	reads=$((reads + 1))
	out=$($reader) || return 1
	echo "$out" | awk -v pid="$1" -v sp="$2" '
		NF == 10 && $1 == "seq" && $3 == "pid" && $4 == pid && $8 == "setpoint" && $9 == sp && $10 == "C" { found++ }
		END { exit !(NR == 1 && found == 1) }'
}

wait_state() { # pid setpoint what: retry the native read for up to 5 s
	i=0
	while [ $i -lt 25 ]; do
		if sensor_state "$1" "$2"; then
			ok "$3: $out"
			return
		fi
		sleep 0.2
		i=$((i + 1))
	done
	bad "$3: expected pid $1 with setpoint $2, got: ${out:-nothing}"
}

watch_ok() { # seconds what: watch, and require steady readings with nothing missing or repeated
	out=$(./watch -for ${1}s) || { echo "$out"; bad "$2: watch failed"; return; }
	echo "$out"
	n=$(echo "$out" | sed -n 's/^watch: \([0-9]*\) readings.*/\1/p')
	if [ "${n:-0}" -lt $(($1 * 3)) ]; then bad "$2: only ${n:-0} readings"; return; fi
	case "$out" in
	*"missing 0, repeated 0"*) ok "$2" ;;
	*) bad "$2: readings missing or repeated" ;;
	esac
}

finish() { # name
	s=$(strays)
	[ -z "$s" ] || bad "processes this run started but did not record: $(echo $s)"
	cleanup
	echo
	if [ $fails -eq 0 ]; then echo "$1 PASSED"; exit 0; fi
	echo "$1 FAILED: $fails"
	exit 1
}
