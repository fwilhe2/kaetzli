# crictl, the CRI's own command line: what `podman ps` is to podman, for the containers
# kubelet runs through containerd. Static Go, vendored in the repository. In the kubernetes
# system extension, not the image (EXTENSION, see build.sh). Versioned with Kubernetes.
VERSION="1.38.0"
PACKAGE="cri-tools-${VERSION}"
TARBALL="$PACKAGE.tar.gz"
URL="https://github.com/kubernetes-sigs/cri-tools/archive/refs/tags/v${VERSION}.tar.gz"
SHA256="5ade7257a6fdb2f6b46fa2af3fc087059eb37f07dd62facebc7a8d62ac10e96a"
LICENSE="Apache-2.0"
EXTENSION="kubernetes kubernetes-1.37"
UPSTREAM_GITHUB="kubernetes-sigs/cri-tools"
UPSTREAM_SED='s/^v//'
