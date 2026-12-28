# Documentation

The guides explain behavior that is currently implemented. The proposals describe design
work and state how much of each proposal has been implemented; some are now partly or
fully complete.

## Guides

- [What kaetzli is](what-kaetzli-is.md): the project's design choices and how they are
  enforced, for readers familiar with Linux image building.
- [How the build works](guides/how-it-works.md): package builds, assembly, and CI.
- [Build inputs](guides/build-container.md): builder and sources images.
- [Patches](guides/patches.md): package patches, upstream patch series, and CVE fixes.
- [Linking](guides/linking.md): runtime library compatibility and ELF checks.
- [System extensions](guides/sysext.md): build and attach extensions.
- [Your own settings](guides/settings.md): network, registry mirrors, services and containers
  that stay across restarts and updates.
- [Kubernetes cluster at home](guides/cluster.md): run, update, back up and practise on a
  cluster of virtual machines.
- [Bootable disk](guides/disk.md): the image as one UEFI-bootable disk, for VMMs and clouds.
- [Secure Boot](guides/secure-boot.md): booting the signed or enrolled image under UEFI.
- [User data](guides/user-data.md): running a cloud instance's user data at boot.
- [Debugging](guides/debugging.md): tools in the base and debug extension, expected boot
  messages, and how login and SSH access work.

## Proposals

- [Build dependencies](proposals/extension-dependencies.md): compile packages against
  other packages built in this repository.
- [Own toolchain](proposals/own-toolchain.md): gcc, binutils, Go, Rust and library headers
  of our own instead of sid's; effort, build time and what each phase removes.
- [Image variants](proposals/image-variants.md): select package sets at assembly time.
- [Cloud VPS](proposals/cloud-vps.md): using kaetzli as the operating system booted by a
  VPS provider, including provider requirements and remaining integration work.
- [Air-gapped instances](proposals/air-gapped.md): running without internet access; the image
  itself and updates are done, moving container images across is not.
- [GitHub Actions runner](proposals/github-runner.md): each job in a VM of its own.
- [Kiosk](proposals/kiosk.md): an extension that boots into a locked-down browser.
- [macOS container host](proposals/container-host.md): use the image as a Podman VM.
- [Releases](proposals/release.md): the implemented rolling-release model, snapshot
  retention, and lack of long-term supported versions.
- [Always latest](proposals/always-latest.md): moving machines and Kubernetes nodes to
  every new snapshot by replacement, and what is missing for that.
- [Launcher](proposals/launcher.md): the Linux launcher that runs without a checkout, and
  proposed support for additional platforms and VM-management features.
- [Build reproduction](proposals/reproducing-a-build.md): archive the recipe as a future
  improvement; package patches are already supported ([guide](guides/patches.md)).
- [Ideas from other builders](proposals/ideas-from-other-builders.md): checks, hardening
  and SBOM features adapted from Talos, LinuxKit, Flatcar and podman-machine-os.
- [Smaller, more secure, easier to verify](proposals/size-security-verification.md): the
  2026-11-21 pass (kernel lockdown, kmod, measured boot, attestation in the launcher) and
  what is still open.
- [Host-side scripts](proposals/host-scripting.md): which tests and tools move from bash
  to Python, and in what order.
- [Homelab cluster](proposals/homelab-cluster.md): what `kaetzli cluster` does not do yet:
  optional add-ons, workers on other hosts, an Istio demo.
- Add-ons for that cluster: [certificates](proposals/cluster-certificates.md) (cert-manager),
  [Gateway API](proposals/cluster-gateway-api.md) (Traefik),
  [NetworkPolicies](proposals/cluster-network-policies.md) on flannel,
  [NAS volumes](proposals/cluster-nas-storage.md) (NFS),
  [monitoring](proposals/cluster-monitoring.md) (Prometheus, alerts first) and
  [apps from Git](proposals/cluster-gitops.md) (Flux).
- [Persistent volumes](proposals/persistent-volumes.md): storage for PersistentVolumeClaims
  on Kubernetes nodes; the demo has a StorageClass, a data disk is still open.
- [Auditability](proposals/compliance.md): what a corporate audit would find, and what
  would make one easier (change control, evidence, security policy).

See the [project README](../README.md#host-requirements) for host architecture and tool
requirements.
