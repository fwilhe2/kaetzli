# Perl-compatible regular expressions, here only because glib's GRegex is built on it and
# libglib-2.0 links it unconditionally. Only the 8-bit library is built.
VERSION="10.50"
PACKAGE="pcre2-${VERSION}"
TARBALL="$PACKAGE.tar.bz2"
URL="https://github.com/PCRE2Project/pcre2/releases/download/${PACKAGE}/${TARBALL}"
SIG_URL="${URL}.sig"
SHA256="7fab184d17d8f24f52deb4eb3782af7484541913cbc75295c5d292b1cf9e1a1d"
LICENSE="BSD-3-Clause WITH PCRE2-exception"
CPE="cpe:2.3:a:pcre:pcre2:${VERSION}:*:*:*:*:*:*:*"
UPSTREAM_GITHUB="PCRE2Project/pcre2"
UPSTREAM_SED='s/^pcre2-//'
