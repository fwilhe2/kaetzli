"""tools/verify-signature.sh: a tarball against upstream's signature and the pinned key,
with a throwaway key and a file:// upstream. The .tar.sign cases are kernel.org's shape,
where what is signed is the tar and what is downloaded is compressed."""

from __future__ import annotations

import gzip
import hashlib
import lzma
import os
import shutil
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
TAR = b"not really a tar, but bytes\n" * 1000

pytestmark = pytest.mark.skipif(
    not (shutil.which("gpg") and shutil.which("gpgv")), reason="needs gpg and gpgv"
)


@pytest.fixture(scope="module")
def signer(tmp_path_factory):
    home = tmp_path_factory.mktemp("gnupg")
    home.chmod(0o700)
    env = {**os.environ, "GNUPGHOME": str(home)}

    def gpg(*args, stdin=b""):
        return subprocess.run(
            ["gpg", "--batch", "--quiet", "--pinentry-mode", "loopback", "--passphrase", "", *args],
            input=stdin, check=True, capture_output=True, env=env,
        ).stdout  # fmt: skip

    gpg("--quick-generate-key", "Upstream <upstream@example.org>", "ed25519", "sign", "never")
    yield gpg
    subprocess.run(["gpgconf", "--kill", "all"], env=env, check=False)


def tree(tmp_path, signer, suffix, compress, sig_suffix, signed, check="pkg"):
    """A checkout of `pkg`, whose signature covers `signed`, and `tools`, which FOLLOWS it;
    `check` is the one verified."""
    repo = tmp_path / "repo"
    (repo / "tools").mkdir(parents=True)
    for f in ("lib.sh", "verify-signature.sh", "fetch-sources.sh"):
        shutil.copy(ROOT / "tools" / f, repo / "tools" / f)
    data = compress(TAR)
    (repo / "downloads").mkdir()
    (repo / "downloads" / f"pkg-1.tar.{suffix}").write_bytes(data)
    upstream = tmp_path / "upstream"
    upstream.mkdir()
    sig = signer("--armor", "--detach-sign", stdin=signed(data))
    (upstream / f"pkg-1.tar{sig_suffix}").write_bytes(sig)
    pkg = repo / "packages" / "pkg"
    pkg.mkdir(parents=True)
    (pkg / "upstream-key.asc").write_bytes(signer("--armor", "--export"))
    (pkg / "env.sh").write_text(
        'VERSION="1"\nPACKAGE="pkg-1"\n'
        f'TARBALL="pkg-1.tar.{suffix}"\nURL="file://{upstream}/$TARBALL"\n'
        f'SIG_URL="file://{upstream}/pkg-1.tar{sig_suffix}"\n'
        f'SHA256="{hashlib.sha256(data).hexdigest()}"\n'
    )
    follower = repo / "packages" / "tools"
    follower.mkdir()
    (follower / "env.sh").write_text("source packages/pkg/env.sh\nFOLLOWS=pkg\n")
    return subprocess.run(
        ["./tools/verify-signature.sh", check], cwd=repo, capture_output=True, text=True
    )


COMPRESS = {"xz": lzma.compress, "gz": gzip.compress}


@pytest.mark.parametrize("suffix", COMPRESS)
def test_a_tar_sign_covers_the_uncompressed_tar(tmp_path, signer, suffix):
    r = tree(tmp_path, signer, suffix, COMPRESS[suffix], ".sign", lambda _: TAR)
    assert r.returncode == 0, r.stderr
    assert "good signature" in r.stdout


def test_any_other_signature_covers_the_download(tmp_path, signer):
    r = tree(tmp_path, signer, "xz", lzma.compress, ".xz.sig", lambda data: data)
    assert r.returncode == 0, r.stderr


@pytest.mark.parametrize("sig_suffix", [".sign", ".xz.sig"])
def test_a_signature_of_something_else_fails(tmp_path, signer, sig_suffix):
    r = tree(tmp_path, signer, "xz", lzma.compress, sig_suffix, lambda _: b"other bytes")
    assert r.returncode == 1
    assert "does not verify" in r.stderr


def test_a_package_that_follows_another_is_held_to_its_key(tmp_path, signer):
    """linux-tools: the kernel's tarball and SIG_URL, so the kernel's key, not a copy."""
    r = tree(tmp_path, signer, "xz", lzma.compress, ".sign", lambda _: TAR, check="tools")
    assert r.returncode == 0, r.stderr
    assert "good signature from a key in packages/pkg/upstream-key.asc" in r.stdout


def test_a_follower_of_a_badly_signed_package_fails(tmp_path, signer):
    r = tree(tmp_path, signer, "xz", lzma.compress, ".sign", lambda _: b"other", check="tools")
    assert r.returncode == 1
    assert "does not verify" in r.stderr
    assert "pin-upstream-key.sh pkg" in r.stderr
