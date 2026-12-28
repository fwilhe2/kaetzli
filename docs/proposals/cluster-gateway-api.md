# Cluster: the Gateway API

**Status: proposal.** Serve the [Gateway API](https://gateway-api.sigs.k8s.io/) with the Traefik every cluster already
has. Nothing is implemented yet.

## What exists

Traefik serves Ingress objects only. Kubernetes
[recommends Gateway instead of Ingress](https://kubernetes.io/docs/concepts/services-networking/ingress/), whose API is
frozen but will not be removed. The guide sends people who want to practise the Gateway API to
`--disable traefik` and a controller of their own.

## Proposed

Traefik v3.8.3, the version pinned today, supports the Gateway API's standard channel at v1.7.0, so this
adds no pod and no image:

- the CRDs, `standard-install.yaml` at the version Traefik names, not the newest;
- `--providers.kubernetesgateway=true` and its rules in Traefik's ClusterRole;
- a GatewayClass `traefik` and one Gateway for the whole cluster on both entry points, that routes from all namespaces
  may use. An app needs an HTTPRoute with a `parentRefs` and nothing more.

Ingress stays, and the guide keeps it as the first example. On by default with Traefik; `--disable traefik` leaves the
CRDs out too, since another controller brings its own.

**Cost**: 1.2 MB of YAML in the launcher.

**How it is applied has to change.** The HTTPRoute CRD is 251,147 bytes as JSON. `kubectl apply` copies an object into an
annotation, and those are limited to 262,144 bytes; the next field added upstream could break `up`. Use
`apply --server-side --force-conflicts` for all add-ons, and check it on a cluster made with today's
client-side apply.

## Tests

- `cluster_test.go`: the CRDs' version is the one Traefik's documentation names for the pinned release.
- On a real cluster: an HTTPRoute answers on the host's port, over HTTP and HTTPS, beside an Ingress; and `up`
  of this version over a cluster of the previous one.
