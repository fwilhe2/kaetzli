package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
