"""DEPENDS= in env.sh: build.sh puts those packages' headers and libraries in the sysroot, and
CI builds them one job earlier. Both are one level deep."""

import subprocess

from kaetzli import repo


def depends():
    found = {p: repo.env_get(p, "DEPENDS")[0].split() for p in repo.all_packages()}
    return {p: d for p, d in found.items() if d}


def test_a_dependency_is_a_base_package_with_none_of_its_own():
    for pkg, deps in depends().items():
        for dep in deps:
            assert dep in repo.all_packages(), pkg
            of_its_own, extension, no_sysroot = repo.env_get(
                dep, "DEPENDS", "EXTENSION", "NO_SYSROOT"
            )
            assert not of_its_own, f"{pkg} -> {dep} -> {of_its_own}"
            assert not extension and not no_sysroot, f"{pkg} -> {dep}"


def test_lib_sh_lists_them():
    out = subprocess.run(
        ["bash", "-c", "source tools/lib.sh; depended_packages"],
        cwd=repo.ROOT, check=True, capture_output=True, text=True,
    ).stdout.split()  # fmt: skip
    assert out == sorted({d for deps in depends().values() for d in deps})


def test_what_links_openssl_is_compiled_against_ours():
    """sid's is 4.x, and ours stays on the 3.5 LTS."""
    assert {p for p, d in depends().items() if "openssl" in d} == {"curl", "openssh"}
