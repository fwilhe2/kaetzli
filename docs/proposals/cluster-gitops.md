# Cluster: apps from a Git repository

**Status: proposal.** Write a tested guide and example for managing cluster apps from a Git
repository with [Flux](https://fluxcd.io/). This is not an add-on; no implementation, guide,
or example exists yet.

## What exists

Apps are installed by hand with `kubectl`, and the only record of them is etcd and `cluster backup`. A backup
brings back a cluster as it was; it does not show what was changed or why, and cannot be used to try the same
apps on a second cluster.

## Proposed

`docs/guides/cluster-gitops.md` and a small repository layout in `examples/`:

- `flux bootstrap` against `kaetzli cluster kubeconfig`. Flux only connects outwards, so it works behind a home
  router.
- one app with an Ingress and a volume, and one Helm chart by a `HelmRelease`;
- Secrets encrypted with [SOPS](https://github.com/getsops/sops) and an age key, which Flux decrypts itself;
- a lab cluster with the same apps: `kaetzli cluster up lab`, bootstrap, compare;
- what comes from where after a loss: volumes from the backup, everything else from either.

**Why no add-on.** `flux bootstrap` installs and updates Flux from the user's own repository. A second owner, the
launcher, would only get in the way. What is missing is knowing that it works here.

**Why Flux and not Argo CD.** Both are CNCF projects in wide use. Flux has no server or login of its own, and its
default controllers ask for 64 MB each. Argo CD's strength is its web interface, for teams.

## Tests

Followed once from start to end on a real cluster, with the date and Flux version in the guide. The example's
manifests are checked by `kubectl apply --dry-run=server` in the `cluster` CI job (`test/cluster.py`).
