"""packages/kubernetes is held to a minor the pinned Gardener release supports.

Gardener's node-agent refuses to bootstrap a node whose kubelet is a minor it does not
list (pkg/utils/validation/kubernetesversion: `unsupported kubernetes version "1.38.0"`),
and Gardener adds a minor weeks after Kubernetes releases it. test/gardener.env pins that
list beside the release, as KUBERNETES_MINORS: `tools/check-gardener.py bump` writes it
and refuses a release that drops our minor, `verify` holds it to upstream, check-updates
proposes no kubernetes outside it, and `tools/check-gardener.py lock` (CI's sources job)
fails a kubernetes pin outside it, a hand bump included.
"""

from __future__ import annotations

import re
import subprocess
from collections.abc import Callable
from pathlib import Path

from kaetzli import repo

PIN = "test/gardener.env"
MINOR = re.compile(r"\d+\.\d+")


def minor(version: str) -> str:
    """1.37.4 -> 1.37."""
    m = re.match(r"(\d+\.\d+)(\.|$)", version)
    if not m:
        raise ValueError(f"{version!r} is not a Kubernetes version")
    return m.group(1)


def pin(root: Path | None = None) -> tuple[str, list[str]]:
    """Gardener's VERSION and KUBERNETES_MINORS from test/gardener.env, read by bash."""
    out = subprocess.run(
        [
            "bash",
            "-c",
            'source "$1"; printf "%s\\n%s" "$VERSION" "$KUBERNETES_MINORS"',
            "bash",
            PIN,
        ],
        cwd=root or repo.ROOT,
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    version, _, listed = out.partition("\n")
    minors = listed.split()
    if not minors or not all(MINOR.fullmatch(m) for m in minors):
        raise ValueError(f"{PIN}: KUBERNETES_MINORS is {listed!r}, not a list of minors")
    return version, minors


def hold(root: Path | None = None) -> Callable[[str], bool]:
    """Whether the pinned Gardener bootstraps a kubelet at a version (the pin read once)."""
    minors = set(pin(root)[1])

    def allows(version: str) -> bool:
        try:
            return minor(version) in minors
        except ValueError:
            return False

    return allows


def check(kubernetes: str, gardener: str, minors: list[str]) -> list[str]:
    """What is wrong with a kubernetes version against a Gardener's minors: [] or one line."""
    if minor(kubernetes) in minors:
        return []
    return [
        f"packages/kubernetes is {kubernetes}, but Gardener {gardener} ({PIN}) supports "
        f"{' '.join(minors)}: hold kubernetes at {minors[-1]}.x until a Gardener release "
        f"supports {minor(kubernetes)} (./tools/check-gardener.py bump)"
    ]
