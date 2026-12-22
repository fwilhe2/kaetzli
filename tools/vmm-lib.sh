#!/usr/bin/env bash
# What tools/boot-firecracker.sh and tools/boot-vz.sh share: where the image is, the ssh key
# of a boot and a /var disk. Sourced, never executed, and on macOS too: stay within bash 3.2
# and BSD tools here. Machines on qemu are the launcher's (go/, tools/kaetzli.sh) and, for
# the boot tests, kaetzli.qemu's; the kernel arguments below are theirs as well.

source tools/lib.sh   # normalize_arch

# Where tools/fetch-image.sh puts the image (-$ARCH only for a foreign arch).
fetched_image_defaults() {
    if [ "$ARCH" = "$(normalize_arch)" ]; then
        OUT="${OUT:-output/boot-image}"
    else
        OUT="${OUT:-output/boot-image-$ARCH}"
    fi
    KERNEL="${KERNEL:-$OUT/bzImage}"
    ROOTFS="${ROOTFS:-$OUT/rootfs.erofs}"
    INIT="${INIT:-/usr/lib/systemd/systemd}"
    VMM_HINT="(run ./tools/fetch-image.sh)"
}

# The root's kernel arguments, with its dm-verity root hash, written by
# image/build-rootfs.sh beside the image. ROOT_CMDLINE names another file.
root_cmdline_file() {
    echo "${ROOT_CMDLINE:-$(dirname "$ROOTFS")/rootfs.cmdline}"
}

# Passwordless ssh, the way Vagrant and Lima do it: a key pair for this boot only (deleted
# with $SSH_DIR when the guest goes), the public half passed as the systemd credential
# ssh.authorized_keys.root on the kernel command line, and an ssh_config for tools/ssh.sh.
# It reaches the guest through $SSH_PROXY, a ProxyCommand to its vsock, where systemd's ssh
# generator has sshd listen.
vmm_ssh_setup() {
    command -v ssh-keygen >/dev/null || { echo "error: ssh-keygen not found (install an openssh client)" >&2; exit 1; }
    SSH_DIR="${SSH_DIR:-output/ssh}"
    rm -rf "$SSH_DIR"
    mkdir -p -m 700 "$SSH_DIR"
    ssh-keygen -q -t ed25519 -N '' -C "kaetzli-ephemeral@$(hostname)" -f "$SSH_DIR/id_ed25519"

    # No host key checking: the guest makes new host keys every boot, and this is a
    # local VM just started. IdentitiesOnly so an agent's keys do not exhaust
    # MaxAuthTries first; BatchMode so a refusal is an error, not a password prompt.
    cat > "$SSH_DIR/config" <<EOF
Host kaetzli
    ProxyCommand $SSH_PROXY
    User root
    IdentityFile $(realpath "$SSH_DIR/id_ed25519")
    IdentitiesOnly yes
    BatchMode yes
    StrictHostKeyChecking no
    UserKnownHostsFile /dev/null
    LogLevel ERROR
EOF

    VMM_SSH_APPEND=" systemd.set_credential_binary=ssh.authorized_keys.root:$(base64 < "$SSH_DIR/id_ed25519.pub" | tr -d '\n')"
    VMM_SSH_DIR="$SSH_DIR"
}

# VAR_DISK: a persistent /var on a disk of its own (sparse, VAR_SIZE, default 4G). The
# guest formats it on first boot and grows it later; the generated var.mount outranks the
# image's tmpfs one. The machine ID lives beside it, since state and identity go together.
vmm_var_disk() {
    VMM_VAR_APPEND=
    [ -n "${VAR_DISK:-}" ] || return 0
    if [ ! -e "$VAR_DISK" ]; then
        mkdir -p "$(dirname "$VAR_DISK")"
        # A sparse file either way; macOS has mkfile rather than truncate.
        if command -v truncate >/dev/null; then
            truncate -s "${VAR_SIZE:-4G}" "$VAR_DISK"
        else
            mkfile -n "$(echo "${VAR_SIZE:-4G}" | tr '[:upper:]' '[:lower:]')" "$VAR_DISK"
        fi
    fi
    if [ ! -s "$VAR_DISK.machine-id" ]; then
        od -An -tx1 -N16 /dev/urandom | tr -d ' \n' > "$VAR_DISK.machine-id"
    fi
    VMM_VAR_APPEND=" systemd.mount-extra=/dev/vdb:/var:ext4:x-systemd.makefs,x-systemd.growfs"
    VMM_VAR_APPEND+=" systemd.machine_id=$(cat "$VAR_DISK.machine-id")"
}
