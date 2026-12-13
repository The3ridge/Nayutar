import Nayutar.K8sMap
import Nayutar.Proofs.OrderedSet
import Nayutar.Proofs.K8sMap.ValidIR
import Nayutar.Proofs.K8sMap.EncodeEnvelope

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem collectFields_insert_nil {k : String} {v : Value}
    (hv : ∀ q, Nayutar.Refs.collectValue q v = []) :
    ∀ {fs : Fields}, (∀ q, Nayutar.Refs.collectFields q fs = []) →
    ∀ q, Nayutar.Refs.collectFields q (insertFieldSorted k v fs) = []
  | .nil, _, q => by simp [insertFieldSorted, Nayutar.Refs.collectFields, hv]
  | .cons k0 v0 r0, hfs, q => by
    have h0 : Nayutar.Refs.collectValue (q ++ [k0]) v0 = [] ∧ Nayutar.Refs.collectFields q r0 = [] := by
      have := hfs q; simp only [Nayutar.Refs.collectFields, List.append_eq_nil_iff] at this; exact this
    have hrAll : ∀ q', Nayutar.Refs.collectFields q' r0 = [] := fun q' =>
      (List.append_eq_nil_iff.mp (by simpa [Nayutar.Refs.collectFields] using hfs q')).2
    simp only [insertFieldSorted]
    split
    · simp [Nayutar.Refs.collectFields, hv, h0.1, h0.2]
    · simp [Nayutar.Refs.collectFields, h0.1, collectFields_insert_nil hv hrAll q]

mutual
  theorem collectValue_canon_nil : ∀ (v : Value) (p : List String),
      Nayutar.Refs.collectValue p v = [] → ∀ q, Nayutar.Refs.collectValue q (canonValue v) = []
    | .str _, _, _, _ => rfl
    | .int _, _, _, _ => rfl
    | .dec _, _, _, _ => rfl
    | .bool _, _, _, _ => rfl
    | .enum _, _, _, _ => rfl
    | .qty _ _, _, _, _ => rfl
    | .ref _, _, h, _ => by simp [Nayutar.Refs.collectValue] at h
    | .list vs, p, h, q => collectValues_canon_nil vs p h q
    | .record fs, p, h, q => collectFields_canon_nil fs p h q

  theorem collectValues_canon_nil : ∀ (vs : Values) (p : List String),
      Nayutar.Refs.collectValues p vs = [] → ∀ q, Nayutar.Refs.collectValues q (canonValues vs) = []
    | .nil, _, _, _ => rfl
    | .cons v rest, p, h, q => by
      simp only [Nayutar.Refs.collectValues, List.append_eq_nil_iff] at h
      simp [canonValues, Nayutar.Refs.collectValues, collectValue_canon_nil v p h.1 q, collectValues_canon_nil rest p h.2 q]

  theorem collectFields_canon_nil : ∀ (fs : Fields) (p : List String),
      Nayutar.Refs.collectFields p fs = [] → ∀ q, Nayutar.Refs.collectFields q (canonFields fs) = []
    | .nil, _, _, _ => rfl
    | .cons k v rest, p, h, q => by
      simp only [Nayutar.Refs.collectFields, List.append_eq_nil_iff] at h
      exact collectFields_insert_nil (collectValue_canon_nil v (p ++ [k]) h.1) (collectFields_canon_nil rest p h.2) q
end

theorem collectFields_insertFieldSorted (p : List String) (k : String) (v : Value) :
    ∀ (fs : Fields), Nayutar.Refs.collectValue (p ++ [k]) v = [] → Nayutar.Refs.collectFields p fs = [] →
    Nayutar.Refs.collectFields p (insertFieldSorted k v fs) = []
  | .nil, hv, _ => by simp [insertFieldSorted, Nayutar.Refs.collectFields, hv]
  | .cons k' v' r', hv, hfs => by
    simp only [Nayutar.Refs.collectFields, List.append_eq_nil_iff] at hfs
    simp only [insertFieldSorted]; split
    · simp [Nayutar.Refs.collectFields, hv, hfs.1, hfs.2]
    · simp [Nayutar.Refs.collectFields, hfs.1, collectFields_insertFieldSorted p k v r' hv hfs.2]

theorem fieldsKeysAllowed_insertFieldSorted (al : List String) (k0 : String) (v0 : Value) :
    ∀ (gs : Fields), al.contains k0 = true → fieldsKeysAllowed al gs = true →
    fieldsKeysAllowed al (insertFieldSorted k0 v0 gs) = true
  | .nil, hk0, _ => by simp [insertFieldSorted, fieldsKeysAllowed, List.contains_iff_mem.mp hk0]
  | .cons k1 v1 r1, hk0, hgs => by
    simp only [fieldsKeysAllowed, Bool.and_eq_true] at hgs
    simp only [insertFieldSorted]; split
    · simp [fieldsKeysAllowed, List.contains_iff_mem.mp hk0, List.contains_iff_mem.mp hgs.1, hgs.2]
    · simp [fieldsKeysAllowed, List.contains_iff_mem.mp hgs.1, fieldsKeysAllowed_insertFieldSorted al k0 v0 r1 hk0 hgs.2]

theorem fieldsKeysAllowed_canonFields (al : List String) : ∀ (fs : Fields),
    fieldsKeysAllowed al fs = true → fieldsKeysAllowed al (canonFields fs) = true
  | .nil, _ => rfl
  | .cons k0 v0 r0, hfs => by
    simp only [fieldsKeysAllowed, Bool.and_eq_true] at hfs
    exact fieldsKeysAllowed_insertFieldSorted al k0 (canonValue v0) (canonFields r0) hfs.1
      (fieldsKeysAllowed_canonFields al r0 hfs.2)

theorem netpolRulesSchemaOkAux_of_props : ∀ {seen : List Int} {fs : Fields},
    (∀ k v, fs.get k = some v → isRuleKey k = true ∧ ∃ rec, v = .record rec ∧ netpolRuleSchemaOk rec = true ∧
      ∃ ord, rec.get "order" = some (.int ord) ∧ ord ∉ seen) →
    (∀ k1 k2 rec1 rec2 o1 o2, fs.get k1 = some (.record rec1) → fs.get k2 = some (.record rec2) →
      k1 ≠ k2 → rec1.get "order" = some (.int o1) → rec2.get "order" = some (.int o2) → o1 ≠ o2) →
    fs.keysDistinct = true →
    netpolRulesSchemaOkAux seen fs = true
  | _, .nil, _, _, _ => rfl
  | seen, .cons k v rest, hprop, huniqOrd, hkd => by
    simp only [Fields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hkd
    obtain ⟨hkOk, rec, rfl, hrecOk, ord, hordG, hnotS⟩ := hprop k v (by simp [Fields.get])
    have hnotC : seen.contains ord = false := list_contains_eq_false_iff.mpr hnotS
    simp only [netpolRulesSchemaOkAux, hkOk, hrecOk, Bool.not_true, Bool.or_self, hordG, hnotC]
    apply netpolRulesSchemaOkAux_of_props
    · intro k' v' hg'
      have hne : k' ≠ k := fun heq => by rw [heq, hkd.1] at hg'; cases hg'
      obtain ⟨hk'Ok, rec', rfl, hrec'Ok, ord', hord'G, hnotS'⟩ := hprop k' v' (by simp [Fields.get, Ne.symm hne, hg'])
      refine ⟨hk'Ok, rec', rfl, hrec'Ok, ord', hord'G, ?_⟩
      intro hm; rcases List.mem_cons.mp hm with rfl | hms
      · exact huniqOrd k k' rec rec' ord' ord' (by simp [Fields.get]) (by simp [Fields.get, Ne.symm hne, hg'])
          (Ne.symm hne) hordG hord'G rfl
      · exact hnotS' hms
    · intro k1 k2 rec1 rec2 o1 o2 hg1 hg2 hne ho1 ho2
      have hne1 : k1 ≠ k := fun heq => by rw [heq, hkd.1] at hg1; cases hg1
      have hne2 : k2 ≠ k := fun heq => by rw [heq, hkd.1] at hg2; cases hg2
      exact huniqOrd k1 k2 rec1 rec2 o1 o2 (by simp [Fields.get, Ne.symm hne1, hg1])
        (by simp [Fields.get, Ne.symm hne2, hg2]) hne ho1 ho2
    · exact hkd.2

theorem collectFields_insertFieldSorted_eq (p : List String) (k : String) (v : Value)
    (hv : Nayutar.Refs.collectValue (p ++ [k]) v = []) :
    ∀ (fs : Fields), Nayutar.Refs.collectFields p (insertFieldSorted k v fs) = Nayutar.Refs.collectFields p fs
  | .nil => by simp [insertFieldSorted, Nayutar.Refs.collectFields, hv]
  | .cons k' v' r' => by
    simp only [insertFieldSorted]
    split
    · simp [Nayutar.Refs.collectFields, hv]
    · simp [Nayutar.Refs.collectFields, collectFields_insertFieldSorted_eq p k v hv r']

theorem collectFields_insertFieldIfAbsent_eq (p : List String) (k : String) (v : Value)
    (hv : Nayutar.Refs.collectValue (p ++ [k]) v = []) (fs : Fields) :
    Nayutar.Refs.collectFields p (insertFieldIfAbsent k v fs) = Nayutar.Refs.collectFields p fs := by
  unfold insertFieldIfAbsent; split
  · rfl
  · exact collectFields_insertFieldSorted_eq p k v hv fs

theorem stripField_of_get_none {k : String} :
    ∀ {fs : Fields}, fs.get k = none → Nayutar.OrderedSet.stripField fs k = fs
  | .nil, _ => rfl
  | .cons k' v' rest, h => by
    simp only [Fields.get] at h
    split at h
    · cases h
    · rename_i hne
      simp only [Nayutar.OrderedSet.stripField, hne, ite_false]
      exact congrArg (Fields.cons k' v') (stripField_of_get_none h)

theorem stripField_insertFieldSorted_self {k : String} {v : Value} :
    ∀ {fs : Fields}, fs.get k = none →
    Nayutar.OrderedSet.stripField (insertFieldSorted k v fs) k = fs
  | .nil, _ => by simp [insertFieldSorted, Nayutar.OrderedSet.stripField]
  | .cons k' v' rest, h => by
    simp only [Fields.get] at h
    split at h
    · cases h
    · rename_i hne
      simp only [insertFieldSorted]
      split
      · simp only [Nayutar.OrderedSet.stripField, ite_true, hne, ite_false]
        exact congrArg (Fields.cons k' v') (stripField_of_get_none h)
      · simp only [Nayutar.OrderedSet.stripField, hne, ite_false]
        exact congrArg (Fields.cons k' v') (stripField_insertFieldSorted_self h)

theorem stripField_allGt {a t : String} : ∀ {fs : Fields},
    fieldsAllGt a fs → fieldsAllGt a (Nayutar.OrderedSet.stripField fs t)
  | .nil, _ => trivial
  | .cons k _ rest, h => by
    simp only [Nayutar.OrderedSet.stripField]
    split
    · exact stripField_allGt h.2
    · exact ⟨h.1, stripField_allGt h.2⟩

theorem stripField_sorted_and_tree (t : String) : ∀ {fs : Fields},
    fieldsSorted fs → fldsTreeSorted fs →
    fieldsSorted (Nayutar.OrderedSet.stripField fs t) ∧ fldsTreeSorted (Nayutar.OrderedSet.stripField fs t)
  | .nil, _, _ => ⟨trivial, trivial⟩
  | .cons k v rest, hs, ht => by
    obtain ⟨ihs, iht⟩ := stripField_sorted_and_tree t hs.2 ht.2
    simp only [Nayutar.OrderedSet.stripField]
    split
    · exact ⟨ihs, iht⟩
    · exact ⟨⟨stripField_allGt hs.1, ihs⟩, ⟨ht.1, iht⟩⟩

theorem containerToKeyedFields_treeSorted {c : ContainerSpecIR} (hc : ValidContainerSpec c) :
    valTreeSorted (.record (containerToKeyedFields c)) := by
  have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
      Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
    intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
  have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
      fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
    intro k o rest hgt hs; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
  have hstrT : ∀ (xs : List String), valsTreeSorted (stringsToValues xs) := by
    intro xs; induction xs with | nil => trivial | cons _ _ ih => exact ⟨trivial, ih⟩
  have hkvT : ∀ (xs : List (String × String)), fldsTreeSorted (kvToFields xs) := by
    intro xs; induction xs with | nil => trivial | cons _ _ ih => exact ⟨trivial, ih⟩
  have henvS : valTreeSorted (Value.record (kvToFields (sortKV c.env))) := by
    rw [sortKV_of_pairwise hc.envSorted]
    exact ⟨(kvToFields_unique_and_sorted hc.envSorted).1, hkvT c.env⟩
  unfold containerToKeyedFields
  refine ⟨hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) ⟨by decide,
      ⟨by decide, hoptAllGt (by decide) trivial⟩⟩))
    (hoptSorted (hoptAllGt (by decide) ⟨by decide, ⟨by decide, hoptAllGt (by decide) trivial⟩⟩)
      (hoptSorted ⟨by decide, ⟨by decide, hoptAllGt (by decide) trivial⟩⟩
        ⟨⟨by decide, hoptAllGt (by decide) trivial⟩,
          ⟨hoptAllGt (by decide) trivial, hoptSorted trivial trivial⟩⟩)),
    optField_ite_none_treeSorted (hstrT c.args)
      (optField_ite_none_treeSorted (hstrT c.command)
        (optField_ite_none_treeSorted henvS
          ⟨trivial, ⟨trivial, optField_map_treeSorted (fun _ => trivial) trivial⟩⟩))⟩

theorem containersSchemaOkAux_of_props : ∀ {seen : List Int} {fs : Fields},
    (∀ k v, fs.get k = some v → Nayutar.Netpol.isValidTenantName k = true ∧ ∃ rec, v = .record rec ∧ containerSpecSchemaOk rec = true ∧
      ∃ ord, rec.get "order" = some (.int ord) ∧ ord ∉ seen) →
    (∀ k1 k2 rec1 rec2 o1 o2, fs.get k1 = some (.record rec1) → fs.get k2 = some (.record rec2) →
      k1 ≠ k2 → rec1.get "order" = some (.int o1) → rec2.get "order" = some (.int o2) → o1 ≠ o2) →
    fs.keysDistinct = true →
    containersSchemaOkAux seen fs = true
  | _, .nil, _, _, _ => rfl
  | seen, .cons k v rest, hprop, huniqOrd, hkd => by
    simp only [Fields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hkd
    obtain ⟨hkOk, rec, rfl, hrecOk, ord, hordG, hnotS⟩ := hprop k v (by simp [Fields.get])
    have hnotC : seen.contains ord = false := list_contains_eq_false_iff.mpr hnotS
    simp only [containersSchemaOkAux, hkOk, hrecOk, Bool.not_true, Bool.or_self, hordG, hnotC]
    apply containersSchemaOkAux_of_props
    · intro k' v' hg'
      have hne : k' ≠ k := fun heq => by rw [heq, hkd.1] at hg'; cases hg'
      obtain ⟨hk'Ok, rec', rfl, hrec'Ok, ord', hord'G, hnotS'⟩ := hprop k' v' (by simp [Fields.get, Ne.symm hne, hg'])
      refine ⟨hk'Ok, rec', rfl, hrec'Ok, ord', hord'G, ?_⟩
      intro hm; rcases List.mem_cons.mp hm with rfl | hms
      · exact huniqOrd k k' rec rec' ord' ord' (by simp [Fields.get]) (by simp [Fields.get, Ne.symm hne, hg'])
          (Ne.symm hne) hordG hord'G rfl
      · exact hnotS' hms
    · intro k1 k2 rec1 rec2 o1 o2 hg1 hg2 hne ho1 ho2
      have hne1 : k1 ≠ k := fun heq => by rw [heq, hkd.1] at hg1; cases hg1
      have hne2 : k2 ≠ k := fun heq => by rw [heq, hkd.1] at hg2; cases hg2
      exact huniqOrd k1 k2 rec1 rec2 o1 o2 (by simp [Fields.get, Ne.symm hne1, hg1])
        (by simp [Fields.get, Ne.symm hne2, hg2]) hne ho1 ho2
    · exact hkd.2

theorem collectFields_stripField_nil (k : String) :
    ∀ {fs : Fields} {p : List String}, Nayutar.Refs.collectFields p fs = [] →
    Nayutar.Refs.collectFields p (Nayutar.OrderedSet.stripField fs k) = []
  | .nil, _, _ => rfl
  | .cons k' v' rest, p, h => by
    simp only [Nayutar.Refs.collectFields, List.append_eq_nil_iff] at h
    simp only [Nayutar.OrderedSet.stripField]
    split
    · exact collectFields_stripField_nil k h.2
    · simp [Nayutar.Refs.collectFields, h.1, collectFields_stripField_nil k h.2]

theorem collectFields_completeMountsFields_nil :
    ∀ {p : List String} {mfs : Fields},
    Nayutar.Refs.collectFields p mfs = [] →
    Nayutar.Refs.collectFields p (completeMountsFields mfs) = []
  | _, .nil, _ => rfl
  | p, .cons k v rest, h => by
    simp only [Nayutar.Refs.collectFields, List.append_eq_nil_iff] at h
    cases v with
    | record rfs =>
      simp only [completeMountsFields, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, List.append_eq_nil_iff]
      exact ⟨by unfold completeMountFields; rw [collectFields_insertFieldIfAbsent_eq _ _ _ rfl]; exact h.1,
        collectFields_completeMountsFields_nil h.2⟩
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp [completeMountsFields, Nayutar.Refs.collectFields, h.1, collectFields_completeMountsFields_nil h.2]

theorem collectFields_completeContainerFields_nil :
    ∀ {p : List String} {cfs : Fields},
    Nayutar.Refs.collectFields p cfs = [] →
    Nayutar.Refs.collectFields p (completeContainerFields cfs) = []
  | _, .nil, _ => rfl
  | p, .cons k v rest, h => by
    simp only [Nayutar.Refs.collectFields, List.append_eq_nil_iff] at h
    unfold completeContainerFields
    simp only [updateFieldValue]
    split
    · cases v with
      | record mfs =>
        simp [Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, collectFields_completeMountsFields_nil h.1, h.2]
      | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
        simp [Nayutar.Refs.collectFields, h.1, h.2]
    · simp only [Nayutar.Refs.collectFields, List.append_eq_nil_iff]
      exact ⟨h.1, collectFields_completeContainerFields_nil h.2⟩

theorem collectFields_completeContainersFields_nil :
    ∀ {p : List String} {cfs : Fields},
    Nayutar.Refs.collectFields p cfs = [] →
    Nayutar.Refs.collectFields p (completeContainersFields cfs) = []
  | _, .nil, _ => rfl
  | p, .cons k v rest, h => by
    simp only [Nayutar.Refs.collectFields, List.append_eq_nil_iff] at h
    cases v with
    | record rfs =>
      simp [completeContainersFields, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
        collectFields_completeContainerFields_nil h.1, collectFields_completeContainersFields_nil h.2]
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp [completeContainersFields, Nayutar.Refs.collectFields, h.1, collectFields_completeContainersFields_nil h.2]

theorem stripField_completeContainerFields : ∀ (fs : Fields),
    Nayutar.OrderedSet.stripField (completeContainerFields fs) Nayutar.OrderedSet.orderField =
      completeContainerFields (Nayutar.OrderedSet.stripField fs Nayutar.OrderedSet.orderField)
  | .nil => rfl
  | .cons k v rest => by
    unfold completeContainerFields
    simp only [updateFieldValue, Nayutar.OrderedSet.stripField]
    by_cases hkm : k = "mounts"
    · subst hkm
      have hne : "mounts" ≠ Nayutar.OrderedSet.orderField := by decide
      simp [hne, Nayutar.OrderedSet.stripField, updateFieldValue]
    · by_cases hko : k = Nayutar.OrderedSet.orderField
      · subst hko
        simp only [hkm, ite_false, ite_true]
        exact stripField_completeContainerFields rest
      · simp only [hkm, hko, ite_false, updateFieldValue, Nayutar.OrderedSet.stripField]
        exact congrArg (Fields.cons k v) (stripField_completeContainerFields rest)

theorem insertEntry_map_value (f : Fields → Fields) (e : Nayutar.OrderedSet.Entry) :
    ∀ (xs : List Nayutar.OrderedSet.Entry),
    Nayutar.OrderedSet.insertEntry { e with value := f e.value } (xs.map (fun x => { x with value := f x.value })) =
      (Nayutar.OrderedSet.insertEntry e xs).map (fun x => { x with value := f x.value })
  | [] => rfl
  | x :: xs => by
    simp only [List.map_cons, Nayutar.OrderedSet.insertEntry]
    split
    · rfl
    · simp [insertEntry_map_value f e xs]

theorem sortEntries_map_value (f : Fields → Fields) :
    ∀ (xs : List Nayutar.OrderedSet.Entry),
    Nayutar.OrderedSet.sortEntries (xs.map (fun x => { x with value := f x.value })) =
      (Nayutar.OrderedSet.sortEntries xs).map (fun x => { x with value := f x.value })
  | [] => rfl
  | x :: xs => by
    simp only [List.map_cons, Nayutar.OrderedSet.sortEntries, sortEntries_map_value f xs, insertEntry_map_value]

theorem extractEntries_completeContainersFields :
    ∀ {cfs : Fields} {raw : List Nayutar.OrderedSet.Entry},
    Nayutar.OrderedSet.extractEntries cfs = some raw →
    Nayutar.OrderedSet.extractEntries (completeContainersFields cfs) =
      some (raw.map (fun e => { e with value := completeContainerFields e.value }))
  | .nil, raw, h => by simp [Nayutar.OrderedSet.extractEntries] at h; subst h; rfl
  | .cons k v rest, raw, h => by
    simp only [Nayutar.OrderedSet.extractEntries] at h
    split at h; · cases h
    rename_i hvk
    cases v with
    | record rec =>
      dsimp only at h
      cases hord : rec.get Nayutar.OrderedSet.orderField with
      | none => rw [hord] at h; cases h
      | some ov =>
        cases ov with
        | int ord =>
          rw [hord] at h; dsimp only at h
          split at h; · cases h
          rename_i hin
          cases htl : Nayutar.OrderedSet.extractEntries rest with
          | none => rw [htl] at h; cases h
          | some tail =>
            rw [htl] at h; cases h
            have hord' : (completeContainerFields rec).get Nayutar.OrderedSet.orderField = some (.int ord) := by
              unfold completeContainerFields
              rw [updateFieldValue_get_ne (by decide : Nayutar.OrderedSet.orderField ≠ "mounts"), hord]
            simp only [completeContainersFields, Nayutar.OrderedSet.extractEntries, hvk, hord', hin,
              extractEntries_completeContainersFields htl, stripField_completeContainerFields, List.map_cons,
              Bool.false_eq_true, ite_false]
        | _ => rw [hord] at h; cases h
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ => cases h

theorem entries_completeContainersFields {cfs : Fields} {es : List Nayutar.OrderedSet.Entry}
    (hs : fieldsSorted cfs) (ht : fldsTreeSorted cfs)
    (h : Nayutar.OrderedSet.entries cfs = .ok es) :
    Nayutar.OrderedSet.entries (completeContainersFields cfs) =
      .ok (es.map (fun e => { e with value := completeContainerFields e.value })) := by
  have hcT : valTreeSorted (.record (completeContainersFields cfs)) :=
    ⟨(completeContainersFields_preserves_sorted hs).1, completeContainersFields_treeSorted ht⟩
  have hcU : (Value.record (completeContainersFields cfs)).unique = true := valUnique_of_sorted _ hcT
  unfold Nayutar.OrderedSet.entries at h ⊢
  split at h; · cases h
  cases hex : Nayutar.OrderedSet.extractEntries cfs with
  | none => rw [hex] at h; cases h
  | some raw =>
    rw [hex] at h; dsimp only at h
    split at h; · cases h
    rename_i hnd
    cases h
    have hmapOrd : (raw.map (fun e => { e with value := completeContainerFields e.value })).map Nayutar.OrderedSet.Entry.order =
        raw.map Nayutar.OrderedSet.Entry.order := by
      simp [List.map_map, Function.comp]
    simp only [hcU, Bool.not_true, Bool.false_eq_true, ite_false,
      extractEntries_completeContainersFields hex, hmapOrd, hnd, sortEntries_map_value]

theorem extractCompletedContainer_roundtrip {c : ContainerSpecIR} (hc : ValidContainerSpec c) :
    extractCompletedContainer c.name (completeContainerFields (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name")) =
      (c, false) := by
  have hoptGet : ∀ (q k : String) (o : Option Value) (rest : Fields),
      (Nayutar.Envelope.optField k o rest).get q =
        if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
  have hstripGet : ∀ (q : String), q ≠ "name" →
      (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name").get q = (containerToKeyedFields c).get q :=
    fun _ hq => stripField_get_ne hq _
  let cf := completeContainerFields (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name")
  have hcf_ne : ∀ (q : String), q ≠ "mounts" → q ≠ "name" → cf.get q = (containerToKeyedFields c).get q := by
    intro q h1 h2; unfold cf completeContainerFields
    rw [updateFieldValue_get_ne h1, hstripGet q h2]
  have hgImg : cf.get "image" = some (.str c.image) := by
    rw [hcf_ne "image" (by decide) (by decide)]
    unfold containerToKeyedFields
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; simp [Fields.get]
  have hgCmd : cf.get "command" = if c.command.isEmpty then none else some (.list (stringsToValues c.command)) := by
    rw [hcf_ne "command" (by decide) (by decide)]
    unfold containerToKeyedFields
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases c.command with
    | nil =>
      simp only [List.isEmpty_nil, ite_true]
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "image" ≠ "command"), (by decide : "name" ≠ "command"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]; rfl
    | cons _ _ => rfl
  have hgArgs : cf.get "args" = if c.args.isEmpty then none else some (.list (stringsToValues c.args)) := by
    rw [hcf_ne "args" (by decide) (by decide)]
    unfold containerToKeyedFields
    rw [hoptGet, ite_pos' rfl]
    cases c.args with
    | nil =>
      simp only [List.isEmpty_nil, ite_true]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "image" ≠ "args"), (by decide : "name" ≠ "args"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]; rfl
    | cons _ _ => rfl
  have hgEnv : cf.get "env" = if c.env.isEmpty then none else some (.record (kvToFields c.env)) := by
    rw [hcf_ne "env" (by decide) (by decide)]
    unfold containerToKeyedFields
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    rw [sortKV_of_pairwise hc.envSorted]
    cases c.env with
    | nil =>
      simp only [List.isEmpty_nil, ite_true, Fields.get, (by decide : "image" ≠ "env"), (by decide : "name" ≠ "env"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]; rfl
    | cons _ _ => rfl
  have hgWd : cf.get "workingDir" = c.workingDir.map Value.str := by
    rw [hcf_ne "workingDir" (by decide) (by decide)]
    unfold containerToKeyedFields
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "image" ≠ "workingDir"), (by decide : "name" ≠ "workingDir"), ite_false]
    rw [hoptGet, ite_pos' rfl]; cases c.workingDir <;> rfl
  have hgMnt : cf.get "mounts" = none := by
    unfold cf completeContainerFields
    rw [updateFieldValue_get_self, hstripGet "mounts" (by decide)]
    unfold containerToKeyedFields
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "image" ≠ "mounts"), (by decide : "name" ≠ "mounts"), ite_false]
    rw [hoptGet, ite_neg' (by decide)]; rfl
  have hexStr : ∀ (xs : List String), extractStringList (stringsToValues xs) = xs := by
    intro xs; induction xs with
    | nil => rfl
    | cons s ss ih => simp only [stringsToValues, List.map_cons, listToValues, extractStringList]; exact congrArg (List.cons s) ih
  have hexKV : ∀ (xs : List (String × String)), extractKVFields (kvToFields xs) = xs := by
    intro xs; induction xs with
    | nil => rfl
    | cons p ps ih => rcases p with ⟨k, v⟩; simp only [kvToFields, extractKVFields, ih]
  have huEnv : c.env.any (fun p => containsDollarParen p.2) = false := by
    cases h : c.env.any (fun p => containsDollarParen p.2) with
    | false => rfl
    | true =>
      rcases List.any_eq_true.mp h with ⟨p, hp, hcd⟩
      rw [hc.envNoDollar p hp] at hcd; cases hcd
  unfold extractCompletedContainer
  change (let image := match cf.get "image" with | some (.str s) => s | _ => ""
    let command := match cf.get "command" with | some (.list vs) => extractStringList vs | _ => []
    let args := match cf.get "args" with | some (.list vs) => extractStringList vs | _ => []
    let env := match cf.get "env" with | some (.record efs) => extractKVFields efs | _ => []
    let uEnv := env.any (fun p => containsDollarParen p.2)
    let uMounts :=
      match cf.get "mounts" with
      | some (.record .nil) => false
      | some (.record _) => true
      | _ => false
    let workingDir := match cf.get "workingDir" with | some (.str w) => some w | _ => none
    ({ name := c.name, image := image, command := command, args := args, env := env, workingDir := workingDir },
     uEnv || uMounts)) = (c, false)
  dsimp only
  rw [hgImg, hgCmd, hgArgs, hgEnv, hgWd, hgMnt]
  have hcmdEq : (match if c.command.isEmpty then none else some (Value.list (stringsToValues c.command)) with
      | some (.list vs) => extractStringList vs | _ => []) = c.command := by
    cases c.command <;> simp [hexStr]
  have hargEq : (match if c.args.isEmpty then none else some (Value.list (stringsToValues c.args)) with
      | some (.list vs) => extractStringList vs | _ => []) = c.args := by
    cases c.args <;> simp [hexStr]
  have henvEq : (match if c.env.isEmpty then none else some (Value.record (kvToFields c.env)) with
      | some (.record efs) => extractKVFields efs | _ => []) = c.env := by
    cases c.env <;> simp [hexKV]
  have hwdEq : (match c.workingDir.map Value.str with | some (.str w) => some w | _ => none) = c.workingDir := by
    cases c.workingDir <;> rfl
  simp only [hcmdEq, hargEq, henvEq, hwdEq, huEnv, Bool.or_self]

theorem fieldsKeysAllowed_insertFieldIfAbsent (al : List String) (k : String) (v : Value) (fs : Fields)
    (hk : al.contains k = true) (hfs : fieldsKeysAllowed al fs = true) :
    fieldsKeysAllowed al (insertFieldIfAbsent k v fs) = true := by
  unfold insertFieldIfAbsent
  split
  · exact hfs
  · exact fieldsKeysAllowed_insertFieldSorted al k v fs hk hfs

theorem fieldsKeysAllowed_updateFieldValue (al : List String) (target : String) (f : Value → Value) :
    ∀ (fs : Fields), fieldsKeysAllowed al fs = true → fieldsKeysAllowed al (updateFieldValue target f fs) = true
  | .nil, _ => rfl
  | .cons k v rest, hfs => by
    simp only [fieldsKeysAllowed, Bool.and_eq_true] at hfs
    simp only [updateFieldValue]
    split <;> simp [fieldsKeysAllowed, List.contains_iff_mem.mp hfs.1, hfs.2, fieldsKeysAllowed_updateFieldValue al target f rest hfs.2]

theorem fieldsKeysAllowed_completeUnitTemplateFields (al : List String) (tf : Fields)
    (h1 : al.contains "backoffBaseMs" = true) (h2 : al.contains "backoffMaxMs" = true)
    (h3 : al.contains "backoffResetMs" = true) (h4 : al.contains "restart" = true)
    (h5 : al.contains "runtimeClass" = true) (h6 : al.contains "stopGraceMs" = true)
    (hfs : fieldsKeysAllowed al tf = true) :
    fieldsKeysAllowed al (completeUnitTemplateFields tf) = true := by
  unfold completeUnitTemplateFields; dsimp only
  exact fieldsKeysAllowed_insertFieldIfAbsent _ _ _ _ h6
    (fieldsKeysAllowed_insertFieldIfAbsent _ _ _ _ h5
      (fieldsKeysAllowed_insertFieldIfAbsent _ _ _ _ h4
        (fieldsKeysAllowed_insertFieldIfAbsent _ _ _ _ h3
          (fieldsKeysAllowed_insertFieldIfAbsent _ _ _ _ h2
            (fieldsKeysAllowed_insertFieldIfAbsent _ _ _ _ h1
              (fieldsKeysAllowed_updateFieldValue _ _ _ _ hfs))))))

theorem completeUnitTemplateFields_get_ne {q : String}
    (h1 : q ≠ "containers") (h2 : q ≠ "backoffBaseMs") (h3 : q ≠ "backoffMaxMs")
    (h4 : q ≠ "backoffResetMs") (h5 : q ≠ "restart") (h6 : q ≠ "runtimeClass")
    (h7 : q ≠ "stopGraceMs") (tf : Fields) :
    (completeUnitTemplateFields tf).get q = tf.get q := by
  unfold completeUnitTemplateFields; dsimp only
  rw [insertFieldIfAbsent_get_ne h7, insertFieldIfAbsent_get_ne h6, insertFieldIfAbsent_get_ne h5,
    insertFieldIfAbsent_get_ne h4, insertFieldIfAbsent_get_ne h3, insertFieldIfAbsent_get_ne h2,
    updateFieldValue_get_ne h1]

theorem mountSchemaOk_completeMountFields (m : Fields) (hm : mountSchemaOk m = true) :
    mountSchemaOk (completeMountFields m) = true := by
  unfold mountSchemaOk at hm ⊢
  simp only [Bool.and_eq_true] at hm ⊢
  obtain ⟨⟨⟨⟨ha, hsrc⟩, hdst⟩, htyp⟩, hopt⟩ := hm
  unfold completeMountFields
  refine ⟨⟨⟨⟨fieldsKeysAllowed_insertFieldIfAbsent _ "type" _ m (by decide) ha, ?_⟩, ?_⟩, ?_⟩, ?_⟩
  · rw [insertFieldIfAbsent_get_ne (by decide)]; exact hsrc
  · rw [insertFieldIfAbsent_get_ne (by decide)]; exact hdst
  · rw [insertFieldIfAbsent_get_self]
    cases hg : m.get "type" with
    | none => decide
    | some v => rw [hg] at htyp; exact htyp
  · rw [insertFieldIfAbsent_get_ne (by decide)]; exact hopt

theorem mountsSchemaOkAux_completeMountsFields : ∀ (seen : List String) (mfs : Fields),
    mountsSchemaOkAux seen mfs = true → mountsSchemaOkAux seen (completeMountsFields mfs) = true
  | _, .nil, _ => rfl
  | seen, .cons k v rest, h => by
    cases v with
    | record rec =>
      simp only [mountsSchemaOkAux] at h
      split at h
      · cases h
      · rename_i hok
        simp only [Bool.or_eq_true, Bool.not_eq_true', not_or, Bool.not_eq_false] at hok
        have hrecOk := mountSchemaOk_completeMountFields rec hok.2
        have hdstEq : (completeMountFields rec).get "destination" = rec.get "destination" := by
          unfold completeMountFields; exact insertFieldIfAbsent_get_ne (by decide) _ _
        simp only [completeMountsFields, mountsSchemaOkAux, hok.1, hrecOk, Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false, hdstEq]
        cases hg : rec.get "destination" with
        | none => rw [hg] at h; cases h
        | some dv =>
          rw [hg] at h
          cases dv with
          | str dst =>
            simp only [Bool.and_eq_true] at h ⊢
            exact ⟨h.1, mountsSchemaOkAux_completeMountsFields (dst :: seen) rest h.2⟩
          | _ => cases h
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp [mountsSchemaOkAux] at h

theorem completeMountsFields_length : ∀ (mfs : Fields),
    (completeMountsFields mfs).length = mfs.length
  | .nil => rfl
  | .cons _ v rest => by cases v <;> simp [completeMountsFields, Fields.length, completeMountsFields_length rest]

theorem containerSpecSchemaOk_completeContainerFields (c : Fields) (hc : containerSpecSchemaOk c = true) :
    containerSpecSchemaOk (completeContainerFields c) = true := by
  unfold containerSpecSchemaOk at hc ⊢
  simp only [Bool.and_eq_true] at hc ⊢
  obtain ⟨⟨⟨⟨⟨⟨⟨ha, hord⟩, himg⟩, hcmd⟩, harg⟩, henv⟩, hmnt⟩, hwd⟩ := hc
  unfold completeContainerFields
  refine ⟨⟨⟨⟨⟨⟨⟨fieldsKeysAllowed_updateFieldValue _ "mounts" _ c ha, ?_⟩, ?_⟩, ?_⟩, ?_⟩, ?_⟩, ?_⟩, ?_⟩
  · rw [updateFieldValue_get_ne (by decide)]; exact hord
  · rw [updateFieldValue_get_ne (by decide)]; exact himg
  · rw [updateFieldValue_get_ne (by decide)]; exact hcmd
  · rw [updateFieldValue_get_ne (by decide)]; exact harg
  · rw [updateFieldValue_get_ne (by decide)]; exact henv
  · rw [updateFieldValue_get_self]
    cases hg : c.get "mounts" with
    | none => rfl
    | some v =>
      rw [hg] at hmnt
      cases v with
      | record mfs =>
        simp only [Option.map_some, mountsMapSchemaOk, Bool.and_eq_true] at hmnt ⊢
        exact ⟨by rw [completeMountsFields_length]; exact hmnt.1, mountsSchemaOkAux_completeMountsFields [] mfs hmnt.2⟩
      | _ => simp [mountsMapSchemaOk] at hmnt
  · rw [updateFieldValue_get_ne (by decide)]; exact hwd

theorem containersSchemaOkAux_completeContainersFields : ∀ (seen : List Int) (cfs : Fields),
    containersSchemaOkAux seen cfs = true → containersSchemaOkAux seen (completeContainersFields cfs) = true
  | _, .nil, _ => rfl
  | seen, .cons k v rest, h => by
    cases v with
    | record rec =>
      simp only [containersSchemaOkAux] at h
      split at h
      · cases h
      · rename_i hok
        simp only [Bool.or_eq_true, Bool.not_eq_true', not_or, Bool.not_eq_false] at hok
        have hrecOk := containerSpecSchemaOk_completeContainerFields rec hok.2
        have hordEq : (completeContainerFields rec).get "order" = rec.get "order" := by
          unfold completeContainerFields; exact updateFieldValue_get_ne (by decide) _ _
        simp only [completeContainersFields, containersSchemaOkAux, hok.1, hrecOk, Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false, hordEq]
        cases hg : rec.get "order" with
        | none => rw [hg] at h; cases h
        | some ov =>
          rw [hg] at h
          cases ov with
          | int ord =>
            simp only [Bool.and_eq_true] at h ⊢
            exact ⟨h.1, containersSchemaOkAux_completeContainersFields (ord :: seen) rest h.2⟩
          | _ => cases h
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp [containersSchemaOkAux] at h

theorem containersMapSchemaOk_completeContainersFields (cfs : Fields)
    (h : containersMapSchemaOk (some (.record cfs)) = true) :
    containersMapSchemaOk (some (.record (completeContainersFields cfs))) = true := by
  unfold containersMapSchemaOk at h ⊢
  simp only [Bool.and_eq_true] at h ⊢
  exact ⟨by rw [completeContainersFields_length]; exact h.1, containersSchemaOkAux_completeContainersFields [] cfs h.2⟩

theorem unitTemplateFieldsOk_completeUnitTemplateFields_of_noBackoff (tf : Fields)
    (h : unitTemplateFieldsOk tf = true)
    (hbb : tf.get "backoffBaseMs" = none) (hbm : tf.get "backoffMaxMs" = none) :
    unitTemplateFieldsOk (completeUnitTemplateFields tf) = true := by
  unfold unitTemplateFieldsOk at h ⊢
  simp only [Bool.and_eq_true] at h ⊢
  obtain ⟨⟨⟨⟨⟨⟨⟨hcs, hrc⟩, hrst⟩, hgr⟩, hbbOk⟩, hbmOk⟩, hbrOk⟩, _⟩ := h
  let ctf := completeUnitTemplateFields tf
  have hgC : ctf.get "containers" = (tf.get "containers").map (fun v =>
      match v with | .record cfs => .record (completeContainersFields cfs) | x => x) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_self]
    rfl
  have hgRC : ctf.get "runtimeClass" = match tf.get "runtimeClass" with | some w => some w | none => some (.str defaultRuntimeClass) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases tf.get "runtimeClass" <;> rfl
  have hgRst : ctf.get "restart" = match tf.get "restart" with | some w => some w | none => some (.enum defaultRestartEnum) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases tf.get "restart" <;> rfl
  have hgGr : ctf.get "stopGraceMs" = match tf.get "stopGraceMs" with | some w => some w | none => some (.int defaultStopGraceMs) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases tf.get "stopGraceMs" <;> rfl
  have hgBB : ctf.get "backoffBaseMs" = some (.int defaultBackoffBaseMs) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      updateFieldValue_get_ne (by decide), hbb]
  have hgBM : ctf.get "backoffMaxMs" = some (.int defaultBackoffMaxMs) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide), hbm]
  have hgBR : ctf.get "backoffResetMs" = match tf.get "backoffResetMs" with | some w => some w | none => some (.int defaultBackoffResetMs) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases tf.get "backoffResetMs" <;> rfl
  change (((((((containersMapSchemaOk (ctf.get "containers") = true ∧ _) ∧ _) ∧ _) ∧ _) ∧ _) ∧ _) ∧ backoffNonDecreasingOk ctf = true)
  refine ⟨⟨⟨⟨⟨⟨⟨?_, ?_⟩, ?_⟩, ?_⟩, ?_⟩, ?_⟩, ?_⟩, ?_⟩
  · rw [hgC]
    cases g : tf.get "containers" with
    | none => rw [g] at hcs; cases hcs
    | some v =>
      rw [g] at hcs
      cases v with
      | record cfs => exact containersMapSchemaOk_completeContainersFields cfs hcs
      | _ => cases hcs
  · rw [hgRC]
    cases g : tf.get "runtimeClass" with
    | none => decide
    | some v => rw [g] at hrc; exact hrc
  · rw [hgRst]
    cases g : tf.get "restart" with
    | none => decide
    | some v => rw [g] at hrst; exact hrst
  · rw [hgGr]
    cases g : tf.get "stopGraceMs" with
    | none => decide
    | some v => rw [g] at hgr; exact hgr
  · rw [hgBB]; decide
  · rw [hgBM]; decide
  · rw [hgBR]
    cases g : tf.get "backoffResetMs" with
    | none => decide
    | some v => rw [g] at hbrOk; exact hbrOk
  · unfold backoffNonDecreasingOk; rw [hgBB, hgBM]; decide

theorem unitTemplateSchemaOk_completeUnitTemplateFields_of_noBackoff (tf : Fields)
    (h : unitTemplateSchemaOk tf = true)
    (hbb : tf.get "backoffBaseMs" = none) (hbm : tf.get "backoffMaxMs" = none) :
    unitTemplateSchemaOk (completeUnitTemplateFields tf) = true := by
  unfold unitTemplateSchemaOk at h ⊢
  simp only [Bool.and_eq_true] at h ⊢
  exact ⟨fieldsKeysAllowed_completeUnitTemplateFields _ tf (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) h.1,
    unitTemplateFieldsOk_completeUnitTemplateFields_of_noBackoff tf h.2 hbb hbm⟩

theorem validateKindSchema_complete_workload (mv : Value) (sf tf : Fields) (rest : Fields)
    (hvs : validateKindSchema .workload (.record (.cons "meta" mv (.cons "spec" (.record sf) rest))) = .ok ())
    (htf : sf.get "template" = some (.record tf))
    (hbb : tf.get "backoffBaseMs" = none) (hbm : tf.get "backoffMaxMs" = none) :
    validateKindSchema .workload (completeKindSchema .workload (.record (.cons "meta" mv (.cons "spec" (.record sf) rest)))) = .ok () := by
  unfold validateKindSchema at hvs
  simp only [Fields.get, (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"),
    (by decide : "spec" ≠ "status"), ite_false, ite_true] at hvs
  split at hvs
  · cases hvs
  · split at hvs
    · split at hvs <;> cases hvs
    · rename_i h1 h2
      simp only [Bool.or_eq_true, Bool.not_eq_true', not_or, Bool.not_eq_false] at h1 h2
      obtain ⟨hsp, hst⟩ := h1
      have hrf : specSchemaRefTargetsOk .workload (some (.record sf)) = true := h2
      unfold specSchemaStructOk at hsp
      simp only [Bool.and_eq_true] at hsp
      obtain ⟨⟨⟨ha, hrep⟩, htm⟩, hrefs⟩ := hsp
      rw [htf] at htm; dsimp only at htm
      have htfC := unitTemplateSchemaOk_completeUnitTemplateFields_of_noBackoff tf htm hbb hbm
      let f : Value → Value := fun tv => match tv with | .record tf => .record (completeUnitTemplateFields tf) | x => x
      let csf := updateFieldValue "template" f sf
      have hspC : specSchemaStructOk .workload (some (.record csf)) = true := by
        unfold specSchemaStructOk
        simp only [Bool.and_eq_true]
        refine ⟨⟨⟨fieldsKeysAllowed_updateFieldValue _ "template" f sf ha, ?_⟩, ?_⟩, ?_⟩
        · rw [updateFieldValue_get_ne (by decide)]; exact hrep
        · rw [updateFieldValue_get_self, htf]; exact htfC
        · rw [updateFieldValue_get_ne (by decide)]; exact hrefs
      have hrfC : specSchemaRefTargetsOk .workload (some (.record csf)) = true := by
        unfold specSchemaRefTargetsOk at hrf ⊢
        dsimp only at hrf ⊢
        rw [updateFieldValue_get_ne (by decide)]; exact hrf
      simp only [completeKindSchema, updateFieldValue, (by decide : "meta" ≠ "spec"), eq_self, ite_false, ite_true]
      have hval : ∀ (sp : Fields),
          specSchemaStructOk .workload (some (.record sp)) = true →
          statusSchemaStructOk .workload (rest.get "status") = true →
          specSchemaRefTargetsOk .workload (some (.record sp)) = true →
          validateKindSchema .workload (.record (.cons "meta" mv (.cons "spec" (.record sp) rest))) = .ok () := by
        intro sp hs1 hs2 hs3
        unfold validateKindSchema
        simp only [Fields.get, (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"),
          (by decide : "spec" ≠ "status"), ite_false, ite_true, hs1, hs2, hs3, Bool.not_true, Bool.or_self,
          Bool.false_eq_true]
      exact hval _ hspC hst hrfC

theorem validateKindSchema_complete_unit (mv : Value) (sf : Fields) (rest : Fields)
    (hvs : validateKindSchema .unit (.record (.cons "meta" mv (.cons "spec" (.record sf) rest))) = .ok ())
    (hbb : sf.get "backoffBaseMs" = none) (hbm : sf.get "backoffMaxMs" = none) :
    validateKindSchema .unit (completeKindSchema .unit (.record (.cons "meta" mv (.cons "spec" (.record sf) rest)))) = .ok () := by
  unfold validateKindSchema at hvs
  simp only [Fields.get, (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"),
    (by decide : "spec" ≠ "status"), ite_false, ite_true] at hvs
  split at hvs
  · cases hvs
  · split at hvs
    · split at hvs <;> cases hvs
    · rename_i h1 h2
      simp only [Bool.or_eq_true, Bool.not_eq_true', not_or, Bool.not_eq_false] at h1 h2
      obtain ⟨hsp, hst⟩ := h1
      have hrf : specSchemaRefTargetsOk .unit (some (.record sf)) = true := h2
      unfold specSchemaStructOk at hsp
      simp only [Bool.and_eq_true] at hsp
      obtain ⟨⟨⟨⟨ha, hown⟩, htf⟩, hrefs⟩, hpl⟩ := hsp
      let csf := completeUnitTemplateFields sf
      have hgOwn : csf.get "owner" = sf.get "owner" :=
        completeUnitTemplateFields_get_ne (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) sf
      have hgRefs : csf.get "refs" = sf.get "refs" :=
        completeUnitTemplateFields_get_ne (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) sf
      have hgPl : csf.get "placement" = sf.get "placement" :=
        completeUnitTemplateFields_get_ne (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) sf
      have hspC : specSchemaStructOk .unit (some (.record csf)) = true := by
        unfold specSchemaStructOk
        simp only [Bool.and_eq_true]
        refine ⟨⟨⟨⟨fieldsKeysAllowed_completeUnitTemplateFields _ sf (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) ha,
          by rw [hgOwn]; exact hown⟩,
          unitTemplateFieldsOk_completeUnitTemplateFields_of_noBackoff sf htf hbb hbm⟩,
          by rw [hgRefs]; exact hrefs⟩,
          by rw [hgPl]; exact hpl⟩
      have hrfC : specSchemaRefTargetsOk .unit (some (.record csf)) = true := by
        unfold specSchemaRefTargetsOk at hrf ⊢
        dsimp only at hrf ⊢
        rw [hgOwn, hgRefs]; exact hrf
      simp only [completeKindSchema, updateFieldValue, (by decide : "meta" ≠ "spec"), eq_self, ite_false, ite_true]
      unfold validateKindSchema
      simp only [Fields.get, (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"),
        (by decide : "spec" ≠ "status"), ite_false, ite_true]
      rw [show completeUnitTemplateFields sf = csf from rfl, hspC, hst, hrfC]
      rfl

theorem unitTemplate_canon_props {t : UnitTemplateIR} (ht : ValidUnitTemplate t) :
    let built := Nayutar.OrderedSet.buildFromItems 0 (t.containers.map containerToItem)
    encodeEnvelopeContainers t.containers = built ∧
    (Value.record (canonFields built)).unique = true ∧
    containersMapSchemaOk (some (.record (canonFields built))) = true ∧
    (∀ q, Nayutar.Refs.collectFields q (canonFields built) = []) ∧
    (∀ q, Nayutar.Refs.collectFields q (completeContainersFields (canonFields built)) = []) ∧
    (∀ (tf : Fields) (reqA : Bool),
      (reqA = true → t.restart = "always") →
      tf.get "containers" = some (.record (canonFields built)) →
      tf.get "restart" = some (.enum t.restart) →
      tf.get "runtimeClass" = some (.str t.runtimeClass) →
      tf.get "stopGraceMs" = some (.int t.stopGraceMs) →
      tf.get "backoffBaseMs" = none →
      tf.get "backoffMaxMs" = none →
      tf.get "backoffResetMs" = none →
      tf.get "devices" = none →
      tf.get "deviceTopology" = none →
      extractCompletedUnitTemplate (completeUnitTemplateFields tf) reqA = .ok (t, false)) := by
  intro built
  have hfk := fromKeyedSlice_containers_ok ht.containersLen.2 ht.containersNamesNodup ht.containersOk
  have hencEq : encodeEnvelopeContainers t.containers = built := by
    unfold encodeEnvelopeContainers; rw [hfk]
  have hfkItems : Nayutar.OrderedSet.fromItems (t.containers.map containerToItem) = .ok built := by
    unfold Nayutar.OrderedSet.fromKeyedSlice at hfk
    have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
    rw [hvkf] at hfk; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hfk
    rw [extractKeyedItems_containers ht.containersOk] at hfk; exact hfk
  obtain ⟨hbuiltU, esB, hentB, hlenB, hatB⟩ := Nayutar.OrderedSet.fromItems_entries_roundtrip _ built hfkItems
  have hcanBuiltU : (Value.record (canonFields built)).unique = true := canonValue_unique (.record built) hbuiltU
  have hcanBuiltT : valTreeSorted (.record (canonFields built)) := canonValue_treeSorted (.record built) hbuiltU
  have hbuiltEntInv := Nayutar.OrderedSet.entries_eqv_invariant built (canonFields built) hbuiltU hcanBuiltU
    (value_eqv_canon_right (.record built) hbuiltU)
  have hentCan : ∃ esC, Nayutar.OrderedSet.entries (canonFields built) = .ok esC := by
    cases hc : Nayutar.OrderedSet.entries (canonFields built) with
    | error e => have := (hbuiltEntInv.1 e).mpr hc; rw [hentB] at this; cases this
    | ok esC => exact ⟨esC, rfl⟩
  obtain ⟨esC, hEntC⟩ := hentCan
  obtain ⟨hlenBC, hatBC⟩ := hbuiltEntInv.2 esB esC hentB hEntC
  have hcanLen : (canonFields built).length = t.containers.length := by
    have h1 := (Nayutar.OrderedSet.entries_complete_and_sound (canonFields built) esC hEntC).1
    rw [← h1, ← hlenBC, hlenB, List.length_map]
  have hbuiltGet : ∀ {idx : Nat} {cs : List ContainerSpecIR} {k : String} {w : Value},
      (∀ c ∈ cs, ValidContainerSpec c) →
      (Nayutar.OrderedSet.buildFromItems idx (cs.map containerToItem)).get k = some w →
      ∃ (c : ContainerSpecIR) (j : Nat), c ∈ cs ∧ c.name = k ∧
        w = .record (.cons Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat (idx + j) + 1)))
          (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name")) ∧
        j < cs.length := by
    intro idx cs k w hcs hg
    induction cs generalizing idx with
    | nil => simp [Nayutar.OrderedSet.buildFromItems, Fields.get] at hg
    | cons c0 ct ih =>
      simp only [List.map_cons, Nayutar.OrderedSet.buildFromItems, containerToItem, Fields.get] at hg
      split at hg
      · rename_i heq; cases hg
        exact ⟨c0, 0, List.mem_cons_self, heq, rfl, Nat.zero_lt_succ _⟩
      · obtain ⟨c, j, hcm, hcn, hw, hj⟩ := ih (fun x hx => hcs x (List.mem_cons_of_mem c0 hx)) hg
        refine ⟨c, j + 1, List.mem_cons_of_mem c0 hcm, hcn, ?_, Nat.succ_lt_succ hj⟩
        have hadd : idx + 1 + j = idx + (j + 1) := by omega
        rw [← hadd]; exact hw
  have hcanSchema : containersMapSchemaOk (some (.record (canonFields built))) = true := by
    unfold containersMapSchemaOk
    simp only [hcanLen, ht.containersLen.1, ht.containersLen.2, and_self, decide_true, Bool.true_and]
    simp only [Value.unique, Bool.and_eq_true] at hbuiltU hcanBuiltU
    obtain ⟨_, _, _, _, hbG⟩ := canonFields_props built hbuiltU.1 hbuiltU.2
    apply containersSchemaOkAux_of_props _ _ hcanBuiltU.1
    · intro k v hg
      rw [hbG k] at hg
      cases hbg : built.get k with
      | none => rw [hbg] at hg; cases hg
      | some bv =>
        rw [hbg] at hg; cases hg
        obtain ⟨c, j, hcm, rfl, rfl, hj⟩ := hbuiltGet ht.containersOk hbg
        have hc := ht.containersOk c hcm
        have hordIn : Nayutar.OrderedSet.inInt64 (Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1)) = true := by
          have hmax : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
          have hmin : Nayutar.OrderedSet.minInt64 = -9223372036854775808 := rfl
          have hstep : Nayutar.OrderedSet.step = 10 := rfl
          have hmc : maxContainers = 32 := rfl
          have hlenLe := ht.containersLen.2
          rw [hmc] at hlenLe
          unfold Nayutar.OrderedSet.inInt64
          rw [hmin, hmax, hstep]
          simp only [decide_eq_true_eq, Int.ofNat_eq_natCast]; omega
        let s := Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name"
        have hsTS : fieldsSorted s ∧ fldsTreeSorted s :=
          stripField_sorted_and_tree "name" (containerToKeyedFields_treeSorted hc).1 (containerToKeyedFields_treeSorted hc).2
        have hsCan : canonFields s = s := canonFields_of_sorted s hsTS.1 hsTS.2
        have hrecEq : canonFields (.cons Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1))) s) =
            insertFieldSorted Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1))) s := by
          simp [canonFields, canonValue, hsCan]
        have hrecGet : ∀ q, (insertFieldSorted Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1))) s).get q =
            if q = Nayutar.OrderedSet.orderField then some (.int (Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1)))
            else if q = "name" then none else (containerToKeyedFields c).get q := by
          intro q
          by_cases hqo : q = Nayutar.OrderedSet.orderField
          · subst hqo; rw [insertFieldSorted_get_self s (containerToKeyedFields_props hc).2.2.1]; simp
          · rw [insertFieldSorted_get_ne hqo, ite_eq_right hqo]
            by_cases hqn : q = "name"
            · subst hqn; simp [s, stripField_get_self]
            · simp [hqn, s, stripField_get_ne hqn]
        have hoptGet : ∀ (q k : String) (o : Option Value) (rest : Fields),
            (Nayutar.Envelope.optField k o rest).get q =
              if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
          intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
        have hrecAllow : fieldsKeysAllowed ["order", "image", "command", "args", "env", "mounts", "workingDir"]
            (insertFieldSorted Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1))) s) = true := by
          apply fieldsKeysAllowed_insertFieldSorted _ _ _ _ (by decide)
          unfold s containerToKeyedFields
          cases c.args.isEmpty <;> cases c.command.isEmpty <;> cases c.env.isEmpty <;>
            cases c.workingDir <;>
            simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, fieldsKeysAllowed]
        have hstrOk : ∀ (xs : List String),
            optStringListOk false (if xs.isEmpty then none else some (.list (stringsToValues xs))) = true := by
          intro xs
          cases xs with
          | nil => rfl
          | cons s0 st =>
            simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, optStringListOk]
            have haux : ∀ (ys : List String), valuesAllStrings false (stringsToValues ys) = true := by
              intro ys; induction ys with
              | nil => rfl
              | cons _ _ ih =>
                simp only [stringsToValues, listToValues, List.map_cons, valuesAllStrings, Bool.not_false, Bool.true_or, Bool.true_and]
                exact ih
            exact haux (s0 :: st)
        have hcmdG : (containerToKeyedFields c).get "command" = if c.command.isEmpty then none else some (.list (stringsToValues c.command)) := by
          unfold containerToKeyedFields; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          cases c.command with
          | nil =>
            simp only [List.isEmpty_nil, ite_true]; rw [hoptGet, ite_neg' (by decide)]
            simp only [Fields.get, (by decide : "image" ≠ "command"), (by decide : "name" ≠ "command"), ite_false]
            rw [hoptGet, ite_neg' (by decide)]; rfl
          | cons _ _ => rfl
        have hargG : (containerToKeyedFields c).get "args" = if c.args.isEmpty then none else some (.list (stringsToValues c.args)) := by
          unfold containerToKeyedFields; rw [hoptGet, ite_pos' rfl]
          cases c.args with
          | nil =>
            simp only [List.isEmpty_nil, ite_true]; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
            simp only [Fields.get, (by decide : "image" ≠ "args"), (by decide : "name" ≠ "args"), ite_false]
            rw [hoptGet, ite_neg' (by decide)]; rfl
          | cons _ _ => rfl
        have himgG : (containerToKeyedFields c).get "image" = some (.str c.image) := by
          unfold containerToKeyedFields
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; simp [Fields.get]
        have henvG : (containerToKeyedFields c).get "env" = if c.env.isEmpty then none else some (.record (kvToFields c.env)) := by
          unfold containerToKeyedFields
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl, sortKV_of_pairwise hc.envSorted]
          cases c.env with
          | nil =>
            simp only [List.isEmpty_nil, ite_true, Fields.get, (by decide : "image" ≠ "env"), (by decide : "name" ≠ "env"), ite_false]
            rw [hoptGet, ite_neg' (by decide)]; rfl
          | cons _ _ => rfl
        have hmntG : (containerToKeyedFields c).get "mounts" = none := by
          unfold containerToKeyedFields
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
          simp only [Fields.get, (by decide : "image" ≠ "mounts"), (by decide : "name" ≠ "mounts"), ite_false]
          rw [hoptGet, ite_neg' (by decide)]; rfl
        have hwdG : (containerToKeyedFields c).get "workingDir" = c.workingDir.map Value.str := by
          unfold containerToKeyedFields
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
          simp only [Fields.get, (by decide : "image" ≠ "workingDir"), (by decide : "name" ≠ "workingDir"), ite_false]
          rw [hoptGet, ite_pos' rfl]; cases c.workingDir <;> rfl
        have henvOk : (match if c.env.isEmpty then none else some (Value.record (kvToFields c.env)) with
            | none => true | some (.record efs) => kvMapOk isEnvKey efs | some _ => false) = true := by
          cases c.env.isEmpty with
          | true => rfl
          | false =>
            have hkv : ∀ (xs : List (String × String)), (∀ p ∈ xs, isEnvKey p.1 = true) → kvMapOk isEnvKey (kvToFields xs) = true := by
              intro xs hxs; induction xs with
              | nil => rfl
              | cons p ps ih =>
                simp [kvToFields, kvMapOk, hxs p List.mem_cons_self, ih (fun q hq => hxs q (List.mem_cons_of_mem p hq))]
            exact hkv c.env hc.envKeysOk
        have hwdOk : optNonEmptyStrOk (c.workingDir.map Value.str) = true := by
          cases hwd : c.workingDir with
          | none => rfl
          | some w => simp [optNonEmptyStrOk, hc.wdOk w hwd]
        have hcsOk : containerSpecSchemaOk (insertFieldSorted Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1))) s) = true := by
          have himgB : (c.image != "") = true := bne_iff_ne.mpr hc.imageNe
          unfold containerSpecSchemaOk
          rw [hrecAllow, hrecGet "order", hrecGet "image", hrecGet "command", hrecGet "args",
            hrecGet "env", hrecGet "mounts", hrecGet "workingDir"]
          simp only [Nayutar.OrderedSet.orderField, ↓reduceIte,
            (by decide : "image" ≠ "order"), (by decide : "image" ≠ "name"),
            (by decide : "command" ≠ "order"), (by decide : "command" ≠ "name"),
            (by decide : "args" ≠ "order"), (by decide : "args" ≠ "name"),
            (by decide : "env" ≠ "order"), (by decide : "env" ≠ "name"),
            (by decide : "mounts" ≠ "order"), (by decide : "mounts" ≠ "name"),
            (by decide : "workingDir" ≠ "order"), (by decide : "workingDir" ≠ "name"),
            himgG, hcmdG, hargG, henvG, hmntG, hwdG]
          cases he : c.env.isEmpty <;>
            simp only [he, ite_true, ite_false, Bool.false_eq_true] at henvOk ⊢ <;>
            simp only [hordIn, reqNonEmptyStrOk, himgB, hstrOk, hwdOk, henvOk, mountsMapSchemaOk, Bool.and_true]
        refine ⟨hc.nameOk, insertFieldSorted Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1))) s,
          by dsimp only [canonValue]; exact congrArg Value.record hrecEq, hcsOk, Nayutar.OrderedSet.step * (Int.ofNat (0 + j) + 1), ?_, List.not_mem_nil⟩
        rw [hrecGet]; simp [Nayutar.OrderedSet.orderField]
    · intro k1 k2 rec1 rec2 o1 o2 hg1 hg2 hne ho1 ho2 heq
      subst heq
      obtain ⟨hstrOrd, hstrKey, _⟩ := Nayutar.OrderedSet.entries_strictly_sorted (canonFields built) esC hEntC
      obtain ⟨hlenC, hsoundC⟩ := Nayutar.OrderedSet.entries_complete_and_sound (canonFields built) esC hEntC
      have hfind : ∀ k r o, (canonFields built).get k = some (.record r) → r.get "order" = some (.int o) →
          ∃ e ∈ esC, e.key = k ∧ e.order = o := by
        intro k r o hgk hgo
        have hsub : ∀ z ∈ esC.map Nayutar.OrderedSet.Entry.key, z ∈ fieldsKeys (canonFields built) := by
          intro z hz; rcases List.mem_map.mp hz with ⟨e, he, rfl⟩
          obtain ⟨rr, hrr, _, _⟩ := hsoundC e he
          exact (mem_fieldsKeys_iff _ _).mpr (by simp [hrr])
        have hndEsAux : ∀ (xs : List Nayutar.OrderedSet.Entry),
            xs.Pairwise (fun a b => a.key ≠ b.key) → (xs.map Nayutar.OrderedSet.Entry.key).Nodup := by
          intro xs hpw; induction xs with
          | nil => exact List.Pairwise.nil
          | cons e0 et ih =>
            simp only [List.pairwise_cons] at hpw
            simp only [List.map_cons, List.nodup_cons]
            refine ⟨fun hm => ?_, ih hpw.2⟩
            rcases List.mem_map.mp hm with ⟨e1, he1, heq⟩
            exact hpw.1 e1 he1 heq.symm
        have hkIn := nodup_subset_eq_length (esC.map Nayutar.OrderedSet.Entry.key) (fieldsKeys (canonFields built))
          (hndEsAux esC hstrKey) (nodup_fieldsKeys _ hcanBuiltU.1) (by rw [List.length_map, fieldsKeys_length, hlenC]) hsub
          k ((mem_fieldsKeys_iff _ _).mpr (by simp [hgk]))
        rcases List.mem_map.mp hkIn with ⟨e, he, rfl⟩
        obtain ⟨rr, hrr, hor, _⟩ := hsoundC e he
        rw [hgk] at hrr; cases hrr; unfold Nayutar.OrderedSet.orderField at hor; rw [hgo] at hor; cases hor
        exact ⟨e, he, rfl, rfl⟩
      obtain ⟨e1, he1, hk1, _⟩ := hfind k1 rec1 o1 hg1 ho1
      obtain ⟨e2, he2, hk2, _⟩ := hfind k2 rec2 o1 hg2 ho2
      obtain ⟨i1, hi1, rfl⟩ := List.getElem_of_mem he1
      obtain ⟨i2, hi2, rfl⟩ := List.getElem_of_mem he2
      by_cases hlt : i1 < i2
      · have := List.pairwise_iff_getElem.mp hstrOrd i1 i2 hi1 hi2 hlt; omega
      · by_cases hgt : i2 < i1
        · have := List.pairwise_iff_getElem.mp hstrOrd i2 i1 hi2 hi1 hgt; omega
        · have hieq : i1 = i2 := by omega
          subst hieq; exact hne (hk1.symm.trans hk2)
  have hcanNoRefs : ∀ q, Nayutar.Refs.collectFields q (canonFields built) = [] :=
    collectFields_canon_nil built [] (collectFields_buildFromItems_containers [] 0 t.containers)
  have hcompNoRefs : ∀ q, Nayutar.Refs.collectFields q (completeContainersFields (canonFields built)) = [] :=
    fun q => collectFields_completeContainersFields_nil (hcanNoRefs q)
  refine ⟨hencEq, hcanBuiltU, hcanSchema, hcanNoRefs, hcompNoRefs, ?_⟩
  intro tf reqA hreqA hgC hgRst hgRC hgGr hgBB hgBM hgBR hgDev hgDT
  let ctf := completeUnitTemplateFields tf
  have hctf_c : ctf.get "containers" = some (.record (completeContainersFields (canonFields built))) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_self, hgC]; rfl
  have hctf_bb : ctf.get "backoffBaseMs" = some (.int defaultBackoffBaseMs) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      updateFieldValue_get_ne (by decide), hgBB]
  have hctf_bm : ctf.get "backoffMaxMs" = some (.int defaultBackoffMaxMs) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide), hgBM]
  have hctf_br : ctf.get "backoffResetMs" = some (.int defaultBackoffResetMs) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide), hgBR]
  have hctf_rst : ctf.get "restart" = some (.enum t.restart) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide), hgRst]
  have hctf_rc : ctf.get "runtimeClass" = some (.str t.runtimeClass) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide), hgRC]
  have hctf_gr : ctf.get "stopGraceMs" = some (.int t.stopGraceMs) := by
    unfold ctf completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide), hgGr]
  have hctf_dev : ctf.get "devices" = none := by
    rw [completeUnitTemplateFields_get_ne (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide), hgDev]
  have hctf_dt : ctf.get "deviceTopology" = none := by
    rw [completeUnitTemplateFields_get_ne (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide), hgDT]
  have hEntComp := entries_completeContainersFields hcanBuiltT.1 hcanBuiltT.2 hEntC
  -- Every entry in esC has exact key, order, and value matching t.containers!
  have hesC_match : ∀ (i : Nat) (hi : i < esC.length) (hc_i : i < t.containers.length),
      (esC[i]'hi).key = (t.containers[i]'hc_i).name ∧
      (esC[i]'hi).order = Nayutar.OrderedSet.step * (Int.ofNat i + 1) ∧
      (esC[i]'hi).value = Nayutar.OrderedSet.stripField (containerToKeyedFields (t.containers[i]'hc_i)) "name" := by
    intro i hi hc_i
    have hiB : i < esB.length := hlenBC ▸ hi
    have hiIt : i < (t.containers.map containerToItem).length := hlenB ▸ hiB
    have hB := hatB i hiIt hiB
    have hBC := hatBC i hiB hi
    have hkeyEq : (esC[i]'hi).key = (t.containers[i]'hc_i).name := by
      have h1 := hBC.1.symm.trans hB.1
      simpa [List.getElem_map, containerToItem] using h1
    have hordEq : (esC[i]'hi).order = Nayutar.OrderedSet.step * (Int.ofNat i + 1) :=
      hBC.2.1.symm.trans hB.2.1
    obtain ⟨_, hsoundC⟩ := Nayutar.OrderedSet.entries_complete_and_sound (canonFields built) esC hEntC
    obtain ⟨rec, hrecG, _, hvalEq⟩ := hsoundC (esC[i]'hi) (List.getElem_mem hi)
    simp only [Value.unique, Bool.and_eq_true] at hbuiltU
    rw [(canonFields_props built hbuiltU.1 hbuiltU.2).2.2.2.2] at hrecG
    have hbuiltAt : built.get (t.containers[i]'hc_i).name =
        some (.record (.cons Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat i + 1)))
          (Nayutar.OrderedSet.stripField (containerToKeyedFields (t.containers[i]'hc_i)) "name"))) := by
      have hkeysNd : ((t.containers.map containerToItem).map Nayutar.OrderedSet.Item.key).Nodup := by
        have hfun : (Nayutar.OrderedSet.Item.key ∘ containerToItem) = ContainerSpecIR.name := rfl
        rw [List.map_map, hfun]; exact ht.containersNamesNodup
      have h := buildFromItems_get_of_getElem (idx := 0) hkeysNd i hiIt
      simpa [List.getElem_map, containerToItem] using h
    rw [hkeyEq, hbuiltAt] at hrecG
    simp only [Option.map_some, canonValue, Option.some.injEq, Value.record.injEq] at hrecG
    let c := t.containers[i]'hc_i
    have hcV := ht.containersOk c (List.getElem_mem hc_i)
    let s := Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name"
    have hsTS := stripField_sorted_and_tree "name" (containerToKeyedFields_treeSorted hcV).1 (containerToKeyedFields_treeSorted hcV).2
    have hrecEq : rec = insertFieldSorted Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat i + 1))) s := by
      rw [← hrecG]; simp [canonFields, canonValue, canonFields_of_sorted _ hsTS.1 hsTS.2, s, c]
    refine ⟨hkeyEq, hordEq, ?_⟩
    rw [hvalEq, hrecEq, stripField_insertFieldSorted_self (containerToKeyedFields_props hcV).2.2.1]
  have hextCs : ∀ (k : Nat) (xs : List Nayutar.OrderedSet.Entry) (cs : List ContainerSpecIR),
      xs.length = cs.length →
      (∀ c ∈ cs, c ∈ t.containers) →
      (∀ (j : Nat) (hj : j < xs.length) (hcj : j < cs.length),
        (xs[j]'hj).key = (cs[j]'hcj).name ∧
        (xs[j]'hj).order = Nayutar.OrderedSet.step * (Int.ofNat (k + j) + 1) ∧
        (xs[j]'hj).value = completeContainerFields (Nayutar.OrderedSet.stripField (containerToKeyedFields (cs[j]'hcj)) "name")) →
      extractCompletedContainers k xs = (cs, false) := by
    intro k xs
    induction xs generalizing k with
    | nil =>
      intro cs hlen _ _; cases cs with | nil => rfl | cons _ _ => simp at hlen
    | cons e0 et ih =>
      intro cs hlen hsub hm
      cases cs with
      | nil => simp at hlen
      | cons c0 ct =>
        obtain ⟨hk0, ho0, hv0⟩ := hm 0 (by simp) (by simp)
        simp only [List.getElem_cons_zero, Nat.add_zero] at hk0 ho0 hv0
        have hc0V := ht.containersOk c0 (hsub c0 List.mem_cons_self)
        have he0 := extractCompletedContainer_roundtrip hc0V
        have iht := ih (k + 1) ct (by simp at hlen; omega)
          (fun c hc => hsub c (List.mem_cons_of_mem c0 hc)) (fun j hj hcj => by
            have := hm (j + 1) (by simp; omega) (by simp; omega)
            have hadd : k + (j + 1) = k + 1 + j := by omega
            simpa [hadd] using this)
        simp only [extractCompletedContainers, hk0, ho0, hv0, he0, iht, bne_self_eq_false, Bool.false_or]
  have hcsRound : extractCompletedContainers 0 (esC.map (fun e => { e with value := completeContainerFields e.value })) = (t.containers, false) := by
    apply hextCs 0 _ t.containers (by rw [List.length_map, ← hlenBC, hlenB, List.length_map])
      (fun _ hc => hc)
    intro j hj hcj
    have hj' : j < esC.length := by simpa using hj
    obtain ⟨hk, ho, hv⟩ := hesC_match j hj' hcj
    simp only [List.getElem_map, Nat.zero_add, hk, ho, hv, and_self]
  have huRst : (reqA && t.restart != "always") = false := by
    cases h : reqA with
    | false => rfl
    | true => simp [hreqA h]
  have huGr : (t.stopGraceMs % 1000 != 0) = false := by simp [ht.graceOk.2.2]
  unfold extractCompletedUnitTemplate
  change (do
    let uBase := match ctf.get "backoffBaseMs" with | some (.int n) => n != defaultBackoffBaseMs | _ => false
    let uMax := match ctf.get "backoffMaxMs" with | some (.int n) => n != defaultBackoffMaxMs | _ => false
    let uReset := match ctf.get "backoffResetMs" with | some (.int n) => n != defaultBackoffResetMs | _ => false
    let runtimeClass := match ctf.get "runtimeClass" with | some (.str rc) => rc | _ => defaultRuntimeClass
    let restart := match ctf.get "restart" with | some (.enum r) => r | _ => defaultRestartEnum
    let stopGraceMs := match ctf.get "stopGraceMs" with | some (.int ms) => ms | _ => defaultStopGraceMs
    let uRestart := reqA && restart != "always"
    let uGrace := stopGraceMs % 1000 != 0
    let uDeviceTopology := (ctf.get "deviceTopology").isSome
    let uDevices := (ctf.get "devices").isSome
    let cRec := match ctf.get "containers" with | some (.record cfs) => cfs | _ => .nil
    let es ← match Nayutar.OrderedSet.entries cRec with | .ok es => (.ok es : Except Error _) | .error _ => (.error .malformed : Except Error _)
    let (containers, uContainers) := extractCompletedContainers 0 es
    Except.ok (({ containers := containers, runtimeClass := runtimeClass, restart := restart, stopGraceMs := stopGraceMs } : UnitTemplateIR),
      uBase || uMax || uReset || uRestart || uGrace || uDeviceTopology || uDevices || uContainers)) = .ok (t, false)
  dsimp only
  rw [hctf_bb, hctf_bm, hctf_br, hctf_rc, hctf_rst, hctf_gr, hctf_dt, hctf_dev, hctf_c]
  dsimp only
  rw [hEntComp]
  dsimp only [bind, Except.bind]
  rw [hcsRound, huRst, huGr]
  cases t; simp

theorem decodeCompletedUnitStatus_encodeUnitStatus (s : UnitStatusIR) (hvs' : ValidUnitStatus s)
    (hcondsExt : ∀ (cs : List CondIR), extractEnvelopeConds (condsToFields cs) = cs) :
    decodeCompletedUnitStatus (encodeUnitStatus s) = (some s, false) := by
  have hoptGet : ∀ (q k : String) (o : Option Value) (rest : Fields),
      (Nayutar.Envelope.optField k o rest).get q =
        if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
  have hgCond : (encodeUnitStatus s).get "condition" =
      if s.conditions.isEmpty then none else some (Value.record (condsToFields s.conditions)) := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_pos' rfl, sortConds_of_pairwise hvs'.condsOk.1]
    cases s.conditions.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
        hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgCts : (encodeUnitStatus s).get "containers" =
      if s.containers.isEmpty then none else some (Value.record (containerStatusesToFields s.containers)) := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl, sortContainerStatuses_of_pairwise hvs'.containersOk.1]
    cases s.containers.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
        hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgLE : (encodeUnitStatus s).get "lastExitCode" = s.lastExitCode.map Value.int := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.lastExitCode with
    | some _ => rfl
    | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgObs : (encodeUnitStatus s).get "observedGeneration" = s.observedGeneration.map Value.int := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.observedGeneration with
    | some _ => rfl
    | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgPh : (encodeUnitStatus s).get "phase" = s.phase.map Value.enum := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
      hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.phase with
    | some _ => rfl
    | none => rw [hoptGet, ite_neg' (by decide)]; rfl
  have hgRC : (encodeUnitStatus s).get "restartCount" = s.restartCount.map Value.int := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
      hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.restartCount <;> rfl
  have hgAss : (encodeUnitStatus s).get "assignedNode" = none := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
      hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hcsLen : ∀ (cs : List ContainerStatusIR), (containerStatusesToFields cs).length = cs.length := by
    intro cs; induction cs with | nil => rfl | cons _ _ ih => simp [containerStatusesToFields, Fields.length, ih]
  have hcsExt : ∀ (cs : List ContainerStatusIR), (∀ c ∈ cs, ValidContainerStatus c) →
      extractCompletedContainerStatuses (containerStatusesToFields cs) = (cs, false) := by
    intro cs hcs; induction cs with
    | nil => rfl
    | cons c0 ct ih =>
      have hc0 := hcs c0 List.mem_cons_self
      have hgS : (containerStatusToFields c0).get "state" = some (.enum c0.state) := by
        unfold containerStatusToFields; cases c0.lastExitCode <;> simp [Nayutar.Envelope.optField, Fields.get]
      have hgL : (containerStatusToFields c0).get "lastExitCode" = c0.lastExitCode.map Value.int := by
        unfold containerStatusToFields; cases c0.lastExitCode <;> simp [Nayutar.Envelope.optField, Fields.get]
      cases hl : c0.lastExitCode with
      | none =>
        have hneEx : (c0.state == "exited") = false := by
          cases hs0 : (c0.state == "exited") with
          | false => rfl
          | true =>
            have hlex := hc0.exitedHasCode (beq_iff_eq.mp hs0)
            rw [hl] at hlex; cases hlex
        have hc0Mk : ({ name := c0.name, state := c0.state, lastExitCode := none } : ContainerStatusIR) = c0 := by
          cases c0; dsimp only at hl; subst hl; rfl
        simp [containerStatusesToFields, extractCompletedContainerStatuses, hgS, hgL, hl,
          ih (fun x hx => hcs x (List.mem_cons_of_mem c0 hx)), hneEx, hc0Mk]
      | some n =>
        have hc0Mk : ({ name := c0.name, state := c0.state, lastExitCode := some n } : ContainerStatusIR) = c0 := by
          cases c0; dsimp only at hl; subst hl; rfl
        simp [containerStatusesToFields, extractCompletedContainerStatuses, hgS, hgL, hl,
          ih (fun x hx => hcs x (List.mem_cons_of_mem c0 hx)), hc0Mk]
  have hstepPh : ∀ (p : String), s.phase = some p → p ≠ "stopped" := by
    intro p hp; rcases hvs'.phaseOk p hp with rfl | rfl | rfl | rfl <;> decide
  have hcr := hvs'.crossOk
  have hhd := hvs'.hasData
  have hctsOk := hvs'.containersOk
  unfold decodeCompletedUnitStatus
  rw [hgObs, hgCond, hgPh, hgAss, hgRC, hgLE, hgCts]
  cases hp : s.phase with
  | none =>
    simp only [Option.map_none]
    cases hcs : s.containers with
    | nil =>
      rw [hcs] at hcr; rcases hcr with ⟨hrcN, hleN⟩
      simp only [List.isEmpty_nil, ite_true, hrcN, hleN, Option.map_none]
      refine Prod.ext ?_ rfl
      refine Eq.trans (congrArg (fun r => if hasUnitStatusData r then some r else none) ?_) (by rw [hhd]; rfl)
      rcases s with ⟨og, cd, ph, rc, le, cts⟩
      dsimp only at hp hcs hrcN hleN; subst hp; subst hcs; subst hrcN; subst hleN
      congr 1
      · cases og <;> rfl
      · cases cd <;> simp [hcondsExt]
    | cons c0 ct =>
      have hleMax : ¬ ((c0 :: ct).length > maxContainers) := by have := hctsOk.2.1; rw [hcs] at this; omega
      have hext := hcsExt (c0 :: ct) (by rw [← hcs]; exact hctsOk.2.2)
      have hne0 : ((c0 :: ct).length == 0) = false := rfl
      simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, hcsLen, hne0, hext,
        decide_eq_false hleMax, Bool.false_or]
      cases ct with
      | nil =>
        rw [hcs] at hcr
        refine Prod.ext ?_ ?_
        · refine Eq.trans (congrArg (fun r => if hasUnitStatusData r then some r else none) ?_) (by rw [hhd]; rfl)
          rcases s with ⟨og, cd, ph, rc, le, cts⟩
          dsimp only at hp hcs; subst hp; subst hcs
          congr 1
          · cases og <;> rfl
          · cases cd <;> simp [hcondsExt]
          · cases rc <;> rfl
          · cases le <;> rfl
        · dsimp only
          cases hle : s.lastExitCode <;> rw [hle] at hcr <;> simp [← hcr]
      | cons c1 ct' =>
        rw [hcs] at hcr
        refine Prod.ext ?_ ?_
        · refine Eq.trans (congrArg (fun r => if hasUnitStatusData r then some r else none) ?_) (by rw [hhd]; rfl)
          rcases s with ⟨og, cd, ph, rc, le, cts⟩
          dsimp only at hp hcs; subst hp; subst hcs
          congr 1
          · cases og <;> rfl
          · cases cd <;> simp [hcondsExt]
          · cases rc <;> rfl
          · cases le <;> rfl
        · dsimp only
          rw [hp] at hcr; simp only [reduceCtorEq, false_and, ite_false] at hcr
          simp [hcr]
  | some p =>
    have hneStop := hstepPh p hp
    simp only [Option.map_some]
    cases hcs : s.containers with
    | nil =>
      rw [hcs] at hcr; rcases hcr with ⟨hrcN, hleN⟩
      simp only [List.isEmpty_nil, ite_true, hrcN, hleN, Option.map_none]
      refine Prod.ext ?_ rfl
      refine Eq.trans (congrArg (fun r => if hasUnitStatusData r then some r else none) ?_) (by rw [hhd]; rfl)
      rcases s with ⟨og, cd, ph, rc, le, cts⟩
      dsimp only at hp hcs hrcN hleN; subst hp; subst hcs; subst hrcN; subst hleN
      congr 1
      · cases og <;> rfl
      · cases cd <;> simp [hcondsExt]
    | cons c0 ct =>
      have hleMax : ¬ ((c0 :: ct).length > maxContainers) := by have := hctsOk.2.1; rw [hcs] at this; omega
      have hext := hcsExt (c0 :: ct) (by rw [← hcs]; exact hctsOk.2.2)
      have hne0 : ((c0 :: ct).length == 0) = false := rfl
      simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, hcsLen, hne0, hext,
        decide_eq_false hleMax, Bool.false_or]
      cases ct with
      | nil =>
        rw [hcs] at hcr
        refine Prod.ext ?_ ?_
        · refine Eq.trans (congrArg (fun r => if hasUnitStatusData r then some r else none) ?_) (by rw [hhd]; rfl)
          rcases s with ⟨og, cd, ph, rc, le, cts⟩
          dsimp only at hp hcs; subst hp; subst hcs
          congr 1
          · cases og <;> rfl
          · cases cd <;> simp [hcondsExt]
          · cases rc <;> rfl
          · cases le <;> rfl
        · dsimp only
          cases hle : s.lastExitCode <;> rw [hle] at hcr <;> simp [← hcr]
      | cons c1 ct' =>
        rw [hcs] at hcr
        refine Prod.ext ?_ ?_
        · refine Eq.trans (congrArg (fun r => if hasUnitStatusData r then some r else none) ?_) (by rw [hhd]; rfl)
          rcases s with ⟨og, cd, ph, rc, le, cts⟩
          dsimp only at hp hcs; subst hp; subst hcs
          congr 1
          · cases og <;> rfl
          · cases cd <;> simp [hcondsExt]
          · cases rc <;> rfl
          · cases le <;> rfl
        · dsimp only
          rw [hp] at hcr
          by_cases hcond : some p = some "succeeded" ∧ allContainersZeroExited (c0 :: c1 :: ct') = true
          · simp only [hcond] at hcr
            rw [hcr, Option.some.inj hcond.1, hcond.2]
            simp
          · simp only [hcond, ite_false] at hcr
            rw [hcr]
            by_cases hpS : p = "succeeded"
            · subst hpS
              have hz : allContainersZeroExited (c0 :: c1 :: ct') = false := by
                cases hze : allContainersZeroExited (c0 :: c1 :: ct') with
                | false => rfl
                | true => exact absurd ⟨rfl, hze⟩ hcond
              rw [hz]
              simp
            · have hbeq : (some p == some "succeeded") = false := by
                rw [beq_eq_false_iff_ne]
                intro heq
                exact hpS (Option.some.inj heq)
              simp [hbeq]

set_option maxHeartbeats 800000 in
theorem toKRM_encodeEnvelope {tenant : String} {ir : EnvelopeIR}
    (hten : Nayutar.Netpol.isValidTenantName tenant = true) (hval : ValidIR ir) :
    toKRM tenant (encodeEnvelope ir) = .ok (encodeKRM tenant ir) := by
  obtain ⟨hshape, hvs, hrefs⟩ := encodeEnvelope_valid hval
  have huniq : (encodeEnvelope ir).unique = true := by
    unfold Nayutar.Envelope.shape at hshape
    simp only [Bool.and_eq_true] at hshape
    exact hshape.1
  -- Show decodeEnvelope (canonValue (encodeEnvelope ir)) = .ok ir
  have hdecEnc : decodeEnvelope (canonValue (encodeEnvelope ir)) = .ok ir := by
    -- Notice: canonValue preserves shape, validateKindSchema, refsValidInTenant, and equals encodeEnvelope ir for all non-netpol kinds!
    -- Even cleaner: for any ValidIR ir, compute decodeEnvelope directly on canonValue (encodeEnvelope ir).
    obtain ⟨hmVal, hbody⟩ := hval
    have hmSorted : valTreeSorted (.record (encodeEnvelopeMeta ir.envMeta)) := by
      have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
          Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
        intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
      have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
          fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
        intro k o rest hgt hs; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
      have hlS : valTreeSorted (Value.record (kvToFields (sortKV ir.envMeta.labels))) := by
        rw [sortKV_of_pairwise hmVal.labelsSorted]
        have hkvS := (kvToFields_unique_and_sorted hmVal.labelsSorted).1
        have hkvT : ∀ {xs : List (String × String)}, fldsTreeSorted (kvToFields xs) := by
          intro xs; induction xs with | nil => trivial | cons _ _ ih => exact ⟨trivial, ih⟩
        exact ⟨hkvS, hkvT⟩
      unfold encodeEnvelopeMeta
      refine ⟨hoptSorted (hoptAllGt (by decide) ⟨by decide, hoptAllGt (by decide) ⟨by decide, hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩⟩)
          (hoptSorted ⟨by decide, hoptAllGt (by decide) ⟨by decide, hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩⟩
            ⟨hoptAllGt (by decide) ⟨by decide, hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩,
              hoptSorted ⟨by decide, hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩
                ⟨hoptAllGt (by decide) (hoptAllGt (by decide) trivial),
                  hoptSorted (hoptAllGt (by decide) trivial) (hoptSorted trivial trivial)⟩⟩),
        optField_map_treeSorted (fun _ => trivial)
          (optField_map_treeSorted (fun _ => trivial)
            ⟨trivial, optField_ite_none_treeSorted hlS ⟨trivial,
              optField_map_treeSorted (fun _ => trivial)
                (optField_map_treeSorted (fun _ => trivial) trivial)⟩⟩)⟩
    have hmCanon : canonValue (.record (encodeEnvelopeMeta ir.envMeta)) = .record (encodeEnvelopeMeta ir.envMeta) :=
      canonValue_of_sorted _ hmSorted
    have hoptGet : ∀ (q k : String) (o : Option Value) (rest : Fields),
        (Nayutar.Envelope.optField k o rest).get q =
          if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
      intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
    have hgNs : (encodeEnvelopeMeta ir.envMeta).get "namespace" = none := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "kind" ≠ "namespace"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "name" ≠ "namespace"), ite_false]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
    have hgGrp : (encodeEnvelopeMeta ir.envMeta).get "group" = (kindGroup ir.envMeta.kind).map Value.str := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
      cases kindGroup ir.envMeta.kind with
      | some _ => rfl
      | none =>
        simp only [Option.map_none, Fields.get, (by decide : "kind" ≠ "group"), ite_false]
        rw [hoptGet, ite_neg' (by decide)]
        simp only [Fields.get, (by decide : "name" ≠ "group"), ite_false]
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
    have hgKind : (encodeEnvelopeMeta ir.envMeta).get "kind" = some (.str (kindName ir.envMeta.kind)) := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; simp [Fields.get]
    have hgName : (encodeEnvelopeMeta ir.envMeta).get "name" = some (.str ir.envMeta.name) := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "kind" ≠ "name"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]; simp [Fields.get]
    have hgLab : (encodeEnvelopeMeta ir.envMeta).get "labels" =
        if ir.envMeta.labels.isEmpty then none else some (Value.record (kvToFields (sortKV ir.envMeta.labels))) := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "kind" ≠ "labels"), ite_false]
      rw [hoptGet, ite_pos' rfl]
      cases ir.envMeta.labels.isEmpty with
      | false => rfl
      | true =>
        simp only [ite_true, Fields.get, (by decide : "name" ≠ "labels"), ite_false]
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
    have hgGen : (encodeEnvelopeMeta ir.envMeta).get "generation" = ir.envMeta.generation.map Value.int := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_pos' rfl]
      cases ir.envMeta.generation with
      | some _ => rfl
      | none =>
        rw [hoptGet, ite_neg' (by decide)]
        simp only [Fields.get, (by decide : "kind" ≠ "generation"), ite_false]
        rw [hoptGet, ite_neg' (by decide)]
        simp only [Fields.get, (by decide : "name" ≠ "generation"), ite_false]
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
    have hgRev : (encodeEnvelopeMeta ir.envMeta).get "revision" = ir.envMeta.revision.map Value.int := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "kind" ≠ "revision"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "name" ≠ "revision"), ite_false]
      rw [hoptGet, ite_pos' rfl]
      cases ir.envMeta.revision with
      | some _ => rfl
      | none => rw [hoptGet, ite_neg' (by decide)]; rfl
    have hgUid : (encodeEnvelopeMeta ir.envMeta).get "uid" = ir.envMeta.uid.map Value.str := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "kind" ≠ "uid"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "name" ≠ "uid"), ite_false]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
      cases ir.envMeta.uid <;> rfl
    have hdecGrp : decEnvGroup ((encodeEnvelopeMeta ir.envMeta).get "group") = .ok (kindGroup ir.envMeta.kind) := by
      rw [hgGrp]; cases ir.envMeta.kind <;> rfl
    have hdecKind : decEnvKindStr ((encodeEnvelopeMeta ir.envMeta).get "kind") = .ok (kindName ir.envMeta.kind) := by
      rw [hgKind]; rfl
    have hlkKind : lookupEnvelopeKind (kindGroup ir.envMeta.kind) (kindName ir.envMeta.kind) = some ir.envMeta.kind := by
      cases ir.envMeta.kind <;> rfl
    have hdecName : decEnvName ir.envMeta.kind ((encodeEnvelopeMeta ir.envMeta).get "name") = .ok ir.envMeta.name := by
      rw [hgName]; simp [decEnvName, hmVal.keyOk, hmVal.notDefaultDeny]
    have hgenRng : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 ((encodeEnvelopeMeta ir.envMeta).get "generation") = true := by
      rw [hgGen]; cases hg : ir.envMeta.generation with | none => rfl | some g => simp [optIntRangeOk, hmVal.genOk g hg]
    have hrevRng : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 ((encodeEnvelopeMeta ir.envMeta).get "revision") = true := by
      rw [hgRev]; cases hr : ir.envMeta.revision with | none => rfl | some r => simp [optIntRangeOk, hmVal.revOk r hr]
    have hextractKV : ∀ (xs : List (String × String)), extractKVFields (kvToFields xs) = xs := by
      intro xs; induction xs with | nil => rfl | cons p ps ih => simp [kvToFields, extractKVFields, ih]
    have hextractMeta : extractEnvelopeMeta ir.envMeta.kind (encodeEnvelopeMeta ir.envMeta) = ir.envMeta := by
      unfold extractEnvelopeMeta
      rw [hgName, hgLab, hgUid, hgGen, hgRev]
      cases hme : ir.envMeta with
      | mk kind name labels uid generation revision =>
        rw [hme] at hmVal
        dsimp only at hmVal ⊢
        cases hl : labels with
        | nil =>
          simp only [List.isEmpty_nil, ite_true]
          cases uid <;> cases generation <;> cases revision <;> rfl
        | cons _ _ =>
          simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false]
          rw [← hl, sortKV_of_pairwise hmVal.labelsSorted, hextractKV]
          cases uid <;> cases generation <;> cases revision <;> rfl
    have hlabAnyFalse : ir.envMeta.labels.any (fun p => decide (utf8ByteLen p.2 > krmLabelValueMaxLength)) = false := by
      cases h : ir.envMeta.labels.any (fun p => decide (utf8ByteLen p.2 > krmLabelValueMaxLength)) with
      | false => rfl
      | true =>
        rcases List.any_eq_true.mp h with ⟨p, hp, hgt⟩
        have hle := hmVal.labelsLenOk p hp
        simp only [decide_eq_true_eq] at hgt; omega
    -- Helper: decodeCompletedRefsAux on refsToFields rs
    have hrefsRound : ∀ (envKeys : List String) (rs : List RefIR), ValidRefs envKeys rs →
        valTreeSorted (.record (refsToFields rs)) ∧
        decodeCompletedRefsAux envKeys (refsToFields rs) = .ok (rs, false) := by
      intro envKeys rs hvr
      have hrS := (refsToFields_unique_and_schema hvr).1
      have hrT : ∀ (xs : List RefIR), fldsTreeSorted (refsToFields xs) := by
        intro xs; induction xs with | nil => trivial | cons _ _ ih => exact ⟨trivial, ih⟩
      refine ⟨⟨hrS, hrT rs⟩, ?_⟩
      obtain ⟨hpw, hok⟩ := hvr
      clear hpw hrS
      induction rs with
      | nil => rfl
      | cons r rt ih =>
        have hv := hok r List.mem_cons_self
        have iht := ih (fun q hq => hok q (List.mem_cons_of_mem r hq))
        have hneB : (r.targetName == "") = false := beq_eq_false_iff_ne.mpr hv.2.1
        cases hdk : r.dataKey with
        | none =>
          have hv' := hv.2.2.2; rw [hdk] at hv'
          obtain ⟨p, hp, hobj, hleaf⟩ := hv'
          have hqk : p.qkind = r.targetKind.qkind := by unfold Nayutar.Refs.Parsed.qkind Nayutar.Refs.Obj.qkind; rw [hobj]; rfl
          have hobjG : p.obj.group = "core" := by rw [hobj]
          have hobjK : p.obj.kind = r.targetKind.qkind := by rw [hobj]
          have hobjN : p.obj.name = r.targetName := by rw [hobj]
          have hrMk : ({ key := r.key, targetKind := r.targetKind, targetName := r.targetName, dataKey := none } : RefIR) = r := by
            cases r; dsimp only at hdk; subst hdk; rfl
          cases htk : r.targetKind <;> rw [htk] at hp hqk hobjK
          · have hseg : RefIR.toSegs r = [RefTargetKind.secret.qkind, r.targetName] := by simp [RefIR.toSegs, hdk, htk]
            have hrMk' : ({ key := r.key, targetKind := .secret, targetName := r.targetName, dataKey := none } : RefIR) = r := by
              rw [← htk]; exact hrMk
            rw [refsToFields, hseg]; simp only [decodeCompletedRefsAux, hp]
            simp [RefTargetKind.qkind, hqk, hobjG, hobjK, hobjN, hleaf, hneB, list_contains_eq_false_iff.mp hv.2.2.1, iht, hrMk', bind, Except.bind]
          · have hseg : RefIR.toSegs r = [RefTargetKind.configmap.qkind, r.targetName] := by simp [RefIR.toSegs, hdk, htk]
            have hrMk' : ({ key := r.key, targetKind := .configmap, targetName := r.targetName, dataKey := none } : RefIR) = r := by
              rw [← htk]; exact hrMk
            rw [refsToFields, hseg]; simp only [decodeCompletedRefsAux, hp]
            simp [RefTargetKind.qkind, hqk, hobjG, hobjK, hobjN, hleaf, hneB, list_contains_eq_false_iff.mp hv.2.2.1, iht, hrMk', bind, Except.bind]
        | some dk =>
          have hv' := hv.2.2.2; rw [hdk] at hv'
          obtain ⟨hdkOk, ⟨p, hp, hobj, hleaf⟩, hnotE⟩ := hv'
          have hnotEC : envKeys.contains r.key = false := list_contains_eq_false_iff.mpr hnotE
          have hqk : p.qkind = r.targetKind.qkind := by unfold Nayutar.Refs.Parsed.qkind Nayutar.Refs.Obj.qkind; rw [hobj]; rfl
          have hobjG : p.obj.group = "core" := by rw [hobj]
          have hobjK : p.obj.kind = r.targetKind.qkind := by rw [hobj]
          have hobjN : p.obj.name = r.targetName := by rw [hobj]
          have hrMk : ({ key := r.key, targetKind := r.targetKind, targetName := r.targetName, dataKey := some dk } : RefIR) = r := by
            cases r; dsimp only at hdk; subst hdk; rfl
          cases htk : r.targetKind <;> rw [htk] at hp hqk hobjK
          · have hseg : RefIR.toSegs r = [RefTargetKind.secret.qkind, r.targetName, "spec", "data", dk] := by simp [RefIR.toSegs, hdk, htk]
            have hrMk' : ({ key := r.key, targetKind := .secret, targetName := r.targetName, dataKey := some dk } : RefIR) = r := by
              rw [← htk]; exact hrMk
            rw [refsToFields, hseg]; simp only [decodeCompletedRefsAux, hp]
            simp [RefTargetKind.qkind, hqk, hobjG, hobjK, hobjN, hleaf, hneB, list_contains_eq_false_iff.mp hv.2.2.1, hdkOk, hnotE, iht, hrMk', bind, Except.bind]
          · have hseg : RefIR.toSegs r = [RefTargetKind.configmap.qkind, r.targetName, "spec", "data", dk] := by simp [RefIR.toSegs, hdk, htk]
            have hrMk' : ({ key := r.key, targetKind := .configmap, targetName := r.targetName, dataKey := some dk } : RefIR) = r := by
              rw [← htk]; exact hrMk
            rw [refsToFields, hseg]; simp only [decodeCompletedRefsAux, hp]
            simp [RefTargetKind.qkind, hqk, hobjG, hobjK, hobjN, hleaf, hneB, list_contains_eq_false_iff.mp hv.2.2.1, hdkOk, hnotE, iht, hrMk', bind, Except.bind]
    -- Helper: extractEnvelopeConds on condsToFields cs
    have hcondsExt : ∀ (cs : List CondIR), extractEnvelopeConds (condsToFields cs) = cs := by
      intro cs; induction cs with
      | nil => rfl
      | cons c cr ih =>
        have hg1 : (condToFields c).get "state" = some (.enum c.state) := by
          unfold condToFields; cases c.since <;> simp [Nayutar.Envelope.optField, Fields.get]
        have hg2 : (condToFields c).get "reason" = some (.str c.reason) := by
          unfold condToFields; simp [Fields.get]
        have hg3 : (condToFields c).get "since" = c.since.map Value.str := by
          unfold condToFields; cases c.since <;> simp [Nayutar.Envelope.optField, Fields.get]
        simp only [condsToFields, extractEnvelopeConds, hg1, hg2, hg3, ih]
        cases c with
        | mk ct st rs sn => cases sn <;> rfl
    -- Helper: valTreeSorted for condsToFields
    have hcondsT : ∀ {cs : List CondIR}, ValidConds cs → valTreeSorted (.record (condsToFields cs)) := by
      intro cs hvc
      refine ⟨(condsToFields_unique_and_ok hvc).1, ?_⟩
      clear hvc
      induction cs with
      | nil => trivial
      | cons c _ ih =>
        refine ⟨⟨?_, ?_⟩, ih⟩
        · unfold condToFields; cases c.since <;> simp [Nayutar.Envelope.optField, fieldsSorted, fieldsAllGt] <;> decide
        · unfold condToFields; cases c.since <;> simp [Nayutar.Envelope.optField, fldsTreeSorted, valTreeSorted]
    have hrefsForC : ∀ (cs : List ContainerSpecIR) (rs : List RefIR),
        1 ≤ cs.length → ValidRefs (templateEnvKeys cs) rs → (cs.length > 1 → rs = []) →
        decodeCompletedRefsForContainers cs
          (if rs.isEmpty then none else some (Value.record (refsToFields (sortRefs rs)))) = .ok (rs, false) := by
      intro cs rs hlen hvr hmulti
      cases hrs : rs with
      | nil => rfl
      | cons r rt =>
        have hnotGt : ¬ (cs.length > 1) := fun hgt => by have := hmulti hgt; rw [hrs] at this; cases this
        have hlen1 : cs.length = 1 := by omega
        cases hcs : cs with
        | nil => rw [hcs] at hlen1; cases hlen1
        | cons c0 ct =>
          cases ct with
          | cons _ _ => rw [hcs] at hlen1; cases hlen1
          | nil =>
            rw [hcs] at hvr
            have hrR := (hrefsRound (c0.env.map Prod.fst) rs hvr).2
            simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, decodeCompletedRefsForContainers,
              List.length_singleton, Nat.lt_irrefl, bind, Except.bind]
            rw [← hrs, sortRefs_of_pairwise hvr.1]
            have hrfCons : refsToFields rs = .cons r.key (.ref (RefIR.toSegs r)) (refsToFields rt) := by
              rw [hrs]; rfl
            rw [hrfCons]; dsimp only; rw [← hrfCons, hrR]; rfl
    cases hb : ir.body with
    | workload ws st =>
      rw [hb] at hbody
      obtain ⟨hkind, hwlLen, hws, hst⟩ := hbody
      let built := Nayutar.OrderedSet.buildFromItems 0 (ws.template.containers.map containerToItem)
      obtain ⟨hencC, hcanBuiltU, hcanCSchema, hcanNoRefs, hcompNoRefs, htmplExt⟩ := unitTemplate_canon_props hws.tmplOk
      obtain ⟨hrSorted, _⟩ := hrefsRound (templateEnvKeys ws.template.containers) ws.refs hws.refsOk
      let tfCan : Fields := .cons "containers" (.record (canonFields built))
        (.cons "restart" (.enum ws.template.restart)
          (.cons "runtimeClass" (.str ws.template.runtimeClass)
            (.cons "stopGraceMs" (.int ws.template.stopGraceMs) .nil)))
      let sfCan : Fields := Nayutar.Envelope.optField "refs"
        (if ws.refs.isEmpty then none else some (.record (refsToFields (sortRefs ws.refs))))
        (.cons "replicas" (.int ws.replicas) (.cons "template" (.record tfCan) .nil))
      let stOpt := st.bind (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none)
      have hstSorted : ∀ v, stOpt = some v → valTreeSorted v := by
        intro v hv
        cases hstE : st with
        | none => simp [stOpt, hstE] at hv
        | some s =>
          have hvs' := hst s hstE
          simp only [stOpt, hstE, Option.bind_some, hvs'.hasData, ite_true, Option.some.injEq] at hv
          subst hv
          have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
              Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
            intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
          have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
              fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
            intro k o rest hgt hs; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
          have hcTS : valTreeSorted (Value.record (condsToFields (sortConds s.conditions))) := by
            rw [sortConds_of_pairwise hvs'.condsOk.1]; exact hcondsT hvs'.condsOk
          unfold encodeWorkloadStatus
          refine ⟨hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))
            (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))
              (hoptSorted (hoptAllGt (by decide) trivial) (hoptSorted trivial trivial))),
            optField_ite_none_treeSorted hcTS
              (optField_map_treeSorted (fun _ => trivial)
                (optField_map_treeSorted (fun _ => trivial)
                  (optField_map_treeSorted (fun _ => trivial) trivial)))⟩
      have hcanonTop : canonValue (encodeEnvelope ir) =
          .record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))) := by
        have hmCanonF : canonFields (encodeEnvelopeMeta ir.envMeta) = encodeEnvelopeMeta ir.envMeta := by
          injection hmCanon
        have hrfCanon : canonFields (refsToFields (sortRefs ws.refs)) = refsToFields (sortRefs ws.refs) := by
          rw [sortRefs_of_pairwise hws.refsOk.1]; exact canonFields_of_sorted _ hrSorted.1 hrSorted.2
        have hstCanon : ∀ v, stOpt = some v → canonValue v = v := fun v hv => canonValue_of_sorted v (hstSorted v hv)
        have hlt_ms : Nayutar.Netpol.strLt "meta" "spec" = true := by decide
        have hlt_mst : Nayutar.Netpol.strLt "meta" "status" = true := by decide
        have hlt_sst : Nayutar.Netpol.strLt "spec" "status" = true := by decide
        have hlt_rr : Nayutar.Netpol.strLt "refs" "replicas" = true := by decide
        have hlt_rt : Nayutar.Netpol.strLt "replicas" "template" = true := by decide
        have hlt_cr : Nayutar.Netpol.strLt "containers" "restart" = true := by decide
        have hlt_rrc : Nayutar.Netpol.strLt "restart" "runtimeClass" = true := by decide
        have hlt_rcs : Nayutar.Netpol.strLt "runtimeClass" "stopGraceMs" = true := by decide
        unfold encodeEnvelope encodeWorkloadSpec encodeEnvelopeUnitTemplate
        rw [hb]; dsimp only
        change canonValue (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record (Nayutar.Envelope.optField "refs"
            (if ws.refs.isEmpty then none else some (.record (refsToFields (sortRefs ws.refs))))
            (.cons "replicas" (.int ws.replicas)
              (.cons "template" (.record (.cons "containers" (.record (encodeEnvelopeContainers ws.template.containers))
                (.cons "restart" (.enum ws.template.restart)
                  (.cons "runtimeClass" (.str ws.template.runtimeClass)
                    (.cons "stopGraceMs" (.int ws.template.stopGraceMs) .nil))))) .nil))))
            (Nayutar.Envelope.optField "status" stOpt .nil)))) = _
        rw [hencC]
        cases hstO : stOpt with
        | none =>
          cases hre : ws.refs.isEmpty <;>
            simp [sfCan, tfCan, built, hre, canonValue, canonFields, hmCanonF, hrfCanon, insertFieldSorted, Nayutar.Envelope.optField,
              hlt_ms, hlt_rr, hlt_rt, hlt_cr, hlt_rrc, hlt_rcs]
        | some sv =>
          have hsvc := hstCanon sv hstO
          cases hre : ws.refs.isEmpty <;>
            simp [sfCan, tfCan, built, hre, canonValue, canonFields, hmCanonF, hrfCanon, hsvc, insertFieldSorted, Nayutar.Envelope.optField,
              hlt_ms, hlt_sst, hlt_rr, hlt_rt, hlt_cr, hlt_rrc, hlt_rcs]
      have htfU : (Value.record tfCan).unique = true := by
        simp only [Value.unique, Bool.and_eq_true] at hcanBuiltU
        simp [tfCan, built, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get, hcanBuiltU.1, hcanBuiltU.2]
      have hsfU : (Value.record sfCan).unique = true := by
        have hrfU : (Value.record (refsToFields (sortRefs ws.refs))).unique = true := by
          rw [sortRefs_of_pairwise hws.refsOk.1]; exact valUnique_of_sorted _ hrSorted
        simp only [Value.unique, Bool.and_eq_true] at htfU hrfU
        unfold sfCan
        cases ws.refs.isEmpty <;>
          simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
            htfU.1, htfU.2, hrfU.1, hrfU.2]
      have hcanShape : Nayutar.Envelope.shape (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil)))) = true := by
        obtain ⟨hmU, hmOk⟩ := encodeEnvelopeMeta_unique_and_ok hmVal
        simp only [Value.unique, Bool.and_eq_true] at hmU hsfU
        unfold Nayutar.Envelope.shape
        cases hstE : st with
        | none =>
          simp [stOpt, hstE, Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
            Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hsfU.1, hsfU.2, hmOk]
        | some s =>
          have hvs' := hst s hstE
          obtain ⟨hsU, hsOk, _⟩ := encodeWorkloadStatus_unique_and_ok hvs'
          simp only [Value.unique, Bool.and_eq_true] at hsU
          simp [stOpt, hstE, hvs'.hasData, Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
            Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hsfU.1, hsfU.2, hsU.1, hsU.2, hmOk, hsOk]
      have hcanVks : validateKindSchema .workload (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil)))) = .ok () := by
        have htfSc : unitTemplateSchemaOk tfCan = true := by
          have hgrOk : optIntRangeOk 0 maxStopGraceMs (some (.int ws.template.stopGraceMs)) = true := by
            simp [optIntRangeOk, hws.tmplOk.graceOk.1, hws.tmplOk.graceOk.2.1]
          have hrstOk : (match some (Value.enum ws.template.restart) with
              | none => true | some (.enum r) => r == "never" || r == "onFailure" || r == "always" | some _ => false) = true := by
            rcases hws.tmplOk.restartOk with h | h | h <;> simp [h]
          unfold unitTemplateSchemaOk unitTemplateFieldsOk tfCan
          simp [built, fieldsKeysAllowed, Fields.get, hcanCSchema, hws.tmplOk.runtimeClassOk, hrstOk,
            hws.tmplOk.graceOk.1, hws.tmplOk.graceOk.2.1, optIntRangeOk, backoffNonDecreasingOk]
        have hspSc : specSchemaStructOk .workload (some (.record sfCan)) = true := by
          have hrepOk : reqIntRangeOk 0 maxReplicas (some (.int ws.replicas)) = true := by
            simp [reqIntRangeOk, hws.replicasOk.1, hws.replicasOk.2]
          have hrfSc := (refsToFields_unique_and_schema hws.refsOk).2.2.1
          unfold specSchemaStructOk sfCan
          cases ws.refs.isEmpty with
          | true => simp [Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, hrepOk, htfSc]
          | false =>
            rw [sortRefs_of_pairwise hws.refsOk.1]
            simp [Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, hrepOk, htfSc, hrfSc]
        have hstSc : statusSchemaStructOk .workload stOpt = true := by
          cases hstE : st with
          | none => simp [stOpt, hstE, statusSchemaStructOk]
          | some s =>
            have hvs' := hst s hstE
            simp only [stOpt, hstE, Option.bind_some, hvs'.hasData, ite_true]
            exact (encodeWorkloadStatus_unique_and_ok hvs').2.2
        have hrfTgt : specSchemaRefTargetsOk .workload (some (.record sfCan)) = true := by
          have hrfT := (refsToFields_unique_and_schema hws.refsOk).2.2.2
          unfold specSchemaRefTargetsOk sfCan
          cases ws.refs.isEmpty with
          | true => simp [Nayutar.Envelope.optField, Fields.get]
          | false =>
            rw [sortRefs_of_pairwise hws.refsOk.1]
            simp [Nayutar.Envelope.optField, Fields.get, hrfT]
        have hgStOpt : (Nayutar.Envelope.optField "status" stOpt .nil).get "status" = stOpt := by
          cases stOpt <;> rfl
        unfold validateKindSchema
        simp [Fields.get, hgStOpt, hspSc, hstSc, hrfTgt]
      have hcanVksComp := validateKindSchema_complete_workload _ sfCan tfCan _ hcanVks
        (by unfold sfCan; cases ws.refs.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get])
        (by simp [tfCan, Fields.get]) (by simp [tfCan, Fields.get])
      have hwlDec : ∀ (f : Value → Value),
          f (.record tfCan) = .record (completeUnitTemplateFields tfCan) →
          decodeCompletedWorkloadSpec (updateFieldValue "template" f sfCan) = .ok (ws, false) := by
        intro f hf
        let csf := updateFieldValue "template" f sfCan
        have hgRep : csf.get "replicas" = some (.int ws.replicas) := by
          rw [updateFieldValue_get_ne (by decide)]
          unfold sfCan; cases ws.refs.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get]
        have hgTmpl : csf.get "template" = some (Value.record (completeUnitTemplateFields tfCan)) := by
          rw [updateFieldValue_get_self]
          unfold sfCan; cases ws.refs.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, hf]
        have hgRefs : csf.get "refs" = if ws.refs.isEmpty then none else some (Value.record (refsToFields (sortRefs ws.refs))) := by
          rw [updateFieldValue_get_ne (by decide)]
          unfold sfCan; cases ws.refs.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get]
        have htRound : extractCompletedUnitTemplate (completeUnitTemplateFields tfCan) true = .ok (ws.template, false) :=
          htmplExt tfCan true (fun _ => hws.restartAlways)
            (by simp [tfCan, built, Fields.get]) (by simp [tfCan, Fields.get]) (by simp [tfCan, Fields.get])
            (by simp [tfCan, Fields.get]) (by simp [tfCan, Fields.get]) (by simp [tfCan, Fields.get])
            (by simp [tfCan, Fields.get]) (by simp [tfCan, Fields.get]) (by simp [tfCan, Fields.get])
        have hrfD : decodeCompletedRefsForContainers ws.template.containers (csf.get "refs") = .ok (ws.refs, false) := by
          rw [hgRefs]; exact hrefsForC ws.template.containers ws.refs hws.tmplOk.containersLen.1 hws.refsOk hws.refsEmptyIfMulti
        have hnotMax : ¬ (countDistinctTargets none ws.refs > Nayutar.Refs.maxTargets) := by have := hws.maxTargetsOk; omega
        unfold decodeCompletedWorkloadSpec; dsimp only
        rw [hgRep, hgTmpl, htRound]
        simp only [bind, Except.bind]
        dsimp only [csf] at hrfD
        rw [hrfD]
        simp [hnotMax]
      have hstDec : (fun o => match o with
          | none => (none, false) | some (.record stf) => decodeCompletedWorkloadStatus stf | some _ => (none, false)) stOpt = (st, false) := by
        cases hstE : st with
        | none => simp only [stOpt, hstE, Option.bind_none]
        | some s =>
          have hvs' := hst s hstE
          simp only [stOpt, hstE, Option.bind_some, hvs'.hasData, ite_true]
          unfold decodeCompletedWorkloadStatus
          have hgObs : (encodeWorkloadStatus s).get "observedGeneration" = s.observedGeneration.map Value.int := by
            unfold encodeWorkloadStatus
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
            cases s.observedGeneration with | some _ => rfl | none => rw [hoptGet, ite_neg' (by decide)]; rfl
          have hgCond : (encodeWorkloadStatus s).get "condition" =
              if s.conditions.isEmpty then none else some (Value.record (condsToFields s.conditions)) := by
            unfold encodeWorkloadStatus
            rw [hoptGet, ite_pos' rfl, sortConds_of_pairwise hvs'.condsOk.1]
            cases s.conditions.isEmpty with
            | false => rfl
            | true => simp only [ite_true]; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
          have hgDes : (encodeWorkloadStatus s).get "desiredUnits" = none := by
            unfold encodeWorkloadStatus
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
          have hgCur : (encodeWorkloadStatus s).get "currentUnits" = s.currentUnits.map Value.int := by
            unfold encodeWorkloadStatus
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
            cases s.currentUnits with | some _ => rfl | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
          have hgRdy : (encodeWorkloadStatus s).get "readyUnits" = s.readyUnits.map Value.int := by
            unfold encodeWorkloadStatus
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
            cases s.readyUnits <;> rfl
          rw [hgObs, hgCond, hgDes, hgCur, hgRdy]
          have hhd := hvs'.hasData
          cases s with
          | mk og cs cu ru =>
            cases og <;> cases cs <;> cases cu <;> cases ru <;>
              simp [hcondsExt, hhd] at hhd ⊢
      have hrefsComp : refsValidInTenant (completeKindSchema .workload (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))))) = true := by
        have hoccC : Nayutar.Refs.occurrences (completeKindSchema .workload (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))))) =
            Nayutar.Refs.occurrences (encodeEnvelope ir) := by
          have hcompT : Nayutar.Refs.collectFields ["spec", "template"] (completeUnitTemplateFields tfCan) = [] := by
            unfold completeUnitTemplateFields; dsimp only
            rw [collectFields_insertFieldIfAbsent_eq _ _ _ rfl, collectFields_insertFieldIfAbsent_eq _ _ _ rfl,
              collectFields_insertFieldIfAbsent_eq _ _ _ rfl, collectFields_insertFieldIfAbsent_eq _ _ _ rfl,
              collectFields_insertFieldIfAbsent_eq _ _ _ rfl, collectFields_insertFieldIfAbsent_eq _ _ _ rfl]
            simp [tfCan, built, updateFieldValue, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, hcompNoRefs]
          have horigT : Nayutar.Refs.collectFields ["spec", "template"] (encodeEnvelopeUnitTemplate ws.template) = [] := by
            unfold encodeEnvelopeUnitTemplate; rw [hencC]
            simp [Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, collectFields_buildFromItems_containers]
          unfold completeKindSchema encodeEnvelope encodeWorkloadSpec sfCan Nayutar.Refs.occurrences
          rw [hb]; dsimp only
          change Nayutar.Refs.collectValue [] (.record (updateFieldValue "spec" _ (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
              (.cons "spec" (.record (Nayutar.Envelope.optField "refs"
                (if ws.refs.isEmpty then none else some (.record (refsToFields (sortRefs ws.refs))))
                (.cons "replicas" (.int ws.replicas) (.cons "template" (.record tfCan) .nil))))
                (Nayutar.Envelope.optField "status" stOpt .nil))))) =
            Nayutar.Refs.collectValue [] (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
              (.cons "spec" (.record (Nayutar.Envelope.optField "refs"
                (if ws.refs.isEmpty then none else some (.record (refsToFields (sortRefs ws.refs))))
                (.cons "replicas" (.int ws.replicas) (.cons "template" (.record (encodeEnvelopeUnitTemplate ws.template)) .nil))))
                (Nayutar.Envelope.optField "status" stOpt .nil))))
          cases ws.refs.isEmpty <;>
            simp [Nayutar.Envelope.optField, updateFieldValue, Nayutar.Refs.collectValue, Nayutar.Refs.collectFields,
              hcompT, horigT]
        unfold refsValidInTenant Nayutar.Refs.targets at hrefs ⊢
        rw [hoccC]; exact hrefs
      have htopAllow : fieldsKeysAllowed ["meta", "spec", "status"]
          (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))) = true := by
        cases stOpt <;> simp [Nayutar.Envelope.optField, fieldsKeysAllowed]
      have hwlGt : decide (utf8ByteLen ir.envMeta.name > krmLabelValueMaxLength) = false := decide_eq_false (by omega)
      have hirEq : ({ envMeta := ir.envMeta, body := .workload ws st } : EnvelopeIR) = ir := by cases ir; dsimp only at hb; subst hb; rfl
      rw [hcanonTop]
      rw [hkind] at hdecGrp hdecKind hlkKind hdecName hextractMeta
      unfold decodeEnvelope
      simp only [completeKindSchema, updateFieldValue, (by decide : "meta" ≠ "spec"), eq_self, ite_false, ite_true] at hrefsComp hcanVksComp ⊢
      simp only [htopAllow, Bool.not_true, Bool.false_eq_true, ite_false, Fields.get, hgNs,
        (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"), (by decide : "spec" ≠ "status"),
        (by decide : (ResourceKind.workload == ResourceKind.workload) = true),
        Option.isSome_none, hdecGrp, hdecKind, hlkKind, hdecName, hcanShape, hgenRng, hrevRng,
        hcanVks, hcanVksComp, hextractMeta, hwlGt, hlabAnyFalse,
        hrefsComp, bind, Except.bind, Bool.and_false, Bool.false_or, Bool.or_false, ite_true]
      rw [hwlDec _ rfl]; dsimp only
      have hgSt : (Nayutar.Envelope.optField "status" stOpt .nil).get "status" = stOpt := by
        cases stOpt <;> rfl
      rw [hgSt]
      cases hstB : stOpt with
      | none =>
        rw [hstB] at hstDec; simp only [Prod.mk.injEq] at hstDec
        have hstN : st = none := hstDec.1.symm; subst hstN
        simp [hirEq]
      | some stv =>
        rw [hstB] at hstDec
        cases stv with
        | record stf =>
          dsimp only at hstDec ⊢
          simp only [hstDec]; simp [hirEq]
        | _ =>
          cases hstE : st with
          | none => simp [stOpt, hstE] at hstB
          | some s => simp [stOpt, hstE] at hstB
    | unit us st =>
      rw [hb] at hbody
      obtain ⟨hkind, hus, hst⟩ := hbody
      let built := Nayutar.OrderedSet.buildFromItems 0 (us.template.containers.map containerToItem)
      obtain ⟨hencC, hcanBuiltU, hcanCSchema, hcanNoRefs, hcompNoRefs, htmplExt⟩ := unitTemplate_canon_props hus.tmplOk
      obtain ⟨hrSorted, _⟩ := hrefsRound (templateEnvKeys us.template.containers) us.refs hus.refsOk
      let sfCan : Fields := .cons "containers" (.record (canonFields built))
        (Nayutar.Envelope.optField "placement"
          (us.placement.map (fun p => .record (.cons "epoch" (.int p.epoch) (.cons "node" (.str p.node) .nil))))
          (Nayutar.Envelope.optField "refs"
            (if us.refs.isEmpty then none else some (.record (refsToFields (sortRefs us.refs))))
            (.cons "restart" (.enum us.template.restart)
              (.cons "runtimeClass" (.str us.template.runtimeClass)
                (.cons "stopGraceMs" (.int us.template.stopGraceMs) .nil)))))
      let stOpt := st.bind (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none)
      have hcsTreeSorted : ∀ {cs : List ContainerStatusIR}, ValidContainerStatuses cs →
          valTreeSorted (.record (containerStatusesToFields cs)) := by
        intro cs hvcs
        have hpw := hvcs.1
        clear hvcs
        have hfs : fieldsSorted (containerStatusesToFields cs) ∧ fldsTreeSorted (containerStatusesToFields cs) := by
          induction cs with
          | nil => exact ⟨trivial, trivial⟩
          | cons c0 ct ih =>
            simp only [List.pairwise_cons] at hpw
            obtain ⟨ihs, iht⟩ := ih hpw.2
            have hallGt : fieldsAllGt c0.name (containerStatusesToFields ct) := by
              have haux : ∀ (ys : List ContainerStatusIR), (∀ y ∈ ys, Nayutar.Netpol.strLt c0.name y.name = true) →
                  fieldsAllGt c0.name (containerStatusesToFields ys) := by
                intro ys hys; induction ys with
                | nil => trivial
                | cons y0 yt ihy => exact ⟨hys y0 List.mem_cons_self, ihy (fun y hy => hys y (List.mem_cons_of_mem y0 hy))⟩
              exact haux ct hpw.1
            have hc0S : fieldsSorted (containerStatusToFields c0) ∧ fldsTreeSorted (containerStatusToFields c0) := by
              unfold containerStatusToFields
              cases c0.lastExitCode with
              | none => exact ⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩
              | some _ => exact ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩, ⟨trivial, ⟨trivial, trivial⟩⟩⟩
            exact ⟨⟨hallGt, ihs⟩, ⟨hc0S, iht⟩⟩
        exact hfs
      have hstSorted : ∀ v, stOpt = some v → valTreeSorted v := by
        intro v hv
        cases hstE : st with
        | none => simp [stOpt, hstE] at hv
        | some s =>
          have hvs' := hst s hstE
          simp only [stOpt, hstE, Option.bind_some, hvs'.hasData, ite_true, Option.some.injEq] at hv
          subst hv
          have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
              Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
            intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
          have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
              fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
            intro k o rest hgt hs; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
          have hcTS : valTreeSorted (Value.record (condsToFields (sortConds s.conditions))) := by
            rw [sortConds_of_pairwise hvs'.condsOk.1]; exact hcondsT hvs'.condsOk
          have hcsTS : valTreeSorted (Value.record (containerStatusesToFields (sortContainerStatuses s.containers))) := by
            rw [sortContainerStatuses_of_pairwise hvs'.containersOk.1]; exact hcsTreeSorted hvs'.containersOk
          unfold encodeUnitStatus
          refine ⟨hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))))
            (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))))
              (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))
                (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))
                  (hoptSorted (hoptAllGt (by decide) trivial) (hoptSorted trivial trivial))))),
            optField_ite_none_treeSorted hcTS
              (optField_ite_none_treeSorted hcsTS
                (optField_map_treeSorted (fun _ => trivial)
                  (optField_map_treeSorted (fun _ => trivial)
                    (optField_map_treeSorted (fun _ => trivial)
                      (optField_map_treeSorted (fun _ => trivial) trivial)))))⟩
      have hcanonTop : canonValue (encodeEnvelope ir) =
          .record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))) := by
        have hmCanonF : canonFields (encodeEnvelopeMeta ir.envMeta) = encodeEnvelopeMeta ir.envMeta := by
          injection hmCanon
        have hrfCanon : canonFields (refsToFields (sortRefs us.refs)) = refsToFields (sortRefs us.refs) := by
          rw [sortRefs_of_pairwise hus.refsOk.1]; exact canonFields_of_sorted _ hrSorted.1 hrSorted.2
        have hstCanon : ∀ v, stOpt = some v → canonValue v = v := fun v hv => canonValue_of_sorted v (hstSorted v hv)
        have hlt_ms : Nayutar.Netpol.strLt "meta" "spec" = true := by decide
        have hlt_mst : Nayutar.Netpol.strLt "meta" "status" = true := by decide
        have hlt_sst : Nayutar.Netpol.strLt "spec" "status" = true := by decide
        have hlt_cp : Nayutar.Netpol.strLt "containers" "placement" = true := by decide
        have hlt_crf : Nayutar.Netpol.strLt "containers" "refs" = true := by decide
        have hlt_cr : Nayutar.Netpol.strLt "containers" "restart" = true := by decide
        have hlt_prf : Nayutar.Netpol.strLt "placement" "refs" = true := by decide
        have hlt_pr : Nayutar.Netpol.strLt "placement" "restart" = true := by decide
        have hlt_rfr : Nayutar.Netpol.strLt "refs" "restart" = true := by decide
        have hlt_rrc : Nayutar.Netpol.strLt "restart" "runtimeClass" = true := by decide
        have hlt_rcs : Nayutar.Netpol.strLt "runtimeClass" "stopGraceMs" = true := by decide
        have hlt_en : Nayutar.Netpol.strLt "epoch" "node" = true := by decide
        unfold encodeEnvelope; rw [hb]; dsimp only
        unfold encodeUnitSpec; rw [hus.ownerNone]
        change canonValue (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record (.cons "containers" (.record (encodeEnvelopeContainers us.template.containers))
            (Nayutar.Envelope.optField "placement"
              (us.placement.map (fun p => .record (.cons "epoch" (.int p.epoch) (.cons "node" (.str p.node) .nil))))
              (Nayutar.Envelope.optField "refs"
                (if us.refs.isEmpty then none else some (.record (refsToFields (sortRefs us.refs))))
                (.cons "restart" (.enum us.template.restart)
                  (.cons "runtimeClass" (.str us.template.runtimeClass)
                    (.cons "stopGraceMs" (.int us.template.stopGraceMs) .nil)))))))
            (Nayutar.Envelope.optField "status" stOpt .nil)))) = _
        rw [hencC]
        cases hstO : stOpt with
        | none =>
          cases hpl : us.placement <;> cases hre : us.refs.isEmpty <;>
            simp [sfCan, built, hpl, hre, canonValue, canonFields, hmCanonF, hrfCanon, insertFieldSorted, Nayutar.Envelope.optField,
              hlt_ms, hlt_cp, hlt_crf, hlt_cr, hlt_prf, hlt_pr, hlt_rfr, hlt_rrc, hlt_rcs, hlt_en]
        | some sv =>
          have hsvc := hstCanon sv hstO
          cases hpl : us.placement <;> cases hre : us.refs.isEmpty <;>
            simp [sfCan, built, hpl, hre, canonValue, canonFields, hmCanonF, hrfCanon, hsvc, insertFieldSorted, Nayutar.Envelope.optField,
              hlt_ms, hlt_sst, hlt_cp, hlt_crf, hlt_cr, hlt_prf, hlt_pr, hlt_rfr, hlt_rrc, hlt_rcs, hlt_en]
      have hsfU : (Value.record sfCan).unique = true := by
        have hrfU : (Value.record (refsToFields (sortRefs us.refs))).unique = true := by
          rw [sortRefs_of_pairwise hus.refsOk.1]; exact valUnique_of_sorted _ hrSorted
        simp only [Value.unique, Bool.and_eq_true] at hcanBuiltU hrfU
        unfold sfCan
        cases us.placement <;> cases us.refs.isEmpty <;>
          simp [built, Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
            hcanBuiltU.1, hcanBuiltU.2, hrfU.1, hrfU.2]
      have hstUnitOk : ∀ s, st = some s →
          (Value.record (encodeUnitStatus s)).unique = true ∧
          Nayutar.Envelope.statusOk (encodeUnitStatus s) = true ∧
          statusSchemaStructOk .unit (some (Value.record (encodeUnitStatus s))) = true := by
        intro s hstE
        have hvs' := hst s hstE
        have hsT : valTreeSorted (.record (encodeUnitStatus s)) :=
          hstSorted _ (by simp [stOpt, hstE, hvs'.hasData])
        have hsU : (Value.record (encodeUnitStatus s)).unique = true := valUnique_of_sorted _ hsT
        have hgCond : (encodeUnitStatus s).get "condition" =
            if s.conditions.isEmpty then none else some (Value.record (condsToFields (sortConds s.conditions))) := by
          unfold encodeUnitStatus; rw [hoptGet, ite_pos' rfl]
          cases s.conditions.isEmpty with
          | false => rfl
          | true =>
            simp only [ite_true]
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
              hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
        have hgCts : (encodeUnitStatus s).get "containers" =
            if s.containers.isEmpty then none else some (Value.record (containerStatusesToFields (sortContainerStatuses s.containers))) := by
          unfold encodeUnitStatus; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          cases s.containers.isEmpty with
          | false => rfl
          | true =>
            simp only [ite_true]
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
              hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
        have hgLE : (encodeUnitStatus s).get "lastExitCode" = s.lastExitCode.map Value.int := by
          unfold encodeUnitStatus; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          cases s.lastExitCode with
          | some _ => rfl
          | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
        have hgObs : (encodeUnitStatus s).get "observedGeneration" = s.observedGeneration.map Value.int := by
          unfold encodeUnitStatus
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          cases s.observedGeneration with
          | some _ => rfl
          | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
        have hgPh : (encodeUnitStatus s).get "phase" = s.phase.map Value.enum := by
          unfold encodeUnitStatus
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
            hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          cases s.phase with
          | some _ => rfl
          | none => rw [hoptGet, ite_neg' (by decide)]; rfl
        have hgRC : (encodeUnitStatus s).get "restartCount" = s.restartCount.map Value.int := by
          unfold encodeUnitStatus
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
            hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          cases s.restartCount <;> rfl
        have hgAss : (encodeUnitStatus s).get "assignedNode" = none := by
          unfold encodeUnitStatus
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
            hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
        have hallow : fieldsKeysAllowed ["observedGeneration", "condition", "phase", "assignedNode",
            "restartCount", "lastExitCode", "containers"] (encodeUnitStatus s) = true := by
          unfold encodeUnitStatus
          cases s.conditions.isEmpty <;> cases s.containers.isEmpty <;> cases s.lastExitCode <;>
            cases s.observedGeneration <;> cases s.phase <;> cases s.restartCount <;>
            simp [Nayutar.Envelope.optField, fieldsKeysAllowed]
        have hobsPos : Nayutar.Envelope.optPositive (s.observedGeneration.map Value.int) = true := by
          cases ho : s.observedGeneration with
          | none => rfl
          | some n => simp [Nayutar.Envelope.optPositive, (hvs'.obsOk n ho).1]
        have hobsRng : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (s.observedGeneration.map Value.int) = true := by
          cases ho : s.observedGeneration with
          | none => rfl
          | some n => simp [optIntRangeOk, hvs'.obsOk n ho]
        have hrcRng : optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (s.restartCount.map Value.int) = true := by
          cases hr : s.restartCount with
          | none => rfl
          | some n => simp [optIntRangeOk, hvs'.restartOk n hr]
        have hleOk : optInt64Ok (s.lastExitCode.map Value.int) = true := by
          cases hl : s.lastExitCode with
          | none => rfl
          | some n => simp [optInt64Ok, hvs'.lastExitOk n hl]
        have hcOk := (condsToFields_unique_and_ok hvs'.condsOk).2.2
        have hcsSc : ∀ (cs : List ContainerStatusIR), (∀ c ∈ cs, ValidContainerStatus c) →
            containerStatusesSchemaOk (containerStatusesToFields cs) = true := by
          intro cs hcs; induction cs with
          | nil => rfl
          | cons c0 ct ih =>
            have hc0 := hcs c0 List.mem_cons_self
            have hst0 : (match some (Value.enum c0.state) with
                | some (.enum s) => s == "pending" || s == "running" || s == "exited" | _ => false) = true := by
              rcases hc0.stateOk with h | h | h <;> simp [h]
            have hle0 : optInt64Ok (c0.lastExitCode.map Value.int) = true := by
              cases hl : c0.lastExitCode with | none => rfl | some n => simp [optInt64Ok, hc0.lastExitOk n hl]
            have hcs0 : containerStatusSchemaOk (containerStatusToFields c0) = true := by
              unfold containerStatusSchemaOk containerStatusToFields
              cases hle : c0.lastExitCode <;> rw [hle] at hle0 <;>
                simp only [Option.map_some, Option.map_none] at hle0 <;>
                simp [Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, hst0, hle0]
            simp [containerStatusesToFields, containerStatusesSchemaOk, hc0.nameOk, hcs0,
              ih (fun x hx => hcs x (List.mem_cons_of_mem c0 hx))]
        refine ⟨hsU, ?_, ?_⟩
        · unfold Nayutar.Envelope.statusOk; rw [hgObs, hgCond, hobsPos]
          cases s.conditions.isEmpty <;> simp [sortConds_of_pairwise hvs'.condsOk.1, hcOk]
        · unfold statusSchemaStructOk; dsimp only
          rw [hgObs, hallow, hgPh, hgAss, hgRC, hgLE, hgCts, hobsRng, hrcRng, hleOk,
            sortContainerStatuses_of_pairwise hvs'.containersOk.1]
          cases hp : s.phase with
          | none =>
            cases s.containers.isEmpty <;> simp [hcsSc s.containers hvs'.containersOk.2.2]
          | some p =>
            rcases hvs'.phaseOk p hp with rfl | rfl | rfl | rfl <;>
              (cases s.containers.isEmpty <;> simp [hcsSc s.containers hvs'.containersOk.2.2])
      have hcanShape : Nayutar.Envelope.shape (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil)))) = true := by
        obtain ⟨hmU, hmOk⟩ := encodeEnvelopeMeta_unique_and_ok hmVal
        simp only [Value.unique, Bool.and_eq_true] at hmU hsfU
        unfold Nayutar.Envelope.shape
        cases hstE : st with
        | none =>
          simp [stOpt, hstE, Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
            Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hsfU.1, hsfU.2, hmOk]
        | some s =>
          have hvs' := hst s hstE
          obtain ⟨hsU, hsOk, _⟩ := hstUnitOk s hstE
          simp only [Value.unique, Bool.and_eq_true] at hsU
          simp [stOpt, hstE, hvs'.hasData, Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
            Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hsfU.1, hsfU.2, hsU.1, hsU.2, hmOk, hsOk]
      have hsf_get :
          sfCan.get "containers" = some (.record (canonFields built)) ∧
          sfCan.get "owner" = none ∧
          sfCan.get "placement" = us.placement.map (fun p => Value.record (.cons "epoch" (.int p.epoch) (.cons "node" (.str p.node) .nil))) ∧
          sfCan.get "refs" = (if us.refs.isEmpty then none else some (Value.record (refsToFields (sortRefs us.refs)))) ∧
          sfCan.get "restart" = some (.enum us.template.restart) ∧
          sfCan.get "runtimeClass" = some (.str us.template.runtimeClass) ∧
          sfCan.get "stopGraceMs" = some (.int us.template.stopGraceMs) ∧
          sfCan.get "backoffBaseMs" = none ∧
          sfCan.get "backoffMaxMs" = none ∧
          sfCan.get "backoffResetMs" = none := by
        refine ⟨by simp [sfCan, Fields.get], ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
          (unfold sfCan; cases us.placement <;> cases us.refs.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get])
      have hsf_dev : sfCan.get "devices" = none ∧ sfCan.get "deviceTopology" = none := by
        refine ⟨?_, ?_⟩ <;>
          (unfold sfCan; cases us.placement <;> cases us.refs.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get])
      have hcanVks : validateKindSchema .unit (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil)))) = .ok () := by
        have hspSc : specSchemaStructOk .unit (some (.record sfCan)) = true := by
          have hallow : fieldsKeysAllowed ["owner", "containers", "runtimeClass", "restart", "stopGraceMs",
              "backoffBaseMs", "backoffMaxMs", "backoffResetMs", "refs", "placement",
              "devices", "deviceTopology"] sfCan = true := by
            unfold sfCan; cases us.placement <;> cases us.refs.isEmpty <;> simp [Nayutar.Envelope.optField, fieldsKeysAllowed]
          have hgrOk : optIntRangeOk 0 maxStopGraceMs (some (.int us.template.stopGraceMs)) = true := by
            simp [optIntRangeOk, hus.tmplOk.graceOk.1, hus.tmplOk.graceOk.2.1]
          have hrstOk : (match some (Value.enum us.template.restart) with
              | none => true | some (.enum r) => r == "never" || r == "onFailure" || r == "always" | some _ => false) = true := by
            rcases hus.tmplOk.restartOk with h | h | h <;> simp [h]
          have htfOk : unitTemplateFieldsOk sfCan = true := by
            unfold unitTemplateFieldsOk backoffNonDecreasingOk
            rw [hsf_get.1, hsf_get.2.2.2.2.1, hsf_get.2.2.2.2.2.1, hsf_get.2.2.2.2.2.2.1,
              hsf_get.2.2.2.2.2.2.2.1, hsf_get.2.2.2.2.2.2.2.2.1, hsf_get.2.2.2.2.2.2.2.2.2]
            simp [built, hcanCSchema, hus.tmplOk.runtimeClassOk, hrstOk,
              hus.tmplOk.graceOk.1, hus.tmplOk.graceOk.2.1, optIntRangeOk]
          have hplSc : placementSchemaOk (sfCan.get "placement") = true := by
            rw [hsf_get.2.2.1]
            cases hp : us.placement with
            | none => rfl
            | some p =>
              obtain ⟨hn, he⟩ := hus.placementOk p hp
              simp [placementSchemaOk, fieldsKeysAllowed, Fields.get, reqIntRangeOk, hn, he]
              decide
          unfold specSchemaStructOk; dsimp only
          rw [hallow, hsf_get.2.1, htfOk, hplSc, hsf_get.2.2.2.1]
          cases us.refs.isEmpty with
          | true => rfl
          | false =>
            rw [sortRefs_of_pairwise hus.refsOk.1]
            simp [(refsToFields_unique_and_schema hus.refsOk).2.2.1]
        have hstSc : statusSchemaStructOk .unit stOpt = true := by
          cases hstE : st with
          | none => simp [stOpt, hstE, statusSchemaStructOk]
          | some s =>
            have hvs' := hst s hstE
            simp only [stOpt, hstE, Option.bind_some, hvs'.hasData, ite_true]
            exact (hstUnitOk s hstE).2.2
        have hrfTgt : specSchemaRefTargetsOk .unit (some (.record sfCan)) = true := by
          unfold specSchemaRefTargetsOk; dsimp only
          rw [hsf_get.2.1, hsf_get.2.2.2.1]
          cases us.refs.isEmpty with
          | true => rfl
          | false => rw [sortRefs_of_pairwise hus.refsOk.1]; exact (refsToFields_unique_and_schema hus.refsOk).2.2.2
        have hgStOpt : (Nayutar.Envelope.optField "status" stOpt .nil).get "status" = stOpt := by
          cases stOpt <;> rfl
        unfold validateKindSchema
        simp [Fields.get, hgStOpt, hspSc, hstSc, hrfTgt]
      have hcanVksComp := validateKindSchema_complete_unit _ sfCan _ hcanVks
        hsf_get.2.2.2.2.2.2.2.1 hsf_get.2.2.2.2.2.2.2.2.1
      have husDec : decodeCompletedUnitSpec (completeUnitTemplateFields sfCan) = .ok (us, false) := by
        let csf := completeUnitTemplateFields sfCan
        have hcsf_ne : ∀ q, q ≠ "containers" → q ≠ "backoffBaseMs" → q ≠ "backoffMaxMs" →
            q ≠ "backoffResetMs" → q ≠ "restart" → q ≠ "runtimeClass" → q ≠ "stopGraceMs" → csf.get q = sfCan.get q := by
          intro q h1 h2 h3 h4 h5 h6 h7
          unfold csf completeUnitTemplateFields; dsimp only
          rw [insertFieldIfAbsent_get_ne h7, insertFieldIfAbsent_get_ne h6, insertFieldIfAbsent_get_ne h5,
            insertFieldIfAbsent_get_ne h4, insertFieldIfAbsent_get_ne h3, insertFieldIfAbsent_get_ne h2,
            updateFieldValue_get_ne h1]
        have hgOwn : csf.get "owner" = none := by
          rw [hcsf_ne "owner" (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide), hsf_get.2.1]
        have hgRefs : csf.get "refs" = if us.refs.isEmpty then none else some (Value.record (refsToFields (sortRefs us.refs))) := by
          rw [hcsf_ne "refs" (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide), hsf_get.2.2.2.1]
        have hgPl : csf.get "placement" = us.placement.map (fun p => Value.record (.cons "epoch" (.int p.epoch) (.cons "node" (.str p.node) .nil))) := by
          rw [hcsf_ne "placement" (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide), hsf_get.2.2.1]
        have htRound : extractCompletedUnitTemplate csf false = .ok (us.template, false) :=
          htmplExt sfCan false (fun hc => by cases hc)
            hsf_get.1 hsf_get.2.2.2.2.1 hsf_get.2.2.2.2.2.1 hsf_get.2.2.2.2.2.2.1
            hsf_get.2.2.2.2.2.2.2.1 hsf_get.2.2.2.2.2.2.2.2.1 hsf_get.2.2.2.2.2.2.2.2.2
            hsf_dev.1 hsf_dev.2
        have hrfD : decodeCompletedRefsForContainers us.template.containers (csf.get "refs") = .ok (us.refs, false) := by
          rw [hgRefs]; exact hrefsForC us.template.containers us.refs hus.tmplOk.containersLen.1 hus.refsOk hus.refsEmptyIfMulti
        have hnotMax : ¬ (countDistinctTargets none us.refs > Nayutar.Refs.maxTargets) := by have := hus.maxTargetsOk; omega
        have husMk : ({ owner := none, template := us.template, refs := us.refs, placement := us.placement } : UnitSpecIR) = us := by
          cases us; have := hus.ownerNone; dsimp only at this; subst this; rfl
        unfold decodeCompletedUnitSpec; dsimp only
        change (do
          let (owner, uOwner) : Option String × Bool ←
            match csf.get "owner" with
            | none => Except.ok (none, false)
            | some (.ref segs) =>
              match Nayutar.Refs.parse segs with
              | none => Except.error .malformed
              | some p => if !p.leaf.isEmpty then Except.error .refTarget else Except.ok (some p.obj.name, true)
            | some _ => Except.error .malformed
          let (tmpl, uTmpl) ← extractCompletedUnitTemplate csf false
          let (refList, uRefs) ← decodeCompletedRefsForContainers tmpl.containers (csf.get "refs")
          if countDistinctTargets owner refList > Nayutar.Refs.maxTargets then Except.error .refTarget
          else
            let (placement, uPlacement) : Option PlacementIR × Bool :=
              match csf.get "placement" with
              | none => (none, false)
              | some (.record pfs) =>
                let node := match pfs.get "node" with | some (.str n) => n | _ => ""
                let epoch := match pfs.get "epoch" with | some (.int e) => e | _ => 1
                let uPDevices := (pfs.get "devices").isSome
                let uPForTopology := (pfs.get "forTopology").isSome
                (some { node := node, epoch := epoch }, epoch != 1 || uPDevices || uPForTopology)
              | some _ => (none, false)
            Except.ok (({ owner := owner, template := tmpl, refs := refList, placement := placement } : UnitSpecIR),
                 uOwner || uTmpl || uRefs || uPlacement)) = Except.ok (us, false)
        rw [hgOwn]; simp only [bind, Except.bind]
        rw [htRound]; simp only
        rw [hrfD]; simp only [hnotMax, ite_false]
        rw [hgPl]
        cases hp : us.placement with
        | none => rw [hp] at husMk; simp [husMk]
        | some p =>
          have heq1 := (hus.placementOk p hp).2
          have hpMk : ({ node := p.node, epoch := 1 } : PlacementIR) = p := by cases p; dsimp only at heq1; subst heq1; rfl
          rw [hp] at husMk
          simp [Fields.get, heq1, hpMk, husMk]
      have hstDec : (fun o => match o with
          | none => (none, false) | some (.record stf) => decodeCompletedUnitStatus stf | some _ => (none, false)) stOpt = (st, false) := by
        cases hstE : st with
        | none => simp only [stOpt, hstE, Option.bind_none]
        | some s =>
          have hvs' := hst s hstE
          simp only [stOpt, hstE, Option.bind_some, hvs'.hasData, ite_true]
          exact decodeCompletedUnitStatus_encodeUnitStatus s hvs' hcondsExt
      have hrefsComp : refsValidInTenant (completeKindSchema .unit (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))))) = true := by
        have hoccC : Nayutar.Refs.occurrences (completeKindSchema .unit (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))))) =
            Nayutar.Refs.occurrences (encodeEnvelope ir) := by
          have hspC : Nayutar.Refs.collectFields ["spec"] (completeUnitTemplateFields sfCan) =
              Nayutar.Refs.collectFields ["spec"] (encodeUnitSpec us) := by
            unfold completeUnitTemplateFields; dsimp only
            rw [collectFields_insertFieldIfAbsent_eq _ _ _ rfl, collectFields_insertFieldIfAbsent_eq _ _ _ rfl,
              collectFields_insertFieldIfAbsent_eq _ _ _ rfl, collectFields_insertFieldIfAbsent_eq _ _ _ rfl,
              collectFields_insertFieldIfAbsent_eq _ _ _ rfl, collectFields_insertFieldIfAbsent_eq _ _ _ rfl]
            unfold sfCan encodeUnitSpec; rw [hus.ownerNone, hencC]
            cases us.placement <;> cases us.refs.isEmpty <;>
              simp [built, Nayutar.Envelope.optField, updateFieldValue, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
                hcompNoRefs, collectFields_buildFromItems_containers]
          unfold completeKindSchema encodeEnvelope Nayutar.Refs.occurrences
          rw [hb]; dsimp only
          change Nayutar.Refs.collectValue [] (.record (updateFieldValue "spec" _ (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
              (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))))) =
            Nayutar.Refs.collectValue [] (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
              (.cons "spec" (.record (encodeUnitSpec us)) (Nayutar.Envelope.optField "status" stOpt .nil))))
          simp [updateFieldValue, Nayutar.Refs.collectValue, Nayutar.Refs.collectFields, hspC]
        unfold refsValidInTenant Nayutar.Refs.targets at hrefs ⊢
        rw [hoccC]; exact hrefs
      have htopAllow : fieldsKeysAllowed ["meta", "spec", "status"]
          (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (.cons "spec" (.record sfCan) (Nayutar.Envelope.optField "status" stOpt .nil))) = true := by
        cases stOpt <;> simp [Nayutar.Envelope.optField, fieldsKeysAllowed]
      have hirEq : ({ envMeta := ir.envMeta, body := .unit us st } : EnvelopeIR) = ir := by cases ir; dsimp only at hb; subst hb; rfl
      rw [hcanonTop]
      rw [hkind] at hdecGrp hdecKind hlkKind hdecName hextractMeta
      unfold decodeEnvelope
      simp only [completeKindSchema, updateFieldValue, (by decide : "meta" ≠ "spec"), eq_self, ite_false, ite_true] at hrefsComp hcanVksComp ⊢
      simp only [htopAllow, Bool.not_true, Bool.false_eq_true, ite_false, Fields.get, hgNs,
        (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"), (by decide : "spec" ≠ "status"),
        (by decide : (ResourceKind.unit == ResourceKind.workload) = false),
        Option.isSome_none, hdecGrp, hdecKind, hlkKind, hdecName, hcanShape, hgenRng, hrevRng,
        hcanVks, hcanVksComp, hextractMeta, hlabAnyFalse,
        hrefsComp, bind, Except.bind, Bool.false_and, Bool.false_or, Bool.or_false, ite_true]
      rw [husDec]; dsimp only
      have hgSt : (Nayutar.Envelope.optField "status" stOpt .nil).get "status" = stOpt := by
        cases stOpt <;> rfl
      rw [hgSt]
      cases hstB : stOpt with
      | none =>
        rw [hstB] at hstDec; simp only [Prod.mk.injEq] at hstDec
        have hstN : st = none := hstDec.1.symm; subst hstN
        simp [hirEq]
      | some stv =>
        rw [hstB] at hstDec
        cases stv with
        | record stf =>
          dsimp only at hstDec ⊢
          simp only [hstDec]; simp [hirEq]
        | _ =>
          cases hstE : st with
          | none => simp [stOpt, hstE] at hstB
          | some s => simp [stOpt, hstE] at hstB
    | secret dm =>
      rw [hb] at hbody
      obtain ⟨hkind, hpw, _⟩ := hbody
      have hkvT : ∀ (xs : List (String × String)), fldsTreeSorted (kvToFields xs) := by
        intro xs; induction xs with | nil => trivial | cons _ _ ih => exact ⟨trivial, ih⟩
      have hdocSorted : valTreeSorted (encodeEnvelope ir) := by
        unfold encodeEnvelope; rw [hb]; dsimp only
        cases dm.isEmpty with
        | true => exact ⟨⟨trivial, trivial⟩, ⟨hmSorted, trivial⟩⟩
        | false =>
          rw [sortKV_of_pairwise hpw]
          exact ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩,
            ⟨hmSorted, ⟨⟨⟨trivial, trivial⟩, ⟨⟨(kvToFields_unique_and_sorted hpw).1, hkvT dm⟩, trivial⟩⟩, trivial⟩⟩⟩
      rw [canonValue_of_sorted _ hdocSorted]
      have hdmE : extractDataSpec (match (Nayutar.Envelope.optField "spec"
          (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) .nil).get "spec" with
          | some (.record sf) => some sf | _ => none) = dm := by
        cases h : dm with
        | nil => rfl
        | cons _ _ =>
          simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, Nayutar.Envelope.optField,
            Fields.get, ite_true, extractDataSpec]
          rw [← h, sortKV_of_pairwise hpw, hextractKV]
      have htopAllow : fieldsKeysAllowed ["meta", "spec", "status"]
          (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (Nayutar.Envelope.optField "spec" (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) .nil)) = true := by
        cases dm.isEmpty <;> simp [Nayutar.Envelope.optField, fieldsKeysAllowed]
      have hgSt : (Nayutar.Envelope.optField "spec" (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) .nil).get "status" = none := by
        cases dm.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get]
      have hirEq : ({ envMeta := ir.envMeta, body := .secret dm } : EnvelopeIR) = ir := by cases ir; dsimp only at hb; subst hb; rfl
      have hvs' : validateKindSchema .secret (encodeEnvelope ir) = .ok () := by rw [← hkind]; exact hvs
      rw [hkind] at hdecGrp hdecKind hlkKind hdecName hextractMeta
      unfold decodeEnvelope
      simp only [encodeEnvelope, hb] at hshape hvs' hrefs ⊢
      have hgSp : (Nayutar.Envelope.optField "spec"
          (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) .nil).get "spec" =
          if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil)) := by
        cases dm.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get]
      simp only [htopAllow, Bool.not_true, Bool.false_eq_true, ite_false, Fields.get, hgNs,
        (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"),
        (by decide : (ResourceKind.secret == ResourceKind.workload) = false),
        Option.isSome_none, hdecGrp, hdecKind, hlkKind, hdecName, hshape, hgenRng, hrevRng,
        hvs', completeKindSchema, hextractMeta, hgSt, hgSp, hlabAnyFalse, hrefs, bind, Except.bind,
        Bool.false_and, Bool.or_false, ite_true]
      cases hdm' : dm with
      | nil => simp [extractDataSpec, ← hdm', hirEq]
      | cons _ _ =>
        simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, extractDataSpec, Fields.get, ite_true]
        rw [← hdm', sortKV_of_pairwise hpw, hextractKV, hirEq]
    | configmap dm =>
      rw [hb] at hbody
      obtain ⟨hkind, hpw, _⟩ := hbody
      have hkvT : ∀ (xs : List (String × String)), fldsTreeSorted (kvToFields xs) := by
        intro xs; induction xs with | nil => trivial | cons _ _ ih => exact ⟨trivial, ih⟩
      have hdocSorted : valTreeSorted (encodeEnvelope ir) := by
        unfold encodeEnvelope; rw [hb]; dsimp only
        cases dm.isEmpty with
        | true => exact ⟨⟨trivial, trivial⟩, ⟨hmSorted, trivial⟩⟩
        | false =>
          rw [sortKV_of_pairwise hpw]
          exact ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩,
            ⟨hmSorted, ⟨⟨⟨trivial, trivial⟩, ⟨⟨(kvToFields_unique_and_sorted hpw).1, hkvT dm⟩, trivial⟩⟩, trivial⟩⟩⟩
      rw [canonValue_of_sorted _ hdocSorted]
      have htopAllow : fieldsKeysAllowed ["meta", "spec", "status"]
          (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (Nayutar.Envelope.optField "spec" (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) .nil)) = true := by
        cases dm.isEmpty <;> simp [Nayutar.Envelope.optField, fieldsKeysAllowed]
      have hgSt : (Nayutar.Envelope.optField "spec" (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) .nil).get "status" = none := by
        cases dm.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get]
      have hirEq : ({ envMeta := ir.envMeta, body := .configmap dm } : EnvelopeIR) = ir := by cases ir; dsimp only at hb; subst hb; rfl
      have hvs' : validateKindSchema .configmap (encodeEnvelope ir) = .ok () := by rw [← hkind]; exact hvs
      rw [hkind] at hdecGrp hdecKind hlkKind hdecName hextractMeta
      unfold decodeEnvelope
      simp only [encodeEnvelope, hb] at hshape hvs' hrefs ⊢
      have hgSp : (Nayutar.Envelope.optField "spec"
          (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) .nil).get "spec" =
          if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil)) := by
        cases dm.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get]
      simp only [htopAllow, Bool.not_true, Bool.false_eq_true, ite_false, Fields.get, hgNs,
        (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"),
        (by decide : (ResourceKind.configmap == ResourceKind.workload) = false),
        Option.isSome_none, hdecGrp, hdecKind, hlkKind, hdecName, hshape, hgenRng, hrevRng,
        hvs', completeKindSchema, hextractMeta, hgSt, hgSp, hlabAnyFalse, hrefs, bind, Except.bind,
        Bool.false_and, Bool.or_false, ite_true]
      cases hdm' : dm with
      | nil => simp [extractDataSpec, ← hdm', hirEq]
      | cons _ _ =>
        simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, extractDataSpec, Fields.get, ite_true]
        rw [← hdm', sortKV_of_pairwise hpw, hextractKV, hirEq]
    | networkpolicy ns =>
      rw [hb] at hbody
      obtain ⟨hkind, hcan, hbound, hallV⟩ := hbody
      have hfk := fromKeyedSlice_netpolRules_ok hcan hbound (fun r hr => (hallV r hr).keyOk)
      let built := Nayutar.OrderedSet.buildFromItems 0 (ns.rules.map netpolRuleToItem)
      have hfkItems : Nayutar.OrderedSet.fromItems (ns.rules.map netpolRuleToItem) = .ok built := by
        unfold Nayutar.OrderedSet.fromKeyedSlice at hfk
        have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
        rw [hvkf] at hfk; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hfk
        rw [extractKeyedItems_netpolRules (fun r hr => (hallV r hr).keyOk)] at hfk; exact hfk
      obtain ⟨hbuiltU, esB, hentB, hlenB, hatB⟩ := Nayutar.OrderedSet.fromItems_entries_roundtrip _ built hfkItems
      have hcanonTop : canonValue (encodeEnvelope ir) =
          .record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (.cons "spec" (.record (.cons "intraTenant" (.enum (intraToEnum ns.intraTenant))
              (Nayutar.Envelope.optField "rules" (if ns.rules.isEmpty then none else some (Value.record (canonFields built))) .nil))) .nil)) := by
        unfold encodeEnvelope encodeNetpolSpec
        rw [hb]; dsimp only
        rw [hfk]
        have hmCanonF : canonFields (encodeEnvelopeMeta ir.envMeta) = encodeEnvelopeMeta ir.envMeta := by
          injection hmCanon
        have hlt1 : Nayutar.Netpol.strLt "meta" "spec" = true := by decide
        have hlt2 : Nayutar.Netpol.strLt "intraTenant" "rules" = true := by decide
        cases ns.rules.isEmpty <;>
          simp [canonValue, canonFields, hmCanonF, insertFieldSorted, Nayutar.Envelope.optField, hlt1, hlt2, built]
      have hcanBuiltU : (Value.record (canonFields built)).unique = true := canonValue_unique (.record built) hbuiltU
      -- Prove canonFields built satisfies netpolRulesSchemaOkAux [] and completeNetpolRulesFields (canonFields built) = canonFields built!
      have hbuiltCompId : completeNetpolRulesFields (canonFields built) = canonFields built := by
        simp only [Value.unique, Bool.and_eq_true] at hbuiltU
        obtain ⟨hbS, _, _, _, hbG⟩ := canonFields_props built hbuiltU.1 hbuiltU.2
        have hbT : valTreeSorted (.record (canonFields built)) := canonValue_treeSorted (.record built) (by simp [Value.unique, hbuiltU])
        have hcP := completeNetpolRulesFields_props hbT.1 hbT.2
        apply fieldsSorted_ext _ _ hcP.1 hbT.1
        intro q
        rw [hcP.2.2, hbG q]
        cases hbg : built.get q with
        | none => rfl
        | some v =>
          -- Every entry in built already has "protocol" present!
          have hhasProto : ∀ {idx : Nat} {rs : List NetpolRuleIR} {w : Value},
              (Nayutar.OrderedSet.buildFromItems idx (rs.map netpolRuleToItem)).get q = some w →
              ∃ (r : NetpolRuleIR) (rec : Fields), w = .record rec ∧ (canonFields rec).get "protocol" = some (.enum (protoToEnum r.protocol)) := by
            intro idx rs w hg
            induction rs generalizing idx with
            | nil => simp [Nayutar.OrderedSet.buildFromItems, Fields.get] at hg
            | cons r0 rt ihr =>
              simp only [List.map_cons, Nayutar.OrderedSet.buildFromItems, Fields.get] at hg
              split at hg
              · cases hg
                refine ⟨r0, _, rfl, ?_⟩
                have hrecU : (Value.record (.cons Nayutar.OrderedSet.orderField (.int (Nayutar.OrderedSet.step * (Int.ofNat idx + 1)))
                    (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields r0) "name"))).unique = true := by
                  obtain ⟨_, _, hnoO, hstU⟩ := netpolRuleToKeyedFields_props r0
                  simp only [Value.unique, Bool.and_eq_true] at hstU ⊢
                  simp [Fields.keysDistinct, Fields.unique, Value.unique, hnoO, hstU.1, hstU.2]
                simp only [Value.unique, Bool.and_eq_true] at hrecU
                unfold netpolRuleToItem
                rw [(canonFields_props _ hrecU.1 hrecU.2).2.2.2.2 "protocol"]
                unfold netpolRuleToKeyedFields
                cases r0.peer <;> cases r0.ports <;>
                  simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, Nayutar.OrderedSet.orderField, Fields.get, canonValue]
              · exact ihr hg
          obtain ⟨r0, rec, rfl, hpG⟩ := hhasProto hbg
          simp only [canonValue, Option.map_some, Option.some.injEq, Value.record.injEq]
          unfold completeNetpolRuleFields insertFieldIfAbsent
          rw [hpG]; rfl
      have hcanSchema : netpolRulesSchemaOkAux [] (canonFields built) = true := by
        -- Every entry in canonFields built has unique int64 order and netpolRuleSchemaOk = true!
        have hbuiltEntInv := Nayutar.OrderedSet.entries_eqv_invariant built (canonFields built) hbuiltU hcanBuiltU
          (value_eqv_canon_right (.record built) hbuiltU)
        -- Use entries_complete_and_sound on canonFields built!
        have hentCan : ∃ esC, Nayutar.OrderedSet.entries (canonFields built) = .ok esC := by
          cases hc : Nayutar.OrderedSet.entries (canonFields built) with
          | error e => have := (hbuiltEntInv.1 e).mpr hc; rw [hentB] at this; cases this
          | ok esC => exact ⟨esC, rfl⟩
        obtain ⟨esC, hEntC⟩ := hentCan
        simp only [Value.unique, Bool.and_eq_true] at hbuiltU hcanBuiltU
        obtain ⟨_, _, _, _, hbG⟩ := canonFields_props built hbuiltU.1 hbuiltU.2
        apply netpolRulesSchemaOkAux_of_props _ _ hcanBuiltU.1
        · intro k v hg
          rw [hbG k] at hg
          cases hbg : built.get k with
          | none => rw [hbg] at hg; cases hg
          | some bv =>
            rw [hbg] at hg; cases hg
            have hgetBuilt := netpolRulesSchemaOkAux_get (netpolRulesSchemaOkAux_buildFromItems (idx := 0) (seen := []) (fun _ hm => nomatch hm) (by simpa using hbound) hallV) hbg
            obtain ⟨hkOk, rec, rfl, hrecOk⟩ := hgetBuilt
            have hrecU : (Value.record rec).unique = true := fields_unique_get built k (.record rec) hbuiltU.2 hbg
            simp only [Value.unique, Bool.and_eq_true] at hrecU
            obtain ⟨_, _, _, _, hrcG⟩ := canonFields_props rec hrecU.1 hrecU.2
            refine ⟨hkOk, canonFields rec, rfl, ?_, ?_⟩
            · unfold netpolRuleSchemaOk at hrecOk ⊢
              simp only [Bool.and_eq_true] at hrecOk ⊢
              obtain ⟨⟨⟨⟨⟨⟨ha, ho⟩, hd⟩, hpt⟩, hci⟩, hpr⟩, hpo⟩ := hrecOk
              have ha' : fieldsKeysAllowed ["order", "direction", "peerTenant", "peerCIDR", "protocol", "ports"] (canonFields rec) = true :=
                fieldsKeysAllowed_canonFields _ rec ha
              refine ⟨⟨⟨⟨⟨⟨ha', ?_⟩, ?_⟩, ?_⟩, ?_⟩, ?_⟩, ?_⟩
              · rw [hrcG]; cases g : rec.get "order" <;> rw [g] at ho <;> try exact ho
                rename_i x; cases x <;> exact ho
              · rw [hrcG]; cases g : rec.get "direction" <;> rw [g] at hd <;> try exact hd
                rename_i x; cases x <;> exact hd
              · rw [hrcG]; cases g : rec.get "peerTenant" <;> rw [g] at hpt <;> try exact hpt
                rename_i x; cases x <;> exact hpt
              · rw [hrcG]; cases g : rec.get "peerCIDR" <;> rw [g] at hci <;> try exact hci
                rename_i x; cases x <;> exact hci
              · rw [hrcG]; cases g : rec.get "protocol" <;> rw [g] at hpr <;> try exact hpr
                rename_i x; cases x <;> exact hpr
              · rw [hrcG]; cases g : rec.get "ports" with
                | none => rfl
                | some x =>
                  rw [g] at hpo
                  cases x with
                  | record pfs =>
                    have hpfsU : (Value.record pfs).unique = true := fields_unique_get rec "ports" (.record pfs) hrecU.2 g
                    simp only [Value.unique, Bool.and_eq_true] at hpfsU
                    obtain ⟨_, _, _, _, hpg⟩ := canonFields_props pfs hpfsU.1 hpfsU.2
                    simp only [Bool.and_eq_true] at hpo
                    have hpA : fieldsKeysAllowed ["min", "max"] (canonFields pfs) = true :=
                      fieldsKeysAllowed_canonFields _ pfs hpo.1.1
                    have hpm1 : reqIntRangeOk minPort maxPort ((canonFields pfs).get "min") = true := by
                      rw [hpg]; cases gm : pfs.get "min" <;> rw [gm] at hpo <;> try exact hpo.1.2
                      rename_i y; cases y <;> exact hpo.1.2
                    have hpm2 : reqIntRangeOk minPort maxPort ((canonFields pfs).get "max") = true := by
                      rw [hpg]; cases gm : pfs.get "max" <;> rw [gm] at hpo <;> try exact hpo.2
                      rename_i y; cases y <;> exact hpo.2
                    simp [canonValue, hpA, hpm1, hpm2]
                  | _ => simp at hpo
            · unfold netpolRuleSchemaOk at hrecOk; simp only [Bool.and_eq_true] at hrecOk
              cases go : rec.get "order" with
              | none => rw [go] at hrecOk; simp at hrecOk
              | some v__10 =>
                cases v__10 with
                | int ord => exact ⟨ord, by rw [hrcG, go]; rfl, List.not_mem_nil⟩
                | _ => rw [go] at hrecOk; simp at hrecOk
        · intro k1 k2 rec1 rec2 o1 o2 hg1 hg2 hne ho1 ho2 heq
          subst heq
          obtain ⟨hstrOrd, hstrKey, _⟩ := Nayutar.OrderedSet.entries_strictly_sorted (canonFields built) esC hEntC
          obtain ⟨hlenC, hsoundC⟩ := Nayutar.OrderedSet.entries_complete_and_sound (canonFields built) esC hEntC
          -- Find entries for k1 and k2 in esC!
          have hfind : ∀ k r o, (canonFields built).get k = some (.record r) → r.get "order" = some (.int o) →
              ∃ e ∈ esC, e.key = k ∧ e.order = o := by
            intro k r o hgk hgo
            have hsub : ∀ z ∈ esC.map Nayutar.OrderedSet.Entry.key, z ∈ fieldsKeys (canonFields built) := by
              intro z hz; rcases List.mem_map.mp hz with ⟨e, he, rfl⟩
              obtain ⟨rr, hrr, _, _⟩ := hsoundC e he
              exact (mem_fieldsKeys_iff _ _).mpr (by simp [hrr])
            have hndEsAux : ∀ (xs : List Nayutar.OrderedSet.Entry),
                xs.Pairwise (fun a b => a.key ≠ b.key) → (xs.map Nayutar.OrderedSet.Entry.key).Nodup := by
              intro xs hpw
              induction xs with
              | nil => exact List.Pairwise.nil
              | cons e0 et ih =>
                simp only [List.pairwise_cons] at hpw
                simp only [List.map_cons, List.nodup_cons]
                refine ⟨fun hm => ?_, ih hpw.2⟩
                rcases List.mem_map.mp hm with ⟨e1, he1, heq⟩
                exact hpw.1 e1 he1 heq.symm
            have hndEs : (esC.map Nayutar.OrderedSet.Entry.key).Nodup := hndEsAux esC hstrKey
            have hkIn := nodup_subset_eq_length (esC.map Nayutar.OrderedSet.Entry.key) (fieldsKeys (canonFields built))
              hndEs (nodup_fieldsKeys _ hcanBuiltU.1) (by rw [List.length_map, fieldsKeys_length, hlenC]) hsub
              k ((mem_fieldsKeys_iff _ _).mpr (by simp [hgk]))
            rcases List.mem_map.mp hkIn with ⟨e, he, rfl⟩
            obtain ⟨rr, hrr, hor, _⟩ := hsoundC e he
            rw [hgk] at hrr; cases hrr; unfold Nayutar.OrderedSet.orderField at hor; rw [hgo] at hor; cases hor
            exact ⟨e, he, rfl, rfl⟩
          obtain ⟨e1, he1, hk1, ho1'⟩ := hfind k1 rec1 o1 hg1 ho1
          obtain ⟨e2, he2, hk2, ho2'⟩ := hfind k2 rec2 o1 hg2 ho2
          obtain ⟨i1, hi1, rfl⟩ := List.getElem_of_mem he1
          obtain ⟨i2, hi2, rfl⟩ := List.getElem_of_mem he2
          by_cases hlt : i1 < i2
          · have := List.pairwise_iff_getElem.mp hstrOrd i1 i2 hi1 hi2 hlt; omega
          · by_cases hgt : i2 < i1
            · have := List.pairwise_iff_getElem.mp hstrOrd i2 i1 hi2 hi1 hgt; omega
            · have hieq : i1 = i2 := by omega
              subst hieq; exact hne (hk1.symm.trans hk2)
      have hcompSp : completeNetpolSpecFields (.cons "intraTenant" (.enum (intraToEnum ns.intraTenant))
          (Nayutar.Envelope.optField "rules" (if ns.rules.isEmpty then none else some (Value.record (canonFields built))) .nil)) =
          .cons "intraTenant" (.enum (intraToEnum ns.intraTenant))
            (Nayutar.Envelope.optField "rules" (if ns.rules.isEmpty then none else some (Value.record (canonFields built))) .nil) := by
        unfold completeNetpolSpecFields insertFieldIfAbsent; dsimp only
        cases ns.rules.isEmpty <;>
          simp [Nayutar.Envelope.optField, updateFieldValue, Fields.get, hbuiltCompId]
      -- Now prove decodeCompletedNetpolSpec on the canonized spec returns .ok (ns, false)!
      have hnsDec : decodeCompletedNetpolSpec (completeNetpolSpecFields (.cons "intraTenant" (.enum (intraToEnum ns.intraTenant))
          (Nayutar.Envelope.optField "rules" (if ns.rules.isEmpty then none else some (Value.record (canonFields built))) .nil))) = .ok (ns, false) := by
        rw [hcompSp]
        unfold decodeCompletedNetpolSpec; dsimp only
        have hintraE : (match some (Value.enum (intraToEnum ns.intraTenant)) with | some (.enum "deny") => Nayutar.Netpol.IntraTenantMode.deny | _ => .allow) = ns.intraTenant := by
          cases ns.intraTenant <;> rfl
        cases hrE : ns.rules with
        | nil =>
          simp [Fields.get, Nayutar.Envelope.optField]
          cases ns with | mk intra rules => dsimp only at hrE; subst hrE; cases intra <;> rfl
        | cons r0 rt =>
          have hbuiltEntInv := Nayutar.OrderedSet.entries_eqv_invariant built (canonFields built) hbuiltU hcanBuiltU
            (value_eqv_canon_right (.record built) hbuiltU)
          cases hEntC : Nayutar.OrderedSet.entries (canonFields built) with
          | error e => have := (hbuiltEntInv.1 e).mpr hEntC; rw [hentB] at this; cases this
          | ok esC =>
            obtain ⟨hlenBC, hatBC⟩ := hbuiltEntInv.2 esB esC hentB hEntC
            have hcanNe : canonFields built ≠ .nil := by
              intro hnil
              have h0 : esC.length = 0 := by
                have := (Nayutar.OrderedSet.entries_complete_and_sound _ _ hEntC).1
                rw [hnil] at this; exact this
              rw [← hlenBC, hlenB, List.length_map, hrE] at h0; simp at h0
            have hordCan : canonicalNetpolOrdersAux 0 esC = true := by
              have haux : ∀ (k : Nat) (xs : List Nayutar.OrderedSet.Entry),
                  (∀ (i : Nat) (hi : i < xs.length), (xs[i]'hi).order = Nayutar.OrderedSet.step * (Int.ofNat (k + i) + 1)) →
                  canonicalNetpolOrdersAux k xs = true := by
                intro k xs hxs
                induction xs generalizing k with
                | nil => rfl
                | cons e0 et ih =>
                  simp only [canonicalNetpolOrdersAux, Bool.and_eq_true, beq_iff_eq]
                  refine ⟨by have h0 := hxs 0 (by simp); simpa only [List.getElem_cons_zero, Nat.add_zero] using h0, ih (k + 1) (fun i hi => by
                    have := hxs (i + 1) (by simp; omega)
                    have hadd : k + (i + 1) = k + 1 + i := by omega
                    simpa [hadd] using this)⟩
              apply haux 0 esC
              intro i hi
              have hiB : i < esB.length := hlenBC ▸ hi
              have hiIt : i < (ns.rules.map netpolRuleToItem).length := hlenB ▸ hiB
              have h1 := (hatBC i hiB hi).2.1
              have h2 := (hatB i hiIt hiB).2.1
              simp only [Nat.zero_add]; exact h1.symm.trans h2
            have hdecRules : decodeCompletedNetpolRules esC = .ok (ns.rules, false) := by
              have haux : ∀ (xs : List Nayutar.OrderedSet.Entry) (rs : List NetpolRuleIR),
                  xs.length = rs.length →
                  (∀ (i : Nat) (hi : i < xs.length) (hr : i < rs.length),
                    (xs[i]'hi).key = (rs[i]'hr).key ∧
                    ValidNetpolRule (rs[i]'hr) ∧
                    Value.eqv (.record (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields (rs[i]'hr)) "name"))
                      (.record (xs[i]'hi).value) = true ∧
                    (Value.record (xs[i]'hi).value).unique = true) →
                  decodeCompletedNetpolRules xs = .ok (rs, false) := by
                intro xs rs hlen hmatch
                induction xs generalizing rs with
                | nil => cases rs with | nil => rfl | cons _ _ => simp at hlen
                | cons e0 et ih =>
                  cases rs with
                  | nil => simp at hlen
                  | cons r1 rt1 =>
                    obtain ⟨hkE, hvr1, heqv1, huE0⟩ := hmatch 0 (by simp) (by simp)
                    simp only [List.getElem_cons_zero] at hkE hvr1 heqv1 huE0
                    have iht := ih rt1 (by simp at hlen; omega) (fun i hi hr => hmatch (i + 1) (by simp; omega) (by simp; omega))
                    have hsrU := (netpolRuleToKeyedFields_props r1).2.2.2
                    simp only [Value.unique, Bool.and_eq_true] at hsrU huE0
                    obtain ⟨hfwd, hbwd⟩ := record_eqv_get_iff hsrU.1 huE0.1 heqv1
                    let s1 := Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields r1) "name"
                    have hsDir : s1.get "direction" = some (.enum (dirToEnum r1.direction)) := by
                      unfold s1 netpolRuleToKeyedFields; cases r1.peer <;> cases r1.ports <;>
                        simp [Nayutar.OrderedSet.stripField, Nayutar.Envelope.optField, Fields.get]
                    have hsProto : s1.get "protocol" = some (.enum (protoToEnum r1.protocol)) := by
                      unfold s1 netpolRuleToKeyedFields; cases r1.peer <;> cases r1.ports <;>
                        simp [Nayutar.OrderedSet.stripField, Nayutar.Envelope.optField, Fields.get]
                    have hsPeerT : s1.get "peerTenant" = match r1.peer with | .tenant pt => some (.str pt) | .cidr _ => none := by
                      unfold s1 netpolRuleToKeyedFields; cases r1.peer <;> cases r1.ports <;>
                        simp [Nayutar.OrderedSet.stripField, Nayutar.Envelope.optField, Fields.get]
                    have hsPeerC : s1.get "peerCIDR" = match r1.peer with | .tenant _ => none | .cidr pc => some (.str pc) := by
                      unfold s1 netpolRuleToKeyedFields; cases r1.peer <;> cases r1.ports <;>
                        simp [Nayutar.OrderedSet.stripField, Nayutar.Envelope.optField, Fields.get]
                    have hsPorts : s1.get "ports" = r1.ports.map (fun pr => .record (.cons "max" (.int pr.max) (.cons "min" (.int pr.min) .nil))) := by
                      unfold s1 netpolRuleToKeyedFields; cases r1.peer <;> cases r1.ports <;>
                        simp [Nayutar.OrderedSet.stripField, Nayutar.Envelope.optField, Fields.get]
                    have heDir : e0.value.get "direction" = some (.enum (dirToEnum r1.direction)) := by
                      obtain ⟨w, hw, hvw⟩ := hfwd "direction" _ hsDir
                      cases w <;> simp [Value.eqv] at hvw; subst hvw; exact hw
                    have heProto : e0.value.get "protocol" = some (.enum (protoToEnum r1.protocol)) := by
                      obtain ⟨w, hw, hvw⟩ := hfwd "protocol" _ hsProto
                      cases w <;> simp [Value.eqv] at hvw; subst hvw; exact hw
                    have hePeer : e0.value.get "peerTenant" = (match r1.peer with | .tenant pt => some (.str pt) | .cidr _ => none) ∧
                        e0.value.get "peerCIDR" = (match r1.peer with | .tenant _ => none | .cidr pc => some (.str pc)) := by
                      cases hpr : r1.peer with
                      | tenant pt =>
                        rw [hpr] at hsPeerT hsPeerC
                        refine ⟨?_, ?_⟩
                        · obtain ⟨w, hw, hvw⟩ := hfwd "peerTenant" _ hsPeerT
                          cases w <;> simp [Value.eqv] at hvw; subst hvw; exact hw
                        · cases h2 : e0.value.get "peerCIDR" with
                          | none => rfl
                          | some w => obtain ⟨v, hv, _⟩ := hbwd "peerCIDR" w h2; rw [hsPeerC] at hv; cases hv
                      | cidr pc =>
                        rw [hpr] at hsPeerT hsPeerC
                        refine ⟨?_, ?_⟩
                        · cases h2 : e0.value.get "peerTenant" with
                          | none => rfl
                          | some w => obtain ⟨v, hv, _⟩ := hbwd "peerTenant" w h2; rw [hsPeerT] at hv; cases hv
                        · obtain ⟨w, hw, hvw⟩ := hfwd "peerCIDR" _ hsPeerC
                          cases w <;> simp [Value.eqv] at hvw; subst hvw; exact hw
                    have hruleDec : decodeCompletedNetpolRule e0.key e0.value = .ok (r1, false) := by
                      have hnotIcmpB : (r1.protocol == .icmp) = false := by
                        cases h : r1.protocol with
                        | icmp => exact absurd h hvr1.notIcmp
                        | any | tcp | udp => rfl
                      have hpoPeer := hvr1.peerOk
                      have hpoPorts := hvr1.portsOk
                      have hportsEq : (match r1.ports with
                          | none => e0.value.get "ports" = none
                          | some pr => ∃ pfs, e0.value.get "ports" = some (.record pfs) ∧
                              pfs.get "min" = some (.int pr.min) ∧ pfs.get "max" = some (.int pr.max)) := by
                        cases hpt : r1.ports with
                        | none =>
                          rw [hpt] at hsPorts
                          cases h2 : e0.value.get "ports" with
                          | none => rfl
                          | some w => obtain ⟨v, hv, _⟩ := hbwd "ports" w h2; rw [hsPorts] at hv; cases hv
                        | some pr =>
                          rw [hpt] at hsPorts
                          obtain ⟨w, hw, hvw⟩ := hfwd "ports" _ hsPorts
                          cases w with
                          | record pfs =>
                            have hpU : (Value.record pfs).unique = true := fields_unique_get e0.value "ports" (.record pfs) huE0.2 hw
                            simp only [Value.unique, Bool.and_eq_true] at hpU
                            obtain ⟨hpf, _⟩ := record_eqv_get_iff (by simp [Fields.keysDistinct, Fields.get]) hpU.1 hvw
                            have hgMin : pfs.get "min" = some (.int pr.min) := by
                              obtain ⟨v, hv, hvv⟩ := hpf "min" (.int pr.min) (by simp [Fields.get])
                              cases v <;> simp [Value.eqv] at hvv; subst hvv; exact hv
                            have hgMax : pfs.get "max" = some (.int pr.max) := by
                              obtain ⟨v, hv, hvv⟩ := hpf "max" (.int pr.max) (by simp [Fields.get])
                              cases v <;> simp [Value.eqv] at hvv; subst hvv; exact hv
                            exact ⟨pfs, hw, hgMin, hgMax⟩
                          | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
                            simp [Value.eqv] at hvw
                      unfold decodeCompletedNetpolRule
                      rw [heDir, heProto, hePeer.1, hePeer.2, hkE]
                      have hr1Mk : ∀ (d : Nayutar.Netpol.Direction) (pe : PeerIR) (pr : Nayutar.Netpol.RuleProto) (pt : Option PortRangeIR),
                          r1.direction = d → r1.peer = pe → r1.protocol = pr → r1.ports = pt →
                          ({ key := r1.key, direction := d, peer := pe, protocol := pr, ports := pt } : NetpolRuleIR) = r1 := by
                        intro d pe pr pt h1 h2 h3 h4; cases r1; dsimp only at h1 h2 h3 h4; subst h1 h2 h3 h4; rfl
                      cases hpt : r1.ports with
                      | none =>
                        rw [hpt] at hportsEq
                        rw [hportsEq]
                        cases hd : r1.direction <;> cases hpe : r1.peer <;> cases hpr : r1.protocol <;>
                          first
                          | exact absurd hpr hvr1.notIcmp
                          | (rw [hpe] at hpoPeer; simp [ValidPeer] at hpoPeer;
                             simp +zetaHave [dirToEnum, protoToEnum, hpoPeer, bind, Except.bind,
                               hr1Mk _ _ _ _ hd hpe hpr hpt])
                      | some prg =>
                        rw [hpt] at hportsEq hpoPorts
                        obtain ⟨pfs, hpw', hgMin, hgMax⟩ := hportsEq
                        rw [hpw']
                        simp only [ValidPorts] at hpoPorts
                        have hle : ¬ (prg.min > prg.max) := by omega
                        have htu : (r1.protocol != .tcp && r1.protocol != .udp) = false := by
                          rcases hpoPorts.2.2.2 with h | h <;> simp [h]
                        have hprgMk : ({ min := prg.min, max := prg.max } : PortRangeIR) = prg := by cases prg; rfl
                        cases hd : r1.direction <;> cases hpe : r1.peer <;> cases hpr : r1.protocol <;>
                          first
                          | exact absurd hpr hvr1.notIcmp
                          | (rw [hpr] at htu; cases htu; done)
                          | (rw [hpe] at hpoPeer; simp [ValidPeer] at hpoPeer;
                             simp +zetaHave [dirToEnum, protoToEnum, hpoPeer, hgMin, hgMax, hle,
                               bind, Except.bind, hr1Mk _ _ _ _ hd hpe hpr hpt])
                    simp [decodeCompletedNetpolRules, hruleDec, iht, bind, Except.bind]
              apply haux esC ns.rules (by rw [← hlenBC, hlenB, List.length_map])
              intro i hi hr
              have hiB : i < esB.length := hlenBC ▸ hi
              have hiIt : i < (ns.rules.map netpolRuleToItem).length := hlenB ▸ hiB
              have hB := hatB i hiIt hiB
              have hBC := hatBC i hiB hi
              have hstripU := (Nayutar.OrderedSet.entries_strips_order (canonFields built) esC hEntC (esC[i]'hi) (List.getElem_mem hi)).2
              have hitVal : ((ns.rules.map netpolRuleToItem)[i]'hiIt).key = (ns.rules[i]'hr).key ∧
                  ((ns.rules.map netpolRuleToItem)[i]'hiIt).value = Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields (ns.rules[i]'hr)) "name" := by
                simp [List.getElem_map, netpolRuleToItem]
              exact ⟨hBC.1.symm.trans (hB.1.trans hitVal.1),
                hallV _ (List.getElem_mem hr),
                by rw [← hitVal.2, ← hB.2.2]; exact hBC.2.2,
                hstripU⟩
            simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, Nayutar.Envelope.optField, Fields.get,
              (by decide : "intraTenant" ≠ "rules"), ite_true]
            cases hcb : canonFields built with
            | nil => exact absurd hcb hcanNe
            | cons _ _ _ =>
              rw [← hcb, hEntC]; dsimp only
              cases ns with
              | mk intra rules =>
                dsimp only at hdecRules hordCan hcan ⊢
                cases intra <;>
                  simp [intraToEnum, bind, Except.bind, hdecRules, hordCan, hcan]
      -- Finish decodeEnvelope (canonValue (encodeEnvelope ir)) = .ok ir for networkpolicy!
      let spFs : Fields := .cons "intraTenant" (.enum (intraToEnum ns.intraTenant))
        (Nayutar.Envelope.optField "rules" (if ns.rules.isEmpty then none else some (Value.record (canonFields built))) .nil)
      have hspU : (Value.record spFs).unique = true := by
        simp only [Value.unique, Bool.and_eq_true] at hcanBuiltU
        unfold spFs
        cases ns.rules.isEmpty <;>
          simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
            hcanBuiltU.1, hcanBuiltU.2]
      have hcanShape : Nayutar.Envelope.shape (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record spFs) .nil))) = true := by
        obtain ⟨hmU, hmOk⟩ := encodeEnvelopeMeta_unique_and_ok hmVal
        simp only [Value.unique, Bool.and_eq_true] at hmU hspU
        unfold Nayutar.Envelope.shape
        simp [Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hspU.1, hspU.2, hmOk]
      have hcanVks : validateKindSchema .networkpolicy (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record spFs) .nil))) = .ok () := by
        have hspSc : specSchemaStructOk .networkpolicy (some (.record spFs)) = true := by
          unfold specSchemaStructOk spFs
          cases ns.rules.isEmpty <;> cases ns.intraTenant <;>
            simp [Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, intraToEnum, hcanSchema]
        unfold validateKindSchema
        simp [Fields.get, hspSc, statusSchemaStructOk, specSchemaRefTargetsOk]
      have hcanNoRefs : ∀ q, Nayutar.Refs.collectFields q (canonFields built) = [] :=
        collectFields_canon_nil built [] (collectFields_buildFromItems_netpol [] 0 ns.rules)
      have hcanRefs : refsValidInTenant (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
          (.cons "spec" (.record spFs) .nil))) = true := by
        have hocc : Nayutar.Refs.occurrences (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta))
            (.cons "spec" (.record spFs) .nil))) = [] := by
          unfold Nayutar.Refs.occurrences spFs
          cases ns.rules.isEmpty <;>
            simp [Nayutar.Envelope.optField, Nayutar.Refs.collectValue, Nayutar.Refs.collectFields,
              collectFields_encodeEnvelopeMeta, hcanNoRefs]
        unfold refsValidInTenant Nayutar.Refs.targets
        rw [hocc]; decide
      have htopAllow : fieldsKeysAllowed ["meta", "spec", "status"]
          (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta)) (.cons "spec" (.record spFs) .nil)) = true := by
        simp [fieldsKeysAllowed]
      have hirEq : ({ envMeta := ir.envMeta, body := .networkpolicy ns } : EnvelopeIR) = ir := by
        cases ir; dsimp only at hb; subst hb; rfl
      rw [hcanonTop]
      rw [hkind] at hdecGrp hdecKind hlkKind hdecName hextractMeta
      change decodeEnvelope (.record (.cons "meta" (.record (encodeEnvelopeMeta ir.envMeta)) (.cons "spec" (.record spFs) .nil))) = .ok ir
      unfold decodeEnvelope
      simp only [htopAllow, Bool.not_true, Bool.false_eq_true, ite_false, Fields.get, hgNs,
        (by decide : "meta" ≠ "spec"), (by decide : "meta" ≠ "status"), (by decide : "spec" ≠ "status"),
        (by decide : (ResourceKind.networkpolicy == ResourceKind.workload) = false),
        Option.isSome_none, hdecGrp, hdecKind, hlkKind, hdecName, hcanShape, hgenRng, hrevRng,
        hcanVks, completeKindSchema, updateFieldValue, hextractMeta, hlabAnyFalse,
        bind, Except.bind, Bool.false_and, Bool.false_or, Bool.or_false, ite_true]
      rw [show completeNetpolSpecFields spFs = spFs from hcompSp] at hnsDec ⊢
      rw [hcanVks]; simp only
      rw [hnsDec]; simp [hcanRefs, hirEq]
  unfold toKRM
  simp [huniq, hten, hdecEnc]



end Nayutar.K8sMap.Proof
