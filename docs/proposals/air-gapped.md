# Air-gapped instances

**Status: partly implemented.** `test/airgap.py` (step 1 of *Order*) shows what the image
sends; nothing else here is implemented. This document describes the work needed to run kaetzli without
network access. It covers two use cases: a Podman host running a fixed set of containers,
and a kubeadm Kubernetes cluster. It also considers how to transfer images and updates
while preserving the verification available on connected systems.

## What reaches the internet today

The image itself does very little. It has no telemetry, no update agent, no cloud-init,
and journal upload is off (`-Dremote=disabled`). What does go out:

| What | When | Air-gapped effect |
| --- | --- | --- |
| resolved's **FallbackDNS** (systemd's compiled-in default: Cloudflare, Google, Quad9) | no DNS from DHCP or a `.network` file | queries leave for public resolvers, or time out slowly |
| timesyncd's **FallbackNTP** (`time{1..4}.google.com`) | no NTP from DHCP | the same. The VM keeps time from the host (kvm-clock, RTC), so syncing is optional |
| **podman** pulls | an image not in local storage; `unqualified-search-registries = ["docker.io"]` | the pull fails |
| **containerd** pre-pulls `registry.k8s.io/pause` at start | always, on the kubernetes extension | an `err` in the journal, then no pod sandbox |
| **kubeadm** | `kubeadm config images pull`, preflight, `stable-1` lookup without `kubernetesVersion` | init fails |
| CNI manifests | flannel/Calico images from `ghcr.io`/`quay.io`/`docker.io` | pods stay in `ImagePullBackOff` |
| **launcher** `update`, `fetch-image.sh` | GitHub releases, plus the attestation API | no update, or with `KAETZLI_RELEASES=` set, **no attestation check** (`go/internal/snapshot`: `Attest` is nil off GitHub) |
| user data | the OpenStack metadata service | works: it is link-local |

The VM-only target helps here. Time comes from the hypervisor, and an air-gapped
OpenStack still has its metadata service.

## The pieces

### 1. No default servers in the image

Build systemd with `-Ddns-servers= -Dntp-servers=`. A network that has DNS and NTP
announces them over DHCP, and networkd passes them on (`UseDNS=`, `UseNTP=`, both on by
default). Without that, quietly asking Google is wrong in an air gap, and arguably
everywhere. This changes the default for every user, so it is its own commit, with an
image-files check that the strings are gone from `libsystemd-shared`. The alternative is a
confext drop-in that empties `FallbackDNS=`/`FallbackNTP=`, but then each site has to
remember it.

### 2. A site confext

Every air gap has its own registry mirror, CA, and possibly DNS and NTP. That is
configuration, so it belongs in a confext, which `tools/build-extension.sh confext` already
builds. The new piece is `tools/site-confext.py`, which writes the tree from a short
description:

- `/etc/containers/registries.conf.d/50-site.conf`: a `[[registry]]` with `mirror` entries
  for `docker.io`, `ghcr.io`, `quay.io` and `registry.k8s.io`, and with
  `unqualified-search-registries` pointing at the mirror.
- `/etc/containerd/certs.d/<registry>/hosts.toml` for each of those. containerd's CRI uses
  this directory by default, so `config.toml` does not change.
- The CA: `certs.d/<host>/ca.crt` for podman and containerd. For curl and everything else
  on OpenSSL, `/etc/ssl/certs/ca-certificates.crt` is replaced by the image's bundle plus
  the site's CAs. A confext replaces files, it cannot append to them, so the bundle is tied
  to one image release, and the tool takes it from the release it is building for. A later
  step could have assembly build a hashed `CApath` with `openssl rehash` (C, unlike perl's
  `c_rehash`), so a site CA becomes one more file.
- `systemd/timesyncd.conf.d/` and `resolved.conf.d/`, when DHCP does not provide them.

Under Secure Boot, `/etc` is a read-only tmpfs and only attached, signed extensions merge.
The site confext is then attached and joins `sign-uki.sh --ext`, which a site signing its
own UKI does anyway.

### 3. Container images as a system extension

An **images sysext** holds OCI archives under `/usr/share/kaetzli/images/`. It is built on
the connected side and attached like `podman` or `kubernetes`. That reuses everything
extensions already have: dm-verity tables on the kernel command line (so images are
verified at the block level, which no registry pull gives), `SYSEXT_LEVEL`, and attaching
by `--ext`/`SYSEXTS`. There is no new boot plumbing and no registry to run for a single
host.

- `tools/images-sysext.py NAME IMAGE…` pulls by digest on a connected host (host podman),
  writes one `oci-archive` per image with its name, and calls `build-extension.sh sysext`.
  With `--kubernetes`, it adds what the pinned version needs. It gets that list from
  `kubeadm config images list --kubernetes-version` run from the staged kubeadm (a static
  Go binary, which runs on the host). It also adds containerd's sandbox image and the
  demo's CNI images.
- **Loading.** For podman, `kaetzli-images.service` (podman extension) runs `podman load` on
  each archive whose digest is not yet in storage. For containerd, the same unit in the
  kubernetes extension runs `ctr -n k8s.io images import` after `containerd.service` and
  before kubelet and user data. Both are idempotent, because content is addressed by
  digest. With `/var` in RAM, they run every boot; with a disk, once per image.
- **Read-only later.** podman can use the extension directly as an `additionalimagestores`
  entry, with no copy into `/var`, if the sysext carries a podman storage tree instead of
  archives. That needs a spike: the layout has to match the guest's overlay driver.
  containerd has no read-only store, so it keeps importing.
- **Not a release artifact at first.** These are third-party bytes, with their own
  licenses and no place in our SBOM, and they cost hundreds of MB per arch. Sites build
  their own, and an images sysext gets its own `sbom-ext-<name>.json` from
  `build-extension.sh`. Publishing a `k8s-images` extension per release is a later decision.

For a cluster across several hosts, or images that change often, the answer is a registry
mirror in the air gap (Harbor, Artifactory, `distribution`), reached through the site
confext. kaetzli does not ship a registry.

### 4. Kubernetes specifics

- Pin `kubernetesVersion` in the kubeadm config (the demo does), and do not run
  `config images pull`. Preflight finds the images present.
- The sandbox image: containerd's default (`pause:3.10.2` in 2.4) and kubeadm's
  expectation must both be loaded, or `sandbox_image` must be set to kubeadm's in the
  kubernetes confext. kubeadm warns about a mismatch, and containerd's pre-pull logs an
  error that `test/systemd.py` would fail.
- Image garbage collection: kubelet deletes unused images under disk pressure, and
  nothing can pull them back. Pinned images (`pinned: true` in containerd's import
  labels, or kubelet's `imageGCHighThresholdPercent`) and a large enough `/var` disk keep
  them. The control-plane images are in use, so they are safe. CNI and add-on images
  between rollouts are the risk.
- `k8s-demo.py up --images <sysext>` applies the CNI manifests it already pins, with images
  that are present.

### 5. Updates across the gap

A transfer, then the same verification as connected:

- **Connected side:** `kaetzli mirror DIR [snapshot]` downloads a snapshot's assets as
  `update` does, **plus each attestation bundle**, saved as
  `SHA256SUMS.sigstore.json`. It verifies them before writing.
- **Air-gapped side:** `KAETZLI_RELEASES=file:///media/kaetzli` (or a plain-HTTP mirror
  with the same layout). `snapshot.New` stops treating a non-GitHub base as "no
  attestation". It reads the saved bundle and verifies it against
  `go/internal/attest/trusted_root.json` and the `fwilhe2/kaetzli` ci.yml policy. Sigstore
  bundles verify offline, with the inclusion proof and signed timestamp in the bundle; only
  `attest.Fetch` needs the network today. A mirror with no bundle fails, unless the user
  passes `--no-attest` explicitly.
- `tools/fetch-image.sh --snapshot` gets the same `file://` support and saved-bundle check.
- The pinned trusted root ages. Its key-validity windows cover the bundles of the launcher's
  own era, so a launcher too old for a new release's bundle is updated through the same
  path: it is a release asset with its own attestation.

## Tests

- **`test/airgap.py $BOOT`** (done): boots with qemu user networking `restrict=on`, so the
  guest has DHCP and the host but no internet, and fails on any packet for another network
  from power-on to a minute idle, or on a failed unit. qemu captures the packets, since a
  rule in the guest would miss early boot. The test adds the default route that
  `restrict=on` leaves out of DHCP, without which a leak never reaches the NIC, and sends
  one packet on purpose to prove the capture sees them. Today it fails: timesyncd asks
  every fallback DNS server for Google's time servers, about 30 packets in the first
  minute. With timesyncd masked it passes. It joins CI's `boot` job with item 1.
- **podman**: the same boot with `SYSEXTS="podman images-test"`, where the images sysext
  holds `output/kaetzli-oci.tar`, which CI already builds, so the test needs no network.
  `podman run --pull=never` works, and so does a Quadlet unit with `Pull=never`.
- **Kubernetes**: single-node `kubeadm init` under `restrict=on` with a k8s images sysext
  built in the job (the host may pull). A pod runs, and CoreDNS answers. It gates nothing,
  like `k8s`.
- **Launcher**: unit tests for a `file://` base with a saved bundle (testdata has bundles),
  for a missing bundle failing, and for a bundle for other bytes failing.
- **`test/selftest.sh`**: if the outbound check becomes a script, it gets a fixture that
  sends one packet.

## Open questions

- Does any shipped component retry its fallbacks loudly enough to fail `systemd.py` under
  `restrict=on` before item 1 lands? The test will tell.
- Is a podman storage tree in erofs a valid `additionalimagestores` (overlay metadata, the
  `l/` link directory, read-only lock files)?
- Can import pinning in containerd survive kubelet garbage collection across all the
  images we load?
- Should the release publish the attestation bundles as assets (`SHA256SUMS.sigstore.json`),
  so a mirror is a plain download? That is a change to `collect` in `kaetzli.release`, and
  it makes `kaetzli mirror` unnecessary for anyone with curl.

## Scope

- Building kaetzli air-gapped is out of scope too. The sources image (`tools/prep.sh`,
  `tools/corresponding-source.py`) already holds every input, so that is a separate
  proposal if wanted.

## Order

1. `test/airgap.py`, which shows what leaks today (done).
2. Empty DNS/NTP fallbacks, and the test goes green and into CI.
3. Offline attestation for `file://` mirrors, and `kaetzli mirror`.
4. Images sysext: the tool, the podman load unit and its test.
5. Site confext tool: registries, containerd hosts, CA, DNS and NTP.
6. The kubernetes import unit, the sandbox image and a single-node air-gapped kubeadm test.
7. Spikes: podman's read-only store, and a hashed `CApath`.
