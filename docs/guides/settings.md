# Your own settings

`/etc` is writable, and what you change there is kept with `/var`: across restarts and
updates, on any machine that has a `/var` disk. The [launcher](machines.md) gives every machine one.

```sh
kaetzli ssh --root dev
```

Add files of your own rather than editing the image's, in the `.d` directories where there are any. A file
you changed stays as you left it, and no longer gets what a newer image puts there.

## Network

The image configures wired interfaces with `20-wired.network`. To add to it, for example a fixed address:

```sh
mkdir -p /etc/systemd/network/20-wired.network.d
cat > /etc/systemd/network/20-wired.network.d/50-local.conf <<'END'
[Network]
Address=192.168.10.5/24
END
networkctl reload
```

## Registry mirror

```sh
mkdir -p /etc/containers/registries.conf.d
cat > /etc/containers/registries.conf.d/50-mirror.conf <<'END'
[[registry]]
location = "docker.io"
[[registry.mirror]]
location = "mirror.home.arpa"
END
```

## A container that starts with the machine

With the `podman` extension, as root:

```sh
mkdir -p /etc/containers/systemd
cat > /etc/containers/systemd/web.container <<'END'
[Container]
Image=docker.io/library/nginx:alpine
PublishPort=8080:80

[Install]
WantedBy=multi-user.target
END
systemctl daemon-reload
systemctl start web
```

For a rootless one, log in as `user`, put the file in `~/.config/containers/systemd/` with
`WantedBy=default.target`, and use `systemctl --user`. Run `loginctl enable-linger user` once as
root, so that it starts without a login.

## Services and kernel settings

Units in `/etc/systemd/system` and `systemctl enable` work as usual, and so do files in `/etc/sysctl.d`,
`/etc/systemd/resolved.conf.d` and `/etc/systemd/journald.conf.d`.

## See and undo changes

```sh
cd /var/lib/extensions.mutable/etc && find . ! -type d    # everything that differs from the image
```

Delete a file of your own in `/etc`. To get the image's version of a file back, delete your copy in
`/var/lib/extensions.mutable/etc` and restart the machine.

`kaetzli snapshot` and `kaetzli rollback --var` include these settings, since they copy `/var`.

## What does not work

- **Under Secure Boot**, `/etc` is read-only: nothing on `/var` is verified, so nothing from it may
  configure the system ([Secure Boot](secure-boot.md)).
- **The host name** is the machine's name in the launcher. `/etc/hostname` is read too early.
- **New accounts** (`useradd`) change `/etc/passwd`, which then misses accounts that a later image adds.
