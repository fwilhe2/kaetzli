# python/

The `kaetzli` package contains the shared code used by Python scripts in `test/` and
`tools/`, along with their tests and dependency lock file. The package is used only by the
build and test tooling; it is not included in the images.

```
launch.py            what each entry point calls: stdlib only, keeps .venv equal to the
                     lock and runs the module there
requirements.in      the dependencies, each argued; requirements.txt is its hashed lock
lock.sh              requirements.in → requirements.txt, on Python 3.12 in a container
src/kaetzli/         the modules below
tests/               pytest; fixtures/ holds real data cut down, and the bash versions'
                     output the Python had to reproduce
```

| In `src/kaetzli/` | |
| --- | --- |
| `repo`, `report`, `gh`, `http_cache` | Shared: `env.sh` through bash, output and job summaries, CI runs and artifacts, cached HTTP |
| `qemu/` | The harness of the boot tests: the command line (`machine`) and the running guest (`console`) |
| `boot/` | The boot tests, one module per `test/*.py` |
| `elf/`, `kernel/` | Checks of libraries, symbols and hardening, and of the kernel's configuration |
| `cve/`, `size/`, `image_diff` | Reports: vulnerabilities, sizes, and what a build changes |
| `licenses`, `sbom_check`, `kubernetes_minors` | Checks of package metadata |
| `updates/`, `automerge` | What upstream released, and merging the green update pull requests |
| `release`, `rebuild`, `source` | Publishing a release, rebuilding one, and its corresponding source |
| `k8s_demo`, `header_skew` | `tools/k8s-demo.py` and `tools/header-skew.py` |

The docstring at the top of each module says what it does.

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
