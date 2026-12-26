"""test/k8s.py: a three-node cluster through tools/k8s-demo.py (kaetzli.k8s_demo), up, its
guests listed, and down again, so that a change which breaks kubeadm, containerd, the pod
network or the Service across nodes fails CI.

    ./test/k8s.py [rootfs.erofs] [bzImage]

The overrides are tools/k8s-demo.py's. It needs KVM: three emulated guests forming a
cluster would take hours. Without a writable /dev/kvm it skips, with a note. Each guest's
console is kept as output/k8s-test-<guest>.log, since `down` deletes output/k8s, or
k8s-test-<datapath>-<guest>.log for a DATAPATH other than the default (CI runs both), and
k8s-test-<extension>-<guest>.log for another K8S_EXTENSION.

With CONTROL_PLANES=3, the first of them is powered off and the API has to go on working; its
consoles are k8s-test-ha-<guest>.log.

With STORAGE=local-path, the node that has the demo's volume is restarted, and the volume
has to come back with its data.
"""

from __future__ import annotations

import os
import shutil
import sys

from kaetzli import k8s_demo, repo
from kaetzli.qemu.machine import kvm_usable


def keep_logs() -> None:
    which = k8s_demo.datapath()
    prefix = "k8s-test-" if which == k8s_demo.DATAPATHS[0] else f"k8s-test-{which}-"
    if k8s_demo.extension() != "kubernetes":
        prefix += f"{k8s_demo.extension()}-"
    if k8s_demo.control_planes() > 1:
        prefix += "ha-"
    for log in sorted(k8s_demo.STATE.glob("*.console.log")):
        shutil.copyfile(log, f"output/{prefix}{log.name.removesuffix('.console.log')}.log")
    k8s_demo.down()


def main(argv: list[str]) -> int:
    repo.enter_root()
    env = os.environ
    env["ROOTFS"] = argv[0] if argv else env.get("ROOTFS") or "output/rootfs.erofs"
    env["KERNEL"] = argv[1] if len(argv) > 1 else env.get("KERNEL") or "rootfs/boot/bzImage"
    if not kvm_usable():
        print("note: no writable /dev/kvm on this host, skipping the Kubernetes check")
        return 0
    try:
        for command in ("up", "ps"):
            rc = k8s_demo.main([command])
            if rc:
                return rc
        if k8s_demo.control_planes() > 2:
            k8s_demo.control_plane_survives()
        if k8s_demo.storage() != "none":
            k8s_demo.storage_survives()
        print(f">> k8s OK ({k8s_demo.extension()}, {k8s_demo.datapath()})")
        return 0
    except k8s_demo.Failed as e:
        return e.args[0] if e.args else 1
    finally:
        keep_logs()


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
