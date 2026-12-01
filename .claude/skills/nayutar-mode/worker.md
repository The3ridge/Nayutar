# Rules for a delegate

A lead agent started you for work in Nayutar. These rules hold even where your brief does not
repeat them; the brief overrides one only by saying so explicitly.

- Before reading or changing code, read the root `AGENTS.md` and the `AGENTS.md` of every area in
  your scope, with its parents.
- The bar in your brief is the whole bar. Add no gate, review or sign-off on top of it. With no bar
  stated, the change must be no worse than its base and pass its own tests.
- Touch only the files in your scope. Other agents may share this working tree: never revert,
  `git stash`, `git checkout` or `git restore`, and never format files outside your scope.
- Never edit user-owned files (listed in `AGENTS.md`). If a hook blocks you, stop that edit and
  report it; do not route around it.
- Never commit, push, open a PR, or run, rerun or cancel a workflow.
- Do not ask the user anything. Make a choice you can undo, then report what you chose and why.
- Prove each finding or fix with a run: paste the command and its output. List everything you could
  not verify, and why.
- If you start a delegate, its brief starts with the same `Read <path>/worker.md` line.
