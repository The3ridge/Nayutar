import Nayutar.K8sMap

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem ite_pos' {α : Type} {c : Prop} [Decidable c] {a b : α} (h : c) :
    (if c then a else b) = a := by
  simp [h]

theorem ite_neg' {α : Type} {c : Prop} [Decidable c] {a b : α} (h : ¬c) :
    (if c then a else b) = b := by
  simp [h]

theorem ite_bool_error_eq_ok {α β : Type} {b : Bool} {e : α} {t : Except α β} {x : β}
    (h : (if b = true then Except.error e else t) = Except.ok x) :
    b = false ∧ t = Except.ok x := by
  cases b with
  | true => cases h
  | false => exact ⟨rfl, h⟩

theorem list_contains_eq_false_iff {α : Type} [BEq α] [LawfulBEq α] {xs : List α} {x : α} :
    xs.contains x = false ↔ x ∉ xs := by
  cases hc : xs.contains x with
  | true =>
    have hm : x ∈ xs := List.contains_iff_mem.mp hc
    exact ⟨fun h => (by cases h), fun hn => absurd hm hn⟩
  | false =>
    exact ⟨fun _ hm => (by have h := List.contains_iff_mem.mpr hm; rw [hc] at h; cases h), fun _ => rfl⟩

theorem list_contains_eq_true_iff {α : Type} [BEq α] [LawfulBEq α] {xs : List α} {x : α} :
    xs.contains x = true ↔ x ∈ xs :=
  List.contains_iff_mem

theorem eq_of_bne_eq_false {α : Type} [BEq α] [LawfulBEq α] {a b : α}
    (h : (a != b) = false) : a = b := by
  cases heq : (a == b) with
  | true => exact beq_iff_eq.mp heq
  | false => simp [bne, heq] at h

theorem charToDigit_eq (c : Char) :
    charToDigit c =
      if decide (48 ≤ c.toNat ∧ c.toNat ≤ 57) = true then some (c.toNat - 48) else none :=
  rfl

theorem b64Val_eq (c : Char) :
    b64Val c =
      if decide (65 ≤ c.toNat ∧ c.toNat ≤ 90) = true then some (c.toNat - 65)
      else if decide (97 ≤ c.toNat ∧ c.toNat ≤ 122) = true then some (c.toNat - 97 + 26)
      else if decide (48 ≤ c.toNat ∧ c.toNat ≤ 57) = true then some (c.toNat - 48 + 52)
      else if (c == '+') = true then some 62
      else if (c == '/') = true then some 63
      else none :=
  rfl

/-! ### Part 1: Strict total order on `Nayutar.Netpol.strLt` -/

theorem listCharLt_asymm : ∀ (as bs : List Char),
    Nayutar.Netpol.listCharLt as bs = true → Nayutar.Netpol.listCharLt bs as = false
  | [], [], h => by simp [Nayutar.Netpol.listCharLt] at h
  | [], _ :: _, _ => by simp [Nayutar.Netpol.listCharLt]
  | _ :: _, [], h => by simp [Nayutar.Netpol.listCharLt] at h
  | a :: as, b :: bs, h => by
    simp only [Nayutar.Netpol.listCharLt] at h ⊢
    split at h
    · rename_i hlt
      have hgt : ¬ (b.toNat < a.toNat) := by omega
      simp [hgt, hlt]
    · rename_i hnotlt
      split at h
      · cases h
      · rename_i hnotgt
        simp [hnotgt, hnotlt]
        exact listCharLt_asymm as bs h

theorem listCharLt_trans : ∀ (as bs cs : List Char),
    Nayutar.Netpol.listCharLt as bs = true → Nayutar.Netpol.listCharLt bs cs = true →
    Nayutar.Netpol.listCharLt as cs = true
  | [], [], _, hab, _ => by simp [Nayutar.Netpol.listCharLt] at hab
  | [], _ :: _, [], _, hbc => by simp [Nayutar.Netpol.listCharLt] at hbc
  | [], _ :: _, _ :: _, _, _ => by simp [Nayutar.Netpol.listCharLt]
  | _ :: _, [], _, hab, _ => by simp [Nayutar.Netpol.listCharLt] at hab
  | _ :: _, _ :: _, [], _, hbc => by simp [Nayutar.Netpol.listCharLt] at hbc
  | a :: as, b :: bs, c :: cs, hab, hbc => by
    simp only [Nayutar.Netpol.listCharLt] at hab hbc ⊢
    split at hab
    · rename_i hablt
      split at hbc
      · rename_i hbclt
        have haclt : a.toNat < c.toNat := by omega
        simp [haclt]
      · rename_i hbcnotlt
        split at hbc
        · cases hbc
        · rename_i hbcnotgt
          have haclt : a.toNat < c.toNat := by omega
          simp [haclt]
    · rename_i habnotlt
      split at hab
      · cases hab
      · rename_i habnotgt
        have habeq : a.toNat = b.toNat := by omega
        split at hbc
        · rename_i hbclt
          have haclt : a.toNat < c.toNat := by omega
          simp [haclt]
        · rename_i hbcnotlt
          split at hbc
          · cases hbc
          · rename_i hbcnotgt
            have hacnotlt : ¬ (a.toNat < c.toNat) := by omega
            have hacnotgt : ¬ (c.toNat < a.toNat) := by omega
            simp [hacnotlt, hacnotgt]
            exact listCharLt_trans as bs cs hab hbc

theorem char_eq_of_toNat_eq {a b : Char} (h : a.toNat = b.toNat) : a = b := by
  apply Char.ext
  exact UInt32.toNat_inj.mp h

theorem listCharLt_trichotomy : ∀ (as bs : List Char),
    as ≠ bs → Nayutar.Netpol.listCharLt as bs = true ∨ Nayutar.Netpol.listCharLt bs as = true
  | [], [], h => absurd rfl h
  | [], _ :: _, _ => Or.inl rfl
  | _ :: _, [], _ => Or.inr rfl
  | a :: as, b :: bs, h => by
    by_cases hlt : a.toNat < b.toNat
    · left; simp [Nayutar.Netpol.listCharLt, hlt]
    · by_cases hgt : b.toNat < a.toNat
      · right; simp [Nayutar.Netpol.listCharLt, hgt]
      · have hceq : a = b := char_eq_of_toNat_eq (by omega)
        subst hceq
        have htail : as ≠ bs := fun h' => h (congrArg (List.cons a) h')
        rcases listCharLt_trichotomy as bs htail with h1 | h2
        · left; simp [Nayutar.Netpol.listCharLt, h1]
        · right; simp [Nayutar.Netpol.listCharLt, h2]

theorem strLt_asymm (a b : String) (h : Nayutar.Netpol.strLt a b = true) :
    Nayutar.Netpol.strLt b a = false :=
  listCharLt_asymm a.toList b.toList h

theorem strLt_trans (a b c : String) (h1 : Nayutar.Netpol.strLt a b = true)
    (h2 : Nayutar.Netpol.strLt b c = true) : Nayutar.Netpol.strLt a c = true :=
  listCharLt_trans a.toList b.toList c.toList h1 h2

theorem strLt_trichotomy (a b : String) (hne : a ≠ b) :
    Nayutar.Netpol.strLt a b = true ∨ Nayutar.Netpol.strLt b a = true := by
  apply listCharLt_trichotomy
  intro heq
  exact hne (String.ext heq)

theorem strLt_irrefl (a : String) : Nayutar.Netpol.strLt a a = false := by
  cases h : Nayutar.Netpol.strLt a a with
  | false => rfl
  | true =>
    have hf := strLt_asymm a a h
    rw [h] at hf
    cases hf

theorem strLt_ne {a b : String} (h : Nayutar.Netpol.strLt a b = true) : a ≠ b := by
  intro heq
  subst heq
  rw [strLt_irrefl] at h
  cases h

theorem list_eq_of_getElem {α : Type} : ∀ (xs ys : List α),
    xs.length = ys.length →
    (∀ (i : Nat) (hx : i < xs.length) (hy : i < ys.length), xs[i]'hx = ys[i]'hy) →
    xs = ys
  | [], [], _, _ => rfl
  | [], _ :: _, hlen, _ => by simp at hlen
  | _ :: _, [], hlen, _ => by simp at hlen
  | x :: xs, y :: ys, hlen, hget => by
    have hxy : x = y := hget 0 (Nat.zero_lt_succ _) (Nat.zero_lt_succ _)
    subst hxy
    have htl : xs = ys := list_eq_of_getElem xs ys (by simp at hlen; omega) (fun i hx hy =>
      hget (i + 1) (Nat.succ_lt_succ hx) (Nat.succ_lt_succ hy))
    rw [htl]

theorem contains_eq_true_iff {α : Type} [BEq α] [LawfulBEq α] {xs : List α} {x : α} :
    xs.contains x = true ↔ x ∈ xs := by
  rw [List.contains_eq_mem, decide_eq_true_eq]

theorem mem_filterMap_iff {α β : Type} (f : α → Option β) : ∀ (xs : List α) (b : β),
    b ∈ xs.filterMap f ↔ ∃ a ∈ xs, f a = some b
  | [], _ => by simp [List.filterMap]
  | a :: rest, b => by
    cases ha : f a with
    | none => simp [List.filterMap, ha, mem_filterMap_iff f rest b]
    | some b' =>
      simp only [List.filterMap, ha, List.mem_cons, mem_filterMap_iff f rest b]
      constructor
      · rintro (rfl | ⟨a', ha', hf⟩)
        · exact ⟨a, Or.inl rfl, ha⟩
        · exact ⟨a', Or.inr ha', hf⟩
      · rintro ⟨a', (rfl | ha'), hf⟩
        · rw [ha] at hf
          cases hf
          exact Or.inl rfl
        · exact Or.inr ⟨a', ha', hf⟩

/-! ### Part 2: `Value.eqv` / `canonValue` and `KrmValue.eqv` / `canonKrm` -/

theorem unique_record (fs : Fields) :
    (Value.record fs).unique = (fs.keysDistinct && Fields.unique fs) := by
  simp only [Value.unique]

theorem fields_unique_get : ∀ (fs : Fields) (k : String) (v : Value),
    Fields.unique fs = true → fs.get k = some v → v.unique = true
  | .nil, _, _, _, hg => by simp [Fields.get] at hg
  | .cons k' v' rest, k, v, h, hg => by
    simp only [Fields.unique, Bool.and_eq_true] at h
    simp only [Fields.get] at hg
    split at hg
    · cases hg; exact h.1
    · exact fields_unique_get rest k v h.2 hg

theorem within_get_some : ∀ (a b : Fields),
    Fields.within a b = true →
    ∀ k v, a.get k = some v → ∃ w, b.get k = some w ∧ Value.eqv v w = true
  | .nil, _, _, _, _, hg => by simp [Fields.get] at hg
  | .cons k' v' rest, b, hw, k, v, hg => by
    simp only [Fields.within, Bool.and_eq_true] at hw
    simp only [Fields.get] at hg
    split at hg
    · rename_i heq
      subst heq
      cases hg
      cases hbg : b.get k' with
      | none => rw [hbg] at hw; simp at hw
      | some w => rw [hbg] at hw; exact ⟨w, rfl, hw.1⟩
    · exact within_get_some rest b hw.2 k v hg

def fieldsKeys : Fields → List String
  | .nil => []
  | .cons k _ rest => k :: fieldsKeys rest

theorem fieldsKeys_length : ∀ (fs : Fields), (fieldsKeys fs).length = fs.length
  | .nil => rfl
  | .cons _ _ rest => by simp [fieldsKeys, Fields.length, fieldsKeys_length rest]

theorem mem_fieldsKeys_iff : ∀ (fs : Fields) (k : String),
    k ∈ fieldsKeys fs ↔ (fs.get k).isSome = true
  | .nil, _ => by simp [fieldsKeys, Fields.get]
  | .cons k' _ rest, k => by
    simp only [fieldsKeys, List.mem_cons, Fields.get]
    by_cases heq : k' = k
    · subst heq; simp
    · have hne : k ≠ k' := Ne.symm heq
      simp [heq, hne, mem_fieldsKeys_iff rest k]

theorem nodup_fieldsKeys : ∀ (fs : Fields),
    fs.keysDistinct = true → (fieldsKeys fs).Nodup
  | .nil, _ => by simp [fieldsKeys]
  | .cons k _ rest, hd => by
    simp only [Fields.keysDistinct, Bool.and_eq_true] at hd
    simp only [fieldsKeys, List.nodup_cons]
    refine ⟨?_, nodup_fieldsKeys rest hd.2⟩
    intro hmem
    rw [mem_fieldsKeys_iff] at hmem
    cases hrg : rest.get k with
    | none => simp [hrg] at hmem
    | some _ => rw [hrg] at hd; simp at hd

def removeFirst (x : String) : List String → List String
  | [] => []
  | y :: ys => if x = y then ys else y :: removeFirst x ys

theorem mem_removeFirst_of_ne {x k : String} : ∀ (ys : List String),
    k ∈ ys → k ≠ x → k ∈ removeFirst x ys
  | [], hk, _ => by cases hk
  | y :: ys, hk, hne => by
    simp only [removeFirst]
    split
    · rename_i heq
      subst heq
      rcases List.mem_cons.mp hk with rfl | hmem
      · exact absurd rfl hne
      · exact hmem
    · rcases List.mem_cons.mp hk with rfl | hmem
      · exact List.mem_cons_self
      · exact List.mem_cons_of_mem y (mem_removeFirst_of_ne ys hmem hne)

theorem mem_of_mem_removeFirst {x k : String} : ∀ (ys : List String),
    k ∈ removeFirst x ys → k ∈ ys
  | [], hk => by cases hk
  | y :: ys, hk => by
    simp only [removeFirst] at hk
    split at hk
    · exact List.mem_cons_of_mem y hk
    · rcases List.mem_cons.mp hk with rfl | hmem
      · exact List.mem_cons_self
      · exact List.mem_cons_of_mem y (mem_of_mem_removeFirst ys hmem)

theorem removeFirst_length {x : String} : ∀ (ys : List String),
    x ∈ ys → (removeFirst x ys).length + 1 = ys.length
  | [], hx => by cases hx
  | y :: ys, hx => by
    simp only [removeFirst]
    split
    · rfl
    · rename_i hne
      rcases List.mem_cons.mp hx with rfl | hmem
      · exact absurd rfl hne
      · simp only [List.length_cons]
        have ih := removeFirst_length ys hmem
        omega

theorem removeFirst_nodup {x : String} : ∀ (ys : List String),
    ys.Nodup → (removeFirst x ys).Nodup
  | [], _ => by simp [removeFirst]
  | y :: ys, hnd => by
    simp only [List.nodup_cons] at hnd
    simp only [removeFirst]
    split
    · exact hnd.2
    · simp only [List.nodup_cons]
      refine ⟨fun hmem => hnd.1 (mem_of_mem_removeFirst ys hmem), removeFirst_nodup ys hnd.2⟩

theorem nodup_subset_eq_length : ∀ (xs ys : List String),
    xs.Nodup → ys.Nodup → xs.length = ys.length →
    (∀ k ∈ xs, k ∈ ys) → ∀ k ∈ ys, k ∈ xs
  | [], ys, _, _, hlen, _, k, hk => by
    cases ys with
    | nil => cases hk
    | cons _ _ => simp at hlen
  | x :: xs, ys, hnx, hny, hlen, hsub, k, hk => by
    simp only [List.nodup_cons] at hnx
    have hxys : x ∈ ys := hsub x List.mem_cons_self
    by_cases hkx : k = x
    · subst hkx; exact List.mem_cons_self
    · have hk' : k ∈ removeFirst x ys := mem_removeFirst_of_ne ys hk hkx
      have hlen' : xs.length = (removeFirst x ys).length := by
        have hr := removeFirst_length ys hxys
        simp only [List.length_cons] at hlen
        omega
      have hsub' : ∀ z ∈ xs, z ∈ removeFirst x ys := by
        intro z hz
        have hzne : z ≠ x := fun heq => hnx.1 (heq ▸ hz)
        exact mem_removeFirst_of_ne ys (hsub z (List.mem_cons_of_mem x hz)) hzne
      exact List.mem_cons_of_mem x
        (nodup_subset_eq_length xs (removeFirst x ys) hnx.2 (removeFirst_nodup ys hny)
          hlen' hsub' k hk')

theorem record_eqv_get_iff {a b : Fields}
    (ha : a.keysDistinct = true) (hb : b.keysDistinct = true)
    (heqv : Value.eqv (.record a) (.record b) = true) :
    (∀ k v, a.get k = some v → ∃ w, b.get k = some w ∧ Value.eqv v w = true) ∧
    (∀ k w, b.get k = some w → ∃ v, a.get k = some v ∧ Value.eqv v w = true) := by
  simp only [Value.eqv, Bool.and_eq_true, beq_iff_eq] at heqv
  obtain ⟨hlen, hw⟩ := heqv
  have hfwd := within_get_some a b hw
  refine ⟨hfwd, ?_⟩
  intro k w hbg
  have hsub : ∀ z ∈ fieldsKeys a, z ∈ fieldsKeys b := by
    intro z hz
    rw [mem_fieldsKeys_iff] at hz ⊢
    cases hag : a.get z with
    | none => simp [hag] at hz
    | some v =>
      obtain ⟨w', hbg', _⟩ := hfwd z v hag
      simp [hbg']
  have hk_in_b : k ∈ fieldsKeys b := (mem_fieldsKeys_iff b k).mpr (by simp [hbg])
  have hlen_keys : (fieldsKeys a).length = (fieldsKeys b).length := by
    rw [fieldsKeys_length, fieldsKeys_length, hlen]
  have hk_in_a : k ∈ fieldsKeys a :=
    nodup_subset_eq_length (fieldsKeys a) (fieldsKeys b)
      (nodup_fieldsKeys a ha) (nodup_fieldsKeys b hb) hlen_keys hsub k hk_in_b
  have hisSome : (a.get k).isSome = true := (mem_fieldsKeys_iff a k).mp hk_in_a
  cases hag : a.get k with
  | none => simp [hag] at hisSome
  | some v =>
    obtain ⟨w', hbg', hvw⟩ := hfwd k v hag
    rw [hbg] at hbg'
    cases hbg'
    exact ⟨v, rfl, hvw⟩

def fieldsAllGt (k : String) : Fields → Prop
  | .nil => True
  | .cons k' _ rest => Nayutar.Netpol.strLt k k' = true ∧ fieldsAllGt k rest

def fieldsSorted : Fields → Prop
  | .nil => True
  | .cons k _ rest => fieldsAllGt k rest ∧ fieldsSorted rest

theorem fieldsAllGt_trans {a b : String} (hab : Nayutar.Netpol.strLt a b = true) :
    ∀ {fs : Fields}, fieldsAllGt b fs → fieldsAllGt a fs
  | .nil, _ => trivial
  | .cons _ _ _, h => ⟨strLt_trans a b _ hab h.1, fieldsAllGt_trans hab h.2⟩

theorem fieldsAllGt_get_none {k : String} :
    ∀ {fs : Fields}, fieldsAllGt k fs → fs.get k = none
  | .nil, _ => rfl
  | .cons k' _ rest, h => by
    have hne : k' ≠ k := Ne.symm (strLt_ne h.1)
    simp only [Fields.get, hne, ite_false]
    exact fieldsAllGt_get_none h.2

theorem fieldsSorted_keysDistinct : ∀ {fs : Fields},
    fieldsSorted fs → fs.keysDistinct = true
  | .nil, _ => rfl
  | .cons k _ rest, h => by
    simp only [Fields.keysDistinct, Bool.and_eq_true, fieldsAllGt_get_none h.1, Option.isNone_none,
      true_and]
    exact fieldsSorted_keysDistinct h.2

theorem fieldsAllGt_insert {a k : String} {v : Value}
    (hak : Nayutar.Netpol.strLt a k = true) :
    ∀ {fs : Fields}, fieldsAllGt a fs → fieldsAllGt a (insertFieldSorted k v fs)
  | .nil, _ => ⟨hak, trivial⟩
  | .cons k' v' rest, h => by
    simp only [insertFieldSorted]
    split
    · exact ⟨hak, h⟩
    · exact ⟨h.1, fieldsAllGt_insert hak h.2⟩

theorem insertFieldSorted_sorted {k : String} {v : Value} :
    ∀ {fs : Fields}, fieldsSorted fs → fs.get k = none →
    fieldsSorted (insertFieldSorted k v fs)
  | .nil, _, _ => ⟨trivial, trivial⟩
  | .cons k' v' rest, hs, hnone => by
    simp only [Fields.get] at hnone
    by_cases heq : k' = k
    · simp [heq] at hnone
    · simp only [heq, ite_false] at hnone
      simp only [insertFieldSorted]
      split
      · rename_i hlt
        exact ⟨⟨hlt, fieldsAllGt_trans hlt hs.1⟩, hs⟩
      · rename_i hnlt
        have hgt : Nayutar.Netpol.strLt k' k = true := by
          rcases strLt_trichotomy k k' (Ne.symm heq) with h1 | h2
          · exact absurd h1 hnlt
          · exact h2
        exact ⟨fieldsAllGt_insert hgt hs.1, insertFieldSorted_sorted hs.2 hnone⟩

theorem insertFieldSorted_unique {k : String} {v : Value} (hv : v.unique = true) :
    ∀ {fs : Fields}, Fields.unique fs = true → Fields.unique (insertFieldSorted k v fs) = true
  | .nil, _ => by simp [insertFieldSorted, Fields.unique, hv]
  | .cons k' v' rest, hu => by
    simp only [Fields.unique, Bool.and_eq_true] at hu
    simp only [insertFieldSorted]
    split
    · simp [Fields.unique, hv, hu.1, hu.2]
    · simp [Fields.unique, hu.1, insertFieldSorted_unique hv hu.2]

theorem insertFieldSorted_length (k : String) (v : Value) :
    ∀ (fs : Fields), (insertFieldSorted k v fs).length = fs.length + 1
  | .nil => rfl
  | .cons _ _ rest => by
    simp only [insertFieldSorted]
    split
    · rfl
    · simp [Fields.length, insertFieldSorted_length k v rest]

theorem insertFieldSorted_get_self {k : String} {v : Value} :
    ∀ (fs : Fields), fs.get k = none → (insertFieldSorted k v fs).get k = some v
  | .nil, _ => by simp [insertFieldSorted, Fields.get]
  | .cons k' v' rest, hnone => by
    simp only [Fields.get] at hnone
    by_cases heq : k' = k
    · simp [heq] at hnone
    · simp only [heq, ite_false] at hnone
      simp only [insertFieldSorted]
      split
      · simp [Fields.get]
      · simp only [Fields.get, heq, ite_false]
        exact insertFieldSorted_get_self rest hnone

theorem insertFieldSorted_get_ne {k q : String} {v : Value} (hq : q ≠ k) :
    ∀ (fs : Fields), (insertFieldSorted k v fs).get q = fs.get q
  | .nil => by simp [insertFieldSorted, Fields.get, Ne.symm hq]
  | .cons k' v' rest => by
    simp only [insertFieldSorted]
    split
    · simp [Fields.get, Ne.symm hq]
    · simp only [Fields.get]
      split
      · rfl
      · exact insertFieldSorted_get_ne hq rest

theorem fieldsSorted_ext : ∀ (a b : Fields),
    fieldsSorted a → fieldsSorted b → (∀ k, a.get k = b.get k) → a = b
  | .nil, .nil, _, _, _ => rfl
  | .nil, .cons k _ _, _, _, hget => by
    have h := hget k
    simp [Fields.get] at h
  | .cons k _ _, .nil, _, _, hget => by
    have h := hget k
    simp [Fields.get] at h
  | .cons ka va ra, .cons kb vb rb, hsa, hsb, hget => by
    have hkab : ka = kb := by
      by_cases heq : ka = kb
      · exact heq
      · exfalso
        rcases strLt_trichotomy ka kb heq with hlt | hgt
        · have hall : fieldsAllGt ka (.cons kb vb rb) := ⟨hlt, fieldsAllGt_trans hlt hsb.1⟩
          have hnone := fieldsAllGt_get_none hall
          have h := hget ka
          rw [hnone] at h
          simp [Fields.get] at h
        · have hall : fieldsAllGt kb (.cons ka va ra) := ⟨hgt, fieldsAllGt_trans hgt hsa.1⟩
          have hnone := fieldsAllGt_get_none hall
          have h := hget kb
          rw [hnone] at h
          simp [Fields.get] at h
    subst hkab
    have hvab : va = vb := by
      have h := hget ka
      simp [Fields.get] at h
      exact h
    subst hvab
    have hrab : ra = rb := fieldsSorted_ext ra rb hsa.2 hsb.2 (fun q => by
      by_cases hq : q = ka
      · subst hq
        rw [fieldsAllGt_get_none hsa.1, fieldsAllGt_get_none hsb.1]
      · have h := hget q
        simp only [Fields.get, Ne.symm hq, ite_false] at h
        exact h)
    rw [hrab]

mutual
  theorem canonValue_unique : ∀ (v : Value), v.unique = true → (canonValue v).unique = true
    | .str _, _ => rfl
    | .int _, _ => rfl
    | .dec _, _ => rfl
    | .bool _, _ => rfl
    | .enum _, _ => rfl
    | .qty _ _, _ => rfl
    | .ref _, _ => rfl
    | .list vs, hu => by
      simp only [Value.unique] at hu
      simp only [canonValue, Value.unique]
      exact canonValues_unique vs hu
    | .record fs, hu => by
      simp only [Value.unique, Bool.and_eq_true] at hu
      obtain ⟨_, hd, hfu, _, _⟩ := canonFields_props fs hu.1 hu.2
      simp only [canonValue, Value.unique, Bool.and_eq_true]
      exact ⟨hd, hfu⟩

  theorem canonValues_unique : ∀ (vs : Values),
      vs.unique = true → (canonValues vs).unique = true
    | .nil, _ => rfl
    | .cons v vs, hu => by
      simp only [Values.unique, Bool.and_eq_true] at hu
      simp only [canonValues, Values.unique, Bool.and_eq_true]
      exact ⟨canonValue_unique v hu.1, canonValues_unique vs hu.2⟩

  theorem canonFields_props : ∀ (fs : Fields),
      fs.keysDistinct = true → Fields.unique fs = true →
      fieldsSorted (canonFields fs) ∧
      (canonFields fs).keysDistinct = true ∧
      Fields.unique (canonFields fs) = true ∧
      (canonFields fs).length = fs.length ∧
      ∀ k, (canonFields fs).get k = (fs.get k).map canonValue
    | .nil, _, _ => ⟨trivial, rfl, rfl, rfl, fun _ => rfl⟩
    | .cons k v rest, hd, hu => by
      simp only [Fields.keysDistinct, Bool.and_eq_true] at hd
      simp only [Fields.unique, Bool.and_eq_true] at hu
      obtain ⟨ihSort, _, ihFu, ihLen, ihGet⟩ := canonFields_props rest hd.2 hu.2
      have hnoneRest : rest.get k = none := by
        cases hg : rest.get k with
        | none => rfl
        | some _ => rw [hg] at hd; simp at hd
      have hnoneCanon : (canonFields rest).get k = none := by
        rw [ihGet k, hnoneRest]; rfl
      have hsort : fieldsSorted (insertFieldSorted k (canonValue v) (canonFields rest)) :=
        insertFieldSorted_sorted ihSort hnoneCanon
      refine ⟨hsort, fieldsSorted_keysDistinct hsort,
        insertFieldSorted_unique (canonValue_unique v hu.1) ihFu,
        by simp [canonFields, insertFieldSorted_length, ihLen, Fields.length], ?_⟩
      intro q
      simp only [canonFields, Fields.get]
      by_cases hq : k = q
      · subst hq
        simp only [ite_true, Option.map_some]
        exact insertFieldSorted_get_self (canonFields rest) hnoneCanon
      · simp only [hq, ite_false]
        rw [insertFieldSorted_get_ne (Ne.symm hq) (canonFields rest), ihGet q]
end

mutual
  theorem canonValue_eq_of_eqv : ∀ (a : Value), a.unique = true →
      ∀ (b : Value), b.unique = true → Value.eqv a b = true → canonValue a = canonValue b
    | .str a, _, .str b, _, h => by simp [Value.eqv, beq_iff_eq] at h; subst h; rfl
    | .int a, _, .int b, _, h => by simp [Value.eqv, beq_iff_eq] at h; subst h; rfl
    | .dec a, _, .dec b, _, h => by simp [Value.eqv, beq_iff_eq] at h; subst h; rfl
    | .bool a, _, .bool b, _, h => by simp [Value.eqv, beq_iff_eq] at h; subst h; rfl
    | .enum a, _, .enum b, _, h => by simp [Value.eqv, beq_iff_eq] at h; subst h; rfl
    | .qty n u, _, .qty m w, _, h => by
      simp [Value.eqv, Bool.and_eq_true, beq_iff_eq] at h
      obtain ⟨rfl, rfl⟩ := h; rfl
    | .ref a, _, .ref b, _, h => by simp [Value.eqv, beq_iff_eq] at h; subst h; rfl
    | .list as, ha, .list bs, hb, h => by
      simp only [Value.unique] at ha hb
      simp only [Value.eqv] at h
      simp only [canonValue, canonValues_eq_of_eqv as ha bs hb h]
    | .record as, ha, .record bs, hb, h => by
      simp only [Value.unique, Bool.and_eq_true] at ha hb
      obtain ⟨hsa, _, _, _, hga⟩ := canonFields_props as ha.1 ha.2
      obtain ⟨hsb, _, _, _, hgb⟩ := canonFields_props bs hb.1 hb.2
      obtain ⟨hfwd, hbwd⟩ := record_eqv_get_iff ha.1 hb.1 h
      simp only [canonValue]
      apply congrArg Value.record
      apply fieldsSorted_ext (canonFields as) (canonFields bs) hsa hsb
      intro k
      rw [hga k, hgb k]
      cases hag : as.get k with
      | none =>
        cases hbg : bs.get k with
        | none => rfl
        | some w =>
          obtain ⟨v, hav, _⟩ := hbwd k w hbg
          rw [hag] at hav; cases hav
      | some v =>
        obtain ⟨w, hbg, hvw⟩ := hfwd k v hag
        rw [hbg]
        simp only [Option.map_some, Option.some.injEq]
        exact canonFields_get_eq as ha.2 k v hag w (fields_unique_get bs k w hb.2 hbg) hvw
    | .str _, _, .int _, _, h => by simp [Value.eqv] at h
    | .str _, _, .dec _, _, h => by simp [Value.eqv] at h
    | .str _, _, .bool _, _, h => by simp [Value.eqv] at h
    | .str _, _, .enum _, _, h => by simp [Value.eqv] at h
    | .str _, _, .qty _ _, _, h => by simp [Value.eqv] at h
    | .str _, _, .ref _, _, h => by simp [Value.eqv] at h
    | .str _, _, .list _, _, h => by simp [Value.eqv] at h
    | .str _, _, .record _, _, h => by simp [Value.eqv] at h
    | .int _, _, .str _, _, h => by simp [Value.eqv] at h
    | .int _, _, .dec _, _, h => by simp [Value.eqv] at h
    | .int _, _, .bool _, _, h => by simp [Value.eqv] at h
    | .int _, _, .enum _, _, h => by simp [Value.eqv] at h
    | .int _, _, .qty _ _, _, h => by simp [Value.eqv] at h
    | .int _, _, .ref _, _, h => by simp [Value.eqv] at h
    | .int _, _, .list _, _, h => by simp [Value.eqv] at h
    | .int _, _, .record _, _, h => by simp [Value.eqv] at h
    | .dec _, _, .str _, _, h => by simp [Value.eqv] at h
    | .dec _, _, .int _, _, h => by simp [Value.eqv] at h
    | .dec _, _, .bool _, _, h => by simp [Value.eqv] at h
    | .dec _, _, .enum _, _, h => by simp [Value.eqv] at h
    | .dec _, _, .qty _ _, _, h => by simp [Value.eqv] at h
    | .dec _, _, .ref _, _, h => by simp [Value.eqv] at h
    | .dec _, _, .list _, _, h => by simp [Value.eqv] at h
    | .dec _, _, .record _, _, h => by simp [Value.eqv] at h
    | .bool _, _, .str _, _, h => by simp [Value.eqv] at h
    | .bool _, _, .int _, _, h => by simp [Value.eqv] at h
    | .bool _, _, .dec _, _, h => by simp [Value.eqv] at h
    | .bool _, _, .enum _, _, h => by simp [Value.eqv] at h
    | .bool _, _, .qty _ _, _, h => by simp [Value.eqv] at h
    | .bool _, _, .ref _, _, h => by simp [Value.eqv] at h
    | .bool _, _, .list _, _, h => by simp [Value.eqv] at h
    | .bool _, _, .record _, _, h => by simp [Value.eqv] at h
    | .enum _, _, .str _, _, h => by simp [Value.eqv] at h
    | .enum _, _, .int _, _, h => by simp [Value.eqv] at h
    | .enum _, _, .dec _, _, h => by simp [Value.eqv] at h
    | .enum _, _, .bool _, _, h => by simp [Value.eqv] at h
    | .enum _, _, .qty _ _, _, h => by simp [Value.eqv] at h
    | .enum _, _, .ref _, _, h => by simp [Value.eqv] at h
    | .enum _, _, .list _, _, h => by simp [Value.eqv] at h
    | .enum _, _, .record _, _, h => by simp [Value.eqv] at h
    | .qty _ _, _, .str _, _, h => by simp [Value.eqv] at h
    | .qty _ _, _, .int _, _, h => by simp [Value.eqv] at h
    | .qty _ _, _, .dec _, _, h => by simp [Value.eqv] at h
    | .qty _ _, _, .bool _, _, h => by simp [Value.eqv] at h
    | .qty _ _, _, .enum _, _, h => by simp [Value.eqv] at h
    | .qty _ _, _, .ref _, _, h => by simp [Value.eqv] at h
    | .qty _ _, _, .list _, _, h => by simp [Value.eqv] at h
    | .qty _ _, _, .record _, _, h => by simp [Value.eqv] at h
    | .ref _, _, .str _, _, h => by simp [Value.eqv] at h
    | .ref _, _, .int _, _, h => by simp [Value.eqv] at h
    | .ref _, _, .dec _, _, h => by simp [Value.eqv] at h
    | .ref _, _, .bool _, _, h => by simp [Value.eqv] at h
    | .ref _, _, .enum _, _, h => by simp [Value.eqv] at h
    | .ref _, _, .qty _ _, _, h => by simp [Value.eqv] at h
    | .ref _, _, .list _, _, h => by simp [Value.eqv] at h
    | .ref _, _, .record _, _, h => by simp [Value.eqv] at h
    | .list _, _, .str _, _, h => by simp [Value.eqv] at h
    | .list _, _, .int _, _, h => by simp [Value.eqv] at h
    | .list _, _, .dec _, _, h => by simp [Value.eqv] at h
    | .list _, _, .bool _, _, h => by simp [Value.eqv] at h
    | .list _, _, .enum _, _, h => by simp [Value.eqv] at h
    | .list _, _, .qty _ _, _, h => by simp [Value.eqv] at h
    | .list _, _, .ref _, _, h => by simp [Value.eqv] at h
    | .list _, _, .record _, _, h => by simp [Value.eqv] at h
    | .record _, _, .str _, _, h => by simp [Value.eqv] at h
    | .record _, _, .int _, _, h => by simp [Value.eqv] at h
    | .record _, _, .dec _, _, h => by simp [Value.eqv] at h
    | .record _, _, .bool _, _, h => by simp [Value.eqv] at h
    | .record _, _, .enum _, _, h => by simp [Value.eqv] at h
    | .record _, _, .qty _ _, _, h => by simp [Value.eqv] at h
    | .record _, _, .ref _, _, h => by simp [Value.eqv] at h
    | .record _, _, .list _, _, h => by simp [Value.eqv] at h

  theorem canonValues_eq_of_eqv : ∀ (as : Values), as.unique = true →
      ∀ (bs : Values), bs.unique = true → Values.eqv as bs = true → canonValues as = canonValues bs
    | .nil, _, .nil, _, _ => rfl
    | .nil, _, .cons _ _, _, h => by simp [Values.eqv] at h
    | .cons _ _, _, .nil, _, h => by simp [Values.eqv] at h
    | .cons a as, ha, .cons b bs, hb, h => by
      simp only [Values.unique, Bool.and_eq_true] at ha hb
      simp only [Values.eqv, Bool.and_eq_true] at h
      simp only [canonValues, canonValue_eq_of_eqv a ha.1 b hb.1 h.1,
        canonValues_eq_of_eqv as ha.2 bs hb.2 h.2]

  theorem canonFields_get_eq : ∀ (fs : Fields), Fields.unique fs = true →
      ∀ k v, fs.get k = some v → ∀ w, w.unique = true → Value.eqv v w = true →
      canonValue v = canonValue w
    | .nil, _, _, _, hg, _, _, _ => by simp [Fields.get] at hg
    | .cons k' v' rest, hu, k, v, hg, w, hw, hvw => by
      simp only [Fields.unique, Bool.and_eq_true] at hu
      simp only [Fields.get] at hg
      split at hg
      · cases hg
        exact canonValue_eq_of_eqv v' hu.1 w hw hvw
      · exact canonFields_get_eq rest hu.2 k v hg w hw hvw
end

mutual
  theorem value_eqv_refl : ∀ (v : Value), v.unique = true → Value.eqv v v = true
    | .str _, _ => by simp [Value.eqv]
    | .int _, _ => by simp [Value.eqv]
    | .dec _, _ => by simp [Value.eqv]
    | .bool _, _ => by simp [Value.eqv]
    | .enum _, _ => by simp [Value.eqv]
    | .qty _ _, _ => by simp [Value.eqv]
    | .ref _, _ => by simp [Value.eqv]
    | .list vs, hu => values_eqv_refl vs hu
    | .record fs, hu => by
      simp only [Value.unique, Bool.and_eq_true] at hu
      simp only [Value.eqv, beq_self_eq_true, Bool.true_and]
      exact fields_within_refl fs hu.1 hu.2 fs (fun k v hg => hg)

  theorem values_eqv_refl : ∀ (vs : Values), vs.unique = true → Values.eqv vs vs = true
    | .nil, _ => rfl
    | .cons v vs, hu => by
      simp only [Values.unique, Bool.and_eq_true] at hu
      simp only [Values.eqv, Bool.and_eq_true]
      exact ⟨value_eqv_refl v hu.1, values_eqv_refl vs hu.2⟩

  theorem fields_within_refl : ∀ (fs : Fields),
      fs.keysDistinct = true → Fields.unique fs = true →
      ∀ (bs : Fields), (∀ k v, fs.get k = some v → bs.get k = some v) →
      Fields.within fs bs = true
    | .nil, _, _, _, _ => rfl
    | .cons k v rest, hd, hu, bs, hget => by
      simp only [Fields.keysDistinct, Bool.and_eq_true] at hd
      simp only [Fields.unique, Bool.and_eq_true] at hu
      simp only [Fields.within, Bool.and_eq_true]
      have hk : bs.get k = some v := hget k v (by simp [Fields.get])
      refine ⟨by rw [hk]; exact value_eqv_refl v hu.1, ?_⟩
      refine fields_within_refl rest hd.2 hu.2 bs ?_
      intro q w hg
      have hne : k ≠ q := by
        intro heq; subst heq; rw [hg] at hd; simp at hd
      exact hget q w (by simp [Fields.get, hne, hg])
end

mutual
  theorem value_eqv_canon_right : ∀ (v : Value), v.unique = true →
      Value.eqv v (canonValue v) = true
    | .str _, _ => by simp [canonValue, Value.eqv]
    | .int _, _ => by simp [canonValue, Value.eqv]
    | .dec _, _ => by simp [canonValue, Value.eqv]
    | .bool _, _ => by simp [canonValue, Value.eqv]
    | .enum _, _ => by simp [canonValue, Value.eqv]
    | .qty _ _, _ => by simp [canonValue, Value.eqv]
    | .ref _, _ => by simp [canonValue, Value.eqv]
    | .list vs, hu => by
      simp only [Value.unique] at hu
      simp only [canonValue, Value.eqv]
      exact values_eqv_canon_right vs hu
    | .record fs, hu => by
      simp only [Value.unique, Bool.and_eq_true] at hu
      obtain ⟨_, _, _, hlen, hget⟩ := canonFields_props fs hu.1 hu.2
      simp only [canonValue, Value.eqv, Bool.and_eq_true, beq_iff_eq]
      exact ⟨hlen.symm, fields_within_canon_right fs hu.1 hu.2 (canonFields fs) (fun k v hg => by
        rw [hget k, hg]; rfl)⟩

  theorem values_eqv_canon_right : ∀ (vs : Values), vs.unique = true →
      Values.eqv vs (canonValues vs) = true
    | .nil, _ => rfl
    | .cons v vs, hu => by
      simp only [Values.unique, Bool.and_eq_true] at hu
      simp only [canonValues, Values.eqv, Bool.and_eq_true]
      exact ⟨value_eqv_canon_right v hu.1, values_eqv_canon_right vs hu.2⟩

  theorem fields_within_canon_right : ∀ (fs : Fields),
      fs.keysDistinct = true → Fields.unique fs = true →
      ∀ (bs : Fields), (∀ k v, fs.get k = some v → bs.get k = some (canonValue v)) →
      Fields.within fs bs = true
    | .nil, _, _, _, _ => rfl
    | .cons k v rest, hd, hu, bs, hget => by
      simp only [Fields.keysDistinct, Bool.and_eq_true] at hd
      simp only [Fields.unique, Bool.and_eq_true] at hu
      simp only [Fields.within, Bool.and_eq_true]
      have hk : bs.get k = some (canonValue v) := hget k v (by simp [Fields.get])
      refine ⟨by rw [hk]; exact value_eqv_canon_right v hu.1, ?_⟩
      refine fields_within_canon_right rest hd.2 hu.2 bs ?_
      intro q w hg
      have hne : k ≠ q := by
        intro heq; subst heq; rw [hg] at hd; simp at hd
      exact hget q w (by simp [Fields.get, hne, hg])
end

/-! ### Part 2b: KRM structural equality and canonicalization -/

theorem krmFields_unique_get : ∀ (fs : KrmFields) (k : String) (v : KrmValue),
    KrmFields.unique fs = true → fs.get k = some v → v.unique = true
  | .nil, _, _, _, hg => by simp [KrmFields.get] at hg
  | .cons k' v' rest, k, v, h, hg => by
    simp only [KrmFields.unique, Bool.and_eq_true] at h
    simp only [KrmFields.get] at hg
    split at hg
    · cases hg; exact h.1
    · exact krmFields_unique_get rest k v h.2 hg

theorem krmWithin_get_some : ∀ (a b : KrmFields),
    KrmFields.within a b = true →
    ∀ k v, a.get k = some v → ∃ w, b.get k = some w ∧ KrmValue.eqv v w = true
  | .nil, _, _, _, _, hg => by simp [KrmFields.get] at hg
  | .cons k' v' rest, b, hw, k, v, hg => by
    simp only [KrmFields.within, Bool.and_eq_true] at hw
    simp only [KrmFields.get] at hg
    split at hg
    · rename_i heq
      subst heq
      cases hg
      cases hbg : b.get k' with
      | none => rw [hbg] at hw; simp at hw
      | some w => rw [hbg] at hw; exact ⟨w, rfl, hw.1⟩
    · exact krmWithin_get_some rest b hw.2 k v hg

def krmFieldsKeys : KrmFields → List String
  | .nil => []
  | .cons k _ rest => k :: krmFieldsKeys rest

theorem krmFieldsKeys_length : ∀ (fs : KrmFields), (krmFieldsKeys fs).length = fs.length
  | .nil => rfl
  | .cons _ _ rest => by simp [krmFieldsKeys, KrmFields.length, krmFieldsKeys_length rest]

theorem mem_krmFieldsKeys_iff : ∀ (fs : KrmFields) (k : String),
    k ∈ krmFieldsKeys fs ↔ (fs.get k).isSome = true
  | .nil, _ => by simp [krmFieldsKeys, KrmFields.get]
  | .cons k' _ rest, k => by
    simp only [krmFieldsKeys, List.mem_cons, KrmFields.get]
    by_cases heq : k' = k
    · subst heq; simp
    · have hne : k ≠ k' := Ne.symm heq
      simp [heq, hne, mem_krmFieldsKeys_iff rest k]

theorem nodup_krmFieldsKeys : ∀ (fs : KrmFields),
    fs.keysDistinct = true → (krmFieldsKeys fs).Nodup
  | .nil, _ => by simp [krmFieldsKeys]
  | .cons k _ rest, hd => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true] at hd
    simp only [krmFieldsKeys, List.nodup_cons]
    refine ⟨?_, nodup_krmFieldsKeys rest hd.2⟩
    intro hmem
    rw [mem_krmFieldsKeys_iff] at hmem
    cases hrg : rest.get k with
    | none => simp [hrg] at hmem
    | some _ => rw [hrg] at hd; simp at hd

theorem krmObj_eqv_get_iff {a b : KrmFields}
    (ha : a.keysDistinct = true) (hb : b.keysDistinct = true)
    (heqv : KrmValue.eqv (.obj a) (.obj b) = true) :
    (∀ k v, a.get k = some v → ∃ w, b.get k = some w ∧ KrmValue.eqv v w = true) ∧
    (∀ k w, b.get k = some w → ∃ v, a.get k = some v ∧ KrmValue.eqv v w = true) := by
  simp only [KrmValue.eqv, Bool.and_eq_true, beq_iff_eq] at heqv
  obtain ⟨hlen, hw⟩ := heqv
  have hfwd := krmWithin_get_some a b hw
  refine ⟨hfwd, ?_⟩
  intro k w hbg
  have hsub : ∀ z ∈ krmFieldsKeys a, z ∈ krmFieldsKeys b := by
    intro z hz
    rw [mem_krmFieldsKeys_iff] at hz ⊢
    cases hag : a.get z with
    | none => simp [hag] at hz
    | some v =>
      obtain ⟨w', hbg', _⟩ := hfwd z v hag
      simp [hbg']
  have hk_in_b : k ∈ krmFieldsKeys b := (mem_krmFieldsKeys_iff b k).mpr (by simp [hbg])
  have hlen_keys : (krmFieldsKeys a).length = (krmFieldsKeys b).length := by
    rw [krmFieldsKeys_length, krmFieldsKeys_length, hlen]
  have hk_in_a : k ∈ krmFieldsKeys a :=
    nodup_subset_eq_length (krmFieldsKeys a) (krmFieldsKeys b)
      (nodup_krmFieldsKeys a ha) (nodup_krmFieldsKeys b hb) hlen_keys hsub k hk_in_b
  have hisSome : (a.get k).isSome = true := (mem_krmFieldsKeys_iff a k).mp hk_in_a
  cases hag : a.get k with
  | none => simp [hag] at hisSome
  | some v =>
    obtain ⟨w', hbg', hvw⟩ := hfwd k v hag
    rw [hbg] at hbg'
    cases hbg'
    exact ⟨v, rfl, hvw⟩

def krmAllGt (k : String) : KrmFields → Prop
  | .nil => True
  | .cons k' _ rest => Nayutar.Netpol.strLt k k' = true ∧ krmAllGt k rest

def krmFieldsSorted : KrmFields → Prop
  | .nil => True
  | .cons k _ rest => krmAllGt k rest ∧ krmFieldsSorted rest

theorem krmAllGt_trans {a b : String} (hab : Nayutar.Netpol.strLt a b = true) :
    ∀ {fs : KrmFields}, krmAllGt b fs → krmAllGt a fs
  | .nil, _ => trivial
  | .cons _ _ _, h => ⟨strLt_trans a b _ hab h.1, krmAllGt_trans hab h.2⟩

theorem krmAllGt_get_none {k : String} :
    ∀ {fs : KrmFields}, krmAllGt k fs → fs.get k = none
  | .nil, _ => rfl
  | .cons k' _ rest, h => by
    have hne : k' ≠ k := Ne.symm (strLt_ne h.1)
    simp only [KrmFields.get, hne, ite_false]
    exact krmAllGt_get_none h.2

theorem krmFieldsSorted_keysDistinct : ∀ {fs : KrmFields},
    krmFieldsSorted fs → fs.keysDistinct = true
  | .nil, _ => rfl
  | .cons k _ rest, h => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true, krmAllGt_get_none h.1, Option.isNone_none,
      true_and]
    exact krmFieldsSorted_keysDistinct h.2

theorem krmAllGt_insert {a k : String} {v : KrmValue}
    (hak : Nayutar.Netpol.strLt a k = true) :
    ∀ {fs : KrmFields}, krmAllGt a fs → krmAllGt a (insertKrmSorted k v fs)
  | .nil, _ => ⟨hak, trivial⟩
  | .cons k' v' rest, h => by
    simp only [insertKrmSorted]
    split
    · exact ⟨hak, h⟩
    · exact ⟨h.1, krmAllGt_insert hak h.2⟩

theorem insertKrmSorted_sorted {k : String} {v : KrmValue} :
    ∀ {fs : KrmFields}, krmFieldsSorted fs → fs.get k = none →
    krmFieldsSorted (insertKrmSorted k v fs)
  | .nil, _, _ => ⟨trivial, trivial⟩
  | .cons k' v' rest, hs, hnone => by
    simp only [KrmFields.get] at hnone
    by_cases heq : k' = k
    · simp [heq] at hnone
    · simp only [heq, ite_false] at hnone
      simp only [insertKrmSorted]
      split
      · rename_i hlt
        exact ⟨⟨hlt, krmAllGt_trans hlt hs.1⟩, hs⟩
      · rename_i hnlt
        have hgt : Nayutar.Netpol.strLt k' k = true := by
          rcases strLt_trichotomy k k' (Ne.symm heq) with h1 | h2
          · exact absurd h1 hnlt
          · exact h2
        exact ⟨krmAllGt_insert hgt hs.1, insertKrmSorted_sorted hs.2 hnone⟩

theorem insertKrmSorted_get_self {k : String} {v : KrmValue} :
    ∀ (fs : KrmFields), fs.get k = none → (insertKrmSorted k v fs).get k = some v
  | .nil, _ => by simp [insertKrmSorted, KrmFields.get]
  | .cons k' v' rest, hnone => by
    simp only [KrmFields.get] at hnone
    by_cases heq : k' = k
    · simp [heq] at hnone
    · simp only [heq, ite_false] at hnone
      simp only [insertKrmSorted]
      split
      · simp [KrmFields.get]
      · simp only [KrmFields.get, heq, ite_false]
        exact insertKrmSorted_get_self rest hnone

theorem insertKrmSorted_get_ne {k q : String} {v : KrmValue} (hq : q ≠ k) :
    ∀ (fs : KrmFields), (insertKrmSorted k v fs).get q = fs.get q
  | .nil => by simp [insertKrmSorted, KrmFields.get, Ne.symm hq]
  | .cons k' v' rest => by
    simp only [insertKrmSorted]
    split
    · simp [KrmFields.get, Ne.symm hq]
    · simp only [KrmFields.get]
      split
      · rfl
      · exact insertKrmSorted_get_ne hq rest

theorem krmFieldsSorted_ext : ∀ (a b : KrmFields),
    krmFieldsSorted a → krmFieldsSorted b → (∀ k, a.get k = b.get k) → a = b
  | .nil, .nil, _, _, _ => rfl
  | .nil, .cons k _ _, _, _, hget => by have h := hget k; simp [KrmFields.get] at h
  | .cons k _ _, .nil, _, _, hget => by have h := hget k; simp [KrmFields.get] at h
  | .cons ka va ra, .cons kb vb rb, hsa, hsb, hget => by
    have hkab : ka = kb := by
      by_cases heq : ka = kb
      · exact heq
      · exfalso
        rcases strLt_trichotomy ka kb heq with hlt | hgt
        · have hall : krmAllGt ka (.cons kb vb rb) := ⟨hlt, krmAllGt_trans hlt hsb.1⟩
          have hnone := krmAllGt_get_none hall
          have h := hget ka
          rw [hnone] at h
          simp [KrmFields.get] at h
        · have hall : krmAllGt kb (.cons ka va ra) := ⟨hgt, krmAllGt_trans hgt hsa.1⟩
          have hnone := krmAllGt_get_none hall
          have h := hget kb
          rw [hnone] at h
          simp [KrmFields.get] at h
    subst hkab
    have hvab : va = vb := by
      have h := hget ka
      simp [KrmFields.get] at h
      exact h
    subst hvab
    have hrab : ra = rb := krmFieldsSorted_ext ra rb hsa.2 hsb.2 (fun q => by
      by_cases hq : q = ka
      · subst hq; rw [krmAllGt_get_none hsa.1, krmAllGt_get_none hsb.1]
      · have h := hget q
        simp only [KrmFields.get, Ne.symm hq, ite_false] at h
        exact h)
    rw [hrab]

theorem canonKrmFields_props : ∀ (fs : KrmFields),
    fs.keysDistinct = true →
    krmFieldsSorted (canonKrmFields fs) ∧
    ∀ k, (canonKrmFields fs).get k = (fs.get k).map canonKrm
  | .nil, _ => ⟨trivial, fun _ => rfl⟩
  | .cons k v rest, hd => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true] at hd
    obtain ⟨ihSort, ihGet⟩ := canonKrmFields_props rest hd.2
    have hnoneRest : rest.get k = none := by
      cases hg : rest.get k with
      | none => rfl
      | some _ => rw [hg] at hd; simp at hd
    have hnoneCanon : (canonKrmFields rest).get k = none := by
      rw [ihGet k, hnoneRest]; rfl
    refine ⟨insertKrmSorted_sorted ihSort hnoneCanon, ?_⟩
    intro q
    simp only [canonKrmFields, KrmFields.get]
    by_cases hq : k = q
    · subst hq
      simp only [ite_true, Option.map_some]
      exact insertKrmSorted_get_self (canonKrmFields rest) hnoneCanon
    · simp only [hq, ite_false]
      rw [insertKrmSorted_get_ne (Ne.symm hq) (canonKrmFields rest), ihGet q]

mutual
  theorem canonKrm_eq_of_eqv : ∀ (a : KrmValue), a.unique = true →
      ∀ (b : KrmValue), b.unique = true → KrmValue.eqv a b = true → canonKrm a = canonKrm b
    | .null, _, .null, _, _ => rfl
    | .bool a, _, .bool b, _, h => by simp [KrmValue.eqv, beq_iff_eq] at h; subst h; rfl
    | .int a, _, .int b, _, h => by simp [KrmValue.eqv, beq_iff_eq] at h; subst h; rfl
    | .str a, _, .str b, _, h => by simp [KrmValue.eqv, beq_iff_eq] at h; subst h; rfl
    | .arr as, ha, .arr bs, hb, h => by
      simp only [KrmValue.unique] at ha hb
      simp only [KrmValue.eqv] at h
      simp only [canonKrm, canonKrmArray_eq_of_eqv as ha bs hb h]
    | .obj as, ha, .obj bs, hb, h => by
      simp only [KrmValue.unique, Bool.and_eq_true] at ha hb
      obtain ⟨hsa, hga⟩ := canonKrmFields_props as ha.1
      obtain ⟨hsb, hgb⟩ := canonKrmFields_props bs hb.1
      obtain ⟨hfwd, hbwd⟩ := krmObj_eqv_get_iff ha.1 hb.1 h
      simp only [canonKrm]
      apply congrArg KrmValue.obj
      apply krmFieldsSorted_ext (canonKrmFields as) (canonKrmFields bs) hsa hsb
      intro k
      rw [hga k, hgb k]
      cases hag : as.get k with
      | none =>
        cases hbg : bs.get k with
        | none => rfl
        | some w =>
          obtain ⟨v, hav, _⟩ := hbwd k w hbg
          rw [hag] at hav; cases hav
      | some v =>
        obtain ⟨w, hbg, hvw⟩ := hfwd k v hag
        rw [hbg]
        simp only [Option.map_some, Option.some.injEq]
        exact canonKrmFields_get_eq as ha.2 k v hag w (krmFields_unique_get bs k w hb.2 hbg) hvw
    | .null, _, .bool _, _, h => by simp [KrmValue.eqv] at h
    | .null, _, .int _, _, h => by simp [KrmValue.eqv] at h
    | .null, _, .str _, _, h => by simp [KrmValue.eqv] at h
    | .null, _, .arr _, _, h => by simp [KrmValue.eqv] at h
    | .null, _, .obj _, _, h => by simp [KrmValue.eqv] at h
    | .bool _, _, .null, _, h => by simp [KrmValue.eqv] at h
    | .bool _, _, .int _, _, h => by simp [KrmValue.eqv] at h
    | .bool _, _, .str _, _, h => by simp [KrmValue.eqv] at h
    | .bool _, _, .arr _, _, h => by simp [KrmValue.eqv] at h
    | .bool _, _, .obj _, _, h => by simp [KrmValue.eqv] at h
    | .int _, _, .null, _, h => by simp [KrmValue.eqv] at h
    | .int _, _, .bool _, _, h => by simp [KrmValue.eqv] at h
    | .int _, _, .str _, _, h => by simp [KrmValue.eqv] at h
    | .int _, _, .arr _, _, h => by simp [KrmValue.eqv] at h
    | .int _, _, .obj _, _, h => by simp [KrmValue.eqv] at h
    | .str _, _, .null, _, h => by simp [KrmValue.eqv] at h
    | .str _, _, .bool _, _, h => by simp [KrmValue.eqv] at h
    | .str _, _, .int _, _, h => by simp [KrmValue.eqv] at h
    | .str _, _, .arr _, _, h => by simp [KrmValue.eqv] at h
    | .str _, _, .obj _, _, h => by simp [KrmValue.eqv] at h
    | .arr _, _, .null, _, h => by simp [KrmValue.eqv] at h
    | .arr _, _, .bool _, _, h => by simp [KrmValue.eqv] at h
    | .arr _, _, .int _, _, h => by simp [KrmValue.eqv] at h
    | .arr _, _, .str _, _, h => by simp [KrmValue.eqv] at h
    | .arr _, _, .obj _, _, h => by simp [KrmValue.eqv] at h
    | .obj _, _, .null, _, h => by simp [KrmValue.eqv] at h
    | .obj _, _, .bool _, _, h => by simp [KrmValue.eqv] at h
    | .obj _, _, .int _, _, h => by simp [KrmValue.eqv] at h
    | .obj _, _, .str _, _, h => by simp [KrmValue.eqv] at h
    | .obj _, _, .arr _, _, h => by simp [KrmValue.eqv] at h

  theorem canonKrmArray_eq_of_eqv : ∀ (as : KrmArray), as.unique = true →
      ∀ (bs : KrmArray), bs.unique = true → KrmArray.eqv as bs = true →
      canonKrmArray as = canonKrmArray bs
    | .nil, _, .nil, _, _ => rfl
    | .nil, _, .cons _ _, _, h => by simp [KrmArray.eqv] at h
    | .cons _ _, _, .nil, _, h => by simp [KrmArray.eqv] at h
    | .cons a as, ha, .cons b bs, hb, h => by
      simp only [KrmArray.unique, Bool.and_eq_true] at ha hb
      simp only [KrmArray.eqv, Bool.and_eq_true] at h
      simp only [canonKrmArray, canonKrm_eq_of_eqv a ha.1 b hb.1 h.1,
        canonKrmArray_eq_of_eqv as ha.2 bs hb.2 h.2]

  theorem canonKrmFields_get_eq : ∀ (fs : KrmFields), KrmFields.unique fs = true →
      ∀ k v, fs.get k = some v → ∀ w, w.unique = true → KrmValue.eqv v w = true →
      canonKrm v = canonKrm w
    | .nil, _, _, _, hg, _, _, _ => by simp [KrmFields.get] at hg
    | .cons k' v' rest, hu, k, v, hg, w, hw, hvw => by
      simp only [KrmFields.unique, Bool.and_eq_true] at hu
      simp only [KrmFields.get] at hg
      split at hg
      · cases hg; exact canonKrm_eq_of_eqv v' hu.1 w hw hvw
      · exact canonKrmFields_get_eq rest hu.2 k v hg w hw hvw
end

/-! ### Part 4: Decimal positive integer round-trip (`parsePosIntStr` ↔ `posIntToStr`) -/

theorem toList_pushChars : ∀ (cur : String) (cs : List Char),
    (pushChars cur cs).toList = cur.toList ++ cs
  | cur, [] => by simp [pushChars]
  | cur, c :: cs => by
    simp only [pushChars, toList_pushChars (cur.push c) cs, String.toList_push, List.append_assoc,
      List.singleton_append]

theorem toList_charsToStr (cs : List Char) : (charsToStr cs).toList = cs := by
  simp [charsToStr, toList_pushChars]

theorem charsToStr_toList (s : String) : charsToStr s.toList = s :=
  String.ext (toList_charsToStr s.toList)

theorem charToDigit_digitChar (d : Nat) (hd : d < 10) :
    charToDigit (digitChar d) = some d := by
  match d with
  | 0 => rfl | 1 => rfl | 2 => rfl | 3 => rfl | 4 => rfl
  | 5 => rfl | 6 => rfl | 7 => rfl | 8 => rfl | 9 => rfl
  | _ + 10 => omega

theorem digitChar_of_charToDigit {c : Char} {d : Nat}
    (h : charToDigit c = some d) : d < 10 ∧ digitChar d = c := by
  rw [charToDigit_eq] at h
  split at h
  · rename_i hr
    simp only [decide_eq_true_eq] at hr
    cases h
    refine ⟨by omega, ?_⟩
    apply char_eq_of_toNat_eq
    have hd : c.toNat - 48 < 10 := by omega
    have hcd := charToDigit_digitChar (c.toNat - 48) hd
    rw [charToDigit_eq] at hcd
    split at hcd
    · rename_i hr2
      simp only [decide_eq_true_eq] at hr2
      have heq := Option.some.inj hcd
      omega
    · cases hcd
  · cases h

theorem parseDigitsAux_append_one : ∀ (cs : List Char) (acc k : Nat) (x : Char) (dx : Nat),
    parseDigitsAux cs acc = some k → charToDigit x = some dx →
    parseDigitsAux (cs ++ [x]) acc = some (k * 10 + dx)
  | [], acc, k, x, dx, hp, hx => by
    simp only [parseDigitsAux, Option.some.injEq] at hp
    subst hp
    simp [parseDigitsAux, hx]
  | c :: cs, acc, k, x, dx, hp, hx => by
    simp only [parseDigitsAux] at hp
    cases hc : charToDigit c with
    | none => rw [hc] at hp; cases hp
    | some d =>
      rw [hc] at hp
      simp only [List.cons_append, parseDigitsAux, hc]
      exact parseDigitsAux_append_one cs (acc * 10 + d) k x dx hp hx

theorem natToDecCharsAux_parse : ∀ (fuel n : Nat) (acc : List Char),
    1 ≤ n → n < 10 ^ fuel →
    ∃ c cs, natToDecCharsAux fuel n acc = c :: (cs ++ acc) ∧
      ∃ d, charToDigit c = some d ∧ d ≠ 0 ∧ parseDigitsAux cs d = some n
  | 0, n, _, h1, hlt => by simp at hlt; omega
  | fuel + 1, n, acc, h1, hlt => by
    simp only [natToDecCharsAux]
    by_cases h10 : n < 10
    · simp only [h10, ite_true]
      have hmod : n % 10 = n := by omega
      refine ⟨digitChar (n % 10), [], rfl, n, ?_, by omega, rfl⟩
      rw [hmod]
      exact charToDigit_digitChar n h10
    · simp only [h10, ite_false]
      have hdiv1 : 1 ≤ n / 10 := by omega
      have hdivLt : n / 10 < 10 ^ fuel := by
        rw [Nat.pow_succ] at hlt
        omega
      obtain ⟨c, cs, hch, d, hcd, hdne, hp⟩ :=
        natToDecCharsAux_parse fuel (n / 10) (digitChar (n % 10) :: acc) hdiv1 hdivLt
      refine ⟨c, cs ++ [digitChar (n % 10)], ?_, d, hcd, hdne, ?_⟩
      · rw [hch, List.append_assoc, List.singleton_append]
      · have hdig := charToDigit_digitChar (n % 10) (by omega)
        have hparse := parseDigitsAux_append_one cs d (n / 10) (digitChar (n % 10)) (n % 10) hp hdig
        have hre : (n / 10) * 10 + n % 10 = n := by omega
        rw [hre] at hparse
        exact hparse

theorem parsePosIntStr_posIntToStr (r : Int)
    (hlo : 1 ≤ r) (hhi : r ≤ Nayutar.OrderedSet.maxInt64) :
    parsePosIntStr (posIntToStr r) = some r := by
  have hn1 : 1 ≤ r.toNat := by omega
  have hmax : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
  have hnlt : r.toNat < 10 ^ 20 := by
    have hpow : (10 : Nat) ^ 20 = 100000000000000000000 := by decide
    omega
  obtain ⟨c, cs, hch, d, hcd, hdne, hp⟩ := natToDecCharsAux_parse 20 r.toNat [] hn1 hnlt
  rw [List.append_nil] at hch
  unfold parsePosIntStr posIntToStr natToDecStr
  rw [toList_charsToStr, hch]
  dsimp only
  rw [hcd]
  dsimp only
  have hd0 : (d == 0) = false := by
    cases h0 : (d == 0) with
    | false => rfl
    | true => exact absurd (beq_iff_eq.mp h0) hdne
  have hof : Int.ofNat r.toNat = r := by
    cases r with
    | ofNat n => rfl
    | negSucc n => omega
  have hin : decide (1 ≤ r ∧ r ≤ Nayutar.OrderedSet.maxInt64) = true :=
    decide_eq_true_eq.mpr ⟨hlo, hhi⟩
  rw [hd0, hp]
  dsimp only
  rw [hof, hin]
  rfl

theorem parseDigitsAux_ge : ∀ (cs : List Char) (acc k : Nat),
    parseDigitsAux cs acc = some k → acc * 10 ^ cs.length ≤ k
  | [], acc, k, h => by
    simp only [parseDigitsAux, Option.some.injEq] at h
    subst h; simp
  | c :: cs, acc, k, h => by
    simp only [parseDigitsAux] at h
    cases hc : charToDigit c with
    | none => rw [hc] at h; cases h
    | some d =>
      rw [hc] at h
      have ih := parseDigitsAux_ge cs (acc * 10 + d) k h
      simp only [List.length_cons, Nat.pow_succ]
      have hle : acc * (10 ^ cs.length * 10) ≤ (acc * 10 + d) * 10 ^ cs.length := by
        have h1 : acc * (10 ^ cs.length * 10) = (acc * 10) * 10 ^ cs.length := by
          rw [Nat.mul_comm (10 ^ cs.length) 10, Nat.mul_assoc]
        rw [h1]
        exact Nat.mul_le_mul_right (10 ^ cs.length) (Nat.le_add_right (acc * 10) d)
      exact Nat.le_trans hle ih

theorem parseDigitsAux_eq_natToDecCharsAux :
    ∀ (cs : List Char) (fuel acc k : Nat) (tail : List Char),
    1 ≤ acc →
    cs.length < fuel →
    parseDigitsAux cs acc = some k →
    natToDecCharsAux fuel k tail = natToDecCharsAux (fuel - cs.length) acc (cs ++ tail)
  | [], fuel, acc, k, tail, _, _, h => by
    simp only [parseDigitsAux, Option.some.injEq] at h
    subst h
    simp
  | x :: xs, fuel, acc, k, tail, hacc, hlen, h => by
    simp only [parseDigitsAux] at h
    cases hx : charToDigit x with
    | none => rw [hx] at h; cases h
    | some d =>
      rw [hx] at h
      obtain ⟨hdlt, hdx⟩ := digitChar_of_charToDigit hx
      have hlen' : xs.length < fuel := by simp only [List.length_cons] at hlen; omega
      have hih := parseDigitsAux_eq_natToDecCharsAux xs fuel (acc * 10 + d) k tail (by omega) hlen' h
      rw [hih]
      have hsub : fuel - xs.length = (fuel - (x :: xs).length) + 1 := by
        simp only [List.length_cons]; omega
      rw [hsub]
      simp only [natToDecCharsAux]
      have hge10 : ¬ (acc * 10 + d < 10) := by omega
      have hmod : (acc * 10 + d) % 10 = d := by omega
      have hdiv : (acc * 10 + d) / 10 = acc := by omega
      simp only [hge10, ite_false, hmod, hdiv, hdx, List.cons_append]

theorem pow10_ge_of_ge_19 : ∀ (m : Nat), 19 ≤ m → 10 ^ 19 ≤ 10 ^ m := by
  intro m hm
  exact Nat.pow_le_pow_right (by omega) hm

theorem posIntToStr_of_parsePosIntStr {s : String} {i : Int}
    (h : parsePosIntStr s = some i) :
    posIntToStr i = s ∧ 1 ≤ i ∧ i ≤ Nayutar.OrderedSet.maxInt64 := by
  unfold parsePosIntStr at h
  cases hsl : s.toList with
  | nil => rw [hsl] at h; cases h
  | cons c cs =>
    rw [hsl] at h
    dsimp only at h
    cases hc : charToDigit c with
    | none => rw [hc] at h; cases h
    | some d =>
      rw [hc] at h
      dsimp only at h
      split at h
      · cases h
      · rename_i hd0
        have hd1 : 1 ≤ d := by
          cases hd : d with
          | zero => subst hd; simp at hd0
          | succ _ => omega
        obtain ⟨hdlt, hdc⟩ := digitChar_of_charToDigit hc
        cases hp : parseDigitsAux cs d with
        | none => rw [hp] at h; cases h
        | some n =>
          rw [hp] at h
          dsimp only at h
          split at h
          · rename_i hrange
            simp only [decide_eq_true_eq] at hrange
            cases h
            refine ⟨?_, hrange.1, hrange.2⟩
            have hge := parseDigitsAux_ge cs d n hp
            have hmax : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
            have hnlt19 : n < 10 ^ 19 := by
              have hpow : (10 : Nat) ^ 19 = 10000000000000000000 := by decide
              have hle : n ≤ 9223372036854775807 := by
                have h2 := hrange.2
                simp only [Int.ofNat_eq_natCast, hmax] at h2
                omega
              omega
            have hlen19 : cs.length < 19 := by
              rcases Nat.lt_or_ge cs.length 19 with hlt | hge19
              · exact hlt
              · exfalso
                have h1 : 10 ^ 19 ≤ 10 ^ cs.length := pow10_ge_of_ge_19 cs.length hge19
                have h2 : 10 ^ cs.length ≤ d * 10 ^ cs.length := by
                  have := Nat.mul_le_mul_right (10 ^ cs.length) hd1
                  simpa using this
                omega
            have hlen20 : cs.length < 20 := by omega
            have hdec := parseDigitsAux_eq_natToDecCharsAux cs 20 d n [] hd1 hlen20 hp
            rw [List.append_nil] at hdec
            have hsub : 20 - cs.length = (19 - cs.length) + 1 := by omega
            have hrhs : natToDecCharsAux (20 - cs.length) d cs = digitChar (d % 10) :: cs := by
              rw [hsub]; simp only [natToDecCharsAux, hdlt, ite_true]
            rw [hrhs] at hdec
            have hmod : d % 10 = d := by omega
            rw [hmod, hdc] at hdec
            unfold posIntToStr natToDecStr
            have htonat : (Int.ofNat n).toNat = n := rfl
            rw [htonat, hdec, ← hsl, charsToStr_toList]
          · cases h

/-! ### Part 4b: Pure RFC 3629 UTF-8 and RFC 4648 Base64 bijections -/

theorem char_toNat_valid (c : Char) :
    c.toNat < 0xD800 ∨ (0xE000 ≤ c.toNat ∧ c.toNat ≤ 0x10FFFF) := by
  have hv := c.valid
  unfold UInt32.isValidChar Nat.isValidChar at hv
  change c.toNat < 0xd800 ∨ 0xdfff < c.toNat ∧ c.toNat < 0x110000 at hv
  omega

theorem char_toNat_ofNat {n : Nat}
    (h : n < 0xD800 ∨ (0xE000 ≤ n ∧ n ≤ 0x10FFFF)) :
    (Char.ofNat n).toNat = n := by
  have hv : Nat.isValidChar n := by unfold Nat.isValidChar; omega
  simp [Char.ofNat, Char.ofNatAux, Char.toNat, hv]

theorem char_ofNat_toNat (c : Char) : Char.ofNat c.toNat = c :=
  char_eq_of_toNat_eq (char_toNat_ofNat (char_toNat_valid c))

theorem b64Char_toNat {n : Nat} (hn : n < 64) :
    (n < 26 → (b64Char n).toNat = 65 + n) ∧
    (26 ≤ n → n < 52 → (b64Char n).toNat = 97 + (n - 26)) ∧
    (52 ≤ n → n < 62 → (b64Char n).toNat = 48 + (n - 52)) ∧
    (n = 62 → (b64Char n).toNat = 43) ∧
    (n = 63 → (b64Char n).toNat = 47) := by
  refine ⟨?_, ?_, ?_, ?_, ?_⟩
  · intro h1
    unfold b64Char
    simp only [h1, ite_true]
    exact char_toNat_ofNat (Or.inl (by omega))
  · intro h1 h2
    unfold b64Char
    have hn1 : ¬ (n < 26) := by omega
    simp only [hn1, h2, ite_false, ite_true]
    exact char_toNat_ofNat (Or.inl (by omega))
  · intro h1 h2
    unfold b64Char
    have hn1 : ¬ (n < 26) := by omega
    have hn2 : ¬ (n < 52) := by omega
    simp only [hn1, hn2, h2, ite_false, ite_true]
    exact char_toNat_ofNat (Or.inl (by omega))
  · intro h1; subst h1; rfl
  · intro h1; subst h1; rfl

theorem b64Char_ne_eq {n : Nat} (hn : n < 64) : b64Char n ≠ '=' := by
  intro heq
  have htn : (b64Char n).toNat = 61 := by rw [heq]; rfl
  obtain ⟨h1, h2, h3, h4, h5⟩ := b64Char_toNat hn
  by_cases c1 : n < 26
  · have := h1 c1; omega
  · by_cases c2 : n < 52
    · have := h2 (by omega) c2; omega
    · by_cases c3 : n < 62
      · have := h3 (by omega) c3; omega
      · by_cases c4 : n = 62
        · have := h4 c4; omega
        · have := h5 (by omega); omega

theorem b64Val_b64Char {n : Nat} (hn : n < 64) : b64Val (b64Char n) = some n := by
  obtain ⟨h1, h2, h3, h4, h5⟩ := b64Char_toNat hn
  by_cases c1 : n < 26
  · have htn := h1 c1
    rw [b64Val_eq, htn]
    have hcond : decide (65 ≤ 65 + n ∧ 65 + n ≤ 90) = true := decide_eq_true_eq.mpr (by omega)
    rw [hcond]
    simp only [ite_true, Option.some.injEq]
    omega
  · by_cases c2 : n < 52
    · have htn := h2 (by omega) c2
      rw [b64Val_eq, htn]
      have hnot1 : decide (65 ≤ 97 + (n - 26) ∧ 97 + (n - 26) ≤ 90) = false :=
        decide_eq_false (by omega)
      have hcond2 : decide (97 ≤ 97 + (n - 26) ∧ 97 + (n - 26) ≤ 122) = true :=
        decide_eq_true_eq.mpr (by omega)
      rw [hnot1, hcond2]
      simp only [Bool.false_eq_true, ite_false, ite_true, Option.some.injEq]
      omega
    · by_cases c3 : n < 62
      · have htn := h3 (by omega) c3
        rw [b64Val_eq, htn]
        have hnot1 : decide (65 ≤ 48 + (n - 52) ∧ 48 + (n - 52) ≤ 90) = false :=
          decide_eq_false (by omega)
        have hnot2 : decide (97 ≤ 48 + (n - 52) ∧ 48 + (n - 52) ≤ 122) = false :=
          decide_eq_false (by omega)
        have hcond3 : decide (48 ≤ 48 + (n - 52) ∧ 48 + (n - 52) ≤ 57) = true :=
          decide_eq_true_eq.mpr (by omega)
        rw [hnot1, hnot2, hcond3]
        simp only [Bool.false_eq_true, ite_false, ite_true, Option.some.injEq]
        omega
      · by_cases c4 : n = 62
        · subst c4; rfl
        · have c5 : n = 63 := by omega
          subst c5; rfl

theorem b64Char_of_b64Val {c : Char} {n : Nat} (h : b64Val c = some n) :
    n < 64 ∧ b64Char n = c := by
  rw [b64Val_eq] at h
  split at h
  · rename_i hr
    simp only [decide_eq_true_eq] at hr
    cases h
    refine ⟨by omega, char_eq_of_toNat_eq ?_⟩
    have htn := (b64Char_toNat (n := c.toNat - 65) (by omega)).1 (by omega)
    omega
  · split at h
    · rename_i hr
      simp only [decide_eq_true_eq] at hr
      cases h
      refine ⟨by omega, char_eq_of_toNat_eq ?_⟩
      have htn := (b64Char_toNat (n := c.toNat - 97 + 26) (by omega)).2.1 (by omega) (by omega)
      omega
    · split at h
      · rename_i hr
        simp only [decide_eq_true_eq] at hr
        cases h
        refine ⟨by omega, char_eq_of_toNat_eq ?_⟩
        have htn := (b64Char_toNat (n := c.toNat - 48 + 52) (by omega)).2.2.1 (by omega) (by omega)
        omega
      · split at h
        · rename_i hplus
          have hc : c = '+' := beq_iff_eq.mp hplus
          cases h; subst hc; exact ⟨by omega, rfl⟩
        · split at h
          · rename_i hslash
            have hc : c = '/' := beq_iff_eq.mp hslash
            cases h; subst hc; exact ⟨by omega, rfl⟩
          · cases h

theorem b64DecodeChars_pad1 {c0 c1 c2 : Char} (h2 : c2 ≠ '=') :
    b64DecodeChars [c0, c1, c2, '='] =
      match b64Val c0, b64Val c1, b64Val c2 with
      | some v0, some v1, some v2 =>
        if v2 % 4 == 0 then some [v0 * 4 + v1 / 16, (v1 % 16) * 16 + v2 / 4] else none
      | _, _, _ => none := by
  simp [b64DecodeChars]
  cases b64Val c0 <;> cases b64Val c1 <;> cases b64Val c2 <;> rfl

theorem b64DecodeChars_four {c0 c1 c2 c3 : Char} {rest : List Char} (h3 : c3 ≠ '=') :
    b64DecodeChars (c0 :: c1 :: c2 :: c3 :: rest) =
      match b64Val c0, b64Val c1, b64Val c2, b64Val c3 with
      | some v0, some v1, some v2, some v3 =>
        match b64DecodeChars rest with
        | some tl =>
          some ((v0 * 4 + v1 / 16) :: ((v1 % 16) * 16 + v2 / 4) :: ((v2 % 4) * 64 + v3) :: tl)
        | none => none
      | _, _, _, _ => none := by
  cases rest with
  | nil =>
    simp [b64DecodeChars, h3]
    cases b64Val c0 <;> cases b64Val c1 <;> cases b64Val c2 <;> cases b64Val c3 <;> rfl
  | cons a as =>
    simp [b64DecodeChars]
    cases b64Val c0 <;> cases b64Val c1 <;> cases b64Val c2 <;> cases b64Val c3 <;>
      cases b64DecodeChars (a :: as) <;> rfl

theorem b64DecodeChars_b64EncodeBytes : ∀ (bs : List Nat),
    (∀ b ∈ bs, b < 256) → b64DecodeChars (b64EncodeBytes bs) = some bs
  | [], _ => rfl
  | [b0], hb => by
    have hb0 : b0 < 256 := hb b0 List.mem_cons_self
    simp only [b64EncodeBytes, b64DecodeChars,
      b64Val_b64Char (n := b0 / 4) (by omega),
      b64Val_b64Char (n := (b0 % 4) * 16) (by omega)]
    have hmod : ((b0 % 4) * 16) % 16 = 0 := by omega
    have hre : b0 / 4 * 4 + (b0 % 4) * 16 / 16 = b0 := by omega
    rw [hmod, hre]; rfl
  | [b0, b1], hb => by
    have hb0 : b0 < 256 := hb b0 List.mem_cons_self
    have hb1 : b1 < 256 := hb b1 (List.mem_cons_of_mem _ List.mem_cons_self)
    simp only [b64EncodeBytes]
    rw [b64DecodeChars_pad1 (b64Char_ne_eq (n := (b1 % 16) * 4) (by omega))]
    rw [b64Val_b64Char (n := b0 / 4) (by omega),
      b64Val_b64Char (n := (b0 % 4) * 16 + b1 / 16) (by omega),
      b64Val_b64Char (n := (b1 % 16) * 4) (by omega)]
    have hmod : ((b1 % 16) * 4) % 4 = 0 := by omega
    have hre0 : b0 / 4 * 4 + ((b0 % 4) * 16 + b1 / 16) / 16 = b0 := by omega
    have hre1 : ((b0 % 4) * 16 + b1 / 16) % 16 * 16 + (b1 % 16) * 4 / 4 = b1 := by omega
    dsimp only; rw [hmod, hre0, hre1]; rfl
  | b0 :: b1 :: b2 :: rest, hb => by
    have hb0 : b0 < 256 := hb b0 List.mem_cons_self
    have hb1 : b1 < 256 := hb b1 (List.mem_cons_of_mem _ List.mem_cons_self)
    have hb2 : b2 < 256 := hb b2 (List.mem_cons_of_mem _ (List.mem_cons_of_mem _ List.mem_cons_self))
    have hrest : ∀ b ∈ rest, b < 256 := fun b hmem =>
      hb b (List.mem_cons_of_mem _ (List.mem_cons_of_mem _ (List.mem_cons_of_mem _ hmem)))
    simp only [b64EncodeBytes]
    rw [b64DecodeChars_four (b64Char_ne_eq (n := b2 % 64) (by omega))]
    rw [b64Val_b64Char (n := b0 / 4) (by omega),
      b64Val_b64Char (n := (b0 % 4) * 16 + b1 / 16) (by omega),
      b64Val_b64Char (n := (b1 % 16) * 4 + b2 / 64) (by omega),
      b64Val_b64Char (n := b2 % 64) (by omega),
      b64DecodeChars_b64EncodeBytes rest hrest]
    have hre0 : b0 / 4 * 4 + ((b0 % 4) * 16 + b1 / 16) / 16 = b0 := by omega
    have hre1 : ((b0 % 4) * 16 + b1 / 16) % 16 * 16 + ((b1 % 16) * 4 + b2 / 64) / 4 = b1 := by omega
    have hre2 : ((b1 % 16) * 4 + b2 / 64) % 4 * 64 + b2 % 64 = b2 := by omega
    dsimp only; rw [hre0, hre1, hre2]

theorem b64EncodeBytes_of_b64DecodeChars : ∀ (cs : List Char) (bs : List Nat),
    b64DecodeChars cs = some bs → b64EncodeBytes bs = cs
  | [], bs, h => by simp [b64DecodeChars] at h; subst h; rfl
  | [_], _, h => by simp [b64DecodeChars] at h
  | [_, _], _, h => by simp [b64DecodeChars] at h
  | [_, _, _], _, h => by simp [b64DecodeChars] at h
  | c0 :: c1 :: c2 :: c3 :: rest, bs, h => by
    cases rest with
    | nil =>
      by_cases h3 : c3 = '='
      · subst h3
        by_cases h2 : c2 = '='
        · subst h2
          simp only [b64DecodeChars] at h
          cases hv0 : b64Val c0 with
          | none => rw [hv0] at h; cases h
          | some v0 =>
            cases hv1 : b64Val c1 with
            | none => rw [hv0, hv1] at h; cases h
            | some v1 =>
              rw [hv0, hv1] at h
              dsimp only at h
              split at h
              · rename_i hmod
                have hmod' : v1 % 16 = 0 := beq_iff_eq.mp hmod
                cases h
                obtain ⟨hl0, hc0⟩ := b64Char_of_b64Val hv0
                obtain ⟨hl1, hc1⟩ := b64Char_of_b64Val hv1
                have hd0 : (v0 * 4 + v1 / 16) / 4 = v0 := by omega
                have hm0 : (v0 * 4 + v1 / 16) % 4 * 16 = v1 := by omega
                simp only [b64EncodeBytes, hd0, hm0, hc0, hc1]
              · cases h
        · rw [b64DecodeChars_pad1 h2] at h
          cases hv0 : b64Val c0 with
          | none => rw [hv0] at h; cases h
          | some v0 =>
            cases hv1 : b64Val c1 with
            | none => rw [hv0, hv1] at h; cases h
            | some v1 =>
              cases hv2 : b64Val c2 with
              | none => rw [hv0, hv1, hv2] at h; cases h
              | some v2 =>
                rw [hv0, hv1, hv2] at h
                dsimp only at h
                split at h
                · rename_i hmod
                  have hmod' : v2 % 4 = 0 := beq_iff_eq.mp hmod
                  cases h
                  obtain ⟨hl0, hc0⟩ := b64Char_of_b64Val hv0
                  obtain ⟨hl1, hc1⟩ := b64Char_of_b64Val hv1
                  obtain ⟨hl2, hc2⟩ := b64Char_of_b64Val hv2
                  have hd0 : (v0 * 4 + v1 / 16) / 4 = v0 := by omega
                  have hd1 : (v0 * 4 + v1 / 16) % 4 * 16 + ((v1 % 16) * 16 + v2 / 4) / 16 = v1 := by omega
                  have hd2 : ((v1 % 16) * 16 + v2 / 4) % 16 * 4 = v2 := by omega
                  simp only [b64EncodeBytes, hd0, hd1, hd2, hc0, hc1, hc2]
                · cases h
      · rw [b64DecodeChars_four h3] at h
        cases hv0 : b64Val c0 with
        | none => rw [hv0] at h; cases h
        | some v0 =>
          cases hv1 : b64Val c1 with
          | none => rw [hv0, hv1] at h; cases h
          | some v1 =>
            cases hv2 : b64Val c2 with
            | none => rw [hv0, hv1, hv2] at h; cases h
            | some v2 =>
              cases hv3 : b64Val c3 with
              | none => rw [hv0, hv1, hv2, hv3] at h; cases h
              | some v3 =>
                rw [hv0, hv1, hv2, hv3] at h
                simp only [b64DecodeChars] at h
                cases h
                obtain ⟨hl0, hc0⟩ := b64Char_of_b64Val hv0
                obtain ⟨hl1, hc1⟩ := b64Char_of_b64Val hv1
                obtain ⟨hl2, hc2⟩ := b64Char_of_b64Val hv2
                obtain ⟨hl3, hc3⟩ := b64Char_of_b64Val hv3
                have hd0 : (v0 * 4 + v1 / 16) / 4 = v0 := by omega
                have hd1 : (v0 * 4 + v1 / 16) % 4 * 16 + ((v1 % 16) * 16 + v2 / 4) / 16 = v1 := by omega
                have hd2 : ((v1 % 16) * 16 + v2 / 4) % 16 * 4 + ((v2 % 4) * 64 + v3) / 64 = v2 := by omega
                have hd3 : ((v2 % 4) * 64 + v3) % 64 = v3 := by omega
                simp only [b64EncodeBytes, hd0, hd1, hd2, hd3, hc0, hc1, hc2, hc3]
    | cons c4 rest' =>
      simp only [b64DecodeChars] at h
      cases hv0 : b64Val c0 with
      | none => rw [hv0] at h; cases h
      | some v0 =>
        cases hv1 : b64Val c1 with
        | none => rw [hv0, hv1] at h; cases h
        | some v1 =>
          cases hv2 : b64Val c2 with
          | none => rw [hv0, hv1, hv2] at h; cases h
          | some v2 =>
            cases hv3 : b64Val c3 with
            | none => rw [hv0, hv1, hv2, hv3] at h; cases h
            | some v3 =>
              rw [hv0, hv1, hv2, hv3] at h
              dsimp only at h
              cases htl : b64DecodeChars (c4 :: rest') with
              | none => rw [htl] at h; cases h
              | some tl =>
                rw [htl] at h
                cases h
                obtain ⟨hl0, hc0⟩ := b64Char_of_b64Val hv0
                obtain ⟨hl1, hc1⟩ := b64Char_of_b64Val hv1
                obtain ⟨hl2, hc2⟩ := b64Char_of_b64Val hv2
                obtain ⟨hl3, hc3⟩ := b64Char_of_b64Val hv3
                have ih := b64EncodeBytes_of_b64DecodeChars (c4 :: rest') tl htl
                have hd0 : (v0 * 4 + v1 / 16) / 4 = v0 := by omega
                have hd1 : (v0 * 4 + v1 / 16) % 4 * 16 + ((v1 % 16) * 16 + v2 / 4) / 16 = v1 := by omega
                have hd2 : ((v1 % 16) * 16 + v2 / 4) % 16 * 4 + ((v2 % 4) * 64 + v3) / 64 = v2 := by omega
                have hd3 : ((v2 % 4) * 64 + v3) % 64 = v3 := by omega
                simp only [b64EncodeBytes, hd0, hd1, hd2, hd3, hc0, hc1, hc2, hc3, ih]

theorem utf8EncodeChar_bytes_lt (c : Char) :
    ∀ b ∈ utf8EncodeChar c, b < 256 := by
  have hv := char_toNat_valid c
  unfold utf8EncodeChar
  by_cases h1 : c.toNat ≤ 0x7F
  · simp only [h1, ite_true, List.mem_singleton]
    intro b hb; subst hb; omega
  · by_cases h2 : c.toNat ≤ 0x7FF
    · simp only [h1, h2, ite_false, ite_true, List.mem_cons, List.not_mem_nil, or_false]
      intro b hb; rcases hb with rfl | rfl <;> omega
    · by_cases h3 : c.toNat ≤ 0xFFFF
      · simp only [h1, h2, h3, ite_false, ite_true, List.mem_cons, List.not_mem_nil, or_false]
        intro b hb; rcases hb with rfl | rfl | rfl <;> omega
      · simp only [h1, h2, h3, ite_false, List.mem_cons, List.not_mem_nil, or_false]
        intro b hb; rcases hb with rfl | rfl | rfl | rfl <;> omega

theorem utf8EncodeChars_bytes_lt : ∀ (cs : List Char),
    ∀ b ∈ utf8EncodeChars cs, b < 256
  | [], _, hb => nomatch hb
  | c :: cs, b, hb => by
    simp only [utf8EncodeChars, List.mem_append] at hb
    rcases hb with h1 | h2
    · exact utf8EncodeChar_bytes_lt c b h1
    · exact utf8EncodeChars_bytes_lt cs b h2

theorem utf8DecodeChars_append_char (c : Char) (rest : List Nat) (tl : List Char)
    (htl : utf8DecodeChars rest = some tl) :
    utf8DecodeChars (utf8EncodeChar c ++ rest) = some (c :: tl) := by
  have hv := char_toNat_valid c
  unfold utf8EncodeChar
  by_cases h1 : c.toNat ≤ 0x7F
  · simp only [h1, ite_true, List.singleton_append]
    unfold utf8DecodeChars
    simp only [h1, ite_true, htl, char_ofNat_toNat]
  · by_cases h2 : c.toNat ≤ 0x7FF
    · simp only [h1, h2, ite_false, ite_true, List.cons_append, List.nil_append]
      unfold utf8DecodeChars
      have hb0_hi : ¬ (0xC0 + c.toNat / 64 ≤ 0x7F) := by omega
      have hb0_rng : decide (0xC2 ≤ 0xC0 + c.toNat / 64 ∧ 0xC0 + c.toNat / 64 ≤ 0xDF) = true :=
        decide_eq_true_eq.mpr (by omega)
      have hb1_cont : isUtf8Cont (0x80 + c.toNat % 64) = true := by
        unfold isUtf8Cont; exact decide_eq_true_eq.mpr (by omega)
      have hcp : (0xC0 + c.toNat / 64 - 0xC0) * 64 + (0x80 + c.toNat % 64 - 0x80) = c.toNat := by omega
      simp only [hb0_hi, ite_false, hb0_rng, ite_true, hb1_cont, hcp, htl, char_ofNat_toNat]
    · by_cases h3 : c.toNat ≤ 0xFFFF
      · simp only [h1, h2, h3, ite_false, ite_true, List.cons_append, List.nil_append]
        unfold utf8DecodeChars
        have hb0_1 : ¬ (0xE0 + c.toNat / 4096 ≤ 0x7F) := by omega
        have hb0_2 : decide (0xC2 ≤ 0xE0 + c.toNat / 4096 ∧ 0xE0 + c.toNat / 4096 ≤ 0xDF) = false :=
          decide_eq_false (by omega)
        have hb0_3 : decide (0xE0 ≤ 0xE0 + c.toNat / 4096 ∧ 0xE0 + c.toNat / 4096 ≤ 0xEF) = true :=
          decide_eq_true_eq.mpr (by omega)
        have hb1_c : isUtf8Cont (0x80 + (c.toNat / 64) % 64) = true := by
          unfold isUtf8Cont; exact decide_eq_true_eq.mpr (by omega)
        have hb2_c : isUtf8Cont (0x80 + c.toNat % 64) = true := by
          unfold isUtf8Cont; exact decide_eq_true_eq.mpr (by omega)
        have hcp :
            (0xE0 + c.toNat / 4096 - 0xE0) * 4096 +
            (0x80 + (c.toNat / 64) % 64 - 0x80) * 64 +
            (0x80 + c.toNat % 64 - 0x80) = c.toNat := by omega
        have hok : decide (0x800 ≤ c.toNat ∧ (c.toNat < 0xD800 ∨ 0xE000 ≤ c.toNat)) = true :=
          decide_eq_true_eq.mpr ⟨by omega, by omega⟩
        simp only [hb0_1, hb0_2, Bool.false_eq_true, ite_false, hb0_3, ite_true,
          hb1_c, hb2_c, Bool.and_self, hcp, hok, htl, char_ofNat_toNat]
      · simp only [h1, h2, h3, ite_false, List.cons_append, List.nil_append]
        unfold utf8DecodeChars
        have hb0_1 : ¬ (0xF0 + c.toNat / 262144 ≤ 0x7F) := by omega
        have hb0_2 : decide (0xC2 ≤ 0xF0 + c.toNat / 262144 ∧ 0xF0 + c.toNat / 262144 ≤ 0xDF) = false :=
          decide_eq_false (by omega)
        have hb0_3 : decide (0xE0 ≤ 0xF0 + c.toNat / 262144 ∧ 0xF0 + c.toNat / 262144 ≤ 0xEF) = false :=
          decide_eq_false (by omega)
        have hb0_4 : decide (0xF0 ≤ 0xF0 + c.toNat / 262144 ∧ 0xF0 + c.toNat / 262144 ≤ 0xF4) = true :=
          decide_eq_true_eq.mpr (by omega)
        have hb1_c : isUtf8Cont (0x80 + (c.toNat / 4096) % 64) = true := by
          unfold isUtf8Cont; exact decide_eq_true_eq.mpr (by omega)
        have hb2_c : isUtf8Cont (0x80 + (c.toNat / 64) % 64) = true := by
          unfold isUtf8Cont; exact decide_eq_true_eq.mpr (by omega)
        have hb3_c : isUtf8Cont (0x80 + c.toNat % 64) = true := by
          unfold isUtf8Cont; exact decide_eq_true_eq.mpr (by omega)
        have hcp :
            (0xF0 + c.toNat / 262144 - 0xF0) * 262144 +
            (0x80 + (c.toNat / 4096) % 64 - 0x80) * 4096 +
            (0x80 + (c.toNat / 64) % 64 - 0x80) * 64 +
            (0x80 + c.toNat % 64 - 0x80) = c.toNat := by omega
        have hok : decide (0x10000 ≤ c.toNat ∧ c.toNat ≤ 0x10FFFF) = true :=
          decide_eq_true_eq.mpr ⟨by omega, by omega⟩
        simp only [hb0_1, hb0_2, hb0_3, Bool.false_eq_true, ite_false, hb0_4, ite_true,
          hb1_c, hb2_c, hb3_c, Bool.and_self, hcp, hok, htl, char_ofNat_toNat]

theorem utf8DecodeChars_utf8EncodeChars : ∀ (cs : List Char),
    utf8DecodeChars (utf8EncodeChars cs) = some cs
  | [] => rfl
  | c :: cs => utf8DecodeChars_append_char c (utf8EncodeChars cs) cs (utf8DecodeChars_utf8EncodeChars cs)

theorem utf8EncodeChars_of_utf8DecodeChars : ∀ (bs : List Nat) (cs : List Char),
    utf8DecodeChars bs = some cs → utf8EncodeChars cs = bs
  | [], cs, h => by simp [utf8DecodeChars] at h; subst h; rfl
  | b0 :: rest, cs, h => by
    unfold utf8DecodeChars at h
    by_cases h1 : b0 ≤ 0x7F
    · simp only [h1, ite_true] at h
      cases htl : utf8DecodeChars rest with
      | none => rw [htl] at h; cases h
      | some tl =>
        rw [htl] at h; cases h
        have ih := utf8EncodeChars_of_utf8DecodeChars rest tl htl
        have htn := char_toNat_ofNat (n := b0) (Or.inl (by omega))
        simp [utf8EncodeChars, utf8EncodeChar, htn, h1, ih]
    · simp only [h1, ite_false] at h
      by_cases h2 : 0xC2 ≤ b0 ∧ b0 ≤ 0xDF
      · have h2t : decide (0xC2 ≤ b0 ∧ b0 ≤ 0xDF) = true := decide_eq_true_eq.mpr h2
        simp only [h2t, ite_true] at h
        cases rest with
        | nil => cases h
        | cons b1 tl =>
          dsimp only at h
          cases hc1 : isUtf8Cont b1 with
          | false => rw [hc1] at h; cases h
          | true =>
            rw [hc1] at h; simp only [ite_true] at h
            unfold isUtf8Cont at hc1
            have hb1 := decide_eq_true_eq.mp hc1
            cases hdec : utf8DecodeChars tl with
            | none => rw [hdec] at h; cases h
            | some cs' =>
              rw [hdec] at h; cases h
              have ih := utf8EncodeChars_of_utf8DecodeChars tl cs' hdec
              let cp := (b0 - 0xC0) * 64 + (b1 - 0x80)
              have htn : (Char.ofNat cp).toNat = cp := char_toNat_ofNat (Or.inl (by omega))
              have hn1 : ¬ (cp ≤ 0x7F) := by omega
              have hn2 : cp ≤ 0x7FF := by omega
              have hq0 : 0xC0 + cp / 64 = b0 := by omega
              have hq1 : 0x80 + cp % 64 = b1 := by omega
              change utf8EncodeChars (Char.ofNat cp :: cs') = b0 :: b1 :: tl
              simp only [utf8EncodeChars, utf8EncodeChar, htn, hn1, hn2, ite_false, ite_true,
                hq0, hq1, ih, List.cons_append, List.nil_append]
      · have h2f : decide (0xC2 ≤ b0 ∧ b0 ≤ 0xDF) = false := decide_eq_false h2
        simp only [h2f, Bool.false_eq_true, ite_false] at h
        by_cases h3 : 0xE0 ≤ b0 ∧ b0 ≤ 0xEF
        · have h3t : decide (0xE0 ≤ b0 ∧ b0 ≤ 0xEF) = true := decide_eq_true_eq.mpr h3
          simp only [h3t, ite_true] at h
          cases rest with
          | nil => cases h
          | cons b1 rest2 =>
            cases rest2 with
            | nil => cases h
            | cons b2 tl =>
              dsimp only at h
              split at h
              · rename_i hcont
                simp only [Bool.and_eq_true, isUtf8Cont, decide_eq_true_eq] at hcont
                split at h
                · rename_i hcpok
                  simp only [decide_eq_true_eq] at hcpok
                  cases hdec : utf8DecodeChars tl with
                  | none => rw [hdec] at h; cases h
                  | some cs' =>
                    rw [hdec] at h; cases h
                    have ih := utf8EncodeChars_of_utf8DecodeChars tl cs' hdec
                    let cp := (b0 - 0xE0) * 4096 + (b1 - 0x80) * 64 + (b2 - 0x80)
                    have htn : (Char.ofNat cp).toNat = cp := char_toNat_ofNat (by omega)
                    have hn1 : ¬ (cp ≤ 0x7F) := by omega
                    have hn2 : ¬ (cp ≤ 0x7FF) := by omega
                    have hn3 : cp ≤ 0xFFFF := by omega
                    have hq0 : 0xE0 + cp / 4096 = b0 := by omega
                    have hq1 : 0x80 + (cp / 64) % 64 = b1 := by omega
                    have hq2 : 0x80 + cp % 64 = b2 := by omega
                    change utf8EncodeChars (Char.ofNat cp :: cs') = b0 :: b1 :: b2 :: tl
                    simp only [utf8EncodeChars, utf8EncodeChar, htn, hn1, hn2, hn3, ite_false, ite_true,
                      hq0, hq1, hq2, ih, List.cons_append, List.nil_append]
                · cases h
              · cases h
        · have h3f : decide (0xE0 ≤ b0 ∧ b0 ≤ 0xEF) = false := decide_eq_false h3
          simp only [h3f, Bool.false_eq_true, ite_false] at h
          by_cases h4 : 0xF0 ≤ b0 ∧ b0 ≤ 0xF4
          · have h4t : decide (0xF0 ≤ b0 ∧ b0 ≤ 0xF4) = true := decide_eq_true_eq.mpr h4
            simp only [h4t, ite_true] at h
            cases rest with
            | nil => cases h
            | cons b1 rest2 =>
              cases rest2 with
              | nil => cases h
              | cons b2 rest3 =>
                cases rest3 with
                | nil => cases h
                | cons b3 tl =>
                  dsimp only at h
                  split at h
                  · rename_i hcont
                    simp only [Bool.and_eq_true, isUtf8Cont, decide_eq_true_eq] at hcont
                    split at h
                    · rename_i hcpok
                      simp only [decide_eq_true_eq] at hcpok
                      cases hdec : utf8DecodeChars tl with
                      | none => rw [hdec] at h; cases h
                      | some cs' =>
                        rw [hdec] at h; cases h
                        have ih := utf8EncodeChars_of_utf8DecodeChars tl cs' hdec
                        let cp := (b0 - 0xF0) * 262144 + (b1 - 0x80) * 4096 + (b2 - 0x80) * 64 + (b3 - 0x80)
                        have htn : (Char.ofNat cp).toNat = cp := char_toNat_ofNat (Or.inr (by omega))
                        have hn1 : ¬ (cp ≤ 0x7F) := by omega
                        have hn2 : ¬ (cp ≤ 0x7FF) := by omega
                        have hn3 : ¬ (cp ≤ 0xFFFF) := by omega
                        have hq0 : 0xF0 + cp / 262144 = b0 := by omega
                        have hq1 : 0x80 + (cp / 4096) % 64 = b1 := by omega
                        have hq2 : 0x80 + (cp / 64) % 64 = b2 := by omega
                        have hq3 : 0x80 + cp % 64 = b3 := by omega
                        change utf8EncodeChars (Char.ofNat cp :: cs') = b0 :: b1 :: b2 :: b3 :: tl
                        simp only [utf8EncodeChars, utf8EncodeChar, htn, hn1, hn2, hn3, ite_false,
                          hq0, hq1, hq2, hq3, ih, List.cons_append, List.nil_append]
                    · cases h
                  · cases h
          · have h4f : decide (0xF0 ≤ b0 ∧ b0 ≤ 0xF4) = false := decide_eq_false h4
            simp only [h4f, Bool.false_eq_true, ite_false] at h
            cases h

theorem secret_b64_rt_encode (s : String) :
    decodeStrictCanonicalBase64 (encodeCanonicalBase64 s) = some (utf8EncodeChars s.toList) ∧
    utf8DecodeChars (utf8EncodeChars s.toList) = some s.toList := by
  refine ⟨?_, utf8DecodeChars_utf8EncodeChars s.toList⟩
  unfold decodeStrictCanonicalBase64 encodeCanonicalBase64
  rw [toList_charsToStr]
  exact b64DecodeChars_b64EncodeBytes (utf8EncodeChars s.toList) (utf8EncodeChars_bytes_lt s.toList)

theorem secret_b64_rt_decode {s : String} {bs : List Nat} {cs : List Char}
    (hb : decodeStrictCanonicalBase64 s = some bs)
    (hu : utf8DecodeChars bs = some cs) :
    encodeCanonicalBase64 (charsToStr cs) = s := by
  unfold encodeCanonicalBase64
  rw [toList_charsToStr, utf8EncodeChars_of_utf8DecodeChars bs cs hu]
  unfold decodeStrictCanonicalBase64 at hb
  rw [b64EncodeBytes_of_b64DecodeChars s.toList bs hb, charsToStr_toList]

/-! ### Part 5: Sorted-list insertion sort and uniqueness -/

theorem pairwise_strLt_unique {α : Type} (key : α → String) :
    ∀ (xs ys : List α),
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt (key a) (key b) = true) →
    ys.Pairwise (fun a b => Nayutar.Netpol.strLt (key a) (key b) = true) →
    (∀ x, x ∈ xs ↔ x ∈ ys) →
    xs = ys
  | [], [], _, _, _ => rfl
  | [], y :: _, _, _, hmem => by
    have h := (hmem y).mpr List.mem_cons_self
    cases h
  | x :: _, [], _, _, hmem => by
    have h := (hmem x).mp List.mem_cons_self
    cases h
  | x :: xs, y :: ys, hpx, hpy, hmem => by
    simp only [List.pairwise_cons] at hpx hpy
    have hxy : x = y := by
      rcases List.mem_cons.mp ((hmem x).mp List.mem_cons_self) with rfl | hxys
      · rfl
      · rcases List.mem_cons.mp ((hmem y).mpr List.mem_cons_self) with rfl | hyxs
        · rfl
        · exfalso
          have h1 := hpx.1 y hyxs
          have h2 := hpy.1 x hxys
          have hf := strLt_asymm (key x) (key y) h1
          rw [h2] at hf
          cases hf
    subst hxy
    have htail : xs = ys := pairwise_strLt_unique key xs ys hpx.2 hpy.2 (fun z => by
      constructor
      · intro hzx
        rcases List.mem_cons.mp ((hmem z).mp (List.mem_cons_of_mem x hzx)) with rfl | hzy
        · exfalso
          have h1 := hpx.1 z hzx
          rw [strLt_irrefl] at h1
          cases h1
        · exact hzy
      · intro hzy
        rcases List.mem_cons.mp ((hmem z).mpr (List.mem_cons_of_mem x hzy)) with rfl | hzx
        · exfalso
          have h1 := hpy.1 z hzy
          rw [strLt_irrefl] at h1
          cases h1
        · exact hzx)
    rw [htail]

theorem pairwise_strLt_nodup_key {α : Type} (key : α → String) :
    ∀ {xs : List α},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt (key a) (key b) = true) →
    (xs.map key).Nodup
  | [], _ => List.Pairwise.nil
  | x :: xs, hp => by
    simp only [List.pairwise_cons] at hp
    simp only [List.map_cons, List.nodup_cons]
    refine ⟨?_, pairwise_strLt_nodup_key key hp.2⟩
    intro hmem
    rcases List.mem_map.mp hmem with ⟨y, hy, heq⟩
    have hlt := hp.1 y hy
    rw [heq, strLt_irrefl] at hlt
    cases hlt

theorem mem_insertKV (p : String × String) : ∀ (xs : List (String × String)) (q : String × String),
    q ∈ insertKV p xs ↔ q = p ∨ q ∈ xs
  | [], q => by simp [insertKV]
  | x :: xs, q => by
    simp only [insertKV]
    split
    · simp [List.mem_cons]
    · simp only [List.mem_cons, mem_insertKV p xs q]
      constructor <;> (rintro (h | h | h) <;> simp [h])

theorem mem_sortKV : ∀ (xs : List (String × String)) (q : String × String),
    q ∈ sortKV xs ↔ q ∈ xs
  | [], q => by simp [sortKV]
  | p :: ps, q => by simp only [sortKV, mem_insertKV, mem_sortKV ps, List.mem_cons]

theorem insertKV_pairwise {p : String × String} :
    ∀ {xs : List (String × String)},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) →
    p.1 ∉ xs.map Prod.fst →
    (insertKV p xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true)
  | [], _, _ => List.pairwise_singleton _ _
  | x :: xs, hp, hnot => by
    simp only [List.pairwise_cons] at hp
    simp only [List.map_cons, List.mem_cons, not_or] at hnot
    simp only [insertKV]
    split
    · rename_i hlt
      refine List.pairwise_cons.mpr ⟨?_, List.pairwise_cons.mpr hp⟩
      intro y hy
      rcases List.mem_cons.mp hy with rfl | hmem
      · exact hlt
      · exact strLt_trans p.1 x.1 y.1 hlt (hp.1 y hmem)
    · rename_i hnlt
      have hgt : Nayutar.Netpol.strLt x.1 p.1 = true := by
        rcases strLt_trichotomy p.1 x.1 hnot.1 with h1 | h2
        · exact absurd h1 hnlt
        · exact h2
      refine List.pairwise_cons.mpr ⟨?_, insertKV_pairwise hp.2 hnot.2⟩
      intro y hy
      rcases (mem_insertKV p xs y).mp hy with rfl | hmem
      · exact hgt
      · exact hp.1 y hmem

theorem sortKV_pairwise : ∀ {xs : List (String × String)},
    (xs.map Prod.fst).Nodup →
    (sortKV xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true)
  | [], _ => List.Pairwise.nil
  | p :: ps, hnd => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    refine insertKV_pairwise (sortKV_pairwise hnd.2) ?_
    intro hmem
    rcases List.mem_map.mp hmem with ⟨q, hq, hqk⟩
    exact hnd.1 (List.mem_map.mpr ⟨q, (mem_sortKV ps q).mp hq, hqk⟩)

theorem sortKV_of_pairwise {xs : List (String × String)}
    (hp : xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true)) :
    sortKV xs = xs :=
  pairwise_strLt_unique Prod.fst (sortKV xs) xs
    (sortKV_pairwise (pairwise_strLt_nodup_key Prod.fst hp)) hp (mem_sortKV xs)

theorem mem_insertRef (r : RefIR) : ∀ (xs : List RefIR) (q : RefIR),
    q ∈ insertRef r xs ↔ q = r ∨ q ∈ xs
  | [], q => by simp [insertRef]
  | x :: xs, q => by
    simp only [insertRef]
    split
    · simp [List.mem_cons]
    · simp only [List.mem_cons, mem_insertRef r xs q]
      constructor <;> (rintro (h | h | h) <;> simp [h])

theorem mem_sortRefs : ∀ (xs : List RefIR) (q : RefIR),
    q ∈ sortRefs xs ↔ q ∈ xs
  | [], q => by simp [sortRefs]
  | r :: rs, q => by simp only [sortRefs, mem_insertRef, mem_sortRefs rs, List.mem_cons]

theorem insertRef_pairwise {r : RefIR} :
    ∀ {xs : List RefIR},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.key b.key = true) →
    r.key ∉ xs.map RefIR.key →
    (insertRef r xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.key b.key = true)
  | [], _, _ => List.pairwise_singleton _ _
  | x :: xs, hp, hnot => by
    simp only [List.pairwise_cons] at hp
    simp only [List.map_cons, List.mem_cons, not_or] at hnot
    simp only [insertRef]
    split
    · rename_i hlt
      refine List.pairwise_cons.mpr ⟨?_, List.pairwise_cons.mpr hp⟩
      intro y hy
      rcases List.mem_cons.mp hy with rfl | hmem
      · exact hlt
      · exact strLt_trans r.key x.key y.key hlt (hp.1 y hmem)
    · rename_i hnlt
      have hgt : Nayutar.Netpol.strLt x.key r.key = true := by
        rcases strLt_trichotomy r.key x.key hnot.1 with h1 | h2
        · exact absurd h1 hnlt
        · exact h2
      refine List.pairwise_cons.mpr ⟨?_, insertRef_pairwise hp.2 hnot.2⟩
      intro y hy
      rcases (mem_insertRef r xs y).mp hy with rfl | hmem
      · exact hgt
      · exact hp.1 y hmem

theorem sortRefs_pairwise : ∀ {xs : List RefIR},
    (xs.map RefIR.key).Nodup →
    (sortRefs xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.key b.key = true)
  | [], _ => List.Pairwise.nil
  | r :: rs, hnd => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    refine insertRef_pairwise (sortRefs_pairwise hnd.2) ?_
    intro hmem
    rcases List.mem_map.mp hmem with ⟨q, hq, hqk⟩
    exact hnd.1 (List.mem_map.mpr ⟨q, (mem_sortRefs rs q).mp hq, hqk⟩)

theorem sortRefs_of_pairwise {xs : List RefIR}
    (hp : xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.key b.key = true)) :
    sortRefs xs = xs :=
  pairwise_strLt_unique RefIR.key (sortRefs xs) xs
    (sortRefs_pairwise (pairwise_strLt_nodup_key RefIR.key hp)) hp (mem_sortRefs xs)

theorem mem_insertCond (c : CondIR) : ∀ (xs : List CondIR) (q : CondIR),
    q ∈ insertCond c xs ↔ q = c ∨ q ∈ xs
  | [], q => by simp [insertCond]
  | x :: xs, q => by
    simp only [insertCond]
    split
    · simp [List.mem_cons]
    · simp only [List.mem_cons, mem_insertCond c xs q]
      constructor <;> (rintro (h | h | h) <;> simp [h])

theorem mem_sortConds : ∀ (xs : List CondIR) (q : CondIR),
    q ∈ sortConds xs ↔ q ∈ xs
  | [], q => by simp [sortConds]
  | c :: cs, q => by simp only [sortConds, mem_insertCond, mem_sortConds cs, List.mem_cons]

theorem insertCond_pairwise {c : CondIR} :
    ∀ {xs : List CondIR},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.condType b.condType = true) →
    c.condType ∉ xs.map CondIR.condType →
    (insertCond c xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.condType b.condType = true)
  | [], _, _ => List.pairwise_singleton _ _
  | x :: xs, hp, hnot => by
    simp only [List.pairwise_cons] at hp
    simp only [List.map_cons, List.mem_cons, not_or] at hnot
    simp only [insertCond]
    split
    · rename_i hlt
      refine List.pairwise_cons.mpr ⟨?_, List.pairwise_cons.mpr hp⟩
      intro y hy
      rcases List.mem_cons.mp hy with rfl | hmem
      · exact hlt
      · exact strLt_trans c.condType x.condType y.condType hlt (hp.1 y hmem)
    · rename_i hnlt
      have hgt : Nayutar.Netpol.strLt x.condType c.condType = true := by
        rcases strLt_trichotomy c.condType x.condType hnot.1 with h1 | h2
        · exact absurd h1 hnlt
        · exact h2
      refine List.pairwise_cons.mpr ⟨?_, insertCond_pairwise hp.2 hnot.2⟩
      intro y hy
      rcases (mem_insertCond c xs y).mp hy with rfl | hmem
      · exact hgt
      · exact hp.1 y hmem

theorem sortConds_pairwise : ∀ {xs : List CondIR},
    (xs.map CondIR.condType).Nodup →
    (sortConds xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.condType b.condType = true)
  | [], _ => List.Pairwise.nil
  | c :: cs, hnd => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    refine insertCond_pairwise (sortConds_pairwise hnd.2) ?_
    intro hmem
    rcases List.mem_map.mp hmem with ⟨q, hq, hqk⟩
    exact hnd.1 (List.mem_map.mpr ⟨q, (mem_sortConds cs q).mp hq, hqk⟩)

theorem sortConds_of_pairwise {xs : List CondIR}
    (hp : xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.condType b.condType = true)) :
    sortConds xs = xs :=
  pairwise_strLt_unique CondIR.condType (sortConds xs) xs
    (sortConds_pairwise (pairwise_strLt_nodup_key CondIR.condType hp)) hp (mem_sortConds xs)

theorem mem_insertContainerStatus (c : ContainerStatusIR) :
    ∀ (xs : List ContainerStatusIR) (q : ContainerStatusIR),
    q ∈ insertContainerStatus c xs ↔ q = c ∨ q ∈ xs
  | [], q => by simp [insertContainerStatus]
  | x :: xs, q => by
    simp only [insertContainerStatus]
    split
    · simp [List.mem_cons]
    · simp only [List.mem_cons, mem_insertContainerStatus c xs q]
      constructor <;> (rintro (h | h | h) <;> simp [h])

theorem mem_sortContainerStatuses :
    ∀ (xs : List ContainerStatusIR) (q : ContainerStatusIR),
    q ∈ sortContainerStatuses xs ↔ q ∈ xs
  | [], q => by simp [sortContainerStatuses]
  | c :: cs, q => by
    simp only [sortContainerStatuses, mem_insertContainerStatus, mem_sortContainerStatuses cs, List.mem_cons]

theorem insertContainerStatus_pairwise {c : ContainerStatusIR} :
    ∀ {xs : List ContainerStatusIR},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true) →
    c.name ∉ xs.map ContainerStatusIR.name →
    (insertContainerStatus c xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true)
  | [], _, _ => List.Pairwise.cons (fun _ h => nomatch h) List.Pairwise.nil
  | x :: xs, hp, hnot => by
    simp only [List.pairwise_cons] at hp
    simp only [List.map_cons, List.mem_cons, not_or] at hnot
    simp only [insertContainerStatus]
    split
    · rename_i hlt
      refine List.pairwise_cons.mpr ⟨?_, List.pairwise_cons.mpr hp⟩
      intro y hy
      rcases List.mem_cons.mp hy with rfl | hmem
      · exact hlt
      · exact strLt_trans c.name x.name y.name hlt (hp.1 y hmem)
    · rename_i hnlt
      have hgt : Nayutar.Netpol.strLt x.name c.name = true := by
        rcases strLt_trichotomy c.name x.name hnot.1 with h1 | h2
        · exact absurd h1 hnlt
        · exact h2
      refine List.pairwise_cons.mpr ⟨?_, insertContainerStatus_pairwise hp.2 hnot.2⟩
      intro y hy
      rcases (mem_insertContainerStatus c xs y).mp hy with rfl | hmem
      · exact hgt
      · exact hp.1 y hmem

theorem sortContainerStatuses_pairwise : ∀ {xs : List ContainerStatusIR},
    (xs.map ContainerStatusIR.name).Nodup →
    (sortContainerStatuses xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true)
  | [], _ => List.Pairwise.nil
  | c :: cs, hnd => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    refine insertContainerStatus_pairwise (sortContainerStatuses_pairwise hnd.2) ?_
    intro hmem
    rcases List.mem_map.mp hmem with ⟨q, hq, hqk⟩
    exact hnd.1 (List.mem_map.mpr ⟨q, (mem_sortContainerStatuses cs q).mp hq, hqk⟩)

theorem sortContainerStatuses_of_pairwise {xs : List ContainerStatusIR}
    (hp : xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true)) :
    sortContainerStatuses xs = xs :=
  pairwise_strLt_unique ContainerStatusIR.name (sortContainerStatuses xs) xs
    (sortContainerStatuses_pairwise (pairwise_strLt_nodup_key ContainerStatusIR.name hp)) hp
    (mem_sortContainerStatuses xs)

theorem mem_insertKeyedKrm (p : String × KrmValue) :
    ∀ (xs : List (String × KrmValue)) (q : String × KrmValue),
    q ∈ insertKeyedKrm p xs ↔ q = p ∨ q ∈ xs
  | [], q => by simp [insertKeyedKrm]
  | x :: xs, q => by
    simp only [insertKeyedKrm]
    split
    · simp [List.mem_cons]
    · simp only [List.mem_cons, mem_insertKeyedKrm p xs q]
      constructor <;> (rintro (h | h | h) <;> simp [h])

theorem mem_sortKeyedKrm :
    ∀ (xs : List (String × KrmValue)) (q : String × KrmValue),
    q ∈ sortKeyedKrm xs ↔ q ∈ xs
  | [], q => by simp [sortKeyedKrm]
  | p :: ps, q => by simp only [sortKeyedKrm, mem_insertKeyedKrm, mem_sortKeyedKrm ps, List.mem_cons]

theorem insertKeyedKrm_pairwise {p : String × KrmValue} :
    ∀ {xs : List (String × KrmValue)},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) →
    p.1 ∉ xs.map Prod.fst →
    (insertKeyedKrm p xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true)
  | [], _, _ => List.pairwise_singleton _ _
  | x :: xs, hp, hnot => by
    simp only [List.pairwise_cons] at hp
    simp only [List.map_cons, List.mem_cons, not_or] at hnot
    simp only [insertKeyedKrm]
    split
    · rename_i hlt
      refine List.pairwise_cons.mpr ⟨?_, List.pairwise_cons.mpr hp⟩
      intro y hy
      rcases List.mem_cons.mp hy with rfl | hmem
      · exact hlt
      · exact strLt_trans p.1 x.1 y.1 hlt (hp.1 y hmem)
    · rename_i hnlt
      have hgt : Nayutar.Netpol.strLt x.1 p.1 = true := by
        rcases strLt_trichotomy p.1 x.1 hnot.1 with h1 | h2
        · exact absurd h1 hnlt
        · exact h2
      refine List.pairwise_cons.mpr ⟨?_, insertKeyedKrm_pairwise hp.2 hnot.2⟩
      intro y hy
      rcases (mem_insertKeyedKrm p xs y).mp hy with rfl | hmem
      · exact hgt
      · exact hp.1 y hmem

theorem sortKeyedKrm_pairwise : ∀ {xs : List (String × KrmValue)},
    (xs.map Prod.fst).Nodup →
    (sortKeyedKrm xs).Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true)
  | [], _ => List.Pairwise.nil
  | p :: ps, hnd => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    refine insertKeyedKrm_pairwise (sortKeyedKrm_pairwise hnd.2) ?_
    intro hmem
    rcases List.mem_map.mp hmem with ⟨q, hq, hqk⟩
    exact hnd.1 (List.mem_map.mpr ⟨q, (mem_sortKeyedKrm ps q).mp hq, hqk⟩)

theorem mem_insertStrSorted (s : String) : ∀ (xs : List String) (q : String),
    q ∈ insertStrSorted s xs ↔ q = s ∨ q ∈ xs
  | [], q => by simp [insertStrSorted]
  | x :: xs, q => by
    simp only [insertStrSorted]
    split
    · rename_i heq
      have hxs : s = x := beq_iff_eq.mp heq
      subst hxs
      simp [List.mem_cons]
    · split
      · simp [List.mem_cons]
      · simp only [List.mem_cons, mem_insertStrSorted s xs q]
        constructor <;> (rintro (h | h | h) <;> simp [h])

theorem mem_sortStringsUnique : ∀ (xs : List String) (q : String),
    q ∈ sortStringsUnique xs ↔ q ∈ xs
  | [], q => by simp [sortStringsUnique]
  | s :: ss, q => by
    simp only [sortStringsUnique, mem_insertStrSorted, mem_sortStringsUnique ss, List.mem_cons]

/-! ### Part 6: Deeply sorted KRM and LKAL trees and field-update lemmas -/

mutual
  def krmTreeSorted : KrmValue → Prop
    | .arr items => krmArrSorted items
    | .obj fs => krmFieldsSorted fs ∧ krmFldsTreeSorted fs
    | _ => True

  def krmArrSorted : KrmArray → Prop
    | .nil => True
    | .cons v vs => krmTreeSorted v ∧ krmArrSorted vs

  def krmFldsTreeSorted : KrmFields → Prop
    | .nil => True
    | .cons _ v rest => krmTreeSorted v ∧ krmFldsTreeSorted rest
end

theorem insertKrmSorted_of_allGt {k : String} {v : KrmValue} :
    ∀ {fs : KrmFields}, krmAllGt k fs → insertKrmSorted k v fs = .cons k v fs
  | .nil, _ => rfl
  | .cons _ _ _, h => by simp [insertKrmSorted, h.1]

theorem insertKrmSorted_treeSorted {k : String} {v : KrmValue} (hv : krmTreeSorted v) :
    ∀ {fs : KrmFields}, krmFldsTreeSorted fs → krmFldsTreeSorted (insertKrmSorted k v fs)
  | .nil, _ => ⟨hv, trivial⟩
  | .cons _ _ rest, ht => by
    simp only [insertKrmSorted]
    split
    · exact ⟨hv, ht⟩
    · exact ⟨ht.1, insertKrmSorted_treeSorted hv ht.2⟩

mutual
  theorem canonKrm_treeSorted : ∀ (v : KrmValue), v.unique = true → krmTreeSorted (canonKrm v)
    | .null, _ => trivial
    | .bool _, _ => trivial
    | .int _, _ => trivial
    | .str _, _ => trivial
    | .arr items, hu => canonKrmArray_treeSorted items hu
    | .obj fs, hu => by
      simp only [KrmValue.unique, Bool.and_eq_true] at hu
      exact ⟨(canonKrmFields_props fs hu.1).1, canonKrmFields_treeSorted fs hu.2⟩

  theorem canonKrmArray_treeSorted : ∀ (items : KrmArray), items.unique = true →
      krmArrSorted (canonKrmArray items)
    | .nil, _ => trivial
    | .cons v vs, hu => by
      simp only [KrmArray.unique, Bool.and_eq_true] at hu
      exact ⟨canonKrm_treeSorted v hu.1, canonKrmArray_treeSorted vs hu.2⟩

  theorem canonKrmFields_treeSorted : ∀ (fs : KrmFields), KrmFields.unique fs = true →
      krmFldsTreeSorted (canonKrmFields fs)
    | .nil, _ => trivial
    | .cons _ v rest, hu => by
      simp only [KrmFields.unique, Bool.and_eq_true] at hu
      exact insertKrmSorted_treeSorted (canonKrm_treeSorted v hu.1)
        (canonKrmFields_treeSorted rest hu.2)
end

mutual
  theorem canonKrm_of_sorted : ∀ (v : KrmValue), krmTreeSorted v → canonKrm v = v
    | .null, _ => rfl
    | .bool _, _ => rfl
    | .int _, _ => rfl
    | .str _, _ => rfl
    | .arr items, h => by simp only [canonKrm, canonKrmArray_of_sorted items h]
    | .obj fs, h => by simp only [canonKrm, canonKrmFields_of_sorted fs h.1 h.2]

  theorem canonKrmArray_of_sorted : ∀ (items : KrmArray), krmArrSorted items →
      canonKrmArray items = items
    | .nil, _ => rfl
    | .cons v vs, h => by
      simp only [canonKrmArray, canonKrm_of_sorted v h.1, canonKrmArray_of_sorted vs h.2]

  theorem canonKrmFields_of_sorted : ∀ (fs : KrmFields),
      krmFieldsSorted fs → krmFldsTreeSorted fs → canonKrmFields fs = fs
    | .nil, _, _ => rfl
    | .cons k v rest, hs, ht => by
      simp only [canonKrmFields, canonKrm_of_sorted v ht.1,
        canonKrmFields_of_sorted rest hs.2 ht.2, insertKrmSorted_of_allGt hs.1]
end

mutual
  theorem krmUnique_of_sorted : ∀ (v : KrmValue), krmTreeSorted v → v.unique = true
    | .null, _ => rfl
    | .bool _, _ => rfl
    | .int _, _ => rfl
    | .str _, _ => rfl
    | .arr items, h => krmArrUnique_of_sorted items h
    | .obj fs, h => by
      simp only [KrmValue.unique, Bool.and_eq_true]
      exact ⟨krmFieldsSorted_keysDistinct h.1, krmFldsUnique_of_sorted fs h.2⟩

  theorem krmArrUnique_of_sorted : ∀ (items : KrmArray), krmArrSorted items →
      items.unique = true
    | .nil, _ => rfl
    | .cons v vs, h => by
      simp only [KrmArray.unique, Bool.and_eq_true]
      exact ⟨krmUnique_of_sorted v h.1, krmArrUnique_of_sorted vs h.2⟩

  theorem krmFldsUnique_of_sorted : ∀ (fs : KrmFields), krmFldsTreeSorted fs →
      KrmFields.unique fs = true
    | .nil, _ => rfl
    | .cons _ v rest, h => by
      simp only [KrmFields.unique, Bool.and_eq_true]
      exact ⟨krmUnique_of_sorted v h.1, krmFldsUnique_of_sorted rest h.2⟩
end

theorem krmArrSorted_listToKrmArray : ∀ {xs : List KrmValue},
    (∀ v ∈ xs, krmTreeSorted v) → krmArrSorted (listToKrmArray xs)
  | [], _ => trivial
  | v :: _, h => ⟨h v List.mem_cons_self,
      krmArrSorted_listToKrmArray (fun x hx => h x (List.mem_cons_of_mem v hx))⟩

theorem krmArrayToList_listToKrmArray : ∀ (xs : List KrmValue),
    krmArrayToList (listToKrmArray xs) = xs
  | [] => rfl
  | x :: xs => by simp [listToKrmArray, krmArrayToList, krmArrayToList_listToKrmArray xs]

theorem optKrm_allGt {a k : String} {v : Option KrmValue} {rest : KrmFields}
    (hak : Nayutar.Netpol.strLt a k = true) (hrest : krmAllGt a rest) :
    krmAllGt a (optKrm k v rest) := by
  cases v with
  | none => exact hrest
  | some _ => exact ⟨hak, hrest⟩

theorem optKrm_sorted {k : String} {v : Option KrmValue} {rest : KrmFields}
    (hgt : krmAllGt k rest) (hs : krmFieldsSorted rest) :
    krmFieldsSorted (optKrm k v rest) := by
  cases v with
  | none => exact hs
  | some _ => exact ⟨hgt, hs⟩

theorem optKrm_treeSorted {k : String} {v : Option KrmValue} {rest : KrmFields}
    (hv : ∀ x, v = some x → krmTreeSorted x) (ht : krmFldsTreeSorted rest) :
    krmFldsTreeSorted (optKrm k v rest) := by
  cases v with
  | none => exact ht
  | some x => exact ⟨hv x rfl, ht⟩

theorem kvToKrmFields_allGt (a : String) : ∀ {xs : List (String × String)},
    (∀ p ∈ xs, Nayutar.Netpol.strLt a p.1 = true) → krmAllGt a (kvToKrmFields xs)
  | [], _ => trivial
  | p :: _, h => ⟨h p List.mem_cons_self,
      kvToKrmFields_allGt a (fun q hq => h q (List.mem_cons_of_mem p hq))⟩

theorem kvToKrmFields_sorted : ∀ {xs : List (String × String)},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) →
    krmFieldsSorted (kvToKrmFields xs) ∧ krmFldsTreeSorted (kvToKrmFields xs)
  | [], _ => ⟨trivial, trivial⟩
  | p :: ps, hp => by
    simp only [List.pairwise_cons] at hp
    have ih := kvToKrmFields_sorted hp.2
    exact ⟨⟨kvToKrmFields_allGt p.1 hp.1, ih.1⟩, ⟨trivial, ih.2⟩⟩

theorem kvToKrmSecretFields_allGt (a : String) : ∀ {xs : List (String × String)},
    (∀ p ∈ xs, Nayutar.Netpol.strLt a p.1 = true) → krmAllGt a (kvToKrmSecretFields xs)
  | [], _ => trivial
  | p :: _, h => ⟨h p List.mem_cons_self,
      kvToKrmSecretFields_allGt a (fun q hq => h q (List.mem_cons_of_mem p hq))⟩

theorem kvToKrmSecretFields_sorted : ∀ {xs : List (String × String)},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) →
    krmFieldsSorted (kvToKrmSecretFields xs) ∧ krmFldsTreeSorted (kvToKrmSecretFields xs)
  | [], _ => ⟨trivial, trivial⟩
  | p :: ps, hp => by
    simp only [List.pairwise_cons] at hp
    have ih := kvToKrmSecretFields_sorted hp.2
    exact ⟨⟨kvToKrmSecretFields_allGt p.1 hp.1, ih.1⟩, ⟨trivial, ih.2⟩⟩

mutual
  def valTreeSorted : Value → Prop
    | .list vs => valsTreeSorted vs
    | .record fs => fieldsSorted fs ∧ fldsTreeSorted fs
    | _ => True

  def valsTreeSorted : Values → Prop
    | .nil => True
    | .cons v vs => valTreeSorted v ∧ valsTreeSorted vs

  def fldsTreeSorted : Fields → Prop
    | .nil => True
    | .cons _ v rest => valTreeSorted v ∧ fldsTreeSorted rest
end

theorem insertFieldSorted_of_allGt {k : String} {v : Value} :
    ∀ {fs : Fields}, fieldsAllGt k fs → insertFieldSorted k v fs = .cons k v fs
  | .nil, _ => rfl
  | .cons _ _ _, h => by simp [insertFieldSorted, h.1]

theorem insertFieldSorted_treeSorted {k : String} {v : Value} (hv : valTreeSorted v) :
    ∀ {fs : Fields}, fldsTreeSorted fs → fldsTreeSorted (insertFieldSorted k v fs)
  | .nil, _ => ⟨hv, trivial⟩
  | .cons _ _ rest, ht => by
    simp only [insertFieldSorted]
    split
    · exact ⟨hv, ht⟩
    · exact ⟨ht.1, insertFieldSorted_treeSorted hv ht.2⟩

mutual
  theorem canonValue_treeSorted : ∀ (v : Value), v.unique = true → valTreeSorted (canonValue v)
    | .str _, _ => trivial
    | .int _, _ => trivial
    | .dec _, _ => trivial
    | .bool _, _ => trivial
    | .enum _, _ => trivial
    | .qty _ _, _ => trivial
    | .ref _, _ => trivial
    | .list vs, hu => canonValues_treeSorted vs hu
    | .record fs, hu => by
      simp only [Value.unique, Bool.and_eq_true] at hu
      exact ⟨(canonFields_props fs hu.1 hu.2).1, canonFields_treeSorted fs hu.2⟩

  theorem canonValues_treeSorted : ∀ (vs : Values), vs.unique = true →
      valsTreeSorted (canonValues vs)
    | .nil, _ => trivial
    | .cons v vs, hu => by
      simp only [Values.unique, Bool.and_eq_true] at hu
      exact ⟨canonValue_treeSorted v hu.1, canonValues_treeSorted vs hu.2⟩

  theorem canonFields_treeSorted : ∀ (fs : Fields), Fields.unique fs = true →
      fldsTreeSorted (canonFields fs)
    | .nil, _ => trivial
    | .cons _ v rest, hu => by
      simp only [Fields.unique, Bool.and_eq_true] at hu
      exact insertFieldSorted_treeSorted (canonValue_treeSorted v hu.1)
        (canonFields_treeSorted rest hu.2)
end

mutual
  theorem canonValue_of_sorted : ∀ (v : Value), valTreeSorted v → canonValue v = v
    | .str _, _ => rfl
    | .int _, _ => rfl
    | .dec _, _ => rfl
    | .bool _, _ => rfl
    | .enum _, _ => rfl
    | .qty _ _, _ => rfl
    | .ref _, _ => rfl
    | .list vs, h => by simp only [canonValue, canonValues_of_sorted vs h]
    | .record fs, h => by simp only [canonValue, canonFields_of_sorted fs h.1 h.2]

  theorem canonValues_of_sorted : ∀ (vs : Values), valsTreeSorted vs →
      canonValues vs = vs
    | .nil, _ => rfl
    | .cons v vs, h => by
      simp only [canonValues, canonValue_of_sorted v h.1, canonValues_of_sorted vs h.2]

  theorem canonFields_of_sorted : ∀ (fs : Fields),
      fieldsSorted fs → fldsTreeSorted fs → canonFields fs = fs
    | .nil, _, _ => rfl
    | .cons k v rest, hs, ht => by
      simp only [canonFields, canonValue_of_sorted v ht.1,
        canonFields_of_sorted rest hs.2 ht.2, insertFieldSorted_of_allGt hs.1]
end

theorem fldsTreeSorted_get : ∀ {fs : Fields} {k : String} {v : Value},
    fldsTreeSorted fs → fs.get k = some v → valTreeSorted v
  | .nil, _, _, _, hg => by simp [Fields.get] at hg
  | .cons k' v' rest, k, v, ht, hg => by
    simp only [Fields.get] at hg
    split at hg
    · cases hg; exact ht.1
    · exact fldsTreeSorted_get ht.2 hg

theorem fieldsAllGt_mem_key_lt {a : String} : ∀ {fs : Fields} {k : String} {v : Value},
    fieldsAllGt a fs → fs.get k = some v → Nayutar.Netpol.strLt a k = true
  | .nil, _, _, _, hg => by simp [Fields.get] at hg
  | .cons k' _ rest, k, v, hgt, hg => by
    simp only [Fields.get] at hg
    split at hg
    · rename_i heq; subst heq; exact hgt.1
    · exact fieldsAllGt_mem_key_lt hgt.2 hg

theorem krmAllGt_mem_key_lt {a : String} : ∀ {fs : KrmFields} {k : String} {v : KrmValue},
    krmAllGt a fs → fs.get k = some v → Nayutar.Netpol.strLt a k = true
  | .nil, _, _, _, hg => by simp [KrmFields.get] at hg
  | .cons k' _ rest, k, v, hgt, hg => by
    simp only [KrmFields.get] at hg
    split at hg
    · rename_i heq; subst heq; exact hgt.1
    · exact krmAllGt_mem_key_lt hgt.2 hg

theorem krmFields_strip_get_self (t : String) : ∀ (fs : KrmFields),
    (fs.strip t).get t = none
  | .nil => rfl
  | .cons k v rest => by
    simp only [KrmFields.strip]
    split
    · exact krmFields_strip_get_self t rest
    · rename_i hne
      simp only [KrmFields.get, hne, ite_false]
      exact krmFields_strip_get_self t rest

theorem krmFields_strip_get_ne {t q : String} (hq : q ≠ t) : ∀ (fs : KrmFields),
    (fs.strip t).get q = fs.get q
  | .nil => rfl
  | .cons k v rest => by
    simp only [KrmFields.strip]
    by_cases hkt : k = t
    · subst hkt
      simp only [ite_true, KrmFields.get, Ne.symm hq, ite_false]
      exact krmFields_strip_get_ne hq rest
    · simp only [hkt, ite_false, KrmFields.get]
      split
      · rfl
      · exact krmFields_strip_get_ne hq rest

theorem updateKrmField_get_self (t : String) (f : KrmValue → KrmValue) :
    ∀ (fs : KrmFields),
    (updateKrmField t f fs).get t = (fs.get t).map f
  | .nil => rfl
  | .cons k v rest => by
    simp only [updateKrmField]
    split
    · rename_i heq; subst heq; simp [KrmFields.get]
    · rename_i hne
      simp only [KrmFields.get, hne, ite_false]
      exact updateKrmField_get_self t f rest

theorem updateKrmField_get_ne {t q : String} (hq : q ≠ t) (f : KrmValue → KrmValue) :
    ∀ (fs : KrmFields),
    (updateKrmField t f fs).get q = fs.get q
  | .nil => rfl
  | .cons k v rest => by
    simp only [updateKrmField]
    by_cases hkt : k = t
    · subst hkt
      simp only [ite_true, KrmFields.get, Ne.symm hq, ite_false]
    · simp only [hkt, ite_false, KrmFields.get]
      split
      · rfl
      · exact updateKrmField_get_ne hq f rest

theorem insertKrmIfAbsent_get_self (t : String) (v : KrmValue) (fs : KrmFields) :
    (insertKrmIfAbsent t v fs).get t =
      match fs.get t with
      | some w => some w
      | none => some v := by
  unfold insertKrmIfAbsent
  cases hg : fs.get t with
  | some w => simp [hg]
  | none => simp [insertKrmSorted_get_self fs hg]

theorem insertKrmIfAbsent_get_ne {t q : String} (hq : q ≠ t) (v : KrmValue) (fs : KrmFields) :
    (insertKrmIfAbsent t v fs).get q = fs.get q := by
  unfold insertKrmIfAbsent
  split
  · rfl
  · exact insertKrmSorted_get_ne hq fs

theorem stripKrmFieldWhen_get_self (t : String) (p : KrmValue → Bool) :
    ∀ {fs : KrmFields}, fs.keysDistinct = true →
    (stripKrmFieldWhen t p fs).get t =
      match fs.get t with
      | some w => if p w then none else some w
      | none => none
  | .nil, _ => rfl
  | .cons k v rest, hkd => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hkd
    simp only [stripKrmFieldWhen]
    by_cases hkt : k = t
    · subst hkt
      simp only [decide_true, Bool.true_and, KrmFields.get, ite_true]
      cases hp : p v with
      | true => simp [hkd.1]
      | false => simp [KrmFields.get]
    · simp only [hkt, decide_false, Bool.false_and, Bool.false_eq_true, ite_false, KrmFields.get]
      exact stripKrmFieldWhen_get_self t p hkd.2

theorem stripKrmFieldWhen_get_ne {t q : String} (hq : q ≠ t) (p : KrmValue → Bool) :
    ∀ (fs : KrmFields),
    (stripKrmFieldWhen t p fs).get q = fs.get q
  | .nil => rfl
  | .cons k v rest => by
    simp only [stripKrmFieldWhen]
    by_cases hkt : k = t
    · subst hkt
      cases hp : p v with
      | true => simp [KrmFields.get, Ne.symm hq]
      | false => simp [KrmFields.get, Ne.symm hq, stripKrmFieldWhen_get_ne hq p rest]
    · simp only [hkt, decide_false, Bool.false_and, Bool.false_eq_true, ite_false, KrmFields.get]
      split
      · rfl
      · exact stripKrmFieldWhen_get_ne hq p rest

theorem updateFieldValue_allGt {a t : String} {f : Value → Value} :
    ∀ {fs : Fields}, fieldsAllGt a fs → fieldsAllGt a (updateFieldValue t f fs)
  | .nil, _ => trivial
  | .cons k v rest, h => by
    simp only [updateFieldValue]
    split
    · exact h
    · exact ⟨h.1, updateFieldValue_allGt h.2⟩

theorem updateFieldValue_sorted {t : String} {f : Value → Value} :
    ∀ {fs : Fields}, fieldsSorted fs → fieldsSorted (updateFieldValue t f fs)
  | .nil, _ => trivial
  | .cons k v rest, h => by
    simp only [updateFieldValue]
    split
    · exact h
    · exact ⟨updateFieldValue_allGt h.1, updateFieldValue_sorted h.2⟩

theorem updateFieldValue_get_self (t : String) (f : Value → Value) :
    ∀ (fs : Fields), (updateFieldValue t f fs).get t = (fs.get t).map f
  | .nil => rfl
  | .cons k v rest => by
    simp only [updateFieldValue]
    split
    · rename_i heq; subst heq; simp [Fields.get]
    · rename_i hne
      simp only [Fields.get, hne, ite_false]
      exact updateFieldValue_get_self t f rest

theorem updateFieldValue_get_ne {t q : String} (hq : q ≠ t) (f : Value → Value) :
    ∀ (fs : Fields), (updateFieldValue t f fs).get q = fs.get q
  | .nil => rfl
  | .cons k v rest => by
    simp only [updateFieldValue]
    by_cases hkt : k = t
    · subst hkt; simp [Fields.get, Ne.symm hq]
    · simp only [hkt, ite_false, Fields.get]
      split
      · rfl
      · exact updateFieldValue_get_ne hq f rest

theorem stripFieldWhen_allGt {a t : String} {p : Value → Bool} :
    ∀ {fs : Fields}, fieldsAllGt a fs → fieldsAllGt a (stripFieldWhen t p fs)
  | .nil, _ => trivial
  | .cons k v rest, h => by
    simp only [stripFieldWhen]
    split
    · exact h.2
    · exact ⟨h.1, stripFieldWhen_allGt h.2⟩

theorem stripFieldWhen_sorted {t : String} {p : Value → Bool} :
    ∀ {fs : Fields}, fieldsSorted fs → fieldsSorted (stripFieldWhen t p fs)
  | .nil, _ => trivial
  | .cons k v rest, h => by
    simp only [stripFieldWhen]
    split
    · exact h.2
    · exact ⟨stripFieldWhen_allGt h.1, stripFieldWhen_sorted h.2⟩

theorem stripFieldWhen_get_self (t : String) (p : Value → Bool) :
    ∀ {fs : Fields}, fs.keysDistinct = true →
    (stripFieldWhen t p fs).get t =
      match fs.get t with
      | some w => if p w then none else some w
      | none => none
  | .nil, _ => rfl
  | .cons k v rest, hkd => by
    simp only [Fields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hkd
    simp only [stripFieldWhen]
    by_cases hkt : k = t
    · subst hkt
      simp only [decide_true, Bool.true_and, Fields.get, ite_true]
      cases hp : p v with
      | true => simp [hkd.1]
      | false => simp [Fields.get]
    · simp only [hkt, decide_false, Bool.false_and, Bool.false_eq_true, ite_false, Fields.get]
      exact stripFieldWhen_get_self t p hkd.2

theorem stripFieldWhen_get_ne {t q : String} (hq : q ≠ t) (p : Value → Bool) :
    ∀ (fs : Fields), (stripFieldWhen t p fs).get q = fs.get q
  | .nil => rfl
  | .cons k v rest => by
    simp only [stripFieldWhen]
    by_cases hkt : k = t
    · subst hkt
      cases hp : p v with
      | true => simp [Fields.get, Ne.symm hq]
      | false => simp [Fields.get, Ne.symm hq, stripFieldWhen_get_ne hq p rest]
    · simp only [hkt, decide_false, Bool.false_and, Bool.false_eq_true, ite_false, Fields.get]
      split
      · rfl
      · exact stripFieldWhen_get_ne hq p rest

theorem insertFieldIfAbsent_sorted {t : String} {v : Value} {fs : Fields}
    (hs : fieldsSorted fs) : fieldsSorted (insertFieldIfAbsent t v fs) := by
  unfold insertFieldIfAbsent
  cases hg : fs.get t with
  | some _ => simp [hs]
  | none => simp [insertFieldSorted_sorted hs hg]

theorem insertFieldIfAbsent_get_self (t : String) (v : Value) (fs : Fields) :
    (insertFieldIfAbsent t v fs).get t =
      match fs.get t with
      | some w => some w
      | none => some v := by
  unfold insertFieldIfAbsent
  cases hg : fs.get t with
  | some _ => simp [hg]
  | none => simp [insertFieldSorted_get_self fs hg]

theorem insertFieldIfAbsent_get_ne {t q : String} (hq : q ≠ t) (v : Value) (fs : Fields) :
    (insertFieldIfAbsent t v fs).get q = fs.get q := by
  unfold insertFieldIfAbsent
  split
  · rfl
  · exact insertFieldSorted_get_ne hq fs


theorem optKrm_map_treeSorted {α : Type} {k : String} {o : Option α} {f : α → KrmValue} {rest : KrmFields}
    (hf : ∀ a, krmTreeSorted (f a)) (hr : krmFldsTreeSorted rest) :
    krmFldsTreeSorted (optKrm k (o.map f) rest) :=
  optKrm_treeSorted (fun _ hx => by cases o with | none => cases hx | some a => cases hx; exact hf a) hr

theorem optKrm_ite_none_treeSorted {k : String} {c : Bool} {v : KrmValue} {rest : KrmFields}
    (hv : krmTreeSorted v) (hr : krmFldsTreeSorted rest) :
    krmFldsTreeSorted (optKrm k (if c then none else some v) rest) :=
  optKrm_treeSorted (fun _ hx => by cases c with | true => cases hx | false => cases hx; exact hv) hr

theorem optKrm_ite_some_treeSorted {k : String} {c : Bool} {v : KrmValue} {rest : KrmFields}
    (hv : krmTreeSorted v) (hr : krmFldsTreeSorted rest) :
    krmFldsTreeSorted (optKrm k (if c then some v else none) rest) :=
  optKrm_treeSorted (fun _ hx => by cases c with | true => cases hx; exact hv | false => cases hx) hr

theorem optField_map_treeSorted {α : Type} {k : String} {o : Option α} {f : α → Value} {rest : Fields}
    (hf : ∀ a, valTreeSorted (f a)) (hr : fldsTreeSorted rest) :
    fldsTreeSorted (Nayutar.Envelope.optField k (o.map f) rest) := by
  cases o with | none => exact hr | some a => exact ⟨hf a, hr⟩

theorem optField_ite_none_treeSorted {k : String} {c : Bool} {v : Value} {rest : Fields}
    (hv : valTreeSorted v) (hr : fldsTreeSorted rest) :
    fldsTreeSorted (Nayutar.Envelope.optField k (if c then none else some v) rest) := by
  cases c with | true => exact hr | false => exact ⟨hv, hr⟩

theorem stringsToKrmArray_sorted : ∀ (xs : List String),
    krmArrSorted (stringsToKrmArray xs)
  | [] => trivial
  | _ :: xs => ⟨trivial, stringsToKrmArray_sorted xs⟩

theorem optKrm_get (q k : String) (o : Option KrmValue) (rest : KrmFields) :
    (optKrm k o rest).get q =
      if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
  cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]

theorem encodeKrmContainer_get_name (c : ContainerSpecIR) (cRefs : List RefIR) :
    (encodeKrmContainer c cRefs).get "name" = some (.str c.name) := by
  unfold encodeKrmContainer; dsimp only
  rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide),
    optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
  simp [KrmFields.get]

theorem krmFldsTreeSorted_get : ∀ {fs : KrmFields} {k : String} {v : KrmValue},
    krmFldsTreeSorted fs → fs.get k = some v → krmTreeSorted v
  | .nil, _, _, _, hg => by simp [KrmFields.get] at hg
  | .cons k' v' rest, k, v, ht, hg => by
    simp only [KrmFields.get] at hg
    split at hg
    · cases hg; exact ht.1
    · exact krmFldsTreeSorted_get ht.2 hg


end Nayutar.K8sMap.Proof
