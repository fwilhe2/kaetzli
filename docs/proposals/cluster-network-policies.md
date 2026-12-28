# Cluster: NetworkPolicies that work by default

**Status: proposal.** Enforce NetworkPolicies on flannel, the default pod network, with
[kube-network-policies](https://github.com/kubernetes-sigs/kube-network-policies) of Kubernetes SIG Network.
Nothing is implemented yet; it needs a kernel change first.

## What exists

flannel accepts NetworkPolicies and ignores them. Charts of many apps ship some, so a user can believe an app is
fenced in when it is not. `--cni calico` enforces them, but has to be chosen when the cluster is made, and
switches kube-proxy to iptables. k3s, the comparison users will make, enforces them out of the box.

## Proposed

A DaemonSet beside flannel, on by default (`--disable network-policies`). It writes nftables rules that hand the first
packet of a connection to a process on the node, which decides. It works with any CNI plugin, asks for 50 MB
of memory per node, and its image is 21 MB. Clusters with Calico or `--cni none` do not get it.

**Kernel**: `NETFILTER_NETLINK_QUEUE` and `NFT_QUEUE`, both off in today's build. Both arches, lines in
`test/kernel-caps.txt` and a rule in `test/kernel-probes.txt`:

```
NFT_QUEUE  nft 'add table inet kp; add chain inet kp f { type filter hook forward priority 0; }; add rule inet kp f queue num 98 bypass'
```

**Is it established enough?** Less than the others: 88 stars, though a SIG project with a release on 2026-12-23. Upstream's
v1.2.0 `install.yaml` still names the v1.1.3 image, so our edit sets the version. The alternatives are
making Calico the default (a 357 KB manifest and more pods per node) or replacing flannel. Because this one
adds to flannel, removing it again is easy.

## Tests

The check done by hand for Calico, on a cluster with flannel: a request gets 200, is blocked by a policy, and gets 200
again without it; for pods on the same and on different workers. Then what happens to connections while the agent
restarts, since a node update does that every time.

## Open questions

- **On by default for existing clusters?** `up` and `update` would begin to enforce policies that were ignored so
  far. Recommended: yes, and `up` lists the policies it finds.
- **When the agent is down**, traffic passes: upstream's default (`--fail-open`). Recommended: keep it for a home
  server, and say so in the guide.
