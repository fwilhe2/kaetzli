package main

import (
	"archive/zip"
	"bufio"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Stand-ins that keep machines apart, as lifecycle_test.go's do not: qemu runs until ssh is
// asked to power its machine off, and ssh writes down what it was asked, by machine.
const clusterQEMU = `#!/bin/sh
[ "$1" != --version ] || { echo "QEMU emulator version ${QEMU_VERSION:-10.0.0}"; exit; }
m=$(printf '%s\n' "$@" | sed -n 's|.*logfile=.*/machines/\([^/]*\)/console.log|\1|p')
printf '%s\n' "$@" > "$STUB/argv.$m"
rm -f "$STUB/off.$m"; touch "$STUB/up.$m"
while [ -d "$STUB" ] && [ ! -e "$STUB/off.$m" ]; do sleep 0.05; done
rm -f "$STUB/up.$m"
`

const clusterSSH = `#!/bin/sh
m=$(printf '%s\n' "$2" | sed -n 's|.*/machines/\([^/]*\)/ssh/config|\1|p')
[ -e "$STUB/up.$m" ] || exit 255
printf '%s\n' "$*" >> "$STUB/asked.$m"
case "$*" in
    *" -N "*) [ ! -e "$STUB/no-tunnel" ] || { echo "no tunnel today" >&2; exit 255; }
        echo $$ > "$STUB/tunnel"
        KAETZLI_TEST_TUNNEL=$(printf '%s\n' "$*" | sed 's/.* -L \([^ ]*\).*/\1/') exec "$TESTBIN" ;;
    *"get service headlamp"*) echo 10.96.1.2 ;;
    *"create token admin"*) echo the.login.token ;;
    *poweroff*) touch "$STUB/off.$m" ;;
    *"echo yes"*) [ -e "$STUB/formed.$m" ] && echo yes || echo no ;;
    *"kubeadm init "*) [ ! -e "$STUB/broken" ] ;;
    *"touch /var/lib/kaetzli-formed"*) touch "$STUB/formed.$m" ;;
    *"version -o short"*) echo v1.38.0 ;;
    *"token create"*) echo "kubeadm join 10.77.0.1:6443 --token a.b" ;;
    *"cat /etc/kubernetes/admin.conf"*) echo "    server: https://10.77.0.1:6443" ;;
    *"get pv"*) cat "$STUB/pv" 2>/dev/null || echo '{"items":[]}' ;;
    *kubeadm-config*) echo "kubernetesVersion: v1.38.0" ;;
    *"tar "*) echo "tar of $m" ;;
esac
`

func newClusterHost(t *testing.T) *host {
	t.Helper()
	h := newHost(t)
	d := filepath.Dir(h.argv)
	for _, a := range []string{"x86_64", "aarch64"} {
		h.write(filepath.Join(d, "bin", "qemu-system-"+a), clusterQEMU, 0o755)
	}
	h.write(filepath.Join(d, "bin", "ssh"), clusterSSH, 0o755)
	for _, open := range []string{"xdg-open", "open"} { // never the browser of who runs the tests
		h.write(filepath.Join(d, "bin", open), "#!/bin/sh\necho \"$*\" > \"$STUB/opened\"\n", 0o755)
	}
	h.env = append(h.env, "TESTBIN="+os.Args[0], "DISPLAY=:99")
	for _, e := range []string{"kubernetes", "kubernetes-1.37"} {
		h.write(filepath.Join(h.img, "extensions", e+".raw"), e, 0o644)
		h.write(filepath.Join(h.img, "extensions", e+".dm-verity"), "0 8 verity 1 @DEV@ @DEV@\n", 0o644)
	}
	t.Cleanup(func() {
		up, _ := filepath.Glob(filepath.Join(d, "up.*"))
		for _, u := range up {
			h.write(strings.Replace(u, "/up.", "/off.", 1), "", 0o644)
		}
	})
	return h
}

func (h *host) stub(name string) string { return filepath.Join(filepath.Dir(h.argv), name) }

func (h *host) machines() string {
	entries, _ := os.ReadDir(filepath.Join(h.home, "machines"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// up is cluster up, on ports nothing else has.
func (h *host) up(args ...string) string {
	h.t.Helper()
	return h.ok(append([]string{"cluster", "up", "lab"}, args...)...)
}

func (h *host) newCluster(args ...string) string {
	h.t.Helper()
	return h.up(append([]string{"--image", h.img, "--listen", "127.0.0.1"}, args...)...)
}

func TestAClusterComesUpGrowsAndShrinks(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	h.newCluster("--workers", "1")
	if got := h.machines(); got != "lab-control-1 lab-router lab-worker-1" {
		t.Fatalf("machines: %s", got)
	}
	router, worker := h.read(h.stub("argv.lab-router")), h.read(h.stub("argv.lab-worker-1"))
	for _, want := range []string{"-:6443", "-:30080", "-:30443", "hubport,id=lan,hubid=0", "cluster-balancer,string=", "lab-worker-16.sock"} {
		if !strings.Contains(router, want) {
			t.Errorf("the router has no %q:\n%s", want, router)
		}
	}
	socket := regexp.MustCompile(`addr\.path=(\S*lab-worker-1\.sock)`)
	if a, b := socket.FindStringSubmatch(router), socket.FindStringSubmatch(worker); a == nil || b == nil || a[1] != strings.TrimSuffix(b[1], ",reconnect-ms=1000") {
		t.Errorf("not one socket: %v, %v", a, b)
	}
	if strings.Contains(worker, "hostfwd") || strings.Contains(worker, "\nuser,") || !strings.Contains(worker, "server=off") || !strings.Contains(worker, "reconnect-ms=1000") {
		t.Errorf("a worker's network is not the segment alone:\n%s", worker)
	}
	if ssh := h.read(filepath.Join(h.home, "machines", "lab-worker-1", "ssh", "config")); !strings.Contains(ssh, "HostName 10.77.0.21") || !strings.Contains(ssh, `lab-router/ssh/config" -W [%h]:%p`) {
		t.Errorf("ssh_config:\n%s", ssh)
	}
	if k := h.read(filepath.Join(h.home, "clusters", "lab", "kubeconfig")); !strings.Contains(k, "https://127.0.0.1:") || !strings.Contains(k, "tls-server-name: localhost") {
		t.Errorf("kubeconfig:\n%s", k)
	}

	// Again: nothing to do, and nothing done twice.
	h.up()
	h.up("--workers", "2")
	if got := h.machines(); got != "lab-control-1 lab-router lab-worker-1 lab-worker-2" {
		t.Fatalf("machines: %s", got)
	}
	asked := h.read(h.stub("asked.lab-control-1"))
	if n := strings.Count(asked, "kubeadm init --config"); n != 1 {
		t.Errorf("%d kubeadm init", n)
	}
	if n := strings.Count(asked, "apply --server-side --force-conflicts -f -"); n != 4 { // the Gateway API, the pod network, everything, the certificate
		t.Errorf("the add-ons were applied %d times", n)
	}
	if n := strings.Count(h.read(h.stub("asked.lab-worker-1")), "kubeadm join"); n != 1 {
		t.Errorf("lab-worker-1 joined %d times", n)
	}

	// A worker with a volume is not removed; one without is.
	pv := `{"items":[{"spec":{"claimRef":{"namespace":"media","name":"films"},"nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"values":["lab-worker-2"]}]}]}}}}]}`
	h.write(h.stub("pv"), pv, 0o644)
	h.refused("media/films on lab-worker-2", "cluster", "up", "lab", "--workers", "1")
	h.write(h.stub("pv"), strings.Replace(pv, "worker-2", "worker-1", 1), 0o644)
	h.up("--workers", "1")
	if got := h.machines(); got != "lab-control-1 lab-router lab-worker-1" {
		t.Errorf("machines: %s", got)
	}

	h.refused("is a machine of cluster 'lab'", "rm", "lab-worker-1", "--yes")
	h.ok("cluster", "stop", "lab")
	if out := h.ok("cluster", "list"); !strings.Contains(out, "stopped") {
		t.Errorf("list:\n%s", out)
	}
	h.refused("is not running", "cluster", "backup", "lab")
	h.ok("cluster", "rm", "lab", "--yes")
	if got := h.machines(); got != "" {
		t.Errorf("left behind: %s", got)
	}
}

// An `up` that failed half way is finished by the next, without asking for the options again.
func TestAnUpCutShortIsFinishedByTheNext(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	h.write(h.stub("broken"), "", 0o644)
	h.refused("on lab-control-1", "cluster", "up", "lab", "--image", h.img, "--listen", "127.0.0.1", "--workers", "1")
	if err := os.Remove(h.stub("broken")); err != nil {
		t.Fatal(err)
	}
	h.up()
	if asked := h.read(h.stub("asked.lab-control-1")); strings.Count(asked, "kubeadm init --config") != 2 || !strings.Contains(asked, "kubeadm reset") {
		t.Errorf("asked:\n%s", asked)
	}
	// Once it was a cluster, a control plane that forgot is not made anew over the rest.
	_ = os.Remove(h.stub("formed.lab-control-1"))
	h.refused("has lost its state", "cluster", "up", "lab")
}

func TestNewPortsRestartTheRouterAlone(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	h.newCluster("--workers", "1")
	pid := h.read(filepath.Join(h.home, "machines", "lab-worker-1", "qemu.pid"))
	h.refused("not a NodePort", "cluster", "up", "lab", "--publish", "1883:80")
	if out := h.up("--publish", "21883:31883", "--publish", "20053:30053/udp"); !strings.Contains(out, "restarting the router") {
		t.Errorf("up:\n%s", out)
	}
	router := h.read(h.stub("argv.lab-router"))
	for _, want := range []string{"hostfwd=tcp:127.0.0.1:21883-:31883", "hostfwd=udp:127.0.0.1:20053-:30053"} {
		if !strings.Contains(router, want) {
			t.Errorf("no %q in\n%s", want, router)
		}
	}
	if pid != h.read(filepath.Join(h.home, "machines", "lab-worker-1", "qemu.pid")) {
		t.Error("the worker was restarted")
	}
	h.refused("asked for twice", "cluster", "up", "lab", "--publish", "21883:31883", "--publish", "21883:31884")
}

func TestABareClusterIsMachinesAndNoMore(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	if out := h.newCluster("--workers", "2", "--bare", "--kubernetes", "1.37"); !strings.Contains(out, "kubeadm init --control-plane-endpoint") {
		t.Errorf("up:\n%s", out)
	}
	if asked := h.read(h.stub("asked.lab-control-1")); strings.Contains(asked, "kubeadm") {
		t.Errorf("kubeadm was run:\n%s", asked)
	}
	if argv := h.read(h.stub("argv.lab-worker-1")); !strings.Contains(argv, "/extensions/kubernetes-1.37.raw") {
		t.Errorf("not the extension asked for:\n%s", argv)
	}
	h.refused("yours to update", "cluster", "update", "lab")
	h.refused("cluster snapshot", "cluster", "backup", "lab")
}

func TestAClusterGoesBackToASnapshot(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	h.newCluster("--workers", "1", "--disable", "traefik") // no ingress here would answer
	h.ok("cluster", "snapshot", "lab", "clean")
	h.dashboard(func(string) {})
	h.refused("already", "cluster", "snapshot", "lab", "clean")
	h.refused("only: clean", "cluster", "revert", "lab", "other")
	h.up("--workers", "2")
	h.refused("--workers 1", "cluster", "revert", "lab", "clean")
	h.up("--workers", "1")
	disk := filepath.Join(h.home, "machines", "lab-worker-1", "var.img")
	before := h.read(filepath.Join(h.home, "machines", "lab-worker-1", "qemu.pid"))
	if out := h.ok("cluster", "revert", "lab", "clean"); strings.Contains(out, "dashboard") {
		t.Errorf("the dashboard came after the snapshot:\n%s", out)
	}
	if before == h.read(filepath.Join(h.home, "machines", "lab-worker-1", "qemu.pid")) || !isFile(disk) {
		t.Error("the worker was not started again")
	}
}

func TestABackupHasEveryNodeAndIsTheUsersAlone(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	http, https := strconv.Itoa(freePort()), strconv.Itoa(freePort())
	h.newCluster("--workers", "1", "--http", http, "--https", https)
	h.dashboard(func(string) {})
	dir := filepath.Join(t.TempDir(), "backups")
	h.write(filepath.Join(dir, "lab-other-20260101-000000.zip"), "another cluster's", 0o600)
	h.write(filepath.Join(dir, "lab-20260101-000000.zip"), "old", 0o600)
	h.ok("cluster", "backup", "lab", "--to", dir, "--keep", "1")
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 2 || !isFile(filepath.Join(dir, "lab-other-20260101-000000.zip")) {
		t.Fatalf("kept: %v", files)
	}
	file := files[0]
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", st, err)
	}
	z, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); got != "backup.json control.tar volumes/lab-control-1.0.tar volumes/lab-control-1.1.tar volumes/lab-worker-1.0.tar volumes/lab-worker-1.1.tar" {
		t.Errorf("members: %s", got)
	}

	h.refused("there is a cluster 'lab'", "cluster", "restore", file)
	h.ok("cluster", "rm", "lab", "--yes")
	for _, m := range []string{"lab-control-1", "lab-worker-1"} {
		_ = os.Remove(h.stub("formed." + m))
	}
	h.refused("has volumes of 1 workers", "cluster", "restore", file, "--image", h.img, "--workers", "0")
	if out := h.ok("cluster", "restore", file, "--image", h.img); !strings.Contains(out, "kaetzli cluster dashboard lab") {
		t.Errorf("restored without its dashboard:\n%s", out)
	}
	router := h.read(h.stub("argv.lab-router"))
	for _, port := range []string{http, https} {
		if !strings.Contains(router, "hostfwd=tcp:127.0.0.1:"+port+"-") {
			t.Errorf("the apps are not on port %s, where they were:\n%s", port, router)
		}
	}
	asked := h.read(h.stub("asked.lab-control-1"))
	restored, ignored := strings.Index(asked, "etcdutl snapshot restore"), strings.LastIndex(asked, "--ignore-preflight-errors=DirAvailable--var-lib-etcd")
	if restored < 0 || ignored < restored {
		t.Errorf("etcd was not put back before kubeadm init:\n%s", asked)
	}
	worker := h.read(h.stub("asked.lab-worker-1"))
	if a, b := strings.LastIndex(worker, "--listed-incremental=/dev/null"), strings.LastIndex(worker, "kubeadm join"); a < 0 || b < a {
		t.Errorf("the volumes were not there before the node joined:\n%s", worker)
	}
}

// serveTunnel is what the stand-in ssh is for `-L ADDRESS:PORT:...`: something that answers there.
func serveTunnel(forward string) {
	f := strings.Split(forward, ":")
	err := http.ListenAndServe(f[0]+":"+f[1], http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "Headlamp")
	}))
	fmt.Fprintln(os.Stderr, err)
	os.Exit(255)
}

// oneDashboard: tests run beside each other, and two looking for a free port at once find the same.
var oneDashboard sync.Mutex

// dashboard runs `cluster dashboard` until it says how to end it, looks, and presses Ctrl-C.
func (h *host) dashboard(look func(out string)) {
	h.t.Helper()
	oneDashboard.Lock()
	defer oneDashboard.Unlock()
	cmd := exec.Command(os.Args[0], "cluster", "dashboard", "lab")
	cmd.Env = h.env
	r, w, err := os.Pipe()
	if err != nil {
		h.t.Fatal(err)
	}
	defer r.Close()
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		h.t.Fatal(err)
	}
	w.Close()
	var out string
	lines := bufio.NewScanner(r)
	for !strings.Contains(out, "Ctrl-C") && lines.Scan() {
		out += lines.Text() + "\n"
	}
	if strings.Contains(out, "Ctrl-C") {
		look(out)
		_ = cmd.Process.Signal(os.Interrupt)
	}
	if err := cmd.Wait(); err != nil || !strings.Contains(out, "Ctrl-C") {
		h.t.Fatalf("dashboard: %v\n%s", err, out)
	}
}

func TestTheDashboardIsInstalledOpenedAndKept(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	h.newCluster("--workers", "1")
	asked := func() string { return h.read(h.stub("asked.lab-control-1")) }
	applied := func() int { return strings.Count(asked(), "apply --server-side --force-conflicts -f -") }
	if out := h.ok("cluster", "status", "lab"); applied() != 4 || strings.Contains(out, "dashboard") {
		t.Errorf("not asked for, and there:\n%s", out)
	}

	h.dashboard(func(out string) {
		url := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(out)
		if url == "" || !strings.Contains(out, "the.login.token") {
			t.Fatalf("no URL and token:\n%s", out)
		}
		if r, err := http.Get(url); err != nil {
			t.Error(err)
		} else {
			r.Body.Close()
		}
		var got string
		for until := time.Now().Add(5 * time.Second); got == "" && time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			b, _ := os.ReadFile(h.stub("opened")) // there, and empty, before it is written
			got = string(b)
		}
		if got != url+"\n" {
			t.Errorf("opened %q, not %s", got, url)
		}
		h.up() // not held up by an open tunnel
	})
	a := asked()
	for _, want := range []string{"-N -L 127.0.0.1:", ":10.96.1.2:80", "--duration=8h"} {
		if !strings.Contains(strings.ReplaceAll(a, " -o ExitOnForwardFailure=yes", ""), want) {
			t.Errorf("no %q in\n%s", want, a)
		}
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(h.read(h.stub("tunnel"))))
	if alive(pid) {
		t.Error("the tunnel outlived the command")
	}
	n := applied()
	h.up()
	if applied() != n+1 {
		t.Error("up did not apply the dashboard")
	}
	if out := h.ok("cluster", "status", "lab"); !strings.Contains(out, "kaetzli cluster dashboard lab") {
		t.Errorf("status:\n%s", out)
	}

	h.write(h.stub("no-tunnel"), "", 0o644)
	h.refused("no tunnel today", "cluster", "dashboard", "lab")

	h.ok("cluster", "dashboard", "lab", "--remove")
	if !strings.Contains(asked(), "delete --ignore-not-found namespace/kaetzli-dashboard clusterrolebinding/kaetzli-dashboard-admin") {
		t.Errorf("not removed:\n%s", asked())
	}
	n = applied()
	h.up()
	if applied() != n {
		t.Error("up installed it again")
	}
}

func TestADashboardNeedsAClusterThatRuns(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	h.refused("no cluster 'lab'", "cluster", "dashboard", "lab")
	h.newCluster("--workers", "1", "--bare")
	h.refused("--bare", "cluster", "dashboard", "lab")
	h.ok("cluster", "rm", "lab", "--yes")
	h.newCluster("--workers", "1")
	h.refused("unknown argument", "cluster", "dashboard", "lab", "--nope")
	h.ok("cluster", "stop", "lab")
	h.refused("is not running", "cluster", "dashboard", "lab")
	h.refused("is not running", "cluster", "dashboard", "lab", "--remove")
}

func TestClusterOptionsThatMakeNoSense(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	up := func(args ...string) []string {
		return append([]string{"cluster", "up", "lab"}, args...)
	}
	h.refused("from 0 to 16", up("--workers", "17")...)
	h.refused("not a cluster name", "cluster", "up", "../x")
	h.refused("flannel, calico, none", up("--cni", "cilium")...)
	h.refused("no kubernetes-1.36 extension", up("--image", h.img, "--kubernetes", "1.36")...)
	h.refused("traefik, metrics-server", up("--disable", "coredns")...)
	h.refused("no cluster 'lab'", "cluster", "status", "lab")
	if got := h.machines(); got != "" {
		t.Errorf("left behind: %s", got)
	}
	h.ok("start", "lab-router", "--image", h.img, "--size", "1M")
	h.refused("there is a machine 'lab-router' already", up("--image", h.img)...)
	h.ok("stop", "lab-router")
	h.env = append(h.env, "QEMU_VERSION=7.2.0")
	h.ok("rm", "lab-router", "--yes")
	h.refused("qemu 8.0 or newer", up("--image", h.img, "--listen", "127.0.0.1")...)
}

func TestAShellOnANode(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	h.refused("no cluster 'home'", "cluster", "ssh")
	h.newCluster("--workers", "1")
	last := func(machine string) string {
		lines := strings.Split(strings.TrimSpace(h.read(h.stub("asked."+machine))), "\n")
		return lines[len(lines)-1]
	}
	for _, c := range []struct{ machine, args, want string }{
		{"lab-control-1", "", "KUBECONFIG=/etc/kubernetes/admin.conf"},
		{"lab-control-1", "control uptime", "-l root kaetzli uptime"},
		{"lab-worker-1", "worker-1", "-l root kaetzli"},
		{"lab-worker-1", "lab-worker-1 crictl ps -a", "-l root kaetzli crictl ps -a"},
		{"lab-router", "router ip route", "-l root kaetzli ip route"},
	} {
		h.ok(append([]string{"cluster", "ssh", "lab"}, strings.Fields(c.args)...)...)
		if got := last(c.machine); !strings.Contains(got, c.want) {
			t.Errorf("%q asked %s for %q, not %q", c.args, c.machine, got, c.want)
		}
	}
	h.ok("cluster", "shell", "lab", "worker-1", "true")
	h.refused("control-1, worker-1, router", "cluster", "ssh", "lab", "worker-2")
	h.refused("control-1, worker-1, router", "cluster", "ssh", "lab", "uptime") // not run as root on a guess
	h.refused("no cluster 'lob'", "cluster", "ssh", "lob", "worker-1")
	h.ok("cluster", "stop", "lab")
	h.refused("kaetzli cluster up lab", "cluster", "ssh", "lab", "worker-1")
}

// It takes ports and gigabytes of memory at every boot: only for who asks.
func TestAClusterStartsWithTheHostOnlyIfAsked(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	if out := h.newCluster("--workers", "0"); strings.Contains(out, "with the host") {
		t.Errorf("tried to, unasked:\n%s", out)
	}
	if out := h.ok("cluster", "status", "lab"); strings.Contains(out, "autostart") {
		t.Errorf("status:\n%s", out)
	}
	h.refused("--autostart: ", "cluster", "up", "lab", "--autostart") // the test binary will not last
}
