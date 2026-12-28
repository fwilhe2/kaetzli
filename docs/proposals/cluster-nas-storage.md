# Cluster: volumes on a NAS

**Status: proposal.** PersistentVolumes on an NFS server, with the
[NFS CSI driver](https://github.com/kubernetes-csi/csi-driver-nfs) of Kubernetes SIG Storage. Nothing is
implemented yet; it needs a kernel change first.

## What exists

The only StorageClass is local-path: a directory on one worker's disk, no size limit, and the pod tied to
that worker. Media and photo libraries usually are on a NAS already and do not belong in a VM's disk.
The kernel has no NFS client: `packages/kernel/build.sh` turns `NFS_FS` off, so today neither the driver nor
an `nfs:` volume can work. [Persistent volumes](persistent-volumes.md) lists this as option 4.

## Proposed

1. **The kernel's NFS client**, version 4 only: `NFS_FS`, `NFS_V4`, `NFS_V4_2`, without `NFS_V3` and
   `ROOT_NFS`, on both arches, with lines in `test/kernel-caps.txt`. It brings `SUNRPC` and `LOCKD` into
   every image, since there are no modules. No host tools: the driver's image has `mount.nfs`.
2. **`--enable nfs --nfs nas.home.arpa:/export/k8s`**: the driver (v4.13.6, 2026-10-23, 55 MB plus sidecars) and a
   StorageClass `nas` beside local-path, which stays the default. Existing shares are mounted with a static
   PersistentVolume, shown in the guide.

What the guide has to say:

- **The export needs `insecure`.** NFS servers by default accept only source ports
  [below 1024](https://man7.org/linux/man-pages/man5/exports.5.html). Our router's traffic leaves through qemu's
  user-mode network, as an ordinary process of the host, so from a high port. NAS interfaces have a
  checkbox for this. All nodes appear as the host's address, so the export can be limited to it.
- **Not for databases**, SQLite included: keep those on local-path.
- **`cluster backup` does not contain these volumes.** It has to say so when it runs, and `restore` finds the
  data where it was. Backing up the NAS is the NAS's job.

## Tests

- `test/kernel-caps.py` and `test/kernel-parity.py` for the symbols; the image size before and after.
- An NFS server on the host or in a guest: a claim binds, two pods on two workers write to it, and it survives
  `cluster update`. The same with an export that lacks `insecure`, to learn what the error looks like.

## Open questions

- **Is the kernel's cost acceptable for every image?** It is attack surface and size in the base for a
  feature of one extension. Measure first; nothing below 1 MB should stop it.
- **SMB** ([csi-driver-smb](https://github.com/kubernetes-csi/csi-driver-smb), needs `CIFS`): it has real
  logins and no port rule, but is a larger kernel client. Recommended only if someone cannot use NFS.

## Scope

Longhorn and Rook are left out. They replicate between nodes, but here all nodes are on one host, and Longhorn needs
iSCSI on the nodes.
