//go:build unix

package main

import (
	"os/exec"
	"testing"
	"time"
)

func TestExitedIsWhatTheKernelSays(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	// Nothing names a machine here: neither its command line nor a qemu.pid.
	if exited(pid) {
		t.Fatal("a live child has exited")
	}
	_ = cmd.Process.Kill()
	for until := time.Now().Add(5 * time.Second); !exited(pid); time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("a killed child has not exited")
		}
	}
	if !exited(pid) {
		t.Error("a child that was reaped is back")
	}
}
