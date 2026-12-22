# Secure Boot

Secure Boot is implemented for amd64 with QEMU and OVMF, including persistent `/var` and
system extensions. The launcher can enroll the UKI for each start without a signing key;
you can also sign the UKI with your own key. Each release includes a predicted PCR 11 value.
Arm64 is not supported yet. Secure Boot is unavailable in VMMs that boot without firmware,
including Firecracker and direct Linux boot with Virtualization.framework.

## Why

dm-verity makes the root read-only and verifies it against a root hash. In this image, the
hash is supplied on the kernel command line. Whoever controls that command line can choose
the hash, so dm-verity alone proves only that the root matches the supplied hash. It does
not establish who selected that hash. In this setup, the kernel cannot verify a signature
on the hash: dm-verity would need a key from a userspace-populated keyring, but the root is
configured with `dm-mod.create=` before userspace starts, and the image has no initrd.

A **unified kernel image (UKI)** combines the kernel, command line (including the root
hash), and systemd's EFI stub in one PE binary. With Secure Boot enabled, the firmware
starts only images authorized by its `db`, either through a signing key or an enrolled
image digest. The stub ignores command-line arguments supplied separately by the VMM. A
different root hash changes the UKI and therefore requires a separately authorized image.

## With the launcher

```sh
kaetzli start --secure-boot --ext podman
```

The launcher remembers this setting for the machine. Pass `--no-secure-boot` to disable it.

Each start verifies the snapshot's UKI and attached extension verity tables against
`SHA256SUMS`. The launcher does not verify local images supplied through `--image`. It
writes the extension tables into the UKI, then creates a fresh firmware variable store
from the host's OVMF template. QEMU locates the template through its firmware descriptors
(`go/internal/firmware`). The store authorizes the UKI's Authenticode digest in `db`. The
launcher also generates and discards a per-machine PK and KEK (`go/internal/efivars`).
This authorizes only the UKI prepared for that start, not another image or an earlier UKI.
The host needs QEMU and OVMF (`ovmf` on Debian or Ubuntu; `edk2-ovmf` on Fedora). Older
launcher versions created `secureboot/db.key` in their data directory. Current versions do
not use that file, so it can be removed.

The kernel verifies extensions with their dm-verity tables, just as it verifies the root.
The launcher writes those tables into the UKI's `.cmdline` section
(`go/internal/uki`) before calculating its digest. The digest covers the tables, and the
tables bind the UKI to the extension contents. Changing the extension set therefore creates
a different UKI that must be authorized separately. The root and extension tables share the
kernel's 2,047-byte command-line limit; the launcher checks that they fit.

The launcher sets the machine's hostname through the `system.hostname` credential. It
cannot use `systemd.hostname=` because that would be part of the sealed command line. The
credential takes effect because the image has no `/etc/hostname`, which would take
precedence. If no hostname is supplied, `DEFAULT_HOSTNAME=kaetzli` in `os-release` is used.
`test/systemd.py` checks that the credential sets the hostname.

Inside the guest, `fetch` reports `Secure Boot: enabled` when the firmware's `SecureBoot`
variable is set. You can inspect the same value with
`od -An -t u1 /sys/firmware/efi/efivars/SecureBoot-*`; it is the final field. `disabled`
means the guest started under UEFI without Secure Boot enforcement. `unavailable` means
the kernel did not start through UEFI, as with plain `kaetzli start` or QEMU's `-kernel`
option.

## Build, sign, boot

```sh
./tools/build-image.sh                 # also writes output/kaetzli.efi, unsigned
./tools/sign-uki.sh                    # a throwaway key; or --key K.pem --cert C.pem
SECUREBOOT=output/secureboot ./test/systemd.py output/rootfs.erofs rootfs/boot/bzImage   # any boot test
./test/secureboot.py                   # what CI checks
```

Or without building: every snapshot release has `uki-<arch>.efi`, unsigned, and
`tools/fetch-image.sh` puts it beside the image as `output/boot-image/kaetzli.efi`:

```sh
./tools/fetch-image.sh
./tools/sign-uki.sh --key K.pem --cert C.pem output/boot-image/kaetzli.efi
cd output/boot-image && SECUREBOOT=../secureboot ../../test/systemd.py rootfs.erofs bzImage
```

### Build the UKI

`image/build-rootfs.sh` creates the unsigned `output/kaetzli.efi` with `ukify` inside the
assembler image. It combines the kernel, `rootfs.cmdline`, console settings, `os-release`,
and the EFI stub built by this project's systemd package (`-Dbootloader=enabled`). The
stub is removed from the root filesystem along with the other files installed by that
option. The unsigned UKI is reproducible and is checked by the reproducible-build job.

### Sign and prepare firmware

`tools/sign-uki.sh` signs the UKI and writes the boot files to `output/secureboot/`. The
output includes the signed UKI, OVMF Secure Boot firmware (`ovmf-code.fd`, from the pinned
assembler image), and an OVMF variable store (`ovmf-vars.fd`) with Secure Boot enabled and
the signing certificate in `db`. It also creates a PK and KEK for the variable store.

The signing and firmware-store generation use the launcher's `kaetzli secureboot-files`
implementation, run from the Go module described by `go/go.mod`. The `go.yml` workflow
checks it against `sbverify` and `virt-fw-vars`. Without `--key`, the script creates a
throwaway signing key for the run and does not save it. This verifies the Secure Boot setup
but does not prove who built the UKI. Pass `--key` and `--cert` to use your own key.

Pass `--ext podman,debug` to include extension verity tables in the UKI command line before
signing. The script records the selected extensions and optional `/var` disk in `sealed`.
`kaetzli.qemu` uses that record to refuse a boot if the supplied extensions or `/var` disk
do not match those sealed into the UKI.

### Boot the image

Set `SECUREBOOT=output/secureboot` when running `kaetzli.qemu`. The harness boots QEMU on
q35 with SMM and makes a fresh copy of the firmware variable store for each boot. It passes
credentials such as `login.noauth` and the SSH key through fw_cfg because the kernel command
line is sealed. For a `VAR_DISK`, the harness also supplies the mount configuration and
machine ID through sidecar files (`<disk>.fstab` and `<disk>.machine-id`).

Secure Boot authenticates the kernel and sealed command line, which includes the root hash.
It does not authenticate credentials or the identity of the `/var` disk; those are supplied
by the VMM. Since `/var` is writable and is not verified, Secure Boot also prevents systemd
from merging extensions stored there. The `var-lib-extensions.mount` and
`var-lib-confexts.mount` units use empty read-only tmpfs mounts under
`ConditionSecurity=uefi-secureboot`. `test/secureboot.py` checks this behavior. Protect data
on `/var` separately: Secure Boot authenticates code, not the data that code reads.

## Signing keys

Releases include the UKI unsigned, and the project does not hold a signing key. In a VM,
the person operating the VMM controls the firmware variables, so a project signing key
would not add a useful trust boundary. Instead, releases provide `SHA256SUMS` and an
attestation, both checked by `tools/fetch-image.sh`; the UKI is also reproducible.

The launcher creates fresh firmware variables at each start and enrolls the specific image
it will boot, so this workflow needs no signing key. If your firmware keeps its variables
between boots, sign the UKI with your own key (`tools/sign-uki.sh --key K.pem --cert C.pem`)
and enroll that key's certificate.

## Measured boot

With a TPM, systemd's UKI stub measures the kernel, command line (including the root
hash), `os-release`, `.uname`, and `.sbat` sections into **PCR 11**. The booted system does
not extend PCR 11 further. Each release publishes the predicted value in
`uki-<arch>.pcr.json`; a build places the corresponding `kaetzli.pcr.json` beside
`kaetzli.efi`. Compare the guest's value with the release file to identify the UKI that
booted:

```sh
cat /sys/class/tpm/tpm0/pcr-sha256/11
```

To provide a virtual TPM to QEMU, start `swtpm` and add a TPM device to the VM. For
example:

```sh
swtpm socket --tpm2 --tpmstate dir=D --ctrl type=unixio,path=D/sock
qemu-system-x86_64 ... -chardev socket,id=chrtpm,path=D/sock \
    -tpmdev emulator,id=tpm0,chardev=chrtpm -device tpm-crb,tpmdev=tpm0
```

Signing the UKI does not change PCR 11. Adding extension verity tables to the UKI command
line with `--ext` does change it; `image/pcr.py` can calculate the value for that UKI.

A PCR value is useful for remote verification only when the TPM is controlled by a party
that the verifier trusts, such as a cloud provider. A local QEMU process can access the
image files as well as the virtual TPM, so its PCR measurement adds little to Secure Boot.
The image does not include `tpm2-tss`, so guest-side attestation quotes are not available.

## What is checked

The amd64 CI boot job starts the launcher with `--secure-boot --ext podman` under the
runner's OVMF firmware. It checks that Secure Boot is enabled, `/var` is mounted from the
attached disk, the machine name is used as the hostname, and Podman is merged.

`test/secureboot.py` performs additional checks. It boots a signed UKI while the harness
tries to inject `init=/bin/bash`, then verifies that the sealed command line and credentials
are used and that `/var` has the expected machine ID. It confirms that the same firmware
rejects an unsigned UKI. As a control, the test disables Secure Boot and confirms that the
signed UKI accepts the injected `init=` argument. It also checks that the TPM's PCR 11
matches the value calculated by `image/pcr.py` and, when no extensions are sealed, the
release's `kaetzli.pcr.json`.

## Unsupported platforms

Arm64 Secure Boot is not supported yet. AAVMF provides Secure Boot firmware, but QEMU
does not provide SMM for arm64 guests. Without an isolated secure world, the guest could
modify the firmware's key database, weakening enforcement compared with amd64.

Firecracker and direct Linux boot with Virtualization.framework do not provide firmware to
verify the UKI. In those VMMs, the hypervisor supplies the kernel and command line, so the
operator must trust the VMM configuration that selects the root hash. dm-verity still
checks the root against that hash.
