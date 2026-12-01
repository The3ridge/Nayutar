# Investigation

Read-only. The output is a cited explanation or a recommendation, never a change to the tree.

1. Find the decisions first: `docdag query --binding` for what is in force, and
   `docdag context NNNN --budget 400` for one decision and its neighbours. Open an ADR file only for
   the lines you cite.
2. Trace the code the question is about. Cite each claim as `file:line` and label it measured,
   inferred or guess.
3. When a run would settle a point (a test, a DRT suite, a probe in a scratch directory), run it
   instead of reasoning about it.
4. Answer with how it works, where things live and the gotchas. For a choice between options, give a
   trade-off table and a recommendation.
5. Give a real judgment. If the premise of the question is wrong, say so.

If the answer calls for a change, stop and hand back; the change runs under `bug-fix.md` or
`feature.md`.
