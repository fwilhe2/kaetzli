# What kaetzli is

This document describes kaetzli's design and the checks that enforce it. It is intended for
readers familiar with building Linux images. The behavior described here is implemented on
`main`; the [guides](README.md) explain individual features in more detail.

## In one paragraph

kaetzli builds a Linux userspace from pinned upstream source archives. It produces a
read-only EROFS root protected by dm-verity for virtual machines, and an OCI image of the
same userspace. It runs in QEMU; the kernel also has the drivers for the devices of
Firecracker and Apple's Virtualization.framework, tested on QEMU machines shaped like
theirs. Podman, Kubernetes, and debugging tools are provided as dm-verity-verified system
extensions. Every successful image build of `main` is published as a rolling release.
Upstream updates are proposed daily and merged automatically when CI passes. The project
does not maintain stable versions or backport fixes.

## The build

Packages are compiled in a single builder image based on a Debian sid snapshot pinned by
date. Go and Rust come from separately pinned upstream releases whose signatures are
checked. The build does not use a cross-toolchain stage. kaetzli builds its own glibc and
uses it as the `--sysroot` for every package, including the builder. For other libraries,
packages compile against the builder's development files and run on kaetzli's own copies;
`curl` and OpenSSH compile against kaetzli's OpenSSL. Three ELF checks validate this
arrangement:

- `check-rootfs-deps.py`: every `NEEDED` resolves inside the image.
- `check-symbol-versions.py`: every versioned symbol is defined by a shipped library.
- `check-symbol-resolution.py`: every unversioned undefined symbol resolves in the
  `NEEDED` closure.

See [Linking](guides/linking.md).

Each package declares its version, source archive SHA-256, and SPDX license in `env.sh`.
The preparation step handles network access and creates or fetches the builder and sources
images. Their tags are derived from their inputs. Package compilation runs with
`--network=none`. Upstream's patches for bash, ncurses, glibc, GCC and OpenSSL, and the
project's own, are applied with `--fuzz=0`. If a version bump makes a patch redundant
or invalid, the build fails until the patch is removed or updated.

Optional features that require libraries absent from the image are disabled during package
configuration. Otherwise a package could compile successfully and fail at runtime because
it linked against a library available only in the builder. Known exceptions are listed in
`test/known-missing-libs.txt`.

The build applies Fedora's compiler and linker hardening flags, including
`_FORTIFY_SOURCE=3`, stack protection, stack-clash protection, CET/BTI, full RELRO, and
PIE. Go binaries use `-buildmode=pie`. `check-hardening.py` inspects the resulting
binaries, and known exceptions are listed in `test/known-unhardened.txt`. Release builds
also set optimization flags explicitly because Meson otherwise defaults to `-O0`.

## The image

The root filesystem uses zstd-compressed EROFS with a dm-verity hash tree appended to the
same file. The root hash is stored in `rootfs.cmdline` as a `dm-mod.create=` table, allowing
the kernel to set up verity without an initrd. Reading a modified block returns an I/O
error. `test/verity.py` verifies this by booting a tampered image.

State and persistence are handled separately from the root filesystem. By default, `/var`,
`/tmp`, and `/run` are tmpfs. The `/home`, `/root`, and `/opt/bin` paths point into `/var`.
When a disk is attached at `/var`, the system formats it on first boot and grows the
filesystem when the partition is enlarged. `/etc` comes from the root image and receives a
writable overlay when `systemd-confext` merges. Changes go to
`/var/lib/extensions.mutable/etc`; files that have not been changed continue to come from
the image. Under Secure Boot, `/etc` remains read-only. First-boot setup runs during image
assembly: `systemd-sysusers`, `systemd-tmpfiles`, `systemctl preset-all`, and `ldconfig`
run there, and their boot units are masked. The boot test catches packages that try to
write to `/etc` before the overlay is ready.

The image is kept small by removing files that are not needed at runtime. Trimming removes
link-time files, documentation, locales other than C, most gconv modules and terminfo, and
PAM/NSS modules that no configuration references. The size ceilings in
`test/size-budget.txt` are enforced in CI; the commit that raises a limit says why. Entries
in `test/image-files/` also ensure that removed files do not reappear after a version bump.

The kernel starts from `defconfig` and `kvm_guest.config`. Configuration fragments remove
unneeded hardware support and enable features for containers, Kubernetes, KSPP, and
tracing. Kernel modules are disabled. Because Kconfig silently ignores some invalid
fragment entries, `build.sh` checks that requested symbols are enabled, disabled symbols
remain off, and every named symbol exists. `kernel-parity.py` requires amd64 and arm64 to
provide the same features. `kernel-caps.py` checks the symbols required by container
engines, while `kernel-hardening.py` checks hardening options such as integrity-mode
lockdown and KSPP recommendations. The project follows the latest stable kernel series,
starting from its first stable release (`x.y.1`).

The image contains no setuid or setgid files; assembly fails if any are present. Rootless
helpers such as `newuidmap` and `pasta` receive file capabilities during assembly. Accounts
have no passwords: every password field in `shadow` is `*`, and the build rejects password
hashes. The VMM supplies a `login.noauth` credential for console access and per-boot SSH
keys for remote access. `systemd.py` compares each unit's `systemd-analyze security` score
with the limits in `test/unit-exposure.txt`.

The only general-purpose interpreter in the image is bash. Perl, Python, Lua, and
JavaScript runtimes are omitted. Since `make install` may install scripts that require
these runtimes (for example, iproute2's `routel` or OpenSSL's `c_rehash`), package builds
remove them explicitly. `test/image-files/interpreters.txt` makes the build fail if one is
included.

The OCI image uses the same userspace tree as the disk image, with the kernel, systemd,
udev, PAM, and sshd removed. Checks ensure that no remaining files depend on the removed
libraries. `oci-trim.py` reports the differences during assembly.

The project adds optional software through system extensions rather than a package
manager. The Podman extension includes netavark, aardvark-dns, pasta, and shadow. The
Kubernetes extension includes kubelet, kubeadm, containerd, and CNI plugins; the previous
minor version has an extension of its own. The debug
extension includes strace, tcpdump, gdbserver, perf, and bpftool. Each extension is a
systemd-sysext image with its own dm-verity table and SBOM. The base includes the kernel
features needed by containers, along with `crun`, seccomp support, conmon, and nftables, so
`crun run` works without an extension.

## Supply chain

Image assembly is reproducible and CI checks the result. Timestamps use one
`SOURCE_DATE_EPOCH`; tar archives use a shared normalization function; and assembly retains
only `security.capability` extended attributes. CI assembles the images twice and compares
the EROFS image, command line, OCI archive, SBOMs, and extensions byte for byte.
`test/reproducible.sh` can also build individual packages twice from clean worktrees; it is
run locally, not in CI. To reproduce a release, `tools/rebuild-release.py` builds it from
its tag in a clean worktree and compares every asset for the host architecture with the
release's `SHA256SUMS`.

The SBOM is generated from package build records. Each record includes the package pins,
patch hashes, and license. During assembly, records for packages that still own files in
the image are combined into an SPDX 2.3 SBOM. Go modules and Rust crates are listed as
contained packages, NVD CPEs are attached, and CVEs fixed by patches are represented as
VEX statements. `check-sbom.py` validates the completed SBOM.

Every package must declare an SPDX license that is DFSG-free. `check-licenses.py` verifies
the declarations in its own workflow. Upstream license texts are installed under
`/usr/share/licenses/<pkg>/`, and assembly checks that later steps do not change them. Each
release identifies the sources image containing its tarballs and patches by both digest and
tag (`sources:<snapshot>`).

Builds on `main` publish attestations for the OCI images, their SBOMs, and every file in
the boot bundle. `tools/fetch-image.sh` checks downloaded files against the release's
`SHA256SUMS` or the CI bundle manifest. When `gh` is available, it also verifies the
attestations.

Secure Boot protects the command line and the root hash by sealing them into a unified
kernel image (UKI). With OVMF on amd64, the firmware accepts only the authorized UKI, and
the stub ignores command-line arguments passed separately by the VMM. `test/secureboot.py`
checks that an injected `init=/bin/bash` does not replace the sealed command line and that
the firmware rejects an unsigned image. The test also checks the `/var` disk and its
credentials. Releases include an unsigned UKI (`uki-<arch>.efi`); the project does not
hold a signing key. The launcher can enroll the digest of the UKI it will boot and seal the
extension tables into it, without a signing key. Under Secure Boot, extensions stored on
`/var` are not merged. Arm64 is not supported yet.

## Release and update model

The project follows a rolling release model without backports. The update workflow checks
upstream each day at 17:00 UTC and opens pull requests for new releases, patch series, or
glibc branch commits. Pull requests that pass CI are merged automatically between 20:00
and 05:00 UTC. Add the `hold` label to defer a pull request. Each successful `main` build
that changes a build input is published as a GitHub release named
`YYYYMMDD.HHMMSS-<run>`. Release assets and tags are immutable. Each release descends from
the previous one and is retained for at least 37 days; the latest release is kept
indefinitely. The project does not plan to publish a `1.0` release. See
[Releases](proposals/release.md).

CI caches are limited to about two weeks. On the 1st and 15th of each month, `main` builds
from scratch, including the builder and sources images. This catches builds that depend
on stale cached data.

The launcher (`kaetzli`, a static Go binary included in each release) can
replace a machine's root while preserving `/var`, on demand or every day. It copies `/var`
first. If the new snapshot fails to boot, does not provide SSH before the timeout, or fails
the user's health check, the launcher restarts with the last snapshot that worked and the
copied `/var`, and skips the failed snapshot on later starts. See
[Machines](guides/machines.md).

## Testing

Most boot tests run systemd under QEMU, using KVM when the runner supports it. They cover
DHCP, DNS, TLS with `curl`, SSH, `crun`, Podman with seccomp and Quadlet, rootless Podman,
persistent `/var`, extensions, verity tampering, Firecracker- and
Virtualization.framework-compatible device sets, listening sockets, and the debug tools.
`systemd.py` requires the system to reach `running`, remain untainted, and avoid journal
messages at `err` priority or above, except for those listed in
`test/known-journal-messages.txt`. Console output is checked for warnings, kernel oopses,
segfaults, and emergency mode. The test suite also runs host-built C, C++, Rust, and Go
binaries in the image (`prebuilt.sh`). A three-node kubeadm cluster and
`kaetzli cluster` (update, backup, restore) are tested on every build. Upstream
NodeConformance end-to-end tests run when packages, the image, or the test harness changes.
The Kubernetes jobs do not gate the required CI result.

`test/selftest.sh` checks the tree-validation scripts against fixtures containing known
problems. Each script must fail and identify the problem. This guards against checks that
silently skip inputs they cannot evaluate.

Several CI outputs are informational rather than gates. They include Grype CVE scans with
EPSS, KEV, and distribution verdicts; a CVE workbook in each release; size and boot-time
history; comparisons with `debian-slim`; and package and size diffs against the previous
release. `kernel-config-diff.py` reports newly enabled `default y` drivers on kernel update
pull requests.

## What it is not

kaetzli is not for production. It is a hobby project and proof of concept, made to explore and
demonstrate ideas. It follows security best practices as well as it can, without support or a
security response.

kaetzli is not a self-hosting Linux From Scratch build: Debian supplies the C toolchain,
while Go and Rust use upstream toolchains. It targets virtual machines, not physical
hardware, and does not provide a package manager. Add software through package builds or
system extensions. There are no supported version branches; users must be able to move to
the latest build. The image is coupled to Debian sid: libraries such as glib,
and the GCC runtime, must remain compatible with sid's versions. The checks report version skew but do not
remove that dependency.
