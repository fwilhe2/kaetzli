package cluster

import (
	"bytes"
	"encoding/base64"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestEveryNodeHasItsOwnNameAddressAndMAC(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range append(Members("home", MaxWorkers), RouterNode("home")) {
		for _, v := range []string{n.Name, n.Address, n.MAC} {
			if seen[v] {
				t.Errorf("%s twice", v)
			}
			seen[v] = true
		}
		if n.Role != Router && !strings.Contains(RouterNetwork("home"), "MACAddress="+n.MAC+"\nAddress="+n.Address+"\n") {
			t.Errorf("no lease for %s", n.Name)
		}
	}
	if got := Members("home", 0); len(got) != 1 || got[0].Role != Control {
		t.Errorf("without workers: %v", got)
	}
}

func TestPublish(t *testing.T) {
	for in, want := range map[string]string{
		"1883:31883": "1883:31883/tcp", "53:30053/udp": "53:30053/udp",
		"80": "", "0:30000": "", "70000:30000": "", "80:80": "", "80:30000/sctp": "", "1,x:30000": "",
	} {
		got, err := ParsePublish(in)
		if (err == nil) != (want != "") || err == nil && got.String() != want {
			t.Errorf("%s: %v, %v", in, got, err)
		}
	}
}

func TestHops(t *testing.T) {
	has := func(have ...string) func(string) bool {
		return func(e string) bool { return slices.Contains(have, e) }
	}
	for _, c := range []struct{ from, to, last, have, want, err string }{
		{from: "v1.38.0", to: "v1.38.0", last: "kubernetes"},
		{from: "v1.38.0", to: "v1.38.1", last: "kubernetes", want: "kubernetes"},
		{from: "v1.37.4", to: "v1.38.0", last: "kubernetes", want: "kubernetes"},
		{from: "v1.36.2", to: "v1.38.0", last: "kubernetes", have: "kubernetes-1.37", want: "kubernetes-1.37 kubernetes"},
		{from: "v1.36.2", to: "v1.37.4", last: "kubernetes-1.37", want: "kubernetes-1.37"},
		{from: "v1.35.2", to: "v1.38.0", last: "kubernetes", have: "kubernetes-1.37", err: "not 1.36"},
		{from: "v1.38.0", to: "v1.37.9", last: "kubernetes-1.37", err: "does not go back"},
		{from: "v1.38.10", to: "v1.38.9", last: "kubernetes", err: "does not go back"},
		{from: "1.38", to: "v1.38.0", err: "not a Kubernetes version"},
	} {
		hops, err := Hops(c.from, c.to, c.last, has(c.have))
		if strings.Join(hops, " ") != c.want || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s to %s: %v, %v", c.from, c.to, hops, err)
		}
	}
}

// The edits are to files upstream changes: each has to be found, in every combination.
func TestManifests(t *testing.T) {
	const (
		flannel, calico = "kube-flannel-ds", "calico-node"
		class           = "storageclass.kubernetes.io/is-default-class: \"true\""
	)
	for _, c := range []struct {
		cni     string
		disable []string
		want    []string
		not     []string
	}{
		{"flannel", nil, []string{flannel, `"EnableNFTables": true`, class, "/var/lib/local-path-provisioner", "--kubelet-insecure-tls", "traefik:v"}, []string{calico, "/opt/local-path"}},
		{"calico", []string{"traefik"}, []string{calico, "FELIX_IPTABLESBACKEND", "\"" + PodCIDR + "\""}, []string{flannel, "traefik"}},
		{"none", []string{"metrics-server", "traefik"}, []string{class}, []string{flannel, calico, "metrics-server", "traefik"}},
	} {
		m, err := Manifests(c.cni, c.disable)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range c.want {
			if !bytes.Contains(m, []byte(w)) {
				t.Errorf("%s without %v: no %q", c.cni, c.disable, w)
			}
		}
		for _, n := range c.not {
			if bytes.Contains(m, []byte(n)) {
				t.Errorf("%s without %v: has %q", c.cni, c.disable, n)
			}
		}
	}
	if n, err := Network("calico"); err != nil || !bytes.Contains(n, []byte(calico)) || bytes.Contains(n, []byte("traefik")) || bytes.Contains(n, []byte(class)) {
		t.Errorf("not the pod network alone (%v)", err)
	}
	if n, err := Network("none"); err != nil || len(n) != 0 {
		t.Errorf("a pod network for none: %v", err)
	}
	for _, o := range Optional {
		all, _ := Manifests("flannel", nil)
		without, _ := Manifests("flannel", []string{o})
		if len(all) == len(without) {
			t.Errorf("--disable %s changes nothing", o)
		}
	}
}

// The balancer goes by fw_cfg as qemu's string= (the launcher doubles its commas), and its
// unit on the command line, which ends at 2048 characters on amd64.
func TestTheRouterFitsWhereItGoes(t *testing.T) {
	if n := len("opt/io.systemd.credentials/" + BalancerCredential); n > 55 {
		t.Errorf("fw_cfg names have 55 characters: %d", n)
	}
	name := strings.Repeat("n", 40)
	a := RouterAppend(ControlNode(name), Members(name, MaxWorkers))
	if len(a) > 900 {
		t.Errorf("%d characters on the kernel's command line", len(a))
	}
	_, b64, _ := strings.Cut(a, "cluster-balancer.service:")
	b64, _, _ = strings.Cut(b64, " ")
	unit, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || !strings.Contains(string(unit), " 10.77.0.11 10.77.0.11 10.77.0.21 ") {
		t.Errorf("%s, %v", unit, err)
	}
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(Balancer)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
}

func TestKubeProxysModeIsTheOneThePodNetworkIsRunWith(t *testing.T) {
	for cni, want := range map[string]string{"flannel": "nftables", "calico": "iptables", "none": "iptables"} {
		if c := KubeadmInit("home", "v1.38.0", cni); !strings.HasSuffix(c, "mode: "+want+"\n") {
			t.Errorf("%s:\n%s", cni, c)
		}
	}
}
