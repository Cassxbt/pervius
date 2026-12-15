# Pervius · Go for QNX 8.0

**Replace a C service without rebuilding its C client.** An industrial gateway team may want Go libraries for telemetry while keeping deployed C tools and timing-critical control in native code. Pervius adds `GOOS=qnx` to Go 1.26.4 and lets Go serve the same QNX name and binary protocol as C.

**[See the swap](evidence/demo.log#L16-L25) · [Check the policy](evidence/policy-secure.log#L14-L25) · [Build on QEMU](#build)**

QNX 8.0 ARM64 in QEMU · simulated sensor · experimental port · [Open-Source Contribution & Ports](#hackathon)

## Verify the demo without an SDK

1. **Follow 26 °C across the swap.** [C process 3739671 stops, then Go process 4812823 answers](evidence/demo.log#L16-L25). The bridge reconnects and reapplies the last setpoint. Each invocation of the [same compiled C client](examples/run-demo.sh#L33-L36) opens a fresh connection.
2. **Stop the bridge.** [With the bridge down](evidence/demo.log#L27-L33), the C client still reads sequences 22, 23 and 24 directly from Go. Both services implement [one contract](examples/sensor/sensor.h) under the QNX name `pervius-sensor`.
3. **Change the client type.** On the [secure image](evidence/policy-secure.log#L14-L32), QNX refuses `intruder_t` at `name_open`. The setpoint stays at 25 °C. The same 99 °C request as `bridge_t` succeeds. On the [open image](evidence/policy-open.log#L16-L20), the forbidden write succeeds and the test correctly fails.

## What the runs establish

| Result | Boundary |
|---|---|
| [Nine timeouts, then successful reads](evidence/demo.log#L11-L16) while recovering from a stalled C service | The timeout bounds waiting for a receiver. After receipt, release depends on the server. |
| [Mochi MQTT v2.7.9](examples/go.mod#L12) built [directly from upstream](examples/run-demo.sh#L33) delivers readings again [after restart](evidence/demo.log#L38-L47) | Five publishes were unconfirmed. Recovery can lose samples. |
| [QNX controls who can open the sensor channel](vm/secpol/policy.txt) | The demo broker accepts setpoints from guest publishers. The bridge sends them with its own permissions. |
| [Nine Go packages](evidence/upstream-tests.log) recorded 909 passes, 26 failures and 38 skips at top level | **Exit 1.** One unexpected DNS case. [Reproduction and revisions](evidence/README.md) · [Limits including `os.Root`](#known-limits-on-qnx) |

## QNX technologies used

The [C client](examples/sensor/sensorctl.c#L30-L56) uses `name_open` and `MsgSend`. The [Go replacement](examples/gosensor/main.go) uses [`msg.Listen` and `Receive`](msg/msg.go). QNX delivers the requests and replies. MQTT carries telemetry on a separate path.

| Mechanism | Where to inspect it |
|---|---|
| Native names, messages, replies and pulses | [QNX bindings](patches/0025-syscall-add-qnx-native-message-passing.patch) and [`MsgInfo`](patches/0027-syscall-add-qnx-MsgInfo.patch) |
| `TimerTimeout` immediately followed by `MsgSend` on the same thread | [One runtime wrapper, two calls](patches/0026-runtime-syscall-send-with-a-timeout-in-one-qnx-call.patch#L89-L128) |
| Channel permissions and process types | [`mkqnximage`](vm/make-image.sh), [policy](vm/secpol/policy.txt) and [`on -T` comparison](examples/policy-demo.sh#L60-L85) |
| QNX threads, semaphores, libraries and linking | [Runtime](patches/0002-runtime-add-qnx-arm64.patch), [linker](patches/0010-cmd-link-link-the-libraries-qnx-dynamic-imports-name.patch) and [`qcc`](scripts/qnx-cc) |

## How it works

- **Patches** (`patches/`) apply to upstream Go 1.26.4 (https://go.googlesource.com/go, tag `go1.26.4`). This repository holds only our changes, never a copy of Go's history.
- **Runtime and `syscall`**: reach QNX through its C library (`libc.so.6`) and `libsocket.so.4`, as Go does on OpenBSD and macOS. Constants and structure layouts are generated from QNX's headers, as for every Go port.
  - Threads are POSIX threads; goroutines park on POSIX semaphores.
  - The network poller uses `poll(2)`.
  - Profiling uses per-thread CPU-time timers.
- **Linking**: Go programs are linked by QNX's `qcc`, so QNX's own startup code runs first.

## Native message passing

QNX services talk by synchronous messages: a client sends, the server receives and replies, and the client stays blocked until it does. Patch 0025 adds the kernel calls to `syscall` (`MsgSend`, `MsgReceive`, `MsgReply`, `MsgError`, pulses, `TimerTimeout`, and the `name_attach` family), and the `msg` package wraps them:

```go
srv, err := msg.Listen("pervius-sensor") // registers /dev/name/local/pervius-sensor
req, err := srv.Receive(buf)              // the sender is blocked until the reply
req.Reply(0, out)

conn, err := msg.Dial("pervius-sensor")
status, err := conn.SendTimeout(request, reply, 500*time.Millisecond)
```

Each message starts with a little-endian `uint16` type of `0x200` or more; QNX uses the lower ones. The server accepts QNX's open message itself and refuses the other low types with `ENOSYS`. A goroutine blocked in `Receive` or `Send` holds one thread, not the scheduler: `tests/g4/msgcheck` keeps 100 of them blocked while timers run. Each costs an OS thread, though: on the test guest 2,500 sends blocked at once worked, and 3,000 failed with "failed to create new OS thread".

`SendTimeout` calls `TimerTimeout` immediately before `MsgSend` on the same OS thread in one runtime wrapper (patch 0026). Separate trips through Go let intervening runtime calls consume the timeout. The calling thread masks asynchronous signals during the send. Synchronous faults remain deliverable. A server can still reply with `EINTR`. A send ends only with the reply, an error, or the timeout. (A program that calls `syscall.Exec` waits until any send in progress returns, indefinitely if it has no timeout.) The timeout bounds the wait for a receiver. After that, QNX leaves it to the server: while a goroutine is in `Receive`, a `msg` server releases a client that gave up with the kernel's reason (`ETIMEDOUT`), after checking with the kernel (`MsgInfo`, patch 0027) that the client really asked, so another client cannot cancel it with a forged notice. A server that has stopped receiving, or ignores the notice, holds the client until it replies. A request that timed out may still have been carried out, so a client that retries should expect that. One call sends once and `msg` never retries; the demo's bridge sends the setpoint again on purpose after a service restart.

The package rejects a second reply to the same request. A closed `Conn` refuses new sends and repeat closes. `Close` does not interrupt a send in progress, and the connection is released when that send returns.

`examples/` puts it to work on the guest:

| Program | Language | Role |
|---|---|---|
| `sensor/sensor.c` | C | A native service: a simulated temperature sensor with a setpoint |
| `gosensor` | Go | The same service, written with `msg.Listen` |
| `sensor/sensorctl.c` | C | A native client of either |
| `bridge` | Go | Reads the sensor with `msg` and publishes to MQTT; sends setpoints from MQTT to the sensor |
| Mochi MQTT v2.7.9 | Go | The broker, built from its own source, unmodified |
| `watch` | Go | Checks the readings that reach MQTT |

`examples/run-demo.sh` builds them, copies them into a new directory on the guest and runs `examples/demo.sh`, which breaks each part in turn and checks the rest by process id: the C service hangs (the bridge times out instead of hanging, and a setpoint sent meanwhile still arrives), is killed and replaced by the Go service (the bridge reconnects and sends the setpoint again, and `sensorctl` then reads it from the Go service itself), the bridge is killed (the service keeps serving the C client), and Mochi is killed and restarted. After each step, `watch` checks that readings reach MQTT steadily with none missing or repeated in its window. Readings are not stored while the service, bridge or broker is down, so outages can interrupt delivery. The bridge counts sequence jumps between reads of the same service and separately counts unconfirmed publishes. These counters cannot reconstruct samples during an outage.

The demo signals only the processes it started, checked by process id and name, refuses to run beside another `pervius-sensor` service or MQTT broker, and stops its processes if interrupted. It fails if the Go service accepts a setpoint without applying it, or if `sensorctl` is missing.

`vm/make-image.sh --secpol=secure` builds an image that enforces `vm/secpol/policy.txt`. There the sensor runs as `sensor_t` and the bridge as `bridge_t`, which may connect to it. `examples/run-demo.sh --policy` checks each process's type, then has `sensorctl` as `bridge_t` read and set 25 C, and the same `sensorctl` refused with `EPERM` when started as `intruder_t` (setting 99 C, then reading) or as the login user, and the Go bridge refused when started as `intruder_t`. After the refused write the client reads back 25 C. The same 99 C request then succeeds as `bridge_t`, and the client reads back 99 C. The refusals happen at `name_open`, and native reads show the refused write had no effect. A `watch` subscribed throughout sees the allowed bridge's readings carry on, and the number of gaps in the sensor's sequence numbers equals the demo's own permitted native reads. On an image built with `--secpol=open`, which enforces nothing, the same script fails, as it should. The policy is `vm/secpol/base.txt` plus the rules QNX's `secpolgenerate` recorded while the system and the demo ran in open mode, with three changes its header lists.

The policy decides which types may open the sensor's channel, and nothing more. Letting the login user start programs as these types is for the demo only. All the demo's processes run as the login user, so they can signal each other: `intruder_t` can kill the sensor. And the bridge acts for anyone who can publish to the broker, which here accepts anyone on the guest, so `intruder_t` can change the setpoint through MQTT. A system would guard the broker with its own authentication and run its clients as different users.

`vm/aarch64` holds one image at a time. To switch, stop the guest (`kill` the `qemu-system-aarch64` process, or `kill %1` in the shell that started it), remove `vm/aarch64`, and build the other. The plain demo needs the default image; on a secure one it stops and says to use `--policy`.

Go is not a hard real-time language: timing-critical work belongs in native QNX processes, and Go serves them.

## Build

Start in the repository root. The walkthrough uses Docker for the VM image on every host. It replaces any existing `qnx-build` container. Check for one before running setup.

Requirements:
- Git, Docker, and a clone of [Pervius](https://github.com/Cassxbt/pervius)
- a QNX Software Development Platform 8.0 licence (the free QNX Everywhere licence works);
- QNX's `qcc`: on Linux, source `qnxsdp-env.sh` and `scripts/qnx-cc` uses it directly; elsewhere, Docker runs it in a container;
- QNX Software Center 2.0.4 for Linux (`qnx-setup-2.0.4-202501021438-linux.run`, from qnx.com with the same login), saved in this folder;
- QEMU, `sshpass` and `jq`;
- Go 1.24.6 or newer to bootstrap.

```
env/setup-container.sh       # the qnx-build container (replaces one of that name)
docker exec -it qnx-build bash "$PWD/qnx-setup-2.0.4-202501021438-linux.run" -- disable-auto-start  # QNX Software Center: accept its licence, Enter for ~/qnx
docker exec -it qnx-build bash "$PWD/env/install-sdp.sh"       # your SDP, with your myQNX login
docker exec -it qnx-build bash "$PWD/env/install-packages.sh"  # its QEMU target package
scripts/fetch-go.sh          # clone Go 1.26.4, apply the patches, build the toolchain
vm/make-image.sh             # QEMU image from your SDP, with QNX's mkqnximage
vm/run-aarch64.sh &          # boot it; ssh is forwarded to 127.0.0.1:2222
vm/ssh.sh --wait && vm/ssh.sh uname -a  # once the guest is up
(cd tests/hello && ../../scripts/pervius build -o hello .)  # a Go program for QNX 8.0 aarch64
scripts/qnx-run tests/hello/hello                           # copy it to the guest and run it
```

Expected output includes `QNX`, `8.0.0`, `aarch64le` and `hello from Go on QNX`. On this default guest run `examples/run-demo.sh` and look for `DEMO PASSED`. The [policy comparison](evidence/README.md) uses separate images.

Tests:
- `tests/g2/check-all.sh` runs the runtime suite on the guest, from a directory holding `run-guest.sh` and the `tests/g2` programs, plus `netpoll-ee2a`, the poller test built with the runtime before its poller fix, as a negative control.
- `tests/g3/sys`, `std` and `edge` check `syscall`, ordinary standard-library use, and the cases real applications stress.
- `tests/g3/mqtt` is an MQTT client for a round trip through Mochi MQTT.
- `tests/g3/rootlimit` shows the `os.Root` limit below.
- `tests/qnx-run/check.sh` checks that `scripts/qnx-run` passes arguments and exit status intact.
- `tests/g4/msgcheck` checks the kernel calls and `msg` together: round trips up to 60,000 bytes, error replies, names, a send timeout, a dead server, pulses, 100 goroutines blocked in `MsgReceive`, 1,000 sends that must all time out under load, a server with a small buffer, and a closed server that takes no one else's messages.
- `msg` has its own tests (`(cd msg && ../scripts/pervius test -c -o /tmp/msg.test .) && scripts/qnx-run /tmp/msg.test`): connection lifetimes, closing while a send is in progress, a server closed while receiving, release with the kernel's reason, a forged unblock, QNX's own messages, and answering once.
- `examples/run-demo.sh` and `examples/run-demo.sh --policy` run the demos above.

The `tests/g2` programs and `tests/g3/sys` and `edge` call unexported functions, so build them with `-ldflags=-checklinkname=0`.

These are our own checks. `tests/upstream/run.sh` builds Go's own package tests, runs them on the guest, and reads the results with `go tool test2json`. With `-x tests/upstream/expected-failures.txt` it allows the tests and subtests listed there to fail, and exits 0 only if every package ran to the end with no other failure and every listed test still failed. Those marked `?` depend on the network or the disk: they may pass, and if they fail they must show the error the list gives. A listed test that fails for a different reason is not detected; the results keep its output. The runner exits 1 on any other result and 2 if a build, copy, run or cleanup did not complete. Run one at a time.

### Go's own package tests on QNX 8.0 (aarch64, QEMU)

| Package | Pass | Fail | Skip | Failures |
|---|---:|---:|---:|---|
| `crypto/rand` | 17 | 0 | 0 | |
| `fmt` | 68 | 0 | 0 | |
| `io` | 72 | 0 | 0 | |
| `path/filepath` | 50 | 0 | 2 | |
| `time` (with `-tags=timetzdata`) | 181 | 0 | 2 | |
| `os/signal` | 17 | 1 | 1 | QNX names SIGTERM "software termination signal" |
| `syscall` | 19 | 2 | 3 | `ReadDirent` is not supported |
| `os` | 224 | 17 | 13 | QNX path behaviour that `os.Root` does not share (13); an `os.Root` descriptor follows its directory's name (1, the security limit below); `PATH_MAX` 1024 (2); whole-second timestamps on `/data` (1) |
| `net` | 261 | 6 | 17 | multicast group listing not supported (2); answers from external DNS (2); a 2 KiB Unix datagram buffer (1); a 2 GiB file does not fit on the guest's disk (1) |

The table counts top-level tests from the nine-package run at `680d97b` (909 passed, 26 failed, 38 skipped). The runner also checks subtests. It exited 1 because `TestLookupNoSuchHost/LookupNS_NODATA/default_resolver` and its parent were unexpected failures. A later focused DNS rerun passed. The original result stands.

`tests/upstream/expected-failures.txt` contains 70 test and subtest names, including 19 conditional entries. It describes the baseline. Actual failures can vary across runs, especially for external DNS and disk-dependent tests.

### Known limits on QNX

- **Directories.** QNX's `fdopendir`, `fchdir` and `*at` calls need a directory opened with `O_DIRECTORY`, and such a descriptor follows the directory's *name*. So reading a directory from `os.Open`, and `File.Chdir`, reopen it by name and check it is the same directory, returning an error if it was renamed or removed. The check detects a change made before it; a change between the check and the call can go unseen.
- **`os.Root` and `RemoveAll`** cannot be protected against concurrent renames and symlink swaps, because QNX resolves `*at` calls by pathname. If a Root's directory (including one from `Root.OpenRoot`), or a directory above it, is renamed and replaced with a symlink, the Root then reads files outside it (`tests/g3/rootlimit`); a directory inside it swapped during a call may be followed the same way. **Do not use `os.Root` as a security boundary on QNX** where others can rename or replace those directories; rely on the operating system's own access control instead. `os.Root` resolves `..` after symlinks as POSIX says; plain QNX paths resolve it lexically. A directory opened through a Root that was opened by a relative name cannot be read after `Chdir`.
- **`ReadDir`** stats every entry, because QNX directory entries carry no type. A directory whose entries cannot be stat'ed (some under `/dev` and `/proc` for ordinary users) lists with `Readdirnames` but not `ReadDir`.
- **Not supported yet:** `syscall.ReadDirent`, multicast group listing, hardware crypto instructions (results are correct but slower).

`vm/make-image.sh` gives `/data` 256 MB beyond its contents (about 250 MB free), where mkqnximage's default gives 60 MB, because Go's `os` and `net` tests write large files; `/tmp` is a link into it. The script runs mkqnximage in the build container on any host.

QNX images ship no CA bundle. Programs that verify TLS certificates need `SSL_CERT_FILE` or `SSL_CERT_DIR`.

## Layout

| Path | Contents |
|---|---|
| `patches/` | The Go changes, one commit per patch |
| `scripts/` | Toolchain fetch and build, the `pervius` command, the qcc wrapper |
| `env/`, `vm/` | QNX build container and QEMU guest scripts; `vm/secpol/` holds the security policies |
| `gen/` | Programs that print QNX constants and structure layouts from QNX's headers, run on the target |
| `probes/` | C programs that check QNX behaviour the port depends on |
| `msg/` | The `msg` package: QNX message passing for Go programs |
| `examples/` | The native C service, the Go bridge and service, and the recovery and policy demos |
| `tests/` | Runtime, library and message-passing tests, the suites that run them on QNX, and a runner for Go's own tests |
| `tools/` | Checks that measure what an application needs from QNX |
| `evidence/` | Unedited output of the demo, policy and upstream-test runs, with the revision of each |

## Hackathon

Built for the [QNX Global Hackathon](https://qnx.devpost.com/) (Open-Source Contribution & Ports), during the submission period, by cassxbt. The upstream project is Go (https://go.googlesource.com/go); this is a new repository of patches, not a fork. No pull request to Go was opened: [Go’s porting policy](https://go.dev/wiki/PortingPolicy) requires an accepted proposal, maintainers and a running builder.

## Notes

- **No QNX files.** No QNX headers, libraries or binaries are included; you need your own SDP. Never commit programs linked for QNX.
- **Name.** "Go" refers to the Go programming language. Pervius is an independent project, not affiliated with or endorsed by Google or the Go project.
- **Licences.** Patches to Go are under Go's BSD licence (`patches/LICENSE`). Everything else is under the BSD 3-Clause licence in `LICENSE`.
