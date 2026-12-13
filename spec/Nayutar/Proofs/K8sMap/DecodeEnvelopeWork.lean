import Nayutar.K8sMap
import Nayutar.Proofs.OrderedSet
import Nayutar.Proofs.K8sMap.ValidIR

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem decodeCompletedRefsAux_valid {envKeys : List String} :
    ∀ {fs : Fields} {rs : List RefIR},
    fieldsSorted fs → refsMapStructOk fs = true →
    decodeCompletedRefsAux envKeys fs = .ok (rs, false) →
    ValidRefs envKeys rs ∧
    refsToFields rs = fs ∧
    (∀ r ∈ rs, ∃ segs, fs.get r.key = some (.ref segs))
  | .nil, rs, _, _, h => by
    simp only [decodeCompletedRefsAux, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, _⟩
    exact ⟨⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩, rfl, fun _ hm => nomatch hm⟩
  | .cons k v rest, rs, hs, hok, h => by
    cases v with
    | ref segs =>
      simp only [refsMapStructOk, Bool.and_eq_true] at hok
      simp only [decodeCompletedRefsAux] at h
      cases hp : Nayutar.Refs.parse segs with
      | none => rw [hp] at h; cases h
      | some p =>
        rw [hp] at h
        dsimp only at h
        split at h
        · cases h
        · rename_i hsegsEq
          have hsegs : segs = p.qkind :: p.obj.name :: p.leaf := by simpa using hsegsEq
          cases htk : (if p.qkind == "secret" then some RefTargetKind.secret
              else if p.qkind == "configmap" then some RefTargetKind.configmap else none) with
          | none => rw [htk] at h; cases h
          | some tk =>
            rw [htk] at h
            dsimp only at h
            have hqkind : p.qkind = tk.qkind := by
              split at htk
              · rename_i h1; cases htk; exact beq_iff_eq.mp h1
              · split at htk
                · rename_i h2; cases htk; exact beq_iff_eq.mp h2
                · cases htk
            split at h
            · cases h
            · rename_i hobjBad
              simp only [Bool.or_eq_true, bne_iff_ne, ne_eq, beq_iff_eq, not_or, Classical.not_not] at hobjBad
              obtain ⟨⟨⟨hgrp, hknd⟩, hneEmpty⟩, hnoSlash⟩ := hobjBad
              have hobjEq : p.obj = { group := "core", kind := tk.qkind, name := p.obj.name } := by
                cases p_obj : p.obj with
                | mk g kk nn =>
                  rw [p_obj] at hgrp hknd
                  dsimp only at hgrp hknd
                  subst hgrp; subst hknd; rfl
              cases hleaf : p.leaf with
              | nil =>
                rw [hleaf] at h
                simp only [bind, Except.bind] at h
                cases htl : decodeCompletedRefsAux envKeys rest with
                | error _ => rw [htl] at h; cases h
                | ok pair =>
                  rw [htl] at h
                  rcases pair with ⟨tl, utl⟩
                  simp only [Except.ok.injEq, Prod.mk.injEq] at h
                  rcases h with ⟨rfl, rfl⟩
                  obtain ⟨⟨ihpw, ihv⟩, ihf, ihget⟩ := decodeCompletedRefsAux_valid hs.2 hok.2 htl
                  have hsegs' : segs = [tk.qkind, p.obj.name] := by rw [hsegs, hqkind, hleaf]
                  refine ⟨⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, ?_⟩, ?_, ?_⟩
                  · intro q hq
                    obtain ⟨_, hqg⟩ := ihget q hq
                    exact fieldsAllGt_mem_key_lt hs.1 hqg
                  · intro r hr
                    rcases List.mem_cons.mp hr with rfl | hrt
                    · refine ⟨hok.1, hneEmpty, Bool.eq_false_iff.mpr hnoSlash, p, ?_, hobjEq, hleaf⟩
                      rw [← hsegs']; exact hp
                    · exact ihv r hrt
                  · simp [refsToFields, RefIR.toSegs, ← hsegs', ihf]
                  · intro r hr
                    rcases List.mem_cons.mp hr with rfl | hrt
                    · exact ⟨segs, by simp [Fields.get]⟩
                    · obtain ⟨sg, hrg⟩ := ihget r hrt
                      have hne : k ≠ r.key := strLt_ne (fieldsAllGt_mem_key_lt hs.1 hrg)
                      exact ⟨sg, by simp [Fields.get, hne, hrg]⟩
              | cons a l1 =>
                cases l1 with
                | nil =>
                  rw [hleaf] at h; simp only [bind, Except.bind] at h
                  cases htl : decodeCompletedRefsAux envKeys rest <;> rw [htl] at h <;> cases h
                | cons b l2 =>
                  cases l2 with
                  | nil =>
                    rw [hleaf] at h; simp only [bind, Except.bind] at h
                    cases htl : decodeCompletedRefsAux envKeys rest <;> rw [htl] at h <;> cases h
                  | cons dk l3 =>
                    cases l3 with
                    | nil =>
                      rw [hleaf] at h
                      dsimp only at h
                      split at h
                      · rename_i hab
                        simp only [Bool.and_eq_true, beq_iff_eq] at hab
                        obtain ⟨ha, hb⟩ := hab
                        split at h
                        · cases h
                        · rename_i hdk
                          have hdk' : isDataKey dk = true := by simpa using hdk
                          split at h
                          · cases h
                          · rename_i hnotEnv
                            have hnotEnv' : k ∉ envKeys := by
                              simpa [list_contains_eq_false_iff] using hnotEnv
                            simp only [bind, Except.bind] at h
                            cases htl : decodeCompletedRefsAux envKeys rest with
                            | error _ => rw [htl] at h; cases h
                            | ok pair =>
                              rw [htl] at h
                              rcases pair with ⟨tl, utl⟩
                              simp only [Except.ok.injEq, Prod.mk.injEq] at h
                              rcases h with ⟨rfl, rfl⟩
                              obtain ⟨⟨ihpw, ihv⟩, ihf, ihget⟩ := decodeCompletedRefsAux_valid hs.2 hok.2 htl
                              have hsegs' : segs = [tk.qkind, p.obj.name, "spec", "data", dk] := by
                                rw [hsegs, hqkind, hleaf, ha, hb]
                              have hleaf' : p.leaf = ["spec", "data", dk] := by rw [hleaf, ha, hb]
                              refine ⟨⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, ?_⟩, ?_, ?_⟩
                              · intro q hq
                                obtain ⟨_, hqg⟩ := ihget q hq
                                exact fieldsAllGt_mem_key_lt hs.1 hqg
                              · intro r hr
                                rcases List.mem_cons.mp hr with rfl | hrt
                                · refine ⟨hok.1, hneEmpty, Bool.eq_false_iff.mpr hnoSlash, hdk',
                                    ⟨p, ?_, hobjEq, hleaf'⟩, hnotEnv'⟩
                                  rw [← hsegs']; exact hp
                                · exact ihv r hrt
                              · simp [refsToFields, RefIR.toSegs, ← hsegs', ihf]
                              · intro r hr
                                rcases List.mem_cons.mp hr with rfl | hrt
                                · exact ⟨segs, by simp [Fields.get]⟩
                                · obtain ⟨sg, hrg⟩ := ihget r hrt
                                  have hne : k ≠ r.key := strLt_ne (fieldsAllGt_mem_key_lt hs.1 hrg)
                                  exact ⟨sg, by simp [Fields.get, hne, hrg]⟩
                      · simp only [bind, Except.bind] at h
                        cases htl : decodeCompletedRefsAux envKeys rest <;> rw [htl] at h <;> cases h
                    | cons _ _ =>
                      rw [hleaf] at h; simp only [bind, Except.bind] at h
                      cases htl : decodeCompletedRefsAux envKeys rest <;> rw [htl] at h <;> cases h
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | list _ | record _ =>
      simp [refsMapStructOk] at hok

theorem containersSchemaOkAux_get {seen : List Int} : ∀ {fs : Fields} {k : String} {v : Value},
    containersSchemaOkAux seen fs = true → fs.get k = some v →
    Nayutar.Netpol.isValidTenantName k = true ∧ ∃ rec, v = .record rec ∧ containerSpecSchemaOk rec = true
  | .nil, _, _, _, hg => by simp [Fields.get] at hg
  | .cons k' v' rest, k, v, hok, hg => by
    cases v' with
    | record rec =>
      simp only [containersSchemaOkAux] at hok
      split at hok
      · cases hok
      · rename_i hkr
        simp only [Bool.or_eq_true, Bool.not_eq_true', not_or, Bool.not_eq_false] at hkr
        cases hord : rec.get "order" with
        | none => rw [hord] at hok; cases hok
        | some ov =>
          cases ov with
          | int ord =>
            rw [hord] at hok
            simp only [Bool.and_eq_true] at hok
            simp only [Fields.get] at hg
            split at hg
            · rename_i heq; subst heq; cases hg
              exact ⟨hkr.1, rec, rfl, hkr.2⟩
            · exact containersSchemaOkAux_get hok.2 hg
          | _ => rw [hord] at hok; cases hok
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp [containersSchemaOkAux] at hok

set_option maxHeartbeats 800000 in
theorem extractCompletedContainer_valid {name : String} {ord : Int} {rec : Fields}
    (hs : fieldsSorted rec) (ht : fldsTreeSorted rec)
    (hok : containerSpecSchemaOk rec = true)
    (hnameOk : Nayutar.Netpol.isValidTenantName name = true)
    (hord : rec.get Nayutar.OrderedSet.orderField = some (.int ord))
    (hu : (extractCompletedContainer name
      (Nayutar.OrderedSet.stripField (completeContainerFields rec) Nayutar.OrderedSet.orderField)).2 = false) :
    let res := extractCompletedContainer name
      (Nayutar.OrderedSet.stripField (completeContainerFields rec) Nayutar.OrderedSet.orderField)
    ValidContainerSpec res.1 ∧
    res.1.name = name ∧
    canonFields (.cons Nayutar.OrderedSet.orderField (.int ord)
      (Nayutar.OrderedSet.stripField (containerToKeyedFields res.1) "name")) =
      stripContainerEmpty (completeContainerFields rec) := by
  unfold containerSpecSchemaOk at hok
  simp only [Bool.and_eq_true] at hok
  obtain ⟨⟨⟨⟨⟨⟨⟨hallow, _⟩, himg⟩, hcmd⟩, hargs⟩, henv⟩, hmnt⟩, hwd⟩ := hok
  let cr := completeContainerFields rec
  let sr := Nayutar.OrderedSet.stripField cr Nayutar.OrderedSet.orderField
  rw [show completeContainerFields rec = cr from rfl] at hu ⊢
  rw [show Nayutar.OrderedSet.stripField cr Nayutar.OrderedSet.orderField = sr from rfl] at hu ⊢
  have hcrSorted : fieldsSorted cr := completeContainerFields_sorted hs
  have hsr_get : ∀ q, q ≠ Nayutar.OrderedSet.orderField → sr.get q = cr.get q := fun q hq =>
    stripField_get_ne hq cr
  have hcr_other : ∀ q, q ≠ "mounts" → cr.get q = rec.get q := fun q hq =>
    updateFieldValue_get_ne hq _ _
  have hcr_ord : cr.get Nayutar.OrderedSet.orderField = some (.int ord) := by
    rw [hcr_other Nayutar.OrderedSet.orderField (by decide), hord]
  have hcr_mounts : cr.get "mounts" = (rec.get "mounts").map (fun v =>
      match v with | .record mfs => .record (completeMountsFields mfs) | x => x) := by
    unfold cr completeContainerFields
    rw [updateFieldValue_get_self]
    cases rec.get "mounts" with
    | none => rfl
    | some v => cases v <;> rfl
  unfold extractCompletedContainer at hu
  simp only [Bool.or_eq_false_iff] at hu
  obtain ⟨huEnv, huMounts⟩ := hu
  have himgVal : ∃ img, rec.get "image" = some (.str img) ∧ img ≠ "" := by
    cases hg : rec.get "image" with
    | none => rw [hg] at himg; simp [reqNonEmptyStrOk] at himg
    | some v =>
      rw [hg] at himg
      cases v with
      | str s => exact ⟨s, rfl, by simpa [reqNonEmptyStrOk] using himg⟩
      | _ => simp [reqNonEmptyStrOk] at himg
  obtain ⟨img, himgG, himgNe⟩ := himgVal
  have henvProps :
      let env := match sr.get "env" with | some (.record efs) => extractKVFields efs | _ => []
      env.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
      (∀ p ∈ env, isEnvKey p.1 = true) ∧
      (∀ p ∈ env, containsDollarParen p.2 = false) ∧
      (if env.isEmpty then none else some (Value.record (kvToFields (sortKV env)))) =
        match rec.get "env" with
        | some w => if isEmptyValue w then none else some w
        | none => none := by
    rw [hsr_get "env" (by decide), hcr_other "env" (by decide)] at huEnv ⊢
    cases hg : rec.get "env" with
    | none => simp
    | some v =>
      rw [hg] at henv huEnv
      cases v with
      | record efs =>
        have hvt := fldsTreeSorted_get ht hg
        obtain ⟨hpw, hmem, hkv⟩ := extractKVFields_kvMapOk hvt.1 henv
        have hnodol : ∀ p ∈ extractKVFields efs, containsDollarParen p.2 = false := by
          intro p hp
          cases hcd : containsDollarParen p.2 with
          | false => rfl
          | true =>
            have hany : (extractKVFields efs).any (fun x => containsDollarParen x.2) = true :=
              List.any_eq_true.mpr ⟨p, hp, hcd⟩
            rw [hany] at huEnv; cases huEnv
        refine ⟨hpw, fun p hp => (hmem p hp).1, hnodol, ?_⟩
        rw [sortKV_of_pairwise hpw, hkv]
        cases efs with
        | nil => simp [extractKVFields, isEmptyValue]
        | cons _ v' _ =>
          cases v' <;> simp [kvMapOk, extractKVFields, isEmptyValue] at henv ⊢
      | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ => simp at henv
  have hmntNone : rec.get "mounts" = none := by
    rw [hsr_get "mounts" (by decide), hcr_mounts] at huMounts
    cases hg : rec.get "mounts" with
    | none => rfl
    | some v =>
      rw [hg] at hmnt huMounts
      cases v with
      | record mfs =>
        cases mfs with
        | nil => simp [mountsMapSchemaOk, Fields.length] at hmnt
        | cons _ v' _ =>
          cases v' <;> simp [completeMountsFields] at huMounts
      | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
        simp [mountsMapSchemaOk] at hmnt
  have hwdValid : ∀ w, (match sr.get "workingDir" with | some (.str s) => some s | _ => none) = some w → w ≠ "" := by
    rw [hsr_get "workingDir" (by decide), hcr_other "workingDir" (by decide)]
    cases hg : rec.get "workingDir" with
    | none => intro _ h; cases h
    | some v =>
      rw [hg] at hwd
      cases v with
      | str s => intro w hw; cases hw; simpa [optNonEmptyStrOk] using hwd
      | _ => simp [optNonEmptyStrOk] at hwd
  let cRes := (extractCompletedContainer name sr).1
  have hvalidC : ValidContainerSpec cRes := by
    refine ⟨hnameOk, ?_, henvProps.1, henvProps.2.1, henvProps.2.2.1, hwdValid⟩
    simp [cRes, extractCompletedContainer, hsr_get "image" (by decide), hcr_other "image" (by decide), himgG, himgNe]
  refine ⟨hvalidC, rfl, ?_⟩
  -- Prove canonFields (.cons order (.int ord) (stripField (containerToKeyedFields cRes) "name")) = stripContainerEmpty cr
  let encFs := Fields.cons Nayutar.OrderedSet.orderField (.int ord)
    (Nayutar.OrderedSet.stripField (containerToKeyedFields cRes) "name")
  have hencU : (Value.record encFs).unique = true := by
    obtain ⟨_, _, hnoOrd, hstripU⟩ := containerToKeyedFields_props hvalidC
    simp only [Value.unique, Bool.and_eq_true] at hstripU ⊢
    simp [encFs, Fields.keysDistinct, Fields.unique, Value.unique, hnoOrd, hstripU.1, hstripU.2]
  simp only [Value.unique, Bool.and_eq_true] at hencU
  obtain ⟨hcs, _, _, _, hcg⟩ := canonFields_props encFs hencU.1 hencU.2
  have hstSorted : fieldsSorted (stripContainerEmpty cr) := stripContainerEmpty_sorted hcrSorted
  apply fieldsSorted_ext (canonFields encFs) (stripContainerEmpty cr) hcs hstSorted
  intro q
  rw [hcg q]
  have hoptGet : ∀ (k : String) (o : Option Value) (rest : Fields),
      (Nayutar.Envelope.optField k o rest).get q =
        if k = q then match o with | some v => some v | none => rest.get q
        else rest.get q := by
    intro k o rest
    cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
  have hencStrip : ∀ (q : String), q ≠ Nayutar.OrderedSet.orderField → q ≠ "name" →
      encFs.get q = (containerToKeyedFields cRes).get q := by
    intro q h1 h2
    simp only [encFs, Fields.get, Ne.symm h1, ite_false]
    exact stripField_get_ne h2 _
  let c1 := updateFieldValue "mounts" (fun v => match v with | .record mfs => .record (stripMountsEmpty mfs) | x => x) cr
  let c2 := stripFieldWhen "args" isEmptyValue c1
  let c3 := stripFieldWhen "command" isEmptyValue c2
  let c4 := stripFieldWhen "env" isEmptyValue c3
  have hc1s : fieldsSorted c1 := updateFieldValue_sorted hcrSorted
  have hc2s : fieldsSorted c2 := stripFieldWhen_sorted hc1s
  have hc3s : fieldsSorted c3 := stripFieldWhen_sorted hc2s
  have hc4s : fieldsSorted c4 := stripFieldWhen_sorted hc3s
  have hstDef : stripContainerEmpty cr = stripFieldWhen "mounts" isEmptyValue c4 := rfl
  rw [hstDef]
  by_cases hq_ord : q = Nayutar.OrderedSet.orderField
  · subst hq_ord
    rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
      stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
      updateFieldValue_get_ne (by decide), hcr_ord]
    simp [encFs, Fields.get, canonValue]
  · by_cases hq_args : q = "args"
    · subst hq_args
      rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
        stripFieldWhen_get_ne (by decide),
        stripFieldWhen_get_self "args" isEmptyValue (fieldsSorted_keysDistinct hc1s),
        updateFieldValue_get_ne (by decide), hcr_other "args" (by decide)]
      rw [hencStrip "args" (by decide) (by decide)]
      unfold containerToKeyedFields
      rw [hoptGet, ite_pos' rfl]
      have hta : cRes.args = match rec.get "args" with | some (.list vs) => extractStringList vs | _ => [] := by
        simp only [cRes, extractCompletedContainer, hsr_get "args" (by decide), hcr_other "args" (by decide)]
        cases rec.get "args" with
        | none => rfl
        | some v => cases v <;> rfl
      rw [hta]
      cases hg : rec.get "args" with
      | none => simp [hoptGet, Fields.get]
      | some v =>
        rw [hg] at hargs
        cases v with
        | list vs =>
          simp only [optStringListOk] at hargs
          have hst := stringsToValues_extractStringList hargs
          cases vs with
          | nil => simp [extractStringList, isEmptyValue, hoptGet, Fields.get]
          | cons v0 vr =>
            cases v0 <;> simp [valuesAllStrings, extractStringList, isEmptyValue,
              stringsToValues, listToValues] at hargs hst ⊢
            rw [hst]
            exact canonValue_of_sorted (.list (.cons (.str _) vr)) (fldsTreeSorted_get ht hg)
        | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | record _ =>
          simp [optStringListOk] at hargs
    · by_cases hq_cmd : q = "command"
      · subst hq_cmd
        rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
          stripFieldWhen_get_self "command" isEmptyValue (fieldsSorted_keysDistinct hc2s),
          stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
          hcr_other "command" (by decide)]
        rw [hencStrip "command" (by decide) (by decide)]
        unfold containerToKeyedFields
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
        have htc : cRes.command = match rec.get "command" with | some (.list vs) => extractStringList vs | _ => [] := by
          simp only [cRes, extractCompletedContainer, hsr_get "command" (by decide), hcr_other "command" (by decide)]
          cases rec.get "command" with
          | none => rfl
          | some v => cases v <;> rfl
        rw [htc]
        cases hg : rec.get "command" with
        | none => simp [hoptGet, Fields.get]
        | some v =>
          rw [hg] at hcmd
          cases v with
          | list vs =>
            simp only [optStringListOk] at hcmd
            have hst := stringsToValues_extractStringList hcmd
            cases vs with
            | nil => simp [extractStringList, isEmptyValue, hoptGet, Fields.get]
            | cons v0 vr =>
              cases v0 <;> simp [valuesAllStrings, extractStringList, isEmptyValue,
                stringsToValues, listToValues] at hcmd hst ⊢
              rw [hst]
              exact canonValue_of_sorted (.list (.cons (.str _) vr)) (fldsTreeSorted_get ht hg)
          | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | record _ =>
            simp [optStringListOk] at hcmd
      · by_cases hq_env : q = "env"
        · subst hq_env
          rw [stripFieldWhen_get_ne (by decide),
            stripFieldWhen_get_self "env" isEmptyValue (fieldsSorted_keysDistinct hc3s),
            stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
            updateFieldValue_get_ne (by decide), hcr_other "env" (by decide)]
          rw [hencStrip "env" (by decide) (by decide)]
          unfold containerToKeyedFields
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          have heq : (if cRes.env.isEmpty then none else some (Value.record (kvToFields (sortKV cRes.env)))) =
              match rec.get "env" with | some w => if isEmptyValue w then none else some w | none => none :=
            henvProps.2.2.2
          rw [heq]
          cases hg : rec.get "env" with
          | none => simp [Fields.get, hoptGet]
          | some w =>
            dsimp only
            cases hw : isEmptyValue w with
            | true => simp [Fields.get, hoptGet]
            | false =>
              simp only [Bool.false_eq_true, ite_false, Option.map_some, Option.some.injEq]
              exact canonValue_of_sorted w (fldsTreeSorted_get ht hg)
        · by_cases hq_img : q = "image"
          · subst hq_img
            rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
              stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
              updateFieldValue_get_ne (by decide), hcr_other "image" (by decide), himgG]
            rw [hencStrip "image" (by decide) (by decide)]
            unfold containerToKeyedFields
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
            simp [Fields.get, cRes, extractCompletedContainer,
              hsr_get "image" (by decide), hcr_other "image" (by decide), himgG, canonValue]
          · by_cases hq_mnt : q = "mounts"
            · subst hq_mnt
              rw [stripFieldWhen_get_self "mounts" isEmptyValue (fieldsSorted_keysDistinct hc4s),
                stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                stripFieldWhen_get_ne (by decide), updateFieldValue_get_self, hcr_mounts, hmntNone]
              rw [hencStrip "mounts" (by decide) (by decide)]
              unfold containerToKeyedFields
              rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
              simp only [Fields.get, (by decide : "image" ≠ "mounts"), (by decide : "name" ≠ "mounts"), ite_false]
              rw [hoptGet, ite_neg' (by decide)]
              rfl
            · by_cases hq_wd : q = "workingDir"
              · subst hq_wd
                rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                  stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                  updateFieldValue_get_ne (by decide), hcr_other "workingDir" (by decide)]
                rw [hencStrip "workingDir" (by decide) (by decide)]
                unfold containerToKeyedFields
                rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                simp only [Fields.get, (by decide : "image" ≠ "workingDir"), (by decide : "name" ≠ "workingDir"), ite_false]
                rw [hoptGet, ite_pos' rfl]
                simp only [cRes, extractCompletedContainer,
                  hsr_get "workingDir" (by decide), hcr_other "workingDir" (by decide)]
                cases hg : rec.get "workingDir" with
                | none => rfl
                | some v =>
                  rw [hg] at hwd
                  cases v with
                  | str s => rfl
                  | _ => simp [optNonEmptyStrOk] at hwd
              · rw [stripFieldWhen_get_ne hq_mnt, stripFieldWhen_get_ne hq_env,
                  stripFieldWhen_get_ne hq_cmd, stripFieldWhen_get_ne hq_args,
                  updateFieldValue_get_ne hq_mnt, hcr_other q hq_mnt]
                have hq_ord' : q ≠ "order" := hq_ord
                have hnotA : ["order", "image", "command", "args", "env", "mounts", "workingDir"].contains q = false := by
                  simp [hq_ord', hq_img, hq_cmd, hq_args, hq_env, hq_mnt, hq_wd]
                rw [fieldsKeysAllowed_get_none _ q hnotA rec hallow]
                by_cases hq_name : q = "name"
                · subst hq_name
                  simp only [encFs, Fields.get, (by decide : Nayutar.OrderedSet.orderField ≠ "name"), ite_false,
                    stripField_get_self]; rfl
                · rw [hencStrip q hq_ord hq_name]
                  unfold containerToKeyedFields
                  rw [hoptGet, ite_neg' (Ne.symm hq_args), hoptGet, ite_neg' (Ne.symm hq_cmd),
                    hoptGet, ite_neg' (Ne.symm hq_env)]
                  simp only [Fields.get, Ne.symm hq_img, Ne.symm hq_name, ite_false]
                  rw [hoptGet, ite_neg' (Ne.symm hq_wd)]; rfl

theorem extractCompletedContainers_props :
    ∀ {idx : Nat} {es : List Nayutar.OrderedSet.Entry},
    (extractCompletedContainers idx es).2 = false →
    let cs := (extractCompletedContainers idx es).1
    cs.length = es.length ∧
    (∀ (i : Nat) (hi : i < es.length) (hc : i < cs.length),
      (es[i]'hi).order = Nayutar.OrderedSet.step * (Int.ofNat (idx + i) + 1) ∧
      (cs[i]'hc).name = (es[i]'hi).key ∧
      (extractCompletedContainer (es[i]'hi).key (es[i]'hi).value) = (cs[i]'hc, false))
  | _, [], _ =>
    ⟨rfl, fun _ hi _ => by simp at hi⟩
  | idx, e :: es, hu => by
    simp only [extractCompletedContainers, Bool.or_eq_false_iff] at hu ⊢
    obtain ⟨⟨huOrd, huC⟩, huTl⟩ := hu
    have hord0 : e.order = Nayutar.OrderedSet.step * (Int.ofNat idx + 1) := eq_of_bne_eq_false huOrd
    obtain ⟨ihLen, ihGet⟩ :=
      extractCompletedContainers_props (idx := idx + 1) (es := es) huTl
    refine ⟨by simp only [List.length_cons]; exact congrArg (· + 1) ihLen, ?_⟩
    intro i hi hc
    cases i with
    | zero =>
      exact ⟨by simpa using hord0, rfl, Prod.ext rfl huC⟩
    | succ i' =>
      obtain ⟨h1, h2, h3⟩ := ihGet i' (by simp at hi; omega) (by simp at hc; omega)
      have hadd : idx + 1 + i' = idx + (i' + 1) := by omega
      rw [hadd] at h1
      exact ⟨h1, h2, h3⟩

set_option maxHeartbeats 800000 in
theorem extractCompletedUnitTemplate_valid {t : Fields} {reqAlways : Bool} {tmpl : UnitTemplateIR}
    (_ : fieldsSorted t) (ht : fldsTreeSorted t)
    (hok : unitTemplateFieldsOk t = true)
    (hdec : extractCompletedUnitTemplate (completeUnitTemplateFields t) reqAlways = .ok (tmpl, false)) :
    ValidUnitTemplate tmpl ∧
    (reqAlways = true → tmpl.restart = "always") ∧
    (Value.record (encodeEnvelopeContainers tmpl.containers)).unique = true ∧
    (∃ cfs, t.get "containers" = some (.record cfs) ∧
      canonFields (encodeEnvelopeContainers tmpl.containers) = stripContainersEmpty (completeContainersFields cfs)) ∧
    (completeUnitTemplateFields t).get "restart" = some (.enum tmpl.restart) ∧
    (completeUnitTemplateFields t).get "runtimeClass" = some (.str tmpl.runtimeClass) ∧
    (completeUnitTemplateFields t).get "stopGraceMs" = some (.int tmpl.stopGraceMs) ∧
    (completeUnitTemplateFields t).get "backoffBaseMs" = some (.int defaultBackoffBaseMs) ∧
    (completeUnitTemplateFields t).get "backoffMaxMs" = some (.int defaultBackoffMaxMs) ∧
    (completeUnitTemplateFields t).get "backoffResetMs" = some (.int defaultBackoffResetMs) ∧
    t.get "devices" = none ∧
    t.get "deviceTopology" = none := by
  unfold unitTemplateFieldsOk at hok
  simp only [Bool.and_eq_true] at hok
  obtain ⟨⟨⟨⟨⟨⟨⟨hcMapOk, hrcOk⟩, hrstOk⟩, hgrOk⟩, hbbOk⟩, hbmOk⟩, hbrOk⟩, _⟩ := hok
  let ct := completeUnitTemplateFields t
  rw [show completeUnitTemplateFields t = ct from rfl] at hdec ⊢
  have hct_containers : ct.get "containers" = (t.get "containers").map (fun v =>
      match v with | .record cfs => .record (completeContainersFields cfs) | x => x) := by
    unfold ct completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_self]
    cases t.get "containers" with
    | none => rfl
    | some v => cases v <;> rfl
  have hct_restart : ct.get "restart" = match t.get "restart" with
      | some w => some w | none => some (.enum defaultRestartEnum) := by
    unfold ct completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases t.get "restart" <;> rfl
  have hct_rc : ct.get "runtimeClass" = match t.get "runtimeClass" with
      | some w => some w | none => some (.str defaultRuntimeClass) := by
    unfold ct completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases t.get "runtimeClass" <;> rfl
  have hct_grace : ct.get "stopGraceMs" = match t.get "stopGraceMs" with
      | some w => some w | none => some (.int defaultStopGraceMs) := by
    unfold ct completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases t.get "stopGraceMs" <;> rfl
  have hct_bb : ct.get "backoffBaseMs" = match t.get "backoffBaseMs" with
      | some w => some w | none => some (.int defaultBackoffBaseMs) := by
    unfold ct completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      updateFieldValue_get_ne (by decide)]; cases t.get "backoffBaseMs" <;> rfl
  have hct_bm : ct.get "backoffMaxMs" = match t.get "backoffMaxMs" with
      | some w => some w | none => some (.int defaultBackoffMaxMs) := by
    unfold ct completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_self, insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases t.get "backoffMaxMs" <;> rfl
  have hct_br : ct.get "backoffResetMs" = match t.get "backoffResetMs" with
      | some w => some w | none => some (.int defaultBackoffResetMs) := by
    unfold ct completeUnitTemplateFields; dsimp only
    rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_self,
      insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
      updateFieldValue_get_ne (by decide)]; cases t.get "backoffResetMs" <;> rfl
  cases hcg : t.get "containers" with
  | none => rw [hcg] at hcMapOk; simp [containersMapSchemaOk] at hcMapOk
  | some cv =>
    cases cv with
    | record cfs =>
      rw [hcg] at hcMapOk
      simp only [containersMapSchemaOk, Bool.and_eq_true, decide_eq_true_eq] at hcMapOk
      obtain ⟨⟨hcLenLo, hcLenHi⟩, hcAuxOk⟩ := hcMapOk
      have hcfsT : valTreeSorted (.record cfs) := fldsTreeSorted_get ht hcg
      have hccfsP := completeContainersFields_preserves_sorted hcfsT.1
      have hctC : ct.get "containers" = some (.record (completeContainersFields cfs)) := by
        rw [hct_containers, hcg]; rfl
      unfold extractCompletedUnitTemplate at hdec
      rw [hctC] at hdec
      simp only [bind, Except.bind] at hdec
      cases hent : Nayutar.OrderedSet.entries (completeContainersFields cfs) with
      | error _ => rw [hent] at hdec; cases hdec
      | ok es =>
        rw [hent] at hdec
        simp only [Except.ok.injEq, Prod.mk.injEq, Bool.or_eq_false_iff] at hdec
        rcases hdec with ⟨rfl, ⟨⟨⟨⟨⟨⟨⟨huBase, huMax⟩, huReset⟩, huRestart⟩, huGrace⟩, huDevTopo⟩, huDev⟩, huCont⟩⟩
        have hdevNone : t.get "devices" = none := by
          have hct_dev : ct.get "devices" = t.get "devices" := by
            unfold ct completeUnitTemplateFields; dsimp only
            rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
              insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
              insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
              updateFieldValue_get_ne (by decide)]
          rw [hct_dev] at huDev
          cases h : t.get "devices" with
          | none => rfl
          | some _ => rw [h] at huDev; simp at huDev
        have hdevTopoNone : t.get "deviceTopology" = none := by
          have hct_devTopo : ct.get "deviceTopology" = t.get "deviceTopology" := by
            unfold ct completeUnitTemplateFields; dsimp only
            rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
              insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
              insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
              updateFieldValue_get_ne (by decide)]
          rw [hct_devTopo] at huDevTopo
          cases h : t.get "deviceTopology" with
          | none => rfl
          | some _ => rw [h] at huDevTopo; simp at huDevTopo
        have hbbVal : ct.get "backoffBaseMs" = some (.int defaultBackoffBaseMs) := by
          rw [hct_bb] at huBase ⊢
          cases hg : t.get "backoffBaseMs" with
          | none => rfl
          | some v =>
            rw [hg] at hbbOk huBase
            cases v with
            | int n => simp [eq_of_bne_eq_false huBase]
            | _ => simp [optIntRangeOk] at hbbOk
        have hbmVal : ct.get "backoffMaxMs" = some (.int defaultBackoffMaxMs) := by
          rw [hct_bm] at huMax ⊢
          cases hg : t.get "backoffMaxMs" with
          | none => rfl
          | some v =>
            rw [hg] at hbmOk huMax
            cases v with
            | int n => simp [eq_of_bne_eq_false huMax]
            | _ => simp [optIntRangeOk] at hbmOk
        have hbrVal : ct.get "backoffResetMs" = some (.int defaultBackoffResetMs) := by
          rw [hct_br] at huReset ⊢
          cases hg : t.get "backoffResetMs" with
          | none => rfl
          | some v =>
            rw [hg] at hbrOk huReset
            cases v with
            | int n => simp [eq_of_bne_eq_false huReset]
            | _ => simp [optIntRangeOk] at hbrOk
        have hrcVal : ∃ rc, ct.get "runtimeClass" = some (.str rc) ∧ Nayutar.Netpol.isValidTenantName rc = true := by
          rw [hct_rc]
          cases hg : t.get "runtimeClass" with
          | none => exact ⟨defaultRuntimeClass, rfl, by decide⟩
          | some v =>
            rw [hg] at hrcOk
            cases v with
            | str rc => exact ⟨rc, rfl, hrcOk⟩
            | _ => simp at hrcOk
        obtain ⟨rcStr, hrcG, hrcValid⟩ := hrcVal
        have hrstVal : ∃ r, ct.get "restart" = some (.enum r) ∧ (r = "never" ∨ r = "onFailure" ∨ r = "always") := by
          rw [hct_restart]
          cases hg : t.get "restart" with
          | none => exact ⟨defaultRestartEnum, rfl, Or.inr (Or.inl rfl)⟩
          | some v =>
            rw [hg] at hrstOk
            cases v with
            | enum r =>
              simp only [Bool.or_eq_true, beq_iff_eq] at hrstOk
              exact ⟨r, rfl, by rcases hrstOk with (rfl | rfl) | rfl <;> simp⟩
            | _ => simp at hrstOk
        obtain ⟨rstStr, hrstG, hrstValid⟩ := hrstVal
        have hgrVal : ∃ ms, ct.get "stopGraceMs" = some (.int ms) ∧ 0 ≤ ms ∧ ms ≤ maxStopGraceMs := by
          rw [hct_grace]
          cases hg : t.get "stopGraceMs" with
          | none => exact ⟨defaultStopGraceMs, rfl, by decide, by decide⟩
          | some v =>
            rw [hg] at hgrOk
            cases v with
            | int ms =>
              simp only [optIntRangeOk, decide_eq_true_eq] at hgrOk
              exact ⟨ms, rfl, hgrOk.1, hgrOk.2⟩
            | _ => simp [optIntRangeOk] at hgrOk
        obtain ⟨grMs, hgrG, hgrLo, hgrHi⟩ := hgrVal
        have hgrMod : grMs % 1000 = 0 := by rw [hgrG] at huGrace; simpa using huGrace
        have hreqAlw : reqAlways = true → rstStr = "always" := by
          intro hreq; rw [hrstG, hreq] at huRestart; simpa using huRestart
        -- Container list properties
        let cs := (extractCompletedContainers 0 es).1
        obtain ⟨hlenEq, hcGet⟩ := extractCompletedContainers_props huCont
        obtain ⟨_, hpwKey, _⟩ := Nayutar.OrderedSet.entries_strictly_sorted (completeContainersFields cfs) es hent
        obtain ⟨hesLen, hesSound⟩ := Nayutar.OrderedSet.entries_complete_and_sound (completeContainersFields cfs) es hent
        have hcompLen : (completeContainersFields cfs).length = cfs.length :=
          completeContainersFields_length cfs
        have hcsLen : 1 ≤ cs.length ∧ cs.length ≤ maxContainers := by
          rw [hlenEq, hesLen, hcompLen]; exact ⟨hcLenLo, hcLenHi⟩
        have hndEs : (es.map Nayutar.OrderedSet.Entry.key).Nodup := by
          have hpwAux : ∀ {xs : List Nayutar.OrderedSet.Entry},
              xs.Pairwise (fun a b => a.key ≠ b.key) → (xs.map Nayutar.OrderedSet.Entry.key).Nodup := by
            intro xs hpw
            induction xs with
            | nil => exact List.Pairwise.nil
            | cons e0 et ihe =>
              simp only [List.pairwise_cons] at hpw
              simp only [List.map_cons, List.nodup_cons]
              exact ⟨fun hm => by rcases List.mem_map.mp hm with ⟨e1, he1, heq⟩; exact hpw.1 e1 he1 heq.symm, ihe hpw.2⟩
          exact hpwAux hpwKey
        have hcsNamesEq : cs.map ContainerSpecIR.name = es.map Nayutar.OrderedSet.Entry.key := by
          apply List.ext_getElem (by rw [List.length_map, List.length_map]; exact hlenEq)
          intro i hi1 hi2
          simp only [List.getElem_map]
          exact (hcGet i (by simp at hi2; exact hi2) (by simp at hi1; exact hi1)).2.1
        have hcsNodup : (cs.map ContainerSpecIR.name).Nodup := by rw [hcsNamesEq]; exact hndEs
        have hcsValidAndCanon :
            ∀ (i : Nat) (hi : i < es.length) (hc : i < cs.length),
              ValidContainerSpec (cs[i]'hc) ∧
              ∃ rec, cfs.get (es[i]'hi).key = some (.record rec) ∧
                canonFields (.cons Nayutar.OrderedSet.orderField
                  (.int (Nayutar.OrderedSet.step * (Int.ofNat i + 1)))
                  (Nayutar.OrderedSet.stripField (containerToKeyedFields (cs[i]'hc)) "name")) =
                stripContainerEmpty (completeContainerFields rec) := by
          intro i hi hc
          have heMem : es[i]'hi ∈ es := List.getElem_mem _
          obtain ⟨crec, hcrecG, hcrecOrd, hcrecVal⟩ := hesSound (es[i]'hi) heMem
          rw [hccfsP.2] at hcrecG
          cases horgG : cfs.get (es[i]'hi).key with
          | none => rw [horgG] at hcrecG; cases hcrecG
          | some ov =>
            obtain ⟨hnmOk, rec, rfl, hrecOk⟩ := containersSchemaOkAux_get hcAuxOk horgG
            rw [horgG] at hcrecG
            simp only [Option.map_some, Option.some.injEq, Value.record.injEq] at hcrecG
            subst hcrecG
            have hrecT : valTreeSorted (.record rec) := fldsTreeSorted_get hcfsT.2 horgG
            have hrecOrd : rec.get Nayutar.OrderedSet.orderField = some (.int (es[i]'hi).order) := by
              unfold completeContainerFields at hcrecOrd
              rw [updateFieldValue_get_ne (by decide)] at hcrecOrd
              exact hcrecOrd
            obtain ⟨hordI, _, hdecI⟩ := hcGet i hi hc
            rw [hcrecVal] at hdecI
            have huI : (extractCompletedContainer (es[i]'hi).key
                (Nayutar.OrderedSet.stripField (completeContainerFields rec) Nayutar.OrderedSet.orderField)).2 = false := by
              rw [hdecI]
            have hcEqI : (extractCompletedContainer (es[i]'hi).key
                (Nayutar.OrderedSet.stripField (completeContainerFields rec) Nayutar.OrderedSet.orderField)).1 = cs[i]'hc := by
              rw [hdecI]
            obtain ⟨hvcI, _, hcanI⟩ :=
              extractCompletedContainer_valid hrecT.1 hrecT.2 hrecOk hnmOk hrecOrd huI
            rw [hcEqI] at hvcI hcanI
            simp only [Nat.zero_add] at hordI
            rw [hordI] at hcanI
            exact ⟨hvcI, rec, rfl, hcanI⟩
        have hallValid : ∀ c ∈ cs, ValidContainerSpec c := by
          intro c hc
          obtain ⟨i, hi, rfl⟩ := List.getElem_of_mem hc
          exact (hcsValidAndCanon i (hlenEq ▸ hi) hi).1
        have hfk := fromKeyedSlice_containers_ok hcsLen.2 hcsNodup hallValid
        let built := Nayutar.OrderedSet.buildFromItems 0 (cs.map containerToItem)
        have hencEqBuilt : encodeEnvelopeContainers cs = built := by
          unfold encodeEnvelopeContainers; rw [hfk]
        have hbuiltU : (Value.record built).unique = true := by
          have hfk' : Nayutar.OrderedSet.fromItems (cs.map containerToItem) = .ok built := by
            unfold Nayutar.OrderedSet.fromKeyedSlice at hfk
            have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
            rw [hvkf] at hfk
            simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hfk
            rw [extractKeyedItems_containers hallValid] at hfk
            exact hfk
          exact (Nayutar.OrderedSet.fromItems_entries_roundtrip _ built hfk').1
        have hcanonBuilt : canonFields built = stripContainersEmpty (completeContainersFields cfs) := by
          simp only [Value.unique, Bool.and_eq_true] at hbuiltU
          obtain ⟨hbS, _, _, _, hbG⟩ := canonFields_props built hbuiltU.1 hbuiltU.2
          have hstP := stripContainersEmpty_preserves_sorted hccfsP.1
          apply fieldsSorted_ext (canonFields built) (stripContainersEmpty (completeContainersFields cfs)) hbS hstP.1
          intro q
          rw [hbG q]
          have hndItems : ((cs.map containerToItem).map Nayutar.OrderedSet.Item.key).Nodup := by
            have hmap : (cs.map containerToItem).map Nayutar.OrderedSet.Item.key = cs.map ContainerSpecIR.name := by
              simp [List.map_map, Function.comp, containerToItem]
            rw [hmap]; exact hcsNodup
          by_cases hmem : q ∈ (cs.map containerToItem).map Nayutar.OrderedSet.Item.key
          · have hmemC : q ∈ cs.map ContainerSpecIR.name := by
              simpa [List.map_map, Function.comp, containerToItem] using hmem
            rcases List.mem_map.mp hmemC with ⟨c, hcMem, rfl⟩
            obtain ⟨i, hiC, rfl⟩ := List.getElem_of_mem hcMem
            have hiE : i < es.length := hlenEq ▸ hiC
            have hiIt : i < (cs.map containerToItem).length := by simp [hiC]
            have hgetB := buildFromItems_get_of_getElem hndItems (idx := 0) i hiIt
            simp only [List.getElem_map, containerToItem, Nat.zero_add] at hgetB
            rw [hgetB]
            obtain ⟨_, rec, horgG, hcanI⟩ := hcsValidAndCanon i hiE hiC
            have hkeyI := (hcGet i hiE hiC).2.1
            rw [hkeyI, hstP.2, hccfsP.2, horgG]
            simpa [canonValue] using hcanI
          · rw [buildFromItems_get_none_of_not_mem hmem]
            simp only [Option.map_none]
            rw [hstP.2]
            cases hcg2 : (completeContainersFields cfs).get q with
            | none => rfl
            | some cv =>
              exfalso
              have hnotInEs : ∀ e ∈ es, e.key ≠ q := by
                intro e he heq
                obtain ⟨i, hiE, rfl⟩ := List.getElem_of_mem he
                have hiC : i < cs.length := hlenEq.symm ▸ hiE
                have hkeyI := (hcGet i hiE hiC).2.1
                apply hmem
                have hmap : (cs.map containerToItem).map Nayutar.OrderedSet.Item.key = cs.map ContainerSpecIR.name := by
                  simp [List.map_map, Function.comp, containerToItem]
                rw [hmap]
                exact List.mem_map.mpr ⟨cs[i]'hiC, List.getElem_mem _, hkeyI.trans heq⟩
              have hsub : ∀ z ∈ es.map Nayutar.OrderedSet.Entry.key, z ∈ fieldsKeys (completeContainersFields cfs) := by
                intro z hz
                rcases List.mem_map.mp hz with ⟨e, he, rfl⟩
                obtain ⟨rec, hrg', _, _⟩ := hesSound e he
                exact (mem_fieldsKeys_iff (completeContainersFields cfs) e.key).mpr (by simp [hrg'])
              have hqIn : q ∈ fieldsKeys (completeContainersFields cfs) :=
                (mem_fieldsKeys_iff (completeContainersFields cfs) q).mpr (by simp [hcg2])
              have hqInEs := nodup_subset_eq_length
                (es.map Nayutar.OrderedSet.Entry.key) (fieldsKeys (completeContainersFields cfs))
                hndEs (nodup_fieldsKeys _ (fieldsSorted_keysDistinct hccfsP.1))
                (by rw [List.length_map, fieldsKeys_length, hesLen]) hsub q hqIn
              rcases List.mem_map.mp hqInEs with ⟨e, he, heq⟩
              exact hnotInEs e he heq
        refine ⟨⟨hcsLen, hcsNodup, hallValid, ?_, ?_, ?_⟩, ?_, ?_, ?_, ?_, ?_, ?_, hbbVal, hbmVal, hbrVal, hdevNone, hdevTopoNone⟩
        · simp [hrcG, hrcValid]
        · simp [hrstG, hrstValid]
        · simp [hgrG, hgrLo, hgrHi, hgrMod]
        · intro hreq; simp [hrstG, hreqAlw hreq]
        · change (Value.record (encodeEnvelopeContainers cs)).unique = true
          rw [hencEqBuilt]; exact hbuiltU
        · exact ⟨cfs, rfl, by change canonFields (encodeEnvelopeContainers cs) = _; rw [hencEqBuilt]; exact hcanonBuilt⟩
        · simp [hrstG]
        · simp [hrcG]
        · simp [hgrG]
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      rw [hcg] at hcMapOk; simp [containersMapSchemaOk] at hcMapOk

theorem extractCompletedUnitTemplate_valid_eq {t : Fields} {reqAlways : Bool} {tmpl : UnitTemplateIR}
    (hs : fieldsSorted t) (ht : fldsTreeSorted t)
    (hok : unitTemplateSchemaOk t = true)
    (hdec : extractCompletedUnitTemplate (completeUnitTemplateFields t) reqAlways = .ok (tmpl, false)) :
    ValidUnitTemplate tmpl ∧
    (reqAlways = true → tmpl.restart = "always") ∧
    (Value.record (encodeEnvelopeUnitTemplate tmpl)).unique = true ∧
    canonFields (encodeEnvelopeUnitTemplate tmpl) = stripUnitTemplateEmpty (completeUnitTemplateFields t) := by
  unfold unitTemplateSchemaOk at hok
  simp only [Bool.and_eq_true] at hok
  obtain ⟨hallow, hfOk⟩ := hok
  obtain ⟨hvt, hreq, hcU, ⟨cfs, hcfsG, hcCan⟩, hrstG, hrcG, hgrG, hbbG, hbmG, hbrG, hdevNone, hdevTopoNone⟩ :=
    extractCompletedUnitTemplate_valid hs ht hfOk hdec
  have hencU : (Value.record (encodeEnvelopeUnitTemplate tmpl)).unique = true := by
    simp only [Value.unique, Bool.and_eq_true] at hcU
    unfold encodeEnvelopeUnitTemplate
    simp [Value.unique, Fields.keysDistinct, Fields.unique, Fields.get, hcU.1, hcU.2]
  refine ⟨hvt, hreq, hencU, ?_⟩
  let ct := completeUnitTemplateFields t
  have hctSorted : fieldsSorted ct := completeUnitTemplateFields_sorted hs
  simp only [Value.unique, Bool.and_eq_true] at hencU
  obtain ⟨hcs, _, _, _, hcg⟩ := canonFields_props (encodeEnvelopeUnitTemplate tmpl) hencU.1 hencU.2
  have hstSorted : fieldsSorted (stripUnitTemplateEmpty ct) := stripUnitTemplateEmpty_sorted hctSorted
  apply fieldsSorted_ext _ _ hcs hstSorted
  intro q
  rw [hcg q]
  let t1 := updateFieldValue "containers" (fun v => match v with | .record cfs => .record (stripContainersEmpty cfs) | x => x) ct
  let t2 := stripFieldWhen "backoffBaseMs" (isDefaultInt defaultBackoffBaseMs) t1
  let t3 := stripFieldWhen "backoffMaxMs" (isDefaultInt defaultBackoffMaxMs) t2
  have ht1s : fieldsSorted t1 := updateFieldValue_sorted hctSorted
  have ht2s : fieldsSorted t2 := stripFieldWhen_sorted ht1s
  have ht3s : fieldsSorted t3 := stripFieldWhen_sorted ht2s
  have hstDef : stripUnitTemplateEmpty ct = stripFieldWhen "backoffResetMs" (isDefaultInt defaultBackoffResetMs) t3 := rfl
  rw [hstDef]
  by_cases hq1 : q = "containers"
  · subst hq1
    rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
      stripFieldWhen_get_ne (by decide), updateFieldValue_get_self]
    have hctC : ct.get "containers" = some (.record (completeContainersFields cfs)) := by
      unfold ct completeUnitTemplateFields; dsimp only
      rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
        insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
        insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
        updateFieldValue_get_self, hcfsG]; rfl
    rw [hctC]
    simp [encodeEnvelopeUnitTemplate, Fields.get, canonValue, hcCan]
  · by_cases hq2 : q = "restart"
    · subst hq2
      rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
        stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide), hrstG]
      simp [encodeEnvelopeUnitTemplate, Fields.get, canonValue]
    · by_cases hq3 : q = "runtimeClass"
      · subst hq3
        rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
          stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide), hrcG]
        simp [encodeEnvelopeUnitTemplate, Fields.get, canonValue]
      · by_cases hq4 : q = "stopGraceMs"
        · subst hq4
          rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
            stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide), hgrG]
          simp [encodeEnvelopeUnitTemplate, Fields.get, canonValue]
        · by_cases hq5 : q = "backoffBaseMs"
          · subst hq5
            rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
              stripFieldWhen_get_self "backoffBaseMs" (isDefaultInt defaultBackoffBaseMs) (fieldsSorted_keysDistinct ht1s),
              updateFieldValue_get_ne (by decide), hbbG]
            simp [encodeEnvelopeUnitTemplate, Fields.get, isDefaultInt]
          · by_cases hq6 : q = "backoffMaxMs"
            · subst hq6
              rw [stripFieldWhen_get_ne (by decide),
                stripFieldWhen_get_self "backoffMaxMs" (isDefaultInt defaultBackoffMaxMs) (fieldsSorted_keysDistinct ht2s),
                stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide), hbmG]
              simp [encodeEnvelopeUnitTemplate, Fields.get, isDefaultInt]
            · by_cases hq7 : q = "backoffResetMs"
              · subst hq7
                rw [stripFieldWhen_get_self "backoffResetMs" (isDefaultInt defaultBackoffResetMs) (fieldsSorted_keysDistinct ht3s),
                  stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                  updateFieldValue_get_ne (by decide), hbrG]
                simp [encodeEnvelopeUnitTemplate, Fields.get, isDefaultInt]
              · rw [stripFieldWhen_get_ne hq7, stripFieldWhen_get_ne hq6, stripFieldWhen_get_ne hq5,
                  updateFieldValue_get_ne hq1]
                have hctOther : ct.get q = t.get q := by
                  unfold ct completeUnitTemplateFields; dsimp only
                  rw [insertFieldIfAbsent_get_ne hq4, insertFieldIfAbsent_get_ne hq3,
                    insertFieldIfAbsent_get_ne hq2, insertFieldIfAbsent_get_ne hq7,
                    insertFieldIfAbsent_get_ne hq6, insertFieldIfAbsent_get_ne hq5,
                    updateFieldValue_get_ne hq1]
                rw [hctOther]
                have htq : t.get q = none := by
                  by_cases hq8 : q = "devices"
                  · subst hq8; exact hdevNone
                  · by_cases hq9 : q = "deviceTopology"
                    · subst hq9; exact hdevTopoNone
                    · have hnotA : ["containers", "runtimeClass", "restart", "stopGraceMs",
                          "backoffBaseMs", "backoffMaxMs", "backoffResetMs", "devices", "deviceTopology"].contains q = false := by
                        simp [hq1, hq2, hq3, hq4, hq5, hq6, hq7, hq8, hq9]
                      exact fieldsKeysAllowed_get_none _ q hnotA t hallow
                rw [htq]
                simp [encodeEnvelopeUnitTemplate, Fields.get, Ne.symm hq1, Ne.symm hq2, Ne.symm hq3, Ne.symm hq4]

theorem decodeCompletedRefsForContainers_valid {cs : List ContainerSpecIR} {vOpt : Option Value}
    {refList : List RefIR}
    (hcsGe : 1 ≤ cs.length)
    (hrefsOk : (match (generalizing := false) vOpt with | none => true | some (.record rfs) => refsMapStructOk rfs | some _ => false) = true)
    (hvTree : ∀ v, vOpt = some v → valTreeSorted v)
    (hdec : decodeCompletedRefsForContainers cs vOpt = .ok (refList, false)) :
    ValidRefs (templateEnvKeys cs) refList ∧
    (cs.length > 1 → refList = []) ∧
    (if refList.isEmpty then none else some (Value.record (refsToFields (sortRefs refList)))) =
      match (generalizing := false) vOpt with
      | some w => if isEmptyValue w then none else some w
      | none => none := by
  cases vOpt with
  | none =>
    simp only [decodeCompletedRefsForContainers, Except.ok.injEq, Prod.mk.injEq] at hdec
    rcases hdec with ⟨rfl, _⟩
    exact ⟨⟨List.Pairwise.nil, fun _ hm => (nomatch hm)⟩, fun _ => rfl, rfl⟩
  | some v =>
    cases v with
    | record rfs =>
      cases rfs with
      | nil =>
        simp only [decodeCompletedRefsForContainers, Except.ok.injEq, Prod.mk.injEq] at hdec
        rcases hdec with ⟨rfl, _⟩
        exact ⟨⟨List.Pairwise.nil, fun _ hm => (nomatch hm)⟩, fun _ => rfl, by simp [isEmptyValue]⟩
      | cons k' v' r' =>
        simp only [decodeCompletedRefsForContainers, bind, Except.bind] at hdec
        have hlt1 : ¬ cs.length > 1 := by
          intro hgt
          simp only [hgt, ite_true] at hdec
          cases haux : decodeCompletedRefsAux [] (.cons k' v' r') with
          | error _ => rw [haux] at hdec; cases hdec
          | ok p => rw [haux] at hdec; simp at hdec
        have hlen1 : cs.length = 1 := by omega
        cases cs with
        | nil => simp at hlen1
        | cons c0 ct =>
          cases ct with
          | cons _ _ => simp at hlen1
          | nil =>
            simp only [List.length_singleton, Nat.lt_irrefl, ite_false] at hdec
            cases haux : decodeCompletedRefsAux (c0.env.map Prod.fst) (.cons k' v' r') with
            | error _ => rw [haux] at hdec; cases hdec
            | ok p =>
              rcases p with ⟨p1, p2⟩
              rw [haux] at hdec
              simp only [Except.ok.injEq, Prod.mk.injEq, Bool.false_or] at hdec
              rcases hdec with ⟨rfl, rfl⟩
              have hrft := hvTree _ rfl
              obtain ⟨hvr, hrfEq, _⟩ := decodeCompletedRefsAux_valid hrft.1 hrefsOk haux
              refine ⟨hvr, fun hgt => by simp at hgt, ?_⟩
              rw [sortRefs_of_pairwise hvr.1, hrfEq]
              cases hrf : p1 with
              | nil => rw [hrf] at hrfEq; cases hrfEq
              | cons _ _ => simp [isEmptyValue]
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp at hrefsOk


end Nayutar.K8sMap.Proof
