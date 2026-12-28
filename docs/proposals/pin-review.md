# Review and bump the pins

**Status: proposal.** Most versions here move by themselves. This lists the ones that do not, as found on
2026-12-28, and the order to bump them in. Nothing is implemented yet.

## What exists

`update-packages.yml` and `auto-merge.yml` move packages, patch series, the Debian snapshot, Go and Rust.
Dependabot moves the actions, `python/` and `go/tools`. Both work: that day only `openssh` 10.7p1 and the gcc and
openssl patch series were waiting, for the nightly run. They are not part of this.

What nobody moves:

| Pin | Held at | Newest | Where |
| --- | --- | --- | --- |
| OpenSSL | 3.5 LTS | 4.0.4 in sid | `UPSTREAM_IGNORE` in `packages/openssl/env.sh` |
| flannel | 0.28.10 | 0.29.0 | `k8s_demo.py`, `go/internal/cluster/addons/` |
| Calico | 3.32.4 | 3.33.1 | the same two |
| agnhost, the demo's test image | 2.53 | 2.68.0 | `AGNHOST` in `k8s_demo.py` |
| nginx, an example | 1.30.6 | 1.30.9 | `examples/nginx/Containerfile` |
| grind, in CI | 0.7.0, and its action 461 commits behind | 0.11.0 | `.github/workflows/ci.yml` |

Up to date: the launcher's Go, local-path-provisioner, metrics-server, Traefik and Headlamp.

## Proposed

**OpenSSL, first, because it has a date.** 3.5 is held until sid moves to a new SONAME, and sid did on
2026-12-28 ([4.0.4-2](https://tracker.debian.org/pkg/openssl)). The pinned snapshot, 20261218, still has 3.6.5. The
snapshot bump that brings 4.0 makes curl and openssh link `libssl.so.4` and `libcrypto.so.4`, which the image does not have, so
its pull request should fail in `check-rootfs-deps.py`. Until this is decided, that also stops every other
toolchain update from sid. See the open question.

**flannel 0.29.0.** Its [breaking change](https://github.com/flannel-io/flannel/releases/tag/v0.29.0) is the default
backend; the manifest names `vxlan`, so it does not apply. It also fixes nodes becoming unreachable when the
VXLAN device is recreated.

**Calico 3.33.1.** [Tested by upstream](https://docs.tigera.io/calico/latest/getting-started/kubernetes/requirements)
with Kubernetes 1.35 to 1.37, and we ship 1.38. Compare with what 3.32 lists before choosing.

For both, the version and SHA-256 in `k8s_demo.py`, the file and the version comment in `addons.go` change together;
`test_launcher.py` holds them equal, and the edits fail if their anchors moved.

**The rest** is a version, and a checksum for nginx, checked against upstream's.

**Then the holds that stay**: go through steps 1 and 2 of the `audit-pins` skill, which this inventory only
started. Not yet looked at: our patches in `expat`, `gzip` and `iptables`, and the allowlists in `test/known-*.txt`
and `test/cve-not-affected.txt`.

**So that it does not pile up again**: nginx, agnhost and grind have no notice. Give them one in
`check-updates.py`, as a warning, as the cluster's add-ons have.

## Tests

- flannel, Calico, agnhost: `test/k8s.py`, once as it is and once with `DATAPATH=calico-iptables`; and
  `kaetzli cluster up` on an existing cluster, since `up` applies the new manifest to it.
- OpenSSL: `check-rootfs-deps.py`, `check-symbol-versions.py`, `test/network.py` (TLS) and `test/ssh.py`.
- nginx: build the example. grind: CI's CVE workbook.

## Open questions

- **OpenSSL 4.0, or 3.5 with our own headers?** Recommended: stay on 3.5, supported
  [until 2030-04-08](https://openssl-library.org/policies/releasestrat/), and compile curl and openssh against it. 4.0 is
  supported until 2027-05-14 only, 4.1 until 2027-11-23. See [below](#openssl-35-against-its-own-headers).
- **Calico on 1.38**: if 3.33 has trouble there, stay on 3.32 and write down why.

## OpenSSL 3.5 against its own headers

Only curl and openssh link it. `build-package.sh` already puts the sysroot before Debian's paths, so it is enough that
their sysroot has our `openssl` beside glibc; no `build.sh` of a package changes. Tried on 2026-12-28, amd64, with
the pinned builder and with the same one on Debian's OpenSSL 4.0.4 alone:

| Sysroot | Builder's OpenSSL | curl and openssh need |
| --- | --- | --- |
| glibc | 4.0.4 | `libcrypto.so.4`, which the image does not have |
| glibc and ours | 3.6.5 | `libcrypto.so.3` |
| glibc and ours | 4.0.4 | `libcrypto.so.3`, with the same undefined symbols as CI's build |

What it takes:

- **`env.sh`**: a line in curl and openssh naming the packages their sysroot has besides glibc.
- **`build.sh`**: put them together, and mount their libraries over the builder's `/usr/lib64`, where our loader looks.
  openssh's configure runs a program linked with OpenSSL, and fails without that.
- **CI**: `openssl` is built before these two rather than beside them, and its scripts and patches are in their cache
  key. `test/reproducible.sh` and `kaetzli.rebuild` need the same sysroot.
- **`header_skew.py`, `deps.txt`, `openssl/env.sh`, `linking.md`, `CLAUDE.md`**: say that OpenSSL no longer follows sid.

Not tried: arm64, a boot, and the kernel's build tools, which use the builder's `libssl-dev` and would meet 4.0.

## Order

1. OpenSSL: the sysroot change, before the snapshot that has 4.0.
2. flannel, then Calico, one commit each.
3. agnhost, nginx and grind.
4. The rest of the audit, and the notices.
