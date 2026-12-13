import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.ValidIR
import Nayutar.Proofs.K8sMap.EncodeKrmSorted

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

/-! ### Part 12: `k8smap_fromKRM_accounts_for_every_leaf` -/

theorem listCharPrefix_refl : ∀ (xs : List Char), listCharPrefix xs xs = true
  | [] => rfl
  | _ :: xs => by simp [listCharPrefix, listCharPrefix_refl xs]

theorem listCharPrefix_append : ∀ (xs ys : List Char), listCharPrefix xs (xs ++ ys) = true
  | [], _ => rfl
  | _ :: xs, ys => by simp [listCharPrefix, listCharPrefix_append xs ys]

theorem listCharPrefix_trans : ∀ {a b c : List Char},
    listCharPrefix a b = true → listCharPrefix b c = true → listCharPrefix a c = true
  | [], _, _, _, _ => rfl
  | _ :: _, [], _, hab, _ => by simp [listCharPrefix] at hab
  | _ :: _, _ :: _, [], _, hbc => by simp [listCharPrefix] at hbc
  | x :: xs, y :: ys, z :: zs, hab, hbc => by
    simp only [listCharPrefix, Bool.and_eq_true, beq_iff_eq] at hab hbc ⊢
    exact ⟨hab.1.trans hbc.1, listCharPrefix_trans hab.2 hbc.2⟩

theorem strHasPrefix_append (a b : String) : strHasPrefix a (a ++ b) = true := by
  unfold strHasPrefix
  rw [String.toList_append]
  exact listCharPrefix_append a.toList b.toList

theorem strHasPrefix_trans {a b c : String}
    (hab : strHasPrefix a b = true) (hbc : strHasPrefix b c = true) :
    strHasPrefix a c = true :=
  listCharPrefix_trans hab hbc

theorem formatLeafPathAux_append : ∀ (acc : String) (p1 p2 : List KrmPathSeg),
    formatLeafPathAux acc (p1 ++ p2) = formatLeafPathAux (formatLeafPathAux acc p1) p2
  | _, [], _ => rfl
  | _, .field _ :: rest, p2 => formatLeafPathAux_append _ rest p2
  | _, .idx _ :: rest, p2 => formatLeafPathAux_append _ rest p2
  | _, .keyed _ :: rest, p2 => formatLeafPathAux_append _ rest p2

theorem formatLeafPath_append {p1 : List KrmPathSeg} (hp1 : p1 ≠ []) (p2 : List KrmPathSeg) :
    formatLeafPath (p1 ++ p2) = formatLeafPathAux (formatLeafPath p1) p2 := by
  cases p1 with
  | nil => exact absurd rfl hp1
  | cons seg r1 => cases seg <;> exact formatLeafPathAux_append _ r1 p2

theorem formatLeafPathAux_hasPrefix : ∀ (acc : String) (p : List KrmPathSeg),
    strHasPrefix acc (formatLeafPathAux acc p) = true
  | acc, [] => by simp [formatLeafPathAux, strHasPrefix, listCharPrefix_refl]
  | acc, .field k :: rest => by
    simp only [formatLeafPathAux]
    have h1 : strHasPrefix acc (acc ++ "." ++ k) = true := by
      rw [String.append_assoc]; exact strHasPrefix_append acc ("." ++ k)
    exact strHasPrefix_trans h1 (formatLeafPathAux_hasPrefix (acc ++ "." ++ k) rest)
  | acc, .idx i :: rest => by
    simp only [formatLeafPathAux]
    have h1 : strHasPrefix acc (acc ++ "[" ++ natToDecStr i ++ "]") = true := by
      rw [String.append_assoc, String.append_assoc]
      exact strHasPrefix_append acc ("[" ++ (natToDecStr i ++ "]"))
    exact strHasPrefix_trans h1 (formatLeafPathAux_hasPrefix (acc ++ "[" ++ natToDecStr i ++ "]") rest)
  | acc, .keyed nm :: rest => by
    simp only [formatLeafPathAux]
    have h1 : strHasPrefix acc (acc ++ "." ++ nm) = true := by
      rw [String.append_assoc]; exact strHasPrefix_append acc ("." ++ nm)
    exact strHasPrefix_trans h1 (formatLeafPathAux_hasPrefix (acc ++ "." ++ nm) rest)

theorem coversPathStr_formatLeafPathAux (acc : String) :
    ∀ (rest : List KrmPathSeg), coversPathStr acc (formatLeafPathAux acc rest) = true
  | [] => by simp [formatLeafPathAux, coversPathStr]
  | .field k :: rest => by
    simp only [formatLeafPathAux]
    have h1 : strHasPrefix (acc ++ ".") (acc ++ "." ++ k) = true := strHasPrefix_append (acc ++ ".") k
    have h2 : strHasPrefix (acc ++ ".") (formatLeafPathAux (acc ++ "." ++ k) rest) = true :=
      strHasPrefix_trans h1 (formatLeafPathAux_hasPrefix _ rest)
    simp [coversPathStr, h2]
  | .idx i :: rest => by
    simp only [formatLeafPathAux]
    have h1 : strHasPrefix (acc ++ "[") (acc ++ "[" ++ natToDecStr i ++ "]") = true := by
      rw [String.append_assoc]; exact strHasPrefix_append (acc ++ "[") (natToDecStr i ++ "]")
    have h2 : strHasPrefix (acc ++ "[") (formatLeafPathAux (acc ++ "[" ++ natToDecStr i ++ "]") rest) = true :=
      strHasPrefix_trans h1 (formatLeafPathAux_hasPrefix _ rest)
    simp [coversPathStr, h2]
  | .keyed nm :: rest => by
    simp only [formatLeafPathAux]
    have h1 : strHasPrefix (acc ++ ".") (acc ++ "." ++ nm) = true := strHasPrefix_append (acc ++ ".") nm
    have h2 : strHasPrefix (acc ++ ".") (formatLeafPathAux (acc ++ "." ++ nm) rest) = true :=
      strHasPrefix_trans h1 (formatLeafPathAux_hasPrefix _ rest)
    simp [coversPathStr, h2]

theorem coveredBy_of_mem {dropped : List String} {p1 p2 : List KrmPathSeg} {d : String}
    (hd : d ∈ dropped) (hne : d ≠ "") (heq : formatLeafPath p1 = d) :
    coveredBy dropped (p1 ++ p2) = true := by
  have hp1 : p1 ≠ [] := fun h => by rw [h] at heq; exact hne heq.symm
  unfold coveredBy; dsimp only
  have hany : dropped.any (fun x => coversPathStr x (formatLeafPath (p1 ++ p2))) = true := by
    apply List.any_eq_true.mpr
    refine ⟨d, hd, ?_⟩
    rw [formatLeafPath_append hp1, heq]
    exact coversPathStr_formatLeafPathAux d p2
  simp [hany]

theorem coveredBy_of_mem_top {dropped : List String} {k : String} {rest : List KrmPathSeg}
    (hd : k ∈ dropped) :
    coveredBy dropped (.field k :: rest) = true := by
  unfold coveredBy; dsimp only
  have hany : dropped.any (fun x => coversPathStr x (formatLeafPath (.field k :: rest))) = true := by
    apply List.any_eq_true.mpr
    exact ⟨k, hd, coversPathStr_formatLeafPathAux k rest⟩
  simp [hany]

theorem coveredBy_mono {ds1 ds2 : List String} {p : List KrmPathSeg}
    (hsub : ∀ d ∈ ds1, d ∈ ds2) (hc : coveredBy ds1 p = true) :
    coveredBy ds2 p = true := by
  unfold coveredBy at hc ⊢; dsimp only at hc ⊢
  split at hc
  · rename_i ha
    rcases List.any_eq_true.mp ha with ⟨d, hd, hcov⟩
    have ha2 : ds2.any (fun x => coversPathStr x (formatLeafPath p)) = true :=
      List.any_eq_true.mpr ⟨d, hsub d hd, hcov⟩
    simp [ha2]
  · split
    · rfl
    · cases p with
      | nil => cases hc
      | cons s1 r1 =>
        cases s1 with
        | idx _ | keyed _ => cases hc
        | field k1 =>
          cases r1 with
          | nil => simp at hc
          | cons s2 r2 =>
            cases s2 with
            | idx _ | keyed _ => simp at hc
            | field dir =>
              cases r2 with
              | nil => simp at hc
              | cons s3 r3 =>
                cases s3 with
                | field _ | keyed _ => simp at hc
                | idx _ =>
                  cases r3 with
                  | nil => simp at hc
                  | cons s4 r4 =>
                    cases s4 with
                    | idx _ | keyed _ => simp at hc
                    | field k4 =>
                      by_cases hk1 : k1 = "spec"
                      · subst hk1
                        cases hcond : ((dir == "ingress" && k4 != "from" && k4 != "ports") || (dir == "egress" && k4 != "to" && k4 != "ports")) with
                        | false => simp [hcond] at hc
                        | true =>
                          simp only [hcond, ite_true] at hc ⊢
                          rcases List.any_eq_true.mp hc with ⟨d, hd, hcov⟩
                          exact List.any_eq_true.mpr ⟨d, hsub d hd, hcov⟩
                      · simp [hk1] at hc

theorem coveredBy_sortStringsUnique {ds : List String} {p : List KrmPathSeg}
    (h : coveredBy (sortStringsUnique ds) p = false) :
    coveredBy ds p = false := by
  cases hc : coveredBy ds p with
  | false => rfl
  | true =>
    have h2 := coveredBy_mono (fun d hd => (mem_sortStringsUnique ds d).mpr hd) hc
    rw [h] at h2; cases h2

theorem coveredBy_netpol_rule_extra {dropped : List String} {dir : Nayutar.Netpol.Direction}
    {k : String} {i : Nat} {rest : List KrmPathSeg}
    (hk1 : k ≠ (match dir with | .ingress => "from" | .egress => "to"))
    (hk2 : k ≠ "ports")
    (hd : ("spec." ++ (match dir with | .ingress => "ingress" | .egress => "egress") ++ "." ++ k) ∈ dropped) :
    coveredBy dropped (.field "spec" :: .field (match dir with | .ingress => "ingress" | .egress => "egress") :: .idx i :: .field k :: rest) = true := by
  cases dir with
  | ingress =>
    unfold coveredBy; dsimp only
    split
    · rfl
    · have hcond : (("ingress" == "ingress" && k != "from" && k != "ports") || ("ingress" == "egress" && k != "to" && k != "ports")) = true := by
        simp [hk1, hk2]
      simp only [hcond, ite_true]
      apply List.any_eq_true.mpr
      refine ⟨"spec.ingress." ++ k, hd, ?_⟩
      have hfmt : formatLeafPath [.field "spec", .field "ingress", .field k] = "spec.ingress." ++ k := by
        simp [formatLeafPath, formatLeafPathAux]
      change coversPathStr ("spec.ingress." ++ k)
        (formatLeafPath ([.field "spec", .field "ingress", .field k] ++ rest)) = true
      rw [formatLeafPath_append (by simp), hfmt]
      exact coversPathStr_formatLeafPathAux _ rest
  | egress =>
    unfold coveredBy; dsimp only
    split
    · rfl
    · have hcond : (("egress" == "ingress" && k != "from" && k != "ports") || ("egress" == "egress" && k != "to" && k != "ports")) = true := by
        simp [hk1, hk2]
      simp only [hcond, ite_true]
      apply List.any_eq_true.mpr
      refine ⟨"spec.egress." ++ k, hd, ?_⟩
      have hfmt : formatLeafPath [.field "spec", .field "egress", .field k] = "spec.egress." ++ k := by
        simp [formatLeafPath, formatLeafPathAux]
      change coversPathStr ("spec.egress." ++ k)
        (formatLeafPath ([.field "spec", .field "egress", .field k] ++ rest)) = true
      rw [formatLeafPath_append (by simp), hfmt]
      exact coversPathStr_formatLeafPathAux _ rest

theorem checkExtraKrmFields_mem {mode : Mode} {pfx : String} {allowed : List String} :
    ∀ {fs : KrmFields} {ds : List String} {k : String} {v : KrmValue},
    checkExtraKrmFields mode pfx allowed fs = .ok ds →
    fs.get k = some v → allowed.contains k = false →
    joinDot pfx k ∈ ds
  | .nil, _, _, _, _, hg, _ => by simp [KrmFields.get] at hg
  | .cons k' _ rest, ds, k, v, h, hg, hnot => by
    simp only [checkExtraKrmFields, bind, Except.bind] at h
    cases htl : checkExtraKrmFields mode pfx allowed rest with
    | error _ => rw [htl] at h; cases h
    | ok tl =>
      rw [htl] at h; dsimp only at h
      simp only [KrmFields.get] at hg
      split at hg
      · rename_i heq; subst heq
        rw [hnot] at h; simp only [Bool.false_eq_true, ite_false] at h
        cases mode with
        | strict => cases h
        | oracleProject => cases h; exact List.mem_cons_self
      · have ih := checkExtraKrmFields_mem htl hg hnot
        split at h
        · cases h; exact ih
        · cases mode with
          | strict => cases h
          | oracleProject => cases h; exact List.mem_cons_of_mem _ ih

theorem krmArrayGetIdx_listToKrmArray : ∀ (xs : List KrmValue) (i : Nat),
    krmArrayGetIdx (listToKrmArray xs) i = xs[i]?
  | [], _ => rfl
  | _ :: _, 0 => rfl
  | _ :: xs, i + 1 => krmArrayGetIdx_listToKrmArray xs i

theorem krmArrayFindByKey_listToKrmArray_none {α : Type} (kf kv : String) (f : α → KrmValue) :
    ∀ (xs : List α),
    (∀ x ∈ xs, ∃ fs s, f x = .obj fs ∧ fs.get kf = some (.str s) ∧ s ≠ kv) →
    krmArrayFindByKey kf kv (listToKrmArray (xs.map f)) = none
  | [], _ => rfl
  | x :: xs, h => by
    obtain ⟨fs, s, hfx, hget, hne⟩ := h x List.mem_cons_self
    simp only [List.map_cons, listToKrmArray, hfx, krmArrayFindByKey, hget, beq_iff_eq, hne, ite_false]
    exact krmArrayFindByKey_listToKrmArray_none kf kv f xs (fun y hy => h y (List.mem_cons_of_mem x hy))

theorem krmArrayFindByKey_listToKrmArray_some {α : Type} (kf kv : String)
    (keyOf : α → String) (f : α → KrmValue) :
    ∀ {xs : List α} {x : α},
    (xs.map keyOf).Nodup →
    (∀ y ∈ xs, ∃ fs, f y = .obj fs ∧ fs.get kf = some (.str (keyOf y))) →
    x ∈ xs → keyOf x = kv →
    krmArrayFindByKey kf kv (listToKrmArray (xs.map f)) = some (f x)
  | [], _, _, _, hm, _ => nomatch hm
  | y :: ys, x, hnd, hobj, hm, hkv => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    obtain ⟨fs, hfy, hget⟩ := hobj y List.mem_cons_self
    rcases List.mem_cons.mp hm with rfl | hmys
    · simp [List.map_cons, listToKrmArray, hfy, krmArrayFindByKey, hget, hkv]
    · have hne : keyOf y ≠ kv := fun heq => hnd.1 (List.mem_map.mpr ⟨x, hmys, hkv.trans heq.symm⟩)
      simp only [List.map_cons, listToKrmArray, hfy, krmArrayFindByKey, hget, beq_iff_eq, hne, ite_false]
      exact krmArrayFindByKey_listToKrmArray_some kf kv keyOf f hnd.2
        (fun z hz => hobj z (List.mem_cons_of_mem y hz)) hmys hkv

theorem stripKrmFieldWhen_id (t : String) (p : KrmValue → Bool) :
    ∀ {fs : KrmFields}, (∀ v, fs.get t = some v → p v = false) →
    fs.keysDistinct = true →
    stripKrmFieldWhen t p fs = fs
  | .nil, _, _ => rfl
  | .cons k v rest, hp, hkd => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hkd
    simp only [stripKrmFieldWhen]
    by_cases hkt : k = t
    · subst hkt
      have hpf : p v = false := hp v (by simp [KrmFields.get])
      simp [hpf]
      exact stripKrmFieldWhen_id k p (fun w hw => by rw [hkd.1] at hw; cases hw) hkd.2
    · simp only [hkt, decide_false, Bool.false_and, Bool.false_eq_true, ite_false]
      congr 1
      exact stripKrmFieldWhen_id t p (fun w hw => hp w (by simp [KrmFields.get, hkt, hw])) hkd.2

theorem updateKrmField_id (t : String) (f : KrmValue → KrmValue) :
    ∀ {fs : KrmFields}, (∀ v, fs.get t = some v → f v = v) →
    fs.keysDistinct = true →
    updateKrmField t f fs = fs
  | .nil, _, _ => rfl
  | .cons k v rest, hf, hkd => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hkd
    simp only [updateKrmField]
    by_cases hkt : k = t
    · subst hkt; simp [hf v (by simp [KrmFields.get])]
    · simp only [hkt, ite_false]
      congr 1
      exact updateKrmField_id t f (fun w hw => hf w (by simp [KrmFields.get, hkt, hw])) hkd.2

theorem insertKrmIfAbsent_of_some {t : String} {v : KrmValue} {fs : KrmFields}
    (h : (fs.get t).isSome = true) : insertKrmIfAbsent t v fs = fs := by
  unfold insertKrmIfAbsent; simp [h]

theorem krmNormalize_canonKrm {krm : KrmValue} (hu : krm.unique = true) :
    krmNormalize (canonKrm krm) = krmNormalize krm := by
  unfold krmNormalize
  rw [canonKrm_of_sorted (canonKrm krm) (canonKrm_treeSorted krm hu)]

theorem normKrmEnvArray_id_of_all : ∀ {xs : List KrmValue},
    (∀ v ∈ xs, normKrmEnvElem v = v) →
    normKrmEnvArray (listToKrmArray xs) = listToKrmArray xs
  | [], _ => rfl
  | v :: vs, h => by
    simp [listToKrmArray, normKrmEnvArray, h v List.mem_cons_self,
      normKrmEnvArray_id_of_all (fun w hw => h w (List.mem_cons_of_mem v hw))]

theorem normKrmCondsArray_id_of_all : ∀ {xs : List KrmValue},
    (∀ v ∈ xs, normKrmCondElem v = v) →
    normKrmCondsArray (listToKrmArray xs) = listToKrmArray xs
  | [], _ => rfl
  | v :: vs, h => by
    simp [listToKrmArray, normKrmCondsArray, h v List.mem_cons_self,
      normKrmCondsArray_id_of_all (fun w hw => h w (List.mem_cons_of_mem v hw))]

theorem normKrmContainersArray_id_of_all : ∀ {xs : List KrmValue},
    (∀ cObj, KrmValue.obj cObj ∈ xs → normKrmContainer cObj = cObj) →
    normKrmContainersArray (listToKrmArray xs) = listToKrmArray xs
  | [], _ => rfl
  | v :: vs, h => by
    cases v with
    | obj cObj =>
      simp [listToKrmArray, normKrmContainersArray, h cObj List.mem_cons_self,
        normKrmContainersArray_id_of_all (fun c hc => h c (List.mem_cons_of_mem _ hc))]
    | null | bool _ | int _ | str _ | arr _ =>
      simp [listToKrmArray, normKrmContainersArray,
        normKrmContainersArray_id_of_all (fun c hc => h c (List.mem_cons_of_mem _ hc))]

theorem encodeKrmContainer_keysDistinct (c : ContainerSpecIR) (rs : List RefIR) :
    (encodeKrmContainer c rs).keysDistinct = true := by
  apply krmFieldsSorted_keysDistinct
  unfold encodeKrmContainer; dsimp only
  exact optKrm_sorted (optKrm_allGt (by decide) (optKrm_allGt (by decide) (optKrm_allGt (by decide) ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩)))
    (optKrm_sorted (optKrm_allGt (by decide) (optKrm_allGt (by decide) ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩))
      (optKrm_sorted (optKrm_allGt (by decide) ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩)
        (optKrm_sorted ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩
          ⟨⟨by decide, optKrm_allGt (by decide) trivial⟩,
            ⟨optKrm_allGt (by decide) trivial, optKrm_sorted trivial trivial⟩⟩)))

theorem encodeKrmPodSpec_keysDistinct (t : UnitTemplateIR) (rs : List RefIR) (pl : Option PlacementIR) :
    (encodeKrmPodSpec t rs pl).keysDistinct = true := by
  apply krmFieldsSorted_keysDistinct
  unfold encodeKrmPodSpec; dsimp only
  exact ⟨optKrm_allGt (by decide) ⟨by decide, optKrm_allGt (by decide) ⟨by decide, trivial⟩⟩,
    optKrm_sorted ⟨by decide, optKrm_allGt (by decide) ⟨by decide, trivial⟩⟩
      ⟨optKrm_allGt (by decide) ⟨by decide, trivial⟩,
        optKrm_sorted ⟨by decide, trivial⟩ ⟨trivial, trivial⟩⟩⟩

theorem normKrmContainer_encodeKrmContainer (c : ContainerSpecIR) (rs : List RefIR) :
    normKrmContainer (encodeKrmContainer c rs) = encodeKrmContainer c rs := by
  have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
      (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
  have hcKD : (encodeKrmContainer c rs).keysDistinct = true := encodeKrmContainer_keysDistinct c rs
  unfold normKrmContainer; dsimp only
  rw [updateKrmField_id "env" _ (fun v hv => by
    unfold encodeKrmContainer at hv; dsimp only at hv
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl] at hv
    cases he : (envEntriesForContainer c.env rs).isEmpty with
    | true =>
      rw [he] at hv; simp only [ite_true] at hv
      rw [hoptGet, ite_neg' (by decide)] at hv
      simp only [KrmFields.get, (by decide : "image" ≠ "env"), (by decide : "name" ≠ "env"), ite_false] at hv
      rw [hoptGet, ite_neg' (by decide)] at hv; cases hv
    | false =>
      rw [he] at hv; simp only [Bool.false_eq_true, ite_false] at hv; cases hv
      dsimp only; congr 1
      apply normKrmEnvArray_id_of_all
      intro x hx
      unfold envEntriesForContainer at hx
      rcases List.mem_map.mp hx with ⟨p, hp, rfl⟩
      rcases List.mem_append.mp ((mem_sortKeyedKrm _ p).mp hp) with hi | href
      · rcases List.mem_map.mp hi with ⟨⟨k, val⟩, _, hpEq⟩
        rw [← hpEq]; simp [mkImmEnvKrm, normKrmEnvElem, KrmFields.get]
      · rcases List.mem_filterMap.mp href with ⟨r, _, hrf⟩
        unfold envRefEntry at hrf
        cases hdk : r.dataKey with
        | none => rw [hdk] at hrf; cases hrf
        | some dk => rw [hdk] at hrf; cases hrf; simp [mkRefEnvKrm, normKrmEnvElem, KrmFields.get]) hcKD]
  have hstArgs : stripKrmFieldWhen "args" isEmptyKrm (encodeKrmContainer c rs) = encodeKrmContainer c rs := by
    apply stripKrmFieldWhen_id _ _ _ hcKD
    intro v hv; unfold encodeKrmContainer at hv; dsimp only at hv
    rw [hoptGet, ite_pos' rfl] at hv
    cases ha : c.args with
    | nil =>
      rw [ha] at hv; simp only [List.isEmpty_nil, ite_true] at hv
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)] at hv
      simp only [KrmFields.get, (by decide : "image" ≠ "args"), (by decide : "name" ≠ "args"), ite_false] at hv
      rw [hoptGet, ite_neg' (by decide)] at hv; cases hv
    | cons _ _ =>
      rw [ha] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false] at hv; cases hv
      simp [stringsToKrmArray, listToKrmArray, isEmptyKrm]
  rw [hstArgs]
  have hstCmd : stripKrmFieldWhen "command" isEmptyKrm (encodeKrmContainer c rs) = encodeKrmContainer c rs := by
    apply stripKrmFieldWhen_id _ _ _ hcKD
    intro v hv; unfold encodeKrmContainer at hv; dsimp only at hv
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl] at hv
    cases ha : c.command with
    | nil =>
      rw [ha] at hv; simp only [List.isEmpty_nil, ite_true] at hv
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)] at hv
      simp only [KrmFields.get, (by decide : "image" ≠ "command"), (by decide : "name" ≠ "command"), ite_false] at hv
      rw [hoptGet, ite_neg' (by decide)] at hv; cases hv
    | cons _ _ =>
      rw [ha] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false] at hv; cases hv
      simp [stringsToKrmArray, listToKrmArray, isEmptyKrm]
  rw [hstCmd]
  have hstEnv : stripKrmFieldWhen "env" isEmptyKrm (encodeKrmContainer c rs) = encodeKrmContainer c rs := by
    apply stripKrmFieldWhen_id _ _ _ hcKD
    intro v hv; unfold encodeKrmContainer at hv; dsimp only at hv
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl] at hv
    cases ha : envEntriesForContainer c.env rs with
    | nil =>
      rw [ha] at hv; simp only [List.isEmpty_nil, ite_true] at hv
      rw [hoptGet, ite_neg' (by decide)] at hv
      simp only [KrmFields.get, (by decide : "image" ≠ "env"), (by decide : "name" ≠ "env"), ite_false] at hv
      rw [hoptGet, ite_neg' (by decide)] at hv; cases hv
    | cons _ _ =>
      rw [ha] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false] at hv; cases hv
      simp [listToKrmArray, isEmptyKrm]
  rw [hstEnv]
  have hstEF : stripKrmFieldWhen "envFrom" isEmptyKrm (encodeKrmContainer c rs) = encodeKrmContainer c rs := by
    apply stripKrmFieldWhen_id _ _ _ hcKD
    intro v hv; unfold encodeKrmContainer at hv; dsimp only at hv
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl] at hv
    cases ha : envFromEntriesForContainer rs with
    | nil =>
      rw [ha] at hv; simp only [List.isEmpty_nil, ite_true] at hv
      simp only [KrmFields.get, (by decide : "image" ≠ "envFrom"), (by decide : "name" ≠ "envFrom"), ite_false] at hv
      rw [hoptGet, ite_neg' (by decide)] at hv; cases hv
    | cons _ _ =>
      rw [ha] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false] at hv; cases hv
      simp [listToKrmArray, isEmptyKrm]
  rw [hstEF]
  apply stripKrmFieldWhen_id _ _ _ hcKD
  intro v hv; unfold encodeKrmContainer at hv; dsimp only at hv
  rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)] at hv
  simp only [KrmFields.get, (by decide : "image" ≠ "volumeMounts"), (by decide : "name" ≠ "volumeMounts"), ite_false] at hv
  rw [hoptGet, ite_neg' (by decide)] at hv; cases hv

theorem normKrmPodSpec_encodeKrmPodSpec {t : UnitTemplateIR} {rs : List RefIR} {pl : Option PlacementIR}
    (_ht : ValidUnitTemplate t) (_hr : ValidRefs (templateEnvKeys t.containers) rs) :
    normKrmPodSpec (encodeKrmPodSpec t rs pl) = encodeKrmPodSpec t rs pl := by
  have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
      (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
  have hpsKD : (encodeKrmPodSpec t rs pl).keysDistinct = true := encodeKrmPodSpec_keysDistinct t rs pl
  unfold normKrmPodSpec; dsimp only
  rw [updateKrmField_id "containers" _ (fun v hv => by
    unfold encodeKrmPodSpec at hv; simp [KrmFields.get] at hv; subst hv
    dsimp only; congr 1
    apply normKrmContainersArray_id_of_all
    intro cObj hcObj
    rcases List.mem_map.mp hcObj with ⟨c, _, hcEq⟩
    cases hcEq
    exact normKrmContainer_encodeKrmContainer c _) hpsKD]
  have hhasRst : ((encodeKrmPodSpec t rs pl).get "restartPolicy").isSome = true := by
    unfold encodeKrmPodSpec; dsimp only; cases pl <;> simp [optKrm, KrmFields.get]
  have hhasGrace : ((encodeKrmPodSpec t rs pl).get "terminationGracePeriodSeconds").isSome = true := by
    unfold encodeKrmPodSpec; dsimp only
    cases pl <;> cases (t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass) <;> simp [optKrm, KrmFields.get]
  rw [insertKrmIfAbsent_of_some hhasRst, insertKrmIfAbsent_of_some hhasGrace]
  apply stripKrmFieldWhen_id _ _ _ hpsKD
  intro v hv; unfold encodeKrmPodSpec at hv; dsimp only at hv
  simp only [KrmFields.get, (by decide : "containers" ≠ "volumes"), ite_false] at hv
  rw [hoptGet, ite_neg' (by decide)] at hv
  simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "volumes"), ite_false] at hv
  rw [hoptGet, ite_neg' (by decide)] at hv
  simp only [KrmFields.get, (by decide : "terminationGracePeriodSeconds" ≠ "volumes"), ite_false] at hv
  cases hv

theorem krmNormalize_encodeKRM {tenant : String} {ir : EnvelopeIR}
    (hval : ValidIR ir) :
    krmNormalize (encodeKRM tenant ir).primary = (encodeKRM tenant ir).primary := by
  have hsorted : krmTreeSorted (encodeKRM tenant ir).primary := encodeKRM_sorted tenant ir hval
  have hcanon : canonKrm (encodeKRM tenant ir).primary = (encodeKRM tenant ir).primary :=
    canonKrm_of_sorted _ hsorted
  obtain ⟨hmVal, hbody⟩ := hval
  have hmetaS : krmTreeSorted (.obj (encodeKrmMetadata tenant ir.envMeta)) := encodeKrmMetadata_sorted tenant ir.envMeta hmVal
  have hmetaStrip : stripKrmFieldWhen "labels" isEmptyKrm (encodeKrmMetadata tenant ir.envMeta) =
      encodeKrmMetadata tenant ir.envMeta := by
    apply stripKrmFieldWhen_id _ _ _ (krmFieldsSorted_keysDistinct hmetaS.1)
    intro v hv
    have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
        (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
      intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
    unfold encodeKrmMetadata at hv
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl] at hv
    cases hl : ir.envMeta.labels with
    | nil =>
      rw [hl] at hv; simp only [List.isEmpty_nil, ite_true] at hv
      simp only [KrmFields.get, (by decide : "name" ≠ "labels"), (by decide : "namespace" ≠ "labels"), ite_false] at hv
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)] at hv; cases hv
    | cons _ _ =>
      rw [hl] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false] at hv; cases hv
      rw [← hl, sortKV_of_pairwise hmVal.labelsSorted, hl]; simp [kvToKrmFields, isEmptyKrm]
  have hcondNorm : ∀ (cs : List CondIR), normKrmCondsArray (encodeKrmConds cs) = encodeKrmConds cs := by
    intro cs; unfold encodeKrmConds
    apply normKrmCondsArray_id_of_all
    intro x hx; rcases List.mem_map.mp hx with ⟨c, _, rfl⟩
    unfold encodeKrmCond normKrmCondElem
    cases c.since <;> simp [optKrm, stripKrmFieldWhen, isNullKrm]
  unfold krmNormalize; dsimp only
  rw [hcanon]
  cases hb : ir.body with
  | workload ws st =>
    rw [hb] at hbody; obtain ⟨hkind, _, hws, hst⟩ := hbody
    unfold encodeKRM; rw [hb, hkind]; dsimp only
    have hstNorm : normKrmStatus (.cons "apiVersion" (.str "apps/v1")
        (.cons "kind" (.str "ReplicaSet")
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta))
            (.cons "spec" (.obj (encodeKrmReplicaSetSpec ir.envMeta.name ws))
              (optKrm "status" (st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none)) .nil))))) =
        .cons "apiVersion" (.str "apps/v1")
        (.cons "kind" (.str "ReplicaSet")
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta))
            (.cons "spec" (.obj (encodeKrmReplicaSetSpec ir.envMeta.name ws))
              (optKrm "status" (st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none)) .nil)))) := by
      cases hstE : st with
      | none => simp [normKrmStatus, optKrm, updateKrmField, stripKrmFieldWhen]
      | some s =>
        have hvs := hst s hstE
        simp only [Option.bind_some, hvs.hasData, ite_true, optKrm]
        have hstS : krmTreeSorted (.obj (encodeKrmReplicaSetStatus s)) := encodeKrmReplicaSetStatus_sorted s
        have hstKD := krmFieldsSorted_keysDistinct hstS.1
        have hstC : stripKrmFieldWhen "conditions" isEmptyKrm (encodeKrmReplicaSetStatus s) = encodeKrmReplicaSetStatus s := by
          apply stripKrmFieldWhen_id _ _ _ hstKD
          intro v hv; unfold encodeKrmReplicaSetStatus at hv
          cases hc : s.conditions with
          | nil =>
            rw [hc] at hv; simp only [List.isEmpty_nil, ite_true, optKrm] at hv
            cases h1_ : s.observedGeneration <;> cases h2_ : s.readyUnits <;> cases h3_ : s.currentUnits <;>
              simp [h1_, h2_, h3_, KrmFields.get] at hv
          | cons _ _ =>
            rw [hc] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, optKrm, KrmFields.get, ite_true] at hv
            cases hv; unfold encodeKrmConds; rw [← hc, sortConds_of_pairwise hvs.condsOk.1, hc]; simp [listToKrmArray, isEmptyKrm]
        have hneSt : isEmptyKrm (KrmValue.obj (encodeKrmReplicaSetStatus s)) = false := by
          have hh := hvs.hasData; unfold hasWorkloadStatusData at hh
          unfold encodeKrmReplicaSetStatus
          cases h0_ : s.conditions.isEmpty <;> cases h1_ : s.observedGeneration <;> cases h2_ : s.readyUnits <;> cases h3_ : s.currentUnits <;>
            simp [h0_, h1_, h2_, h3_, optKrm, isEmptyKrm] at hh ⊢
        unfold normKrmStatus; dsimp only [updateKrmField]
        rw [updateKrmField_id "conditions" _ (fun v hv => by
          unfold encodeKrmReplicaSetStatus at hv
          cases hc : s.conditions with
          | nil =>
            rw [hc] at hv; simp only [List.isEmpty_nil, ite_true, optKrm] at hv
            cases h1_ : s.observedGeneration <;> cases h2_ : s.readyUnits <;> cases h3_ : s.currentUnits <;>
              simp [h1_, h2_, h3_, KrmFields.get] at hv
          | cons _ _ =>
            rw [hc] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, optKrm, KrmFields.get, ite_true] at hv
            cases hv; simp [hcondNorm]) hstKD]
        simp [stripKrmFieldWhen, hstC, hneSt]
    have hspNorm : updateKrmField "template" (fun tv => match tv with
        | .obj tObj => .obj (updateKrmField "spec" (fun psv => match psv with
          | .obj psObj => .obj (normKrmPodSpec psObj) | x => x) tObj)
        | x => x) (encodeKrmReplicaSetSpec ir.envMeta.name ws) = encodeKrmReplicaSetSpec ir.envMeta.name ws := by
      unfold encodeKrmReplicaSetSpec
      simp [updateKrmField, normKrmPodSpec_encodeKrmPodSpec hws.tmplOk hws.refsOk]
    simp only [kindKrmIdentity, updateKrmField, hmetaStrip, KrmFields.get,
      (by decide : "apiVersion" ≠ "metadata"), (by decide : "kind" ≠ "metadata"),
      (by decide : "apiVersion" ≠ "spec"), (by decide : "kind" ≠ "spec"), (by decide : "metadata" ≠ "spec"),
      (by decide : "apiVersion" ≠ "kind"), ite_true, ite_false]
    congr 1
    refine Eq.trans ?_ hstNorm
    exact congrArg (fun x => normKrmStatus (.cons "apiVersion" (.str "apps/v1")
      (.cons "kind" (.str "ReplicaSet")
        (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta))
          (.cons "spec" (.obj x)
            (optKrm "status" (st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none)) .nil)))))) hspNorm
  | unit us st =>
    rw [hb] at hbody; obtain ⟨hkind, hus, hst⟩ := hbody
    unfold encodeKRM; rw [hb, hkind]; dsimp only
    have hstNorm : normKrmStatus (.cons "apiVersion" (.str "v1")
        (.cons "kind" (.str "Pod")
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta))
            (.cons "spec" (.obj (encodeKrmPodSpec us.template us.refs us.placement))
              (optKrm "status" (st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none)) .nil))))) =
        .cons "apiVersion" (.str "v1")
        (.cons "kind" (.str "Pod")
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta))
            (.cons "spec" (.obj (encodeKrmPodSpec us.template us.refs us.placement))
              (optKrm "status" (st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none)) .nil)))) := by
      cases hstE : st with
      | none => simp [normKrmStatus, optKrm, updateKrmField, stripKrmFieldWhen]
      | some s =>
        have hvs := hst s hstE
        simp only [Option.bind_some, hvs.hasData, ite_true, optKrm]
        have hstS : krmTreeSorted (.obj (encodeKrmPodStatus s)) := encodeKrmPodStatus_sorted s
        have hstKD := krmFieldsSorted_keysDistinct hstS.1
        have hstC : stripKrmFieldWhen "conditions" isEmptyKrm (encodeKrmPodStatus s) = encodeKrmPodStatus s := by
          apply stripKrmFieldWhen_id _ _ _ hstKD
          intro v hv; unfold encodeKrmPodStatus at hv; dsimp only at hv
          cases hc : s.conditions with
          | nil =>
            rw [hc] at hv; simp only [List.isEmpty_nil, ite_true, optKrm] at hv
            cases h1_ : s.containers.isEmpty <;> cases h2_ : s.observedGeneration <;> cases h3_ : s.phase <;>
              simp [h1_, h2_, h3_, KrmFields.get] at hv
          | cons _ _ =>
            rw [hc] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, optKrm, KrmFields.get, ite_true] at hv
            cases hv; unfold encodeKrmConds; rw [← hc, sortConds_of_pairwise hvs.condsOk.1, hc]; simp [listToKrmArray, isEmptyKrm]
        have hneSt : isEmptyKrm (KrmValue.obj (encodeKrmPodStatus s)) = false := by
          have hh := hvs.hasData; unfold hasUnitStatusData at hh
          have hcross := hvs.crossOk
          unfold encodeKrmPodStatus; dsimp only
          cases hcs : s.containers with
          | nil =>
            rw [hcs] at hcross hh; obtain ⟨hrcN, hleN⟩ := hcross
            rw [hrcN, hleN] at hh
            cases h0_ : s.conditions.isEmpty <;> cases h3_ : s.observedGeneration <;> cases h4_ : s.phase <;>
              simp [h0_, h3_, h4_, optKrm, isEmptyKrm] at hh ⊢
          | cons _ _ =>
            cases s.conditions.isEmpty <;> simp [optKrm, isEmptyKrm]
        unfold normKrmStatus; dsimp only [updateKrmField]
        rw [updateKrmField_id "conditions" _ (fun v hv => by
          unfold encodeKrmPodStatus at hv; dsimp only at hv
          cases hc : s.conditions with
          | nil =>
            rw [hc] at hv; simp only [List.isEmpty_nil, ite_true, optKrm] at hv
            cases h1_ : s.containers.isEmpty <;> cases h2_ : s.observedGeneration <;> cases h3_ : s.phase <;>
              simp [h1_, h2_, h3_, KrmFields.get] at hv
          | cons _ _ =>
            rw [hc] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, optKrm, KrmFields.get, ite_true] at hv
            cases hv; simp [hcondNorm]) hstKD]
        simp [stripKrmFieldWhen, hstC, hneSt]
    simp [kindKrmIdentity, updateKrmField, hmetaStrip, KrmFields.get,
      normKrmPodSpec_encodeKrmPodSpec hus.tmplOk hus.refsOk, hstNorm]
  | secret dm =>
    rw [hb] at hbody; obtain ⟨hkind, hpw, _⟩ := hbody
    unfold encodeKRM; rw [hb, hkind]; dsimp only
    cases hdm : dm with
    | nil => simp [kindKrmIdentity, optKrm, updateKrmField, hmetaStrip, KrmFields.get, stripKrmFieldWhen]
    | cons _ _ =>
      rw [← hdm, sortKV_of_pairwise hpw, hdm]
      simp [kindKrmIdentity, optKrm, updateKrmField, hmetaStrip, KrmFields.get, stripKrmFieldWhen, kvToKrmSecretFields, isEmptyKrm]
  | configmap dm =>
    rw [hb] at hbody; obtain ⟨hkind, hpw, _⟩ := hbody
    unfold encodeKRM; rw [hb, hkind]; dsimp only
    cases hdm : dm with
    | nil => simp [kindKrmIdentity, optKrm, updateKrmField, hmetaStrip, KrmFields.get, stripKrmFieldWhen]
    | cons _ _ =>
      rw [← hdm, sortKV_of_pairwise hpw, hdm]
      simp [kindKrmIdentity, optKrm, updateKrmField, hmetaStrip, KrmFields.get, stripKrmFieldWhen, kvToKrmFields, isEmptyKrm]
  | networkpolicy ns =>
    rw [hb] at hbody; obtain ⟨hkind, _, _, hallV⟩ := hbody
    unfold encodeKRM; rw [hb, hkind]; dsimp only
    have hnormNP : normKrmNetpolSpec (encodeKrmNetpolSpec ns) = encodeKrmNetpolSpec ns := by
      have hnpS : krmTreeSorted (.obj (encodeKrmNetpolSpec ns)) := encodeKrmNetpolSpec_sorted ns
      have hnpKD := krmFieldsSorted_keysDistinct hnpS.1
      have hruleNotIntra : ∀ (pf : String) (r : NetpolRuleIR), isIntraNetpolKrmRule pf (encodeKrmNetpolRule r) = false := by
        intro pf r; unfold encodeKrmNetpolRule isIntraNetpolKrmRule encodeKrmNetpolPeerFields; dsimp only
        cases r.direction <;> cases r.peer <;> cases encodeKrmNetpolPorts r.protocol r.ports <;>
          simp [optKrm, KrmFields.get]
      have hruleNorm : ∀ r ∈ ns.rules, normKrmNetpolRule (encodeKrmNetpolRule r) = encodeKrmNetpolRule r := by
        intro r hr
        have hvr := hallV r hr
        unfold encodeKrmNetpolRule normKrmNetpolRule encodeKrmNetpolPorts; dsimp only
        cases hp : r.protocol with
        | any => cases r.direction <;> simp [optKrm, stripKrmFieldWhen, updateKrmField]
        | icmp => exact absurd hp hvr.notIcmp
        | tcp =>
          have hpo := hvr.portsOk; rw [hp] at hpo
          cases hpr : r.ports with
          | none =>
            cases r.direction <;>
              simp [optKrm, stripKrmFieldWhen, updateKrmField, isEmptyKrm, normKrmNetpolPortObj, insertKrmIfAbsent, KrmFields.get]
          | some pr =>
            rw [hpr] at hpo
            by_cases hgt : pr.max > pr.min
            · have hne : pr.min ≠ pr.max := by omega
              cases r.direction <;>
                simp [hgt, hne, optKrm, stripKrmFieldWhen, updateKrmField, isEmptyKrm, normKrmNetpolPortObj, insertKrmIfAbsent, KrmFields.get]
            · cases r.direction <;>
                simp [hgt, optKrm, stripKrmFieldWhen, updateKrmField, isEmptyKrm, normKrmNetpolPortObj, insertKrmIfAbsent, KrmFields.get]
        | udp =>
          have hpo := hvr.portsOk; rw [hp] at hpo
          cases hpr : r.ports with
          | none =>
            cases r.direction <;>
              simp [optKrm, stripKrmFieldWhen, updateKrmField, isEmptyKrm, normKrmNetpolPortObj, insertKrmIfAbsent, KrmFields.get]
          | some pr =>
            rw [hpr] at hpo
            by_cases hgt : pr.max > pr.min
            · have hne : pr.min ≠ pr.max := by omega
              cases r.direction <;>
                simp [hgt, hne, optKrm, stripKrmFieldWhen, updateKrmField, isEmptyKrm, normKrmNetpolPortObj, insertKrmIfAbsent, KrmFields.get]
            · cases r.direction <;>
                simp [hgt, optKrm, stripKrmFieldWhen, updateKrmField, isEmptyKrm, normKrmNetpolPortObj, insertKrmIfAbsent, KrmFields.get]
      have hdirNorm : ∀ (pf : String) (intra : List KrmValue) (rs : List NetpolRuleIR),
          (∀ v ∈ intra, isIntraNetpolKrmRule pf v = true) →
          (∀ r ∈ rs, r ∈ ns.rules) →
          normKrmNetpolDirRules pf (listToKrmArray (intra ++ rs.map encodeKrmNetpolRule)) =
            listToKrmArray (intra ++ rs.map encodeKrmNetpolRule) := by
        intro pf intra rs hint hrs
        unfold normKrmNetpolDirRules; dsimp only
        rw [krmArrayToList_listToKrmArray]
        have hf1 : (intra ++ rs.map encodeKrmNetpolRule).filter (isIntraNetpolKrmRule pf) = intra := by
          rw [List.filter_append]
          have ha : intra.filter (isIntraNetpolKrmRule pf) = intra := List.filter_eq_self.mpr hint
          have hb' : (rs.map encodeKrmNetpolRule).filter (isIntraNetpolKrmRule pf) = [] := by
            apply List.filter_eq_nil_iff.mpr
            intro v hv; rcases List.mem_map.mp hv with ⟨r, _, rfl⟩
            simp [hruleNotIntra]
          rw [ha, hb', List.append_nil]
        have hf2 : ((intra ++ rs.map encodeKrmNetpolRule).filter (fun v => !isIntraNetpolKrmRule pf v)).map normKrmNetpolRule =
            rs.map encodeKrmNetpolRule := by
          rw [List.filter_append]
          have ha : intra.filter (fun v => !isIntraNetpolKrmRule pf v) = [] := by
            apply List.filter_eq_nil_iff.mpr; intro v hv; simp [hint v hv]
          have hb' : (rs.map encodeKrmNetpolRule).filter (fun v => !isIntraNetpolKrmRule pf v) = rs.map encodeKrmNetpolRule := by
            apply List.filter_eq_self.mpr
            intro v hv; rcases List.mem_map.mp hv with ⟨r, _, rfl⟩; simp [hruleNotIntra]
          rw [ha, hb', List.nil_append, List.map_map]
          apply List.map_congr_left
          intro r hr; exact hruleNorm r (hrs r hr)
        rw [hf1, hf2]
      have hOptG : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
          (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
        intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
      unfold normKrmNetpolSpec; dsimp +zetaHave only
      have hptG : (encodeKrmNetpolSpec ns).get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) := by
        unfold encodeKrmNetpolSpec; dsimp only
        rw [hOptG, ite_neg' (by decide), hOptG, ite_neg' (by decide)]; simp [KrmFields.get]
      rw [hptG]
      change stripKrmFieldWhen "egress" isEmptyKrm
        (stripKrmFieldWhen "ingress" isEmptyKrm
          (updateKrmField "egress" (fun v => match v with | .arr xs => .arr (normKrmNetpolDirRules "to" xs) | x => x)
            (updateKrmField "ingress" (fun v => match v with | .arr xs => .arr (normKrmNetpolDirRules "from" xs) | x => x)
              (encodeKrmNetpolSpec ns)))) = encodeKrmNetpolSpec ns
      rw [updateKrmField_id "ingress" _ (fun v hv => by
        unfold encodeKrmNetpolSpec at hv; dsimp only at hv
        let intraIng : List KrmValue := if ns.intraTenant == .allow then [.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []
        let ingList := intraIng ++ (ns.rules.filter (fun r => r.direction == .ingress)).map encodeKrmNetpolRule
        rw [hOptG, ite_neg' (by decide), hOptG, ite_pos' rfl] at hv
        cases hi : ingList.isEmpty with
        | true => rw [hi] at hv; simp [KrmFields.get] at hv
        | false =>
          rw [hi] at hv; simp only [Bool.false_eq_true, ite_false] at hv; cases hv
          dsimp only; congr 1
          exact hdirNorm "from" intraIng (ns.rules.filter (fun r => r.direction == .ingress))
            (fun x hx => by
              unfold intraIng at hx
              cases hi_ : ns.intraTenant with
              | deny => simp [hi_] at hx
              | allow => simp [hi_] at hx; subst hx; rfl)
            (fun r hr => (List.mem_filter.mp hr).1)) hnpKD]
      rw [updateKrmField_id "egress" _ (fun v hv => by
        unfold encodeKrmNetpolSpec at hv; dsimp only at hv
        let intraEgr : List KrmValue := if ns.intraTenant == .allow then [.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []
        let egrList := intraEgr ++ (ns.rules.filter (fun r => r.direction == .egress)).map encodeKrmNetpolRule
        rw [hOptG, ite_pos' rfl] at hv
        cases he : egrList.isEmpty with
        | true => rw [he] at hv; simp only [ite_true] at hv; rw [hOptG, ite_neg' (by decide)] at hv; simp [KrmFields.get] at hv
        | false =>
          rw [he] at hv; simp only [Bool.false_eq_true, ite_false] at hv; cases hv
          dsimp only; congr 1
          exact hdirNorm "to" intraEgr (ns.rules.filter (fun r => r.direction == .egress))
            (fun x hx => by
              unfold intraEgr at hx
              cases hi_ : ns.intraTenant with
              | deny => simp [hi_] at hx
              | allow => simp [hi_] at hx; subst hx; rfl)
            (fun r hr => (List.mem_filter.mp hr).1)) hnpKD]
      have hstIng : stripKrmFieldWhen "ingress" isEmptyKrm (encodeKrmNetpolSpec ns) = encodeKrmNetpolSpec ns := by
        apply stripKrmFieldWhen_id _ _ _ hnpKD
        intro v hv; unfold encodeKrmNetpolSpec at hv; dsimp only at hv
        let ingList := (if ns.intraTenant == .allow then [.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++
          (ns.rules.filter (fun r => r.direction == .ingress)).map encodeKrmNetpolRule
        have hOptG : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
            (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
          intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
        rw [hOptG, ite_neg' (by decide), hOptG, ite_pos' rfl] at hv
        rw [show ((if ns.intraTenant == .allow then [.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++
          (ns.rules.filter (fun r => r.direction == .ingress)).map encodeKrmNetpolRule) = ingList from rfl] at hv
        cases hi : ingList with
        | nil => rw [hi] at hv; simp [KrmFields.get] at hv
        | cons _ _ => rw [hi] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false] at hv; cases hv; simp [listToKrmArray, isEmptyKrm]
      rw [hstIng]
      apply stripKrmFieldWhen_id _ _ _ hnpKD
      intro v hv; unfold encodeKrmNetpolSpec at hv; dsimp only at hv
      let egrList := (if ns.intraTenant == .allow then [.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++
        (ns.rules.filter (fun r => r.direction == .egress)).map encodeKrmNetpolRule
      have hOptG : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
          (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
        intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
      rw [hOptG, ite_pos' rfl] at hv
      rw [show ((if ns.intraTenant == .allow then [.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++
        (ns.rules.filter (fun r => r.direction == .egress)).map encodeKrmNetpolRule) = egrList from rfl] at hv
      cases he : egrList with
      | nil => rw [he] at hv; simp only [List.isEmpty_nil, ite_true] at hv; rw [hOptG, ite_neg' (by decide)] at hv; simp [KrmFields.get] at hv
      | cons _ _ => rw [he] at hv; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false] at hv; cases hv; simp [listToKrmArray, isEmptyKrm]
    simp [kindKrmIdentity, updateKrmField, hmetaStrip, KrmFields.get, hnormNP]

theorem decodeKrmLabels_eq_kv : ∀ {fs : KrmFields} {xs : List (String × String)},
    decodeKrmLabels fs = .ok xs → kvToKrmFields xs = fs
  | .nil, xs, h => by simp only [decodeKrmLabels, Except.ok.injEq] at h; subst h; rfl
  | .cons k v rest, xs, h => by
    cases v with
    | str s =>
      simp only [decodeKrmLabels] at h; split at h
      · cases h
      · simp only [bind, Except.bind] at h
        cases htl : decodeKrmLabels rest with
        | error _ => rw [htl] at h; cases h
        | ok tl => rw [htl] at h; cases h; simp [kvToKrmFields, decodeKrmLabels_eq_kv htl]
    | null | bool _ | int _ | arr _ | obj _ => simp [decodeKrmLabels] at h

theorem decodeKrmKV_eq_kv {ck : String → Bool} : ∀ {fs : KrmFields} {xs : List (String × String)},
    decodeKrmKV ck fs = .ok xs → kvToKrmFields xs = fs
  | .nil, xs, h => by simp only [decodeKrmKV, Except.ok.injEq] at h; subst h; rfl
  | .cons k v rest, xs, h => by
    simp only [decodeKrmKV] at h; split at h
    · cases h
    · cases v with
      | str s =>
        simp only [bind, Except.bind] at h
        cases htl : decodeKrmKV ck rest with
        | error _ => rw [htl] at h; cases h
        | ok tl => rw [htl] at h; cases h; simp [kvToKrmFields, decodeKrmKV_eq_kv htl]
      | null | bool _ | int _ | arr _ | obj _ => cases h

theorem decodeKrmStringList_eq_arr : ∀ {items : KrmArray} {ss : List String},
    decodeKrmStringList (krmArrayToList items) = .ok ss → stringsToKrmArray ss = items
  | .nil, ss, h => by simp only [krmArrayToList, decodeKrmStringList, Except.ok.injEq] at h; subst h; rfl
  | .cons v rest, ss, h => by
    cases v with
    | str s =>
      simp only [krmArrayToList, decodeKrmStringList, bind, Except.bind] at h
      cases htl : decodeKrmStringList (krmArrayToList rest) with
      | error _ => rw [htl] at h; cases h
      | ok tl =>
        rw [htl] at h; cases h
        simp [stringsToKrmArray, listToKrmArray]
        exact decodeKrmStringList_eq_arr htl
    | null | bool _ | int _ | arr _ | obj _ => simp [krmArrayToList, decodeKrmStringList] at h

theorem updateKrmField_keysDistinct (t : String) (f : KrmValue → KrmValue) :
    ∀ {fs : KrmFields}, fs.keysDistinct = true → (updateKrmField t f fs).keysDistinct = true
  | .nil, _ => rfl
  | .cons k v rest, hkd => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hkd
    simp only [updateKrmField]
    by_cases hkt : k = t
    · subst hkt; simp [KrmFields.keysDistinct, hkd.1, hkd.2]
    · simp only [hkt, ite_false, KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none]
      exact ⟨by rw [updateKrmField_get_ne hkt]; exact hkd.1, updateKrmField_keysDistinct t f hkd.2⟩

theorem stripKrmFieldWhen_keysDistinct (t : String) (p : KrmValue → Bool) :
    ∀ {fs : KrmFields}, fs.keysDistinct = true → (stripKrmFieldWhen t p fs).keysDistinct = true
  | .nil, _ => rfl
  | .cons k v rest, hkd => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hkd
    simp only [stripKrmFieldWhen]
    by_cases hkt : k = t
    · subst hkt
      cases hp : p v with
      | true => simp [hkd.2]
      | false =>
        simp only [Bool.and_false, Bool.false_eq_true, ite_false, KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none]
        exact ⟨by rw [stripKrmFieldWhen_get_self k p hkd.2, hkd.1], stripKrmFieldWhen_keysDistinct k p hkd.2⟩
    · simp only [hkt, decide_false, Bool.false_and, Bool.false_eq_true, ite_false, KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none]
      exact ⟨by rw [stripKrmFieldWhen_get_ne hkt]; exact hkd.1, stripKrmFieldWhen_keysDistinct t p hkd.2⟩

theorem insertKrmSorted_keysDistinct (t : String) (v : KrmValue) :
    ∀ {gs : KrmFields}, gs.keysDistinct = true → gs.get t = none →
    (insertKrmSorted t v gs).keysDistinct = true
  | .nil, _, _ => rfl
  | .cons k0 v0 r0, hgk, hgn => by
    simp only [KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none] at hgk
    simp only [KrmFields.get] at hgn
    split at hgn; · cases hgn
    rename_i hne
    simp only [insertKrmSorted]
    split
    · simp [KrmFields.keysDistinct, KrmFields.get, hne, hgn, hgk.1, hgk.2]
    · simp only [KrmFields.keysDistinct, Bool.and_eq_true, Option.isNone_iff_eq_none]
      exact ⟨by rw [insertKrmSorted_get_ne hne]; exact hgk.1, insertKrmSorted_keysDistinct t v hgk.2 hgn⟩

theorem insertKrmIfAbsent_keysDistinct (t : String) (v : KrmValue) {fs : KrmFields}
    (hkd : fs.keysDistinct = true) : (insertKrmIfAbsent t v fs).keysDistinct = true := by
  unfold insertKrmIfAbsent
  cases hg : fs.get t with
  | some _ => simp [hkd]
  | none =>
    simp only [Option.isSome_none, Bool.false_eq_true, ite_false]
    exact insertKrmSorted_keysDistinct t v hkd hg

theorem krmFieldsKeysOnly_get_none {al : List String} {q : String}
    (hna : al.contains q = false) : ∀ {fs : KrmFields},
    krmFieldsKeysOnly al fs = true → fs.get q = none
  | .nil, _ => rfl
  | .cons k _ rest, hko => by
    simp only [krmFieldsKeysOnly, Bool.and_eq_true] at hko
    have hne : k ≠ q := fun heq => by rw [← heq, hko.1] at hna; cases hna
    simp [KrmFields.get, hne, krmFieldsKeysOnly_get_none hna hko.2]

theorem leafAtAux_isEmptyKrm_none (rf : List String) {v : KrmValue}
    (he : isEmptyKrm v = true) (rest : List KrmPathSeg) :
    leafAtAux rf v rest = none := by
  cases v with
  | obj fs =>
    cases fs with
    | nil => cases rest with | nil => rfl | cons s _ => cases s <;> rfl
    | cons _ _ _ => cases he
  | arr xs =>
    cases xs with
    | nil =>
      cases rest with
      | nil => rfl
      | cons s _ =>
        cases s with
        | field _ => rfl
        | idx _ => simp [leafAtAux, krmArrayGetIdx]; split <;> rfl
        | keyed _ => simp [leafAtAux, krmArrayFindByKey]; split <;> rfl
    | cons _ _ => cases he
  | null | bool _ | int _ | str _ => cases he

theorem leafAtAux_stripKrmFieldWhen_isEmptyKrm (rf : List String) (t : String)
    {fs : KrmFields} (hkd : fs.keysDistinct = true) (rest : List KrmPathSeg) :
    leafAtAux rf (.obj (stripKrmFieldWhen t isEmptyKrm fs)) rest = leafAtAux rf (.obj fs) rest := by
  cases rest with
  | nil => rfl
  | cons seg rest' =>
    cases seg with
    | idx _ | keyed _ => rfl
    | field k =>
      simp only [leafAtAux]
      by_cases hkt : k = t
      · subst hkt
        rw [stripKrmFieldWhen_get_self k isEmptyKrm hkd]
        cases fs.get k with
        | none => rfl
        | some w =>
          dsimp only
          cases he : isEmptyKrm w with
          | false => rfl
          | true => simp [leafAtAux_isEmptyKrm_none (k :: rf) he rest']
      · rw [stripKrmFieldWhen_get_ne hkt]

theorem leafAtAux_emptySubObj (rf : List String) (k : String) (rest : List KrmPathSeg) :
    leafAtAux rf (.obj (.cons k (.obj .nil) .nil)) rest = none := by
  cases rest with
  | nil => rfl
  | cons seg r =>
    cases seg with
    | idx _ | keyed _ => rfl
    | field q =>
      simp only [leafAtAux, KrmFields.get]
      by_cases hkq : k = q
      · subst hkq; simp only [ite_true]; exact leafAtAux_isEmptyKrm_none _ (v := .obj .nil) rfl r
      · simp [hkq]


end Nayutar.K8sMap.Proof
