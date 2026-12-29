package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/cluster"
	"github.com/fwilhe2/kaetzli/go/internal/qemu"
	"github.com/fwilhe2/kaetzli/go/internal/snapshot"
)

// kaetzli cluster: a Kubernetes cluster to keep (docs/guides/cluster.md). Its machines are
// machines like any other, made and started by this same launcher, with a cluster.Node in
// their config; what is the cluster's own is clusters/<name>/ beside machines/.

const defaultCluster = "home"

const clusterUsage = `kaetzli cluster: a Kubernetes cluster to keep, on this host

  kaetzli cluster up [NAME] [OPTIONS]   make it, or bring it (back) to what the options say:
                                        start it, add or remove workers, change ports
  kaetzli cluster status [NAME]         its machines, nodes and addresses
  kaetzli cluster list
  kaetzli cluster kubectl [NAME] ARGS...
  kaetzli cluster ssh [NAME] [NODE [COMMAND...]]
                                        a root shell on the control plane, or on NODE: worker-1,
                                        router, ... (also: shell)
  kaetzli cluster kubeconfig [NAME]     the path of its admin kubeconfig
  kaetzli cluster dashboard [NAME]      Headlamp in the browser, with a token to log in; it is
                                        installed the first time (--remove: uninstall it)
  kaetzli cluster stop [NAME]           shut it down, workers first
  kaetzli cluster update [NAME] [--snapshot S] [--kubernetes 1.38|latest] [--no-copy]
                                        the newest snapshot and its Kubernetes, node by node
  kaetzli cluster backup [NAME] [--to DIR] [--keep N]
                                        etcd, the cluster's keys and all volumes, in one file
  kaetzli cluster restore FILE [OPTIONS]
                                        a new cluster from it, on this host or another
  kaetzli cluster snapshot [NAME] [S]   remember every disk as it is now, to go back to: a stop
                                        and a start; on this host only, so not a backup
  kaetzli cluster revert NAME S         and go back
  kaetzli cluster rm [NAME] [--yes]     delete it and its data

NAME defaults to home. Options, remembered:

  --workers N                  default 2; 0 runs the apps on the control plane
  --worker-mem MB              default 4096   --control-mem MB   default 3072
  --cpus N                     of each machine, default 2
  --http PORT, --https PORT    where the ingress controller is on this host (default 80 and
                               443, or 8080 and 8443 if those cannot be had)
  --publish PORT:NODEPORT[/udp]
                               another port of this host's, to a NodePort; repeatable, and
                               together they replace the ones before (--no-publish: none)
  --listen ADDRESS             where those listen (default 0.0.0.0, the whole network)
  --api-listen ADDRESS         where the Kubernetes API does (default 127.0.0.1)
  --disable a,b                without traefik or metrics-server (none: with both)
  --autostart | --no-autostart start with the host, and shut down with it (Linux; default off)

For a new cluster: --size 64G (each node's disk, sparse), --snapshot NAME, --image DIR, and

  --cni flannel|calico|none    the pod network (default flannel). Only calico enforces
                               NetworkPolicies; with none, install one yourself
  --kubernetes 1.37            the previous minor, if the image has it (default latest)
  --ext debug                  more extensions on its nodes: tcpdump, strace, ...
  --bare                       only the machines, with kubelet, containerd and kubeadm: the
                               cluster is yours to make, to practise on
`

// spec is cluster.json: what the cluster was asked to be.
type spec struct {
	Workers    int                 `json:"workers"`
	ControlMem string              `json:"control_mem"`
	WorkerMem  string              `json:"worker_mem"`
	CPUs       string              `json:"cpus"`
	Size       string              `json:"size"`
	Image      string              `json:"image,omitempty"` // a directory, or "" for Snapshot
	Snapshot   string              `json:"snapshot,omitempty"`
	CNI        string              `json:"cni"`
	Kubernetes string              `json:"kubernetes"` // the extension it is from
	Exts       []string            `json:"exts,omitempty"`
	Bare       bool                `json:"bare,omitempty"` // kubeadm is the user's
	Listen     string              `json:"listen"`
	HTTP       int                 `json:"http"`
	HTTPS      int                 `json:"https"`
	APIListen  string              `json:"api_listen"`
	API        int                 `json:"api"`
	Publish    []cluster.Published `json:"publish,omitempty"`
	Disable    []string            `json:"disable,omitempty"`
	Dashboard  bool                `json:"dashboard,omitempty"`
	Autostart  bool                `json:"autostart"`
	Addons     string              `json:"addons,omitempty"` // a digest of the manifests applied
}

func clusterDir(name string) string { return filepath.Join(dataDir(), "clusters", name) }

func clusterFile(name string) string { return filepath.Join(clusterDir(name), "cluster.json") }

func readSpec(name string) (spec, bool) {
	var s spec
	err := readJSON(clusterFile(name), &s)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		die("%s: %v", clusterFile(name), err)
	}
	return s, err == nil
}

func (s spec) save(name string) {
	if err := writeJSON(clusterFile(name), s); err != nil {
		die("%v", err)
	}
}

func mustCluster(name string) spec {
	s, ok := readSpec(name)
	if !ok {
		die("no cluster '%s' (kaetzli cluster up %s makes it)", name, name)
	}
	return s
}

func lockCluster(name string) {
	if !lock(clusterDir(name)) {
		die("another kaetzli is working on cluster '%s'", name)
	}
}

// clusterRE leaves room for "-control-1" in a host name.
var clusterRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

func clusterArg(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if !clusterRE.MatchString(args[0]) {
			die("'%s' is not a cluster name (up to 40 lower-case letters, digits and -)", args[0])
		}
		return args[0], args[1:]
	}
	return defaultCluster, args
}

func noMore(args []string) {
	if len(args) > 0 {
		die("unknown argument '%s' (kaetzli cluster help)", args[0])
	}
}

func cmdCluster(args []string) {
	if len(args) == 0 {
		fmt.Print(clusterUsage)
		os.Exit(2)
	}
	command, args := args[0], args[1:]
	switch command {
	case "up":
		name, rest := clusterArg(args)
		clusterUp(name, parseClusterOptions(rest), nil)
	case "status":
		name, rest := clusterArg(args)
		noMore(rest)
		clusterStatus(name)
	case "list", "ls":
		noMore(args)
		clusterList()
	case "kubectl":
		clusterKubectl(args)
	case "ssh", "shell":
		clusterShell(args)
	case "kubeconfig":
		name, rest := clusterArg(args)
		noMore(rest)
		mustCluster(name)
		fmt.Println(kubeconfig(name))
	case "dashboard":
		clusterDashboard(args)
	case "stop":
		name, rest := clusterArg(args)
		noMore(rest)
		clusterStop(name)
	case "update":
		clusterUpdate(args)
	case "snapshot":
		clusterSnapshot(args)
	case "revert":
		clusterRevert(args)
	case "backup":
		clusterBackup(args)
	case "restore":
		clusterRestore(args)
	case "rm":
		clusterRm(args)
	case "help", "-h", "--help":
		fmt.Print(clusterUsage)
	default:
		die("unknown command 'cluster %s' (kaetzli cluster help)", command)
	}
}

// attach puts a cluster's machine on the segment: a node by the socket the router's qemu has
// for it, the router with all of those, a user-mode NIC with the cluster's ports, and what
// makes a router of it.
func attach(m *qemu.Machine, n cluster.Node) error {
	router := cluster.RouterNode(n.Cluster)
	socket := func(n cluster.Node) string {
		return strings.ReplaceAll(filepath.Join(runDir(machineDir(router.Name)), n.Name+".sock"), ",", ",,")
	}
	nic := "virtio-net-pci,netdev=lan,mac=" + n.MAC
	if n.Role != cluster.Router {
		// The router is restarted by updates and new ports: come back to it.
		again, err := reconnect(m.Binary())
		if err != nil {
			return err
		}
		m.NoNAT = true
		m.Net = []string{"-netdev", "stream,id=lan,server=off,addr.type=unix,addr.path=" + socket(n) + "," + again, "-device", nic}
		return nil
	}
	s, ok := readSpec(n.Cluster)
	if !ok {
		return fmt.Errorf("%s is gone, and with it what %s forwards", clusterFile(n.Cluster), n.Name)
	}
	m.Forwards = s.forwards()
	for i, peer := range cluster.Members(n.Cluster, cluster.MaxWorkers) {
		m.Net = append(m.Net,
			"-netdev", fmt.Sprintf("stream,id=node%d,server=on,addr.type=unix,addr.path=%s", i, socket(peer)),
			"-netdev", fmt.Sprintf("hubport,id=port%d,hubid=0,netdev=node%d", i, i))
	}
	m.Net = append(m.Net, "-netdev", "hubport,id=lan,hubid=0", "-device", nic)
	m.Credentials = []string{
		"network.network.10-cluster=" + cluster.RouterNetwork(n.Cluster),
		cluster.BalancerCredential + "=" + cluster.Balancer,
	}
	m.Append = cluster.RouterAppend(cluster.ControlNode(n.Cluster), cluster.Members(n.Cluster, s.Workers))
	return nil
}

var qemuRE = regexp.MustCompile(`version (\d+)\.(\d+)`)

// reconnect is the stream netdev's option for it, which qemu 9.2 renamed.
func reconnect(binary string) (string, error) {
	out, err := exec.Command(binary, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("%s: %v: %s", binary, err, installQEMU)
	}
	v := qemuRE.FindSubmatch(out)
	if v == nil {
		return "", fmt.Errorf("%s --version says no version", binary)
	}
	major, _ := strconv.Atoi(string(v[1]))
	minor, _ := strconv.Atoi(string(v[2]))
	switch {
	case major < 8:
		return "", fmt.Errorf("a cluster needs qemu 8.0 or newer; this is %d.%d", major, minor)
	case major < 9 || major == 9 && minor < 2:
		return "reconnect=1", nil
	}
	return "reconnect-ms=1000", nil
}

// forwards are the host's ports, all on the router.
func (s spec) forwards() []string {
	out := []string{cluster.Forward("tcp", s.APIListen, s.API, cluster.APIPort)}
	if s.ingress() {
		out = append(out, cluster.Forward("tcp", s.Listen, s.HTTP, cluster.HTTPNodePort),
			cluster.Forward("tcp", s.Listen, s.HTTPS, cluster.HTTPSNodePort))
	}
	for _, p := range s.Publish {
		out = append(out, cluster.Forward(p.Proto, s.Listen, p.Host, p.Node))
	}
	return out
}

func (s spec) ingress() bool { return !contains(s.Disable, "traefik") }

// self runs another command of this launcher, quietly: each machine is started, locked and
// given up on by a process of its own, so several can be at once and one's failure is an error
// here. What it said is in the error.
func self(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	out, err := exec.Command(exe, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("kaetzli %s: %v\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// quote is one word for a shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// guest runs a bash script on a machine as root. Its standard input is in, its output out;
// what it says otherwise is in the error.
func guest(name, script string, in io.Reader, out io.Writer) error {
	_, err := run(name, script, in, out)
	return err
}

// guestSaying is guest for a script that also says something on its standard error.
func guestSaying(name, script string, out io.Writer) (string, error) {
	return run(name, script, nil, out)
}

func run(name, script string, in io.Reader, out io.Writer) (string, error) {
	c := sshTo(machineDir(name), "root", "bash -euo pipefail -c "+quote(script))
	var stderr bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = in, out, &stderr
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("on %s: %v\n%s", name, err, strings.TrimSpace(stderr.String()))
	}
	return stderr.String(), nil
}

// ask is guest for its output.
func ask(name, script string) (string, error) {
	var out bytes.Buffer
	err := guest(name, script, nil, &out)
	return strings.TrimSpace(out.String()), err
}

func mustAsk(name, script string) string {
	out, err := ask(name, script)
	if err != nil {
		die("%v", err)
	}
	return out
}

const kubectlRoot = "kubectl --kubeconfig=/etc/kubernetes/admin.conf "

// apply applies manifests, on the server: the client's way keeps a copy of each object in an
// annotation, which the Gateway API's definitions are about to outgrow. What was applied the
// other way before, kubectl takes over.
func apply(name string, manifests []byte) error {
	return guest(cluster.ControlNode(name).Name, kubectlRoot+"apply --server-side --force-conflicts -f -", bytes.NewReader(manifests), nil)
}

// kube runs kubectl on the control plane; args are for its shell.
func kube(name, args string) (string, error) {
	return ask(cluster.ControlNode(name).Name, kubectlRoot+args)
}

func mustKube(name, args string) string {
	out, err := kube(name, args)
	if err != nil {
		die("%v", err)
	}
	return out
}

func waitFor(limit time.Duration, what string, attempt func() error) {
	until := time.Now().Add(limit)
	for {
		err := attempt()
		if err == nil {
			return
		}
		if time.Now().After(until) {
			die("gave up waiting for %s after %s: %v", what, limit, err)
		}
		time.Sleep(2 * time.Second)
	}
}

// each runs f for every node at once and returns their errors.
func each(nodes []cluster.Node, f func(cluster.Node) error) error {
	errs := make([]error, len(nodes))
	var wg sync.WaitGroup
	for i, n := range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f(n)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

func isRunning(machine string) bool {
	_, ok := running(machineDir(machine))
	return ok
}

func kubeconfig(name string) string { return filepath.Join(clusterDir(name), "kubeconfig") }

// fetchKubeconfig writes the admin kubeconfig, for the host's side of the API's forward.
func fetchKubeconfig(name string, s spec) {
	admin := mustAsk(cluster.ControlNode(name).Name, "cat /etc/kubernetes/admin.conf")
	// The certificate is for the segment's address and this name, whatever address the API
	// is reached at here or from another machine.
	server := fmt.Sprintf("server: https://%s\n    tls-server-name: localhost", net.JoinHostPort(s.apiHost(), strconv.Itoa(s.API)))
	out := regexp.MustCompile(`server: https://.*`).ReplaceAllString(admin, server)
	if err := os.WriteFile(kubeconfig(name), []byte(out+"\n"), 0o600); err != nil {
		die("%v", err)
	}
}

// apiHost is where this host reaches the API.
func (s spec) apiHost() string {
	if s.APIListen == "0.0.0.0" {
		return "127.0.0.1"
	}
	return s.APIListen
}

func clusterKubectl(args []string) {
	name := defaultCluster
	if len(args) > 0 && clusterRE.MatchString(args[0]) { // as cmdSSH tells a machine from a command
		if _, ok := readSpec(args[0]); ok {
			name, args = args[0], args[1:]
		}
	}
	s := mustCluster(name)
	var cmd *exec.Cmd
	// A bare cluster's certificate is not known to have a name for this side of the forward.
	if path, err := exec.LookPath("kubectl"); err == nil && !s.Bare {
		cmd = exec.Command(path, args...)
		cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfig(name))
	} else {
		// The control plane's own; files are this host's, so only `-f -` works.
		line := kubectlRoot
		for _, a := range args {
			line += quote(a) + " "
		}
		cmd = sshTo(machineDir(cluster.ControlNode(name).Name), "root", line)
		if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
			cmd.Args = append([]string{cmd.Args[0], "-t"}, cmd.Args[1:]...)
		}
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) && e.ExitCode() > 0 {
			os.Exit(e.ExitCode())
		}
		die("kubectl: %v", err)
	}
}

func clusterNames() []string {
	files, _ := filepath.Glob(filepath.Join(dataDir(), "clusters", "*", "cluster.json"))
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(filepath.Dir(f)))
	}
	sort.Strings(names)
	return names
}

func clusterList() {
	names := clusterNames()
	if len(names) == 0 {
		fmt.Println("no clusters yet: kaetzli cluster up")
		return
	}
	fmt.Printf("%-16s %-8s %-8s %s\n", "NAME", "STATE", "WORKERS", "IMAGE")
	for _, n := range names {
		s, _ := readSpec(n)
		up := 0
		all := append([]cluster.Node{cluster.RouterNode(n)}, cluster.Members(n, s.Workers)...)
		for _, m := range all {
			if isRunning(m.Name) {
				up++
			}
		}
		state := "partly"
		switch up {
		case 0:
			state = "stopped"
		case len(all):
			state = "running"
		}
		fmt.Printf("%-16s %-8s %-8d %s\n", n, state, s.Workers, s.image())
	}
}

func (s spec) image() string {
	if s.Image != "" {
		return s.Image
	}
	return "snapshot " + s.Snapshot
}

// kubeNode is what of a Node `kubectl get nodes -o json` is read for.
type kubeNode struct {
	Metadata struct{ Name string }
	Spec     struct{ Unschedulable bool }
	Status   struct {
		Conditions []struct{ Type, Status string }
		NodeInfo   struct{ KubeletVersion string }
	}
}

func (n kubeNode) state() string {
	s := "NotReady"
	for _, c := range n.Status.Conditions {
		if c.Type == "Ready" && c.Status == "True" {
			s = "Ready"
		}
	}
	if n.Spec.Unschedulable {
		s += ",cordoned"
	}
	return s
}

func kubeNodes(name string) (map[string]kubeNode, error) {
	out, err := kube(name, "get nodes --request-timeout=5s -o json")
	if err != nil {
		return nil, err
	}
	var list struct{ Items []kubeNode }
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, err
	}
	nodes := map[string]kubeNode{}
	for _, n := range list.Items {
		nodes[n.Metadata.Name] = n
	}
	return nodes, nil
}

func clusterStatus(name string) {
	s := mustCluster(name)
	var nodes map[string]kubeNode
	var err error
	if isRunning(cluster.ControlNode(name).Name) {
		nodes, err = kubeNodes(name)
	}
	fmt.Printf("%-22s %-8s %-12s %-18s %-10s %-11s %s\n", "MACHINE", "STATE", "ADDRESS", "KUBERNETES", "VERSION", "DISK", "IMAGE")
	for _, n := range append([]cluster.Node{cluster.RouterNode(name)}, cluster.Members(name, s.Workers)...) {
		state, img, disk := "stopped", "-", "-"
		if !exists(n.Name) {
			state = "missing"
		} else if isRunning(n.Name) {
			state = "running"
			var p ports
			_ = readJSON(filepath.Join(machineDir(n.Name), "ports.json"), &p)
			img = describe(p.Image)
			if s.Image != "" {
				img = s.Image
			}
		}
		if st, err := os.Stat(filepath.Join(machineDir(n.Name), "var.img")); err == nil {
			disk = fmt.Sprintf("%.1f/%dG", float64(allocated(st))/(1<<30), st.Size()>>30)
		}
		k8s, version := "-", "-"
		if k, ok := nodes[n.Name]; ok {
			k8s, version = k.state(), k.Status.NodeInfo.KubeletVersion
		}
		fmt.Printf("%-22s %-8s %-12s %-18s %-10s %-11s %s\n", n.Name, state, n.Address, k8s, version, disk, img)
	}
	fmt.Println()
	if s.Bare {
		bareHelp(name)
		return
	}
	if err != nil {
		fmt.Printf("api          does not answer: %v\n", err)
	}
	s.addresses(name)
	if s.Autostart {
		fmt.Println("autostart    on")
	}
	if b := backups(backupDir(), name); len(b) > 0 {
		fmt.Printf("last backup  %s\n", b[len(b)-1])
	} else {
		fmt.Printf("last backup  none in %s\n", backupDir())
	}
}

func (s spec) addresses(name string) {
	fmt.Printf("api          https://%s\n", net.JoinHostPort(s.apiHost(), strconv.Itoa(s.API)))
	fmt.Printf("kubeconfig   %s\n", kubeconfig(name))
	if s.ingress() {
		fmt.Printf("ingress      http %s:%d, https %s:%d\n", s.Listen, s.HTTP, s.Listen, s.HTTPS)
	}
	if s.Dashboard {
		fmt.Printf("dashboard    kaetzli cluster dashboard%s\n", clusterHint(name))
	}
	for _, p := range s.Publish {
		fmt.Printf("published    %s:%s\n", s.Listen, p)
	}
}

// clusterStop powers the workers off, then the control plane, then the router they are
// reached through. kubelet ends their pods in order (shutdownGracePeriod).
func clusterStop(name string) {
	s := mustCluster(name)
	lockCluster(name)
	stopMachines(name, s)
	say("cluster '%s' is stopped; its data stays (kaetzli cluster up %s)", name, name)
}

func stopMachines(name string, s spec) {
	stop := func(n cluster.Node) error {
		if !isRunning(n.Name) {
			return nil
		}
		return self("stop", n.Name)
	}
	say("stopping the workers, the control plane and the router")
	members := cluster.Members(name, s.Workers)
	err := each(members[1:], stop)
	for _, n := range []cluster.Node{members[0], cluster.RouterNode(name)} {
		err = errors.Join(err, stop(n))
	}
	if err != nil {
		die("%v", err)
	}
}

func clusterRm(args []string) {
	yes := false
	var rest []string
	for _, a := range args {
		if a == "--yes" || a == "-y" {
			yes = true
		} else {
			rest = append(rest, a)
		}
	}
	name, rest := clusterArg(rest)
	noMore(rest)
	mustCluster(name)
	lockCluster(name)
	if !yes {
		fmt.Printf("delete cluster '%s' and everything stored in it? Backups in %s are kept. [y/N] ", name, backupDir())
		var answer string
		_, _ = fmt.Scanln(&answer)
		if !strings.HasPrefix(strings.ToLower(answer), "y") {
			fmt.Println("kept")
			return
		}
	}
	setAutostart(name, false)
	// Every machine there could be: a removal of workers may have been cut short.
	for _, n := range append(cluster.Members(name, cluster.MaxWorkers), cluster.RouterNode(name)) {
		if exists(n.Name) {
			removeMachine(n)
		}
	}
	if err := os.RemoveAll(clusterDir(name)); err != nil {
		die("%v", err)
	}
	say("deleted cluster '%s'", name)
}

// removeMachine deletes one of a cluster's machines, and never one that only has its name.
func removeMachine(n cluster.Node) {
	dir := machineDir(n.Name)
	var c config
	if err := readJSON(filepath.Join(dir, "config.json"), &c); err != nil {
		die("%v", err)
	}
	if c.Cluster == nil || c.Cluster.Cluster != n.Cluster {
		return
	}
	if isRunning(n.Name) {
		if err := self("stop", n.Name, "--force"); err != nil {
			die("%v", err)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		die("%v", err)
	}
}

// newestSnapshot has the newest release in the cache and returns its name; without a
// connection, the newest that is there.
func newestSnapshot() string {
	latest, err := releases().Latest()
	cached := snapshot.Cached(cacheDir(), arch())
	if err != nil || latest == "" {
		if len(cached) == 0 {
			die("no snapshot cached, and the releases cannot be reached: %v", err)
		}
		say("the releases cannot be reached; using snapshot %s, the newest here", cached[0])
		return cached[0]
	}
	if len(cached) > 0 && cached[0] >= latest {
		return cached[0]
	}
	haveSnapshot(latest)
	return latest
}

// haveSnapshot fetches a snapshot unless it is cached.
func haveSnapshot(name string) {
	if !contains(snapshot.Cached(cacheDir(), arch()), name) {
		say("fetching snapshot %s (%s)", name, arch())
		if _, err := releases().Fetch(cacheDir(), name, arch(), os.Stdout); err != nil {
			die("%v", err)
		}
	}
}
