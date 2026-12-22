"""tools/vm.sh and an update of the image: /var is snapshotted before the first start on
another root, and only then. qemu is a stub that fails, which is far enough: the image is
pinned, and the snapshot taken, before it runs."""

from __future__ import annotations

import os
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]


@pytest.fixture
def vm(tmp_path):
    img, bin_dir, state = tmp_path / "img", tmp_path / "bin", tmp_path / "vms"
    img.mkdir()
    bin_dir.mkdir()
    for name in ("qemu-system-x86_64", "qemu-system-aarch64"):
        (bin_dir / name).write_text("#!/bin/sh\nexit 1\n")
        (bin_dir / name).chmod(0o755)
    env = {**os.environ, "PATH": f"{bin_dir}:{os.environ['PATH']}", "VM_STATE": str(state),
           "XDG_RUNTIME_DIR": str(tmp_path)}  # fmt: skip

    def image(root_hash: str) -> None:
        (img / "rootfs.erofs").write_text(root_hash)
        (img / "bzImage").write_text("kernel")
        (img / "rootfs.cmdline").write_text(
            f'root=/dev/dm-0 dm-mod.create="root,,,ro,0 8 verity sha256 {root_hash * 64} -"\n'
        )

    def start(*args: str) -> str:
        r = subprocess.run(
            [ROOT / "tools/vm.sh", "start", "dev", "--image", img, "--size", "256M", *args],
            env=env, capture_output=True, text=True,
        )  # fmt: skip
        assert (state / "dev/image/rootfs.cmdline").read_bytes() == (
            img / "rootfs.cmdline"
        ).read_bytes(), r.stderr
        return r.stdout

    def snapshots() -> list[Path]:
        return sorted((state / "dev/snapshots").glob("*"))

    return image, start, snapshots, state / "dev/var.img"


def test_a_new_machine_and_an_unchanged_image_take_no_snapshot(vm):
    image, start, snapshots, _ = vm
    image("a")
    start()
    start()
    assert snapshots() == []


def test_an_update_snapshots_var_as_the_old_image_left_it(vm):
    image, start, snapshots, var = vm
    image("a")
    start()
    with open(var, "r+b") as f:
        f.write(b"written by a")
    image("b")
    assert "restore dev auto-" in start()
    (snap,) = snapshots()
    assert snap.name.startswith("auto-")
    with open(snap / "var.img", "rb") as f:
        assert f.read(12) == b"written by a"
    assert "image " + "a" * 12 in (snap / "taken").read_text()


def test_only_the_last_two_are_kept_and_never_a_named_one(vm):
    image, start, snapshots, var = vm
    image("a")
    start()
    named = var.parent / "snapshots" / "mine"
    named.mkdir(parents=True)
    for stamp in ("20200101-000000", "20200102-000000"):
        (named.parent / f"auto-{stamp}").mkdir()
    image("b")
    start()
    names = [s.name for s in snapshots()]
    assert names[0] == "auto-20200102-000000" and names[-1] == "mine" and len(names) == 3


def test_no_snapshot_when_told(vm):
    image, start, snapshots, _ = vm
    image("a")
    start()
    image("b")
    start("--no-snapshot")
    assert snapshots() == []
