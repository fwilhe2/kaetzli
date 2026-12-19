# A GitHub Actions runner

**Status: proposal.** This document describes a self-hosted GitHub Actions runner that runs
each job in its own kaetzli VM, and considers where the runner service should live.

## Goal

Run each job in a separate VM and delete the VM after the job finishes. The host requests a
just-in-time (JIT) runner configuration from GitHub and starts kaetzli with it. After the
runner completes one job, the VM shuts down and its `/var` disk is removed. This prevents
files, cached data, or credentials from one job carrying over to the next. The read-only,
verified root also prevents a job from modifying the system image used for later jobs.

This is the isolation that hosted runners give, on hardware you own. Container-per-job
setups such as actions-runner-controller give less, because jobs share one kernel.

## What the runner needs

From upstream (`actions/runner` `docs/start/envlinux.md`, the self-hosted runner reference,
`images/Dockerfile`):

| Requirement | Detail | kaetzli today |
| --- | --- | --- |
| The runner | .NET 8 self-contained build (`bin/`), plus **Node.js 20 and 24** bundled in `externals/` for JavaScript actions | neither; both are runtimes (constraint 5) |
| Libraries | libicu (or `DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1`), libssl, zlib, libkrb5, liblttng-ust | ssl and zlib; icu only as a source tree |
| git ≥ 2.18 | `actions/checkout` falls back to a REST tarball without it, with no history and no submodules | not shipped |
| Docker | container jobs, service containers and `runs: using: docker` actions call the `docker` CLI | podman (extension), Docker API via `podman.socket` |
| Network | outbound 443 to `github.com`, `api.github.com`, `*.actions.githubusercontent.com`, `codeload.github.com`, blob storage, `ghcr.io` | yes (networkd, resolved, CA bundle) |
| Updates | updates itself by default. With `--disableupdate`, it must be updated within **63 days** of a release or it gets no jobs | — |
| Arches | x64, arm64 | both |
| Ephemeral | `--ephemeral`, or a JIT config from `POST …/actions/runners/generate-jitconfig` (single use, single job) | — |

What jobs expect is more than the runner itself. Workflows written for `ubuntu-latest`
assume apt, python, a C toolchain, and `setup-*` actions that download toolcache builds
linked against Ubuntu's libraries.

## Where the runner runs

### Rejected: the runner natively in a sysext

A `github-runner` sysext containing the release tarball would put a .NET runtime and two
Node.js runtimes in the image. Constraint 5 allows that only if it cannot be avoided, and
the next option avoids it. It also fails on other counts:

- **It cannot be built from source** in the builder. Building the runner needs the .NET SDK
  and NuGet over the network, and it downloads Node during the build. We would ship a
  third upstream binary next to Go and Rust, and this one would land in the image instead
  of only being used to build it.
- **It needs git**. A `git` package is possible (`NO_PERL NO_PYTHON NO_TCLTK`, with
  `git-send-email` and friends deleted), but only the runner would use it.
- **Auto-update writes into its own directory**, which is read-only in a sysext. That
  forces `--disableupdate`, and with it a release bump every 63 days at the latest.
- **Jobs would run on kaetzli's userland**: no apt and no python, and toolcache binaries
  built for Ubuntu. Most workflows written for `ubuntu-latest` would fail in ways that
  look like our bugs.

### Recommended: upstream's runner image, run by podman

The VM stays as it is: base plus `podman`. A small `github-runner` sysext ships one unit,
which runs `ghcr.io/actions/actions-runner` pinned by digest. That image is upstream's own
(Ubuntu noble, the runner, git, the docker CLI and buildx). It has the interpreters, so the
kaetzli image does not. Jobs get the Ubuntu userland they were written for, and kaetzli is
the hardened, verified and ephemeral host around it. Running containers is constraint 3,
so this is the image used for what it is for.

**Yes, it is a sysext**, but a very small one: a unit, a bash wrapper and the pinned image
reference. Nothing compiles.

## Design

### The package

`packages/github-runner/`, `LOCAL_SOURCE=1`, `EXTENSION=github-runner`, laid out like
`packages/user-data`:

- `env.sh`: `LICENSE=MIT` for our files, and `RUNNER_IMAGE=ghcr.io/actions/actions-runner@sha256:…`
  with its version in a comment. `check-updates.py` learns to follow it (the image tag
  matches the runner release). The update workflow bumps it, which keeps us inside the
  63 days without relying on auto-update.
- `github-runner.service`, a plain unit, not Quadlet. Quadlet's generator is in the podman
  extension, so without podman a `.container` file would just produce no unit, silently.
  - `ConditionCredential=github-runner.jitconfig`: inert without a configuration.
  - `AssertPathExists=/usr/bin/podman`: fails loudly when podman is not attached
    (extensions are attached independently, `docs/guides/sysext.md`).
  - `LoadCredential=github-runner.jitconfig`, `Requires=podman.socket network-online.target`.
  - `SuccessAction=poweroff`, `FailureAction=poweroff`: the job is over, and so is the VM.
  - `WantedBy=` + `UpheldBy=multi-user.target`, since it comes from an extension (CLAUDE.md).
- `/usr/lib/kaetzli/github-runner`, bash. It runs `podman run --rm` on the pinned image with:
  - the JIT config as an environment file, not on the command line;
  - `/run/podman/podman.sock` as `/var/run/docker.sock`, so the image's docker CLI drives
    the VM's podman for container jobs and service containers;
  - `/var/home/runner/_work` mounted at **the same path** inside, because job containers
    are siblings started by the VM's podman, and the runner passes them host paths;
  - `/home/runner/run.sh` as the command.

### Delivering the configuration

The JIT config is a systemd credential, so the delivery path is one already tested:

- **qemu, launcher, `vm.sh`**: `-fw_cfg name=opt/io.systemd.credentials/github-runner.jitconfig,file=…`.
  It is readable only by root in the guest, single use, and dead once the job starts.
- **OpenStack disk** ([user-data.md](../guides/user-data.md)): the user data script writes
  `/run/credstore/github-runner.jitconfig` (where `LoadCredential=` looks) and runs
  `systemctl start --no-block github-runner`.

### The host side

`tools/gh-runner.py` (Python: it is HTTP to GitHub plus state, per CLAUDE.md), with
`--repo`/`--org`, `--labels`, `--slots N` and `--arch`. Each slot runs this loop:

1. `gh api -X POST …/actions/runners/generate-jitconfig` (name, labels, runner group). This
   needs a GitHub App or a token with administration write. `GITHUB_TOKEN` cannot do it.
2. Make a blank, sparse `/var` disk, by default 30 GiB. `/var` in RAM cannot hold the runner
   image plus a workspace. The machine ID is fresh each time.
3. Boot `--ext podman,github-runner` with the credential and wait for qemu to exit.
4. Delete the disk, then start again.

Once this works, it becomes `kaetzli runner` in the Go launcher, which already has the
qemu command line, credentials and attestation-checked images. Scaling on webhooks
(`workflow_job: queued`) is out of scope. A fixed number of slots covers a person or a
small team.

### Pulling the runner image

The first version pulls by digest at boot. The pull is content-addressed, so verifying it
is podman's job, but it costs about 1 GB of download per job. The second step is a
read-only image store built once per digest on the host: an erofs disk attached to every
VM and named in `additionalimagestores` by a confext. That makes boots fast and offline
from the registry, and it shares one copy between slots.

## Tests

- **`test/github-runner.py $BOOT`**: no GitHub. A stand-in image (our own OCI image, with a
  fake `run.sh`) replaces the pinned digest. It checks that the unit is skipped without the
  credential, that the environment file reaches the container, that `docker version`
  inside talks to podman, that a sibling container sees the work directory at the same
  path, that a service container is reachable, and that the VM powers off on exit and on
  failure.
- **`runner-e2e.yml`**, `workflow_dispatch` and nightly, gating nothing (like `k8s`). A
  hosted job (with KVM) boots the image and registers it to this repository with an App
  secret. A second job, `runs-on: [self-hosted, kaetzli]`, runs checkout, a JavaScript
  action, a container job with a service container, and a `docker build`.

## Open questions

- Does the runner take the JIT config from `ACTIONS_RUNNER_INPUT_JITCONFIG`, or only as
  `--jitconfig`? The command line would expose it in `ps` inside the VM. That is
  tolerable for a single-use token in a single-tenant VM, but the environment is better.
- Podman's Docker API gaps for the runner: `docker network create` and aliases, service
  health checks, `docker build` through buildx against podman. These are known to mostly
  work, but they have to be measured.
- Does a JIT runner try to update itself when the pin lags a release? Every job would then
  pay for a download and a restart. The update automation should keep that window short;
  measure it.
- Is the arm64 image published for every release?
- Should egress be limited? An nft allowlist of GitHub's domains is possible. By default,
  jobs can reach anything, as on hosted runners.

## Security and scope

- **Public repositories**: a fork's pull request runs code on your hardware. Ephemeral VMs
  stop it from persisting, but not from mining or scanning. Recommend private
  repositories, or required approval for outside contributors, as GitHub does.
- The runner container holds the podman socket, which makes it root in the VM. The VM is
  the boundary, by design.
- The runner image is not part of kaetzli: it is not in the SBOM, the size budget or the
  license check. It is pulled at runtime like any container. The digest pin is the
  only thing we vouch for: that it is upstream's image, unchanged.

## Order

1. `packages/github-runner`: unit and wrapper, tried by hand with a real JIT config.
2. `test/github-runner.py` with the stand-in image.
3. `tools/gh-runner.py` with N slots, and a guide in `docs/guides/`.
4. `runner-e2e.yml`.
5. The shared image store.
6. `kaetzli runner` in the launcher.
