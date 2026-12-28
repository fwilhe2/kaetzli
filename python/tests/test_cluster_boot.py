"""kaetzli.boot.cluster's pure parts: the cached image and what `cluster status` says."""

from __future__ import annotations

from kaetzli.boot import cluster

HEAD = "MACHINE  STATE  ADDRESS  KUBERNETES  VERSION  DISK  IMAGE\n"


def status(**override: str) -> str:
    lines = {
        "router": f"running 10.77.0.1 - - 0.0/1G snapshot {cluster.TESTED}",
        "control-1": f"running 10.77.0.11 Ready v1.38.0 2.6/64G snapshot {cluster.TESTED}",
        "worker-1": f"running 10.77.0.21 Ready v1.38.0 2.6/64G snapshot {cluster.TESTED}",
    } | {k.replace("_", "-"): v for k, v in override.items()}
    return HEAD + "".join(f"test-{m} {line}\n" for m, line in lines.items()) + "\napi  https://x\n"


def test_every_machine_on_the_image():
    assert cluster.misplaced(status()) == []


def test_a_machine_left_behind_is_named():
    old = "running 10.77.0.21 Ready v1.38.0 2.6/64G snapshot 20261228.151414-1245"
    assert cluster.misplaced(status(worker_1=old)) == ["test-worker-1"]


def test_a_node_that_is_not_ready_or_not_there():
    sick = f"running 10.77.0.11 NotReady v1.38.0 2.6/64G snapshot {cluster.TESTED}"
    cordoned = f"running 10.77.0.21 Ready,cordoned v1.38.0 2.6/64G snapshot {cluster.TESTED}"
    assert cluster.misplaced(status(control_1=sick)) == ["test-control-1"]
    assert cluster.misplaced(status(worker_1=cordoned)) == ["test-worker-1"]
    assert cluster.misplaced(HEAD) == list(cluster.MACHINES)


def test_the_image_is_cached_with_its_extensions(tmp_path):
    img = tmp_path / "artifacts"
    for d in ("extensions", "confexts"):
        (img / d).mkdir(parents=True)
        (img / d / "kubernetes.raw").write_bytes(d.encode())
    for f in ("rootfs.erofs", "rootfs.cmdline", "bzImage"):
        (img / f).write_text(f)
    d = cluster.cache_image(tmp_path / "cache", cluster.TESTED, "amd64",
                            img / "rootfs.erofs", img / "bzImage")  # fmt: skip
    assert d.name == f"{cluster.TESTED}-amd64"
    assert (d / "extensions" / "kubernetes.raw").read_bytes() == b"extensions"
    assert (d / "confexts" / "kubernetes.raw").read_bytes() == b"confexts"
