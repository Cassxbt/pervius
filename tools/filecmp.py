# For every third-party package an app needs, compare the files built for
# linux/arm64 with those built for qnx/arm64 (port toolchain). A package whose
# linux build has OS-specific files with no qnx counterpart may hide work
# that the typecheck could not see.
import json, os, subprocess, sys
app, pkg = sys.argv[1], sys.argv[2]
def files(goos):
    env = dict(os.environ, GOOS=goos, GOARCH="arm64", CGO_ENABLED="0", GOFLAGS="-mod=mod", GOTOOLCHAIN="local",
               PATH=os.environ.get("PERVIUS_GOROOT", os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "go")) + "/bin:" + os.environ["PATH"])
    r = subprocess.run(["go", "list", "-e", "-deps", "-json", pkg], cwd=app, env=env, capture_output=True, text=True)
    out = r.stdout
    if r.returncode != 0 or not out.strip():
        sys.exit(f"{app}: go list failed for GOOS={goos} (exit {r.returncode}): {r.stderr.strip()[:300]}")
    dec = json.JSONDecoder(); i = 0; res = {}
    while i < len(out):
        while i < len(out) and out[i].isspace(): i += 1
        if i >= len(out): break
        o, i = dec.raw_decode(out, i)
        err = (o.get("Error") or {}).get("Err", "")
        if err and "build constraints exclude all Go files" not in err:
            sys.exit(f"{app}: GOOS={goos}: {o['ImportPath']}: {err[:300]}; refusing to compare")
        if not o.get("Standard"):
            res[o["ImportPath"]] = set(o.get("GoFiles", []))
    return res
lin, qnx = files("linux"), files("qnx")
if not lin or not qnx:
    sys.exit(f"{app}: no third-party packages listed (linux {len(lin)}, qnx {len(qnx)}); refusing to report zero differences")
flag = 0
for p in sorted(lin):
    only_lin = sorted(f for f in lin[p] - qnx.get(p, set()))
    only_qnx = sorted(qnx.get(p, set()) - lin[p])
    if only_lin:
        flag += 1
        print(f"{p}\n   linux-only: {' '.join(only_lin)}\n   qnx-only:   {' '.join(only_qnx) or '-'}")
print(f"{app}: {flag} third-party packages differ")
