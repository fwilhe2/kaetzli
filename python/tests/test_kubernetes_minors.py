"""test/check-kubernetes-minors.py: each way the Kubernetes packages can be wrong is named."""

import pytest

from kaetzli import repo
from kaetzli.kubernetes_minors import problems

VERSIONS = {"containerd": "2.4.3", "kubernetes": "1.38.0", "kubernetes-1.37": "1.37.4"}
EXTENSIONS = {
    "containerd": "kubernetes kubernetes-1.37",
    "kubernetes": "kubernetes",
    "kubernetes-1.37": "kubernetes-1.37",
    "podman": "podman",
}


def test_the_packages_as_they_are():
    assert problems(repo.env_get_all("VERSION"), repo.env_get_all("EXTENSION")) == []


def test_the_newest_two_are_fine():
    assert problems(VERSIONS, EXTENSIONS) == []


@pytest.mark.parametrize(
    ("versions", "extensions", "says"),
    [
        ({"kubernetes": "1.39.0"}, {}, "add packages/kubernetes-1.38"),
        ({"kubernetes": "1.40.0"}, {}, "packages/kubernetes-1.37: 1.37 is not one of the two"),
        ({"kubernetes-1.37": "1.38.1"}, {}, "is 1.38.1, not a 1.37 release"),
        ({}, {"kubernetes-1.37": "kubernetes"}, "installs into EXTENSION='kubernetes'"),
        ({}, {"containerd": "kubernetes"}, "packages/containerd is in kubernetes; every node"),
    ],
)
def test_what_is_wrong_is_named(versions, extensions, says):
    found = problems(VERSIONS | versions, EXTENSIONS | extensions)
    assert any(says in p for p in found), found
