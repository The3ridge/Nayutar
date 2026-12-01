import Nayutar.Esr

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr

/-! ### Elementary List, Option, and Map Helpers -/

private theorem weakFairness_suffix {S : Type} {a : S → S → Prop} {tr : Trace S}
    (h : weakFairness a tr) (k : Nat) : weakFairness a (suffix tr k) := by
  rcases h with h1 | h2
  · exact Or.inl (always_suffix h1 k)
  · exact Or.inr (always_suffix h2 k)

private theorem filter_length_le_of_imp {α : Type} (l : List α) (p q : α → Bool)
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

private theorem filter_length_lt_of_imp {α : Type} (l : List α) (p q : α → Bool)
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

private theorem filter_length_eq_of_eq {α : Type} (l : List α) (p q : α → Bool)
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

private theorem filter_length_zero_iff {α : Type} (l : List α) (p : α → Bool) :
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

private theorem exists_of_filter_length_pos {α : Type} (l : List α) (p : α → Bool)
    (h : 0 < (l.filter p).length) : ∃ x, x ∈ l ∧ p x = true := by
  induction l with
  | nil => simp only [List.filter, List.length_nil] at h; omega
  | cons x xs ih =>
    cases hp : p x
    · simp only [List.filter, hp] at h
      obtain ⟨y, hy, hpy⟩ := ih h
      exact ⟨y, List.mem_cons_of_mem x hy, hpy⟩
    · exact ⟨x, List.mem_cons_self, hp⟩

private theorem filterMap_nil_iff {α β : Type} (f : α → Option β) (l : List α) :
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

private theorem filterMap_cons_head {α β : Type} (f : α → Option β) (l : List α)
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

private theorem mem_filterMap_iff {α β : Type} (f : α → Option β) (l : List α) (y : β) :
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

private theorem assocLast_append_same {α : Type} (l : List (String × α)) (k : String) (v : α) :
    assocLast k (l ++ [(k, v)]) = some v := by
  induction l with
  | nil => simp only [List.nil_append, assocLast, beq_self_eq_true, ite_true]
  | cons p rest ih =>
    cases p with
    | mk k' v' =>
      simp only [List.cons_append, assocLast, ih]

private theorem assocLast_append_ne {α : Type} (l : List (String × α)) (k k' : String) (v : α)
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

/-! ### Reflexivity of Template, Spec, and Status Matching -/

private theorem mountEquiv_refl (m : Mount) : mountEquiv m m = true := by
  simp only [mountEquiv, beq_self_eq_true, Bool.and_self]

private theorem stringMapEqual_refl (a : List (String × String)) : stringMapEqual a a = true := by
  simp only [stringMapEqual, Bool.and_eq_true, List.all_eq_true]
  exact ⟨fun _ _ => beq_self_eq_true _, fun _ _ => beq_self_eq_true _⟩

private theorem refMapEqual_refl (a : List (String × (String × String))) : refMapEqual a a = true := by
  simp only [refMapEqual, Bool.and_eq_true, List.all_eq_true]
  exact ⟨fun _ _ => beq_self_eq_true _, fun _ _ => beq_self_eq_true _⟩

private theorem mountMapEqual_refl (a : List (String × Mount)) : mountMapEqual a a = true := by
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

private theorem templateEquivalent_refl (t : ContainerTemplate) : templateEquivalent t t = true := by
  simp only [templateEquivalent, beq_self_eq_true, stringMapEqual_refl, mountMapEqual_refl, Bool.and_self]

private theorem unitOwnedSpecMatches_refl (us : UnitSpec) : unitOwnedSpecMatches us us = true := by
  simp only [unitOwnedSpecMatches, beq_self_eq_true, refMapEqual_refl, templateEquivalent_refl, Bool.and_self]

private theorem workloadStatusMatches_desired (wl : WorkloadItem) (owned : List UnitItem) (sc : Bool) :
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

/-! ### Unit List Operations, `collectOwnedUnits`, and `unitsNoDup` -/

private theorem findUnit_mem {us : List UnitItem} {name : String} {u : UnitItem}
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

private theorem not_mem_of_findUnit_none {us : List UnitItem} {name : String}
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

private theorem findUnit_none_of_forall_ne {us : List UnitItem} {name : String}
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

private theorem findUnit_of_mem_nodup {us : List UnitItem} {u : UnitItem}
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

private theorem findUnit_append_none {us : List UnitItem} {uNew : UnitItem} (name : String)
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

private theorem findUnit_updateUnitByName {us : List UnitItem} (target : String)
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

private theorem findUnit_removeUnitByName {us : List UnitItem} (target name : String) :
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

private theorem mem_insertUnitSorted {u x : UnitItem} {us : List UnitItem} :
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

private theorem findUnit_insertUnitSorted {us : List UnitItem} {u : UnitItem} (name : String)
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

private theorem unitsNoDup_insertUnitSorted {us : List UnitItem} {u : UnitItem}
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

private theorem mem_sortUnitsByName {x : UnitItem} {us : List UnitItem} :
    x ∈ sortUnitsByName us ↔ x ∈ us := by
  induction us with
  | nil => rfl
  | cons y ys ih =>
    simp only [sortUnitsByName, mem_insertUnitSorted, List.mem_cons, ih]

private theorem findUnit_sortUnitsByName {us : List UnitItem} (hnd : unitsNoDup us) (name : String) :
    findUnit (sortUnitsByName us) name = findUnit us name := by
  induction us generalizing name with
  | nil => rfl
  | cons y ys ih =>
    obtain ⟨hyNone, hndYs⟩ := hnd
    have hyNoneSort : findUnit (sortUnitsByName ys) y.name = none := by
      rw [ih hndYs y.name]
      exact hyNone
    simp only [sortUnitsByName, findUnit_insertUnitSorted name hyNoneSort, ih hndYs name, findUnit]

private theorem length_insertUnitSorted (u : UnitItem) (us : List UnitItem) :
    (insertUnitSorted u us).length = us.length + 1 := by
  induction us with
  | nil => rfl
  | cons y ys ih =>
    simp only [insertUnitSorted]
    cases strLt u.name y.name <;>
      simp only [Bool.false_eq_true, ite_false, ite_true, List.length_cons, ih]

private theorem length_sortUnitsByName (us : List UnitItem) :
    (sortUnitsByName us).length = us.length := by
  induction us with
  | nil => rfl
  | cons y ys ih =>
    simp only [sortUnitsByName, length_insertUnitSorted, List.length_cons, ih]

private theorem findUnit_putUnitByName_none {us : List UnitItem} {u : UnitItem}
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

private theorem unitsNoDup_putUnitByName_none {us : List UnitItem} {u : UnitItem}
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

private theorem length_putUnitByName_none {us : List UnitItem} {u : UnitItem}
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

private theorem mem_putUnitByName_none {us : List UnitItem} {u x : UnitItem}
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

private theorem collectOwnedUnits_props (wlName : String) (us : List UnitItem)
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

/-! ### Frame Relation Reflexivity and Preservation Lemmas -/

private theorem unitsWorkloadSame_refl (us : List UnitItem) : UnitsWorkloadSame us us := by
  induction us with
  | nil => exact .nil
  | cons u rest ih => exact .cons ⟨rfl, rfl, rfl, rfl, rfl⟩ ih

private theorem unitsPlacementSame_refl (us : List UnitItem) : UnitsPlacementSame us us := by
  induction us with
  | nil => exact .nil
  | cons u rest ih => exact .cons ⟨rfl, rfl, rfl, rfl⟩ ih

private theorem workloadPreserved_refl (s : ClusterState) : workloadPreserved s s :=
  ⟨rfl, rfl, unitsWorkloadSame_refl s.units⟩

private theorem placementPreserved_refl (s : ClusterState) : placementPreserved s s :=
  ⟨rfl, unitsPlacementSame_refl s.units⟩

private theorem unitsWorkloadSame_findUnit {us1 us2 : List UnitItem}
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

private theorem unitsWorkloadSame_badDesiredCount (d : DesiredWorkload) {us1 us2 : List UnitItem}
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

private theorem unitsWorkloadSame_surplusCount (d : DesiredWorkload) {us1 us2 : List UnitItem}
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

private theorem unitsWorkloadSame_nodup {us1 us2 : List UnitItem}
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

private theorem unitsWorkloadSame_owners {us1 us2 : List UnitItem} {wlName : String}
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

private theorem unitsWorkloadSame_length {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2) : us2.length = us1.length := by
  induction hs with
  | nil => rfl
  | cons _ _ ih => simp only [List.length_cons, ih]

private theorem unitsWorkloadSame_wlUnitActs_isEmpty (tenant : String) (wl : WorkloadItem)
    {us1 us2 : List UnitItem}
    (hs : UnitsWorkloadSame us1 us2)
    (hnd1 : unitsNoDup us1) (hOwn1 : ∀ u, u ∈ us1 → u.spec.owner = [qualifiedWorkload, wl.name]) :
    (wlUnitActs tenant wl (collectOwnedUnits wl.name us2)).isEmpty =
      (wlUnitActs tenant wl (collectOwnedUnits wl.name us1)).isEmpty := by
  have hnd2 := unitsWorkloadSame_nodup hs hnd1
  have hOwn2 := unitsWorkloadSame_owners hs hOwn1
  have hp1 := collectOwnedUnits_props wl.name us1 hnd1 hOwn1
  have hp2 := collectOwnedUnits_props wl.name us2 hnd2 hOwn2
  let ds : UnitSpec := {
    owner := [qualifiedWorkload, wl.name]
    template := wl.spec.template
    refs := wl.spec.refs
    placement := none
  }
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

private theorem unitsWorkloadSame_wlDeleteActs_isEmpty (tenant : String) (wl : WorkloadItem)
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

private theorem unitsWorkloadSame_wlReadyCount (wl : WorkloadItem) {us1 us2 : List UnitItem}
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

private theorem workloadPreserved_workloadRank {cfg : ClusterConfig} {d : DesiredWorkload}
    {s s' : ClusterState}
    (hwf : StoreWellFormed cfg s) (hTen : s'.tenant = s.tenant) (hPres : workloadPreserved s s') :
    workloadRank d s' = workloadRank d s := by
  obtain ⟨hWl, _, hUnits⟩ := hPres
  have hnd := hwf.2.2.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, s.workload.name] := by
    intro u hu
    rw [hwf.2.1]
    exact (hwf.2.2.2.2 u hu).2.1
  have hBad := unitsWorkloadSame_badDesiredCount d hUnits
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
  unfold workloadRank wlStatusBad
  rw [hBad, hSur, hSt]

private theorem unitsPlacementSame_placementRank (ns : List NodeCandidate) {us1 us2 : List UnitItem}
    (hs : UnitsPlacementSame us1 us2) :
    placementRank ns us2 = placementRank ns us1 := by
  unfold placementRank
  have hSpec : (us2.filter (unitPlacementSpecBad ns)).length =
      (us1.filter (unitPlacementSpecBad ns)).length := by
    induction hs with
    | nil => rfl
    | @cons u1 u2 us1 us2 h1 _ ih =>
      have hEq : unitPlacementSpecBad ns u2 = unitPlacementSpecBad ns u1 := by
        simp only [unitPlacementSpecBad, h1.2.1]
      cases hb : unitPlacementSpecBad ns u1
      · simp only [List.filter, hEq, hb, ih]
      · simp only [List.filter, hEq, hb, List.length_cons, ih]
  have hStat : (us2.filter (unitPlacementStatusBad ns)).length =
      (us1.filter (unitPlacementStatusBad ns)).length := by
    clear hSpec
    induction hs with
    | nil => rfl
    | @cons u1 u2 us1 us2 h1 _ ih =>
      have hPlan2 : (plPlan "" u2 ns).2 = (plPlan "" u1 ns).2 := by
        unfold plPlan
        dsimp only
        rw [h1.2.1]
        cases u2.spec.placement with
        | none => cases selectPlacementNode ns <;> rfl
        | some cur =>
          dsimp only
          cases shouldEvictPlacement cur.node ns
          · rfl
          · cases selectPlacementNode ns <;> rfl
      have hEq : unitPlacementStatusBad ns u2 = unitPlacementStatusBad ns u1 := by
        unfold unitPlacementStatusBad
        dsimp only
        rw [show (plPlan "" u2 ns).2.1 = (plPlan "" u1 ns).2.1 from congrArg Prod.fst hPlan2,
            show (plPlan "" u2 ns).2.2 = (plPlan "" u1 ns).2.2 from congrArg Prod.snd hPlan2]
        unfold plStatusOps conditionMatches
        dsimp only
        rw [h1.2.2.1, h1.2.2.2]
      cases hb : unitPlacementStatusBad ns u1
      · simp only [List.filter, hEq, hb, ih]
      · simp only [List.filter, hEq, hb, List.length_cons, ih]
  rw [hSpec, hStat]

/-! ### Layer 1 Scope Soundness and Disjointness -/

private theorem two_layer_scopes_disjoint (ts1 ts2 : List String) :
    scopesDisjoint (workloadControllerScope ts1) (unitPlacementControllerScope ts2) = true :=
  rfl

private theorem desiredUnitLeafPaths_inScope (us : UnitSpec) (isPrune : Bool) :
    (desiredUnitLeafPaths us).all (fun p =>
      scopeAllowsPath [
        { matchKind := .exact, prefixPath := ["spec", "owner"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "template"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true }
      ] p isPrune) = true := by
  rw [List.all_eq_true]
  intro p hp
  simp only [desiredUnitLeafPaths, List.mem_append, List.mem_cons, List.not_mem_nil, or_false] at hp
  rcases hp with ((rfl | rfl) | hEnv) | hRef
  · cases isPrune <;> rfl
  · cases isPrune <;> rfl
  · obtain ⟨⟨k, _⟩, _, rfl⟩ := List.mem_map.mp hEnv
    cases isPrune <;> rfl
  · obtain ⟨⟨k, _⟩, _, rfl⟩ := List.mem_map.mp hRef
    cases isPrune <;> rfl

private theorem inScope_wl_unit_apply {tenants : List String} {tenant uName : String} {ds : UnitSpec}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true) :
    inScope (workloadControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .spec, verb := .apply,
        leafPaths := desiredUnitLeafPaths ds, statusPaths := [],
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := rfl
  have h3 : isLabel kindUnit = true := rfl
  have h4 : Verb.apply.isRead = false := rfl
  have h5 : (Entrance.spec == Entrance.spec) = true := rfl
  have h6 : (workloadControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .spec, verb := .apply }) = true := rfl
  have h7 : (Verb.apply == Verb.apply) = true := rfl
  have h8 : lookupOwnershipRules (workloadControllerScope tenants).ownershipScopes
      { group := groupWork, kind := kindUnit } =
      some [
        { matchKind := .exact, prefixPath := ["spec", "owner"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "template"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true }
      ] := rfl
  have h9 : (Verb.apply == Verb.prune) = false := rfl
  have h10 : (Verb.apply != Verb.apply) = false := rfl
  have h11 : (desiredUnitLeafPaths ds).isEmpty = false := rfl
  have h12 := desiredUnitLeafPaths_inScope ds false
  have hTen' : (workloadControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h7, h8, h9, h10, h11, h12,
    Bool.not_true, Bool.not_false, Bool.or_false, Bool.false_or, Bool.true_or,
    Bool.true_and, Bool.false_eq_true, ite_false, ite_true]

private theorem inScope_wl_unit_prune {tenants : List String} {tenant uName : String} {ds : UnitSpec}
    (hLab : isLabel tenant = true)
    (hTen : tenants.any (fun t => t == tenant) = true)
    (hSub : isSubdomain uName = true) :
    inScope (workloadControllerScope tenants)
      { tenant := tenant, sysResource := "",
        object := { group := groupWork, kind := kindUnit, name := uName },
        entrance := .spec, verb := .prune,
        leafPaths := desiredUnitLeafPaths ds, statusPaths := [],
        refProof := none, identityHash := "" } = true := by
  have h1 : ("" != "") = false := rfl
  have h2 : isGroup groupWork = true := rfl
  have h3 : isLabel kindUnit = true := rfl
  have h4 : Verb.prune.isRead = false := rfl
  have h5 : (Entrance.spec == Entrance.spec) = true := rfl
  have h6 : (workloadControllerScope tenants).writes.any
      (fun w => w == { group := groupWork, kind := kindUnit, entrance := .spec, verb := .prune }) = true := rfl
  have h8 : lookupOwnershipRules (workloadControllerScope tenants).ownershipScopes
      { group := groupWork, kind := kindUnit } =
      some [
        { matchKind := .exact, prefixPath := ["spec", "owner"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "template"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true }
      ] := rfl
  have h9 : (Verb.prune == Verb.prune) = true := rfl
  have h10 : (Verb.prune != Verb.apply) = true := rfl
  have h11 : ([
        { matchKind := .exact, prefixPath := ["spec", "owner"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "template"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true }
      ] : List ScopeRule).any (fun r => r.allowDelete) = true := rfl
  have h12 := desiredUnitLeafPaths_inScope ds true
  have hTen' : (workloadControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h8, h9, h10, h11, h12,
    Bool.not_true, Bool.or_false, Bool.true_or, Bool.or_true,
    Bool.and_true, Bool.false_eq_true, ite_false, ite_true]

private theorem inScope_wl_unit_delete {tenants : List String} {tenant uName : String}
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

private theorem inScope_wl_updateStatus {tenants : List String} {tenant wlName : String}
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

private theorem inScope_pl_unit_apply {tenants : List String} {tenant uName : String}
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
  have hTen' : (unitPlacementControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h7, h8, h9, h10, h11, h12,
    Bool.not_true, Bool.not_false, Bool.or_false, Bool.false_or, Bool.true_or,
    Bool.true_and, Bool.false_eq_true, ite_false, ite_true]

private theorem inScope_pl_unit_prune {tenants : List String} {tenant uName : String}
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
  have h12 : ([] : List (List String)).all
      (fun p => scopeAllowsPath [{ matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }] p true) = true := rfl
  have hTen' : (unitPlacementControllerScope tenants).tenants.any (fun t => t == tenant) = true := hTen
  unfold inScope
  simp only [h1, hLab, hTen', h2, h3, h4, hSub, h5, h6, h8, h9, h10, h11, h12,
    Bool.not_true, Bool.or_false, Bool.true_or, Bool.or_true,
    Bool.and_true, Bool.false_eq_true, ite_false, ite_true]

private theorem inScope_pl_patchStatus {tenants : List String} {tenant uName : String}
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

private theorem reconcileWorkload_inScope {snap : WorkloadSnapshot} {tenants : List String}
    {acts : List Action}
    (hTen : snap.tenant ∈ tenants)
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
          exact inScope_wl_unit_apply hLab hTenAny hSubChild
        | some existing =>
          rw [hFind] at hiAct
          cases hMatch : unitOwnedSpecMatches
              { owner := [qualifiedWorkload, snap.workload.name], template := snap.workload.spec.template,
                refs := snap.workload.spec.refs, placement := none } existing.spec with
          | true => simp only [hMatch, Bool.not_true, Bool.false_eq_true, ite_false] at hiAct; cases hiAct
          | false =>
            simp only [hMatch, Bool.not_false, ite_true] at hiAct
            cases hRet : hasRetiredUnitOwnedFields
                { owner := [qualifiedWorkload, snap.workload.name], template := snap.workload.spec.template,
                  refs := snap.workload.spec.refs, placement := none } existing.spec
            · simp only [hRet, Bool.false_eq_true, ite_false] at hiAct; cases hiAct
              exact inScope_wl_unit_apply hLab hTenAny hSubChild
            · simp only [hRet, ite_true] at hiAct; cases hiAct
              exact inScope_wl_unit_prune hLab hTenAny hSubChild
      · obtain ⟨u, huOwn, huAct⟩ := (mem_filterMap_iff _ _ _).mp hD
        cases hIn : ((List.range snap.workload.spec.replicas).map (unitName snap.workload.name)).any (fun n => n == u.name)
        · simp only [hIn, Bool.false_eq_true, ite_false] at huAct; cases huAct
          have hSubU : isSubdomain u.name = true := by
            have huInDedup : u ∈ snap.units.foldl (fun acc x =>
                if x.spec.owner == [qualifiedWorkload, snap.workload.name] then putUnitByName x acc else acc) [] :=
              (mem_sortUnitsByName.mp huOwn)
            have hAux : ∀ (l acc : List UnitItem),
                (∀ x, x ∈ acc → isSubdomain x.name = true) →
                (∀ x, x ∈ l → isSubdomain x.name = true) →
                ∀ x, x ∈ l.foldl (fun a y =>
                  if y.spec.owner == [qualifiedWorkload, snap.workload.name] then putUnitByName y a else a) acc →
                  isSubdomain x.name = true := by
              intro l
              induction l with
              | nil => intro acc hAcc _ x hx; exact hAcc x hx
              | cons y ys ih =>
                intro acc hAcc hL x hx
                simp only [List.foldl_cons] at hx
                cases hO : (y.spec.owner == [qualifiedWorkload, snap.workload.name])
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
            exact hAux snap.units [] (fun _ h => by cases h) hUnits u huInDedup
          exact inScope_wl_unit_delete hLab hTenAny hSubU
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

private theorem reconcilePlacement_inScope {snap : PlacementSnapshot} {tenants : List String}
    {acts : List Action}
    (hTen : snap.tenant ∈ tenants)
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
          cases hSel : selectPlacementNode snap.nodes with
          | none => simp only [hSel] at hSpec; cases hSpec
          | some target =>
            simp only [hSel, List.mem_singleton] at hSpec
            subst hSpec
            exact inScope_pl_unit_apply hLab hTenAny hSub
        | some cur =>
          simp only [hPl] at hSpec
          cases hEv : shouldEvictPlacement cur.node snap.nodes with
          | false => simp only [hEv, Bool.false_eq_true, ite_false] at hSpec; cases hSpec
          | true =>
            simp only [hEv, ite_true] at hSpec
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

/-! ### Store Mutation Frame Lemmas & Rank Descent Lemmas -/

private theorem applyPlacementAction_preserves_workload {s s' : ClusterState} {act : Action}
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

private theorem workloadMatched_reconcileWorkload_nil {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} (hm : workloadMatched cfg d s) :
    reconcileWorkload (storeWlSnap s) = .ok [] := by
  obtain ⟨hwf, hName, hGen, hSpec, hRank⟩ := hm
  unfold workloadRank at hRank
  have hBad0 : badDesiredCount d s.units = 0 := by omega
  have hSur0 : surplusCount d s.units = 0 := by omega
  have hStat0 : wlStatusBad s = 0 := by omega
  have hnd := hwf.2.2.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, s.workload.name] := by
    intro u hu; rw [hwf.2.1]; exact (hwf.2.2.2.2 u hu).2.1
  have hp := collectOwnedUnits_props s.workload.name s.units hnd hOwn
  have hUActsNil : wlUnitActs s.tenant s.workload (collectOwnedUnits s.workload.name s.units) = [] := by
    rw [wlUnitActs, filterMap_nil_iff]
    intro i hi
    have hBadAll := (filter_length_zero_iff _ _).mp hBad0 i (by rw [← hSpec]; exact hi)
    have hUM : unitMatchesDesired d s.units (unitName d.name i) = true := by
      cases hum : unitMatchesDesired d s.units (unitName d.name i)
      · rw [hum] at hBadAll; cases hBadAll
      · rfl
    unfold unitMatchesDesired at hUM
    unfold wlUnitAction
    dsimp only
    rw [hp.1, hName, hSpec]
    cases hFind : findUnit s.units (unitName d.name i) with
    | none => rw [hFind] at hUM; cases hUM
    | some existing =>
      rw [hFind] at hUM
      simp only [Bool.and_eq_true] at hUM
      have hM : unitOwnedSpecMatches (desiredUnitSpecOf d) existing.spec = true := hUM.2
      simp only [desiredUnitSpecOf] at hM
      simp only [hM, Bool.not_true, Bool.false_eq_true, ite_false]
  have hDActsNil : wlDeleteActs s.tenant s.workload (collectOwnedUnits s.workload.name s.units) = [] := by
    rw [wlDeleteActs, filterMap_nil_iff]
    intro u hu
    have huMem := (hp.2.1 u).mp hu
    have hSurAll := (filter_length_zero_iff _ _).mp hSur0 u huMem
    have huOwn : u.spec.owner = [qualifiedWorkload, d.name] := by
      rw [← hName]; exact hOwn u huMem
    have hInDes : ((List.range d.spec.replicas).map (unitName d.name)).any (fun n => n == u.name) = true := by
      unfold isSurplusUnit desiredUnitNames at hSurAll
      rw [huOwn] at hSurAll
      cases hAny : ((List.range d.spec.replicas).map (unitName d.name)).any (fun n => n == u.name)
      · simp only [beq_self_eq_true, hAny, Bool.not_false, Bool.and_true] at hSurAll; cases hSurAll
      · rfl
    simp only [hName, hSpec, hInDes, ite_true]
  have hSettled : workloadStatusSettled s = true := by
    unfold wlStatusBad at hStat0
    cases hs : workloadStatusSettled s
    · simp only [hs, Bool.false_eq_true, ite_false] at hStat0; cases hStat0
    · rfl
  have hSActsNil : wlStatusActs s.tenant s.workload (collectOwnedUnits s.workload.name s.units) false = [] := by
    unfold workloadStatusSettled at hSettled
    dsimp only at hSettled
    rw [hUActsNil, hDActsNil] at hSettled
    simp only [List.isEmpty, Bool.not_true, Bool.or_self] at hSettled
    cases hl : wlStatusActs s.tenant s.workload (collectOwnedUnits s.workload.name s.units) false
    · rfl
    · rw [hl] at hSettled; cases hSettled
  unfold reconcileWorkload storeWlSnap
  have hLab : isLabel s.tenant = true := by rw [hwf.1]; exact cfg.validTenant
  have hSub : isSubdomain s.workload.name = true := by rw [hwf.2.1]; exact cfg.validName
  simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false, hUActsNil, hDActsNil,
    List.isEmpty, Bool.or_self, hSActsNil, List.nil_append]

private theorem reqsInScopeInv_preserved {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : ReqsInScopeInv cfg s) (hNext : Next cfg s s') : ReqsInScopeInv cfg s' := by
  rcases hNext with (hStut | hFault | hDel) | (hWlS | hWlR | hWlE | hWlC | hWlRoC) | (hPlS | hPlR | hPlE | hPlC | hPlRoC)
  · rw [hStut]; exact hInv
  · cases hFault <;> exact ⟨(fun h => by cases h), fun h => by cases h⟩
  · obtain ⟨r, rest, _, hBody⟩ := hDel
    cases hr : r.actor <;> simp only [hr] at hBody
    · cases hin : inScope (workloadControllerScope [cfg.tenant]) r.action.toRequest
      · simp only [hin, Bool.false_eq_true, ite_false] at hBody
        rw [hBody.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
      · simp only [hin, ite_true] at hBody
        cases happ : applyWorkloadAction { s with inFlight := rest } r.action with
        | none =>
          simp only [happ] at hBody
          rw [hBody.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
        | some sApp =>
          simp only [happ] at hBody
          subst hBody
          unfold applyWorkloadAction at happ
          cases hk : r.action.kind <;> simp only [hk] at happ
          · cases hds : r.action.unitSpec with
            | none => rw [hds] at happ; cases happ
            | some ds =>
              rw [hds] at happ
              cases hrev : (r.action.expectedRev == 0)
              · simp only [hrev, Bool.false_eq_true, ite_false] at happ
                cases hf : findUnit s.units r.action.object.name with
                | none => rw [hf] at happ; cases happ
                | some cur =>
                  rw [hf] at happ
                  cases hne : (cur.revision != r.action.expectedRev)
                  · simp only [hne, Bool.false_eq_true, ite_false] at happ; cases happ
                    exact ⟨fun _ => ⟨r.action.toRequest, rfl, hin⟩, fun h => by cases h⟩
                  · simp only [hne, ite_true] at happ; cases happ
              · simp only [hrev, ite_true] at happ
                cases hf : findUnit s.units r.action.object.name with
                | some _ => rw [hf] at happ; cases happ
                | none =>
                  rw [hf] at happ; cases happ
                  exact ⟨fun _ => ⟨r.action.toRequest, rfl, hin⟩, fun h => by cases h⟩
          · cases hds : r.action.unitSpec with
            | none => rw [hds] at happ; cases happ
            | some ds =>
              rw [hds] at happ
              cases hrev : (r.action.expectedRev == 0)
              · simp only [hrev, Bool.false_eq_true, ite_false] at happ
                cases hf : findUnit s.units r.action.object.name with
                | none => rw [hf] at happ; cases happ
                | some cur =>
                  rw [hf] at happ
                  cases hne : (cur.revision != r.action.expectedRev)
                  · simp only [hne, Bool.false_eq_true, ite_false] at happ; cases happ
                    exact ⟨fun _ => ⟨r.action.toRequest, rfl, hin⟩, fun h => by cases h⟩
                  · simp only [hne, ite_true] at happ; cases happ
              · simp only [hrev, ite_true] at happ
                cases hf : findUnit s.units r.action.object.name with
                | some _ => rw [hf] at happ; cases happ
                | none =>
                  rw [hf] at happ; cases happ
                  exact ⟨fun _ => ⟨r.action.toRequest, rfl, hin⟩, fun h => by cases h⟩
          · cases hf : findUnit s.units r.action.object.name with
            | none => rw [hf] at happ; cases happ
            | some cur =>
              rw [hf] at happ
              cases hne : (cur.revision != r.action.expectedRev)
              · simp only [hne, Bool.false_eq_true, ite_false] at happ; cases happ
                exact ⟨fun _ => ⟨r.action.toRequest, rfl, hin⟩, fun h => by cases h⟩
              · simp only [hne, ite_true] at happ; cases happ
          · cases hst : r.action.workloadStatus with
            | none => rw [hst] at happ; cases happ
            | some st =>
              rw [hst] at happ
              cases hne : (s.workload.revision != r.action.expectedRev)
              · simp only [hne, Bool.false_eq_true, ite_false] at happ; cases happ
                exact ⟨fun _ => ⟨r.action.toRequest, rfl, hin⟩, fun h => by cases h⟩
              · simp only [hne, ite_true] at happ; cases happ
          · cases happ
    · cases hin : inScope (unitPlacementControllerScope [cfg.tenant]) r.action.toRequest
      · simp only [hin, Bool.false_eq_true, ite_false] at hBody
        rw [hBody.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
      · simp only [hin, ite_true] at hBody
        cases happ : applyPlacementAction { s with inFlight := rest } r.action with
        | none =>
          simp only [happ] at hBody
          rw [hBody.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
        | some sApp =>
          simp only [happ] at hBody
          subst hBody
          unfold applyPlacementAction at happ
          cases hf : findUnit s.units r.action.object.name with
          | none => rw [hf] at happ; cases happ
          | some cur =>
            rw [hf] at happ
            cases hne : (cur.revision != r.action.expectedRev)
            · simp only [hne, Bool.false_eq_true, ite_false] at happ
              cases hk : r.action.kind <;> simp only [hk] at happ
              · cases hpl : r.action.placement with
                | none => rw [hpl] at happ; cases happ
                | some p =>
                  rw [hpl] at happ; cases happ
                  exact ⟨(fun h => by cases h), fun _ => ⟨r.action.toRequest, rfl, hin⟩⟩
              · cases happ
                exact ⟨(fun h => by cases h), fun _ => ⟨r.action.toRequest, rfl, hin⟩⟩
              · cases happ
              · cases happ
              · cases happ
                exact ⟨(fun h => by cases h), fun _ => ⟨r.action.toRequest, rfl, hin⟩⟩
            · simp only [hne, ite_true] at happ; cases happ
    · rw [hBody]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
  · rw [hWlS.2.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
  · rw [hWlR.2.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
  · obtain ⟨_, _, act, _, _, hin, hs'⟩ := hWlE
    rw [hs']; exact ⟨fun _ => ⟨act.toRequest, rfl, hin⟩, fun h => by cases h⟩
  · rw [hWlC.2.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
  · obtain ⟨_, _, _, act, _, _, hin, happ⟩ := hWlRoC
    unfold applyWorkloadAction at happ
    cases hk : act.kind <;> simp only [hk] at happ
    · cases hds : act.unitSpec with
      | none => rw [hds] at happ; cases happ
      | some ds =>
        rw [hds] at happ
        cases hrev : (act.expectedRev == 0)
        · simp only [hrev, Bool.false_eq_true, ite_false] at happ
          cases hf : findUnit s.units act.object.name with
          | none => rw [hf] at happ; cases happ
          | some cur =>
            rw [hf] at happ
            cases hne : (cur.revision != act.expectedRev)
            · simp only [hne, Bool.false_eq_true, ite_false] at happ; cases happ
              exact ⟨fun _ => ⟨act.toRequest, rfl, hin⟩, fun h => by cases h⟩
            · simp only [hne, ite_true] at happ; cases happ
        · simp only [hrev, ite_true] at happ
          cases hf : findUnit s.units act.object.name with
          | some _ => rw [hf] at happ; cases happ
          | none =>
            rw [hf] at happ; cases happ
            exact ⟨fun _ => ⟨act.toRequest, rfl, hin⟩, fun h => by cases h⟩
    · cases hds : act.unitSpec with
      | none => rw [hds] at happ; cases happ
      | some ds =>
        rw [hds] at happ
        cases hrev : (act.expectedRev == 0)
        · simp only [hrev, Bool.false_eq_true, ite_false] at happ
          cases hf : findUnit s.units act.object.name with
          | none => rw [hf] at happ; cases happ
          | some cur =>
            rw [hf] at happ
            cases hne : (cur.revision != act.expectedRev)
            · simp only [hne, Bool.false_eq_true, ite_false] at happ; cases happ
              exact ⟨fun _ => ⟨act.toRequest, rfl, hin⟩, fun h => by cases h⟩
            · simp only [hne, ite_true] at happ; cases happ
        · simp only [hrev, ite_true] at happ
          cases hf : findUnit s.units act.object.name with
          | some _ => rw [hf] at happ; cases happ
          | none =>
            rw [hf] at happ; cases happ
            exact ⟨fun _ => ⟨act.toRequest, rfl, hin⟩, fun h => by cases h⟩
    · cases hf : findUnit s.units act.object.name with
      | none => rw [hf] at happ; cases happ
      | some cur =>
        rw [hf] at happ
        cases hne : (cur.revision != act.expectedRev)
        · simp only [hne, Bool.false_eq_true, ite_false] at happ; cases happ
          exact ⟨fun _ => ⟨act.toRequest, rfl, hin⟩, fun h => by cases h⟩
        · simp only [hne, ite_true] at happ; cases happ
    · cases hst : act.workloadStatus with
      | none => rw [hst] at happ; cases happ
      | some st =>
        rw [hst] at happ
        cases hne : (s.workload.revision != act.expectedRev)
        · simp only [hne, Bool.false_eq_true, ite_false] at happ; cases happ
          exact ⟨fun _ => ⟨act.toRequest, rfl, hin⟩, fun h => by cases h⟩
        · simp only [hne, ite_true] at happ; cases happ
    · cases happ
  · rw [hPlS.2.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
  · rw [hPlR.2.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
  · obtain ⟨_, _, _, act, _, _, _, hin, hs'⟩ := hPlE
    rw [hs']; exact ⟨(fun h => by cases h), fun _ => ⟨act.toRequest, rfl, hin⟩⟩
  · rw [hPlC.2.2]; exact ⟨(fun h => by cases h), fun h => by cases h⟩
  · obtain ⟨_, _, _, act, _, hin, happ⟩ := hPlRoC
    unfold applyPlacementAction at happ
    cases hf : findUnit s.units act.object.name with
    | none => rw [hf] at happ; cases happ
    | some cur =>
      rw [hf] at happ
      cases hne : (cur.revision != act.expectedRev)
      · simp only [hne, Bool.false_eq_true, ite_false] at happ
        cases hk : act.kind <;> simp only [hk] at happ
        · cases hpl : act.placement with
          | none => rw [hpl] at happ; cases happ
          | some p =>
            rw [hpl] at happ; cases happ
            exact ⟨(fun h => by cases h), fun _ => ⟨act.toRequest, rfl, hin⟩⟩
        · cases happ
          exact ⟨(fun h => by cases h), fun _ => ⟨act.toRequest, rfl, hin⟩⟩
        · cases happ
        · cases happ
        · cases happ
          exact ⟨(fun h => by cases h), fun _ => ⟨act.toRequest, rfl, hin⟩⟩
      · simp only [hne, ite_true] at happ; cases happ

private theorem applyWorkloadAction_lastActor {s s' : ClusterState} {act : Action}
    (h : applyWorkloadAction s act = some s') : s'.lastActor = some .workload := by
  unfold applyWorkloadAction at h
  cases hk : act.kind <;> simp only [hk] at h
  · cases hds : act.unitSpec with
    | none => rw [hds] at h; cases h
    | some _ =>
      rw [hds] at h
      cases hrev : (act.expectedRev == 0) <;> simp only [hrev, Bool.false_eq_true, ite_false, ite_true] at h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h
        | some cur =>
          rw [hf] at h
          cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
          · cases h; rfl
          · cases h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h; rfl
        | some _ => rw [hf] at h; cases h
  · cases hds : act.unitSpec with
    | none => rw [hds] at h; cases h
    | some _ =>
      rw [hds] at h
      cases hrev : (act.expectedRev == 0) <;> simp only [hrev, Bool.false_eq_true, ite_false, ite_true] at h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h
        | some cur =>
          rw [hf] at h
          cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
          · cases h; rfl
          · cases h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h; rfl
        | some _ => rw [hf] at h; cases h
  · cases hf : findUnit s.units act.object.name with
    | none => rw [hf] at h; cases h
    | some cur =>
      rw [hf] at h
      cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
      · cases h; rfl
      · cases h
  · cases hst : act.workloadStatus with
    | none => rw [hst] at h; cases h
    | some _ =>
      rw [hst] at h
      cases hne : (s.workload.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
      · cases h; rfl
      · cases h
  · cases h

private theorem applyPlacementAction_lastActor {s s' : ClusterState} {act : Action}
    (h : applyPlacementAction s act = some s') : s'.lastActor = some .placement := by
  unfold applyPlacementAction at h
  cases hf : findUnit s.units act.object.name with
  | none => rw [hf] at h; cases h
  | some cur =>
    rw [hf] at h
    cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
    · cases hk : act.kind <;> simp only [hk] at h
      · cases hpl : act.placement with
        | none => rw [hpl] at h; cases h
        | some _ => rw [hpl] at h; cases h; rfl
      · cases h; rfl
      · cases h
      · cases h
      · cases h; rfl
    · cases h

private theorem next_step_workload_guarantee {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : ReqsInScopeInv cfg s) (hNext : Next cfg s s') :
    workloadGuaranteeStep cfg s s' := by
  have hInv' := reqsInScopeInv_preserved hInv hNext
  refine ⟨hInv'.1, ?_⟩
  intro hFaults hEmpty hAct d hMatch
  rcases hNext with (hStut | hFault | hDel) | (hWlS | hWlR | hWlE | hWlC | hWlRoC) | (hPlS | hPlR | hPlE | hPlC | hPlRoC)
  · rw [hStut]; exact placementPreserved_refl s
  · cases hFault <;> simp_all
  · obtain ⟨_, _, hEq, _⟩ := hDel; rw [hEmpty] at hEq; cases hEq
  · rw [hWlS.2.2] at hAct; cases hAct
  · rw [hWlR.2.2] at hAct; cases hAct
  · cases hFaults.symm.trans hWlE.1
  · rw [hWlC.2.2] at hAct; cases hAct
  · obtain ⟨_, _, _, act, rest, hRec, _, _⟩ := hWlRoC
    have hNil := workloadMatched_reconcileWorkload_nil hMatch
    rw [hNil] at hRec; cases hRec
  · rw [hPlS.2.2] at hAct; cases hAct
  · rw [hPlR.2.2] at hAct; cases hAct
  · cases hFaults.symm.trans hPlE.1
  · rw [hPlC.2.2] at hAct; cases hAct
  · obtain ⟨_, _, _, _, _, _, happ⟩ := hPlRoC
    have hPl := applyPlacementAction_lastActor happ
    rw [hPl] at hAct; cases hAct

private theorem next_step_placement_guarantee {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : ReqsInScopeInv cfg s) (hNext : Next cfg s s') :
    placementGuaranteeStep cfg s s' := by
  have hInv' := reqsInScopeInv_preserved hInv hNext
  refine ⟨hInv'.2, ?_⟩
  intro hAct
  rcases hNext with (hStut | hFault | hDel) | (hWlS | hWlR | hWlE | hWlC | hWlRoC) | (hPlS | hPlR | hPlE | hPlC | hPlRoC)
  · rw [hStut]; exact workloadPreserved_refl s
  · cases hFault <;> cases hAct
  · obtain ⟨r, rest, _, hBody⟩ := hDel
    cases hr : r.actor <;> simp only [hr] at hBody
    · cases hin : inScope (workloadControllerScope [cfg.tenant]) r.action.toRequest
      · simp only [hin, Bool.false_eq_true, ite_false] at hBody; rw [hBody.2] at hAct; cases hAct
      · simp only [hin, ite_true] at hBody
        cases happ : applyWorkloadAction { s with inFlight := rest } r.action with
        | none => simp only [happ] at hBody; rw [hBody.2] at hAct; cases hAct
        | some sApp =>
          simp only [happ] at hBody; subst hBody
          have hWl := applyWorkloadAction_lastActor happ
          rw [hWl] at hAct; cases hAct
    · cases hin : inScope (unitPlacementControllerScope [cfg.tenant]) r.action.toRequest
      · simp only [hin, Bool.false_eq_true, ite_false] at hBody; rw [hBody.2] at hAct; cases hAct
      · simp only [hin, ite_true] at hBody
        cases happ : applyPlacementAction { s with inFlight := rest } r.action with
        | none => simp only [happ] at hBody; rw [hBody.2] at hAct; cases hAct
        | some sApp =>
          simp only [happ] at hBody; subst hBody
          have hp := applyPlacementAction_preserves_workload happ
          exact ⟨hp.1, hp.2.1, hp.2.2⟩
    · rw [hBody] at hAct; cases hAct
  · rw [hWlS.2.2] at hAct; cases hAct
  · rw [hWlR.2.2] at hAct; cases hAct
  · obtain ⟨_, _, _, _, _, _, hs'⟩ := hWlE; rw [hs'] at hAct; cases hAct
  · rw [hWlC.2.2] at hAct; cases hAct
  · obtain ⟨_, _, _, _, _, _, _, happ⟩ := hWlRoC
    have hWl := applyWorkloadAction_lastActor happ
    rw [hWl] at hAct; cases hAct
  · rw [hPlS.2.2] at hAct; cases hAct
  · rw [hPlR.2.2] at hAct; cases hAct
  · obtain ⟨_, _, _, _, _, _, _, _, hs'⟩ := hPlE
    rw [hs']; exact workloadPreserved_refl s
  · rw [hPlC.2.2] at hAct; cases hAct
  · obtain ⟨_, _, _, _, _, _, happ⟩ := hPlRoC
    exact applyPlacementAction_preserves_workload happ

/-! ### Phase 1 Convergence Helpers (In-Flight Drain and Crash Restart) -/

private theorem deliverReqStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    (hne : 0 < s.inFlight.length) : enabled (deliverReqStep cfg) s := by
  cases hf : s.inFlight with
  | nil => rw [hf] at hne; simp only [List.length_nil] at hne; omega
  | cons r rest =>
    cases hr : r.actor
    · cases hin : inScope (workloadControllerScope [cfg.tenant]) r.action.toRequest
      · exact ⟨{ s with inFlight := rest, lastActor := none, lastRequest := none },
          r, rest, hf, by dsimp only; rw [hr]; dsimp only; rw [hin]; exact ⟨rfl, rfl⟩⟩
      · cases happ : applyWorkloadAction { s with inFlight := rest } r.action with
        | none =>
          exact ⟨{ s with inFlight := rest, wlRocRetries := s.wlRocRetries + 1, lastActor := none, lastRequest := none },
            r, rest, hf, by dsimp only; rw [hr]; dsimp only; rw [hin, happ]; exact ⟨rfl, rfl⟩⟩
        | some sApp =>
          exact ⟨sApp, r, rest, hf, by simp only [hr, hin, happ, ite_true]⟩
    · cases hin : inScope (unitPlacementControllerScope [cfg.tenant]) r.action.toRequest
      · exact ⟨{ s with inFlight := rest, lastActor := none, lastRequest := none },
          r, rest, hf, by dsimp only; rw [hr]; dsimp only; rw [hin]; exact ⟨rfl, rfl⟩⟩
      · cases happ : applyPlacementAction { s with inFlight := rest } r.action with
        | none =>
          exact ⟨{ s with inFlight := rest, plRocRetries := s.plRocRetries + 1, lastActor := none, lastRequest := none },
            r, rest, hf, by dsimp only; rw [hr]; dsimp only; rw [hin, happ]; exact ⟨rfl, rfl⟩⟩
        | some sApp =>
          exact ⟨sApp, r, rest, hf, by simp only [hr, hin, happ, ite_true]⟩
    · exact ⟨{ s with inFlight := rest, lastActor := none, lastRequest := none },
        r, rest, hf, by dsimp only; rw [hr]⟩

private theorem applyWorkloadAction_inFlight {s s' : ClusterState} {act : Action}
    (h : applyWorkloadAction s act = some s') : s'.inFlight = s.inFlight := by
  unfold applyWorkloadAction at h
  cases hk : act.kind <;> simp only [hk] at h
  · cases hds : act.unitSpec with
    | none => rw [hds] at h; cases h
    | some _ =>
      rw [hds] at h
      cases hrev : (act.expectedRev == 0) <;> simp only [hrev, Bool.false_eq_true, ite_false, ite_true] at h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h
        | some cur =>
          rw [hf] at h
          cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
          · cases h; rfl
          · cases h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h; rfl
        | some _ => rw [hf] at h; cases h
  · cases hds : act.unitSpec with
    | none => rw [hds] at h; cases h
    | some _ =>
      rw [hds] at h
      cases hrev : (act.expectedRev == 0) <;> simp only [hrev, Bool.false_eq_true, ite_false, ite_true] at h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h
        | some cur =>
          rw [hf] at h
          cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
          · cases h; rfl
          · cases h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h; rfl
        | some _ => rw [hf] at h; cases h
  · cases hf : findUnit s.units act.object.name with
    | none => rw [hf] at h; cases h
    | some cur =>
      rw [hf] at h
      cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
      · cases h; rfl
      · cases h
  · cases hst : act.workloadStatus with
    | none => rw [hst] at h; cases h
    | some _ =>
      rw [hst] at h
      cases hne : (s.workload.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
      · cases h; rfl
      · cases h
  · cases h

private theorem applyPlacementAction_inFlight {s s' : ClusterState} {act : Action}
    (h : applyPlacementAction s act = some s') : s'.inFlight = s.inFlight := by
  unfold applyPlacementAction at h
  cases hf : findUnit s.units act.object.name with
  | none => rw [hf] at h; cases h
  | some cur =>
    rw [hf] at h
    cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
    · cases hk : act.kind <;> simp only [hk] at h
      · cases hpl : act.placement with
        | none => rw [hpl] at h; cases h
        | some _ => rw [hpl] at h; cases h; rfl
      · cases h; rfl
      · cases h
      · cases h
      · cases h; rfl
    · cases h

private theorem applyWorkloadAction_flags {s s' : ClusterState} {act : Action}
    (h : applyWorkloadAction s act = some s') :
    s'.faultsStopped = s.faultsStopped ∧ s'.wlCrashed = s.wlCrashed ∧
    s'.plCrashed = s.plCrashed ∧ s'.tenant = s.tenant := by
  unfold applyWorkloadAction at h
  cases hk : act.kind <;> simp only [hk] at h
  · cases hds : act.unitSpec with
    | none => rw [hds] at h; cases h
    | some _ =>
      rw [hds] at h
      cases hrev : (act.expectedRev == 0) <;> simp only [hrev, Bool.false_eq_true, ite_false, ite_true] at h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h
        | some cur =>
          rw [hf] at h
          cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
          · cases h; exact ⟨rfl, rfl, rfl, rfl⟩
          · cases h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h; exact ⟨rfl, rfl, rfl, rfl⟩
        | some _ => rw [hf] at h; cases h
  · cases hds : act.unitSpec with
    | none => rw [hds] at h; cases h
    | some _ =>
      rw [hds] at h
      cases hrev : (act.expectedRev == 0) <;> simp only [hrev, Bool.false_eq_true, ite_false, ite_true] at h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h
        | some cur =>
          rw [hf] at h
          cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
          · cases h; exact ⟨rfl, rfl, rfl, rfl⟩
          · cases h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h; exact ⟨rfl, rfl, rfl, rfl⟩
        | some _ => rw [hf] at h; cases h
  · cases hf : findUnit s.units act.object.name with
    | none => rw [hf] at h; cases h
    | some cur =>
      rw [hf] at h
      cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
      · cases h; exact ⟨rfl, rfl, rfl, rfl⟩
      · cases h
  · cases hst : act.workloadStatus with
    | none => rw [hst] at h; cases h
    | some _ =>
      rw [hst] at h
      cases hne : (s.workload.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
      · cases h; exact ⟨rfl, rfl, rfl, rfl⟩
      · cases h
  · cases h

private theorem applyPlacementAction_flags {s s' : ClusterState} {act : Action}
    (h : applyPlacementAction s act = some s') :
    s'.faultsStopped = s.faultsStopped ∧ s'.wlCrashed = s.wlCrashed ∧
    s'.plCrashed = s.plCrashed ∧ s'.tenant = s.tenant := by
  unfold applyPlacementAction at h
  cases hf : findUnit s.units act.object.name with
  | none => rw [hf] at h; cases h
  | some cur =>
    rw [hf] at h
    cases hne : (cur.revision != act.expectedRev) <;> simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
    · cases hk : act.kind <;> simp only [hk] at h
      · cases hpl : act.placement with
        | none => rw [hpl] at h; cases h
        | some _ => rw [hpl] at h; cases h; exact ⟨rfl, rfl, rfl, rfl⟩
      · cases h; exact ⟨rfl, rfl, rfl, rfl⟩
      · cases h
      · cases h
      · cases h; exact ⟨rfl, rfl, rfl, rfl⟩
    · cases h

private theorem deliverReqStep_shrinks_inFlight {cfg : ClusterConfig} {s s' : ClusterState}
    (h : deliverReqStep cfg s s') : s'.inFlight.length < s.inFlight.length := by
  obtain ⟨r, rest, hEq, hBody⟩ := h
  have hLen : s'.inFlight = rest := by
    cases hr : r.actor <;> simp only [hr] at hBody
    · cases hin : inScope (workloadControllerScope [cfg.tenant]) r.action.toRequest <;>
        simp only [hin, Bool.false_eq_true, ite_false, ite_true] at hBody
      · rw [hBody.2]
      · cases happ : applyWorkloadAction { s with inFlight := rest } r.action with
        | none => simp only [happ] at hBody; rw [hBody.2]
        | some sApp => simp only [happ] at hBody; subst hBody; exact applyWorkloadAction_inFlight happ
    · cases hin : inScope (unitPlacementControllerScope [cfg.tenant]) r.action.toRequest <;>
        simp only [hin, Bool.false_eq_true, ite_false, ite_true] at hBody
      · rw [hBody.2]
      · cases happ : applyPlacementAction { s with inFlight := rest } r.action with
        | none => simp only [happ] at hBody; rw [hBody.2]
        | some sApp => simp only [happ] at hBody; subst hBody; exact applyPlacementAction_inFlight happ
    · rw [hBody]
  rw [hLen, hEq, List.length_cons]
  omega

private theorem deliverReqStep_preserves_flags {cfg : ClusterConfig} {s s' : ClusterState}
    (h : deliverReqStep cfg s s') :
    s'.faultsStopped = s.faultsStopped ∧ s'.wlCrashed = s.wlCrashed ∧
    s'.plCrashed = s.plCrashed := by
  obtain ⟨r, rest, _, hBody⟩ := h
  cases hr : r.actor <;> simp only [hr] at hBody
  · cases hin : inScope (workloadControllerScope [cfg.tenant]) r.action.toRequest <;>
      simp only [hin, Bool.false_eq_true, ite_false, ite_true] at hBody
    · rw [hBody.2]; exact ⟨rfl, rfl, rfl⟩
    · cases happ : applyWorkloadAction { s with inFlight := rest } r.action with
      | none => simp only [happ] at hBody; rw [hBody.2]; exact ⟨rfl, rfl, rfl⟩
      | some sApp =>
        simp only [happ] at hBody; subst hBody
        have hf := applyWorkloadAction_flags happ
        exact ⟨hf.1, hf.2.1, hf.2.2.1⟩
  · cases hin : inScope (unitPlacementControllerScope [cfg.tenant]) r.action.toRequest <;>
      simp only [hin, Bool.false_eq_true, ite_false, ite_true] at hBody
    · rw [hBody.2]; exact ⟨rfl, rfl, rfl⟩
    · cases happ : applyPlacementAction { s with inFlight := rest } r.action with
      | none => simp only [happ] at hBody; rw [hBody.2]; exact ⟨rfl, rfl, rfl⟩
      | some sApp =>
        simp only [happ] at hBody; subst hBody
        have hf := applyPlacementAction_flags happ
        exact ⟨hf.1, hf.2.1, hf.2.2.1⟩
  · rw [hBody]; exact ⟨rfl, rfl, rfl⟩

/-! ### Workload RoC Rank Descent & Enabledness -/

private theorem wlRoCStep_enabled_and_decreases {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState}
    (hDes : workloadDesiredStable cfg d s)
    (hFaults : s.faultsStopped = true) (hEmpty : s.inFlight = []) (hRun : s.wlCrashed = false)
    (hPos : 0 < workloadRank d s) :
    enabled (wlRoCStep cfg) s ∧
    ∀ s', wlRoCStep cfg s s' → workloadRank d s' < workloadRank d s := by
  obtain ⟨hwf, hName, hGen, hSpec, hCfgName, hChild⟩ := hDes
  have hnd := hwf.2.2.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, s.workload.name] := by
    intro u hu; rw [hwf.2.1]; exact (hwf.2.2.2.2 u hu).2.1
  have hp := collectOwnedUnits_props s.workload.name s.units hnd hOwn
  have hLab : isLabel s.tenant = true := by rw [hwf.1]; exact cfg.validTenant
  have hSub : isSubdomain s.workload.name = true := by rw [hwf.2.1]; exact cfg.validName
  let owned := collectOwnedUnits s.workload.name s.units
  let uActs := wlUnitActs s.tenant s.workload owned
  let dActs := wlDeleteActs s.tenant s.workload owned
  let sActs := wlStatusActs s.tenant s.workload owned (!uActs.isEmpty || !dActs.isEmpty)
  have hRecEq : reconcileWorkload (storeWlSnap s) = .ok (uActs ++ dActs ++ sActs) := by
    unfold reconcileWorkload storeWlSnap
    dsimp only
    rw [hLab, hSub]
    rfl
  have hNotNil : uActs ++ dActs ++ sActs ≠ [] := by
    intro hNil
    have hU0 : uActs = [] := by
      cases hu : uActs
      · rfl
      · rw [hu] at hNil; simp only [List.cons_append] at hNil; cases hNil
    have hD0 : dActs = [] := by
      rw [hU0] at hNil
      cases hd : dActs
      · rfl
      · rw [hd] at hNil; simp only [List.nil_append, List.cons_append] at hNil; cases hNil
    have hS0 : sActs = [] := by rw [hU0, hD0] at hNil; simpa only [List.nil_append] using hNil
    have hBad0 : badDesiredCount d s.units = 0 := by
      rw [badDesiredCount, filter_length_zero_iff]
      intro i hi
      dsimp only [uActs, owned] at hU0
      unfold wlUnitActs at hU0
      dsimp only at hU0
      have hNone := (filterMap_nil_iff _ _).mp hU0 i (by rw [hSpec]; exact hi)
      unfold wlUnitAction at hNone
      dsimp only at hNone
      rw [hp.1, hName, hSpec] at hNone
      unfold unitMatchesDesired
      cases hf : findUnit s.units (unitName d.name i) with
      | none => rw [hf] at hNone; cases hNone
      | some ex =>
        rw [hf] at hNone
        have hExOwn : ex.spec.owner = [qualifiedWorkload, d.name] := by
          rw [← hName]; exact hOwn ex (findUnit_mem hf).1
        cases hm : unitOwnedSpecMatches (desiredUnitSpecOf d) ex.spec
        · simp only [desiredUnitSpecOf] at hm
          simp only [hm, Bool.not_false, ite_true] at hNone; cases hNone
        · simp only [hExOwn, beq_self_eq_true, hm, Bool.and_true, Bool.not_true]
    have hSur0 : surplusCount d s.units = 0 := by
      rw [surplusCount, filter_length_zero_iff]
      intro u hu
      dsimp only [dActs, owned] at hD0
      unfold wlDeleteActs at hD0
      dsimp only at hD0
      have hNone := (filterMap_nil_iff _ _).mp hD0 u ((hp.2.1 u).mpr hu)
      rw [hName, hSpec] at hNone
      unfold isSurplusUnit desiredUnitNames
      cases hAny : ((List.range d.spec.replicas).map (unitName d.name)).any (fun n => n == u.name)
      · simp only [hAny, Bool.false_eq_true, ite_false] at hNone; cases hNone
      · simp only [Bool.not_true, Bool.and_false]
    have hStat0 : wlStatusBad s = 0 := by
      unfold wlStatusBad workloadStatusSettled
      dsimp only
      dsimp only [sActs, uActs, dActs, owned] at hS0
      simp only [hS0]
      rfl
    unfold workloadRank at hPos
    omega
  have hInScopeAll : ∀ a, a ∈ uActs ++ dActs ++ sActs →
      inScope (workloadControllerScope [cfg.tenant]) a.toRequest = true := by
    apply reconcileWorkload_inScope (snap := storeWlSnap s) (tenants := [cfg.tenant])
    · dsimp only [storeWlSnap]; rw [hwf.1]; exact List.mem_cons_self
    · intro i hi; dsimp only [storeWlSnap] at hi ⊢; rw [hSpec] at hi; rw [hName]; exact hChild i hi
    · intro u hu; exact (hwf.2.2.2.2 u hu).2.2
    · exact hRecEq
  -- Analyze the head action of `uActs ++ dActs ++ sActs`
  have hHeadProgress : ∀ act rest, uActs ++ dActs ++ sActs = act :: rest →
      ∃ s', applyWorkloadAction s act = some s' ∧ workloadRank d s' < workloadRank d s := by
    intro act rest hEq
    cases hU : uActs with
    | cons ua urest =>
      rw [hU, List.cons_append, List.cons_append] at hEq
      cases hEq
      dsimp only [uActs, owned] at hU
      unfold wlUnitActs at hU
      dsimp only at hU
      obtain ⟨i, hiRange, hiAct⟩ := filterMap_cons_head _ _ act urest hU
      have hiRangeD : i ∈ List.range d.spec.replicas := by rw [← hSpec]; exact hiRange
      have huNameMem : unitName d.name i ∈ desiredUnitNames d :=
        List.mem_map.mpr ⟨i, hiRangeD, rfl⟩
      have huNameIn : (desiredUnitNames d).any (fun n => n == unitName d.name i) = true :=
        List.any_eq_true.mpr ⟨unitName d.name i, huNameMem, beq_self_eq_true _⟩
      unfold wlUnitAction at hiAct
      dsimp only at hiAct
      rw [hp.1, hName, hSpec] at hiAct
      cases hFind : findUnit s.units (unitName d.name i) with
      | none =>
        rw [hFind] at hiAct; cases hiAct
        let ds : UnitSpec := {
          owner := [qualifiedWorkload, d.name]
          template := d.spec.template
          refs := d.spec.refs
          placement := none
        }
        let actVal : Action := {
          kind := .apply, tenant := s.tenant,
          object := { group := groupWork, kind := kindUnit, name := unitName d.name i },
          expectedRev := 0, specLeafPaths := desiredUnitLeafPaths ds,
          unitSpec := some ds, placement := none,
          workloadStatus := none, statusOps := []
        }
        let newU : UnitItem := {
          name := unitName d.name i
          generation := 1
          revision := 1
          spec := { owner := [qualifiedWorkload, d.name], template := d.spec.template,
                    refs := d.spec.refs, placement := none }
          status := { phase := .pending, conditions := [] }
          hasStatus := false
        }
        let sNext : ClusterState := { s with
          units := s.units ++ [newU]
          lastActor := some .workload
          lastRequest := some actVal.toRequest
        }
        have hNewName : newU.name = unitName d.name i := rfl
        have hNewSpec : newU.spec = desiredUnitSpecOf d := rfl
        have hDesOwner : (desiredUnitSpecOf d).owner = [qualifiedWorkload, d.name] := rfl
        have hApp : applyWorkloadAction s actVal = some sNext := by
          unfold applyWorkloadAction
          dsimp only [actVal, sNext, newU, ds]
          rw [hFind]
          rfl
        refine ⟨sNext, hApp, ?_⟩
        have hBadLt : badDesiredCount d (s.units ++ [newU]) < badDesiredCount d s.units := by
          refine filter_length_lt_of_imp (List.range d.spec.replicas)
            (fun j => !unitMatchesDesired d s.units (unitName d.name j))
            (fun j => !unitMatchesDesired d (s.units ++ [newU]) (unitName d.name j))
            ?_ i hiRangeD ?_ ?_
          · intro j hj
            rw [unitMatchesDesired, findUnit_append_none (uNew := newU) (unitName d.name j) hFind, hNewName] at hj
            cases hjn : (unitName d.name i == unitName d.name j)
            · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
            · simp only [hjn, ite_true, hNewSpec, hDesOwner, beq_self_eq_true, Bool.true_and,
                unitOwnedSpecMatches_refl, Bool.not_true] at hj
              cases hj
          · simp only [unitMatchesDesired, hFind, Bool.not_false]
          · simp only [unitMatchesDesired, findUnit_append_none (uNew := newU) (unitName d.name i) hFind,
              hNewName, beq_self_eq_true, ite_true, hNewSpec, hDesOwner, Bool.true_and,
              unitOwnedSpecMatches_refl, Bool.not_true]
        have hSurLe : surplusCount d (s.units ++ [newU]) ≤ surplusCount d s.units := by
          have hAppFilter : ∀ (l : List UnitItem) (p : UnitItem → Bool),
              p newU = false → ((l ++ [newU]).filter p).length = (l.filter p).length := by
            intro l p hpF
            induction l with
            | nil => simp only [List.nil_append, List.filter, hpF]
            | cons x xs ih =>
              cases hpx : p x
              · simp only [List.cons_append, List.filter, hpx, ih]
              · simp only [List.cons_append, List.filter, hpx, List.length_cons, ih]
          have hNotSur : isSurplusUnit d newU = false := by
            simp only [isSurplusUnit, hNewName, huNameIn, Bool.not_true, Bool.and_false]
          unfold surplusCount
          rw [hAppFilter s.units (isSurplusUnit d) hNotSur]
          exact Nat.le_refl _
        have hStatLe : ∀ s1 : ClusterState, wlStatusBad s1 ≤ 1 := fun s1 => by
          unfold wlStatusBad; cases workloadStatusSettled s1 <;> decide
        have hSt1 := hStatLe sNext
        unfold workloadRank
        dsimp only [sNext] at hSt1 ⊢
        omega
      | some ex =>
        rw [hFind] at hiAct
        cases hM : unitOwnedSpecMatches (desiredUnitSpecOf d) ex.spec with
        | true =>
          simp only [desiredUnitSpecOf] at hM
          simp only [hM, Bool.not_true, Bool.false_eq_true, ite_false] at hiAct; cases hiAct
        | false =>
          let ds : UnitSpec := {
            owner := [qualifiedWorkload, d.name]
            template := d.spec.template
            refs := d.spec.refs
            placement := none
          }
          have hMExp : unitOwnedSpecMatches
              { owner := [qualifiedWorkload, d.name], template := d.spec.template,
                refs := d.spec.refs, placement := none } ex.spec = false := hM
          simp only [hMExp, Bool.not_false, ite_true] at hiAct
          have hExRevPos : ex.revision ≥ 1 := (hwf.2.2.2.2 ex (findUnit_mem hFind).1).1
          have hRevNe0 : (ex.revision == 0) = false := by
            cases hr : (ex.revision == 0)
            · rfl
            · have := beq_iff_eq.mp hr; omega
          have hRevEq : (ex.revision != ex.revision) = false := by
            simp only [bne, beq_self_eq_true, Bool.not_true]
          cases hiAct
          let fUpd : UnitItem → UnitItem := fun u => {
            u with
            generation := u.generation + 1
            revision := u.revision + 1
            spec := { u.spec with owner := [qualifiedWorkload, d.name],
                                  template := d.spec.template, refs := d.spec.refs }
          }
          let actVal : Action := {
            kind := if hasRetiredUnitOwnedFields ds ex.spec then ActionKind.prune else ActionKind.apply,
            tenant := s.tenant,
            object := { group := groupWork, kind := kindUnit, name := unitName d.name i },
            expectedRev := ex.revision, specLeafPaths := desiredUnitLeafPaths ds,
            unitSpec := some ds, placement := none,
            workloadStatus := none, statusOps := []
          }
          let sNext : ClusterState := { s with
            units := updateUnitByName (unitName d.name i) fUpd s.units
            lastActor := some .workload
            lastRequest := some actVal.toRequest
          }
          have hBadLt : badDesiredCount d (updateUnitByName (unitName d.name i) fUpd s.units) <
              badDesiredCount d s.units := by
            refine filter_length_lt_of_imp (List.range d.spec.replicas)
              (fun j => !unitMatchesDesired d s.units (unitName d.name j))
              (fun j => !unitMatchesDesired d (updateUnitByName (unitName d.name i) fUpd s.units) (unitName d.name j))
              ?_ i hiRangeD ?_ ?_
            · intro j hj
              rw [unitMatchesDesired, findUnit_updateUnitByName (unitName d.name i) fUpd (fun _ => rfl) (unitName d.name j)] at hj
              cases hjn : (unitName d.name i == unitName d.name j)
              · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
              · simp only [hjn, ite_true] at hj
                rw [← beq_iff_eq.mp hjn, hFind] at hj
                simp only [Option.map, fUpd, beq_self_eq_true, Bool.true_and] at hj
                have hRefl : unitOwnedSpecMatches (desiredUnitSpecOf d)
                    { owner := [qualifiedWorkload, d.name], template := d.spec.template,
                      refs := d.spec.refs, placement := ex.spec.placement } = true := by
                  simp only [desiredUnitSpecOf, unitOwnedSpecMatches, beq_self_eq_true,
                    refMapEqual_refl, templateEquivalent_refl, Bool.and_self]
                rw [hRefl] at hj; cases hj
            · simp only [unitMatchesDesired, hFind, hM, Bool.and_false, Bool.not_false]
            · simp only [unitMatchesDesired,
                findUnit_updateUnitByName (unitName d.name i) fUpd (fun _ => rfl) (unitName d.name i),
                beq_self_eq_true, ite_true, hFind, Option.map, fUpd, Bool.true_and]
              have hRefl : unitOwnedSpecMatches (desiredUnitSpecOf d)
                  { owner := [qualifiedWorkload, d.name], template := d.spec.template,
                    refs := d.spec.refs, placement := ex.spec.placement } = true := by
                simp only [desiredUnitSpecOf, unitOwnedSpecMatches, beq_self_eq_true,
                  refMapEqual_refl, templateEquivalent_refl, Bool.and_self]
              rw [hRefl]; rfl
          have hSurLe : surplusCount d (updateUnitByName (unitName d.name i) fUpd s.units) ≤
              surplusCount d s.units := by
            have hAux : ∀ (l : List UnitItem),
                ((updateUnitByName (unitName d.name i) fUpd l).filter (isSurplusUnit d)).length ≤
                (l.filter (isSurplusUnit d)).length := by
              intro l
              induction l with
              | nil => exact Nat.le_refl 0
              | cons x xs ih =>
                simp only [updateUnitByName]
                cases hxn : (x.name == unitName d.name i)
                · simp only [Bool.false_eq_true, ite_false]
                  cases hsx : isSurplusUnit d x
                  · simp only [List.filter, hsx]; exact ih
                  · simp only [List.filter, hsx, List.length_cons]; omega
                · have hxEq := beq_iff_eq.mp hxn
                  have hF : isSurplusUnit d (fUpd x) = false := by
                    simp only [isSurplusUnit, fUpd, hxEq, huNameIn, Bool.not_true, Bool.and_false]
                  simp only [ite_true]
                  cases hsx : isSurplusUnit d x <;>
                    simp only [List.filter, hF, hsx, List.length_cons] <;> omega
            exact hAux s.units
          have hApp : applyWorkloadAction s actVal = some sNext := by
            unfold applyWorkloadAction
            dsimp only [actVal, sNext, fUpd, ds]
            cases hasRetiredUnitOwnedFields
                { owner := [qualifiedWorkload, d.name], template := d.spec.template,
                  refs := d.spec.refs, placement := none } ex.spec <;>
              simp only [hRevNe0, Bool.false_eq_true, ite_false, ite_true, hFind, hRevEq]
          refine ⟨sNext, hApp, ?_⟩
          have hStatLe : ∀ s1 : ClusterState, wlStatusBad s1 ≤ 1 := fun s1 => by
            unfold wlStatusBad; cases workloadStatusSettled s1 <;> decide
          have hSt1 := hStatLe sNext
          unfold workloadRank
          dsimp only [sNext] at hSt1 ⊢
          omega
    | nil =>
      rw [hU, List.nil_append] at hEq
      cases hD : dActs with
      | cons da drest =>
        rw [hD, List.cons_append] at hEq
        cases hEq
        dsimp only [dActs, owned] at hD
        unfold wlDeleteActs at hD
        dsimp only at hD
        obtain ⟨uDel, huDelOwn, huDelAct⟩ := filterMap_cons_head _ _ act drest hD
        cases hIn : ((List.range s.workload.spec.replicas).map (unitName s.workload.name)).any (fun n => n == uDel.name)
        · simp only [hIn, Bool.false_eq_true, ite_false] at huDelAct; cases huDelAct
          have huDelMem : uDel ∈ s.units := (hp.2.1 uDel).mp huDelOwn
          have hFind := findUnit_of_mem_nodup hnd huDelMem
          have hRevEq : (uDel.revision != uDel.revision) = false := by
            simp only [bne, beq_self_eq_true, Bool.not_true]
          let actVal : Action := {
            kind := .delete, tenant := s.tenant,
            object := { group := groupWork, kind := kindUnit, name := uDel.name },
            expectedRev := uDel.revision, specLeafPaths := [], unitSpec := none,
            placement := none, workloadStatus := none, statusOps := []
          }
          let sNext : ClusterState := { s with
            units := removeUnitByName uDel.name s.units
            lastActor := some .workload
            lastRequest := some actVal.toRequest
          }
          have hApp : applyWorkloadAction s actVal = some sNext := by
            unfold applyWorkloadAction
            simp only [actVal, sNext, hFind, hRevEq, Bool.false_eq_true, ite_false]
          refine ⟨sNext, hApp, ?_⟩
          have hBadEq : badDesiredCount d (removeUnitByName uDel.name s.units) =
              badDesiredCount d s.units := by
            unfold badDesiredCount
            apply filter_length_eq_of_eq
            intro j hj
            have hne : (uDel.name == unitName d.name j) = false := by
              cases heq : (uDel.name == unitName d.name j)
              · rfl
              · have h1 : unitName d.name j = uDel.name := (beq_iff_eq.mp heq).symm
                have h2 : uDel.name ∈ (List.range s.workload.spec.replicas).map (unitName s.workload.name) := by
                  rw [hName, hSpec, ← h1]
                  exact List.mem_map.mpr ⟨j, hj, rfl⟩
                have h3 : ((List.range s.workload.spec.replicas).map (unitName s.workload.name)).any (fun n => n == uDel.name) = true :=
                  List.any_eq_true.mpr ⟨uDel.name, h2, beq_self_eq_true _⟩
                rw [h3] at hIn; cases hIn
            simp only [unitMatchesDesired, findUnit_removeUnitByName uDel.name (unitName d.name j),
              hne, Bool.false_eq_true, ite_false]
          have hSurLt : surplusCount d (removeUnitByName uDel.name s.units) < surplusCount d s.units := by
            have huDelSur : isSurplusUnit d uDel = true := by
              unfold isSurplusUnit desiredUnitNames
              have hOwnDel : uDel.spec.owner = [qualifiedWorkload, d.name] := by
                rw [← hName]; exact hOwn uDel huDelMem
              rw [hName, hSpec] at hIn
              simp only [hOwnDel, beq_self_eq_true, hIn, Bool.not_false, Bool.and_true]
            have hAux : ∀ (l : List UnitItem),
                uDel ∈ l →
                ((removeUnitByName uDel.name l).filter (isSurplusUnit d)).length <
                (l.filter (isSurplusUnit d)).length := by
              intro l
              induction l with
              | nil => intro hm; cases hm
              | cons x xs ih =>
                intro hm
                have hLe : ∀ (k : List UnitItem),
                    ((removeUnitByName uDel.name k).filter (isSurplusUnit d)).length ≤
                    (k.filter (isSurplusUnit d)).length := by
                  intro k
                  induction k with
                  | nil => exact Nat.le_refl 0
                  | cons y ys ihk =>
                    simp only [removeUnitByName]
                    cases (y.name == uDel.name)
                    · simp only [Bool.false_eq_true, ite_false]
                      cases hsy : isSurplusUnit d y <;>
                        simp only [List.filter, hsy, List.length_cons] <;> omega
                    · simp only [ite_true]
                      cases hsy : isSurplusUnit d y <;>
                        simp only [List.filter, hsy, List.length_cons] <;> omega
                simp only [removeUnitByName]
                rcases List.mem_cons.mp hm with rfl | hm'
                · simp only [beq_self_eq_true, ite_true, List.filter, huDelSur, List.length_cons]
                  have := hLe xs; omega
                · cases (x.name == uDel.name)
                  · simp only [Bool.false_eq_true, ite_false]
                    have := ih hm'
                    cases hsx : isSurplusUnit d x <;>
                      simp only [List.filter, hsx, List.length_cons] <;> omega
                  · simp only [ite_true]
                    have := ih hm'
                    cases hsx : isSurplusUnit d x <;>
                      simp only [List.filter, hsx, List.length_cons] <;> omega
            exact hAux s.units huDelMem
          have hStatLe : ∀ s1 : ClusterState, wlStatusBad s1 ≤ 1 := fun s1 => by
            unfold wlStatusBad; cases workloadStatusSettled s1 <;> decide
          have hSt1 := hStatLe sNext
          unfold workloadRank
          dsimp only [sNext] at hSt1 ⊢
          omega
        · simp only [hIn, ite_true] at huDelAct; cases huDelAct
      | nil =>
        rw [hD, List.nil_append] at hEq
        have hStatusEq : sActs = act :: rest := hEq
        dsimp only [sActs] at hStatusEq
        unfold wlStatusActs at hStatusEq
        dsimp only at hStatusEq
        cases hNeed : (!s.workload.hasStatus ||
            !workloadStatusMatches (wlDesiredStatus s.workload owned (!uActs.isEmpty || !dActs.isEmpty)) s.workload.status)
        · simp only [hNeed, Bool.false_eq_true, ite_false] at hStatusEq; cases hStatusEq
        · simp only [hNeed, ite_true] at hStatusEq; cases hStatusEq
          have hRevEq : (s.workload.revision != s.workload.revision) = false := by
            simp only [bne, beq_self_eq_true, Bool.not_true]
          let stNew := wlDesiredStatus s.workload owned false
          have hScFalse : (!uActs.isEmpty || !dActs.isEmpty) = false := by
            rw [hU, hD]; rfl
          let actVal : Action := {
            kind := .updateStatus, tenant := s.tenant,
            object := { group := groupWork, kind := kindWorkload, name := s.workload.name },
            expectedRev := s.workload.revision, specLeafPaths := [], unitSpec := none,
            placement := none,
            workloadStatus := some (wlDesiredStatus s.workload owned (!uActs.isEmpty || !dActs.isEmpty)),
            statusOps := []
          }
          let sNext : ClusterState := { s with
            workload := { s.workload with revision := s.workload.revision + 1, status := stNew, hasStatus := true }
            lastActor := some .workload
            lastRequest := some actVal.toRequest
          }
          have hApp : applyWorkloadAction s actVal = some sNext := by
            unfold applyWorkloadAction
            simp only [actVal, sNext, stNew, hRevEq, Bool.false_eq_true, ite_false, hScFalse]
          refine ⟨sNext, hApp, ?_⟩
          have hSettled' : workloadStatusSettled sNext = true := by
            unfold workloadStatusSettled
            dsimp only [sNext]
            have hU' : wlUnitActs s.tenant
                { name := s.workload.name, generation := s.workload.generation,
                  revision := s.workload.revision + 1, spec := s.workload.spec,
                  status := stNew, hasStatus := true }
                (collectOwnedUnits s.workload.name s.units) = [] := hU
            have hD' : wlDeleteActs s.tenant
                { name := s.workload.name, generation := s.workload.generation,
                  revision := s.workload.revision + 1, spec := s.workload.spec,
                  status := stNew, hasStatus := true }
                (collectOwnedUnits s.workload.name s.units) = [] := hD
            have hDesEq : wlDesiredStatus
                { name := s.workload.name, generation := s.workload.generation,
                  revision := s.workload.revision + 1, spec := s.workload.spec,
                  status := stNew, hasStatus := true }
                (collectOwnedUnits s.workload.name s.units) false =
                wlDesiredStatus s.workload (collectOwnedUnits s.workload.name s.units) false := rfl
            have hStEq : stNew = wlDesiredStatus s.workload (collectOwnedUnits s.workload.name s.units) false := rfl
            rw [hU', hD']
            have hSc0 : (!(([] : List Action).isEmpty) || !(([] : List Action).isEmpty)) = false := rfl
            rw [hSc0]
            unfold wlStatusActs
            dsimp only
            simp only [hDesEq]
            simp only [hStEq, workloadStatusMatches_desired, Bool.not_true, Bool.or_self,
              Bool.false_eq_true, ite_false, List.isEmpty]
          have hNotSettled : workloadStatusSettled s = false := by
            unfold workloadStatusSettled
            dsimp only
            dsimp only [owned, uActs, dActs] at hNeed
            unfold wlStatusActs
            dsimp only
            rw [hNeed]
            rfl
          unfold workloadRank wlStatusBad
          simp only [hSettled', hNotSettled, Bool.false_eq_true, ite_true, ite_false]
          dsimp only [sNext]
          omega
  -- Combine into enabledness and universal rank decrease
  cases hAll : uActs ++ dActs ++ sActs with
  | nil => exact False.elim (hNotNil hAll)
  | cons act0 rest0 =>
    obtain ⟨s0, hApp0, hDec0⟩ := hHeadProgress act0 rest0 hAll
    refine ⟨⟨s0, hFaults, hEmpty, hRun, act0, rest0, by rw [hRecEq, hAll],
      hInScopeAll act0 (by rw [hAll]; exact List.mem_cons_self), hApp0⟩, ?_⟩
    intro s' hRoC
    obtain ⟨_, _, _, act1, rest1, hRec1, _, hApp1⟩ := hRoC
    rw [hRecEq, hAll] at hRec1
    cases hRec1
    rw [hApp0] at hApp1
    cases hApp1
    exact hDec0

/-! ### Placement RoC Rank Descent & Enabledness -/

private theorem selectPlacementNode_foldl_spec (nodes : List NodeCandidate) (init : Option String)
    (target : String)
    (h : nodes.foldl (fun best c =>
      if !isPlacementEligible c then best
      else match best with
        | none => some c.name
        | some b => if strLt c.name b then some c.name else some b) init = some target) :
    init = some target ∨ ∃ c, c ∈ nodes ∧ c.name = target ∧ isPlacementEligible c = true := by
  induction nodes generalizing init with
  | nil => exact Or.inl h
  | cons c rest ih =>
    simp only [List.foldl_cons] at h
    rcases ih _ h with hInit' | ⟨c', hc', hnm, helig⟩
    · cases hel : isPlacementEligible c
      · simp only [hel, Bool.not_false, ite_true] at hInit'
        exact Or.inl hInit'
      · simp only [hel, Bool.not_true, Bool.false_eq_true, ite_false] at hInit'
        cases init with
        | none =>
          cases hInit'
          exact Or.inr ⟨c, List.mem_cons_self, rfl, hel⟩
        | some b =>
          cases hlt : strLt c.name b
          · simp only [hlt, Bool.false_eq_true, ite_false] at hInit'
            exact Or.inl hInit'
          · simp only [hlt, ite_true] at hInit'
            cases hInit'
            exact Or.inr ⟨c, List.mem_cons_self, rfl, hel⟩
    · exact Or.inr ⟨c', List.mem_cons_of_mem c hc', hnm, helig⟩

private theorem selectPlacementNode_not_evict {nodes : List NodeCandidate} {target : String}
    (hnd : nodesNoDup nodes) (hSel : selectPlacementNode nodes = some target) :
    shouldEvictPlacement target nodes = false := by
  rcases selectPlacementNode_foldl_spec nodes none target hSel with hNone | ⟨c, hcMem, hcName, hcElig⟩
  · cases hNone
  · simp only [isPlacementEligible, Bool.and_eq_true, Bool.not_eq_true'] at hcElig
    have hEvF : c.evictable = false := hcElig.1.2
    have hLab : isLabel target = true := by rw [← hcName]; exact hcElig.2
    have hNeEmpty : (target == "") = false := by
      cases h : (target == "")
      · rfl
      · have heq := beq_iff_eq.mp h
        rw [heq] at hLab; cases hLab
    unfold shouldEvictPlacement
    simp only [hNeEmpty, Bool.false_eq_true, ite_false]
    have hGo : ∀ (ns : List NodeCandidate),
        nodesNoDup ns → c ∈ ns → shouldEvictPlacementGo target ns = false := by
      intro ns
      induction ns with
      | nil => intro _ hm; cases hm
      | cons n rest ih =>
        intro hnd' hm
        obtain ⟨hNeRest, hndRest⟩ := hnd'
        unfold shouldEvictPlacementGo
        rcases List.mem_cons.mp hm with rfl | hm'
        · simp only [hcName, beq_self_eq_true, ite_true, hEvF]
        · have hne : n.name ≠ target := by
            rw [← hcName]
            exact fun heq => hNeRest c hm' heq.symm
          have hbeq : (n.name == target) = false := by
            cases h : (n.name == target)
            · rfl
            · exact False.elim (hne (beq_iff_eq.mp h))
          simp only [hbeq, Bool.false_eq_true, ite_false]
          exact ih hndRest hm'
    exact hGo nodes hnd hcMem

private theorem plPlan_statusOps_independent_tenant (t1 t2 : String) (u : UnitItem)
    (nodes : List NodeCandidate) :
    (plPlan t1 u nodes).2 = (plPlan t2 u nodes).2 := by
  unfold plPlan
  dsimp only
  cases u.spec.placement with
  | none => cases selectPlacementNode nodes <;> rfl
  | some cur =>
    dsimp only
    cases shouldEvictPlacement cur.node nodes
    · rfl
    · cases selectPlacementNode nodes <;> rfl

private theorem plPlan_specActs_nonEmpty_iff (tenant : String) (u : UnitItem)
    (nodes : List NodeCandidate) :
    (plPlan tenant u nodes).1.isEmpty = !unitPlacementSpecBad nodes u := by
  unfold plPlan unitPlacementSpecBad
  dsimp only
  cases u.spec.placement with
  | none => cases selectPlacementNode nodes <;> rfl
  | some cur =>
    dsimp only
    cases shouldEvictPlacement cur.node nodes
    · rfl
    · cases selectPlacementNode nodes <;> rfl

private theorem firstPlacementAction_spec {tenant : String} {nodes : List NodeCandidate}
    {us : List UnitItem}
    (hLab : isLabel tenant = true) (hSub : ∀ u, u ∈ us → isSubdomain u.name = true) :
    (firstPlacementAction tenant nodes us = none ↔ placementRank nodes us = 0) ∧
    (∀ act, firstPlacementAction tenant nodes us = some act →
      ∃ u rest, u ∈ us ∧
        reconcilePlacement { tenant := tenant, unit := u, nodes := nodes } = .ok (act :: rest) ∧
        act.object.name = u.name) := by
  induction us with
  | nil =>
    exact ⟨⟨fun _ => rfl, fun _ => rfl⟩, fun _ h => by cases h⟩
  | cons u rest ih =>
    have hSubU := hSub u List.mem_cons_self
    have hSubR := fun v hv => hSub v (List.mem_cons_of_mem u hv)
    have hIH := ih hSubR
    have hRecU : reconcilePlacement { tenant := tenant, unit := u, nodes := nodes } =
        .ok ((plPlan tenant u nodes).1 ++
          if (plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2).isEmpty then []
          else [{ kind := .patchStatus, tenant := tenant,
                  object := { group := groupWork, kind := kindUnit, name := u.name },
                  expectedRev := u.revision, specLeafPaths := [], unitSpec := none,
                  placement := none, workloadStatus := none,
                  statusOps := plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2 }]) := by
      unfold reconcilePlacement
      simp only [hLab, hSubU, Bool.not_true, Bool.false_eq_true, ite_false]
    have hTenEq := plPlan_statusOps_independent_tenant tenant "" u nodes
    have hSpecBadEq := plPlan_specActs_nonEmpty_iff tenant u nodes
    constructor
    · simp only [firstPlacementAction, hRecU]
      cases hList : (plPlan tenant u nodes).1 ++
          (if (plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2).isEmpty then []
           else [{ kind := .patchStatus, tenant := tenant,
                   object := { group := groupWork, kind := kindUnit, name := u.name },
                   expectedRev := u.revision, specLeafPaths := [], unitSpec := none,
                   placement := none, workloadStatus := none,
                   statusOps := plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2 }]) with
      | nil =>
        have hSpNil : (plPlan tenant u nodes).1 = [] := by
          cases h1 : (plPlan tenant u nodes).1
          · rfl
          · rw [h1, List.cons_append] at hList; cases hList
        have hSpF : unitPlacementSpecBad nodes u = false := by
          rw [hSpNil] at hSpecBadEq
          cases hsb : unitPlacementSpecBad nodes u
          · rfl
          · rw [hsb] at hSpecBadEq; cases hSpecBadEq
        have hStF : unitPlacementStatusBad nodes u = false := by
          unfold unitPlacementStatusBad
          dsimp only
          rw [hSpNil, List.nil_append] at hList
          cases he : (plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2).isEmpty
          · simp only [he, Bool.false_eq_true, ite_false] at hList; cases hList
          · rw [show (plPlan "" u nodes).2.1 = (plPlan tenant u nodes).2.1 from congrArg Prod.fst hTenEq.symm,
                show (plPlan "" u nodes).2.2 = (plPlan tenant u nodes).2.2 from congrArg Prod.snd hTenEq.symm]
            simp only [he, Bool.not_true]
        unfold placementRank
        simp only [List.filter, hSpF, hStF]
        exact hIH.1
      | cons act0 rest0 =>
        constructor
        · intro h; cases h
        · intro hZero
          exfalso
          unfold placementRank at hZero
          have hSpF : unitPlacementSpecBad nodes u = false := by
            cases hsb : unitPlacementSpecBad nodes u
            · rfl
            · simp only [List.filter, hsb, List.length_cons] at hZero; omega
          have hStF : unitPlacementStatusBad nodes u = false := by
            cases hst : unitPlacementStatusBad nodes u
            · rfl
            · simp only [List.filter, hst, List.length_cons] at hZero; omega
          have hSpNil : (plPlan tenant u nodes).1 = [] := by
            rw [hSpF] at hSpecBadEq
            cases h1 : (plPlan tenant u nodes).1
            · rfl
            · rw [h1] at hSpecBadEq; cases hSpecBadEq
          have hStEmpty : (plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2).isEmpty = true := by
            unfold unitPlacementStatusBad at hStF
            dsimp only at hStF
            rw [show (plPlan "" u nodes).2.1 = (plPlan tenant u nodes).2.1 from congrArg Prod.fst hTenEq.symm,
                show (plPlan "" u nodes).2.2 = (plPlan tenant u nodes).2.2 from congrArg Prod.snd hTenEq.symm] at hStF
            cases he : (plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2).isEmpty
            · rw [he] at hStF; cases hStF
            · rfl
          simp only [hSpNil, hStEmpty, ite_true, List.nil_append] at hList
          cases hList
    · intro act hFirst
      simp only [firstPlacementAction, hRecU] at hFirst
      cases hList : (plPlan tenant u nodes).1 ++
          (if (plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2).isEmpty then []
           else [{ kind := .patchStatus, tenant := tenant,
                   object := { group := groupWork, kind := kindUnit, name := u.name },
                   expectedRev := u.revision, specLeafPaths := [], unitSpec := none,
                   placement := none, workloadStatus := none,
                   statusOps := plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2 }]) with
      | nil =>
        rw [hList] at hFirst
        obtain ⟨u', rest', hu', hRec', hNm'⟩ := hIH.2 act hFirst
        exact ⟨u', rest', List.mem_cons_of_mem u hu', hRec', hNm'⟩
      | cons act0 rest0 =>
        rw [hList] at hFirst
        dsimp only at hFirst
        cases hFirst
        have hNm : act.object.name = u.name := by
          cases h1 : (plPlan tenant u nodes).1 with
          | nil =>
            rw [h1, List.nil_append] at hList
            cases he : (plStatusOps u (plPlan tenant u nodes).2.1 (plPlan tenant u nodes).2.2).isEmpty
            · simp only [he, Bool.false_eq_true, ite_false] at hList; cases hList; rfl
            · simp only [he, ite_true] at hList; cases hList
          | cons sa srest =>
            rw [h1, List.cons_append] at hList
            cases hList
            unfold plPlan at h1
            dsimp only at h1
            cases hp : u.spec.placement with
            | none =>
              simp only [hp] at h1
              cases hs : selectPlacementNode nodes with
              | none => simp only [hs] at h1; cases h1
              | some _ => simp only [hs] at h1; cases h1; rfl
            | some cur =>
              simp only [hp] at h1
              cases hev : shouldEvictPlacement cur.node nodes
              · simp only [hev, Bool.false_eq_true, ite_false] at h1; cases h1
              · simp only [hev, ite_true] at h1
                cases hs : selectPlacementNode nodes with
                | none => simp only [hs] at h1; cases h1; rfl
                | some _ => simp only [hs] at h1; cases h1; rfl
        exact ⟨u, rest0, List.mem_cons_self, by rw [hRecU, hList], hNm⟩

private theorem plRoCStep_enabled_and_decreases {cfg : ClusterConfig} {ns : List NodeCandidate}
    {s : ClusterState}
    (hwf : StoreWellFormed cfg s) (hNs : nodesStable ns s)
    (hFaults : s.faultsStopped = true) (hEmpty : s.inFlight = []) (hRun : s.plCrashed = false)
    (hPos : 0 < placementRank ns s.units) :
    enabled (plRoCStep cfg) s ∧
    ∀ s', plRoCStep cfg s s' → placementRank ns s'.units < placementRank ns s.units := by
  have hLab : isLabel s.tenant = true := by rw [hwf.1]; exact cfg.validTenant
  have hSubAll : ∀ u, u ∈ s.units → isSubdomain u.name = true := fun u hu => (hwf.2.2.2.2 u hu).2.2
  have hFirstSpec := firstPlacementAction_spec (tenant := s.tenant) (nodes := ns) (us := s.units) hLab hSubAll
  have hnd := hwf.2.2.2.1
  have hNeNone : firstPlacementAction s.tenant ns s.units ≠ none := by
    intro hNone
    have hZero := hFirstSpec.1.mp hNone
    omega
  cases hFirst : firstPlacementAction s.tenant ns s.units with
  | none => exact False.elim (hNeNone hFirst)
  | some act =>
    obtain ⟨u, rest, huMem, hRec, hNm⟩ := hFirstSpec.2 act hFirst
    have hInScope : inScope (unitPlacementControllerScope [cfg.tenant]) act.toRequest = true := by
      apply reconcilePlacement_inScope (snap := { tenant := s.tenant, unit := u, nodes := ns })
      · rw [hwf.1]; exact List.mem_cons_self
      · exact hRec
      · exact List.mem_cons_self
    have hFind := findUnit_of_mem_nodup hnd huMem
    have hRevEq : (u.revision != u.revision) = false := by
      simp only [bne, beq_self_eq_true, Bool.not_true]
    have hSubU := hSubAll u huMem
    have hRecUnfold := hRec
    unfold reconcilePlacement at hRecUnfold
    simp only [hLab, hSubU, Bool.not_true, Bool.false_eq_true, ite_false] at hRecUnfold
    injection hRecUnfold with hListEq
    have hRankDec : ∀ (f : UnitItem → UnitItem),
        (∀ x, (f x).name = x.name) →
        ((unitPlacementSpecBad ns u = true ∧ unitPlacementSpecBad ns (f u) = false) ∨
         (unitPlacementSpecBad ns u = false ∧ unitPlacementSpecBad ns (f u) = false ∧
          unitPlacementStatusBad ns u = true ∧ unitPlacementStatusBad ns (f u) = false)) →
        placementRank ns (updateUnitByName u.name f s.units) < placementRank ns s.units := by
      intro f _ hDrop
      have hStep : ∀ (l : List UnitItem), unitsNoDup l → u ∈ l →
          placementRank ns (updateUnitByName u.name f l) < placementRank ns l := by
        intro l
        induction l with
        | nil => intro _ hm; cases hm
        | cons x xs ih =>
          intro hndL hm
          obtain ⟨hxNone, hndXs⟩ := hndL
          simp only [updateUnitByName]
          rcases List.mem_cons.mp hm with rfl | hm'
          · simp only [beq_self_eq_true, ite_true]
            unfold placementRank
            rcases hDrop with ⟨hSp1, hSp2⟩ | ⟨hSp1, hSp2, hSt1, hSt2⟩
            · cases hst1 : unitPlacementStatusBad ns (f u) <;>
              cases hst2 : unitPlacementStatusBad ns u <;>
                simp only [List.filter, hSp1, hSp2, hst1, hst2, List.length_cons] <;> omega
            · simp only [List.filter, hSp1, hSp2, hSt1, hSt2, List.length_cons]
              omega
          · have hne : x.name ≠ u.name := fun heq => not_mem_of_findUnit_none hxNone u hm' heq.symm
            have hbeq : (x.name == u.name) = false := by
              cases h : (x.name == u.name)
              · rfl
              · exact False.elim (hne (beq_iff_eq.mp h))
            simp only [hbeq, Bool.false_eq_true, ite_false]
            have hlt := ih hndXs hm'
            unfold placementRank at hlt ⊢
            cases hsp : unitPlacementSpecBad ns x <;>
            cases hst : unitPlacementStatusBad ns x <;>
              simp only [List.filter, hsp, hst, List.length_cons] <;> omega
      exact hStep s.units hnd huMem
    have hActApp : ∃ s', applyPlacementAction s act = some s' ∧
        placementRank ns s'.units < placementRank ns s.units := by
      cases hSp : (plPlan s.tenant u ns).1 with
      | cons sa srest =>
        rw [hSp, List.cons_append] at hListEq
        cases hListEq
        unfold plPlan at hSp
        dsimp only at hSp
        cases hPl : u.spec.placement with
        | none =>
          simp only [hPl] at hSp
          cases hSel : selectPlacementNode ns with
          | none => simp only [hSel] at hSp; cases hSp
          | some target =>
            simp only [hSel] at hSp; cases hSp
            let actVal : Action := {
              kind := .apply, tenant := s.tenant,
              object := { group := groupWork, kind := kindUnit, name := u.name },
              expectedRev := u.revision,
              specLeafPaths := [["spec", "placement", "node"], ["spec", "placement", "epoch"]],
              unitSpec := none, placement := some { node := target, epoch := 1 },
              workloadStatus := none, statusOps := []
            }
            let fNext : UnitItem → UnitItem := fun x => { x with
              revision := x.revision + 1,
              spec := { x.spec with placement := some { node := target, epoch := 1 } }
            }
            let sNext : ClusterState := { s with
              units := updateUnitByName u.name fNext s.units
              lastActor := some .placement
              lastRequest := some actVal.toRequest
            }
            have hApp : applyPlacementAction s actVal = some sNext := by
              unfold applyPlacementAction
              simp only [actVal, sNext, fNext, hFind, hRevEq, Bool.false_eq_true, ite_false]
            refine ⟨sNext, hApp, hRankDec fNext (fun _ => rfl) (Or.inl ⟨?_, ?_⟩)⟩
            · simp only [unitPlacementSpecBad, hPl, hSel, Option.isSome]
            · simp only [unitPlacementSpecBad, fNext]
              exact selectPlacementNode_not_evict hNs.2 hSel
        | some cur =>
          simp only [hPl] at hSp
          cases hEv : shouldEvictPlacement cur.node ns with
          | false => simp only [hEv, Bool.false_eq_true, ite_false] at hSp; cases hSp
          | true =>
            simp only [hEv, ite_true] at hSp
            cases hSel : selectPlacementNode ns with
            | none =>
              simp only [hSel] at hSp; cases hSp
              let actVal : Action := {
                kind := .prune, tenant := s.tenant,
                object := { group := groupWork, kind := kindUnit, name := u.name },
                expectedRev := u.revision,
                specLeafPaths := [], unitSpec := none, placement := none,
                workloadStatus := none, statusOps := []
              }
              let fNext : UnitItem → UnitItem := fun x => { x with
                revision := x.revision + 1,
                spec := { x.spec with placement := none }
              }
              let sNext : ClusterState := { s with
                units := updateUnitByName u.name fNext s.units
                lastActor := some .placement
                lastRequest := some actVal.toRequest
              }
              have hApp : applyPlacementAction s actVal = some sNext := by
                unfold applyPlacementAction
                simp only [actVal, sNext, fNext, hFind, hRevEq, Bool.false_eq_true, ite_false]
              refine ⟨sNext, hApp, hRankDec fNext (fun _ => rfl) (Or.inl ⟨?_, ?_⟩)⟩
              · simp only [unitPlacementSpecBad, hPl, hEv]
              · simp only [unitPlacementSpecBad, fNext, hSel, Option.isSome]
            | some nextNode =>
              simp only [hSel] at hSp; cases hSp
              let actVal : Action := {
                kind := .apply, tenant := s.tenant,
                object := { group := groupWork, kind := kindUnit, name := u.name },
                expectedRev := u.revision,
                specLeafPaths := [["spec", "placement", "node"], ["spec", "placement", "epoch"]],
                unitSpec := none, placement := some { node := nextNode, epoch := cur.epoch + 1 },
                workloadStatus := none, statusOps := []
              }
              let fNext : UnitItem → UnitItem := fun x => { x with
                revision := x.revision + 1,
                spec := { x.spec with placement := some { node := nextNode, epoch := cur.epoch + 1 } }
              }
              let sNext : ClusterState := { s with
                units := updateUnitByName u.name fNext s.units
                lastActor := some .placement
                lastRequest := some actVal.toRequest
              }
              have hApp : applyPlacementAction s actVal = some sNext := by
                unfold applyPlacementAction
                simp only [actVal, sNext, fNext, hFind, hRevEq, Bool.false_eq_true, ite_false]
              refine ⟨sNext, hApp, hRankDec fNext (fun _ => rfl) (Or.inl ⟨?_, ?_⟩)⟩
              · simp only [unitPlacementSpecBad, hPl, hEv]
              · simp only [unitPlacementSpecBad, fNext]
                exact selectPlacementNode_not_evict hNs.2 hSel
      | nil =>
        rw [hSp, List.nil_append] at hListEq
        cases hEmptyOps : (plStatusOps u (plPlan s.tenant u ns).2.1 (plPlan s.tenant u ns).2.2).isEmpty
        · simp only [hEmptyOps, Bool.false_eq_true, ite_false] at hListEq
          cases hListEq
          let ops := plStatusOps u (plPlan s.tenant u ns).2.1 (plPlan s.tenant u ns).2.2
          let actVal : Action := {
            kind := .patchStatus, tenant := s.tenant,
            object := { group := groupWork, kind := kindUnit, name := u.name },
            expectedRev := u.revision,
            specLeafPaths := [], unitSpec := none, placement := none,
            workloadStatus := none, statusOps := ops
          }
          let fNext : UnitItem → UnitItem := fun x => { x with
            revision := x.revision + 1,
            status := { x.status with conditions := applyCondOps x.status.conditions ops },
            hasStatus := true
          }
          let sNext : ClusterState := { s with
            units := updateUnitByName u.name fNext s.units
            lastActor := some .placement
            lastRequest := some actVal.toRequest
          }
          have hApp : applyPlacementAction s actVal = some sNext := by
            unfold applyPlacementAction
            simp only [actVal, sNext, fNext, hFind, hRevEq, Bool.false_eq_true, ite_false]
          have hSpF : unitPlacementSpecBad ns u = false := by
            have hEq := plPlan_specActs_nonEmpty_iff s.tenant u ns
            rw [hSp] at hEq
            cases hsb : unitPlacementSpecBad ns u
            · rfl
            · rw [hsb] at hEq; cases hEq
          have hTenEq := plPlan_statusOps_independent_tenant s.tenant "" u ns
          have hStT : unitPlacementStatusBad ns u = true := by
            unfold unitPlacementStatusBad
            dsimp only
            rw [show (plPlan "" u ns).2.1 = (plPlan s.tenant u ns).2.1 from congrArg Prod.fst hTenEq.symm,
                show (plPlan "" u ns).2.2 = (plPlan s.tenant u ns).2.2 from congrArg Prod.snd hTenEq.symm]
            simp only [hEmptyOps, Bool.not_false]
          have hStF : unitPlacementStatusBad ns (fNext u) = false := by
            unfold unitPlacementStatusBad
            dsimp only
            have hPlanSame : (plPlan "" (fNext u) ns).2 = (plPlan s.tenant u ns).2 := by
              rw [hTenEq]
              unfold plPlan
              dsimp only [fNext]
              cases u.spec.placement with
              | none => cases selectPlacementNode ns <;> rfl
              | some cur =>
                dsimp only
                cases shouldEvictPlacement cur.node ns
                · rfl
                · cases selectPlacementNode ns <;> rfl
            rw [show (plPlan "" (fNext u) ns).2.1 = (plPlan s.tenant u ns).2.1 from congrArg Prod.fst hPlanSame,
                show (plPlan "" (fNext u) ns).2.2 = (plPlan s.tenant u ns).2.2 from congrArg Prod.snd hPlanSame]
            have hSchedAfter : ∀ (ws : Condition) (we : Option Condition),
                conditionMatches (applyCondOps u.status.conditions (plStatusOps u ws we)) "Scheduled" ws = true := by
              intro ws we
              have hneES : ("Evicted" ≠ "Scheduled") := by decide
              unfold plStatusOps
              dsimp only
              cases hcs : conditionMatches u.status.conditions "Scheduled" ws
              · simp only [Bool.not_false, ite_true, List.cons_append, List.nil_append, applyCondOps, setCond]
                cases we with
                | none =>
                  simp only [applyCondOps, conditionMatches, assocLast_append_same, beq_self_eq_true, Bool.and_self]
                | some w =>
                  dsimp only
                  cases conditionMatches u.status.conditions "Evicted" w
                  · simp only [Bool.not_false, ite_true, applyCondOps, setCond, conditionMatches,
                      assocLast_append_ne _ "Scheduled" "Evicted" w hneES, assocLast_append_same,
                      beq_self_eq_true, Bool.and_self]
                  · simp only [Bool.not_true, Bool.false_eq_true, ite_false, applyCondOps, conditionMatches,
                      assocLast_append_same, beq_self_eq_true, Bool.and_self]
              · simp only [Bool.not_true, Bool.false_eq_true, ite_false, List.nil_append]
                cases we with
                | none => simp only [applyCondOps, hcs]
                | some w =>
                  dsimp only
                  cases conditionMatches u.status.conditions "Evicted" w
                  · simp only [Bool.not_false, ite_true, applyCondOps, setCond, conditionMatches,
                      assocLast_append_ne _ "Scheduled" "Evicted" w hneES]
                    unfold conditionMatches at hcs
                    exact hcs
                  · simp only [Bool.not_true, Bool.false_eq_true, ite_false, applyCondOps, hcs]
            have hEvictAfter : ∀ (ws : Condition) (we : Option Condition),
                (match we with
                | none => true
                | some w => conditionMatches (applyCondOps u.status.conditions (plStatusOps u ws we)) "Evicted" w) = true := by
              intro ws we
              have hneSE : ("Scheduled" ≠ "Evicted") := by decide
              cases we with
              | none => rfl
              | some w =>
                unfold plStatusOps
                dsimp only
                cases conditionMatches u.status.conditions "Scheduled" ws <;>
                cases hce : conditionMatches u.status.conditions "Evicted" w
                · simp only [Bool.not_false, ite_true, List.cons_append, List.nil_append,
                    applyCondOps, setCond, conditionMatches, assocLast_append_same,
                    beq_self_eq_true, Bool.and_self]
                · simp only [Bool.not_false, Bool.not_true, Bool.false_eq_true, ite_true, ite_false,
                    List.append_nil, applyCondOps, setCond, conditionMatches,
                    assocLast_append_ne _ "Evicted" "Scheduled" ws hneSE]
                  unfold conditionMatches at hce
                  exact hce
                · simp only [Bool.not_true, Bool.not_false, Bool.false_eq_true, ite_false, ite_true,
                    List.nil_append, applyCondOps, setCond, conditionMatches, assocLast_append_same,
                    beq_self_eq_true, Bool.and_self]
                · simp only [Bool.not_true, Bool.false_eq_true, ite_false, List.nil_append, applyCondOps, hce]
            have hEmptyAfter : ∀ (ws : Condition) (we : Option Condition),
                (plStatusOps
                  { name := u.name, generation := u.generation, revision := u.revision + 1,
                    spec := u.spec,
                    status := { phase := u.status.phase,
                                conditions := applyCondOps u.status.conditions (plStatusOps u ws we) },
                    hasStatus := true }
                  ws we).isEmpty = true := by
              intro ws we
              have hPlEq : plStatusOps
                  { name := u.name, generation := u.generation, revision := u.revision + 1,
                    spec := u.spec,
                    status := { phase := u.status.phase,
                                conditions := applyCondOps u.status.conditions (plStatusOps u ws we) },
                    hasStatus := true } ws we =
                  (if !conditionMatches (applyCondOps u.status.conditions (plStatusOps u ws we)) "Scheduled" ws then
                    [("Scheduled", ws)] else []) ++
                  (match we with
                   | none => []
                   | some we' =>
                     if !conditionMatches (applyCondOps u.status.conditions (plStatusOps u ws we)) "Evicted" we' then
                       [("Evicted", we')] else []) := rfl
              have hS := hSchedAfter ws we
              have hE := hEvictAfter ws we
              rw [hPlEq]
              simp only [hS, Bool.not_true, Bool.false_eq_true, ite_false, List.nil_append]
              cases we with
              | none => rfl
              | some w =>
                dsimp only at hE ⊢
                simp only [hE, Bool.not_true, Bool.false_eq_true, ite_false, List.isEmpty]
            have hDone := hEmptyAfter (plPlan s.tenant u ns).2.1 (plPlan s.tenant u ns).2.2
            dsimp only [fNext, ops]
            rw [hDone]
            rfl
          refine ⟨sNext, hApp, hRankDec fNext (fun _ => rfl) (Or.inr ⟨hSpF, hSpF, hStT, hStF⟩)⟩
        · simp only [hEmptyOps, ite_true] at hListEq; cases hListEq
    obtain ⟨s0, hApp0, hDec0⟩ := hActApp
    refine ⟨⟨s0, hFaults, hEmpty, hRun, act, by rw [hNs.1]; exact hFirst, hInScope, hApp0⟩, ?_⟩
    intro s' hRoC
    obtain ⟨_, _, _, act1, hFirst1, _, hApp1⟩ := hRoC
    rw [hNs.1, hFirst] at hFirst1
    cases hFirst1
    rw [hApp0] at hApp1
    cases hApp1
    exact hDec0

/-! ### Protected Theorems (Exact Signatures for `lake comparator`) -/

theorem temporal_wf1 {S : Type} {NextAct act : S → S → Prop} {p q : S → Prop} {tr : Trace S}
    (hSafe : ∀ s s', NextAct s s' → p s → p s' ∨ q s')
    (hProg : ∀ s s', NextAct s s' → act s s' → p s → q s')
    (hEnab : ∀ s, p s → enabled act s)
    (hNext : always (liftAction NextAct) tr)
    (hWF : weakFairness act tr) :
    leadsTo (liftState p) (liftState q) tr :=
  wf1_rule hSafe hProg hEnab hNext hWF

theorem temporal_leadsTo_nat_rank {S : Type} {p q : S → Prop} {r : S → Nat} {tr : Trace S}
    (hStep : ∀ n, leadsTo (liftState (fun s => p s ∧ r s = n))
      (liftState (fun s => q s ∨ (p s ∧ r s < n))) tr) :
    leadsTo (liftState p) (liftState q) tr :=
  leadsTo_nat_rank hStep

theorem temporal_core_composition {S : Type} {c1 c2 : CoreSpec S} {tr : Trace S}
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

theorem workload_guarantee (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hInit : Init cfg (tr 0))
    (hNext : always (liftAction (Next cfg)) tr) :
    always (WorkloadGuarantee cfg) tr := by
  have hInv : always (liftState (ReqsInScopeInv cfg)) tr :=
    always_of_stable_state hNext (fun _ _ hn hi => reqsInScopeInv_preserved hi hn)
      ⟨(fun h => by rw [hInit.2.2.1] at h; cases h), (fun h => by rw [hInit.2.2.1] at h; cases h)⟩
  intro k
  have hStep : Next cfg (suffix tr k 0) (suffix tr k 1) := hNext k
  have hInvK : ReqsInScopeInv cfg (suffix tr k 0) := hInv k
  exact next_step_workload_guarantee hInvK hStep

theorem placement_guarantee (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hInit : Init cfg (tr 0))
    (hNext : always (liftAction (Next cfg)) tr) :
    always (PlacementGuarantee cfg) tr := by
  have hInv : always (liftState (ReqsInScopeInv cfg)) tr :=
    always_of_stable_state hNext (fun _ _ hn hi => reqsInScopeInv_preserved hi hn)
      ⟨(fun h => by rw [hInit.2.2.1] at h; cases h), (fun h => by rw [hInit.2.2.1] at h; cases h)⟩
  intro k
  have hStep : Next cfg (suffix tr k 0) (suffix tr k 1) := hNext k
  have hInvK : ReqsInScopeInv cfg (suffix tr k 0) := hInv k
  exact next_step_placement_guarantee hInvK hStep

theorem workload_core_esr (cfg : ClusterConfig) (d : DesiredWorkload) (tr : Trace ClusterState)
    (hSpec : OpenWorkloadSpec cfg tr)
    (hRely : always (WorkloadRely cfg) tr) :
    leadsTo (always (liftState (workloadDesiredStable cfg d)))
      (always (liftState (workloadMatched cfg d))) tr := by
  obtain ⟨_, hNext, hFaultsEv, hWFDel, hWFRestart, _, hWFRoC⟩ := hSpec
  intro k0 hDesAlways
  let tr0 := suffix tr k0
  have hNext0 : always (liftAction (OpenWorkloadNext cfg)) tr0 := always_suffix hNext k0
  have hRely0 : always (WorkloadRely cfg) tr0 := always_suffix hRely k0
  have hWFDel0 : weakFairness (deliverReqStep cfg) tr0 := weakFairness_suffix hWFDel k0
  have hWFRest0 : weakFairness (wlRestartStep cfg) tr0 := weakFairness_suffix hWFRestart k0
  have hWFRoC0 : weakFairness (wlRoCStep cfg) tr0 := weakFairness_suffix hWFRoC k0
  -- Phase 1A: reach fault quiescence
  have hEvFaults0 : eventually (always (liftState (fun s => s.faultsStopped = true))) tr0 :=
    leadsTo_of_eventually_always (P := fun _ => True) hFaultsEv k0 trivial
  obtain ⟨k1, hF1⟩ := hEvFaults0
  let tr1 := suffix tr0 k1
  have hDes1 : always (liftState (workloadDesiredStable cfg d)) tr1 := always_suffix hDesAlways k1
  have hNext1 : always (liftAction (OpenWorkloadNext cfg)) tr1 := always_suffix hNext0 k1
  have hRely1 : always (WorkloadRely cfg) tr1 := always_suffix hRely0 k1
  have hWFDel1 : weakFairness (deliverReqStep cfg) tr1 := weakFairness_suffix hWFDel0 k1
  have hWFRest1 : weakFairness (wlRestartStep cfg) tr1 := weakFairness_suffix hWFRest0 k1
  have hWFRoC1 : weakFairness (wlRoCStep cfg) tr1 := weakFairness_suffix hWFRoC0 k1
  -- Combined step relation on tr1 carrying all ambient invariants
  let Step1 : ClusterState → ClusterState → Prop := fun s s' =>
    OpenWorkloadNext cfg s s' ∧ workloadRelyStep cfg s s' ∧
    s.faultsStopped = true ∧ s'.faultsStopped = true ∧
    workloadDesiredStable cfg d s ∧ workloadDesiredStable cfg d s'
  have hStep1Always : always (liftAction Step1) tr1 := by
    intro j
    have hN := hNext1 j
    have hR := hRely1 j
    have hFj := hF1 j
    have hFj1 : (suffix tr1 j 1).faultsStopped = true := by
      have h := hF1 (j + 1)
      rw [liftState_suffix] at h
      have : suffix tr1 j 1 = tr1 (j + 1) := by dsimp only [suffix]; rw [Nat.add_comm 1 j]
      rw [this]; exact h
    have hDj := hDes1 j
    have hDj1 : workloadDesiredStable cfg d (suffix tr1 j 1) := by
      have h := hDes1 (j + 1)
      rw [liftState_suffix] at h
      have : suffix tr1 j 1 = tr1 (j + 1) := by dsimp only [suffix]; rw [Nat.add_comm 1 j]
      rw [this]; exact h
    exact ⟨hN, hR, hFj, hFj1, hDj, hDj1⟩
  have hInFlightNonInc : ∀ s s', Step1 s s' → s'.inFlight.length ≤ s.inFlight.length := by
    intro s s' ⟨hN, _, hFs, _, _, _⟩
    rcases hN with (hStut | hFault | hDel) | (hWlS | hWlR | hWlE | hWlC | hWlRoC) | hPeer
    · rw [hStut]; exact Nat.le_refl _
    · cases hFault <;> simp_all
    · have := deliverReqStep_shrinks_inFlight hDel; omega
    · rw [hWlS.2.2]; exact Nat.le_refl _
    · rw [hWlR.2.2]; exact Nat.le_refl _
    · cases hFs.symm.trans hWlE.1
    · rw [hWlC.2.2]; exact Nat.le_refl _
    · obtain ⟨_, _, _, _, _, _, _, happ⟩ := hWlRoC
      rw [applyWorkloadAction_inFlight happ]; exact Nat.le_refl _
    · rw [(hPeer.2.2 hFs).2.1]; exact Nat.le_refl _
  -- Phase 1B: drain inFlight to []
  have hDrainLead : leadsTo (liftState (fun _ : ClusterState => True))
      (liftState (fun s => s.inFlight = [])) tr1 := by
    apply leadsTo_nat_rank (r := fun s => s.inFlight.length)
    intro n
    cases n with
    | zero =>
      apply leadsTo_of_entails
      intro t ⟨_, hLen0⟩
      left
      cases hf : (t 0).inFlight
      · rfl
      · rw [hf] at hLen0; simp only [List.length_cons] at hLen0; omega
    | succ n =>
      apply wf1_rule (Next := Step1) (a := deliverReqStep cfg) _ _ _ hStep1Always hWFDel1
      · intro s s' hS ⟨_, hLen⟩
        have hLe := hInFlightNonInc s s' hS
        by_cases hEq : s'.inFlight.length = n + 1
        · exact Or.inl ⟨trivial, hEq⟩
        · exact Or.inr (Or.inr ⟨trivial, by omega⟩)
      · intro s s' _ hDel ⟨_, hLen⟩
        have hLt := deliverReqStep_shrinks_inFlight hDel
        exact Or.inr ⟨trivial, by omega⟩
      · intro s ⟨_, hLen⟩
        exact deliverReqStep_enabled (by omega)
  have hDrainAlways : leadsTo (liftState (fun _ : ClusterState => True))
      (always (liftState (fun s => s.inFlight = []))) tr1 :=
    stable_leadsTo_always_state hStep1Always (fun s s' hS hEmp => by
      have hLe := hInFlightNonInc s s' hS
      rw [hEmp] at hLe
      cases hf : s'.inFlight
      · rfl
      · rw [hf] at hLe; simp only [List.length_cons, List.length_nil] at hLe; omega) hDrainLead
  obtain ⟨k2, hEmpty2⟩ := hDrainAlways 0 trivial
  rw [suffix_suffix, Nat.zero_add] at hEmpty2
  let tr2 := suffix tr1 k2
  have hStep2Always : always (liftAction Step1) tr2 := always_suffix hStep1Always k2
  have hWFRest2 : weakFairness (wlRestartStep cfg) tr2 := weakFairness_suffix hWFRest1 k2
  have hWFRoC2 : weakFairness (wlRoCStep cfg) tr2 := weakFairness_suffix hWFRoC1 k2
  -- Phase 1C: ensure wlCrashed = false stably
  have hNotCrashPres : ∀ s s', Step1 s s' → s.wlCrashed = false → s'.wlCrashed = false := by
    intro s s' ⟨hN, _, hFs, _, _, _⟩ hRun
    rcases hN with (hStut | hFault | hDel) | (hWlS | hWlR | hWlE | hWlC | hWlRoC) | hPeer
    · rw [hStut]; exact hRun
    · cases hFault <;> simp_all
    · rw [(deliverReqStep_preserves_flags hDel).2.1]; exact hRun
    · rw [hWlS.2.2]; exact hRun
    · rw [hWlR.2.2]
    · cases hFs.symm.trans hWlE.1
    · rw [hWlC.2.2]; exact hRun
    · obtain ⟨_, _, _, _, _, _, _, happ⟩ := hWlRoC
      rw [(applyWorkloadAction_flags happ).2.1]; exact hRun
    · rw [(hPeer.2.2 hFs).2.2]; exact hRun
  have hRecovLead : leadsTo (liftState (fun s => s.faultsStopped = true))
      (liftState (fun s => s.wlCrashed = false)) tr2 := by
    apply leadsTo_weaken
      (P := fun t => liftState (fun s => s.faultsStopped = true ∧ s.wlCrashed = true) t ∨
                     liftState (fun s => s.wlCrashed = false) t)
      (Q := liftState (fun s => s.wlCrashed = false))
    · intro t hFs
      dsimp only [liftState] at hFs ⊢
      cases (t 0).wlCrashed
      · exact Or.inr rfl
      · exact Or.inl ⟨hFs, rfl⟩
    · intro _ h; exact h
    · apply leadsTo_disj
      · apply wf1_rule (Next := Step1) (a := wlRestartStep cfg) _ _ _ hStep2Always hWFRest2
        · intro s s' hS _
          cases s'.wlCrashed
          · exact Or.inr rfl
          · exact Or.inl ⟨hS.2.2.2.1, rfl⟩
        · intro s s' _ hR _; rw [hR.2.2]
        · intro s ⟨hFs, hCr⟩
          exact ⟨{ s with wlCrashed := false, lastActor := none, lastRequest := none }, hFs, hCr, rfl⟩
      · exact leadsTo_refl _ _
  have hRecovAlways : leadsTo (liftState (fun s => s.faultsStopped = true))
      (always (liftState (fun s => s.wlCrashed = false))) tr2 :=
    stable_leadsTo_always_state hStep2Always hNotCrashPres hRecovLead
  have hF2 : (tr2 0).faultsStopped = true := hF1 k2
  obtain ⟨k3, hRun3⟩ := hRecovAlways 0 (by rw [suffix_zero]; exact hF2)
  rw [suffix_suffix, Nat.zero_add] at hRun3
  let tr3 := suffix tr2 k3
  have hStep3Always : always (liftAction Step1) tr3 := always_suffix hStep2Always k3
  have hEmpty3 : always (liftState (fun s => s.inFlight = [])) tr3 := always_suffix hEmpty2 k3
  have hWFRoC3 : weakFairness (wlRoCStep cfg) tr3 := weakFairness_suffix hWFRoC2 k3
  -- Phase 2: rank descent to workloadRank d s = 0
  let Ready : ClusterState → Prop := fun s =>
    s.faultsStopped = true ∧ s.inFlight = [] ∧ s.wlCrashed = false ∧ workloadDesiredStable cfg d s
  let Step3 : ClusterState → ClusterState → Prop := fun s s' =>
    Step1 s s' ∧ Ready s ∧ Ready s'
  have hStep3 : always (liftAction Step3) tr3 := by
    intro j
    have hS := hStep3Always j
    have hEj := hEmpty3 j
    have hEj1 : (suffix tr3 j 1).inFlight = [] := by
      have h := hEmpty3 (j + 1); rw [liftState_suffix] at h
      have : suffix tr3 j 1 = tr3 (j + 1) := by dsimp only [suffix]; rw [Nat.add_comm 1 j]
      rw [this]; exact h
    have hRj := hRun3 j
    have hRj1 : (suffix tr3 j 1).wlCrashed = false := by
      have h := hRun3 (j + 1); rw [liftState_suffix] at h
      have : suffix tr3 j 1 = tr3 (j + 1) := by dsimp only [suffix]; rw [Nat.add_comm 1 j]
      rw [this]; exact h
    exact ⟨hS, ⟨hS.2.2.1, hEj, hRj, hS.2.2.2.2.1⟩, ⟨hS.2.2.2.1, hEj1, hRj1, hS.2.2.2.2.2⟩⟩
  have hRankNonInc : ∀ s s', Step3 s s' → workloadRank d s' ≤ workloadRank d s := by
    intro s s' ⟨⟨hN, hRelyS, hFs, _, hDesS, _⟩, ⟨_, hEmp, hRun, _⟩, _⟩
    rcases hN with (hStut | hFault | hDel) | (hWlS | hWlR | hWlE | hWlC | hWlRoC) | hPeer
    · rw [hStut]; exact Nat.le_refl _
    · cases hFault <;> simp_all
    · obtain ⟨_, _, hEq, _⟩ := hDel; rw [hEmp] at hEq; cases hEq
    · rw [hWlS.2.2]; exact Nat.le_refl _
    · cases hRun.symm.trans hWlR.2.1
    · cases hFs.symm.trans hWlE.1
    · rw [hWlC.2.2]; exact Nat.le_refl _
    · by_cases hPos : 0 < workloadRank d s
      · have hDec := (wlRoCStep_enabled_and_decreases hDesS hFs hEmp hRun hPos).2 s' hWlRoC
        omega
      · have hZero : workloadRank d s = 0 := by omega
        have hMatch : workloadMatched cfg d s := ⟨hDesS.1, hDesS.2.1, hDesS.2.2.1, hDesS.2.2.2.1, hZero⟩
        obtain ⟨_, _, _, _, _, hRec, _, _⟩ := hWlRoC
        have hNil := workloadMatched_reconcileWorkload_nil hMatch
        rw [hNil] at hRec; cases hRec
    · rcases hPeer.1 with hPlAct | ⟨hWlEq, hUEq, hNEq⟩
      · have hPres := hRelyS hFs hEmp hPlAct
        rw [workloadPreserved_workloadRank hDesS.1 hPeer.2.1 hPres]
        exact Nat.le_refl _
      · have hPres : workloadPreserved s s' := ⟨hWlEq, hNEq, by rw [hUEq]; exact unitsWorkloadSame_refl s.units⟩
        rw [workloadPreserved_workloadRank hDesS.1 hPeer.2.1 hPres]
        exact Nat.le_refl _
  have hConvLead : leadsTo (liftState Ready) (liftState (workloadMatched cfg d)) tr3 := by
    apply leadsTo_nat_rank (r := workloadRank d)
    intro n
    cases n with
    | zero =>
      apply leadsTo_of_entails
      intro t ⟨hRdy, hZero⟩
      obtain ⟨hWf, hNm, hGn, hSp, _, _⟩ := hRdy.2.2.2
      exact Or.inl ⟨hWf, hNm, hGn, hSp, hZero⟩
    | succ n =>
      apply wf1_rule (Next := Step3) (a := wlRoCStep cfg) _ _ _ hStep3 hWFRoC3
      · intro s s' hS ⟨hRdy, hRk⟩
        have hLe := hRankNonInc s s' hS
        by_cases hEq : workloadRank d s' = n + 1
        · exact Or.inl ⟨hS.2.2, hEq⟩
        · exact Or.inr (Or.inr ⟨hS.2.2, by omega⟩)
      · intro s s' hS hRoC ⟨hRdy, hRk⟩
        have hDec := (wlRoCStep_enabled_and_decreases hRdy.2.2.2 hRdy.1 hRdy.2.1 hRdy.2.2.1 (by omega)).2 s' hRoC
        exact Or.inr ⟨hS.2.2, by omega⟩
      · intro s ⟨hRdy, hRk⟩
        exact (wlRoCStep_enabled_and_decreases hRdy.2.2.2 hRdy.1 hRdy.2.1 hRdy.2.2.1 (by omega)).1
  have hConvAlways : leadsTo (liftState Ready) (always (liftState (workloadMatched cfg d))) tr3 :=
    stable_leadsTo_always_state hStep3 (fun s s' hS hm => by
      have hLe := hRankNonInc s s' hS
      have hZero : workloadRank d s' = 0 := by have := hm.2.2.2.2; omega
      obtain ⟨hWf, hNm, hGn, hSp, _, _⟩ := hS.2.2.2.2.2
      exact ⟨hWf, hNm, hGn, hSp, hZero⟩) hConvLead
  have hReady0 : Ready (tr3 0) := by
    have hS0 := hStep3 0
    rw [suffix_zero] at hS0
    exact hS0.2.1
  obtain ⟨k4, hMatched4⟩ := hConvAlways 0 (by rw [suffix_zero]; exact hReady0)
  rw [suffix_suffix, Nat.zero_add] at hMatched4
  -- Collapse nested suffixes tr0 -> tr1 -> tr2 -> tr3 -> k4
  have hShift : suffix tr3 k4 = suffix tr0 (k1 + k2 + k3 + k4) := by
    dsimp only [tr3, tr2, tr1]
    rw [suffix_suffix, suffix_suffix, suffix_suffix]
    congr 1; omega
  rw [hShift] at hMatched4
  exact ⟨k1 + k2 + k3 + k4, hMatched4⟩

theorem placement_core_esr (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate)
    (tr : Trace ClusterState)
    (hSpec : OpenPlacementSpec cfg tr)
    (hRely : always (PlacementRely cfg) tr) :
    leadsTo (always (fun t =>
        liftState (workloadMatched cfg d) t ∧
        liftState (nodesStable ns) t))
      (always (liftState (placementMatched ns))) tr := by
  obtain ⟨_, hNext, hFaultsEv, hWFDel, hWFRestart, _, hWFRoC⟩ := hSpec
  intro k0 hPremAlways
  let tr0 := suffix tr k0
  have hNext0 : always (liftAction (OpenPlacementNext cfg)) tr0 := always_suffix hNext k0
  have hRely0 : always (PlacementRely cfg) tr0 := always_suffix hRely k0
  have hWFDel0 : weakFairness (deliverReqStep cfg) tr0 := weakFairness_suffix hWFDel k0
  have hWFRest0 : weakFairness (plRestartStep cfg) tr0 := weakFairness_suffix hWFRestart k0
  have hWFRoC0 : weakFairness (plRoCStep cfg) tr0 := weakFairness_suffix hWFRoC k0
  -- Phase 1A: reach fault quiescence
  have hEvFaults0 : eventually (always (liftState (fun s => s.faultsStopped = true))) tr0 :=
    leadsTo_of_eventually_always (P := fun _ => True) hFaultsEv k0 trivial
  obtain ⟨k1, hF1⟩ := hEvFaults0
  let tr1 := suffix tr0 k1
  have hPrem1 : always (fun t => liftState (workloadMatched cfg d) t ∧ liftState (nodesStable ns) t) tr1 :=
    always_suffix hPremAlways k1
  have hNext1 : always (liftAction (OpenPlacementNext cfg)) tr1 := always_suffix hNext0 k1
  have hRely1 : always (PlacementRely cfg) tr1 := always_suffix hRely0 k1
  have hWFDel1 : weakFairness (deliverReqStep cfg) tr1 := weakFairness_suffix hWFDel0 k1
  have hWFRest1 : weakFairness (plRestartStep cfg) tr1 := weakFairness_suffix hWFRest0 k1
  have hWFRoC1 : weakFairness (plRoCStep cfg) tr1 := weakFairness_suffix hWFRoC0 k1
  let Prem : ClusterState → Prop := fun s => workloadMatched cfg d s ∧ nodesStable ns s
  let Step1 : ClusterState → ClusterState → Prop := fun s s' =>
    OpenPlacementNext cfg s s' ∧ placementRelyStep cfg s s' ∧
    s.faultsStopped = true ∧ s'.faultsStopped = true ∧
    Prem s ∧ Prem s'
  have hStep1Always : always (liftAction Step1) tr1 := by
    intro j
    have hN := hNext1 j
    have hR := hRely1 j
    have hFj := hF1 j
    have hFj1 : (suffix tr1 j 1).faultsStopped = true := by
      have h := hF1 (j + 1); rw [liftState_suffix] at h
      have : suffix tr1 j 1 = tr1 (j + 1) := by dsimp only [suffix]; rw [Nat.add_comm 1 j]
      rw [this]; exact h
    have hPj : Prem (suffix tr1 j 0) := hPrem1 j
    have hPj1 : Prem (suffix tr1 j 1) := by
      have h := hPrem1 (j + 1)
      have : suffix tr1 j 1 = tr1 (j + 1) := by dsimp only [suffix]; rw [Nat.add_comm 1 j]
      rw [this]
      exact ⟨(liftState_suffix _ tr1 (j + 1)).mp h.1, (liftState_suffix _ tr1 (j + 1)).mp h.2⟩
    exact ⟨hN, hR, hFj, hFj1, hPj, hPj1⟩
  have hInFlightNonInc : ∀ s s', Step1 s s' → s'.inFlight.length ≤ s.inFlight.length := by
    intro s s' ⟨hN, _, hFs, _, _, _⟩
    rcases hN with (hStut | hFault | hDel) | (hPlS | hPlR | hPlE | hPlC | hPlRoC) | hPeer
    · rw [hStut]; exact Nat.le_refl _
    · cases hFault <;> simp_all
    · have := deliverReqStep_shrinks_inFlight hDel; omega
    · rw [hPlS.2.2]; exact Nat.le_refl _
    · rw [hPlR.2.2]; exact Nat.le_refl _
    · cases hFs.symm.trans hPlE.1
    · rw [hPlC.2.2]; exact Nat.le_refl _
    · obtain ⟨_, _, _, _, _, _, happ⟩ := hPlRoC
      rw [applyPlacementAction_inFlight happ]; exact Nat.le_refl _
    · rw [(hPeer.2.2 hFs).2.1]; exact Nat.le_refl _
  -- Phase 1B: drain inFlight to []
  have hDrainLead : leadsTo (liftState (fun _ : ClusterState => True))
      (liftState (fun s => s.inFlight = [])) tr1 := by
    apply leadsTo_nat_rank (r := fun s => s.inFlight.length)
    intro n
    cases n with
    | zero =>
      apply leadsTo_of_entails
      intro t ⟨_, hLen0⟩
      left
      cases hf : (t 0).inFlight
      · rfl
      · rw [hf] at hLen0; simp only [List.length_cons] at hLen0; omega
    | succ n =>
      apply wf1_rule (Next := Step1) (a := deliverReqStep cfg) _ _ _ hStep1Always hWFDel1
      · intro s s' hS ⟨_, hLen⟩
        have hLe := hInFlightNonInc s s' hS
        by_cases hEq : s'.inFlight.length = n + 1
        · exact Or.inl ⟨trivial, hEq⟩
        · exact Or.inr (Or.inr ⟨trivial, by omega⟩)
      · intro s s' _ hDel ⟨_, hLen⟩
        have hLt := deliverReqStep_shrinks_inFlight hDel
        exact Or.inr ⟨trivial, by omega⟩
      · intro s ⟨_, hLen⟩
        exact deliverReqStep_enabled (by omega)
  have hDrainAlways : leadsTo (liftState (fun _ : ClusterState => True))
      (always (liftState (fun s => s.inFlight = []))) tr1 :=
    stable_leadsTo_always_state hStep1Always (fun s s' hS hEmp => by
      have hLe := hInFlightNonInc s s' hS
      rw [hEmp] at hLe
      cases hf : s'.inFlight
      · rfl
      · rw [hf] at hLe; simp only [List.length_cons, List.length_nil] at hLe; omega) hDrainLead
  obtain ⟨k2, hEmpty2⟩ := hDrainAlways 0 trivial
  rw [suffix_suffix, Nat.zero_add] at hEmpty2
  let tr2 := suffix tr1 k2
  have hStep2Always : always (liftAction Step1) tr2 := always_suffix hStep1Always k2
  have hWFRest2 : weakFairness (plRestartStep cfg) tr2 := weakFairness_suffix hWFRest1 k2
  have hWFRoC2 : weakFairness (plRoCStep cfg) tr2 := weakFairness_suffix hWFRoC1 k2
  -- Phase 1C: ensure plCrashed = false stably
  have hNotCrashPres : ∀ s s', Step1 s s' → s.plCrashed = false → s'.plCrashed = false := by
    intro s s' ⟨hN, _, hFs, _, _, _⟩ hRun
    rcases hN with (hStut | hFault | hDel) | (hPlS | hPlR | hPlE | hPlC | hPlRoC) | hPeer
    · rw [hStut]; exact hRun
    · cases hFault <;> simp_all
    · rw [(deliverReqStep_preserves_flags hDel).2.2]; exact hRun
    · rw [hPlS.2.2]; exact hRun
    · rw [hPlR.2.2]
    · cases hFs.symm.trans hPlE.1
    · rw [hPlC.2.2]; exact hRun
    · obtain ⟨_, _, _, _, _, _, happ⟩ := hPlRoC
      rw [(applyPlacementAction_flags happ).2.2.1]; exact hRun
    · rw [(hPeer.2.2 hFs).2.2]; exact hRun
  have hRecovLead : leadsTo (liftState (fun s => s.faultsStopped = true))
      (liftState (fun s => s.plCrashed = false)) tr2 := by
    apply leadsTo_weaken
      (P := fun t => liftState (fun s => s.faultsStopped = true ∧ s.plCrashed = true) t ∨
                     liftState (fun s => s.plCrashed = false) t)
      (Q := liftState (fun s => s.plCrashed = false))
    · intro t hFs
      dsimp only [liftState] at hFs ⊢
      cases (t 0).plCrashed
      · exact Or.inr rfl
      · exact Or.inl ⟨hFs, rfl⟩
    · intro _ h; exact h
    · apply leadsTo_disj
      · apply wf1_rule (Next := Step1) (a := plRestartStep cfg) _ _ _ hStep2Always hWFRest2
        · intro s s' hS _
          cases s'.plCrashed
          · exact Or.inr rfl
          · exact Or.inl ⟨hS.2.2.2.1, rfl⟩
        · intro s s' _ hR _; rw [hR.2.2]
        · intro s ⟨hFs, hCr⟩
          exact ⟨{ s with plCrashed := false, lastActor := none, lastRequest := none }, hFs, hCr, rfl⟩
      · exact leadsTo_refl _ _
  have hRecovAlways : leadsTo (liftState (fun s => s.faultsStopped = true))
      (always (liftState (fun s => s.plCrashed = false))) tr2 :=
    stable_leadsTo_always_state hStep2Always hNotCrashPres hRecovLead
  have hF2 : (tr2 0).faultsStopped = true := hF1 k2
  obtain ⟨k3, hRun3⟩ := hRecovAlways 0 (by rw [suffix_zero]; exact hF2)
  rw [suffix_suffix, Nat.zero_add] at hRun3
  let tr3 := suffix tr2 k3
  have hStep3Always : always (liftAction Step1) tr3 := always_suffix hStep2Always k3
  have hEmpty3 : always (liftState (fun s => s.inFlight = [])) tr3 := always_suffix hEmpty2 k3
  have hWFRoC3 : weakFairness (plRoCStep cfg) tr3 := weakFairness_suffix hWFRoC2 k3
  -- Phase 2: rank descent to placementRank ns s.units = 0
  let Ready : ClusterState → Prop := fun s =>
    s.faultsStopped = true ∧ s.inFlight = [] ∧ s.plCrashed = false ∧ Prem s
  let Step3 : ClusterState → ClusterState → Prop := fun s s' =>
    Step1 s s' ∧ Ready s ∧ Ready s'
  have hStep3 : always (liftAction Step3) tr3 := by
    intro j
    have hS := hStep3Always j
    have hEj := hEmpty3 j
    have hEj1 : (suffix tr3 j 1).inFlight = [] := by
      have h := hEmpty3 (j + 1); rw [liftState_suffix] at h
      have : suffix tr3 j 1 = tr3 (j + 1) := by dsimp only [suffix]; rw [Nat.add_comm 1 j]
      rw [this]; exact h
    have hRj := hRun3 j
    have hRj1 : (suffix tr3 j 1).plCrashed = false := by
      have h := hRun3 (j + 1); rw [liftState_suffix] at h
      have : suffix tr3 j 1 = tr3 (j + 1) := by dsimp only [suffix]; rw [Nat.add_comm 1 j]
      rw [this]; exact h
    exact ⟨hS, ⟨hS.2.2.1, hEj, hRj, hS.2.2.2.2.1⟩, ⟨hS.2.2.2.1, hEj1, hRj1, hS.2.2.2.2.2⟩⟩
  have hRankNonInc : ∀ s s', Step3 s s' → placementRank ns s'.units ≤ placementRank ns s.units := by
    intro s s' ⟨⟨hN, hRelyS, hFs, _, hPremS, _⟩, ⟨_, hEmp, hRun, _⟩, _⟩
    rcases hN with (hStut | hFault | hDel) | (hPlS | hPlR | hPlE | hPlC | hPlRoC) | hPeer
    · rw [hStut]; exact Nat.le_refl _
    · cases hFault <;> simp_all
    · obtain ⟨_, _, hEq, _⟩ := hDel; rw [hEmp] at hEq; cases hEq
    · rw [hPlS.2.2]; exact Nat.le_refl _
    · cases hRun.symm.trans hPlR.2.1
    · cases hFs.symm.trans hPlE.1
    · rw [hPlC.2.2]; exact Nat.le_refl _
    · by_cases hPos : 0 < placementRank ns s.units
      · have hDec := (plRoCStep_enabled_and_decreases hPremS.1.1 hPremS.2 hFs hEmp hRun hPos).2 s' hPlRoC
        omega
      · have hZero : placementRank ns s.units = 0 := by omega
        obtain ⟨_, _, _, act, hFirst, _, _⟩ := hPlRoC
        have hLab : isLabel s.tenant = true := by rw [hPremS.1.1.1]; exact cfg.validTenant
        have hSubAll : ∀ u, u ∈ s.units → isSubdomain u.name = true := fun u hu => (hPremS.1.1.2.2.2.2 u hu).2.2
        have hNone := (firstPlacementAction_spec hLab hSubAll).1.mpr hZero
        rw [hPremS.2.1, hNone] at hFirst; cases hFirst
    · rcases hPeer.1 with hWlAct | ⟨_, hUEq, _⟩
      · have hPres := hRelyS hFs hEmp hWlAct d hPremS.1
        rw [unitsPlacementSame_placementRank ns hPres.2]
        exact Nat.le_refl _
      · rw [hUEq]; exact Nat.le_refl _
  have hConvLead : leadsTo (liftState Ready) (liftState (placementMatched ns)) tr3 := by
    apply leadsTo_nat_rank (r := fun s => placementRank ns s.units)
    intro n
    cases n with
    | zero =>
      apply leadsTo_of_entails
      intro t ⟨hRdy, hZero⟩
      obtain ⟨_, _, _, _, hNs'⟩ := hRdy
      exact Or.inl ⟨hNs'.1, hZero⟩
    | succ n =>
      apply wf1_rule (Next := Step3) (a := plRoCStep cfg) _ _ _ hStep3 hWFRoC3
      · intro s s' hS ⟨hRdy, hRk⟩
        have hLe := hRankNonInc s s' hS
        by_cases hEq : placementRank ns s'.units = n + 1
        · exact Or.inl ⟨hS.2.2, hEq⟩
        · exact Or.inr (Or.inr ⟨hS.2.2, by omega⟩)
      · intro s s' hS hRoC ⟨hRdy, hRk⟩
        have hDec := (plRoCStep_enabled_and_decreases hRdy.2.2.2.1.1 hRdy.2.2.2.2 hRdy.1 hRdy.2.1 hRdy.2.2.1 (by omega)).2 s' hRoC
        exact Or.inr ⟨hS.2.2, by omega⟩
      · intro s ⟨hRdy, hRk⟩
        exact (plRoCStep_enabled_and_decreases hRdy.2.2.2.1.1 hRdy.2.2.2.2 hRdy.1 hRdy.2.1 hRdy.2.2.1 (by omega)).1
  have hConvAlways : leadsTo (liftState Ready) (always (liftState (placementMatched ns))) tr3 :=
    stable_leadsTo_always_state hStep3 (fun s s' hS hm => by
      have hLe := hRankNonInc s s' hS
      have hZero : placementRank ns s'.units = 0 := by have := hm.2; omega
      obtain ⟨_, _, _, _, hNs'⟩ := hS.2.2
      exact ⟨hNs'.1, hZero⟩) hConvLead
  have hReady0 : Ready (tr3 0) := by
    have hS0 := hStep3 0
    rw [suffix_zero] at hS0
    exact hS0.2.1
  obtain ⟨k4, hMatched4⟩ := hConvAlways 0 (by rw [suffix_zero]; exact hReady0)
  rw [suffix_suffix, Nat.zero_add] at hMatched4
  have hShift : suffix tr3 k4 = suffix tr0 (k1 + k2 + k3 + k4) := by
    dsimp only [tr3, tr2, tr1]
    rw [suffix_suffix, suffix_suffix, suffix_suffix]
    congr 1; omega
  rw [hShift] at hMatched4
  exact ⟨k1 + k2 + k3 + k4, hMatched4⟩

private theorem next_imp_openWorkloadNext {cfg : ClusterConfig} {s s' : ClusterState}
    (h : Next cfg s s') : OpenWorkloadNext cfg s s' := by
  rcases h with hCom | hWl | hPl
  · exact Or.inl hCom
  · exact Or.inr (Or.inl hWl)
  · refine Or.inr (Or.inr ?_)
    rcases hPl with hPlS | hPlR | hPlE | hPlC | hPlRoC
    · rw [hPlS.2.2]
      exact ⟨Or.inr ⟨rfl, rfl, rfl⟩, rfl, fun hFs => ⟨hFs, rfl, rfl⟩⟩
    · rw [hPlR.2.2]
      exact ⟨Or.inr ⟨rfl, rfl, rfl⟩, rfl, fun hFs => ⟨hFs, rfl, rfl⟩⟩
    · obtain ⟨hFf, _, _, _, _, _, _, _, hs'⟩ := hPlE
      rw [hs']
      exact ⟨Or.inl rfl, rfl, fun hFs => by rw [hFs] at hFf; cases hFf⟩
    · rw [hPlC.2.2]
      exact ⟨Or.inr ⟨rfl, rfl, rfl⟩, rfl, fun hFs => ⟨hFs, rfl, rfl⟩⟩
    · obtain ⟨_, _, _, _, _, _, happ⟩ := hPlRoC
      have hf := applyPlacementAction_flags happ
      exact ⟨Or.inl (applyPlacementAction_lastActor happ), hf.2.2.2,
        fun hFs => ⟨by rw [hf.1, hFs], applyPlacementAction_inFlight happ, hf.2.1⟩⟩

private theorem next_imp_openPlacementNext {cfg : ClusterConfig} {s s' : ClusterState}
    (h : Next cfg s s') : OpenPlacementNext cfg s s' := by
  rcases h with hCom | hWl | hPl
  · exact Or.inl hCom
  · refine Or.inr (Or.inr ?_)
    rcases hWl with hWlS | hWlR | hWlE | hWlC | hWlRoC
    · rw [hWlS.2.2]
      exact ⟨Or.inr ⟨rfl, rfl, rfl⟩, rfl, fun hFs => ⟨hFs, rfl, rfl⟩⟩
    · rw [hWlR.2.2]
      exact ⟨Or.inr ⟨rfl, rfl, rfl⟩, rfl, fun hFs => ⟨hFs, rfl, rfl⟩⟩
    · obtain ⟨hFf, _, _, _, _, _, hs'⟩ := hWlE
      rw [hs']
      exact ⟨Or.inl rfl, rfl, fun hFs => by rw [hFs] at hFf; cases hFf⟩
    · rw [hWlC.2.2]
      exact ⟨Or.inr ⟨rfl, rfl, rfl⟩, rfl, fun hFs => ⟨hFs, rfl, rfl⟩⟩
    · obtain ⟨_, _, _, _, _, _, _, happ⟩ := hWlRoC
      have hf := applyWorkloadAction_flags happ
      exact ⟨Or.inl (applyWorkloadAction_lastActor happ), hf.2.2.2,
        fun hFs => ⟨by rw [hf.1, hFs], applyWorkloadAction_inFlight happ, hf.2.2.1⟩⟩
  · exact Or.inr (Or.inl hPl)

theorem two_layer_composed_core_esr (cfg : ClusterConfig) (d : DesiredWorkload)
    (ns : List NodeCandidate) (tr : Trace ClusterState)
    (hSpec : Spec cfg tr) :
    scopesDisjoint (workloadControllerScope [cfg.tenant]) (unitPlacementControllerScope [cfg.tenant]) = true ∧
    always (WorkloadGuarantee cfg) tr ∧
    always (PlacementGuarantee cfg) tr ∧
    leadsTo
      (always (fun t =>
        liftState (workloadDesiredStable cfg d) t ∧
        liftState (nodesStable ns) t))
      (always (fun t =>
        liftState (workloadMatched cfg d) t ∧
        liftState (placementMatched ns) t)) tr := by
  obtain ⟨hInit, hNext, hFaultsEv, hWFDel, hWFWlR, hWFPlR, hWFWlS, hWFPlS, hWFWlRoC, hWFPlRoC⟩ := hSpec
  have hOpenWlNext : always (liftAction (OpenWorkloadNext cfg)) tr :=
    always_mono (fun _ h => next_imp_openWorkloadNext h) hNext
  have hOpenPlNext : always (liftAction (OpenPlacementNext cfg)) tr :=
    always_mono (fun _ h => next_imp_openPlacementNext h) hNext
  have hWlGuar : always (WorkloadGuarantee cfg) tr := workload_guarantee cfg tr hInit hNext
  have hPlGuar : always (PlacementGuarantee cfg) tr := placement_guarantee cfg tr hInit hNext
  have hComposed := core_composition
    (c1 := workloadCoreSpec cfg d) (c2 := placementCoreSpec cfg d ns) (tr := tr)
    hOpenWlNext hOpenPlNext
    (fun k _ => hWlGuar k)
    (fun k _ => hPlGuar k)
    (fun _ h => h.2)
    (fun _ h _ _ hAct => h.2 hAct)
    (fun hAnd =>
      let ⟨_, hRely⟩ := always_and.mp hAnd
      ⟨always_now hWlGuar,
        workload_core_esr cfg d tr
          ⟨hInit, hOpenWlNext, hFaultsEv, hWFDel, hWFWlR, hWFWlS, hWFWlRoC⟩ hRely⟩)
    (fun hAnd =>
      let ⟨_, hRely⟩ := always_and.mp hAnd
      ⟨always_now hPlGuar,
        placement_core_esr cfg d ns tr
          ⟨hInit, hOpenPlNext, hFaultsEv, hWFDel, hWFPlR, hWFPlS, hWFPlRoC⟩ hRely⟩)
  obtain ⟨hG1, hG2, hGoal1, hGoal2⟩ := hComposed
  have hEsr := leadsTo_acyclic_compose_with_env hGoal1 hGoal2
  exact ⟨two_layer_scopes_disjoint [cfg.tenant] [cfg.tenant], hG1, hG2, hEsr⟩

theorem spec_is_realizable (cfg : ClusterConfig) :
    ∃ tr : Trace ClusterState, Spec cfg tr := by
  let s0 := initState cfg
  let tr : Trace ClusterState := fun _ => s0
  have hInit : Init cfg s0 := by
    refine ⟨⟨rfl, rfl, Nat.le_refl 1, trivial, fun _ hu => by cases hu⟩,
      ⟨(fun _ hm => by cases hm), trivial⟩, rfl, rfl⟩
  have hNext : always (liftAction (Next cfg)) tr :=
    fun _ => Or.inl (Or.inl rfl)
  have hFaults : eventually (always (liftState (fun s => s.faultsStopped = true))) tr :=
    ⟨0, fun _ => rfl⟩
  have hDisWF : ∀ a : ClusterState → ClusterState → Prop,
      (¬ enabled a s0) → weakFairness a tr := fun a hDis =>
    Or.inl (fun _ => ⟨0, hDis⟩)
  have hDelDis : ¬ enabled (deliverReqStep cfg) s0 := by
    intro ⟨_, _, _, hEq, _⟩; cases hEq
  have hWlRDis : ¬ enabled (wlRestartStep cfg) s0 := by
    intro ⟨_, _, hCr, _⟩; cases hCr
  have hPlRDis : ¬ enabled (plRestartStep cfg) s0 := by
    intro ⟨_, _, hCr, _⟩; cases hCr
  have hWlSDis : ¬ enabled (wlWatchSyncStep cfg) s0 := by
    intro ⟨_, _, hNe, _⟩; exact hNe rfl
  have hPlSDis : ¬ enabled (plWatchSyncStep cfg) s0 := by
    intro ⟨_, _, hNe, _⟩
    rcases hNe with h1 | h2
    · exact h1 rfl
    · exact h2 rfl
  have hWlRoCDis : ¬ enabled (wlRoCStep cfg) s0 := by
    intro ⟨_, _, _, _, act, rest, hRec, _, _⟩
    have hNil : reconcileWorkload (storeWlSnap s0) = .ok [] := by
      unfold reconcileWorkload storeWlSnap
      have hLab : isLabel s0.tenant = true := cfg.validTenant
      have hSub : isSubdomain s0.workload.name = true := cfg.validName
      simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false]
      have hOwnNil : collectOwnedUnits s0.workload.name s0.units = [] := rfl
      have hUNil : wlUnitActs s0.tenant s0.workload [] = [] := rfl
      have hDNil : wlDeleteActs s0.tenant s0.workload [] = [] := rfl
      have hSNil : wlStatusActs s0.tenant s0.workload [] false = [] := by
        unfold wlStatusActs
        have hHas : s0.workload.hasStatus = true := rfl
        have hM : workloadStatusMatches (wlDesiredStatus s0.workload [] false) s0.workload.status = true := by
          have hEq : wlDesiredStatus s0.workload [] false = s0.workload.status := rfl
          rw [← hEq]
          exact workloadStatusMatches_desired s0.workload [] false
        simp only [hHas, hM, Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false]
      simp only [hOwnNil, hUNil, hDNil, List.isEmpty, Bool.not_true, Bool.or_self, hSNil, List.append_nil]
    rw [hNil] at hRec; cases hRec
  have hPlRoCDis : ¬ enabled (plRoCStep cfg) s0 := by
    intro ⟨_, _, _, _, _, hFirst, _, _⟩
    cases hFirst
  exact ⟨tr, hInit, hNext, hFaults,
    hDisWF _ hDelDis, hDisWF _ hWlRDis, hDisWF _ hPlRDis,
    hDisWF _ hWlSDis, hDisWF _ hPlSDis, hDisWF _ hWlRoCDis, hDisWF _ hPlRoCDis⟩

end Nayutar.Esr
