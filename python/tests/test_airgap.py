"""test/airgap.py: what a capture of the guest's NIC says left for the internet."""

import ipaddress
import struct

import pytest

from kaetzli.boot import airgap
from kaetzli.boot.airgap import Sent

GUEST4, GUEST6 = "10.0.2.15", "fec0::5054:ff:fe12:3456"


def query(name):
    labels = b"".join(bytes([len(p)]) + p.encode() for p in name.split(".")) + b"\0"
    return struct.pack("!6H", 1, 0x100, 1, 0, 0, 0) + labels + struct.pack("!2H", 1, 1)


def packet(dst, proto=17, port=53, payload=b""):
    """An Ethernet frame from the guest; the ports lead a UDP and a TCP header alike."""
    l4 = struct.pack("!2H", 40000, port) + bytes(4 if proto == 17 else 16) + payload
    to = ipaddress.ip_address(dst)
    if to.version == 4:
        src = ipaddress.ip_address(GUEST4).packed
        head = struct.pack("!BBHHHBBH", 0x45, 0, 20 + len(l4), 0, 0, 64, proto, 0)
        return bytes(12) + b"\x08\x00" + head + src + to.packed + l4
    src = ipaddress.ip_address(GUEST6).packed
    head = struct.pack("!IHBB", 6 << 28, len(l4), proto, 64)
    return bytes(12) + b"\x86\xdd" + head + src + to.packed + l4


def pcap(*frames, order="<"):
    out = struct.pack(f"{order}IHHiIII", 0xA1B2C3D4, 2, 4, 0, 0, 65536, 1)
    for f in frames:
        out += struct.pack(f"{order}4I", 0, 0, len(f), len(f)) + f
    return out


CONTROL = packet(airgap.CONTROL_ADDRESS, port=airgap.CONTROL_PORT)


def test_a_leak_is_named_and_counted():
    leak = packet("1.1.1.1", payload=query("time1.google.com"))
    tcp = packet("2606:4700:4700::1111", proto=6, port=443)
    assert airgap.outbound(pcap(leak, leak, tcp)) == {
        Sent("1.1.1.1", "udp", 53, "time1.google.com"): 2,
        Sent("2606:4700:4700::1111", "tcp", 443, ""): 1,
    }


@pytest.mark.parametrize(
    "dst",
    ["10.0.2.2", "10.0.2.15", "255.255.255.255", "224.0.0.22", "169.254.1.1",
     "fe80::2", "ff02::16", "fec0::3"],
)  # fmt: skip
def test_the_local_network_is_not_the_internet(dst):
    assert airgap.outbound(pcap(packet(dst))) == {}


@pytest.mark.parametrize("dst", ["10.0.3.1", "192.168.1.1", "224.0.1.1", "2001:db8::1"])
def test_everything_past_it_is(dst):
    assert len(airgap.outbound(pcap(packet(dst)))) == 1


def test_arp_is_skipped_and_other_protocols_are_not():
    arp = bytes(12) + b"\x08\x06" + bytes(28)
    icmp = packet("8.8.8.8", proto=1)
    assert airgap.outbound(pcap(arp, icmp)) == {Sent("8.8.8.8", "icmp", 0, ""): 1}


def test_a_damaged_query_is_still_a_packet():
    assert airgap.outbound(pcap(packet("1.1.1.1", payload=b"\1\2\3"))) == {
        Sent("1.1.1.1", "udp", 53, ""): 1
    }


def test_big_endian_captures_read_the_same():
    assert airgap.outbound(pcap(CONTROL, order=">")) == airgap.outbound(pcap(CONTROL))


def test_a_file_that_is_no_capture_is_refused():
    with pytest.raises(ValueError, match="not an Ethernet pcap"):
        airgap.outbound(b"")


def test_a_packet_cut_short_at_the_end_is_ignored():
    """qemu is stopped while it may be writing."""
    assert len(airgap.outbound(pcap(CONTROL, CONTROL)[:-5])) == 1


def test_only_the_control_packet_passes():
    assert airgap.judge(airgap.outbound(pcap(CONTROL))) == ""


def test_no_control_packet_proves_nothing():
    assert "proves nothing" in airgap.judge(airgap.outbound(pcap()))


def test_a_leak_fails_naming_each_destination():
    said = airgap.judge(
        airgap.outbound(pcap(CONTROL, packet("1.1.1.1", payload=query("time1.google.com"))))
    )
    assert "1 packet" in said
    assert "1.1.1.1 udp/53 (time1.google.com)" in said
    assert airgap.CONTROL_ADDRESS not in said
