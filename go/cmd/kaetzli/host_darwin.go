package main

import (
	"os/exec"
	"runtime"
	"strings"

	"github.com/fwilhe2/kaetzli/go/internal/qemu"
)

const (
	hypervisor  = "Hypervisor.framework"
	installQEMU = "brew install qemu"
)

// opener is the command that opens a URL in the browser.
func opener() string { return "open" }

// accel is the hypervisor for guests of arch, "" when they have to be emulated: in a VM
// without nested virtualisation, as GitHub's macOS runners are.
func accel(arch string) string {
	out, err := exec.Command("sysctl", "-n", "kern.hv_support").Output()
	if err != nil || strings.TrimSpace(string(out)) != "1" || arch != runtime.GOARCH {
		return ""
	}
	return qemu.HVF
}
