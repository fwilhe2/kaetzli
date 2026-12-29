// kaetzli starts and manages kaetzli virtual machines without a checkout of the
// repository: one file, and qemu (docs/proposals/launcher.md). A checkout runs its own as
// go run ./go/cmd/kaetzli. The commands are in usage, below.
//
// A machine is a directory under the platform's data directory: its /var disk and machine
// ID, an ssh key made once, its remembered options and this boot's console log. Images are
// snapshots, cached once each, verified against SHA256SUMS before anything boots them.
//
// Updates roll back (go/internal/rollout): a machine remembers the last snapshot it came
// up on, and one that does not come up (no ssh before the timeout, or qemu exits) is
// marked bad for that machine and the machine is started again on the last good one.
// `update` keeps the newest two and whatever a machine needs; `rollback` pins the one
// before. /var goes along (go/internal/vardisk): it is copied before a start on another
// image, put back when that image does not come up, and by `rollback --var`.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/attest"
	"github.com/fwilhe2/kaetzli/go/internal/cluster"
	"github.com/fwilhe2/kaetzli/go/internal/qemu"
	"github.com/fwilhe2/kaetzli/go/internal/rollout"
	"github.com/fwilhe2/kaetzli/go/internal/snapshot"
	"github.com/fwilhe2/kaetzli/go/internal/vardisk"
)

// Set at build time (-ldflags -X main.version=...), to the snapshot it is released with.
var version = "dev"

const defaultName = "kaetzli"

var (
	nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)  // a machine: its hostname
	extRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`) // an extension: kubernetes-1.37
)

type config struct {
	Arch          string        `json:"arch"`
	Exts          []string      `json:"exts"`
	Mem           string        `json:"mem"`
	CPUs          string        `json:"cpus"`
	Image         string        `json:"image"`                 // "" for snapshots, else a directory
	SecureBoot    bool          `json:"secure_boot,omitempty"` // the UKI, its digest alone in db (secureboot.go)
	NTP           string        `json:"ntp,omitempty"`         // time servers, "none", or "" for the default (ntp.go)
	Health        string        `json:"health,omitempty"`      // a command that has to pass in the guest (health.go)
	rollout.State               // which snapshot: pinned, last good, failed here
	Var           vardisk.State `json:"var"`                   // which image /var is from, and whether there is a copy
	AutoUpdate    bool          `json:"auto_update,omitempty"` // restarted on a new snapshot (auto_update.go)
	Ephemeral     bool          `json:"ephemeral,omitempty"`   // of run --rm
	Cluster       *cluster.Node `json:"cluster,omitempty"`     // the cluster it is a machine of (cluster.go)
}

type ports struct {
	SSH     int    `json:"ssh"`
	Console string `json:"console_sock"` // Unix sockets, in runDir
	QMP     string `json:"qmp_sock"`
	Image   string `json:"image"` // what this boot booted
}

func die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", a...)
	os.Exit(1)
}

func say(format string, a ...any) { fmt.Printf(">> "+format+"\n", a...) }

func arch() string { return checkArch(runtime.GOARCH) }

func checkArch(a string) string {
	if a != "amd64" && a != "arm64" {
		die("unsupported architecture %s (amd64 or arm64)", a)
	}
	return a
}

// dataDir is where machines live: XDG's data directory on Linux, the platform's
// configuration directory elsewhere (~/Library/Application Support, %AppData%).
func dataDir() string {
	if d := os.Getenv("KAETZLI_HOME"); d != "" {
		return d
	}
	if runtime.GOOS == "linux" {
		if d := os.Getenv("XDG_DATA_HOME"); d != "" {
			return filepath.Join(d, "kaetzli")
		}
		h, err := os.UserHomeDir()
		if err != nil {
			die("%v", err)
		}
		return filepath.Join(h, ".local", "share", "kaetzli")
	}
	d, err := os.UserConfigDir()
	if err != nil {
		die("%v", err)
	}
	return filepath.Join(d, "kaetzli")
}

func cacheDir() string {
	if d := os.Getenv("KAETZLI_CACHE"); d != "" {
		return d
	}
	d, err := os.UserCacheDir()
	if err != nil {
		die("%v", err)
	}
	return filepath.Join(d, "kaetzli", "snapshots")
}

func releases() *snapshot.Client {
	if u := os.Getenv("KAETZLI_RELEASES"); u != "" {
		if strings.HasPrefix(u, "file:") && !strings.HasPrefix(u, "file:///") {
			die("KAETZLI_RELEASES=%s: a directory is file:///absolute/path", u)
		}
		return snapshot.New(u)
	}
	return snapshot.New(snapshot.Releases)
}

func machineDir(name string) string { return filepath.Join(dataDir(), "machines", name) }

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func exists(name string) bool {
	_, err := os.Stat(filepath.Join(machineDir(name), "config.json"))
	return err == nil
}

// parseSize reads 8G, 512M, 2048K or bytes.
func parseSize(s string) (int64, error) {
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "T"):
		mult, s = 1<<40, strings.TrimSuffix(s, "T")
	case strings.HasSuffix(s, "G"):
		mult, s = 1<<30, strings.TrimSuffix(s, "G")
	case strings.HasSuffix(s, "M"):
		mult, s = 1<<20, strings.TrimSuffix(s, "M")
	case strings.HasSuffix(s, "K"):
		mult, s = 1<<10, strings.TrimSuffix(s, "K")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("not a size: %q", s)
	}
	return n * mult, nil
}

func freePort() int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		die("no free port on 127.0.0.1: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// image is the directory a machine boots and, for a snapshot, its name: the one
// rollout.Choose picks from the cache (fetching the newest when there is none yet, and a
// pin that is not cached), or the directory it was given.
func image(c config) (string, string) {
	if c.Image != "" {
		return c.Image, ""
	}
	if c.Pin != "" && !contains(snapshot.Cached(cacheDir(), c.Arch), c.Pin) {
		say("fetching snapshot %s (%s)", c.Pin, c.Arch)
		if _, err := releases().Fetch(cacheDir(), c.Pin, c.Arch, os.Stdout); err != nil {
			die("%v", err)
		}
	}
	cached := snapshot.Cached(cacheDir(), c.Arch)
	latest, err := releases().Latest()
	if err == nil && latest != "" && (len(cached) == 0 || latest > cached[0]) {
		if c.Cluster != nil {
			// Its snapshot is the cluster's: kaetzli cluster update.
		} else if len(cached) > 0 {
			say("snapshot %s is newer than %s: `kaetzli update` fetches it", latest, cached[0])
		} else {
			say("fetching snapshot %s (%s)", latest, c.Arch)
			if _, ferr := releases().Fetch(cacheDir(), latest, c.Arch, os.Stdout); ferr != nil {
				die("%v", ferr)
			}
			cached = snapshot.Cached(cacheDir(), c.Arch)
		}
	}
	if len(cached) == 0 {
		if err != nil {
			die("no snapshot cached, and the releases cannot be reached: %v", err)
		}
		die("no snapshot is published yet; boot a local build with --image DIR")
	}
	name, cerr := rollout.Choose(cached, c.State)
	if cerr != nil {
		die("%v", cerr)
	}
	return snapDir(name, c.Arch), name
}

func snapDir(name, arch string) string { return filepath.Join(cacheDir(), name+"-"+arch) }

// sshConfig is the machine's ssh_config, as kaetzli.qemu writes it.
func sshConfig(dir string, port int) error {
	key, _ := filepath.Abs(filepath.Join(dir, "ssh", "id_ed25519"))
	cfg := fmt.Sprintf("Host kaetzli\n    HostName 127.0.0.1\n    Port %d\n    User root\n"+
		"    IdentityFile \"%s\"\n    IdentitiesOnly yes\n    BatchMode yes\n    StrictHostKeyChecking no\n"+
		"    UserKnownHostsFile /dev/null\n    LogLevel ERROR\n", port, key)
	return os.WriteFile(filepath.Join(dir, "ssh", "config"), []byte(cfg), 0o600)
}

// sshConfigFor is a machine's ssh_config. A cluster's nodes have no port on the host: the way
// to them is through the router, by its own ssh_config, which has this boot's port.
func sshConfigFor(dir string, c config, port int) error {
	if c.Cluster == nil || c.Cluster.Role == cluster.Router {
		return sshConfig(dir, port)
	}
	if err := sshConfig(dir, 22); err != nil {
		return err
	}
	file := filepath.Join(dir, "ssh", "config")
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	router, _ := filepath.Abs(filepath.Join(machineDir(cluster.RouterNode(c.Cluster.Cluster).Name), "ssh", "config"))
	proxy := fmt.Sprintf("    HostName %s\n    ProxyCommand ssh -F \"%s\" -W [%%h]:%%p kaetzli\n",
		c.Cluster.Address, strings.ReplaceAll(router, "%", "%%"))
	return os.WriteFile(file, []byte(strings.Replace(string(b), "    HostName 127.0.0.1\n", proxy, 1)), 0o600)
}

// machine is the qemu machine for a start; the ports are this boot's.
func machine(name string, c config, img string, p ports) qemu.Machine {
	dir, _ := filepath.Abs(machineDir(name))
	pubFile := filepath.Join(dir, "ssh", "id_ed25519.pub")
	pub, err := os.ReadFile(pubFile)
	if err != nil {
		die("%v", err)
	}
	disk := filepath.Join(dir, "var.img")
	if !isFile(disk) {
		disk = "" // run --rm: /var in RAM
	}
	m := qemu.Machine{
		Arch: c.Arch, Accel: accel(c.Arch), Mem: c.Mem, CPUs: c.CPUs,
		Kernel: filepath.Join(img, "bzImage"), Rootfs: filepath.Join(img, "rootfs.erofs"),
		Cmdline: filepath.Join(img, "rootfs.cmdline"), Init: systemd,
		VarDisk: disk, Sysexts: c.Exts, ExtDir: img,
		SSHPort: p.SSH, PubKey: pub, PubKeyFile: pubFile, Hostname: name, Reboot: true,
	}
	if c.Cluster != nil {
		if err := attach(&m, *c.Cluster); err != nil {
			die("%v", err)
		}
	}
	return m
}

// display replaces -nographic: the console is a socket that logs everything to console.log,
// and `kaetzli console` attaches to it.
func display(socket, log string) []string {
	return []string{
		"-display", "none", "-monitor", "none",
		"-chardev", fmt.Sprintf("socket,id=con,path=%s,server=on,wait=off,logfile=%s", socket, log),
		"-serial", "chardev:con",
	}
}

func qmpArgs(socket string) []string {
	return []string{"-qmp", fmt.Sprintf("unix:%s,server=on,wait=off", socket)}
}

func sshTo(dir, login string, args ...string) *exec.Cmd {
	cmd := exec.Command("ssh", append([]string{"-F", filepath.Join(dir, "ssh", "config"), "-o", "ConnectTimeout=20",
		"-l", login, "kaetzli"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}

// imageID names an image for vardisk: the snapshot, or for a directory a digest of what
// identifies its root and extensions, their dm-verity hashes.
func imageID(img, snap string) string {
	if snap != "" {
		return snap
	}
	files := []string{filepath.Join(img, "rootfs.cmdline")}
	for _, d := range []string{"extensions", "confexts"} {
		more, _ := filepath.Glob(filepath.Join(img, d, "*.dm-verity")) // sorted
		files = append(files, more...)
	}
	h := sha256.New()
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			die("%v", err)
		}
		rel, _ := filepath.Rel(img, f)
		fmt.Fprintf(h, "%s %d\n", rel, len(b))
		h.Write(b)
	}
	return fmt.Sprintf("build:%x", h.Sum(nil))
}

// short is an imageID to show: a snapshot's name, or the start of a build's digest.
func short(id string) string {
	if d, ok := strings.CutPrefix(id, "build:"); ok && len(d) > 12 {
		return "build " + d[:12]
	}
	return id
}

// kernel is the one that goes with the image in dir. A checkout's build has it outside
// output/, in the merged tree.
func kernel(dir string) string {
	if k := filepath.Join(dir, "bzImage"); isFile(k) {
		return k
	}
	return filepath.Join(filepath.Dir(dir), "rootfs", "boot", "bzImage")
}

// bootable says whether dir, a copy syncImage made, has everything a boot with exts needs.
func bootable(dir string, exts []string) bool {
	files := []string{"rootfs.erofs", "rootfs.cmdline", "bzImage"}
	for _, e := range exts {
		files = append(files, "extensions/"+e+".raw")
	}
	for _, f := range files {
		if !isFile(filepath.Join(dir, f)) {
			return false
		}
	}
	return true
}

// syncImage makes dst a copy of the bootable files of src, copying only what changed
// (by size and modification time) and dropping what src no longer has.
func syncImage(src, dst string) error {
	want := map[string]string{"bzImage": kernel(src)}
	for _, f := range []string{"rootfs.erofs", "rootfs.cmdline"} {
		want[f] = filepath.Join(src, f)
	}
	if f := filepath.Join(src, "kaetzli.efi"); isFile(f) {
		want["kaetzli.efi"] = f // the unsigned UKI, for --secure-boot
	}
	for _, d := range []string{"extensions", "confexts"} {
		entries, _ := os.ReadDir(filepath.Join(src, d))
		for _, e := range entries {
			if e.Type().IsRegular() {
				want[d+"/"+e.Name()] = filepath.Join(src, d, e.Name())
			}
		}
	}
	for f, from := range want {
		s, err := os.Stat(from)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, f)
		if d, err := os.Stat(target); err == nil && d.Size() == s.Size() && d.ModTime().Equal(s.ModTime()) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := copyFile(from, target+".tmp"); err != nil {
			return err
		}
		if err := os.Chtimes(target+".tmp", s.ModTime(), s.ModTime()); err != nil {
			return err
		}
		if err := os.Rename(target+".tmp", target); err != nil {
			return err
		}
	}
	for _, d := range []string{"extensions", "confexts"} {
		entries, _ := os.ReadDir(filepath.Join(dst, d))
		for _, e := range entries {
			if want[d+"/"+e.Name()] == "" {
				_ = os.Remove(filepath.Join(dst, d, e.Name()))
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func create(name string, o options) {
	if !nameRE.MatchString(name) {
		die("'%s' is not a machine name (letters, digits and -)", name)
	}
	size := o.size
	if size == "" && !o.rm {
		size = "8G"
	}
	n := int64(0)
	if size != "" {
		var err error
		if n, err = parseSize(size); err != nil {
			die("--size: %v", err)
		}
	}
	a := o.arch
	if a == "" {
		a = arch()
	}
	dir := machineDir(name)
	if err := os.MkdirAll(filepath.Join(dir, "ssh"), 0o700); err != nil {
		die("%v", err)
	}
	if size != "" {
		f, err := os.Create(filepath.Join(dir, "var.img"))
		if err != nil {
			die("%v", err)
		}
		if err := f.Truncate(n); err != nil {
			die("%v", err)
		}
		f.Close()
	}
	id := make([]byte, 16)
	if r, err := os.Open("/dev/urandom"); err == nil {
		_, _ = io.ReadFull(r, id)
		r.Close()
	}
	_ = os.WriteFile(filepath.Join(dir, "var.img.machine-id"), []byte(fmt.Sprintf("%x", id)), 0o644)
	host, _ := os.Hostname()
	keygen := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f",
		filepath.Join(dir, "ssh", "id_ed25519"), "-C", "kaetzli-"+name+"@"+host)
	keygen.Stderr = os.Stderr
	if err := keygen.Run(); err != nil {
		os.RemoveAll(dir)
		die("ssh-keygen: %v (install an OpenSSH client)", err)
	}
	if err := writeJSON(filepath.Join(dir, "config.json"), config{Arch: a, Mem: "2048", CPUs: "2", Ephemeral: o.rm}); err != nil {
		die("%v", err)
	}
	if !o.rm {
		say("created '%s' (/var: %s, sparse) in %s", name, size, dir)
	}
}

func cmdStop(args []string) {
	force := false
	var rest []string
	for _, a := range args {
		if a == "--force" {
			force = true
		} else {
			rest = append(rest, a)
		}
	}
	name, extra := nameArg(rest)
	if len(extra) > 0 {
		die("unknown option '%s'", extra[0])
	}
	dir := machineDir(name)
	mustExist(name)
	pid, ok := running(dir)
	if !ok {
		say("'%s' is not running", name)
		return
	}
	if !force {
		say("powering off '%s'", name)
		off := sshTo(dir, "root", "systemctl", "poweroff")
		off.Stdin, off.Stdout, off.Stderr = nil, nil, nil
		if off.Run() != nil {
			var p ports
			_ = readJSON(filepath.Join(dir, "ports.json"), &p)
			qmp(p.QMP, "system_powerdown")
		}
		until := time.Now().Add(90 * time.Second)
		for alive(pid) && time.Now().Before(until) {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if alive(pid) {
		if !force {
			fmt.Fprintf(os.Stderr, "warning: '%s' did not power off in 90s; killing qemu\n", name)
		}
		kill(pid)
		for alive(pid) {
			time.Sleep(200 * time.Millisecond)
		}
		gone(dir)
		say("'%s' killed; ext4's journal puts /var right at the next boot", name)
		return
	}
	gone(dir)
	say("'%s' stopped", name)
}

// qmp sends one command to qemu's monitor, after the handshake it requires.
func qmp(socket, command string) {
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)
	_, _ = r.ReadString('\n') // the greeting
	fmt.Fprintf(conn, "{\"execute\":\"qmp_capabilities\"}\n")
	_, _ = r.ReadString('\n')
	fmt.Fprintf(conn, "{\"execute\":%q}\n", command)
	_, _ = r.ReadString('\n')
}

func cmdSSH(args []string) {
	login := "user"
	if len(args) > 0 && args[0] == "--root" {
		login, args = "root", args[1:]
	}
	name := defaultName
	if len(args) > 0 && exists(args[0]) {
		name, args = args[0], args[1:]
	}
	if len(args) > 0 && args[0] == "--root" {
		login, args = "root", args[1:]
	}
	dir := machineDir(name)
	mustExist(name)
	if _, ok := running(dir); !ok {
		die("'%s' is not running (kaetzli start%s)", name, hint(name))
	}
	cmd := sshTo(dir, login, args...)
	if err := cmd.Run(); err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) {
			os.Exit(e.ExitCode())
		}
		die("ssh: %v", err)
	}
}

func cmdConsole(args []string) {
	name, extra := nameArg(args)
	if len(extra) > 0 {
		die("unknown option '%s'", extra[0])
	}
	dir := machineDir(name)
	mustExist(name)
	if _, ok := running(dir); !ok {
		die("'%s' is not running (kaetzli start%s)", name, hint(name))
	}
	var p ports
	if err := readJSON(filepath.Join(dir, "ports.json"), &p); err != nil {
		die("%v", err)
	}
	if p.Console == "" {
		die("'%s' runs in the foreground; its console is that terminal", name)
	}
	conn, err := net.Dial("unix", p.Console)
	if err != nil {
		die("the console: %v", err)
	}
	defer conn.Close()
	fmt.Println(">> the console of '" + name + "' (Ctrl-] to leave); press Enter for a prompt")
	restore := rawTerminal()
	defer restore()
	done := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(done) }) }
	go func() { _, _ = io.Copy(os.Stdout, conn); finish() }()
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				finish()
				return
			}
			if i := strings.IndexByte(string(buf[:n]), 0x1d); i >= 0 {
				_, _ = conn.Write(buf[:i])
				conn.Close()
				return
			}
			if _, err := conn.Write(buf[:n]); err != nil {
				return
			}
		}
	}()
	<-done
	restore()
	fmt.Println()
}

func cmdList() {
	entries, _ := os.ReadDir(filepath.Join(dataDir(), "machines"))
	var names []string
	for _, e := range entries {
		if exists(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		fmt.Println("no machines yet: kaetzli start")
		return
	}
	fmt.Printf("%-16s %-8s %-6s %-28s %s\n", "NAME", "STATE", "SSH", "IMAGE", "EXTENSIONS")
	for _, n := range names {
		dir := machineDir(n)
		var c config
		var p ports
		_ = readJSON(filepath.Join(dir, "config.json"), &c)
		state, port, img := "stopped", "-", describe(c.Image)
		if _, ok := running(dir); ok {
			_ = readJSON(filepath.Join(dir, "ports.json"), &p)
			state = "running"
			if p.SSH != 0 {
				port = strconv.Itoa(p.SSH)
			}
			if c.Image == "" {
				img = describe(p.Image)
			}
		}
		fmt.Printf("%-16s %-8s %-6s %-28s %s\n", n, state, port, img, orNone(strings.Join(c.Exts, ",")))
	}
	warnAutoUpdate()
}

func cmdInfo(args []string) {
	name, _ := nameArg(args)
	mustExist(name)
	dir := machineDir(name)
	var c config
	_ = readJSON(filepath.Join(dir, "config.json"), &c)
	fmt.Printf("machine     %s (%s)\n", name, dir)
	fmt.Printf("arch        %s, %s MB, %s CPUs\n", c.Arch, c.Mem, c.CPUs)
	fmt.Printf("extensions  %s\n", orNone(strings.Join(c.Exts, " ")))
	if c.SecureBoot {
		fmt.Printf("secure boot on: the firmware boots only this start's UKI (its digest in db)\n")
	}
	if c.Health != "" {
		fmt.Printf("health      %s\n", c.Health)
	}
	if c.AutoUpdate {
		fmt.Printf("auto-update every day, %s\n", readSchedule().Window)
	}
	if pid, ok := running(dir); ok {
		var p ports
		_ = readJSON(filepath.Join(dir, "ports.json"), &p)
		fmt.Printf("state       running (pid %d), ssh 127.0.0.1:%d\n", pid, p.SSH)
		fmt.Printf("image       %s\n", describe(p.Image))
	} else {
		fmt.Printf("state       stopped\n")
		fmt.Printf("image       %s\n", describe(c.Image))
	}
	if st, err := os.Stat(filepath.Join(dir, "var.img")); err == nil {
		fmt.Printf("/var        %d MiB on this host, of %d MiB\n", allocated(st)>>20, st.Size()>>20)
	}
	if i, ok := vardisk.Read(dir); ok {
		fmt.Printf("/var copy   as %s left it, taken %s (%s)\n", short(i.Image), i.Taken, c.putBack(name))
	}
	names, infos := vardisk.Named(dir)
	for _, n := range names {
		fmt.Printf("snapshot    %s, taken %s\n", n, infos[n].Taken)
	}
	if c.Image == "" {
		if cached := snapshot.Cached(cacheDir(), c.Arch); len(cached) > 0 {
			fmt.Printf("newest      %s, cached\n", cached[0])
		}
		if c.Pin != "" {
			fmt.Printf("pinned to   %s (kaetzli start%s --snapshot latest unpins)\n", c.Pin, hint(name))
		}
		if c.Good != "" {
			fmt.Printf("last good   %s\n", c.Good)
		}
		if len(c.Bad) > 0 {
			fmt.Printf("failed here %s (skipped)\n", strings.Join(c.Bad, " "))
		}
	}
}

// cmdMirror copies a snapshot, attestation included, into a directory for hosts without
// internet access, which read it with KAETZLI_RELEASES=file:///DIR.
func cmdMirror(args []string) {
	const use = "usage: kaetzli mirror DIR [SNAPSHOT] [--arch amd64|arm64]"
	a := arch()
	var rest []string
	for ; len(args) > 0; args = args[1:] {
		switch {
		case args[0] == "--arch" && len(args) > 1:
			a = checkArch(args[1])
			args = args[1:]
		case strings.HasPrefix(args[0], "-"):
			die(use)
		default:
			rest = append(rest, args[0])
		}
	}
	if len(rest) < 1 || len(rest) > 2 {
		die(use)
	}
	dir, err := filepath.Abs(rest[0])
	if err != nil {
		die("%v", err)
	}
	name := ""
	if len(rest) == 2 {
		name = rest[1]
	} else if name, err = releases().Latest(); err != nil {
		die("the releases cannot be reached: %v", err)
	} else if name == "" {
		die("no snapshot is published yet")
	}
	say("mirroring snapshot %s (%s) into %s", name, a, dir)
	if err := releases().Mirror(dir, name, a, os.Stdout); err != nil {
		die("%v", err)
	}
	say("verified; on the other side, with the path it has there:")
	say("KAETZLI_RELEASES='%s' kaetzli update", (&url.URL{Scheme: "file", Path: dir}).String())
}

func cmdUpdate(args []string) {
	minAge, a, from := "", arch(), releases()
	for len(args) > 0 {
		if args[0] == "--no-attest" {
			if from.Repo != "" {
				die("--no-attest is only for a mirror (KAETZLI_RELEASES)")
			}
			from.Attest = nil
			args = args[1:]
			continue
		}
		switch {
		case len(args) > 1 && args[0] == "--min-age":
			minAge = args[1]
		case len(args) > 1 && args[0] == "--arch":
			a = checkArch(args[1])
		default:
			die("usage: kaetzli update [--min-age 3d] [--arch amd64|arm64] [--no-attest]")
		}
		args = args[2:]
	}
	latest, what := "", "the newest"
	var err error
	if minAge == "" {
		if latest, err = from.Latest(); err != nil {
			die("the releases cannot be reached: %v", err)
		}
		if latest == "" {
			die("no snapshot is published yet")
		}
	} else {
		age, err := rollout.ParseAge(minAge)
		if err != nil {
			die("--min-age: %v", err)
		}
		names, err := from.Names(attest.API)
		if err != nil {
			die("the releases cannot be listed: %v", err)
		}
		if latest = rollout.NewestOlder(names, time.Now(), age); latest == "" {
			die("no published snapshot is %s old", minAge)
		}
		what = "the newest at least " + minAge + " old"
	}
	cached := snapshot.Cached(cacheDir(), a)
	if len(cached) > 0 && cached[0] > latest {
		say("snapshot %s is %s, but %s is cached already and is what machines boot", latest, what, cached[0])
	} else if len(cached) > 0 && cached[0] == latest {
		say("snapshot %s is %s, and cached", latest, what)
	} else {
		say("fetching snapshot %s (%s)", latest, a)
		if _, err := from.Fetch(cacheDir(), latest, a, os.Stdout); err != nil {
			die("%v", err)
		}
		say("verified and cached; a machine boots it at its next start (kaetzli restart),")
		say("and goes back to the snapshot it last came up on if this one does not come up")
	}
	pruneSnapshots(a)
}

// pruneSnapshots removes from the cache what no machine needs.
func pruneSnapshots(a string) {
	// Older snapshots go, but for the one before the newest (a way back), and any a machine
	// is pinned to, last came up on, has a copy of /var from, or is running now (rollout.Keep).
	var states []rollout.State
	var inUse []string
	entries, _ := os.ReadDir(filepath.Join(dataDir(), "machines"))
	for _, e := range entries {
		dir := machineDir(e.Name())
		var c config
		if readJSON(filepath.Join(dir, "config.json"), &c) == nil && c.Arch == a {
			states = append(states, c.State)
		}
		var p ports
		if _, ok := running(dir); ok && readJSON(filepath.Join(dir, "ports.json"), &p) == nil {
			inUse = append(inUse, strings.TrimSuffix(filepath.Base(p.Image), "-"+a))
		}
		if i, ok := vardisk.Read(dir); ok {
			inUse = append(inUse, i.Image) // what rollback --var goes back to
		}
	}
	saved, _ := filepath.Glob(filepath.Join(dataDir(), "clusters", "*", "snapshot-*.json"))
	for _, f := range saved {
		var s spec
		if readJSON(f, &s) == nil && s.Snapshot != "" {
			inUse = append(inUse, s.Snapshot) // what cluster revert goes back to
		}
	}
	cached := snapshot.Cached(cacheDir(), a)
	keep := rollout.Keep(cached, states, inUse)
	for _, old := range cached {
		if !contains(keep, old) {
			_ = os.RemoveAll(snapDir(old, a))
			say("removed snapshot %s from the cache", old)
		}
	}
}

// cmdRollback pins a machine to the cached snapshot before the one it boots now, or with
// --var to the one its copy of /var is from, which it puts back.
func cmdRollback(args []string) {
	withVar := false
	var rest []string
	for _, a := range args {
		if a == "--var" {
			withVar = true
		} else {
			rest = append(rest, a)
		}
	}
	name, extra := nameArg(rest)
	if len(extra) > 0 {
		die("unknown option '%s'", extra[0])
	}
	mustExist(name)
	mustLock(name)
	dir := machineDir(name)
	var c config
	if err := readJSON(filepath.Join(dir, "config.json"), &c); err != nil {
		die("%v", err)
	}
	if c.Image != "" {
		die("'%s' boots %s, not a snapshot (/var from before its last update: kaetzli restore %s)", name, c.Image, name)
	}
	cached := snapshot.Cached(cacheDir(), c.Arch)
	current, err := rollout.Choose(cached, c.State)
	if err != nil {
		die("%v", err)
	}
	saved, haveCopy := vardisk.Read(dir)
	if withVar {
		rollbackVar(name, dir, c, cached, saved, haveCopy)
		return
	}
	prev := rollout.Previous(cached, current)
	if prev == "" {
		die("'%s' boots %s and no older snapshot is cached", name, current)
	}
	c.Pin = prev
	if err := writeJSON(filepath.Join(dir, "config.json"), c); err != nil {
		die("%v", err)
	}
	say("'%s' is pinned to snapshot %s (was %s); it boots it at its next start", name, prev, current)
	if haveCopy && saved.Image == prev {
		say("/var stays as it is; kaetzli rollback%s --var also puts back the copy from %s", hint(name), saved.Taken)
	}
	if _, ok := running(dir); ok {
		say("it is running now: kaetzli restart%s", hint(name))
	}
	say("back to the newest: kaetzli start%s --snapshot latest", hint(name))
}

func rollbackVar(name, dir string, c config, cached []string, saved vardisk.Info, haveCopy bool) {
	if !haveCopy {
		die("'%s' has no copy of /var from before an update", name)
	}
	if !contains(cached, saved.Image) {
		die("the copy of /var is %s's, which is not a cached snapshot", short(saved.Image))
	}
	if _, ok := running(dir); ok {
		die("'%s' is running (kaetzli stop%s)", name, hint(name))
	}
	if _, err := vardisk.Restore(dir); err != nil {
		die("%v", err)
	}
	c.Pin, c.Var = saved.Image, vardisk.State{Image: saved.Image}
	if err := writeJSON(filepath.Join(dir, "config.json"), c); err != nil {
		die("%v", err)
	}
	say("'%s' is pinned to snapshot %s, with /var as it was at %s", name, saved.Image, saved.Taken)
	say("the /var it had is %s; back to the newest: kaetzli start%s --snapshot latest",
		filepath.Join(dir, "var.img.replaced"), hint(name))
}

func cmdRm(args []string) {
	yes := false
	var rest []string
	for _, a := range args {
		if a == "--yes" || a == "-y" {
			yes = true
		} else {
			rest = append(rest, a)
		}
	}
	name, rest := nameArg(rest)
	if len(rest) > 1 || (len(rest) == 1 && strings.HasPrefix(rest[0], "-")) {
		die("usage: kaetzli rm [NAME [SNAPSHOT]] [--yes]")
	}
	if len(rest) == 1 {
		mustExist(name)
		if err := vardisk.Delete(machineDir(name), rest[0]); err != nil {
			die("%v", err)
		}
		say("deleted snapshot '%s' of '%s'", rest[0], name)
		return
	}
	mustExist(name)
	var c config
	if readJSON(filepath.Join(machineDir(name), "config.json"), &c) == nil && c.Cluster != nil {
		die("'%s' is a machine of cluster '%s': kaetzli cluster up %s --workers N removes workers, kaetzli cluster rm all of it",
			name, c.Cluster.Cluster, c.Cluster.Cluster)
	}
	dir, _ := stopped(name)
	if !yes {
		fmt.Printf("delete '%s', its /var disk and its snapshots? [y/N] ", name)
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if !strings.HasPrefix(strings.ToLower(answer), "y") {
			fmt.Println("kept")
			return
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		die("%v", err)
	}
	settleSchedule()
	say("deleted '%s'", name)
}

// cmdPrintArgv prints, as JSON, the command line start would run for the settings given:
// python/tests/test_launcher.py holds it to kaetzli.qemu's for the same machine.
func cmdPrintArgv(args []string) {
	var m qemu.Machine
	m.Mem, m.CPUs, m.Init, m.Reboot = "2048", "2", systemd, true
	m.Arch = arch()
	console, qmpSocket, log := "", "", ""
	for i := 0; i+1 < len(args); i += 2 {
		k, v := args[i], args[i+1]
		switch k {
		case "--arch":
			m.Arch = v
		case "--accel":
			m.Accel = v
		case "--mem":
			m.Mem = v
		case "--cpus":
			m.CPUs = v
		case "--image":
			m.Kernel, m.Rootfs = filepath.Join(v, "bzImage"), filepath.Join(v, "rootfs.erofs")
			m.Cmdline, m.ExtDir = filepath.Join(v, "rootfs.cmdline"), v
		case "--var":
			m.VarDisk = v
		case "--ext":
			m.Sysexts = append(m.Sysexts, v)
		case "--ssh-port":
			m.SSHPort, _ = strconv.Atoi(v)
		case "--pubkey":
			b, err := os.ReadFile(v)
			if err != nil {
				die("%v", err)
			}
			m.PubKey, m.PubKeyFile = b, v
		case "--secureboot":
			m.SecureBoot = &qemu.SecureBoot{UKI: filepath.Join(v, "kaetzli.efi"),
				Code: filepath.Join(v, "ovmf-code.fd"), Vars: filepath.Join(v, "ovmf-vars.fd")}
		case "--hostname":
			m.Hostname = v
		case "--console":
			console = v
		case "--qmp":
			qmpSocket = v
		case "--log":
			log = v
		default:
			die("print-argv: unknown setting %s", k)
		}
	}
	m.Display = display(console, log)
	argv, err := m.Argv()
	if err != nil {
		die("%v", err)
	}
	out, _ := json.Marshal(append([]string{m.Binary()}, append(argv, qmpArgs(qmpSocket)...)...))
	fmt.Println(string(out))
}

func nameArg(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return defaultName, args
}

func hint(name string) string {
	if name == defaultName {
		return ""
	}
	return " " + name
}

func mustExist(name string) {
	if !exists(name) {
		die("no machine '%s' (kaetzli start%s makes it)", name, hint(name))
	}
}

// gone removes what a machine has only while it runs.
func gone(dir string) {
	_ = os.Remove(filepath.Join(dir, "qemu.pid"))
	_ = os.RemoveAll(runDir(dir))
}

func mustLock(name string) {
	if !lock(machineDir(name)) {
		die("another kaetzli is starting or changing '%s'", name)
	}
}

func describe(img string) string {
	if img == "" {
		return "newest snapshot"
	}
	if b, err := os.ReadFile(filepath.Join(img, "snapshot")); err == nil {
		return "snapshot " + strings.TrimSpace(string(b))
	}
	return img
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func tail(path string, n int) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	fmt.Fprintln(os.Stderr, strings.Join(lines, "\n"))
}

const usage = `kaetzli: kaetzli virtual machines, from the latest snapshot release

  kaetzli start [NAME] [OPTIONS]   boot it in the background, and wait for ssh
  kaetzli run [NAME] [--rm] [OPTIONS]
                                   or in the foreground, its console here (Ctrl-a x quits);
                                   --rm: a machine that is gone afterwards, /var in RAM
  kaetzli ssh [--root] [NAME] [command...]
  kaetzli console [NAME]           the serial console (Ctrl-] to leave)
  kaetzli stop [NAME] [--force]
  kaetzli restart [NAME] [OPTIONS]
  kaetzli list
  kaetzli info [NAME]
  kaetzli mirror DIR [SNAPSHOT] [--arch A]
                                   copy the newest snapshot (or that one) and its attestation
                                   into DIR, for hosts without internet access
  kaetzli update [--min-age 3d] [--arch A] [--no-attest]
                                   fetch the newest snapshot (at least that old); machines
                                   boot it at their next start, and go back to their last good one, /var
                                   included, if it does not come up
  kaetzli auto-update [on|off [NAME]] [--window 04:00-06:00] [--min-age 3d]
                                   do both by itself, every day, for the machines that are on;
                                   --on-failure CMD: gets the report if that fails
  kaetzli rollback [NAME] [--var]  pin NAME to the snapshot before the one it boots; --var: to the
                                   one before its last update, with /var as it was then
  kaetzli snapshot [NAME [SNAPSHOT]]
                                   copy the /var of a stopped machine
  kaetzli restore NAME [SNAPSHOT]  and put it back; without SNAPSHOT, the copy from before the
                                   last update of a machine that boots --image DIR
  kaetzli resize NAME SIZE         grow its /var disk
  kaetzli rm [NAME [SNAPSHOT]] [--yes]
  kaetzli cluster up|status|update|backup|...
                                   a Kubernetes cluster to keep, of several machines
                                   (kaetzli cluster help)
  kaetzli version

NAME defaults to kaetzli, and is the guest's hostname. Options, remembered:

  --ext a,b | --no-ext             system extensions: podman, kubernetes, debug, ...
  --mem MB, --cpus N               default 2048, 2
  --snapshot NAME|latest           which release to boot (default: the newest fetched)
  --image DIR                      or a directory with rootfs.erofs: a checkout's output/ or
                                   what tools/fetch-image.sh downloaded
  --ntp a,b|default | --no-ntp     time servers, where DHCP names none (default: Google's)
  --health CMD | --no-health       a command that has to succeed in the guest, as root, for a
                                   start to count: an update on which it does not goes back
  --secure-boot | --no-secure-boot amd64 on Linux: boot the image's UKI, the extensions' verity
                                   tables in its command line, under firmware that admits
                                   that one image and nothing else

For a new machine: --size 8G (its /var disk, sparse), --arch amd64|arm64 (another than the
host's is emulated). For one boot: --no-backup (a start on another image than the last copies
/var first, one copy), --init PATH, --credential NAME=VALUE (a systemd credential, by fw_cfg),
and -- ARGS for qemu itself.

Machines: KAETZLI_HOME (default: the platform's data directory). Images: KAETZLI_CACHE.
KAETZLI_RELEASES=file:///DIR (or a URL that serves DIR) updates from a mirror; one without the
attestation is refused, unless by update --no-attest.
GH_TOKEN, if set, lifts the rate limit of GitHub's API, which attestations come from.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "start":
		cmdStart(args)
	case "run":
		cmdRun(args)
	case "stop":
		cmdStop(args)
	case "restart":
		cmdRestart(args)
	case "snapshot":
		cmdSnapshot(args)
	case "restore":
		cmdRestore(args)
	case "resize":
		cmdResize(args)
	case "ssh":
		cmdSSH(args)
	case "console":
		cmdConsole(args)
	case "list", "ls":
		cmdList()
	case "info":
		cmdInfo(args)
	case "mirror":
		cmdMirror(args)
	case "update":
		cmdUpdate(args)
	case "auto-update":
		cmdAutoUpdate(args)
	case "rollback":
		cmdRollback(args)
	case "rm":
		cmdRm(args)
	case "cluster":
		cmdCluster(args)
	case "print-argv":
		cmdPrintArgv(args)
	case "secureboot-files":
		cmdSecureBootFiles(args)
	case "uki-cmdline":
		cmdUKICmdline(args)
	case "version", "--version":
		fmt.Println("kaetzli " + version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "error: unknown command '%s'\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}
