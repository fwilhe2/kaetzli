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
