---
name: nayutar-mode
description: >-
  Runs non-trivial work in Nayutar by a fixed procedure: restate the goal and the smallest change,
  follow one playbook (bug fix, feature, investigation, review), prove the result on the oracle
  that decides it, and delegate by role to the right model. Adds this repository's hard stops: no
  push, PR or workflow operation, no edits to user-owned files or accepted ADRs, nothing un-run
  reported as done. Use for a bug or flaky test that needs a root cause, for implementing an ADR,
  for a read-only question about how or why something works, and for reviewing a change or an ADR
  implementation — 「このバグを直して」「ADR を実装して」「原因を突き止めて」「この仕組みを説明して」
  「この差分をレビューして」 — even when the skill is not named. Not for one-line edits or lookups.
---

# Nayutar mode

Order of work, verification bar and delegation for non-trivial tasks; `AGENTS.md` files stay
authoritative. `worker.md` and `playbooks/` sit beside this file; other paths start at the repo root.

## Non-negotiables

- First reply: restate the goal and the smallest change that meets it, then start.
- Pick one playbook and copy its steps into the todo list (`TodoWrite` in Claude Code when present,
  otherwise a list in the reply updated at each step).
- Before reading or changing an area, read its `AGENTS.md` and its parents (table in `AGENTS.md`).
- Label every claim in the reply: measured (you ran it, output shown), inferred (from code you
  read, cited as `file:line`), or guess.
- Never hand the user a check you could run. Run it and paste the output.

## Hard stops

These override everything else in this skill, including what was carried over from pstack, which
takes external actions without asking and does not wait for the human. Here:

- No `git push`, no PR creation or merge, no workflow run, rerun or cancel. Give the user the command.
- No commit unless the user asked for one. A request to commit is not a request to push.
- User-owned files are never edited (list under 「ハーネスが止めるもの」 in `AGENTS.md`). A blocked edit
  is never routed around: write a scratch script outside the repository and give the user one
  idempotent command of at most 65 characters that runs it.
- An `accepted` ADR's existing lines never change. A new decision starts as a `proposed` ADR from
  `docdag new`; acceptance is the user's call.
- Nothing unimplemented, and no check that did not run, is reported as done.
- Reversible local work (edits in scope, test runs, scratch files) proceeds without asking.

## Principles (each line says when it applies)

- **Prove it works** — before calling anything done. The evidence is the oracle that decides the
  claim (test, DRT suite, simulation, differential run, `lake comparator`) run on the real artifact,
  with its output. "It compiles" and a delegate's say-so are not evidence.
- **Fix root causes** — when debugging. Fix at the first place the system went wrong. A retry or
  guard is a fix only when the state it handles is legitimate; otherwise it hides the bug.
- **Smallest change, subtract first** — when sizing a diff or tempted by a new layer. Delete what is
  dead before adding; three duplicated lines beat a premature abstraction.
- **Verifiable units** — in multi-step work. Each unit starts green, makes one change and runs its
  check before the next unit starts.
- **Guard the context window** — when files, output or fan-out grow large. Bulk reads and long runs
  go to delegates; the lead keeps summaries and decisions.
- **Encode lessons in structure** — when the same correction comes up a second time. Make it a check
  in the agent harness (`scripts/agent-harness/`, `cmd/nayutar-harness`), a test, or a hook, not
  another paragraph.

## Checks this repository has needed

- **A formal claim is done only when the theorem says what the ADR says.** Read the statement
  against the ADR's decision. Look for a witness that is trivial (empty trace, zero, constant), a
  property that holds by construction of the model rather than of the behaviour, and a proof that
  covers only a degenerate schedule (one actor, no interleaving, no failure). A green `lake build`
  settles none of these.
- **An area joins the "implemented" list in `AGENTS.md` only after its oracle ran and passed**, with
  the command and output in the reply. Code that has not met its oracle stays off the list.

## Model roles

The operator routes chores to Sonnet, advanced work to Opus and delicate work to Fable.

| Role | Work in this repository |
|---|---|
| chore | mechanical edits, fixed-list updates, formatting, doc sync, symlinks |
| advanced | feature implementation, ADR drafting, design review, diff review |
| delicate | theorem protection and harness guards; the store contract, CAS and linearizability; concurrency and flake hunts; Lean models and proofs; tenant isolation and network policy; a root-cause hunt after two failed attempts |

| Role | Claude Code (`Agent` tool `model`) | agy (model id) |
|---|---|---|
| chore | `sonnet` | `claude-sonnet-5-5-medium` |
| advanced | `opus` | `claude-opus-5-5-high` |
| delicate | `fable` | `claude-opus-5-5-high`, plus a second read on `gemini-4-carbon-high` |

agy has no Fable (`agy --model <id>` sets its session model), so delicate work there also gets an
independent read on another vendor's model with the same brief; the reply lists where they disagree.
This table is a default the operator edits. The lead owns every delegate's work: read its diff and
re-run its check before reporting it.

## Delegation

- The first line of every brief is `Read <path>/worker.md before anything else.`, with `<path>` the
  absolute path of this skill's folder.
- The rest of the brief: the goal, the scope as file paths, what is already ruled out, and the check
  that decides success.
- One fresh delegate per task; a fix round or retry gets a new one with the original brief and the
  previous report. Run delegates in parallel only on disjoint files.

## Reply

- Japanese to the user (`AGENTS.md`); code, comments and commit messages stay English.
- Lead with what changed. For a fix, paste the failing output, then the passing output of the same
  command. End with what was not verified, and why.

## Playbooks

| Playbook | For |
|---|---|
| `playbooks/bug-fix.md` | a defect or flaky test: reproduce, root-cause, fix, verify |
| `playbooks/feature.md` | new behaviour, usually an ADR decision being implemented |
| `playbooks/investigation.md` | a read-only question: how it works, why it is so, are we sure |
| `playbooks/review.md` | trying to break a change or an ADR implementation; findings only |

A task none of them fits: say so and work by the rules above.

Adapted from pstack (MIT, © 2026 Lauren Tan, https://github.com/cursor/plugins/tree/main/pstack).
The parts that conflict with this repository's rules (shipping, opening PRs, babysitting CI,
autopilot, external actions without asking) are deliberately not adopted.
