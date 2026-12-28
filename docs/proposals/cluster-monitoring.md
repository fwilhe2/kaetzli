# Cluster: be told when something breaks

**Status: proposal.** Optional monitoring for `kaetzli cluster` whose purpose is a message to the user's phone,
not a wall of graphs. Nothing is implemented yet.

## What exists

metrics-server knows the present moment, for `kubectl top`. Nothing remembers, and nothing tells anyone. The likely
failures at home are quiet ones:

- **A worker's disk fills up.** local-path does not enforce the size of a volume, and `/var` also holds the kubelet's and
  containerd's data, so one app can take its node down.
- An app restarts over and over, or a node is not Ready.
- The cluster's certificates run out after a year without an update.
- The nightly backup has stopped working.

## Proposed

`kaetzli cluster up --enable monitoring` ([the switch](homelab-cluster.md#optional-add-ons)): Prometheus, Alertmanager,
kube-state-metrics (SIG Instrumentation) and node-exporter, from plain manifests of ours. One replica each,
a volume with a size limit on the history, no operator and no CRDs.

- **About ten rules**, each for something the user can act on, starting with the list above. Disk alerts are on the
  node's filesystem, since local-path volumes report no usage of their own.
- **Where messages go** is the user's: a Secret with Alertmanager's configuration, with examples for mail and a
  webhook. Without it, `cluster status` lists firing alerts.
- **Graphs** in the [dashboard](../guides/cluster.md#dashboard), by Headlamp's Prometheus plugin, rather than Grafana. Our
  manifest turns the image's plugins off, so this one has to be let in.

**Cost**: 186 MB of images, and memory still to be measured. It must fit a 2 GB worker beside apps, or the
guide has to name a larger size.

**What it cannot do**: report its own death, or the host's. The guide shows a heartbeat, an alert that always fires,
to a service outside that complains when it stops.

Rejected: **kube-prometheus**, the usual bundle. It is made for large clusters, brings an operator and Grafana, its
README starts minikube with 6 GB for it, and its newest release (v0.19) is not listed for Kubernetes 1.38.

## Tests

- `promtool check rules` and `promtool test rules` in CI: each rule fires on a made-up series, and stays quiet on a
  healthy one.
- On a real cluster: fill a volume, and a webhook receives the alert; memory use after a day.

## Open questions

- **VictoriaMetrics instead of Prometheus?** Several published home clusters use it, and it reads the same rules.
  Recommended: measure both, and keep Prometheus unless the difference matters on a 2 GB worker.
- **The backup's age** has to get from the host into the cluster. To find out: whether a
  ConfigMap that `cluster backup` writes can be read by kube-state-metrics. If not, only `cluster status` shows it.
