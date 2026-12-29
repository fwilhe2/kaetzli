package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/fwilhe2/kaetzli/go/internal/rollout"
)

// The schedule of auto_update.go is an agent of the user's launchd, which has it while the
// user is logged in.

func agentFile() string {
	h, err := os.UserHomeDir()
	must(err)
	return filepath.Join(h, "Library", "LaunchAgents", agentLabel+".plist")
}

func agentDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func scheduleLog() string { return filepath.Join(dataDir(), "auto-update.log") }

func canSchedule() error {
	_, err := installed()
	return err
}

func setSchedule(w rollout.Window) error {
	exe, err := installed()
	if err != nil {
		return err
	}
	// launchd's PATH has no Homebrew, and so no qemu.
	text := agentText(exe, append(launcherEnv("PATH"), unitEnv+"=1"), scheduleLog(), w.Hour(), w.Minute())
	file := agentFile()
	if b, err := os.ReadFile(file); err == nil && string(b) == text {
		return nil
	}
	dropSchedule()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		return err
	}
	if out, err := exec.Command("launchctl", "bootstrap", agentDomain(), file).CombinedOutput(); err != nil {
		_ = os.Remove(file)
		return fmt.Errorf("launchctl bootstrap: %v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func dropSchedule() {
	if isFile(agentFile()) {
		_ = exec.Command("launchctl", "bootout", agentDomain()+"/"+agentLabel).Run()
		_ = os.Remove(agentFile())
	}
}
