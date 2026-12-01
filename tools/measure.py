# Measures what each candidate application needs from the OS, as built for
# linux/arm64 without cgo: dependency counts, OS-facing std packages, cgo use,
# and the distinct golang.org/x/sys/unix symbols referenced by built files.
import json, os, re, subprocess, sys

APPS = {
    "nats": "github.com/nats-io/nats-server/v2",
    "mochi": "github.com/mochi-mqtt/server/v2/cmd",
    "caddy": "github.com/caddyserver/caddy/v2/cmd/caddy",
    "tsnet": "./cmd",
}
OS_STD = ["net", "net/http", "crypto/tls", "crypto/x509", "os", "os/exec", "os/signal", "os/user",
          "syscall", "time", "net/netip", "plugin", "runtime/cgo", "log/syslog", "os/user", "path/filepath"]
env = dict(os.environ, GOOS="linux", GOARCH="arm64", CGO_ENABLED="0", GOFLAGS="-mod=mod")
for app, pkg in APPS.items():
    out = subprocess.run(["go", "list", "-deps", "-json", pkg], cwd=app, env=env, capture_output=True, text=True)
    if out.returncode != 0:
        print(app, "go list failed:", out.stderr[-400:]); continue
    dec = json.JSONDecoder(); s = out.stdout; i = 0; pkgs = []
    while i < len(s):
        while i < len(s) and s[i].isspace(): i += 1
        if i >= len(s): break
        o, i = dec.raw_decode(s, i); pkgs.append(o)
    std = [p for p in pkgs if p.get("Standard")]
    ext = [p for p in pkgs if not p.get("Standard")]
    cgo = [p["ImportPath"] for p in pkgs if p.get("CgoFiles")]
    unixsyms = set(); unix_users = set()
    for p in ext:
        if "golang.org/x/sys/unix" in (p.get("Imports") or []):
            unix_users.add(p["ImportPath"])
            for f in p.get("GoFiles", []):
                src = open(os.path.join(p["Dir"], f), errors="ignore").read()
                unixsyms |= set(re.findall(r"\bunix\.([A-Z][A-Za-z0-9_]*)", src))
    used_os_std = sorted({p["ImportPath"] for p in std} & set(OS_STD))
    print(f"== {app}: {len(pkgs)} packages ({len(std)} std, {len(ext)} third-party), cgo={cgo or 'none'}")
    print(f"   OS-facing std: {' '.join(used_os_std)}")
    print(f"   x/sys/unix: {len(unix_users)} importing packages, {len(unixsyms)} distinct symbols")
    print(f"   importers: {' '.join(sorted(unix_users))[:600]}")
    print(f"   symbols: {' '.join(sorted(unixsyms))[:900]}")
