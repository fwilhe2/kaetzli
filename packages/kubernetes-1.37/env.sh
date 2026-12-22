# The minor version before packages/kubernetes, for a cluster whose control plane has not
# moved yet: a kubelet may not be newer than its API server, so a node image that only had
# the newest minor could not join it (docs/guides/sysext.md, Kubernetes versions). The same
# build.sh, in a system extension of its own, kubernetes-1.37, that carries everything a
# node needs: attach it instead of kubernetes. test/check-kubernetes-minors.py says when
# this package has to move on.
VERSION="1.37.4"
PACKAGE="kubernetes-${VERSION}"
TARBALL="$PACKAGE.tar.gz"
URL="https://github.com/kubernetes/kubernetes/archive/refs/tags/v${VERSION}.tar.gz"
SHA256="d60674e847e545c45746bbb87cff08136254af81485319ba14093c94e73abeea"
LICENSE="Apache-2.0"
CPE="cpe:2.3:a:kubernetes:kubernetes:${VERSION}:*:*:*:*:*:*:*"
EXTENSION=kubernetes-1.37
UPSTREAM_GITHUB="kubernetes/kubernetes"
UPSTREAM_SED='s/^v//'
# Patch releases of this minor only.
UPSTREAM_NUM='1\.37\.[0-9]+'
