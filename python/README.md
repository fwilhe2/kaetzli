# python/

The `kaetzli` package contains the shared code used by Python scripts in `test/` and
`tools/`, along with their tests and dependency lock file. The package is used only by the
build and test tooling; it is not included in the images.

```
launch.py            what each entry point calls: stdlib only, keeps .venv equal to the
                     lock and runs the module there
requirements.in      the dependencies, each argued; requirements.txt is its hashed lock
lock.sh              requirements.in → requirements.txt, on Python 3.12 in a container
src/kaetzli/         shared: repo (env.sh through bash), report (stdout + job summary),
                     gh (CI runs and artifacts), http_cache
src/kaetzli/cve/     the CVE reports: scan, context, history, and what they share
src/kaetzli/size/    the size reports: budget (rootfs-size), slim (vs-debian-slim),
                     history (size-history), trim (oci-trim), and sizes, their parser
src/kaetzli/elf/      the library checks: deps (check-rootfs-deps), versions
                     (check-symbol-versions), resolution (check-symbol-resolution),
                     and scan, what they read from a tree with pyelftools; hardening
                     (check-hardening), per package from staging/
src/kaetzli/sbom_check.py
                     test/check-sbom.py: what the SBOM says
src/kaetzli/kernel/  the kernel config checks: caps (kernel-caps), parity (kernel-parity),
                     config_diff (kernel-config-diff), and config, their .config reader
src/kaetzli/header_skew.py
                     tools/header-skew.py: the builder's -dev headers against our
                     libraries
src/kaetzli/updates/ the update check: upstream (what upstream released), release_notes,
                     check (check-updates), snapshot (check-snapshot),
                     snapshot_changes (snapshot-changes), versort (GNU sort -V) and http
src/kaetzli/automerge.py
                     tools/auto-merge.py: merging the green update pull requests
src/kaetzli/qemu/    the qemu harness, test/qemu-lib.sh in Python: machine (the command
                     line) and console (the running guest, on pexpect)
src/kaetzli/boot/    the boot tests that use it: smoke (test/boot.py), systemd,
                     network, listeners, ssh, container, podman, rootless,
                     persistent_var, sysext, verity, debug, vmm, node_conformance,
                     k8s; their goldens are tests/fixtures/<test>/;
                     timing, the boot time systemd records (boot-time-history)
src/kaetzli/k8s_demo.py
                     tools/k8s-demo.py: a multi-node kubeadm cluster of guests, up,
                     ps, kubectl, ssh, down
src/kaetzli/release.py
                     tools/release.py: a green main build as a GitHub release, or
                     --dry-run, and the snapshot name the image is assembled with
src/kaetzli/licenses.py
                     test/check-licenses.py: every package's LICENSE, against
                     test/dfsg-licenses.txt
tests/               pytest; fixtures/ holds real data cut down, and the bash versions'
                     output the Python had to reproduce
```

One Python file is outside the package: `image/sbom.py`, which writes the SBOM in the
assembly container. That has python3 and no venv, so it is stdlib only and imports
nothing from `kaetzli`; `tests/test_sbom_write.py` runs it the way the container does,
and the lint covers it as `../image/*.py`.

## Running

Use the host's Python 3.12 or newer with `venv`. On Debian and Ubuntu, install the
`python3-venv` package if needed; Fedora includes it by default. On first use,
`launch.py` creates `python/.venv` and installs `requirements.txt` with
`pip install --require-hashes --no-deps` (about fifteen seconds). It recreates the
environment when the lock file or Python interpreter changes. A `.pth` file adds `src/`
to the environment's import path; the package itself is not built or installed.

```sh
./test/cve-scan.py output                  # an entry point, from any directory
cd python
python3 launch.py pytest                   # the tests, or any module, in the venv
python3 launch.py ruff check . ../image/*.py && python3 launch.py ruff format --check . ../image/*.py
```

The project uses the standard `venv` and `pip` tools, with `pip-tools` to manage the lock
file. Python 3.12 is the minimum version declared in `pyproject.toml`, Ruff's target, and
`.python-version`; CI tests it and the newest Python release.

## Dependencies

Add dependencies to `requirements.in`; do not install them manually into the virtual
environment. Explain the dependency in the file and pull request, following the guidance in
`CLAUDE.md` under *Host-side code*. Run `./lock.sh` to compile the hashed
`requirements.txt` lock with pip-tools inside a Python 3.12 container. Existing pins are
preserved. Use `./lock.sh --upgrade-package NAME` to update one dependency. The Python
workflow recompiles the lock and fails if it differs. Dependabot proposes lock updates
after a release has been available for two weeks, and CI tests those updates.

## Adding a script

1. Implement a module under `src/kaetzli/` with a `main(argv)` function and run it through
   `kaetzli.report.run`. A `Note` ends the report with exit status 0.
2. Add a short entry point under `test/` or `tools/`, following `test/cve-scan.py`.
3. Add tests for the module. When porting a Bash script, include a golden test containing
   the original script's output on fixtures. The Python version should reproduce that
   output byte for byte, except for intentional changes documented in the test.
