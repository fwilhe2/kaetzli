# kaetzli 🐱

A small Linux system for virtual machines and containers. It is built from source and tracks
the latest upstream releases.

![kaetzli logo](./kaetzli.jpeg)

> [!WARNING]
> **Not for production.** kaetzli is a hobby project and proof of concept for exploring and
> demonstrating ideas. It follows security best practices as well as it can, but it has no
> support or security response, and there is no guarantee that a later release will work for you.

- **A real userspace:** systemd, glibc, bash, coreutils, OpenSSH, networking tools, `curl` and `crun`.
- **Read-only and verified:** the root is one EROFS image, checked block by block with dm-verity.
  Your data and settings live on a disk of their own.
- **Extensions instead of a package manager:** attach Podman, Kubernetes or debugging tools at boot.
- **Always current:** new upstream versions are merged every night, and each build that passes the
  tests is a release. There are no stable branches and no backported fixes.
- **Checkable:** pinned sources, reproducible images, signed build provenance, and an SBOM.

kaetzli runs in QEMU on Linux and macOS for `amd64` and `arm64`, and as a container image. It is
not intended for physical hardware. Debian supplies the compiler, so this is not a self-hosting
Linux From Scratch build. [What kaetzli is](docs/what-kaetzli-is.md) explains the design.

The name is Swiss German for “little cat” (Kätzli). The `-li` ending also nods to other open-source
projects.

## Quick start

You need QEMU (`qemu-system-x86` on Debian, Ubuntu and Fedora, or `brew install qemu` on macOS) and
an OpenSSH client. Install the single-file launcher:

```sh
mkdir -p ~/.local/bin   # and have it on PATH
curl -fLo ~/.local/bin/kaetzli \
  https://github.com/fwilhe2/kaetzli/releases/latest/download/kaetzli-$(uname -s | tr A-Z a-z)-$(uname -m)
chmod +x ~/.local/bin/kaetzli
```

Start a machine with Podman, then run a container in it:

```sh
kaetzli start --ext podman
kaetzli ssh podman run --rm docker.io/library/alpine:latest echo hello
kaetzli ssh             # a shell; --root for root
kaetzli stop
```

The first start downloads and verifies about 260 MB. On Linux, your user needs access to
`/dev/kvm` for hardware acceleration. Without it, QEMU emulates the machine and runs slowly.

The container image has the same userspace, without the kernel and systemd:

```sh
podman run --rm -it ghcr.io/fwilhe2/kaetzli/kaetzli:latest
```

It has no package manager. The examples show how to build on it:
[`examples/nginx`](examples/nginx/README.md) for software you compile,
[`examples/grind`](examples/grind/README.md) for a finished binary.

## Machines

The launcher keeps any number of machines. Each has a `/var` disk, which holds everything that
changes: home directories, containers, and what you configure in `/etc`.

```sh
kaetzli start dev --ext podman --mem 4096 --size 20G    # options are remembered
kaetzli ssh dev
kaetzli list
kaetzli update && kaetzli restart dev                   # the newest release, same /var
kaetzli auto-update on dev --window 04:00-06:00         # or have that done every day
```

An update that does not come up is taken back, `/var` included. There are no passwords: the launcher
makes an SSH key for each machine.

See [Machines](docs/guides/machines.md) for updates, rollback, snapshots and hosts without internet
access, and [Your own settings](docs/guides/settings.md) for network, services and containers that
start at boot. `kaetzli help` lists every command.

## Kubernetes cluster

`kaetzli cluster` runs a Kubernetes cluster on one Linux host for home apps or training. The
control plane and workers run as virtual machines, with storage, ingress, and metrics. It needs
KVM, QEMU 8 or newer, and about 8 GB of free RAM for the sizes below; it does not need root.

```sh
kaetzli cluster up lab --workers 2 --worker-mem 2048
kaetzli cluster status lab              # its machines, and the ports of the ingress
```

The first start takes several minutes. If it fails, run the same `up` command again. Then deploy an app:

```sh
kaetzli cluster kubectl lab create deployment hello --image=docker.io/library/nginx:alpine
kaetzli cluster kubectl lab expose deployment hello --port=80
kaetzli cluster kubectl lab create ingress hello --rule='hello.home.arpa/*=hello:80'
curl -H 'Host: hello.home.arpa' http://localhost:8080   # port 80 if `status` says so
```

Look after it, and delete it when done:

```sh
kaetzli cluster dashboard lab           # Headlamp in the browser
kaetzli cluster ssh lab worker-1        # a root shell on a node
kaetzli cluster backup lab              # etcd, keys and volumes
kaetzli cluster update lab              # the newest image and Kubernetes, node by node
kaetzli cluster rm lab
```

See [Kubernetes cluster at home](docs/guides/cluster.md) for ports 80 and 443, storage, restoring a
backup, starting with the host, and exam practice.

## Extensions

| Extension | Contents |
| --- | --- |
| `podman` | Podman with Quadlet, networking and rootless containers |
| `kubernetes` | kubelet, kubeadm, kubectl, containerd, crictl and CNI plugins |
| `debug` | strace, perf, bpftool, tcpdump, gdbserver, socat and jq ([Debugging](docs/guides/debugging.md)) |

Attach them with `--ext podman,debug`. [System extensions](docs/guides/sysext.md) explains how to
build your own.

## Other ways to run it

Every [release](https://github.com/fwilhe2/kaetzli/releases) includes files for both architectures
and instructions for booting them with plain QEMU. Releases are kept for at least 37 days.

- **UEFI virtual machines and clouds:** `disk-<arch>.qcow2` has the kernel, the root and a `/var`
  partition on [one bootable disk](docs/guides/disk.md). It can run a cloud's
  [user data](docs/guides/user-data.md).
- **Secure Boot:** `kaetzli start --secure-boot`, on amd64 Linux with OVMF
  ([guide](docs/guides/secure-boot.md)).

## Build it yourself

You need Podman and a checkout. A full build compiles glibc, the kernel and every package, and can
take several hours the first time:

```sh
./tools/build-image.sh
go run ./go/cmd/kaetzli start dev --image output    # boot it; needs Go
```

| Output | Contents |
| --- | --- |
| `output/rootfs.erofs`, `output/rootfs.cmdline` | The root and its kernel command line. Keep them together: the command line has the root hash |
| `rootfs/boot/bzImage` | The kernel |
| `output/kaetzli-disk-<arch>.qcow2` | The bootable disk |
| `output/kaetzli-oci.tar` | The container image |
| `output/extensions/`, `output/confexts/` | The extensions, and their files for `/etc` |

Useful variants:

```sh
./tools/build-image.sh --only strace              # build one package, then assemble
./tools/build-image.sh --image-only               # assemble what is already built
./tools/build-image.sh --image-only --extra DIR   # and add files from DIR/{usr,etc,opt}
./tools/fetch-image.sh                            # or download a release into output/boot-image/
./tools/clean.sh                                  # delete what can be rebuilt
```

See [How the build works](docs/guides/how-it-works.md).

## Verify a release

The launcher and `tools/fetch-image.sh` check what they download. To do it yourself, with the GitHub CLI:

```sh
gh attestation verify rootfs-amd64.erofs -R fwilhe2/kaetzli
gh attestation verify oci://ghcr.io/fwilhe2/kaetzli/kaetzli:latest -R fwilhe2/kaetzli
```

These commands show that this repository's CI built each file and identify the source commit. To
check that the result can be reproduced from the source, [rebuild the release](docs/proposals/reproducing-a-build.md)
and compare it byte for byte:

```sh
./tools/rebuild-release.py 20261229.024738-1261
```

Each release also has SBOMs and a report of known vulnerabilities.

## Questions and ideas

Use the [discussions](https://github.com/fwilhe2/kaetzli/discussions).

## Work on kaetzli

- **Add a package:** create `packages/<name>/env.sh` (version, source URL, checksum, license) and
  `packages/<name>/build.sh`. [`CLAUDE.md`](CLAUDE.md) has the project's fixed constraints, the
  questions a new package has to answer, and the common pitfalls.
- **Update a package:** `./tools/check-updates.py` reports new versions and
  `./tools/bump-version.sh <package> <version>` pins one. A workflow does this every day and merges what
  passes CI. The label `hold` keeps a pull request out.
- **Patch a package:** see [Patches](docs/guides/patches.md).
- **Test:** CI checks the image and boots it on both architectures. The same tests run locally, for
  example `./test/podman.py output/rootfs.erofs rootfs/boot/bzImage`.

The [documentation index](docs/README.md) lists all guides, and proposals for future work.

## License

This repository is available under the [MIT License](LICENSE). The images contain free software from
other projects, each under its own license. The texts are in `/usr/share/licenses/<package>/`, and the
SBOM (`/usr/share/kaetzli/sbom.json`, also in each release) names every package's license and source.

For the complete corresponding source of a release, as the GPL asks for:

```sh
./tools/corresponding-source.py 20261229.024738-1261   # a release name, or a commit
```

The images come with ABSOLUTELY NO WARRANTY, to the extent permitted by applicable law.
