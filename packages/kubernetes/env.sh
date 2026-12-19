# The node agent and its tools: kubelet, kubeadm and kubectl. Go, with every module
# vendored in the repository, so the tag's archive builds with --network=none as it is.
# Not part of the image: EXTENSION puts it in the kubernetes system extension
# (docs/guides/sysext.md), which is where software goes that only a Kubernetes node wants.
# Held to a minor the pinned Gardener release supports (test/gardener.env's
# KUBERNETES_MINORS): its node-agent refuses any other kubelet. check-updates proposes
# nothing beyond them, and CI's sources job fails a pin outside (check-gardener.py lock).
VERSION="1.37.4"
PACKAGE="kubernetes-${VERSION}"
TARBALL="$PACKAGE.tar.gz"
URL="https://github.com/kubernetes/kubernetes/archive/refs/tags/v${VERSION}.tar.gz"
SHA256="d60674e847e545c45746bbb87cff08136254af81485319ba14093c94e73abeea"
LICENSE="Apache-2.0"
CPE="cpe:2.3:a:kubernetes:kubernetes:${VERSION}:*:*:*:*:*:*:*"
EXTENSION=kubernetes
UPSTREAM_GITHUB="kubernetes/kubernetes"
UPSTREAM_SED='s/^v//'
