"""tools/fetch-image.sh on a snapshot release: what gh's answer about SHA256SUMS decides.

The release is a directory, read with curl as file://, and gh is a stand-in.
"""

import hashlib
import os
import subprocess

import pytest

from kaetzli.repo import ROOT

NAME = "20261104.163955-812"
ASSETS = {
    "rootfs-amd64.erofs": b"root",
    "rootfs-amd64.cmdline": b"root=/dev/dm-0\n",
    "kernel-amd64": b"kernel",
    "podman-amd64.sysext.raw": b"podman",
}

# `attestation` is not a command of older ones (Ubuntu 26.10 has 2.46).
GH = """#!/bin/sh
case "$1 $2 $3" in
    "auth status "*) exit {auth} ;;
    "attestation verify --help") exit {known} ;;
    "attestation verify "*) echo "gh says: {verdict}"; exit {verdict} ;;
esac
exit 1
"""


@pytest.fixture
def fetch(tmp_path):
    release = tmp_path / "releases/download" / NAME
    release.mkdir(parents=True)
    for name, content in ASSETS.items():
        (release / name).write_bytes(content)
    sums = "".join(f"{hashlib.sha256(c).hexdigest()}  {n}\n" for n, c in ASSETS.items())
    (release / "SHA256SUMS").write_text(sums)
    out = tmp_path / "out"

    def run(auth=0, known=0, verdict=0):
        gh = tmp_path / "bin/gh"
        gh.parent.mkdir(exist_ok=True)
        gh.write_text(GH.format(auth=auth, known=known, verdict=verdict))
        gh.chmod(0o755)
        env = os.environ | {
            "PATH": f"{gh.parent}:{os.environ['PATH']}",
            "RELEASES": f"file://{tmp_path}/releases",
            "ARCH": "amd64",
            "OUT": str(out),
        }
        r = subprocess.run(
            [ROOT / "tools/fetch-image.sh", "--snapshot", NAME],
            env=env,
            capture_output=True,
            text=True,
        )
        return r.returncode, r.stdout + r.stderr, out

    return run


def test_a_verified_snapshot_is_installed(fetch):
    code, log, out = fetch()
    assert code == 0, log
    assert "signed: SHA256SUMS" in log
    assert (out / "bzImage").read_bytes() == b"kernel"
    assert (out / "extensions/podman.raw").read_bytes() == b"podman"


def test_a_signature_that_does_not_verify_is_a_refusal(fetch):
    code, log, out = fetch(verdict=1)
    assert code != 0
    assert "no attestation that verifies" in log
    assert not out.exists()


@pytest.mark.parametrize("gh", [{"auth": 1}, {"known": 1, "verdict": 1}], ids=["logged-out", "old"])
def test_a_gh_that_cannot_check_is_a_note(fetch, gh):
    code, log, out = fetch(**gh)
    assert code == 0, log
    assert "signature is not checked" in log
    assert (out / "rootfs.erofs").read_bytes() == b"root"
