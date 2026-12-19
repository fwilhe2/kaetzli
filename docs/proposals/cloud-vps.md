# Kaetzli as a cloud VPS's own system

**Status: proposal.** The project can build a UEFI bootable disk with `tools/build-disk.sh`
and test it under OVMF with `test/disk.py`. It supports virtio-blk and virtio-scsi, an
optional persistent `/var` partition, SSH keys supplied with `--ssh-key`, and OpenStack
user data supplied with `--cloud openstack` ([bootable disk](../guides/disk.md)). No cloud
provider has been tested. The provider notes below reflect documentation and community
reports reviewed in November 2026; firmware and image-import support can change, so test
the selected provider before relying on these notes.

Running kaetzli *inside* a VPS works today: install qemu on any Linux VPS and use the
launcher or `tools/vm.sh` (slow without `/dev/kvm`, which many VPS types do not offer).
This proposal is about the other way: kaetzli as the operating system the provider boots.

## What exists, and what a provider needs

The bootable disk is a GPT image containing a UEFI system partition with the UKI, an
EROFS-and-verity root partition, and an optional `/var` partition. UEFI firmware starts the
UKI directly; the disk does not need a separate bootloader. Provider-specific work remains
around validating the disk format, firmware configuration, networking, and instance
credentials.

| Need | Current support | Remaining provider work |
| --- | --- | --- |
| Bootable disk | `tools/build-disk.sh` writes a GPT disk with an EFI system partition, UKI, EROFS-and-verity root, and optional `/var`. It can produce raw and qcow2 images. | Confirm each provider's accepted format, import process, and minimum disk size. |
| Firmware | The UKI boots through UEFI without a separate bootloader. | BIOS-only providers need a bootloader and are not supported. |
| Root device | The disk builder creates a command line that points to the root partition. | Verify that the provider exposes the expected virtio-blk or virtio-scsi device. |
| Drivers | The kernel includes virtio-blk, virtio-scsi, virtio-net, serial-console, and VGA-console support. | Providers that require NVMe, ENA, gVNIC, or Hyper-V drivers are unsupported unless the kernel configuration changes. |
| Login | Accounts have no passwords. `--ssh-key` adds a key to the UKI command line; `--cloud openstack` enables the OpenStack metadata user-data service. | Validate key delivery and metadata access on each provider. |
| Network | systemd-networkd configures DHCP on `en*` and `eth*` interfaces. | Confirm DHCP behavior. IPv6 may require provider-specific metadata configuration. |
| Console | The disk command line enables serial and VGA consoles. | Check which console the provider exposes to users. |
| State | The disk can include a persistent `/var` partition. | Verify provider disk sizing and attachment behavior. |
| Updates | There is no package manager; snapshots replace one another. | Rebuild the disk from a new snapshot and replace the server. An in-place root switch is future work ([Always latest](always-latest.md)). |
| Secure Boot | The UKI can be signed with a user-owned key. The launcher can enroll the digest in its OVMF variable store. | Confirm whether the provider supports custom Secure Boot keys. The root's verity hash does not authenticate the UKI by itself. |

## Providers

What decides fitness: KVM with virtio devices, uploading a whole disk image (not an ISO,
not a root filesystem), UEFI boot, DHCP, no required agent.

### Good fit

| Provider | Why | Catches |
| --- | --- | --- |
| **Exoscale** | qcow2/raw templates registered from a URL; the boot mode is a flag, `--boot-mode uefi` | Legacy BIOS is the default, so the flag is required; qcow2 with preallocation off |
| **Hetzner Cloud**, CPX, CCX, CAX | New x86 types boot UEFI by default; Arm (CAX) is always UEFI | No upload API: rescue system, `dd` to the disk, snapshot (`hcloud-upload-image` automates it). The disk is `/dev/sda` (virtio-scsi). Cost-optimized CX types were reported BIOS-only in late 2025. A server's disk must be at least the snapshot's. |
| **Scaleway** | Requires UEFI boot from a full disk image; qcow2 imported from Object Storage | Imported as a snapshot first, in the bucket's region and project |
| **OpenStack clouds** (OVHcloud Public Cloud and others) | Raw upload to Glance, virtio-scsi as an image property; UEFI by `hw_firmware_type=uefi` | Whether OVHcloud honours the UEFI property is not in its documentation |
| **Google Cloud**, older series (E2, N1, N2) | VirtIO-SCSI and VirtIO-Net by default; `UEFI_COMPATIBLE` as an image flag; a serial console, which helps a first boot | Third generation and later (C3, N4, …) take only NVMe and gVNIC. The upload is `disk.raw` in an oldgnu `.tar.gz`, a whole number of GB. |

### Poor fit

| Provider | Why not |
| --- | --- |
| **DigitalOcean** | Custom images must boot BIOS, and must carry cloud-init (or another listed agent). DHCP itself works. |
| **Linode (Akamai)** | Uploads must be ext3/ext4; the way around is rescue mode, `dd` to a raw disk and "Direct Disk" boot, BIOS-style. |
| **Vultr** | Custom systems come as ISOs, and kaetzli has no installer ISO; the firmware mode of cloud VPS is undocumented. |
| **AWS, Azure** | NVMe and ENA (AWS), Hyper-V (Azure): drivers the kernel does not have (constraint 2). |

## Order

1. **A disk-image tool** (host side: Python, or the launcher's Go for `go/internal/uki`),
   from a snapshot or a local build: GPT, ESP with the UKI, the root partition, the
   command line rewritten for the disk name, `console=tty0`, the ssh key as a credential,
   optionally a `/var` partition. Its output boots under qemu with OVMF first, so CI can
   test it without a provider.
2. **One provider by hand**: Hetzner Cloud on CPX, or Exoscale (the UEFI flag makes the
   firmware explicit, without the snapshot detour). Record what boots and what the
   console shows.
3. **Only then** a metadata unit (ssh keys and IPv6 from the provider), if a key baked into
   the image proves too rigid.

## Open decisions

- Is a cloud disk a published artifact (an image per snapshot and arch) or something users
  build from a snapshot? Building keeps provider details out of the release.
- The ssh key in the command line is per image; per server needs the metadata unit, which
  is per provider.
- A metadata unit is new image code (bash + curl, under constraint 5); which providers'
  endpoints, and whether it belongs in an extension rather than the base.
- BIOS support (a bootloader on the disk) would open DigitalOcean, Linode and Hetzner CX,
  at the cost of a component the image does not have.

## Sources

- DigitalOcean: [custom images limits](https://docs.digitalocean.com/products/custom-images/details/limits/), [features](https://docs.digitalocean.com/products/custom-images/details/features/)
- Hetzner: [hcloud-upload-image](https://github.com/apricote/hcloud-upload-image), [Talos on Hetzner](https://docs.siderolabs.com/talos/v1.7/platform-specific-installations/cloud-platforms/hetzner), [new x86 VMs UEFI-only (srvos)](https://github.com/nix-community/srvos/issues/732), [snapshot UEFI fix](https://dol.ch/blog/hetzner-snapshot-wont-boot-uefi-fix), [Kairos cloud images](https://github.com/mudler-agent/kairos-cloud-images)
- Exoscale: [instance-template register](https://community.exoscale.com/reference/cli/exo/compute/instance-template/register/), [custom templates](https://community.exoscale.com/product/compute/instances/how-to/custom-templates/)
- Scaleway: [OpenWrt image tutorial](https://www.scaleway.com/en/docs/tutorials/create-openwrt-image-for-scaleway/), [snapshot import](https://www.scaleway.com/en/docs/instances/how-to/snapshot-import-export-feature/)
- OVHcloud: [upload your own image](https://docs.ovhcloud.com/en/guides/public-cloud/compute/upload-own-image)
- Google Cloud: [manual image import](https://docs.cloud.google.com/compute/docs/import/import-existing-image), [machine families](https://docs.cloud.google.com/compute/docs/machine-resource), [migrate to a new VM](https://docs.cloud.google.com/compute/docs/import/migrate-to-new-vm)
- Linode: [upload an image](https://techdocs.akamai.com/cloud-computing/docs/upload-an-image), [custom distribution](https://www.linode.com/docs/guides/install-a-custom-distribution/)
- Vultr: [upload ISO](https://www.vultr.com/features/upload-iso/)
