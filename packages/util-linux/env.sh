VERSION="2.42.4"
PACKAGE="util-linux-${VERSION}"
TARBALL="$PACKAGE.tar.gz"
# kernel.org files tarballs by major.minor series, so 2.42.2 lives in v2.42/.
IFS=. read -r _major _minor _ <<< "$VERSION"
URL="https://www.kernel.org/pub/linux/utils/util-linux/v${_major}.${_minor}/${TARBALL}"
SIG_URL="${URL%.gz}.sign"  # of the uncompressed tar (tools/verify-signature.sh)
SHA256="af3241e7776964dcb6bb9a811ca7b0d93000b563e2ae2a8df8f80a7cd6e04d56"
LICENSE="GPL-2.0-or-later AND GPL-2.0-only AND GPL-3.0-or-later AND LGPL-2.1-or-later AND BSD-2-Clause AND BSD-3-Clause AND BSD-4-Clause-UC AND ISC AND MIT AND EUPL-1.2"
CPE="cpe:2.3:a:kernel:util-linux:${VERSION}:*:*:*:*:*:*:*"
UPSTREAM_INDEX="https://www.kernel.org/pub/linux/utils/util-linux/"
UPSTREAM_SUBDIR="v[0-9]+\.[0-9]+/"
