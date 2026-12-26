# Build inputs

The build separates network access from package compilation. During preparation, the build
creates or downloads two OCI images from pinned inputs: the builder image and the sources
image. Package builds then run offline with `--network=none`.

## Builder image

`builder/Containerfile` installs the package list in `builder/deps.txt` from a pinned Debian
snapshot. The builder is built natively for each supported architecture. Its tag is derived
from the Containerfile, dependency list, build entrypoint, and base image reference; see
`tools/image-tags.sh`.

The builder uses upstream Go and Rust releases rather than Debian's packages.
`builder/toolchains/go.sh` and `builder/toolchains/rust.sh` record a version and SHA-256
for each component and architecture. Each toolchain also has an allowed signing key in a
nearby `<name>-key.asc` file. `tools/prep.sh` fetches the archives through
`tools/fetch-toolchains.sh`, which checks both their hashes and signatures, then passes them
to `podman build` in the `toolchain-tarballs` context. The builder installs the toolchains
under `/opt/go` and `/opt/rust`; their pins are included in the builder's tag.
`tools/check-toolchains.py` reports available releases, for the launcher's Go
(`toolchain` in `go/go.mod`, edited by hand) too. To update a toolchain, run
`tools/bump-toolchain.sh <name> <version>`. The nightly update workflow also opens pull
requests for toolchain updates.

The explicit dependency list keeps the builder reviewable and repeatable. When an upstream
package has an optional feature that needs a library absent from the target image, configure
that feature out instead of adding the library to the builder. Otherwise the package may
link against a library that will not be available at runtime.

## Sources image

The sources image is built `FROM scratch` and contains the pinned source archives for all
packages. Its tag is derived from the archive names and checksums. The image is
architecture-independent and is published for both amd64 and arm64.

`tools/fetch-sources.sh` checks downloaded archives against the SHA-256 values in each
package's `env.sh`. If an archive is no longer available from a Debian pool, the script
tries `snapshot.debian.org`. `tools/prep.sh` reuses content-addressed images when available
and builds them from their pinned inputs on a cache miss. It extracts source archives into
`downloads/` for local builds.

Usually only one package has changed when the sources image needs rebuilding. Before
downloading archives, `prep.sh` reuses matching archives from the previously published
image (`sources:latest`). It matches them to the package pins by SHA-256 rather than by
filename, then verifies them again. It downloads only the remaining archives from upstream.
Set `FRESH=1` to skip this reuse and check that upstream still serves every pinned archive.

## Use

`./build.sh <package>` prepares any missing inputs, then builds the package offline. To
prepare the inputs before disconnecting from the network, run:

```sh
./tools/prep.sh
```

CI prepares and publishes the inputs before building packages and assembling the images.
Image assembly uses a third content-addressed image defined in `image/Containerfile`,
which is also pinned to the Debian snapshot. Run `./tools/prep.sh assembler` to pull or
build it; `tools/build-image.sh` does this automatically. Set `FRESH=1` during preparation
to rebuild inputs instead of using cached tags. Use `./tools/prep.sh --push` to publish
newly built input images.

For the full build flow, see [How the build works](how-it-works.md). For the recipe archive
proposal, see [Build reproduction](../proposals/reproducing-a-build.md).
