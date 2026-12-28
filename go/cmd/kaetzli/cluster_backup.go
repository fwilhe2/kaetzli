package main

import (
	"archive/zip"
	"compress/flate"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/cluster"
)

// A backup is one zip file: what the cluster is (backup.json), its etcd and certificate
// authorities (control.tar), and for each node its volumes as two tars, a full one made while
// the apps run and then what had changed by the time they were paused. GNU tar's incremental
// format does that, and with it the pause is as long as copying the changes takes.
//
// A zip because it streams, member by member, with a checksum for each. It has the
// cluster's private keys and Secrets, so it is the user's alone (0600).

type backupInfo struct {
	Cluster    string   `json:"cluster"`
	Kubernetes string   `json:"kubernetes"`
	Taken      string   `json:"taken"`
	Nodes      []string `json:"nodes"`
	Spec       spec     `json:"spec"`
}

func backupDir() string { return filepath.Join(dataDir(), "backups") }

// backups are a cluster's in dir, oldest first. A cluster's name may begin with another's, so
// what follows has to be a time.
func backups(dir, name string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, name+"-*.zip"))
	var out []string
	for _, f := range files {
		at := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), name+"-"), ".zip")
		if _, err := time.Parse(backupTime, at); err == nil {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

const backupTime = "20060102-150405"

const (
	etcdCerts = "--endpoints=https://127.0.0.1:2379 --cacert=/etc/kubernetes/pki/etcd/ca.crt " +
		"--cert=/etc/kubernetes/pki/etcd/server.crt --key=/etc/kubernetes/pki/etcd/server.key"

	// etcd's directory is the host's, so the snapshot it writes there is on the machine.
	controlBackup = `
work=/var/lib/kaetzli-backup
trap 'rm -rf "$work" /var/lib/etcd/kaetzli-backup.db*' EXIT
rm -rf "$work"; mkdir -m 700 "$work"
etcd=$(crictl ps -q --name '^etcd$' --state running | head -n1)
[ -n "$etcd" ] || { echo "no etcd is running" >&2; exit 1; }
crictl exec "$etcd" etcdctl ` + etcdCerts + ` snapshot save /var/lib/etcd/kaetzli-backup.db </dev/null >&2
mv /var/lib/etcd/kaetzli-backup.db "$work/etcd.db"
mkdir -p "$work/pki/etcd"
cd /etc/kubernetes/pki
cp ca.crt ca.key sa.pub sa.key front-proxy-ca.crt front-proxy-ca.key "$work/pki/"
cp etcd/ca.crt etcd/ca.key "$work/pki/etcd/"
tar -C "$work" -cf - etcd.db pki
`

	tarVolumes = `tar -C ` + cluster.VolumeDir + ` --listed-incremental=/var/lib/kaetzli-backup.snar --numeric-owner \
    --xattrs --xattrs-include='*' --sparse -cf - . || [ $? -eq 1 ] # 1: a file changed meanwhile
`

	liveBackup = `mkdir -p ` + cluster.VolumeDir + `
rm -f /var/lib/kaetzli-backup.snar
` + tarVolumes

	// The containers with a volume mounted, a path below it included, frozen by their cgroups
	// while tar reads. Only pods': the host's own processes see the kubelet's mounts of them.
	pausedBackup = `
frozen=()
thaw() {
    local cg
    for cg in "${frozen[@]}"; do echo 0 > "$cg/cgroup.freeze" || true; done
    rm -f /var/lib/kaetzli-backup.snar
}
trap thaw EXIT
trap 'exit 1' HUP INT TERM PIPE
start=$(date +%s%N)
while read -r cg; do
    cg=/sys/fs/cgroup$cg
    [ -e "$cg/cgroup.freeze" ] || continue
    frozen+=("$cg")
    echo 1 > "$cg/cgroup.freeze" 2>/dev/null || true
done < <(grep -ls ' /lib/local-path-provisioner/' /proc/[0-9]*/mountinfo | while read -r f; do
    sed -n 's/^0:://p' "${f%mountinfo}cgroup" 2>/dev/null || true
done | grep '^/kubepods' | sort -u)
for cg in "${frozen[@]}"; do
    for _ in $(seq 100); do
        ! grep -qs '^frozen 0' "$cg/cgroup.events" || { sleep 0.1; continue; }
        break
    done
done
` + tarVolumes + `echo "paused ${#frozen[@]} $(( ($(date +%s%N) - start) / 1000000 ))" >&2
`
)

func clusterBackup(args []string) {
	name, rest := clusterArg(args)
	dir, keep := backupDir(), 0
	for i := 0; i < len(rest); i++ {
		switch {
		case rest[i] == "--to" && i+1 < len(rest):
			i++
			dir = rest[i]
		case rest[i] == "--keep" && i+1 < len(rest):
			i++
			n, err := strconv.Atoi(rest[i])
			if err != nil || n < 1 {
				die("--keep is how many backups to keep, at least 1: '%s'", rest[i])
			}
			keep = n
		default:
			die("usage: kaetzli cluster backup [NAME] [--to DIR] [--keep N]")
		}
	}
	s := mustCluster(name)
	if s.Bare {
		die("cluster '%s' was not made by this launcher (--bare): kaetzli cluster snapshot%s", name, clusterHint(name))
	}
	lockCluster(name)
	members := cluster.Members(name, s.Workers)
	for _, n := range members {
		if !isRunning(n.Name) {
			die("'%s' is not running, and a backup needs every node: kaetzli cluster up%s", n.Name, clusterHint(name))
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		die("%v", err)
	}
	now := time.Now().UTC()
	file := filepath.Join(dir, name+"-"+now.Format(backupTime)+".zip")
	info := backupInfo{Cluster: name, Kubernetes: clusterVersion(name), Taken: now.Format(time.RFC3339), Spec: s}
	for _, n := range members {
		info.Nodes = append(info.Nodes, n.Name)
	}
	tmp := file + ".tmp"
	if err := writeBackup(tmp, info, members); err != nil {
		_ = os.Remove(tmp)
		die("%v", err)
	}
	if err := os.Rename(tmp, file); err != nil {
		die("%v", err)
	}
	st, err := os.Stat(file)
	must(err)
	say("%s (%d MB). It has the cluster's keys and Secrets: keep it safe, and not only on this host", file, st.Size()>>20)
	if all := backups(dir, name); keep > 0 && len(all) > keep {
		for _, old := range all[:len(all)-keep] {
			must(os.Remove(old))
			say("removed %s", old)
		}
	}
}

func writeBackup(file string, info backupInfo, members []cluster.Node) (err error) {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	z := zip.NewWriter(f)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	w, err := z.Create("backup.json")
	if err != nil {
		return err
	}
	if _, err := w.Write(append(b, '\n')); err != nil {
		return err
	}
	say("etcd and the cluster's keys")
	if w, err = z.Create("control.tar"); err != nil {
		return err
	}
	if err := guest(members[0].Name, controlBackup, nil, w); err != nil {
		return err
	}
	for _, n := range members {
		if w, err = z.Create("volumes/" + n.Name + ".0.tar"); err != nil {
			return err
		}
		if err := guest(n.Name, liveBackup, nil, w); err != nil {
			return err
		}
		if w, err = z.Create("volumes/" + n.Name + ".1.tar"); err != nil {
			return err
		}
		said, err := guestSaying(n.Name, pausedBackup, w)
		if err != nil {
			return err
		}
		var containers, ms int
		if i := strings.LastIndex(said, "paused "); i >= 0 {
			_, _ = fmt.Sscanf(said[i:], "paused %d %d", &containers, &ms)
		}
		say("volumes of %s; %d containers paused for %.1f s", n.Name, containers, float64(ms)/1000)
	}
	if err := z.Close(); err != nil {
		return err
	}
	return f.Sync()
}

// archive is a backup being restored.
type archive struct {
	file string
	zip  *zip.ReadCloser
	info backupInfo
}

func clusterRestore(args []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		die("usage: kaetzli cluster restore FILE [OPTIONS of cluster up]")
	}
	z, err := zip.OpenReader(args[0])
	if err != nil {
		die("%s: %v", args[0], err)
	}
	a := &archive{file: args[0], zip: z}
	b, err := z.Open("backup.json")
	if err != nil {
		die("%s is not a cluster's backup: %v", args[0], err)
	}
	if err := json.NewDecoder(b).Decode(&a.info); err != nil {
		die("%s: %v", args[0], err)
	}
	name := a.info.Cluster
	if !clusterRE.MatchString(name) {
		die("%s: '%s' is not a cluster name", args[0], name)
	}
	if _, ok := readSpec(name); ok {
		// Its nodes and volumes have its name in them, so it cannot be restored beside it.
		die("there is a cluster '%s'; to replace it with the backup, delete it first: kaetzli cluster rm %s", name, name)
	}
	say("cluster '%s' as of %s, Kubernetes %s", name, a.info.Taken, a.info.Kubernetes)
	o := parseClusterOptions(args[1:])
	if a.info.Spec.Image != "" && o.image == "" && o.snapshot == "" {
		o.snapshot = "latest" // it was a local build's, which is not in the backup
	}
	clusterUp(name, o, a)
}

func (a *archive) member(name string) io.ReadCloser {
	r, err := a.zip.Open(name)
	if err != nil {
		die("%s: %v", a.file, err)
	}
	return r
}

// restoreControl puts etcd's data and the certificate authorities where kubeadm init will
// find them, on a control plane that has never been one.
func (a *archive) restoreControl(name, version string) {
	was, err := cluster.Minor(a.info.Kubernetes)
	must(err)
	is, err := cluster.Minor(version)
	must(err)
	if is < was || is > was+1 {
		die("the backup is of Kubernetes %s, and this image has %s: at most one minor newer (--snapshot, --image)", a.info.Kubernetes, version)
	}
	say("restoring etcd and the cluster's keys")
	n := cluster.ControlNode(name)
	r := a.member("control.tar")
	defer r.Close()
	// etcd's own tool, from the image kubeadm is about to run. The single member is made
	// anew, with the address the machine has.
	must(guest(n.Name, `
work=/var/lib/kaetzli-restore
trap 'rm -rf "$work"' EXIT
rm -rf "$work" /var/lib/etcd; mkdir -m 700 "$work"
tar -C "$work" -xf -
mkdir -p /etc/kubernetes/
cp -a "$work/pki" /etc/kubernetes/
chown -R 0:0 /etc/kubernetes/pki
image=$(kubeadm config images list --config /run/kubeadm.yaml 2>/dev/null </dev/null | grep '/etcd:')
crictl pull "$image" >&2
ctr -n k8s.io run --rm --runc-binary /usr/bin/crun --mount type=bind,src="$work",dst=/work,options=rbind:rw \
    "$image" kaetzli-restore etcdutl snapshot restore /work/etcd.db --data-dir /work/etcd \
    --name `+n.Name+` --initial-cluster `+n.Name+`=https://`+n.Address+`:2380 \
    --initial-advertise-peer-urls https://`+n.Address+`:2380 </dev/null >&2
chmod 700 "$work/etcd"
mv "$work/etcd" /var/lib/etcd
`, r, nil))
	must(a.restoreVolumes(n.Name))
}

// restoreVolumes unpacks a node's volumes before it joins, so no pod starts without them. A
// worker the backup does not know has none.
func (a *archive) restoreVolumes(node string) error {
	if !contains(a.info.Nodes, node) {
		return nil
	}
	say("restoring the volumes of %s", node)
	for _, part := range []string{".0.tar", ".1.tar"} {
		r := a.member("volumes/" + node + part)
		err := guest(node, "mkdir -p "+cluster.VolumeDir+"\ntar -C "+cluster.VolumeDir+
			" --listed-incremental=/dev/null --numeric-owner --xattrs --xattrs-include='*' -xpf -", r, nil)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
