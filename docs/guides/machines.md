# Machines

The launcher, `kaetzli`, runs virtual machines with QEMU on Linux and macOS. The
[README](../../README.md#quick-start) shows how to install it. In a checkout,
`go run ./go/cmd/kaetzli` is the same program, and uses the same machines.

```sh
kaetzli start dev --ext podman --mem 4096 --size 20G
kaetzli ssh dev                                   # as `user`; --root for root
kaetzli ssh dev podman ps                         # or one command
kaetzli stop dev
kaetzli list
kaetzli rm dev                                    # and its data
```

Without a name, commands use a machine called `kaetzli`. Options of `start` and `restart` are
remembered, except those for one boot (`--credential`, `--init`, `-- ARGS`). `kaetzli help` lists them all.

A machine is a directory with its `/var` disk, SSH key and settings, under `~/.local/share/kaetzli`
(`~/Library/Application Support/kaetzli` on macOS). `kaetzli info dev` shows where. `KAETZLI_HOME`
chooses another place, and `KAETZLI_CACHE` one for the downloaded images.

The root is read-only, and `/tmp` and `/run` are in memory. Everything else that changes is on the
`/var` disk: `/home`, `/root`, containers, and [what you write to `/etc`](settings.md).

## Update

```sh
kaetzli update                  # fetch and verify the newest release
kaetzli update --min-age 3d     # or the newest that has been out for three days
kaetzli restart dev             # a machine uses it from its next start
```

Before the first start on another image, the launcher copies `/var`. If the machine does not boot, or
SSH does not answer in time, it goes back to the last release that worked, with `/var` as it was, and
skips the failed one from then on.

To make your workload part of that decision, name a command that checks it:

```sh
kaetzli restart dev --health 'curl -fsS localhost:8080'   # --no-health removes it
```

It runs in the guest as root until it succeeds, for up to five minutes (`TIMEOUT`, in seconds).

To go back by hand, to a release that is still in the cache:

```sh
kaetzli rollback dev && kaetzli restart dev       # the release before, and stay on it
kaetzli restart dev --snapshot latest             # follow the newest again

kaetzli stop dev && kaetzli rollback dev --var    # or with /var as it was before the update
kaetzli start dev
```

The launcher does not update itself. Download it again, as in the README.

## Update every day

```sh
kaetzli auto-update on dev --window 04:00-06:00    # --min-age 3d for a lag
kaetzli auto-update                                # the schedule, and how the last run went
kaetzli auto-update off dev
```

Once a day this fetches the newest release and, within the window, restarts the machine if it is on
an older one. Machines that are stopped or pinned by a rollback are left alone. Clusters have
[`kaetzli cluster update`](cluster.md#update).

It uses a systemd timer of your user, or a launchd agent on macOS, which runs only while you are
logged in.

If a run fails, `kaetzli list` says so. To be told, name a command that gets the report on its
standard input. It runs on the host:

```sh
kaetzli auto-update on dev --on-failure 'curl -sfd @- https://ntfy.example/kaetzli'
kaetzli auto-update on dev --on-failure 'notify-send kaetzli "$(cat)"'
```

## Snapshots of /var

```sh
kaetzli stop dev
kaetzli snapshot dev before-change      # `kaetzli info dev` lists them
kaetzli restore dev before-change
kaetzli resize dev 40G                  # grow the disk
```

A snapshot is on the same host as the machine, so it is not a backup.

## Hosts without internet access

Copy a release where there is access, carry the directory over (or serve it over HTTP), and update
from it. Its signature is checked there as well:

```sh
kaetzli mirror /media/usb/kaetzli                               # --arch arm64 for another
KAETZLI_RELEASES=file:///media/usb/kaetzli kaetzli update
```

## Run your own build

`--image DIR` boots a local image instead of a release: `output` in a checkout, which is your build,
or what `./tools/fetch-image.sh` downloaded if there is none.

```sh
kaetzli start dev --image output
kaetzli run --rm --image output         # in this terminal, nothing kept; Ctrl-a x quits
```

If a machine does not boot, see [Debugging](debugging.md).
