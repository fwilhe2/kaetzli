package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/fwilhe2/kaetzli/go/internal/rollout"
)

// The schedule of auto_update.go is a timer of the user's systemd.

const autoUnit = "kaetzli-auto-update"

func scheduleLog() string { return "journalctl --user -u " + autoUnit }

func canSchedule() error { return canAutostart() }

func timerText(exe string, env []string, hour, minute int) (service, timer string) {
	const head = "# Written by kaetzli auto-update on; off removes it.\n[Unit]\nDescription=Update kaetzli machines\n\n"
	// Persistent=: a host that was off at the start of the window may be on before its end.
	return head + "[Service]\nType=oneshot\n" + unitEnvironment(env) + "ExecStart=" + unitWord(exe) + " auto-update run\n",
		head + fmt.Sprintf("[Timer]\nOnCalendar=*-*-* %02d:%02d:00\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n", hour, minute)
}

func scheduleFiles() (service, timer string, err error) {
	d, err := os.UserConfigDir()
	base := filepath.Join(d, "systemd", "user", autoUnit)
	return base + ".service", base + ".timer", err
}

func setSchedule(w rollout.Window) error {
	exe, err := installed()
	if err != nil {
		return err
	}
	serviceFile, timerFile, err := scheduleFiles()
	if err != nil {
		return err
	}
	service, timer := timerText(exe, append(launcherEnv("PATH"), unitEnv+"=1"), w.Hour(), w.Minute())
	if err := os.MkdirAll(filepath.Dir(timerFile), 0o755); err != nil {
		return err
	}
	for f, text := range map[string]string{serviceFile: service, timerFile: timer} {
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", autoUnit + ".timer"}, {"restart", autoUnit + ".timer"}} {
		if err := systemctl(args...); err != nil {
			return err
		}
	}
	// Without it the user's systemd ends with the last login, and the machines it started.
	if err := exec.Command("loginctl", "enable-linger").Run(); err != nil {
		say("to update while nobody is logged in: sudo loginctl enable-linger $USER")
	}
	return nil
}

func dropSchedule() {
	service, timer, err := scheduleFiles()
	if err != nil || !isFile(timer) {
		return
	}
	_ = systemctl("disable", "--now", autoUnit+".timer")
	_ = os.Remove(timer)
	_ = os.Remove(service)
	_ = systemctl("daemon-reload")
}
