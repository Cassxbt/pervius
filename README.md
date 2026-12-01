# Pervius

Go for QNX 8.0. Pervius adds `GOOS=qnx` to the Go toolchain so Go programs build for QNX 8.0 on 64-bit ARM and run on its microkernel.

> Work in progress. The Go runtime runs on QNX 8.0 (aarch64, QEMU). The standard library above the runtime (`syscall`, `os`, `net`, `time`) is being ported now.

## How it works

- **Patches** (`patches/`) apply to upstream Go 1.26.4 (https://go.googlesource.com/go, tag `go1.26.4`). This repository holds only our changes, never a copy of Go's history.
- **Runtime**: reaches QNX through its C library (`libc.so.6`), as Go does on OpenBSD and macOS.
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

`vm/` boots a QEMU image made with QNX's `mkqnximage`. `tests/g2/check-all.sh` runs the runtime test suite on the guest.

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
