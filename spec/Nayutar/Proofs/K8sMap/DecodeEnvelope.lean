import Nayutar.K8sMap
import Nayutar.Proofs.OrderedSet
import Nayutar.Proofs.K8sMap.DecodeEnvelopeWork
import Nayutar.Proofs.K8sMap.DecodeEnvelopeMetaNetpol

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

set_option maxHeartbeats 800000 in
theorem decodeEnvelope_validIR_and_complete {doc : Value} {ir : EnvelopeIR}
    (hsorted : valTreeSorted doc) (hdec : decodeEnvelope doc = .ok ir) :
    ValidIR ir ∧
    Value.eqv (encodeEnvelope ir) (complete doc) = true := by
  have hcanonDoc : canonValue doc = doc := canonValue_of_sorted doc hsorted
  cases doc with
  | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
    unfold decodeEnvelope at hdec; cases hdec
  | record top =>
    unfold decodeEnvelope at hdec
    dsimp only at hdec
    cases htopAllow' : fieldsKeysAllowed ["meta", "spec", "status"] top with
    | false => rw [htopAllow'] at hdec; simp only [Bool.not_false, ite_true] at hdec; cases hdec
    | true =>
      rw [htopAllow'] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false, bind, Except.bind] at hdec
      cases hm : top.get "meta" with
      | none => rw [hm] at hdec; cases hdec
      | some mv =>
        cases mv with
        | record m =>
          rw [hm] at hdec; dsimp only at hdec
          cases hns : (m.get "namespace").isSome with
          | true => rw [hns] at hdec; simp only [ite_true] at hdec; cases hdec
          | false =>
            rw [hns] at hdec; simp only [Bool.false_eq_true, ite_false] at hdec
            cases hgrp : decEnvGroup (m.get "group") with
            | error _ => rw [hgrp] at hdec; cases hdec
            | ok grp =>
              rw [hgrp] at hdec; dsimp only at hdec
              cases hks : decEnvKindStr (m.get "kind") with
              | error _ => rw [hks] at hdec; cases hdec
              | ok ks =>
                rw [hks] at hdec; dsimp only at hdec
                cases hrk : lookupEnvelopeKind grp ks with
                | none => rw [hrk] at hdec; cases hdec
                | some rKind =>
                  rw [hrk] at hdec; dsimp only at hdec
                  cases hnm : decEnvName rKind (m.get "name") with
                  | error _ => rw [hnm] at hdec; cases hdec
                  | ok objName =>
                    rw [hnm] at hdec; dsimp only at hdec
                    cases hshape' : Nayutar.Envelope.shape (.record top) with
                    | false => rw [hshape'] at hdec; simp only [Bool.not_false, ite_true] at hdec; cases hdec
                    | true =>
                      rw [hshape'] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                      cases hgenOk' : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (m.get "generation") with
                      | false => rw [hgenOk'] at hdec; simp only [Bool.not_false, ite_true] at hdec; cases hdec
                      | true =>
                        rw [hgenOk'] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                        cases hrevOk' : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (m.get "revision") with
                        | false => rw [hrevOk'] at hdec; simp only [Bool.not_false, ite_true] at hdec; cases hdec
                        | true =>
                          rw [hrevOk'] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                          cases hvs : validateKindSchema rKind (.record top) with
                          | error _ => rw [hvs] at hdec; cases hdec
                          | ok u =>
                            rw [hvs] at hdec; dsimp only at hdec
                            cases hvs2 : validateKindSchema rKind (completeKindSchema rKind (.record top)) with
                            | error _ => rw [hvs2] at hdec; cases hdec
                            | ok u2 =>
                            rw [hvs2] at hdec; dsimp only at hdec
                            have hgrpEq : grp = kindGroup rKind ∧ ks = kindName rKind := by
                              unfold lookupEnvelopeKind at hrk
                              cases grp with
                              | none =>
                                dsimp only at hrk
                                split at hrk
                                · rename_i h1; cases hrk; exact ⟨rfl, beq_iff_eq.mp h1⟩
                                · split at hrk
                                  · rename_i h2; cases hrk; exact ⟨rfl, beq_iff_eq.mp h2⟩
                                  · cases hrk
                              | some g =>
                                dsimp only at hrk
                                split at hrk
                                · rename_i h1; cases hrk
                                  simp only [Bool.and_eq_true, beq_iff_eq] at h1
                                  exact ⟨by rw [h1.1]; rfl, h1.2⟩
                                · split at hrk
                                  · rename_i h2; cases hrk
                                    simp only [Bool.and_eq_true, beq_iff_eq] at h2
                                    exact ⟨by rw [h2.1]; rfl, h2.2⟩
                                  · split at hrk
                                    · rename_i h3; cases hrk
                                      simp only [Bool.and_eq_true, beq_iff_eq] at h3
                                      exact ⟨by rw [h3.1]; rfl, h3.2⟩
                                    · cases hrk
                            obtain ⟨hgrpKind, hksKind⟩ := hgrpEq
                            have hmGrp : m.get "group" = (kindGroup rKind).map Value.str := by
                              rw [← hgrpKind]
                              unfold decEnvGroup at hgrp
                              cases hg : m.get "group" with
                              | none => rw [hg] at hgrp; cases hgrp; rfl
                              | some v =>
                                rw [hg] at hgrp
                                cases v with
                                | str g =>
                                  dsimp only at hgrp
                                  cases hgc : (g == "core") with
                                  | true => rw [hgc] at hgrp; simp only at hgrp; cases hgrp
                                  | false => rw [hgc] at hgrp; simp only [Bool.false_eq_true, ite_false] at hgrp; cases hgrp; rfl
                                | _ => cases hgrp
                            have hmKind : m.get "kind" = some (.str (kindName rKind)) := by
                              rw [← hksKind]
                              unfold decEnvKindStr at hks
                              cases hk : m.get "kind" with
                              | none => rw [hk] at hks; cases hks
                              | some v__25 =>
                                cases v__25 with
                                | str s => rw [hk] at hks; cases hks; rfl
                                | _ => rw [hk] at hks; cases hks
                            have hmName : m.get "name" = some (.str objName) ∧
                                Nayutar.Envelope.keyOk (kindGroup rKind) (kindName rKind) objName = true ∧
                                (rKind == .networkpolicy && objName == defaultDenyPolicyName) = false := by
                              unfold decEnvName at hnm
                              cases hn : m.get "name" with
                              | none => rw [hn] at hnm; cases hnm
                              | some v__24 =>
                                cases v__24 with
                                | str n =>
                                  rw [hn] at hnm; dsimp only at hnm
                                  cases hkok : Nayutar.Envelope.keyOk (kindGroup rKind) (kindName rKind) n with
                                  | false => rw [hkok] at hnm; simp only [Bool.false_eq_true, ite_false] at hnm; cases hnm
                                  | true =>
                                    rw [hkok] at hnm; simp only at hnm
                                    cases hndd : (rKind == .networkpolicy && n == defaultDenyPolicyName) with
                                    | true => rw [hndd] at hnm; simp only at hnm; cases hnm
                                    | false =>
                                      rw [hndd] at hnm; simp only [Bool.false_eq_true, ite_false] at hnm
                                      cases hnm
                                      exact ⟨rfl, hkok, hndd⟩
                                | _ => rw [hn] at hnm; cases hnm
                            obtain ⟨hmNameG, hkeyOk, hnotDD⟩ := hmName
                            have hmetaOk : Nayutar.Envelope.metaOk m = true := by
                              unfold Nayutar.Envelope.shape at hshape'
                              simp only [Bool.and_eq_true, hm] at hshape'
                              exact hshape'.2.1.2
                            have hstShapeOk : ∀ stf, top.get "status" = some (.record stf) →
                                Nayutar.Envelope.statusOk stf = true := by
                              intro stf hstg
                              unfold Nayutar.Envelope.shape at hshape'
                              simp only [Bool.and_eq_true, hstg] at hshape'
                              exact hshape'.2.2
                            have hvks : specSchemaStructOk rKind (top.get "spec") = true ∧
                                statusSchemaStructOk rKind (top.get "status") = true := by
                              unfold validateKindSchema at hvs
                              dsimp only at hvs
                              cases h1 : specSchemaStructOk rKind (top.get "spec") with
                              | false => rw [h1] at hvs; simp only [Bool.not_false, Bool.true_or] at hvs; cases hvs
                              | true =>
                                cases h2 : statusSchemaStructOk rKind (top.get "status") with
                                | false => rw [h1, h2] at hvs; simp only [Bool.not_false, Bool.or_true] at hvs; cases hvs
                                | true => exact ⟨rfl, rfl⟩
                            have hcompEq : complete (.record top) =
                                stripEmptyContainers rKind (completeKindSchema rKind (.record top)) := by
                              unfold complete; dsimp only
                              rw [hcanonDoc]; dsimp only; rw [hm]; dsimp only
                              rw [hmGrp, hmKind]
                              have hlk : lookupEnvelopeKind (kindGroup rKind) (kindName rKind) = some rKind := by
                                rw [← hgrpKind, ← hksKind]; exact hrk
                              cases hkg : kindGroup rKind <;> rw [hkg] at hlk <;> simp [hlk]
                            have hcompU : (complete (.record top)).unique = true := by
                              rw [hcompEq]
                              exact valUnique_of_sorted _ (stripEmptyContainers_completeKindSchema_treeSorted rKind hsorted)
                            have hmTree : valTreeSorted (.record m) := fldsTreeSorted_get hsorted.2 hm
                            -- Helper to extract uMeta = false and build ValidMeta + encodeEnvelopeMeta equality
                            have hmkMeta : ∀ (hlu : ((rKind == .workload && decide (utf8ByteLen (extractEnvelopeMeta rKind m).name > krmLabelValueMaxLength)) ||
                                (extractEnvelopeMeta rKind m).labels.any (fun p => decide (utf8ByteLen p.2 > krmLabelValueMaxLength))) = false),
                                ValidMeta (extractEnvelopeMeta rKind m) ∧
                                (rKind = .workload → utf8ByteLen (extractEnvelopeMeta rKind m).name ≤ krmLabelValueMaxLength) ∧
                                encodeEnvelopeMeta (extractEnvelopeMeta rKind m) = stripFieldWhen "labels" isEmptyValue m := by
                              intro hlu
                              simp only [Bool.or_eq_false_iff] at hlu
                              have hlabLen : ∀ p ∈ (extractEnvelopeMeta rKind m).labels, utf8ByteLen p.2 ≤ krmLabelValueMaxLength := by
                                intro p hp
                                by_cases hle : utf8ByteLen p.2 ≤ krmLabelValueMaxLength
                                · exact hle
                                · exfalso
                                  have hgt : utf8ByteLen p.2 > krmLabelValueMaxLength := by omega
                                  have hdt : decide (utf8ByteLen p.2 > krmLabelValueMaxLength) = true :=
                                    decide_eq_true_eq.mpr hgt
                                  have hany : (extractEnvelopeMeta rKind m).labels.any (fun p => decide (utf8ByteLen p.2 > krmLabelValueMaxLength)) = true :=
                                    List.any_eq_true.mpr ⟨p, hp, hdt⟩
                                  rw [hany] at hlu; cases hlu.2
                              have hwlLen : rKind = .workload → utf8ByteLen (extractEnvelopeMeta rKind m).name ≤ krmLabelValueMaxLength := by
                                intro hrw
                                subst hrw
                                simp only [beq_self_eq_true, Bool.true_and, decide_eq_false_iff_not] at hlu
                                omega
                              obtain ⟨hvm, _, hencM⟩ := extractEnvelopeMeta_valid hmTree hmetaOk hmGrp hmKind hmNameG hkeyOk hnotDD hgenOk' hrevOk' hlabLen
                              exact ⟨hvm, hwlLen, hencM⟩
                            -- Split by rKind!
                            cases rKind with
                            | workload =>
                              simp only [completeKindSchema] at hdec hcompEq
                              rw [updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm,
                                updateFieldValue_get_self,
                                updateFieldValue_get_ne (by decide : "status" ≠ "spec")] at hdec
                              cases hspg : top.get "spec" with
                              | none => rw [hspg] at hvks; simp [specSchemaStructOk] at hvks
                              | some sv =>
                                cases sv with
                                | record sf =>
                                  rw [hspg] at hdec hvks
                                  simp only [Option.map_some] at hdec
                                  simp only [specSchemaStructOk, Bool.and_eq_true] at hvks
                                  obtain ⟨⟨⟨⟨hsAllow, hrepOk⟩, htmplOk⟩, hrefsOk⟩, hstSchema⟩ := hvks
                                  have hsfTree : valTreeSorted (.record sf) := fldsTreeSorted_get hsorted.2 hspg
                                  let csf := updateFieldValue "template" (fun tv => match tv with
                                    | .record tf => .record (completeUnitTemplateFields tf) | x => x) sf
                                  have hupdEq : ∀ (f : Value → Value), (∀ v, f v = match v with
                                      | .record tf => .record (completeUnitTemplateFields tf) | x => x) →
                                      updateFieldValue "template" f sf = csf :=
                                    fun f hf => by rw [show f = _ from funext hf]
                                  rw [hupdEq _ (fun v => by cases v <;> rfl)] at hdec
                                  cases hwsDec : decodeCompletedWorkloadSpec csf with
                                  | error _ =>
                                    rw [hwsDec] at hdec
                                    cases hdec
                                  | ok wsPair =>
                                    rw [hwsDec] at hdec
                                    rcases wsPair with ⟨ws, uSpec⟩
                                    dsimp only at hdec
                                    obtain ⟨huAll, hdec1⟩ := ite_bool_error_eq_ok hdec
                                    obtain ⟨huMeta, huBody⟩ := Bool.or_eq_false_iff.mp huAll
                                    obtain ⟨rfl, huSt⟩ := Bool.or_eq_false_iff.mp huBody
                                    obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                    cases hdec2
                                    ·
                                        obtain ⟨hvm, hwlLen, hencM⟩ := hmkMeta huMeta
                                        unfold decodeCompletedWorkloadSpec at hwsDec
                                        simp only [bind, Except.bind] at hwsDec
                                        cases hrepG : sf.get "replicas" with
                                        | none => rw [hrepG] at hrepOk; simp [reqIntRangeOk] at hrepOk
                                        | some rv =>
                                          cases rv with
                                          | int repN =>
                                            rw [hrepG] at hrepOk; simp only [reqIntRangeOk, decide_eq_true_eq] at hrepOk
                                            cases htg : sf.get "template" with
                                            | none => rw [htg] at htmplOk; simp at htmplOk
                                            | some tv =>
                                              cases tv with
                                              | record tf =>
                                                rw [htg] at htmplOk
                                                have htfTree : valTreeSorted (.record tf) := fldsTreeSorted_get hsfTree.2 htg
                                                have hcsf_rep : csf.get "replicas" = some (.int repN) := by
                                                  rw [updateFieldValue_get_ne (by decide), hrepG]
                                                have hcsf_tmpl : csf.get "template" = some (Value.record (completeUnitTemplateFields tf)) := by
                                                  rw [updateFieldValue_get_self, htg]; rfl
                                                have hcsf_refs : csf.get "refs" = sf.get "refs" :=
                                                  updateFieldValue_get_ne (by decide) _ _
                                                rw [hcsf_rep, hcsf_tmpl, hcsf_refs] at hwsDec
                                                dsimp only at hwsDec
                                                cases htmplDec : extractCompletedUnitTemplate (completeUnitTemplateFields tf) true with
                                                | error _ => rw [htmplDec] at hwsDec; cases hwsDec
                                                | ok tmplPair =>
                                                  rw [htmplDec] at hwsDec; rcases tmplPair with ⟨tmpl, uTmpl⟩
                                                  dsimp only at hwsDec
                                                  cases hrfDec : decodeCompletedRefsForContainers tmpl.containers (sf.get "refs") with
                                                  | error _ => rw [hrfDec] at hwsDec; cases hwsDec
                                                  | ok rfPair =>
                                                    rw [hrfDec] at hwsDec; rcases rfPair with ⟨refList, uRefs⟩
                                                    dsimp only at hwsDec
                                                    split at hwsDec
                                                    · cases hwsDec
                                                    · rename_i hcntOk
                                                      simp only [Except.ok.injEq, Prod.mk.injEq, Bool.or_eq_false_iff] at hwsDec
                                                      rcases hwsDec with ⟨rfl, rfl, rfl⟩
                                                      obtain ⟨htmplVal, hrstAlw, htmplU, htmplCan⟩ :=
                                                        extractCompletedUnitTemplate_valid_eq htfTree.1 htfTree.2 htmplOk htmplDec
                                                      obtain ⟨hvr, hrefsEmpty, hrefsEq⟩ :=
                                                        decodeCompletedRefsForContainers_valid (vOpt := sf.get "refs") htmplVal.containersLen.1
                                                          hrefsOk (fun v hv => fldsTreeSorted_get hsfTree.2 hv) hrfDec
                                                      have hmaxT : countDistinctTargets none refList ≤ Nayutar.Refs.maxTargets := by
                                                        simpa using hcntOk
                                                      let stOpt : Option WorkloadStatusIR := match top.get "status" with
                                                        | none => none
                                                        | some (.record stf) => (decodeCompletedWorkloadStatus stf).1
                                                        | some _ => none
                                                      have hstProps :
                                                          (∀ s, stOpt = some s → ValidWorkloadStatus s) ∧
                                                          stOpt.bind (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none) =
                                                            match (top.get "status").map (fun stv => match stv with
                                                              | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf))
                                                              | x => x) with
                                                            | some w => if isEmptyValue w then none else some w
                                                            | none => none := by
                                                        unfold stOpt
                                                        cases hstg : top.get "status" with
                                                        | none => exact ⟨fun _ h => (by cases h), rfl⟩
                                                        | some stv =>
                                                          rw [hstg] at hstSchema huSt
                                                          cases stv with
                                                          | record stf =>
                                                            have hstT := fldsTreeSorted_get hsorted.2 hstg
                                                            obtain ⟨hvs, hse⟩ := decodeCompletedWorkloadStatus_valid hstT (hstShapeOk stf hstg) hstSchema huSt
                                                            unfold statusSchemaStructOk at hstSchema
                                                            simp only [Bool.and_eq_true] at hstSchema
                                                            have hstAllow := hstSchema.2.1.1.1
                                                            have hnoCs : (stripFieldWhen "condition" isEmptyValue stf).get "containers" = none := by
                                                              rw [stripFieldWhen_get_ne (by decide)]
                                                              exact fieldsKeysAllowed_get_none _ "containers" (by decide) stf hstAllow
                                                            simp only [Option.map_some]
                                                            rw [stripFieldWhen_of_get_none hnoCs]
                                                            exact ⟨hvs, hse⟩
                                                          | _ => simp [statusSchemaStructOk] at hstSchema
                                                      have hwlGoal : ∀ (stVal : Option WorkloadStatusIR), stVal = stOpt →
                                                          ValidIR {
                                                            envMeta := extractEnvelopeMeta .workload m
                                                            body := .workload { replicas := repN, template := tmpl, refs := refList } stVal } ∧
                                                          (encodeEnvelope {
                                                            envMeta := extractEnvelopeMeta .workload m
                                                            body := .workload { replicas := repN, template := tmpl, refs := refList } stVal }).eqv (complete (.record top)) = true := by
                                                        intro stVal hstVal; subst hstVal
                                                        have hvalid : ValidIR {
                                                            envMeta := extractEnvelopeMeta .workload m
                                                            body := .workload { replicas := repN, template := tmpl, refs := refList } stOpt } :=
                                                          ⟨hvm, rfl, hwlLen rfl, ⟨hrepOk, htmplVal, hrstAlw rfl, hvr, hrefsEmpty, hmaxT⟩, hstProps.1⟩
                                                        refine ⟨hvalid, ?_⟩
                                                        let wsVal : WorkloadSpecIR := { replicas := repN, template := tmpl, refs := refList }
                                                        have hrefsValU : (if refList.isEmpty then none else some (Value.record (refsToFields (sortRefs refList)))).all Value.unique = true ∧
                                                            ∀ w, (if refList.isEmpty then none else some (Value.record (refsToFields (sortRefs refList)))) = some w → canonValue w = w := by
                                                          rw [hrefsEq]
                                                          cases hrg : sf.get "refs" with
                                                          | none => exact ⟨rfl, fun _ h => by cases h⟩
                                                          | some w =>
                                                            dsimp only
                                                            have hwt := fldsTreeSorted_get hsfTree.2 hrg
                                                            cases he : isEmptyValue w with
                                                            | true => simp [Option.all]
                                                            | false =>
                                                              simp only [Bool.false_eq_true, ite_false, Option.all]
                                                              exact ⟨valUnique_of_sorted w hwt, fun w' hw' => by cases hw'; exact canonValue_of_sorted w hwt⟩
                                                        have hspS : fieldsSorted (encodeWorkloadSpec wsVal) := by
                                                          unfold encodeWorkloadSpec
                                                          cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, fieldsSorted, fieldsAllGt] <;> decide
                                                        have hspU : (Value.record (encodeWorkloadSpec wsVal)).unique = true := by
                                                          have hkd := fieldsSorted_keysDistinct hspS
                                                          simp only [Value.unique, Bool.and_eq_true] at htmplU ⊢
                                                          refine ⟨hkd, ?_⟩
                                                          unfold encodeWorkloadSpec wsVal; dsimp only
                                                          cases hr : refList.isEmpty with
                                                          | true => simp [Nayutar.Envelope.optField, Fields.unique, Value.unique, htmplU.1, htmplU.2]
                                                          | false =>
                                                            have hru := hrefsValU.1
                                                            rw [hr] at hru; simp only [Bool.false_eq_true, ite_false, Option.all_some, Value.unique, Bool.and_eq_true] at hru
                                                            simp [Nayutar.Envelope.optField, Fields.unique, Value.unique, hru.1, hru.2, htmplU.1, htmplU.2]
                                                        have hspecCan : canonFields (encodeWorkloadSpec wsVal) =
                                                            stripFieldWhen "refs" isEmptyValue (updateFieldValue "template" (fun tv => match tv with | .record tf' => .record (stripUnitTemplateEmpty tf') | x => x) csf) := by
                                                          simp only [Value.unique, Bool.and_eq_true] at hspU
                                                          obtain ⟨hcs, _, _, _, hcg⟩ := canonFields_props (encodeWorkloadSpec wsVal) hspU.1 hspU.2
                                                          have hcsfS : fieldsSorted csf := updateFieldValue_sorted hsfTree.1
                                                          have hsf1S : fieldsSorted (updateFieldValue "template" (fun tv => match tv with | .record tf' => .record (stripUnitTemplateEmpty tf') | x => x) csf) :=
                                                            updateFieldValue_sorted hcsfS
                                                          apply fieldsSorted_ext _ _ hcs (stripFieldWhen_sorted hsf1S)
                                                          intro q
                                                          rw [hcg q]
                                                          by_cases hq1 : q = "refs"
                                                          · subst hq1
                                                            rw [stripFieldWhen_get_self "refs" isEmptyValue (fieldsSorted_keysDistinct hsf1S),
                                                              updateFieldValue_get_ne (by decide), hcsf_refs]
                                                            unfold encodeWorkloadSpec wsVal; dsimp only
                                                            cases hrIs : refList.isEmpty with
                                                            | true =>
                                                              rw [hrIs] at hrefsEq; simp only [ite_true] at hrefsEq
                                                              cases h_ : sf.get "refs" with | none => simp [Nayutar.Envelope.optField, Fields.get] | some _ => simp only [h_] at hrefsEq ⊢; rw [← hrefsEq]; simp [Nayutar.Envelope.optField, Fields.get]
                                                            | false =>
                                                              have hcanR := hrefsValU.2 _ (by rw [hrIs]; rfl)
                                                              rw [hrIs] at hrefsEq; simp only [Bool.false_eq_true, ite_false] at hrefsEq
                                                              cases h_ : sf.get "refs" <;> (simp only [h_] at hrefsEq ⊢; rw [← hrefsEq]; simp [Nayutar.Envelope.optField, Fields.get, hcanR])
                                                          · by_cases hq2 : q = "replicas"
                                                            · subst hq2
                                                              rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide), hcsf_rep]
                                                              unfold encodeWorkloadSpec wsVal; dsimp only
                                                              cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, canonValue]
                                                            · by_cases hq3 : q = "template"
                                                              · subst hq3
                                                                rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_self, hcsf_tmpl]
                                                                unfold encodeWorkloadSpec wsVal; dsimp only
                                                                cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, canonValue, htmplCan]
                                                              · rw [stripFieldWhen_get_ne hq1, updateFieldValue_get_ne hq3,
                                                                  updateFieldValue_get_ne hq3,
                                                                  fieldsKeysAllowed_get_none ["replicas", "template", "refs"] q
                                                                    (by simp [hq1, hq2, hq3]) sf hsAllow]
                                                                unfold encodeWorkloadSpec wsVal; dsimp only
                                                                cases refList.isEmpty <;>
                                                                  simp [Nayutar.Envelope.optField, Fields.get, Ne.symm hq1, Ne.symm hq2, Ne.symm hq3]
                                                        let encDoc := encodeEnvelope {
                                                          envMeta := extractEnvelopeMeta .workload m
                                                          body := .workload wsVal stOpt }
                                                        have hmValU : (Value.record (encodeEnvelopeMeta (extractEnvelopeMeta .workload m))).unique = true ∧
                                                            canonValue (Value.record (encodeEnvelopeMeta (extractEnvelopeMeta .workload m))) =
                                                            Value.record (encodeEnvelopeMeta (extractEnvelopeMeta .workload m)) := by
                                                          rw [hencM]
                                                          have hmt : valTreeSorted (.record (stripFieldWhen "labels" isEmptyValue m)) :=
                                                            ⟨stripFieldWhen_sorted hmTree.1, stripFieldWhen_treeSorted hmTree.2⟩
                                                          exact ⟨valUnique_of_sorted _ hmt, canonValue_of_sorted _ hmt⟩
                                                        have hstValU : ∀ w, stOpt.bind (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none) = some w →
                                                            w.unique = true ∧ canonValue w = w := by
                                                          intro w hw
                                                          rw [hstProps.2] at hw
                                                          cases hstg : top.get "status" with
                                                          | none => rw [hstg] at hw; cases hw
                                                          | some stv =>
                                                            rw [hstg] at hw
                                                            have hstvT := fldsTreeSorted_get hsorted.2 hstg
                                                            cases stv with
                                                            | record stf =>
                                                              have hstfT : valTreeSorted (.record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf))) :=
                                                                ⟨stripFieldWhen_sorted (stripFieldWhen_sorted hstvT.1), stripFieldWhen_treeSorted (stripFieldWhen_treeSorted hstvT.2)⟩
                                                              simp only [Option.map_some] at hw
                                                              split at hw
                                                              · cases hw
                                                              · cases hw; exact ⟨valUnique_of_sorted _ hstfT, canonValue_of_sorted _ hstfT⟩
                                                            | _ =>
                                                              simp only [Option.map_some] at hw
                                                              split at hw
                                                              · cases hw
                                                              · cases hw; exact ⟨valUnique_of_sorted _ hstvT, canonValue_of_sorted _ hstvT⟩
                                                        have hencTopS : ∀ (v1 v2 : Value) (ost : Option Value),
                                                            fieldsSorted (.cons "meta" v1 (.cons "spec" v2 (Nayutar.Envelope.optField "status" ost .nil))) := by
                                                          intro v1 v2 ost
                                                          cases ost <;> simp [Nayutar.Envelope.optField, fieldsSorted, fieldsAllGt] <;> decide
                                                        have hencU : encDoc.unique = true := by
                                                          unfold encDoc encodeEnvelope; dsimp only
                                                          simp only [Value.unique, Bool.and_eq_true]
                                                          refine ⟨fieldsSorted_keysDistinct (hencTopS _ _ _), ?_⟩
                                                          cases hstB : stOpt.bind (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none) with
                                                          | none => simp [Nayutar.Envelope.optField, Fields.unique, hmValU.1, hspU]
                                                          | some stv' =>
                                                            have hsu := (hstValU stv' hstB).1
                                                            simp [Nayutar.Envelope.optField, Fields.unique, hmValU.1, hspU, hsu]
                                                        have htopCan : canonValue encDoc = complete (.record top) := by
                                                          rw [hcompEq]
                                                          unfold encDoc encodeEnvelope stripEmptyContainers stripStatusEmpty; dsimp only
                                                          simp only [canonValue]
                                                          apply congrArg Value.record
                                                          have hencU' : encDoc.unique = true := hencU
                                                          unfold encDoc encodeEnvelope at hencU'; dsimp only at hencU'
                                                          simp only [Value.unique, Bool.and_eq_true] at hencU'
                                                          obtain ⟨hcs, _, _, _, hcg⟩ := canonFields_props _ hencU'.1 hencU'.2
                                                          let topC := updateFieldValue "spec" (fun sv => match sv with
                                                            | .record sf' => .record (updateFieldValue "template" (fun tv => match tv with
                                                              | .record tf' => .record (completeUnitTemplateFields tf') | x => x) sf')
                                                            | x => x) top
                                                          let top0 := updateFieldValue "meta" (fun mv => match mv with | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf) | x => x) topC
                                                          let top1 := updateFieldValue "spec" (fun sv => match sv with
                                                            | .record sf' => .record (stripFieldWhen "refs" isEmptyValue (updateFieldValue "template" (fun tv => match tv with | .record tf' => .record (stripUnitTemplateEmpty tf') | x => x) sf'))
                                                            | x => x) top0
                                                          let top2 := updateFieldValue "status" (fun stv => match stv with | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf)) | x => x) top1
                                                          have htop2S : fieldsSorted top2 :=
                                                            updateFieldValue_sorted (updateFieldValue_sorted (updateFieldValue_sorted (updateFieldValue_sorted hsorted.1)))
                                                          apply fieldsSorted_ext _ _ hcs (stripFieldWhen_sorted htop2S)
                                                          intro q
                                                          rw [hcg q]
                                                          by_cases hq1 : q = "meta"
                                                          · subst hq1
                                                            rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                                              updateFieldValue_get_ne (by decide), updateFieldValue_get_self,
                                                              updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm]
                                                            simp only [Fields.get, ite_true, Option.map_some]
                                                            rw [hmValU.2, hencM]
                                                          · by_cases hq2 : q = "spec"
                                                            · subst hq2
                                                              rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                                                updateFieldValue_get_self, updateFieldValue_get_ne (by decide),
                                                                updateFieldValue_get_self, hspg]
                                                              simp [Fields.get, canonValue, hspecCan, csf]
                                                            · by_cases hq3 : q = "status"
                                                              · subst hq3
                                                                rw [stripFieldWhen_get_self "status" isEmptyValue (fieldsSorted_keysDistinct htop2S),
                                                                  updateFieldValue_get_self, updateFieldValue_get_ne (by decide),
                                                                  updateFieldValue_get_ne (by decide),
                                                                  updateFieldValue_get_ne (by decide : "status" ≠ "spec")]
                                                                have hse := hstProps.2
                                                                simp only [Fields.get, (by decide : "meta" ≠ "status"),
                                                                  (by decide : "spec" ≠ "status"), ite_false]
                                                                cases hstB : stOpt.bind
                                                                    (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none) with
                                                                | none =>
                                                                  rw [hstB] at hse
                                                                  cases htopS : top.get "status" with
                                                                  | none => rfl
                                                                  | some stv =>
                                                                    rw [htopS] at hse
                                                                    dsimp only [Option.map] at hse ⊢
                                                                    rw [← hse]; rfl
                                                                | some stv' =>
                                                                  have hcanS := (hstValU stv' hstB).2
                                                                  rw [hstB] at hse
                                                                  cases h_ : top.get "status" <;> (simp only [h_, Option.map] at hse ⊢; simp [Nayutar.Envelope.optField, Fields.get, hcanS, ← hse])
                                                              · rw [stripFieldWhen_get_ne hq3, updateFieldValue_get_ne hq3,
                                                                  updateFieldValue_get_ne hq2, updateFieldValue_get_ne hq1,
                                                                  updateFieldValue_get_ne hq2,
                                                                  fieldsKeysAllowed_get_none ["meta", "spec", "status"] q
                                                                    (by simp [hq1, hq2, hq3]) top htopAllow']
                                                                cases stOpt.bind
                                                                    (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none) <;>
                                                                  simp [Nayutar.Envelope.optField, Fields.get, Ne.symm hq1, Ne.symm hq2, Ne.symm hq3]
                                                        rw [← htopCan]
                                                        exact value_eqv_canon_right encDoc hencU
                                                      exact hwlGoal _ (by unfold stOpt; cases top.get "status" with | none => rfl | some w => cases w <;> rfl)
                                              | _ => rw [htg] at htmplOk; simp at htmplOk
                                          | _ => rw [hrepG] at hrepOk; simp [reqIntRangeOk] at hrepOk
                                | _ => rw [hspg] at hvks; simp [specSchemaStructOk] at hvks
                            | unit =>
                              simp only [completeKindSchema] at hdec hcompEq
                              rw [updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm,
                                updateFieldValue_get_self,
                                updateFieldValue_get_ne (by decide : "status" ≠ "spec")] at hdec
                              cases hspg : top.get "spec" with
                              | none => rw [hspg] at hvks; simp [specSchemaStructOk] at hvks
                              | some sv =>
                                cases sv with
                                | record sf =>
                                  rw [hspg] at hdec hvks
                                  simp only [Option.map_some] at hdec
                                  simp only [specSchemaStructOk, Bool.and_eq_true] at hvks
                                  obtain ⟨⟨⟨⟨⟨hsAllow, hownOk⟩, htmplOk⟩, hrefsOk⟩, hplOk⟩, hstSchema⟩ := hvks
                                  have hsfTree : valTreeSorted (.record sf) := fldsTreeSorted_get hsorted.2 hspg
                                  let csf := completeUnitTemplateFields sf
                                  cases husDec : decodeCompletedUnitSpec csf with
                                  | error _ =>
                                    rw [husDec] at hdec
                                    cases hdec
                                  | ok usPair =>
                                    rw [husDec] at hdec
                                    rcases usPair with ⟨us, uSpec⟩
                                    dsimp only at hdec
                                    obtain ⟨huAll, hdec1⟩ := ite_bool_error_eq_ok hdec
                                    obtain ⟨huMeta, huBody⟩ := Bool.or_eq_false_iff.mp huAll
                                    obtain ⟨rfl, huSt⟩ := Bool.or_eq_false_iff.mp huBody
                                    obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                    cases hdec2
                                    ·
                                        obtain ⟨hvm, _, hencM⟩ := hmkMeta huMeta
                                        unfold decodeCompletedUnitSpec at husDec
                                        simp only [bind, Except.bind] at husDec
                                        have hcsf_other : ∀ q, q ≠ "containers" → q ≠ "backoffBaseMs" → q ≠ "backoffMaxMs" →
                                            q ≠ "backoffResetMs" → q ≠ "restart" → q ≠ "runtimeClass" → q ≠ "stopGraceMs" →
                                            csf.get q = sf.get q := by
                                          intro q h1 h2 h3 h4 h5 h6 h7
                                          unfold csf completeUnitTemplateFields; dsimp only
                                          rw [insertFieldIfAbsent_get_ne h7, insertFieldIfAbsent_get_ne h6,
                                            insertFieldIfAbsent_get_ne h5, insertFieldIfAbsent_get_ne h4,
                                            insertFieldIfAbsent_get_ne h3, insertFieldIfAbsent_get_ne h2,
                                            updateFieldValue_get_ne h1]
                                        have hcsf_own : csf.get "owner" = sf.get "owner" :=
                                          hcsf_other "owner" (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide)
                                        have hcsf_refs : csf.get "refs" = sf.get "refs" :=
                                          hcsf_other "refs" (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide)
                                        have hcsf_pl : csf.get "placement" = sf.get "placement" :=
                                          hcsf_other "placement" (by decide) (by decide) (by decide) (by decide) (by decide) (by decide) (by decide)
                                        rw [hcsf_own, hcsf_refs, hcsf_pl] at husDec
                                        cases howg : sf.get "owner" with
                                        | some ov =>
                                          rw [howg] at husDec
                                          cases ov with
                                          | ref segs =>
                                            dsimp only at husDec
                                            cases hp : Nayutar.Refs.parse segs with
                                            | none => rw [hp] at husDec; cases husDec
                                            | some p =>
                                              rw [hp] at husDec; dsimp only at husDec
                                              split at husDec
                                              · cases husDec
                                              · cases htmplDec : extractCompletedUnitTemplate csf false with
                                                | error _ => rw [htmplDec] at husDec; cases husDec
                                                | ok tp =>
                                                  rw [htmplDec] at husDec; dsimp only at husDec
                                                  cases hrfDec : decodeCompletedRefsForContainers tp.1.containers (sf.get "refs") with
                                                  | error _ => rw [hrfDec] at husDec; cases husDec
                                                  | ok rp =>
                                                    rw [hrfDec] at husDec; dsimp only at husDec
                                                    split at husDec
                                                    · cases husDec
                                                    · simp at husDec
                                          | _ => cases husDec
                                        | none =>
                                          rw [howg] at husDec; dsimp only at husDec
                                          cases htmplDec : extractCompletedUnitTemplate csf false with
                                          | error _ => rw [htmplDec] at husDec; cases husDec
                                          | ok tmplPair =>
                                            rw [htmplDec] at husDec; rcases tmplPair with ⟨tmpl, uTmpl⟩
                                            dsimp only at husDec
                                            cases hrfDec : decodeCompletedRefsForContainers tmpl.containers (sf.get "refs") with
                                            | error _ => rw [hrfDec] at husDec; cases husDec
                                            | ok rfPair =>
                                              rw [hrfDec] at husDec; rcases rfPair with ⟨refList, uRefs⟩
                                              dsimp only at husDec
                                              split at husDec
                                              · cases husDec
                                              · rename_i hcntOk
                                                simp only [Except.ok.injEq, Prod.mk.injEq, Bool.false_or, Bool.or_eq_false_iff] at husDec
                                                rcases husDec with ⟨rfl, ⟨rfl, rfl⟩, huPlacement⟩
                                                obtain ⟨htmplVal, _, hcU, ⟨cfs, hcfsG, hcCan⟩, hrstG, hrcG, hgrG, hbbG, hbmG, hbrG, hdevNone, hdevTopoNone⟩ :=
                                                  extractCompletedUnitTemplate_valid hsfTree.1 hsfTree.2 htmplOk htmplDec
                                                obtain ⟨hvr, hrefsEmpty, hrefsEq⟩ :=
                                                  decodeCompletedRefsForContainers_valid (vOpt := sf.get "refs") htmplVal.containersLen.1
                                                    hrefsOk (fun v hv => fldsTreeSorted_get hsfTree.2 hv) hrfDec
                                                let plOpt : Option PlacementIR := (match sf.get "placement" with
                                                  | none => (none, false)
                                                  | some (.record pfs) =>
                                                    (some ({ node := match pfs.get "node" with | some (.str n) => n | _ => "",
                                                             epoch := match pfs.get "epoch" with | some (.int e) => e | _ => (1 : Int) } : PlacementIR),
                                                     (match pfs.get "epoch" with | some (.int e) => e | _ => (1 : Int)) != (1 : Int) || (pfs.get "devices").isSome || (pfs.get "forTopology").isSome)
                                                  | some _ => (none, false)).1
                                                let stOpt : Option UnitStatusIR := match top.get "status" with
                                                  | none => none
                                                  | some (.record stf) => (decodeCompletedUnitStatus stf).1
                                                  | some _ => none
                                                have hplProps :
                                                    (∀ p, plOpt = some p → Nayutar.Netpol.isValidTenantName p.node = true ∧ p.epoch = 1) ∧
                                                    plOpt.map (fun p => Value.record (.cons "epoch" (.int p.epoch) (.cons "node" (.str p.node) .nil))) =
                                                      sf.get "placement" := by
                                                  unfold plOpt
                                                  cases hplg : sf.get "placement" with
                                                  | none => exact ⟨fun _ h => (by cases h), rfl⟩
                                                  | some pv =>
                                                    rw [hplg] at hplOk huPlacement
                                                    cases pv with
                                                    | record pfs =>
                                                      unfold placementSchemaOk at hplOk
                                                      simp only [Bool.and_eq_true] at hplOk
                                                      obtain ⟨⟨hpAllow, hpNode⟩, hpEpoch⟩ := hplOk
                                                      have hpTree : valTreeSorted (.record pfs) := fldsTreeSorted_get hsfTree.2 hplg
                                                      cases hng : pfs.get "node" with
                                                      | none => rw [hng] at hpNode; simp at hpNode
                                                      | some nv =>
                                                        cases nv with
                                                        | str nStr =>
                                                          rw [hng] at hpNode
                                                          cases heg : pfs.get "epoch" with
                                                          | none => rw [heg] at hpEpoch; simp [reqIntRangeOk] at hpEpoch
                                                          | some ev =>
                                                            cases ev with
                                                            | int eInt =>
                                                              dsimp only at huPlacement
                                                              rw [heg] at huPlacement
                                                              simp only [Bool.or_eq_false_iff] at huPlacement
                                                              have he1 := eq_of_bne_eq_false huPlacement.1.1
                                                              have hpDevNone : pfs.get "devices" = none := by
                                                                cases hd : pfs.get "devices" with
                                                                | none => rfl
                                                                | some _ => rw [hd] at huPlacement; simp at huPlacement
                                                              have hpTopoNone : pfs.get "forTopology" = none := by
                                                                cases ht : pfs.get "forTopology" with
                                                                | none => rfl
                                                                | some _ => rw [ht] at huPlacement; simp at huPlacement
                                                              subst he1
                                                              have hpfsEq : Fields.cons "epoch" (.int 1) (.cons "node" (.str nStr) .nil) = pfs := by
                                                                apply fieldsSorted_ext (.cons "epoch" (.int 1) (.cons "node" (.str nStr) .nil)) pfs ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩ hpTree.1
                                                                intro q
                                                                by_cases hq1 : q = "epoch"
                                                                · subst hq1; simp [Fields.get, heg]
                                                                · by_cases hq2 : q = "node"
                                                                  · subst hq2; simp [Fields.get, hng]
                                                                  · have hpq : pfs.get q = none := by
                                                                      by_cases hq3 : q = "devices"
                                                                      · subst hq3; exact hpDevNone
                                                                      · by_cases hq4 : q = "forTopology"
                                                                        · subst hq4; exact hpTopoNone
                                                                        · exact fieldsKeysAllowed_get_none ["node", "epoch", "devices", "forTopology"] q
                                                                            (by simp [hq1, hq2, hq3, hq4]) pfs hpAllow
                                                                    rw [hpq]
                                                                    simp [Fields.get, Ne.symm hq1, Ne.symm hq2]
                                                              refine ⟨?_, ?_⟩
                                                              · intro p hp; simp only [hng, heg, Option.some.injEq] at hp
                                                                subst hp; exact ⟨hpNode, rfl⟩
                                                              · simp [hng, heg, hpfsEq]
                                                            | _ => rw [heg] at hpEpoch; simp [reqIntRangeOk] at hpEpoch
                                                        | _ => rw [hng] at hpNode; simp at hpNode
                                                    | _ => simp [placementSchemaOk] at hplOk
                                                have hstProps :
                                                    (∀ s, stOpt = some s → ValidUnitStatus s) ∧
                                                    stOpt.bind (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none) =
                                                      match (top.get "status").map (fun stv => match stv with
                                                        | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf))
                                                        | x => x) with
                                                      | some w => if isEmptyValue w then none else some w
                                                      | none => none := by
                                                  unfold stOpt
                                                  cases hstg : top.get "status" with
                                                  | none => exact ⟨fun _ h => (by cases h), rfl⟩
                                                  | some stv =>
                                                    rw [hstg] at hstSchema huSt
                                                    cases stv with
                                                    | record stf =>
                                                      have hstT := fldsTreeSorted_get hsorted.2 hstg
                                                      exact decodeCompletedUnitStatus_valid hstT (hstShapeOk stf hstg) hstSchema huSt
                                                    | _ => simp [statusSchemaStructOk] at hstSchema
                                                have hunitGoal : ∀ (plVal : Option PlacementIR) (stVal : Option UnitStatusIR),
                                                    plVal = plOpt → stVal = stOpt →
                                                    ValidIR {
                                                      envMeta := extractEnvelopeMeta .unit m
                                                      body := .unit { owner := none, template := tmpl, refs := refList, placement := plVal } stVal } ∧
                                                    (encodeEnvelope {
                                                      envMeta := extractEnvelopeMeta .unit m
                                                      body := .unit { owner := none, template := tmpl, refs := refList, placement := plVal } stVal }).eqv (complete (.record top)) = true := by
                                                  intro plVal stVal hplVal hstVal; subst hplVal hstVal
                                                  let usVal : UnitSpecIR := { owner := none, template := tmpl, refs := refList, placement := plOpt }
                                                  have hvalid : ValidIR {
                                                      envMeta := extractEnvelopeMeta .unit m
                                                      body := .unit usVal stOpt } :=
                                                    ⟨hvm, rfl, ⟨rfl, htmplVal, hvr, hrefsEmpty, by simpa using hcntOk, hplProps.1⟩, hstProps.1⟩
                                                  refine ⟨hvalid, ?_⟩
                                                  have hrefsValU : (if refList.isEmpty then none else some (Value.record (refsToFields (sortRefs refList)))).all Value.unique = true ∧
                                                      ∀ w, (if refList.isEmpty then none else some (Value.record (refsToFields (sortRefs refList)))) = some w → canonValue w = w := by
                                                    rw [hrefsEq]
                                                    cases hrg : sf.get "refs" with
                                                    | none => exact ⟨rfl, fun _ h => by cases h⟩
                                                    | some w =>
                                                      dsimp only
                                                      have hwt := fldsTreeSorted_get hsfTree.2 hrg
                                                      cases he : isEmptyValue w with
                                                      | true => simp [Option.all]
                                                      | false =>
                                                        simp only [Bool.false_eq_true, ite_false, Option.all]
                                                        exact ⟨valUnique_of_sorted w hwt, fun w' hw' => by cases hw'; exact canonValue_of_sorted w hwt⟩
                                                  have hspS : fieldsSorted (encodeUnitSpec usVal) := by
                                                    unfold encodeUnitSpec usVal; dsimp only
                                                    cases plOpt <;> cases refList.isEmpty <;>
                                                      simp [Nayutar.Envelope.optField, fieldsSorted, fieldsAllGt] <;> decide
                                                  have hspU : (Value.record (encodeUnitSpec usVal)).unique = true := by
                                                    have hkd := fieldsSorted_keysDistinct hspS
                                                    simp only [Value.unique, Bool.and_eq_true] at hcU ⊢
                                                    refine ⟨hkd, ?_⟩
                                                    unfold encodeUnitSpec usVal; dsimp only
                                                    cases hpl : plOpt <;> cases hr : refList.isEmpty
                                                    all_goals
                                                      try (have hru := hrefsValU.1; rw [hr] at hru; simp only [Bool.false_eq_true, ite_false, Option.all_some, Value.unique, Bool.and_eq_true] at hru)
                                                      simp [Nayutar.Envelope.optField, Fields.unique, Value.unique, Fields.keysDistinct, Fields.get, hcU.1, hcU.2]
                                                      try exact hru
                                                  have hspecCan : canonFields (encodeUnitSpec usVal) =
                                                      stripFieldWhen "refs" isEmptyValue (stripUnitTemplateEmpty csf) := by
                                                    simp only [Value.unique, Bool.and_eq_true] at hspU
                                                    obtain ⟨hcs, _, _, _, hcg⟩ := canonFields_props (encodeUnitSpec usVal) hspU.1 hspU.2
                                                    have hcsfS : fieldsSorted csf := completeUnitTemplateFields_sorted hsfTree.1
                                                    have hstS : fieldsSorted (stripUnitTemplateEmpty csf) := stripUnitTemplateEmpty_sorted hcsfS
                                                    let t1 := updateFieldValue "containers" (fun v => match v with | .record cfs' => .record (stripContainersEmpty cfs') | x => x) csf
                                                    let t2 := stripFieldWhen "backoffBaseMs" (isDefaultInt defaultBackoffBaseMs) t1
                                                    let t3 := stripFieldWhen "backoffMaxMs" (isDefaultInt defaultBackoffMaxMs) t2
                                                    have ht1s : fieldsSorted t1 := updateFieldValue_sorted hcsfS
                                                    have ht2s : fieldsSorted t2 := stripFieldWhen_sorted ht1s
                                                    have ht3s : fieldsSorted t3 := stripFieldWhen_sorted ht2s
                                                    have hstDef : stripUnitTemplateEmpty csf = stripFieldWhen "backoffResetMs" (isDefaultInt defaultBackoffResetMs) t3 := rfl
                                                    apply fieldsSorted_ext _ _ hcs (stripFieldWhen_sorted hstS)
                                                    intro q
                                                    rw [hcg q, hstDef]
                                                    have hoptGet : ∀ (k : String) (o : Option Value) (rest : Fields),
                                                        (Nayutar.Envelope.optField k o rest).get q =
                                                          if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
                                                      intro k o rest; cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
                                                    by_cases hq_c : q = "containers"
                                                    · subst hq_c
                                                      rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                        stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                        updateFieldValue_get_self]
                                                      have hcsfC : csf.get "containers" = some (.record (completeContainersFields cfs)) := by
                                                        unfold csf completeUnitTemplateFields; dsimp only
                                                        rw [insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
                                                          insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
                                                          insertFieldIfAbsent_get_ne (by decide), insertFieldIfAbsent_get_ne (by decide),
                                                          updateFieldValue_get_self, hcfsG]; rfl
                                                      rw [hcsfC]
                                                      simp [encodeUnitSpec, usVal, Fields.get, canonValue, hcCan]
                                                    · by_cases hq_o : q = "owner"
                                                      · subst hq_o
                                                        rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                          stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                          updateFieldValue_get_ne (by decide), hcsf_own, howg]
                                                        unfold encodeUnitSpec usVal; dsimp only
                                                        cases plOpt <;> cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get]
                                                      · by_cases hq_pl : q = "placement"
                                                        · subst hq_pl
                                                          rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                            stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                            updateFieldValue_get_ne (by decide), hcsf_pl, ← hplProps.2]
                                                          unfold encodeUnitSpec usVal; dsimp only
                                                          cases plOpt <;> cases refList.isEmpty <;>
                                                            simp [Nayutar.Envelope.optField, Fields.get, canonValue, canonFields, insertFieldSorted, Nayutar.Netpol.strLt, Nayutar.Netpol.listCharLt]
                                                        · by_cases hq_rf : q = "refs"
                                                          · subst hq_rf
                                                            rw [stripFieldWhen_get_self "refs" isEmptyValue (fieldsSorted_keysDistinct (stripFieldWhen_sorted ht3s)),
                                                              stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                              stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide), hcsf_refs]
                                                            unfold encodeUnitSpec usVal; dsimp only
                                                            cases hrIs : refList.isEmpty with
                                                            | true =>
                                                              rw [hrIs] at hrefsEq; simp only [ite_true] at hrefsEq
                                                              cases h_ : sf.get "refs" with | none => cases plOpt <;> simp [Nayutar.Envelope.optField, Fields.get] | some _ => simp only [h_] at hrefsEq ⊢; rw [← hrefsEq]; cases plOpt <;> simp [Nayutar.Envelope.optField, Fields.get]
                                                              -- (closed above)
                                                            | false =>
                                                              have hcanR := hrefsValU.2 _ (by rw [hrIs]; rfl)
                                                              rw [hrIs] at hrefsEq; simp only [Bool.false_eq_true, ite_false] at hrefsEq
                                                              cases h_ : sf.get "refs" <;> (simp only [h_] at hrefsEq ⊢; rw [← hrefsEq])
                                                              all_goals (cases plOpt <;> simp [Nayutar.Envelope.optField, Fields.get, hcanR])
                                                          · by_cases hq_rst : q = "restart"
                                                            · subst hq_rst
                                                              rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                updateFieldValue_get_ne (by decide), hrstG]
                                                              unfold encodeUnitSpec usVal; dsimp only
                                                              cases plOpt <;> cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, canonValue]
                                                            · by_cases hq_rc : q = "runtimeClass"
                                                              · subst hq_rc
                                                                rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                  stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                  updateFieldValue_get_ne (by decide), hrcG]
                                                                unfold encodeUnitSpec usVal; dsimp only
                                                                cases plOpt <;> cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, canonValue]
                                                              · by_cases hq_gr : q = "stopGraceMs"
                                                                · subst hq_gr
                                                                  rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                    stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                    updateFieldValue_get_ne (by decide), hgrG]
                                                                  unfold encodeUnitSpec usVal; dsimp only
                                                                  cases plOpt <;> cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, canonValue]
                                                                · by_cases hq_bb : q = "backoffBaseMs"
                                                                  · subst hq_bb
                                                                    rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                      stripFieldWhen_get_ne (by decide),
                                                                      stripFieldWhen_get_self "backoffBaseMs" (isDefaultInt defaultBackoffBaseMs) (fieldsSorted_keysDistinct ht1s),
                                                                      updateFieldValue_get_ne (by decide), hbbG]
                                                                    unfold encodeUnitSpec usVal; dsimp only
                                                                    cases plOpt <;> cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, isDefaultInt]
                                                                  · by_cases hq_bm : q = "backoffMaxMs"
                                                                    · subst hq_bm
                                                                      rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                        stripFieldWhen_get_self "backoffMaxMs" (isDefaultInt defaultBackoffMaxMs) (fieldsSorted_keysDistinct ht2s),
                                                                        stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide), hbmG]
                                                                      unfold encodeUnitSpec usVal; dsimp only
                                                                      cases plOpt <;> cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, isDefaultInt]
                                                                    · by_cases hq_br : q = "backoffResetMs"
                                                                      · subst hq_br
                                                                        rw [stripFieldWhen_get_ne (by decide),
                                                                          stripFieldWhen_get_self "backoffResetMs" (isDefaultInt defaultBackoffResetMs) (fieldsSorted_keysDistinct ht3s),
                                                                          stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide),
                                                                          updateFieldValue_get_ne (by decide), hbrG]
                                                                        unfold encodeUnitSpec usVal; dsimp only
                                                                        cases plOpt <;> cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get, isDefaultInt]
                                                                      · rw [stripFieldWhen_get_ne hq_rf, stripFieldWhen_get_ne hq_br,
                                                                          stripFieldWhen_get_ne hq_bm, stripFieldWhen_get_ne hq_bb,
                                                                          updateFieldValue_get_ne hq_c,
                                                                          hcsf_other q hq_c hq_bb hq_bm hq_br hq_rst hq_rc hq_gr]
                                                                        have hsfq : sf.get q = none := by
                                                                          by_cases hq_dev : q = "devices"
                                                                          · subst hq_dev; exact hdevNone
                                                                          · by_cases hq_dt : q = "deviceTopology"
                                                                            · subst hq_dt; exact hdevTopoNone
                                                                            · exact fieldsKeysAllowed_get_none ["owner", "containers", "runtimeClass", "restart",
                                                                                "stopGraceMs", "backoffBaseMs", "backoffMaxMs", "backoffResetMs", "refs", "placement",
                                                                                "devices", "deviceTopology"] q
                                                                                (by simp [hq_o, hq_c, hq_rc, hq_rst, hq_gr, hq_bb, hq_bm, hq_br, hq_rf, hq_pl, hq_dev, hq_dt]) sf hsAllow
                                                                        rw [hsfq]
                                                                        unfold encodeUnitSpec usVal; dsimp only
                                                                        cases plOpt <;> cases refList.isEmpty <;>
                                                                          simp [Nayutar.Envelope.optField, Fields.get, Ne.symm hq_c, Ne.symm hq_pl,
                                                                            Ne.symm hq_rf, Ne.symm hq_rst, Ne.symm hq_rc, Ne.symm hq_gr]
                                                  let encDoc := encodeEnvelope {
                                                    envMeta := extractEnvelopeMeta .unit m
                                                    body := .unit usVal stOpt }
                                                  have hmValU : (Value.record (encodeEnvelopeMeta (extractEnvelopeMeta .unit m))).unique = true ∧
                                                      canonValue (Value.record (encodeEnvelopeMeta (extractEnvelopeMeta .unit m))) =
                                                      Value.record (encodeEnvelopeMeta (extractEnvelopeMeta .unit m)) := by
                                                    rw [hencM]
                                                    have hmt : valTreeSorted (.record (stripFieldWhen "labels" isEmptyValue m)) :=
                                                      ⟨stripFieldWhen_sorted hmTree.1, stripFieldWhen_treeSorted hmTree.2⟩
                                                    exact ⟨valUnique_of_sorted _ hmt, canonValue_of_sorted _ hmt⟩
                                                  have hstValU : ∀ w, stOpt.bind (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none) = some w →
                                                      w.unique = true ∧ canonValue w = w := by
                                                    intro w hw
                                                    rw [hstProps.2] at hw
                                                    cases hstg : top.get "status" with
                                                    | none => rw [hstg] at hw; cases hw
                                                    | some stv =>
                                                      rw [hstg] at hw
                                                      have hstvT := fldsTreeSorted_get hsorted.2 hstg
                                                      cases stv with
                                                      | record stf =>
                                                        have hstfT : valTreeSorted (.record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf))) :=
                                                          ⟨stripFieldWhen_sorted (stripFieldWhen_sorted hstvT.1), stripFieldWhen_treeSorted (stripFieldWhen_treeSorted hstvT.2)⟩
                                                        simp only [Option.map_some] at hw
                                                        split at hw
                                                        · cases hw
                                                        · cases hw; exact ⟨valUnique_of_sorted _ hstfT, canonValue_of_sorted _ hstfT⟩
                                                      | _ =>
                                                        simp only [Option.map_some] at hw
                                                        split at hw
                                                        · cases hw
                                                        · cases hw; exact ⟨valUnique_of_sorted _ hstvT, canonValue_of_sorted _ hstvT⟩
                                                  have hencTopS : ∀ (v1 v2 : Value) (ost : Option Value),
                                                      fieldsSorted (.cons "meta" v1 (.cons "spec" v2 (Nayutar.Envelope.optField "status" ost .nil))) := by
                                                    intro v1 v2 ost
                                                    cases ost <;> simp [Nayutar.Envelope.optField, fieldsSorted, fieldsAllGt] <;> decide
                                                  have hencU : encDoc.unique = true := by
                                                    unfold encDoc encodeEnvelope; dsimp only
                                                    simp only [Value.unique, Bool.and_eq_true]
                                                    refine ⟨fieldsSorted_keysDistinct (hencTopS _ _ _), ?_⟩
                                                    cases hstB : stOpt.bind (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none) with
                                                    | none => simp [Nayutar.Envelope.optField, Fields.unique, hmValU.1, hspU]
                                                    | some stv' =>
                                                      have hsu := (hstValU stv' hstB).1
                                                      simp [Nayutar.Envelope.optField, Fields.unique, hmValU.1, hspU, hsu]
                                                  have htopCan : canonValue encDoc = complete (.record top) := by
                                                    rw [hcompEq]
                                                    unfold encDoc encodeEnvelope stripEmptyContainers stripStatusEmpty; dsimp only
                                                    simp only [canonValue]
                                                    apply congrArg Value.record
                                                    have hencU' : encDoc.unique = true := hencU
                                                    unfold encDoc encodeEnvelope at hencU'; dsimp only at hencU'
                                                    simp only [Value.unique, Bool.and_eq_true] at hencU'
                                                    obtain ⟨hcs, _, _, _, hcg⟩ := canonFields_props _ hencU'.1 hencU'.2
                                                    let topC := updateFieldValue "spec" (fun sv => match sv with
                                                      | .record sf' => .record (completeUnitTemplateFields sf') | x => x) top
                                                    let top0 := updateFieldValue "meta" (fun mv => match mv with | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf) | x => x) topC
                                                    let top1 := updateFieldValue "spec" (fun sv => match sv with
                                                      | .record sf' => .record (stripFieldWhen "refs" isEmptyValue (stripUnitTemplateEmpty sf')) | x => x) top0
                                                    let top2 := updateFieldValue "status" (fun stv => match stv with | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf)) | x => x) top1
                                                    have htop2S : fieldsSorted top2 :=
                                                      updateFieldValue_sorted (updateFieldValue_sorted (updateFieldValue_sorted (updateFieldValue_sorted hsorted.1)))
                                                    apply fieldsSorted_ext _ _ hcs (stripFieldWhen_sorted htop2S)
                                                    intro q
                                                    rw [hcg q]
                                                    by_cases hq1 : q = "meta"
                                                    · subst hq1
                                                      rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                                        updateFieldValue_get_ne (by decide), updateFieldValue_get_self,
                                                        updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm]
                                                      simp only [Fields.get, ite_true, Option.map_some]
                                                      rw [hmValU.2, hencM]
                                                    · by_cases hq2 : q = "spec"
                                                      · subst hq2
                                                        rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                                          updateFieldValue_get_self, updateFieldValue_get_ne (by decide),
                                                          updateFieldValue_get_self, hspg]
                                                        simp [Fields.get, canonValue, hspecCan, csf]
                                                      · by_cases hq3 : q = "status"
                                                        · subst hq3
                                                          rw [stripFieldWhen_get_self "status" isEmptyValue (fieldsSorted_keysDistinct htop2S),
                                                            updateFieldValue_get_self, updateFieldValue_get_ne (by decide),
                                                            updateFieldValue_get_ne (by decide),
                                                            updateFieldValue_get_ne (by decide : "status" ≠ "spec")]
                                                          have hse := hstProps.2
                                                          simp only [Fields.get, (by decide : "meta" ≠ "status"),
                                                            (by decide : "spec" ≠ "status"), ite_false]
                                                          cases hstB : stOpt.bind
                                                              (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none) with
                                                          | none =>
                                                            rw [hstB] at hse
                                                            cases htopS : top.get "status" with
                                                            | none => rfl
                                                            | some stv =>
                                                              rw [htopS] at hse
                                                              dsimp only [Option.map] at hse ⊢
                                                              rw [← hse]; rfl
                                                          | some stv' =>
                                                            have hcanS := (hstValU stv' hstB).2
                                                            rw [hstB] at hse
                                                            cases h_ : top.get "status" <;> (simp only [h_, Option.map] at hse ⊢; simp [Nayutar.Envelope.optField, Fields.get, hcanS, ← hse])
                                                        · rw [stripFieldWhen_get_ne hq3, updateFieldValue_get_ne hq3,
                                                            updateFieldValue_get_ne hq2, updateFieldValue_get_ne hq1,
                                                            updateFieldValue_get_ne hq2,
                                                            fieldsKeysAllowed_get_none ["meta", "spec", "status"] q
                                                              (by simp [hq1, hq2, hq3]) top htopAllow']
                                                          cases stOpt.bind
                                                              (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none) <;>
                                                            simp [Nayutar.Envelope.optField, Fields.get, Ne.symm hq1, Ne.symm hq2, Ne.symm hq3]
                                                  rw [← htopCan]
                                                  exact value_eqv_canon_right encDoc hencU
                                                exact hunitGoal _ _ (by
                                                  unfold plOpt
                                                  cases sf.get "placement" with
                                                  | none => rfl
                                                  | some w =>
                                                    cases w with
                                                    | record pfs => dsimp only; congr 1
                                                    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ => rfl)
                                                  (by unfold stOpt; cases top.get "status" with | none => rfl | some w => cases w <;> rfl)
                                | _ => rw [hspg] at hvks; simp [specSchemaStructOk] at hvks
                            | secret =>
                              simp only [completeKindSchema] at hdec hcompEq
                              rw [hm] at hdec; dsimp only at hdec
                              have hnoSt : top.get "status" = none := by
                                cases hstg : top.get "status" with
                                | none => rfl
                                | some stv =>
                                  rw [hstg] at hdec hvks
                                  cases stv with
                                  | record _ => simp at hdec
                                  | _ => simp [statusSchemaStructOk] at hvks
                              rw [hnoSt] at hdec; simp only [Option.isSome_none, Bool.or_false] at hdec
                              split at hdec
                              · cases hdec
                              · rename_i huMeta
                                simp only [Bool.not_eq_true] at huMeta
                                obtain ⟨_, hdec1⟩ := ite_bool_error_eq_ok hdec
                                cases hdec1
                                · obtain ⟨hvm, _, hencM⟩ := hmkMeta huMeta
                                  have hdmProps :
                                      let dm := extractDataSpec (match top.get "spec" with | some (.record sf) => some sf | _ => none)
                                      dm.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
                                      (∀ p ∈ dm, isDataKey p.1 = true) ∧
                                      (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) =
                                        match (top.get "spec").map (fun sv => match sv with
                                          | .record sf => .record (stripFieldWhen "data" isEmptyValue sf) | x => x) with
                                        | some w => if isEmptyValue w then none else some w
                                        | none => none := by
                                    cases hspg : top.get "spec" with
                                    | none => exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), rfl⟩
                                    | some sv =>
                                      rw [hspg] at hvks
                                      cases sv with
                                      | record sf =>
                                        simp only [specSchemaStructOk, Bool.and_eq_true] at hvks
                                        obtain ⟨⟨hsAllow, hdOk⟩, _⟩ := hvks
                                        have hsfT : valTreeSorted (.record sf) := fldsTreeSorted_get hsorted.2 hspg
                                        cases hdg : sf.get "data" with
                                        | none =>
                                          have hsfNil : sf = .nil := by
                                            apply fieldsSorted_ext sf .nil hsfT.1 trivial
                                            intro q
                                            by_cases hqd : q = "data"
                                            · subst hqd; exact hdg
                                            · exact fieldsKeysAllowed_get_none ["data"] q (by simp [hqd]) sf hsAllow
                                          subst hsfNil
                                          exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), rfl⟩
                                        | some dv =>
                                          rw [hdg] at hdOk
                                          cases dv with
                                          | record df =>
                                            have hdfT := fldsTreeSorted_get hsfT.2 hdg
                                            obtain ⟨hpw, hmem, hkv⟩ := extractKVFields_kvMapOk hdfT.1 hdOk
                                            have hsfOnly : sf = .cons "data" (.record df) .nil := by
                                              apply fieldsSorted_ext sf (.cons "data" (.record df) .nil) hsfT.1 ⟨trivial, trivial⟩
                                              intro q
                                              by_cases hqd : q = "data"
                                              · subst hqd; simp [Fields.get, hdg]
                                              · rw [fieldsKeysAllowed_get_none ["data"] q (by simp [hqd]) sf hsAllow]
                                                simp [Fields.get, Ne.symm hqd]
                                            subst hsfOnly
                                            refine ⟨hpw, fun p hp => (hmem p hp).1, ?_⟩
                                            simp only [extractDataSpec, Fields.get, ite_true, sortKV_of_pairwise hpw, hkv,
                                              Option.map_some, stripFieldWhen]
                                            cases df with
                                            | nil => simp [extractKVFields, isEmptyValue]
                                            | cons _ v' _ => cases v' <;> simp [kvMapOk, extractKVFields, isEmptyValue] at hdOk ⊢
                                          | _ => simp at hdOk
                                      | _ => simp [specSchemaStructOk] at hvks
                                  let spOpt : Option Fields := match top.get "spec" with | some (.record sf) => some sf | _ => none
                                  have hdmProps' :
                                      let dm := extractDataSpec spOpt
                                      dm.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
                                      (∀ p ∈ dm, isDataKey p.1 = true) ∧
                                      (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) =
                                        match (top.get "spec").map (fun sv => match sv with
                                          | .record sf => .record (stripFieldWhen "data" isEmptyValue sf) | x => x) with
                                        | some w => if isEmptyValue w then none else some w
                                        | none => none := by
                                    have heq : spOpt = match top.get "spec" with | some (.record sf) => some sf | _ => none := by
                                      unfold spOpt; cases top.get "spec" with | none => rfl | some w => cases w <;> rfl
                                    rw [heq]; exact hdmProps
                                  have hsecGoal : ∀ (spVal : Option Fields), spVal = spOpt →
                                      ValidIR { envMeta := extractEnvelopeMeta .secret m, body := .secret (extractDataSpec spVal) } ∧
                                      (encodeEnvelope { envMeta := extractEnvelopeMeta .secret m, body := .secret (extractDataSpec spVal) }).eqv (complete (.record top)) = true := by
                                    intro spVal hspVal; subst hspVal
                                    refine ⟨⟨hvm, rfl, hdmProps'.1, hdmProps'.2.1⟩, ?_⟩
                                    have htopEq : encodeEnvelope
                                        { envMeta := extractEnvelopeMeta .secret m,
                                          body := .secret (extractDataSpec spOpt) } =
                                        complete (.record top) := by
                                      rw [hcompEq]
                                      unfold encodeEnvelope stripEmptyContainers stripStatusEmpty; dsimp only
                                      apply congrArg Value.record
                                      let top0 := updateFieldValue "meta" (fun mv => match mv with | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf) | x => x) top
                                      let topS := updateFieldValue "spec" (fun sv => match sv with | .record sf => .record (stripFieldWhen "data" isEmptyValue sf) | x => x) top0
                                      let top1 := stripFieldWhen "spec" isEmptyValue topS
                                      let top2 := updateFieldValue "status" (fun stv => match stv with | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf)) | x => x) top1
                                      have htopSS : fieldsSorted topS := updateFieldValue_sorted (updateFieldValue_sorted hsorted.1)
                                      have htop2S : fieldsSorted top2 := updateFieldValue_sorted (stripFieldWhen_sorted htopSS)
                                      have hencS : ∀ (v1 : Value) (osp : Option Value),
                                          fieldsSorted (.cons "meta" v1 (Nayutar.Envelope.optField "spec" osp .nil)) := by
                                        intro v1 osp
                                        cases osp <;> simp [Nayutar.Envelope.optField, fieldsSorted, fieldsAllGt] <;> decide
                                      apply fieldsSorted_ext _ _ (hencS _ _) (stripFieldWhen_sorted htop2S)
                                      intro q
                                      by_cases hq1 : q = "meta"
                                      · subst hq1
                                        rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                          stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                          updateFieldValue_get_self, hm]
                                        simp [Fields.get, hencM]
                                      · by_cases hq2 : q = "spec"
                                        · subst hq2
                                          rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                            stripFieldWhen_get_self "spec" isEmptyValue (fieldsSorted_keysDistinct htopSS),
                                            updateFieldValue_get_self, updateFieldValue_get_ne (by decide)]
                                          have hde := hdmProps'.2.2
                                          simp only [Fields.get, (by decide : "meta" ≠ "spec"), ite_false]
                                          cases hisE : (extractDataSpec spOpt).isEmpty with
                                          | true =>
                                            rw [hisE] at hde; simp only [ite_true] at hde
                                            cases h_ : top.get "spec" with | none => simp [Nayutar.Envelope.optField, Fields.get] | some _ => simp only [h_, Option.map] at hde ⊢; rw [← hde]; rfl
                                          | false =>
                                            rw [hisE] at hde; simp only [Bool.false_eq_true, ite_false] at hde
                                            cases h_ : top.get "spec" <;> (simp only [h_, Option.map] at hde ⊢; rw [← hde]; simp [Nayutar.Envelope.optField, Fields.get])
                                        · by_cases hq3 : q = "status"
                                          · subst hq3
                                            rw [stripFieldWhen_get_self "status" isEmptyValue (fieldsSorted_keysDistinct htop2S),
                                              updateFieldValue_get_self, stripFieldWhen_get_ne (by decide),
                                              updateFieldValue_get_ne (by decide), updateFieldValue_get_ne (by decide), hnoSt]
                                            cases (extractDataSpec spOpt).isEmpty <;>
                                              simp [Nayutar.Envelope.optField, Fields.get]
                                          · rw [stripFieldWhen_get_ne hq3, updateFieldValue_get_ne hq3,
                                              stripFieldWhen_get_ne hq2, updateFieldValue_get_ne hq2,
                                              updateFieldValue_get_ne hq1,
                                              fieldsKeysAllowed_get_none ["meta", "spec", "status"] q
                                                (by simp [hq1, hq2, hq3]) top htopAllow']
                                            cases (extractDataSpec spOpt).isEmpty <;>
                                              simp [Nayutar.Envelope.optField, Fields.get, Ne.symm hq1, Ne.symm hq2]
                                    rw [htopEq]
                                    exact value_eqv_refl _ hcompU
                                  exact hsecGoal _ (by unfold spOpt; cases top.get "spec" with | none => rfl | some w => cases w <;> rfl)
                            | configmap =>
                              simp only [completeKindSchema] at hdec hcompEq
                              rw [hm] at hdec; dsimp only at hdec
                              have hnoSt : top.get "status" = none := by
                                cases hstg : top.get "status" with
                                | none => rfl
                                | some stv =>
                                  rw [hstg] at hdec hvks
                                  cases stv with
                                  | record _ => simp at hdec
                                  | _ => simp [statusSchemaStructOk] at hvks
                              rw [hnoSt] at hdec; simp only [Option.isSome_none, Bool.or_false] at hdec
                              split at hdec
                              · cases hdec
                              · rename_i huMeta
                                simp only [Bool.not_eq_true] at huMeta
                                obtain ⟨_, hdec1⟩ := ite_bool_error_eq_ok hdec
                                cases hdec1
                                · obtain ⟨hvm, _, hencM⟩ := hmkMeta huMeta
                                  have hdmProps :
                                      let dm := extractDataSpec (match top.get "spec" with | some (.record sf) => some sf | _ => none)
                                      dm.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
                                      (∀ p ∈ dm, isDataKey p.1 = true) ∧
                                      (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) =
                                        match (top.get "spec").map (fun sv => match sv with
                                          | .record sf => .record (stripFieldWhen "data" isEmptyValue sf) | x => x) with
                                        | some w => if isEmptyValue w then none else some w
                                        | none => none := by
                                    cases hspg : top.get "spec" with
                                    | none => exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), rfl⟩
                                    | some sv =>
                                      rw [hspg] at hvks
                                      cases sv with
                                      | record sf =>
                                        simp only [specSchemaStructOk, Bool.and_eq_true] at hvks
                                        obtain ⟨⟨hsAllow, hdOk⟩, _⟩ := hvks
                                        have hsfT : valTreeSorted (.record sf) := fldsTreeSorted_get hsorted.2 hspg
                                        cases hdg : sf.get "data" with
                                        | none =>
                                          have hsfNil : sf = .nil := by
                                            apply fieldsSorted_ext sf .nil hsfT.1 trivial
                                            intro q
                                            by_cases hqd : q = "data"
                                            · subst hqd; exact hdg
                                            · exact fieldsKeysAllowed_get_none ["data"] q (by simp [hqd]) sf hsAllow
                                          subst hsfNil
                                          exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), rfl⟩
                                        | some dv =>
                                          rw [hdg] at hdOk
                                          cases dv with
                                          | record df =>
                                            have hdfT := fldsTreeSorted_get hsfT.2 hdg
                                            obtain ⟨hpw, hmem, hkv⟩ := extractKVFields_kvMapOk hdfT.1 hdOk
                                            have hsfOnly : sf = .cons "data" (.record df) .nil := by
                                              apply fieldsSorted_ext sf (.cons "data" (.record df) .nil) hsfT.1 ⟨trivial, trivial⟩
                                              intro q
                                              by_cases hqd : q = "data"
                                              · subst hqd; simp [Fields.get, hdg]
                                              · rw [fieldsKeysAllowed_get_none ["data"] q (by simp [hqd]) sf hsAllow]
                                                simp [Fields.get, Ne.symm hqd]
                                            subst hsfOnly
                                            refine ⟨hpw, fun p hp => (hmem p hp).1, ?_⟩
                                            simp only [extractDataSpec, Fields.get, ite_true, sortKV_of_pairwise hpw, hkv,
                                              Option.map_some, stripFieldWhen]
                                            cases df with
                                            | nil => simp [extractKVFields, isEmptyValue]
                                            | cons _ v' _ => cases v' <;> simp [kvMapOk, extractKVFields, isEmptyValue] at hdOk ⊢
                                          | _ => simp at hdOk
                                      | _ => simp [specSchemaStructOk] at hvks
                                  let spOpt : Option Fields := match top.get "spec" with | some (.record sf) => some sf | _ => none
                                  have hdmProps' :
                                      let dm := extractDataSpec spOpt
                                      dm.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
                                      (∀ p ∈ dm, isDataKey p.1 = true) ∧
                                      (if dm.isEmpty then none else some (Value.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))) =
                                        match (top.get "spec").map (fun sv => match sv with
                                          | .record sf => .record (stripFieldWhen "data" isEmptyValue sf) | x => x) with
                                        | some w => if isEmptyValue w then none else some w
                                        | none => none := by
                                    have heq : spOpt = match top.get "spec" with | some (.record sf) => some sf | _ => none := by
                                      unfold spOpt; cases top.get "spec" with | none => rfl | some w => cases w <;> rfl
                                    rw [heq]; exact hdmProps
                                  have hcmGoal : ∀ (spVal : Option Fields), spVal = spOpt →
                                      ValidIR { envMeta := extractEnvelopeMeta .configmap m, body := .configmap (extractDataSpec spVal) } ∧
                                      (encodeEnvelope { envMeta := extractEnvelopeMeta .configmap m, body := .configmap (extractDataSpec spVal) }).eqv (complete (.record top)) = true := by
                                    intro spVal hspVal; subst hspVal
                                    refine ⟨⟨hvm, rfl, hdmProps'.1, hdmProps'.2.1⟩, ?_⟩
                                    have htopEq : encodeEnvelope
                                        { envMeta := extractEnvelopeMeta .configmap m,
                                          body := .configmap (extractDataSpec spOpt) } =
                                        complete (.record top) := by
                                      rw [hcompEq]
                                      unfold encodeEnvelope stripEmptyContainers stripStatusEmpty; dsimp only
                                      apply congrArg Value.record
                                      let top0 := updateFieldValue "meta" (fun mv => match mv with | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf) | x => x) top
                                      let topS := updateFieldValue "spec" (fun sv => match sv with | .record sf => .record (stripFieldWhen "data" isEmptyValue sf) | x => x) top0
                                      let top1 := stripFieldWhen "spec" isEmptyValue topS
                                      let top2 := updateFieldValue "status" (fun stv => match stv with | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf)) | x => x) top1
                                      have htopSS : fieldsSorted topS := updateFieldValue_sorted (updateFieldValue_sorted hsorted.1)
                                      have htop2S : fieldsSorted top2 := updateFieldValue_sorted (stripFieldWhen_sorted htopSS)
                                      have hencS : ∀ (v1 : Value) (osp : Option Value),
                                          fieldsSorted (.cons "meta" v1 (Nayutar.Envelope.optField "spec" osp .nil)) := by
                                        intro v1 osp
                                        cases osp <;> simp [Nayutar.Envelope.optField, fieldsSorted, fieldsAllGt] <;> decide
                                      apply fieldsSorted_ext _ _ (hencS _ _) (stripFieldWhen_sorted htop2S)
                                      intro q
                                      by_cases hq1 : q = "meta"
                                      · subst hq1
                                        rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                          stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                          updateFieldValue_get_self, hm]
                                        simp [Fields.get, hencM]
                                      · by_cases hq2 : q = "spec"
                                        · subst hq2
                                          rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                            stripFieldWhen_get_self "spec" isEmptyValue (fieldsSorted_keysDistinct htopSS),
                                            updateFieldValue_get_self, updateFieldValue_get_ne (by decide)]
                                          have hde := hdmProps'.2.2
                                          simp only [Fields.get, (by decide : "meta" ≠ "spec"), ite_false]
                                          cases hisE : (extractDataSpec spOpt).isEmpty with
                                          | true =>
                                            rw [hisE] at hde; simp only [ite_true] at hde
                                            cases h_ : top.get "spec" with | none => simp [Nayutar.Envelope.optField, Fields.get] | some _ => simp only [h_, Option.map] at hde ⊢; rw [← hde]; rfl
                                          | false =>
                                            rw [hisE] at hde; simp only [Bool.false_eq_true, ite_false] at hde
                                            cases h_ : top.get "spec" <;> (simp only [h_, Option.map] at hde ⊢; rw [← hde]; simp [Nayutar.Envelope.optField, Fields.get])
                                        · by_cases hq3 : q = "status"
                                          · subst hq3
                                            rw [stripFieldWhen_get_self "status" isEmptyValue (fieldsSorted_keysDistinct htop2S),
                                              updateFieldValue_get_self, stripFieldWhen_get_ne (by decide),
                                              updateFieldValue_get_ne (by decide), updateFieldValue_get_ne (by decide), hnoSt]
                                            cases (extractDataSpec spOpt).isEmpty <;>
                                              simp [Nayutar.Envelope.optField, Fields.get]
                                          · rw [stripFieldWhen_get_ne hq3, updateFieldValue_get_ne hq3,
                                              stripFieldWhen_get_ne hq2, updateFieldValue_get_ne hq2,
                                              updateFieldValue_get_ne hq1,
                                              fieldsKeysAllowed_get_none ["meta", "spec", "status"] q
                                                (by simp [hq1, hq2, hq3]) top htopAllow']
                                            cases (extractDataSpec spOpt).isEmpty <;>
                                              simp [Nayutar.Envelope.optField, Fields.get, Ne.symm hq1, Ne.symm hq2]
                                    rw [htopEq]
                                    exact value_eqv_refl _ hcompU
                                  exact hcmGoal _ (by unfold spOpt; cases top.get "spec" with | none => rfl | some w => cases w <;> rfl)
                            | networkpolicy =>
                              simp only [completeKindSchema] at hdec hcompEq
                              rw [updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm,
                                updateFieldValue_get_self,
                                updateFieldValue_get_ne (by decide : "status" ≠ "spec")] at hdec
                              cases hspg : top.get "spec" with
                              | none => rw [hspg] at hvks; simp [specSchemaStructOk] at hvks
                              | some sv =>
                                cases sv with
                                | record sf =>
                                  rw [hspg] at hdec hvks
                                  simp only [Option.map_some] at hdec
                                  simp only [specSchemaStructOk, Bool.and_eq_true] at hvks
                                  obtain ⟨⟨⟨hsAllow, hintraOk⟩, hrulesOk⟩, hstSchema⟩ := hvks
                                  have hsfT : valTreeSorted (.record sf) := fldsTreeSorted_get hsorted.2 hspg
                                  let csf := completeNetpolSpecFields sf
                                  cases hnsDec : decodeCompletedNetpolSpec csf with
                                  | error _ =>
                                    rw [show decodeCompletedNetpolSpec (completeNetpolSpecFields sf) = _ from hnsDec] at hdec
                                    cases hdec
                                  | ok nsPair =>
                                    rw [show decodeCompletedNetpolSpec (completeNetpolSpecFields sf) = _ from hnsDec] at hdec
                                    rcases nsPair with ⟨ns, uSpec⟩
                                    dsimp only at hdec
                                    obtain ⟨huAll, hdec1⟩ := ite_bool_error_eq_ok hdec
                                    obtain ⟨huMeta, huBody⟩ := Bool.or_eq_false_iff.mp huAll
                                    obtain ⟨rfl, huSt⟩ := Bool.or_eq_false_iff.mp huBody
                                    have hnoSt : top.get "status" = none := by
                                      cases hstg : top.get "status" with
                                      | none => rfl
                                      | some stv =>
                                        rw [hstg] at huSt hstSchema
                                        cases stv with
                                        | record _ => simp at huSt
                                        | _ => simp [statusSchemaStructOk] at hstSchema
                                    obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                    cases hdec2
                                    ·
                                        obtain ⟨hvm, _, hencM⟩ := hmkMeta huMeta
                                        -- Analyze decodeCompletedNetpolSpec csf = .ok (ns, false)
                                        have hcsf_intra : csf.get "intraTenant" = match sf.get "intraTenant" with
                                            | some w => some w | none => some (.enum "allow") := by
                                          unfold csf completeNetpolSpecFields; dsimp only
                                          rw [insertFieldIfAbsent_get_self, updateFieldValue_get_ne (by decide : "intraTenant" ≠ "rules")]; cases sf.get "intraTenant" <;> rfl
                                        have hcsf_rules : csf.get "rules" = (sf.get "rules").map (fun v => match v with
                                            | .record rfs => .record (completeNetpolRulesFields rfs) | x => x) := by
                                          unfold csf completeNetpolSpecFields; dsimp only
                                          rw [insertFieldIfAbsent_get_ne (by decide : "rules" ≠ "intraTenant"), updateFieldValue_get_self]
                                          cases sf.get "rules" with | none => rfl | some v => cases v <;> rfl
                                        have hintraVal : ∃ iStr, csf.get "intraTenant" = some (.enum iStr) ∧
                                            (iStr = "allow" ∨ iStr = "deny") := by
                                          rw [hcsf_intra]
                                          cases hg : sf.get "intraTenant" with
                                          | none => exact ⟨"allow", rfl, Or.inl rfl⟩
                                          | some v =>
                                            rw [hg] at hintraOk
                                            cases v with
                                            | enum s =>
                                              simp only [Bool.or_eq_true, beq_iff_eq] at hintraOk
                                              exact ⟨s, rfl, hintraOk⟩
                                            | _ => simp at hintraOk
                                        obtain ⟨iStr, hintraG, hintraCases⟩ := hintraVal
                                        have hintraEnum : intraToEnum ns.intraTenant = iStr := by
                                          unfold decodeCompletedNetpolSpec at hnsDec; dsimp only at hnsDec
                                          rw [hintraG] at hnsDec
                                          cases hrg : csf.get "rules" <;> rw [hrg] at hnsDec
                                          · simp only [Except.ok.injEq, Prod.mk.injEq] at hnsDec
                                            rcases hnsDec with ⟨rfl, _⟩
                                            rcases hintraCases with rfl | rfl <;> rfl
                                          · rename_i rv
                                            cases rv with
                                            | record rfs =>
                                              cases rfs with
                                              | nil =>
                                                simp only [Except.ok.injEq, Prod.mk.injEq] at hnsDec
                                                rcases hnsDec with ⟨rfl, _⟩
                                                rcases hintraCases with rfl | rfl <;> rfl
                                              | cons _ _ _ =>
                                                dsimp only at hnsDec
                                                cases he : Nayutar.OrderedSet.entries _ with
                                                | error _ => rw [he] at hnsDec; cases hnsDec
                                                | ok es =>
                                                  rw [he] at hnsDec; simp only [bind, Except.bind] at hnsDec
                                                  cases hd : decodeCompletedNetpolRules es with
                                                  | error _ => rw [hd] at hnsDec; cases hnsDec
                                                  | ok p =>
                                                    rw [hd] at hnsDec; simp only [Except.ok.injEq, Prod.mk.injEq] at hnsDec
                                                    rcases hnsDec with ⟨rfl, _⟩
                                                    rcases hintraCases with rfl | rfl <;> rfl
                                            | _ => cases hnsDec
                                        have hnsProps :
                                            canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
                                            Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
                                            (∀ r ∈ ns.rules, ValidNetpolRule r) ∧
                                            Value.eqv (.record (encodeNetpolSpec ns)) (.record (stripFieldWhen "rules" isEmptyValue csf)) = true := by
                                          unfold decodeCompletedNetpolSpec at hnsDec; dsimp only at hnsDec
                                          rw [hcsf_rules] at hnsDec
                                          cases hrg : sf.get "rules" with
                                          | none =>
                                            rw [hrg] at hnsDec
                                            simp only [Option.map_none, Except.ok.injEq, Prod.mk.injEq] at hnsDec
                                            rcases hnsDec with ⟨rfl, _⟩
                                            refine ⟨rfl, by dsimp only; decide, fun _ hm => (nomatch hm), ?_⟩
                                            have hspEq : ∀ (im : Nayutar.Netpol.IntraTenantMode), intraToEnum im = iStr →
                                                encodeNetpolSpec ({ intraTenant := im, rules := [] } : NetpolSpecIR) = stripFieldWhen "rules" isEmptyValue csf := by
                                              intro im him
                                              have hcsfS : fieldsSorted csf := insertFieldIfAbsent_sorted (updateFieldValue_sorted hsfT.1)
                                              apply fieldsSorted_ext (encodeNetpolSpec ({ intraTenant := im, rules := [] } : NetpolSpecIR)) (stripFieldWhen "rules" isEmptyValue csf) ⟨trivial, trivial⟩ (stripFieldWhen_sorted hcsfS)
                                              intro q
                                              by_cases hq1 : q = "intraTenant"
                                              · subst hq1
                                                rw [stripFieldWhen_get_ne (by decide), hintraG]
                                                simp [encodeNetpolSpec, Nayutar.Envelope.optField, Fields.get, him]
                                              · by_cases hq2 : q = "rules"
                                                · subst hq2
                                                  rw [stripFieldWhen_get_self "rules" isEmptyValue (fieldsSorted_keysDistinct hcsfS), hcsf_rules, hrg]
                                                  simp [encodeNetpolSpec, Nayutar.Envelope.optField, Fields.get]
                                                · rw [stripFieldWhen_get_ne hq2]
                                                  unfold csf completeNetpolSpecFields; dsimp only
                                                  rw [insertFieldIfAbsent_get_ne hq1, updateFieldValue_get_ne hq2,
                                                    fieldsKeysAllowed_get_none ["intraTenant", "rules"] q
                                                      (by simp [hq1, hq2]) sf hsAllow]
                                                  simp [encodeNetpolSpec, Nayutar.Envelope.optField, Fields.get, Ne.symm hq1]
                                            rw [hspEq _ hintraEnum]
                                            have hcsfT := completeNetpolSpecFields_treeSorted hsfT.1 hsfT.2
                                            exact value_eqv_refl _ (valUnique_of_sorted _ ⟨stripFieldWhen_sorted hcsfT.1, stripFieldWhen_treeSorted hcsfT.2⟩)
                                          | some rv =>
                                            rw [hrg] at hnsDec hrulesOk
                                            cases rv with
                                            | record rfs =>
                                              cases rfs with
                                              | nil =>
                                                simp only [Option.map_some, completeNetpolRulesFields, Except.ok.injEq, Prod.mk.injEq] at hnsDec
                                                rcases hnsDec with ⟨rfl, _⟩
                                                refine ⟨rfl, by dsimp only; decide, fun _ hm => (nomatch hm), ?_⟩
                                                have hspEq : ∀ (im : Nayutar.Netpol.IntraTenantMode), intraToEnum im = iStr →
                                                    encodeNetpolSpec ({ intraTenant := im, rules := [] } : NetpolSpecIR) = stripFieldWhen "rules" isEmptyValue csf := by
                                                  intro im him
                                                  have hcsfS : fieldsSorted csf := insertFieldIfAbsent_sorted (updateFieldValue_sorted hsfT.1)
                                                  apply fieldsSorted_ext (encodeNetpolSpec ({ intraTenant := im, rules := [] } : NetpolSpecIR)) (stripFieldWhen "rules" isEmptyValue csf) ⟨trivial, trivial⟩ (stripFieldWhen_sorted hcsfS)
                                                  intro q
                                                  by_cases hq1 : q = "intraTenant"
                                                  · subst hq1
                                                    rw [stripFieldWhen_get_ne (by decide), hintraG]
                                                    simp [encodeNetpolSpec, Nayutar.Envelope.optField, Fields.get, him]
                                                  · by_cases hq2 : q = "rules"
                                                    · subst hq2
                                                      rw [stripFieldWhen_get_self "rules" isEmptyValue (fieldsSorted_keysDistinct hcsfS), hcsf_rules, hrg]
                                                      simp [encodeNetpolSpec, Nayutar.Envelope.optField, Fields.get, completeNetpolRulesFields, isEmptyValue]
                                                    · rw [stripFieldWhen_get_ne hq2]
                                                      unfold csf completeNetpolSpecFields; dsimp only
                                                      rw [insertFieldIfAbsent_get_ne hq1, updateFieldValue_get_ne hq2,
                                                        fieldsKeysAllowed_get_none ["intraTenant", "rules"] q
                                                          (by simp [hq1, hq2]) sf hsAllow]
                                                      simp [encodeNetpolSpec, Nayutar.Envelope.optField, Fields.get, Ne.symm hq1]
                                                rw [hspEq _ hintraEnum]
                                                have hcsfT := completeNetpolSpecFields_treeSorted hsfT.1 hsfT.2
                                                exact value_eqv_refl _ (valUnique_of_sorted _ ⟨stripFieldWhen_sorted hcsfT.1, stripFieldWhen_treeSorted hcsfT.2⟩)
                                              | cons rk0 rv0 rrest =>
                                                simp only [Option.map_some] at hnsDec
                                                let rfs0 := Fields.cons rk0 rv0 rrest
                                                let crfs := completeNetpolRulesFields rfs0
                                                rw [show Fields.cons rk0 rv0 rrest = rfs0 from rfl] at hnsDec
                                                rw [show completeNetpolRulesFields rfs0 = crfs from rfl] at hnsDec
                                                have hrfsT : valTreeSorted (.record rfs0) := fldsTreeSorted_get hsfT.2 hrg
                                                have hcrfsProps := completeNetpolRulesFields_props hrfsT.1 hrfsT.2
                                                have hcrfsNe : crfs ≠ .nil := by
                                                  cases rv0 <;> simp [crfs, rfs0, completeNetpolRulesFields]
                                                cases hc : crfs with
                                                | nil => exact absurd hc hcrfsNe
                                                | cons ck0 cv0 crest =>
                                                  rw [hc] at hnsDec; dsimp only at hnsDec; rw [← hc] at hnsDec
                                                  cases hent : Nayutar.OrderedSet.entries crfs with
                                                | error _ => rw [hent] at hnsDec; cases hnsDec
                                                | ok es =>
                                                  rw [hent] at hnsDec
                                                  simp only [bind, Except.bind] at hnsDec
                                                  cases hdr : decodeCompletedNetpolRules es with
                                                  | error _ => rw [hdr] at hnsDec; cases hnsDec
                                                  | ok rPair =>
                                                    rw [hdr] at hnsDec; rcases rPair with ⟨rules, uRules⟩
                                                    simp only [Except.ok.injEq, Prod.mk.injEq, Bool.or_eq_false_iff,
                                                      Bool.not_eq_false', Bool.and_eq_true] at hnsDec
                                                    rcases hnsDec with ⟨rfl, rfl, hordCan, hruleCan⟩
                                                    obtain ⟨hlenEq, hruleGet⟩ := decodeCompletedNetpolRules_props hdr
                                                    obtain ⟨_, _, hstrict⟩ := Nayutar.OrderedSet.entries_strictly_sorted crfs es hent
                                                    obtain ⟨hesLen, hesSound⟩ := Nayutar.OrderedSet.entries_complete_and_sound crfs es hent
                                                    have hbound : Nayutar.OrderedSet.step * Int.ofNat rules.length ≤ Nayutar.OrderedSet.maxInt64 := by
                                                      rw [hlenEq]
                                                      cases hes : es with
                                                      | nil => decide
                                                      | cons _ _ =>
                                                        have hne0 : 0 < es.length := by rw [hes]; simp
                                                        have hlastLt : es.length - 1 < es.length := by omega
                                                        have hlastMem : es[es.length - 1]'hlastLt ∈ es := List.getElem_mem _
                                                        have hin := (hstrict _ hlastMem).2
                                                        unfold Nayutar.OrderedSet.inInt64 at hin
                                                        simp only [decide_eq_true_eq] at hin
                                                        have hordLast := canonicalNetpolOrdersAux_getElem hordCan (es.length - 1) hlastLt
                                                        have hadd : Int.ofNat (0 + (es.length - 1)) + 1 = Int.ofNat es.length := by
                                                          simp only [Int.ofNat_eq_natCast]; omega
                                                        rw [hadd] at hordLast
                                                        rw [← hes, ← hordLast]; exact hin.2
                                                    have hrulesValidAndCanon :
                                                        ∀ (i : Nat) (hi : i < es.length) (hr : i < rules.length),
                                                          ValidNetpolRule (rules[i]'hr) ∧
                                                          ∃ rec, rfs0.get (es[i]'hi).key = some (.record rec) ∧
                                                            canonFields (.cons Nayutar.OrderedSet.orderField
                                                              (.int (Nayutar.OrderedSet.step * (Int.ofNat i + 1)))
                                                              (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields (rules[i]'hr)) "name")) =
                                                            completeNetpolRuleFields rec := by
                                                      intro i hi hr
                                                      have heMem : es[i]'hi ∈ es := List.getElem_mem _
                                                      obtain ⟨crec, hcrecG, hcrecOrd, hcrecVal⟩ := hesSound (es[i]'hi) heMem
                                                      rw [hcrfsProps.2.2] at hcrecG
                                                      cases horgG : rfs0.get (es[i]'hi).key with
                                                      | none => rw [horgG] at hcrecG; cases hcrecG
                                                      | some ov =>
                                                        obtain ⟨hrkOk, rec, rfl, hrecOk⟩ := netpolRulesSchemaOkAux_get hrulesOk horgG
                                                        rw [horgG] at hcrecG
                                                        simp only [Option.map_some, Option.some.injEq, Value.record.injEq] at hcrecG
                                                        subst hcrecG
                                                        have hrecT : valTreeSorted (.record rec) := fldsTreeSorted_get hrfsT.2 horgG
                                                        have hrecOrd : rec.get Nayutar.OrderedSet.orderField = some (.int (es[i]'hi).order) := by
                                                          unfold completeNetpolRuleFields at hcrecOrd
                                                          rw [insertFieldIfAbsent_get_ne (by decide)] at hcrecOrd
                                                          exact hcrecOrd
                                                        have hdecI := (hruleGet i hi hr).2
                                                        rw [hcrecVal] at hdecI
                                                        obtain ⟨hvrI, _, hcanI⟩ :=
                                                          decodeCompletedNetpolRule_valid_and_canon hrecT.1 hrecT.2 hrecOk hrkOk hrecOrd hdecI
                                                        have hordI := canonicalNetpolOrdersAux_getElem hordCan i hi
                                                        simp only [Nat.zero_add] at hordI
                                                        rw [hordI] at hcanI
                                                        exact ⟨hvrI, rec, rfl, hcanI⟩
                                                    have hallValid : ∀ r ∈ rules, ValidNetpolRule r := by
                                                      intro r hr
                                                      obtain ⟨i, hi, rfl⟩ := List.getElem_of_mem hr
                                                      exact (hrulesValidAndCanon i (hlenEq ▸ hi) hi).1
                                                    refine ⟨hruleCan, hbound, hallValid, ?_⟩
                                                    have hneRules : rules.isEmpty = false := by
                                                      cases hrE : rules with
                                                      | nil =>
                                                        rw [hrE] at hlenEq
                                                        have h0 : es.length = 0 := hlenEq.symm
                                                        rw [hesLen] at h0
                                                        cases hc : crfs with
                                                        | nil => exact absurd hc hcrfsNe
                                                        | cons _ _ _ => rw [hc] at h0; simp [Fields.length] at h0
                                                      | cons _ _ => rfl
                                                    have hfk := fromKeyedSlice_netpolRules_ok hruleCan hbound (fun r hr => (hallValid r hr).keyOk)
                                                    let built := Nayutar.OrderedSet.buildFromItems 0 (rules.map netpolRuleToItem)
                                                    have hbuiltU : (Value.record built).unique = true := by
                                                      have hfk' : Nayutar.OrderedSet.fromItems (rules.map netpolRuleToItem) = .ok built := by
                                                        unfold Nayutar.OrderedSet.fromKeyedSlice at hfk
                                                        have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
                                                        rw [hvkf] at hfk
                                                        simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hfk
                                                        rw [extractKeyedItems_netpolRules (fun r hr => (hallValid r hr).keyOk)] at hfk
                                                        exact hfk
                                                      exact (Nayutar.OrderedSet.fromItems_entries_roundtrip _ built hfk').1
                                                    have hcanonBuilt : canonFields built = crfs := by
                                                      simp only [Value.unique, Bool.and_eq_true] at hbuiltU
                                                      obtain ⟨hbS, _, _, _, hbG⟩ := canonFields_props built hbuiltU.1 hbuiltU.2
                                                      apply fieldsSorted_ext (canonFields built) crfs hbS hcrfsProps.1
                                                      intro q
                                                      rw [hbG q]
                                                      have hmax : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
                                                      have hstep : Nayutar.OrderedSet.step = 10 := rfl
                                                      have hpow19 : (10 : Nat) ^ 19 = 10000000000000000000 := by decide
                                                      have hndItems : ((rules.map netpolRuleToItem).map Nayutar.OrderedSet.Item.key).Nodup := by
                                                        have hmap : (rules.map netpolRuleToItem).map Nayutar.OrderedSet.Item.key = rules.map NetpolRuleIR.key := by
                                                          simp [List.map_map, Function.comp, netpolRuleToItem]
                                                        have hboundN : 10 * rules.length ≤ 9223372036854775807 := by
                                                          have hb := hbound
                                                          rw [hstep, hmax] at hb
                                                          simp only [Int.ofNat_eq_natCast] at hb
                                                          omega
                                                        rw [hmap]
                                                        exact canonicalNetpolRulesAux_nodup (by omega) (by omega) hruleCan
                                                      by_cases hmem : q ∈ (rules.map netpolRuleToItem).map Nayutar.OrderedSet.Item.key
                                                      · have hmemR : q ∈ rules.map NetpolRuleIR.key := by
                                                          simpa [List.map_map, Function.comp, netpolRuleToItem] using hmem
                                                        rcases List.mem_map.mp hmemR with ⟨r, hrMem, rfl⟩
                                                        obtain ⟨i, hiR, rfl⟩ := List.getElem_of_mem hrMem
                                                        have hiE : i < es.length := hlenEq ▸ hiR
                                                        have hiIt : i < (rules.map netpolRuleToItem).length := by simp [hiR]
                                                        have hgetB := buildFromItems_get_of_getElem hndItems (idx := 0) i hiIt
                                                        simp only [List.getElem_map, netpolRuleToItem, Nat.zero_add] at hgetB
                                                        rw [hgetB]
                                                        obtain ⟨_, rec, horgG, hcanI⟩ := hrulesValidAndCanon i hiE hiR
                                                        have hkeyI := (hruleGet i hiE hiR).1
                                                        rw [hkeyI, hcrfsProps.2.2, horgG]
                                                        simpa [canonValue] using hcanI
                                                      · rw [buildFromItems_get_none_of_not_mem hmem]
                                                        simp only [Option.map_none]
                                                        -- Show crfs.get q = none since q ∉ es.map Entry.key
                                                        cases hcg : crfs.get q with
                                                        | none => rfl
                                                        | some cv =>
                                                          exfalso
                                                          have hnotInEs : ∀ e ∈ es, e.key ≠ q := by
                                                            intro e he heq
                                                            obtain ⟨i, hiE, rfl⟩ := List.getElem_of_mem he
                                                            have hiR : i < rules.length := hlenEq.symm ▸ hiE
                                                            have hkeyI := (hruleGet i hiE hiR).1
                                                            apply hmem
                                                            have hmap : (rules.map netpolRuleToItem).map Nayutar.OrderedSet.Item.key = rules.map NetpolRuleIR.key := by
                                                              simp [List.map_map, Function.comp, netpolRuleToItem]
                                                            rw [hmap]
                                                            exact List.mem_map.mpr ⟨rules[i]'hiR, List.getElem_mem _, hkeyI.trans heq⟩
                                                          -- Use entries_complete_and_sound + nodup_subset_eq_length!
                                                          have hsub : ∀ z ∈ es.map Nayutar.OrderedSet.Entry.key, z ∈ fieldsKeys crfs := by
                                                            intro z hz
                                                            rcases List.mem_map.mp hz with ⟨e, he, rfl⟩
                                                            obtain ⟨rec, hrg', _, _⟩ := hesSound e he
                                                            exact (mem_fieldsKeys_iff crfs e.key).mpr (by simp [hrg'])
                                                          have hndEs : (es.map Nayutar.OrderedSet.Entry.key).Nodup := by
                                                            have hpwAux : ∀ {xs : List Nayutar.OrderedSet.Entry},
                                                                xs.Pairwise (fun a b => a.key ≠ b.key) →
                                                                (xs.map Nayutar.OrderedSet.Entry.key).Nodup := by
                                                              intro xs hpw
                                                              induction xs with
                                                              | nil => exact List.Pairwise.nil
                                                              | cons e0 et ihe =>
                                                                simp only [List.pairwise_cons] at hpw
                                                                simp only [List.map_cons, List.nodup_cons]
                                                                refine ⟨?_, ihe hpw.2⟩
                                                                intro hm
                                                                rcases List.mem_map.mp hm with ⟨e1, he1, heq⟩
                                                                exact hpw.1 e1 he1 heq.symm
                                                            exact hpwAux (Nayutar.OrderedSet.entries_strictly_sorted crfs es hent).2.1
                                                          have hqInCrfs : q ∈ fieldsKeys crfs :=
                                                            (mem_fieldsKeys_iff crfs q).mpr (by simp [hcg])
                                                          have hqInEs := nodup_subset_eq_length
                                                            (es.map Nayutar.OrderedSet.Entry.key) (fieldsKeys crfs)
                                                            hndEs (nodup_fieldsKeys crfs (fieldsSorted_keysDistinct hcrfsProps.1))
                                                            (by rw [List.length_map, fieldsKeys_length, hesLen]) hsub q hqInCrfs
                                                          rcases List.mem_map.mp hqInEs with ⟨e, he, heq⟩
                                                          exact hnotInEs e he heq
                                                    -- Now prove Value.eqv (.record (encodeNetpolSpec ns)) (.record (stripFieldWhen "rules" isEmptyValue csf)) = true!
                                                    have hcsfS : fieldsSorted csf := insertFieldIfAbsent_sorted (updateFieldValue_sorted hsfT.1)
                                                    have hstripEq : stripFieldWhen "rules" isEmptyValue csf =
                                                        .cons "intraTenant" (.enum iStr) (.cons "rules" (.record crfs) .nil) := by
                                                      apply fieldsSorted_ext (stripFieldWhen "rules" isEmptyValue csf)
                                                        (.cons "intraTenant" (.enum iStr) (.cons "rules" (.record crfs) .nil))
                                                        (stripFieldWhen_sorted hcsfS) ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩
                                                      intro q
                                                      by_cases hq1 : q = "intraTenant"
                                                      · subst hq1
                                                        rw [stripFieldWhen_get_ne (by decide), hintraG]; simp [Fields.get]
                                                      · by_cases hq2 : q = "rules"
                                                        · subst hq2
                                                          rw [stripFieldWhen_get_self "rules" isEmptyValue (fieldsSorted_keysDistinct hcsfS), hcsf_rules, hrg]
                                                          cases hc : crfs with
                                                          | nil => exact absurd hc hcrfsNe
                                                          | cons _ _ _ =>
                                                            simp only [Option.map_some]
                                                            rw [show completeNetpolRulesFields (.cons rk0 rv0 rrest) = crfs from rfl, hc]
                                                            simp [isEmptyValue, Fields.get]
                                                        · rw [stripFieldWhen_get_ne hq2]
                                                          unfold csf completeNetpolSpecFields; dsimp only
                                                          rw [insertFieldIfAbsent_get_ne hq1, updateFieldValue_get_ne hq2,
                                                            fieldsKeysAllowed_get_none ["intraTenant", "rules"] q
                                                              (by simp [hq1, hq2]) sf hsAllow]
                                                          simp [Fields.get, Ne.symm hq1, Ne.symm hq2]
                                                    rw [hstripEq]
                                                    unfold encodeNetpolSpec
                                                    simp only [hneRules, Bool.false_eq_true, ite_false, hfk, Nayutar.Envelope.optField, hintraEnum]
                                                    have hbuiltEqv : Value.eqv (.record built) (.record crfs) = true := by
                                                      simpa only [canonValue, hcanonBuilt] using value_eqv_canon_right (.record built) hbuiltU
                                                    simp only [Value.eqv, Bool.and_eq_true, beq_iff_eq] at hbuiltEqv
                                                    simp [Value.eqv, Fields.within, Fields.get, Fields.length]
                                                    exact hbuiltEqv
                                            | _ => simp at hrulesOk
                                        obtain ⟨hcanR, hboundR, hallV, hspEqv⟩ := hnsProps
                                        refine ⟨⟨hvm, rfl, hcanR, hboundR, hallV⟩, ?_⟩
                                        -- Combine meta equality and spec Value.eqv!
                                        rw [hcompEq]
                                        unfold encodeEnvelope stripEmptyContainers stripStatusEmpty; dsimp only
                                        let topC := updateFieldValue "spec" (fun sv => match sv with | .record sf' => .record (completeNetpolSpecFields sf') | x => x) top
                                        let top0 := updateFieldValue "meta" (fun mv => match mv with | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf) | x => x) topC
                                        let top1 := updateFieldValue "spec" (fun sv => match sv with | .record sf' => .record (stripFieldWhen "rules" isEmptyValue sf') | x => x) top0
                                        let top2 := updateFieldValue "status" (fun stv => match stv with | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf)) | x => x) top1
                                        have htop2S : fieldsSorted top2 :=
                                          updateFieldValue_sorted (updateFieldValue_sorted (updateFieldValue_sorted (updateFieldValue_sorted hsorted.1)))
                                        have hcompTopEq : stripFieldWhen "status" isEmptyValue top2 =
                                            .cons "meta" (.record (encodeEnvelopeMeta (extractEnvelopeMeta .networkpolicy m)))
                                              (.cons "spec" (.record (stripFieldWhen "rules" isEmptyValue csf)) .nil) := by
                                          apply fieldsSorted_ext (stripFieldWhen "status" isEmptyValue top2)
                                            (.cons "meta" (.record (encodeEnvelopeMeta (extractEnvelopeMeta .networkpolicy m)))
                                              (.cons "spec" (.record (stripFieldWhen "rules" isEmptyValue csf)) .nil))
                                            (stripFieldWhen_sorted htop2S) ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩
                                          intro q
                                          by_cases hq1 : q = "meta"
                                          · subst hq1
                                            rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                              updateFieldValue_get_ne (by decide), updateFieldValue_get_self,
                                              updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm]
                                            simp [Fields.get, hencM]
                                          · by_cases hq2 : q = "spec"
                                            · subst hq2
                                              rw [stripFieldWhen_get_ne (by decide), updateFieldValue_get_ne (by decide),
                                                updateFieldValue_get_self, updateFieldValue_get_ne (by decide),
                                                updateFieldValue_get_self, hspg]
                                              simp [Fields.get, csf]
                                            · by_cases hq3 : q = "status"
                                              · subst hq3
                                                rw [stripFieldWhen_get_self "status" isEmptyValue (fieldsSorted_keysDistinct htop2S),
                                                  updateFieldValue_get_self, updateFieldValue_get_ne (by decide),
                                                  updateFieldValue_get_ne (by decide),
                                                  updateFieldValue_get_ne (by decide : "status" ≠ "spec"), hnoSt]
                                                simp [Fields.get]
                                              · rw [stripFieldWhen_get_ne hq3, updateFieldValue_get_ne hq3,
                                                  updateFieldValue_get_ne hq2, updateFieldValue_get_ne hq1,
                                                  updateFieldValue_get_ne hq2,
                                                  fieldsKeysAllowed_get_none ["meta", "spec", "status"] q
                                                    (by simp [hq1, hq2, hq3]) top htopAllow']
                                                simp [Fields.get, Ne.symm hq1, Ne.symm hq2]
                                        have htopEqGoal : ∀ (fC f0 f1 f2 : Value → Value),
                                            (∀ v, fC v = match v with | .record sf' => .record (completeNetpolSpecFields sf') | x => x) →
                                            (∀ v, f0 v = match v with | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf) | x => x) →
                                            (∀ v, f1 v = match v with | .record sf' => .record (stripFieldWhen "rules" isEmptyValue sf') | x => x) →
                                            (∀ v, f2 v = match v with | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf)) | x => x) →
                                            stripFieldWhen "status" isEmptyValue (updateFieldValue "status" f2 (updateFieldValue "spec" f1 (updateFieldValue "meta" f0 (updateFieldValue "spec" fC top)))) =
                                            stripFieldWhen "status" isEmptyValue top2 := by
                                          intro fC f0 f1 f2 hC h0 h1 h2
                                          rw [show fC = _ from funext hC, show f0 = _ from funext h0, show f1 = _ from funext h1, show f2 = _ from funext h2]
                                        rw [htopEqGoal _ _ _ _ (fun v => by cases v <;> rfl) (fun v => by cases v <;> rfl) (fun v => by cases v <;> rfl) (fun v => by cases v <;> rfl), hcompTopEq]
                                        have hmRefl : Value.eqv (.record (encodeEnvelopeMeta (extractEnvelopeMeta .networkpolicy m)))
                                            (.record (encodeEnvelopeMeta (extractEnvelopeMeta .networkpolicy m))) = true := by
                                          rw [hencM]
                                          exact value_eqv_refl _ (valUnique_of_sorted _ ⟨stripFieldWhen_sorted hmTree.1, stripFieldWhen_treeSorted hmTree.2⟩)
                                        simp only [Value.eqv, Bool.and_eq_true, beq_iff_eq] at hmRefl hspEqv
                                        simp [Value.eqv, Fields.within, Fields.get, Fields.length, hmRefl.2, hspEqv.1, hspEqv.2]
                                | _ => rw [hspg] at hvks; simp [specSchemaStructOk] at hvks
        | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
          rw [hm] at hdec; cases hdec



end Nayutar.K8sMap.Proof
