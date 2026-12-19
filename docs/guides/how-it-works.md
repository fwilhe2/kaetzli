# How the build works

The build follows three stages: prepare pinned inputs, compile packages offline, and
assemble the images. CI compiles packages in parallel. A local full build compiles them
sequentially.

```text
packages/*/env.sh + builder/deps.txt
                 │
                 ▼
        tools/prep.sh ──► builder + sources images
                 │
                 ▼
          package builds ──► staging/<package>/
                 │
                 ▼
       tools/merge-staging.sh ──► rootfs/ + extensions/
                 │
                 ▼
        image/build-rootfs.sh ──► EROFS + OCI images
```

## Prepare inputs

`tools/prep.sh` makes the builder and sources images available. The tags are derived from
their inputs by `tools/image-tags.sh`. The builder uses a pinned Debian snapshot and the
reviewed dependencies listed in `builder/deps.txt`. The sources image contains the package
archives whose SHA-256 values are recorded in `packages/<name>/env.sh`.

Preparation may use the network. `tools/fetch-sources.sh` verifies each archive before
accepting it. `FRESH=1 ./tools/prep.sh` rebuilds the inputs instead of reusing cached
images.

## Build packages

Run `./build.sh <package>` to build an individual package. The script reads its `env.sh`,
prepares the required inputs, extracts the source if needed, and runs
`packages/<name>/build.sh` in the builder with networking disabled. The
`builder/build-package.sh` helper provides compiler and install functions and records
package metadata for the SBOM.

Each package installs into its own tree under `staging/`. Most packages install into
`staging/<name>/rootfs`; packages with `EXTENSION=<name>` install into
`staging/<name>/extensions/<name>`. The glibc staging tree is the sysroot. Other libraries
come from the builder's development packages and are checked against the runtime image.
See [Linking](linking.md) for the ABI model and its limits.

`tools/merge-staging.sh` builds `rootfs/` and `extensions/` from the package trees. It
reports an error if multiple packages install the same path. Avoid editing these merged
trees directly because the next merge replaces them.

## Assemble images

`tools/build-image.sh` builds packages, merges their staging trees, and invokes
`image/build-rootfs.sh` inside the pinned image-assembly container. Use
`./tools/build-image.sh --image-only` to skip package builds and reassemble the existing
merged trees. Before assembly, the script runs `test/check-rootfs-deps.py rootfs` and stops
if a library is unresolved, as the CI `rootfs` job does. The `--allow-unresolved` option
changes this error to a warning, which can be useful when exploring an incomplete tree. CI
does not use this option.

Assembly copies `rootfs/`, adds files from `image/files/`, trims build-only files, generates
configuration and SBOM data, then writes the requested image format:

- `erofs`: writes `output/rootfs.erofs` and `output/rootfs.cmdline`. The EROFS root and
  dm-verity tree share a file, and the command line contains the root hash.
- `oci`: writes `output/kaetzli-oci.tar`, an OCI archive of userspace without the kernel or
  systemd. `./test/oci-trim.py` reports which files are omitted from this image and checks
  that the remaining files do not depend on removed shared libraries.

Staged extensions are assembled under `output/extensions/` and `output/confexts/`. The
`--extra DIR` option adds files from a filesystem-shaped directory to either image format
after trimming; CI does not use this option. It only adds new files and rejects
security-sensitive paths, setuid files, and file capabilities. Added paths are printed,
listed in `output/extra-files-<flavour>.txt`, and recorded in the SBOM as
`SPDXRef-LocalExtra`.

## Checks and CI

For build changes, CI prepares inputs, builds glibc and the kernel, builds package artifacts
for each architecture, merges them, assembles both image formats, and runs static and boot
checks. A push that changes only `docs/**` or root `*.md` files skips the image build and
gets the `docs` job, which checks that relative links resolve. The `result` job reports one
required status for either case. The main branch publishes a multi-architecture OCI image,
tagged `latest` and with the source commit.

CI repeats image assembly from the same package artifacts and compares the resulting image,
SBOM, and extension bytes. This checks deterministic assembly; it is not an independent
rebuild of all package sources. The CVE scan is informational and does not gate the result.
Kubernetes cluster and node-conformance jobs also run, but are separate from the required
result. Node conformance takes most of an hour, so a push runs it only when it changes
`packages/`, `builder/`, `image/`, the test or `ci.yml`; scheduled and manual runs always do.
Scheduled fresh builds check that pinned inputs can still be fetched and rebuilt.

Checks cover package licenses, shared-library dependencies and symbols, kernel options,
image contents and size, reproducibility, real boots, networking, SSH, containers, and
extensions. Individual scripts live in `test/`; for example:

```sh
./test/podman.py output/rootfs.erofs rootfs/boot/bzImage
```

## Common build issues

- **Missing shared library at runtime:** disable the optional build feature that found the
  library in the builder. Do not add the library just to satisfy an accidental link.
- **Missing symbol or `GLIBC_2.*` version:** preserve the sysroot flags when overriding
  compiler flags. The symbol checks catch these cases.
- **Stale staged files:** package staging is replaced on rebuild, but a stale unpacked
  source tree may remain. `tools/clean.sh` removes rebuildable output; use
  `tools/bump-version.sh` for package version changes.
- **Container-owned files cannot be removed:** use `podman unshare rm -rf <path>` for files
  created by the build containers.

See [Build inputs](build-container.md), [Debugging](debugging.md), and the
[build reproduction proposal](../proposals/reproducing-a-build.md) for related details.
