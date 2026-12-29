package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/rollout"
	"github.com/fwilhe2/kaetzli/go/internal/snapshot"
)

// Unattended updates: the user's systemd or launchd runs `kaetzli auto-update run` once a
// day, which is `kaetzli update` and then `kaetzli restart` of each machine that asked for
// it, one after the other. What makes that safe is theirs: the attestation, the health
// check, and the way back with /var.

const autoUsage = `usage: kaetzli auto-update                 what is scheduled, and how the last run went
       kaetzli auto-update on [NAME] [--window 04:00-06:00] [--min-age 3d|0d] [--on-failure CMD|'']
       kaetzli auto-update off [NAME]
       kaetzli auto-update run [--now]     what the schedule runs; --now: outside the window too`

// unitEnv is set in what the host's scheduler runs.
const unitEnv = "KAETZLI_SCHEDULED"

const agentLabel = "io.github.fwilhe2.kaetzli.auto-update"

// schedule is auto-update.json, one for all machines.
type schedule struct {
	Window string   `json:"window"`
	MinAge string   `json:"min_age,omitempty"`
	Tell   string   `json:"on_failure,omitempty"` // a command on the host that gets a failed run's report
	Last   *lastRun `json:"last,omitempty"`
}

type lastRun struct {
	At     time.Time `json:"at"`
	OK     bool      `json:"ok"`
	Report []string  `json:"report"`
}

func scheduleFile() string { return filepath.Join(dataDir(), "auto-update.json") }

func readSchedule() schedule {
	s := schedule{Window: "04:00-06:00"}
	_ = readJSON(scheduleFile(), &s)
	return s
}

// save writes it for the user alone: the command may have a token in it.
func (s schedule) save() error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(scheduleFile(), append(b, '\n'), 0o600)
}

func cmdAutoUpdate(args []string) {
	if len(args) == 0 {
		autoStatus()
		return
	}
	switch args[0] {
	case "on":
		autoOn(args[1:])
	case "off":
		name, rest := nameArg(args[1:])
		if len(rest) > 0 {
			die(autoUsage)
		}
		mustExist(name)
		setAutoUpdate(name, false)
		settleSchedule()
		say("'%s' is no longer updated by itself", name)
	case "run":
		now := len(args) == 2 && args[1] == "--now"
		if len(args) > 1 && !now {
			die(autoUsage)
		}
		autoRun(now)
	default:
		die(autoUsage)
	}
}

func autoOn(args []string) {
	name, rest := nameArg(args)
	s := readSchedule()
	for ; len(rest) > 0; rest = rest[2:] {
		if len(rest) < 2 {
			die(autoUsage)
		}
		switch rest[0] {
		case "--window":
			s.Window = rest[1]
		case "--min-age":
			age, err := rollout.ParseAge(rest[1])
			if err != nil {
				die("--min-age: %v", err)
			}
			if s.MinAge = rest[1]; age == 0 {
				s.MinAge = ""
			}
		case "--on-failure":
			s.Tell = strings.TrimSpace(rest[1])
		default:
			die(autoUsage)
		}
	}
	w, err := rollout.ParseWindow(s.Window)
	if err != nil {
		die("--window: %v", err)
	}
	s.Window = w.String()
	mustExist(name)
	var c config
	must(readJSON(filepath.Join(machineDir(name), "config.json"), &c))
	switch {
	case c.Cluster != nil:
		die("'%s' is a machine of cluster '%s': kaetzli cluster update %s", name, c.Cluster.Cluster, c.Cluster.Cluster)
	case c.Image != "":
		die("'%s' boots %s, not a snapshot (kaetzli restart%s --snapshot latest)", name, c.Image, hint(name))
	}
	if err := canSchedule(); err != nil {
		die("cannot schedule it: %v", err)
	}
	must(s.save())
	must(setSchedule(w))
	setAutoUpdate(name, true)
	say("'%s' is updated by itself: every day in %s, host time, restarted only for a new snapshot", name, s.Window)
	if s.MinAge != "" {
		say("only to snapshots at least %s old", s.MinAge)
	}
	if c.Pin != "" {
		say("but not while it is pinned to snapshot %s (kaetzli start%s --snapshot latest)", c.Pin, hint(name))
	}
	if c.Health == "" {
		say("it goes back if ssh does not come up; to check your workload too: kaetzli restart%s --health CMD", hint(name))
	}
}

func setAutoUpdate(name string, on bool) {
	mustLock(name)
	defer unlock()
	file := filepath.Join(machineDir(name), "config.json")
	var c config
	must(readJSON(file, &c))
	c.AutoUpdate = on
	must(writeJSON(file, c))
}

// autoMachines are the ones to update, by name.
func autoMachines() ([]string, map[string]config) {
	entries, _ := os.ReadDir(filepath.Join(dataDir(), "machines")) // sorted
	var names []string
	configs := map[string]config{}
	for _, e := range entries {
		var c config
		if readJSON(filepath.Join(machineDir(e.Name()), "config.json"), &c) == nil && c.AutoUpdate {
			names = append(names, e.Name())
			configs[e.Name()] = c
		}
	}
	return names, configs
}

// settleSchedule takes the schedule away with its last machine.
func settleSchedule() {
	if names, _ := autoMachines(); len(names) > 0 || !isFile(scheduleFile()) {
		return
	}
	dropSchedule()
	_ = os.Remove(scheduleFile())
}

func autoStatus() {
	names, _ := autoMachines()
	if len(names) == 0 {
		fmt.Println("off: no machine is updated by itself (kaetzli auto-update on [NAME])")
		return
	}
	s := readSchedule()
	fmt.Printf("every day   %s, host time\n", s.Window)
	if s.MinAge != "" {
		fmt.Printf("snapshots   at least %s old\n", s.MinAge)
	}
	fmt.Printf("machines    %s\n", strings.Join(names, " "))
	if s.Tell != "" {
		fmt.Printf("on failure  %s\n", s.Tell)
	}
	if s.Last == nil {
		fmt.Println("last run    none yet")
		return
	}
	how := "ok"
	if !s.Last.OK {
		how = "failed (" + scheduleLog() + ")"
	}
	fmt.Printf("last run    %s, %s\n", s.Last.At.Local().Format("2006-01-02 15:04"), how)
	for _, l := range s.Last.Report {
		fmt.Printf("            %s\n", l)
	}
}

func autoRun(now bool) {
	names, configs := autoMachines()
	if len(names) == 0 {
		say("no machine is updated by itself (kaetzli auto-update on [NAME])")
		return
	}
	s := readSchedule()
	window, err := rollout.ParseWindow(s.Window)
	if err != nil {
		die("%s: %v", scheduleFile(), err)
	}
	last := lastRun{At: time.Now(), OK: true}
	report := func(ok bool, format string, a ...any) {
		last.OK = last.OK && ok
		last.Report = append(last.Report, fmt.Sprintf(format, a...))
		say(format, a...)
	}

	var arches []string
	for _, n := range names {
		if a := configs[n].Arch; !contains(arches, a) {
			arches = append(arches, a)
		}
	}
	slices.Sort(arches)
	for _, a := range arches {
		if err := autoFetch(a, s.MinAge); err != nil {
			report(false, "the newest snapshot (%s) could not be fetched", a)
		}
	}

	for i, n := range names {
		from, to := autoStep(n)
		if to == "" {
			continue
		}
		// The window again for each: the one before may have taken long, and a timer that
		// was due while the host slept fires when it wakes.
		if !now && !window.Contains(time.Now()) {
			report(true, "'%s' stays on %s: outside its window (%s)", n, from, window)
			continue
		}
		err := passThrough("restart", n)
		if on, _ := booted(n); err != nil {
			report(false, "'%s' was not updated to %s: kaetzli restart failed", n, to)
		} else if on != to {
			why := "did not come up"
			if configs[n].Health != "" {
				why += ", or its health check did not pass"
			}
			report(false, "'%s' went back to %s: %s %s", n, on, to, why)
		} else {
			report(true, "'%s' went from %s to %s", n, from, to)
			continue
		}
		// What failed on one machine may on the next.
		if after := names[i+1:]; len(after) > 0 {
			report(false, "not looked at after that: %s", strings.Join(after, " "))
		}
		break
	}
	if len(last.Report) == 0 {
		report(true, "nothing to do")
	}
	if !last.OK && s.Tell != "" {
		if err := tell(s.Tell, last.Report); err != nil {
			report(false, "the --on-failure command failed: %v", err)
		}
	}
	// As it is now: on or off may have changed it meanwhile.
	if isFile(scheduleFile()) {
		s = readSchedule()
		s.Last = &last
		must(s.save())
	}
	if !last.OK {
		os.Exit(1)
	}
}

// tell runs the user's command, on the host, with the report on its standard input.
func tell(command string, report []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Stdin = strings.NewReader("kaetzli auto-update failed:\n" + strings.Join(report, "\n") + "\n")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return errors.New("not done after a minute")
	}
	return err
}

// warnAutoUpdate is list's word on a last run that failed.
func warnAutoUpdate() {
	if s := readSchedule(); s.Last != nil && !s.Last.OK {
		fmt.Fprintf(os.Stderr, "warning: the last auto-update failed, %s: %s (kaetzli auto-update)\n",
			s.Last.At.Local().Format("2006-01-02 15:04"), strings.Join(s.Last.Report, "; "))
	}
}

// autoStep is the snapshot a machine runs and the newer one it is to run, "" for none:
// also if it is stopped, pinned, or somebody's `kaetzli run`, whose terminal it would leave.
func autoStep(name string) (from, to string) {
	var c config
	if readJSON(filepath.Join(machineDir(name), "config.json"), &c) != nil || c.Pin != "" || c.Image != "" || c.Cluster != nil {
		return "", ""
	}
	from, background := booted(name)
	if from == "" || !background {
		return "", ""
	}
	if to, err := rollout.Choose(snapshot.Cached(cacheDir(), c.Arch), c.State); err == nil && to > from {
		return from, to
	}
	return from, ""
}

// booted is the snapshot a machine runs, and whether in the background.
func booted(name string) (string, bool) {
	dir := machineDir(name)
	var c config
	var p ports
	if _, ok := running(dir); !ok || readJSON(filepath.Join(dir, "config.json"), &c) != nil ||
		readJSON(filepath.Join(dir, "ports.json"), &p) != nil {
		return "", false
	}
	snap := strings.TrimSuffix(filepath.Base(p.Image), "-"+c.Arch)
	if !snapshot.IsName(snap) {
		return "", false
	}
	return snap, p.Console != ""
}

// autoFetch is `kaetzli update`. A host that has just woken up may not have its network
// yet, so the scheduler's run tries for some minutes.
func autoFetch(a, minAge string) error {
	args := []string{"update", "--arch", a}
	if minAge != "" {
		args = append(args, "--min-age", minAge)
	}
	tries := 1
	if os.Getenv(unitEnv) != "" {
		tries = 5
	}
	for {
		err := passThrough(args...)
		if tries--; err == nil || tries == 0 {
			return err
		}
		time.Sleep(time.Minute)
	}
}

// passThrough runs this launcher again, its output here.
func passThrough(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// installed is this launcher's path, if it will still be there tomorrow.
func installed() (string, error) {
	exe, err := os.Executable()
	if err == nil && strings.Contains(exe, "/go-build") {
		err = errors.New("`go run` leaves no launcher behind to start it with (go install ./go/cmd/kaetzli)")
	}
	return exe, err
}

// launcherEnv is what a launcher the host starts needs to find the same machines and images.
func launcherEnv(more ...string) []string {
	var env []string
	for _, k := range append([]string{"KAETZLI_HOME", "KAETZLI_CACHE", "KAETZLI_RELEASES", "XDG_DATA_HOME", "XDG_CACHE_HOME"}, more...) {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// agentText is the launchd agent's (schedule_darwin.go); here, so that Linux tests it too.
func agentText(exe string, env []string, log string, hour, minute int) string {
	str := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s))
		return "<string>" + b.String() + "</string>"
	}
	vars := ""
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		vars += "\t\t<key>" + k + "</key>" + str(v) + "\n"
	}
	// AbandonProcessGroup: launchd leaves the qemu it restarted alone.
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>` + str(agentLabel) + `
	<key>ProgramArguments</key>
	<array>` + str(exe) + str("auto-update") + str("run") + `</array>
	<key>EnvironmentVariables</key>
	<dict>
` + vars + `	</dict>
	<key>StartCalendarInterval</key>
	<dict>
		<key>Hour</key><integer>` + fmt.Sprint(hour) + `</integer>
		<key>Minute</key><integer>` + fmt.Sprint(minute) + `</integer>
	</dict>
	<key>AbandonProcessGroup</key><true/>
	<key>StandardOutPath</key>` + str(log) + `
	<key>StandardErrorPath</key>` + str(log) + `
</dict>
</plist>
`
}
