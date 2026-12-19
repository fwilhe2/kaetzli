"""The Gardener release test/gardener.py provisions with (test/gardener.env): is it the
latest, does what is committed match it, and moving it.

    ./tools/check-gardener.py                 # pinned vs Gardener's latest release
    ./tools/check-gardener.py --json          # the shape update-packages.yml consumes
    ./tools/check-gardener.py verify          # test/gardener-init.sh and the digest vs upstream
    ./tools/check-gardener.py bump <version>  # VERSION, NODE_AGENT_DIGEST, KUBERNETES_MINORS, init.sh
    ./tools/check-gardener.py lock            # packages/kubernetes is a minor the pin supports

Four things move together and only `bump` writes them: VERSION; NODE_AGENT_DIGEST, the
index digest europe-docker.pkg.dev answers for node-agent:<VERSION> (both arches, so the
test pins one reference for either); and test/gardener-init.sh, Gardener's init.tpl.sh at
VERSION rendered by tools/gardener-render.go, Go's text/template with nodeinit's data;
KUBERNETES_MINORS, the release's SupportedVersions, which node-agent holds a kubelet to.
`verify` re-derives the last three from upstream and names whichever differs: a hand edit, a
re-render someone forgot, or a tag that was moved. Needs `go` on PATH and the network.
`bump` refuses a release that does not support packages/kubernetes' minor, and `lock`
(offline, CI's sources job) fails a kubernetes outside the pinned minors
(kaetzli.updates.kubernetes_lock).
The JSON entries carry "kind": "gardener", which the workflow turns into `bump`.
"""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys
import tempfile
from collections.abc import Callable
from pathlib import Path

from kaetzli import repo
from kaetzli.boot import gardener
from kaetzli.updates import kubernetes_lock, versort
from kaetzli.updates.http import FetchError, Http

RELEASES = "https://api.github.com/repos/gardener/gardener/releases/latest"
NOTES = "https://github.com/gardener/gardener/releases/tag/{}"
TEMPLATE = (
    "https://raw.githubusercontent.com/gardener/gardener/{}/"
    "pkg/component/extensions/operatingsystemconfig/nodeinit/templates/scripts/init.tpl.sh"
)
SUPPORTED = (
    "https://raw.githubusercontent.com/gardener/gardener/{}/"
    "pkg/utils/validation/kubernetesversion/version.go"
)
MANIFEST = (
    "https://europe-docker.pkg.dev/v2/gardener-project/releases/gardener/node-agent/manifests/{}"
)
INDEX = [
    "application/vnd.oci.image.index.v1+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
]
TAG = re.compile(r"v\d+\.\d+\.\d+")

Render = Callable[[str, str], str]  # (template, image) -> script


def latest(http: Http) -> str:
    tag = json.loads(http.github(RELEASES))["tag_name"]
    if not TAG.fullmatch(tag):
        raise ValueError(f"latest release tag {tag!r} is not vX.Y.Z")
    return tag


def digest(version: str, http: Http) -> str:
    value = http.header(MANIFEST.format(version), "Docker-Content-Digest", INDEX)
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", value):
        raise ValueError(f"node-agent:{version}: digest {value!r} is not sha256")
    return value


def supported(version: str, http: Http) -> list[str]:
    """SupportedVersions in Gardener's pkg/utils/validation/kubernetesversion at version."""
    source = http.get(SUPPORTED.format(version))
    m = re.search(r"(?m)^var SupportedVersions = \[\]string\{([^}]*)\}", source)
    if not m:
        raise ValueError(f"no SupportedVersions in kubernetesversion/version.go at {version}")
    minors = re.findall(r'"([^"]*)"', m.group(1))
    if not minors or not all(kubernetes_lock.MINOR.fullmatch(v) for v in minors):
        raise ValueError(f"SupportedVersions at {version} is {minors}, not a list of minors")
    return sorted(minors, key=lambda v: tuple(map(int, v.split("."))))


def go_render(template: str, image: str) -> str:
    """tools/gardener-render.go, by the Go on PATH."""
    with tempfile.TemporaryDirectory() as d:
        path = Path(d) / "init.tpl.sh"
        path.write_text(template)
        return subprocess.run(
            ["go", "run", str(repo.ROOT / "tools" / "gardener-render.go"), str(path), image],
            cwd=d,
            env={**os.environ, "GOFLAGS": "-mod=mod", "GO111MODULE": "off"},
            check=True,
            capture_output=True,
            text=True,
        ).stdout


def derive(version: str, http: Http, render: Render) -> tuple[str, str, list[str]]:
    """(digest, init.sh, Kubernetes minors) for a release, from upstream."""
    d = digest(version, http)
    init = render(http.get(TEMPLATE.format(version)), gardener.image(version, d))
    return d, init, supported(version, http)


def report(as_json: bool, root: Path, http: Http) -> int:
    current, _ = gardener.pinned(root)
    try:
        newest = latest(http)
    except (FetchError, ValueError, KeyError) as e:
        print(f"error: gardener: could not read the latest release: {e}", file=sys.stderr)
        return 1
    updates = []
    if versort.newer(current.removeprefix("v"), newest.removeprefix("v")):
        url = NOTES.format(newest)
        updates.append({"package": "gardener", "kind": "gardener", "current": current,
                        "latest": newest, "url": url})  # fmt: skip
        if not as_json:
            print(f"{'gardener':<12} {current:<10} -> {newest:<10} {url}")
    elif not as_json:
        print(f"{'gardener':<12} {current:<10} up to date")
    if as_json:
        print(json.dumps(updates, separators=(",", ":")))
    return 0


def verify(root: Path, http: Http, render: Render) -> int:
    version, pinned_digest = gardener.pinned(root)
    _, pinned_minors = kubernetes_lock.pin(root)
    want_digest, want_init, want_minors = derive(version, http, render)
    wrong = []
    if pinned_digest != want_digest:
        wrong.append(
            f"{gardener.PIN}: NODE_AGENT_DIGEST is {pinned_digest}, but node-agent:{version} "
            f"is {want_digest} (a moved tag?)"
        )
    if (root / gardener.INIT).read_text() != want_init:
        wrong.append(
            f"{gardener.INIT} is not Gardener's init.tpl.sh at {version} as rendered "
            f"(./tools/check-gardener.py bump {version} rewrites it)"
        )
    if pinned_minors != want_minors:
        wrong.append(
            f"{gardener.PIN}: KUBERNETES_MINORS is {' '.join(pinned_minors)}, but Gardener "
            f"{version} supports {' '.join(want_minors)}"
        )
    for line in wrong:
        print(f"error: {line}", file=sys.stderr)
    if not wrong:
        print(f"gardener {version}: digest, Kubernetes minors and {gardener.INIT} match upstream")
    return 1 if wrong else 0


def bump(version: str, root: Path, http: Http, render: Render, kubernetes: str) -> int:
    if not TAG.fullmatch(version):
        print(f"error: {version!r} is not a Gardener release tag (vX.Y.Z)", file=sys.stderr)
        return 2
    new_digest, new_init, new_minors = derive(version, http, render)
    if wrong := kubernetes_lock.check(kubernetes, version, new_minors):
        print(f"error: not bumped: {wrong[0]}", file=sys.stderr)
        return 1
    pin = root / gardener.PIN
    text = pin.read_text()
    text = re.sub(r'(?m)^VERSION=".*"$', f'VERSION="{version}"', text)
    text = re.sub(r'(?m)^NODE_AGENT_DIGEST=".*"$', f'NODE_AGENT_DIGEST="{new_digest}"', text)
    minors = " ".join(new_minors)
    text = re.sub(r'(?m)^KUBERNETES_MINORS=".*"$', f'KUBERNETES_MINORS="{minors}"', text)
    pin.write_text(text)
    (root / gardener.INIT).write_text(new_init)
    if gardener.pinned(root) != (version, new_digest) or kubernetes_lock.pin(root)[1] != new_minors:
        print(f"error: {gardener.PIN} did not take the new pins", file=sys.stderr)
        return 1
    print(f"gardener {version}: {new_digest}, Kubernetes {minors}, {gardener.INIT} rendered")
    return 0


def lock(kubernetes: str, root: Path) -> int:
    wrong = kubernetes_lock.check(kubernetes, *kubernetes_lock.pin(root))
    for line in wrong:
        print(f"error: {line}", file=sys.stderr)
    if not wrong:
        print(f"kubernetes {kubernetes}: a minor Gardener {gardener.pinned(root)[0]} supports")
    return 1 if wrong else 0


def main(argv: list[str], root: Path | None = None, http: Http | None = None,
         render: Render = go_render, kubernetes: str | None = None) -> int:  # fmt: skip
    root = root or repo.enter_root()
    http = http or Http()
    if kubernetes is None:
        (kubernetes,) = repo.env_get("kubernetes", "VERSION")
    if argv == ["lock"]:
        return lock(kubernetes, root)
    if argv in ([], ["--json"]):
        return report(argv == ["--json"], root, http)
    if argv == ["verify"]:
        return verify(root, http, render)
    if len(argv) == 2 and argv[0] == "bump":
        return bump(argv[1], root, http, render, kubernetes)
    print(__doc__.split("\n\n")[1], file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
