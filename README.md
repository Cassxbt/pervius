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

Tests:
- `tests/g2/check-all.sh` runs the runtime suite on the guest, from a directory holding `run-guest.sh` and the `tests/g2` programs, plus `netpoll-ee2a`, the poller test built with the runtime before its poller fix, as a negative control.
- `tests/g3/sys`, `std` and `edge` check `syscall`, ordinary standard-library use, and the cases real applications stress.
- `tests/g3/mqtt` is an MQTT client for a round trip through Mochi MQTT.
- `tests/g3/rootlimit` shows the `os.Root` limit below.
- `tests/qnx-run/check.sh` checks that `scripts/qnx-run` passes arguments and exit status intact.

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

Counts are top-level tests; the list names the 70 failing tests and subtests. Every failure has a known cause and none is a crash. Three come from the test environment (DNS answers from outside, the full disk); the rest are real differences, and code that relies on that behaviour will not work the same way on QNX. `tests/upstream/expected-failures.txt` names each failing test.

### Known limits on QNX

- **Directories.** QNX's `fdopendir`, `fchdir` and `*at` calls need a directory opened with `O_DIRECTORY`, and such a descriptor follows the directory's *name*. So reading a directory from `os.Open`, and `File.Chdir`, reopen it by name and check it is the same directory, returning an error if it was renamed or removed. The check detects a change made before it; a change between the check and the call can go unseen.
- **`os.Root` and `RemoveAll`** cannot be protected against renames and symlink swaps as on Linux, because QNX resolves `*at` calls by pathname. If a Root's directory (including one from `Root.OpenRoot`), or a directory above it, is renamed and replaced with a symlink, the Root then reads files outside it (`tests/g3/rootlimit`); a directory inside it swapped during a call may be followed the same way. **Do not use `os.Root` as a security boundary on QNX** where others can rename or replace those directories; rely on the operating system's own access control instead. `os.Root` resolves `..` after symlinks as POSIX says; plain QNX paths resolve it lexically. A directory opened through a Root that was opened by a relative name cannot be read after `Chdir`.
- **`ReadDir`** stats every entry, because QNX directory entries carry no type. A directory whose entries cannot be stat'ed (some under `/dev` and `/proc` for ordinary users) lists with `Readdirnames` but not `ReadDir`.
- **Not supported yet:** `syscall.ReadDirent`, multicast group listing, hardware crypto instructions (results are correct but slower).

`vm/make-image.sh` gives `/data` 256 MB beyond its contents (about 250 MB free), where mkqnximage's default gives 60 MB, because Go's `os` and `net` tests write large files; `/tmp` is a link into it. The script runs mkqnximage in the build container on any host.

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
