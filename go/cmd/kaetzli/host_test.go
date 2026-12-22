package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// macOS's data directory is ~/Library/Application Support: ssh has to read a path with a
// space in it back as one.
func TestSSHConfigTakesADirectoryWithASpace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Application Support", "vm")
	if err := os.MkdirAll(filepath.Join(dir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := sshConfig(dir, 2222); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ssh", "-G", "-F", filepath.Join(dir, "ssh", "config"), "kaetzli").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if want := "identityfile " + filepath.Join(dir, "ssh", "id_ed25519") + "\n"; !strings.Contains(string(out), want) {
		t.Errorf("ssh does not see %s", want)
	}
}

func TestCommandLineOfAProcess(t *testing.T) {
	for _, read := range []func(int) string{commandLine, psCommandLine} {
		if got := read(os.Getpid()); !strings.Contains(got, filepath.Base(os.Args[0])) {
			t.Errorf("this process is %q", got)
		}
	}
}
