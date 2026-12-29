# Linking: build-time libraries and runtime compatibility

Packages compile in the Debian builder and run against the libraries shipped in the image.
They use the staged glibc sysroot; headers and other libraries usually come from the
builder's development packages. This keeps package builds independent, but means the build
must check that the runtime libraries provide the ABI each package uses.

A package with `DEPENDS=<pkg>` in its `env.sh` has this repository's build of that package in
its sysroot instead: curl and OpenSSH use it for OpenSSL, since Debian's is a newer major
version.

## What the binary records

An ELF executable records shared-library names and undefined symbols. Inspect them with:

```sh
readelf -d rootfs/usr/bin/curl | grep NEEDED
readelf -W --dyn-syms rootfs/usr/bin/curl | grep UND
```

`DT_NEEDED` names a library such as `libcurl.so.4`. At runtime, the dynamic loader resolves
that name using the executable's search paths, `LD_LIBRARY_PATH`, the loader cache, and
standard library directories. The SONAME normally includes an ABI major version; compatible
updates keep that name, while an ABI break should change it.

The executable also records symbol names it expects. Versioned symbols are checked when
the program starts. Unversioned symbols may be resolved lazily, so a missing symbol can
remain unnoticed until the relevant code path runs. Header-defined structures, constants,
and inline functions are compiled into the executable and cannot be checked by the loader.

## The compatibility rule

Building with Debian's headers and running against the image's libraries is safe only when
those libraries provide the ABI used by the binary. Newer headers may declare symbols
missing from an older runtime library. They may also change structures or constants in ways
that static symbol checks cannot detect.

glibc is built into the sysroot so packages compile against the same glibc shipped in the
image. For other libraries, the repository checks:

| Check | Detects |
| --- | --- |
| `test/check-rootfs-deps.py` | Required shared-library files missing from the image. |
| `test/check-symbol-versions.py` | Required symbol versions not provided by the runtime libraries. |
| `test/check-symbol-resolution.py` | Unresolved non-weak symbols in the dependency closure. |

These checks catch many ABI mismatches, but they cannot prove compatibility of data layouts,
constants, or behavior. Where possible, build against headers that match the shipped
libraries. Configure optional dependencies out rather than linking against libraries that
are absent from the image.

## Investigate a mismatch

Use `./tools/header-skew.py` to compare builder and runtime library versions. In a booted
guest, use `LD_DEBUG` to inspect how the dynamic loader resolves libraries and symbols:

```sh
LD_DEBUG=libs,bindings <program>
```

Use `ldd` on the host only when its loader and library paths match the target image.

Run the static checks against the merged tree:

```sh
./test/check-rootfs-deps.py rootfs
./test/check-symbol-versions.py rootfs
./test/check-symbol-resolution.py rootfs
```

For package sysroot and build details, see [How the build works](how-it-works.md). `DEPENDS=`
for libraries inside extensions remains a [proposal](../proposals/extension-dependencies.md).
