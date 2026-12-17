VERSION="263"
PACKAGE="systemd-${VERSION}"
TARBALL="v${VERSION}.tar.gz"
URL="https://github.com/systemd/systemd/archive/refs/tags/${TARBALL}"
SHA256="0749f85aab882f95d0125077682276e4b3553af9e818ac10a8e16844f46c6851"
LICENSE="LGPL-2.1-or-later AND GPL-2.0-or-later"
CPE="cpe:2.3:a:systemd_project:systemd:${VERSION}:*:*:*:*:*:*:*"
# build-dep doesn't pull libcap-dev, which systemd's meson requires (sys/capability.h).
UPSTREAM_GITHUB="systemd/systemd"
