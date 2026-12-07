import Nayutar.Esr
import Nayutar.Store

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr.ProofBase

/-! ### Section 1: General Temporal Theorems and Lexicographic Rank -/

theorem temporal_wf1_proof {S : Type} {NextAct act : S → S → Prop} {p q : S → Prop} {tr : Trace S}
    (hSafe : ∀ s s', NextAct s s' → p s → p s' ∨ q s')
    (hProg : ∀ s s', NextAct s s' → act s s' → p s → q s')
    (hEnab : ∀ s, p s → enabled act s)
    (hNext : always (liftAction NextAct) tr)
    (hWF : weakFairness act tr) :
    leadsTo (liftState p) (liftState q) tr :=
  wf1_rule hSafe hProg hEnab hNext hWF

theorem temporal_leadsTo_nat_rank_proof {S : Type} {p q : S → Prop} {r : S → Nat} {tr : Trace S}
    (hStep : ∀ n, leadsTo (liftState (fun s => p s ∧ r s = n))
      (liftState (fun s => q s ∨ (p s ∧ r s < n))) tr) :
    leadsTo (liftState p) (liftState q) tr :=
  leadsTo_nat_rank hStep

theorem temporal_core_composition_proof {S : Type} {c1 c2 : CoreSpec S} {tr : Trace S}
    (hSpec1 : always c1.spec tr)
    (hSpec2 : always c2.spec tr)
    (hStepG1 : ∀ k, (∀ j, j < k → c1.rely (suffix tr j)) → c1.guarantee (suffix tr k))
    (hStepG2 : ∀ k, (∀ j, j < k → c2.rely (suffix tr j)) → c2.guarantee (suffix tr k))
    (hDis12 : entails c1.guarantee c2.rely)
    (hDis21 : entails c2.guarantee c1.rely)
    (hCore1 : always (fun t => c1.spec t ∧ c1.rely t) tr → c1.guarantee tr ∧ c1.goal tr)
    (hCore2 : always (fun t => c2.spec t ∧ c2.rely t) tr → c2.guarantee tr ∧ c2.goal tr) :
    always c1.guarantee tr ∧ always c2.guarantee tr ∧ c1.goal tr ∧ c2.goal tr :=
  core_composition hSpec1 hSpec2 hStepG1 hStepG2 hDis12 hDis21 hCore1 hCore2

theorem weakFairness_suffix {S : Type} {a : S → S → Prop} {tr : Trace S}
    (h : weakFairness a tr) (k : Nat) : weakFairness a (suffix tr k) := by
  rcases h with h1 | h2
  · exact Or.inl (always_suffix h1 k)
  · exact Or.inr (always_suffix h2 k)

def lex3Lt (a1 a2 a3 b1 b2 b3 : Nat) : Prop :=
  a1 < b1 ∨ (a1 = b1 ∧ a2 < b2) ∨ (a1 = b1 ∧ a2 = b2 ∧ a3 < b3)

theorem leadsTo_lex3_rank {S : Type} {p q : S → Prop} {r1 r2 r3 : S → Nat} {tr : Trace S}
    (hStep : ∀ n1 n2 n3,
      leadsTo (liftState (fun s => p s ∧ r1 s = n1 ∧ r2 s = n2 ∧ r3 s = n3))
        (liftState (fun s => q s ∨ (p s ∧ lex3Lt (r1 s) (r2 s) (r3 s) n1 n2 n3))) tr) :
    leadsTo (liftState p) (liftState q) tr := by
  apply leadsTo_nat_rank (r := r1)
  intro n1
  apply leadsTo_nat_rank (p := fun s => p s ∧ r1 s = n1)
    (q := fun s => q s ∨ (p s ∧ r1 s < n1)) (r := r2)
  intro n2
  apply leadsTo_nat_rank (p := fun s => (p s ∧ r1 s = n1) ∧ r2 s = n2)
    (q := fun s => (q s ∨ (p s ∧ r1 s < n1)) ∨ ((p s ∧ r1 s = n1) ∧ r2 s < n2)) (r := r3)
  intro n3
  refine leadsTo_weaken ?_ ?_ (hStep n1 n2 n3)
  · intro _ h
    exact ⟨h.1.1.1, h.1.1.2, h.1.2, h.2⟩
  · intro _ h
    rcases h with hq | ⟨hp, h1 | ⟨he1, h2⟩ | ⟨he1, he2, h3⟩⟩
    · exact Or.inl (Or.inl (Or.inl hq))
    · exact Or.inl (Or.inl (Or.inr ⟨hp, h1⟩))
    · exact Or.inl (Or.inr ⟨⟨hp, he1⟩, h2⟩)
    · exact Or.inr ⟨⟨⟨hp, he1⟩, he2⟩, h3⟩

theorem eventually_const_of_noninc {S : Type} {f : S → Nat} {tr : Trace S}
    (hNonInc : ∀ k, f (tr (k + 1)) ≤ f (tr k)) :
    ∃ k0, ∀ j, f (tr (k0 + j)) = f (tr k0) := by
  have hLe : ∀ (t : Trace S), (∀ k, f (t (k + 1)) ≤ f (t k)) → ∀ j, f (t j) ≤ f (t 0) := by
    intro t hN j
    induction j with
    | zero => exact Nat.le_refl _
    | succ j ih => exact Nat.le_trans (hN j) ih
  have hAux : ∀ (n : Nat) (t : Trace S),
      f (t 0) ≤ n → (∀ k, f (t (k + 1)) ≤ f (t k)) → ∃ k0, ∀ j, f (t (k0 + j)) = f (t k0) := by
    intro n
    induction n with
    | zero =>
      intro t h0 hN
      refine ⟨0, fun j => ?_⟩
      have hj := hLe t hN j
      rw [Nat.zero_add]
      omega
    | succ n ih =>
      intro t h0 hN
      by_cases hConst : ∀ j, f (t j) = f (t 0)
      · exact ⟨0, fun j => by rw [Nat.zero_add]; exact hConst j⟩
      · have hEx : ∃ m, f (t m) ≠ f (t 0) :=
          Classical.byContradiction fun hne =>
            hConst fun m => Classical.byContradiction fun hneq => hne ⟨m, hneq⟩
        obtain ⟨m, hm⟩ := hEx
        have hDrop : f (suffix t m 0) ≤ n := by
          have hleM := hLe t hN m
          dsimp only [suffix]
          rw [Nat.zero_add]
          omega
        have hNsuf : ∀ k, f (suffix t m (k + 1)) ≤ f (suffix t m k) := fun k => by
          dsimp only [suffix]
          have hEq : k + 1 + m = (k + m) + 1 := by omega
          rw [hEq]
          exact hN (k + m)
        obtain ⟨k1, hk1⟩ := ih (suffix t m) hDrop hNsuf
        refine ⟨m + k1, fun j => ?_⟩
        have h1 := hk1 j
        dsimp only [suffix] at h1
        have heq1 : k1 + j + m = m + k1 + j := by omega
        have heq2 : k1 + m = m + k1 := by omega
        rw [heq1, heq2] at h1
        exact h1
  exact hAux (f (tr 0)) tr (Nat.le_refl _) hNonInc

/-! ### Section 2: Elementary List, Option, Map, and Unit Helpers -/

theorem filter_length_le_of_imp {α : Type} (l : List α) (p q : α → Bool)
    (himp : ∀ x, q x = true → p x = true) :
    (l.filter q).length ≤ (l.filter p).length := by
  induction l with
  | nil => exact Nat.le_refl 0
  | cons x xs ih =>
    cases hq : q x
    · cases hp : p x
      · simp only [List.filter, hq, hp]; exact ih
      · simp only [List.filter, hq, hp, List.length_cons]; omega
    · have hp : p x = true := himp x hq
      simp only [List.filter, hq, hp, List.length_cons]
      omega

theorem filter_length_lt_of_imp {α : Type} (l : List α) (p q : α → Bool)
    (himp : ∀ x, q x = true → p x = true)
    (x0 : α) (hmem : x0 ∈ l) (hp0 : p x0 = true) (hq0 : q x0 = false) :
    (l.filter q).length < (l.filter p).length := by
  induction l with
  | nil => cases hmem
  | cons x xs ih =>
    rcases List.mem_cons.mp hmem with rfl | hmem'
    · simp only [List.filter, hp0, hq0, List.length_cons]
      have hle := filter_length_le_of_imp xs p q himp
      omega
    · have hlt := ih hmem'
      cases hq : q x
      · cases hp : p x
        · simp only [List.filter, hq, hp]; exact hlt
        · simp only [List.filter, hq, hp, List.length_cons]; omega
      · have hp : p x = true := himp x hq
        simp only [List.filter, hq, hp, List.length_cons]
        omega

theorem filter_length_eq_of_eq {α : Type} (l : List α) (p q : α → Bool)
    (heq : ∀ x, x ∈ l → p x = q x) :
    (l.filter p).length = (l.filter q).length := by
  induction l with
  | nil => rfl
  | cons x xs ih =>
    have hx := heq x List.mem_cons_self
    have hxs := ih (fun y hy => heq y (List.mem_cons_of_mem x hy))
    cases hq : q x
    · simp only [List.filter, hx, hq, hxs]
    · simp only [List.filter, hx, hq, List.length_cons, hxs]

theorem filter_length_zero_iff {α : Type} (l : List α) (p : α → Bool) :
    (l.filter p).length = 0 ↔ ∀ x, x ∈ l → p x = false := by
  induction l with
  | nil =>
    constructor
    · intro _ x hx; cases hx
    · intro _; rfl
  | cons x xs ih =>
    cases hp : p x
    · simp only [List.filter, hp]
      constructor
      · intro h y hy
        rcases List.mem_cons.mp hy with rfl | hy'
        · exact hp
        · exact (ih.mp h) y hy'
      · intro h
        exact ih.mpr (fun y hy => h y (List.mem_cons_of_mem x hy))
    · simp only [List.filter, hp, List.length_cons]
      constructor
      · intro h; omega
      · intro h
        have hx := h x List.mem_cons_self
        rw [hp] at hx
        cases hx

theorem exists_of_filter_length_pos {α : Type} (l : List α) (p : α → Bool)
    (h : 0 < (l.filter p).length) : ∃ x, x ∈ l ∧ p x = true := by
  induction l with
  | nil => simp only [List.filter, List.length_nil] at h; omega
  | cons x xs ih =>
    cases hp : p x
    · simp only [List.filter, hp] at h
      obtain ⟨y, hy, hpy⟩ := ih h
      exact ⟨y, List.mem_cons_of_mem x hy, hpy⟩
    · exact ⟨x, List.mem_cons_self, hp⟩

theorem filterMap_nil_iff {α β : Type} (f : α → Option β) (l : List α) :
    l.filterMap f = [] ↔ ∀ x, x ∈ l → f x = none := by
  induction l with
  | nil =>
    constructor
    · intro _ x hx; cases hx
    · intro _; rfl
  | cons x xs ih =>
    simp only [List.filterMap]
    cases hf : f x
    · constructor
      · intro h y hy
        rcases List.mem_cons.mp hy with rfl | hy'
        · exact hf
        · exact (ih.mp h) y hy'
      · intro h
        exact ih.mpr (fun y hy => h y (List.mem_cons_of_mem x hy))
    · constructor
      · intro h; cases h
      · intro h
        have hx := h x List.mem_cons_self
        rw [hf] at hx
        cases hx

theorem filterMap_cons_head {α β : Type} (f : α → Option β) (l : List α)
    (y : β) (rest : List β) (h : l.filterMap f = y :: rest) :
    ∃ x, x ∈ l ∧ f x = some y := by
  induction l with
  | nil => simp only [List.filterMap] at h; cases h
  | cons x xs ih =>
    simp only [List.filterMap] at h
    cases hf : f x with
    | none =>
      rw [hf] at h
      obtain ⟨x', hx', hfx'⟩ := ih h
      exact ⟨x', List.mem_cons_of_mem x hx', hfx'⟩
    | some v =>
      rw [hf] at h
      cases h
      exact ⟨x, List.mem_cons_self, hf⟩

theorem mem_filterMap_iff {α β : Type} (f : α → Option β) (l : List α) (y : β) :
    y ∈ l.filterMap f ↔ ∃ x, x ∈ l ∧ f x = some y := by
  induction l with
  | nil =>
    constructor
    · intro h; cases h
    · intro ⟨_, hx, _⟩; cases hx
  | cons x xs ih =>
    simp only [List.filterMap]
    cases hf : f x with
    | none =>
      constructor
      · intro h
        obtain ⟨x', hx', hfx'⟩ := ih.mp h
        exact ⟨x', List.mem_cons_of_mem x hx', hfx'⟩
      · intro ⟨x', hx', hfx'⟩
        rcases List.mem_cons.mp hx' with rfl | hx''
        · rw [hf] at hfx'; cases hfx'
        · exact ih.mpr ⟨x', hx'', hfx'⟩
    | some v =>
      constructor
      · intro h
        rcases List.mem_cons.mp h with rfl | h'
        · exact ⟨x, List.mem_cons_self, hf⟩
        · obtain ⟨x', hx', hfx'⟩ := ih.mp h'
          exact ⟨x', List.mem_cons_of_mem x hx', hfx'⟩
      · intro ⟨x', hx', hfx'⟩
        rcases List.mem_cons.mp hx' with rfl | hx''
        · rw [hf] at hfx'; cases hfx'; exact List.mem_cons_self
        · exact List.mem_cons_of_mem v (ih.mpr ⟨x', hx'', hfx'⟩)

theorem assocLast_append_same {α : Type} (l : List (String × α)) (k : String) (v : α) :
    assocLast k (l ++ [(k, v)]) = some v := by
  induction l with
  | nil => simp only [List.nil_append, assocLast, beq_self_eq_true, ite_true]
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [List.cons_append, assocLast, ih]

theorem assocLast_append_ne {α : Type} (l : List (String × α)) (k k' : String) (v : α)
    (hne : k' ≠ k) :
    assocLast k (l ++ [(k', v)]) = assocLast k l := by
  induction l with
  | nil =>
    have hbeq : (k' == k) = false := by
      cases h : (k' == k)
      · rfl
      · exact False.elim (hne (beq_iff_eq.mp h))
    simp only [List.nil_append, assocLast, hbeq, Bool.false_eq_true, ite_false]
  | cons p rest ih =>
    cases p with
    | mk k'' v'' =>
      simp only [List.cons_append, assocLast, ih]

theorem mountEquiv_refl (m : Mount) : mountEquiv m m = true := by
  simp only [mountEquiv, beq_self_eq_true, Bool.and_self]

theorem stringMapEqual_refl (a : List (String × String)) : stringMapEqual a a = true := by
  simp only [stringMapEqual, Bool.and_eq_true, List.all_eq_true]
  exact ⟨fun _ _ => beq_self_eq_true _, fun _ _ => beq_self_eq_true _⟩

theorem refMapEqual_refl (a : List (String × (String × String))) : refMapEqual a a = true := by
  simp only [refMapEqual, Bool.and_eq_true, List.all_eq_true]
  exact ⟨fun _ _ => beq_self_eq_true _, fun _ _ => beq_self_eq_true _⟩

theorem mountMapEqual_refl (a : List (String × Mount)) : mountMapEqual a a = true := by
  simp only [mountMapEqual, Bool.and_eq_true, List.all_eq_true]
  have h : ∀ p : String × Mount, p ∈ a →
      (match assocLast p.1 a, assocLast p.1 a with
       | some am, some bm => mountEquiv am bm
       | none, none => true
       | _, _ => false) = true := by
    intro ⟨k, _⟩ _
    cases assocLast k a with
    | none => rfl
    | some m => exact mountEquiv_refl m
  exact ⟨h, h⟩

theorem containerSpecEquivalent_refl (c : ContainerSpec) : containerSpecEquivalent c c = true := by
  simp only [containerSpecEquivalent, beq_self_eq_true, stringMapEqual_refl, mountMapEqual_refl, Bool.and_self]

theorem containerMapEquivalent_refl (a : List (String × ContainerSpec)) :
    containerMapEquivalent a a = true := by
  simp only [containerMapEquivalent, Bool.and_eq_true, List.all_eq_true]
  have h : ∀ p : String × ContainerSpec, p ∈ a →
      (match assocLast p.1 a, assocLast p.1 a with
       | some ac, some bc => containerSpecEquivalent ac bc
       | none, none => true
       | _, _ => false) = true := by
    intro ⟨k, _⟩ _
    cases assocLast k a with
    | none => rfl
    | some c => exact containerSpecEquivalent_refl c
  exact ⟨h, h⟩

theorem opaqueLeafMapEqual_refl (a : List (List String × String)) :
    opaqueLeafMapEqual a a = true := by
  simp only [opaqueLeafMapEqual, Bool.and_eq_true, List.all_eq_true, beq_self_eq_true,
    implies_true, and_self]

theorem templateEquivalent_refl (t : UnitTemplate) : templateEquivalent t t = true := by
  simp only [templateEquivalent, containerMapEquivalent_refl, opaqueLeafMapEqual_refl,
    beq_self_eq_true, Bool.and_self]

theorem unitOwnedSpecMatches_refl (us : UnitSpec) : unitOwnedSpecMatches us us = true := by
  simp only [unitOwnedSpecMatches, beq_self_eq_true, refMapEqual_refl, templateEquivalent_refl, Bool.and_self]

theorem workloadStatusMatches_desired (wl : WorkloadItem) (owned : List UnitItem) (sc : Bool) :
    workloadStatusMatches (wlDesiredStatus wl owned sc) (wlDesiredStatus wl owned sc) = true := by
  simp only [workloadStatusMatches, wlDesiredStatus, beq_self_eq_true, Bool.true_and,
    Bool.and_eq_true, List.all_eq_true]
  constructor
  · intro ⟨k, dc⟩ hmem
    rcases List.mem_cons.mp hmem with h1 | h2
    · cases h1
      have hpr : ("Progressing" == "Ready") = false := rfl
      simp only [assocLast, hpr, beq_self_eq_true, Bool.false_eq_true, ite_false, ite_true, Bool.and_self]
    · rcases List.mem_cons.mp h2 with h3 | h4
      · cases h3
        simp only [assocLast, beq_self_eq_true, ite_true, Bool.and_self]
      · cases h4
  · intro ⟨k, dc⟩ hmem
    rcases List.mem_cons.mp hmem with h1 | h2
    · cases h1
      have hpr : ("Progressing" == "Ready") = false := rfl
      simp only [assocLast, hpr, beq_self_eq_true, Bool.false_eq_true, ite_false, ite_true, Option.isSome]
    · rcases List.mem_cons.mp h2 with h3 | h4
      · cases h3
        simp only [assocLast, beq_self_eq_true, ite_true, Option.isSome]
      · cases h4

theorem findUnit_mem {us : List UnitItem} {name : String} {u : UnitItem}
    (h : findUnit us name = some u) : u ∈ us ∧ u.name = name := by
  induction us with
  | nil => simp only [findUnit] at h; cases h
  | cons x xs ih =>
    simp only [findUnit] at h
    cases heq : (x.name == name)
    · simp only [heq, Bool.false_eq_true, ite_false] at h
      obtain ⟨hmem, hnm⟩ := ih h
      exact ⟨List.mem_cons_of_mem x hmem, hnm⟩
    · simp only [heq, ite_true] at h
      cases h
      exact ⟨List.mem_cons_self, beq_iff_eq.mp heq⟩

theorem not_mem_of_findUnit_none {us : List UnitItem} {name : String}
    (h : findUnit us name = none) : ∀ u, u ∈ us → u.name ≠ name := by
  induction us with
  | nil => intro _ hu; cases hu
  | cons x xs ih =>
    simp only [findUnit] at h
    cases heq : (x.name == name)
    · simp only [heq, Bool.false_eq_true, ite_false] at h
      intro u hu
      rcases List.mem_cons.mp hu with rfl | hu'
      · intro hnm
        have : (u.name == name) = true := beq_iff_eq.mpr hnm
        rw [this] at heq; cases heq
      · exact ih h u hu'
    · simp only [heq, ite_true] at h; cases h

theorem findUnit_none_of_forall_ne {us : List UnitItem} {name : String}
    (h : ∀ u, u ∈ us → u.name ≠ name) : findUnit us name = none := by
  induction us with
  | nil => rfl
  | cons x xs ih =>
    simp only [findUnit]
    have hx : (x.name == name) = false := by
      cases heq : (x.name == name)
      · rfl
      · exact False.elim (h x List.mem_cons_self (beq_iff_eq.mp heq))
    simp only [hx, Bool.false_eq_true, ite_false]
    exact ih (fun u hu => h u (List.mem_cons_of_mem x hu))

theorem findUnit_of_mem_nodup {us : List UnitItem} {u : UnitItem}
    (hnd : unitsNoDup us) (hmem : u ∈ us) : findUnit us u.name = some u := by
  induction us with
  | nil => cases hmem
  | cons x xs ih =>
    obtain ⟨hxNone, hndXs⟩ := hnd
    simp only [findUnit]
    rcases List.mem_cons.mp hmem with rfl | hmem'
    · simp only [beq_self_eq_true, ite_true]
    · have hne : x.name ≠ u.name := fun heq => not_mem_of_findUnit_none hxNone u hmem' heq.symm
      have hbeq : (x.name == u.name) = false := by
        cases h : (x.name == u.name)
        · rfl
        · exact False.elim (hne (beq_iff_eq.mp h))
      simp only [hbeq, Bool.false_eq_true, ite_false]
      exact ih hndXs hmem'

theorem findUnit_append_none {us : List UnitItem} {uNew : UnitItem} (name : String)
    (hNone : findUnit us uNew.name = none) :
    findUnit (us ++ [uNew]) name = if uNew.name == name then some uNew else findUnit us name := by
  induction us with
  | nil =>
    simp only [List.nil_append, findUnit]
  | cons x xs ih =>
    simp only [findUnit] at hNone
    cases hx : (x.name == uNew.name)
    · simp only [hx, Bool.false_eq_true, ite_false] at hNone
      simp only [List.cons_append, findUnit]
      cases hxn : (x.name == name)
      · simp only [Bool.false_eq_true, ite_false]
        exact ih hNone
      · have hne : (uNew.name == name) = false := by
          cases hu : (uNew.name == name)
          · rfl
          · have h1 := beq_iff_eq.mp hxn
            have h2 := beq_iff_eq.mp hu
            have : (x.name == uNew.name) = true := beq_iff_eq.mpr (h1.trans h2.symm)
            rw [this] at hx; cases hx
        simp only [hne, Bool.false_eq_true, ite_false, ite_true]
    · simp only [hx, ite_true] at hNone; cases hNone

theorem findUnit_updateUnitByName {us : List UnitItem} (target : String)
    (f : UnitItem → UnitItem) (hKeep : ∀ u, (f u).name = u.name) (name : String) :
    findUnit (updateUnitByName target f us) name =
      if target == name then (findUnit us name).map f else findUnit us name := by
  induction us with
  | nil =>
    simp only [updateUnitByName, findUnit, Option.map]
    cases (target == name) <;> rfl
  | cons x xs ih =>
    simp only [updateUnitByName]
    cases hxt : (x.name == target)
    · simp only [Bool.false_eq_true, ite_false, findUnit]
      cases hxn : (x.name == name)
      · simp only [Bool.false_eq_true, ite_false]
        exact ih
      · have htn : (target == name) = false := by
          cases ht : (target == name)
          · rfl
          · have h1 := beq_iff_eq.mp hxn
            have h2 := beq_iff_eq.mp ht
            have : (x.name == target) = true := beq_iff_eq.mpr (h1.trans h2.symm)
            rw [this] at hxt; cases hxt
        simp only [htn, Bool.false_eq_true, ite_false, ite_true]
    · have hxeq : x.name = target := beq_iff_eq.mp hxt
      simp only [ite_true, findUnit, hKeep x, hxeq]
      cases htn : (target == name)
      · simp only [Bool.false_eq_true, ite_false]
      · simp only [ite_true, Option.map]

theorem findUnit_removeUnitByName {us : List UnitItem} (target name : String) :
    findUnit (removeUnitByName target us) name = if target == name then none else findUnit us name := by
  induction us with
  | nil =>
    simp only [removeUnitByName, findUnit]
    cases (target == name) <;> rfl
  | cons x xs ih =>
    simp only [removeUnitByName]
    cases hxt : (x.name == target)
    · simp only [Bool.false_eq_true, ite_false, findUnit]
      cases hxn : (x.name == name)
      · simp only [Bool.false_eq_true, ite_false]
        exact ih
      · have htn : (target == name) = false := by
          cases ht : (target == name)
          · rfl
          · have h1 := beq_iff_eq.mp hxn
            have h2 := beq_iff_eq.mp ht
            have : (x.name == target) = true := beq_iff_eq.mpr (h1.trans h2.symm)
            rw [this] at hxt; cases hxt
        simp only [htn, Bool.false_eq_true, ite_false, ite_true]
    · have hxeq : x.name = target := beq_iff_eq.mp hxt
      simp only [ite_true, ih]
      cases htn : (target == name)
      · simp only [findUnit, hxeq, htn, Bool.false_eq_true, ite_false]
      · simp only [ite_true]

theorem mem_updateUnitByName {us : List UnitItem} {target : String} {f : UnitItem → UnitItem}
    {u' : UnitItem} (hMem : u' ∈ updateUnitByName target f us) :
    u' ∈ us ∨ ∃ u, u ∈ us ∧ u.name = target ∧ u' = f u := by
  induction us with
  | nil => simp only [updateUnitByName] at hMem; cases hMem
  | cons x xs ih =>
    simp only [updateUnitByName] at hMem
    cases hxt : (x.name == target)
    · simp only [hxt, Bool.false_eq_true, ite_false, List.mem_cons] at hMem
      rcases hMem with rfl | hrest
      · exact Or.inl List.mem_cons_self
      · rcases ih hrest with hIn | ⟨u, hu, hnm, heq⟩
        · exact Or.inl (List.mem_cons_of_mem x hIn)
        · exact Or.inr ⟨u, List.mem_cons_of_mem x hu, hnm, heq⟩
    · simp only [hxt, ite_true, List.mem_cons] at hMem
      rcases hMem with rfl | hrest
      · exact Or.inr ⟨x, List.mem_cons_self, beq_iff_eq.mp hxt, rfl⟩
      · exact Or.inl (List.mem_cons_of_mem x hrest)

theorem mem_removeUnitByName {us : List UnitItem} {target : String} {u' : UnitItem}
    (hMem : u' ∈ removeUnitByName target us) : u' ∈ us ∧ u'.name ≠ target := by
  induction us with
  | nil => simp only [removeUnitByName] at hMem; cases hMem
  | cons x xs ih =>
    simp only [removeUnitByName] at hMem
    cases hxt : (x.name == target)
    · simp only [hxt, Bool.false_eq_true, ite_false, List.mem_cons] at hMem
      rcases hMem with rfl | hrest
      · refine ⟨List.mem_cons_self, fun heq => ?_⟩
        have : (u'.name == target) = true := beq_iff_eq.mpr heq
        rw [this] at hxt; cases hxt
      · obtain ⟨hu, hne⟩ := ih hrest
        exact ⟨List.mem_cons_of_mem x hu, hne⟩
    · simp only [hxt, ite_true] at hMem
      obtain ⟨hu, hne⟩ := ih hMem
      exact ⟨List.mem_cons_of_mem x hu, hne⟩

theorem unitsNoDup_append_singleton {us : List UnitItem} {uNew : UnitItem}
    (hnd : unitsNoDup us) (hNone : findUnit us uNew.name = none) :
    unitsNoDup (us ++ [uNew]) := by
  induction us with
  | nil => exact ⟨rfl, trivial⟩
  | cons x xs ih =>
    obtain ⟨hxNone, hndXs⟩ := hnd
    simp only [findUnit] at hNone
    cases hx : (x.name == uNew.name)
    · simp only [hx, Bool.false_eq_true, ite_false] at hNone
      simp only [List.cons_append]
      refine ⟨?_, ih hndXs hNone⟩
      rw [findUnit_append_none x.name hNone]
      have hux : (uNew.name == x.name) = false := by
        cases h : (uNew.name == x.name)
        · rfl
        · have : (x.name == uNew.name) = true := beq_iff_eq.mpr (beq_iff_eq.mp h).symm
          rw [this] at hx; cases hx
      simp only [hux, Bool.false_eq_true, ite_false, hxNone]
    · simp only [hx, ite_true] at hNone; cases hNone

theorem unitsNoDup_updateUnitByName {us : List UnitItem} (target : String)
    (f : UnitItem → UnitItem) (hKeep : ∀ u, (f u).name = u.name)
    (hnd : unitsNoDup us) : unitsNoDup (updateUnitByName target f us) := by
  induction us with
  | nil => trivial
  | cons x xs ih =>
    obtain ⟨hxNone, hndXs⟩ := hnd
    simp only [updateUnitByName]
    cases hxt : (x.name == target)
    · simp only [Bool.false_eq_true, ite_false]
      refine ⟨?_, ih hndXs⟩
      rw [findUnit_updateUnitByName target f hKeep x.name]
      have htx : (target == x.name) = false := by
        cases h : (target == x.name)
        · rfl
        · have : (x.name == target) = true := beq_iff_eq.mpr (beq_iff_eq.mp h).symm
          rw [this] at hxt; cases hxt
      simp only [htx, Bool.false_eq_true, ite_false, hxNone]
    · simp only [ite_true]
      exact ⟨by rw [hKeep x]; exact hxNone, hndXs⟩

theorem unitsNoDup_removeUnitByName {us : List UnitItem} (target : String)
    (hnd : unitsNoDup us) : unitsNoDup (removeUnitByName target us) := by
  induction us with
  | nil => trivial
  | cons x xs ih =>
    obtain ⟨hxNone, hndXs⟩ := hnd
    simp only [removeUnitByName]
    cases hxt : (x.name == target)
    · simp only [Bool.false_eq_true, ite_false]
      refine ⟨?_, ih hndXs⟩
      rw [findUnit_removeUnitByName target x.name]
      cases (target == x.name)
      · exact hxNone
      · rfl
    · simp only [ite_true]
      exact ih hndXs

theorem mem_insertUnitSorted {u x : UnitItem} {us : List UnitItem} :
    x ∈ insertUnitSorted u us ↔ x = u ∨ x ∈ us := by
  induction us with
  | nil => simp only [insertUnitSorted, List.mem_singleton, List.not_mem_nil, or_false]
  | cons y ys ih =>
    simp only [insertUnitSorted]
    cases strLt u.name y.name
    · simp only [Bool.false_eq_true, ite_false, List.mem_cons, ih]
      constructor
      · intro h
        rcases h with rfl | h1 | h2
        · exact Or.inr (Or.inl rfl)
        · exact Or.inl h1
        · exact Or.inr (Or.inr h2)
      · intro h
        rcases h with h1 | h2 | h3
        · exact Or.inr (Or.inl h1)
        · exact Or.inl h2
        · exact Or.inr (Or.inr h3)
    · simp only [ite_true, List.mem_cons]

theorem findUnit_insertUnitSorted {us : List UnitItem} {u : UnitItem} (name : String)
    (hNone : findUnit us u.name = none) :
    findUnit (insertUnitSorted u us) name = if u.name == name then some u else findUnit us name := by
  induction us with
  | nil =>
    simp only [insertUnitSorted, findUnit]
  | cons y ys ih =>
    simp only [findUnit] at hNone
    cases hyu : (y.name == u.name)
    · simp only [hyu, Bool.false_eq_true, ite_false] at hNone
      simp only [insertUnitSorted]
      cases strLt u.name y.name
      · simp only [Bool.false_eq_true, ite_false, findUnit]
        cases hyn : (y.name == name)
        · simp only [Bool.false_eq_true, ite_false]
          exact ih hNone
        · have hun : (u.name == name) = false := by
            cases hu : (u.name == name)
            · rfl
            · have h1 := beq_iff_eq.mp hyn
              have h2 := beq_iff_eq.mp hu
              have : (y.name == u.name) = true := beq_iff_eq.mpr (h1.trans h2.symm)
              rw [this] at hyu; cases hyu
          simp only [hun, Bool.false_eq_true, ite_false, ite_true]
      · simp only [ite_true, findUnit]
    · simp only [hyu, ite_true] at hNone; cases hNone

theorem unitsNoDup_insertUnitSorted {us : List UnitItem} {u : UnitItem}
    (hnd : unitsNoDup us) (hNone : findUnit us u.name = none) :
    unitsNoDup (insertUnitSorted u us) := by
  induction us with
  | nil => exact ⟨rfl, trivial⟩
  | cons y ys ih =>
    obtain ⟨hyNone, hndYs⟩ := hnd
    simp only [findUnit] at hNone
    cases hyu : (y.name == u.name)
    · simp only [hyu, Bool.false_eq_true, ite_false] at hNone
      simp only [insertUnitSorted]
      cases strLt u.name y.name
      · simp only [Bool.false_eq_true, ite_false]
        refine ⟨?_, ih hndYs hNone⟩
        rw [findUnit_insertUnitSorted y.name hNone]
        have huy : (u.name == y.name) = false := by
          cases h : (u.name == y.name)
          · rfl
          · have : (y.name == u.name) = true := beq_iff_eq.mpr (beq_iff_eq.mp h).symm
            rw [this] at hyu; cases hyu
        simp only [huy, Bool.false_eq_true, ite_false, hyNone]
      · simp only [ite_true]
        refine ⟨?_, hyNone, hndYs⟩
        simp only [findUnit, hyu, Bool.false_eq_true, ite_false, hNone]
    · simp only [hyu, ite_true] at hNone; cases hNone

theorem mem_sortUnitsByName {x : UnitItem} {us : List UnitItem} :
    x ∈ sortUnitsByName us ↔ x ∈ us := by
  induction us with
  | nil => rfl
  | cons y ys ih =>
    simp only [sortUnitsByName, mem_insertUnitSorted, List.mem_cons, ih]

theorem findUnit_sortUnitsByName {us : List UnitItem} (hnd : unitsNoDup us) (name : String) :
    findUnit (sortUnitsByName us) name = findUnit us name := by
  induction us generalizing name with
  | nil => rfl
  | cons y ys ih =>
    obtain ⟨hyNone, hndYs⟩ := hnd
    have hyNoneSort : findUnit (sortUnitsByName ys) y.name = none := by
      rw [ih hndYs y.name]
      exact hyNone
    simp only [sortUnitsByName, findUnit_insertUnitSorted name hyNoneSort, ih hndYs name, findUnit]

theorem length_insertUnitSorted (u : UnitItem) (us : List UnitItem) :
    (insertUnitSorted u us).length = us.length + 1 := by
  induction us with
  | nil => rfl
  | cons y ys ih =>
    simp only [insertUnitSorted]
    cases strLt u.name y.name <;>
      simp only [Bool.false_eq_true, ite_false, ite_true, List.length_cons, ih]

theorem length_sortUnitsByName (us : List UnitItem) :
    (sortUnitsByName us).length = us.length := by
  induction us with
  | nil => rfl
  | cons y ys ih =>
    simp only [sortUnitsByName, length_insertUnitSorted, List.length_cons, ih]

theorem findUnit_putUnitByName_none {us : List UnitItem} {u : UnitItem}
    (hNone : findUnit us u.name = none) (name : String) :
    findUnit (putUnitByName u us) name = if u.name == name then some u else findUnit us name := by
  induction us with
  | nil => simp only [putUnitByName, findUnit]
  | cons x xs ih =>
    simp only [findUnit] at hNone
    cases hxu : (x.name == u.name)
    · simp only [hxu, Bool.false_eq_true, ite_false] at hNone
      simp only [putUnitByName, hxu, Bool.false_eq_true, ite_false, findUnit]
      cases hxn : (x.name == name)
      · simp only [Bool.false_eq_true, ite_false]
        exact ih hNone
      · have hun : (u.name == name) = false := by
          cases hu : (u.name == name)
          · rfl
          · have h1 := beq_iff_eq.mp hxn
            have h2 := beq_iff_eq.mp hu
            have : (x.name == u.name) = true := beq_iff_eq.mpr (h1.trans h2.symm)
            rw [this] at hxu; cases hxu
        simp only [hun, Bool.false_eq_true, ite_false, ite_true]
    · simp only [hxu, ite_true] at hNone; cases hNone

theorem unitsNoDup_putUnitByName_none {us : List UnitItem} {u : UnitItem}
    (hnd : unitsNoDup us) (hNone : findUnit us u.name = none) :
    unitsNoDup (putUnitByName u us) := by
  induction us with
  | nil => exact ⟨rfl, trivial⟩
  | cons x xs ih =>
    obtain ⟨hxNone, hndXs⟩ := hnd
    simp only [findUnit] at hNone
    cases hxu : (x.name == u.name)
    · simp only [hxu, Bool.false_eq_true, ite_false] at hNone
      simp only [putUnitByName, hxu, Bool.false_eq_true, ite_false]
      refine ⟨?_, ih hndXs hNone⟩
      rw [findUnit_putUnitByName_none hNone x.name]
      have hux : (u.name == x.name) = false := by
        cases h : (u.name == x.name)
        · rfl
        · have : (x.name == u.name) = true := beq_iff_eq.mpr (beq_iff_eq.mp h).symm
          rw [this] at hxu; cases hxu
      simp only [hux, Bool.false_eq_true, ite_false, hxNone]
    · simp only [hxu, ite_true] at hNone; cases hNone

theorem length_putUnitByName_none {us : List UnitItem} {u : UnitItem}
    (hNone : findUnit us u.name = none) :
    (putUnitByName u us).length = us.length + 1 := by
  induction us with
  | nil => rfl
  | cons x xs ih =>
    simp only [findUnit] at hNone
    cases hxu : (x.name == u.name)
    · simp only [hxu, Bool.false_eq_true, ite_false] at hNone
      simp only [putUnitByName, hxu, Bool.false_eq_true, ite_false, List.length_cons, ih hNone]
    · simp only [hxu, ite_true] at hNone; cases hNone

theorem mem_putUnitByName_none {us : List UnitItem} {u x : UnitItem}
    (hNone : findUnit us u.name = none) :
    x ∈ putUnitByName u us ↔ x = u ∨ x ∈ us := by
  induction us with
  | nil => simp only [putUnitByName, List.mem_singleton, List.not_mem_nil, or_false]
  | cons y ys ih =>
    simp only [findUnit] at hNone
    cases hyu : (y.name == u.name)
    · simp only [hyu, Bool.false_eq_true, ite_false] at hNone
      simp only [putUnitByName, hyu, Bool.false_eq_true, ite_false, List.mem_cons, ih hNone]
      constructor
      · intro h
        rcases h with rfl | h1 | h2
        · exact Or.inr (Or.inl rfl)
        · exact Or.inl h1
        · exact Or.inr (Or.inr h2)
      · intro h
        rcases h with h1 | h2 | h3
        · exact Or.inr (Or.inl h1)
        · exact Or.inl h2
        · exact Or.inr (Or.inr h3)
    · simp only [hyu, ite_true] at hNone; cases hNone

private theorem foldl_collectOwned_aux (wlName : String) (us acc : List UnitItem)
    (hndUs : unitsNoDup us) (hndAcc : unitsNoDup acc)
    (hDisj : ∀ u, u ∈ us → findUnit acc u.name = none)
    (hOwn : ∀ u, u ∈ us → u.spec.owner = [qualifiedWorkload, wlName]) :
    let res := us.foldl (fun a u =>
      if u.spec.owner == [qualifiedWorkload, wlName] then putUnitByName u a else a) acc
    unitsNoDup res ∧
    res.length = acc.length + us.length ∧
    (∀ name, findUnit res name = match findUnit us name with | some u => some u | none => findUnit acc name) ∧
    (∀ x, x ∈ res ↔ x ∈ acc ∨ x ∈ us) := by
  induction us generalizing acc with
  | nil =>
    refine ⟨hndAcc, ?_, fun _ => rfl, fun x => ?_⟩
    · simp only [List.foldl_nil, List.length_nil, Nat.add_zero]
    · simp only [List.foldl_nil, List.not_mem_nil, or_false]
  | cons u rest ih =>
    obtain ⟨huNone, hndRest⟩ := hndUs
    have huOwn : u.spec.owner = [qualifiedWorkload, wlName] := hOwn u List.mem_cons_self
    have huAccNone : findUnit acc u.name = none := hDisj u List.mem_cons_self
    have hndAcc' : unitsNoDup (putUnitByName u acc) := unitsNoDup_putUnitByName_none hndAcc huAccNone
    have hDisj' : ∀ v, v ∈ rest → findUnit (putUnitByName u acc) v.name = none := by
      intro v hv
      rw [findUnit_putUnitByName_none huAccNone v.name]
      have hne : u.name ≠ v.name := fun heq => not_mem_of_findUnit_none huNone v hv heq.symm
      have hbeq : (u.name == v.name) = false := by
        cases h : (u.name == v.name)
        · rfl
        · exact False.elim (hne (beq_iff_eq.mp h))
      simp only [hbeq, Bool.false_eq_true, ite_false, hDisj v (List.mem_cons_of_mem u hv)]
    have hOwn' : ∀ v, v ∈ rest → v.spec.owner = [qualifiedWorkload, wlName] :=
      fun v hv => hOwn v (List.mem_cons_of_mem u hv)
    have hStep := ih (putUnitByName u acc) hndRest hndAcc' hDisj' hOwn'
    simp only [List.foldl_cons, huOwn, beq_self_eq_true, ite_true]
    refine ⟨hStep.1, ?_, ?_, ?_⟩
    · rw [hStep.2.1, length_putUnitByName_none huAccNone, List.length_cons]
      omega
    · intro name
      rw [hStep.2.2.1 name, findUnit_putUnitByName_none huAccNone name]
      simp only [findUnit]
      cases hun : (u.name == name)
      · simp only [Bool.false_eq_true, ite_false]
      · have hrestNone : findUnit rest name = none := by
          rw [← beq_iff_eq.mp hun]
          exact huNone
        simp only [hrestNone, ite_true]
    · intro x
      rw [hStep.2.2.2 x, mem_putUnitByName_none huAccNone, List.mem_cons]
      constructor
      · intro h
        rcases h with (rfl | ha) | hr
        · exact Or.inr (Or.inl rfl)
        · exact Or.inl ha
        · exact Or.inr (Or.inr hr)
      · intro h
        rcases h with ha | rfl | hr
        · exact Or.inl (Or.inr ha)
        · exact Or.inl (Or.inl rfl)
        · exact Or.inr hr

theorem collectOwnedUnits_props (wlName : String) (us : List UnitItem)
    (hnd : unitsNoDup us) (hOwn : ∀ u, u ∈ us → u.spec.owner = [qualifiedWorkload, wlName]) :
    (∀ name, findUnit (collectOwnedUnits wlName us) name = findUnit us name) ∧
    (∀ x, x ∈ collectOwnedUnits wlName us ↔ x ∈ us) ∧
    (collectOwnedUnits wlName us).length = us.length := by
  have hf := foldl_collectOwned_aux wlName us [] hnd trivial (fun _ _ => rfl) hOwn
  refine ⟨fun name => ?_, fun x => ?_, ?_⟩
  · simp only [collectOwnedUnits]
    rw [findUnit_sortUnitsByName hf.1 name, hf.2.2.1 name]
    cases findUnit us name <;> rfl
  · simp only [collectOwnedUnits, mem_sortUnitsByName, hf.2.2.2 x, List.not_mem_nil, false_or]
  · simp only [collectOwnedUnits, length_sortUnitsByName, hf.2.1, List.length_nil, Nat.zero_add]

/-! ### Section 3: Frame Relations and Scope Disjointness -/

theorem two_layer_scopes_disjoint (ts1 ts2 : List String) :
    scopesDisjoint (workloadControllerScope ts1) (unitPlacementControllerScope ts2) = true :=
  rfl

theorem unitsWorkloadSame_refl (us : List UnitItem) : UnitsWorkloadSame us us := by
  induction us with
  | nil => exact .nil
  | cons u rest ih => exact .cons ⟨rfl, rfl, rfl, rfl, rfl⟩ ih

theorem unitsPlacementSame_refl (us : List UnitItem) : UnitsPlacementSame us us := by
  induction us with
  | nil => exact .nil
  | cons u rest ih => exact .cons ⟨rfl, rfl, rfl, rfl⟩ ih

theorem workloadPreserved_refl (s : ClusterState) : workloadPreserved s s :=
  ⟨rfl, rfl, unitsWorkloadSame_refl s.units⟩

theorem placementPreserved_refl (s : ClusterState) : placementPreserved s s :=
  ⟨rfl, unitsPlacementSame_refl s.units⟩

theorem unitsWorkloadSame_findUnit {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2) (name : String) :
    match findUnit us1 name, findUnit us2 name with
    | none, none => True
    | some u1, some u2 => unitWorkloadSame u1 u2
    | _, _ => False := by
  induction hs with
  | nil => trivial
  | @cons u1 u2 us1 us2 h1 _ ih =>
    simp only [findUnit, h1.1]
    cases (u2.name == name)
    · simp only [Bool.false_eq_true, ite_false]; exact ih
    · simp only [ite_true]; exact h1

theorem unitsWorkloadSame_badDesiredCount (d : DesiredWorkload) {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2) :
    badDesiredCount d us2 = badDesiredCount d us1 := by
  unfold badDesiredCount
  apply filter_length_eq_of_eq
  intro i _
  have hf := unitsWorkloadSame_findUnit hs (unitName d.name i)
  unfold unitMatchesDesired
  cases h1 : findUnit us1 (unitName d.name i) with
  | none =>
    cases h2 : findUnit us2 (unitName d.name i) with
    | none => rfl
    | some _ => rw [h1, h2] at hf; exact False.elim hf
  | some u1 =>
    cases h2 : findUnit us2 (unitName d.name i) with
    | none => rw [h1, h2] at hf; exact False.elim hf
    | some u2 =>
      rw [h1, h2] at hf
      simp only [hf.2.1, unitOwnedSpecMatches, hf.2.2.1, hf.2.2.2.1]

theorem retiredDesiredCount_le_badDesiredCount (d : DesiredWorkload) (units : List UnitItem) :
    retiredDesiredCount d units ≤ badDesiredCount d units := by
  unfold retiredDesiredCount badDesiredCount
  apply filter_length_le_of_imp
  intro i hi
  unfold unitHasRetiredDesired at hi
  unfold unitMatchesDesired
  cases h : findUnit units (unitName d.name i) with
  | none => rw [h] at hi; cases hi
  | some u =>
    rw [h] at hi
    simp only [Bool.and_eq_true] at hi
    exact hi.1

theorem unitsWorkloadSame_retiredDesiredCount (d : DesiredWorkload) {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2) :
    retiredDesiredCount d us2 = retiredDesiredCount d us1 := by
  unfold retiredDesiredCount
  apply filter_length_eq_of_eq
  intro i _
  have hf := unitsWorkloadSame_findUnit hs (unitName d.name i)
  unfold unitHasRetiredDesired
  cases h1 : findUnit us1 (unitName d.name i) with
  | none =>
    cases h2 : findUnit us2 (unitName d.name i) with
    | none => rfl
    | some _ => rw [h1, h2] at hf; exact False.elim hf
  | some u1 =>
    cases h2 : findUnit us2 (unitName d.name i) with
    | none => rw [h1, h2] at hf; exact False.elim hf
    | some u2 =>
      rw [h1, h2] at hf
      have hCont : u1.spec.containers = u2.spec.containers := congrArg UnitTemplate.containers hf.2.2.1
      have hDev : u1.spec.devices = u2.spec.devices := congrArg UnitTemplate.devices hf.2.2.1
      have hTopo : u1.spec.deviceTopology = u2.spec.deviceTopology :=
        congrArg UnitTemplate.deviceTopology hf.2.2.1
      simp only [hf.2.1, unitOwnedSpecMatches, hasRetiredUnitOwnedFields, hf.2.2.1,
        hCont, hDev, hTopo, hf.2.2.2.1]

theorem unitsWorkloadSame_surplusCount (d : DesiredWorkload) {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2) :
    surplusCount d us2 = surplusCount d us1 := by
  unfold surplusCount
  induction hs with
  | nil => rfl
  | @cons u1 u2 us1 us2 h1 _ ih =>
    have hEq : isSurplusUnit d u2 = isSurplusUnit d u1 := by
      simp only [isSurplusUnit, h1.1, h1.2.1]
    cases hb : isSurplusUnit d u1
    · simp only [List.filter, hEq, hb, ih]
    · simp only [List.filter, hEq, hb, List.length_cons, ih]

theorem unitsWorkloadSame_workloadSpecRank (d : DesiredWorkload) {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2) :
    workloadSpecRank d us2 = workloadSpecRank d us1 := by
  unfold workloadSpecRank
  rw [unitsWorkloadSame_badDesiredCount d hs,
      unitsWorkloadSame_retiredDesiredCount d hs,
      unitsWorkloadSame_surplusCount d hs]

theorem unitsWorkloadSame_nodup {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2) (hnd : unitsNoDup us1) : unitsNoDup us2 := by
  induction hs with
  | nil => trivial
  | @cons u1 u2 us1 us2 h1 hrest ih =>
    obtain ⟨hNone, hndRest⟩ := hnd
    refine ⟨?_, ih hndRest⟩
    have hf := unitsWorkloadSame_findUnit hrest u2.name
    rw [h1.1] at hNone
    rw [hNone] at hf
    cases h2 : findUnit us2 u2.name with
    | none => rfl
    | some _ => rw [h2] at hf; exact False.elim hf

theorem unitsWorkloadSame_owners {us1 us2 : List UnitItem} {wlName : String}
    (hs : UnitsWorkloadSame us1 us2)
    (hOwn : ∀ u, u ∈ us1 → u.spec.owner = [qualifiedWorkload, wlName]) :
    ∀ u, u ∈ us2 → u.spec.owner = [qualifiedWorkload, wlName] := by
  induction hs with
  | nil => intro _ hu; cases hu
  | @cons u1 u2 us1 us2 h1 _ ih =>
    intro u hu
    rcases List.mem_cons.mp hu with rfl | hu'
    · rw [← h1.2.1]; exact hOwn u1 List.mem_cons_self
    · exact ih (fun v hv => hOwn v (List.mem_cons_of_mem u1 hv)) u hu'

theorem unitsWorkloadSame_length {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2) : us2.length = us1.length := by
  induction hs with
  | nil => rfl
  | cons _ _ ih => simp only [List.length_cons, ih]

theorem unitsWorkloadSame_wlUnitActs_isEmpty (tenant : String) (wl : WorkloadItem)
    {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2)
    (hnd1 : unitsNoDup us1) (hOwn1 : ∀ u, u ∈ us1 → u.spec.owner = [qualifiedWorkload, wl.name]) :
    (wlUnitActs tenant wl (collectOwnedUnits wl.name us2)).isEmpty =
      (wlUnitActs tenant wl (collectOwnedUnits wl.name us1)).isEmpty := by
  have hnd2 := unitsWorkloadSame_nodup hs hnd1
  have hOwn2 := unitsWorkloadSame_owners hs hOwn1
  have hp1 := collectOwnedUnits_props wl.name us1 hnd1 hOwn1
  have hp2 := collectOwnedUnits_props wl.name us2 hnd2 hOwn2
  let ds : UnitSpec :=
    unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template wl.spec.refs none
  let lps := desiredUnitLeafPaths ds
  have hSame : ∀ i,
      (wlUnitAction tenant wl.name ds lps (collectOwnedUnits wl.name us2) i).isSome =
      (wlUnitAction tenant wl.name ds lps (collectOwnedUnits wl.name us1) i).isSome := by
    intro i
    simp only [wlUnitAction, hp1.1, hp2.1]
    have hf := unitsWorkloadSame_findUnit hs (unitName wl.name i)
    cases h1 : findUnit us1 (unitName wl.name i) with
    | none =>
      cases h2 : findUnit us2 (unitName wl.name i) with
      | none => rfl
      | some _ => rw [h1, h2] at hf; exact False.elim hf
    | some u1 =>
      cases h2 : findUnit us2 (unitName wl.name i) with
      | none => rw [h1, h2] at hf; exact False.elim hf
      | some u2 =>
        rw [h1, h2] at hf
        dsimp only
        have hm : unitOwnedSpecMatches ds u2.spec = unitOwnedSpecMatches ds u1.spec := by
          simp only [unitOwnedSpecMatches, hf.2.1, hf.2.2.1, hf.2.2.2.1]
        rw [hm]
        cases unitOwnedSpecMatches ds u1.spec <;> rfl
  have hAux : ∀ {α β : Type} (l : List α) (f g : α → Option β),
      (∀ x, (f x).isSome = (g x).isSome) → (l.filterMap f).isEmpty = (l.filterMap g).isEmpty := by
    intro α β l f g hfg
    induction l with
    | nil => rfl
    | cons x xs ih =>
      simp only [List.filterMap]
      have hfx := hfg x
      cases h1 : f x <;> cases h2 : g x
      · exact ih
      · rw [h1, h2] at hfx; cases hfx
      · rw [h1, h2] at hfx; cases hfx
      · rfl
  exact hAux (List.range wl.spec.replicas) _ _ hSame

theorem unitsWorkloadSame_wlDeleteActs_isEmpty (tenant : String) (wl : WorkloadItem)
    {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2)
    (hnd1 : unitsNoDup us1) (hOwn1 : ∀ u, u ∈ us1 → u.spec.owner = [qualifiedWorkload, wl.name]) :
    (wlDeleteActs tenant wl (collectOwnedUnits wl.name us2)).isEmpty =
      (wlDeleteActs tenant wl (collectOwnedUnits wl.name us1)).isEmpty := by
  have hnd2 := unitsWorkloadSame_nodup hs hnd1
  have hOwn2 := unitsWorkloadSame_owners hs hOwn1
  have hp1 := collectOwnedUnits_props wl.name us1 hnd1 hOwn1
  have hp2 := collectOwnedUnits_props wl.name us2 hnd2 hOwn2
  cases h1 : (wlDeleteActs tenant wl (collectOwnedUnits wl.name us1)).isEmpty <;>
  cases h2 : (wlDeleteActs tenant wl (collectOwnedUnits wl.name us2)).isEmpty
  · rfl
  · exfalso
    have hNil2 : wlDeleteActs tenant wl (collectOwnedUnits wl.name us2) = [] := by
      cases hl : wlDeleteActs tenant wl (collectOwnedUnits wl.name us2)
      · rfl
      · rw [hl] at h2; cases h2
    have hAllNone2 := (filterMap_nil_iff _ _).mp hNil2
    cases hl1 : wlDeleteActs tenant wl (collectOwnedUnits wl.name us1) with
    | nil => rw [hl1] at h1; cases h1
    | cons a rest =>
      obtain ⟨u1, hu1Own, hu1Act⟩ := filterMap_cons_head _ _ a rest hl1
      have hu1Mem : u1 ∈ us1 := (hp1.2.1 u1).mp hu1Own
      have hfind1 := findUnit_of_mem_nodup hnd1 hu1Mem
      have hf := unitsWorkloadSame_findUnit hs u1.name
      rw [hfind1] at hf
      cases hfind2 : findUnit us2 u1.name with
      | none => rw [hfind2] at hf; exact False.elim hf
      | some u2 =>
        rw [hfind2] at hf
        obtain ⟨hu2Mem, _⟩ := findUnit_mem hfind2
        have hu2Own := (hp2.2.1 u2).mpr hu2Mem
        have hNone := hAllNone2 u2 hu2Own
        simp only [← hf.1] at hNone
        cases hdes : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == u1.name)
        · simp only [hdes, Bool.false_eq_true, ite_false] at hNone; cases hNone
        · simp only [hdes, ite_true] at hu1Act; cases hu1Act
  · exfalso
    have hNil1 : wlDeleteActs tenant wl (collectOwnedUnits wl.name us1) = [] := by
      cases hl : wlDeleteActs tenant wl (collectOwnedUnits wl.name us1)
      · rfl
      · rw [hl] at h1; cases h1
    have hAllNone1 := (filterMap_nil_iff _ _).mp hNil1
    cases hl2 : wlDeleteActs tenant wl (collectOwnedUnits wl.name us2) with
    | nil => rw [hl2] at h2; cases h2
    | cons a rest =>
      obtain ⟨u2, hu2Own, hu2Act⟩ := filterMap_cons_head _ _ a rest hl2
      have hu2Mem : u2 ∈ us2 := (hp2.2.1 u2).mp hu2Own
      have hfind2 := findUnit_of_mem_nodup hnd2 hu2Mem
      have hf := unitsWorkloadSame_findUnit hs u2.name
      rw [hfind2] at hf
      cases hfind1 : findUnit us1 u2.name with
      | none => rw [hfind1] at hf; exact False.elim hf
      | some u1 =>
        rw [hfind1] at hf
        obtain ⟨hu1Mem, _⟩ := findUnit_mem hfind1
        have hu1Own := (hp1.2.1 u1).mpr hu1Mem
        have hNone := hAllNone1 u1 hu1Own
        simp only [hf.1] at hNone
        cases hdes : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == u2.name)
        · simp only [hdes, Bool.false_eq_true, ite_false] at hNone; cases hNone
        · simp only [hdes, ite_true] at hu2Act; cases hu2Act
  · rfl

theorem unitsWorkloadSame_wlReadyCount (wl : WorkloadItem) {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2)
    (hnd1 : unitsNoDup us1) (hOwn1 : ∀ u, u ∈ us1 → u.spec.owner = [qualifiedWorkload, wl.name]) :
    wlReadyCount wl (collectOwnedUnits wl.name us2) = wlReadyCount wl (collectOwnedUnits wl.name us1) := by
  have hnd2 := unitsWorkloadSame_nodup hs hnd1
  have hOwn2 := unitsWorkloadSame_owners hs hOwn1
  have hp1 := collectOwnedUnits_props wl.name us1 hnd1 hOwn1
  have hp2 := collectOwnedUnits_props wl.name us2 hnd2 hOwn2
  unfold wlReadyCount
  apply filter_length_eq_of_eq
  intro i _
  rw [hp1.1, hp2.1]
  have hf := unitsWorkloadSame_findUnit hs (unitName wl.name i)
  cases h1 : findUnit us1 (unitName wl.name i) with
  | none =>
    cases h2 : findUnit us2 (unitName wl.name i) with
    | none => rfl
    | some _ => rw [h1, h2] at hf; exact False.elim hf
  | some u1 =>
    cases h2 : findUnit us2 (unitName wl.name i) with
    | none => rw [h1, h2] at hf; exact False.elim hf
    | some u2 =>
      rw [h1, h2] at hf
      simp only [unitOwnedSpecMatches, hf.2.1, hf.2.2.1, hf.2.2.2.1, hf.2.2.2.2]

theorem workloadPreserved_workloadRank {cfg : ClusterConfig} {d : DesiredWorkload}
    {s s' : ClusterState}
    (hwf : StoreWellFormed cfg s) (hTen : s'.tenant = s.tenant) (hPres : workloadPreserved s s') :
    workloadRank d s' = workloadRank d s := by
  obtain ⟨hWl, _, hUnits⟩ := hPres
  obtain ⟨_, hWlName, _, _, _, hnd, hUnitsWf⟩ := hwf
  dsimp only [currentStoreSnap] at hWlName hnd hUnitsWf
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, s.workload.name] := by
    intro u hu
    rw [hWlName]
    exact (hUnitsWf u hu).2.2.1
  have hBad := unitsWorkloadSame_badDesiredCount d hUnits
  have hRet := unitsWorkloadSame_retiredDesiredCount d hUnits
  have hSur := unitsWorkloadSame_surplusCount d hUnits
  have hnd' := unitsWorkloadSame_nodup hUnits hnd
  have hOwn' := unitsWorkloadSame_owners hUnits hOwn
  have hp1 := collectOwnedUnits_props s.workload.name s.units hnd hOwn
  have hp2 := collectOwnedUnits_props s.workload.name s'.units hnd' hOwn'
  have hUE := unitsWorkloadSame_wlUnitActs_isEmpty s.tenant s.workload hUnits hnd hOwn
  have hDE := unitsWorkloadSame_wlDeleteActs_isEmpty s.tenant s.workload hUnits hnd hOwn
  have hRC := unitsWorkloadSame_wlReadyCount s.workload hUnits hnd hOwn
  have hLen : (collectOwnedUnits s.workload.name s'.units).length =
      (collectOwnedUnits s.workload.name s.units).length := by
    rw [hp1.2.2, hp2.2.2, unitsWorkloadSame_length hUnits]
  have hSt : workloadStatusSettled s' = workloadStatusSettled s := by
    unfold workloadStatusSettled
    dsimp only
    rw [hWl, hTen, hUE, hDE]
    unfold wlStatusActs wlDesiredStatus
    dsimp only
    rw [hLen, hRC]
  unfold workloadRank workloadSpecRank wlStatusBad
  rw [hBad, hRet, hSur, hSt]

theorem applyPlacementAction_preserves_workload {s s' : ClusterState} {act : Action}
    (h : applyPlacementAction s act = some s') : workloadPreserved s s' := by
  have hUpdate : ∀ (us : List UnitItem) (name : String) (f : UnitItem → UnitItem),
      (∀ u, unitWorkloadSame u (f u)) → UnitsWorkloadSame us (updateUnitByName name f us) := by
    intro us name f hf
    induction us with
    | nil => exact .nil
    | cons u rest ih =>
      simp only [updateUnitByName]
      cases (u.name == name)
      · simp only [Bool.false_eq_true, ite_false]
        exact .cons ⟨rfl, rfl, rfl, rfl, rfl⟩ ih
      · simp only [ite_true]
        exact .cons (hf u) (unitsWorkloadSame_refl rest)
  unfold applyPlacementAction at h
  cases hFind : findUnit s.units act.object.name with
  | none => rw [hFind] at h; cases h
  | some cur =>
    rw [hFind] at h
    cases hRev : (cur.revision != act.expectedRev)
    · simp only [hRev, Bool.false_eq_true, ite_false] at h
      cases hKind : act.kind <;> simp only [hKind] at h
      · cases hPl : act.placement with
        | none => rw [hPl] at h; cases h
        | some p =>
          rw [hPl] at h; cases h
          exact ⟨rfl, rfl, hUpdate s.units act.object.name _ (fun _ => ⟨rfl, rfl, rfl, rfl, rfl⟩)⟩
      · cases h
        exact ⟨rfl, rfl, hUpdate s.units act.object.name _ (fun _ => ⟨rfl, rfl, rfl, rfl, rfl⟩)⟩
      · cases h
      · cases h
      · cases h
        exact ⟨rfl, rfl, hUpdate s.units act.object.name _ (fun _ => ⟨rfl, rfl, rfl, rfl, rfl⟩)⟩
    · simp only [hRev, ite_true] at h; cases h

/-! ### Section 4: ADR 0071 `unitName_isSubdomain` -/

-- Exact mirrors of the private RFC 1123 helpers in `Nayutar.Esr`, definitionally equal to them.
private def mIsAsciiPrintable (n : Nat) : Bool :=
  decide (32 ≤ n ∧ n < 128)

private def mIsLowerAlnum (c : Char) : Bool :=
  let n := c.toNat
  mIsAsciiPrintable n &&
    (decide (48 ≤ n ∧ n ≤ 57) || decide (97 ≤ n ∧ n ≤ 122))

private def mIsLabelChar (c : Char) : Bool :=
  mIsLowerAlnum c || c == '-'

private def mAllLabelTail : List Char → Bool
  | [] => false
  | [c] => mIsLowerAlnum c
  | c :: cs => mIsLabelChar c && mAllLabelTail cs

private def mIsLabelChars : List Char → Bool
  | [] => false
  | [c] => mIsLowerAlnum c
  | c :: cs => mIsLowerAlnum c && mAllLabelTail cs

private def mSplitCharAux (sep : Char) (cur : String) (acc : List String) : List Char → List String
  | [] => (cur :: acc).reverse
  | c :: cs =>
    if c == sep then mSplitCharAux sep "" (cur :: acc) cs
    else mSplitCharAux sep (cur.push c) acc cs

private def mSplitChar (sep : Char) (s : String) : List String :=
  mSplitCharAux sep "" [] s.toList

private def mIsSubdomain (s : String) : Bool :=
  let cs := s.toList
  decide (1 ≤ cs.length ∧ cs.length ≤ 253) &&
    (mSplitChar '.' s).all (fun e => mIsLabelChars e.toList)

private theorem isSubdomain_eq_mirror (s : String) :
    isSubdomain s = mIsSubdomain s := by
  unfold isSubdomain mIsSubdomain
  dsimp only
  congr 1
  congr 1
  · unfold mSplitChar
    conv => lhs; whnf
    generalize s.toList = cs
    generalize ("" : String) = cur
    generalize ([] : List String) = acc
    induction cs generalizing cur acc with
    | nil => rfl
    | cons c cs ih =>
      unfold mSplitCharAux
      conv => lhs; whnf
      rw [ih "" (cur :: acc), ih (cur.push c) acc]
      try rfl
  · funext e
    generalize e.toList = cs
    cases cs with
    | nil => rfl
    | cons c rest =>
      revert c
      induction rest with
      | nil => intro c; rfl
      | cons c2 tl ih =>
        cases tl with
        | nil => intro c; rfl
        | cons c3 tl' =>
          intro c
          exact congrArg (fun b => mIsLowerAlnum c && (mIsLabelChar c2 && b)) (ih 'a')

private def pushChars (cur : String) : List Char → String
  | [] => cur
  | c :: cs => pushChars (cur.push c) cs

private theorem toList_pushChars : ∀ (cs : List Char) (cur : String),
    (pushChars cur cs).toList = cur.toList ++ cs
  | [], cur => by simp [pushChars]
  | c :: cs, cur => by
    simp only [pushChars, toList_pushChars cs (cur.push c), String.toList_push,
      List.append_assoc, List.singleton_append]

private theorem mSplitCharAux_no_sep (sep : Char) :
    ∀ (suf : List Char) (cur : String) (acc : List String),
    (∀ c ∈ suf, c ≠ sep) →
    mSplitCharAux sep cur acc suf = (pushChars cur suf :: acc).reverse
  | [], cur, acc, _ => rfl
  | c :: suf, cur, acc, hne => by
    have hc : (c == sep) = false := by
      cases h : (c == sep)
      · rfl
      · exact False.elim (hne c List.mem_cons_self (beq_iff_eq.mp h))
    simp only [mSplitCharAux, hc, Bool.false_eq_true, ite_false, pushChars]
    exact mSplitCharAux_no_sep sep suf (cur.push c) acc
      (fun x hx => hne x (List.mem_cons_of_mem c hx))

private theorem mSplitCharAux_append_no_sep (sep : Char) (cs suf : List Char)
    (hNoSep : ∀ c ∈ suf, c ≠ sep) :
    ∀ (cur : String) (acc : List String),
    ∃ (pre : List String) (last : String),
      mSplitCharAux sep cur acc cs = pre ++ [last] ∧
      mSplitCharAux sep cur acc (cs ++ suf) = pre ++ [pushChars last suf] := by
  induction cs with
  | nil =>
    intro cur acc
    refine ⟨acc.reverse, cur, ?_, ?_⟩
    · simp only [mSplitCharAux, List.reverse_cons]
    · simp only [List.nil_append, mSplitCharAux_no_sep sep suf cur acc hNoSep, List.reverse_cons]
  | cons c cs ih =>
    intro cur acc
    simp only [List.cons_append, mSplitCharAux]
    cases (c == sep)
    · simp only [Bool.false_eq_true, ite_false]
      exact ih (cur.push c) acc
    · simp only [ite_true]
      exact ih "" (cur :: acc)

private theorem mIsLowerAlnum_ne_dot {c : Char} (h : mIsLowerAlnum c = true) : c ≠ '.' := by
  intro heq
  subst heq
  cases h

private theorem mAllLabelTail_of_digits : ∀ (ds : List Char),
    ds ≠ [] → (∀ c ∈ ds, mIsLowerAlnum c = true) → mAllLabelTail ds = true
  | [], hne, _ => False.elim (hne rfl)
  | [d], _, hdig => by
    simp only [mAllLabelTail]
    exact hdig d List.mem_cons_self
  | d1 :: d2 :: rest, _, hdig => by
    simp only [mAllLabelTail, Bool.and_eq_true]
    refine ⟨?_, mAllLabelTail_of_digits (d2 :: rest) (by simp)
      (fun c hc => hdig c (List.mem_cons_of_mem d1 hc))⟩
    simp only [mIsLabelChar, hdig d1 List.mem_cons_self, Bool.true_or]

private theorem mAllLabelTail_dash_digits (ds : List Char)
    (hNe : ds ≠ []) (hDig : ∀ c ∈ ds, mIsLowerAlnum c = true) :
    mAllLabelTail ('-' :: ds) = true := by
  cases ds with
  | nil => exact False.elim (hNe rfl)
  | cons d rest =>
    simp only [mAllLabelTail, Bool.and_eq_true]
    exact ⟨rfl, mAllLabelTail_of_digits (d :: rest) (by simp) hDig⟩

private theorem mAllLabelTail_append : ∀ (cs suf : List Char),
    mAllLabelTail cs = true →
    mAllLabelTail suf = true →
    mAllLabelTail (cs ++ suf) = true
  | [], _, h, _ => by simp [mAllLabelTail] at h
  | [c], suf, h, hsuf => by
    cases suf with
    | nil => simp [mAllLabelTail] at hsuf
    | cons s ss =>
      simp only [List.singleton_append, mAllLabelTail, Bool.and_eq_true]
      simp only [mAllLabelTail] at h
      exact ⟨by simp [mIsLabelChar, h], hsuf⟩
  | c1 :: c2 :: rest, suf, h, hsuf => by
    simp only [mAllLabelTail, Bool.and_eq_true] at h
    simp only [List.cons_append, mAllLabelTail, Bool.and_eq_true]
    exact ⟨h.1, mAllLabelTail_append (c2 :: rest) suf h.2 hsuf⟩

private theorem mIsLabelChars_append : ∀ (cs suf : List Char),
    mIsLabelChars cs = true →
    mAllLabelTail suf = true →
    mIsLabelChars (cs ++ suf) = true
  | [], _, h, _ => by simp [mIsLabelChars] at h
  | [c], suf, h, hsuf => by
    cases suf with
    | nil => simp [mAllLabelTail] at hsuf
    | cons s ss =>
      simp only [List.singleton_append, mIsLabelChars, Bool.and_eq_true]
      simp only [mIsLabelChars] at h
      exact ⟨h, hsuf⟩
  | c1 :: c2 :: rest, suf, h, hsuf => by
    simp only [mIsLabelChars, Bool.and_eq_true] at h
    simp only [List.cons_append, mIsLabelChars, Bool.and_eq_true]
    exact ⟨h.1, mAllLabelTail_append (c2 :: rest) suf h.2 hsuf⟩

private theorem digitChar_isLowerAlnum {d : Nat} (hd : d < 10) :
    mIsLowerAlnum (Nat.digitChar d) = true := by
  match d with
  | 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 => rfl
  | _ + 10 => omega

private theorem toDigitsCore_small (fuel n : Nat) (ds : List Char)
    (hfuel : fuel ≥ 1) (hn : n < 10) :
    Nat.toDigitsCore 10 fuel n ds = Nat.digitChar (n % 10) :: ds := by
  cases fuel with
  | zero => omega
  | succ f =>
    unfold Nat.toDigitsCore
    have hdiv : n / 10 = 0 := Nat.div_eq_of_lt hn
    dsimp only
    split
    · rfl
    · rename_i hne
      simp [hdiv] at hne

private theorem toDigitsCore_two (fuel n : Nat) (ds : List Char)
    (hfuel : fuel ≥ 2) (hlo : 10 ≤ n) (hhi : n < 100) :
    Nat.toDigitsCore 10 fuel n ds =
      Nat.digitChar ((n / 10) % 10) :: Nat.digitChar (n % 10) :: ds := by
  cases fuel with
  | zero => omega
  | succ f =>
    unfold Nat.toDigitsCore
    dsimp only
    split
    · rename_i heq
      try simp only [beq_iff_eq] at heq
      omega
    · exact toDigitsCore_small f (n / 10) (Nat.digitChar (n % 10) :: ds) (by omega) (by omega)

private theorem toDigitsCore_three (fuel n : Nat) (ds : List Char)
    (hfuel : fuel ≥ 3) (hlo : 100 ≤ n) (hhi : n < 1000) :
    Nat.toDigitsCore 10 fuel n ds =
      Nat.digitChar (((n / 10) / 10) % 10) ::
      Nat.digitChar ((n / 10) % 10) ::
      Nat.digitChar (n % 10) :: ds := by
  cases fuel with
  | zero => omega
  | succ f =>
    unfold Nat.toDigitsCore
    dsimp only
    split
    · rename_i heq
      try simp only [beq_iff_eq] at heq
      omega
    · exact toDigitsCore_two f (n / 10) (Nat.digitChar (n % 10) :: ds)
        (by omega) (by omega) (by omega)

private theorem nat_toDigits_lt_1000 {i : Nat} (hi : i < 1000) :
    let ds := Nat.toDigits 10 i
    1 ≤ ds.length ∧ ds.length ≤ 3 ∧ ∀ c ∈ ds, mIsLowerAlnum c = true := by
  unfold Nat.toDigits
  by_cases h1 : i < 10
  · rw [toDigitsCore_small (i + 1) i [] (by omega) h1]
    refine ⟨by simp, by simp, fun c hc => ?_⟩
    simp only [List.mem_singleton] at hc
    subst hc
    exact digitChar_isLowerAlnum (Nat.mod_lt i (by omega))
  · by_cases h2 : i < 100
    · rw [toDigitsCore_two (i + 1) i [] (by omega) (by omega) h2]
      refine ⟨by simp, by simp, fun c hc => ?_⟩
      simp only [List.mem_cons, List.not_mem_nil, or_false] at hc
      rcases hc with rfl | rfl
      · exact digitChar_isLowerAlnum (Nat.mod_lt (i / 10) (by omega))
      · exact digitChar_isLowerAlnum (Nat.mod_lt i (by omega))
    · rw [toDigitsCore_three (i + 1) i [] (by omega) (by omega) hi]
      refine ⟨by simp, by simp, fun c hc => ?_⟩
      simp only [List.mem_cons, List.not_mem_nil, or_false] at hc
      rcases hc with rfl | rfl | rfl
      · exact digitChar_isLowerAlnum (Nat.mod_lt ((i / 10) / 10) (by omega))
      · exact digitChar_isLowerAlnum (Nat.mod_lt (i / 10) (by omega))
      · exact digitChar_isLowerAlnum (Nat.mod_lt i (by omega))

private theorem nat_repr_toList_eq (i : Nat) :
    (Nat.repr i).toList = Nat.toDigits 10 i := by
  unfold Nat.repr
  simp

private theorem unitName_toList (name : String) (i : Nat) :
    (unitName name i).toList = name.toList ++ ('-' :: (Nat.repr i).toList) := by
  unfold unitName
  have hStr : toString name = name := rfl
  have hDash : (toString "-").toList = ['-'] := rfl
  have hNat : toString i = Nat.repr i := rfl
  simp only [String.toList_append, hStr, hDash, hNat, List.singleton_append, List.append_assoc]

theorem unitName_isSubdomain {name : String} {i : Nat}
    (hSub : isSubdomain name = true)
    (hLen : name.toList.length ≤ maxWorkloadNameLen)
    (hIdx : i < maxWorkloadReplicas) :
    isSubdomain (unitName name i) = true := by
  rw [isSubdomain_eq_mirror] at hSub ⊢
  unfold mIsSubdomain at hSub ⊢
  simp only [Bool.and_eq_true, decide_eq_true_eq] at hSub ⊢
  obtain ⟨⟨hLo, _⟩, hLabels⟩ := hSub
  obtain ⟨hDigLo, hDigHi, hDigAlnum⟩ := nat_toDigits_lt_1000 (by unfold maxWorkloadReplicas at hIdx; omega)
  let ds := (Nat.repr i).toList
  have hdsEq : ds = Nat.toDigits 10 i := nat_repr_toList_eq i
  have hdsLo : 1 ≤ ds.length := by rw [hdsEq]; exact hDigLo
  have hdsHi : ds.length ≤ 3 := by rw [hdsEq]; exact hDigHi
  have hdsNe : ds ≠ [] := by
    intro hNil
    rw [hNil] at hdsLo
    simp at hdsLo
  have hdsAlnum : ∀ c ∈ ds, mIsLowerAlnum c = true := by
    intro c hc
    rw [hdsEq] at hc
    exact hDigAlnum c hc
  have hUnitList : (unitName name i).toList = name.toList ++ ('-' :: ds) :=
    unitName_toList name i
  refine ⟨?_, ?_⟩
  · rw [hUnitList, List.length_append, List.length_cons]
    unfold maxWorkloadNameLen at hLen
    omega
  · have hNoDot : ∀ c ∈ ('-' :: ds), c ≠ '.' := by
      intro c hc
      rcases List.mem_cons.mp hc with rfl | hmem
      · decide
      · exact mIsLowerAlnum_ne_dot (hdsAlnum c hmem)
    obtain ⟨pre, last, hSplit1, hSplit2⟩ :=
      mSplitCharAux_append_no_sep '.' name.toList ('-' :: ds) hNoDot "" []
    unfold mSplitChar at hLabels ⊢
    rw [hUnitList, hSplit2]
    rw [hSplit1] at hLabels
    rw [List.all_eq_true] at hLabels ⊢
    intro e he
    simp only [List.mem_append, List.mem_singleton] at he
    rcases he with hPre | rfl
    · exact hLabels e (List.mem_append.mpr (Or.inl hPre))
    · have hLast : mIsLabelChars last.toList = true :=
        hLabels last (List.mem_append.mpr (Or.inr List.mem_cons_self))
      rw [toList_pushChars]
      exact mIsLabelChars_append last.toList ('-' :: ds) hLast
        (mAllLabelTail_dash_digits ds hdsNe hdsAlnum)

/-! ### Section 5: ADR 0046 D2(b) Pure-Core `InScope` Theorems -/

private def wlOwnershipRules : List ScopeRule :=
  [
    { matchKind := .exact, prefixPath := ["spec", "owner"], allowDelete := true },
    { matchKind := .subtree, prefixPath := ["spec", "containers"], allowDelete := true },
    { matchKind := .exact, prefixPath := ["spec", "runtimeClass"], allowDelete := true },
    { matchKind := .exact, prefixPath := ["spec", "restart"], allowDelete := true },
    { matchKind := .exact, prefixPath := ["spec", "stopGraceMs"], allowDelete := true },
    { matchKind := .exact, prefixPath := ["spec", "backoffBaseMs"], allowDelete := true },
    { matchKind := .exact, prefixPath := ["spec", "backoffMaxMs"], allowDelete := true },
    { matchKind := .exact, prefixPath := ["spec", "backoffResetMs"], allowDelete := true },
    { matchKind := .subtree, prefixPath := ["spec", "devices"], allowDelete := true },
    { matchKind := .subtree, prefixPath := ["spec", "deviceTopology"], allowDelete := true },
    { matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true }
  ]

private theorem mem_ite_singleton {α : Type} {c : Bool} {x p : α}
    (h : p ∈ (if c then [x] else [])) : p = x := by
  cases c
  · simp at h
  · simp only [ite_true, List.mem_singleton] at h; exact h

private theorem mem_ite_nil_singleton {α : Type} {c : Bool} {x p : α}
    (h : p ∈ (if c then [] else [x])) : p = x := by
  cases c
  · simp only [Bool.false_eq_true, ite_false, List.mem_singleton] at h; exact h
  · simp at h

private theorem wlScopeAllows_container_field {cName field : String}
    (hc : validSeg cName = true) (hf : validSeg field = true) (isPrune : Bool) :
    scopeAllowsPath wlOwnershipRules ["spec", "containers", cName, field] isPrune = true := by
  rw [scopeAllowsPath, List.any_eq_true]
  refine ⟨{ matchKind := .subtree, prefixPath := ["spec", "containers"], allowDelete := true },
    by simp [wlOwnershipRules], ?_⟩
  have hVR : validScopeRule { matchKind := .subtree, prefixPath := ["spec", "containers"], allowDelete := true } = true := by decide
  have h1 : validSeg "containers" = true := by decide
  have hDepth : decide (([cName, field] : List String).length + 2 ≤ maxPathDepth + 1) = true := rfl
  have hPref : pathMatchesPrefix ["spec", "containers"] ["spec", "containers", cName, field] = true := rfl
  cases isPrune <;>
    simp only [ruleAllowsPath, hVR, isEntranceSpecPath, hDepth, List.all_cons, List.all_nil,
      h1, hc, hf, hPref, Bool.and_true, Bool.not_true, Bool.false_or, Bool.and_false,
      Bool.false_eq_true, ite_false]

private theorem wlScopeAllows_env_path {cName k : String}
    (hc : validSeg cName = true) (hk : validSeg k = true) (isPrune : Bool) :
    scopeAllowsPath wlOwnershipRules ["spec", "containers", cName, "env", k] isPrune = true := by
  rw [scopeAllowsPath, List.any_eq_true]
  refine ⟨{ matchKind := .subtree, prefixPath := ["spec", "containers"], allowDelete := true },
    by simp [wlOwnershipRules], ?_⟩
  have hVR : validScopeRule { matchKind := .subtree, prefixPath := ["spec", "containers"], allowDelete := true } = true := by decide
  have h1 : validSeg "containers" = true := by decide
  have h2 : validSeg "env" = true := by decide
  have hDepth : decide (([cName, "env", k] : List String).length + 2 ≤ maxPathDepth + 1) = true := rfl
  have hPref : pathMatchesPrefix ["spec", "containers"] ["spec", "containers", cName, "env", k] = true := rfl
  cases isPrune <;>
    simp only [ruleAllowsPath, hVR, isEntranceSpecPath, hDepth, List.all_cons, List.all_nil,
      h1, hc, h2, hk, hPref, Bool.and_true, Bool.not_true, Bool.false_or, Bool.and_false,
      Bool.false_eq_true, ite_false]

private theorem wlScopeAllows_ref_path {k : String} (hk : validSeg k = true) (isPrune : Bool) :
    scopeAllowsPath wlOwnershipRules ["spec", "refs", k] isPrune = true := by
  rw [scopeAllowsPath, List.any_eq_true]
  refine ⟨{ matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true },
    by simp [wlOwnershipRules], ?_⟩
  have hVR : validScopeRule { matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true } = true := by decide
  have h1 : validSeg "refs" = true := by decide
  have hDepth : decide (([k] : List String).length + 2 ≤ maxPathDepth + 1) = true := rfl
  have hPref : pathMatchesPrefix ["spec", "refs"] ["spec", "refs", k] = true := rfl
  cases isPrune <;>
    simp only [ruleAllowsPath, hVR, isEntranceSpecPath, hDepth, List.all_cons, List.all_nil,
      h1, hk, hPref, Bool.and_true, Bool.not_true, Bool.false_or, Bool.and_false,
      Bool.false_eq_true, ite_false]

private theorem wlScopeAllows_mount_leaf {cName k field : String}
    (hc : validSeg cName = true) (hk : validSeg k = true) (hf : validSeg field = true) (isPrune : Bool) :
    scopeAllowsPath wlOwnershipRules ["spec", "containers", cName, "mounts", k, field] isPrune = true := by
  rw [scopeAllowsPath, List.any_eq_true]
  refine ⟨{ matchKind := .subtree, prefixPath := ["spec", "containers"], allowDelete := true },
    by simp [wlOwnershipRules], ?_⟩
  have hVR : validScopeRule { matchKind := .subtree, prefixPath := ["spec", "containers"], allowDelete := true } = true := by decide
  have h1 : validSeg "containers" = true := by decide
  have h2 : validSeg "mounts" = true := by decide
  have hDepth : decide (([cName, "mounts", k, field] : List String).length + 2 ≤ maxPathDepth + 1) = true := rfl
  have hPref : pathMatchesPrefix ["spec", "containers"] ["spec", "containers", cName, "mounts", k, field] = true := rfl
  cases isPrune <;>
    simp only [ruleAllowsPath, hVR, isEntranceSpecPath, hDepth, List.all_cons, List.all_nil,
      h1, hc, h2, hk, hf, hPref, Bool.and_true, Bool.not_true, Bool.false_or, Bool.and_false,
      Bool.false_eq_true, ite_false]

private theorem wlScopeAllows_opaque_path {sec : String} {p : List String}
    (hMemRule : { matchKind := .subtree, prefixPath := ["spec", sec], allowDelete := true } ∈ wlOwnershipRules)
    (hVR : validScopeRule { matchKind := .subtree, prefixPath := ["spec", sec], allowDelete := true } = true)
    (hSec : validSeg sec = true)
    (hPref : ∀ seg rest, pathMatchesPrefix ["spec", sec] ("spec" :: sec :: seg :: rest) = true)
    (hNe : (!p.isEmpty) = true)
    (hDepth : decide (p.length + 2 ≤ maxPathDepth + 1) = true)
    (hAll : p.all validSeg = true)
    (isPrune : Bool) :
    scopeAllowsPath wlOwnershipRules ("spec" :: sec :: p) isPrune = true := by
  rw [scopeAllowsPath, List.any_eq_true]
  refine ⟨{ matchKind := .subtree, prefixPath := ["spec", sec], allowDelete := true }, hMemRule, ?_⟩
  cases p with
  | nil => cases hNe
  | cons seg rest =>
    cases isPrune <;>
      simp only [ruleAllowsPath, hVR, isEntranceSpecPath, hDepth, List.all_cons, hSec, hAll,
        hPref seg rest, Bool.and_true, Bool.not_true, Bool.false_or, Bool.and_false,
        Bool.false_eq_true, ite_false]

theorem desiredUnitLeafPaths_isEmpty_false (us : UnitSpec) (hOwn : us.owner.isEmpty = false) :
    (desiredUnitLeafPaths us).isEmpty = false := by
  have hMem : ["spec", "owner"] ∈ desiredUnitLeafPaths us := by
    simp [desiredUnitLeafPaths, hOwn]
  cases h : desiredUnitLeafPaths us with
  | nil => rw [h] at hMem; cases hMem
  | cons _ _ => rfl

theorem desiredUnitLeafPaths_inScope (us : UnitSpec) (isPrune : Bool)
    (hKeys : validSpecMapKeys us.unitTemplate us.refs = true) :
    (desiredUnitLeafPaths us).all (fun p => scopeAllowsPath wlOwnershipRules p isPrune) = true := by
  unfold validSpecMapKeys validOpaqueLeafPaths at hKeys
  simp only [Bool.and_eq_true, List.all_eq_true] at hKeys
  obtain ⟨⟨⟨hContK, hRefK⟩, hDevK⟩, hTopoK⟩ := hKeys
  rw [List.all_eq_true]
  intro p hp
  unfold desiredUnitLeafPaths at hp
  dsimp only at hp
  simp only [List.mem_append] at hp
  rcases hp with (((((((((hOwn | hCont) | hRc) | hRes) | hSg) | hBb) | hBm) | hBr) | hDev) | hTopo) | hRef
  · rw [mem_ite_nil_singleton hOwn]; cases isPrune <;> decide
  · obtain ⟨⟨cName, c⟩, hcmem, hcp⟩ := List.mem_flatMap.mp hCont
    have hck := hContK (cName, c) hcmem
    simp only [Bool.and_eq_true, validContainerMapKeys, List.all_eq_true] at hck
    obtain ⟨hcSeg, hEnvK, hMountK⟩ := hck
    unfold desiredContainerLeafPaths at hcp
    dsimp only at hcp
    simp only [List.mem_append] at hcp
    rcases hcp with (((((hOrd | hImg) | hCmd) | hArgs) | hEnv) | hMount) | hWd
    · simp only [List.mem_singleton] at hOrd; subst hOrd
      exact wlScopeAllows_container_field hcSeg (by decide) isPrune
    · simp only [List.mem_singleton] at hImg; subst hImg
      exact wlScopeAllows_container_field hcSeg (by decide) isPrune
    · rw [mem_ite_nil_singleton hCmd]
      exact wlScopeAllows_container_field hcSeg (by decide) isPrune
    · rw [mem_ite_nil_singleton hArgs]
      exact wlScopeAllows_container_field hcSeg (by decide) isPrune
    · obtain ⟨⟨k, v⟩, hmem, rfl⟩ := List.mem_map.mp hEnv
      exact wlScopeAllows_env_path hcSeg (hEnvK (k, v) hmem) isPrune
    · obtain ⟨⟨k, m⟩, hmem, hmp⟩ := List.mem_flatMap.mp hMount
      have hk := hMountK (k, m) hmem
      unfold desiredMountLeafPaths at hmp
      dsimp only at hmp
      simp only [List.mem_append, List.mem_cons, List.not_mem_nil, or_false] at hmp
      rcases hmp with ((rfl | rfl) | hType) | hOpt
      · exact wlScopeAllows_mount_leaf hcSeg hk (by decide) isPrune
      · exact wlScopeAllows_mount_leaf hcSeg hk (by decide) isPrune
      · rw [mem_ite_singleton hType]; exact wlScopeAllows_mount_leaf hcSeg hk (by decide) isPrune
      · rw [mem_ite_singleton hOpt]; exact wlScopeAllows_mount_leaf hcSeg hk (by decide) isPrune
    · rw [mem_ite_nil_singleton hWd]
      exact wlScopeAllows_container_field hcSeg (by decide) isPrune
  · rw [mem_ite_nil_singleton hRc]; cases isPrune <;> decide
  · rw [mem_ite_nil_singleton hRes]; cases isPrune <;> decide
  · rw [mem_ite_singleton hSg]; cases isPrune <;> decide
  · rw [mem_ite_singleton hBb]; cases isPrune <;> decide
  · rw [mem_ite_singleton hBm]; cases isPrune <;> decide
  · rw [mem_ite_singleton hBr]; cases isPrune <;> decide
  · obtain ⟨⟨lp, v⟩, hmem, rfl⟩ := List.mem_map.mp hDev
    have hdk := hDevK (lp, v) hmem
    exact wlScopeAllows_opaque_path (by simp [wlOwnershipRules]) (by decide) (by decide)
      (fun _ _ => rfl) hdk.1.1 hdk.1.2 (List.all_eq_true.mpr hdk.2) isPrune
  · obtain ⟨⟨lp, v⟩, hmem, rfl⟩ := List.mem_map.mp hTopo
    have htk := hTopoK (lp, v) hmem
    exact wlScopeAllows_opaque_path (by simp [wlOwnershipRules]) (by decide) (by decide)
      (fun _ _ => rfl) htk.1.1 htk.1.2 (List.all_eq_true.mpr htk.2) isPrune
  · obtain ⟨⟨k, v⟩, hmem, rfl⟩ := List.mem_map.mp hRef
    exact wlScopeAllows_ref_path (hRefK (k, v) hmem) isPrune

theorem inScope_wl_unit_apply {tenants : List String} {tenant uName : String} {ds : UnitSpec}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true)
    (hOwn : ds.owner.isEmpty = false)
    (hKeys : validSpecMapKeys ds.unitTemplate ds.refs = true) :
    inScope (workloadControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .spec, verb := .apply,
        leafPaths := desiredUnitLeafPaths ds, statusPaths := [],
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := by decide
  have h3 : isLabel kindUnit = true := by decide
  have h4 : Verb.apply.isRead = false := rfl
  have h5 : (Entrance.spec == Entrance.spec) = true := rfl
  have h6 : (workloadControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .spec, verb := .apply }) = true := rfl
  have h7 : (Verb.apply == Verb.apply) = true := rfl
  have h8 : lookupOwnershipRules (workloadControllerScope tenants).ownershipScopes
      { group := groupWork, kind := kindUnit } = some wlOwnershipRules := rfl
  have h9 : (Verb.apply == Verb.prune) = false := rfl
  have h10 : (Verb.apply != Verb.apply) = false := rfl
  have h11 : (desiredUnitLeafPaths ds).isEmpty = false := desiredUnitLeafPaths_isEmpty_false ds hOwn
  have h12 := desiredUnitLeafPaths_inScope ds false hKeys
  have hVR : wlOwnershipRules.all validScopeRule = true := by decide
  have hTen' : (workloadControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h7, h8, h9, h10, h11, h12,
    hVR, Bool.not_true, Bool.not_false, Bool.or_false, Bool.false_or, Bool.true_or,
    Bool.true_and, Bool.false_eq_true, ite_false, ite_true]

theorem inScope_wl_unit_prune {tenants : List String} {tenant uName : String} {ds : UnitSpec}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true)
    (hKeys : validSpecMapKeys ds.unitTemplate ds.refs = true) :
    inScope (workloadControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .spec, verb := .prune,
        leafPaths := desiredUnitLeafPaths ds, statusPaths := [],
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := by decide
  have h3 : isLabel kindUnit = true := by decide
  have h4 : Verb.prune.isRead = false := rfl
  have h5 : (Entrance.spec == Entrance.spec) = true := rfl
  have h6 : (workloadControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .spec, verb := .prune }) = true := rfl
  have h8 : lookupOwnershipRules (workloadControllerScope tenants).ownershipScopes
      { group := groupWork, kind := kindUnit } = some wlOwnershipRules := rfl
  have h9 : (Verb.prune == Verb.prune) = true := rfl
  have h10 : (Verb.prune != Verb.apply) = true := rfl
  have h11 : wlOwnershipRules.any (fun r => r.allowDelete) = true := rfl
  have hVR : wlOwnershipRules.all validScopeRule = true := by decide
  have h12 := desiredUnitLeafPaths_inScope ds true hKeys
  have hTen' : (workloadControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h8, h9, h10, hVR, h11, h12,
    Bool.not_true, Bool.or_false, Bool.true_or, Bool.or_true,
    Bool.and_true, Bool.false_eq_true, ite_false, ite_true]

theorem inScope_wl_unit_delete {tenants : List String} {tenant uName : String}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true) :
    inScope (workloadControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .spec, verb := .delete,
        leafPaths := [], statusPaths := [],
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := rfl
  have h3 : isLabel kindUnit = true := rfl
  have h4 : Verb.delete.isRead = false := rfl
  have h5 : (Entrance.spec == Entrance.spec) = true := rfl
  have h6 : (workloadControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .spec, verb := .delete }) = true := rfl
  have h7 : (Verb.delete == Verb.apply || Verb.delete == Verb.prune) = false := rfl
  have h8 : (Entrance.spec == Entrance.status) = false := rfl
  have hTen' : (workloadControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h7, h8,
    Bool.not_true, Bool.or_false, Bool.true_and, Bool.false_eq_true, ite_false]

theorem inScope_wl_updateStatus {tenants : List String} {tenant wlName : String}
    {statusPaths : List (List String)}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain wlName = true) :
    inScope (workloadControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindWorkload, name := wlName },
        entrance := .status, verb := .updateStatus,
        leafPaths := [], statusPaths := statusPaths,
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := rfl
  have h3 : isLabel kindWorkload = true := rfl
  have h4 : Verb.updateStatus.isRead = false := rfl
  have h5 : (Entrance.status == Entrance.status) = true := rfl
  have h6 : (workloadControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindWorkload, entrance := .status, verb := .updateStatus }) = true := rfl
  have h7 : (Entrance.status == Entrance.spec && (Verb.updateStatus == Verb.apply || Verb.updateStatus == Verb.prune)) = false := rfl
  have h8 : lookupStatusPrefixes (workloadControllerScope tenants).statusPrefixes
      { group := groupWork, kind := kindWorkload } = [] := rfl
  have h9 : ([] : List (List String)).isEmpty = true := rfl
  have hTen' : (workloadControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h7, h8, h9,
    Bool.not_true, Bool.or_false, Bool.false_eq_true, ite_false, ite_true]

theorem inScope_pl_unit_apply {tenants : List String} {tenant uName : String}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true) :
    inScope (unitPlacementControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .spec, verb := .apply,
        leafPaths := [["spec", "placement", "node"], ["spec", "placement", "epoch"]],
        statusPaths := [], refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := rfl
  have h3 : isLabel kindUnit = true := rfl
  have h4 : Verb.apply.isRead = false := rfl
  have h5 : (Entrance.spec == Entrance.spec) = true := rfl
  have h6 : (unitPlacementControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .spec, verb := .apply }) = true := rfl
  have h7 : (Verb.apply == Verb.apply) = true := rfl
  have h8 : lookupOwnershipRules (unitPlacementControllerScope tenants).ownershipScopes
      { group := groupWork, kind := kindUnit } =
      some [{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] := rfl
  have h9 : (Verb.apply == Verb.prune) = false := rfl
  have h10 : (Verb.apply != Verb.apply) = false := rfl
  have h11 : ([["spec", "placement", "node"], ["spec", "placement", "epoch"]]).isEmpty = false := rfl
  have h12 : ([["spec", "placement", "node"], ["spec", "placement", "epoch"]]).all
      (fun p => scopeAllowsPath [{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] p false) = true := rfl
  have hVR : ([{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] : List ScopeRule).all
      validScopeRule = true := rfl
  have hTen' : (unitPlacementControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h7, h8, h9, h10, h11, h12, hVR,
    Bool.not_true, Bool.not_false, Bool.or_false, Bool.false_or, Bool.true_or,
    Bool.true_and, Bool.false_eq_true, ite_false, ite_true]

theorem inScope_pl_unit_prune {tenants : List String} {tenant uName : String}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true) :
    inScope (unitPlacementControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .spec, verb := .prune,
        leafPaths := [], statusPaths := [],
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := rfl
  have h3 : isLabel kindUnit = true := rfl
  have h4 : Verb.prune.isRead = false := rfl
  have h5 : (Entrance.spec == Entrance.spec) = true := rfl
  have h6 : (unitPlacementControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .spec, verb := .prune }) = true := rfl
  have h8 : lookupOwnershipRules (unitPlacementControllerScope tenants).ownershipScopes
      { group := groupWork, kind := kindUnit } =
      some [{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] := rfl
  have h9 : (Verb.prune == Verb.prune) = true := rfl
  have h10 : (Verb.prune != Verb.apply) = true := rfl
  have h11 : ([{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] : List ScopeRule).any
      (fun r => r.allowDelete) = true := rfl
  have hVR : ([{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] : List ScopeRule).all
      validScopeRule = true := rfl
  have h12 : ([] : List (List String)).all
      (fun p => scopeAllowsPath [{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] p true) = true := rfl
  have hTen' : (unitPlacementControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h8, h9, h10, hVR, h11, h12,
    Bool.not_true, Bool.or_false, Bool.true_or, Bool.or_true,
    Bool.and_true, Bool.false_eq_true, ite_false, ite_true]

theorem mem_dedupLast_mem {α : Type} {l : List (String × α)} {x : String × α}
    (h : x ∈ dedupLast l) : x ∈ l := by
  induction l with
  | nil => cases h
  | cons p rest ih =>
    cases p with
    | mk k v =>
      simp only [dedupLast] at h
      split at h
      · exact List.mem_cons_of_mem _ (ih h)
      · rcases List.mem_cons.mp h with rfl | h'
        · exact List.mem_cons_self
        · exact List.mem_cons_of_mem _ (ih h')

theorem validPlacementLeafPaths_cleaned {us : UnitSpec} {cur : Placement}
    (hValid : validPlacementLeafPaths (some cur) = true) :
    validPlacementLeafPaths (some {
      node := cur.node
      epoch := cur.epoch
      devices := keptDeviceAllocs us cur
      forTopology := if us.deviceTopology.isEmpty then [] else cur.forTopology
    }) = true := by
  unfold validPlacementLeafPaths at hValid ⊢
  rw [Bool.and_eq_true] at hValid ⊢
  obtain ⟨hDev, hTopo⟩ := hValid
  constructor
  · rw [List.all_eq_true] at hDev ⊢
    intro x hx
    have hx' : x ∈ keptDeviceAllocs us cur := mem_dedupLast_mem hx
    unfold keptDeviceAllocs at hx'
    exact hDev x (List.mem_filter.mp hx').1
  · cases hEmpty : us.deviceTopology.isEmpty
    · simp only [Bool.false_eq_true, ite_false]
      exact hTopo
    · simp only [ite_true]
      rfl

theorem inScope_pl_unit_prune_placement {tenants : List String} {tenant uName : String}
    {p : Placement}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true)
    (hPl : validPlacementLeafPaths (some p) = true) :
    inScope (unitPlacementControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .spec, verb := .prune,
        leafPaths := placementLeafPaths p, statusPaths := [],
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := rfl
  have h3 : isLabel kindUnit = true := rfl
  have h4 : Verb.prune.isRead = false := rfl
  have h5 : (Entrance.spec == Entrance.spec) = true := rfl
  have h6 : (unitPlacementControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .spec, verb := .prune }) = true := rfl
  have h8 : lookupOwnershipRules (unitPlacementControllerScope tenants).ownershipScopes
      { group := groupWork, kind := kindUnit } =
      some [{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] := rfl
  have h9 : (Verb.prune == Verb.prune) = true := rfl
  have h10 : (Verb.prune != Verb.apply) = true := rfl
  have h11 : ([{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] : List ScopeRule).any
      (fun r => r.allowDelete) = true := rfl
  have hVR : ([{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] : List ScopeRule).all
      validScopeRule = true := rfl
  have h12 : (placementLeafPaths p).all
      (fun path => scopeAllowsPath [{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] path true) = true := by
    unfold validPlacementLeafPaths at hPl
    rw [Bool.and_eq_true] at hPl
    obtain ⟨hDevAll, hTopoAll⟩ := hPl
    rw [List.all_eq_true] at hDevAll hTopoAll ⊢
    intro path hPath
    unfold placementLeafPaths at hPath
    simp only [List.mem_append] at hPath
    have hRule : ∀ (q : List String),
        isEntranceSpecPath q = true →
        pathMatchesPrefix ["spec", "placement"] q = true →
        scopeAllowsPath [{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] q true = true := by
      intro q hEnt hPfx
      unfold scopeAllowsPath ruleAllowsPath
      have hVR1 : validScopeRule { matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true } = true := rfl
      simp only [List.any_cons, List.any_nil, Bool.or_false, hVR1, hEnt, hPfx,
        Bool.not_true, Bool.or_false, Bool.and_false, Bool.false_eq_true, ite_false]
    have hSegPl : validSeg "placement" = true := rfl
    have hSegDev : validSeg "devices" = true := rfl
    have hSegForNode : validSeg "forNode" = true := rfl
    have hSegForReq : validSeg "forRequest" = true := rfl
    have hSegIds : validSeg "ids" = true := rfl
    have hSegForTopo : validSeg "forTopology" = true := rfl
    rcases hPath with (hFixed | hDevPath) | hTopoPath
    · simp only [List.mem_cons, List.not_mem_nil, or_false] at hFixed
      rcases hFixed with rfl | rfl <;> rfl
    · obtain ⟨⟨k, alloc⟩, hkaMem, hkaPath⟩ := List.mem_flatMap.mp hDevPath
      have hkaOk := hDevAll (k, alloc) hkaMem
      dsimp only at hkaOk
      rw [Bool.and_eq_true] at hkaOk
      obtain ⟨hSegK, hReqAll⟩ := hkaOk
      rw [List.all_eq_true] at hReqAll
      unfold placementDeviceLeafPaths at hkaPath
      simp only [List.mem_append, List.mem_singleton] at hkaPath
      rcases hkaPath with (rfl | hReqPath) | rfl
      · apply hRule
        · unfold isEntranceSpecPath
          simp only [List.length_cons, List.length_nil, List.all_cons, List.all_nil,
            hSegPl, hSegDev, hSegK, hSegForNode, Bool.and_true]
          rfl
        · rfl
      · obtain ⟨⟨rp, rv⟩, hrpMem, rfl⟩ := List.mem_map.mp hReqPath
        have hrpOk := hReqAll (rp, rv) hrpMem
        dsimp only at hrpOk
        rw [Bool.and_eq_true, Bool.and_eq_true] at hrpOk
        obtain ⟨⟨_, hLen⟩, hSegRp⟩ := hrpOk
        have hLenNat : rp.length + 5 ≤ maxPathDepth + 1 := of_decide_eq_true hLen
        apply hRule
        · unfold isEntranceSpecPath
          simp only [List.length_cons, List.all_cons, hSegPl, hSegDev, hSegK, hSegForReq, hSegRp,
            Bool.and_true, decide_eq_true_eq]
          omega
        · rfl
      · apply hRule
        · unfold isEntranceSpecPath
          simp only [List.length_cons, List.length_nil, List.all_cons, List.all_nil,
            hSegPl, hSegDev, hSegK, hSegIds, Bool.and_true]
          rfl
        · rfl
    · obtain ⟨⟨tp, tv⟩, htpMem, rfl⟩ := List.mem_map.mp hTopoPath
      have htpOk := hTopoAll (tp, tv) htpMem
      dsimp only at htpOk
      rw [Bool.and_eq_true, Bool.and_eq_true] at htpOk
      obtain ⟨⟨_, hLen⟩, hSegTp⟩ := htpOk
      have hLenNat : tp.length + 3 ≤ maxPathDepth + 1 := of_decide_eq_true hLen
      apply hRule
      · unfold isEntranceSpecPath
        simp only [List.length_cons, List.all_cons, hSegPl, hSegForTopo, hSegTp,
          Bool.and_true, decide_eq_true_eq]
        omega
      · rfl
  have hTen' : (unitPlacementControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h8, h9, h10, hVR, h11, h12,
    Bool.not_true, Bool.or_false, Bool.true_or, Bool.or_true,
    Bool.and_true, Bool.false_eq_true, ite_false, ite_true]

theorem inScope_pl_patchStatus {tenants : List String} {tenant uName : String}
    {statusPaths : List (List String)}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true)
    (hNonEmpty : statusPaths.isEmpty = false)
    (hAllMatch : statusPaths.all
      (fun sp => matchesAnyPrefix sp [["status", "condition", "Scheduled"], ["status", "condition", "Evicted"]]) = true) :
    inScope (unitPlacementControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .status, verb := .patchStatus,
        leafPaths := [], statusPaths := statusPaths,
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := rfl
  have h3 : isLabel kindUnit = true := rfl
  have h4 : Verb.patchStatus.isRead = false := rfl
  have h5 : (Entrance.status == Entrance.status) = true := rfl
  have h6 : (unitPlacementControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .status, verb := .patchStatus }) = true := rfl
  have h7 : (Entrance.status == Entrance.spec && (Verb.patchStatus == Verb.apply || Verb.patchStatus == Verb.prune)) = false := rfl
  have h8 : lookupStatusPrefixes (unitPlacementControllerScope tenants).statusPrefixes
      { group := groupWork, kind := kindUnit } =
      [["status", "condition", "Scheduled"], ["status", "condition", "Evicted"]] := rfl
  have h9 : ([["status", "condition", "Scheduled"], ["status", "condition", "Evicted"]]).isEmpty = false := rfl
  have hTen' : (unitPlacementControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h7, h8, h9, hNonEmpty, hAllMatch,
    Bool.not_true, Bool.not_false, Bool.or_false,
    Bool.true_and, Bool.false_eq_true, ite_false, ite_true]

private theorem collectOwnedUnits_subdomains (wlName : String) (units : List UnitItem)
    (hUnits : ∀ u, u ∈ units → isSubdomain u.name = true) :
    ∀ u, u ∈ collectOwnedUnits wlName units → isSubdomain u.name = true := by
  intro u huOwn
  have huInDedup : u ∈ units.foldl (fun acc x =>
      if x.spec.owner == [qualifiedWorkload, wlName] then putUnitByName x acc else acc) [] :=
    mem_sortUnitsByName.mp huOwn
  have hAux : ∀ (l acc : List UnitItem),
      (∀ x, x ∈ acc → isSubdomain x.name = true) →
      (∀ x, x ∈ l → isSubdomain x.name = true) →
      ∀ x, x ∈ l.foldl (fun a y =>
        if y.spec.owner == [qualifiedWorkload, wlName] then putUnitByName y a else a) acc →
        isSubdomain x.name = true := by
    intro l
    induction l with
    | nil => intro acc hAcc _ x hx; exact hAcc x hx
    | cons y ys ih =>
      intro acc hAcc hL x hx
      simp only [List.foldl_cons] at hx
      cases hO : (y.spec.owner == [qualifiedWorkload, wlName])
      · simp only [hO, Bool.false_eq_true, ite_false] at hx
        exact ih acc hAcc (fun z hz => hL z (List.mem_cons_of_mem y hz)) x hx
      · simp only [hO, ite_true] at hx
        apply ih (putUnitByName y acc) _ (fun z hz => hL z (List.mem_cons_of_mem y hz)) x hx
        intro z hz
        have hPut : ∀ (a : List UnitItem),
            (∀ w, w ∈ a → isSubdomain w.name = true) →
            isSubdomain y.name = true →
            ∀ w, w ∈ putUnitByName y a → isSubdomain w.name = true := by
          intro a
          induction a with
          | nil =>
            intro _ hy w hw
            simp only [putUnitByName, List.mem_singleton] at hw
            subst hw; exact hy
          | cons b bs ihA =>
            intro hA hy w hw
            simp only [putUnitByName] at hw
            cases hby : (b.name == y.name)
            · simp only [hby, Bool.false_eq_true, ite_false] at hw
              rcases List.mem_cons.mp hw with rfl | hw'
              · exact hA w List.mem_cons_self
              · exact ihA (fun v hv => hA v (List.mem_cons_of_mem b hv)) hy w hw'
            · simp only [hby, ite_true] at hw
              rcases List.mem_cons.mp hw with rfl | hw'
              · exact hy
              · exact hA w (List.mem_cons_of_mem b hw')
        exact hPut acc hAcc (hL y List.mem_cons_self) z hz
  exact hAux units [] (fun _ h => by cases h) hUnits u huInDedup

theorem reconcileWorkload_inScope {snap : WorkloadSnapshot} {tenants : List String}
    {acts : List Action}
    (hTen : snap.tenant ∈ tenants)
    (hKeys : validSpecMapKeys snap.workload.spec.template snap.workload.spec.refs = true)
    (hChild : ∀ i, i ∈ List.range snap.workload.spec.replicas →
      isSubdomain (unitName snap.workload.name i) = true)
    (hUnits : ∀ u, u ∈ snap.units → isSubdomain u.name = true)
    (hRec : reconcileWorkload snap = .ok acts) :
    ∀ act, act ∈ acts → inScope (workloadControllerScope tenants) act.toRequest = true := by
  unfold reconcileWorkload at hRec
  cases hLab : isLabel snap.tenant
  · simp only [hLab, Bool.not_false, ite_true] at hRec; cases hRec
  · simp only [hLab, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
    cases hSub : isSubdomain snap.workload.name
    · simp only [hSub, Bool.not_false, ite_true] at hRec; cases hRec
    · simp only [hSub, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
      cases hVT : validUnitTemplate snap.workload.spec.template
      · simp only [hVT, Bool.not_false, ite_true] at hRec; cases hRec
      · simp only [hVT, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
        cases hRec
        have hTenAny : tenants.any (fun t => t == snap.tenant) = true :=
          List.any_eq_true.mpr ⟨snap.tenant, hTen, beq_self_eq_true _⟩
        intro act hAct
        simp only [List.mem_append] at hAct
        rcases hAct with (hU | hD) | hS
        · obtain ⟨i, hiRange, hiAct⟩ := (mem_filterMap_iff _ _ _).mp hU
          have hSubChild := hChild i hiRange
          unfold wlUnitAction at hiAct
          dsimp only at hiAct
          cases hFind : findUnit (collectOwnedUnits snap.workload.name snap.units)
              (unitName snap.workload.name i) with
          | none =>
            rw [hFind] at hiAct
            cases hiAct
            exact inScope_wl_unit_apply hLab hTenAny hSubChild rfl hKeys
          | some existing =>
            rw [hFind] at hiAct
            cases hMatch : unitOwnedSpecMatches
                (unitSpecFromTemplate [qualifiedWorkload, snap.workload.name]
                  snap.workload.spec.template snap.workload.spec.refs none) existing.spec with
            | true => simp only [hMatch, Bool.not_true, Bool.false_eq_true, ite_false] at hiAct; cases hiAct
            | false =>
              simp only [hMatch, Bool.not_false, ite_true] at hiAct
              cases hRet : hasRetiredUnitOwnedFields
                  (unitSpecFromTemplate [qualifiedWorkload, snap.workload.name]
                    snap.workload.spec.template snap.workload.spec.refs none) existing.spec
              · simp only [hRet, Bool.false_eq_true, ite_false] at hiAct; cases hiAct
                exact inScope_wl_unit_apply hLab hTenAny hSubChild rfl hKeys
              · simp only [hRet, ite_true] at hiAct; cases hiAct
                exact inScope_wl_unit_prune hLab hTenAny hSubChild hKeys
        · obtain ⟨u, huOwn, huAct⟩ := (mem_filterMap_iff _ _ _).mp hD
          cases hIn : ((List.range snap.workload.spec.replicas).map (unitName snap.workload.name)).any
              (fun n => n == u.name)
          · simp only [hIn, Bool.false_eq_true, ite_false] at huAct; cases huAct
            exact inScope_wl_unit_delete hLab hTenAny
              (collectOwnedUnits_subdomains snap.workload.name snap.units hUnits u huOwn)
          · simp only [hIn, ite_true] at huAct; cases huAct
        · unfold wlStatusActs at hS
          dsimp only at hS
          cases hNeed : (!snap.workload.hasStatus ||
              !workloadStatusMatches (wlDesiredStatus snap.workload
                (collectOwnedUnits snap.workload.name snap.units)
                (!(wlUnitActs snap.tenant snap.workload (collectOwnedUnits snap.workload.name snap.units)).isEmpty ||
                 !(wlDeleteActs snap.tenant snap.workload (collectOwnedUnits snap.workload.name snap.units)).isEmpty))
                snap.workload.status)
          · simp only [hNeed, Bool.false_eq_true, ite_false] at hS; cases hS
          · simp only [hNeed, ite_true, List.mem_singleton] at hS
            subst hS
            exact inScope_wl_updateStatus hLab hTenAny hSub

theorem reconcileWorkload_snapWellFormed_inScope {cfg : ClusterConfig}
    {r1 r2 : Nat} {snapWl snapUnits : StoreSnap} {acts : List Action}
    (hWf1 : StoreSnapWellFormed cfg r1 snapWl)
    (hWf2 : StoreSnapWellFormed cfg r2 snapUnits)
    (hRec : reconcileWorkload { tenant := cfg.tenant, workload := snapWl.workload, units := snapUnits.units } = .ok acts) :
    ∀ act, act ∈ acts → inScope (workloadControllerScope [cfg.tenant]) act.toRequest = true := by
  apply reconcileWorkload_inScope
    (snap := { tenant := cfg.tenant, workload := snapWl.workload, units := snapUnits.units })
    (tenants := [cfg.tenant])
  · exact List.mem_cons_self
  · exact hWf1.2.2.2.1.2.2
  · intro i hi
    have hlt : i < snapWl.workload.spec.replicas := List.mem_range.mp hi
    have hRep : snapWl.workload.spec.replicas ≤ maxWorkloadReplicas := hWf1.2.2.2.1.1
    rw [hWf1.1]
    exact unitName_isSubdomain cfg.validName cfg.validNameLen (by omega)
  · intro u hu
    exact (hWf2.2.2.2.2.2 u hu).2.2.2.2.2
  · exact hRec

theorem reconcilePlacement_inScope {snap : PlacementSnapshot} {tenants : List String}
    {acts : List Action}
    (hTen : snap.tenant ∈ tenants)
    (hPlValid : validPlacementLeafPaths snap.unit.spec.placement = true)
    (hRec : reconcilePlacement snap = .ok acts) :
    ∀ act, act ∈ acts → inScope (unitPlacementControllerScope tenants) act.toRequest = true := by
  unfold reconcilePlacement at hRec
  cases hLab : isLabel snap.tenant
  · simp only [hLab, Bool.not_false, ite_true] at hRec; cases hRec
  · simp only [hLab, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
    cases hSub : isSubdomain snap.unit.name
    · simp only [hSub, Bool.not_false, ite_true] at hRec; cases hRec
    · simp only [hSub, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
      cases hRec
      have hTenAny : tenants.any (fun t => t == snap.tenant) = true :=
        List.any_eq_true.mpr ⟨snap.tenant, hTen, beq_self_eq_true _⟩
      intro act hAct
      simp only [List.mem_append] at hAct
      rcases hAct with hSpec | hStat
      · unfold plPlan at hSpec
        cases hPl : snap.unit.spec.placement with
        | none =>
          simp only [hPl] at hSpec
          cases hDev : (!snap.unit.spec.devices.isEmpty) with
          | true => simp only [hDev, ite_true] at hSpec; cases hSpec
          | false =>
            simp only [hDev, Bool.false_eq_true, ite_false] at hSpec
            cases hSel : selectPlacementNode snap.nodes with
            | none => simp only [hSel] at hSpec; cases hSpec
            | some target =>
              simp only [hSel, List.mem_singleton] at hSpec
              subst hSpec
              exact inScope_pl_unit_apply hLab hTenAny hSub
        | some cur =>
          rw [hPl] at hPlValid
          simp only [hPl] at hSpec
          cases hEv : shouldEvictPlacement cur.node snap.nodes with
          | false =>
            simp only [hEv, Bool.false_eq_true, ite_false] at hSpec
            cases hD2 : (!snap.unit.spec.devices.isEmpty && !deviceAllocationCurrent snap.unit.spec cur) with
            | true =>
              simp only [hD2, ite_true, List.mem_singleton] at hSpec
              subst hSpec
              exact inScope_pl_unit_prune hLab hTenAny hSub
            | false =>
              simp only [hD2, Bool.false_eq_true, ite_false] at hSpec
              cases hD3 : (hasOrphanDeviceAlloc snap.unit.spec cur || hasStalePlacementTopology snap.unit.spec cur) with
              | true =>
                simp only [hD3, ite_true, List.mem_singleton] at hSpec
                subst hSpec
                exact inScope_pl_unit_prune_placement hLab hTenAny hSub
                  (validPlacementLeafPaths_cleaned hPlValid)
              | false =>
                simp only [hD3, Bool.false_eq_true, ite_false] at hSpec
                cases hSpec
          | true =>
            simp only [hEv, ite_true] at hSpec
            cases hDev : (!snap.unit.spec.devices.isEmpty) with
            | true =>
              simp only [hDev, ite_true, List.mem_singleton] at hSpec
              subst hSpec
              exact inScope_pl_unit_prune hLab hTenAny hSub
            | false =>
              simp only [hDev, Bool.false_eq_true, ite_false] at hSpec
              cases hCurDev : (!cur.devices.isEmpty) with
              | true =>
                simp only [hCurDev, ite_true, List.mem_singleton] at hSpec
                subst hSpec
                exact inScope_pl_unit_prune hLab hTenAny hSub
              | false =>
                simp only [hCurDev, Bool.false_eq_true, ite_false] at hSpec
                cases hSel : selectPlacementNode snap.nodes with
                | none =>
                  simp only [hSel, List.mem_singleton] at hSpec
                  subst hSpec
                  exact inScope_pl_unit_prune hLab hTenAny hSub
                | some nextNode =>
                  simp only [hSel, List.mem_singleton] at hSpec
                  subst hSpec
                  exact inScope_pl_unit_apply hLab hTenAny hSub
      · cases hEmpty : (plStatusOps snap.unit (plPlan snap.tenant snap.unit snap.nodes).2.1
            (plPlan snap.tenant snap.unit snap.nodes).2.2).isEmpty
        · simp only [hEmpty, Bool.false_eq_true, ite_false, List.mem_singleton] at hStat
          subst hStat
          have hMapNotEmpty : ((plStatusOps snap.unit (plPlan snap.tenant snap.unit snap.nodes).2.1
              (plPlan snap.tenant snap.unit snap.nodes).2.2).map (fun (c, _) => ["status", "condition", c])).isEmpty = false := by
            cases hOps : plStatusOps snap.unit (plPlan snap.tenant snap.unit snap.nodes).2.1
                (plPlan snap.tenant snap.unit snap.nodes).2.2
            · rw [hOps] at hEmpty; cases hEmpty
            · rfl
          have hAllMatch : ((plStatusOps snap.unit (plPlan snap.tenant snap.unit snap.nodes).2.1
              (plPlan snap.tenant snap.unit snap.nodes).2.2).map (fun (c, _) => ["status", "condition", c])).all
              (fun sp => matchesAnyPrefix sp [["status", "condition", "Scheduled"], ["status", "condition", "Evicted"]]) = true := by
            rw [List.all_eq_true]
            intro sp hsp
            obtain ⟨⟨k, c⟩, hkc, rfl⟩ := List.mem_map.mp hsp
            unfold plStatusOps at hkc
            simp only [List.mem_append] at hkc
            rcases hkc with hS | hE
            · cases hcm : conditionMatches snap.unit.status.conditions "Scheduled"
                  (plPlan snap.tenant snap.unit snap.nodes).2.1
              · simp only [hcm, Bool.not_false, ite_true, List.mem_singleton] at hS
                cases hS; rfl
              · simp only [hcm, Bool.not_true, Bool.false_eq_true, ite_false] at hS; cases hS
            · cases hwe : (plPlan snap.tenant snap.unit snap.nodes).2.2 with
              | none => simp only [hwe] at hE; cases hE
              | some we =>
                simp only [hwe] at hE
                cases hcm : conditionMatches snap.unit.status.conditions "Evicted" we
                · simp only [hcm, Bool.not_false, ite_true, List.mem_singleton] at hE
                  cases hE; rfl
                · simp only [hcm, Bool.not_true, Bool.false_eq_true, ite_false] at hE; cases hE
          exact inScope_pl_patchStatus hLab hTenAny hSub hMapNotEmpty hAllMatch
        · simp only [hEmpty, ite_true] at hStat; cases hStat

theorem reconcile_workload_in_scope_proof (cfg : ClusterConfig) (s : ClusterState)
    (acts : List Action)
    (hWf : StoreWellFormed cfg s)
    (hRec : reconcileWorkload (storeWlSnap s) = .ok acts) :
    ∀ act, act ∈ acts →
      inScope (workloadControllerScope [cfg.tenant]) act.toRequest = true := by
  have hSnapEq : storeWlSnap s =
      { tenant := cfg.tenant, workload := (currentStoreSnap s).workload, units := (currentStoreSnap s).units } := by
    unfold storeWlSnap currentStoreSnap
    rw [hWf.1]
  rw [hSnapEq] at hRec
  exact reconcileWorkload_snapWellFormed_inScope hWf.2 hWf.2 hRec

theorem reconcilePlacement_validPlacementLeafPaths {snap : PlacementSnapshot}
    {acts : List Action}
    (hPlValid : validPlacementLeafPaths snap.unit.spec.placement = true)
    (hRec : reconcilePlacement snap = .ok acts) :
    ∀ act, act ∈ acts → validPlacementLeafPaths act.placement = true := by
  unfold reconcilePlacement at hRec
  cases hLab : isLabel snap.tenant
  · simp only [hLab, Bool.not_false, ite_true] at hRec; cases hRec
  · simp only [hLab, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
    cases hSub : isSubdomain snap.unit.name
    · simp only [hSub, Bool.not_false, ite_true] at hRec; cases hRec
    · simp only [hSub, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
      cases hRec
      intro act hAct
      simp only [List.mem_append] at hAct
      rcases hAct with hSpec | hStat
      · unfold plPlan at hSpec
        cases hPl : snap.unit.spec.placement with
        | none =>
          simp only [hPl] at hSpec
          cases hDev : (!snap.unit.spec.devices.isEmpty) with
          | true => simp only [hDev, ite_true] at hSpec; cases hSpec
          | false =>
            simp only [hDev, Bool.false_eq_true, ite_false] at hSpec
            cases hSel : selectPlacementNode snap.nodes with
            | none => simp only [hSel] at hSpec; cases hSpec
            | some target =>
              simp only [hSel, List.mem_singleton] at hSpec
              subst hSpec; rfl
        | some cur =>
          rw [hPl] at hPlValid
          simp only [hPl] at hSpec
          cases hEv : shouldEvictPlacement cur.node snap.nodes with
          | false =>
            simp only [hEv, Bool.false_eq_true, ite_false] at hSpec
            cases hD2 : (!snap.unit.spec.devices.isEmpty && !deviceAllocationCurrent snap.unit.spec cur) with
            | true =>
              simp only [hD2, ite_true, List.mem_singleton] at hSpec
              subst hSpec; rfl
            | false =>
              simp only [hD2, Bool.false_eq_true, ite_false] at hSpec
              cases hD3 : (hasOrphanDeviceAlloc snap.unit.spec cur || hasStalePlacementTopology snap.unit.spec cur) with
              | true =>
                simp only [hD3, ite_true, List.mem_singleton] at hSpec
                subst hSpec
                exact validPlacementLeafPaths_cleaned hPlValid
              | false =>
                simp only [hD3, Bool.false_eq_true, ite_false] at hSpec
                cases hSpec
          | true =>
            simp only [hEv, ite_true] at hSpec
            cases hDev : (!snap.unit.spec.devices.isEmpty) with
            | true =>
              simp only [hDev, ite_true, List.mem_singleton] at hSpec
              subst hSpec; rfl
            | false =>
              simp only [hDev, Bool.false_eq_true, ite_false] at hSpec
              cases hCurDev : (!cur.devices.isEmpty) with
              | true =>
                simp only [hCurDev, ite_true, List.mem_singleton] at hSpec
                subst hSpec; rfl
              | false =>
                simp only [hCurDev, Bool.false_eq_true, ite_false] at hSpec
                cases hSel : selectPlacementNode snap.nodes with
                | none =>
                  simp only [hSel, List.mem_singleton] at hSpec
                  subst hSpec; rfl
                | some nextNode =>
                  simp only [hSel, List.mem_singleton] at hSpec
                  subst hSpec; rfl
      · cases hEmpty : (plStatusOps snap.unit (plPlan snap.tenant snap.unit snap.nodes).2.1
            (plPlan snap.tenant snap.unit snap.nodes).2.2).isEmpty
        · simp only [hEmpty, Bool.false_eq_true, ite_false, List.mem_singleton] at hStat
          subst hStat; rfl
        · simp only [hEmpty, ite_true] at hStat; cases hStat

theorem reconcile_placement_in_scope_proof (cfg : ClusterConfig) (s : ClusterState)
    (u : UnitItem) (acts : List Action)
    (hWf : StoreWellFormed cfg s)
    (hMem : u ∈ s.units)
    (hRec : reconcilePlacement { tenant := s.tenant, unit := u, nodes := s.nodes } = .ok acts) :
    ∀ act, act ∈ acts →
      inScope (unitPlacementControllerScope [cfg.tenant]) act.toRequest = true :=
  reconcilePlacement_inScope (by rw [hWf.1]; exact List.mem_cons_self)
    (hWf.2.2.2.2.2.2 u hMem).2.2.2.2.1 hRec

private theorem wlWritePerm_apply_unit {tenants : List String} {g k : String}
    (h : (workloadControllerScope tenants).writes.any
      (fun w => w == { group := g, kind := k, entrance := .spec, verb := .apply }) = true) :
    g = groupWork ∧ k = kindUnit := by
  rw [List.any_eq_true] at h
  obtain ⟨w, hwMem, hwEq⟩ := h
  have hEq := beq_iff_eq.mp hwEq
  unfold workloadControllerScope at hwMem
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hwMem
  rcases hwMem with rfl | rfl | rfl | rfl | rfl <;> cases hEq
  exact ⟨rfl, rfl⟩

private theorem wlWritePerm_prune_unit {tenants : List String} {g k : String}
    (h : (workloadControllerScope tenants).writes.any
      (fun w => w == { group := g, kind := k, entrance := .spec, verb := .prune }) = true) :
    g = groupWork ∧ k = kindUnit := by
  rw [List.any_eq_true] at h
  obtain ⟨w, hwMem, hwEq⟩ := h
  have hEq := beq_iff_eq.mp hwEq
  unfold workloadControllerScope at hwMem
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hwMem
  rcases hwMem with rfl | rfl | rfl | rfl | rfl <;> cases hEq
  exact ⟨rfl, rfl⟩

private theorem wlInScope_extract_apply_or_prune {tenants : List String} {act : Action}
    (hKind : act.kind = .apply ∨ act.kind = .prune)
    (hIn : inScope (workloadControllerScope tenants) act.toRequest = true) :
    isLabel act.tenant = true ∧
    tenants.any (fun t => t == act.tenant) = true ∧
    act.object.group = groupWork ∧
    act.object.kind = kindUnit ∧
    isSubdomain act.object.name = true := by
  have hSys : ("" != "") = false := rfl
  rcases hKind with hk | hk
  · unfold inScope Action.toRequest at hIn
    simp only [hk, hSys, Bool.false_eq_true, ite_false] at hIn
    split at hIn
    · cases hIn
    · rename_i hTenNot
      have hLab : isLabel act.tenant = true := by
        cases hl : isLabel act.tenant
        · exfalso; apply hTenNot; simp [hl]
        · rfl
      have hTenAny : tenants.any (fun t => t == act.tenant) = true := by
        cases ht : tenants.any (fun t => t == act.tenant)
        · exfalso; apply hTenNot; simp [workloadControllerScope, ht]
        · rfl
      split at hIn
      · cases hIn
      · simp only [Verb.isRead, Bool.false_eq_true, ite_false] at hIn
        split at hIn
        · cases hIn
        · rename_i hSubNot
          have hSub : isSubdomain act.object.name = true := by
            cases hs : isSubdomain act.object.name
            · exfalso; apply hSubNot; simp [hs]
            · rfl
          split at hIn
          · cases hIn
          · rename_i hPermNot
            let perm : WritePerm := { group := act.object.group, kind := act.object.kind, entrance := .spec, verb := .apply }
            have hPerm : (workloadControllerScope tenants).writes.any (fun w => w == perm) = true := by
              cases hp : (workloadControllerScope tenants).writes.any (fun w => w == perm)
              · exfalso; apply hPermNot; simp [perm, hp]
              · rfl
            obtain ⟨hg, hkd⟩ := wlWritePerm_apply_unit hPerm
            exact ⟨hLab, hTenAny, hg, hkd, hSub⟩
  · unfold inScope Action.toRequest at hIn
    simp only [hk, hSys, Bool.false_eq_true, ite_false] at hIn
    split at hIn
    · cases hIn
    · rename_i hTenNot
      have hLab : isLabel act.tenant = true := by
        cases hl : isLabel act.tenant
        · exfalso; apply hTenNot; simp [hl]
        · rfl
      have hTenAny : tenants.any (fun t => t == act.tenant) = true := by
        cases ht : tenants.any (fun t => t == act.tenant)
        · exfalso; apply hTenNot; simp [workloadControllerScope, ht]
        · rfl
      split at hIn
      · cases hIn
      · simp only [Verb.isRead, Bool.false_eq_true, ite_false] at hIn
        split at hIn
        · cases hIn
        · rename_i hSubNot
          have hSub : isSubdomain act.object.name = true := by
            cases hs : isSubdomain act.object.name
            · exfalso; apply hSubNot; simp [hs]
            · rfl
          split at hIn
          · cases hIn
          · rename_i hPermNot
            let perm : WritePerm := { group := act.object.group, kind := act.object.kind, entrance := .spec, verb := .prune }
            have hPerm : (workloadControllerScope tenants).writes.any (fun w => w == perm) = true := by
              cases hp : (workloadControllerScope tenants).writes.any (fun w => w == perm)
              · exfalso; apply hPermNot; simp [perm, hp]
              · rfl
            obtain ⟨hg, hkd⟩ := wlWritePerm_prune_unit hPerm
            exact ⟨hLab, hTenAny, hg, hkd, hSub⟩

theorem wlRecomputeAction_inScope {tenants : List String} {tenant : String} {wl : WorkloadItem}
    {act act' : Action} {s : ClusterState}
    (hIn : inScope (workloadControllerScope tenants) act.toRequest = true)
    (hTen : act.tenant = tenant)
    (hKeys : validSpecMapKeys wl.spec.template wl.spec.refs = true)
    (hRecomp : wlRecomputeAction tenant wl act s = some act') :
    inScope (workloadControllerScope tenants) act'.toRequest = true := by
  unfold wlRecomputeAction at hRecomp
  dsimp only at hRecomp
  cases hk : act.kind <;> simp only [hk] at hRecomp
  · obtain ⟨hLab, hTenAny, hg, hkd, hSub⟩ := wlInScope_extract_apply_or_prune (Or.inl hk) hIn
    rw [hTen] at hLab hTenAny
    have hObjEq : act.object = { group := groupWork, kind := kindUnit, name := act.object.name } := by
      cases ho : act.object with
      | mk g k n =>
        simp only [ho] at hg hkd
        subst hg; subst hkd; rfl
    cases hFind : findUnit s.units act.object.name with
    | none =>
      simp only [hFind] at hRecomp; cases hRecomp
      unfold Action.toRequest
      dsimp only
      rw [hObjEq]
      exact inScope_wl_unit_apply hLab hTenAny hSub rfl hKeys
    | some cur =>
      simp only [hFind] at hRecomp
      split at hRecomp
      · cases hRecomp
      · cases hRecomp
        unfold Action.toRequest
        dsimp only
        rw [hObjEq]
        exact inScope_wl_unit_apply hLab hTenAny hSub rfl hKeys
  · obtain ⟨hLab, hTenAny, hg, hkd, hSub⟩ := wlInScope_extract_apply_or_prune (Or.inr hk) hIn
    rw [hTen] at hLab hTenAny
    have hObjEq : act.object = { group := groupWork, kind := kindUnit, name := act.object.name } := by
      cases ho : act.object with
      | mk g k n =>
        simp only [ho] at hg hkd
        subst hg; subst hkd; rfl
    cases hFind : findUnit s.units act.object.name with
    | none => simp only [hFind] at hRecomp; cases hRecomp
    | some cur =>
      simp only [hFind] at hRecomp
      split at hRecomp
      · cases hRecomp
      · cases hRecomp
        unfold Action.toRequest
        dsimp only
        rw [hObjEq]
        exact inScope_wl_unit_prune hLab hTenAny hSub hKeys
  · cases hFind : findUnit s.units act.object.name with
    | none => simp only [hFind] at hRecomp; cases hRecomp
    | some cur =>
      simp only [hFind] at hRecomp
      split at hRecomp
      · cases hRecomp
        unfold Action.toRequest at hIn ⊢
        simp only [hk] at hIn
        exact hIn
      · cases hRecomp
  · split at hRecomp
    · cases hRecomp
    · cases hSt : act.workloadStatus with
      | none => simp only [hSt] at hRecomp; cases hRecomp
      | some st =>
        simp only [hSt] at hRecomp
        split at hRecomp
        · cases hRecomp
        · cases hRecomp
          unfold Action.toRequest at hIn ⊢
          simp only [hk] at hIn
          exact hIn
  · cases hRecomp

/-! ### Section 6: ADR 0067 `Store.txn` Correspondence Lemmas -/

def StoreCommitsBounded (st : Nayutar.Store.Store) : Prop :=
  ∀ c ∈ st.commits, c.rev ≤ st.rev

private theorem foldl_commits_le_succ
    {f : Option Nayutar.Store.KV → Nayutar.Store.Commit → Option Nayutar.Store.KV}
    (r : Nayutar.Store.Rev) : ∀ (cs : List Nayutar.Store.Commit) (acc : Option Nayutar.Store.KV),
    (∀ c ∈ cs, c.rev ≤ r) →
    cs.foldl (fun a c => if c.rev ≤ r + 1 then f a c else a) acc =
    cs.foldl (fun a c => if c.rev ≤ r then f a c else a) acc
  | [], _, _ => rfl
  | c :: rest, acc, hle => by
    have hc : c.rev ≤ r := hle c List.mem_cons_self
    have hc1 : c.rev ≤ r + 1 := Nat.le_succ_of_le hc
    simp only [List.foldl_cons, hc, hc1, ↓reduceIte]
    exact foldl_commits_le_succ r rest (f acc c) (fun c' hm => hle c' (List.mem_cons_of_mem c hm))

private theorem store_find_append_put1 (st : Nayutar.Store.Store) (k val key : String)
    (hBound : StoreCommitsBounded st) :
    let st' : Nayutar.Store.Store :=
      { st with rev := st.rev + 1, commits := st.commits ++ [{ rev := st.rev + 1, writes := [.put k val] }] }
    st'.find? st'.rev key =
      if k = key then some { key := k, value := val, modRev := st.rev + 1 }
      else st.find? st.rev key := by
  dsimp only
  unfold Nayutar.Store.Store.find?
  rw [List.foldl_append, foldl_commits_le_succ st.rev st.commits none hBound]
  simp only [List.foldl_cons, List.foldl_nil, Nat.le_refl, ↓reduceIte]
  rfl

private theorem store_find_append_del1 (st : Nayutar.Store.Store) (k key : String)
    (hBound : StoreCommitsBounded st) :
    let st' : Nayutar.Store.Store :=
      { st with rev := st.rev + 1, commits := st.commits ++ [{ rev := st.rev + 1, writes := [.delete k] }] }
    st'.find? st'.rev key =
      if k = key then none else st.find? st.rev key := by
  dsimp only
  unfold Nayutar.Store.Store.find?
  rw [List.foldl_append, foldl_commits_le_succ st.rev st.commits none hBound]
  simp only [List.foldl_cons, List.foldl_nil, Nat.le_refl, ↓reduceIte]
  rfl

private theorem storeCommitsBounded_append (st : Nayutar.Store.Store) (ws : List Nayutar.Store.Write)
    (hBound : StoreCommitsBounded st) :
    StoreCommitsBounded
      { st with rev := st.rev + 1, commits := st.commits ++ [{ rev := st.rev + 1, writes := ws }] } := by
  intro c hc
  simp only [List.mem_append, List.mem_singleton] at hc
  rcases hc with hOld | rfl
  · exact Nat.le_succ_of_le (hBound c hOld)
  · exact Nat.le_refl _

private theorem beq_empty_false {k : String} (hk : k ≠ "") : (k == "") = false := by
  cases h : (k == "")
  · rfl
  · exact False.elim (hk (beq_iff_eq.mp h))

theorem esr_create_rev_matches_store_txn (st : Nayutar.Store.Store) (k val : String)
    (hk : k ≠ "")
    (hBound : StoreCommitsBounded st)
    (hAbsent : st.modRev k = 0) :
    ∃ st' : Nayutar.Store.Store,
      st.txn [{ key := k, op := .eq, modRev := 0 }] [.put k val] = (.ok (true, st.rev + 1), st') ∧
      st'.rev = st.rev + 1 ∧
      st'.modRev k = st.rev + 1 ∧
      (∀ k', k' ≠ k → st'.modRev k' = st.modRev k') ∧
      StoreCommitsBounded st' := by
  let st' : Nayutar.Store.Store :=
    { st with rev := st.rev + 1, commits := st.commits ++ [{ rev := st.rev + 1, writes := [.put k val] }] }
  refine ⟨st', ?_, rfl, ?_, ?_, storeCommitsBounded_append st [.put k val] hBound⟩
  · have hke : (k == "") = false := beq_empty_false hk
    unfold Nayutar.Store.Store.txn
    split
    · rename_i hInv
      simp only [List.any_cons, List.any_nil, List.map_cons, List.map_nil,
        Nayutar.Store.Write.key, hke, Bool.or_false, Bool.false_or] at hInv
      cases hInv
    · split
      · rename_i hCmp
        simp only [List.all_cons, List.all_nil, Nayutar.Store.Cmp.holds, hAbsent,
          beq_self_eq_true, Bool.and_true, Bool.not_true] at hCmp
        cases hCmp
      · simp only [List.filter, List.isEmpty_cons, Bool.false_eq_true, ↓reduceIte]
        rfl
  · unfold Nayutar.Store.Store.modRev
    rw [store_find_append_put1 st k val k hBound]
    simp only [↓reduceIte]
  · intro k' hne
    unfold Nayutar.Store.Store.modRev
    rw [store_find_append_put1 st k val k' hBound]
    have hne' : k ≠ k' := Ne.symm hne
    simp only [hne', ↓reduceIte]

theorem esr_update_rev_matches_store_txn (st : Nayutar.Store.Store) (k val : String) (v : Nat)
    (hk : k ≠ "")
    (hBound : StoreCommitsBounded st)
    (_hv : 1 ≤ v)
    (hCur : st.modRev k = v) :
    ∃ st' : Nayutar.Store.Store,
      st.txn [{ key := k, op := .eq, modRev := v }] [.put k val] = (.ok (true, st.rev + 1), st') ∧
      st'.rev = st.rev + 1 ∧
      st'.modRev k = st.rev + 1 ∧
      (∀ k', k' ≠ k → st'.modRev k' = st.modRev k') ∧
      StoreCommitsBounded st' := by
  let st' : Nayutar.Store.Store :=
    { st with rev := st.rev + 1, commits := st.commits ++ [{ rev := st.rev + 1, writes := [.put k val] }] }
  refine ⟨st', ?_, rfl, ?_, ?_, storeCommitsBounded_append st [.put k val] hBound⟩
  · have hke : (k == "") = false := beq_empty_false hk
    unfold Nayutar.Store.Store.txn
    split
    · rename_i hInv
      simp only [List.any_cons, List.any_nil, List.map_cons, List.map_nil,
        Nayutar.Store.Write.key, hke, Bool.or_false, Bool.false_or] at hInv
      cases hInv
    · split
      · rename_i hCmp
        simp only [List.all_cons, List.all_nil, Nayutar.Store.Cmp.holds, hCur,
          beq_self_eq_true, Bool.and_true, Bool.not_true] at hCmp
        cases hCmp
      · simp only [List.filter, List.isEmpty_cons, Bool.false_eq_true, ↓reduceIte]
        rfl
  · unfold Nayutar.Store.Store.modRev
    rw [store_find_append_put1 st k val k hBound]
    simp only [↓reduceIte]
  · intro k' hne
    unfold Nayutar.Store.Store.modRev
    rw [store_find_append_put1 st k val k' hBound]
    have hne' : k ≠ k' := Ne.symm hne
    simp only [hne', ↓reduceIte]

theorem esr_delete_rev_matches_store_txn (st : Nayutar.Store.Store) (k : String) (v : Nat)
    (hk : k ≠ "")
    (hBound : StoreCommitsBounded st)
    (hv : 1 ≤ v)
    (hCur : st.modRev k = v) :
    ∃ st' : Nayutar.Store.Store,
      st.txn [{ key := k, op := .eq, modRev := v }] [.delete k] = (.ok (true, st.rev + 1), st') ∧
      st'.rev = st.rev + 1 ∧
      st'.modRev k = 0 ∧
      (∀ k', k' ≠ k → st'.modRev k' = st.modRev k') ∧
      StoreCommitsBounded st' := by
  have hSome : (st.find? st.rev k).isSome = true := by
    unfold Nayutar.Store.Store.modRev at hCur
    cases hf : st.find? st.rev k with
    | none => simp only [hf, Nayutar.Store.Rev] at hCur; omega
    | some _ => rfl
  let st' : Nayutar.Store.Store :=
    { st with rev := st.rev + 1, commits := st.commits ++ [{ rev := st.rev + 1, writes := [.delete k] }] }
  refine ⟨st', ?_, rfl, ?_, ?_, storeCommitsBounded_append st [.delete k] hBound⟩
  · have hke : (k == "") = false := beq_empty_false hk
    unfold Nayutar.Store.Store.txn
    split
    · rename_i hInv
      simp only [List.any_cons, List.any_nil, List.map_cons, List.map_nil,
        Nayutar.Store.Write.key, hke, Bool.or_false, Bool.false_or] at hInv
      cases hInv
    · split
      · rename_i hCmp
        simp only [List.all_cons, List.all_nil, Nayutar.Store.Cmp.holds, hCur,
          beq_self_eq_true, Bool.and_true, Bool.not_true] at hCmp
        cases hCmp
      · simp only [List.filter, hSome, List.isEmpty_cons, Bool.false_eq_true, ↓reduceIte]
        rfl
  · unfold Nayutar.Store.Store.modRev
    rw [store_find_append_del1 st k k hBound]
    simp only [↓reduceIte]
  · intro k' hne
    unfold Nayutar.Store.Store.modRev
    rw [store_find_append_del1 st k k' hBound]
    have hne' : k ≠ k' := Ne.symm hne
    simp only [hne', ↓reduceIte]

theorem esr_cas_mismatch_matches_store_txn (st : Nayutar.Store.Store) (k : String) (expectedRev : Nat)
    (w : Nayutar.Store.Write)
    (hk : k ≠ "")
    (hw : w.key ≠ "")
    (hNe : st.modRev k ≠ expectedRev) :
    st.txn [{ key := k, op := .eq, modRev := expectedRev }] [w] = (.ok (false, st.rev), st) := by
  have hke : (k == "") = false := beq_empty_false hk
  have hwe : (w.key == "") = false := beq_empty_false hw
  have hNeB : (st.modRev k == expectedRev) = false := by
    cases h : (st.modRev k == expectedRev)
    · rfl
    · exact False.elim (hNe (beq_iff_eq.mp h))
  unfold Nayutar.Store.Store.txn
  split
  · rename_i hInv
    simp only [List.any_cons, List.any_nil, List.map_cons, List.map_nil,
      hke, hwe, Bool.or_false, Bool.false_or] at hInv
    cases hInv
  · split
    · rfl
    · rename_i hCmp
      exfalso
      apply hCmp
      simp only [List.all_cons, List.all_nil, Nayutar.Store.Cmp.holds, hNeB,
        Bool.and_true, Bool.not_false]

/-! ### Section 7: ADR 0053 & 0067 History, Snapshot, CacheBounds, and `RevStableInterval` -/

/-- Structural store-snapshot invariant preserved unconditionally by `Next`, `OpenWorkloadNext`,
    and `OpenPlacementNext` (all `StoreSnapWellFormed` fields except `validUnitOwnedSpec u.spec`,
    which pure `ModePrune` may temporarily vacate when pruning disjoint container sets). -/
def CoreStoreSnapWF (cfg : ClusterConfig) (atRev : Nat) (snap : StoreSnap) : Prop :=
  snap.workload.name = cfg.workloadName ∧
  1 ≤ snap.workload.revision ∧ snap.workload.revision ≤ atRev ∧
  validWorkloadSpec snap.workload.spec ∧
  unitsNoDup snap.units ∧
  (∀ u, u ∈ snap.units →
    1 ≤ u.revision ∧ u.revision ≤ atRev ∧
    u.spec.owner = [qualifiedWorkload, cfg.workloadName] ∧
    validPlacementLeafPaths u.spec.placement = true ∧
    isSubdomain u.name = true)

def CoreStoreWF (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  s.tenant = cfg.tenant ∧
  CoreStoreSnapWF cfg s.rev (currentStoreSnap s)

theorem storeSnapWellFormed_to_core {cfg : ClusterConfig} {r : Nat} {snap : StoreSnap}
    (hWf : StoreSnapWellFormed cfg r snap) : CoreStoreSnapWF cfg r snap := by
  obtain ⟨hName, hWlLo, hWlHi, hSpec, hNd, hUnits⟩ := hWf
  refine ⟨hName, hWlLo, hWlHi, hSpec, hNd, fun u hu => ?_⟩
  obtain ⟨a, b, c, _, d, e⟩ := hUnits u hu
  exact ⟨a, b, c, d, e⟩

theorem storeWellFormed_to_core {cfg : ClusterConfig} {s : ClusterState}
    (hWf : StoreWellFormed cfg s) : CoreStoreWF cfg s :=
  ⟨hWf.1, storeSnapWellFormed_to_core hWf.2⟩

theorem coreStoreSnapWF_mono {cfg : ClusterConfig} {r1 r2 : Nat} {snap : StoreSnap}
    (hWf : CoreStoreSnapWF cfg r1 snap) (hle : r1 ≤ r2) :
    CoreStoreSnapWF cfg r2 snap := by
  obtain ⟨hName, hWlLo, hWlHi, hSpec, hNd, hUnits⟩ := hWf
  refine ⟨hName, hWlLo, Nat.le_trans hWlHi hle, hSpec, hNd, fun u hu => ?_⟩
  obtain ⟨huLo, huHi, huOwn, huPl, huSub⟩ := hUnits u hu
  exact ⟨huLo, Nat.le_trans huHi hle, huOwn, huPl, huSub⟩

theorem reconcileWorkload_coreSnapWF_inScope {cfg : ClusterConfig}
    {r1 r2 : Nat} {snapWl snapUnits : StoreSnap} {acts : List Action}
    (hWf1 : CoreStoreSnapWF cfg r1 snapWl)
    (hWf2 : CoreStoreSnapWF cfg r2 snapUnits)
    (hRec : reconcileWorkload { tenant := cfg.tenant, workload := snapWl.workload, units := snapUnits.units } = .ok acts) :
    ∀ act, act ∈ acts → inScope (workloadControllerScope [cfg.tenant]) act.toRequest = true := by
  apply reconcileWorkload_inScope
    (snap := { tenant := cfg.tenant, workload := snapWl.workload, units := snapUnits.units })
    (tenants := [cfg.tenant])
  · exact List.mem_cons_self
  · exact hWf1.2.2.2.1.2.2
  · intro i hi
    have hlt : i < snapWl.workload.spec.replicas := List.mem_range.mp hi
    have hRep : snapWl.workload.spec.replicas ≤ maxWorkloadReplicas := hWf1.2.2.2.1.1
    rw [hWf1.1]
    exact unitName_isSubdomain cfg.validName cfg.validNameLen (by omega)
  · intro u hu
    exact (hWf2.2.2.2.2.2 u hu).2.2.2.2
  · exact hRec

def HistoryWellFormed (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  s.history ≠ [] ∧
  s.history.Pairwise (fun a b => a.1 < b.1) ∧
  (∃ init, s.history = init ++ [(s.rev, currentStoreSnap s)]) ∧
  (∀ k snap, (k, snap) ∈ s.history → CoreStoreSnapWF cfg k snap)

def WlCacheBoundsInv (s : ClusterState) : Prop :=
  (baseRev s ≤ s.wlCacheWlRev ∧ s.wlCacheWlRev ≤ s.rev) ∧
  (baseRev s ≤ s.wlCacheUnitsRev ∧ s.wlCacheUnitsRev ≤ s.rev)

def PlCacheBoundsInv (s : ClusterState) : Prop :=
  (baseRev s ≤ s.plCacheUnitsRev ∧ s.plCacheUnitsRev ≤ s.rev) ∧
  (baseRev s ≤ s.plCacheNodesRev ∧ s.plCacheNodesRev ≤ s.rev)

def CacheBoundsInv (s : ClusterState) : Prop :=
  WlCacheBoundsInv s ∧ PlCacheBoundsInv s

def RevStableInterval (s : ClusterState) : Prop :=
  (∀ r1 r' r2 uName u1 u2,
    baseRev s ≤ r1 → r1 ≤ r' → r' ≤ r2 → r2 ≤ s.rev →
    findUnit (snapAt s r1).units uName = some u1 →
    findUnit (snapAt s r2).units uName = some u2 →
    u1.revision = u2.revision →
    findUnit (snapAt s r').units uName = some u1) ∧
  (∀ r1 r' r2,
    baseRev s ≤ r1 → r1 ≤ r' → r' ≤ r2 → r2 ≤ s.rev →
    (snapAt s r1).workload.revision = (snapAt s r2).workload.revision →
    (snapAt s r').workload = (snapAt s r1).workload)

theorem storeSnapWellFormed_mono {cfg : ClusterConfig} {r1 r2 : Nat} {snap : StoreSnap}
    (hWf : StoreSnapWellFormed cfg r1 snap) (hle : r1 ≤ r2) :
    StoreSnapWellFormed cfg r2 snap := by
  obtain ⟨hName, hWlLo, hWlHi, hSpec, hNd, hUnits⟩ := hWf
  refine ⟨hName, hWlLo, Nat.le_trans hWlHi hle, hSpec, hNd, fun u hu => ?_⟩
  obtain ⟨huLo, huHi, huOwn, huSpec, huSub⟩ := hUnits u hu
  exact ⟨huLo, Nat.le_trans huHi hle, huOwn, huSpec, huSub⟩

theorem lookupSnap_append_lt (fb : StoreSnap) (r k : Nat) (snap : StoreSnap)
    (h : List (Nat × StoreSnap)) (hlt : r < k) :
    lookupSnap fb r (h ++ [(k, snap)]) = lookupSnap fb r h := by
  induction h generalizing fb with
  | nil =>
    simp only [List.nil_append, lookupSnap]
    have hnot : ¬ (k ≤ r) := by omega
    simp only [hnot, ite_false]
  | cons p rest ih =>
    cases p with
    | mk k' snap' =>
      simp only [List.cons_append, lookupSnap]
      split
      · exact ih snap'
      · rfl

theorem lookupSnap_append_ge (fb : StoreSnap) (r k : Nat) (snap : StoreSnap)
    (h : List (Nat × StoreSnap)) (hAll : ∀ e ∈ h, e.1 ≤ r) (hle : k ≤ r) :
    lookupSnap fb r (h ++ [(k, snap)]) = snap := by
  induction h generalizing fb with
  | nil =>
    simp only [List.nil_append, lookupSnap, hle, ite_true]
  | cons p rest ih =>
    cases p with
    | mk k' snap' =>
      have hk' : k' ≤ r := hAll (k', snap') List.mem_cons_self
      simp only [List.cons_append, lookupSnap, hk', ite_true]
      exact ih snap' (fun e he => hAll e (List.mem_cons_of_mem _ he))

theorem lookupSnap_irrel_fallback (fb1 fb2 : StoreSnap) (r : Nat)
    {h : List (Nat × StoreSnap)} {r0 : Nat} {s0 : StoreSnap} {rest : List (Nat × StoreSnap)}
    (hEq : h = (r0, s0) :: rest) (hLo : r0 ≤ r) :
    lookupSnap fb1 r h = lookupSnap fb2 r h := by
  subst hEq
  simp only [lookupSnap, hLo, ite_true]

private theorem lookupSnap_mem_le_aux (r : Nat) (acc : StoreSnap) (accK : Nat)
    (hAccLe : accK ≤ r) (rest : List (Nat × StoreSnap)) :
    ∃ k, k ≤ r ∧
      ((k = accK ∧ lookupSnap acc r rest = acc) ∨
       (k, lookupSnap acc r rest) ∈ rest) := by
  induction rest generalizing acc accK with
  | nil => exact ⟨accK, hAccLe, Or.inl ⟨rfl, rfl⟩⟩
  | cons p tl ih =>
    cases p with
    | mk k' snap' =>
      simp only [lookupSnap]
      by_cases hkr : k' ≤ r
      · simp only [hkr, ite_true]
        obtain ⟨k, hkLe, hkOr⟩ := ih snap' k' hkr
        refine ⟨k, hkLe, Or.inr ?_⟩
        rcases hkOr with ⟨rfl, heq⟩ | hmem
        · rw [heq]; exact List.mem_cons_self
        · exact List.mem_cons_of_mem _ hmem
      · simp only [hkr, ite_false]
        exact ⟨accK, hAccLe, Or.inl ⟨rfl, trivial⟩⟩

theorem historyWellFormed_keys_le_rev {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) :
    ∀ e ∈ s.history, e.1 ≤ s.rev := by
  obtain ⟨_, hPair, ⟨init, hEq⟩, _⟩ := hHist
  rw [hEq] at hPair
  have hLt := (List.pairwise_append.mp hPair).2.2
  intro e he
  rw [hEq, List.mem_append, List.mem_singleton] at he
  rcases he with hInit | rfl
  · have := hLt e hInit (s.rev, currentStoreSnap s) List.mem_cons_self
    omega
  · exact Nat.le_refl _

theorem historyWellFormed_baseRev_le_rev {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) : baseRev s ≤ s.rev := by
  cases hEq : s.history with
  | nil => exact False.elim (hHist.1 hEq)
  | cons p rest =>
    have hMem : p ∈ s.history := by rw [hEq]; exact List.mem_cons_self
    have hLe := historyWellFormed_keys_le_rev hHist p hMem
    unfold baseRev
    rw [hEq]
    exact hLe

theorem historyWellFormed_getLast? {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) :
    s.history.getLast? = some (s.rev, currentStoreSnap s) := by
  obtain ⟨_, _, ⟨init, hEq⟩, _⟩ := hHist
  rw [hEq]
  clear hEq
  induction init with
  | nil => rfl
  | cons x xs ih =>
    cases xs with
    | nil => rfl
    | cons y ys =>
      simp only [List.cons_append] at ih ⊢
      rw [List.getLast?_cons_cons]
      exact ih

theorem snapAt_ge_rev {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) {r : Nat} (hr : s.rev ≤ r) :
    snapAt s r = currentStoreSnap s := by
  obtain ⟨_, hPair, ⟨init, hEq⟩, _⟩ := hHist
  rw [hEq] at hPair
  have hLt := (List.pairwise_append.mp hPair).2.2
  have hAll : ∀ e ∈ init, e.1 ≤ r := by
    intro e he
    have := hLt e he (s.rev, currentStoreSnap s) List.mem_cons_self
    omega
  unfold snapAt
  rw [hEq]
  exact lookupSnap_append_ge _ r s.rev (currentStoreSnap s) init hAll hr

theorem snapAt_rev {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) :
    snapAt s s.rev = currentStoreSnap s :=
  snapAt_ge_rev hHist (Nat.le_refl _)

theorem snapAt_mem_history {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) {r : Nat} (hLo : baseRev s ≤ r) :
    ∃ k, k ≤ r ∧ (k, snapAt s r) ∈ s.history := by
  cases hEq : s.history with
  | nil => exact False.elim (hHist.1 hEq)
  | cons p rest =>
    cases p with
    | mk r0 s0 =>
      have hr0 : r0 ≤ r := by unfold baseRev at hLo; rw [hEq] at hLo; exact hLo
      unfold snapAt
      rw [hEq]
      simp only [lookupSnap, hr0, ite_true]
      obtain ⟨k, hkLe, hkOr⟩ := lookupSnap_mem_le_aux r s0 r0 hr0 rest
      refine ⟨k, hkLe, ?_⟩
      rcases hkOr with ⟨rfl, heq⟩ | hmem
      · rw [heq]; exact List.mem_cons_self
      · exact List.mem_cons_of_mem _ hmem

theorem snapAt_wellFormed {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) {r : Nat} (hLo : baseRev s ≤ r) :
    CoreStoreSnapWF cfg r (snapAt s r) := by
  obtain ⟨k, hkLe, hMem⟩ := snapAt_mem_history hHist hLo
  exact coreStoreSnapWF_mono (hHist.2.2.2 k (snapAt s r) hMem) hkLe

theorem baseRev_of_history_eq {s s' : ClusterState} (hEq : s'.history = s.history)
    (hRev : s'.rev = s.rev) : baseRev s' = baseRev s := by
  unfold baseRev
  rw [hEq, hRev]

theorem baseRev_of_history_append {s s' : ClusterState}
    (hNe : s.history ≠ []) {e : Nat × StoreSnap}
    (hApp : s'.history = s.history ++ [e]) :
    baseRev s' = baseRev s := by
  unfold baseRev
  cases hEq : s.history with
  | nil => exact False.elim (hNe hEq)
  | cons p rest =>
    rw [hApp, hEq, List.cons_append]

theorem snapAt_of_history_eq {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s)
    (hEqH : s'.history = s.history)
    {r : Nat} (hLo : baseRev s ≤ r) :
    snapAt s' r = snapAt s r := by
  unfold snapAt
  rw [hEqH]
  cases hEq : s.history with
  | nil => exact False.elim (hHist.1 hEq)
  | cons p rest =>
    cases p with
    | mk r0 s0 =>
      have hr0 : r0 ≤ r := by unfold baseRev at hLo; rw [hEq] at hLo; exact hLo
      exact lookupSnap_irrel_fallback _ _ r rfl hr0

theorem snapAt_of_history_append_lt {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s)
    {k : Nat} {snap : StoreSnap}
    (hApp : s'.history = s.history ++ [(k, snap)])
    {r : Nat} (hLo : baseRev s ≤ r) (hLt : r < k) :
    snapAt s' r = snapAt s r := by
  unfold snapAt
  rw [hApp, lookupSnap_append_lt _ r k snap s.history hLt]
  cases hEq : s.history with
  | nil => exact False.elim (hHist.1 hEq)
  | cons p rest =>
    cases p with
    | mk r0 s0 =>
      have hr0 : r0 ≤ r := by unfold baseRev at hLo; rw [hEq] at hLo; exact hLo
      exact lookupSnap_irrel_fallback _ _ r rfl hr0

theorem revStableInterval_unit_eq_live {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hRSI : RevStableInterval s)
    {r : Nat} (hLo : baseRev s ≤ r) (hHi : r ≤ s.rev)
    {uName : String} {uStale uLive : UnitItem}
    (hStale : findUnit (snapAt s r).units uName = some uStale)
    (hLive : findUnit s.units uName = some uLive)
    (hRevEq : uStale.revision = uLive.revision) :
    uStale = uLive := by
  have hLiveSnap : findUnit (snapAt s s.rev).units uName = some uLive := by
    rw [snapAt_rev hHist]; exact hLive
  have hAtEnd := hRSI.1 r s.rev s.rev uName uStale uLive hLo hHi (Nat.le_refl _) (Nat.le_refl _)
    hStale hLiveSnap hRevEq
  rw [hLiveSnap] at hAtEnd
  cases hAtEnd
  rfl

theorem revStableInterval_workload_eq_live {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hRSI : RevStableInterval s)
    {r : Nat} (hLo : baseRev s ≤ r) (hHi : r ≤ s.rev)
    (hRevEq : (snapAt s r).workload.revision = s.workload.revision) :
    (snapAt s r).workload = s.workload := by
  have hLiveSnap : (snapAt s s.rev).workload = s.workload := by
    rw [snapAt_rev hHist]; rfl
  have hRevEq' : (snapAt s r).workload.revision = (snapAt s s.rev).workload.revision := by
    rw [hLiveSnap]; exact hRevEq
  have hAtEnd := hRSI.2 r s.rev s.rev hLo hHi (Nat.le_refl _) (Nat.le_refl _) hRevEq'
  rw [hLiveSnap] at hAtEnd
  exact hAtEnd.symm

/-! ### Initial State Satisfaction -/

theorem init_historyWellFormed {cfg : ClusterConfig} {s : ClusterState}
    (hInit : Init cfg s) : HistoryWellFormed cfg s := by
  obtain ⟨hWf, _, hHist, _⟩ := hInit
  refine ⟨by rw [hHist]; simp, by rw [hHist]; exact List.pairwise_singleton _ _,
    ⟨[], by simpa using hHist⟩, fun k snap hMem => ?_⟩
  rw [hHist, List.mem_singleton] at hMem
  cases hMem
  exact storeSnapWellFormed_to_core hWf.2

theorem init_cacheBoundsInv {cfg : ClusterConfig} {s : ClusterState}
    (hInit : Init cfg s) : CacheBoundsInv s := by
  obtain ⟨_, _, hHist, h1, h2, h3, h4, _⟩ := hInit
  have hBase : baseRev s = s.rev := by unfold baseRev; rw [hHist]
  rw [CacheBoundsInv, WlCacheBoundsInv, PlCacheBoundsInv, hBase, h1, h2, h3, h4]
  exact ⟨⟨⟨Nat.le_refl _, Nat.le_refl _⟩, ⟨Nat.le_refl _, Nat.le_refl _⟩⟩,
    ⟨⟨Nat.le_refl _, Nat.le_refl _⟩, ⟨Nat.le_refl _, Nat.le_refl _⟩⟩⟩

theorem init_revStableInterval {cfg : ClusterConfig} {s : ClusterState}
    (hInit : Init cfg s) : RevStableInterval s := by
  obtain ⟨_, _, hHist, _⟩ := hInit
  have hBase : baseRev s = s.rev := by unfold baseRev; rw [hHist]
  constructor
  · intro r1 r' r2 uName u1 u2 hLo h12 h23 hHi hF1 _ _
    have hEq : r' = r1 := by omega
    rw [hEq]; exact hF1
  · intro r1 r' r2 hLo h12 h23 hHi _
    have hEq : r' = r1 := by omega
    rw [hEq]

/-! ### Master Preservation Theorem for History and `RevStableInterval` -/

theorem store_frame_preserves_history_and_rsi {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hRevLe : s.rev ≤ s'.rev)
    (hSameRevSnap : s'.rev = s.rev → currentStoreSnap s' = currentStoreSnap s)
    (hWf' : CoreStoreSnapWF cfg s'.rev (currentStoreSnap s'))
    (hWlFrame : s'.workload ≠ s.workload → s.rev < s'.workload.revision ∧ s'.workload.revision ≤ s'.rev)
    (hUnitFrame : ∀ u', u' ∈ s'.units →
      findUnit s.units u'.name = some u' ∨ (s.rev < u'.revision ∧ u'.revision ≤ s'.rev))
    (hHistStep : if s'.rev = s.rev then s'.history = s.history
      else s'.history = s.history ++ [(s'.rev, currentStoreSnap s')]) :
    HistoryWellFormed cfg s' ∧ RevStableInterval s' := by
  by_cases hRevEq : s'.rev = s.rev
  · simp only [hRevEq, ite_true] at hHistStep
    have hSnapEq := hSameRevSnap hRevEq
    have hHist' : HistoryWellFormed cfg s' := by
      obtain ⟨hNe, hPair, ⟨init, hEq⟩, hAll⟩ := hHist
      refine ⟨by rw [hHistStep]; exact hNe, by rw [hHistStep]; exact hPair,
        ⟨init, by rw [hHistStep, hRevEq, hSnapEq]; exact hEq⟩,
        fun k snap hMem => by rw [hHistStep] at hMem; exact hAll k snap hMem⟩
    have hBaseEq : baseRev s' = baseRev s := baseRev_of_history_eq hHistStep hRevEq
    have hRSI' : RevStableInterval s' := by
      constructor
      · intro r1 r' r2 uName u1 u2 hLo h12 h23 hHi hF1 hF2 hRevU
        rw [hBaseEq] at hLo
        rw [hRevEq] at hHi
        rw [snapAt_of_history_eq hHist hHistStep hLo] at hF1
        rw [snapAt_of_history_eq hHist hHistStep (Nat.le_trans hLo (Nat.le_trans h12 h23))] at hF2
        rw [snapAt_of_history_eq hHist hHistStep (Nat.le_trans hLo h12)]
        exact hRSI.1 r1 r' r2 uName u1 u2 hLo h12 h23 hHi hF1 hF2 hRevU
      · intro r1 r' r2 hLo h12 h23 hHi hRevW
        rw [hBaseEq] at hLo
        rw [hRevEq] at hHi
        rw [snapAt_of_history_eq hHist hHistStep hLo,
            snapAt_of_history_eq hHist hHistStep (Nat.le_trans hLo (Nat.le_trans h12 h23))] at hRevW
        rw [snapAt_of_history_eq hHist hHistStep (Nat.le_trans hLo h12),
            snapAt_of_history_eq hHist hHistStep hLo]
        exact hRSI.2 r1 r' r2 hLo h12 h23 hHi hRevW
    exact ⟨hHist', hRSI'⟩
  · have hRevLt : s.rev < s'.rev := by omega
    simp only [hRevEq, ite_false] at hHistStep
    have hHist' : HistoryWellFormed cfg s' := by
      refine ⟨by rw [hHistStep]; simp, ?_, ⟨s.history, hHistStep⟩, ?_⟩
      · rw [hHistStep, List.pairwise_append]
        refine ⟨hHist.2.1, List.pairwise_singleton _ _, fun a ha b hb => ?_⟩
        simp only [List.mem_singleton] at hb
        subst hb
        have hLe := historyWellFormed_keys_le_rev hHist a ha
        omega
      · intro k snap hMem
        rw [hHistStep, List.mem_append, List.mem_singleton] at hMem
        rcases hMem with hOld | hNew
        · exact hHist.2.2.2 k snap hOld
        · cases hNew; exact hWf'
    have hBaseEq : baseRev s' = baseRev s := baseRev_of_history_append hHist.1 hHistStep
    have hBaseLeS : baseRev s ≤ s.rev := historyWellFormed_baseRev_le_rev hHist
    have hClampSnap : ∀ r, baseRev s ≤ r → r < s'.rev →
        snapAt s' r = snapAt s (min r s.rev) := by
      intro r hLo hLt
      rw [snapAt_of_history_append_lt hHist hHistStep hLo hLt]
      by_cases hr : r ≤ s.rev
      · have hMin : min r s.rev = r := Nat.min_eq_left hr
        rw [hMin]
      · have hMin : min r s.rev = s.rev := Nat.min_eq_right (by omega)
        rw [hMin, snapAt_ge_rev hHist (by omega), snapAt_rev hHist]
    have hRSI' : RevStableInterval s' := by
      constructor
      · intro r1 r' r2 uName u1 u2 hLo h12 h23 hHi hF1 hF2 hRevU
        rw [hBaseEq] at hLo
        by_cases hr2 : r2 < s'.rev
        · have hr1 : r1 < s'.rev := by omega
          have hr' : r' < s'.rev := by omega
          rw [hClampSnap r1 hLo hr1] at hF1
          rw [hClampSnap r2 (by omega) hr2] at hF2
          rw [hClampSnap r' (by omega) hr']
          exact hRSI.1 (min r1 s.rev) (min r' s.rev) (min r2 s.rev) uName u1 u2
            (by omega) (by omega) (by omega) (by omega) hF1 hF2 hRevU
        · have hr2Eq : r2 = s'.rev := by omega
          by_cases hr1 : r1 < s'.rev
          · rw [hClampSnap r1 hLo hr1] at hF1
            rw [hr2Eq, snapAt_rev hHist'] at hF2
            have hWf1 : CoreStoreSnapWF cfg (min r1 s.rev) (snapAt s (min r1 s.rev)) :=
              snapAt_wellFormed hHist (by omega)
            obtain ⟨hu1Mem, _⟩ := findUnit_mem hF1
            have hu1RevLe : u1.revision ≤ s.rev := by
              have := (hWf1.2.2.2.2.2 u1 hu1Mem).2.1
              omega
            obtain ⟨hu2Mem, hu2Name⟩ := findUnit_mem hF2
            have hF2Live : findUnit s.units uName = some u2 := by
              rcases hUnitFrame u2 hu2Mem with hOld | hNew
              · rw [hu2Name] at hOld; exact hOld
              · omega
            have hF2Snap : findUnit (snapAt s s.rev).units uName = some u2 := by
              rw [snapAt_rev hHist]; exact hF2Live
            have huEq : u1 = u2 := by
              have hEnd := hRSI.1 (min r1 s.rev) s.rev s.rev uName u1 u2
                (by omega) (by omega) (Nat.le_refl _) (Nat.le_refl _) hF1 hF2Snap hRevU
              rw [hF2Snap] at hEnd
              cases hEnd; rfl
            by_cases hr' : r' < s'.rev
            · rw [hClampSnap r' (by omega) hr']
              exact hRSI.1 (min r1 s.rev) (min r' s.rev) s.rev uName u1 u2
                (by omega) (by omega) (by omega) (Nat.le_refl _) hF1 hF2Snap hRevU
            · have hr'Eq : r' = s'.rev := by omega
              rw [hr'Eq, snapAt_rev hHist', huEq]
              exact hF2
          · have hr'Eq : r' = r1 := by omega
            rw [hr'Eq]; exact hF1
      · intro r1 r' r2 hLo h12 h23 hHi hRevW
        rw [hBaseEq] at hLo
        by_cases hr2 : r2 < s'.rev
        · have hr1 : r1 < s'.rev := by omega
          have hr' : r' < s'.rev := by omega
          rw [hClampSnap r1 hLo hr1, hClampSnap r2 (by omega) hr2] at hRevW
          rw [hClampSnap r' (by omega) hr', hClampSnap r1 hLo hr1]
          exact hRSI.2 (min r1 s.rev) (min r' s.rev) (min r2 s.rev)
            (by omega) (by omega) (by omega) (by omega) hRevW
        · have hr2Eq : r2 = s'.rev := by omega
          by_cases hr1 : r1 < s'.rev
          · rw [hClampSnap r1 hLo hr1, hr2Eq, snapAt_rev hHist'] at hRevW
            have hWf1 : CoreStoreSnapWF cfg (min r1 s.rev) (snapAt s (min r1 s.rev)) :=
              snapAt_wellFormed hHist (by omega)
            have hWl1Le : (snapAt s (min r1 s.rev)).workload.revision ≤ s.rev := by
              have := hWf1.2.2.1; omega
            have hWlEq : s'.workload = s.workload := by
              by_cases heq : s'.workload = s.workload
              · exact heq
              · have := (hWlFrame heq).1
                have hRevS' : s'.workload.revision = (snapAt s (min r1 s.rev)).workload.revision :=
                  hRevW.symm
                omega
            have hRevS : (snapAt s (min r1 s.rev)).workload.revision =
                (snapAt s s.rev).workload.revision := by
              rw [snapAt_rev hHist]; change _ = s.workload.revision
              rw [← hWlEq]; exact hRevW
            by_cases hr' : r' < s'.rev
            · rw [hClampSnap r' (by omega) hr', hClampSnap r1 hLo hr1]
              exact hRSI.2 (min r1 s.rev) (min r' s.rev) s.rev
                (by omega) (by omega) (by omega) (Nat.le_refl _) hRevS
            · have hr'Eq : r' = s'.rev := by omega
              rw [hr'Eq, snapAt_rev hHist', hClampSnap r1 hLo hr1]
              have hEnd := hRSI.2 (min r1 s.rev) s.rev s.rev
                (by omega) (by omega) (Nat.le_refl _) (Nat.le_refl _) hRevS
              rw [snapAt_rev hHist] at hEnd
              change s'.workload = _
              rw [hWlEq]
              exact hEnd
          · have hr'Eq : r' = r1 := by omega
            rw [hr'Eq]
    exact ⟨hHist', hRSI'⟩

/-! ### Preservation Lemmas for `commitStore`, `apply*Action`, `faultStep`, and `peerStoreBudgetFrame` -/

theorem commitStore_preserves_history_and_rsi {cfg : ClusterConfig} {s : ClusterState}
    {wl' : WorkloadItem} {units' : List UnitItem} {nodes' : List NodeCandidate}
    {actor : Option Actor} {req : Option Request}
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hWf' : CoreStoreSnapWF cfg (s.rev + 1) { workload := wl', units := units', nodes := nodes' })
    (hWlFrame : wl' ≠ s.workload → wl'.revision = s.rev + 1)
    (hUnitFrame : ∀ u', u' ∈ units' →
      findUnit s.units u'.name = some u' ∨ u'.revision = s.rev + 1) :
    let s' := commitStore s wl' units' nodes' actor req
    HistoryWellFormed cfg s' ∧ RevStableInterval s' := by
  dsimp only
  apply store_frame_preserves_history_and_rsi hHist hRSI
  · show s.rev ≤ s.rev + 1; omega
  · intro hEq; change s.rev + 1 = s.rev at hEq; omega
  · exact hWf'
  · intro hne
    have hr := hWlFrame hne
    dsimp only [commitStore]
    exact ⟨by omega, by omega⟩
  · intro u' hu'
    rcases hUnitFrame u' hu' with hOld | hNew
    · exact Or.inl hOld
    · dsimp only [commitStore]
      exact Or.inr ⟨by omega, by omega⟩
  · have hNe : ¬ (s.rev + 1 = s.rev) := by omega
    simp only [commitStore, currentStoreSnap, hNe, ite_false]

theorem commitStore_preserves_cacheBounds {s : ClusterState}
    {wl' : WorkloadItem} {units' : List UnitItem} {nodes' : List NodeCandidate}
    {actor : Option Actor} {req : Option Request}
    (hNe : s.history ≠ []) :
    let s' := commitStore s wl' units' nodes' actor req
    (WlCacheBoundsInv s → WlCacheBoundsInv s') ∧
    (PlCacheBoundsInv s → PlCacheBoundsInv s') ∧
    (CacheBoundsInv s → CacheBoundsInv s') := by
  dsimp only
  have hBase : baseRev (commitStore s wl' units' nodes' actor req) = baseRev s :=
    baseRev_of_history_append hNe rfl
  have hWl : WlCacheBoundsInv s → WlCacheBoundsInv (commitStore s wl' units' nodes' actor req) := by
    intro ⟨⟨h1a, h1b⟩, ⟨h2a, h2b⟩⟩
    unfold WlCacheBoundsInv
    rw [hBase]
    exact ⟨⟨h1a, Nat.le_succ_of_le h1b⟩, ⟨h2a, Nat.le_succ_of_le h2b⟩⟩
  have hPl : PlCacheBoundsInv s → PlCacheBoundsInv (commitStore s wl' units' nodes' actor req) := by
    intro ⟨⟨h1a, h1b⟩, ⟨h2a, h2b⟩⟩
    unfold PlCacheBoundsInv
    rw [hBase]
    exact ⟨⟨h1a, Nat.le_succ_of_le h1b⟩, ⟨h2a, Nat.le_succ_of_le h2b⟩⟩
  exact ⟨hWl, hPl, fun ⟨hw, hp⟩ => ⟨hWl hw, hPl hp⟩⟩

def ValidWlAction (cfg : ClusterConfig) (act : Action) : Prop :=
  act.kind = .apply ∨ act.kind = .prune →
    isSubdomain act.object.name = true ∧
    ∀ ds, act.unitSpec = some ds →
      ds.owner = [qualifiedWorkload, cfg.workloadName] ∧ validUnitOwnedSpec ds

theorem reconcileWorkload_validWlAction {cfg : ClusterConfig} {r : Nat} {snap : StoreSnap}
    {tenant : String} {units : List UnitItem} {acts : List Action}
    (hWf : CoreStoreSnapWF cfg r snap)
    (hRec : reconcileWorkload { tenant := tenant, workload := snap.workload, units := units } = .ok acts) :
    ∀ act, act ∈ acts → ValidWlAction cfg act := by
  unfold reconcileWorkload at hRec
  dsimp only at hRec
  cases hLab : isLabel tenant
  · simp only [hLab, Bool.not_false, ite_true] at hRec; cases hRec
  · simp only [hLab, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
    cases hSub : isSubdomain snap.workload.name
    · simp only [hSub, Bool.not_false, ite_true] at hRec; cases hRec
    · simp only [hSub, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
      cases hVT : validUnitTemplate snap.workload.spec.template
      · simp only [hVT, Bool.not_false, ite_true] at hRec; cases hRec
      · simp only [hVT, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
        cases hRec
        intro act hAct
        simp only [List.mem_append] at hAct
        rcases hAct with (hU | hD) | hS
        · obtain ⟨i, hiRange, hiAct⟩ := (mem_filterMap_iff _ _ _).mp hU
          have hlt : i < snap.workload.spec.replicas := List.mem_range.mp hiRange
          have hRep : snap.workload.spec.replicas ≤ maxWorkloadReplicas := hWf.2.2.2.1.1
          have hSubU : isSubdomain (unitName snap.workload.name i) = true := by
            rw [hWf.1]
            exact unitName_isSubdomain cfg.validName cfg.validNameLen (by omega)
          have hValidU : validUnitOwnedSpec
              (unitSpecFromTemplate [qualifiedWorkload, snap.workload.name]
                snap.workload.spec.template snap.workload.spec.refs none) :=
            ⟨hWf.2.2.2.1.2.1, hWf.2.2.2.1.2.2⟩
          unfold wlUnitAction at hiAct
          dsimp only at hiAct
          cases hFind : findUnit (collectOwnedUnits snap.workload.name units)
              (unitName snap.workload.name i) with
          | none =>
            simp only [hFind] at hiAct; cases hiAct
            intro _
            refine ⟨hSubU, fun ds hds => ?_⟩
            cases hds
            exact ⟨by simp [unitSpecFromTemplate, hWf.1], hValidU⟩
          | some existing =>
            simp only [hFind] at hiAct
            split at hiAct
            · cases hiAct
              intro _
              refine ⟨hSubU, fun ds hds => ?_⟩
              cases hds
              exact ⟨by simp [unitSpecFromTemplate, hWf.1], hValidU⟩
            · cases hiAct
        · obtain ⟨u, _, huAct⟩ := (mem_filterMap_iff _ _ _).mp hD
          split at huAct
          · cases huAct
          · cases huAct
            intro hK; rcases hK with h1 | h1 <;> cases h1
        · unfold wlStatusActs at hS
          dsimp only at hS
          split at hS
          · simp only [List.mem_singleton] at hS
            subst hS
            intro hK; rcases hK with h1 | h1 <;> cases h1
          · cases hS

theorem wlRecomputeAction_validWlAction {cfg : ClusterConfig} {tenant : String}
    {wl : WorkloadItem} {act act' : Action} {s : ClusterState}
    (hWlName : wl.name = cfg.workloadName)
    (hWlSpec : validWorkloadSpec wl.spec)
    (hAct : ValidWlAction cfg act)
    (hRecomp : wlRecomputeAction tenant wl act s = some act') :
    ValidWlAction cfg act' := by
  unfold wlRecomputeAction at hRecomp
  dsimp only at hRecomp
  cases hk : act.kind <;> simp only [hk] at hRecomp
  · have hSub := (hAct (Or.inl hk)).1
    cases hFind : findUnit s.units act.object.name with
    | none =>
      simp only [hFind] at hRecomp; cases hRecomp
      intro _
      refine ⟨hSub, fun ds hds => ?_⟩
      cases hds
      exact ⟨by simp [unitSpecFromTemplate, hWlName], ⟨hWlSpec.2.1, hWlSpec.2.2⟩⟩
    | some cur =>
      simp only [hFind] at hRecomp
      split at hRecomp
      · cases hRecomp
      · cases hRecomp
        intro _
        refine ⟨hSub, fun ds hds => ?_⟩
        cases hds
        exact ⟨by simp [unitSpecFromTemplate, hWlName], ⟨hWlSpec.2.1, hWlSpec.2.2⟩⟩
  · have hSub := (hAct (Or.inr hk)).1
    cases hFind : findUnit s.units act.object.name with
    | none => simp only [hFind] at hRecomp; cases hRecomp
    | some cur =>
      simp only [hFind] at hRecomp
      split at hRecomp
      · cases hRecomp
      · cases hRecomp
        intro _
        refine ⟨hSub, fun ds hds => ?_⟩
        cases hds
        exact ⟨by simp [unitSpecFromTemplate, hWlName], ⟨hWlSpec.2.1, hWlSpec.2.2⟩⟩
  · cases hFind : findUnit s.units act.object.name with
    | none => simp only [hFind] at hRecomp; cases hRecomp
    | some cur =>
      simp only [hFind] at hRecomp
      split at hRecomp
      · cases hRecomp
        intro hK; rcases hK with h1 | h1 <;> cases h1
      · cases hRecomp
  · split at hRecomp
    · cases hRecomp
    · cases hSt : act.workloadStatus with
      | none => simp only [hSt] at hRecomp; cases hRecomp
      | some st =>
        simp only [hSt] at hRecomp
        split at hRecomp
        · cases hRecomp
        · cases hRecomp
          intro hK; rcases hK with h1 | h1 <;> cases h1
  · cases hRecomp

/-! ### Algebraic Lemmas for `dedupLast`, `applyUnitOwnedSpec`, and `pruneUnitOwnedSpec` -/

theorem hasAssocKey_eq_true_iff {α : Type} (k : String) (l : List (String × α)) :
    hasAssocKey k l = true ↔ ∃ v, (k, v) ∈ l := by
  induction l with
  | nil =>
    constructor
    · intro h; cases h
    · intro ⟨_, hv⟩; cases hv
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [hasAssocKey, Bool.or_eq_true, beq_iff_eq, ih, List.mem_cons, Prod.mk.injEq]
      constructor
      · rintro (rfl | ⟨v, hv⟩)
        · exact ⟨v', Or.inl ⟨rfl, rfl⟩⟩
        · exact ⟨v, Or.inr hv⟩
      · rintro ⟨v, ⟨rfl, rfl⟩ | hv⟩
        · exact Or.inl rfl
        · exact Or.inr ⟨v, hv⟩

theorem assocLast_isSome_iff_hasAssocKey {α : Type} (k : String) (l : List (String × α)) :
    (assocLast k l).isSome = hasAssocKey k l := by
  induction l with
  | nil => rfl
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [assocLast, hasAssocKey]
      cases h : assocLast k rest with
      | none =>
        rw [h] at ih
        simp only [Option.isSome_none] at ih
        rw [← ih, Bool.or_false]
        cases (k' == k) <;> rfl
      | some v =>
        rw [h] at ih
        simp only [Option.isSome_some] at ih
        rw [← ih, Bool.or_true]
        rfl

theorem hasAssocKey_dedupLast {α : Type} (k : String) (l : List (String × α)) :
    hasAssocKey k (dedupLast l) = hasAssocKey k l := by
  induction l with
  | nil => rfl
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [dedupLast, hasAssocKey]
      cases hhas : hasAssocKey k' (dedupLast rest) with
      | false =>
        simp only [Bool.false_eq_true, ite_false, hasAssocKey, ih]
      | true =>
        simp only [ite_true]
        rw [ih]
        cases hkeq : (k' == k) with
        | false => simp only [Bool.false_or]
        | true =>
          have heq : k' = k := beq_iff_eq.mp hkeq
          subst heq
          rw [ih] at hhas
          rw [hhas, Bool.true_or]

theorem assocLast_dedupLast {α : Type} (k : String) (l : List (String × α)) :
    assocLast k (dedupLast l) = assocLast k l := by
  induction l with
  | nil => rfl
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [dedupLast, assocLast]
      cases hhas : hasAssocKey k' (dedupLast rest) with
      | false =>
        simp only [Bool.false_eq_true, ite_false, assocLast, ih]
      | true =>
        simp only [ite_true, ih]
        cases hrest : assocLast k rest with
        | some v => rfl
        | none =>
          cases hkeq : (k' == k) with
          | false => rfl
          | true =>
            have heq : k' = k := beq_iff_eq.mp hkeq
            subst heq
            rw [hasAssocKey_dedupLast] at hhas
            have hSome := assocLast_isSome_iff_hasAssocKey k' rest
            rw [hrest, hhas] at hSome
            cases hSome

theorem mem_dedupLast_iff_assocLast {α : Type} (l : List (String × α)) (k : String) (v : α) :
    (k, v) ∈ dedupLast l ↔ assocLast k l = some v := by
  induction l with
  | nil =>
    constructor
    · intro h; cases h
    · intro h; cases h
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [dedupLast, assocLast]
      cases hhas : hasAssocKey k' (dedupLast rest) with
      | true =>
        simp only [ite_true, ih]
        cases hrest : assocLast k rest with
        | some v'' => rfl
        | none =>
          cases hkeq : (k' == k) with
          | false => rfl
          | true =>
            have heq : k' = k := beq_iff_eq.mp hkeq
            subst heq
            rw [hasAssocKey_dedupLast] at hhas
            have hSome := assocLast_isSome_iff_hasAssocKey k' rest
            rw [hrest, hhas] at hSome
            cases hSome
      | false =>
        simp only [Bool.false_eq_true, ite_false, List.mem_cons, Prod.mk.injEq, ih]
        cases hrest : assocLast k rest with
        | some v'' =>
          constructor
          · rintro (⟨rfl, rfl⟩ | h)
            · rw [hasAssocKey_dedupLast] at hhas
              have hSome := assocLast_isSome_iff_hasAssocKey k rest
              rw [hrest, hhas] at hSome
              cases hSome
            · exact h
          · intro h; exact Or.inr h
        | none =>
          cases hkeq : (k' == k) with
          | false =>
            have hne : k' ≠ k := fun h => by rw [h, beq_self_eq_true] at hkeq; cases hkeq
            constructor
            · rintro (⟨rfl, _⟩ | h)
              · exact False.elim (hne rfl)
              · cases h
            · intro h; cases h
          | true =>
            have heq : k' = k := beq_iff_eq.mp hkeq
            subst heq
            simp only [ite_true, Option.some.injEq]
            constructor
            · rintro (⟨_, rfl⟩ | h)
              · rfl
              · cases h
            · intro h; exact Or.inl ⟨trivial, h.symm⟩

theorem assocLast_append {α : Type} (k : String) (l1 l2 : List (String × α)) :
    assocLast k (l1 ++ l2) =
      match assocLast k l2 with
      | some v => some v
      | none => assocLast k l1 := by
  induction l1 with
  | nil =>
    simp only [List.nil_append, assocLast]
    cases assocLast k l2 <;> rfl
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [List.cons_append, assocLast, ih]
      cases assocLast k l2 <;> rfl

theorem assocLast_filter_key {α : Type} (k : String) (f : String × α → Bool) (p : String → Bool)
    (hf : ∀ k' v', f (k', v') = p k') (l : List (String × α)) :
    assocLast k (l.filter f) = if p k then assocLast k l else none := by
  induction l with
  | nil =>
    simp only [List.filter, assocLast]
    cases p k <;> rfl
  | cons kv rest ih =>
    cases kv with
    | mk k' v' =>
      simp only [List.filter, hf k' v', assocLast]
      cases hpk' : p k' with
      | true =>
        simp only [assocLast, ih]
        cases hpk : p k with
        | true => simp only [ite_true]
        | false =>
          simp only [Bool.false_eq_true, ite_false]
          have hne : (k' == k) = false := by
            cases h : (k' == k)
            · rfl
            · have heq := beq_iff_eq.mp h; subst heq; rw [hpk] at hpk'; cases hpk'
          simp only [hne, Bool.false_eq_true, ite_false]
      | false =>
        rw [ih]
        cases hpk : p k with
        | false => rfl
        | true =>
          simp only [ite_true]
          have hne : (k' == k) = false := by
            cases h : (k' == k)
            · rfl
            · have heq := beq_iff_eq.mp h; subst heq; rw [hpk] at hpk'; cases hpk'
          cases assocLast k rest <;> simp only [hne, Bool.false_eq_true, ite_false]

theorem assocLast_map_val {α β : Type} (k : String) (f : String → α → β) (l : List (String × α)) :
    assocLast k (l.map (fun (k', v') => (k', f k' v'))) = (assocLast k l).map (f k) := by
  induction l with
  | nil => rfl
  | cons kv rest ih =>
    cases kv with
    | mk k' v' =>
      simp only [List.map, assocLast, ih]
      cases assocLast k rest with
      | some v => rfl
      | none =>
        cases hkeq : (k' == k) with
        | false => rfl
        | true =>
          have heq := beq_iff_eq.mp hkeq
          subst heq
          rfl

private theorem assocLast_pruneMounts_aux (k : String) (ds : List (String × Mount))
    (f : String × Mount → Option (String × Mount))
    (hf : ∀ k' cm, f (k', cm) =
      match assocLast k' ds with
      | none => none
      | some dm => some (k', { cm with options := if dm.options.isEmpty then [] else cm.options }))
    (l : List (String × Mount)) :
    assocLast k (l.filterMap f) =
    match assocLast k ds, assocLast k l with
    | some dm, some cm =>
      some { cm with options := if dm.options.isEmpty then [] else cm.options }
    | _, _ => none := by
  induction l with
  | nil =>
    simp only [List.filterMap, assocLast]
    cases assocLast k ds <;> rfl
  | cons kv rest ih =>
    cases kv with
    | mk k' cm' =>
      simp only [List.filterMap, hf k' cm', assocLast]
      cases hq' : assocLast k' ds with
      | none =>
        rw [ih]
        cases hqk : assocLast k ds with
        | none => rfl
        | some dm =>
          cases hrest : assocLast k rest with
          | some cm => rfl
          | none =>
            have hne : (k' == k) = false := by
              cases h : (k' == k)
              · rfl
              · have heq := beq_iff_eq.mp h; subst heq; rw [hqk] at hq'; cases hq'
            simp only [hne, Bool.false_eq_true, ite_false]
      | some dm' =>
        simp only [assocLast, ih]
        cases hqk : assocLast k ds with
        | none =>
          have hne : (k' == k) = false := by
            cases h : (k' == k)
            · rfl
            · have heq := beq_iff_eq.mp h; subst heq; rw [hqk] at hq'; cases hq'
          simp only [hne, Bool.false_eq_true, ite_false]
        | some dm =>
          cases hrest : assocLast k rest with
          | some cm => rfl
          | none =>
            cases hkeq : (k' == k) with
            | false => rfl
            | true =>
              have heq := beq_iff_eq.mp hkeq
              subst heq
              rw [hqk] at hq'
              cases hq'
              rfl

theorem assocLast_applyEnv (k : String) (cur ds : List (String × String)) :
    assocLast k (applyEnv cur ds) =
      match assocLast k ds with
      | some v => some v
      | none => assocLast k cur := by
  unfold applyEnv
  rw [assocLast_append, assocLast_dedupLast,
    assocLast_filter_key k _ (fun k' => (assocLast k' ds).isNone) (fun _ _ => rfl),
    assocLast_dedupLast]
  cases assocLast k ds <;> rfl

theorem assocLast_applyRefs (k : String) (cur ds : List (String × (String × String))) :
    assocLast k (applyRefs cur ds) =
      match assocLast k ds with
      | some v => some v
      | none => assocLast k cur := by
  unfold applyRefs
  rw [assocLast_append, assocLast_dedupLast,
    assocLast_filter_key k _ (fun k' => (assocLast k' ds).isNone) (fun _ _ => rfl),
    assocLast_dedupLast]
  cases assocLast k ds <;> rfl

theorem assocLast_applyMounts (k : String) (cur ds : List (String × Mount)) :
    assocLast k (applyMounts cur ds) =
      match assocLast k ds with
      | some dm => some (applyMount cur k dm)
      | none => assocLast k cur := by
  unfold applyMounts
  rw [assocLast_append, assocLast_map_val, assocLast_dedupLast,
    assocLast_filter_key k _ (fun k' => (assocLast k' ds).isNone) (fun _ _ => rfl),
    assocLast_dedupLast]
  cases assocLast k ds <;> rfl

theorem assocLast_pruneEnv (k : String) (cur ds : List (String × String)) :
    assocLast k (pruneEnv cur ds) =
      if (assocLast k ds).isSome then assocLast k cur else none := by
  unfold pruneEnv
  rw [assocLast_filter_key k _ (fun k' => (assocLast k' ds).isSome) (fun _ _ => rfl),
    assocLast_dedupLast]

theorem assocLast_pruneRefs (k : String) (cur ds : List (String × (String × String))) :
    assocLast k (pruneRefs cur ds) =
      if (assocLast k ds).isSome then assocLast k cur else none := by
  unfold pruneRefs
  rw [assocLast_filter_key k _ (fun k' => (assocLast k' ds).isSome) (fun _ _ => rfl),
    assocLast_dedupLast]

theorem assocLast_pruneMounts (k : String) (cur ds : List (String × Mount)) :
    assocLast k (pruneMounts cur ds) =
      match assocLast k ds, assocLast k cur with
      | some dm, some cm =>
        some { cm with options := if dm.options.isEmpty then [] else cm.options }
      | _, _ => none := by
  unfold pruneMounts
  rw [assocLast_pruneMounts_aux k ds _ (fun _ _ => rfl), assocLast_dedupLast]

theorem stringMapEqual_iff (a b : List (String × String)) :
    stringMapEqual a b = true ↔ ∀ k, assocLast k a = assocLast k b := by
  unfold stringMapEqual
  simp only [Bool.and_eq_true, List.all_eq_true, beq_iff_eq]
  constructor
  · rintro ⟨ha, hb⟩ k
    cases hka : hasAssocKey k a with
    | true =>
      obtain ⟨v, hv⟩ := (hasAssocKey_eq_true_iff k a).mp hka
      exact ha (k, v) hv
    | false =>
      cases hkb : hasAssocKey k b with
      | true =>
        obtain ⟨v, hv⟩ := (hasAssocKey_eq_true_iff k b).mp hkb
        exact hb (k, v) hv
      | false =>
        have haN : assocLast k a = none := by
          have h := assocLast_isSome_iff_hasAssocKey k a
          rw [hka] at h; cases h1 : assocLast k a with
          | none => rfl | some _ => rw [h1] at h; cases h
        have hbN : assocLast k b = none := by
          have h := assocLast_isSome_iff_hasAssocKey k b
          rw [hkb] at h; cases h1 : assocLast k b with
          | none => rfl | some _ => rw [h1] at h; cases h
        rw [haN, hbN]
  · intro h
    exact ⟨fun ⟨k, _⟩ _ => h k, fun ⟨k, _⟩ _ => h k⟩

theorem refMapEqual_iff (a b : List (String × (String × String))) :
    refMapEqual a b = true ↔ ∀ k, assocLast k a = assocLast k b := by
  unfold refMapEqual
  simp only [Bool.and_eq_true, List.all_eq_true, beq_iff_eq]
  constructor
  · rintro ⟨ha, hb⟩ k
    cases hka : hasAssocKey k a with
    | true =>
      obtain ⟨v, hv⟩ := (hasAssocKey_eq_true_iff k a).mp hka
      exact ha (k, v) hv
    | false =>
      cases hkb : hasAssocKey k b with
      | true =>
        obtain ⟨v, hv⟩ := (hasAssocKey_eq_true_iff k b).mp hkb
        exact hb (k, v) hv
      | false =>
        have haN : assocLast k a = none := by
          have h := assocLast_isSome_iff_hasAssocKey k a
          rw [hka] at h; cases h1 : assocLast k a with
          | none => rfl | some _ => rw [h1] at h; cases h
        have hbN : assocLast k b = none := by
          have h := assocLast_isSome_iff_hasAssocKey k b
          rw [hkb] at h; cases h1 : assocLast k b with
          | none => rfl | some _ => rw [h1] at h; cases h
        rw [haN, hbN]
  · intro h
    exact ⟨fun ⟨k, _⟩ _ => h k, fun ⟨k, _⟩ _ => h k⟩

theorem hasAssocPath_eq_true_iff (k : List String) (l : List (List String × String)) :
    hasAssocPath k l = true ↔ ∃ v, (k, v) ∈ l := by
  induction l with
  | nil =>
    constructor
    · intro h; cases h
    · intro ⟨_, hv⟩; cases hv
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [hasAssocPath, Bool.or_eq_true, beq_iff_eq, ih, List.mem_cons, Prod.mk.injEq]
      constructor
      · rintro (rfl | ⟨v, hv⟩)
        · exact ⟨v', Or.inl ⟨rfl, rfl⟩⟩
        · exact ⟨v, Or.inr hv⟩
      · rintro ⟨v, ⟨rfl, rfl⟩ | hv⟩
        · exact Or.inl rfl
        · exact Or.inr ⟨v, hv⟩

theorem assocLastPath_isSome_iff_hasAssocPath (k : List String) (l : List (List String × String)) :
    (assocLastPath k l).isSome = hasAssocPath k l := by
  induction l with
  | nil => rfl
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [assocLastPath, hasAssocPath]
      cases h : assocLastPath k rest with
      | none =>
        rw [h] at ih
        simp only [Option.isSome_none] at ih
        rw [← ih, Bool.or_false]
        cases (k' == k) <;> rfl
      | some v =>
        rw [h] at ih
        simp only [Option.isSome_some] at ih
        rw [← ih, Bool.or_true]
        rfl

theorem hasAssocPath_dedupLastPath (k : List String) (l : List (List String × String)) :
    hasAssocPath k (dedupLastPath l) = hasAssocPath k l := by
  induction l with
  | nil => rfl
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [dedupLastPath, hasAssocPath]
      cases hhas : hasAssocPath k' (dedupLastPath rest) with
      | false =>
        simp only [Bool.false_eq_true, ite_false, hasAssocPath, ih]
      | true =>
        simp only [ite_true]
        rw [ih]
        cases hkeq : (k' == k) with
        | false => simp only [Bool.false_or]
        | true =>
          have heq : k' = k := beq_iff_eq.mp hkeq
          subst heq
          rw [ih] at hhas
          rw [hhas, Bool.true_or]

theorem assocLastPath_dedupLastPath (k : List String) (l : List (List String × String)) :
    assocLastPath k (dedupLastPath l) = assocLastPath k l := by
  induction l with
  | nil => rfl
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [dedupLastPath, assocLastPath]
      cases hhas : hasAssocPath k' (dedupLastPath rest) with
      | false =>
        simp only [Bool.false_eq_true, ite_false, assocLastPath, ih]
      | true =>
        simp only [ite_true, ih]
        cases hrest : assocLastPath k rest with
        | some v => rfl
        | none =>
          cases hkeq : (k' == k) with
          | false => rfl
          | true =>
            have heq : k' = k := beq_iff_eq.mp hkeq
            subst heq
            rw [hasAssocPath_dedupLastPath] at hhas
            have hSome := assocLastPath_isSome_iff_hasAssocPath k' rest
            rw [hrest, hhas] at hSome
            cases hSome

theorem mem_dedupLastPath_iff_assocLastPath (l : List (List String × String))
    (k : List String) (v : String) :
    (k, v) ∈ dedupLastPath l ↔ assocLastPath k l = some v := by
  induction l with
  | nil =>
    constructor
    · intro h; cases h
    · intro h; cases h
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [dedupLastPath, assocLastPath]
      cases hhas : hasAssocPath k' (dedupLastPath rest) with
      | true =>
        simp only [ite_true, ih]
        cases hrest : assocLastPath k rest with
        | some v'' => rfl
        | none =>
          cases hkeq : (k' == k) with
          | false => rfl
          | true =>
            have heq : k' = k := beq_iff_eq.mp hkeq
            subst heq
            rw [hasAssocPath_dedupLastPath] at hhas
            have hSome := assocLastPath_isSome_iff_hasAssocPath k' rest
            rw [hrest, hhas] at hSome
            cases hSome
      | false =>
        simp only [Bool.false_eq_true, ite_false, List.mem_cons, Prod.mk.injEq, ih]
        cases hrest : assocLastPath k rest with
        | some v'' =>
          constructor
          · rintro (⟨rfl, rfl⟩ | h)
            · rw [hasAssocPath_dedupLastPath] at hhas
              have hSome := assocLastPath_isSome_iff_hasAssocPath k rest
              rw [hrest, hhas] at hSome
              cases hSome
            · exact h
          · intro h; exact Or.inr h
        | none =>
          cases hkeq : (k' == k) with
          | false =>
            have hne : k' ≠ k := fun h => by rw [h, beq_self_eq_true] at hkeq; cases hkeq
            constructor
            · rintro (⟨rfl, _⟩ | h)
              · exact False.elim (hne rfl)
              · cases h
            · intro h; cases h
          | true =>
            have heq : k' = k := beq_iff_eq.mp hkeq
            subst heq
            simp only [ite_true, Option.some.injEq]
            constructor
            · rintro (⟨_, rfl⟩ | h)
              · rfl
              · cases h
            · intro h; exact Or.inl ⟨trivial, h.symm⟩

theorem assocLastPath_append (k : List String) (l1 l2 : List (List String × String)) :
    assocLastPath k (l1 ++ l2) =
      match assocLastPath k l2 with
      | some v => some v
      | none => assocLastPath k l1 := by
  induction l1 with
  | nil =>
    simp only [List.nil_append, assocLastPath]
    cases assocLastPath k l2 <;> rfl
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [List.cons_append, assocLastPath, ih]
      cases assocLastPath k l2 <;> rfl

theorem assocLastPath_filter_key (k : List String) (f : List String × String → Bool)
    (p : List String → Bool) (hf : ∀ k' v', f (k', v') = p k')
    (l : List (List String × String)) :
    assocLastPath k (l.filter f) = if p k then assocLastPath k l else none := by
  induction l with
  | nil =>
    simp only [List.filter, assocLastPath]
    cases p k <;> rfl
  | cons kv rest ih =>
    cases kv with
    | mk k' v' =>
      simp only [List.filter, hf k' v', assocLastPath]
      cases hpk' : p k' with
      | true =>
        simp only [assocLastPath, ih]
        cases hpk : p k with
        | true => simp only [ite_true]
        | false =>
          simp only [Bool.false_eq_true, ite_false]
          have hne : (k' == k) = false := by
            cases h : (k' == k)
            · rfl
            · have heq := beq_iff_eq.mp h; subst heq; rw [hpk] at hpk'; cases hpk'
          simp only [hne, Bool.false_eq_true, ite_false]
      | false =>
        rw [ih]
        cases hpk : p k with
        | false => rfl
        | true =>
          simp only [ite_true]
          have hne : (k' == k) = false := by
            cases h : (k' == k)
            · rfl
            · have heq := beq_iff_eq.mp h; subst heq; rw [hpk] at hpk'; cases hpk'
          cases assocLastPath k rest <;> simp only [hne, Bool.false_eq_true, ite_false]

theorem assocLastPath_applyOpaqueLeaves (k : List String) (cur ds : List (List String × String)) :
    assocLastPath k (applyOpaqueLeaves cur ds) =
      match assocLastPath k ds with
      | some v => some v
      | none => assocLastPath k cur := by
  unfold applyOpaqueLeaves
  rw [assocLastPath_append, assocLastPath_dedupLastPath,
    assocLastPath_filter_key k _ (fun k' => (assocLastPath k' ds).isNone) (fun _ _ => rfl),
    assocLastPath_dedupLastPath]
  cases assocLastPath k ds <;> rfl

theorem assocLastPath_pruneOpaqueLeaves (k : List String) (cur ds : List (List String × String)) :
    assocLastPath k (pruneOpaqueLeaves cur ds) =
      if (assocLastPath k ds).isSome then assocLastPath k cur else none := by
  unfold pruneOpaqueLeaves
  rw [assocLastPath_filter_key k _ (fun k' => (assocLastPath k' ds).isSome) (fun _ _ => rfl),
    assocLastPath_dedupLastPath]

theorem opaqueLeafMapEqual_iff (a b : List (List String × String)) :
    opaqueLeafMapEqual a b = true ↔ ∀ k, assocLastPath k a = assocLastPath k b := by
  unfold opaqueLeafMapEqual
  simp only [Bool.and_eq_true, List.all_eq_true, beq_iff_eq]
  constructor
  · rintro ⟨ha, hb⟩ k
    cases hka : hasAssocPath k a with
    | true =>
      obtain ⟨v, hv⟩ := (hasAssocPath_eq_true_iff k a).mp hka
      exact ha (k, v) hv
    | false =>
      cases hkb : hasAssocPath k b with
      | true =>
        obtain ⟨v, hv⟩ := (hasAssocPath_eq_true_iff k b).mp hkb
        exact hb (k, v) hv
      | false =>
        have haN : assocLastPath k a = none := by
          have h := assocLastPath_isSome_iff_hasAssocPath k a
          rw [hka] at h; cases h1 : assocLastPath k a with
          | none => rfl | some _ => rw [h1] at h; cases h
        have hbN : assocLastPath k b = none := by
          have h := assocLastPath_isSome_iff_hasAssocPath k b
          rw [hkb] at h; cases h1 : assocLastPath k b with
          | none => rfl | some _ => rw [h1] at h; cases h
        rw [haN, hbN]
  · intro h
    exact ⟨fun ⟨k, _⟩ _ => h k, fun ⟨k, _⟩ _ => h k⟩

theorem validOpaqueLeafPaths_applyOpaqueLeaves {cur ds : List (List String × String)}
    (hCur : validOpaqueLeafPaths cur = true) (hDs : validOpaqueLeafPaths ds = true) :
    validOpaqueLeafPaths (applyOpaqueLeaves cur ds) = true := by
  unfold validOpaqueLeafPaths at hCur hDs ⊢
  simp only [List.all_eq_true] at hCur hDs ⊢
  intro ⟨p, v⟩ hmem
  have hAssoc := (mem_dedupLastPath_iff_assocLastPath _ p v).mp hmem
  rw [assocLastPath_applyOpaqueLeaves] at hAssoc
  cases hds : assocLastPath p ds with
  | some dv => exact hDs (p, dv) ((mem_dedupLastPath_iff_assocLastPath _ p dv).mpr hds)
  | none =>
    rw [hds] at hAssoc
    exact hCur (p, v) ((mem_dedupLastPath_iff_assocLastPath _ p v).mpr hAssoc)

theorem validOpaqueLeafPaths_pruneOpaqueLeaves {cur ds : List (List String × String)}
    (hCur : validOpaqueLeafPaths cur = true) :
    validOpaqueLeafPaths (pruneOpaqueLeaves cur ds) = true := by
  unfold validOpaqueLeafPaths at hCur ⊢
  simp only [List.all_eq_true] at hCur ⊢
  intro ⟨p, v⟩ hmem
  have hAssoc := (mem_dedupLastPath_iff_assocLastPath _ p v).mp hmem
  rw [assocLastPath_pruneOpaqueLeaves] at hAssoc
  split at hAssoc
  · exact hCur (p, v) ((mem_dedupLastPath_iff_assocLastPath _ p v).mpr hAssoc)
  · cases hAssoc

theorem hasRetiredOpaqueLeaves_eq_false_of_equal {ds cur : List (List String × String)}
    (hEq : opaqueLeafMapEqual ds cur = true) :
    hasRetiredOpaqueLeaves ds cur = false := by
  have hAll := (opaqueLeafMapEqual_iff ds cur).mp hEq
  unfold hasRetiredOpaqueLeaves
  rw [List.any_eq_false]
  intro ⟨p, v⟩ hmem
  have hhas : hasAssocPath p cur = true := (hasAssocPath_eq_true_iff p cur).mpr ⟨v, hmem⟩
  have hSome := assocLastPath_isSome_iff_hasAssocPath p cur
  rw [hhas, ← hAll p] at hSome
  cases hds : assocLastPath p ds with
  | none => rw [hds] at hSome; cases hSome
  | some _ => simp [hds]

theorem opaqueLeafMapEqual_applyOpaqueLeaves_of_not_retired {ds cur : List (List String × String)}
    (hNotRet : hasRetiredOpaqueLeaves ds cur = false) :
    opaqueLeafMapEqual ds (applyOpaqueLeaves cur ds) = true := by
  rw [opaqueLeafMapEqual_iff]
  intro p
  rw [assocLastPath_applyOpaqueLeaves]
  cases hds : assocLastPath p ds with
  | some v => rfl
  | none =>
    cases hcur : assocLastPath p cur with
    | none => rfl
    | some cv =>
      exfalso
      have hSome := assocLastPath_isSome_iff_hasAssocPath p cur
      rw [hcur] at hSome
      obtain ⟨v', hv'⟩ := (hasAssocPath_eq_true_iff p cur).mp hSome.symm
      have hF := List.any_eq_false.mp hNotRet (p, v') hv'
      simp [hds] at hF

theorem hasRetiredOpaqueLeaves_applyOpaqueLeaves (ds cur : List (List String × String)) :
    hasRetiredOpaqueLeaves ds (applyOpaqueLeaves cur ds) = hasRetiredOpaqueLeaves ds cur := by
  unfold hasRetiredOpaqueLeaves
  apply Bool.eq_iff_iff.mpr
  simp only [List.any_eq_true]
  constructor
  · rintro ⟨⟨p, v⟩, hmem, hNone⟩
    dsimp only at hNone
    have hhas := (hasAssocPath_eq_true_iff p _).mpr ⟨v, hmem⟩
    have hSome := assocLastPath_isSome_iff_hasAssocPath p (applyOpaqueLeaves cur ds)
    rw [hhas, assocLastPath_applyOpaqueLeaves] at hSome
    cases hds : assocLastPath p ds with
    | some _ => rw [hds] at hNone; cases hNone
    | none =>
      rw [hds, assocLastPath_isSome_iff_hasAssocPath] at hSome
      obtain ⟨v', hv'⟩ := (hasAssocPath_eq_true_iff p cur).mp hSome
      exact ⟨(p, v'), hv', hNone⟩
  · rintro ⟨⟨p, v⟩, hmem, hNone⟩
    dsimp only at hNone
    have hhas := (hasAssocPath_eq_true_iff p cur).mpr ⟨v, hmem⟩
    have hSome := assocLastPath_isSome_iff_hasAssocPath p cur
    rw [hhas] at hSome
    have hSome2 := assocLastPath_isSome_iff_hasAssocPath p (applyOpaqueLeaves cur ds)
    rw [assocLastPath_applyOpaqueLeaves] at hSome2
    cases hds : assocLastPath p ds with
    | some _ => rw [hds] at hNone; cases hNone
    | none =>
      rw [hds, hSome] at hSome2
      obtain ⟨v', hv'⟩ := (hasAssocPath_eq_true_iff p _).mp hSome2.symm
      exact ⟨(p, v'), hv', hNone⟩

theorem hasRetiredOpaqueLeaves_pruneOpaqueLeaves (ds cur : List (List String × String)) :
    hasRetiredOpaqueLeaves ds (pruneOpaqueLeaves cur ds) = false := by
  unfold hasRetiredOpaqueLeaves pruneOpaqueLeaves
  rw [List.any_eq_false]
  intro ⟨p, v⟩ hmem
  have hSome := (List.mem_filter.mp hmem).2
  cases hds : assocLastPath p ds <;> simp [hds] at hSome ⊢

theorem opaqueLeafMapEqual_pruneOpaqueLeaves_of_equal {ds cur : List (List String × String)}
    (hEq : opaqueLeafMapEqual ds cur = true) :
    opaqueLeafMapEqual ds (pruneOpaqueLeaves cur ds) = true := by
  have hAll := (opaqueLeafMapEqual_iff ds cur).mp hEq
  rw [opaqueLeafMapEqual_iff]
  intro p
  rw [assocLastPath_pruneOpaqueLeaves, ← hAll p]
  cases assocLastPath p ds <;> rfl

theorem mountMapEqual_iff (a b : List (String × Mount)) :
    mountMapEqual a b = true ↔
      ∀ k,
        (match assocLast k a, assocLast k b with
         | some am, some bm => mountEquiv am bm
         | none, none => true
         | _, _ => false) = true := by
  unfold mountMapEqual
  simp only [Bool.and_eq_true, List.all_eq_true]
  constructor
  · rintro ⟨ha, hb⟩ k
    cases hka : hasAssocKey k a with
    | true =>
      obtain ⟨v, hv⟩ := (hasAssocKey_eq_true_iff k a).mp hka
      exact ha (k, v) hv
    | false =>
      cases hkb : hasAssocKey k b with
      | true =>
        obtain ⟨v, hv⟩ := (hasAssocKey_eq_true_iff k b).mp hkb
        exact hb (k, v) hv
      | false =>
        have haN : assocLast k a = none := by
          have h := assocLast_isSome_iff_hasAssocKey k a
          rw [hka] at h; cases h1 : assocLast k a with
          | none => rfl | some _ => rw [h1] at h; cases h
        have hbN : assocLast k b = none := by
          have h := assocLast_isSome_iff_hasAssocKey k b
          rw [hkb] at h; cases h1 : assocLast k b with
          | none => rfl | some _ => rw [h1] at h; cases h
        rw [haN, hbN]
  · intro h
    exact ⟨fun ⟨k, _⟩ _ => h k, fun ⟨k, _⟩ _ => h k⟩

private theorem assocLast_pruneContainers_aux (k : String) (ds : List (String × ContainerSpec))
    (f : String × ContainerSpec → Option (String × ContainerSpec))
    (hf : ∀ k' cc, f (k', cc) =
      match assocLast k' ds with
      | none => none
      | some dc => some (k', pruneContainer cc dc))
    (l : List (String × ContainerSpec)) :
    assocLast k (l.filterMap f) =
    match assocLast k ds, assocLast k l with
    | some dc, some cc => some (pruneContainer cc dc)
    | _, _ => none := by
  induction l with
  | nil =>
    simp only [List.filterMap, assocLast]
    cases assocLast k ds <;> rfl
  | cons kv rest ih =>
    cases kv with
    | mk k' cc' =>
      simp only [List.filterMap, hf k' cc', assocLast]
      cases hq' : assocLast k' ds with
      | none =>
        rw [ih]
        cases hqk : assocLast k ds with
        | none => rfl
        | some dc =>
          cases hrest : assocLast k rest with
          | some cc => rfl
          | none =>
            have hne : (k' == k) = false := by
              cases h : (k' == k)
              · rfl
              · have heq := beq_iff_eq.mp h; subst heq; rw [hqk] at hq'; cases hq'
            simp only [hne, Bool.false_eq_true, ite_false]
      | some dc' =>
        simp only [assocLast, ih]
        cases hqk : assocLast k ds with
        | none =>
          have hne : (k' == k) = false := by
            cases h : (k' == k)
            · rfl
            · have heq := beq_iff_eq.mp h; subst heq; rw [hqk] at hq'; cases hq'
          simp only [hne, Bool.false_eq_true, ite_false]
        | some dc =>
          cases hrest : assocLast k rest with
          | some cc => rfl
          | none =>
            cases hkeq : (k' == k) with
            | false => rfl
            | true =>
              have heq := beq_iff_eq.mp hkeq
              subst heq
              rw [hqk] at hq'
              cases hq'
              rfl

theorem assocLast_applyContainers (k : String) (cur ds : List (String × ContainerSpec)) :
    assocLast k (applyContainers cur ds) =
      match assocLast k ds with
      | some dc => some (applyContainer cur k dc)
      | none => assocLast k cur := by
  unfold applyContainers
  rw [assocLast_append, assocLast_map_val, assocLast_dedupLast,
    assocLast_filter_key k _ (fun k' => (assocLast k' ds).isNone) (fun _ _ => rfl),
    assocLast_dedupLast]
  cases assocLast k ds <;> rfl

theorem assocLast_pruneContainers (k : String) (cur ds : List (String × ContainerSpec)) :
    assocLast k (pruneContainers cur ds) =
      match assocLast k ds, assocLast k cur with
      | some dc, some cc => some (pruneContainer cc dc)
      | _, _ => none := by
  unfold pruneContainers
  rw [assocLast_pruneContainers_aux k ds _ (fun _ _ => rfl), assocLast_dedupLast]

theorem containerMapEquivalent_iff (a b : List (String × ContainerSpec)) :
    containerMapEquivalent a b = true ↔
      ∀ k,
        (match assocLast k a, assocLast k b with
         | some ac, some bc => containerSpecEquivalent ac bc
         | none, none => true
         | _, _ => false) = true := by
  unfold containerMapEquivalent
  simp only [Bool.and_eq_true, List.all_eq_true]
  constructor
  · rintro ⟨ha, hb⟩ k
    cases hka : hasAssocKey k a with
    | true =>
      obtain ⟨v, hv⟩ := (hasAssocKey_eq_true_iff k a).mp hka
      exact ha (k, v) hv
    | false =>
      cases hkb : hasAssocKey k b with
      | true =>
        obtain ⟨v, hv⟩ := (hasAssocKey_eq_true_iff k b).mp hkb
        exact hb (k, v) hv
      | false =>
        have haN : assocLast k a = none := by
          have h := assocLast_isSome_iff_hasAssocKey k a
          rw [hka] at h; cases h1 : assocLast k a with
          | none => rfl | some _ => rw [h1] at h; cases h
        have hbN : assocLast k b = none := by
          have h := assocLast_isSome_iff_hasAssocKey k b
          rw [hkb] at h; cases h1 : assocLast k b with
          | none => rfl | some _ => rw [h1] at h; cases h
        rw [haN, hbN]
  · intro h
    exact ⟨fun ⟨k, _⟩ _ => h k, fun ⟨k, _⟩ _ => h k⟩

theorem hasRetiredContainerFields_self (c : ContainerSpec) :
    hasRetiredContainerFields c c = false := by
  unfold hasRetiredContainerFields
  dsimp only
  simp only [Bool.or_eq_false_iff]
  refine ⟨⟨⟨⟨?_, ?_⟩, ?_⟩, ?_⟩, ?_⟩
  · rw [List.any_eq_false]
    intro ⟨k, v⟩ hmem
    have hhas : hasAssocKey k c.env = true := (hasAssocKey_eq_true_iff k c.env).mpr ⟨v, hmem⟩
    have hSome := assocLast_isSome_iff_hasAssocKey k c.env
    rw [hhas] at hSome
    cases h : assocLast k c.env with
    | none => rw [h] at hSome; cases hSome
    | some _ => simp
  · rw [List.any_eq_false]
    intro ⟨k, m⟩ hmem
    have hAssoc := (mem_dedupLast_iff_assocLast _ k m).mp hmem
    dsimp only
    rw [hAssoc]
    cases hopt : m.options.isEmpty <;> simp [hopt]
  · cases c.command.isEmpty <;> rfl
  · cases c.args.isEmpty <;> rfl
  · cases h : (c.workingDir == "") <;> simp [bne, h]

theorem containerSpecEquivalent_not_hasRetired (dc cc : ContainerSpec)
    (hEq : containerSpecEquivalent dc cc = true) :
    hasRetiredContainerFields dc cc = false := by
  unfold containerSpecEquivalent at hEq
  simp only [Bool.and_eq_true, beq_iff_eq] at hEq
  obtain ⟨⟨⟨⟨⟨⟨_, _⟩, hWd⟩, hCmd⟩, hArgs⟩, hEnv⟩, hMnt⟩ := hEq
  have hEnvEq := (stringMapEqual_iff dc.env cc.env).mp hEnv
  have hMntEq := (mountMapEqual_iff dc.mounts cc.mounts).mp hMnt
  unfold hasRetiredContainerFields
  dsimp only
  simp only [Bool.or_eq_false_iff]
  refine ⟨⟨⟨⟨?_, ?_⟩, ?_⟩, ?_⟩, ?_⟩
  · rw [List.any_eq_false]
    intro ⟨k, v⟩ hmem
    have hhas : hasAssocKey k cc.env = true := (hasAssocKey_eq_true_iff k cc.env).mpr ⟨v, hmem⟩
    have hSome := assocLast_isSome_iff_hasAssocKey k cc.env
    rw [hhas, ← hEnvEq k] at hSome
    cases hds : assocLast k dc.env with
    | none => rw [hds] at hSome; cases hSome
    | some _ => simp
  · rw [List.any_eq_false]
    intro ⟨k, cm⟩ hmem
    have hCur := (mem_dedupLast_iff_assocLast _ k cm).mp hmem
    have hm := hMntEq k
    rw [hCur] at hm
    cases hds : assocLast k dc.mounts with
    | none => rw [hds] at hm; cases hm
    | some dm =>
      rw [hds] at hm
      unfold mountEquiv at hm
      simp only [Bool.and_eq_true, beq_iff_eq] at hm
      simp only [hm.2]
      cases cm.options.isEmpty <;> simp
  · rw [hCmd]; cases cc.command.isEmpty <;> rfl
  · rw [hArgs]; cases cc.args.isEmpty <;> rfl
  · rw [hWd]; cases h : (cc.workingDir == "") <;> simp [bne, h]

theorem applyContainer_equiv_of_not_retired (cur : List (String × ContainerSpec))
    (name : String) (dc : ContainerSpec)
    (hNotRet : ∀ cc, assocLast name cur = some cc → hasRetiredContainerFields dc cc = false) :
    containerSpecEquivalent dc (applyContainer cur name dc) = true := by
  unfold applyContainer
  cases hcur : assocLast name cur with
  | none => exact containerSpecEquivalent_refl dc
  | some cc =>
    have hNR := hNotRet cc hcur
    unfold hasRetiredContainerFields at hNR
    simp only [Bool.or_eq_false_iff] at hNR
    obtain ⟨⟨⟨⟨hRetEnv, hRetMnt⟩, hRetCmd⟩, hRetArgs⟩, hRetWd⟩ := hNR
    unfold containerSpecEquivalent
    dsimp only
    have hCmdEq : (if dc.command.isEmpty then cc.command else dc.command) = dc.command := by
      cases h : dc.command.isEmpty with
      | false => rfl
      | true =>
        rw [h, Bool.and_true, Bool.not_eq_false'] at hRetCmd
        cases hc : cc.command with
        | nil =>
          cases hd : dc.command with
          | nil => rfl
          | cons _ _ => rw [hd] at h; cases h
        | cons _ _ => rw [hc] at hRetCmd; cases hRetCmd
    have hArgsEq : (if dc.args.isEmpty then cc.args else dc.args) = dc.args := by
      cases h : dc.args.isEmpty with
      | false => rfl
      | true =>
        rw [h, Bool.and_true, Bool.not_eq_false'] at hRetArgs
        cases hc : cc.args with
        | nil =>
          cases hd : dc.args with
          | nil => rfl
          | cons _ _ => rw [hd] at h; cases h
        | cons _ _ => rw [hc] at hRetArgs; cases hRetArgs
    have hWdEq : (if dc.workingDir == "" then cc.workingDir else dc.workingDir) = dc.workingDir := by
      cases h : (dc.workingDir == "") with
      | false => rfl
      | true =>
        rw [h, Bool.and_true] at hRetWd
        have hdw : dc.workingDir = "" := beq_iff_eq.mp h
        have hcw : cc.workingDir = "" := by
          cases h1 : (cc.workingDir == "") with
          | true => exact beq_iff_eq.mp h1
          | false => simp [bne, h1] at hRetWd
        simp only [ite_true, hdw, hcw]
    have hEnvEq : stringMapEqual dc.env (applyEnv cc.env dc.env) = true := by
      rw [stringMapEqual_iff]
      intro k
      rw [assocLast_applyEnv]
      cases hds : assocLast k dc.env with
      | some v => rfl
      | none =>
        cases hc : assocLast k cc.env with
        | none => rfl
        | some cv =>
          exfalso
          have hSome := assocLast_isSome_iff_hasAssocKey k cc.env
          rw [hc] at hSome
          obtain ⟨v', hv'⟩ := (hasAssocKey_eq_true_iff k cc.env).mp hSome.symm
          have hF := List.any_eq_false.mp hRetEnv (k, v') hv'
          simp [hds] at hF
    have hMntEq : mountMapEqual dc.mounts (applyMounts cc.mounts dc.mounts) = true := by
      rw [mountMapEqual_iff]
      intro k
      rw [assocLast_applyMounts]
      cases hds : assocLast k dc.mounts with
      | none =>
        cases hc : assocLast k cc.mounts with
        | none => rfl
        | some cm =>
          exfalso
          have hmem := (mem_dedupLast_iff_assocLast _ k cm).mpr hc
          have hF := List.any_eq_false.mp hRetMnt (k, cm) hmem
          simp [hds] at hF
      | some dm =>
        unfold applyMount mountEquiv
        simp only [beq_self_eq_true, Bool.true_and]
        cases hdmOpt : dm.options.isEmpty with
        | false => simp only [Bool.false_eq_true, ite_false, beq_self_eq_true]
        | true =>
          simp only [ite_true]
          have hdmNil : dm.options = [] := by
            cases h : dm.options with
            | nil => rfl | cons _ _ => rw [h] at hdmOpt; cases hdmOpt
          cases hc : assocLast k cc.mounts with
          | none => rw [hdmNil]; rfl
          | some cm =>
            have hcmOpt : cm.options.isEmpty = true := by
              cases h : cm.options.isEmpty with
              | true => rfl
              | false =>
                exfalso
                have hmem := (mem_dedupLast_iff_assocLast _ k cm).mpr hc
                have hF := List.any_eq_false.mp hRetMnt (k, cm) hmem
                simp [hds, h, hdmOpt] at hF
            have hcmNil : cm.options = [] := by
              cases h : cm.options with
              | nil => rfl | cons _ _ => rw [h] at hcmOpt; cases hcmOpt
            dsimp only
            rw [hdmNil, hcmNil]
            rfl
    simp only [hWdEq, hCmdEq, hArgsEq, hEnvEq, hMntEq, beq_self_eq_true, Bool.and_self]

theorem hasRetiredContainerFields_applyContainer (cur : List (String × ContainerSpec))
    (name : String) (dc cc : ContainerSpec) (hCur : assocLast name cur = some cc) :
    hasRetiredContainerFields dc (applyContainer cur name dc) = hasRetiredContainerFields dc cc := by
  unfold hasRetiredContainerFields applyContainer
  rw [hCur]
  dsimp only
  have hEnv : (applyEnv cc.env dc.env).any (fun x => (assocLast x.1 dc.env).isNone) =
      cc.env.any (fun x => (assocLast x.1 dc.env).isNone) := by
    apply Bool.eq_iff_iff.mpr
    simp only [List.any_eq_true]
    constructor
    · rintro ⟨⟨k, v⟩, hmem, hNone⟩
      dsimp only at hNone
      have hhas := (hasAssocKey_eq_true_iff k _).mpr ⟨v, hmem⟩
      have hSome := assocLast_isSome_iff_hasAssocKey k (applyEnv cc.env dc.env)
      rw [hhas, assocLast_applyEnv] at hSome
      cases hds : assocLast k dc.env with
      | some _ => rw [hds] at hNone; cases hNone
      | none =>
        rw [hds, assocLast_isSome_iff_hasAssocKey] at hSome
        obtain ⟨v', hv'⟩ := (hasAssocKey_eq_true_iff k cc.env).mp hSome
        exact ⟨(k, v'), hv', hNone⟩
    · rintro ⟨⟨k, v⟩, hmem, hNone⟩
      dsimp only at hNone
      have hhas := (hasAssocKey_eq_true_iff k cc.env).mpr ⟨v, hmem⟩
      have hSome := assocLast_isSome_iff_hasAssocKey k cc.env
      rw [hhas] at hSome
      have hSome2 := assocLast_isSome_iff_hasAssocKey k (applyEnv cc.env dc.env)
      rw [assocLast_applyEnv] at hSome2
      cases hds : assocLast k dc.env with
      | some _ => rw [hds] at hNone; cases hNone
      | none =>
        rw [hds, hSome] at hSome2
        obtain ⟨v', hv'⟩ := (hasAssocKey_eq_true_iff k _).mp hSome2.symm
        exact ⟨(k, v'), hv', hNone⟩
  have hMnt : (dedupLast (applyMounts cc.mounts dc.mounts)).any (fun x =>
        match assocLast x.1 dc.mounts with
        | none => true
        | some dm => !x.2.options.isEmpty && dm.options.isEmpty) =
      (dedupLast cc.mounts).any (fun x =>
        match assocLast x.1 dc.mounts with
        | none => true
        | some dm => !x.2.options.isEmpty && dm.options.isEmpty) := by
    apply Bool.eq_iff_iff.mpr
    simp only [List.any_eq_true]
    constructor
    · rintro ⟨⟨k, m⟩, hmem, hBad⟩
      dsimp only at hBad
      have hAssoc := (mem_dedupLast_iff_assocLast _ k m).mp hmem
      rw [assocLast_applyMounts] at hAssoc
      cases hds : assocLast k dc.mounts with
      | none =>
        rw [hds] at hAssoc
        exact ⟨(k, m), (mem_dedupLast_iff_assocLast _ k m).mpr hAssoc, by dsimp only; rw [hds]⟩
      | some dm =>
        rw [hds] at hAssoc hBad
        cases hAssoc
        unfold applyMount at hBad
        dsimp only at hBad
        cases hdmOpt : dm.options.isEmpty with
        | false => simp [hdmOpt] at hBad
        | true =>
          simp only [hdmOpt, ite_true, Bool.and_true] at hBad
          cases hc : assocLast k cc.mounts with
          | none => rw [hc] at hBad; cases hBad
          | some cm =>
            rw [hc] at hBad
            exact ⟨(k, cm), (mem_dedupLast_iff_assocLast _ k cm).mpr hc, by simp [hds, hdmOpt, hBad]⟩
    · rintro ⟨⟨k, cm⟩, hmem, hBad⟩
      dsimp only at hBad
      have hc := (mem_dedupLast_iff_assocLast _ k cm).mp hmem
      cases hds : assocLast k dc.mounts with
      | none =>
        have hAssoc : assocLast k (applyMounts cc.mounts dc.mounts) = some cm := by
          rw [assocLast_applyMounts, hds, hc]
        exact ⟨(k, cm), (mem_dedupLast_iff_assocLast _ k cm).mpr hAssoc, by dsimp only; rw [hds]⟩
      | some dm =>
        rw [hds] at hBad
        simp only [Bool.and_eq_true] at hBad
        have hAssoc : assocLast k (applyMounts cc.mounts dc.mounts) =
            some (applyMount cc.mounts k dm) := by
          rw [assocLast_applyMounts, hds]
        refine ⟨(k, applyMount cc.mounts k dm), (mem_dedupLast_iff_assocLast _ k _).mpr hAssoc, ?_⟩
        simp only [hds, applyMount, hBad.2, ite_true, hc, hBad.1, Bool.and_self]
  have hCmd : (!(if dc.command.isEmpty then cc.command else dc.command).isEmpty &&
        dc.command.isEmpty) =
      (!cc.command.isEmpty && dc.command.isEmpty) := by
    cases dc.command.isEmpty <;> simp
  have hArgs : (!(if dc.args.isEmpty then cc.args else dc.args).isEmpty &&
        dc.args.isEmpty) =
      (!cc.args.isEmpty && dc.args.isEmpty) := by
    cases dc.args.isEmpty <;> simp
  have hWd : ((if dc.workingDir == "" then cc.workingDir else dc.workingDir) != "" &&
        dc.workingDir == "") =
      (cc.workingDir != "" && dc.workingDir == "") := by
    cases (dc.workingDir == "") <;> simp
  rw [hEnv, hCmd, hArgs, hWd]
  congr 1; congr 1; congr 1; congr 1

theorem hasRetiredContainerFields_pruneContainer (dc cc : ContainerSpec) :
    hasRetiredContainerFields dc (pruneContainer cc dc) = false := by
  unfold hasRetiredContainerFields pruneContainer
  dsimp only
  simp only [Bool.or_eq_false_iff]
  refine ⟨⟨⟨⟨?_, ?_⟩, ?_⟩, ?_⟩, ?_⟩
  · rw [List.any_eq_false]
    intro ⟨k, v⟩ hmem
    unfold pruneEnv at hmem
    have hSome := (List.mem_filter.mp hmem).2
    cases hds : assocLast k dc.env <;> simp [hds] at hSome ⊢
  · rw [List.any_eq_false]
    intro ⟨k, m⟩ hmem
    have hAssoc := (mem_dedupLast_iff_assocLast _ k m).mp hmem
    rw [assocLast_pruneMounts] at hAssoc
    cases hds : assocLast k dc.mounts with
    | none => rw [hds] at hAssoc; cases hAssoc
    | some dm =>
      cases hc : assocLast k cc.mounts with
      | none => rw [hds, hc] at hAssoc; cases hAssoc
      | some cm =>
        rw [hds, hc] at hAssoc
        cases hAssoc
        cases hopt : dm.options.isEmpty <;> simp [hopt]
  · cases dc.command.isEmpty <;> simp
  · cases dc.args.isEmpty <;> simp
  · cases (dc.workingDir == "") <;> simp

theorem pruneContainer_preserves_equiv (dc cc : ContainerSpec)
    (hEq : containerSpecEquivalent dc cc = true) :
    containerSpecEquivalent dc (pruneContainer cc dc) = true := by
  unfold containerSpecEquivalent at hEq ⊢
  unfold pruneContainer
  dsimp only
  simp only [Bool.and_eq_true, beq_iff_eq] at hEq
  obtain ⟨⟨⟨⟨⟨⟨hOrd, hImg⟩, hWd⟩, hCmd⟩, hArgs⟩, hEnv⟩, hMnt⟩ := hEq
  have hEnvEq : stringMapEqual dc.env (pruneEnv cc.env dc.env) = true := by
    have hE := (stringMapEqual_iff dc.env cc.env).mp hEnv
    rw [stringMapEqual_iff]
    intro k
    rw [assocLast_pruneEnv, ← hE k]
    cases assocLast k dc.env <;> rfl
  have hMntEq : mountMapEqual dc.mounts (pruneMounts cc.mounts dc.mounts) = true := by
    have hM := (mountMapEqual_iff dc.mounts cc.mounts).mp hMnt
    rw [mountMapEqual_iff]
    intro k
    have hk := hM k
    rw [assocLast_pruneMounts]
    cases hds : assocLast k dc.mounts with
    | none => rfl
    | some dm =>
      rw [hds] at hk
      cases hc : assocLast k cc.mounts with
      | none => rw [hc] at hk; cases hk
      | some cm =>
        rw [hc] at hk
        unfold mountEquiv at hk ⊢
        simp only [Bool.and_eq_true, beq_iff_eq] at hk
        obtain ⟨⟨⟨hSrc, hDst⟩, hMt⟩, hOpt⟩ := hk
        simp only [hSrc, hDst, hMt, beq_self_eq_true, Bool.true_and]
        cases hde : dm.options.isEmpty with
        | false => simp [hOpt]
        | true =>
          have hdmNil : dm.options = [] := by
            cases h : dm.options with
            | nil => rfl | cons _ _ => rw [h] at hde; cases hde
          simp [hdmNil]
  have hCmdEq : (if dc.command.isEmpty then [] else cc.command) = dc.command := by
    rw [← hCmd]
    cases dc.command <;> rfl
  have hArgsEq : (if dc.args.isEmpty then [] else cc.args) = dc.args := by
    rw [← hArgs]
    cases dc.args <;> rfl
  have hWdEq : (if dc.workingDir == "" then "" else cc.workingDir) = dc.workingDir := by
    rw [← hWd]
    cases h : (dc.workingDir == "") with
    | false => rfl
    | true => exact (beq_iff_eq.mp h).symm
  simp only [hOrd, hImg, hWdEq, hCmdEq, hArgsEq, hEnvEq, hMntEq, beq_self_eq_true, Bool.and_self]

theorem validSpecMapKeys_applyUnitOwnedSpec {cur ds : UnitSpec}
    (hCur : validSpecMapKeys cur.unitTemplate cur.refs = true)
    (hDs : validSpecMapKeys ds.unitTemplate ds.refs = true) :
    validSpecMapKeys (applyUnitOwnedSpec cur ds).unitTemplate (applyUnitOwnedSpec cur ds).refs = true := by
  unfold validSpecMapKeys at hCur hDs ⊢
  unfold applyUnitOwnedSpec UnitSpec.unitTemplate at *
  dsimp only at *
  simp only [Bool.and_eq_true, List.all_eq_true] at hCur hDs ⊢
  obtain ⟨⟨⟨hCurC, hCurR⟩, hCurD⟩, hCurT⟩ := hCur
  obtain ⟨⟨⟨hDsC, hDsR⟩, hDsD⟩, hDsT⟩ := hDs
  refine ⟨⟨⟨fun ⟨name, c⟩ hmem => ?_, fun ⟨k, v⟩ hmem => ?_⟩,
      validOpaqueLeafPaths_applyOpaqueLeaves hCurD hDsD⟩,
      validOpaqueLeafPaths_applyOpaqueLeaves hCurT hDsT⟩
  · have hAssoc := (mem_dedupLast_iff_assocLast _ name c).mp hmem
    rw [assocLast_applyContainers] at hAssoc
    cases hds : assocLast name ds.containers with
    | none =>
      rw [hds] at hAssoc
      exact hCurC (name, c) ((mem_dedupLast_iff_assocLast _ name c).mpr hAssoc)
    | some dc =>
      rw [hds] at hAssoc
      cases hAssoc
      have hDsK := hDsC (name, dc) ((mem_dedupLast_iff_assocLast _ name dc).mpr hds)
      unfold applyContainer
      cases hc : assocLast name cur.containers with
      | none => exact hDsK
      | some cc =>
        have hCurK := hCurC (name, cc) ((mem_dedupLast_iff_assocLast _ name cc).mpr hc)
        unfold validContainerMapKeys at hDsK hCurK ⊢
        simp only [Bool.and_eq_true, List.all_eq_true] at hDsK hCurK ⊢
        refine ⟨hDsK.1, ⟨fun ⟨k, v⟩ hm => ?_, fun ⟨k, m⟩ hm => ?_⟩⟩
        · have hA := (mem_dedupLast_iff_assocLast _ k v).mp hm
          rw [assocLast_applyEnv] at hA
          cases hd : assocLast k dc.env with
          | some dv => exact hDsK.2.1 (k, dv) ((mem_dedupLast_iff_assocLast _ k dv).mpr hd)
          | none =>
            rw [hd] at hA
            exact hCurK.2.1 (k, v) ((mem_dedupLast_iff_assocLast _ k v).mpr hA)
        · have hA := (mem_dedupLast_iff_assocLast _ k m).mp hm
          rw [assocLast_applyMounts] at hA
          cases hd : assocLast k dc.mounts with
          | some dm => exact hDsK.2.2 (k, dm) ((mem_dedupLast_iff_assocLast _ k dm).mpr hd)
          | none =>
            rw [hd] at hA
            exact hCurK.2.2 (k, m) ((mem_dedupLast_iff_assocLast _ k m).mpr hA)
  · have hAssoc := (mem_dedupLast_iff_assocLast _ k v).mp hmem
    rw [assocLast_applyRefs] at hAssoc
    cases hds : assocLast k ds.refs with
    | some dv => exact hDsR (k, dv) ((mem_dedupLast_iff_assocLast _ k dv).mpr hds)
    | none =>
      rw [hds] at hAssoc
      exact hCurR (k, v) ((mem_dedupLast_iff_assocLast _ k v).mpr hAssoc)

theorem validSpecMapKeys_pruneUnitOwnedSpec {cur ds : UnitSpec}
    (hCur : validSpecMapKeys cur.unitTemplate cur.refs = true) :
    validSpecMapKeys (pruneUnitOwnedSpec cur ds).unitTemplate (pruneUnitOwnedSpec cur ds).refs = true := by
  unfold validSpecMapKeys at hCur ⊢
  unfold pruneUnitOwnedSpec UnitSpec.unitTemplate at *
  dsimp only at *
  simp only [Bool.and_eq_true, List.all_eq_true] at hCur ⊢
  obtain ⟨⟨⟨hCurC, hCurR⟩, hCurD⟩, hCurT⟩ := hCur
  refine ⟨⟨⟨fun ⟨name, c⟩ hmem => ?_, fun ⟨k, v⟩ hmem => ?_⟩,
      validOpaqueLeafPaths_pruneOpaqueLeaves hCurD⟩,
      validOpaqueLeafPaths_pruneOpaqueLeaves hCurT⟩
  · have hAssoc := (mem_dedupLast_iff_assocLast _ name c).mp hmem
    rw [assocLast_pruneContainers] at hAssoc
    cases hds : assocLast name ds.containers with
    | none => rw [hds] at hAssoc; cases hAssoc
    | some dc =>
      cases hc : assocLast name cur.containers with
      | none => rw [hds, hc] at hAssoc; cases hAssoc
      | some cc =>
        rw [hds, hc] at hAssoc
        cases hAssoc
        have hCurK := hCurC (name, cc) ((mem_dedupLast_iff_assocLast _ name cc).mpr hc)
        unfold validContainerMapKeys at hCurK ⊢
        unfold pruneContainer
        dsimp only at hCurK ⊢
        simp only [Bool.and_eq_true, List.all_eq_true] at hCurK ⊢
        refine ⟨hCurK.1, ⟨fun ⟨k, v⟩ hm => ?_, fun ⟨k, m⟩ hm => ?_⟩⟩
        · have hA := (mem_dedupLast_iff_assocLast _ k v).mp hm
          rw [assocLast_pruneEnv] at hA
          split at hA
          · exact hCurK.2.1 (k, v) ((mem_dedupLast_iff_assocLast _ k v).mpr hA)
          · cases hA
        · have hA := (mem_dedupLast_iff_assocLast _ k m).mp hm
          rw [assocLast_pruneMounts] at hA
          cases hd : assocLast k dc.mounts with
          | none => rw [hd] at hA; cases hA
          | some dm =>
            cases hm0 : assocLast k cc.mounts with
            | none => rw [hd, hm0] at hA; cases hA
            | some cm =>
              exact hCurK.2.2 (k, cm) ((mem_dedupLast_iff_assocLast _ k cm).mpr hm0)
  · have hAssoc := (mem_dedupLast_iff_assocLast _ k v).mp hmem
    rw [assocLast_pruneRefs] at hAssoc
    split at hAssoc
    · exact hCurR (k, v) ((mem_dedupLast_iff_assocLast _ k v).mpr hAssoc)
    · cases hAssoc

theorem unitOwnedSpecMatches_not_hasRetired (ds cur : UnitSpec)
    (hMatch : unitOwnedSpecMatches ds cur = true) :
    hasRetiredUnitOwnedFields ds cur = false := by
  unfold unitOwnedSpecMatches templateEquivalent at hMatch
  simp only [Bool.and_eq_true, beq_iff_eq] at hMatch
  obtain ⟨⟨hOwn, hRefs⟩, ⟨⟨⟨⟨⟨⟨⟨⟨hCont, _⟩, _⟩, _⟩, _⟩, _⟩, _⟩, hDev⟩, hTopo⟩⟩ := hMatch
  have hRefEq := (refMapEqual_iff ds.refs cur.refs).mp hRefs
  have hContEq := (containerMapEquivalent_iff ds.containers cur.containers).mp hCont
  unfold hasRetiredUnitOwnedFields
  dsimp only
  simp only [Bool.or_eq_false_iff]
  refine ⟨⟨⟨?_, ?_⟩, hasRetiredOpaqueLeaves_eq_false_of_equal hDev⟩,
      hasRetiredOpaqueLeaves_eq_false_of_equal hTopo⟩
  · rw [List.any_eq_false]
    intro ⟨k, v⟩ hmem
    have hhas : hasAssocKey k cur.refs = true := (hasAssocKey_eq_true_iff k cur.refs).mpr ⟨v, hmem⟩
    have hSome := assocLast_isSome_iff_hasAssocKey k cur.refs
    rw [hhas, ← hRefEq k] at hSome
    cases hds : assocLast k ds.refs with
    | none => rw [hds] at hSome; cases hSome
    | some _ => simp
  · rw [List.any_eq_false]
    intro ⟨name, cc⟩ hmem
    have hCur := (mem_dedupLast_iff_assocLast _ name cc).mp hmem
    have hc := hContEq name
    rw [hCur] at hc
    cases hds : assocLast name ds.containers with
    | none => rw [hds] at hc; cases hc
    | some dc =>
      rw [hds] at hc
      simp [containerSpecEquivalent_not_hasRetired dc cc hc]

/-- Lemma M1: `applyUnitOwnedSpec` produces an exact match when no retired leaves exist
    and `ds.owner` is non-empty. -/
theorem applyUnitOwnedSpec_matches_of_not_retired (ds cur : UnitSpec)
    (hOwn : ds.owner.isEmpty = false)
    (hNotRet : hasRetiredUnitOwnedFields ds cur = false) :
    unitOwnedSpecMatches ds (applyUnitOwnedSpec cur ds) = true := by
  unfold hasRetiredUnitOwnedFields at hNotRet
  simp only [Bool.or_eq_false_iff] at hNotRet
  obtain ⟨⟨⟨hRetRef, hRetCont⟩, hRetDev⟩, hRetTopo⟩ := hNotRet
  unfold unitOwnedSpecMatches templateEquivalent applyUnitOwnedSpec UnitSpec.unitTemplate
  simp only [hOwn, Bool.false_eq_true, ite_false, beq_self_eq_true, Bool.true_and, Bool.and_true]
  have hRefEq : refMapEqual ds.refs (applyRefs cur.refs ds.refs) = true := by
    rw [refMapEqual_iff]
    intro k
    rw [assocLast_applyRefs]
    cases hds : assocLast k ds.refs with
    | some v => rfl
    | none =>
      cases hcur : assocLast k cur.refs with
      | none => rfl
      | some cv =>
        exfalso
        have hSome := assocLast_isSome_iff_hasAssocKey k cur.refs
        rw [hcur] at hSome
        obtain ⟨v', hv'⟩ := (hasAssocKey_eq_true_iff k cur.refs).mp hSome.symm
        have hF := List.any_eq_false.mp hRetRef (k, v') hv'
        simp [hds] at hF
  have hContEq : containerMapEquivalent ds.containers (applyContainers cur.containers ds.containers) = true := by
    rw [containerMapEquivalent_iff]
    intro name
    rw [assocLast_applyContainers]
    cases hds : assocLast name ds.containers with
    | none =>
      cases hcur : assocLast name cur.containers with
      | none => rfl
      | some cc =>
        exfalso
        have hmem := (mem_dedupLast_iff_assocLast _ name cc).mpr hcur
        have hF := List.any_eq_false.mp hRetCont (name, cc) hmem
        simp [hds] at hF
    | some dc =>
      exact applyContainer_equiv_of_not_retired cur.containers name dc fun cc hcur => by
        have hmem := (mem_dedupLast_iff_assocLast _ name cc).mpr hcur
        have hF := List.any_eq_false.mp hRetCont (name, cc) hmem
        simpa [hds] using hF
  have hDevEq := opaqueLeafMapEqual_applyOpaqueLeaves_of_not_retired hRetDev
  have hTopoEq := opaqueLeafMapEqual_applyOpaqueLeaves_of_not_retired hRetTopo
  simp only [hRefEq, hContEq, hDevEq, hTopoEq, Bool.and_self]

/-- Lemma M2(a): `applyUnitOwnedSpec` preserves `hasRetiredUnitOwnedFields`. -/
theorem hasRetiredUnitOwnedFields_applyUnitOwnedSpec (ds cur : UnitSpec) :
    hasRetiredUnitOwnedFields ds (applyUnitOwnedSpec cur ds) = hasRetiredUnitOwnedFields ds cur := by
  unfold hasRetiredUnitOwnedFields applyUnitOwnedSpec
  dsimp only
  have hRef : (applyRefs cur.refs ds.refs).any (fun x => (assocLast x.1 ds.refs).isNone) =
      cur.refs.any (fun x => (assocLast x.1 ds.refs).isNone) := by
    apply Bool.eq_iff_iff.mpr
    simp only [List.any_eq_true]
    constructor
    · rintro ⟨⟨k, v⟩, hmem, hNone⟩
      dsimp only at hNone
      have hhas := (hasAssocKey_eq_true_iff k _).mpr ⟨v, hmem⟩
      have hSome := assocLast_isSome_iff_hasAssocKey k (applyRefs cur.refs ds.refs)
      rw [hhas, assocLast_applyRefs] at hSome
      cases hds : assocLast k ds.refs with
      | some _ => rw [hds] at hNone; cases hNone
      | none =>
        rw [hds, assocLast_isSome_iff_hasAssocKey] at hSome
        obtain ⟨v', hv'⟩ := (hasAssocKey_eq_true_iff k cur.refs).mp hSome
        exact ⟨(k, v'), hv', hNone⟩
    · rintro ⟨⟨k, v⟩, hmem, hNone⟩
      dsimp only at hNone
      have hhas := (hasAssocKey_eq_true_iff k cur.refs).mpr ⟨v, hmem⟩
      have hSome := assocLast_isSome_iff_hasAssocKey k cur.refs
      rw [hhas] at hSome
      have hSome2 := assocLast_isSome_iff_hasAssocKey k (applyRefs cur.refs ds.refs)
      rw [assocLast_applyRefs] at hSome2
      cases hds : assocLast k ds.refs with
      | some _ => rw [hds] at hNone; cases hNone
      | none =>
        rw [hds, hSome] at hSome2
        obtain ⟨v', hv'⟩ := (hasAssocKey_eq_true_iff k _).mp hSome2.symm
        exact ⟨(k, v'), hv', hNone⟩
  have hCont : (dedupLast (applyContainers cur.containers ds.containers)).any (fun x =>
        match assocLast x.1 ds.containers with
        | none => true
        | some dc => hasRetiredContainerFields dc x.2) =
      (dedupLast cur.containers).any (fun x =>
        match assocLast x.1 ds.containers with
        | none => true
        | some dc => hasRetiredContainerFields dc x.2) := by
    apply Bool.eq_iff_iff.mpr
    simp only [List.any_eq_true]
    constructor
    · rintro ⟨⟨name, c⟩, hmem, hBad⟩
      dsimp only at hBad
      have hAssoc := (mem_dedupLast_iff_assocLast _ name c).mp hmem
      rw [assocLast_applyContainers] at hAssoc
      cases hds : assocLast name ds.containers with
      | none =>
        rw [hds] at hAssoc
        exact ⟨(name, c), (mem_dedupLast_iff_assocLast _ name c).mpr hAssoc, by dsimp only; rw [hds]⟩
      | some dc =>
        rw [hds] at hAssoc hBad
        cases hAssoc
        dsimp only at hBad
        cases hcur : assocLast name cur.containers with
        | none =>
          have hAppNone : applyContainer cur.containers name dc = dc := by
            unfold applyContainer; rw [hcur]
          rw [hAppNone, hasRetiredContainerFields_self] at hBad
          cases hBad
        | some cc =>
          rw [hasRetiredContainerFields_applyContainer cur.containers name dc cc hcur] at hBad
          exact ⟨(name, cc), (mem_dedupLast_iff_assocLast _ name cc).mpr hcur, by dsimp only; rw [hds]; exact hBad⟩
    · rintro ⟨⟨name, cc⟩, hmem, hBad⟩
      dsimp only at hBad
      have hCur := (mem_dedupLast_iff_assocLast _ name cc).mp hmem
      cases hds : assocLast name ds.containers with
      | none =>
        have hAssoc : assocLast name (applyContainers cur.containers ds.containers) = some cc := by
          rw [assocLast_applyContainers, hds, hCur]
        exact ⟨(name, cc), (mem_dedupLast_iff_assocLast _ name cc).mpr hAssoc, by dsimp only; rw [hds]⟩
      | some dc =>
        rw [hds] at hBad
        dsimp only at hBad
        have hAssoc : assocLast name (applyContainers cur.containers ds.containers) =
            some (applyContainer cur.containers name dc) := by
          rw [assocLast_applyContainers, hds]
        refine ⟨(name, applyContainer cur.containers name dc),
          (mem_dedupLast_iff_assocLast _ name _).mpr hAssoc, ?_⟩
        dsimp only
        rw [hds]
        dsimp only
        rw [hasRetiredContainerFields_applyContainer cur.containers name dc cc hCur]
        exact hBad
  rw [hRef, hasRetiredOpaqueLeaves_applyOpaqueLeaves,
    hasRetiredOpaqueLeaves_applyOpaqueLeaves]
  exact congrArg (fun b => ((_ || b) || _) || _) hCont

/-- Lemma M2(b): `applyUnitOwnedSpec` preserves `unitOwnedSpecMatches`. -/
theorem applyUnitOwnedSpec_preserves_matches (ds cur : UnitSpec)
    (hOwn : ds.owner.isEmpty = false)
    (hMatch : unitOwnedSpecMatches ds cur = true) :
    unitOwnedSpecMatches ds (applyUnitOwnedSpec cur ds) = true :=
  applyUnitOwnedSpec_matches_of_not_retired ds cur hOwn (unitOwnedSpecMatches_not_hasRetired ds cur hMatch)

/-- Lemma M3: `pruneUnitOwnedSpec` removes all retired workload-owned leaves. -/
theorem hasRetiredUnitOwnedFields_pruneUnitOwnedSpec (ds cur : UnitSpec) :
    hasRetiredUnitOwnedFields ds (pruneUnitOwnedSpec cur ds) = false := by
  unfold hasRetiredUnitOwnedFields pruneUnitOwnedSpec
  dsimp only
  simp only [Bool.or_eq_false_iff]
  refine ⟨⟨⟨?_, ?_⟩, hasRetiredOpaqueLeaves_pruneOpaqueLeaves ds.devices cur.devices⟩,
      hasRetiredOpaqueLeaves_pruneOpaqueLeaves ds.deviceTopology cur.deviceTopology⟩
  · rw [List.any_eq_false]
    intro ⟨k, v⟩ hmem
    unfold pruneRefs at hmem
    have hSome := (List.mem_filter.mp hmem).2
    cases hds : assocLast k ds.refs <;> simp [hds] at hSome ⊢
  · rw [List.any_eq_false]
    intro ⟨name, c⟩ hmem
    have hAssoc := (mem_dedupLast_iff_assocLast _ name c).mp hmem
    rw [assocLast_pruneContainers] at hAssoc
    cases hds : assocLast name ds.containers with
    | none => rw [hds] at hAssoc; cases hAssoc
    | some dc =>
      cases hcur : assocLast name cur.containers with
      | none => rw [hds, hcur] at hAssoc; cases hAssoc
      | some cc =>
        rw [hds, hcur] at hAssoc
        cases hAssoc
        simp [hasRetiredContainerFields_pruneContainer dc cc]

/-- Lemma M4: `pruneUnitOwnedSpec` preserves `unitOwnedSpecMatches`. -/
theorem pruneUnitOwnedSpec_preserves_matches (ds cur : UnitSpec)
    (hMatch : unitOwnedSpecMatches ds cur = true) :
    unitOwnedSpecMatches ds (pruneUnitOwnedSpec cur ds) = true := by
  unfold unitOwnedSpecMatches templateEquivalent at hMatch ⊢
  unfold pruneUnitOwnedSpec UnitSpec.unitTemplate at *
  dsimp only at *
  simp only [Bool.and_eq_true, beq_iff_eq] at hMatch
  obtain ⟨⟨hOwn, hRefs⟩, ⟨⟨⟨⟨⟨⟨⟨⟨hCont, hRc⟩, hRst⟩, hSg⟩, hBb⟩, hBm⟩, hBr⟩, hDev⟩, hTopo⟩⟩ := hMatch
  have hRefEq : refMapEqual ds.refs (pruneRefs cur.refs ds.refs) = true := by
    have hR := (refMapEqual_iff ds.refs cur.refs).mp hRefs
    rw [refMapEqual_iff]
    intro k
    rw [assocLast_pruneRefs, ← hR k]
    cases assocLast k ds.refs <;> rfl
  have hContEq : containerMapEquivalent ds.containers (pruneContainers cur.containers ds.containers) = true := by
    have hC := (containerMapEquivalent_iff ds.containers cur.containers).mp hCont
    rw [containerMapEquivalent_iff]
    intro name
    have hk := hC name
    rw [assocLast_pruneContainers]
    cases hds : assocLast name ds.containers with
    | none => rfl
    | some dc =>
      rw [hds] at hk
      cases hcur : assocLast name cur.containers with
      | none => rw [hcur] at hk; cases hk
      | some cc =>
        rw [hcur] at hk
        exact pruneContainer_preserves_equiv dc cc hk
  have hDevEq := opaqueLeafMapEqual_pruneOpaqueLeaves_of_equal hDev
  have hTopoEq := opaqueLeafMapEqual_pruneOpaqueLeaves_of_equal hTopo
  simp only [hOwn, hRefEq, hContEq, hRc, hRst, hSg, hBb, hBm, hBr, hDevEq, hTopoEq,
    beq_self_eq_true, Bool.and_self]

theorem applyWorkloadAction_preserves_invs {cfg : ClusterConfig} {s s' : ClusterState} {act : Action}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hAct : ValidWlAction cfg act)
    (hApp : applyWorkloadAction s act = some s') :
    CoreStoreWF cfg s' ∧
    HistoryWellFormed cfg s' ∧
    RevStableInterval s' ∧
    (WlCacheBoundsInv s → WlCacheBoundsInv s') ∧
    (PlCacheBoundsInv s → PlCacheBoundsInv s') ∧
    (CacheBoundsInv s → CacheBoundsInv s') := by
  obtain ⟨hTen, hWlName, hWlLo, hWlHi, hWlSpec, hnd, hUnitsWf⟩ := hWf
  have hUpdate :
      ∀ (updSpec : UnitSpec → UnitSpec),
      (∀ u, u ∈ s.units → (updSpec u.spec).owner = [qualifiedWorkload, cfg.workloadName]) →
      (∀ u, u ∈ s.units → (updSpec u.spec).placement = u.spec.placement) →
      (match findUnit s.units act.object.name with
       | none => none
       | some cur =>
         if cur.revision != act.expectedRev then none
         else
           let newRev := s.rev + 1
           let units' := updateUnitByName act.object.name (fun u => {
             u with
             generation := u.generation + 1
             revision := newRev
             spec := updSpec u.spec
           }) s.units
           some (commitStore s s.workload units' s.nodes
             (some .workload) (some act.toRequest))) = some s' →
      CoreStoreWF cfg s' ∧ HistoryWellFormed cfg s' ∧ RevStableInterval s' ∧
      (WlCacheBoundsInv s → WlCacheBoundsInv s') ∧
      (PlCacheBoundsInv s → PlCacheBoundsInv s') ∧
      (CacheBoundsInv s → CacheBoundsInv s') := by
    intro updSpec hUpdOk hUpdPl hBr
    cases hFind : findUnit s.units act.object.name with
    | none => simp only [hFind] at hBr; cases hBr
    | some cur =>
      simp only [hFind] at hBr
      split at hBr
      · cases hBr
      · cases hBr
        let f : UnitItem → UnitItem := fun u => {
          u with
          generation := u.generation + 1
          revision := s.rev + 1
          spec := updSpec u.spec
        }
        have hWfSnap' : CoreStoreSnapWF cfg (s.rev + 1)
            { workload := s.workload, units := updateUnitByName act.object.name f s.units, nodes := s.nodes } := by
          refine ⟨hWlName, hWlLo, Nat.le_succ_of_le hWlHi, hWlSpec,
            unitsNoDup_updateUnitByName act.object.name f (fun _ => rfl) hnd, fun u' hu' => ?_⟩
          rcases mem_updateUnitByName hu' with hOld | ⟨u, hu, _, rfl⟩
          · obtain ⟨a, b, c, d, e⟩ := hUnitsWf u' hOld
            exact ⟨a, Nat.le_succ_of_le b, c, d, e⟩
          · obtain ⟨_, _, _, d, e⟩ := hUnitsWf u hu
            exact ⟨Nat.succ_le_succ (Nat.zero_le _), Nat.le_refl _, hUpdOk u hu,
              by change validPlacementLeafPaths (updSpec u.spec).placement = true; rw [hUpdPl u hu]; exact d, e⟩
        have hHR := commitStore_preserves_history_and_rsi (actor := some .workload)
          (req := some act.toRequest) hHist hRSI hWfSnap'
          (fun hne => False.elim (hne rfl))
          (fun u' hu' => by
            rcases mem_updateUnitByName hu' with hOld | ⟨_, _, _, rfl⟩
            · exact Or.inl (findUnit_of_mem_nodup hnd hOld)
            · exact Or.inr rfl)
        have hCB := commitStore_preserves_cacheBounds (wl' := s.workload)
          (units' := updateUnitByName act.object.name f s.units) (nodes' := s.nodes)
          (actor := some .workload) (req := some act.toRequest) hHist.1
        exact ⟨⟨hTen, hWfSnap'⟩, hHR.1, hHR.2, hCB.1, hCB.2.1, hCB.2.2⟩
  unfold applyWorkloadAction at hApp
  cases hk : act.kind <;> simp only [hk] at hApp
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some ds =>
      simp only [hds] at hApp
      obtain ⟨hSub, hSpecF⟩ := hAct (Or.inl hk)
      obtain ⟨hOwnDs, _⟩ := hSpecF ds hds
      split at hApp
      · cases hFind : findUnit s.units act.object.name with
        | some _ => rw [hFind] at hApp; cases hApp
        | none =>
          rw [hFind] at hApp; cases hApp
          let newUnit : UnitItem := {
            name := act.object.name
            generation := 1
            revision := s.rev + 1
            spec := { ds with placement := none }
            status := { phase := .pending, conditions := [] }
            hasStatus := false
          }
          have hWfSnap' : CoreStoreSnapWF cfg (s.rev + 1)
              { workload := s.workload, units := s.units ++ [newUnit], nodes := s.nodes } := by
            refine ⟨hWlName, hWlLo, Nat.le_succ_of_le hWlHi, hWlSpec,
              unitsNoDup_append_singleton hnd hFind, fun u hu => ?_⟩
            simp only [List.mem_append, List.mem_singleton] at hu
            rcases hu with hOld | rfl
            · obtain ⟨a, b, c, d, e⟩ := hUnitsWf u hOld
              exact ⟨a, Nat.le_succ_of_le b, c, d, e⟩
            · exact ⟨Nat.succ_le_succ (Nat.zero_le _), Nat.le_refl _, hOwnDs, rfl, hSub⟩
          have hHR := commitStore_preserves_history_and_rsi (actor := some .workload)
            (req := some act.toRequest) hHist hRSI hWfSnap'
            (fun hne => False.elim (hne rfl))
            (fun u' hu' => by
              simp only [List.mem_append, List.mem_singleton] at hu'
              rcases hu' with hOld | rfl
              · exact Or.inl (findUnit_of_mem_nodup hnd hOld)
              · exact Or.inr rfl)
          have hCB := commitStore_preserves_cacheBounds (wl' := s.workload)
            (units' := s.units ++ [newUnit]) (nodes' := s.nodes)
            (actor := some .workload) (req := some act.toRequest) hHist.1
          exact ⟨⟨hTen, hWfSnap'⟩, hHR.1, hHR.2, hCB.1, hCB.2.1, hCB.2.2⟩
      · exact hUpdate (fun us => applyUnitOwnedSpec us ds)
          (fun _ _ => by
            simp only [applyUnitOwnedSpec, hOwnDs, List.isEmpty_cons, Bool.false_eq_true, ite_false])
          (fun _ _ => rfl)
          hApp
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some ds =>
      simp only [hds] at hApp
      split at hApp
      · cases hApp
      · exact hUpdate (fun us => pruneUnitOwnedSpec us ds)
          (fun u hu => (hUnitsWf u hu).2.2.1)
          (fun _ _ => rfl)
          hApp
  · cases hFind : findUnit s.units act.object.name with
    | none => simp only [hFind] at hApp; cases hApp
    | some cur =>
      simp only [hFind] at hApp
      split at hApp
      · cases hApp
      · cases hApp
        have hWfSnap' : CoreStoreSnapWF cfg (s.rev + 1)
            { workload := s.workload, units := removeUnitByName act.object.name s.units, nodes := s.nodes } := by
          refine ⟨hWlName, hWlLo, Nat.le_succ_of_le hWlHi, hWlSpec,
            unitsNoDup_removeUnitByName act.object.name hnd, fun u' hu' => ?_⟩
          obtain ⟨a, b, c, d, e⟩ := hUnitsWf u' (mem_removeUnitByName hu').1
          exact ⟨a, Nat.le_succ_of_le b, c, d, e⟩
        have hHR := commitStore_preserves_history_and_rsi (actor := some .workload)
          (req := some act.toRequest) hHist hRSI hWfSnap'
          (fun hne => False.elim (hne rfl))
          (fun u' hu' => Or.inl (findUnit_of_mem_nodup hnd (mem_removeUnitByName hu').1))
        have hCB := commitStore_preserves_cacheBounds (wl' := s.workload)
          (units' := removeUnitByName act.object.name s.units) (nodes' := s.nodes)
          (actor := some .workload) (req := some act.toRequest) hHist.1
        exact ⟨⟨hTen, hWfSnap'⟩, hHR.1, hHR.2, hCB.1, hCB.2.1, hCB.2.2⟩
  · cases hSt : act.workloadStatus with
    | none => simp only [hSt] at hApp; cases hApp
    | some st =>
      simp only [hSt] at hApp
      split at hApp
      · cases hApp
      · cases hApp
        let wl' : WorkloadItem := {
          s.workload with revision := s.rev + 1, status := st, hasStatus := true
        }
        have hWfSnap' : CoreStoreSnapWF cfg (s.rev + 1)
            { workload := wl', units := s.units, nodes := s.nodes } := by
          refine ⟨hWlName, Nat.succ_le_succ (Nat.zero_le _), Nat.le_refl _, hWlSpec, hnd, fun u hu => ?_⟩
          obtain ⟨a, b, c, d, e⟩ := hUnitsWf u hu
          exact ⟨a, Nat.le_succ_of_le b, c, d, e⟩
        have hHR := commitStore_preserves_history_and_rsi (actor := some .workload)
          (req := some act.toRequest) hHist hRSI hWfSnap'
          (fun _ => rfl)
          (fun u' hu' => Or.inl (findUnit_of_mem_nodup hnd hu'))
        have hCB := commitStore_preserves_cacheBounds (wl' := wl') (units' := s.units)
          (nodes' := s.nodes) (actor := some .workload) (req := some act.toRequest) hHist.1
        exact ⟨⟨hTen, hWfSnap'⟩, hHR.1, hHR.2, hCB.1, hCB.2.1, hCB.2.2⟩
  · cases hApp

theorem applyPlacementAction_preserves_invs {cfg : ClusterConfig} {s s' : ClusterState} {act : Action}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hActPl : validPlacementLeafPaths act.placement = true)
    (hApp : applyPlacementAction s act = some s') :
    CoreStoreWF cfg s' ∧
    HistoryWellFormed cfg s' ∧
    RevStableInterval s' ∧
    (WlCacheBoundsInv s → WlCacheBoundsInv s') ∧
    (PlCacheBoundsInv s → PlCacheBoundsInv s') ∧
    (CacheBoundsInv s → CacheBoundsInv s') := by
  obtain ⟨hTen, hWlName, hWlLo, hWlHi, hWlSpec, hnd, hUnitsWf⟩ := hWf
  have hUpd : ∀ (f : UnitItem → UnitItem),
      (∀ u, (f u).name = u.name) →
      (∀ u, (f u).revision = s.rev + 1) →
      (∀ u, (f u).spec.owner = u.spec.owner) →
      (∀ u, u ∈ s.units → validPlacementLeafPaths (f u).spec.placement = true) →
      let s1 := commitStore s s.workload (updateUnitByName act.object.name f s.units) s.nodes
        (some .placement) (some act.toRequest)
      CoreStoreWF cfg s1 ∧ HistoryWellFormed cfg s1 ∧ RevStableInterval s1 ∧
      (WlCacheBoundsInv s → WlCacheBoundsInv s1) ∧
      (PlCacheBoundsInv s → PlCacheBoundsInv s1) ∧
      (CacheBoundsInv s → CacheBoundsInv s1) := by
    intro f hName hRev hOwn hPlValid
    dsimp only
    have hWfSnap' : CoreStoreSnapWF cfg (s.rev + 1)
        { workload := s.workload, units := updateUnitByName act.object.name f s.units, nodes := s.nodes } := by
      refine ⟨hWlName, hWlLo, Nat.le_succ_of_le hWlHi, hWlSpec,
        unitsNoDup_updateUnitByName act.object.name f hName hnd, fun u' hu' => ?_⟩
      rcases mem_updateUnitByName hu' with hOld | ⟨u, hu, _, rfl⟩
      · obtain ⟨a, b, c, d, e⟩ := hUnitsWf u' hOld
        exact ⟨a, Nat.le_succ_of_le b, c, d, e⟩
      · obtain ⟨_, _, c, _, e⟩ := hUnitsWf u hu
        refine ⟨by rw [hRev u]; omega, by rw [hRev u]; exact Nat.le_refl _, by rw [hOwn u]; exact c,
          hPlValid u hu, by rw [hName u]; exact e⟩
    have hHR := commitStore_preserves_history_and_rsi (actor := some .placement)
      (req := some act.toRequest) hHist hRSI hWfSnap'
      (fun hne => False.elim (hne rfl))
      (fun u' hu' => by
        rcases mem_updateUnitByName hu' with hOld | ⟨u, _, _, rfl⟩
        · exact Or.inl (findUnit_of_mem_nodup hnd hOld)
        · exact Or.inr (hRev u))
    have hCB := commitStore_preserves_cacheBounds (wl' := s.workload)
      (units' := updateUnitByName act.object.name f s.units) (nodes' := s.nodes)
      (actor := some .placement) (req := some act.toRequest) hHist.1
    exact ⟨⟨hTen, hWfSnap'⟩, hHR.1, hHR.2, hCB.1, hCB.2.1, hCB.2.2⟩
  unfold applyPlacementAction at hApp
  cases hFind : findUnit s.units act.object.name with
  | none => simp only [hFind] at hApp; cases hApp
  | some cur =>
    simp only [hFind] at hApp
    split at hApp
    · cases hApp
    · cases hk : act.kind <;> simp only [hk] at hApp
      · cases hPl : act.placement with
        | none => simp only [hPl] at hApp; cases hApp
        | some p =>
          simp only [hPl] at hApp; cases hApp
          rw [hPl] at hActPl
          exact hUpd _ (fun _ => rfl) (fun _ => rfl) (fun _ => rfl) (fun _ _ => hActPl)
      · cases hApp
        exact hUpd _ (fun _ => rfl) (fun _ => rfl) (fun _ => rfl) (fun _ _ => hActPl)
      · cases hApp
      · cases hApp
      · cases hApp
        exact hUpd _ (fun _ => rfl) (fun _ => rfl) (fun _ => rfl)
          (fun u hu => (hUnitsWf u hu).2.2.2.1)

theorem faultStep_preserves_invs {cfg : ClusterConfig} {s s' : ClusterState}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hFault : faultStep cfg s s') :
    CoreStoreWF cfg s' ∧
    HistoryWellFormed cfg s' ∧
    RevStableInterval s' ∧
    (WlCacheBoundsInv s → WlCacheBoundsInv s') ∧
    (PlCacheBoundsInv s → PlCacheBoundsInv s') ∧
    (CacheBoundsInv s → CacheBoundsInv s') := by
  cases hFault with
  | crashWl _ =>
    exact ⟨hWf, hHist, hRSI, id, id, id⟩
  | crashPl _ =>
    exact ⟨hWf, hHist, hRSI, id, id, id⟩
  | stopFaults _ =>
    exact ⟨hWf, hHist, hRSI, id, id, id⟩
  | rewindCache slot r' _ hLo hHi =>
    cases slot with
    | wlWl =>
      have hWl : WlCacheBoundsInv s → WlCacheBoundsInv (setCacheRev s .wlWl r' (some .external) none) := by
        intro ⟨⟨_, h1b⟩, h2⟩
        exact ⟨⟨hLo, by dsimp only [setCacheRev, cacheRevOf] at hHi ⊢; omega⟩, h2⟩
      exact ⟨hWf, hHist, hRSI, hWl, id, fun ⟨hw, hp⟩ => ⟨hWl hw, hp⟩⟩
    | wlUnits =>
      have hWl : WlCacheBoundsInv s → WlCacheBoundsInv (setCacheRev s .wlUnits r' (some .external) none) := by
        intro ⟨h1, ⟨_, h2b⟩⟩
        exact ⟨h1, ⟨hLo, by dsimp only [setCacheRev, cacheRevOf] at hHi ⊢; omega⟩⟩
      exact ⟨hWf, hHist, hRSI, hWl, id, fun ⟨hw, hp⟩ => ⟨hWl hw, hp⟩⟩
    | plUnits =>
      have hPl : PlCacheBoundsInv s → PlCacheBoundsInv (setCacheRev s .plUnits r' (some .external) none) := by
        intro ⟨⟨_, h1b⟩, h2⟩
        exact ⟨⟨hLo, by dsimp only [setCacheRev, cacheRevOf] at hHi ⊢; omega⟩, h2⟩
      exact ⟨hWf, hHist, hRSI, id, hPl, fun ⟨hw, hp⟩ => ⟨hw, hPl hp⟩⟩
    | plNodes =>
      have hPl : PlCacheBoundsInv s → PlCacheBoundsInv (setCacheRev s .plNodes r' (some .external) none) := by
        intro ⟨h1, ⟨_, h2b⟩⟩
        exact ⟨h1, ⟨hLo, by dsimp only [setCacheRev, cacheRevOf] at hHi ⊢; omega⟩⟩
      exact ⟨hWf, hHist, hRSI, id, hPl, fun ⟨hw, hp⟩ => ⟨hw, hPl hp⟩⟩
  | mutateDesired spec' nodes' _ _ hSpec =>
    obtain ⟨hTen, hWlName, _, _, _, hnd, hUnitsWf⟩ := hWf
    let wl' : WorkloadItem := {
      s.workload with
      generation := s.workload.generation + 1
      revision := s.rev + 1
      spec := spec'
    }
    have hWfSnap' : CoreStoreSnapWF cfg (s.rev + 1)
        { workload := wl', units := s.units, nodes := nodes' } := by
      refine ⟨hWlName, Nat.succ_le_succ (Nat.zero_le _), Nat.le_refl _, hSpec, hnd, fun u hu => ?_⟩
      obtain ⟨a, b, c, d, e⟩ := hUnitsWf u hu
      exact ⟨a, Nat.le_succ_of_le b, c, d, e⟩
    have hHR := commitStore_preserves_history_and_rsi (actor := some .external)
      (req := none) hHist hRSI hWfSnap'
      (fun _ => rfl)
      (fun u' hu' => Or.inl (findUnit_of_mem_nodup hnd hu'))
    have hCB := commitStore_preserves_cacheBounds (wl' := wl') (units' := s.units)
      (nodes' := nodes') (actor := some .external) (req := none) hHist.1
    exact ⟨⟨hTen, hWfSnap'⟩, hHR.1, hHR.2, hCB.1, hCB.2.1, hCB.2.2⟩

theorem peerStoreBudgetFrame_preserves_history_and_rsi {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hFrame : peerStoreBudgetFrame cfg s s') :
    StoreWellFormed cfg s' ∧
    HistoryWellFormed cfg s' ∧
    RevStableInterval s' ∧
    baseRev s' = baseRev s := by
  obtain ⟨_, hWf', hRevLe, hSnapChg, hWlFrame, hUnitFrame, hHistStep, _, _⟩ := hFrame
  have hSameRevSnap : s'.rev = s.rev → currentStoreSnap s' = currentStoreSnap s := by
    intro hEq
    have hWl : s'.workload = s.workload :=
      Classical.byContradiction fun hne => by have := hSnapChg (Or.inl hne); omega
    have hUn : s'.units = s.units :=
      Classical.byContradiction fun hne => by have := hSnapChg (Or.inr (Or.inl hne)); omega
    have hNd : s'.nodes = s.nodes :=
      Classical.byContradiction fun hne => by have := hSnapChg (Or.inr (Or.inr hne)); omega
    unfold currentStoreSnap
    rw [hWl, hUn, hNd]
  have hHR := store_frame_preserves_history_and_rsi hHist hRSI hRevLe hSameRevSnap
    (storeSnapWellFormed_to_core hWf'.2) hWlFrame hUnitFrame hHistStep
  have hBase : baseRev s' = baseRev s := by
    by_cases hEq : s'.rev = s.rev
    · simp only [hEq, ite_true] at hHistStep
      exact baseRev_of_history_eq hHistStep hEq
    · simp only [hEq, ite_false] at hHistStep
      exact baseRev_of_history_append hHist.1 hHistStep
  exact ⟨hWf', hHR.1, hHR.2, hBase⟩

theorem wlPeerEnvStep_preserves_wlCacheBounds {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hRSI : RevStableInterval s)
    (hCB : WlCacheBoundsInv s) (hPeer : wlPeerEnvStep cfg s s') :
    WlCacheBoundsInv s' := by
  have hBase := (peerStoreBudgetFrame_preserves_history_and_rsi hHist hRSI hPeer.1).2.2.2
  have hRevLe := hPeer.1.2.2.1
  obtain ⟨_, _, _, _, hC1, hC2, _⟩ := hPeer
  obtain ⟨⟨h1a, h1b⟩, ⟨h2a, h2b⟩⟩ := hCB
  unfold WlCacheBoundsInv
  rw [hBase, hC1, hC2]
  exact ⟨⟨h1a, Nat.le_trans h1b hRevLe⟩, ⟨h2a, Nat.le_trans h2b hRevLe⟩⟩

theorem plPeerEnvStep_preserves_plCacheBounds {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hRSI : RevStableInterval s)
    (hCB : PlCacheBoundsInv s) (hPeer : plPeerEnvStep cfg s s') :
    PlCacheBoundsInv s' := by
  have hBase := (peerStoreBudgetFrame_preserves_history_and_rsi hHist hRSI hPeer.1).2.2.2
  have hRevLe := hPeer.1.2.2.1
  obtain ⟨_, _, _, _, hC1, hC2, _⟩ := hPeer
  obtain ⟨⟨h1a, h1b⟩, ⟨h2a, h2b⟩⟩ := hCB
  unfold PlCacheBoundsInv
  rw [hBase, hC1, hC2]
  exact ⟨⟨h1a, Nat.le_trans h1b hRevLe⟩, ⟨h2a, Nat.le_trans h2b hRevLe⟩⟩

end Nayutar.Esr.ProofBase
