# Debugging a running machine

The base image includes tools for inspecting systemd, processes, networking, and
containers. The optional `debug` system extension adds tracing, profiling, packet capture,
and JSON utilities.

Attach it to a machine of the launcher (`go run ./go/cmd/kaetzli` in a checkout):

```sh
kaetzli start dev --ext podman,debug
kaetzli ssh --root dev
```

The VM tools attach extension images as read-only dm-verity devices. You can also install an
extension under `/var/lib/extensions`; images loaded from that directory are not verified
with dm-verity.

QEMU can pass extra systemd credentials through fw_cfg without placing them on the kernel
command line:

```sh
kaetzli start dev --credential example=value    # for this boot
```

The guest reads the credential from `/run/credentials/@system/example`.

For a boot that does not get as far as ssh, use a shell as PID 1:
`kaetzli run --rm --init /bin/bash`.

## Start with the base tools

```sh
systemctl --failed
journalctl -b -u <unit>
systemd-analyze critical-chain
ps -ef
lsfd
ip -details address
ss -tunap
nft list ruleset
networkctl status
resolvectl query example.com
crun list
podman inspect <container>  # with the podman extension
```

`/proc/<pid>/` exposes a process's status, limits, cgroups, mounts, file descriptors, and
namespaces. Use `nsenter -t <pid> -a` to enter its namespaces.

## Expected boot messages

On a typical QEMU boot, the system reaches `running` in about three seconds, and the
journal has no entries at `err` priority. The following console messages are expected and
harmless:

| Message | Why |
| --- | --- |
| `x86/CPU: Model not found in latest microcode list` | Microcode is the host's job; a guest cannot load it. `vulnerabilities/old_microcode` reads `Not affected`. |
| `Processor Platform Limit event detected, but not handled` | qemu's ACPI raises a frequency limit; `CONFIG_CPU_FREQ` is off, since a guest does not scale its CPUs. |
| `fail to add MMCONFIG information` | qemu's default `pc` (i440fx) machine has no PCIe extended config space. Every device is conventional PCI or virtio. |
| `tmp.mount: x-systemd.graceful-option=usrquota … suppressing` | systemd asks for `/tmp` quotas only if the kernel has them; `CONFIG_QUOTA` is off. `/tmp` is still `1777,nosuid,nodev`, capped at half of RAM. |

Inspect `/sys/block/dm-*/dm/name` and `ro` to confirm that the root and each extension are
read-only verity devices. `systemd-sysext status` lists the extensions merged into `/usr`,
and `test/verity.py` checks that a tampered image is rejected. The image does not include
`dmsetup` or `veritysetup`.

One known discrepancy remains under investigation: in a guest, `spectre_v2` may report
`BHI: Vulnerable` even when the host reports `Not affected`. The guest kernel assumes the
CPU may be affected because a hypervisor can hide the hardware feature used to determine
otherwise. A plain `Vulnerable` status indicates that the software mitigation is inactive.
The project has not yet confirmed whether `CONFIG_MITIGATION_SPECTRE_BHI` is enabled or
whether the `spectre_bhi=on` command-line option changes the guest report.

## Login and SSH

No account has a password (`/etc/shadow` is all `*`). Access comes from credentials that
the VMM passes to each boot, not from the image:

- **Console.** `login.noauth=yes` lets util-linux `login` skip the
  password check on the serial console and tty1. Only the getty units import it, so sshd
  and `su` are unaffected. Whoever can reach the console already controls the VM. The
  launcher keeps its socket, and qemu's control socket, in a directory only you can enter.
- **SSH.** Keys only: `PasswordAuthentication no`, `KbdInteractiveAuthentication no`,
  `PermitRootLogin prohibit-password`. root's only key is the per-boot credential
  `ssh.authorized_keys.root`, so a boot without one has no root SSH login. `kaetzli ssh`
  logs in as `user`, and as root only with `--root`. sudo is not an option, because the
  image has no setuid files.
- **Exposure.** sshd listens on every interface in the guest, which a general-purpose
  machine or Kubernetes node needs. qemu's user networking forwards only
  `127.0.0.1:2222` (the first free port) on the host, so nothing outside the host reaches
  it.

## DNS and time servers

The image uses the DNS and time servers DHCP announces and has no defaults of its own. Many
networks announce no time server, QEMU's user network among them; the clock is then set at
boot and not corrected afterwards.

The launcher therefore gives its machines Google's time servers, used when neither DHCP nor
`/etc` names one. To choose others, or none; the machine remembers it:

```sh
kaetzli start dev --ntp ntp.example.org
kaetzli start dev --no-ntp
```

In a guest started another way, name a server with:

```sh
mkdir -p /etc/systemd/timesyncd.conf.d
printf '[Time]\nNTP=pool.ntp.org\n' > /etc/systemd/timesyncd.conf.d/50-site.conf
systemctl restart systemd-timesyncd
```

For DNS, set `DNS=` under `[Resolve]` in `/etc/systemd/resolved.conf.d/` and restart
`systemd-resolved`. Changes to `/etc` last across boots when `/var` is a disk.
`timedatectl timesync-status` and `resolvectl status` show what is in use.

## Tools in the debug extension

### strace

Trace system calls for one process, including failed file accesses:

```sh
strace -f -e trace=%file -e status=failed <command>
strace -f -p "$(systemctl show -P MainPID <unit>)"
strace -c -f <command>
```

Use a temporary systemd drop-in under `/run/systemd/system/<unit>.service.d/` to trace a
service from startup. `/usr` is read-only, `/etc` writable once `systemd-confext` has
merged it, and both `/etc`'s changes and `/var` are temporary unless a disk is attached.

### perf

`perf trace` traces system calls; `perf record`, `stat`, and `top` profile CPU and events.
Probes are available for kernel functions and user-space functions:

```sh
perf trace -a -e openat --failure
perf stat -a -- sleep 5
perf record -a -g -- sleep 10 && perf report --stdio
perf probe -a <kernel-function>
```

DWARF call graphs and source-level probes are unavailable because the image does not ship
libdw. `perf script` prints events but has no Python or Perl scripting engine. Hardware
counter availability depends on the VMM's virtual PMU.

### bpftool

Inspect loaded BPF programs, attachments, maps, features, and kernel BTF:

```sh
bpftool prog show
bpftool cgroup tree
bpftool net show
bpftool map show
bpftool feature probe kernel
bpftool btf dump file /sys/kernel/btf/vmlinux format c
```

### tcpdump

Capture on an interface or across all interfaces. For container networking, follow traffic
from the container interface to its host bridge and uplink:

```sh
tcpdump -ni any
tcpdump -ni podman0 port 53
tcpdump -ni <uplink> 'tcp port 443'
nsenter -t <pid> -n tcpdump -ni eth0
```

The extension's libpcap is statically linked and supports Linux capture. tcpdump is built
without IPsec decryption support.

### gdbserver

Run gdbserver in the guest and connect from a host with the matching executable, symbols,
and source. Forward the guest port over SSH; gdbserver has no authentication.

```sh
# Guest
gdbserver 127.0.0.1:2345 --attach "$(pidof <program>)"

# Host
kaetzli ssh dev -N -L 2345:127.0.0.1:2345
gdb -ex 'set sysroot rootfs' -ex 'target remote :2345' rootfs/usr/bin/<program>
```

### socat and jq

Use socat to inspect or forward socket traffic; use jq to query JSON output:

```sh
socat - UNIX-CONNECT:/run/podman/podman.sock
socat -v UNIX-LISTEN:/run/proxy.sock,fork UNIX-CONNECT:/run/containerd/containerd.sock
ip -j addr | jq '.[] | {ifname, addr_info}'
nft -j list ruleset | jq '.nftables[] | select(.rule)'
```

## Kernel requirements and limits

Kernel tracing support is built in because `CONFIG_MODULES` is disabled. The kernel
includes kprobes, uprobes, syscall tracepoints, BTF, and tracefs. Function tracing,
`/proc/kcore`, and scheduler statistics are not enabled.

The extension does not include bpftrace, BCC tools, full gdb, or scripting runtimes. The
base's `lsfd` and `resolvectl` cover common `lsof` and `dig` use cases.

`test/debug.py` checks the extension in a booted guest. Its packages install into
`extensions/debug/`; `tools/build-image.sh` assembles the verified image.

`Ctrl-a x` ends a `kaetzli run`. `kaetzli console <name>` attaches to a background VM's
console (`Ctrl-]` detaches); its log is `console.log` in the directory `kaetzli info <name>`
shows.
