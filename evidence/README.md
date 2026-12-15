# Evidence

Unedited output of real runs on QNX 8.0 for aarch64 in QEMU, from a fresh export of the revision named, with the Go toolchain built from `patches/` (Go tree `61fa898dc3b43703ca722fafcff8da165956af24`). The final `exit 0` line of `demo.log` was written by the test driver that ran the command, recording its exit status; every other line is the command's own output.

| File | Command | Revision | Result |
|---|---|---|---|
| [`demo.log`](demo.log) | `examples/run-demo.sh` on the default image | `eaa4fba` | DEMO PASSED, exit 0 |
| [`policy-secure.log`](policy-secure.log) | `examples/run-demo.sh --policy` on an image built with `vm/make-image.sh --secpol=secure` | `eaa4fba` | POLICY DEMO PASSED |
| [`policy-open.log`](policy-open.log) | the same, on an image built with `--secpol=open`, which enforces nothing | `eaa4fba` | POLICY DEMO FAILED: 6, as it should |
| [`demo-on-secure-image.log`](demo-on-secure-image.log) | `examples/run-demo.sh` on the secure image | `eaa4fba` | stops (exit 2) and points to `--policy` |
| [`upstream-tests.log`](upstream-tests.log) | [Nine-package command](#repeat-the-nine-package-run) | `680d97b` | 909 passed, 26 failed, 38 skipped; exit 1 (below) |

The upstream run exited 1: `TestLookupNoSuchHost/LookupNS_NODATA` and its default-resolver subtest are not in the expected-failures list. A later focused run passed. We kept the original failure and left the list unchanged. The published log is the package summary. The cause of that DNS result cannot be determined from the summary alone.

## How to read the controls

- [Recovery](demo.log#L16-L32) shows two different service PIDs answering a single compiled C client across separate invocations. The [build](../examples/run-demo.sh#L30-L37) pins the client for that run. [Mochi](../examples/go.mod#L12) is built from its upstream command. The [bridge](../examples/bridge/main.go#L175-L202) reapplies the latest requested value after detecting a new service PID.
- [Secure](policy-secure.log#L16-L32) refuses the write and keeps 25 °C. [Open](policy-open.log#L16-L25) lets it through. The later 99 °C readback checks the value alone. The preceding unauthorized write disproves exclusivity on that image. Six failed assertions are the expected negative control.
- [Plain demo on secure](demo-on-secure-image.log) stops during setup. This is a configuration check, separate from the policy comparison.

## Check the broker build

After running `examples/run-demo.sh`, inspect the build metadata on your host.

```sh
go version -m .tmp/demo/mochi
```

Look for `github.com/mochi-mqtt/server/v2/cmd`, module `v2.7.9`, `GOOS=qnx` and `GOARCH=arm64`. This identifies your local build. The recorded demo shows the broker in use.

## Repeat the nine-package run

After [building and booting](../README.md#build), run this from the repository root with the guest idle.

```sh
tests/upstream/run.sh -x tests/upstream/expected-failures.txt \
  crypto/rand fmt io path/filepath time:-tags=timetzdata os/signal syscall os net
```

A zero exit means the run matched the expected-failure policy. Exit 1 reports an unexpected result. Exit 2 reports an incomplete run. DNS and disk-dependent cases can vary.
