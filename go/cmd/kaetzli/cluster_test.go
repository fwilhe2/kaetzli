package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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

// up is cluster up without the host's systemd, on ports nothing else has.
func (h *host) up(args ...string) string {
	h.t.Helper()
	return h.ok(append([]string{"cluster", "up", "lab", "--no-autostart"}, args...)...)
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
	if n := strings.Count(asked, "apply -f -"); n != 2 { // the pod network, then everything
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
	h.refused("on lab-control-1", "cluster", "up", "lab", "--no-autostart", "--image", h.img, "--listen", "127.0.0.1", "--workers", "1")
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
	h.refused("already", "cluster", "snapshot", "lab", "clean")
	h.refused("only: clean", "cluster", "revert", "lab", "other")
	h.up("--workers", "2")
	h.refused("--workers 1", "cluster", "revert", "lab", "clean")
	h.up("--workers", "1")
	disk := filepath.Join(h.home, "machines", "lab-worker-1", "var.img")
	before := h.read(filepath.Join(h.home, "machines", "lab-worker-1", "qemu.pid"))
	h.ok("cluster", "revert", "lab", "clean")
	if before == h.read(filepath.Join(h.home, "machines", "lab-worker-1", "qemu.pid")) || !isFile(disk) {
		t.Error("the worker was not started again")
	}
}

func TestABackupHasEveryNodeAndIsTheUsersAlone(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	h.newCluster("--workers", "1")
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
	h.ok("cluster", "restore", file, "--image", h.img, "--no-autostart")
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

func TestClusterOptionsThatMakeNoSense(t *testing.T) {
	t.Parallel()
	h := newClusterHost(t)
	up := func(args ...string) []string {
		return append([]string{"cluster", "up", "lab", "--no-autostart"}, args...)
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
