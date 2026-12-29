"""test/cluster.py: `kaetzli cluster` (go/cmd/kaetzli/cluster*.go), end to end, with the image
under test and an app whose data has to be there after every step.

    ./test/cluster.py [rootfs.erofs] [bzImage]

The image needs its extensions/ and confexts/ beside it. SNAPSHOT is the release the cluster is
made from (default: the newest). LAUNCHER is the kaetzli binary (default: `go build` of
go/cmd/kaetzli into output/). It needs KVM, and skips with a note without; it also needs the
network, for that release and for the registries.

  1. up        a control plane and a worker on the release; an app writes to its volume and is
               asked for it through the ingress controller's ports on this host, by an Ingress
               and by a route of the Gateway API
  2. update    to the image under test: every machine runs it, every node is Ready
  3. backup    and then a second file, which the backup cannot have
  4. rm        no machine is left
  5. restore   on the image under test: the first file is back, the second is not

The machines and the snapshot cache are in a directory of the test's own, never the user's.
Each machine's console is kept as output/cluster-test-<machine>.log.
"""

from __future__ import annotations

import contextlib
import http.client
import os
import shutil
import socket
import ssl
import subprocess
import sys
import tempfile
import time
import urllib.parse
from pathlib import Path

from kaetzli import repo
from kaetzli.boot.launcher_rollback import Failed, _launcher, cache_snapshot
from kaetzli.k8s_demo import AGNHOST
from kaetzli.qemu import Refused, refuse
from kaetzli.qemu.machine import kvm_usable

NAME = "test"
MACHINES = (f"{NAME}-router", f"{NAME}-control-1", f"{NAME}-worker-1")
TESTED = "29991231.000000-1"  # the image under test, newer than any release
HOST = "app.home.arpa"
ROUTE = "route.home.arpa"  # the same app, by the Gateway API
STEP = 1800  # seconds, for one command of the launcher
APP = f"""
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {{name: app}}
spec:
  accessModes: [ReadWriteOnce]
  resources: {{requests: {{storage: 100Mi}}}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {{name: app}}
spec:
  strategy: {{type: Recreate}}
  selector: {{matchLabels: {{app: app}}}}
  template:
    metadata: {{labels: {{app: app}}}}
    spec:
      containers:
        - name: app
          image: {AGNHOST}
          args: [netexec, --http-port=8080]
          readinessProbe: {{httpGet: {{path: /healthz, port: 8080}}}}
          volumeMounts: [{{name: data, mountPath: /data}}]
      volumes: [{{name: data, persistentVolumeClaim: {{claimName: app}}}}]
---
apiVersion: v1
kind: Service
metadata: {{name: app}}
spec:
  selector: {{app: app}}
  ports: [{{port: 80, targetPort: 8080}}]
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {{name: app}}
spec:
  rules:
    - host: {HOST}
      http:
        paths:
          - {{path: /, pathType: Prefix, backend: {{service: {{name: app, port: {{number: 80}}}}}}}}
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata: {{name: app}}
spec:
  parentRefs: [{{name: traefik, namespace: traefik}}]
  hostnames: [{ROUTE}]
  rules:
    - backendRefs: [{{name: app, port: 80}}]
"""


def cache_image(cache: Path, name: str, arch: str, rootfs: Path, kernel: Path) -> Path:
    """The image under test as a cached snapshot, with its extensions."""
    cmdline = (rootfs.parent / "rootfs.cmdline").read_text()
    d = cache_snapshot(cache, name, arch, rootfs, kernel, cmdline)
    for kind in ("extensions", "confexts"):
        shutil.copytree(rootfs.parent / kind, d / kind)
    return d


def misplaced(status: str) -> list[str]:
    """The machines `cluster status` does not show running, Ready and on the image under test."""
    lines = {line.split()[0]: line.split() for line in status.splitlines() if line.strip()}
    bad = []
    for m in MACHINES:
        got = lines.get(m, [])
        ready = m == MACHINES[0] or "Ready" in got
        if not ("running" in got and ready and got[-1] == TESTED):
            bad.append(m)
    return bad


def read_file(port: int, name: str, host: str = HOST, scheme: str = "http") -> str:
    """A file of the app's volume, through the ingress controller; "" when it is not there."""
    query = urllib.parse.urlencode({"cmd": f"cat /data/{name} 2>/dev/null || true"})
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=10)
    if scheme == "https":
        # By name, as a browser does: a route's listener refuses one that is not the Host's.
        tls = ssl._create_unverified_context()  # self-signed
        raw = socket.create_connection(("127.0.0.1", port), timeout=10)
        conn.sock = tls.wrap_socket(raw, server_hostname=host)
    with contextlib.closing(conn):
        conn.request("GET", f"/shell?{query}", headers={"Host": host})
        r = conn.getresponse()
        body = r.read().decode()
    if r.status != 200:
        raise OSError(f"{scheme}://{host}: HTTP {r.status}")
    if '"output"' not in body and body.strip() != "{}":
        raise Failed(f"the app answered something else: {body!r}")
    return body


def free_ports() -> tuple[int, int]:
    with socket.socket() as a, socket.socket() as b:
        a.bind(("127.0.0.1", 0))
        b.bind(("127.0.0.1", 0))
        return a.getsockname()[1], b.getsockname()[1]


def main(argv: list[str]) -> int:
    repo.enter_root()
    rootfs = Path(argv[0] if argv else os.environ.get("ROOTFS") or "output/rootfs.erofs")
    kernel = Path(argv[1] if len(argv) > 1 else os.environ.get("KERNEL") or "rootfs/boot/bzImage")
    if not kvm_usable():
        print("note: no writable /dev/kvm on this host, skipping the cluster check")
        return 0
    try:
        need = [rootfs, kernel, rootfs.parent / "rootfs.cmdline"]
        need += [rootfs.parent / d / "kubernetes.raw" for d in ("extensions", "confexts")]
        for p in need:
            if not p.is_file():
                raise Refused(f"missing {p}")
        (repo.ROOT / "output").mkdir(exist_ok=True)
        launcher = _launcher()
    except Refused as e:
        return refuse(e)

    work = Path(tempfile.mkdtemp(prefix="cluster-", dir=repo.ROOT / "output"))
    home, cache, backups = work / "home", work / "cache", work / "backups"
    env = {**os.environ, "KAETZLI_HOME": str(home), "KAETZLI_CACHE": str(cache)}
    web, websecure = free_ports()

    def k(*args: str, stdin: str | None = None, quiet: bool = False) -> str:
        r = subprocess.run([launcher, "cluster", *args], env=env, input=stdin, text=True,
                           stdout=subprocess.PIPE, stderr=subprocess.PIPE if quiet else None,
                           timeout=STEP)  # fmt: skip
        if not quiet:
            print(r.stdout, end="", flush=True)
        if r.returncode != 0:
            raise Failed(f"`kaetzli cluster {' '.join(args)}` failed ({r.returncode})"
                         + (f": {r.stderr.strip()}" if quiet else ""))  # fmt: skip
        return r.stdout

    def kubectl(*args: str, stdin: str | None = None) -> str:
        return k("kubectl", NAME, *args, stdin=stdin)

    def app_ready() -> None:
        kubectl("rollout", "status", "deployment/app", "--timeout=300s")

    def write(name: str) -> None:
        kubectl("exec", "deployment/app", "--", "sh", "-c", f"echo {name} > /data/{name} && sync")

    def expect(present: str, absent: str = "") -> None:
        """What the app has, asked through the host's port, which may take a moment."""
        app_ready()
        until = time.monotonic() + 180
        while True:
            try:
                ways = {
                    f"{scheme}://{host}": read_file(port, present, host, scheme)
                    for host in (HOST, ROUTE)
                    for scheme, port in (("http", web), ("https", websecure))
                }
                break
            except (OSError, http.client.HTTPException) as e:
                if time.monotonic() > until:
                    raise Failed(f"the app does not answer on the host's port: {e}") from e
                time.sleep(3)
        for way, got in ways.items():
            if present not in got:
                raise Failed(f"the app's volume lost '{present}': {got!r} from {way}")
        if absent and absent in read_file(web, absent):
            raise Failed(f"'{absent}' was written after the backup, and is in what it restored")

    def on_tested_image() -> None:
        if bad := misplaced(k("status", NAME)):
            raise Failed(f"not running and Ready on the image under test: {', '.join(bad)}")

    def keep_logs() -> None:
        for m in MACHINES:
            log = home / "machines" / m / "console.log"
            if log.is_file():
                with open(f"output/cluster-test-{m}.log", "ab") as f:
                    f.write(log.read_bytes())

    for old in Path("output").glob("cluster-test-*.log"):
        old.unlink()
    try:
        release = os.environ.get("SNAPSHOT") or "latest"
        print(f">> 1: a cluster on release {release}", flush=True)
        k("up", NAME, "--snapshot", release, "--workers", "1", "--listen", "127.0.0.1",
          "--http", str(web), "--https", str(websecure), "--no-autostart")  # fmt: skip
        kubectl("apply", "-f", "-", stdin=APP)
        app_ready()
        write("before")
        expect("before")

        print(">> 2: update to the image under test", flush=True)
        keep_logs()
        cache_image(cache, TESTED, repo.normalize_arch(), rootfs, kernel)
        k("update", NAME, "--snapshot", TESTED)
        on_tested_image()
        expect("before")

        print(">> 3: back it up, and write again", flush=True)
        k("backup", NAME, "--to", str(backups))
        files = list(backups.iterdir())
        if len(files) != 1 or files[0].stat().st_mode & 0o077:
            raise Failed(f"not one backup only its owner can read: {files}")
        write("after")

        print(">> 4: delete it", flush=True)
        keep_logs()
        k("rm", NAME, "--yes")
        if left := [m for m in MACHINES if (home / "machines" / m).exists()]:
            raise Failed(f"left after rm: {', '.join(left)}")

        print(">> 5: restore it", flush=True)
        k("restore", str(files[0]))
        on_tested_image()
        expect("before", absent="after")
    except (Failed, subprocess.TimeoutExpired) as e:
        print(f">> cluster test FAILED: {e}", file=sys.stderr, flush=True)
        for what in (
            f"status {NAME}",
            f"kubectl {NAME} get pods -A -o wide",
            f"kubectl {NAME} get events -A --sort-by=.lastTimestamp",
        ):
            try:
                print(k(*what.split(), quiet=True)[-6000:], file=sys.stderr)
            except (Failed, subprocess.TimeoutExpired) as also:
                print(f"   {also}", file=sys.stderr)
        return 1
    finally:
        keep_logs()
        # No machine outlives the test, whatever happened to it.
        subprocess.run([launcher, "cluster", "rm", NAME, "--yes"], env=env, capture_output=True)
        shutil.rmtree(work, ignore_errors=True)
    print(">> cluster OK: made, updated, backed up, deleted and restored, with its data")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
