"""The versions of what `kaetzli cluster` installs (go/internal/cluster/addons/), for
check-updates.py, which names them cluster/<add-on>.

The version is the tag of the add-on's own image in its manifest. A person bumps one: the
manifest is upstream's file, edited in addons.go, and k8s_demo.py pins some of the same.
"""

from __future__ import annotations

import re

from kaetzli import repo
from kaetzli.updates import upstream
from kaetzli.updates.http import Http

DIR = "go/internal/cluster/addons"
PREFIX = "cluster/"

# The image, and the GitHub repository whose releases it follows.
ADDONS = {
    "calico": ("calico/node", "projectcalico/calico"),
    "flannel": ("flannel-io/flannel", "flannel-io/flannel"),
    "headlamp": ("headlamp-k8s/headlamp", "kubernetes-sigs/headlamp"),
    "local-path": ("rancher/local-path-provisioner", "rancher/local-path-provisioner"),
    "metrics-server": ("metrics-server/metrics-server", "kubernetes-sigs/metrics-server"),
    "traefik": ("library/traefik", "traefik/traefik"),
}


def names() -> list[str]:
    return [PREFIX + name for name in ADDONS]


def pinned(name: str) -> str:
    image = ADDONS[name][0]
    text = (repo.ROOT / DIR / f"{name}.yaml").read_text()
    found = set(re.findall(rf"^\s*(?:- )?image: \S+/{re.escape(image)}:v([0-9.]+)$", text, re.M))
    if len(found) != 1:
        raise upstream.UpstreamError(f"{DIR}/{name}.yaml: not one version of {image}")
    return found.pop()


def latest(name: str, current: str, http: Http) -> str:
    source = upstream.Source(PREFIX + name, current, "", "", github=ADDONS[name][1])
    return upstream.latest(source, http)


def url(name: str, version: str) -> str:
    return f"https://github.com/{ADDONS[name][1]}/releases/tag/v{version}"
