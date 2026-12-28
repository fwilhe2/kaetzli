// Package cluster is what `kaetzli cluster` decides without a guest: a Kubernetes cluster's
// nodes and addresses, its router's configuration, kubeadm's, the steps of an upgrade and
// the manifests it installs. The launcher does the booting (go/cmd/kaetzli/cluster*.go).
//
// The shape is tools/k8s-demo.py's: a router guest holds a private segment (one unix socket
// per node on its qemu), gives the nodes their addresses and is their way out, and only it
// has ports on the host. No node needs anything of the host's network, or root.
package cluster

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	// Not 10.0.0.0/24 or 192.168.x.0/24: nodes could not reach a home network that is one.
	subnet     = "10.77.0."
	RouterIP   = subnet + "1"
	PodCIDR    = "10.244.0.0/16" // flannel's manifest has it too
	ServiceNet = "10.96.0.0/12"

	APIPort       = 6443
	HTTPNodePort  = 30080 // addons/traefik.yaml's
	HTTPSNodePort = 30443

	// The router has a socket and an address ready for each, so adding a worker does not
	// restart it.
	MaxWorkers = 16
)

// The roles of a cluster's machines.
const (
	Router  = "router"
	Control = "control"
	Worker  = "worker"
)

// Node is one machine of a cluster. Its name and address are its identity in the cluster:
// kept in its config, not derived again.
type Node struct {
	Cluster string `json:"cluster"`
	Role    string `json:"role"`
	Name    string `json:"name"`
	Address string `json:"address"`
	MAC     string `json:"mac"`
}

func node(cluster, role, name string, host int) Node {
	return Node{cluster, role, cluster + "-" + name, subnet + strconv.Itoa(host),
		fmt.Sprintf("52:54:00:6b:77:%02x", host)}
}

func RouterNode(cluster string) Node  { return node(cluster, Router, "router", 1) }
func ControlNode(cluster string) Node { return node(cluster, Control, "control-1", 11) }

func WorkerNode(cluster string, n int) Node {
	return node(cluster, Worker, "worker-"+strconv.Itoa(n), 20+n)
}

// Members are the Kubernetes nodes: the control plane, then the workers.
func Members(cluster string, workers int) []Node {
	out := []Node{ControlNode(cluster)}
	for n := 1; n <= workers; n++ {
		out = append(out, WorkerNode(cluster, n))
	}
	return out
}

// Published is a port of the host's that leads to a NodePort of the cluster's.
type Published struct {
	Host  int    `json:"host"`
	Node  int    `json:"node"`
	Proto string `json:"proto"`
}

func (p Published) String() string { return fmt.Sprintf("%d:%d/%s", p.Host, p.Node, p.Proto) }

var publishRE = regexp.MustCompile(`^([0-9]{1,5}):([0-9]{1,5})(?:/(tcp|udp))?$`)

// ParsePublish reads HOSTPORT:NODEPORT[/tcp|udp].
func ParsePublish(s string) (Published, error) {
	m := publishRE.FindStringSubmatch(s)
	if m == nil {
		return Published{}, fmt.Errorf("%q is not HOSTPORT:NODEPORT[/tcp|udp]", s)
	}
	p := Published{Proto: m[3]}
	p.Host, _ = strconv.Atoi(m[1])
	p.Node, _ = strconv.Atoi(m[2])
	if p.Proto == "" {
		p.Proto = "tcp"
	}
	if p.Host < 1 || p.Host > 65535 {
		return p, fmt.Errorf("%d is not a port", p.Host)
	}
	if p.Node < 30000 || p.Node > 32767 {
		return p, fmt.Errorf("%d is not a NodePort (30000-32767)", p.Node)
	}
	return p, nil
}

// Forward is a qemu hostfwd= for the router. The router takes a connection on the same port
// number the node has it on.
func Forward(proto, address string, host, guest int) string {
	return fmt.Sprintf("hostfwd=%s:%s:%d-:%d", proto, address, host, guest)
}

// RouterNetwork is the segment's systemd.network(5) on the router: its address, a DHCP
// server that knows every node there can be, and the way out through the user-mode NIC,
// where qemu's resolver is too.
func RouterNetwork(cluster string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Match]\nMACAddress=%s\n\n[Network]\nAddress=%s/24\nDHCPServer=yes\nIPMasquerade=ipv4\n"+
		"LinkLocalAddressing=no\nIPv6AcceptRA=no\n\n[DHCPServer]\nPoolOffset=100\nEmitDNS=yes\nDNS=10.0.2.3\n",
		RouterNode(cluster).MAC, RouterIP)
	for _, n := range Members(cluster, MaxWorkers) {
		fmt.Fprintf(&b, "\n[DHCPServerStaticLease]\nMACAddress=%s\nAddress=%s\n", n.MAC, n.Address)
	}
	return b.String()
}

// NodesFile is where the router reads the nodes' addresses from, once one is added or
// removed; until then they are the ones it was started with.
const NodesFile = "/run/cluster-nodes"

// Balancer is the router's forwarding. The API goes to the nodes whose API server is ready,
// so that one can make more control-plane nodes with kubeadm; NodePorts go to those whose
// kube-proxy says it is well, which is what a cloud's load balancer asks too. With none
// that does, the first control plane and all nodes: refusing would be no better.
const Balancer = `set -u
control=$1; shift
nft -f - <<END
table ip cluster
delete table ip cluster
table ip cluster {
    chain in {
        type nat hook prerouting priority dstnat;
    }
    chain out {
        type nat hook postrouting priority srcnat;
        ct status dnat masquerade
    }
}
END
# The addresses as "N map { 0 : a, 1 : b }", for numgen.
spread() {
    local i=0 map= ip
    for ip; do
        map+="${map:+, }$i : $ip"
        i=$((i + 1))
    done
    echo "numgen inc mod $i map { $map }"
}
# The nodes that answer a URL, with @ for the address.
well() {
    local url=$1 ip; shift
    for ip; do
        { curl -ksf -m 2 -o /dev/null "${url/@/$ip}" && echo "$ip"; } &
    done | sort
}
was=
while :; do
    nodes="$*"
    [ ! -s ` + NodesFile + ` ] || read -r nodes < ` + NodesFile + `
    api=$(well https://@:6443/readyz $nodes)
    up=$(well http://@:10256/healthz $nodes)
    api=$(spread ${api:-$control}) up=$(spread ${up:-$nodes})
    if [ "$api $up" != "$was" ]; then
        nft -f - <<END && was="$api $up" && echo "API: $api; NodePorts: $up"
flush chain ip cluster in
add rule ip cluster in fib daddr type local tcp dport 6443 dnat to $api
add rule ip cluster in fib daddr type local meta l4proto { tcp, udp } th dport 30000-32767 dnat to $up
END
    fi
    sleep 2
done
`

// BalancerCredential is the systemd credential Balancer is passed in.
const BalancerCredential = "cluster-balancer"

// RouterAppend is what the router's kernel command line needs more: the unit that runs
// Balancer, whose name as a credential is too long for fw_cfg.
func RouterAppend(control Node, nodes []Node) string {
	args := control.Address
	for _, n := range nodes {
		args += " " + n.Address
	}
	unit := "[Service]\nImportCredential=" + BalancerCredential + "\nRestart=always\n" +
		"ExecStart=/usr/bin/bash %d/" + BalancerCredential + " " + args + "\n"
	return " systemd.set_credential_binary=systemd.extra-unit.cluster-balancer.service:" +
		base64.StdEncoding.EncodeToString([]byte(unit)) + " systemd.wants=cluster-balancer.service"
}

// KubeadmInit is the configuration for `kubeadm init` on the control plane.
func KubeadmInit(cluster, version, cni string) string {
	c := ControlNode(cluster)
	proxy := "iptables" // what Calico is run with here, and what any other CNI expects
	if cni == "flannel" {
		proxy = "nftables"
	}
	return fmt.Sprintf(`apiVersion: kubeadm.k8s.io/v1beta4
kind: InitConfiguration
localAPIEndpoint:
  advertiseAddress: %s
  bindPort: %d
nodeRegistration:
  name: %s
  criSocket: unix:///run/containerd/containerd.sock
  imagePullSerial: false
---
apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
kubernetesVersion: %s
clusterName: %s
controlPlaneEndpoint: %s:%d
networking:
  podSubnet: %s
  serviceSubnet: %s
apiServer:
  certSANs: [127.0.0.1, localhost]
---
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
shutdownGracePeriod: 30s
shutdownGracePeriodCriticalPods: 10s
serializeImagePulls: false
maxParallelImagePulls: 4
---
apiVersion: kubeproxy.config.k8s.io/v1alpha1
kind: KubeProxyConfiguration
mode: %s
`, c.Address, APIPort, c.Name, version, cluster, RouterIP, APIPort, PodCIDR, ServiceNet, proxy)
}

var versionRE = regexp.MustCompile(`^v1\.([0-9]+)\.[0-9]+$`)

// Minor is 38 for v1.38.2.
func Minor(version string) (int, error) {
	m := versionRE.FindStringSubmatch(version)
	if m == nil {
		return 0, fmt.Errorf("%q is not a Kubernetes version", version)
	}
	return strconv.Atoi(m[1])
}

// Hops are the extensions whose kubeadm upgrades the control plane from the version it has,
// in order. kubeadm goes up one minor at a time, and an image has the previous minor as an
// extension of its own (docs/guides/sysext.md). to is the version in the extension last.
func Hops(from, to, last string, has func(extension string) bool) ([]string, error) {
	a, err := Minor(from)
	if err != nil {
		return nil, err
	}
	b, err := Minor(to)
	if err != nil {
		return nil, err
	}
	switch {
	case from == to:
		return nil, nil
	case a > b || a == b && patch(from) > patch(to):
		return nil, fmt.Errorf("the cluster is at %s and that image has %s: Kubernetes does not go back", from, to)
	}
	var hops []string
	for m := a + 1; m < b; m++ {
		ext := fmt.Sprintf("kubernetes-1.%d", m)
		if !has(ext) {
			return nil, fmt.Errorf("the cluster is at %s and that image has %s, but not 1.%d, which has to come between: "+
				"update to an older snapshot first (--snapshot)", from, to, m)
		}
		hops = append(hops, ext)
	}
	return append(hops, last), nil
}

func patch(version string) int {
	n, _ := strconv.Atoi(version[strings.LastIndexByte(version, '.')+1:])
	return n
}
