# Documentation

New here? Start with the [README](../README.md), then read [Machines](guides/machines.md) or
[Kubernetes cluster at home](guides/cluster.md). Guides cover implemented features. Proposals
are design notes; each states at the top how much of the proposal has been implemented.

## Use kaetzli

- [Machines](guides/machines.md): start, update, roll back and snapshot virtual machines.
- [Your own settings](guides/settings.md): network, registry mirrors, services and containers
  that stay across restarts and updates.
- [Kubernetes cluster at home](guides/cluster.md): run, update, back up and practise on a
  cluster of virtual machines.
- [System extensions](guides/sysext.md): attach Podman, Kubernetes and debugging tools, or
  build your own.
- [Debugging](guides/debugging.md): tools in the base and the debug extension, expected boot
  messages, and how login and SSH access work.
- [Bootable disk](guides/disk.md): the image as one UEFI-bootable disk, for VMMs and clouds.
- [User data](guides/user-data.md): running a cloud instance's user data at boot.
- [Secure Boot](guides/secure-boot.md): booting the signed or enrolled image under UEFI.

## Understand and build it

- [What kaetzli is](what-kaetzli-is.md): the design choices and how they are enforced, for
  readers familiar with building Linux images.
- [How the build works](guides/how-it-works.md): package builds, assembly, and CI.
- [Build inputs](guides/build-container.md): builder and sources images.
- [Linking](guides/linking.md): runtime library compatibility and ELF checks.
- [Patches](guides/patches.md): package patches, upstream patch series, and CVE fixes.
- [Python tooling](../python/README.md): the package behind the tests and tools.

## Design notes of finished work

- [Releases](proposals/release.md): the rolling-release model, snapshot retention, and why
  there are no supported versions.
- [Launcher](proposals/launcher.md): how the launcher works. Windows is open.
- [Build reproduction](proposals/reproducing-a-build.md): rebuilding a release and comparing
  it. An archive of the complete recipe is open.
- [Always latest](proposals/always-latest.md): keeping machines and clusters on the newest
  snapshot, the risks, and what is missing.
- [Ideas from other builders](proposals/ideas-from-other-builders.md): checks, hardening
  and SBOM features adapted from Talos, LinuxKit, Flatcar and podman-machine-os.
- [Smaller, more secure, easier to verify](proposals/size-security-verification.md): kernel
  lockdown, measured boot, and attestation in the launcher.
- [Host-side scripts](proposals/host-scripting.md): which tests and tools moved from bash
  to Python, and what is left.

## Proposals

Machines and hosts:

- [Air-gapped instances](proposals/air-gapped.md): running without internet access. The image
  and its updates are done; moving container images across is not.
- [Cloud VPS](proposals/cloud-vps.md): kaetzli as the operating system of a VPS, with the
  providers' requirements.
- [macOS container host](proposals/container-host.md): the image as a Podman VM.
- [GitHub Actions runner](proposals/github-runner.md): each job in a VM of its own.
- [Kiosk](proposals/kiosk.md): an extension that boots into a locked-down browser.

Kubernetes:

- [Homelab cluster](proposals/homelab-cluster.md): what `kaetzli cluster` does not do yet:
  optional add-ons, workers on other hosts, an Istio demo.
- Add-ons for that cluster: [certificates](proposals/cluster-certificates.md) (cert-manager),
  [NetworkPolicies](proposals/cluster-network-policies.md) on flannel,
  [NAS volumes](proposals/cluster-nas-storage.md) (NFS),
  [monitoring](proposals/cluster-monitoring.md) (Prometheus, alerts first) and
  [apps from Git](proposals/cluster-gitops.md) (Flux).
- [Persistent volumes](proposals/persistent-volumes.md): storage on Kubernetes nodes. The
  demo has a StorageClass; a data disk is open.

Build and project:

- [Image variants](proposals/image-variants.md): select package sets at assembly time.
- [Build dependencies](proposals/extension-dependencies.md): compile packages against
  other packages of this repository. Libraries inside extensions are open.
- [Own toolchain](proposals/own-toolchain.md): GCC, binutils and library headers of our own
  instead of Debian's, and what each phase costs.
- [Auditability](proposals/compliance.md): what a corporate audit would find, and what
  would make one easier.
