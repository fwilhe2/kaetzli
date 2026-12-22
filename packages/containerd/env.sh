# The container runtime kubelet talks to: containerd, with ctr and the runc v2 shim,
# pointed at the base's crun rather than runc (build.sh). The CRI that kubeadm and most
# managed Kubernetes default to. Go, its dependencies vendored in the repository. In the kubernetes system
# extension, not the image (docs/guides/sysext.md).
VERSION="2.4.4"
PACKAGE="containerd-${VERSION}"
TARBALL="$PACKAGE.tar.gz"
URL="https://github.com/containerd/containerd/archive/refs/tags/v${VERSION}.tar.gz"
SHA256="2b0627201f26aae996f7b38497be1b1468b15f686a1222be3fd9f6cf1e7fe4f0"
LICENSE="Apache-2.0"
CPE="cpe:2.3:a:linuxfoundation:containerd:${VERSION}:*:*:*:*:*:*:*"
EXTENSION="kubernetes kubernetes-1.37"
UPSTREAM_GITHUB="containerd/containerd"
UPSTREAM_SED='s/^v//'
