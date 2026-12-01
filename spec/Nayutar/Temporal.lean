namespace Nayutar.Temporal

/-- An infinite execution trace over state space `S`. -/
abbrev Trace (S : Type) := Nat → S

/-- A temporal predicate over infinite traces. -/
abbrev TempPred (S : Type) := Trace S → Prop

/-- The suffix of `tr` starting at index `k`. -/
def suffix {S : Type} (tr : Trace S) (k : Nat) : Trace S :=
  fun n => tr (n + k)

/-- Lift a state predicate to hold at the initial state of a trace. -/
def liftState {S : Type} (p : S → Prop) : TempPred S :=
  fun tr => p (tr 0)

/-- Lift a transition relation (action) to hold on the first step of a trace. -/
def liftAction {S : Type} (a : S → S → Prop) : TempPred S :=
  fun tr => a (tr 0) (tr 1)

/-- Action `a` is enabled in state `s` when at least one successor exists. -/
def enabled {S : Type} (a : S → S → Prop) (s : S) : Prop :=
  ∃ s', a s s'

/-- Temporal necessity (`□P`): `P` holds on every suffix of `tr`. -/
def always {S : Type} (P : TempPred S) : TempPred S :=
  fun tr => ∀ k, P (suffix tr k)

/-- Temporal possibility (`◇P`): `P` holds on some suffix of `tr`. -/
def eventually {S : Type} (P : TempPred S) : TempPred S :=
  fun tr => ∃ k, P (suffix tr k)

/-- Trace-level entailment (`∀ tr, P tr → Q tr`). -/
def entails {S : Type} (P Q : TempPred S) : Prop :=
  ∀ tr, P tr → Q tr

/-- Temporal leads-to (`P ↝ Q ≡ □(P → ◇Q)`). -/
def leadsTo {S : Type} (P Q : TempPred S) : TempPred S :=
  always (fun tr => P tr → eventually Q tr)

/-- Weak fairness for action `a`: `□◇(¬enabled a) ∨ □◇a`. -/
def weakFairness {S : Type} (a : S → S → Prop) : TempPred S :=
  fun tr =>
    always (eventually (liftState (fun s => ¬ enabled a s))) tr ∨
    always (eventually (liftAction a)) tr

private theorem exists_of_not_forall {α : Type} {p : α → Prop} (h : ¬ ∀ x, p x) : ∃ x, ¬ p x :=
  Classical.byContradiction fun hne =>
    h fun x => Classical.byContradiction fun hnpx => hne ⟨x, hnpx⟩

theorem suffix_zero {S : Type} (tr : Trace S) : suffix tr 0 = tr := by
  funext n
  dsimp only [suffix]
  exact congrArg tr (Nat.add_zero n)

theorem suffix_suffix {S : Type} (tr : Trace S) (j k : Nat) :
    suffix (suffix tr j) k = suffix tr (j + k) := by
  funext n
  dsimp only [suffix]
  exact congrArg tr (by omega)

theorem liftState_suffix {S : Type} (p : S → Prop) (tr : Trace S) (k : Nat) :
    liftState p (suffix tr k) ↔ p (tr k) := by
  dsimp only [liftState, suffix]
  rw [Nat.zero_add]

theorem liftAction_suffix {S : Type} (a : S → S → Prop) (tr : Trace S) (k : Nat) :
    liftAction a (suffix tr k) ↔ a (tr k) (tr (k + 1)) := by
  dsimp only [liftAction, suffix]
  rw [Nat.zero_add, Nat.add_comm 1 k]

theorem always_now {S : Type} {P : TempPred S} {tr : Trace S} (h : always P tr) : P tr := by
  have h0 := h 0
  rw [suffix_zero] at h0
  exact h0

theorem always_suffix {S : Type} {P : TempPred S} {tr : Trace S} (h : always P tr) (k : Nat) :
    always P (suffix tr k) := by
  intro j
  rw [suffix_suffix]
  exact h (k + j)

theorem always_idem {S : Type} {P : TempPred S} {tr : Trace S} :
    always (always P) tr ↔ always P tr :=
  ⟨fun h => always_now h, fun h k => always_suffix h k⟩

theorem always_unfold {S : Type} {P : TempPred S} {tr : Trace S} :
    always P tr ↔ P tr ∧ always P (suffix tr 1) := by
  constructor
  · intro h
    exact ⟨always_now h, always_suffix h 1⟩
  · intro ⟨h0, hnext⟩ k
    cases k with
    | zero =>
      rw [suffix_zero]
      exact h0
    | succ k =>
      have hk := hnext k
      rw [suffix_suffix, Nat.add_comm 1 k] at hk
      exact hk

theorem always_mono {S : Type} {P Q : TempPred S} {tr : Trace S}
    (himp : entails P Q) (hP : always P tr) : always Q tr :=
  fun k => himp (suffix tr k) (hP k)

theorem always_and {S : Type} {P Q : TempPred S} {tr : Trace S} :
    always (fun t => P t ∧ Q t) tr ↔ always P tr ∧ always Q tr :=
  ⟨fun h => ⟨fun k => (h k).1, fun k => (h k).2⟩, fun ⟨hP, hQ⟩ k => ⟨hP k, hQ k⟩⟩

theorem eventually_now {S : Type} {P : TempPred S} {tr : Trace S} (h : P tr) : eventually P tr :=
  ⟨0, by rw [suffix_zero]; exact h⟩

theorem eventually_mono {S : Type} {P Q : TempPred S} {tr : Trace S}
    (himp : entails P Q) (hP : eventually P tr) : eventually Q tr := by
  obtain ⟨k, hk⟩ := hP
  exact ⟨k, himp (suffix tr k) hk⟩

theorem eventually_eventually {S : Type} {P : TempPred S} {tr : Trace S}
    (h : eventually (eventually P) tr) : eventually P tr := by
  obtain ⟨j, k, hjk⟩ := h
  rw [suffix_suffix] at hjk
  exact ⟨j + k, hjk⟩

theorem eventually_always_and {S : Type} {P Q : TempPred S} {tr : Trace S}
    (hP : eventually (always P) tr) (hQ : eventually (always Q) tr) :
    eventually (always (fun t => P t ∧ Q t)) tr := by
  obtain ⟨i, hi⟩ := hP
  obtain ⟨j, hj⟩ := hQ
  have hi' : always P (suffix tr (i + j)) := by
    have h := always_suffix hi j
    rw [suffix_suffix] at h
    exact h
  have hj' : always Q (suffix tr (i + j)) := by
    have h := always_suffix hj i
    rw [suffix_suffix, Nat.add_comm j i] at h
    exact h
  exact ⟨i + j, always_and.mpr ⟨hi', hj'⟩⟩

theorem weakFairness_iff_always_enabled_leadsTo {S : Type} (a : S → S → Prop) (tr : Trace S) :
    weakFairness a tr ↔
      leadsTo (always (liftState (enabled a))) (liftAction a) tr := by
  constructor
  · intro h k hen
    rcases h with hdis | hact
    · obtain ⟨j, hj⟩ := hdis k
      exact False.elim (hj (hen j))
    · exact hact k
  · intro h
    rcases Classical.em (always (eventually (liftState (fun s => ¬ enabled a s))) tr) with hdis | hndis
    · exact Or.inl hdis
    · refine Or.inr ?_
      obtain ⟨k0, hk0⟩ := exists_of_not_forall hndis
      have hallEn : always (liftState (enabled a)) (suffix tr k0) := by
        intro j
        exact Classical.byContradiction fun hne => hk0 ⟨j, hne⟩
      intro k
      have hall : always (liftState (enabled a)) (suffix tr (k + k0)) := by
        have h1 := always_suffix hallEn k
        rw [suffix_suffix, Nat.add_comm k0 k] at h1
        exact h1
      obtain ⟨j, hj⟩ := h (k + k0) hall
      rw [suffix_suffix, Nat.add_assoc k k0 j, ← suffix_suffix tr k (k0 + j)] at hj
      exact ⟨k0 + j, hj⟩

theorem leadsTo_refl {S : Type} (P : TempPred S) (tr : Trace S) : leadsTo P P tr :=
  fun _ hP => eventually_now hP

theorem leadsTo_of_entails {S : Type} {P Q : TempPred S} {tr : Trace S}
    (h : entails P Q) : leadsTo P Q tr :=
  fun k hP => eventually_now (h (suffix tr k) hP)

theorem leadsTo_weaken {S : Type} {P P' Q Q' : TempPred S} {tr : Trace S}
    (hP : entails P' P) (hQ : entails Q Q') (h : leadsTo P Q tr) :
    leadsTo P' Q' tr :=
  fun k hP' => eventually_mono hQ (h k (hP (suffix tr k) hP'))

theorem leadsTo_suffix {S : Type} {P Q : TempPred S} {tr : Trace S}
    (h : leadsTo P Q tr) (k : Nat) : leadsTo P Q (suffix tr k) :=
  always_suffix h k

theorem leadsTo_trans {S : Type} {P Q R : TempPred S} {tr : Trace S}
    (hPQ : leadsTo P Q tr) (hQR : leadsTo Q R tr) : leadsTo P R tr := by
  intro k hP
  obtain ⟨j, hQ⟩ := hPQ k hP
  rw [suffix_suffix] at hQ
  obtain ⟨m, hR⟩ := hQR (k + j) hQ
  rw [suffix_suffix, Nat.add_assoc k j m, ← suffix_suffix tr k (j + m)] at hR
  exact ⟨j + m, hR⟩

theorem leadsTo_disj {S : Type} {P1 P2 Q : TempPred S} {tr : Trace S}
    (h1 : leadsTo P1 Q tr) (h2 : leadsTo P2 Q tr) :
    leadsTo (fun t => P1 t ∨ P2 t) Q tr := by
  intro k hP
  rcases hP with hP1 | hP2
  · exact h1 k hP1
  · exact h2 k hP2

theorem leadsTo_combine_always {S : Type} {P Q1 Q2 : TempPred S} {tr : Trace S}
    (h1 : leadsTo P (always Q1) tr) (h2 : leadsTo P (always Q2) tr) :
    leadsTo P (always (fun t => Q1 t ∧ Q2 t)) tr :=
  fun k hP => eventually_always_and (h1 k hP) (h2 k hP)

theorem leadsTo_elim_always {S : Type} {I P Q : TempPred S} {tr : Trace S}
    (hI : always I tr) (h : leadsTo (fun t => P t ∧ I t) Q tr) :
    leadsTo P Q tr :=
  fun k hP => h k ⟨hP, hI k⟩

theorem leadsTo_of_eventually_always {S : Type} {P Q : TempPred S} {tr : Trace S}
    (h : eventually (always Q) tr) : leadsTo P (always Q) tr := by
  intro k _
  obtain ⟨i, hi⟩ := h
  have h1 : always Q (suffix tr (k + i)) := by
    have hs := always_suffix hi k
    rw [suffix_suffix, Nat.add_comm i k] at hs
    exact hs
  rw [← suffix_suffix tr k i] at h1
  exact ⟨i, h1⟩

theorem always_of_stable {S : Type} {Next : S → S → Prop} {Q : TempPred S} {tr : Trace S}
    (hNext : always (liftAction Next) tr)
    (hPres : ∀ t, liftAction Next t → Q t → Q (suffix t 1))
    (h0 : Q tr) :
    always Q tr := by
  intro k
  induction k with
  | zero =>
    rw [suffix_zero]
    exact h0
  | succ k ih =>
    have h1 := hPres (suffix tr k) (hNext k) ih
    rw [suffix_suffix] at h1
    exact h1

theorem always_of_stable_state {S : Type} {Next : S → S → Prop} {q : S → Prop} {tr : Trace S}
    (hNext : always (liftAction Next) tr)
    (hPres : ∀ s s', Next s s' → q s → q s')
    (h0 : liftState q tr) :
    always (liftState q) tr :=
  always_of_stable hNext (fun t hstep hq => by
    rw [liftState_suffix]
    exact hPres (t 0) (t 1) hstep hq) h0

theorem stable_leadsTo_always {S : Type} {Next : S → S → Prop} {P Q : TempPred S} {tr : Trace S}
    (hNext : always (liftAction Next) tr)
    (hPres : ∀ t, liftAction Next t → Q t → Q (suffix t 1))
    (hLead : leadsTo P Q tr) :
    leadsTo P (always Q) tr := by
  intro k hP
  obtain ⟨j, hQ⟩ := hLead k hP
  exact ⟨j, always_of_stable (always_suffix (always_suffix hNext k) j) hPres hQ⟩

theorem stable_leadsTo_always_state {S : Type} {Next : S → S → Prop} {P : TempPred S} {q : S → Prop}
    {tr : Trace S}
    (hNext : always (liftAction Next) tr)
    (hPres : ∀ s s', Next s s' → q s → q s')
    (hLead : leadsTo P (liftState q) tr) :
    leadsTo P (always (liftState q)) tr :=
  stable_leadsTo_always hNext (fun t hstep hq => by
    rw [liftState_suffix]
    exact hPres (t 0) (t 1) hstep hq) hLead

theorem leadsTo_nat_rank_pred {S : Type} {P Q : TempPred S} {r : Trace S → Nat} {tr : Trace S}
    (hStep : ∀ n, leadsTo (fun t => P t ∧ r t = n)
      (fun t => Q t ∨ (P t ∧ r t < n)) tr) :
    leadsTo P Q tr := by
  have hBound : ∀ n, leadsTo (fun t => P t ∧ r t ≤ n) Q tr := by
    intro n
    induction n with
    | zero =>
      intro k ⟨hP0, hle0⟩
      have hEq : r (suffix tr k) = 0 := by omega
      obtain ⟨j, hj⟩ := hStep 0 k ⟨hP0, hEq⟩
      rcases hj with hQ | ⟨_, hlt⟩
      · exact ⟨j, hQ⟩
      · omega
    | succ n ih =>
      intro k ⟨hPk, hle⟩
      by_cases hleN : r (suffix tr k) ≤ n
      · exact ih k ⟨hPk, hleN⟩
      · have hEq : r (suffix tr k) = n + 1 := by omega
        obtain ⟨j, hj⟩ := hStep (n + 1) k ⟨hPk, hEq⟩
        rcases hj with hQ | ⟨hP', hlt'⟩
        · exact ⟨j, hQ⟩
        · have hle' : r (suffix (suffix tr k) j) ≤ n := by omega
          rw [suffix_suffix] at hP' hle'
          obtain ⟨m, hQ⟩ := ih (k + j) ⟨hP', hle'⟩
          rw [suffix_suffix, Nat.add_assoc k j m, ← suffix_suffix tr k (j + m)] at hQ
          exact ⟨j + m, hQ⟩
  intro k hP
  exact hBound (r (suffix tr k)) k ⟨hP, Nat.le_refl _⟩

theorem leadsTo_nat_rank {S : Type} {p q : S → Prop} {r : S → Nat} {tr : Trace S}
    (hStep : ∀ n, leadsTo (liftState (fun s => p s ∧ r s = n))
      (liftState (fun s => q s ∨ (p s ∧ r s < n))) tr) :
    leadsTo (liftState p) (liftState q) tr :=
  leadsTo_nat_rank_pred (P := liftState p) (Q := liftState q) (r := fun t => r (t 0)) hStep

/-- Lamport's WF1 rule for single-step progress under weak fairness. -/
theorem wf1_rule {S : Type} {Next a : S → S → Prop} {p q : S → Prop} {tr : Trace S}
    (hSafe : ∀ s s', Next s s' → p s → p s' ∨ q s')
    (hProg : ∀ s s', Next s s' → a s s' → p s → q s')
    (hEnab : ∀ s, p s → enabled a s)
    (hNext : always (liftAction Next) tr)
    (hWF : weakFairness a tr) :
    leadsTo (liftState p) (liftState q) tr := by
  intro k hp
  apply Classical.byContradiction
  intro hNoQ
  let t := suffix tr k
  have hnotq : ∀ j, ¬ q (t j) := fun j hq =>
    hNoQ ⟨j, (liftState_suffix q t j).mpr hq⟩
  have hNextT : always (liftAction Next) t := always_suffix hNext k
  have hstep : ∀ j, Next (t j) (t (j + 1)) := fun j =>
    (liftAction_suffix Next t j).mp (hNextT j)
  have hpAll : ∀ j, p (t j) := by
    intro j
    induction j with
    | zero => exact hp
    | succ j ih =>
      rcases hSafe (t j) (t (j + 1)) (hstep j) ih with hp' | hq'
      · exact hp'
      · exact False.elim (hnotq (j + 1) hq')
  rcases hWF with hDis | hAct
  · obtain ⟨j, hj⟩ := hDis k
    have hj' : ¬ enabled a (t j) :=
      (liftState_suffix (fun s => ¬ enabled a s) t j).mp hj
    exact hj' (hEnab (t j) (hpAll j))
  · obtain ⟨j, hj⟩ := hAct k
    have ha : a (t j) (t (j + 1)) := (liftAction_suffix a t j).mp hj
    exact hnotq (j + 1) (hProg (t j) (t (j + 1)) (hstep j) ha (hpAll j))

theorem wf1 {S : Type} {Next a : S → S → Prop} {p q : S → Prop} {tr : Trace S}
    (hSafe : ∀ s s', Next s s' → p s → p s' ∨ q s')
    (hProg : ∀ s s', Next s s' → a s s' → p s → q s')
    (hEnab : ∀ s, p s → enabled a s)
    (hNext : always (liftAction Next) tr)
    (hWF : weakFairness a tr) :
    leadsTo (liftState p) (liftState q) tr :=
  wf1_rule hSafe hProg hEnab hNext hWF

/-- Step-wise prefix induction discharging mutual safety rely-guarantee without circularity. -/
theorem rely_guarantee_induction {S : Type} {R1 R2 G1 G2 : TempPred S} {tr : Trace S}
    (hStep1 : ∀ k, (∀ j, j < k → R1 (suffix tr j)) → G1 (suffix tr k))
    (hStep2 : ∀ k, (∀ j, j < k → R2 (suffix tr j)) → G2 (suffix tr k))
    (hDis12 : entails G1 R2)
    (hDis21 : entails G2 R1) :
    always G1 tr ∧ always G2 tr := by
  have hBound : ∀ n k, k < n → G1 (suffix tr k) ∧ G2 (suffix tr k) := by
    intro n
    induction n with
    | zero =>
      intro k hk
      omega
    | succ n ih =>
      intro k hk
      have hR1 : ∀ j, j < k → R1 (suffix tr j) := fun j hj =>
        hDis21 (suffix tr j) (ih j (by omega)).2
      have hR2 : ∀ j, j < k → R2 (suffix tr j) := fun j hj =>
        hDis12 (suffix tr j) (ih j (by omega)).1
      exact ⟨hStep1 k hR1, hStep2 k hR2⟩
  exact ⟨fun k => (hBound (k + 1) k (by omega)).1,
         fun k => (hBound (k + 1) k (by omega)).2⟩

/-- Open-specification CORE contract for one controller or controller group. -/
structure CoreSpec (S : Type) where
  spec      : TempPred S
  rely      : TempPred S
  guarantee : TempPred S
  goal      : TempPred S

/-- Compositional CORE meta-theorem: discharges mutual step-wise safety rely-guarantee
by prefix induction and composes both open CORE contracts on the shared trace. -/
theorem core_composition {S : Type} {c1 c2 : CoreSpec S} {tr : Trace S}
    (hSpec1 : always c1.spec tr)
    (hSpec2 : always c2.spec tr)
    (hStepG1 : ∀ k, (∀ j, j < k → c1.rely (suffix tr j)) → c1.guarantee (suffix tr k))
    (hStepG2 : ∀ k, (∀ j, j < k → c2.rely (suffix tr j)) → c2.guarantee (suffix tr k))
    (hDis12 : entails c1.guarantee c2.rely)
    (hDis21 : entails c2.guarantee c1.rely)
    (hCore1 : always (fun t => c1.spec t ∧ c1.rely t) tr → c1.guarantee tr ∧ c1.goal tr)
    (hCore2 : always (fun t => c2.spec t ∧ c2.rely t) tr → c2.guarantee tr ∧ c2.goal tr) :
    always c1.guarantee tr ∧ always c2.guarantee tr ∧ c1.goal tr ∧ c2.goal tr := by
  obtain ⟨hG1, hG2⟩ := rely_guarantee_induction hStepG1 hStepG2 hDis12 hDis21
  have hR1 : always c1.rely tr := always_mono hDis21 hG2
  have hR2 : always c2.rely tr := always_mono hDis12 hG1
  have h1 := hCore1 (always_and.mpr ⟨hSpec1, hR1⟩)
  have h2 := hCore2 (always_and.mpr ⟨hSpec2, hR2⟩)
  exact ⟨hG1, hG2, h1.2, h2.2⟩

/-- Acyclic liveness composition for two layered eventually-stable goals. -/
theorem leadsTo_acyclic_compose {S : Type} {P M1 M2 : TempPred S} {tr : Trace S}
    (h1 : leadsTo P (always M1) tr)
    (h2 : leadsTo (always M1) (always M2) tr) :
    leadsTo P (always (fun t => M1 t ∧ M2 t)) tr :=
  leadsTo_combine_always h1 (leadsTo_trans h1 h2)

/-- Acyclic liveness composition when the downstream layer also relies on an environmental
stability assumption `D2` that holds alongside the upstream assumption `D1`. -/
theorem leadsTo_acyclic_compose_with_env {S : Type} {D1 D2 M1 M2 : TempPred S} {tr : Trace S}
    (h1 : leadsTo (always D1) (always M1) tr)
    (h2 : leadsTo (always (fun t => M1 t ∧ D2 t)) (always M2) tr) :
    leadsTo (always (fun t => D1 t ∧ D2 t)) (always (fun t => M1 t ∧ M2 t)) tr := by
  have hM1 : leadsTo (always (fun t => D1 t ∧ D2 t)) (always M1) tr :=
    leadsTo_weaken (fun _ h => (always_and.mp h).1) (fun _ h => h) h1
  have hD2 : leadsTo (always (fun t => D1 t ∧ D2 t)) (always D2) tr :=
    leadsTo_of_entails (fun _ h => (always_and.mp h).2)
  have hMid : leadsTo (always (fun t => D1 t ∧ D2 t)) (always (fun t => M1 t ∧ D2 t)) tr :=
    leadsTo_combine_always hM1 hD2
  exact leadsTo_combine_always hM1 (leadsTo_trans hMid h2)

end Nayutar.Temporal
