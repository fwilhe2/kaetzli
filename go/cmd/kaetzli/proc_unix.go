//go:build linux || darwin

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// detach starts qemu in a session of its own, so closing the terminal that ran `start`
// does not take the guest with it, and returns its pid. qemu's own output goes to log.
func detach(binary string, argv []string, log string) (int, error) {
	out, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	cmd := exec.Command(binary, argv...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	return pid, cmd.Process.Release()
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func kill(pid int) { _ = syscall.Kill(pid, syscall.SIGTERM) }

// killAndWait ends qemu and waits until it is gone. One this process started is its child
// even after Release, and a child that exited stays a zombie, alive to kill(pid, 0), until
// it is reaped: so reap it, and poll only for one that is not ours.
func killAndWait(pid int) {
	kill(pid)
	if _, err := syscall.Wait4(pid, nil, 0, nil); err == nil {
		return
	}
	for alive(pid) {
		time.Sleep(200 * time.Millisecond)
	}
}

// runDir is where a machine's sockets are: the console, which logs in without a password,
// and QMP, which can do what the user can. A directory only the user can enter, and a short
// one, since a socket's path has to fit in 104 bytes (macOS) and a machine's may not.
func runDir(dir string) string {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = os.TempDir() // on macOS the user's own
	}
	abs, _ := filepath.Abs(dir)
	return filepath.Join(base, fmt.Sprintf("kaetzli-%d-%.6x", os.Getuid(), sha256.Sum256([]byte(abs))))
}

// private says whether dir is a directory of the user's that nobody else can use. In /tmp
// anyone could have made it first.
func private(dir string) error {
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode().Perm()&0o077 != 0 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return fmt.Errorf("%s is not a directory only you can use; remove it", dir)
	}
	return nil
}

var held *os.File // the locked machine's, for as long as this process runs

// lock keeps two launchers from changing one machine at once. qemu does not inherit it.
func lock(dir string) bool {
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil || syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false
	}
	held = f
	return true
}

func unlock() { held.Close() }

// exited says whether qemu, a child of this process, has ended. Its parent is told so by the
// kernel; running only infers it from a command line, and one unreadable moment under load
// would condemn a good snapshot.
func exited(pid int) bool {
	done, err := syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
	return done == pid || err != nil && !alive(pid)
}

// allocated is what a sparse file takes on the disk.
func allocated(st os.FileInfo) int64 { return st.Sys().(*syscall.Stat_t).Blocks * 512 }

// running is qemu's pid while the machine runs. A pid alone could be reused by anything,
// so its command line has to name the machine's console log, as every one of them does.
func running(dir string) (int, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "qemu.pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || !alive(pid) {
		return 0, false
	}
	abs, _ := filepath.Abs(filepath.Join(dir, "console.log"))
	if !strings.Contains(commandLine(pid), abs) {
		return 0, false
	}
	return pid, true
}

// commandLine is a process's, from /proc, or from ps where there is none (macOS).
func commandLine(pid int) string {
	proc := "/proc/" + strconv.Itoa(pid)
	for until := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
		b, err := readOnce(proc + "/cmdline")
		if err != nil {
			break
		}
		// Empty for a zombie, and for a moment while systemd-run becomes qemu (scoped).
		stat, _ := os.ReadFile(proc + "/stat")
		if len(b) > 0 || strings.Contains(string(stat), ") Z ") || time.Now().After(until) {
			return string(b)
		}
	}
	return psCommandLine(pid)
}

// readOnce reads a file of /proc in one call. In pieces, as os.ReadFile does, the end is
// missing if the process becomes another in between.
func readOnce(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, 256<<10)
	n, err := f.Read(b)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return b[:n], err
}

func psCommandLine(pid int) string {
	out, _ := exec.Command("ps", "-ww", "-o", "args=", "-p", strconv.Itoa(pid)).Output()
	return string(out)
}

// rawTerminal puts the terminal in raw mode for the console, and returns what undoes it.
// stty, since the standard library has no termios.
func rawTerminal() func() {
	save := exec.Command("stty", "-g")
	save.Stdin = os.Stdin
	state, err := save.Output()
	if err != nil {
		return func() {}
	}
	raw := exec.Command("stty", "raw", "-echo")
	raw.Stdin = os.Stdin
	_ = raw.Run()
	done := false
	return func() {
		if done {
			return
		}
		done = true
		restore := exec.Command("stty", strings.TrimSpace(string(state)))
		restore.Stdin = os.Stdin
		_ = restore.Run()
	}
}
