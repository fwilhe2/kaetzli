package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/cluster"
)

// clusterOptions are cluster up's, each nil or empty when not given.
type clusterOptions struct {
	workers                *int
	controlMem, workerMem  string
	cpus, size             string
	image, snapshot        string
	http, https            int
	listen, apiListen      string
	publish                []cluster.Published
	setPublish, setDisable bool
	disable                []string
	autostart              *bool
	cni, kubernetes        string
	exts                   []string
	bare                   bool
}

func parseClusterOptions(args []string) clusterOptions {
	var o clusterOptions
	yes, no := true, false
	for i := 0; i < len(args); i++ {
		next := func() string {
			if i+1 >= len(args) {
				die("%s needs a value", args[i])
			}
			i++
			return args[i]
		}
		number := func(low, high int) int {
			option := args[i]
			v := next()
			n, err := strconv.Atoi(v)
			if err != nil || n < low || n > high {
				die("%s is a number from %d to %d: '%s'", option, low, high, v)
			}
			return n
		}
		address := func() string {
			option := args[i]
			v := next()
			if ip := net.ParseIP(v); ip == nil || ip.To4() == nil {
				die("%s is an IPv4 address of this host, or 0.0.0.0: '%s'", option, v)
			}
			return v
		}
		switch args[i] {
		case "--workers":
			n := number(0, cluster.MaxWorkers)
			o.workers = &n
		case "--control-mem":
			o.controlMem = strconv.Itoa(number(2048, 1<<20))
		case "--worker-mem":
			o.workerMem = strconv.Itoa(number(1024, 1<<20))
		case "--cpus":
			o.cpus = strconv.Itoa(number(2, 256)) // kubeadm's minimum
		case "--size":
			o.size = next()
			if n, err := parseSize(o.size); err != nil || n < 10<<30 {
				die("--size is at least 10G: '%s'", o.size)
			}
		case "--image":
			o.image = next()
		case "--snapshot":
			o.snapshot = next()
		case "--http":
			o.http = number(1, 65535)
		case "--https":
			o.https = number(1, 65535)
		case "--listen":
			o.listen = address()
		case "--api-listen":
			o.apiListen = address()
		case "--publish":
			p, err := cluster.ParsePublish(next())
			if err != nil {
				die("--publish: %v", err)
			}
			o.setPublish, o.publish = true, append(o.publish, p)
		case "--no-publish":
			o.setPublish, o.publish = true, nil
		case "--disable":
			o.setDisable, o.disable = true, nil
			for _, d := range strings.Split(next(), ",") {
				if d == "none" {
					continue
				}
				if !contains(cluster.Optional, d) {
					die("--disable %s: %s, or none", d, strings.Join(cluster.Optional, ", "))
				}
				o.disable = append(o.disable, d)
			}
			slices.Sort(o.disable)
		case "--cni":
			if o.cni = next(); !contains(cluster.CNIs, o.cni) {
				die("--cni %s: %s", o.cni, strings.Join(cluster.CNIs, ", "))
			}
		case "--kubernetes":
			o.kubernetes = kubernetesExtension(next())
		case "--ext":
			o.exts = strings.Split(next(), ",")
			for _, e := range o.exts {
				if !extRE.MatchString(e) || strings.HasPrefix(e, "kubernetes") {
					die("--ext %s: another extension than Kubernetes' (--kubernetes)", e)
				}
			}
		case "--bare":
			o.bare = true
		case "--autostart":
			o.autostart = &yes
		case "--no-autostart":
			o.autostart = &no
		default:
			die("unknown option '%s' (kaetzli cluster help)", args[i])
		}
	}
	if o.image != "" && o.snapshot != "" {
		die("--image and --snapshot are two different things to boot; give one")
	}
	return o
}

var minorRE = regexp.MustCompile(`^1\.[0-9]+$`)

// kubernetesExtension is --kubernetes' value as an extension's name.
func kubernetesExtension(v string) string {
	if v == "latest" {
		return "kubernetes"
	}
	if !minorRE.MatchString(v) {
		die("--kubernetes is a minor version, as 1.37, or latest: '%s'", v)
	}
	return "kubernetes-" + v
}

// haveExtensions refuses an image without what the cluster needs.
func (s spec) haveExtensions() {
	for _, e := range append([]string{s.Kubernetes}, s.Exts...) {
		if !isFile(filepath.Join(s.imageDir(), "extensions", e+".raw")) {
			die("%s has no %s extension, only %s (kubernetes is the latest minor)", s.image(), e, strings.Join(extensions(s.imageDir()), ", "))
		}
	}
}

func extensions(dir string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "extensions", "*.raw"))
	for i, f := range files {
		files[i] = strings.TrimSuffix(filepath.Base(f), ".raw")
	}
	return files
}

func setString(to *string, v string) {
	if v != "" {
		*to = v
	}
}

// apply is the spec with the options given.
func (o clusterOptions) apply(s *spec) {
	if o.workers != nil {
		s.Workers = *o.workers
	}
	setString(&s.ControlMem, o.controlMem)
	setString(&s.WorkerMem, o.workerMem)
	setString(&s.CPUs, o.cpus)
	setString(&s.Listen, o.listen)
	setString(&s.APIListen, o.apiListen)
	if o.http != 0 {
		s.HTTP = o.http
	}
	if o.https != 0 {
		s.HTTPS = o.https
	}
	if o.setPublish {
		s.Publish = o.publish
	}
	if o.setDisable {
		s.Disable = o.disable
	}
	if o.autostart != nil {
		s.Autostart = *o.autostart
	}
}

// bindable says why a port of this host's cannot be listened on, if it cannot.
func bindable(proto, address string, port int) error {
	at := net.JoinHostPort(address, strconv.Itoa(port))
	if proto == "udp" {
		c, err := net.ListenPacket("udp4", at)
		if err == nil {
			c.Close()
		}
		return err
	}
	l, err := net.Listen("tcp4", at)
	if err == nil {
		l.Close()
	}
	return err
}

const lowPorts = "this user may not listen on ports below 1024. To allow it, once and for good:\n" +
	"   echo net.ipv4.ip_unprivileged_port_start=80 | sudo tee /etc/sysctl.d/50-unprivileged-ports.conf && sudo sysctl --system"

// webPorts are where a new cluster's ingress is: the ports given, or the usual ones (80 and 443,
// or a backup's), or others if those cannot be had.
func webPorts(address string, http, https, usualHTTP, usualHTTPS int) (int, int) {
	var why []string
	low := false
	pick := func(given, usual, fallback int) int {
		if given != 0 {
			return given // checked with the rest
		}
		err := bindable("tcp", address, usual)
		if err == nil {
			return usual
		}
		if errors.Is(err, syscall.EACCES) {
			low = true
		} else {
			why = append(why, fmt.Sprintf("port %d is taken", usual))
		}
		for bindable("tcp", address, fallback) != nil {
			fallback++
		}
		return fallback
	}
	h, t := pick(http, usualHTTP, 8080), pick(https, usualHTTPS, 8443)
	if low {
		why = append(why, lowPorts)
	}
	if len(why) > 0 {
		say("the ingress is on ports %d and %d: %s\n   and then: kaetzli cluster up --http %d --https %d", h, t, strings.Join(why, "; "), usualHTTP, usualHTTPS)
	}
	return h, t
}

// checkPorts refuses a set of forwards the router's qemu could not start with. old are the
// ones it has now, while it runs.
func (s spec) checkPorts(old *spec) {
	type port struct {
		proto, address string
		n              int
	}
	of := func(s spec) []port {
		out := []port{{"tcp", s.APIListen, s.API}}
		if s.ingress() {
			out = append(out, port{"tcp", s.Listen, s.HTTP}, port{"tcp", s.Listen, s.HTTPS})
		}
		for _, p := range s.Publish {
			out = append(out, port{p.Proto, s.Listen, p.Host})
		}
		return out
	}
	var have []port
	if old != nil {
		have = of(*old)
	}
	seen := map[string]bool{}
	for _, p := range of(s) {
		id := fmt.Sprintf("%d/%s", p.n, p.proto)
		if seen[id] {
			die("port %s is asked for twice", id)
		}
		seen[id] = true
		if slices.ContainsFunc(have, func(h port) bool { return h.proto == p.proto && h.n == p.n }) {
			continue // ours
		}
		if err := bindable(p.proto, p.address, p.n); errors.Is(err, syscall.EACCES) {
			die("port %s: %s", id, lowPorts)
		} else if err != nil {
			die("port %s: %v", id, err)
		}
	}
}

func clusterUp(name string, o clusterOptions, from *archive) {
	s, existing := readSpec(name)
	if existing && (o.image != "" || o.snapshot != "" || o.size != "") {
		die("cluster '%s' has its image and disks already: kaetzli cluster update, kaetzli resize", name)
	}
	if existing && (o.cni != "" || o.kubernetes != "" || o.bare || len(o.exts) > 0) {
		die("--cni, --kubernetes, --ext and --bare are for a new cluster (kaetzli cluster update --kubernetes)")
	}
	if err := os.MkdirAll(clusterDir(name), 0o700); err != nil {
		die("%v", err)
	}
	lockCluster(name)
	old := s
	router := cluster.RouterNode(name)
	if existing {
		o.apply(&s)
		var before *spec
		if isRunning(router.Name) {
			before = &old
		}
		s.checkPorts(before)
	} else {
		s = newSpec(name, o, from)
	}
	if s.Autostart {
		if err := canAutostart(); err != nil {
			if o.autostart != nil {
				die("--autostart: %v", err)
			}
			say("not started with the host: %v", err)
			s.Autostart = false
		}
	}
	if s.Workers < old.Workers {
		// Before anything is remembered: it may be refused.
		s2 := old
		s2.Workers = s.Workers
		removeWorkers(name, old, s2)
	}
	s.save(name)
	if old.Autostart || s.Autostart {
		setAutostart(name, s.Autostart)
	}

	members := cluster.Members(name, s.Workers)
	for _, n := range append([]cluster.Node{router}, members...) {
		if !exists(n.Name) {
			createMember(n, s)
		} else {
			configureMember(n, s)
		}
	}
	if !existing {
		warnMemory(s)
	}

	if isRunning(router.Name) && !slices.Equal(old.forwards(), s.forwards()) {
		say("restarting the router with its new ports")
		must(self("stop", router.Name))
	}
	if !isRunning(router.Name) {
		say("starting the router")
		must(self("start", router.Name))
	}
	tellRouter(name, members)
	var down []cluster.Node
	for _, n := range members {
		if !isRunning(n.Name) {
			down = append(down, n)
		}
	}
	if len(down) > 0 {
		var names []string
		for _, n := range down {
			names = append(names, n.Name)
		}
		say("starting %s", strings.Join(names, ", "))
		must(each(down, func(n cluster.Node) error { return self("start", n.Name) }))
	}
	if !s.Bare {
		form(name, s, members, from)
		fetchKubeconfig(name, s)
		s.applyAddons(name, members)
		s.applyDashboard(name)
	}
	if !s.Bare && s.CNI != "none" { // without a pod network no node is Ready
		for _, n := range members {
			waitReady(name, n)
		}
		if s.Addons != old.Addons {
			waitAddons(name, s)
		} else if len(down) == len(members) && s.ingress() {
			waitIngress(s)
		}
	}

	unlock()
	if s.Autostart {
		// Does nothing by now, but a unit that is not active is not stopped with the host.
		if err := activate(name); err != nil {
			say("the unit that shuts it down with the host did not start: %v", err)
		}
	}
	say("cluster '%s' is up: %d workers", name, s.Workers)
	if s.Bare {
		bareHelp(name)
		return
	}
	s.addresses(name)
	if s.CNI == "none" {
		fmt.Printf("\nIts nodes are Ready once you install a pod network; pods are given %s.\n", cluster.PodCIDR)
	}
	fmt.Printf("\n   kaetzli cluster kubectl%s get pods -A\n   kaetzli cluster status%s\n", clusterHint(name), clusterHint(name))
}

// bareHelp is where to begin with a cluster that is not one yet.
func bareHelp(name string) {
	fmt.Printf("The machines are yours to make a cluster of. For example:\n\n"+
		"   kaetzli ssh --root %s\n"+
		"   kubeadm init --control-plane-endpoint %s:%d --upload-certs --pod-network-cidr %s\n\n"+
		"%s:%d is the router's, and leads to every node with an API server that is ready.\n",
		cluster.ControlNode(name).Name, cluster.RouterIP, cluster.APIPort, cluster.PodCIDR, cluster.RouterIP, cluster.APIPort)
}

func clusterHint(name string) string {
	if name == defaultCluster {
		return ""
	}
	return " " + name
}

func must(err error) {
	if err != nil {
		die("%v", err)
	}
}

// newSpec is a new cluster's, from the defaults or the backup it is restored from.
func newSpec(name string, o clusterOptions, from *archive) spec {
	for _, n := range append(cluster.Members(name, cluster.MaxWorkers), cluster.RouterNode(name)) {
		if exists(n.Name) {
			_ = os.RemoveAll(clusterDir(name))
			die("there is a machine '%s' already; another name for the cluster, please", n.Name)
		}
	}
	s := spec{Workers: 2, ControlMem: "3072", WorkerMem: "4096", CPUs: "2", Size: "64G", HTTP: 80, HTTPS: 443,
		CNI: "flannel", Kubernetes: "kubernetes", Listen: "0.0.0.0", APIListen: "127.0.0.1", Autostart: true}
	if from != nil {
		s = from.info.Spec
		s.Addons, s.Image, s.Snapshot = "", "", from.info.Spec.Snapshot
		if o.workers != nil && *o.workers < s.Workers {
			_ = os.RemoveAll(clusterDir(name))
			die("the backup has volumes of %d workers; restore them all, and then remove some", s.Workers)
		}
	}
	o.apply(&s)
	setString(&s.Size, o.size)
	setString(&s.CNI, o.cni)
	setString(&s.Kubernetes, o.kubernetes)
	if from != nil && (o.cni != "" || o.kubernetes != "" || o.bare) {
		_ = os.RemoveAll(clusterDir(name))
		die("a restored cluster has the backup's pod network and Kubernetes version")
	}
	if o.exts != nil {
		s.Exts = o.exts
	}
	if s.Bare = o.bare; s.Bare {
		s.CNI = "none"
	}
	if o.image != "" {
		// The same checks as start's, now rather than in each machine's.
		s.Image, s.Snapshot = parseOptions([]string{"--image", o.image}).image, ""
	} else if o.snapshot != "" && o.snapshot != "latest" {
		s.Snapshot = parseOptions([]string{"--snapshot", o.snapshot}).snap
		haveSnapshot(s.Snapshot)
	} else if s.Snapshot != "" && o.snapshot == "" {
		haveSnapshot(s.Snapshot) // the backup's
	} else {
		s.Snapshot = newestSnapshot()
	}
	s.haveExtensions()
	s.HTTP, s.HTTPS = webPorts(s.Listen, o.http, o.https, s.HTTP, s.HTTPS)
	for s.API = cluster.APIPort; bindable("tcp", s.APIListen, s.API) != nil; {
		s.API++
	}
	s.checkPorts(nil)
	return s
}

func (s spec) imageDir() string {
	if s.Image != "" {
		return s.Image
	}
	return snapDir(s.Snapshot, arch())
}

// warnMemory compares what the guests may take with what the host has.
func warnMemory(s spec) {
	control, _ := strconv.Atoi(s.ControlMem)
	worker, _ := strconv.Atoi(s.WorkerMem)
	want := routerMem + control + s.Workers*worker
	if have := hostMemory(); have > 0 && want > have*9/10 {
		say("warning: the machines may take %d MB and this host has %d (--workers, --worker-mem)", want, have)
	}
}

const routerMem = 384

func createMember(n cluster.Node, s spec) {
	size := s.Size
	if n.Role == cluster.Router {
		size = "1G" // logs
	}
	create(n.Name, options{size: size})
	configureMember(n, s)
}

// configureMember writes a machine's settings, for its next start.
func configureMember(n cluster.Node, s spec) {
	file := filepath.Join(machineDir(n.Name), "config.json")
	var c config
	must(readJSON(file, &c))
	if c.Cluster != nil && c.Cluster.Cluster != n.Cluster {
		die("'%s' is a machine of cluster '%s'", n.Name, c.Cluster.Cluster)
	}
	if c.Cluster == nil {
		c.Cluster, c.Image, c.Pin = &n, s.Image, s.Snapshot
	}
	c.CPUs = s.CPUs
	switch n.Role {
	case cluster.Router:
		c.Mem, c.CPUs = strconv.Itoa(routerMem), "1"
	case cluster.Control:
		c.Mem, c.Exts = s.ControlMem, append([]string{s.Kubernetes}, s.Exts...)
	case cluster.Worker:
		c.Mem, c.Exts = s.WorkerMem, append([]string{s.Kubernetes}, s.Exts...)
	}
	must(writeJSON(file, c))
}

// tellRouter names the nodes NodePorts may go to.
func tellRouter(name string, members []cluster.Node) {
	var ips []string
	for _, n := range members {
		ips = append(ips, n.Address)
	}
	must(guest(cluster.RouterNode(name).Name, "echo "+strings.Join(ips, " ")+" > "+cluster.NodesFile+".new && mv "+
		cluster.NodesFile+".new "+cluster.NodesFile, nil, nil))
}

// formed marks a node kubeadm finished on, so that an `up` cut short starts that node over.
const formed = "/var/lib/kaetzli-formed"

// The checks a start of a node has to pass once it is one, which an update goes back on.
const (
	workerHealth  = "curl -fsS -m 5 http://127.0.0.1:10248/healthz"
	controlHealth = workerHealth + " && curl -fsSk -m 5 https://127.0.0.1:6443/readyz"
)

// form makes the machines a Kubernetes cluster, those that are not part of one yet.
func form(name string, s spec, members []cluster.Node, from *archive) {
	control := members[0]
	isFormed := func(n cluster.Node) bool {
		return mustAsk(n.Name, "test -e "+formed+" && echo yes || echo no") == "yes"
	}
	reset := "[ -z \"$(ls -A /etc/kubernetes 2>/dev/null)\" ] || kubeadm reset -f --cri-socket unix:///run/containerd/containerd.sock </dev/null >&2\n"

	if !isFormed(control) {
		if s.Addons != "" {
			// It was one, by our own record: never start over on top of someone's data.
			die("%s has lost its state; restore a backup (kaetzli cluster rm, kaetzli cluster restore)", control.Name)
		}
		waitFor(2*time.Minute, "containerd on "+control.Name, func() error {
			_, err := ask(control.Name, "crictl info >/dev/null")
			return err
		})
		version := mustAsk(control.Name, "kubeadm version -o short")
		say("Kubernetes %s: the control plane", version)
		must(guest(control.Name, reset+"cat > /run/kubeadm.yaml", strings.NewReader(cluster.KubeadmInit(name, version, s.CNI)), nil))
		ignore := ""
		if from != nil {
			from.restoreControl(name, version)
			ignore = " --ignore-preflight-errors=DirAvailable--var-lib-etcd"
		}
		must(guest(control.Name, "kubeadm init --config /run/kubeadm.yaml"+ignore+" </dev/null >&2", nil, nil))
		if from != nil {
			// The nodes join again, as new ones of the same names.
			for _, n := range from.info.Nodes {
				if n != control.Name {
					mustKube(name, "delete node --ignore-not-found "+quote(n))
				}
			}
		}
		must(guest(control.Name, "touch "+formed, nil, nil))
		setHealth(control, controlHealth)
	} else {
		waitFor(5*time.Minute, "the Kubernetes API", func() error {
			_, err := kube(name, "get --raw=/readyz")
			return err
		})
	}
	if s.Workers == 0 {
		mustKube(name, "taint node "+control.Name+" node-role.kubernetes.io/control-plane:NoSchedule- >/dev/null 2>&1 || true")
	}

	var joining []cluster.Node
	for _, n := range members[1:] {
		if !isFormed(n) {
			joining = append(joining, n)
		}
	}
	if len(joining) > 0 {
		var names []string
		for _, n := range joining {
			names = append(names, n.Name)
		}
		say("joining %s", strings.Join(names, ", "))
		join := mustAsk(control.Name, "kubeadm token create --ttl 1h --print-join-command 2>/dev/null </dev/null")
		if !strings.HasPrefix(join, "kubeadm join ") || strings.ContainsAny(join, "\n;|&$`") {
			die("kubeadm printed no command to join with: %q", join)
		}
		must(each(joining, func(n cluster.Node) error {
			if err := guest(n.Name, reset, nil, nil); err != nil {
				return err
			}
			if from != nil {
				if err := from.restoreVolumes(n.Name); err != nil {
					return err
				}
			}
			if err := guest(n.Name, "for _ in $(seq 60); do crictl info >/dev/null 2>&1 && break; sleep 2; done\n"+
				join+" </dev/null >&2\ntouch "+formed, nil, nil); err != nil {
				return err
			}
			setHealth(n, workerHealth)
			return nil
		}))
	}
}

func setHealth(n cluster.Node, check string) {
	file := filepath.Join(machineDir(n.Name), "config.json")
	var c config
	must(readJSON(file, &c))
	c.Health = check
	must(writeJSON(file, c))
}

func waitReady(name string, n cluster.Node) {
	waitFor(5*time.Minute, n.Name+" to be Ready", func() error {
		_, err := kube(name, "wait --for=condition=Ready --timeout=20s node/"+n.Name)
		return err
	})
}

// applyAddons applies the manifests if they are not the ones applied last: another version
// of this launcher has others.
func (s *spec) applyAddons(name string, members []cluster.Node) {
	manifests, err := cluster.Manifests(s.CNI, s.Disable)
	must(err)
	definitions := cluster.Definitions(s.Disable)
	digest := fmt.Sprintf("%x", sha256.Sum256(slices.Concat(definitions, manifests)))[:16]
	if s.Addons == digest {
		return
	}
	say("network, storage and add-ons")
	for _, d := range s.Disable {
		// One that was on before.
		switch d {
		case "traefik":
			mustKube(name, "delete --ignore-not-found namespace/traefik ingressclass/traefik clusterrole/traefik clusterrolebinding/traefik")
			// The definitions stay: with them would go every route the user wrote, and another
			// controller's may be the same ones.
			if mustKube(name, "get --ignore-not-found -o name crd/gatewayclasses.gateway.networking.k8s.io") != "" {
				mustKube(name, "delete gatewayclass -l app.kubernetes.io/managed-by=kaetzli")
			}
		case "metrics-server":
			mustKube(name, "-n kube-system delete --ignore-not-found deployment/metrics-server service/metrics-server apiservice/v1beta1.metrics.k8s.io")
		}
	}
	network, err := cluster.Network(s.CNI)
	must(err)
	if len(network) > 0 {
		must(apply(name, network))
		for _, n := range members {
			waitReady(name, n)
		}
	}
	if len(definitions) > 0 {
		must(apply(name, definitions))
		mustKube(name, "wait --for=condition=Established --timeout=60s "+cluster.GatewayKinds)
	}
	must(apply(name, manifests))
	if len(definitions) > 0 && mustKube(name, "-n traefik get --ignore-not-found -o name secret/"+cluster.GatewaySecret) == "" {
		certificate, err := cluster.GatewayCertificate(time.Now())
		must(err)
		must(apply(name, certificate))
	}
	s.Addons = digest
	s.save(name)
}

// waitIngress waits until the ingress answers, whatever it says. After a restart the API has
// the pods as they were before it for a while, so asking that would find all well at once.
func waitIngress(s spec) {
	say("waiting for the ingress")
	host := s.Listen
	if host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	url := "http://" + net.JoinHostPort(host, strconv.Itoa(s.HTTP))
	client := http.Client{Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	until := time.Now().Add(startTimeout())
	for {
		r, err := client.Get(url)
		if err == nil {
			r.Body.Close()
			return
		}
		if time.Now().After(until) {
			// The cluster is there to be looked at.
			say("warning: the ingress does not answer: %v", err)
			return
		}
		time.Sleep(time.Second)
	}
}

func waitAddons(name string, s spec) {
	say("waiting for DNS, storage and the add-ons")
	wait := []string{"-n kube-system deployment/coredns", "-n local-path-storage deployment/local-path-provisioner"}
	if s.ingress() {
		wait = append(wait, "-n traefik deployment/traefik")
	}
	if !contains(s.Disable, "metrics-server") {
		wait = append(wait, "-n kube-system deployment/metrics-server")
	}
	for _, w := range wait {
		mustKube(name, "rollout status --timeout=600s "+w)
	}
}

// drain moves a node's pods away. Pods with a volume there wait for it to come back.
func drain(name string, n cluster.Node) error {
	_, err := kube(name, "drain "+n.Name+" --ignore-daemonsets --delete-emptydir-data --timeout=300s")
	return err
}

// volume is what of a PersistentVolume says which claim it is for, and which node it is on.
type volume struct {
	Spec struct {
		ClaimRef     struct{ Namespace, Name string }
		NodeAffinity struct {
			Required struct {
				NodeSelectorTerms []struct {
					MatchExpressions []struct{ Values []string }
				}
			}
		}
	}
}

func (v volume) on(node string) bool {
	for _, t := range v.Spec.NodeAffinity.Required.NodeSelectorTerms {
		for _, e := range t.MatchExpressions {
			if contains(e.Values, node) {
				return true
			}
		}
	}
	return false
}

// removeWorkers takes the last ones out of the cluster and deletes them, which it refuses
// while one has a volume.
func removeWorkers(name string, old, s spec) {
	if !old.Bare && !isRunning(cluster.ControlNode(name).Name) {
		die("removing workers takes a running cluster: kaetzli cluster up %s", name)
	}
	if s.Workers == 0 && !old.Bare {
		die("a cluster made with workers keeps at least one")
	}
	var list struct{ Items []volume }
	if !old.Bare {
		must(json.Unmarshal([]byte(mustKube(name, "get pv -o json")), &list))
	}
	going := cluster.Members(name, old.Workers)[1+s.Workers:]
	var kept []string
	for _, n := range going {
		for _, v := range list.Items {
			if v.on(n.Name) {
				kept = append(kept, fmt.Sprintf("%s/%s on %s", v.Spec.ClaimRef.Namespace, v.Spec.ClaimRef.Name, n.Name))
			}
		}
	}
	if len(kept) > 0 {
		die("these volumes would be deleted with their workers; delete their claims first:\n   %s", strings.Join(kept, "\n   "))
	}
	slices.Reverse(going)
	for _, n := range going {
		say("removing %s", n.Name)
		if _, err := kube(name, "get node "+n.Name); err == nil && !old.Bare {
			must(drain(name, n))
			mustKube(name, "delete node "+n.Name)
		}
		removeMachine(n)
		old.Workers--
		old.save(name)
	}
}
