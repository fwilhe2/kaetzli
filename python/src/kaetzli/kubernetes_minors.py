"""Hold the Kubernetes packages to the minor versions a cluster can move between:

    ./test/check-kubernetes-minors.py

packages/kubernetes follows upstream's newest release, minor versions included. A cluster
goes up one minor at a time, and no kubelet may be newer than its API server, so the minor
before the newest has to stay available until the control plane has moved: it is a package
of its own, packages/kubernetes-<minor>, in a system extension of the same name. A bump to
the next minor fails here until someone adds the package for the one it leaves, rather than
taking it away from every cluster on it the night it is released.

One older package more is accepted, since upstream supports three minors. The other
packages of the kubernetes extension (containerd, crictl, the CNI plugins) have to be in
each of the older ones too: a node attaches one of them, not two.
"""

from __future__ import annotations

import re
import sys

from kaetzli import repo

NEWEST = "kubernetes"
_OLDER = re.compile(r"kubernetes-(\d+\.\d+)")


def _minor(version: str) -> tuple[int, int]:
    major, minor = version.split(".")[:2]
    return int(major), int(minor)


def problems(versions: dict[str, str], extensions: dict[str, str]) -> list[str]:
    """What is wrong, given every package's VERSION and EXTENSION."""
    out = []
    major, newest = _minor(versions[NEWEST])
    older = {p: m[1] for p in versions if (m := _OLDER.fullmatch(p))}
    before = f"{major}.{newest - 1}"
    if before not in older.values():
        out.append(
            f"packages/kubernetes is {versions[NEWEST]}, and no package keeps {before}: add "
            f"packages/kubernetes-{before} like the one there is (env.sh at the last {before}.x "
            f"release, build.sh a link), and its name to EXTENSION of the packages it shares"
        )
    for pkg, minor in sorted(older.items()):
        if minor not in (before, f"{major}.{newest - 2}"):
            out.append(
                f"packages/{pkg}: {minor} is not one of the two minors before {versions[NEWEST]}; "
                "delete it"
            )
        if _minor(versions[pkg]) != _minor(minor):
            out.append(f"packages/{pkg} is {versions[pkg]}, not a {minor} release")
        if extensions[pkg] != pkg:
            out.append(f"packages/{pkg} installs into EXTENSION={extensions[pkg]!r}, not {pkg}")
    want = {NEWEST, *older}
    for pkg, names in sorted(extensions.items()):
        got = {e for e in names.split() if e == NEWEST or _OLDER.fullmatch(e)}
        if pkg != NEWEST and pkg not in older and got and got != want:
            out.append(
                f"packages/{pkg} is in {' '.join(sorted(got))}; every node needs it: "
                f'EXTENSION="{" ".join(sorted(want))}"'
            )
    return out


def main(argv: list[str]) -> int:
    if argv:
        print("usage: check-kubernetes-minors.py", file=sys.stderr)
        return 2
    versions = repo.env_get_all("VERSION")
    found = problems(versions, repo.env_get_all("EXTENSION"))
    for p in found:
        print(f"error: {p}", file=sys.stderr)
    if not found:
        kept = ", ".join(f"{p} {v}" for p, v in versions.items() if _OLDER.fullmatch(p))
        print(f"kubernetes {versions[NEWEST]}, and before it: {kept}")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
