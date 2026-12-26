"""tools/k8s-demo.py against the bash version it replaced: the router's and the nodes'
qemu command lines, the ssh_config the nodes are reached through and what booting them
prints, for two nodes. fixtures/k8s-demo/ is what tools/k8s-demo.sh's boot_router and
boot_node produced (up's first steps, but for `down`), through
fixtures/qemu/record_qemu.py, with the temporary directory, the ssh key and each disk's
random machine ID as placeholders, the router's edited for its load balancer since. The
cluster itself (kubeadm, flannel, the demo) needs KVM and the network, and is
test/k8s.py's, on CI's image."""

from __future__ import annotations

import os
import re
import shutil
import subprocess
import sys
import time
from pathlib import Path

import pytest

from kaetzli import k8s_demo, repo
from kaetzli.qemu import machine

FIXTURES = os.path.join(os.path.dirname(__file__), "fixtures")
GUESTS = ("k8s-router", "k8s-1", "k8s-2")


@pytest.fixture
def setup(tmp_path, monkeypatch):
    img = tmp_path / "img"
    for d in ("extensions", "confexts"):
        (img / d).mkdir(parents=True)
        (img / d / "kubernetes.raw").write_bytes(b"\0")
        (img / d / "kubernetes.dm-verity").write_text(f"0 8 verity 1 @DEV@ @DEV@ {d}\n")
    (img / "rootfs.erofs").write_bytes(b"\0" * 512)
    (img / "bzImage").write_bytes(b"\0")
    (img / "rootfs.cmdline").write_text(
        'root=/dev/dm-0 ro dm-mod.create="root,,,ro,0 8 verity" dm-mod.waitfor=/dev/vda\n'
    )
    bin_dir = tmp_path / "bin"
    bin_dir.mkdir()
    for name in ("qemu-system-x86_64", "qemu-system-aarch64"):
        (bin_dir / name).write_text(
            f'#!/bin/sh\nexec {sys.executable} {FIXTURES}/qemu/record_qemu.py "$@"\n'
        )
        (bin_dir / name).chmod(0o755)
    state = tmp_path / "state"
    (state / "ssh").mkdir(parents=True)
    subprocess.run(
        ["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "test",
         "-f", str(state / "ssh" / "id_ed25519")],
        check=True,
    )  # fmt: skip
    env = {
        k: v
        for k, v in os.environ.items()
        if not k.startswith(("QEMU_", "SSH_")) and k not in ("ARCH", "MEM", "CPUS", "SYSEXTS")
    }
    env.update(
        PATH=f"{bin_dir}:{env['PATH']}", ROOTFS=str(img / "rootfs.erofs"),
        KERNEL=str(img / "bzImage"), NODES="2", SSH_PORT="2299", SSH_KEEP_KEY="1", ARCH="amd64",
    )  # fmt: skip
    for k in list(os.environ):
        if k.startswith(("QEMU_", "SSH_")) or k in ("ARCH", "MEM", "CPUS", "SYSEXTS"):
            monkeypatch.delenv(k)
    for k, v in env.items():
        monkeypatch.setenv(k, v)
    monkeypatch.setattr(machine, "kvm_usable", lambda: True)
    return state, env


def normalize(data: bytes, tmp) -> bytes:
    """The temporary directory, the ssh key and each disk's random machine ID as
    placeholders, so that a recording compares."""
    data = data.replace(str(tmp).encode(), b"<tmp>")
    data = re.sub(rb"(ssh\.authorized_keys\.root:)[A-Za-z0-9+/=]+", rb"\1<key>", data)
    return re.sub(rb"(systemd\.machine_id=)[0-9a-f]{32}", rb"\1<machine-id>", data)


def collect(state) -> dict[str, bytes]:
    # The guests are started in the background: wait for what they record.
    for _ in range(100):
        if all((state / f"{g}.pid.argv").exists() for g in GUESTS):
            break
        time.sleep(0.1)
    time.sleep(0.2)
    got = {g: (state / f"{g}.pid.argv").read_bytes() for g in GUESTS}
    got["ssh_config"] = (state / "ssh_config").read_bytes()
    return got


def reset(state) -> None:
    """Back to before the boot, but for the key and each /var disk's machine ID, which the
    second run reuses as a second boot of the same disks would."""
    for p in state.iterdir():
        if p.name != "ssh" and not p.name.endswith((".machine-id", "-var.img")):
            shutil.rmtree(p) if p.is_dir() else p.unlink()


GOLDEN = os.path.join(FIXTURES, "k8s-demo")


def test_the_guests_are_the_bash_versions(setup, capfd, monkeypatch, tmp_path):
    state, _ = setup
    monkeypatch.chdir(repo.ROOT)
    monkeypatch.setattr(k8s_demo, "STATE", state)
    cluster = k8s_demo.Cluster.from_env(k8s_demo.base_machine())
    cluster.boot_router()
    cluster.boot_node(1)
    cluster.boot_node(2)
    got = {k: normalize(v, tmp_path) for k, v in collect(state).items()}
    got["stdout"] = normalize(capfd.readouterr().out.encode(), tmp_path)
    want = {k: Path(GOLDEN, k).read_bytes() for k in got}
    assert got == want


def test_down_returns_for_a_guest_this_process_started(tmp_path, monkeypatch):
    # test/k8s.py runs up and down in one process, so the qemus are its children: one
    # that has exited stays a zombie until reaped, and kill(pid, 0) still finds it.
    monkeypatch.setattr(k8s_demo, "STATE", tmp_path)
    guest = subprocess.Popen(["sleep", "60"])
    (tmp_path / "k8s-1.pid").write_text(f"{guest.pid}\n")
    deadline = time.monotonic() + 10
    monkeypatch.setattr(
        k8s_demo.time,
        "sleep",
        lambda s: time.monotonic() < deadline or pytest.fail("down waits on a zombie"),
    )
    k8s_demo.down()
    assert not tmp_path.exists()


CALICO_ENV = (
    b"          env:\n"
    b"            # - name: CALICO_IPV4POOL_CIDR\n"
    b'            #   value: "192.168.0.0/16"\n'
    b"            - name: FELIX_HEALTHENABLED\n"
    b'              value: "true"\n'
)


def test_calico_gets_the_pod_cidr_and_felix_its_dataplane():
    edited = k8s_demo.calico_edit(CALICO_ENV)
    assert (
        b"            - name: CALICO_IPV4POOL_CIDR\n"
        + f'              value: "{k8s_demo.POD_CIDR}"\n'.encode()
    ) in edited
    assert b"192.168.0.0/16" not in edited
    after_health = edited.split(b'name: FELIX_HEALTHENABLED\n              value: "true"\n')[1]
    assert after_health.startswith(
        b'            - name: FELIX_NFTABLESMODE\n              value: "Disabled"\n'
        b'            - name: FELIX_IPTABLESBACKEND\n              value: "NFT"\n'
    )


@pytest.mark.parametrize(
    "manifest", [CALICO_ENV.replace(b"# - name: CALICO_IPV4POOL_CIDR", b"# moved"), CALICO_ENV * 2]
)
def test_a_calico_manifest_whose_anchors_moved_is_an_error(manifest):
    with pytest.raises(k8s_demo.Failed):
        k8s_demo.calico_edit(manifest)


def test_the_datapath_defaults_to_flannel_and_refuses_others():
    assert k8s_demo.datapath({}) == "flannel-nftables"
    assert k8s_demo.datapath({"DATAPATH": "calico-iptables"}) == "calico-iptables"
    with pytest.raises(k8s_demo.Refused, match="one of flannel-nftables, calico-iptables"):
        k8s_demo.datapath({"DATAPATH": "cilium"})


def test_every_datapath_is_checked_on_the_nodes():
    assert set(k8s_demo.DATAPATH_CHECKS) == set(k8s_demo.DATAPATHS)
    for checks in k8s_demo.DATAPATH_CHECKS.values():
        for _, test in checks:
            assert subprocess.run(["bash", "-n", "-c", test]).returncode == 0


def test_local_path_gets_var_the_demos_image_and_is_the_default_class():
    manifest = b"\n".join(anchor for anchor, _ in k8s_demo.LOCAL_PATH_EDITS)
    edited = k8s_demo.local_path_edit(manifest)
    assert b"/opt/" not in edited and b"busybox" not in edited
    assert b'"paths":["/var/lib/local-path-provisioner"]' in edited
    assert b'is-default-class: "true"' in edited
    with pytest.raises(k8s_demo.Failed):
        k8s_demo.local_path_edit(manifest.replace(b"/opt/", b"/srv/"))


def test_storage_defaults_to_none_and_refuses_others():
    assert k8s_demo.storage({}) == "none"
    assert k8s_demo.storage({"STORAGE": "local-path"}) == "local-path"
    with pytest.raises(k8s_demo.Refused, match="one of none, local-path"):
        k8s_demo.storage({"STORAGE": "ceph"})


def test_nodes_boot_the_extension_asked_for(setup, monkeypatch):
    state, _ = setup
    monkeypatch.setattr(k8s_demo, "STATE", state)
    monkeypatch.setenv("K8S_EXTENSION", "kubernetes-1.37")
    with pytest.raises(k8s_demo.Refused, match=r"extensions/kubernetes-1\.37\.raw"):
        k8s_demo.base_machine()
    img = Path(os.environ["ROOTFS"]).parent
    for d in ("extensions", "confexts"):
        for f in ("raw", "dm-verity"):
            shutil.copy(img / d / f"kubernetes.{f}", img / d / f"kubernetes-1.37.{f}")
    assert k8s_demo.Cluster.from_env(k8s_demo.base_machine()).extension == "kubernetes-1.37"


def test_restart_runs_the_same_command_line_again(tmp_path, monkeypatch):
    monkeypatch.setattr(k8s_demo, "STATE", tmp_path)
    monkeypatch.setattr(k8s_demo, "quiet_ssh", lambda n, *args: True)
    with pytest.raises(k8s_demo.Refused, match="no node k8s-1"):
        k8s_demo.restart(1)
    console = tmp_path / "k8s-1.console.log"
    k8s_demo.argv_file(console).write_text('["echo", "booted"]')
    console.write_text("first boot\n")
    k8s_demo.restart(1)
    deadline = time.monotonic() + 10
    while "booted" not in console.read_text() and time.monotonic() < deadline:
        time.sleep(0.05)
    assert console.read_text() == "first boot\nbooted\n"


def test_control_planes_come_first_and_leave_two_workers():
    def cluster(**env):
        return k8s_demo.Cluster.from_env(None, env)

    assert (cluster().nodes, list(cluster().workers)) == (3, [2, 3])
    three = cluster(CONTROL_PLANES="3")
    assert (three.nodes, list(three.workers)) == (5, [4, 5])
    assert list(cluster(CONTROL_PLANES="3", NODES="4").workers) == [4]


@pytest.mark.parametrize("control_planes, nodes", [("3", "3"), ("0", "3")])
def test_a_cluster_without_a_worker_or_a_control_plane_is_refused(
    setup, monkeypatch, control_planes, nodes
):
    monkeypatch.setattr(k8s_demo, "STATE", setup[0])
    monkeypatch.setenv("CONTROL_PLANES", control_planes)
    monkeypatch.setenv("NODES", nodes)
    with pytest.raises(k8s_demo.Refused, match="CONTROL_PLANES="):
        k8s_demo.up()


def test_the_router_balances_over_every_control_plane_and_fits_the_command_line(setup, monkeypatch):
    monkeypatch.setattr(k8s_demo, "STATE", setup[0])
    monkeypatch.setenv("CONTROL_PLANES", "3")
    monkeypatch.setenv("NODES", "9")
    m, _, _ = k8s_demo.Cluster.from_env(k8s_demo.base_machine()).router_machine()
    unit = k8s_demo.b64(
        "[Service]\nImportCredential=k8s-api\nRestart=on-failure\n"
        "ExecStart=/usr/bin/bash %d/k8s-api 10.0.0.11 10.0.0.12 10.0.0.13\n"
    )
    argv = m.argv()
    append = argv[argv.index("-append") + 1]
    assert unit in append
    # The real root's table is longer than the fixture's, by less than this.
    assert len(append) + 400 < 2048
    names = [a.split(",")[0].removeprefix("name=") for a in argv if a.startswith("name=opt/")]
    assert len(names) == 2 and all(len(n) <= 55 for n in names)


def test_the_balancer_is_bash():
    assert subprocess.run(["bash", "-n"], input=k8s_demo.BALANCER, text=True).returncode == 0


def joined(monkeypatch, n: int) -> str:
    sent = []

    def ssh(node, *args, input=None, **kwargs):
        sent.append((input or b"").decode())
        return subprocess.CompletedProcess([], 0)

    monkeypatch.setattr(k8s_demo, "node_ssh", ssh)
    k8s_demo.Cluster(None, nodes=5, control_planes=3, certificate_key="c0de").join(n)
    return sent[0]


def test_a_control_plane_node_joins_as_one_and_a_worker_does_not(monkeypatch):
    third, fourth = joined(monkeypatch, 3), joined(monkeypatch, 4)
    assert 'controlPlane:\n  certificateKey: "c0de"\n' in third
    assert "advertiseAddress: 10.0.0.13\n" in third
    assert "controlPlane:" not in fourth
    for config in (third, fourth):
        assert "apiServerEndpoint: 10.0.0.1:6443\n" in config


def test_kubectl_runs_on_the_first_node_that_does(tmp_path, monkeypatch):
    monkeypatch.setattr(k8s_demo, "STATE", tmp_path)
    assert k8s_demo.api_node() == 1
    for name, pid in (("k8s-router", 10), ("k8s-1", 11), ("k8s-2", 12), ("k8s-10", 20)):
        (tmp_path / f"{name}.pid").write_text(f"{pid}\n")
    monkeypatch.setattr(k8s_demo, "alive", lambda pid: pid != 11)
    assert k8s_demo.api_node() == 2
