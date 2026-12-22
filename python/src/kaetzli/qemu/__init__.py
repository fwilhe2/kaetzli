"""The qemu harness: the machine a boot test starts (machine) and the guest it then
drives over the console (console). Machines
to keep are the launcher's (go/cmd/kaetzli)."""

from kaetzli.qemu.console import Failed, Guest
from kaetzli.qemu.machine import Machine, Refused, refuse

__all__ = ["Failed", "Guest", "Machine", "Refused", "refuse"]
