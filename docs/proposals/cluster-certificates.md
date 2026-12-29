# Cluster: certificates browsers trust

**Status: proposal.** Add optional [cert-manager](https://cert-manager.io/) support to
`kaetzli cluster`, so apps can be served over HTTPS without browser warnings. Nothing is
implemented yet.

## What exists

Traefik listens on the host's HTTPS port (`go/internal/cluster/addons/traefik.yaml`) with a certificate it
makes up at each start. Every browser warns, and phone apps often refuse. Many self-hosted apps
(passkeys, service workers, camera access) need a trusted origin.

## Proposed

`kaetzli cluster up --enable cert-manager` ([the switch](homelab-cluster.md#optional-add-ons)), upstream's release
manifest unedited. The issuer is the user's, since it needs their domain. The guide shows two:

- **A domain of one's own, by ACME DNS-01.** Let's Encrypt checks a DNS record, so
  [the server need not be on the internet](https://letsencrypt.org/docs/challenge-types/), and wildcards work.
  cert-manager [has built in](https://cert-manager.io/docs/configuration/acme/dns01/) Cloudflare, Route 53,
  DigitalOcean, RFC 2136 and others. The API token should be limited to the one zone.
- **No domain: a private authority**, for names under `home.arpa`. Its certificate has to be installed on
  each device once.

An app then asks with one annotation (`cert-manager.io/cluster-issuer`) and a `tls:` section on its Ingress.

**Cost** (v1.22.0, 2026-12-17): three pods, 58 MB of images, amd64 and arm64, and a manifest of 1 MB in the
launcher.

Rejected: **Traefik's own ACME client.** It keeps certificates in a file, which the two replicas cannot
share, and the volume would tie Traefik to one worker.

## Tests

- `go/internal/cluster/cluster_test.go`: the manifest is there when enabled only.
- On a real cluster: a private authority issues a certificate, `curl --cacert` accepts it through the
  host's port, and it is the same one after `backup`, `rm` and `restore`. No test uses Let's Encrypt.

## Open questions

- **One wildcard certificate for all Ingresses**, so that apps need no annotation? Traefik would read it from
  a mounted Secret. Recommended as a second step. The Gateway has this already: its listener reads the Secret
  `traefik/gateway-certificate`, which the launcher makes only when it is missing.
