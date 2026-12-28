package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/cluster"
	"github.com/fwilhe2/kaetzli/go/internal/snapshot"
	"github.com/fwilhe2/kaetzli/go/internal/vardisk"
)

// clusterUpdate moves a cluster to another image: the control plane's software first, by the
// new image's kubeadm on the old one, since a kubelet must not be newer than its API server;
// then the machines, one at a time, each drained and then started on the new image. A node
// that does not come up well goes back, /var too, and the update ends there; the next
// `cluster update` goes on with the nodes that are left.
func clusterUpdate(args []string) {
	name, rest := clusterArg(args)
	want, kubernetes, noCopy := "", "", false
	for i := 0; i < len(rest); i++ {
		switch {
		case rest[i] == "--no-copy":
			noCopy = true
		case rest[i] == "--snapshot" && i+1 < len(rest):
			i++
			want = parseOptions([]string{"--snapshot", rest[i]}).snap
		case rest[i] == "--kubernetes" && i+1 < len(rest):
			i++
			kubernetes = kubernetesExtension(rest[i])
		default:
			die("usage: kaetzli cluster update [NAME] [--snapshot S] [--kubernetes 1.38|latest] [--no-copy]")
		}
	}
	s := mustCluster(name)
	if s.Bare {
		die("cluster '%s' is yours to update (--bare)", name)
	}
	lockCluster(name)
	to := s
	setString(&to.Kubernetes, kubernetes)
	if s.Image != "" {
		if want != "" {
			die("cluster '%s' boots %s, not a snapshot", name, s.Image)
		}
	} else if want == "" || want == "latest" {
		to.Snapshot = newestSnapshot()
	} else {
		haveSnapshot(want)
		to.Snapshot = want
	}
	to.haveExtensions()
	members := cluster.Members(name, s.Workers)
	router, control := cluster.RouterNode(name), members[0]
	for _, n := range append([]cluster.Node{router}, members...) {
		if !isRunning(n.Name) {
			die("'%s' is not running; bring the cluster up first: kaetzli cluster up%s", n.Name, clusterHint(name))
		}
	}
	for _, n := range members {
		if _, err := kube(name, "wait --for=condition=Ready --timeout=60s node/"+n.Name); err != nil {
			die("%s is not Ready, which an update would make worse: %v", n.Name, err)
		}
	}
	say("cluster '%s': to %s", name, to.image())
	upgradeControlPlane(name, to, control)

	extra := []string{"--ext", strings.Join(append([]string{to.Kubernetes}, to.Exts...), ",")}
	if to.Snapshot != "" {
		extra = append(extra, "--snapshot", to.Snapshot)
	}
	if noCopy {
		extra = append(extra, "--no-backup")
	}
	moveMachine(name, router, to, extra)
	tellRouter(name, members)
	for _, n := range members {
		moveMachine(name, n, to, extra)
	}
	to.save(name)
	fetchKubeconfig(name, to) // its certificate was renewed
	to.applyAddons(name, members)
	to.applyDashboard(name)
	if to.CNI != "none" {
		waitAddons(name, to)
	}
	pruneSnapshots(arch())
	say("cluster '%s' is updated: Kubernetes %s, %s", name, clusterVersion(name), to.image())
}

// clusterVersion is what kubeadm last made the control plane.
func clusterVersion(name string) string {
	config := mustKube(name, "-n kube-system get configmap kubeadm-config -o jsonpath='{.data.ClusterConfiguration}'")
	for _, line := range strings.Split(config, "\n") {
		if v, ok := strings.CutPrefix(line, "kubernetesVersion: "); ok {
			return v
		}
	}
	die("the cluster's kubeadm-config has no kubernetesVersion")
	return ""
}

// upgradeControlPlane runs `kubeadm upgrade apply` from the image the cluster is going to,
// mounted from a copy on the control plane, once for each minor on the way.
func upgradeControlPlane(name string, to spec, control cluster.Node) {
	const at = "/run/kaetzli-next"
	const file = "/var/lib/kaetzli-next.raw"
	unmount := "umount " + at + " 2>/dev/null || true; rm -f " + file + "\n"
	mount := func(ext string) {
		f, err := os.Open(filepath.Join(to.imageDir(), "extensions", ext+".raw"))
		must(err)
		defer f.Close()
		must(guest(control.Name, unmount+"cat > "+file+"\nmkdir -p "+at+"\nmount -o ro,loop -t erofs "+file+" "+at, f, nil))
	}
	kubeadm := at + "/usr/bin/kubeadm "
	mount(to.Kubernetes)
	version := mustAsk(control.Name, kubeadm+"version -o short")
	now := clusterVersion(name)
	hops, err := cluster.Hops(now, version, to.Kubernetes, func(ext string) bool {
		return isFile(filepath.Join(to.imageDir(), "extensions", ext+".raw"))
	})
	if err == nil && len(hops) == 0 {
		// Nothing else renews the control plane's certificates, which last a year. It uses
		// them once its machine is restarted.
		say("Kubernetes stays at %s", now)
		err = guest(control.Name, kubeadm+"certs renew all </dev/null >&2", nil, nil)
	}
	for _, ext := range hops {
		if err != nil {
			break
		}
		if ext != to.Kubernetes || len(hops) > 1 {
			mount(ext)
			version = mustAsk(control.Name, kubeadm+"version -o short")
		}
		say("Kubernetes %s: the control plane", version)
		err = guest(control.Name, kubeadm+"upgrade apply --yes "+version+" </dev/null >&2", nil, nil)
	}
	_ = guest(control.Name, unmount, nil, nil)
	must(err)
	waitFor(5*time.Minute, "the Kubernetes API", func() error {
		_, err := kube(name, "get --raw=/readyz")
		return err
	})
}

// moveMachine starts one machine on the image the cluster is going to, unless it is there.
func moveMachine(name string, n cluster.Node, to spec, extra []string) {
	dir := machineDir(n.Name)
	var c config
	must(readJSON(filepath.Join(dir, "config.json"), &c))
	exts := append([]string{to.Kubernetes}, to.Exts...)
	node := n.Role != cluster.Router
	if !node {
		extra, exts = extra[2:], nil // no --ext
	}
	id := imageID(to.imageDir(), to.Snapshot)
	if c.Var.Image == id && c.Var.Tried == "" && slices.Equal(c.Exts, exts) {
		return
	}
	drained := node && to.Workers > 0
	if drained {
		say("%s: moving its pods away", n.Name)
		if err := drain(name, n); err != nil {
			_, uerr := kube(name, "uncordon "+n.Name)
			die("%s could not be drained, and stays as it was: %v", n.Name, errors.Join(err, uerr))
		}
	}
	say("%s: restarting on the new image", n.Name)
	err := self(append([]string{"restart", n.Name}, extra...)...)
	if err == nil && node {
		// The kubelet's configuration, by the version it is now.
		err = guest(n.Name, "kubeadm upgrade node </dev/null >&2 && systemctl restart kubelet", nil, nil)
	}
	if err != nil {
		goBack(name, n, c, drained, err)
	}
	if node {
		waitFor(5*time.Minute, "the Kubernetes API", func() error {
			_, err := kube(name, "get --raw=/readyz")
			return err
		})
		if to.CNI != "none" {
			waitReady(name, n)
		}
	}
	if drained {
		mustKube(name, "uncordon "+n.Name)
		spread(name, to)
	}
}

// spread has the replicas of what every app needs placed again, over the nodes there are: the
// drain moved them together, and the next one would take them all away at once.
func spread(name string, s spec) {
	if s.CNI == "none" {
		return
	}
	for _, d := range []string{"-n kube-system deployment/coredns", "-n traefik deployment/traefik"} {
		if strings.Contains(d, "traefik") && !s.ingress() {
			continue
		}
		mustKube(name, "rollout restart "+d+" && "+kubectlRoot+"rollout status --timeout=300s "+d)
	}
}

// goBack ends an update at a machine that did not come up on the new image, with the machine
// back on the old one. Its node was drained, so no app wrote to the /var that is given up.
func goBack(name string, n cluster.Node, was config, drained bool, why error) {
	dir := machineDir(n.Name)
	var c config
	must(readJSON(filepath.Join(dir, "config.json"), &c))
	if isRunning(n.Name) {
		must(self("stop", n.Name, "--force"))
	}
	if _, ok := vardisk.Read(dir); !ok || was.Image != "" {
		die("%s did not come up on the new image, and the old one cannot be put back (a local build, or --no-copy): %v", n.Name, why)
	}
	must(self("rollback", n.Name, "--var"))
	must(readJSON(filepath.Join(dir, "config.json"), &c))
	c.Exts = was.Exts
	must(writeJSON(filepath.Join(dir, "config.json"), c))
	must(self("start", n.Name))
	if drained {
		waitFor(5*time.Minute, "uncordoning "+n.Name, func() error {
			_, err := kube(name, "uncordon "+n.Name)
			return err
		})
	}
	die("%s did not come up on the new image, and is back on the old one; the update ends here: %v", n.Name, why)
}

// clusterSnapshot and clusterRevert are `snapshot` and `restore` of every machine, together:
// for trying something, or breaking it, and going back.
func clusterSnapshot(args []string) {
	name, rest := clusterArg(args)
	snap := time.Now().UTC().Format("20060102-150405")
	if len(rest) == 1 && !strings.HasPrefix(rest[0], "-") {
		snap = rest[0]
	} else {
		noMore(rest)
	}
	if !snapRE.MatchString(snap) {
		die("'%s' is not a snapshot name", snap)
	}
	s := mustCluster(name)
	lockCluster(name)
	members := cluster.Members(name, s.Workers)
	for _, n := range members {
		if _, taken := vardisk.Named(machineDir(n.Name)); taken[snap].Taken != "" {
			die("there is a snapshot '%s' already", snap)
		}
	}
	stopMachines(name, s)
	must(each(members, func(n cluster.Node) error { return self("snapshot", n.Name, snap) }))
	must(writeJSON(snapshotSpec(name, snap), s))
	say("snapshot '%s'; back to it: kaetzli cluster revert %s %s", snap, name, snap)
	unlock()
	clusterUp(name, clusterOptions{}, nil)
}

// snapshotSpec is the cluster.json a snapshot goes with: which workers and Kubernetes.
func snapshotSpec(name, snap string) string {
	return filepath.Join(clusterDir(name), "snapshot-"+snap+".json")
}

func clusterRevert(args []string) {
	if len(args) != 2 || !snapRE.MatchString(args[1]) {
		die("usage: kaetzli cluster revert NAME SNAPSHOT")
	}
	name, _ := clusterArg(args[:1])
	snap := args[1]
	s := mustCluster(name)
	var was spec
	if err := readJSON(snapshotSpec(name, snap), &was); err != nil {
		var have []string
		files, _ := filepath.Glob(snapshotSpec(name, "*"))
		for _, f := range files {
			have = append(have, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "snapshot-"), ".json"))
		}
		die("cluster '%s' has no snapshot '%s', only: %s", name, snap, orNone(strings.Join(have, " ")))
	}
	if was.Workers != s.Workers {
		die("the snapshot has %d workers and the cluster %d: kaetzli cluster up %s --workers %d first", was.Workers, s.Workers, name, was.Workers)
	}
	if was.Snapshot != "" && !contains(snapshot.Cached(cacheDir(), arch()), was.Snapshot) {
		haveSnapshot(was.Snapshot)
	}
	lockCluster(name)
	members := cluster.Members(name, s.Workers)
	for _, n := range members {
		if _, taken := vardisk.Named(machineDir(n.Name)); taken[snap].Taken == "" {
			die("%s was made after snapshot '%s'", n.Name, snap)
		}
	}
	for _, n := range members {
		// Whatever state it is in: it is given up.
		if isRunning(n.Name) {
			must(self("stop", n.Name, "--force"))
		}
		must(self("restore", n.Name, snap))
		file := filepath.Join(machineDir(n.Name), "config.json")
		var c config
		must(readJSON(file, &c))
		c.Pin, c.Exts = was.Snapshot, append([]string{was.Kubernetes}, was.Exts...)
		must(writeJSON(file, c))
	}
	// Ports, memory and autostart are the host's side, and stay as they are.
	s.Snapshot, s.Kubernetes, s.Exts, s.Addons, s.Disable = was.Snapshot, was.Kubernetes, was.Exts, was.Addons, was.Disable
	s.Dashboard = was.Dashboard
	s.save(name)
	say("cluster '%s' is as it was at '%s'", name, snap)
	unlock()
	clusterUp(name, clusterOptions{}, nil)
}
