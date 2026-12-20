# Built for libgcc_s.so.1 and libstdc++.so.6 only; packages/gcc/build.sh says why, and
# why the compiler it builds is thrown away.
#
# The version is not ours to choose: its major is the builder image's gcc, which
# builder/Containerfile's snapshot date pins. Debian's gcc emits references to the GCC_*
# and GLIBCXX_* version nodes of its own release series, and it is our runtime that
# answers at exec time — so ours may not be older, and build.sh fails when the majors
# differ. Newer within the major is safe; a new major means a new libstdc++ ABI
# generation and comes with the snapshot that moves sid's gcc to it.
VERSION="16.2.0"
PACKAGE="gcc-${VERSION}"
TARBALL="$PACKAGE.tar.xz"
URL="https://ftp.fau.de/gnu/gcc/${PACKAGE}/${TARBALL}"
SIG_URL="${URL}.sig"
MIRRORS="https://ftp.gnu.org/gnu/gcc/${PACKAGE}/${TARBALL}"
SHA256="e6738e29597f733270731aa90600f37ffdc045079dfc27ec7e8192cc81085c3e"
# Only libgcc and libstdc++ ship, and both carry the runtime library exception.
LICENSE="GPL-3.0-or-later WITH GCC-exception-3.1"
CPE="cpe:2.3:a:gnu:gcc:${VERSION}:*:*:*:*:*:*:*"
# Releases live one directory per version, so the listing to scrape is the parent.
UPSTREAM_INDEX="https://ftp.fau.de/gnu/gcc/"
UPSTREAM_REGEX='gcc-([0-9]+(\.[0-9]+)*)/'
# Releases of the snapshot's gcc major only: the snapshot pull request that moves sid to
# a new gcc bumps this too (update-packages.yml), and no pull request offers it sooner.
UPSTREAM_SNAPSHOT_MAJOR=gcc
# The release branch, like glibc: what we ship of gcc is libgcc_s and libstdc++, and the
# fixes to them — CVE-2026-114690 and -114691 in libstdc++ among them — land on
# releases/gcc-16 long before a 16.x.y tarball does. Debian builds the branch too
# (gcc-16 16.2.0-4). patches/upstream/ is `git format-patch` of it since the tag
# (tools/sync-patches.sh).
UPSTREAM_PATCH_GIT="https://gcc.gnu.org/git/gcc.git"
UPSTREAM_PATCH_BRANCH="releases/gcc-${VERSION%%.*}"
UPSTREAM_PATCH_BASE="releases/${PACKAGE}"
