# Feature

You own the design and the verification; delegate the code by role (`../SKILL.md`).

1. The decision exists as an ADR first. Read it with `docdag context NNNN --budget 400`. If there is
   none, draft one per the ADR procedure in `AGENTS.md` (`docdag new`, `status: proposed`); the user
   decides acceptance. Building on a `proposed` ADR is said out loud in the reply.
2. Name the oracle before writing code, and build it first if it is missing: a Lean model with a DRT
   suite (`core/drt/AGENTS.md`), a deterministic simulation (`core/sim/AGENTS.md`), or the
   Kubernetes differential test (`core/k8sdiff/AGENTS.md`).
3. Name the data shape before the logic: the types, the keys, the records and who writes each. Put
   it in the delegate's brief.
4. LKAL: human-written declarations and schemas are `.lkal`, never YAML. Values and schemas go
   through the LKAL Go module (LKAL section of `AGENTS.md`); no hand-written substitute schema.
5. Throughput checkpoint, four todo items (write `n/a: <reason>` instead of dropping one):
   - Blocking first steps: what lands before anything fans out (ADR, schema, oracle).
   - Independent workstreams: disjoint files or packages that can run in parallel.
   - Shared mutable state: files, keys or registries two workstreams would both write; split the
     target, or serialize.
   - Smallest safe decomposition: how many delegates, and why not fewer.
6. Delegate by role with the goal, the file scope, the data shape and the deciding check.
7. Verify on the matching surface: the oracle from step 2 plus the area's commands (検証コマンド in
   `AGENTS.md`). Read every delegate's diff and re-run its check yourself.
8. Lean statements are user-owned. Agents write proofs under `spec/Nayutar/Proofs/` with the same
   name and statement; a statement change goes to the user (Hard stops in `../SKILL.md`). Apply the
   formal-claim check in `../SKILL.md` before calling a proof done.
9. Add the area to the "implemented" list in `AGENTS.md` only after the step 7 oracle ran and passed.

Reply: what was built, the choices and why, the throughput checkpoint, the oracle output, open
decisions, and what was not verified.
