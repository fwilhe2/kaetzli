VERSION="2.78"
PACKAGE="libcap-${VERSION}"
TARBALL="$PACKAGE.tar.xz"
URL="https://www.kernel.org/pub/linux/libs/security/linux-privs/libcap2/${TARBALL}"
SIG_URL="${URL%.xz}.sign"  # of the uncompressed tar (tools/verify-signature.sh)
SHA256="0d621e562fd932ccf67b9660fb018e468a683d7b827541df27813228c996bb11"
LICENSE="BSD-3-Clause OR GPL-2.0-only"
CPE="cpe:2.3:a:libcap_project:libcap:${VERSION}:*:*:*:*:*:*:*"
