package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/vardisk"
)

// The commands on a stopped machine's /var disk.

var snapRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// stopped is the machine's directory and config, locked and known not to run.
func stopped(name string) (string, config) {
	mustExist(name)
	dir := machineDir(name)
	if _, ok := running(dir); ok {
		die("'%s' is running (kaetzli stop%s)", name, hint(name))
	}
	mustLock(name)
	var c config
	if err := readJSON(filepath.Join(dir, "config.json"), &c); err != nil {
		die("%v", err)
	}
	return dir, c
}

func cmdSnapshot(args []string) {
	name, rest := nameArg(args)
	snap := time.Now().UTC().Format("20060102-150405")
	if len(rest) == 1 {
		snap = rest[0]
	} else if len(rest) > 1 {
		die("usage: kaetzli snapshot [NAME [SNAPSHOT]]")
	}
	if !snapRE.MatchString(snap) {
		die("'%s' is not a snapshot name", snap)
	}
	dir, c := stopped(name)
	if err := vardisk.Save(dir, snap, c.Var.Image, time.Now()); err != nil {
		die("%v", err)
	}
	say("snapshot '%s' of the /var of '%s'; back to it: kaetzli restore %s %s", snap, name, name, snap)
}

func cmdRestore(args []string) {
	if len(args) < 1 || len(args) > 2 {
		die("usage: kaetzli restore NAME [SNAPSHOT]")
	}
	name := args[0]
	dir, c := stopped(name)
	var i vardisk.Info
	var err error
	if len(args) == 2 {
		if i, err = vardisk.Load(dir, args[1]); err != nil {
			die("%v", err)
		}
		say("the /var of '%s' is snapshot '%s' again", name, args[1])
	} else {
		if c.Image == "" {
			die("which snapshot? (kaetzli info%s lists them; the copy from before an update is kaetzli rollback%s --var)", hint(name), hint(name))
		}
		if i, err = vardisk.Restore(dir); err != nil {
			die("%v", err)
		}
		say("the /var of '%s' is as it was before the last update; the one it had is %s", name, filepath.Join(dir, "var.img.replaced"))
	}
	c.Var = vardisk.State{Image: i.Image}
	if err := writeJSON(filepath.Join(dir, "config.json"), c); err != nil {
		die("%v", err)
	}
}

func cmdResize(args []string) {
	if len(args) != 2 {
		die("usage: kaetzli resize NAME SIZE")
	}
	size, err := parseSize(args[1])
	if err != nil {
		die("%v", err)
	}
	dir, _ := stopped(args[0])
	disk := filepath.Join(dir, "var.img")
	st, err := os.Stat(disk)
	if err != nil {
		die("%v", err)
	}
	if size <= st.Size() {
		die("%s is not larger than the disk is (%d MiB); shrinking is not supported", args[1], st.Size()>>20)
	}
	if err := os.Truncate(disk, size); err != nil {
		die("%v", err)
	}
	say("the /var disk of '%s' is %s; the guest grows its filesystem at the next boot", args[0], args[1])
}

// cmdImport copies a machine of tools/vm.sh, which this launcher replaced: its /var and
// snapshots, machine ID, key and options, from output/vms/<name>.
func cmdImport(args []string) {
	if len(args) != 1 {
		die("usage: kaetzli import DIR (a machine of tools/vm.sh: output/vms/NAME)")
	}
	from, err := filepath.Abs(args[0])
	if err != nil {
		die("%v", err)
	}
	b, err := os.ReadFile(filepath.Join(from, "config"))
	if err != nil {
		die("%s is not a machine of tools/vm.sh: %v", from, err)
	}
	name := filepath.Base(from)
	if !nameRE.MatchString(name) {
		die("'%s' is not a machine name", name)
	}
	if _, ok := running(from); ok {
		die("%s is running; power it off first", from)
	}
	dir := machineDir(name)
	if _, err := os.Stat(dir); err == nil {
		die("there is a machine '%s' already", name)
	}
	// Bash's printf %q: only the list of extensions, and a path, can need any quoting.
	old := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			old[k] = strings.Trim(strings.ReplaceAll(v, `\`, ""), "'")
		}
	}
	c := config{Arch: old["VM_ARCH"], Exts: strings.Fields(old["VM_EXTS"]), Mem: old["VM_MEM"], CPUs: old["VM_CPUS"]}
	switch image := old["VM_IMAGE"]; image {
	case "ci": // the snapshots, from now on the launcher's own
	case "local":
		c.Image = filepath.Dir(filepath.Dir(from)) // the checkout's output/
	default:
		c.Image = image
	}
	// Complete or not at all: config.json, written last, is what makes it a machine.
	fail := func(err error) {
		_ = os.RemoveAll(dir)
		die("%v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ssh"), 0o700); err != nil {
		fail(err)
	}
	for _, f := range []string{"var.img", "var.img.machine-id", "ssh/id_ed25519", "ssh/id_ed25519.pub"} {
		if err := vardisk.Copy(filepath.Join(from, f), filepath.Join(dir, f)); err != nil { // 0600
			fail(err)
		}
	}
	taken, _ := filepath.Glob(filepath.Join(from, "snapshots", "*", "taken"))
	for _, t := range taken {
		when, err := os.ReadFile(t)
		if err != nil {
			fail(err)
		}
		at, _, _ := strings.Cut(string(when), ",")
		snap := filepath.Dir(t)
		if err := vardisk.Import(filepath.Join(snap, "var.img"), dir, filepath.Base(snap), vardisk.Info{Taken: at}); err != nil {
			fail(err)
		}
	}
	if err := writeJSON(filepath.Join(dir, "config.json"), c); err != nil {
		fail(err)
	}
	say("imported '%s' (%d snapshots of /var); %s is untouched: delete it once this one works", name, len(taken), from)
	if c.Image != "" {
		fmt.Printf("   it boots %s; kaetzli start%s --snapshot latest follows the releases instead\n", c.Image, hint(name))
	}
}
