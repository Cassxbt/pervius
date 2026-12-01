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
- QNX's `qcc`: on Linux, source `qnxsdp-env.sh` and `scripts/qnx-cc` uses it directly; elsewhere, Docker runs it in a container;
- QEMU;
- Go 1.24.6 or newer to bootstrap.

```
env/setup-container.sh       # QNX build container with your SDP installed
scripts/fetch-go.sh          # clone Go 1.26.4, apply the patches, build the toolchain
scripts/pervius build ./...  # build a Go program for QNX 8.0 aarch64
```

`vm/` boots a QEMU image made with QNX's `mkqnximage`. Tests:
- `tests/g2/check-all.sh` runs the runtime suite on the guest.
- `tests/g3/sys`, `std` and `edge` check `syscall`, ordinary standard-library use, and the cases real applications stress. `sys` and `edge` call unexported functions, so build them with `-ldflags=-checklinkname=0`.
- `tests/g3/mqtt` is an MQTT client for a round trip through Mochi MQTT.

These are our own checks. `tests/upstream/run.sh` builds Go's own package tests and runs them on the guest.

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
| `os` | 224 | 17 | 13 | QNX path behaviour that `os.Root` does not share, `PATH_MAX` 1024, whole-second timestamps on `/data` (see below) |
| `net` | 261 | 6 | 17 | multicast group listing not supported (2); answers from external DNS (2); a 2 KiB Unix datagram buffer (1); the guest's disk filled (1) |

Counts are top-level tests. Every failure has the cause given; none is an unexplained crash.

### Known limits on QNX

- **Directories.** QNX's `fdopendir`, `fchdir` and `*at` calls need a directory opened with `O_DIRECTORY`, and such a descriptor follows the directory's *name*. So reading a directory from `os.Open`, and `File.Chdir`, reopen it by name, checking it is the same directory. If it was renamed or removed meanwhile, they return an error rather than act on another directory.
- **`os.Root` and `RemoveAll`** cannot be protected against concurrent renames and symlink swaps as on Linux, because QNX resolves `*at` calls by pathname. `os.Root` resolves `..` after symlinks as POSIX says; plain QNX paths resolve it lexically. A directory opened through a Root that was opened by a relative name cannot be read after `Chdir`.
- **`ReadDir`** stats every entry, because QNX directory entries carry no type. A directory whose entries cannot be stat'ed (some under `/dev` and `/proc` for ordinary users) lists with `Readdirnames` but not `ReadDir`.
- **Not supported yet:** `syscall.ReadDirent`, multicast group listing, hardware crypto instructions (results are correct but slower).

The default image's `/data` partition is 63 MB, and `/tmp` is a link into it. Build test programs with `-ldflags="-s -w"` and copy them over one at a time.

QNX images ship no CA bundle. Programs that verify TLS certificates need `SSL_CERT_FILE` or `SSL_CERT_DIR`.

## Layout

| Path | Contents |
|---|---|
| `patches/` | The Go changes, one commit per patch |
| `scripts/` | Toolchain fetch and build, the `pervius` command, the qcc wrapper |
| `env/`, `vm/` | QNX build container and QEMU guest scripts |
| `gen/` | Programs that print QNX constants and structure layouts from QNX's headers, run on the target |
| `probes/` | C programs that check QNX behaviour the port depends on |
| `tests/` | Runtime and library tests, the suites that run them on QNX, and a runner for Go's own tests |
| `tools/` | Checks that measure what an application needs from QNX |

## Notes

- **No QNX files.** No QNX headers, libraries or binaries are included; you need your own SDP. Never commit programs linked for QNX.
- **Name.** "Go" refers to the Go programming language. Pervius is an independent project, not affiliated with or endorsed by Google or the Go project.
- **Licences.** Patches to Go are under Go's BSD licence (`patches/LICENSE`). Everything else is under the BSD 3-Clause licence in `LICENSE`.
