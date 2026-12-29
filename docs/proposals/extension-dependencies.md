# Build dependencies between packages

**Status: partly implemented.** `DEPENDS=` in `env.sh` adds another base package's headers and
libraries to the sysroot; curl and OpenSSH use it for OpenSSL. Dependencies can only be one
level deep. Still open: dependencies between packages in an extension, and dependencies of
dependencies.

## Current model

Each package without `DEPENDS=` builds independently against the glibc sysroot and development libraries in
the pinned builder image. At runtime, packages use libraries from the base image or their
own extension. They cannot rely on another extension because users may attach extensions
independently.

Libraries with a single consumer can be vendored and built statically. That works for leaf
dependencies, but not for larger dependency stacks that need shared libraries built in
this repository.

## Proposed model

Extend `DEPENDS=`. Dependencies must be packages in the
base or in the same extension. Reject cycles and references to other extensions.

For each package build, assemble a read-only dependency sysroot from the declared packages'
staging trees. Put it after the glibc sysroot and before the builder's headers and libraries.
Set `PKG_CONFIG_PATH` to the staged `.pc` files and enable pkgconf path relocation so their
`/usr` prefixes resolve inside the sysroot. Do not set `LD_LIBRARY_PATH` globally; use it
only for build tools that must run newly built libraries.

The extension assembler would also need to remove headers, static libraries, and pkg-config
files from runtime images, as the base assembler already does.

## CI implications

Dependencies create a build graph. CI must build dependencies before dependents and include
their inputs in cache keys. Two approaches are possible:

- Build topological levels in separate matrix jobs. This preserves per-package parallelism
  but adds workflow complexity and lengthens the critical path.
- Build each extension's packages in order in one job. This is simpler, but a change to one
  package rebuilds the extension's full package set.

The base has the first, with two levels. For an extension, start with one job.

## When to implement

Implement this only when a real extension needs a non-leaf library built here. A useful
first case would move libpcap from tcpdump's vendored source into the debug extension, then
build tcpdump against it through the new sysroot. That would exercise dependency resolution,
pkg-config relocation, caching, and runtime trimming with one dependency edge.
