package main

import (
	"os"
	"runtime"

	"github.com/fwilhe2/kaetzli/go/internal/qemu"
)

const (
	hypervisor  = "KVM (/dev/kvm)"
	installQEMU = "install qemu"
)

// opener is the command that opens a URL in the browser, "" without a desktop: xdg-open
// would start a text browser in this terminal.
func opener() string {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return ""
	}
	return "xdg-open"
}

// accel is the hypervisor for guests of arch, "" when they have to be emulated.
func accel(arch string) string {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil || arch != runtime.GOARCH {
		return ""
	}
	f.Close()
	return qemu.KVM
}
