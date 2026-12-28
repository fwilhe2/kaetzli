# Homelab cluster: next steps

**Status: partly implemented.** `kaetzli cluster` makes, updates, backs up and restores a
Kubernetes cluster on one host ([guide](../guides/cluster.md)). Open: a web
dashboard, workers on other hosts, the Bookinfo demo, a CI job, and the smaller items below.

## A web dashboard

A cluster has `kubectl` and `cluster status`, and nothing to look at in a browser. The proposal is
[Headlamp](https://github.com/kubernetes-sigs/headlamp), as a pod on the control plane, for the
clusters that ask for it:

```sh
kaetzli cluster dashboard [name]             # install if missing, tunnel, print URL and token, open the browser
kaetzli cluster dashboard [name] --remove
```

**Why Headlamp.** `kubernetes/dashboard` is
[archived](https://github.com/kubernetes-retired/dashboard) and its README recommends Headlamp, a
Kubernetes SIG UI project under Apache-2.0. On 2026-12-28 the newest release was v0.47.0, a week old. Its
image is for amd64 and arm64, 111 MB compressed on amd64. The cluster pulls it; kaetzli's own images
do not change.

**The pod.** A manifest of ours in `go/internal/cluster/addons/`, as for Traefik:
[upstream's](https://github.com/kubernetes-sigs/headlamp/blob/main/kubernetes-headlamp.yaml) uses
`:latest`, turns tracing on and does not tolerate the control plane's taint. Ours pins the version, has a
namespace of its own, a read-only root filesystem and a memory limit, and leaves tracing, Helm and
plugins off. On the control plane it stays up while workers are drained or broken, which is when it
is wanted. The cost is memory on a machine that has 3 GB by default.

**The way in.** An SSH tunnel from `127.0.0.1` to the control plane and on to the Service, over the access the
launcher already has. It works on a host without `kubectl`, and nothing is open to the LAN. Ctrl-C
closes the tunnel; the pod stays.

**The login.** Headlamp passes the user's token on to the API, so its own service account gets no
rights. The launcher asks the API for a token of a second service account, bound to
`cluster-admin`, valid for 8 hours and not kept in a Secret; the user pastes it into the login page. That is
no more than the kubeconfig on the same host allows.

**Opt-in, and kept.** The choice is saved in the cluster's `cluster.json`, so that `up` and `update` apply
the launcher's version of the manifest, and is part of a backup. A `--bare` cluster is refused.

Rejected:

- `-unsafe-use-service-account-token`, which skips the login: everyone who reaches the pod, other pods
  included, would have its rights.
- On by default: every cluster would pay for the image and the memory.
- An Ingress on the LAN: an admin login behind a certificate no browser trusts, as there is no
  cert-manager. Someone who wants it can add the Ingress.
- Single sign-on (OIDC) and a read-only login: not needed for one person's cluster.

Tests: `go/cmd/kaetzli/cluster_test.go`, with the stand-in qemu and ssh, for install, `--remove`, the
refusals, and that `up` keeps the choice; `go/internal/cluster/cluster_test.go` for the pinned image and
that Headlamp's own service account is bound to no role. Then a real cluster: log in, drain every
worker, and still see it.

To settle while building it:

- **The memory limit**: measure the pod in use, then choose it. Upstream sets none.
- **Updates**: nothing reports a new Headlamp release until `tools/check-updates.py` knows the add-ons
  (below). Do that first, since this one handles admin logins.

## Workers on other hosts

The cluster is on one host, but its state does not assume that. A node's name and address are
kept in its machine's configuration, the API is reached at the router's address and not the
control plane's, and nodes join by kubeadm's token.

What is missing is the network between hosts. The segment is a hub in the router's qemu, with
a Unix socket per node. Options:

1. **Extend the segment through a tunnel**: a second router machine on the other host, joined to the
   first by WireGuard. Needs `CONFIG_WIREGUARD` in the kernel and one UDP port per host; no root.
   The nodes notice nothing. The best fit.
2. **Bridge the machines onto the LAN.** Faster, and Services could have addresses of their own.
   Needs root and a wired network on every host.

Then `kaetzli cluster token` on the first host and `kaetzli cluster join TOKEN --workers N` on the
others, and `update` and `backup` have to reach machines another host starts: probably by each
host updating its own, one host at a time.

This protects apps from the loss of a host only with a second control plane and storage that is
not tied to one node ([persistent volumes](persistent-volumes.md)).

## Istio's Bookinfo as a demo

[Bookinfo](https://istio.io/latest/docs/examples/bookinfo/) is Istio's sample application: four
services in several versions, for traffic routing, mTLS and tracing. Service meshes are also in
the CKS and CKNE curricula. To decide and to check first:

- **Where it goes**: an example under `examples/` with its own guide, installed by the user's
  `istioctl`, rather than an add-on every cluster carries.
- **Sidecars or ambient mode.** Sidecars need iptables `REDIRECT` and `owner`, which the kernel
  has. Ambient mode also needs `TPROXY`, marks and ipsets on the node; run it once and compare with
  `test/kernel-caps.txt`.
- **The CNI plugin's paths**: `istio-cni` writes to `/etc/cni/net.d` and `/opt/cni/bin`, which are
  links into `/var` here, as flannel does.
- **Memory**: istiod asks for 2 GB by default, more than a 2 GB worker has.
- **The way in**: Istio's gateway wants a `LoadBalancer` Service. Here it would be a `NodePort`
  and `--publish`.

## Smaller items

- **A CI job** that runs `cluster up`, `backup`, `rm`, `restore` and `update`. `test/k8s.py` covers the
  same manifests and extensions, but not these commands.
- **Update notices for the add-ons.** `tools/check-updates.py` does not know the manifests in
  `go/internal/cluster/addons/` or the demo's pins.
- **A data disk** apart from `/var`, so that a full volume cannot take its node down.
- **`LoadBalancer` Services**, published on the host as k3s's ServiceLB does.
- **Client addresses.** qemu's user-mode network hides them; `passt` as the router's backend would
  not.
- **AppArmor in the kernel**, for CKS practice.
