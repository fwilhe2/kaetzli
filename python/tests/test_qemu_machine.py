"""kaetzli.qemu.machine's command lines, for each shape of machine.

fixtures/qemu-machine/argv.json is what test/qemu-lib.sh, the bash harness this replaced,
gave for the same settings; it was recorded while the two were held equal. A deliberate
change to the command line is an edit there, and to go/internal/qemu for the pc profile
(test_launcher.py).
"""

from __future__ import annotations

import base64
import json
import os
from pathlib import Path

import pytest

from kaetzli.qemu import machine
from kaetzli.qemu.machine import Machine, Refused, refuse

CMDLINE = (
    'root=/dev/dm-0 ro dm-mod.create="root,,,ro,0 8 verity 1 /dev/vda /dev/vda 4096 4096 '
    '1 1 sha256 ab cd" dm-mod.waitfor=/dev/vda rootfstype=erofs\n'
)


@pytest.fixture
def image(tmp_path):
    d = tmp_path / "img"
    d.mkdir()
    (d / "rootfs.erofs").write_bytes(b"\0" * 512)
    (d / "bzImage").write_bytes(b"\0")
    (d / "rootfs.cmdline").write_text(CMDLINE)
    for kind, name in (("extensions", "podman"), ("extensions", "debug"), ("confexts", "debug")):
        (d / kind).mkdir(exist_ok=True)
        (d / kind / f"{name}.raw").write_bytes(b"\0")
        (d / kind / f"{name}.dm-verity").write_text(
            f"0 16 verity 1 @DEV@ @DEV@ 4096 4096 2 2 sha256 {kind}{name} salt\n"
        )
    return d


def python(env: dict[str, str], ssh: bool = False, **fields) -> list[str]:
    m = Machine.from_env(env, rootfs=env["ROOTFS"], kernel=env["KERNEL"], init=env["INIT"])
    m.kvm = True
    for k, v in fields.items():
        setattr(m, k, v)
    m.setup()
    if ssh:
        m.ssh_setup(
            ssh_dir=env.get("SSH_DIR", "output/ssh"),
            port=int(env["SSH_PORT"]) if env.get("SSH_PORT") else None,
            proxy=env.get("SSH_PROXY", ""),
            keep_key=env.get("SSH_KEEP_KEY") == "1",
        )
    m.preflight()
    return [m.qemu, *m.argv()]


def base(image: Path, **extra: str) -> dict[str, str]:
    return {
        "ROOTFS": str(image / "rootfs.erofs"),
        "KERNEL": str(image / "bzImage"),
        "INIT": "/usr/lib/systemd/systemd",
        **extra,
    }


@pytest.fixture(autouse=True)
def qemu_on_path(tmp_path, monkeypatch):
    """preflight wants the binary; neither harness runs it here."""
    bin_ = tmp_path / "bin"
    bin_.mkdir()
    for name in ("qemu-system-x86_64", "qemu-system-aarch64"):
        (bin_ / name).write_text("#!/bin/sh\nexit 0\n")
        (bin_ / name).chmod(0o755)
    monkeypatch.setenv("PATH", f"{bin_}:{os.environ['PATH']}")


CASES = {
    "pc": {},
    "pc, sized": {"MEM": "4096", "CPUS": "4"},
    "pc, arm64": {"ARCH": "arm64"},
    "pc, aarch64 spelt so": {"ARCH": "aarch64"},
    "pc, reboot": {"QEMU_REBOOT": "1"},
    "pc, fw_cfg": {"QEMU_FWCFG_CREDENTIALS": "a=1 b=x=y c"},
    "pc, extensions": {"SYSEXTS": "podman debug"},
    "pc, extensions elsewhere": {"SYSEXTS": "debug", "EXTENSIONS": "{image}"},
    "pc, cmdline elsewhere": {"ROOT_CMDLINE": "{image}/rootfs.cmdline"},
    "microvm": {"QEMU_PROFILE": "microvm"},
    "microvm, arm64": {"QEMU_PROFILE": "microvm", "ARCH": "arm64"},
    "vz": {"QEMU_PROFILE": "vz"},
    "vz, virtiofs and vsock": {
        "QEMU_PROFILE": "vz",
        "VIRTIOFS_SOCKET": "/run/v.sock",
        "VSOCK_CID": "3",
    },
    "vz, arm64": {"QEMU_PROFILE": "vz", "ARCH": "arm64"},
}


GOLDEN = Path(__file__).parent / "fixtures" / "qemu-machine" / "argv.json"


def wanted(case: str, tmp_path: Path) -> list[str]:
    return [a.replace("<tmp>", str(tmp_path)) for a in json.loads(GOLDEN.read_text())[case]]


@pytest.mark.parametrize("case", CASES)
def test_the_argv(case, image, tmp_path):
    env = base(image, **{k: v.format(image=image) for k, v in CASES[case].items()})
    assert python(env) == wanted(case, tmp_path)


def test_a_var_disk(image, tmp_path):
    disk = tmp_path / "state" / "var.img"
    disk.parent.mkdir()
    (tmp_path / "state" / "var.img.machine-id").write_text("0123456789abcdef" * 2)
    env = base(image, VAR_DISK=str(disk), VAR_SIZE="64M", SYSEXTS="debug")
    assert python(env) == wanted("pc, a /var disk and an extension", tmp_path)
    assert disk.stat().st_size == 64 << 20


def test_a_var_disk_gets_a_machine_id_of_its_own(image, tmp_path):
    disk = tmp_path / "var.img"
    argv = python(base(image, VAR_DISK=str(disk)))
    machine_id = (tmp_path / "var.img.machine-id").read_text()
    assert int(machine_id, 16) and len(machine_id) == 32
    assert f"systemd.machine_id={machine_id}" in argv[argv.index("-append") + 1]


def test_lists_replace_the_nic_and_the_display(image):
    nic = ["-netdev", "socket,id=n,mcast=230.0.0.1:1234", "-device", "virtio-net-pci,netdev=n"]
    display = ["-display", "none", "-serial", "unix:/tmp/c.sock,server=on"]
    argv = python(base(image), nic_args=nic, display_args=display)
    assert argv[argv.index("-netdev") :][:4] == nic
    assert argv[-5:] == [*display, "-no-reboot"]
    assert not any(a.startswith("user,") for a in argv) and "-nographic" not in argv


def test_an_empty_display_is_the_default(image):
    assert "-nographic" in python(base(image), display_args=[])


@pytest.mark.parametrize("proxy", ["", "socat - VSOCK-CONNECT:3:22"])
def test_ssh(image, tmp_path, proxy):
    keys = tmp_path / "ssh"
    env = base(image, SSH_DIR=str(keys), SSH_PORT="2345", SSH_PROXY=proxy)
    argv = python(env, ssh=True)
    pub = base64.b64encode((keys / "id_ed25519.pub").read_bytes()).decode()
    assert f"systemd.set_credential_binary=ssh.authorized_keys.root:{pub}" in " ".join(argv)
    assert ("hostfwd=tcp:127.0.0.1:2345-:22" in " ".join(argv)) == (not proxy)
    reach = f"ProxyCommand {proxy}" if proxy else "HostName 127.0.0.1\n    Port 2345"
    assert (
        (keys / "config").read_text()
        == f"""Host kaetzli
    {reach}
    User root
    IdentityFile {keys}/id_ed25519
    IdentitiesOnly yes
    BatchMode yes
    StrictHostKeyChecking no
    UserKnownHostsFile /dev/null
    LogLevel ERROR
"""
    )


def test_ssh_finds_a_free_port_and_makes_a_key(image, tmp_path, monkeypatch):
    m = Machine.from_env(base(image), rootfs="r", kernel="k", init="i")
    tried = []
    monkeypatch.setattr(machine, "_listening", lambda port: tried.append(port) or port < 2224)
    port = m.ssh_setup(ssh_dir=str(tmp_path / "s"))
    assert port == 2224 and tried == [2222, 2223, 2224]
    assert (tmp_path / "s" / "id_ed25519").is_file()
    assert (tmp_path / "s").stat().st_mode & 0o777 == 0o700
    assert m.nic_extra == ",hostfwd=tcp:127.0.0.1:2224-:22"


REFUSALS = {
    "a profile": (
        {"QEMU_PROFILE": "firecracker"},
        "",
        "QEMU_PROFILE=firecracker (expected pc, microvm or vz)",
    ),
    "an arch": ({"ARCH": "riscv64"}, "", "riscv64"),
    "a kernel": ({"KERNEL": "{image}/nope"}, "", "missing kernel: {image}/nope"),
    "a rootfs": ({"ROOTFS": "{image}/nope.erofs"}, "", "missing rootfs: {image}/nope.erofs"),
    "a cmdline": ({}, "rootfs.cmdline", "missing {image}/rootfs.cmdline"),
    "an extension": ({"SYSEXTS": "nope"}, "", "no {image}/extensions/nope.raw"),
    "a verity table": (
        {"SYSEXTS": "podman"},
        "extensions/podman.dm-verity",
        "has no {image}/extensions/podman.dm-verity",
    ),
}


@pytest.mark.parametrize("case", REFUSALS)
def test_what_is_refused_is_named(case, image, capsys):
    settings, delete, says = REFUSALS[case]
    env = base(image, **{k: v.format(image=image) for k, v in settings.items()})
    if delete:
        (image / delete).unlink()
    with pytest.raises(Refused) as e:
        python(env)
    assert refuse(e.value) == 1
    err = capsys.readouterr().err
    assert err.startswith("error: ") and says.format(image=image) in err
