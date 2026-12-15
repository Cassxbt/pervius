# Shared by demo.sh and policy-demo.sh, which source it. A run lives in its
# own directory (run-demo.sh makes one) and starts its programs by their
# paths there, so they carry names no process outside the run has. Each one
# it starts is recorded with its pid, name, session and start time, and is
# signalled only while all four still match. Anything else is reported,
# never signalled. On QNX a background job's $! is the shell that spawns
# the program, not the program, so programs are found by name.

run=$(cd "$(dirname "$0")" && pwd)
cd "$run" || exit 2
# pidin shows the last 80 characters of a name; a longer one could not be
# told apart, so the run's programs would not be found.
[ ${#run} -le 68 ] || { echo "INCOMPLETE the run directory's path is too long for pidin to show (${#run} > 68 characters)"; exit 2; }
pids="$run/pids"
fails=0
touch "$pids"

say() { echo; echo "== $*"; }
ok() { echo "ok   $*"; }
bad() { echo "FAIL $*"; fails=$((fails + 1)); }
die() { echo "INCOMPLETE $*"; exit 2; }

identity() { # pid: its pid, full name, session and start time
	n=$(pidin -p "$1" -f an 2>/dev/null | awk -v p="$1" '$1 == p { print $2 }')
	t=$(pidin -p "$1" times 2>/dev/null | awk -v p="$1" '$1 == p { print $3, $4, $5, $6 }')
	[ -n "$n" ] && [ -n "$t" ] && echo "$1 $n $t"
}

me=$(identity $$)
session=$(echo "$me" | awk '{ print $3 }')
[ -n "$session" ] || die "cannot read this shell's session"

running() { # name: pids of this run's program name in this run's session
	for p in $(pidin -f an | awk -v n="${run#/}/$1" '$2 == n { print $1 }'); do
		[ "$(identity "$p" | awk '{ print $3 }')" = "$session" ] && echo "$p"
	done
}

owned() { # pid: true if this run recorded pid and it is still that process
	id=$(identity "$1")
	[ -n "$id" ] && grep -qxF "$id" "$pids"
}

start() { # name command...: start this run's program name and print its pid
	name=$1
	shift
	[ -e "$run/stopped" ] && return 1
	before=$(running "$name")
	"$@" >> "$run/$name.log" 2>&1 &
	# The shell can show a short-lived process of that name while it starts
	# the program, so a pid is taken only once it is the one new process of
	# that name and has held for three looks in a row. Anything else is
	# reported, not adopted.
	last=
	seen=0
	i=0
	while [ $i -lt 100 ]; do
		new=$(running "$name" | grep -vxF "${before:-none}")
		if [ -n "$new" ] && [ "$(echo "$new" | wc -l)" -eq 1 ] && [ "$new" = "$last" ]; then
			seen=$((seen + 1))
		else
			seen=0
		fi
		last=$new
		if [ $seen -ge 2 ]; then
			id=$(identity "$new")
			[ -n "$id" ] || break
			echo "$id" >> "$pids"
			echo "$new"
			return 0
		fi
		sleep 0.1
		i=$((i + 1))
	done
	echo "$name: expected one new process of this run, found: $(echo $new)" >&2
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

names="sensor gosensor bridge mochi watch sensorctl"

strays() { # this run's programs still running that it never recorded
	for n in $names; do
		for p in $(running "$n"); do
			grep -q "^$p " "$pids" || echo "$p $n"
		done
	done
}

cleanup() { # stop every recorded process that is still the one recorded
	trap - EXIT HUP INT TERM PIPE
	cleanup_rc=0
	while read -r p rest; do
		owned "$p" || continue
		kill -9 "$p" 2>/dev/null
		i=0
		while owned "$p" && [ $i -lt 30 ]; do
			sleep 0.1
			i=$((i + 1))
		done
		if owned "$p"; then
			echo "cleanup: pid $p did not stop" >&2
			cleanup_rc=2
		fi
	done < "$pids" || return 2
	return "$cleanup_rc"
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
	# The run's programs are in its session, not this one.
	session=$(echo "$id" | awk '{ print $3 }')
	if [ -n "$id" ] && [ "$(identity "$p")" = "$id" ]; then
		kill -TERM "$p" 2>/dev/null
		end=$((SECONDS + 30))
		while kill -0 "$p" 2>/dev/null && [ $SECONDS -lt $end ]; do
			sleep 0.1
		done
		[ "$(identity "$p")" = "$id" ] && kill -KILL "$p" 2>/dev/null
	fi
	cleanup || die "could not stop every recorded process"
	s=$(strays)
	[ -z "$s" ] || { echo "stop: left running, not recorded: $(echo $s)"; exit 2; }
	exit 0
fi
[ -s "$pids" ] && die "this directory already holds a run; use a new one"
echo "$me" > "$run/demo.pid.new" && mv "$run/demo.pid.new" "$run/demo.pid"
# A stop that came before demo.pid was written must still end the run.
[ -e "$run/stopped" ] && die "this run was stopped before it began"

trap cleanup EXIT
trap 'cleanup; exit 129' HUP
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM
trap 'cleanup; exit 141' PIPE

# Refuse to run beside another sensor service or broker: this run could
# not tell their traffic from its own.
[ -e /dev/name/local/pervius-sensor ] && die "another pervius-sensor service is running"
probe=$(timeout 5 "$run/watch" -for 0s 2>&1) && die "another MQTT broker is listening on 127.0.0.1:1883"
case "$probe" in
*"connect: connection refused"*) ;;
*) die "something else is listening on 127.0.0.1:1883: $probe" ;;
esac

reads=0 # native reads this run has made of the service
reader="$run/sensorctl" # how this run reads the service; the policy demo needs a permitted type

sensor_state() { # pid setpoint: one native read from the service with pid, showing setpoint
	reads=$((reads + 1))
	# Bounded: a native read of a hung service would wait for it.
	out=$(timeout 3 $reader) || return 1
	echo "$out" | awk -v pid="$1" -v sp="$2" '
		NF == 10 && $1 == "seq" && $3 == "pid" && $4 == pid && $8 == "setpoint" && $9 == sp && $10 == "C" { found++ }
		END { exit !(NR == 1 && found == 1) }'
}

wait_state() { # pid setpoint what: retry the native read for up to 10 s
	end=$((SECONDS + 10))
	while [ $SECONDS -lt $end ]; do
		if sensor_state "$1" "$2"; then
			ok "$3: $out"
			return
		fi
		sleep 0.2
	done
	bad "$3: expected pid $1 with setpoint $2, got: ${out:-nothing}"
}

watch_ok() { # seconds what: watch, and require steady readings with nothing missing or repeated
	out=$(timeout $(($1 + 15)) "$run/watch" -for ${1}s) || { echo "$out"; bad "$2: watch failed"; return; }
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
	cleanup || die "could not stop every recorded process"
	echo
	if [ $fails -eq 0 ]; then echo "$1 PASSED"; exit 0; fi
	echo "$1 FAILED: $fails"
	exit 1
}
