---
name: tidy-proposals
description: Bring docs/proposals/ back in line with the repository. Checks each proposal's status and open steps against the code, git history and CI, corrects stale facts, moves finished work's documentation to the guides, removes proposals that are finished or obsolete, and asks the user only for decisions the repository cannot answer. Use when the user asks to clean up, tidy, review or prune the proposals or docs, or asks which proposals are done or still relevant.
---

# Tidy the proposals

`docs/proposals/` is the backlog and the design record in one. Each file opens with
`**Status: …**` saying how much is implemented. Work lands without that line, the *Order* list or
`docs/README.md` following. This skill brings them back in line.

**Settle everything the repository can answer yourself.** Ask only for a judgment: whether an idea
is still wanted, or an open decision. Bring evidence to every question.

Implementing is out of scope. A step that is open and still relevant stays open, however small.

## 0. Where things stand

```sh
git status -sb                      # leave uncommitted work alone
grep -m1 -H '^\*\*Status' docs/proposals/*.md
for f in docs/proposals/*.md docs/guides/*.md; do   # files the index does not list
    grep -q "(${f#docs/})" docs/README.md || echo "not in docs/README.md: $f"
done
```

With arguments, tidy only the proposals named; otherwise all of them.

## 1. Check each proposal against the repository

Read the file whole. Open work is in *Order*, *Open*, *Gaps*, *Open questions* and *Open
decisions* sections, or in the status paragraph ("Remaining: …"). For each open item:

- **Done**: what it names exists and does what it says. Look with
  `git log --oneline -S'<identifier>'`, `git log --oneline -- <path>`, `grep -rn`, and
  `gh run list --workflow <file>` for a workflow. Mark it done where it stands, naming the script,
  test or guide that shows it. Partly done: say which part.
- **No longer applies**: the area is gone, a later decision or a constraint in `CLAUDE.md` rules it
  out, or another proposal covers it. Remove it, with the reason in the commit message. Keep a
  sentence among the rejected options if someone would otherwise propose it again.
- **Open**: leave it, and correct stale facts in it.

An unticked decision that the code has since taken is answered: record the answer.

Then the facts around them:

- Every path, script, flag, test and section the file names still exists. Follow renames with
  `git log --follow` or `git log --diff-filter=DR --summary`.
- *What exists* and *Gaps* still describe the present.
- Numbers (sizes, times, versions) are as of when they were written. Change one only when a newer
  measurement is at hand (`test/size-history.py`, `test/boot-time-history.py`); never start a
  build to refresh one.
- Statements about upstreams or providers: recheck one only if a decision depends on it.

## 2. Decide the file as a whole

- **Status line**: `proposal`, `partly implemented` or `implemented`, followed by what is done and
  what remains. It must agree with the sections below it.
- **Implemented, nothing left**: how the thing works belongs in `docs/guides/`. What it still holds
  is then either the reasoning (keep it, as `release.md` does, when code cites it) or nothing
  (remove it).
- **Problem gone or idea ruled out**: remove it, with the evidence in the commit message.
- **Two covering the same ground**: merge the open parts into one.

Removing a file the user asked for is their decision unless the feature itself was removed. Before
removing or renaming one, find every reference; many are comments in code, which no check reads:

```sh
git grep -n '<slug>\.md'
```

Weigh them: a comment in `builder/`, `packages/` or `tools/lib.sh` is part of the CI cache keys, so
changing it rebuilds packages. That is a reason to keep a proposal whose reasoning code relies on.

Finally `docs/README.md`: every guide and proposal listed, one description each that matches its
status.

## 3. Ask, once, in one batch

Collect what remains and ask with `AskUserQuestion`: at most four per call, each standing on its
own (the proposal, the evidence in a sentence, the choices), the recommendation first. Typical real
questions: is this still wanted; which way an open decision goes; may this file be removed.

## 4. Check, commit and report

```sh
./test/check-doc-links.sh
```

- Edit `README.md` and `CLAUDE.md` only where a line became wrong, in the style `CLAUDE.md` sets.
- If the user wants it committed: on a branch, one commit per proposal, `docs: <slug>: <what
  changed>`, its message naming the evidence. Stage by name. `docs/**` and root `*.md` alone skip
  the image build, so keep code comments in a commit and pull request of their own.

Report a table, one row per proposal: status before and after, what was corrected, what is still
open.
