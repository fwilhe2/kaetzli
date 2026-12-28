---
name: audit-pins
description: Audit what the nightly updater and Dependabot do not move - version holds in env.sh (UPSTREAM_IGNORE, UPSTREAM_NUM), held or stuck update pull requests, carried patches, Go versions in go.mod, tool versions in workflows, example images, allowlist entries - and check the update automation itself. Lifts what is mechanical and reports what each remaining hold waits for. Use when the user asks about pinned, outdated, stuck or held-back versions, whether updates still work, or about Dependabot's configuration.
---

# Audit the pins

Everything here is pinned on purpose, and most pins move by themselves: `update-packages.yml`
bumps packages, patch series, the Debian snapshot, Go and Rust; Dependabot does the actions,
`python/` and `go/tools`; `auto-merge.yml` merges the package updates that are green. This skill is about the rest:
versions held back for a reason that may have cleared, and pins no updater looks at.

Never bump by hand what the updater will bump tonight.

## 0. Is the automation working?

These are independent, so run them at the same time (all packages take a minute or two):

```sh
./tools/check-updates.py
./tools/check-toolchains.py
./tools/check-snapshot.py
gh run list --workflow update-packages.yml --limit 5
gh run list --workflow auto-merge.yml --limit 5
gh pr list --json number,title,author,labels,createdAt,statusCheckRollup \
    --jq '.[] | "\(.number) \(.createdAt[0:10]) \(.author.login) [\([.labels[].name] | join(","))] \([.statusCheckRollup[] | select(.conclusion == "FAILURE") | .name] | join(",")) \(.title)"'
```

- A package that is behind with a pull request from last night is normal. Behind for days is a
  finding: read why its pull request is red, on `hold`, or missing.
- A package the checker cannot look up is a finding. "Up to date" is only as good as the filter:
  step 1 looks at what the filters hide.
- A refused signature means a new upstream key. Report it with the fingerprint and where upstream
  publishes it. Pinning it is a person's commit; never run `tools/pin-upstream-key.sh` for them.

## 1. Find every hold

```sh
grep -nE '^(UPSTREAM_(IGNORE|NUM|SUBDIR|PATCH_SKIP|SNAPSHOT_MAJOR)|FOLLOWS)=' packages/*/env.sh
ls packages/*/patches/*.patch                                # ours, not upstream's series
grep -nE '^(go|toolchain) ' go/go.mod go/tools/go.mod        # the launcher's Go: nothing bumps it
grep -nE '^ARG .*=' examples/*/Containerfile
grep -rnE '^ +version: |uses: .*# main' .github/workflows .github/actions
grep -vE '^(#|$)' test/known-*.txt
cat .github/dependabot.yml python/requirements.in
```

Many `UPSTREAM_*` lines only describe how upstream names releases (dbus's odd minors, tzdata's
letters) and are not holds. Those that are, today:

- **openssl on 3.5**, the LTS until 2030-04-08, by decision: curl and openssh compile against ours
  (`DEPENDS=`), whatever sid has;
- **glib on even minors**, its stable series, coupled to sid's headers;
- **gcc on the builder's major**, which moves with the Debian snapshot;
- **`packages/kubernetes-<minor>`**, on patch releases of the previous minor by design.

## 2. For each hold: reason, condition, upstream now

1. **Reason**: the comment beside it, or `git log -S'<the line>' -- <file>`. No reason anywhere is
   a finding: write it down, or lift the hold.
2. **Condition**: what has to happen for it to go, such as sid moving to a new SONAME, or a
   release that contains our patch.
3. **Now**: what upstream has released (`gh release list -R <owner>/<repo> --limit 5`, or the
   index in `env.sh`), and for a coupling to sid, what sid ships (`tools/header-skew.py` after a
   build, or the package's page on tracker.debian.org). Also whether the held branch still gets
   security fixes, and until when.

Then classify it:

- **Liftable**: the condition is met.
- **Still held**: say what it waits for. Correct the comment if it no longer says so.
- **Stale**: it matches nothing any more. Remove it.

Special cases:

- **Our patches** fail at extraction once a release contains them, so they need no check for that.
  Look instead for one whose fix is upstream but unreleased for long, or never sent upstream.
- **`go/go.mod`'s toolchain** builds the released launcher and ships its standard library. Compare
  it with `go.dev/dl`: behind on a patch release is a security finding, and a minor whose support
  has ended is one too.
- **Allowlists** (`test/known-*.txt`, `test/cve-not-affected.txt`): the checks and `cve-scan.py`
  report entries that match nothing. Read them in CI's latest run rather than rebuilding.

## 3. Lift what is mechanical

One at a time, each on its own branch, and only when it needs no decision:

| Pin | How |
| --- | --- |
| a package | its `UPSTREAM_*` line, then `./tools/bump-version.sh <pkg> <ver>` (`--vendor` for the second tarball) |
| Go or Rust in the builder | `./tools/bump-toolchain.sh <go\|rust> <ver>` |
| the Debian snapshot | `./tools/bump-snapshot.sh` |
| a Python dependency | `python/lock.sh --upgrade-package <name>`, after `python/requirements.in` if it names a bound |
| the launcher's Go | `toolchain` in `go/go.mod`, then `go vet` and `go test ./...` in `go/` |
| an example | version and SHA-256 together, checked against upstream's published one, then build it |

Verify a package with `./build.sh <pkg>` in the background, then the static checks and boot tests
from `CLAUDE.md` that cover it. If the build cannot run here, say so and leave it to the pull
request's CI.

Ask first for anything someone running kaetzli would notice, and for the holds that are decisions
rather than waits: a new openssl series, a new Kubernetes minor (which also needs the previous
minor's package, `docs/guides/sysext.md`), a new gcc major, raising the Python baseline.

## 4. Check what the updaters cover

- `.github/dependabot.yml` covers `github-actions`, `/python` and `/go/tools`. A new manifest
  without an entry is a finding, with the lines to add. Package pins do not belong there.
- Every package is one the checker handles: it has an upstream, or is `LOCAL_SOURCE` or `FOLLOWS`.
- An action pinned to a commit of a `main` branch gets no Dependabot update: list it with its age.

## 5. Report

| Pin | Held at | Newest | Waits for | Done |
| --- | --- | --- | --- | --- |

Below it: what is wrong with the automation, pins nobody updates, and the questions, asked with
`AskUserQuestion` in one batch. Commit only if the user asks, one commit per pin, the message
saying why it was held and what cleared it.
