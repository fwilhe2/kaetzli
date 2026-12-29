package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTheUnitQuotesWhatSystemdWouldExpand(t *testing.T) {
	text := unitText("lab", "/a b/100%/$x/kaetzli", []string{"KAETZLI_HOME=/d 1/%h"})
	for _, want := range []string{`ExecStart="/a b/100%%/$$x/kaetzli" cluster up lab`, `Environment="KAETZLI_HOME=/d 1/%%h"`, "ExecStop="} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		return
	}
	file := filepath.Join(t.TempDir(), "x.service")
	if err := os.WriteFile(file, []byte(strings.ReplaceAll(text, "/a b/100%%/$$x/kaetzli", "/bin/true")), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("systemd-analyze", "--user", "verify", file).CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
}

func TestTheTimerIsOneSystemdTakes(t *testing.T) {
	service, timer := timerText("/a b/kaetzli", []string{"PATH=/usr/bin", "KAETZLI_HOME=/d 1"}, 4, 5)
	if !strings.Contains(timer, "OnCalendar=*-*-* 04:05:00") || !strings.Contains(service, `"/a b/kaetzli" auto-update run`) {
		t.Errorf("%s\n%s", service, timer)
	}
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		return
	}
	d := t.TempDir()
	for f, text := range map[string]string{"x.service": strings.ReplaceAll(service, "/a b/kaetzli", "/bin/true"), "x.timer": timer} {
		if err := os.WriteFile(filepath.Join(d, f), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("systemd-analyze", "--user", "verify", filepath.Join(d, "x.timer"), filepath.Join(d, "x.service")).CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
}

// systemd-run --scope becomes qemu, and a process has no command line while it becomes
// another, or half of one to who reads it in pieces: that is not qemu's end, which would
// condemn the snapshot.
func TestAProcessBecomingAnotherIsRunning(t *testing.T) {
	d := t.TempDir()
	script := filepath.Join(d, "again")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n[ \"$1\" = 0 ] && exec sleep 60\nexec \"$0\" $(($1 - 1)) \"$2\" \"$3\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		cmd := exec.Command(script, "150", strings.Repeat("as long as qemu's ", 200), filepath.Join(d, "console.log"))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "qemu.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o644); err != nil {
			t.Fatal(err)
		}
		for !strings.Contains(commandLine(cmd.Process.Pid), "sleep") {
			if _, ok := running(d); !ok && !strings.Contains(commandLine(cmd.Process.Pid), "sleep") {
				t.Error("taken for gone")
				break
			}
		}
		_ = cmd.Process.Kill()
		// Killed and not yet waited for: gone, and found so at once.
		for until := time.Now().Add(5 * time.Second); commandLine(cmd.Process.Pid) != "" && time.Now().Before(until); {
			time.Sleep(time.Millisecond)
		}
		if _, ok := running(d); ok {
			t.Error("a zombie is running")
		}
		_ = cmd.Wait()
	}
}
