# User data

Cloud platforms provide configuration for new instances as *user data* through a metadata
service. On kaetzli, `kaetzli-user-data.service` uses `curl` to fetch the data and runs it as
a Bash script. The image does not include cloud-init.

## Turning it on

The service runs only when the kernel command line specifies a supported source:

| Argument | Fetched from |
| --- | --- |
| `kaetzli.user-data=openstack` | `http://169.254.169.254/openstack/latest/user_data` |

A VM booted from `rootfs.erofs` does not have this argument, so the service is skipped and
no metadata request is made. A disk built with a cloud preset includes the argument in the
UKI's command line.

## What runs

The user data must be a shell script with a `#!` line at the beginning. It runs as root.
Other formats, including cloud-init's `#cloud-config`, are logged as warnings and ignored.

After a script succeeds, the service records the instance UUID from `meta_data.json` in
`/var/lib/kaetzli-user-data/done`. With `/var` on a disk, the script runs only once for
that instance. With `/var` in RAM, it runs again at every boot. A failing script is not
recorded and causes the service to fail, so it will be retried on the next boot.

The service starts after `network-online.target` and before `multi-user.target` is reached.
If the script starts a unit ordered after `multi-user.target`, use
`systemctl start --no-block`; otherwise, the script and boot can wait on each other.

The kernel does not support ISO 9660 config drives. Use the metadata service, which
provides the same files.

## Debugging

```sh
journalctl -b -u kaetzli-user-data
cat /run/kaetzli-user-data/user_data      # what was fetched (root only)
```

`./test/user-data.py` boots the image and serves metadata from a local test service.
