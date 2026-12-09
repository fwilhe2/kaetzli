VERSION="1.16.6"
PACKAGE="dbus-${VERSION}"
TARBALL="$PACKAGE.tar.xz"
URL="https://dbus.freedesktop.org/releases/dbus/${TARBALL}"
SIG_URL="${URL}.asc"
SHA256="b22886548ec21a2a8347b47f32f0b97ec911c4cac86c421dc1e9ac52ed4d354a"
LICENSE="AFL-2.1 OR GPL-2.0-or-later"
CPE="cpe:2.3:a:freedesktop:dbus:${VERSION}:*:*:*:*:*:*:*"
# dbus numbers its development releases with an odd minor (1.15.x, 1.17.x) and files
# them in the same directory as the stable ones, so skip them.
UPSTREAM_IGNORE='[0-9]+\.[0-9]*[13579]\..*'
