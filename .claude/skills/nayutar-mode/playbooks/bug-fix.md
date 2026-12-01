# Bug fix

You own the diagnosis and the verification; delegate the search and the fix by role (`../SKILL.md`).
Every shipped line traces to runtime evidence. A change that "might help" is a hypothesis: if the
evidence refutes it, revert it.

1. Reproduce it yourself on the surface where it was seen, with the repository's own commands
   (検証コマンド in `AGENTS.md`, and the area `AGENTS.md`). Keep the failing output. If it will not
   reproduce, tighten the conditions or add instrumentation until it does; ask the user only after
   that, with the specific reason.
2. For a flake, measure before touching anything: run it N times
   (`go test -count=<N> -run '<regexp>' <package>`) and record the failures out of N. State N; the
   same N runs after the fix.
3. Binary-search the cause. Write the candidate hypotheses down, take the split that rules out the
   most, and get runtime evidence (a log line, a counter, a trace) for each step instead of
   guessing from the code. Confirm the mechanism with a run before planning the fix.
4. Fix at the first place the system went wrong, with the smallest change the evidence supports.
   Find every caller with the same fault and cover those too.
5. To try variants without touching the tree, put candidate files in a scratch directory and an
   overlay file `{"Replace": {"<absolute path in tree>": "<absolute path in scratch>"}}` next to
   them, then `go test -overlay <scratch>/overlay.json -run '<regexp>' <package>`, or
   `go test -c -overlay <scratch>/overlay.json -o <scratch>/pkg.test <package>` for a binary to
   rerun. A path that does not exist in the tree adds a file.
6. Verify on the same surface with the step 1 command (and the same N for a flake). A different
   surface or an inconclusive run is not a pass; say so.
7. If the user asked for a commit, the failing reproduction lands in its own commit before the fix.

Reply: what was broken, the root cause and its evidence, the fix, the failing-then-passing output,
and for a flake the failures out of N before and after.
