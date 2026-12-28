package main

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"
)

func hostMemory() int {
	out, _ := exec.Command("sysctl", "-n", "hw.memsize").Output()
	n, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return int(n >> 20)
}

func canAutostart() error { return errors.New("only on Linux, with systemd") }

func setAutostart(string, bool) {}

func activate(string) error { return nil }

func scoped(_ config, binary string, argv []string) (string, []string) { return binary, argv }
