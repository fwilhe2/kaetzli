"""The launcher (go/cmd/kaetzli) boots the machine the harness boots.

Its qemu command line is a second copy of kaetzli.qemu's pc profile
(docs/proposals/launcher.md). `kaetzli print-argv` prints what `start` would run, and this
holds it to kaetzli.qemu.Machine's for the same machine: a /var disk, extensions, the ssh
forward and key, the hostname, reboot in place. What is the launcher's own — its console
and QMP on Unix sockets — is given to the Machine as its display arguments and as the tail.
"""

import base64
import hashlib
import json
import shutil
import subprocess
from pathlib import Path

import pytest

from kaetzli import k8s_demo, repo
from kaetzli.qemu import Machine

needs_go = pytest.mark.skipif(not shutil.which("go"), reason="needs go")


@pytest.fixture(scope="module")
def launcher(tmp_path_factory) -> Path:
    if not shutil.which("go"):
        pytest.skip("needs go")
    out = tmp_path_factory.mktemp("bin") / "kaetzli"
    subprocess.run(
        ["go", "build", "-o", str(out), "./cmd/kaetzli"], cwd=repo.ROOT / "go", check=True
    )
    return out


@pytest.fixture
def image(tmp_path) -> Path:
    d = tmp_path / "image"
    files = {
        "rootfs.erofs": "",
        "bzImage": "",
        "rootfs.cmdline": "root=/dev/dm-0 ro rootfstype=erofs dm-mod.waitfor=/dev/vda "
        'dm-mod.create="root,,,ro,0 8 verity 1 /dev/vda /dev/vda 4096 4096 1 1 sha256 ab cd"\n',
        "extensions/podman.raw": "",
        "extensions/podman.dm-verity": "0 8 verity 1 @DEV@ @DEV@ 4096 4096 1 1 sha256 ef 01\n",
        "extensions/kubernetes.raw": "",
        "extensions/kubernetes.dm-verity": "0 9 verity 1 @DEV@ @DEV@ 4096 4096 1 1 sha256 23 45\n",
        "confexts/kubernetes.raw": "",
        "confexts/kubernetes.dm-verity": "0 1 verity 1 @DEV@ @DEV@ 4096 4096 1 1 sha256 67 89\n",
    }
    for name, content in files.items():
        p = d / name
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(content)
    return d


def _both(launcher, image, tmp_path, *, arch, kvm, exts, secureboot=None):
    var = tmp_path / "vm" / "var.img"
    var.parent.mkdir()
    var.write_bytes(b"")
    Path(f"{var}.machine-id").write_text("0123456789abcdef0123456789abcdef")
    pub = tmp_path / "vm" / "id_ed25519.pub"
    pub.write_text("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample kaetzli-dev@host\n")
    log = tmp_path / "vm" / "console.log"
    argv = ["print-argv", "--arch", arch, "--accel", "kvm" if kvm else "",
            "--mem", "3072", "--cpus", "4", "--image", str(image), "--var", str(var),
            "--ssh-port", "2201", "--pubkey", str(pub), "--hostname", "dev",
            "--console", "/run/c.sock", "--qmp", "/run/q.sock", "--log", str(log)]  # fmt: skip
    for e in exts:
        argv += ["--ext", e]
    if secureboot:
        argv += ["--secureboot", str(secureboot)]
    got = json.loads(subprocess.run([str(launcher), *argv], capture_output=True, text=True,
                                    check=True).stdout)  # fmt: skip

    # The same machine.
    display = [
        "-display", "none", "-monitor", "none",
        "-chardev", f"socket,id=con,path=/run/c.sock,server=on,wait=off,logfile={log}",
        "-serial", "chardev:con",
    ]  # fmt: skip
    m = Machine(
        rootfs=str(image / "rootfs.erofs"), kernel=str(image / "bzImage"),
        init="/usr/lib/systemd/systemd", arch=arch, profile="pc", mem="3072", cpus="4",
        var_disk=str(var), sysexts=list(exts), extensions=str(image),
        display_args=display, reboot=True, kvm=kvm, secureboot=str(secureboot or ""),
    )  # fmt: skip
    if secureboot:
        # What ssh_setup sets for the key, and the hostname the stub would ignore on
        # the command line, as a credential.
        m.ssh_pub = str(pub)
        m.fwcfg_credentials = ["system.hostname=dev"]
        m.setup()
    m.nic_extra = ",hostfwd=tcp:127.0.0.1:2201-:22"
    m.append_extra = (
        " systemd.set_credential_binary=ssh.authorized_keys.root:"
        + base64.b64encode(pub.read_bytes()).decode()
        + " systemd.hostname=dev"
    )
    want = [m.qemu, *m.argv(), "-qmp", "unix:/run/q.sock,server=on,wait=off"]
    if secureboot:
        # The harness boots a fresh copy of the variables each time; the launcher a store of
        # the machine's own, which it writes before each start.
        want = [
            f"if=pflash,format=raw,unit=1,file={secureboot / 'ovmf-vars.fd'}"
            if a.startswith("if=pflash,format=raw,unit=1,")
            else a
            for a in want
        ]
    return got, want


@needs_go
@pytest.mark.parametrize("arch", ["amd64", "arm64"])
@pytest.mark.parametrize("kvm", [True, False])
@pytest.mark.parametrize("exts", [(), ("podman",), ("podman", "kubernetes")])
def test_the_launchers_command_line_is_the_harness(launcher, image, tmp_path, arch, kvm, exts):
    got, want = _both(launcher, image, tmp_path, arch=arch, kvm=kvm, exts=exts)
    assert got == want


@needs_go
@pytest.mark.parametrize("kvm", [True, False])
def test_the_launchers_secure_boot_command_line_is_the_harness(launcher, image, tmp_path, kvm):
    sb = tmp_path / "secureboot"
    sb.mkdir()
    for f in ("kaetzli.efi", "ovmf-code.fd", "ovmf-vars.fd"):
        (sb / f).write_bytes(b"x")
    got, want = _both(launcher, image, tmp_path, arch="amd64", kvm=kvm, exts=(), secureboot=sb)
    assert got == want
    assert "q35,smm=on" in got


def test_the_clusters_manifests_are_the_demos():
    """`kaetzli cluster` embeds the pod networks and the storage tools/k8s-demo.py pins and CI
    runs: a new version in one has to be in both, with the same edits."""
    addons = repo.ROOT / "go/internal/cluster/addons"
    source = (repo.ROOT / "go/internal/cluster/addons.go").read_text()
    for name, version, sha in (
        ("flannel", k8s_demo.FLANNEL_VERSION, k8s_demo.FLANNEL_SHA256),
        ("calico", k8s_demo.CALICO_VERSION, k8s_demo.CALICO_SHA256),
        ("local-path", k8s_demo.LOCAL_PATH_VERSION, k8s_demo.LOCAL_PATH_SHA256),
    ):
        assert hashlib.sha256((addons / f"{name}.yaml").read_bytes()).hexdigest() == sha, name
        assert version in source, name
    # Raises if an anchor of the demo's is not in what the launcher embeds.
    k8s_demo.calico_edit((addons / "calico.yaml").read_bytes())
    k8s_demo.local_path_edit((addons / "local-path.yaml").read_bytes())
