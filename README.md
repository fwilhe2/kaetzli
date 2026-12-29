# kaetzli 🐱

The name is Swiss German for “little cat” (Kätzli). The `-li` ending also nods to other
open-source projects.

kaetzli builds a small Linux system for virtual machines and containers. Packages
are built from pinned source archives, assembled into a read-only EROFS disk image, and
published as an OCI image. Optional systemd extensions add Podman, Kubernetes, and debugging
tools without changing the base image.

![kaetzli logo](./kaetzli.jpeg)

kaetzli runs in QEMU on Linux and macOS. Its EROFS root is read-only and needs a separate
kernel and command line to boot. Builds use pinned source archives and a pinned Debian
builder image, with Go and Rust toolchains pinned separately. kaetzli is not a self-hosting
Linux From Scratch build. The base system includes systemd, glibc, bash, coreutils,
networking tools, and the libraries and utilities required by `crun`. It has no package
manager and is not intended for physical hardware.

## Images and extensions

| Artifact | Contents |
| --- | --- |
| `output/rootfs.erofs` and `output/rootfs.cmdline` | Read-only EROFS root with a dm-verity hash tree; keep the files together. Booted with a separate kernel. |
| `output/kaetzli-disk-<arch>.qcow2` | The same root and kernel as one UEFI-bootable disk, with a `/var` partition. |
| `output/kaetzli-oci.tar` | OCI image of the userspace, without a kernel or systemd. |
| `output/extensions/*.raw` | Optional system extensions, including Podman, Kubernetes, and debugging tools. |
| `output/confexts/*.raw` | Configuration extensions used with the corresponding system extension. |

At runtime, dm-verity verifies blocks from the disk root. By default, `/var`, `/tmp`, and
`/run` are temporary filesystems. `/home` and `/root` point into `/var`, so attach a
writable `/var` disk to preserve state across reboots. The launcher creates and manages a
separate `/var` disk for each VM.

Successful image builds of `main` are published as [rolling releases](https://github.com/fwilhe2/kaetzli/releases)
for both architectures. Each release includes SBOMs and `SHA256SUMS` and is retained for
at least 37 days. Its notes explain how to boot with QEMU using either the root image and
kernel or the bootable disk (`disk-<arch>.qcow2`).

System extensions are EROFS images that systemd-sysext merges at boot. Configuration
extensions use systemd-confext. Images attached by the VM tools are read-only and verified
with dm-verity. Extensions loaded from `/var` are not verified.

## Quick start

On Linux or macOS, with QEMU installed (`brew install qemu` on a Mac), the launcher is one
file and needs no checkout:

```sh
mkdir -p ~/.local/bin   # and have it on PATH
curl -fLo ~/.local/bin/kaetzli \
  https://github.com/fwilhe2/kaetzli/releases/latest/download/kaetzli-$(uname -s | tr A-Z a-z)-$(uname -m)
chmod +x ~/.local/bin/kaetzli
kaetzli start --ext podman
kaetzli ssh
```

The launcher downloads and verifies the latest snapshot and keeps each machine's `/var`
data. The guest logs in as the unprivileged `user`, whose containers are rootless.

Run `kaetzli update` to fetch the newest snapshot, or `kaetzli update --min-age 3d` for the
newest that has been out for three days. Machines use it at their next start. If
the new snapshot fails to boot, or SSH does not become available before the timeout, the
launcher restarts the machine with the last snapshot that booted successfully and skips the
failed snapshot on future starts. `/var` is copied before the first start on another image
and put back with the old snapshot. Use `kaetzli rollback` to pin a machine to its previous
snapshot (`--var`: with `/var` as it was before the update), or `kaetzli start --snapshot latest` to follow the newest snapshot again.

To have an update go back when your workload does not work on it, name a command that checks
it. It runs in the guest as root until it succeeds, for up to five minutes (`TIMEOUT`):

```sh
kaetzli start dev --health 'curl -fsS localhost:8080'   # remembered; --no-health removes it
```

For a host without internet access, copy a snapshot where there is some, carry the directory
over (or serve it over HTTP), and update from it. The signature is checked there as well:

```sh
kaetzli mirror /media/usb/kaetzli                               # --arch arm64: for another
KAETZLI_RELEASES=file:///media/usb/kaetzli kaetzli update
```

On amd64 Linux, `kaetzli start --secure-boot` enables UEFI Secure Boot. It requires OVMF
(`ovmf` on Debian or Ubuntu, `edk2-ovmf` on Fedora). The firmware verifies the kernel,
command line, and extensions selected at startup. See [Secure Boot](docs/guides/secure-boot.md).

In a checkout, `go run ./go/cmd/kaetzli` is the same launcher. See
[Machines](#machines) for managing several VMs and booting your own build.

The published OCI image can also run under Podman or Docker. It has no package manager;
see [`examples/nginx`](examples/nginx/README.md) for software compiled for an image built on
top of kaetzli, and [`examples/grind`](examples/grind/README.md) for a finished binary.

## Host requirements

The project builds and publishes OCI images for `amd64` and `arm64`. Building from source
requires Podman. Fetching a release snapshot requires `curl`; fetching artifacts from a CI
run with `fetch-image.sh --run` also requires an authenticated GitHub CLI (`gh`). QEMU can
run with or without KVM, though KVM improves performance. The Kubernetes demo needs KVM and
about 8 GB of RAM.

## Build

Build all packages and assemble both image formats:

```sh
./tools/build-image.sh
```

The build requires Podman. It compiles each package in the repository's builder image.
Package metadata lives in `packages/<name>/env.sh`, and `packages/<name>/build.sh` contains
the build steps. Source archives are pinned by version and checksum; package compilation
runs without network access. See [How the build works](docs/guides/how-it-works.md) for the
build flow and [Build inputs](docs/guides/build-container.md) for details about the builder
and source images.

Useful variants:

```sh
./tools/build-image.sh --image-only       # assemble from the existing rootfs/
./tools/build-image.sh --flavour erofs    # assemble only the disk image
./tools/build-image.sh --only strace      # build one package, then assemble
./build.sh strace                         # build one package into staging/
./tools/clean.sh                           # remove rebuildable build output
```

Build products are written under `output/`; package staging is under `staging/`, with the
merged filesystem under `rootfs/`. The default clean removes rebuildable output but keeps
source downloads and VM disks; see `./tools/clean.sh --help` for options.

To add local files, pass a directory laid out like the target filesystem with `--extra`:

```sh
./tools/build-image.sh --image-only --extra extra
```

Only new files under `usr/`, `etc/`, or `opt/` are accepted; security-sensitive paths and
privileged files are rejected. Added files are listed in build output, a hash manifest, and
the SBOM. Add software built from source as a package.

For build details, see the [documentation index](docs/README.md).

## Disk image behavior

- **Immutable root:** EROFS is mounted read-only, and dm-verity checks blocks against the
  root hash in `rootfs.cmdline`. A mismatch causes an I/O error.
- **Ephemeral state by default:** `/var`, `/tmp`, and `/run` are tmpfs. A VM can attach a
  disk for `/var`; systemd formats a blank disk and grows its filesystem when the disk is
  enlarged.
- **SSH keys only:** accounts have no passwords and sshd accepts keys. the launcher creates and
  keeps a key for each VM.
- **Hardened binaries:** every package is compiled with a stack protector,
  `_FORTIFY_SOURCE=3`, stack clash protection and full RELRO; dynamically linked
  executables are PIE.
- **Networking:** systemd-networkd and systemd-resolved provide guest networking. The base
  includes `ip`, `ping`, and `curl` for inspection and connectivity checks.

See [Debugging](docs/guides/debugging.md) for console and log details.

## Bootable disk

The root and kernel are also available together as a GPT disk for VMMs and clouds that boot
UEFI disks. The disk contains a unified kernel image on an EFI system partition, the
verified root, and a blank `/var` partition that is formatted on first boot.
`tools/build-image.sh` creates this disk with the default settings; releases publish it as
`disk-<arch>.qcow2`.

```sh
./tools/fetch-image.sh --disk               # the latest snapshot's, verified
./tools/build-disk.sh                       # output/kaetzli-disk-<arch>.raw and .qcow2
./tools/build-disk.sh --cloud openstack     # runs the instance's user data at boot
./tools/build-disk.sh --bus scsi --ssh-key ~/.ssh/id_ed25519.pub
```

See [Bootable disk](docs/guides/disk.md) for options and how to boot or upload it.

## Machines

The launcher manages QEMU machines on Linux and macOS. Each has its own `/var` disk, machine
ID, and SSH key under `~/.local/share/kaetzli` (`~/Library/Application Support/kaetzli` on
macOS). The default name is `kaetzli`; supply a name to manage more.

```sh
kaetzli start dev --ext podman --mem 4096 --size 20G
kaetzli ssh dev podman run --rm docker.io/library/alpine:latest echo hello
kaetzli stop dev
kaetzli snapshot dev before-change      # copy /var; `restore dev before-change` puts it back
kaetzli update && kaetzli restart dev   # the newest release, same /var
kaetzli list
```

`ssh` connects as the unprivileged `user`; pass `--root` for administrative access. Options
to `start` are remembered. `kaetzli help` lists every command.

Changes to `/etc` are kept too: [Your own settings](docs/guides/settings.md).

To have a machine updated without you:

```sh
kaetzli restart dev --health 'systemctl is-active web'   # optional: what has to work afterwards
kaetzli auto-update on dev --window 04:00-06:00          # and --min-age 3d, for a lag
kaetzli auto-update                                      # the schedule, and how the last run went
kaetzli auto-update on dev --on-failure 'curl -sfd @- https://ntfy.example/kaetzli'
```

Once a day it fetches the newest release and, within the window, restarts the machine if it is on
an older one. An update that does not come up goes back, `/var` included. If a run
fails, `--on-failure` runs a command on the host with the report on its standard input
(`mail -s kaetzli you`, `notify-send kaetzli "$(cat)"`), and `kaetzli list` says so. Stopped and pinned
machines are left alone; clusters have `kaetzli cluster update`. Options for one boot
(`--credential`, `--init`, `-- ARGS`) are not repeated, and the launcher does not update itself.

In a checkout with Go installed, run the launcher from source. `--image output` boots your
own build, or what `./tools/fetch-image.sh` downloaded if there is none; leave it out to boot
the latest release:

```sh
go run ./go/cmd/kaetzli start dev --image output
go run ./go/cmd/kaetzli ssh dev
go run ./go/cmd/kaetzli run --rm --image output   # console here, nothing kept
```

`go install ./go/cmd/kaetzli` installs it as `kaetzli`. Either way it uses the same
machines.

## Kubernetes cluster

`kaetzli cluster` runs a Kubernetes cluster to keep, for hosting apps at home or for training:
a control plane and workers as virtual machines, with storage, ingress and metrics. It needs
Linux with KVM, QEMU 8 or newer, about 8 GB of free RAM for the sizes below, and no root.

To try it, install the launcher from a checkout (or as in [Quick start](#quick-start), from the
first release that has the `cluster` command), and make a cluster named `lab`:

```sh
go install ./go/cmd/kaetzli             # into ~/go/bin; have it on PATH
kaetzli cluster up lab --workers 2 --worker-mem 2048
kaetzli cluster status lab              # its machines, and the ports of the ingress
```

The first start downloads the images and takes several minutes. If it fails, run the same `up` again.
Then host something on it:

```sh
kaetzli cluster kubectl lab create deployment hello --image=docker.io/library/nginx:alpine
kaetzli cluster kubectl lab expose deployment hello --port=80
kaetzli cluster kubectl lab create ingress hello --rule='hello.home.arpa/*=hello:80'
curl -H 'Host: hello.home.arpa' http://localhost:8080   # port 80 if `status` says so
```

Look after it, and delete it when done:

```sh
kaetzli cluster up lab --workers 3      # `up` also changes a cluster: workers, ports, memory
kaetzli cluster dashboard lab           # Headlamp in the browser
kaetzli cluster ssh lab worker-1        # a root shell on a node
kaetzli cluster backup lab              # etcd, keys and volumes; `cluster restore FILE`
kaetzli cluster update lab              # the newest image and Kubernetes, node by node
kaetzli cluster rm lab
```

Without a name, the commands use a cluster called `home`. `kaetzli cluster up --autostart` has it
start and stop with the host. See [Kubernetes cluster at home](docs/guides/cluster.md) for ports 80 and 443,
storage, backups and exam practice.

## System extensions

Extensions add software without requiring a new base image. The repository provides
`podman`, `kubernetes`, and `debug` extensions. Attach one or more when starting a VM, for
example with `--ext podman,debug`.

The Podman extension includes Quadlet and rootless container support. The Kubernetes
extension includes kubelet, kubeadm, kubectl, containerd, crictl, and CNI plugins. Each
Kubernetes node needs persistent storage for `/var`. To test the image itself in a checkout, start the
three-node demo:

```sh
./tools/k8s-demo.py up
./tools/k8s-demo.py kubectl get pods -A
./tools/k8s-demo.py down
```

The demo requires KVM, about 8 GB of RAM, and network access to `registry.k8s.io` and
`ghcr.io`. [System extensions](docs/guides/sysext.md) explains how to build, attach, and
verify extensions. The [documentation index](docs/README.md) links to the guides and design
proposals.

## Verification and maintenance

CI builds both architectures and checks image contents, dependencies, licenses, symbols,
kernel configuration, boot behavior, containers, extensions, and reproducibility of image
assembly. The CVE scan reports findings from the SBOMs but does not gate the build.
Kubernetes cluster and node-conformance jobs also run separately from the required CI
result. The main branch publishes a multi-architecture OCI image tagged `latest` and with
its commit. Run an individual test with the image and kernel paths it needs, for example:

```sh
./test/podman.py output/rootfs.erofs rootfs/boot/bzImage
```

To assemble the complete source corresponding to a build for a GPL source request, run:

```sh
./tools/corresponding-source.py 20261107.094545-751   # a release name, or a commit (BUILD_ID)
```

Each main-branch build publishes attestations for its OCI images and their SBOMs, as well
as for each boot-bundle file (disk image, command line, kernel, and extensions). Use
`gh attestation verify` to check that an asset came from this repository's CI and identify
the commit that produced it:

```sh
gh attestation verify oci://ghcr.io/fwilhe2/kaetzli/kaetzli:latest -R fwilhe2/kaetzli
gh attestation verify output/boot-image/rootfs.erofs -R fwilhe2/kaetzli
```

`tools/fetch-image.sh` checks the bundle signature. Set `REQUIRE_ATTESTATION=1` to make it
reject bundles without an attestation. The launcher verifies each snapshot's attestation
without requiring `gh` before downloading the remaining files.

You can also rebuild a release locally and compare each asset byte for byte with the
published version. The first build may take several hours; see [Build reproduction](docs/proposals/reproducing-a-build.md):

```sh
./tools/rebuild-release.py 20261107.171105-764
```

`./tools/check-updates.py` checks package versions, additional vendored archives, and
upstream patch series. `./tools/bump-version.sh <package> <version>` updates a package pin
and checksum. The update workflow opens pull requests for available updates at 17:00 UTC.
Pull requests with green CI are merged between 20:00 and 05:00 UTC. Add the `hold` label to
keep a pull request out of the merge window; closing it only skips that night's run.

A package can carry patches in `packages/<name>/patches/`. Run
`./tools/check-patches.sh` to check that they apply. See [Patches](docs/guides/patches.md).

To add a package, create `packages/<name>/env.sh` and `packages/<name>/build.sh`. In
`env.sh`, declare its version, source URL, checksum, and license. See `CLAUDE.md` for
build-system constraints and common pitfalls.

## License

This repository is available under the [MIT License](LICENSE). The images contain free
software from other projects, each distributed under its own license. License texts are
installed under `/usr/share/licenses/<package>/`. The SBOM
(`/usr/share/kaetzli/sbom.json`, also included with each release) lists each package's
license and source. Each release identifies the sources image containing the tarballs and
patches used for the build. The images come with ABSOLUTELY NO WARRANTY, to the extent
permitted by applicable law.
