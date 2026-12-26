---
name: suggest-task
description: Survey the proposals, open pull requests, CI and the CVE and backlog reports, and suggest what to work on next at the size the user has time for, each with its next concrete step and what it needs from them. Read-only. Use when the user asks what to do next, what to work on, for a quick win, for something bigger, or for work that can run unattended.
---

# Suggest a task

Propose a few tasks at different sizes; the user picks. Nothing is changed on the way: bringing
the proposals up to date is `/tidy-proposals`, and pins are `/audit-pins`.

**A proposal is not a decision.** Being written down does not mean it will be built, or built as
written. Where one is undecided, the task to suggest is deciding.

## 0. What the user has

Read the request for a size: "quick", "I have the evening", "while I'm away". Unattended means no
decisions on the way. If nothing is said, suggest one task per size; do not ask.

## 1. What is broken or waiting comes first

```sh
git status -sb && git log --oneline main..HEAD       # work already begun
gh run list --branch main --limit 15 --json workflowName,conclusion,createdAt,url \
    --jq '.[] | select(.conclusion == "failure") | "\(.workflowName) \(.createdAt) \(.url)"'
gh run list --workflow rebuild.yml --limit 2         # the weekly rebuild of a release
gh pr list --json number,title,labels,createdAt \
    --jq '.[] | "\(.number) \(.createdAt[0:10]) [\([.labels[].name] | join(","))] \(.title)"'
```

- A failure on `main` that a later run of the same workflow has not cleared: a red `main` does not
  release, so it outranks everything.
- An `update/*` pull request normally merges itself the same night. One still open is red, carries
  `hold`, or touches more than `tools/auto-merge.py` accepts, and each needs a person.
- Uncommitted or unpushed work: finishing it is usually the best quick win.

## 2. What could be done

- **`docs/proposals/`**: read each status paragraph
  (`grep -m1 -A6 '^\*\*Status' docs/proposals/*.md`), then the whole file for those that could fit.
  Open work is in *Order*, *Open*, *Gaps* and *Open questions*. Check that a step is really open
  before suggesting it. A large proposal often has a small first step; suggest the step.
- **CVEs**: `./test/cve-context.py` reads CI's newest scan. The first run of a day looks up every
  CVE and takes minutes, so start it in the background first. Worth suggesting: anything in KEV,
  and *Debian patched this version*, where a patch exists to carry (`docs/guides/patches.md`).
  *Fixed in a newer release* normally arrives by itself; if it has not, that is an `/audit-pins`
  finding.
- **Backlogs**, where shorter is better: `test/known-*.txt`, `test/unit-exposure.txt`, our own
  patches in `packages/*/patches/*.patch`.
- **Size and boot time**: `./test/size-history.py` and `./test/boot-time-history.py`, which
  need the reports of an image in `output/`; skip them without one. An unexplained step up is a
  task; small drift is not.

## 3. Size each one

Count what it touches, since builds and CI dominate the time:

- **S**: docs, a check, a host tool, a test, one leaf package. No decision needed.
- **M**: a new package with its license, signature key, tests and size budget; a kernel fragment
  (both arches); a launcher feature (Linux and macOS, with its tests).
- **L**: a new extension, assembly or boot changes, anything changing several packages at once.
  Suggest it only as a sequence of pull requests that each stand alone.

Say when a task implies a long build: glibc, systemd and the kernel take tens of minutes, and an
edit to `build.sh`, `tools/lib.sh` or `builder/build-package.sh` rebuilds every package in CI.

Then what it needs from the user: nothing, a decision (name it), KVM, a Mac, a cloud account, a
repository setting, or a signing key to pin (always a person's commit). Blocked work is not
suggested; name the block.

## 4. Rank and suggest

Within a size, prefer what finishes or unblocks something, then what someone running kaetzli would
notice, then what can run unattended, then what moved recently. Drop anything that breaks a
constraint in `CLAUDE.md`.

At most three per size asked for, each in a few lines:

- **Task**: the proposal or source, and the step.
- **Size**, and why.
- **Needs from you**.
- **Done means**: the test or check that shows it.

Then, briefly: **Decide first** (proposals to question before anyone builds them, with the
question) and **Waiting** (blocked items, and on what).

Finish with `AskUserQuestion`: which to start, the recommended one first, or none. If one is
chosen, read its source again and start it under `CLAUDE.md`'s rules. A decision starts as a
conversation, not code.
