# Pervius

Go for QNX 8.0. Pervius adds `GOOS=qnx` to the Go toolchain so Go programs build for QNX 8.0 on 64-bit ARM and run on its microkernel.

> Work in progress, tested on QNX 8.0 for aarch64 in QEMU.
> - **Runtime and standard library run on QNX:** files, directories, processes, signals, time, TCP and HTTP.
> - **Real application:** [Mochi MQTT](https://github.com/mochi-mqtt/server) builds and runs on QNX with no changes to its source.
> - **Next:** Go access to QNX message passing.

## How it works

- **Patches** (`patches/`) apply to upstream Go 1.26.4 (https://go.googlesource.com/go, tag `go1.26.4`). This repository holds only our changes, never a copy of Go's history.
- **Runtime and `syscall`**: reach QNX through its C library (`libc.so.6`) and `libsocket.so.4`, as Go does on OpenBSD and macOS. Constants and structure layouts are generated from QNX's headers, as for every Go port.
  - Threads are POSIX threads; goroutines park on POSIX semaphores.
  - The network poller uses `poll(2)`.
  - Profiling uses per-thread CPU-time timers.
- **Linking**: Go programs are linked by QNX's `qcc`, so QNX's own startup code runs first.

## Build

Requirements:
- a QNX Software Development Platform 8.0 licence (the free QNX Everywhere licence works);
- Docker;
- QEMU;
- Go 1.24.6 or newer to bootstrap.

```
env/setup-container.sh       # QNX build container with your SDP installed
scripts/fetch-go.sh          # clone Go 1.26.4, apply the patches, build the toolchain
scripts/pervius build ./...  # build a Go program for QNX 8.0 aarch64
```

`vm/` boots a QEMU image made with QNX's `mkqnximage`. Tests:
- `tests/g2/check-all.sh` runs the runtime suite on the guest.
- `tests/g3` checks `syscall`, the standard library, and an MQTT round trip.

QNX images ship no CA bundle. Programs that verify TLS certificates need `SSL_CERT_FILE` or `SSL_CERT_DIR`.

## Layout

| Path | Contents |
|---|---|
| `patches/` | The Go changes, one commit per patch |
| `scripts/` | Toolchain fetch and build, the `pervius` command, the qcc wrapper |
| `env/`, `vm/` | QNX build container and QEMU guest scripts |
| `gen/` | Programs that print QNX constants and structure layouts from QNX's headers, run on the target |
| `probes/` | C programs that check QNX behaviour the port depends on |
| `tests/` | Runtime tests and the suite that runs them on QNX |
| `tools/` | Checks that measure what an application needs from QNX |

## Notes

- **No QNX files.** No QNX headers, libraries or binaries are included; you need your own SDP. Never commit programs linked for QNX.
- **Name.** "Go" refers to the Go programming language. Pervius is an independent project, not affiliated with or endorsed by Google or the Go project.
- **Licences.** Patches to Go are under Go's BSD licence (`patches/LICENSE`). Everything else is under the BSD 3-Clause licence in `LICENSE`.
