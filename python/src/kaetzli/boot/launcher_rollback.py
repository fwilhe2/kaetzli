"""test/launcher-rollback.py: the launcher's updates roll back (go/internal/rollout), end
to end, with the image under test and no network.

    ./test/launcher-rollback.py [rootfs.erofs] [bzImage]

LAUNCHER is the kaetzli binary (default: `go build` of go/cmd/kaetzli into output/).
TIMEOUT bounds each start (default 300).

The launcher's snapshot cache is made by hand: G, the image under test, and B, newer, the
same image with one hex digit of its root hash changed, so its kernel panics on a root it
cannot verify. KAETZLI_RELEASES names a closed port, so the launcher sees no newer release
and boots from the cache. Then, on one machine:

  1. start --snapshot G       comes up; G is its last good snapshot; a file goes into /var
  2. start --snapshot latest  B is the newest: it panics, is marked bad, and the machine
                              comes up on G again by itself, with /var from before B
  3. start                    straight to G: B is skipped, no second failure
  4. rollback                 refused: G is the oldest cached
  5. start --health CMD       with C cached, newest, the same image with a word more on its
                              command line: it comes up, but CMD writes to /var and fails
                              there, and the machine goes back to G, that write gone

Each step is the launcher's own output and config.json, so a regression in main.go's
wiring (not only in rollout's decisions, which go test covers) fails here.
"""

from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from kaetzli import repo
from kaetzli.qemu import Refused, refuse

GOOD, BAD, SICK = "20260101.000000-1", "20260102.000000-2", "20260103.000000-3"
HEALTH = "! grep -q kaetzli-sick /proc/cmdline || { touch /var/lib/by-sick; sync; false; }"
_HASH = re.compile(r"(sha256 )([0-9a-f])([0-9a-f]{63}) ")


class Failed(Exception):
    pass


def break_root_hash(cmdline: str) -> str:
    """The command line with the first digit of its dm-verity root hash changed."""
    m = _HASH.search(cmdline)
    if not m:
        raise ValueError("no dm-verity root hash in the command line")
    digit = "1" if m.group(2) == "0" else "0"
    return cmdline[: m.start(2)] + digit + cmdline[m.end(2) :]


def cache_snapshot(
    cache: Path, name: str, arch: str, rootfs: Path, kernel: Path, cmdline: str
) -> Path:
    """A snapshot as snapshot.Fetch leaves it in the cache."""
    d = cache / f"{name}-{arch}"
    d.mkdir(parents=True)
    for src, dst in ((rootfs, "rootfs.erofs"), (kernel, "bzImage")):
        try:
            os.link(src, d / dst)
        except OSError:
            shutil.copyfile(src, d / dst)
    (d / "rootfs.cmdline").write_text(cmdline)
    (d / "SHA256SUMS").write_text("")  # what Cached looks for; Fetch verified it already
    (d / "snapshot").write_text(f"{name}\n")
    return d


def _launcher() -> str:
    if b := os.environ.get("LAUNCHER"):
        return b
    out = repo.ROOT / "output" / "kaetzli-launcher-test"
    subprocess.run(
        ["go", "build", "-o", str(out), "./cmd/kaetzli"], cwd=repo.ROOT / "go", check=True
    )
    return str(out)


def main(argv: list[str]) -> int:
    repo.enter_root()
    rootfs = Path(argv[0] if argv else os.environ.get("ROOTFS") or "output/rootfs.erofs")
    kernel = Path(argv[1] if len(argv) > 1 else os.environ.get("KERNEL") or "rootfs/boot/bzImage")
    try:
        for p in (rootfs, kernel, rootfs.parent / "rootfs.cmdline"):
            if not p.is_file():
                raise Refused(f"missing {p}")
        launcher = _launcher()
    except Refused as e:
        return refuse(e)

    arch = repo.normalize_arch()
    work = Path(tempfile.mkdtemp(prefix="launcher-rollback-", dir=repo.ROOT / "output"))
    env = {
        **os.environ,
        "KAETZLI_HOME": str(work / "home"),
        "KAETZLI_CACHE": str(work / "cache"),
        "KAETZLI_RELEASES": "http://127.0.0.1:9",
        "TIMEOUT": os.environ.get("TIMEOUT") or "300",
    }
    cmdline = (rootfs.parent / "rootfs.cmdline").read_text()
    cache_snapshot(work / "cache", GOOD, arch, rootfs, kernel, cmdline)
    cache_snapshot(work / "cache", BAD, arch, rootfs, kernel, break_root_hash(cmdline))
    config = work / "home" / "machines" / "t" / "config.json"

    def k(*args: str, ok: bool = True) -> str:
        r = subprocess.run([launcher, *args], env=env, capture_output=True, text=True,
                           timeout=int(env["TIMEOUT"]) * 3)  # fmt: skip
        out = r.stdout + r.stderr
        print(out, end="", flush=True)
        if ok and r.returncode != 0:
            raise Failed(f"`kaetzli {' '.join(args)}` failed ({r.returncode})")
        if not ok and r.returncode == 0:
            raise Failed(f"`kaetzli {' '.join(args)}` succeeded; it should have been refused")
        return out

    def state() -> dict:
        return json.loads(config.read_text())

    def expect(cond: bool, what: str) -> None:
        if not cond:
            raise Failed(f"{what}; config.json: {config.read_text() if config.exists() else '-'}")

    try:
        print(f">> 1: start pinned to {GOOD}", flush=True)
        began = time.monotonic()
        k("start", "t", "--no-ext", "--snapshot", GOOD)
        took = time.monotonic() - began
        expect(state().get("good") == GOOD, f"{GOOD} came up but is not recorded as good")
        k("ssh", "--root", "t", "echo kept > /var/lib/marker && sync")
        k("stop", "t")

        print(f">> 2: follow the newest, {BAD}, whose root hash is wrong", flush=True)
        out = k("start", "t", "--snapshot", "latest")
        expect(f"snapshot {BAD} did not come up" in out, f"{BAD} did not fail as it must")
        expect(f"image: snapshot {GOOD}" in out.split("did not come up", 1)[1],
               f"the machine was not started again on {GOOD}")  # fmt: skip
        s = state()
        expect(s.get("bad") == [BAD] and s.get("good") == GOOD and not s.get("pin"),
               f"after the revert: bad must be [{BAD}], good {GOOD}, no pin")  # fmt: skip
        expect(f"snapshot {GOOD}" in k("info", "t"), f"info does not show {GOOD} running")
        # B panics before it could write to /var, so that the copy was put back shows only in
        # what the launcher says and in the disk it set aside; the marker, that it is whole.
        aside = config.parent / "var.img.replaced"
        expect(f"/var is as {GOOD} left it" in out and aside.exists(),
               "the copy of /var from before the update was not put back")  # fmt: skip
        expect(s.get("var") == {"image": GOOD}, f"/var is not recorded as {GOOD}'s alone")
        expect("kept" in k("ssh", "--root", "t", "cat /var/lib/marker"), "/var lost a file")
        k("stop", "t")

        print(f">> 3: start again: {BAD} is skipped", flush=True)
        out = k("start", "t")
        expect("did not come up" not in out and f"image: snapshot {GOOD}" in out,
               f"a restart did not go straight to {GOOD}")  # fmt: skip
        k("stop", "t")

        print(f">> 4: rollback from {GOOD}, the oldest", flush=True)
        out = k("rollback", "t", ok=False)
        expect("no older snapshot is cached" in out, "rollback's refusal does not say why")

        print(f">> 5: update to {SICK}, on which the health check fails", flush=True)
        cache_snapshot(
            work / "cache", SICK, arch, rootfs, kernel, f"{cmdline.rstrip()} kaetzli-sick\n"
        )
        # The check fails for as long as TIMEOUT, which also bounds the boot before it.
        env["TIMEOUT"] = str(min(int(env["TIMEOUT"]), int(2 * took) + 30))
        out = k("start", "t", "--health", HEALTH)
        expect(f"snapshot {SICK} did not come up (the health check did not pass" in out
               and f"back to {GOOD}" in out, f"{SICK} was not refused for its health")  # fmt: skip
        s = state()
        expect(s.get("bad") == [BAD, SICK] and s.get("good") == GOOD,
               f"after the health check: bad must be [{BAD}, {SICK}], good {GOOD}")  # fmt: skip
        left = k("ssh", "--root", "t", "ls /var/lib/marker /var/lib/by-sick 2>&1 || true")
        expect("/var/lib/marker\n" in left and "by-sick: No such file" in left.replace("'", ""),
               f"/var is not as {GOOD} left it")  # fmt: skip
        k("stop", "t")
    except (Failed, subprocess.TimeoutExpired) as e:
        print(f">> launcher-rollback test FAILED: {e}", file=sys.stderr, flush=True)
        subprocess.run([launcher, "stop", "t", "--force"], env=env, capture_output=True)
        print(f">> left for a look: {work}", file=sys.stderr)
        return 1
    shutil.rmtree(work)
    print(
        ">> launcher rollback OK: a bad snapshot reverted with /var, was skipped after,"
        " and so was one that came up unhealthy"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
