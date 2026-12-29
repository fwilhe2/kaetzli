# Always running the latest build

**Status: partly implemented.** The project publishes each successful `main` build
([release model](release.md)), merges upstream updates when CI passes, verifies downloaded
images, and moves machines and clusters to them: `kaetzli auto-update`
([Machines](../guides/machines.md)) and `kaetzli cluster update`
([cluster](../guides/cluster.md#update)). Open: rolling the nodes of clusters the launcher did
not make, updating a cluster unattended, and noticing a workload that breaks after the start.

## The idea

Most distributions get fixes to users by backporting them to a stable release. kaetzli
does it by releasing everything that passes the tests. Every night the update workflow
bumps whichever packages upstream has released, auto-merge merges the ones whose CI is
green, and each green `main` build is a snapshot. A fix released upstream in the
afternoon can be in a snapshot the same night, and in nobody's backlog.

That only helps if moving to the newest snapshot costs about as much as a reboot. Three
properties of the image are what make it that cheap:

- **The root is one immutable file.** An update replaces `rootfs.erofs`, its kernel and
  its cmdline as a set, verified by dm-verity. Nothing is installed into a running system
  and nothing drifts, so no state combines old and new packages.
- **State is only in `/var`**, on its own disk with its own machine ID. It is not part of
  the image and an update never touches it: container storage, volumes, home directories,
  `/var/lib/kubelet`.
- **Extensions come with the base.** podman, kubernetes and debug are built in the same
  run and released with it, so a matching set is always available.

## A desktop VM (the Podman-machine case)

What works today:

```sh
kaetzli update                  # fetch and verify the newest snapshot
kaetzli restart dev             # stop, and boot it with the same /var
```

The launcher warns when a newer snapshot exists. The cost is one reboot: the containers stop
and start again from the same storage. A workload survives the reboot if it is a unit. That means a rootless Quadlet
file under `~/.config/containers/systemd/`, which lives on `/var` (`/home` →
`/var/home`), or a container with a restart policy that a unit starts. Images the
workload uses can follow the same model through `podman auto-update` (`AutoUpdate=registry`
in the Quadlet file).

`kaetzli auto-update on dev` does both every day, in a window of the user's choice. The remaining
work is listed under *Gaps*: a workload that breaks after the start is not noticed.

## A Kubernetes cluster

A cluster made by the launcher keeps its nodes: `kaetzli cluster update` upgrades the control
plane with the newer kubeadm, then drains each node and restarts it on the new root with its
own `/var`. That suits one host, where local volumes have to stay where they are.

In a larger cluster, nodes are cattle, and the image fits that model better than an in-place
upgrade does. The node is never upgraded. It is replaced:

1. Boot a new node from the new snapshot, with the `kubernetes` extension and a new,
   empty `/var` disk.
2. `kubeadm join` it to the cluster.
3. `kubectl cordon` and `kubectl drain` an old node. Its pods are rescheduled under their
   PodDisruptionBudgets, some of them onto the new node.
4. `kubectl delete node`, then power off the old VM and delete its disk.
5. Repeat until no node runs the old snapshot.

This is what Cluster API's MachineDeployment rollouts and Karpenter's drift replacement
do for cloud images. Done that way, kaetzli is just the image those tools roll out.
Workers can be replaced like this today, by hand: `tools/k8s-demo.py` shows that the
image forms a cluster, and `test/k8s.py` and `test/node-conformance.py` test that in CI. What is missing is the automation, and the Kubernetes-specific gaps below.

## Gaps

### For every machine

1. **Unattended updates** (done). `kaetzli auto-update` has a timer of the user's systemd, or a
   launchd agent on macOS, fetch, verify and restart, one machine at a time and only in its
   window. It stops at the first machine that does not come up on the new snapshot, and hands a
   failure to the user's `--on-failure` command. On macOS it runs only while
   the user is logged in.
2. **Rollback after an application failure** (done). The launcher returns to the previous
   snapshot if the new one fails to boot, SSH does not become available before the
   timeout, or the machine's `--health` command does not pass. The check runs once per start:
   a workload that breaks later is not noticed. Where it fails with no other good snapshot to
   go back to, the machine is left running and the snapshot is not marked bad, since the
   workload may be at fault.
3. **`/var` only moves forward.** Software on the image may migrate its state in `/var`
   on first start (podman's database, etcd, the kubelet's checkpoints), and an older
   image may not read it afterwards. A rollback is only safe with a snapshot of `/var`
   taken before the update. The launcher takes one before the first start on another
   image, puts it back when that image does not come up, and on `rollback --var`.
4. **Persistent system configuration** (done). What is written to `/etc` is kept on the `/var`
   disk and applied at boot, rootful Quadlet files, network and registry settings included
   ([Your own settings](../guides/settings.md)). It needs no confext of the user's own.
5. **Snapshots expire after 37 days.** That is enough for rollback and bisecting, but it
   also rules out staying behind. That is deliberate (*The model is rolling* in
   [release.md](release.md)), and users should be told.
6. **A lag for those who want one** (done). By default an update takes the newest snapshot. See
   *Risk* for why some users want a lag. `update --min-age 3d` (the launcher,
   `fetch-image.sh`) takes the newest snapshot that is at least three days old: a flag,
   not a channel.
7. **Image authenticity must be preserved by future updaters.** `tools/fetch-image.sh`
   checks bundle signatures and can require attestations with `REQUIRE_ATTESTATION=1`.
   The standalone launcher verifies snapshot attestations without requiring `gh`. Any
   future updater should perform these checks before installing an image.

### For Kubernetes

8. **Version skew.** `packages/kubernetes` follows upstream's newest release, minor
   versions included. Kubernetes does not support a kubelet newer than its API server,
   and moves the control plane one minor version at a time, so a snapshot that goes
   from 1.37 to 1.38 produces node images that a 1.37 cluster must not take as they are.
   Replacing nodes does not upgrade the control plane either. With kubeadm, the API
   server, controller manager, scheduler and etcd are static pods pulled from
   registry.k8s.io at the version in the cluster's `ClusterConfiguration`; the image's
   `kubernetes` extension only supplies kubelet, kubeadm, kubectl and containerd. Only
   `kubeadm upgrade apply` moves the control plane, so a minor upgrade goes:
   1. The newer kubeadm runs `kubeadm upgrade apply v1.38.x` once, which rolls the
      static pods on every control-plane node and updates the cluster's configuration,
      kube-proxy and CoreDNS.
   2. Then every node is replaced with the new image, control plane first, then the
      workers. Their kubelets are no longer newer than the API server.

   The awkward part is step 1 on immutable nodes, since the newer kubeadm exists only in
   the new image. Either the first replaced control-plane node runs it, with a kubelet
   one minor ahead for the length of the upgrade (kubeadm's own guide upgrades kubeadm
   before the kubelet too), or the new kubeadm runs on an old node from `/var` or a
   container. The base can update nightly while the cluster decides when to move to the
   next minor, since the previous one has an extension of its own in the same snapshot
   ([Kubernetes versions](../guides/sysext.md#kubernetes-versions)). "Latest base" and
   "latest Kubernetes" are different decisions. `kaetzli cluster update` does both steps for
   its own clusters: the new image's kubeadm runs on the old control-plane node first.
9. **Replacing control-plane nodes.** kubeadm supports several control-plane nodes,
   and replacing them one at a time needs that. `k8s-demo.py` makes one by default and
   three with `CONTROL_PLANES=3`, and `test/k8s.py` then powers one off and requires the API
   to go on. What it takes, of which the last item is still missing:
   - **three control-plane nodes with stacked etcd**, so quorum survives one member
     being replaced (five survive two)
   - **a stable API address**, `kubeadm init --control-plane-endpoint`, set when the
     cluster is created, since it is hard to add later. The demo's router balances it
     across the control-plane nodes that are ready.
     kube-vip, a floating IP run as a static pod, is the usual alternative and needs
     nothing in the image
   - **joining** with `kubeadm init --upload-certs` and `kubeadm join --control-plane
     --certificate-key`
   - **replacing one node at a time**: join the new node (four etcd members for a moment),
     then remove the old node's etcd member and Node object, then power the old node off
10. **No orchestrator integration.** Outside the launcher's clusters, nothing turns "a new
    snapshot exists" into "roll the nodes". Candidates, in increasing size: a script on top of `k8s-demo.py` (`roll`),
    a Cluster API infrastructure provider for qemu or Firecracker, or the images as
    Karpenter or Cluster API inputs on a cloud. The first is enough to prove it, and to
    test it in CI: replace every node of a running cluster with the same image while a
    Deployment keeps answering.
11. **The node's identity is its disk.** A new node gets a new `/var` and a new machine
    ID. That is right for replacement, but it means local PersistentVolumes (hostPath,
    local-path) do not move with it. Workloads that need their data must use
    network storage, or be pinned and migrated deliberately.

## Risk: newest is not always safest

Taking upstream's newest release within a day closes known holes quickly. It also takes
in new bugs and new supply-chain compromises quickly. The xz backdoor reached Debian sid
and Fedora Rawhide through ordinary new releases, and stable distributions were spared
because they lag. The checks here (boot, systemd, network, podman, rootless, k8s, node
conformance, reproducibility, symbol and hardening checks) catch a broken build, not a
malicious one. An update that is fast by default is right for many users. Others need the
lag to be their choice (gap 6), and the Python dependencies already take it: Dependabot
proposes them only two weeks after a release.

## Who does something similar

| system | what it shares | how it differs |
| --- | --- | --- |
| Fedora CoreOS (Zincati, rpm-ostree) | automatic updates of an image-based OS, rollback, fleet-wide reboot coordination | releases on a weeks-long cadence through testing and stable streams; atomic updates in place, not replacement |
| Flatcar (update_engine, Nebraska, FLUO) | A/B image updates, a Kubernetes operator that drains and reboots | release channels with stabilization; updates in place |
| Bottlerocket (brupop, TUF) | immutable, verity root, an update operator for Kubernetes | releases every few weeks; signed TUF repository |
| Talos Linux | immutable, API-only, system extensions | versioned releases with patch backports |
| Karpenter drift, Cluster API rollouts | replace nodes when the image changes | orchestration only; bring your own image |
| Wolfi and Chainguard Images | rebuild on upstream releases within hours, SBOMs | containers, not a VM or node OS |
| NixOS unstable, Fedora Rawhide, Arch | follow upstream continuously, gated by tests | mutable package-managed systems |

Each part exists somewhere else. The combination is less common: a VM and node OS
built from source, reproducibly, released per green commit with upstream's releases
taken nightly, every build gated by boot tests and tried on Kubernetes, shipped
with an SBOM and VEX, and updated by replacement. It is a fair differentiator, with
a way back (gap 2) and a lag a user can choose (gap 6), which are what the established
systems give their users and what an "always latest" claim will be asked about first.

## Suggested order

1. Keep the previous image and fall back to it automatically (gap 2), with a `/var`
   snapshot before each switch (gap 3), in the launcher (done).
2. `update --min-age` (gap 6) and an unattended mode of the launcher (gap 1) (done).
3. Persistent configuration in `/etc` (gap 4, done).
4. An HA control plane in `k8s-demo.py` (gap 9), a kubernetes extension per supported
   minor version and the upgrade order above (gap 8) (done).
5. `k8s-demo.py roll` (gap 10), tested in CI against a live Deployment.
