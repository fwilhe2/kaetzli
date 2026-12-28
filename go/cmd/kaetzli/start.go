package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/cluster"
	"github.com/fwilhe2/kaetzli/go/internal/qemu"
	"github.com/fwilhe2/kaetzli/go/internal/rollout"
	"github.com/fwilhe2/kaetzli/go/internal/snapshot"
	"github.com/fwilhe2/kaetzli/go/internal/vardisk"
)

const systemd = "/usr/lib/systemd/systemd"

// options are start's and run's. The machine remembers the first group; the second is for
// this boot alone.
type options struct {
	given                 bool // any at all
	exts                  []string
	setExts               bool
	image, snap           string
	mem, cpus, size, arch string
	secureBoot            string // on, off or "" for as it was
	ntp                   string // time servers, default, none or "" for as it was
	health                string // a command in the guest
	setHealth             bool

	noBackup    bool
	rm          bool // run --rm: a machine that goes when qemu does
	init        string
	credentials []string
	extra       []string // qemu's own arguments
}

func parseOptions(args []string) options {
	o := options{given: len(args) > 0, init: systemd}
	for i := 0; i < len(args); i++ {
		next := func() string {
			if i+1 >= len(args) {
				die("%s needs a value", args[i])
			}
			i++
			return args[i]
		}
		switch args[i] {
		case "--ext":
			o.setExts = true
			for _, e := range strings.Split(next(), ",") {
				if !extRE.MatchString(e) {
					die("'%s' is not an extension name", e)
				}
				if !contains(o.exts, e) {
					o.exts = append(o.exts, e)
				}
			}
		case "--no-ext":
			o.setExts, o.exts = true, nil
		case "--image":
			o.image = next()
		case "--snapshot":
			o.snap = next()
			if o.snap != "latest" && !snapshot.IsName(o.snap) {
				die("--snapshot %s: not a snapshot name (YYYYMMDD.HHMMSS-N) or latest", o.snap)
			}
		case "--mem":
			o.mem = next()
		case "--cpus":
			o.cpus = next()
		case "--size":
			o.size = next()
		case "--arch":
			o.arch = checkArch(next())
		case "--secure-boot":
			o.secureBoot = "on"
		case "--no-secure-boot":
			o.secureBoot = "off"
		case "--ntp":
			o.ntp = parseNTP(next())
		case "--no-ntp":
			o.ntp = "none"
		case "--health":
			o.setHealth, o.health = true, strings.TrimSpace(next())
			if o.health == "" {
				die("--health needs a command (--no-health for none)")
			}
		case "--no-health":
			o.setHealth, o.health = true, ""
		case "--no-backup":
			o.noBackup = true
		case "--rm":
			o.rm = true
		case "--init":
			o.init = next()
		case "--credential":
			c := next()
			if name, _, ok := strings.Cut(c, "="); !ok || name == "" {
				die("--credential is NAME=VALUE: '%s'", c)
			}
			o.credentials = append(o.credentials, c)
		case "--":
			o.extra = args[i+1:]
			i = len(args)
		default:
			die("unknown option '%s' (kaetzli help)", args[i])
		}
	}
	if o.image != "" && o.snap != "" {
		die("--image and --snapshot are two different things to boot; give one")
	}
	if o.image != "" {
		// Here, before a machine is made or stopped for it.
		abs, err := filepath.Abs(o.image)
		if err != nil {
			die("--image %s: %v", o.image, err)
		}
		if !isFile(filepath.Join(abs, "rootfs.erofs")) {
			// A checkout's output/ without a build may have what tools/fetch-image.sh got.
			fetched := filepath.Join(abs, "boot-image")
			if !isFile(filepath.Join(fetched, "rootfs.erofs")) {
				die("--image %s: no rootfs.erofs there", o.image)
			}
			say("no build in %s: the image fetched into %s", o.image, fetched)
			abs = fetched
		}
		o.image = abs
	}
	for _, n := range []string{o.mem, o.cpus} {
		if _, err := strconv.Atoi(n); n != "" && err != nil {
			die("--mem and --cpus are numbers: '%s'", n)
		}
	}
	return o
}

// boot is a machine about to be started: what start and run have in common.
type boot struct {
	name, dir string
	c         config
	o         options
	img, snap string // the image's directory, and the snapshot it is, if it is one
	id        string // imageID
}

func (b *boot) cfgPath() string { return filepath.Join(b.dir, "config.json") }
func (b *boot) log() string     { return filepath.Join(b.dir, "console.log") }
func (b *boot) save() {
	if err := writeJSON(b.cfgPath(), b.c); err != nil {
		die("%v", err)
	}
}

// prepare makes the machine if it is new, applies the options to what it remembers, and
// finds its image. The machine is not running, and is locked until this process ends.
func prepare(name string, o options) *boot {
	b := &boot{name: name, dir: machineDir(name), o: o}
	if !exists(name) {
		if _, err := os.Stat(b.dir); err == nil {
			die("%s exists but is not a machine; move it out of the way", b.dir)
		}
		create(name, o)
	} else if o.size != "" && !o.rm {
		say("'%s' has its /var disk already: --size is for a new one (kaetzli resize)", name)
	}
	mustLock(name)
	if err := readJSON(b.cfgPath(), &b.c); err != nil {
		die("%v", err)
	}
	c := &b.c
	if c.Ephemeral && !o.rm {
		die("'%s' is left over from a run --rm: kaetzli rm%s", name, hint(name))
	}
	if !c.Ephemeral && !isFile(filepath.Join(b.dir, "var.img")) {
		die("'%s' has lost its /var disk, %s", name, filepath.Join(b.dir, "var.img"))
	}
	if o.arch != "" && o.arch != c.Arch {
		die("'%s' is %s; another architecture is another machine", name, c.Arch)
	}
	if o.setExts {
		c.Exts = o.exts
	}
	if o.image != "" {
		c.Image = o.image
	}
	if o.snap != "" {
		c.Image, c.Pin = "", ""
		if o.snap != "latest" {
			c.Pin = o.snap
		}
	}
	if o.mem != "" {
		c.Mem = o.mem
	}
	if o.cpus != "" {
		c.CPUs = o.cpus
	}
	if o.ntp != "" {
		c.NTP = o.ntp
	}
	if o.setHealth {
		c.Health = o.health
	}
	if o.secureBoot != "" {
		c.SecureBoot = o.secureBoot == "on"
	}
	if c.SecureBoot && (c.Arch != "amd64" || runtime.GOOS == "darwin") {
		// Before anything is remembered. The firmware needs SMM, which HVF does not have.
		die("--secure-boot is for amd64 on Linux for now")
	}
	b.img, b.snap = image(*c)
	if c.Image != "" {
		// A copy: qemu reads the root for as long as the guest runs, and a rebuild writing
		// over the file under it would fail dm-verity's reads. Snapshots in the cache are
		// never written again, so they boot in place.
		copied := filepath.Join(b.dir, "image")
		if !isFile(filepath.Join(c.Image, "rootfs.erofs")) && bootable(copied, c.Exts) {
			fmt.Fprintf(os.Stderr, "warning: no rootfs.erofs in %s; booting the copy made at the last start\n", c.Image)
		} else if err := syncImage(c.Image, copied); err != nil {
			die("no rootfs.erofs to boot, or not all that goes with it: %v", err)
		}
		b.img = copied
	}
	return b
}

// socket is where qemu makes one of the machine's sockets: in runDir, made for it.
func (b *boot) socket(name string) string {
	d := runDir(b.dir)
	if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		die("%v", err)
	}
	if err := private(d); err != nil {
		die("%v", err)
	}
	return filepath.Join(d, name+".sock")
}

// command is the qemu command for one boot of b, and its ports; everything a boot leaves in
// the machine's directory is written, and /var copied if the image is another than the last.
func (b *boot) command(p ports, display []string) (string, []string) {
	c := &b.c
	m := machine(b.name, *c, b.img, p)
	m.Display, m.Init, m.Credentials = display, b.o.init, append(m.Credentials, withNTP(c.NTP, b.o.credentials)...)
	if c.SecureBoot {
		sb, err := prepareSecureBoot(b.dir, b.img, m, c.Image == "")
		if err != nil {
			die("--secure-boot: %v", err)
		}
		m.SecureBoot = sb
	}
	argv, err := m.Argv()
	if err != nil {
		die("%v", err)
	}
	if _, err := exec.LookPath(m.Binary()); err != nil {
		die("%s not found: %s", m.Binary(), installQEMU)
	}
	if m.Accel == "" {
		fmt.Printf("note: no %s for %s guests here, emulating (slow)\n", hypervisor, c.Arch)
	}
	b.id = imageID(b.img, b.snap)
	b.backup()
	c.Var = c.Var.Starting(b.id)
	// Remembered once they are known to make a command line: a typo must not stick.
	b.save()
	if err := sshConfigFor(b.dir, *c, p.SSH); err != nil {
		die("%v", err)
	}
	if isFile(b.log()) {
		_ = os.Rename(b.log(), b.log()+".1")
	}
	if err := writeJSON(filepath.Join(b.dir, "ports.json"), p); err != nil {
		die("%v", err)
	}
	return m.Binary(), append(append(argv, qmpArgs(p.QMP)...), b.o.extra...)
}

func (b *boot) backup() {
	c := &b.c
	if c.Var.NeedsBackup(b.id) {
		if b.o.noBackup {
			say("/var is not copied (--no-backup): going back to %s would keep what the new image writes", short(c.Var.Image))
			return
		}
		say("another image than the last (%s): copying /var first", short(c.Var.Image))
		if err := vardisk.Backup(b.dir, c.Var.Image, time.Now()); err != nil {
			die("copying /var: %v (--no-backup starts without the copy)", err)
		}
		c.Var.Saved = true
	} else if c.Var.Tried != "" && c.Var.Saved && b.id == c.Var.Image {
		say("%s did not come up on this /var, but may have written to it; a copy from before is there: %s",
			short(c.Var.Tried), b.c.putBack(b.name))
	}
}

// putBack is the command that puts the copy from before an update back.
func (c config) putBack(name string) string {
	if c.Image != "" {
		return "kaetzli restore " + name
	}
	return "kaetzli rollback" + hint(name) + " --var"
}

// up records that this boot's image came up.
func (b *boot) up() {
	if b.snap != "" {
		b.c.State = b.c.Up(b.snap)
	}
	b.c.Var = b.c.Var.Up(b.id)
	_ = writeJSON(b.cfgPath(), b.c)
}

func (b *boot) writePid(pid int) {
	_ = os.WriteFile(filepath.Join(b.dir, "qemu.pid"), []byte(strconv.Itoa(pid)+"\n"), 0o644)
}

func (b *boot) describe() string {
	sb := ""
	if b.c.SecureBoot {
		sb = ", Secure Boot"
	}
	return fmt.Sprintf("%s MB, %s CPUs, extensions: %s, image: %s%s", b.c.Mem, b.c.CPUs,
		orNone(strings.Join(b.c.Exts, " ")), describe(b.img), sb)
}

func cmdStart(args []string) {
	name, rest := nameArg(args)
	o := parseOptions(rest)
	if o.rm {
		die("only run takes --rm")
	}
	if pid, ok := running(machineDir(name)); ok {
		if o.given {
			die("'%s' is running; stop it first (kaetzli stop%s)", name, hint(name))
		}
		var p ports
		_ = readJSON(filepath.Join(machineDir(name), "ports.json"), &p)
		say("'%s' is running already (pid %d, ssh 127.0.0.1:%d): kaetzli ssh%s", name, pid, p.SSH, hint(name))
		return
	}
	b := prepare(name, o)
	dir, log := b.dir, b.log()
	for {
		p := ports{SSH: freePort(), Console: b.socket("console"), QMP: b.socket("qmp"), Image: b.img}
		if b.c.Cluster != nil && b.c.Cluster.Role != cluster.Router {
			p.SSH = 0 // through the router
		}
		binary, argv := b.command(p, display(p.Console, log))
		binary, argv = scoped(b.c, binary, argv)
		pid, err := detach(binary, argv, filepath.Join(dir, "qemu.log"))
		if err != nil {
			die("could not start %s: %v", binary, err)
		}
		b.writePid(pid)
		say("'%s' started (pid %d, %s)", name, pid, b.describe())

		werr := waitUp(dir, p.SSH, log)
		if werr == nil && b.c.Health != "" {
			say("waiting for the health check: %s", b.c.Health)
			werr = healthy(context.Background(), dir, b.c.Health, startTimeout())
		}
		if werr == nil {
			b.up()
			break
		}
		if !errors.As(werr, new(unhealthy)) {
			tail(log, 40)
		} else if !b.canRevert() {
			// Not marked bad: with no other image known to do better, it may be the workload.
			die("'%s' is running, but %v", name, werr)
		}
		if b.snap == "" {
			die("%v; the console is above (%s)", werr, log)
		}
		b.revert(werr)
	}
	h := hint(name)
	fmt.Printf("   kaetzli ssh%s [--root]   a shell (or: ssh -F %q kaetzli)\n", h, filepath.Join(dir, "ssh", "config"))
	fmt.Printf("   kaetzli console%s        the serial console (Ctrl-] to leave)\n", h)
	fmt.Printf("   kaetzli stop%s\n", h)
}

// canRevert says whether there is another snapshot, known to be good, to go back to.
func (b *boot) canRevert() bool {
	if b.snap == "" {
		return false
	}
	_, ok := rollout.Revert(b.c.State, b.snap, snapshot.Cached(cacheDir(), b.c.Arch))
	return ok
}

// revert marks the snapshot that did not come up bad for the machine, and makes b its last
// good one, /var included; without one it ends here.
func (b *boot) revert(why error) {
	c, snap, log := &b.c, b.snap, b.log()
	c.State = c.Down(snap)
	b.save()
	to, ok := rollout.Revert(c.State, snap, snapshot.Cached(cacheDir(), c.Arch))
	if !ok {
		die("%v; the console is above (%s). Snapshot %s is marked bad for '%s'", why, log, snap, b.name)
	}
	if pid, ok := running(b.dir); ok {
		killAndWait(pid)
	}
	gone(b.dir)
	say("snapshot %s did not come up (%v; its console is %s.1): marked bad for '%s', back to %s, its last good one",
		snap, why, log, b.name, to)
	if c.Var.Saved && c.Var.Image == to {
		if _, err := vardisk.Restore(b.dir); err != nil {
			die("putting /var back: %v", err)
		}
		c.Var = vardisk.State{Image: to}
		b.save()
		say("/var is as %s left it; what %s wrote is in %s", to, snap, filepath.Join(b.dir, "var.img.replaced"))
	}
	b.img, b.snap = snapDir(to, c.Arch), to
}

// cmdRun is start in the foreground, with the console in this terminal. With --rm the
// machine exists only for as long as it runs, its /var in RAM unless --size gives it a disk.
func cmdRun(args []string) {
	named := len(args) > 0 && !strings.HasPrefix(args[0], "-")
	name, rest := nameArg(args)
	o := parseOptions(rest)
	if o.rm && !named {
		name = "scratch"
	}
	dir := machineDir(name)
	if pid, ok := running(dir); ok {
		die("'%s' is running already (pid %d)", name, pid)
	}
	var member config
	if readJSON(filepath.Join(dir, "config.json"), &member) == nil && member.Cluster != nil {
		die("'%s' is a machine of cluster '%s': kaetzli cluster up %s", name, member.Cluster.Cluster, member.Cluster.Cluster)
	}
	if o.rm && exists(name) {
		var c config
		_ = readJSON(filepath.Join(dir, "config.json"), &c)
		if !c.Ephemeral {
			die("'%s' is a machine to keep; run --rm needs a name of its own", name)
		}
		mustLock(name)
		_ = os.RemoveAll(dir) // of a run that was killed
		unlock()
	}
	b := prepare(name, o)
	p := ports{SSH: freePort(), QMP: b.socket("qmp"), Image: b.img}
	binary, argv := b.command(p, foreground(b.log()))
	say("'%s' in the foreground (%s): Ctrl-a x quits; kaetzli ssh%s from another terminal", name, b.describe(), hint(name))
	cmd := exec.Command(binary, argv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// Ctrl-C is the guest's, and a hangup or a SIGTERM must not leave qemu behind.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	err := cmd.Start()
	if err == nil {
		b.writePid(cmd.Process.Pid)
		ctx, cancel := context.WithCancel(context.Background())
		seen := make(chan struct{})
		go func() {
			defer close(seen)
			if !o.rm && o.init == systemd && upWithin(ctx, dir) && healthy(ctx, dir, b.c.Health, 0) == nil {
				b.up()
			}
		}()
		go func() {
			for s := range signals {
				if s != syscall.SIGINT {
					_ = cmd.Process.Signal(s)
				}
			}
		}()
		err = cmd.Wait()
		cancel()
		<-seen
	}
	gone(dir)
	if o.rm {
		_ = os.RemoveAll(dir)
	}
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) && e.ExitCode() > 0 {
			os.Exit(e.ExitCode())
		}
		die("%s: %v", binary, err)
	}
}

// foreground is display for run: qemu's own mux in this terminal, so Ctrl-a c is its
// monitor, and logged as start's console is.
func foreground(log string) []string {
	return []string{
		"-display", "none",
		"-chardev", "stdio,id=con,mux=on,signal=off,logfile=" + log,
		"-serial", "chardev:con", "-mon", "chardev=con,mode=readline",
	}
}

func cmdRestart(args []string) {
	name, _ := nameArg(args)
	mustExist(name)
	if _, rest := nameArg(args); len(rest) > 0 {
		parseOptions(rest) // a typo is found before the machine is stopped
	}
	cmdStop([]string{name})
	cmdStart(args)
}

// probe says whether the guest's sshd lets root in.
func probe(ctx context.Context, dir string) bool {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second) // ConnectTimeout does not bound the banner wait
	defer cancel()
	c := sshTo(dir, "root", "true")
	return exec.CommandContext(ctx, c.Path, c.Args[1:]...).Run() == nil // no stdin: it is the console's
}

func upWithin(ctx context.Context, dir string) bool {
	for ctx.Err() == nil {
		if probe(ctx, dir) {
			return true
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	return false
}

// startTimeout bounds the wait for ssh, and then the one for the health check.
func startTimeout() time.Duration {
	if t, err := strconv.Atoi(os.Getenv("TIMEOUT")); err == nil {
		return time.Duration(t) * time.Second
	}
	return 300 * time.Second
}

// waitUp waits for the guest's sshd to let root in: nil once it does, else why not. A
// kernel panic on the console ends the wait at once: qemu outlives it and its port
// forward still accepts, so a probe would only ever time out.
func waitUp(dir string, port int, log string) error {
	timeout := startTimeout()
	until := time.Now().Add(timeout)
	where := fmt.Sprintf("on 127.0.0.1:%d", port)
	if port == 0 {
		where = "through the cluster's router"
	}
	fmt.Printf(">> waiting for ssh %s ", where)
	for {
		if probe(context.Background(), dir) {
			fmt.Println(" up")
			return nil
		}
		if _, ok := running(dir); !ok {
			fmt.Println()
			return errors.New("qemu exited")
		}
		if b, _ := os.ReadFile(log); qemu.Panicked(b) {
			fmt.Println()
			return errors.New("the guest's kernel panicked")
		}
		if time.Now().After(until) {
			fmt.Println()
			return fmt.Errorf("no ssh after %s", timeout)
		}
		fmt.Print(".")
		time.Sleep(time.Second)
	}
}
