---
name: new-proposal
description: Write up an idea as a design note in docs/proposals/. Interviews the user, challenges the idea against the project constraints and what already exists, then writes docs/proposals/<slug>.md and its docs/README.md entry. Use when the user asks to propose, plan, write up, file or note down a feature, a package, an extension or "something to do later".
---

# Write a proposal

GitHub issues are disabled here: work that is not done yet lives in `docs/proposals/`, one file
per idea, each saying at the top how much of it is implemented. This skill turns what the user has
in mind into one. It does not implement it.

Something small enough to do now needs no proposal: say so, and offer to do it instead.

## 1. Ask what they want

If the request already says it, restate it in one sentence and go on. Otherwise ask, with
`AskUserQuestion` where the answers are choices:

- What can someone running kaetzli not do today, or what goes wrong?
- Where does it show: the VM image, the OCI image, an extension, the launcher, the build, CI?
- What would done look like, as a command someone runs or a test that passes?

At most three questions per round. Stop once the answers would not change the proposal.

## 2. Look before writing

State facts, not guesses:

- `ls docs/proposals/`, and `grep -ril <topic> docs/`: if one covers it, offer to extend that one.
- `docs/guides/` and the code for the area: what exists and what is half there. `CLAUDE.md` says
  where things live and which couplings break silently.
- What was decided against: *Not recommended*, *Rejected*, *Considered and not proposed* and
  *Not changed, on purpose* sections, and `git log --diff-filter=D --name-only -- docs/proposals`
  for proposals that were removed, with the reason in the commit.
- Claims about upstream, a provider or another distribution come from their documentation or
  source, linked, with the date or version looked at.

## 3. Challenge it

Say plainly where the idea runs into something, and ask how to resolve it:

- **The six constraints** (`CLAUDE.md`, *Project constraints*) are fixed. If the idea breaks one
  (a replacement for systemd, glibc, coreutils or bash; real hardware; an interpreter in the
  image; a non-free license), say which, and offer an alternative that keeps it. Never write the
  violation up as an option.
- **A new package** answers the questions in *Adding a package*: maintained, established, a more
  modern option equally established, what it drags in, an interpreter at runtime.
- **Base or extension?** The base keeps what a general-purpose Linux needs; engines and tools are
  extensions (`docs/guides/sysext.md`). An extension's packages cannot link against each other.
- **Does the kernel have it?** `CONFIG_MODULES` is off, so a missing symbol is a kernel change, on
  both arches.
- **Is it already there?** Built in, reachable another way, or possible for a user with `--extra`,
  their own extension or an image from `examples/`.
- **Is the stated fix the real problem?** Ask what they were doing when they hit it.
- **One proposal or two?** Split independent parts.

Disagree when there is reason to, with the reason. When the scope is agreed, summarize it in a few
lines and get a go-ahead before writing.

## 4. Write it

`docs/proposals/<slug>.md`, the slug short, lowercase, hyphenated. The status paragraph is
required; use only the other sections the idea needs:

```markdown
# <Title>

**Status: proposal.** What this describes, in two or three sentences, and that nothing is
implemented yet.

## What exists

The current state, with a path for every claim, and the gap.

## Proposed

What to build, where it lives, and why this over the alternatives considered.

## Tests

What would prove it: the `test/` script, new or extended, and what it must fail on.

## Open questions

Decisions still to make, each with a recommendation.

## Scope

What is left out, and what was rejected, with the reason.

## Order

1. Steps that each land as one pull request, facts and decisions first.
```

Plain, concise prose like the other proposals, with no trace of the conversation. Name what the
change costs: image size (`test/size-budget.txt`), new dependencies, CI time.

Then add its line under *Proposals* in `docs/README.md`, and check:

```sh
git add -N docs/proposals/<slug>.md     # the check reads the files git tracks
./test/check-doc-links.sh
```

Show the user the path and ask whether to commit. If yes: on a branch (`main` takes only commits
that passed `result`), staging those two files by name. A change to `docs/**` alone skips the
image build.
