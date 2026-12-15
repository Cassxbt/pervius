# Evidence

Unedited output of real runs on QNX 8.0 for aarch64 in QEMU, from a fresh export of the revision named, with the Go toolchain built from `patches/` (Go tree `61fa898dc3b43703ca722fafcff8da165956af24`).

| File | Command | Revision | Result |
|---|---|---|---|
| `demo.log` | `examples/run-demo.sh` on the default image | `eaa4fba` | DEMO PASSED, exit 0 |
| `policy-secure.log` | `examples/run-demo.sh --policy` on an image built with `vm/make-image.sh --secpol=secure` | `eaa4fba` | POLICY DEMO PASSED |
| `policy-open.log` | the same, on an image built with `--secpol=open`, which enforces nothing | `eaa4fba` | POLICY DEMO FAILED: 6, as it should |
| `demo-on-secure-image.log` | `examples/run-demo.sh` on the secure image | `eaa4fba` | stops (exit 2) and points to `--policy` |
| `upstream-tests.log` | `tests/upstream/run.sh -x tests/upstream/expected-failures.txt` over nine packages | `680d97b` | 909 passed, 26 failed, 38 skipped; exit 1 (below) |

The upstream run exited 1: `TestLookupNoSuchHost/LookupNS_NODATA` and its default-resolver subtest are not in the expected-failures list. Their DNS queries to QEMU's forwarder got no answer or "no route to host" during a period of unstable connectivity, and a later focused rerun of them passed. The result is kept as it was; it is not added to the list.
