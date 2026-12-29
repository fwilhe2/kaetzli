package cluster

import (
	"bytes"
	_ "embed"
	"fmt"
	"slices"
)

// What a cluster gets besides kubeadm's own. The upstream files are their release's bytes,
// changed only by the edits below; flannel's, Calico's and local-path's are the ones
// python/src/kaetzli/k8s_demo.py pins, held equal by python/tests/test_launcher.py, so
// that what CI's cluster job runs is what this installs.
var (
	//go:embed addons/flannel.yaml
	flannel []byte // flannel-io/flannel v0.29.0, kube-flannel.yml
	//go:embed addons/calico.yaml
	calico []byte // projectcalico/calico v3.33.1, manifests/calico.yaml
	//go:embed addons/local-path.yaml
	localPath []byte // rancher/local-path-provisioner v0.0.39, deploy/local-path-storage.yaml
	//go:embed addons/metrics-server.yaml
	metricsServer []byte // kubernetes-sigs/metrics-server v0.9.2, components.yaml
	//go:embed addons/traefik.yaml
	traefik []byte // ours
	//go:embed addons/gateway-api.yaml
	gatewayAPI []byte // kubernetes-sigs/gateway-api v1.7.0, standard-install.yaml: Traefik's version

	// Dashboard is Headlamp, for the clusters that ask for it (kaetzli cluster dashboard).
	//go:embed addons/headlamp.yaml
	Dashboard []byte // ours
)

// DashboardNamespace has everything of Dashboard's but DashboardBinding.
const (
	DashboardNamespace = "kaetzli-dashboard"
	DashboardBinding   = "kaetzli-dashboard-admin"
)

// VolumeDir is where the volumes of the default StorageClass are, on each node.
const VolumeDir = "/var/lib/local-path-provisioner"

// Optional are the add-ons --disable takes.
var Optional = []string{"traefik", "metrics-server"}

// CNIs are the pod networks --cni takes. Only Calico enforces NetworkPolicies.
var CNIs = []string{"flannel", "calico", "none"}

// Network is the pod network alone, which goes first: what is scheduled before every node has
// one ends up together on the first that does. Empty for none.
func Network(cni string) ([]byte, error) {
	if cni == "none" {
		return nil, nil
	}
	return Manifests(cni, append([]string{"local-path"}, Optional...))
}

// Definitions are the kinds some of Manifests are of. The API server has to know them first:
// apply these, and wait for GatewayKinds. Empty without Traefik.
func Definitions(disabled []string) []byte {
	if slices.Contains(disabled, "traefik") {
		return nil
	}
	return gatewayAPI
}

// GatewayKinds are the definitions Manifests uses.
const GatewayKinds = "crd/gatewayclasses.gateway.networking.k8s.io crd/gateways.gateway.networking.k8s.io"

type edit struct{ from, to string }

// Manifests is everything to apply for a pod network, without the optional add-ons in disabled.
func Manifests(cni string, disabled []string) ([]byte, error) {
	parts := []struct {
		name  string
		yaml  []byte
		edits []edit
	}{
		// The kernel has no legacy iptables tables (packages/kernel/build.sh).
		{"flannel", flannel, []edit{{`"EnableNFTables": false`, `"EnableNFTables": true`}}},
		// The pool, which the manifest leaves commented out, and the dataplane named rather than
		// detected: k8s_demo.py's calico-iptables, with its kube-proxy mode (KubeadmInit).
		{"calico", calico, []edit{
			{"            # - name: CALICO_IPV4POOL_CIDR\n            #   value: \"192.168.0.0/16\"\n",
				"            - name: CALICO_IPV4POOL_CIDR\n              value: \"" + PodCIDR + "\"\n"},
			{"            - name: FELIX_HEALTHENABLED\n              value: \"true\"\n",
				"            - name: FELIX_HEALTHENABLED\n              value: \"true\"\n" +
					"            - name: FELIX_NFTABLESMODE\n              value: \"Disabled\"\n" +
					"            - name: FELIX_IPTABLESBACKEND\n              value: \"NFT\"\n"},
		}},
		// /opt is part of the read-only root; the helper image is pinned; the class is the default.
		{"local-path", localPath, []edit{
			{`"paths":["/opt/local-path-provisioner"]`, `"paths":["` + VolumeDir + `"]`},
			{"image: docker.io/library/busybox\n", "image: docker.io/library/busybox:1.37\n"},
			{"kind: StorageClass\nmetadata:\n  name: local-path\n",
				"kind: StorageClass\nmetadata:\n  name: local-path\n  annotations:\n" +
					"    storageclass.kubernetes.io/is-default-class: \"true\"\n"},
		}},
		// kubeadm's kubelets sign their own serving certificates. The connection is on the
		// cluster's segment, which only its own guests are on.
		{"metrics-server", metricsServer, []edit{
			{"        - --metric-resolution=15s\n", "        - --metric-resolution=15s\n        - --kubelet-insecure-tls\n"},
		}},
		{"traefik", traefik, nil},
	}
	var out [][]byte
	for _, p := range parts {
		if slices.Contains(disabled, p.name) || slices.Contains(CNIs, p.name) && p.name != cni {
			continue
		}
		y := p.yaml
		for _, e := range p.edits {
			// Not there exactly once: upstream's file changed, and the edit with it.
			if n := bytes.Count(y, []byte(e.from)); n != 1 {
				return nil, fmt.Errorf("%s's manifest has %q %d times, not once", p.name, e.from, n)
			}
			y = bytes.Replace(y, []byte(e.from), []byte(e.to), 1)
		}
		out = append(out, bytes.TrimSpace(y))
	}
	return append(bytes.Join(out, []byte("\n---\n")), '\n'), nil
}
