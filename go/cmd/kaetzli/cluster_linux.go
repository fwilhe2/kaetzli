package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Starting a cluster with the host is a unit of the user's systemd. Its machines are not in
// it: `up`, `update` and a terminal start them too. Each is a scope of its own, ordered
// before the unit, so that at a shutdown the unit's `cluster stop` is done with them before
// systemd kills what is left.

func hostMemory() int {
	var i syscall.Sysinfo_t
	if syscall.Sysinfo(&i) != nil {
		return 0
	}
	return int(uint64(i.Totalram) * uint64(i.Unit) >> 20)
}

func unit(name string) string { return "kaetzli-cluster-" + name + ".service" }

func unitFile(name string) (string, error) {
	d, err := os.UserConfigDir()
	return filepath.Join(d, "systemd", "user", unit(name)), err
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %v %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func canAutostart() error {
	if _, err := installed(); err != nil {
		return err
	}
	if err := systemctl("show-environment"); err != nil {
		return fmt.Errorf("no systemd of this user's: %v", err)
	}
	return nil
}

// unitWord quotes a word for a unit file.
func unitWord(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(s) + `"`
}

func unitEnvironment(env []string) string {
	text := ""
	for _, e := range env {
		// $ is itself in Environment=.
		text += "Environment=" + strings.ReplaceAll(unitWord(e), "$$", "$") + "\n"
	}
	return text
}

func unitText(name, exe string, env []string) string {
	text := "# Written by kaetzli cluster up; --no-autostart removes it.\n[Unit]\nDescription=kaetzli cluster " + name + "\n\n" +
		"[Service]\nType=oneshot\nRemainAfterExit=yes\n" + unitEnvironment(env)
	return text + "ExecStart=" + unitWord(exe) + " cluster up " + name + "\nExecStop=" + unitWord(exe) + " cluster stop " + name +
		"\nTimeoutStopSec=300\n\n[Install]\nWantedBy=default.target\n"
}

func setAutostart(name string, on bool) {
	file, err := unitFile(name)
	if err != nil {
		if on {
			die("%v", err)
		}
		return
	}
	if !on {
		if isFile(file) {
			_ = systemctl("disable", unit(name))
			_ = os.Remove(file)
			_ = systemctl("daemon-reload")
			// Without its file it has no ExecStop=: this only forgets that it was active.
			_ = systemctl("stop", unit(name))
		}
		return
	}
	exe, err := os.Executable()
	must(err)
	text := unitText(name, exe, launcherEnv())
	if b, err := os.ReadFile(file); err == nil && string(b) == text {
		return
	}
	must(os.MkdirAll(filepath.Dir(file), 0o755))
	must(os.WriteFile(file, []byte(text), 0o644))
	must(systemctl("daemon-reload"))
	must(systemctl("enable", unit(name)))
	// Without it the user's systemd starts at the first login and ends with the last.
	if err := exec.Command("loginctl", "enable-linger").Run(); err != nil {
		say("to start '%s' before anyone logs in: sudo loginctl enable-linger $USER", name)
	}
}

func activate(name string) error {
	if os.Getenv("INVOCATION_ID") != "" && os.Getenv("SYSTEMD_EXEC_PID") == fmt.Sprint(os.Getpid()) {
		return nil // this is the unit
	}
	return systemctl("start", unit(name))
}

// scoped is a command in a scope of its own, if its cluster starts with the host, or if a
// service starts it (auto_update.go), whose processes end with it. systemd-run becomes the
// command, so the pid is qemu's.
func scoped(c config, binary string, argv []string) (string, []string) {
	if c.Cluster == nil {
		if os.Getenv(unitEnv) == "" {
			return binary, argv
		}
		return "systemd-run", append([]string{"--user", "--scope", "--quiet", "--collect", "--description=kaetzli machine", "--", binary}, argv...)
	}
	if s, ok := readSpec(c.Cluster.Cluster); !ok || !s.Autostart {
		return binary, argv
	}
	return "systemd-run", append([]string{"--user", "--scope", "--quiet", "--collect",
		"--property=Before=" + unit(c.Cluster.Cluster), "--description=" + c.Cluster.Name, "--", binary}, argv...)
}
