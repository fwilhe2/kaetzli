package main

import (
	"os"
	"path/filepath"
	"regexp"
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
