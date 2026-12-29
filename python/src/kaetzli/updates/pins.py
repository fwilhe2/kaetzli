"""The versions outside packages/ that a person bumps, for check-updates.py: what `kaetzli
cluster` installs (go/internal/cluster/addons/), the demo's test image, an example's nginx and
CI's grind.

An add-on's version is the tag of its own image in its manifest, which is upstream's file,
edited in addons.go; k8s_demo.py pins some of the same.
"""

from __future__ import annotations

import re
from dataclasses import dataclass

from kaetzli import repo
from kaetzli.updates import upstream
from kaetzli.updates.http import Http

ADDONS = "go/internal/cluster/addons"


@dataclass(frozen=True)
class Pin:
    file: str
    pattern: str  # the version is group 1; every match has to agree
    url: str  # of a release, {} its version
    github: str = ""
    index: str = ""  # a page to look in instead, {kubernetes} the version we ship
    regex: str = ""
    ignore: str = ""


def _addon(name: str, image: str, github: str) -> Pin:
    return Pin(
        f"{ADDONS}/{name}.yaml",
        rf"^\s*(?:- )?image: \S+/{re.escape(image)}:v([0-9.]+)$",
        f"https://github.com/{github}/releases/tag/v{{}}",
        github=github,
    )


PINS = {
    "cluster/calico": _addon("calico", "calico/node", "projectcalico/calico"),
    "cluster/flannel": _addon("flannel", "flannel-io/flannel", "flannel-io/flannel"),
    "cluster/headlamp": _addon("headlamp", "headlamp-k8s/headlamp", "kubernetes-sigs/headlamp"),
    "cluster/local-path": _addon(
        "local-path", "rancher/local-path-provisioner", "rancher/local-path-provisioner"
    ),
    "cluster/metrics-server": _addon(
        "metrics-server", "metrics-server/metrics-server", "kubernetes-sigs/metrics-server"
    ),
    # The Gateway API's definitions beside it are not here: they are the version this Traefik is
    # built with, held by TestTheGatewayAPIIsTraefiks.
    "cluster/traefik": _addon("traefik", "library/traefik", "traefik/traefik"),
    # Not agnhost's newest, but the one the Kubernetes we ship is tested with.
    "demo/agnhost": Pin(
        "python/src/kaetzli/k8s_demo.py",
        r"registry\.k8s\.io/e2e-test-images/agnhost:([0-9.]+)",
        "https://github.com/kubernetes/kubernetes/tree/master/test/images/agnhost",
        index="https://raw.githubusercontent.com/kubernetes/kubernetes/v{kubernetes}"
        "/test/utils/image/manifest.go",
        regex=r'configs\[Agnhost\] = Config\{[^"]*"agnhost", "([0-9.]+)"',
    ),
    # nginx's stable series have an even minor.
    "examples/nginx": Pin(
        "examples/nginx/Containerfile",
        r"^ARG NGINX_VERSION=([0-9.]+)$",
        "https://nginx.org/en/CHANGES",
        index="https://nginx.org/download/",
        regex=r"nginx-([0-9.]+)\.tar\.gz",
        ignore=r"[0-9]+\.[0-9]*[13579]\..*",
    ),
    # Dependabot moves the action, not the version it is told to install.
    "ci/grind": Pin(
        ".github/workflows/ci.yml",
        r"uses: fwilhe2/grind@[^\n]*\n(?:[^\n]*\n){0,3}? +version: v([0-9.]+)$",
        "https://github.com/fwilhe2/grind/releases/tag/v{}",
        github="fwilhe2/grind",
    ),
}
PREFIXES = tuple({name.split("/")[0] + "/" for name in PINS})


def pinned(name: str) -> str:
    pin = PINS[name]
    found = set(re.findall(pin.pattern, (repo.ROOT / pin.file).read_text(), re.M))
    if len(found) != 1:
        raise upstream.UpstreamError(f"{pin.file}: not one version of {name}")
    return found.pop()


def latest(name: str, current: str, http: Http) -> str:
    pin = PINS[name]
    index = pin.index
    if "{kubernetes}" in index:
        index = index.format(kubernetes=repo.env_get("kubernetes", "VERSION")[0])
    source = upstream.Source(name, current, "", "", pin.github, index,
                             regex=pin.regex, ignore=pin.ignore)  # fmt: skip
    return upstream.latest(source, http)


def url(name: str, version: str) -> str:
    return PINS[name].url.format(version)
