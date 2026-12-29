package main

import (
	"encoding/xml"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// newAutoHost is a host with a scheduler that writes down what it is asked, a home of its
// own, a mirror whose newest snapshot is snapG, and the launcher outside of go's build
// directory, where a timer would not find it again.
func newAutoHost(t *testing.T) *host {
	t.Helper()
	h := newHost(t)
	d := filepath.Dir(h.argv)
	for _, tool := range []string{"systemctl", "loginctl", "launchctl"} {
		h.write(filepath.Join(d, "bin", tool), "#!/bin/sh\necho \""+tool+" $*\" >> \"$STUB/scheduler\"\n", 0o755)
	}
	h.write(filepath.Join(d, "bin", "systemd-run"), "#!/bin/sh\necho \"systemd-run $*\" >> \"$STUB/scheduler\"\n"+
		"while [ \"$1\" != -- ]; do shift; done; shift; exec \"$@\"\n", 0o755)
	h.write(filepath.Join(d, "scheduler"), "", 0o644)
	h.exe = filepath.Join(d, "kaetzli")
	// Not written here: what a parallel test forks meanwhile would hold it open for writing,
	// and it could not be run ("text file busy").
	if out, err := exec.Command("cp", os.Args[0], h.exe).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h.cached(snapG)
	h.latest(snapG)
	h.env = append(h.env, "HOME="+d, "XDG_CONFIG_HOME="+filepath.Join(d, "config"),
		"KAETZLI_RELEASES=file://"+filepath.Join(d, "mirror"), "TIMEOUT=10")
	return h
}

func (h *host) latest(snap string) { h.write(h.stub("mirror/latest"), snap+"\n", 0o644) }

// around is a window that now is in, or is not.
func around(in bool) string {
	from := time.Now().Add(-time.Hour)
	if !in {
		from = from.Add(3 * time.Hour)
	}
	return from.Format("15:04") + "-" + from.Add(2*time.Hour).Format("15:04")
}

// scheduled is the file the host's scheduler reads.
func (h *host) scheduled() string {
	d := filepath.Dir(h.argv)
	if runtime.GOOS == "darwin" {
		return filepath.Join(d, "Library", "LaunchAgents", agentLabel+".plist")
	}
	return filepath.Join(d, "config", "systemd", "user", "kaetzli-auto-update.timer")
}

func (h *host) want(out string, all ...string) {
	h.t.Helper()
	for _, w := range all {
		if !strings.Contains(out, w) {
			h.t.Errorf("no %q in\n%s", w, out)
		}
	}
}

func TestAutoUpdateRestartsAMachineOnTheNewSnapshot(t *testing.T) {
	t.Parallel()
	h := newAutoHost(t)
	h.ok("start", "dev", "--size", "1M")
	h.want(h.ok("auto-update", "on", "dev", "--window", around(true)), "'dev'", around(true)[:5])
	h.want(h.ok("info", "dev"), "auto-update")

	if out := h.ok("auto-update", "run"); strings.Contains(out, "powering off") {
		t.Errorf("restarted without a new snapshot:\n%s", out)
	}
	h.cached(snapB)
	h.env = append(h.env, "KAETZLI_RELEASES=file://"+h.stub("mirror"), "TIMEOUT=10")
	h.latest(snapB)
	h.want(h.ok("auto-update", "run"), "'dev' stopped", snapB)
	if c := h.config(); !strings.Contains(c, `"good": "`+snapB+`"`) || !strings.Contains(c, `"auto_update": true`) {
		t.Errorf("config.json:\n%s", c)
	}
	h.want(h.ok("auto-update"), "dev", "last run", snapB)
	h.ok("stop", "dev")
	if out := h.ok("auto-update", "run"); strings.Contains(out, "started") {
		t.Errorf("a stopped machine was started:\n%s", out)
	}
}

func TestAutoUpdateOutsideItsWindowOnlyFetches(t *testing.T) {
	t.Parallel()
	h := newAutoHost(t)
	h.ok("start", "dev", "--size", "1M")
	h.ok("auto-update", "on", "dev", "--window", around(false))
	h.cached(snapB)
	h.env = append(h.env, "KAETZLI_RELEASES=file://"+h.stub("mirror"), "TIMEOUT=10")
	h.latest(snapB)
	if out := h.ok("auto-update", "run"); strings.Contains(out, "powering off") || !strings.Contains(out, "outside") {
		t.Errorf("outside the window:\n%s", out)
	}
	h.want(h.ok("auto-update", "run", "--now"), "'dev' stopped")
	h.ok("stop", "dev")
}

func TestAnAutoUpdateThatGoesBackIsAFailure(t *testing.T) {
	t.Parallel()
	h := newAutoHost(t)
	h.ok("start", "dev", "--size", "1M", "--health", "is-it-well")
	h.ok("auto-update", "on", "dev")
	h.cached(snapB)
	h.env = append(h.env, "KAETZLI_RELEASES=file://"+h.stub("mirror"), "TIMEOUT=2")
	h.latest(snapB)
	h.sick(snapB)
	h.refused("went back to "+snapG, "auto-update", "run", "--now")
	h.want(h.ok("auto-update"), "failed", "went back to "+snapG)
	if out := h.ok("auto-update", "run", "--now"); strings.Contains(out, "powering off") {
		t.Errorf("%s was tried again:\n%s", snapB, out)
	}
	h.want(h.ok("list"), "running")
	h.ok("stop", "dev")
}

func TestAFailedAutoUpdateIsReported(t *testing.T) {
	t.Parallel()
	h := newAutoHost(t)
	h.ok("start", "dev", "--size", "1M", "--health", "is-it-well")
	h.ok("auto-update", "on", "dev", "--on-failure", `cat > "$STUB/told"`)
	if m, err := os.Stat(filepath.Join(h.home, "auto-update.json")); err != nil || m.Mode().Perm() != 0o600 {
		t.Errorf("the command may hold a token, and others can read it: %v %v", m.Mode(), err)
	}
	h.want(h.ok("auto-update"), "on failure")
	h.ok("auto-update", "run", "--now")
	if _, err := os.Stat(h.stub("told")); err == nil {
		t.Error("told of a run that went well")
	}
	if out := h.ok("list"); strings.Contains(out, "auto-update") {
		t.Errorf("list warns of a run that went well:\n%s", out)
	}

	h.cached(snapB)
	h.env = append(h.env, "KAETZLI_RELEASES=file://"+h.stub("mirror"), "TIMEOUT=2")
	h.latest(snapB)
	h.sick(snapB)
	h.refused("went back to "+snapG, "auto-update", "run", "--now")
	told := h.read(h.stub("told"))
	h.want(told, "'dev' went back to "+snapG, "its health check")
	if strings.Contains(told, "machines after it") {
		t.Errorf("there is one machine:\n%s", told)
	}
	h.want(h.ok("list"), "warning: the last auto-update failed", "went back to "+snapG)

	// Remembered, and replaced; one that fails is said so, and does not hide the report.
	h.ok("auto-update", "on", "dev", "--window", "01:00-02:00")
	h.want(h.ok("auto-update"), "on failure")
	h.ok("auto-update", "on", "dev", "--on-failure", "echo no route >&2; exit 3")
	h.latest("20260103.000000-3") // which cannot be fetched
	h.refused("no route", "auto-update", "run", "--now")
	h.want(h.ok("auto-update"), "could not be fetched", "--on-failure command failed: exit status 3")
	h.ok("auto-update", "on", "dev", "--on-failure", "")
	if out := h.ok("auto-update"); strings.Contains(out, "on failure") {
		t.Errorf("not taken away:\n%s", out)
	}
	h.ok("stop", "dev")
}

// What cannot be reached tonight must not keep a machine from what was fetched before.
func TestAnAutoUpdateWithoutReleasesUsesTheCacheAndFails(t *testing.T) {
	t.Parallel()
	h := newAutoHost(t)
	h.ok("start", "dev", "--size", "1M")
	h.ok("auto-update", "on", "dev")
	h.cached(snapB) // and no releases
	h.env = append(h.env, "TIMEOUT=10")
	h.refused("'dev' stopped", "auto-update", "run", "--now")
	h.want(h.ok("auto-update"), "failed", "could not be fetched")
	h.ok("stop", "dev")
}

func TestAutoUpdateLeavesPinnedMachinesAlone(t *testing.T) {
	t.Parallel()
	h := newAutoHost(t)
	h.ok("start", "dev", "--size", "1M", "--snapshot", snapG)
	h.want(h.ok("auto-update", "on", "dev"), "pinned")
	h.cached(snapB)
	h.env = append(h.env, "KAETZLI_RELEASES=file://"+h.stub("mirror"), "TIMEOUT=10")
	h.latest(snapB)
	if out := h.ok("auto-update", "run", "--now"); strings.Contains(out, "powering off") {
		t.Errorf("a pinned machine was restarted:\n%s", out)
	}
	h.ok("stop", "dev")
}

func TestAutoUpdateRefuses(t *testing.T) {
	t.Parallel()
	h := newAutoHost(t)
	h.refused("no machine 'dev'", "auto-update", "on", "dev")
	h.start()
	h.refused("not a snapshot", "auto-update", "on", "dev")
	h.ok("stop", "dev")
	h.refused("not a window", "auto-update", "on", "dev", "--window", "4")
	h.refused("not an age", "auto-update", "on", "dev", "--min-age", "x")
	h.refused("usage: kaetzli auto-update", "auto-update", "sometimes")
	h.refused("usage: kaetzli auto-update", "auto-update", "run", "--later")
	if _, err := os.Stat(h.scheduled()); err == nil {
		t.Error("refused, and scheduled")
	}
}

func TestTheScheduleGoesWithTheLastMachine(t *testing.T) {
	t.Parallel()
	h := newAutoHost(t)
	for _, n := range []string{"dev", "two"} {
		h.ok("start", n, "--size", "1M")
		h.ok("stop", n)
		h.ok("auto-update", "on", n, "--window", "03:10-04:00", "--min-age", "3d")
	}
	h.want(h.ok("auto-update"), "03:10-04:00", "3d", "dev", "two")
	h.read(h.scheduled())
	h.ok("auto-update", "off", "dev")
	h.read(h.scheduled())
	h.ok("rm", "two", "--yes")
	if _, err := os.Stat(h.scheduled()); err == nil {
		t.Error("still scheduled without a machine")
	}
	h.want(h.ok("auto-update"), "off")
}

// Of a service, whose processes end with it.
func TestQEMUOutlivesTheServiceThatStartedIt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd's")
	}
	t.Parallel()
	h := newAutoHost(t)
	h.ok("start", "dev", "--size", "1M")
	if s := h.read(h.stub("scheduler")); s != "" {
		t.Errorf("a scope from a terminal: %s", s)
	}
	h.ok("stop", "dev")
	h.env = append(h.env, unitEnv+"=1")
	h.ok("start", "dev")
	h.want(h.read(h.stub("scheduler")), "systemd-run --user --scope")
	h.ok("stop", "dev")
}

func TestTheAgentIsXML(t *testing.T) {
	text := agentText("/a & b/kaetzli", []string{"PATH=/opt/homebrew/bin:/usr/bin", "KAETZLI_HOME=/<x>"}, "/l.log", 4, 5)
	d := xml.NewDecoder(strings.NewReader(text))
	for {
		if _, err := d.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("%v in\n%s", err, text)
		}
	}
	for _, w := range []string{"/a &amp; b/kaetzli", "/opt/homebrew/bin", "<integer>5</integer>", "AbandonProcessGroup"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
	if _, err := exec.LookPath("plutil"); err == nil {
		f := filepath.Join(t.TempDir(), "x.plist")
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("plutil", "-lint", f).CombinedOutput(); err != nil {
			t.Errorf("%v: %s", err, out)
		}
	}
}
