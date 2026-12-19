# Bootable disk

kaetzli can be booted either from `rootfs.erofs` with a separate kernel and command line, or
from a disk image. The first format is for VMMs that accept a kernel directly, such as
QEMU's `-kernel` option, Firecracker, and vfkit. `tools/vm.sh`, the launcher, and the tests
use this format. The disk image is for hypervisors and cloud platforms that boot disks
through UEFI firmware; QEMU with OVMF can boot it as well. Both formats contain the same
root filesystem. There is no installer or bootloader: to update a VM, build or download a
new disk and replace the old one.

Each snapshot release includes a `disk-<arch>.qcow2` image built with the default options:

```sh
./tools/fetch-image.sh --disk          # output/disk-image/disk.qcow2, verified
```

To build a disk locally, use `tools/build-image.sh` to create the default disk after the
EROFS image (`output/kaetzli-disk-<arch>.qcow2`). Use `tools/build-disk.sh` to choose other
options. It can use either a local build or a directory containing a release's
`rootfs.erofs` and `kaetzli.efi`:

```sh
./tools/build-disk.sh                  # output/kaetzli-disk-<arch>.raw and .qcow2
./tools/build-disk.sh --cloud openstack     # runs the instance's user data at boot
./tools/build-disk.sh --bus scsi --ssh-key ~/.ssh/id_ed25519.pub
```

Use `qemu-img convert` to create another format, such as VMDK (`-O vmdk`) or VHD (`-O vpc`).

## Layout

| Partition | Contents |
| --- | --- |
| 1, ESP (64 MiB) | The UKI as `EFI/BOOT/BOOTX64.EFI` (`BOOTAA64.EFI` on arm64) |
| 2, root | `rootfs.erofs` with its dm-verity hash tree |
| 3, `/var` (20 GiB) | Blank; formatted ext4 at first boot and kept across reboots |

The UKI's command line is configured for this disk. It points dm-verity at the root on
partition 2 and mounts partition 3 as `/var`. It enables both the VGA console (`tty0`) and
the serial port. `systemd.machine_id=firmware` makes the system use the SMBIOS UUID, which
cloud providers set per instance. Finally, `systemd.gpt_auto=0` prevents the system from
mounting the EFI system partition; that partition belongs to the firmware.

`/home`, `/root`, `/opt/bin`, and the writable layer of `/etc` are stored in `/var` and
persist across reboots when `/var` is on a disk.

The raw and qcow2 files are sparse and reproducible: identical inputs and options produce
identical bytes.

## Options

| Option | Effect |
| --- | --- |
| `--bus virtio\|scsi` | Selects virtio-blk (`/dev/vda`, the default) or virtio-scsi (`/dev/sda`). Match this to the bus used by the VM. |
| `--var-size SIZE` | Sets the size of the `/var` partition. Use `0` to omit it and keep `/var` in RAM, as with `rootfs.erofs`. |
| `--cloud openstack` | Run the instance's [user data](user-data.md) from the metadata service. |
| `--ssh-key FILE` | Installs this public key for root login. Use it with providers that lack a metadata service. The key is placed on the kernel command line and is readable inside the guest. |
| `--append ARGS` | More kernel arguments. |
| `--name NAME`, `--image DIR`, `--out DIR` | Output name, input directory (default `output/`), output directory. |
| `--no-raw` | Keep only the qcow2. |

The VM disk must be at least as large as the image's virtual size. The `/var` partition
does not expand to fill a larger disk because the image does not include `systemd-repart`.

## Booting it

To boot with QEMU and OVMF, install the `ovmf` package on Debian or Ubuntu, or `edk2-ovmf`
on Fedora or Arch. The firmware file paths vary by distribution:

```sh
# OVMF without Secure Boot: ovmf (Debian, Ubuntu) or edk2-ovmf (Fedora, Arch)
for code in /usr/share/OVMF/OVMF_CODE_4M.fd /usr/share/edk2/ovmf/OVMF_CODE.fd \
            /usr/share/edk2/x64/OVMF_CODE.4m.fd; do
    [ -f "$code" ] && break
done
cp "${code/CODE/VARS}" ovmf-vars.fd
qemu-system-x86_64 -enable-kvm -cpu host -machine q35 -m 1024 -nographic \
    -drive if=pflash,format=raw,readonly=on,file="$code" \
    -drive if=pflash,format=raw,file=ovmf-vars.fd \
    -drive file=output/kaetzli-disk-amd64.qcow2,if=virtio -nic user,model=virtio-net-pci \
    -fw_cfg name=opt/io.systemd.credentials/login.noauth,string=yes
```

OVMF writes to its variable store, so give each VM its own copy of `ovmf-vars.fd`. Use the
unsigned build for this example; the UKI has not been signed for Secure Boot.

OpenStack (Glance):

```sh
./tools/build-disk.sh --cloud openstack
openstack image create kaetzli --disk-format qcow2 --file output/kaetzli-openstack-amd64.qcow2 \
    --property hw_firmware_type=uefi --property hw_disk_bus=virtio --property hw_machine_type=q35
```

Accounts have no passwords. A released disk therefore allows console login only when QEMU
passes the `login.noauth` credential (`-fw_cfg
name=opt/io.systemd.credentials/login.noauth,string=yes`). To enable SSH, build the disk
with `--ssh-key` or use a key installed by user data with `--cloud`.

The UKI on the disk is unsigned. To boot under Secure Boot, sign it with your own key
(`tools/sign-uki.sh`, [Secure Boot](secure-boot.md)). Under Secure Boot, `/etc` stays
read-only.

## Testing

`./test/disk.py [disk]` boots the disk under OVMF and provides a metadata service and SMBIOS
UUID. The test checks the behavior requested by the disk's command line and verifies that
no systemd unit failed. Set `DISK_BUS=scsi` when testing a disk built with `--bus scsi`.
