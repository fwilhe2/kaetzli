# System extensions

System extensions add software to the immutable base at boot. kaetzli uses systemd system
extensions (sysexts) to add files under `/usr`, and configuration extensions (confexts) to
add files under `/etc`. systemd merges their read-only filesystems with the base image.
Removing an extension restores the original base view.

The base image declares `SYSEXT_LEVEL=1` and `CONFEXT_LEVEL=1` in `os-release`. An
extension's release metadata must use the matching level and `ID=kaetzli`. These level
numbers describe the interfaces available to extensions. Increase a level when an
incompatible base change requires extensions to be rebuilt.

## Available extensions

- **`podman`**: Podman, Quadlet, netavark, aardvark-dns, pasta, and rootless ID mapping
  tools.
- **`kubernetes`**: kubelet, kubeadm, kubectl, containerd (with `ctr` and the runc v2
  shim, running crun), crictl, and CNI plugins. Its configuration extension supplies the
  matching `/etc` entries, `/etc/containerd/config.toml` among them. containerd starts at
  boot, before a cloud's [user data](user-data.md) runs.
- **`kubernetes-1.37`**: the same with the previous minor version's kubelet, kubeadm and
  kubectl. Attach one of the two, not both ([Kubernetes versions](#kubernetes-versions)).
- **`debug`**: strace, perf, bpftool, tcpdump, gdbserver, socat, and jq.

The base provides the kernel, `crun`, `conmon`, and the libraries used by these extensions.
You can attach multiple extensions together as long as they do not install conflicting
paths.

## Attach an extension

Name them when starting a machine; the launcher remembers them:

```sh
kaetzli start dev --ext podman,debug
```

The VM tools attach each extension as a read-only disk. They pass its dm-verity table to
the kernel along with the root table, so the kernel verifies the extension before systemd
merges it. The Kubernetes demo uses the same method.

You can also place extensions on a persistent `/var` disk under `/var/lib/extensions/` or
`/var/lib/confexts/`. systemd can merge them from these locations, but this loading method
does not verify the image with dm-verity. Under Secure Boot, systemd does not merge
extensions from `/var` ([Secure Boot](secure-boot.md)).

Run `systemd-sysext status` and `systemd-confext status` in the guest to see which
extensions are active.

## Build extensions

Packages declare `EXTENSION=<name>` in `env.sh` and install into
`extensions/<name>/`. `./tools/build-image.sh` assembles each staged tree into a sysext and,
when it contains `/etc` files, a confext. Outputs are written under `output/extensions/`
and `output/confexts/`; each `.raw` image has a corresponding `.dm-verity` table.

To build an extension from an existing directory tree:

```sh
./tools/build-extension.sh sysext <name> <directory>
./tools/build-extension.sh confext <name> <directory>
```

A sysext tree may contain `/usr` and `/opt`; a confext tree contains `/etc`. For a staged
package tree, the image build uses `./tools/build-extension.sh staged <name>` internally.

Several names in `EXTENSION="a b"` install the package's files into each.

## Kubernetes versions

`kubernetes` is the newest release, and moves to a new minor version when upstream does. A
kubelet must not be newer than its API server, so a cluster that is still on the previous
minor attaches that one's extension, which gets its patch releases:

```sh
kaetzli start node --ext kubernetes-1.37
```

[`kaetzli cluster update`](cluster.md#update) handles this for clusters made with `kaetzli cluster`.
To move another cluster up, run the newer `kubeadm upgrade apply` first, then replace the nodes with
ones that attach `kubernetes`.

When Kubernetes releases a minor version, the update's pull request fails
`test/check-kubernetes-minors.py` until `packages/kubernetes-<minor>` exists for the one it
leaves: copy the older package, set its version, checksum, `EXTENSION` and `UPSTREAM_NUM`,
and name it in the `EXTENSION` of containerd, cri-tools and cni-plugins. Delete the oldest
in the same change unless a cluster still needs it.

## Kubernetes node and demo

Kubernetes runs on the base plus the `kubernetes` sysext and confext. Paths that Kubernetes
expects to write under `/etc` are links into `/var` or `/run`, so they work under Secure
Boot too, where `/etc` has no writable overlay; the root remains read-only.
A node needs a persistent `/var` disk for its identity and state.

For a cluster to keep, see [Kubernetes cluster at home](cluster.md). To test an image, start the
three-node demo, which is made anew each time:

```sh
./tools/k8s-demo.py up
./tools/k8s-demo.py kubectl get pods -A
./tools/k8s-demo.py down
```

Set `STORAGE=local-path` for a default StorageClass (Rancher's local-path-provisioner) whose
volumes are directories on each node's `/var`: they survive `./tools/k8s-demo.py restart N`,
belong to one node, and their requested size is not enforced.

Set `CONTROL_PLANES=3` for a control plane that survives the loss of a node: three
control-plane nodes and two workers, about 14 GB of RAM. The demo's router spreads the API
address, `10.0.0.1:6443`, over the control-plane nodes that are ready.

By default the demo uses KVM, about 8 GB of RAM, and container images from `registry.k8s.io` and
`ghcr.io` (Docker Hub too, with `STORAGE`). `test/sysext.py` verifies extension merging and
dm-verity behavior; `test/k8s.py` runs the cluster demo in CI.
