package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The test binary is the launcher when told to be, so these run whole commands.
func TestMain(m *testing.M) {
	if forward := os.Getenv("KAETZLI_TEST_TUNNEL"); forward != "" {
		serveTunnel(forward)
	}
	if os.Getenv("KAETZLI_TEST_MAIN") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// host is a data directory, an image, and a qemu and ssh that only pretend: qemu records its
// arguments and runs until ssh is asked to power it off.
type host struct {
	t               *testing.T
	home, img, argv string
	exe             string // the launcher: the test binary, or a copy of it
	env             []string
}

const stubQEMU = `#!/bin/sh
printf '%s\n' "$@" > "$STUB/argv"
[ ! -e "$STUB/broken" ] || exit 1
rm -f "$STUB/off"; touch "$STUB/up"
while [ -d "$STUB" ] && [ ! -e "$STUB/off" ]; do sleep 0.05; done
rm -f "$STUB/up"
`

const stubSSH = `#!/bin/sh
case "$*" in
    *poweroff*) touch "$STUB/off" ;;
    # The health check fails on the image whose path has what $STUB/sick says.
    *is-it-well*) echo "not well"; [ ! -e "$STUB/sick" ] || ! grep -q "$(cat "$STUB/sick")" "$STUB/argv"; exit ;;
esac
[ -e "$STUB/up" ]
`

func newHost(t *testing.T) *host {
	t.Helper()
	d := t.TempDir()
	h := &host{t: t, exe: os.Args[0], home: filepath.Join(d, "Application Support"), img: filepath.Join(d, "img"), argv: filepath.Join(d, "argv")}
	for f, c := range map[string]string{
		"bin/qemu-system-x86_64": stubQEMU, "bin/qemu-system-aarch64": stubQEMU, "bin/ssh": stubSSH,
		"img/rootfs.erofs": "root a", "img/bzImage": "kernel",
		"img/extensions/podman.raw": "p", "img/extensions/podman.dm-verity": "0 8 verity 1 @DEV@ @DEV@\n",
	} {
		h.write(filepath.Join(d, f), c, 0o755)
	}
	h.release("a")
	h.env = append(os.Environ(), "KAETZLI_TEST_MAIN=1", "KAETZLI_HOME="+h.home, "KAETZLI_CACHE="+filepath.Join(d, "cache"),
		"STUB="+d, "TIMEOUT=10", "PATH="+filepath.Join(d, "bin")+":"+os.Getenv("PATH"))
	t.Cleanup(func() { h.write(filepath.Join(d, "off"), "", 0o644) })
	return h
}

func (h *host) write(path, content string, mode os.FileMode) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		h.t.Fatal(err)
	}
}

// release makes the image another one.
func (h *host) release(hash string) {
	h.write(filepath.Join(h.img, "rootfs.cmdline"), `root=/dev/dm-0 dm-mod.waitfor=/dev/vda dm-mod.create="root,,,ro,0 8 verity `+hash+`"`+"\n", 0o644)
}

func (h *host) run(args ...string) (string, error) {
	cmd := exec.Command(h.exe, args...)
	cmd.Env = h.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (h *host) ok(args ...string) string {
	h.t.Helper()
	out, err := h.run(args...)
	if err != nil {
		h.t.Fatalf("kaetzli %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// refused runs a command that has to fail, saying want.
func (h *host) refused(want string, args ...string) {
	h.t.Helper()
	if out, err := h.run(args...); err == nil || !strings.Contains(out, want) {
		h.t.Errorf("kaetzli %s: %v, without %q:\n%s", strings.Join(args, " "), err, want, out)
	}
}

func (h *host) file(name string) string { return filepath.Join(h.home, "machines", "dev", name) }

func (h *host) read(path string) string {
	h.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

func (h *host) setVar(content string) {
	h.t.Helper()
	f, err := os.OpenFile(h.file("var.img"), os.O_RDWR, 0)
	if err != nil {
		h.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte(content), 0); err != nil {
		h.t.Fatal(err)
	}
}

func (h *host) wantVar(want string) {
	h.t.Helper()
	f, err := os.Open(h.file("var.img"))
	if err != nil {
		h.t.Fatal(err)
	}
	defer f.Close()
	got := make([]byte, len(want))
	if _, err := f.ReadAt(got, 0); err != nil || string(got) != want {
		h.t.Errorf("/var is %q, not %q (%v)", got, want, err)
	}
}

func (h *host) start(args ...string) string {
	h.t.Helper()
	return h.ok(append([]string{"start", "dev", "--image", h.img, "--size", "1M"}, args...)...)
}

func TestAMachineStartsRestartsAndStops(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.start("--ext", "podman")
	h.refused("is running", "resize", "dev", "2M")
	h.refused("is running", "snapshot", "dev")
	if out := h.ok("restart", "dev", "--mem", "4096"); !strings.Contains(out, "'dev' stopped") || !strings.Contains(out, "4096 MB, 2 CPUs, extensions: podman") {
		t.Errorf("restart:\n%s", out)
	}
	h.ok("stop", "dev")
	if out := h.ok("list"); !strings.Contains(out, "stopped") {
		t.Errorf("list:\n%s", out)
	}
	h.ok("rm", "dev", "--yes")
}

func TestSnapshotsOfVar(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.start()
	h.ok("stop", "dev")
	h.setVar("one")
	h.ok("snapshot", "dev", "before")
	h.refused("already", "snapshot", "dev", "before")
	h.refused("not a snapshot name", "snapshot", "dev", "../x")
	h.setVar("two")
	if out := h.ok("info", "dev"); !strings.Contains(out, "before") {
		t.Errorf("info does not list it:\n%s", out)
	}
	h.ok("restore", "dev", "before")
	h.wantVar("one")
	h.ok("rm", "dev", "before")
	h.refused("no snapshot", "restore", "dev", "before")
}

func TestResizeOnlyGrows(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.start()
	h.ok("stop", "dev")
	h.setVar("kept")
	h.refused("not larger", "resize", "dev", "1M")
	h.ok("resize", "dev", "3M")
	if st, _ := os.Stat(h.file("var.img")); st.Size() != 3<<20 {
		t.Errorf("the disk is %d bytes", st.Size())
	}
	h.wantVar("kept")
}

func TestAnImageDirectorysUpdateCanBeTakenBack(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.start()
	h.ok("stop", "dev")
	h.refused("no copy", "restore", "dev")
	h.setVar("by a")
	h.release("b")
	h.start()
	h.ok("stop", "dev")
	h.setVar("by b")
	h.ok("restore", "dev")
	h.wantVar("by a")
}

func TestAMachineOutlivesTheImageItWasCopiedFrom(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.start("--ext", "podman")
	h.ok("stop", "dev")
	if err := os.RemoveAll(h.img); err != nil {
		t.Fatal(err)
	}
	if out := h.ok("start", "dev"); !strings.Contains(out, "warning") {
		t.Errorf("no warning:\n%s", out)
	}
	h.ok("stop", "dev")
	h.refused("no rootfs.erofs", "start", "dev", "--ext", "debug")
}

func TestRunIsTheMachineInTheForeground(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	done := make(chan string)
	go func() { out, _ := h.run("run", "dev", "--image", h.img, "--size", "1M"); done <- out }()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(h.ok("list"), "running") {
		if time.Now().After(deadline) {
			t.Fatal("it never ran")
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.refused("foreground", "console", "dev")
	h.ok("stop", "dev")
	<-done
	argv := h.read(h.argv)
	for _, want := range []string{"stdio,id=con,mux=on,signal=off,logfile=", "chardev=con,mode=readline", "format=raw,if=none\n"} {
		if !strings.Contains(argv, want) {
			t.Errorf("no %q in\n%s", want, argv)
		}
	}
	if !isFile(h.file("var.img")) {
		t.Error("run did not keep the machine")
	}
}

func TestRunRmKeepsNothing(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.write(filepath.Join(filepath.Dir(h.argv), "broken"), "", 0o644) // qemu exits at once
	_, _ = h.run("run", "--rm", "--image", h.img, "--init", "/bin/bash", "--credential", "a=b,c", "--", "-s")
	argv := h.read(h.argv)
	for _, want := range []string{"init=/bin/bash", "name=opt/io.systemd.credentials/a,string=b,,c\n", "\n-s\n"} {
		if !strings.Contains(argv, want) {
			t.Errorf("no %q in\n%s", want, argv)
		}
	}
	if strings.Contains(argv, "id=var") {
		t.Error("a /var disk nobody asked for")
	}
	if left, _ := os.ReadDir(filepath.Join(h.home, "machines")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestATimeServerIsPassedAndRemembered(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	boots := func(want string, args ...string) {
		t.Helper()
		h.ok(append([]string{"start", "dev"}, args...)...)
		h.ok("stop", "dev")
		_, got, _ := strings.Cut(h.read(h.argv), "FallbackNTP=")
		if got, _, _ = strings.Cut(got, `\n`); got != want {
			t.Errorf("%v: %q, not %q", args, got, want)
		}
	}
	const google = "time1.google.com time2.google.com time3.google.com time4.google.com"
	boots(google, "--image", h.img)
	boots("ntp.example.org 192.0.2.7", "--ntp", "ntp.example.org,192.0.2.7")
	boots("ntp.example.org 192.0.2.7")
	boots("", "--no-ntp")
	boots("")
	boots(google, "--ntp", "default")
}

func TestATimeServerJoinsTheUsersOwnTmpfiles(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.ok("start", "dev", "--image", h.img, "--credential", "tmpfiles.extra=d /run/mine")
	h.ok("stop", "dev")
	argv := h.read(h.argv)
	if !strings.Contains(argv, "string=d /run/mine\nf+ /run/systemd/timesyncd.conf.d/") || strings.Count(argv, "tmpfiles.extra") != 1 {
		t.Errorf("not one credential with both:\n%s", argv)
	}
}

// qemu refuses a longer fw_cfg name, which the stand-in here would not.
func TestTheCredentialFitsQEMU(t *testing.T) {
	if n := len("opt/io.systemd.credentials/" + ntpCredential); n > 55 {
		t.Errorf("%d characters", n)
	}
}

func TestOptionsThatMakeNoSense(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.refused("only run", "start", "dev", "--rm")
	h.refused("NAME=VALUE", "start", "dev", "--credential", "x")
	h.refused("not a time server", "start", "dev", "--ntp", "a;reboot")
	h.refused("not a time server", "start", "dev", "--ntp", "")
	h.refused("amd64 or arm64", "start", "dev", "--arch", "riscv64")
	other := "arm64"
	if runtime.GOARCH == other {
		other = "amd64"
	}
	h.start()
	h.ok("stop", "dev")
	h.refused("is "+runtime.GOARCH, "start", "dev", "--arch", other)
}

func TestTwoAtOnceDoNotTouchOneMachine(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.start()
	h.ok("stop", "dev")
	if !lock(h.home + "/machines/dev") {
		t.Fatal("no lock")
	}
	h.refused("another kaetzli", "resize", "dev", "2M")
}

// The console logs in without a password and QMP can run commands on the host: neither may
// be reachable by the host's other users, as a TCP port is.
func TestTheConsoleAndQMPAreSocketsOnlyWeCanReach(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.start()
	argv := h.read(h.argv)
	if strings.Contains(argv, "tcp:127.0.0.1:") && strings.Count(argv, "tcp:127.0.0.1:") != 1 || strings.Contains(argv, "host=127.0.0.1") {
		t.Errorf("a TCP port besides ssh's forward:\n%s", argv)
	}
	m := regexp.MustCompile(`path=(.*)/console\.sock,`).FindStringSubmatch(argv)
	if m == nil || !strings.Contains(argv, "unix:"+m[1]+"/qmp.sock,") {
		t.Fatalf("no sockets:\n%s", argv)
	}
	if st, err := os.Stat(m[1]); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("%s: %v, %v", m[1], st, err)
	}
	h.ok("stop", "dev")
	if _, err := os.Stat(m[1]); err == nil {
		t.Errorf("%s is left behind", m[1])
	}
}

func TestASocketDirectoryOfSomeoneElsesIsRefused(t *testing.T) {
	d := t.TempDir()
	open, link := filepath.Join(d, "open"), filepath.Join(d, "link")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(open, link); err != nil {
		t.Fatal(err)
	}
	if err := private(open); err != nil {
		t.Error(err)
	}
	if private(link) == nil {
		t.Error("a symlink is taken")
	}
	if err := os.Chmod(open, 0o770); err != nil {
		t.Fatal(err)
	}
	if private(open) == nil {
		t.Error("a directory others can write is taken")
	}
}

func TestAWrongImageDirectoryLeavesNoMachine(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.refused("no rootfs.erofs there", "start", "dev", "--image", t.TempDir())
	if _, err := os.Stat(h.file("")); err == nil {
		t.Error("a machine was made")
	}
}

// A checkout's output/ with nothing built, only what tools/fetch-image.sh downloaded.
func TestOutputWithoutABuildIsTheFetchedImage(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	out := filepath.Join(t.TempDir(), "output")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(h.img, filepath.Join(out, "boot-image")); err != nil {
		t.Fatal(err)
	}
	h.ok("start", "dev", "--image", out, "--size", "1M")
	h.ok("stop", "dev")
}

// An update from a mirror directory: refused without the attestation `kaetzli mirror` saves
// beside SHA256SUMS, unless told to do without.
func TestUpdateFromAMirrorNeedsItsAttestation(t *testing.T) {
	h := newHost(t)
	const snap = "20261104.163955-812"
	dir := filepath.Join(t.TempDir(), "mirror")
	var sums string
	for _, a := range []string{"rootfs-amd64.erofs", "rootfs-amd64.cmdline", "kernel-amd64"} {
		h.write(filepath.Join(dir, "download", snap, a), a, 0o644)
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(a)), a)
	}
	h.write(filepath.Join(dir, "download", snap, "SHA256SUMS"), sums, 0o644)
	h.write(filepath.Join(dir, "latest"), snap+"\n", 0o644)

	h.refused("only for a mirror", "update", "--no-attest")
	h.env = append(h.env, "KAETZLI_RELEASES=file://"+dir)
	h.refused("SHA256SUMS.sigstore.json", "update", "--arch", "amd64")
	h.refused("SHA256SUMS.sigstore.json", "mirror", filepath.Join(t.TempDir(), "copy"), "--arch", "amd64")
	h.refused("usage: kaetzli mirror", "mirror")
	h.refused("not a snapshot name", "mirror", t.TempDir(), "../x")
	out := h.ok("update", "--no-attest", "--arch", "amd64")
	if !strings.Contains(out, "not attested") {
		t.Errorf("update --no-attest does not say so:\n%s", out)
	}
	if out := h.ok("update", "--arch", "amd64"); !strings.Contains(out, "and cached") {
		t.Errorf("a second update:\n%s", out)
	}
	h.env = append(h.env, "KAETZLI_RELEASES=file://media/kaetzli")
	h.refused("file:///", "update")
}

const snapG, snapB = "20260101.000000-1", "20260102.000000-2"

// cached puts snapshots in the cache, as Fetch leaves them, with no releases to reach.
func (h *host) cached(names ...string) {
	d := filepath.Dir(h.argv)
	for _, n := range names {
		at := filepath.Join(d, "cache", n+"-"+runtime.GOARCH)
		for f, c := range map[string]string{"rootfs.erofs": "root " + n, "bzImage": "kernel", "SHA256SUMS": "",
			"rootfs.cmdline": "root=/dev/dm-0 dm-mod.waitfor=/dev/vda dm-mod.create=\"root,,,ro,0 8 verity " + n + "\"\n"} {
			h.write(filepath.Join(at, f), c, 0o644)
		}
	}
	h.env = append(h.env, "KAETZLI_RELEASES=http://127.0.0.1:9", "TIMEOUT=2")
}

func (h *host) sick(image string) { h.write(filepath.Join(filepath.Dir(h.argv), "sick"), image, 0o644) }

func (h *host) config() string { return h.read(h.file("config.json")) }

func TestAnUpdateThatFailsTheHealthCheckGoesBack(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.cached(snapG)
	h.ok("start", "dev", "--size", "1M", "--health", "is-it-well")
	h.ok("stop", "dev")
	h.setVar("by g")
	h.cached(snapB)
	h.sick(snapB)
	out := h.ok("start", "dev") // remembered
	for _, want := range []string{"the health check did not pass", "not well", "back to " + snapG, "/var is as " + snapG + " left it"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	h.ok("stop", "dev")
	h.wantVar("by g")
	if out := h.ok("start", "dev"); strings.Contains(out, snapB) {
		t.Errorf("%s was tried again:\n%s", snapB, out)
	}
	h.ok("stop", "dev")
	if out := h.ok("start", "dev", "--no-health", "--snapshot", snapB); strings.Contains(out, "health") {
		t.Errorf("--no-health:\n%s", out)
	}
	h.ok("stop", "dev")
}

// A workload that fails on the image it ran on before is not the image's fault: marking it
// bad would move the machine to an older one, with a /var that one may not read.
func TestAHealthCheckThatFailsOnTheLastGoodImageLeavesItGood(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.cached(snapG, snapB)
	h.ok("start", "dev", "--size", "1M", "--health", "is-it-well")
	h.ok("stop", "dev")
	h.sick(snapB)
	h.refused("is running, but the health check did not pass", "start", "dev")
	if c := h.config(); !strings.Contains(c, `"good": "`+snapB+`"`) || strings.Contains(c, `"bad"`) {
		t.Errorf("config.json:\n%s", c)
	}
	if out := h.ok("list"); !strings.Contains(out, "running") {
		t.Errorf("not left running for a look:\n%s", out)
	}
	h.ok("stop", "dev")
}

// The first start: nothing to go back to, and nothing says the image is at fault.
func TestAHealthCheckThatNeverPassedCondemnsNoImage(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.cached(snapB)
	h.sick(snapB)
	h.refused("the health check did not pass", "start", "dev", "--size", "1M", "--health", "is-it-well")
	if c := h.config(); strings.Contains(c, `"good"`) || strings.Contains(c, `"bad"`) {
		t.Errorf("config.json:\n%s", c)
	}
	h.ok("stop", "dev")
	h.refused("--health needs a command", "start", "dev", "--health", " ")
}
