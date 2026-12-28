# The HTTP client, and the reason the TLS stack above it is here. `curl https://...` from
# inside the guest is half of what issue #77 asks for; the other half is `ip`.
#
# There is no second candidate worth listing. wget2 and httpie are the alternatives and
# neither is close: wget2 drags in its own TLS choice plus libpsl and gettext, httpie is
# python. curl is C, and it is in every distribution.
VERSION="8.24.0"
PACKAGE="curl-${VERSION}"
TARBALL="$PACKAGE.tar.xz"
URL="https://curl.se/download/${TARBALL}"
SIG_URL="${URL}.asc"
SHA256="fc2186817a3966cc99567da5d7284bcd5ed0538d654a634f666ebeeeebe4b174"
# curl's own license: MIT with the "not to be used in advertising" clause, i.e. the same
# shape as X11. SPDX gives it an identifier of its own because the text is not quite
# either of them.
# Compiled against our OpenSSL: Debian's is another major.
DEPENDS="openssl"
LICENSE="curl"
CPE="cpe:2.3:a:haxx:curl:${VERSION}:*:*:*:*:*:*:*"
