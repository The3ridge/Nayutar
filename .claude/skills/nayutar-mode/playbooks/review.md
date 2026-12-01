# Review

Adversarial review, adapted from pstack's interrogate. Reviewers try to break the change; a finding
survives only when a run proves it. Report findings; do not fix.

1. Scope: what the user named, otherwise the branch diff against `main` plus the working tree
   (`git diff main...HEAD` and `git status`).
2. Intent, in your own words. For an ADR implementation the intent is the ADR's decision section,
   item by item: number the items so every finding can name the one it breaks.
3. Fan out reviewers in parallel, one per area the scope touches, on the advanced role or, for a
   delicate area, the delicate role (`../SKILL.md`). Each brief starts with the `worker.md` line,
   then gives the scope, the numbered intent and this:
   > Break this change. Report only findings you proved with a run against the real code: a failing
   > test, a repro script, or command output that shows the wrong behaviour. For each, give a title,
   > the exact command, the output it printed and the output the intent requires. Never modify the
   > tree: keep repros in a scratch directory and try mutations through `go test -overlay`. Leave out
   > anything you did not run. No findings is a valid result.
4. Mutation checks: to see whether a test really guards a property, overlay a broken copy of the
   implementation (`bug-fix.md` step 5 has the overlay form) and confirm the test fails. A test that
   still passes against the broken copy is a finding.
5. Verify: re-run every finding's command yourself. Keep it when the output shows the failure and the
   failure breaks the intent; drop the rest. Merge findings that share a root cause.
6. Classify each kept finding: "does not conform to the decision", or "conforms but is weaker than it
   claims" (a test that cannot fail, a trivial witness, an oracle that skipped the case). Apply the
   formal-claim check in `../SKILL.md` to every Lean claim in scope.
7. List what was not run and why (for example anything that needs a real cluster).

Output: the intent; each verified finding with its command, output, the intent item it breaks, its
class and the reviewers that found it, or "no verified findings"; the dropped count per reviewer
with the reason; what was not run.
