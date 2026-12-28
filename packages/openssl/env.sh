# The image's TLS. Nothing here could open an HTTPS connection before it.
#
# mbedTLS would be smaller — ~1.5 MB against OpenSSL's ~5 — but the choice is settled the
# other way, on the "modern *and*
# established" test in CLAUDE.md. mbedTLS is established in embedded firmware; OpenSSL is
# what a general-purpose Linux has, and this image is meant to be one: Debian, Fedora and
# Alpine all ship it as *the* TLS library, and the next thing here that wants TLS —
# openssh is the obvious candidate — will look for libcrypto and find it. Carrying both
# is the outcome nobody wants, so the one to carry is the one that scales. It is modern
# too: 3.5 does TLS 1.3 and ML-KEM key exchange, and its Configure being perl was never
# a disqualification: constraint 5 is about what ships, not what builds.
#
# This stays on the 3.5 LTS branch rather than tracking whatever is newest: 3.5 is supported
# to 2030-04-08, 4.0 to 2027-05-14 and 4.1 to 2027-11-23, and this is the library here whose
# bugs are remotely exploitable. Debian sid has moved to 4.0, so what links this is compiled
# against our headers and library, not Debian's (DEPENDS= in curl's and openssh's env.sh).
VERSION="3.5.10"
PACKAGE="openssl-${VERSION}"
TARBALL="$PACKAGE.tar.gz"
URL="https://github.com/openssl/openssl/releases/download/${PACKAGE}/${TARBALL}"
SIG_URL="${URL}.asc"
SHA256="809c73022dfbda5dc7c6c6908cb838d59cbbace61c02f4e6b5cbf0b3c456ca03"
LICENSE="Apache-2.0"
CPE="cpe:2.3:a:openssl:openssl:${VERSION}:*:*:*:*:*:*:*"
UPSTREAM_GITHUB="openssl/openssl"
# Tags are openssl-3.5.7; the ancient ones are OpenSSL_1_1_1w and never survive the
# numeric filter in tools/upstream.py.
UPSTREAM_SED='s/^openssl-//'
# Everything whose first two components are not 3.5 — later minors, later majors, and the
# older branches. The line to edit for the next LTS.
UPSTREAM_IGNORE='(3\.[0-46-9]|3\.[0-9]{2}|[0-24-9]|[0-9]{2})\..*'
# Security fixes land on the release branch weeks before the next 3.5.x tarball (the
# November 2026 advisories had their commits on openssl-3.5 with no 3.5.10 yet), so the
# branch since the tag is the series, as glibc's is (docs/guides/patches.md).
UPSTREAM_PATCH_GIT="https://github.com/openssl/openssl.git"
UPSTREAM_PATCH_BRANCH="openssl-3.5"
UPSTREAM_PATCH_BASE="openssl-${VERSION}"
# The tarball is `git archive` of the tag, so the series leaves out .github/ and the rest.
UPSTREAM_PATCH_ARCHIVE=1
# Its fixes say `Fixes: CVE-…`; other mentions are tests and CHANGES.md (tools/patch-cves.sh).
UPSTREAM_PATCH_CVE_TRAILER="Fixes"
