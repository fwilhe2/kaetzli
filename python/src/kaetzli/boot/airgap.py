"""test/airgap.py: boot without an internet and require that the guest tries to reach
nothing on it, so a compiled-in default server (resolved's and timesyncd's fallbacks) or
a component that phones home fails, rather than being found in someone's air gap.

    ./test/airgap.py [rootfs.erofs] [bzImage]

Overrides, from the environment:
  IDLE       seconds to watch once booted  (default 60)
  SYSEXTS    extensions to attach          (default none)
  TIMEOUT    seconds to wait               (default 300)
  MEM/CPUS   guest size                    (default 1024 / 2)
  LOG        console transcript            (default output/airgap-test.log; the packets
                                            are beside it, .pcap, for tcpdump or Wireshark)

qemu's user network with restrict=on forwards nothing, and its DHCP then announces neither
a router nor a DNS server. Without a route a leak would die in the guest's kernel and look
like silence, so a .network file, passed as a credential, adds the default route a real
isolated network has: packets leave the NIC and qemu drops them.

The packets are counted by qemu (filter-dump), outside the guest and from its first one,
rather than by a rule in the guest that misses early boot. The guest also looks a name up:
with no DNS server announced that must go nowhere, and resolved's fallback servers show only
when something asks. Last it sends one packet on purpose, to an address reserved for
documentation: a capture without it proves nothing.
"""

from __future__ import annotations

import ipaddress
import os
import struct
import sys
from collections import Counter
from pathlib import Path
from typing import NamedTuple

from kaetzli.boot import boot, run
from kaetzli.qemu import Refused

CONTROL_ADDRESS, CONTROL_PORT = "192.0.2.1", 9  # RFC 5737's TEST-NET-1, discard

LOOKUP = "example.com"

# Before the image's 20-wired.network, which it otherwise repeats.
NETWORK = """\
[Match]
Name=en* eth*
[Network]
DHCP=yes
IPv6AcceptRA=yes
[Route]
Gateway=10.0.2.2
GatewayOnLink=yes
"""

# What qemu's user network is, and what never leaves a link: not the internet.
LOCAL = [
    ipaddress.ip_network(n)
    for n in (
        "10.0.2.0/24", "0.0.0.0/32", "255.255.255.255/32", "169.254.0.0/16", "224.0.0.0/24",
        "fec0::/64", "::/128", "fe80::/10", "ff01::/16", "ff02::/16",
    )
]  # fmt: skip
PROTOCOLS = {1: "icmp", 6: "tcp", 17: "udp", 58: "icmp6"}


class Sent(NamedTuple):
    address: str
    protocol: str
    port: int  # 0 for a protocol without ports
    query: str  # the name a DNS query asks for

    def __str__(self) -> str:
        port = f"/{self.port}" if self.port else ""
        query = f" ({self.query})" if self.query else ""
        return f"{self.address} {self.protocol}{port}{query}"


CONTROL = Sent(CONTROL_ADDRESS, "udp", CONTROL_PORT, "")


def _dns_name(message: bytes) -> str:
    """The first question's name, or "" when there is none to read."""
    labels, at = [], 12
    while at < len(message) and (size := message[at]):
        label = message[at + 1 : at + 1 + size]
        if size > 63 or len(label) < size:
            return ""
        labels.append(label.decode("ascii", "replace"))
        at += 1 + size
    return ".".join(labels)


def _sent(frame: bytes) -> Sent | None:
    """Where an Ethernet frame is going, or None when that is the local network."""
    kind, ip = frame[12:14], frame[14:]
    if kind == b"\x08\x00" and len(ip) >= 20:
        to, number, l4 = ipaddress.ip_address(ip[16:20]), ip[9], ip[(ip[0] & 15) * 4 :]
    elif kind == b"\x86\xdd" and len(ip) >= 40:
        to, number, l4 = ipaddress.ip_address(ip[24:40]), ip[6], ip[40:]
    else:
        return None
    if any(to in net for net in LOCAL):
        return None
    protocol = PROTOCOLS.get(number, f"protocol-{number}")
    port = int.from_bytes(l4[2:4], "big") if protocol in ("tcp", "udp") else 0
    query = _dns_name(l4[8:]) if (protocol, port) == ("udp", 53) else ""
    return Sent(str(to), protocol, port, query)


def outbound(capture: bytes) -> Counter[Sent]:
    """What a pcap says went past the local network, counted by destination."""
    order = {b"\xd4\xc3\xb2\xa1": "<", b"\xa1\xb2\xc3\xd4": ">"}.get(capture[:4])
    if order is None or struct.unpack_from(f"{order}I", capture, 20) != (1,):
        raise ValueError("not an Ethernet pcap")
    got: Counter[Sent] = Counter()
    at = 24
    while at + 16 <= len(capture):
        size = struct.unpack_from(f"{order}I", capture, at + 8)[0]
        frame = capture[at + 16 : at + 16 + size]
        at += 16 + size
        if len(frame) == size and (sent := _sent(frame)):
            got[sent] += 1
    return got


def judge(sent: Counter[Sent]) -> str:
    """Why the test fails, or "" when only the control packet left."""
    if not sent[CONTROL]:
        return (
            f"the packet sent on purpose to {CONTROL_ADDRESS} is not in the capture, so an "
            "empty one proves nothing (no default route?)"
        )
    leaks = [(to, n) for to, n in sent.most_common() if to != CONTROL]
    if not leaks:
        return ""
    total = sum(n for _, n in leaks)
    lines = "".join(f"\n   {n:>4}  {to}" for to, n in leaks)
    return f"{total} packet{'s' if total != 1 else ''} for the internet:{lines}"


def main(argv: list[str]) -> int:
    b = boot(argv, init="/usr/lib/systemd/systemd", log="output/airgap-test.log")
    idle = int(os.environ.get("IDLE") or "60")
    capture = Path(b.log).with_suffix(".pcap")

    def test() -> None:
        m = b.machine
        if m.profile != "pc" or m.secureboot:
            raise Refused("test/airgap.py boots the pc profile, without SECUREBOOT")
        if "," in str(capture):
            raise Refused(f"qemu cannot write to a path with a comma: {capture}")
        m.nic_args = [
            "-nic", "user,model=virtio-net-pci,id=net0,restrict=on",
            "-object", f"filter-dump,id=dump0,netdev=net0,file={capture}",
        ]  # fmt: skip
        m.fwcfg_credentials.append(f"network.network.10-airgap={NETWORK}")
        m.setup()
        m.preflight()
        capture.parent.mkdir(parents=True, exist_ok=True)
        capture.unlink(missing_ok=True)
        with b.guest("airgap", diagnose="ip route; systemctl --failed --no-pager") as guest:
            guest.login(os.environ.get("LOGIN_USER") or "root")
            print(f">> watching for {idle}s once the boot is done", flush=True)
            guest.mark()
            guest.send(
                "echo STATE'='$(systemctl is-system-running --wait)'|'; "
                f"timeout 5 getent hosts {LOOKUP}; sleep {idle}; "
                f"echo > /dev/udp/{CONTROL_ADDRESS}/{CONTROL_PORT}; "
                "sleep 1; echo AIRGAP'-DONE'"
            )
            if not guest.wait(r"STATE=([a-z-]*)\|", guest.deadline - guest.clock()):
                guest.fail("the boot never finished")
            if guest.group() != "running":
                guest.fail(f"the system is {guest.group()}, not running, without an internet")
            if not guest.wait("AIRGAP-DONE", guest.deadline - guest.clock()):
                guest.fail(f"did not get through {idle}s of idling (raise TIMEOUT?)")
            if why := judge(outbound(capture.read_bytes())):
                guest.fail(f"{why}\n   (all of them: {capture})")
        print(">> airgap OK: nothing was sent past the local network", flush=True)

    return run(test)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
