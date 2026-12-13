import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.DecodeKrmValidParts

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem decodeKRM_validIR {mode : Mode} {krm : KrmValue} {tenant : String}
    {ir : EnvelopeIR} {dropped : List String}
    (hsorted : krmTreeSorted krm)
    (hdec : decodeKRM mode krm = .ok (tenant, ir, dropped))
    (hvs : validateKindSchema ir.envMeta.kind (encodeEnvelope ir) = .ok ())
    (hnoOwner : hasUnitOwner (encodeEnvelope ir) = false)
    (hnoLong : hasLongWorkloadName (encodeEnvelope ir) = false) :
    Nayutar.Netpol.isValidTenantName tenant = true ∧ ValidIR ir := by
  cases krm with
  | null | bool _ | int _ | str _ | arr _ => unfold decodeKRM at hdec; cases hdec
  | obj top =>
    unfold decodeKRM at hdec
    simp only [bind, Except.bind] at hdec
    cases hav : top.get "apiVersion" with
    | none => rw [hav] at hdec; cases hdec
    | some avv =>
      cases avv with
      | str apiVer =>
        cases hkd : top.get "kind" with
        | none => rw [hav, hkd] at hdec; cases hdec
        | some kdv =>
          cases kdv with
          | str kindStr =>
            rw [hav, hkd] at hdec; dsimp only at hdec
            cases hrk : lookupKrmKind apiVer kindStr with
            | none => rw [hrk] at hdec; cases hdec
            | some rKind =>
              rw [hrk] at hdec; dsimp only at hdec
              cases hmt : top.get "metadata" with
              | none => rw [hmt] at hdec; cases hdec
              | some mv =>
                cases mv with
                | obj metaObj =>
                  rw [hmt] at hdec; dsimp only at hdec
                  cases hmd : decodeKrmMetadata mode rKind metaObj with
                  | error _ => rw [hmd] at hdec; cases hdec
                  | ok mp =>
                    rw [hmd] at hdec; rcases mp with ⟨ten, envMeta, owner, dMeta⟩; dsimp only at hdec
                    have hmtT := krmFldsTreeSorted_get hsorted.2 hmt
                    obtain ⟨htenV, hmkEq, hmetaV⟩ := decodeKrmMetadata_valid hmtT.1 hmtT.2 hmd
                    cases hdt : checkExtraKrmFields mode "" _ top with
                    | error _ => rw [hdt] at hdec; cases hdec
                    | ok dTop =>
                      rw [hdt] at hdec; dsimp only at hdec
                      cases rKind with
                      | workload =>
                        cases hsp : top.get "spec" with
                        | none => rw [hsp] at hdec; cases hdec
                        | some sv =>
                          cases sv with
                          | obj specObj =>
                            rw [hsp] at hdec; dsimp only at hdec
                            cases hws : decodeKrmReplicaSetSpec mode ten envMeta.name specObj with
                            | error _ => rw [hws] at hdec; cases hdec
                            | ok wsp =>
                              rw [hws] at hdec; rcases wsp with ⟨ws, dSpec⟩; dsimp only at hdec
                              cases hst : decKrmOptWlStatus mode (top.get "status") with
                              | error _ => rw [hst] at hdec; cases hdec
                              | ok stp =>
                                rw [hst] at hdec; rcases stp with ⟨st, dSt⟩; cases hdec
                                -- Extract replicas ≤ maxReplicas from hvs and name len ≤ 63 from hnoLong
                                have hrepMax : 0 ≤ ws.replicas ∧ ws.replicas ≤ maxReplicas := by
                                  rw [hmkEq] at hvs
                                  unfold encodeEnvelope validateKindSchema at hvs
                                  dsimp only at hvs
                                  simp only [Fields.get, (by decide : "meta" ≠ "spec"), ite_false, ite_true] at hvs
                                  cases hspOk : specSchemaStructOk .workload (some (.record (encodeWorkloadSpec ws))) with
                                  | false => rw [hspOk] at hvs; simp at hvs
                                  | true =>
                                    unfold encodeWorkloadSpec specSchemaStructOk at hspOk
                                    simp only [Bool.and_eq_true] at hspOk
                                    have hreq := hspOk.1.1.2
                                    cases hre : ws.refs <;>
                                      (simp [hre, Nayutar.Envelope.optField, Fields.get, reqIntRangeOk, decide_eq_true_eq] at hreq;
                                       exact hreq)
                                have hwlLen : utf8ByteLen envMeta.name ≤ krmLabelValueMaxLength := by
                                  unfold hasLongWorkloadName encodeEnvelope at hnoLong
                                  have hOptG : ∀ (q k : String) (o : Option Value) (rest : Fields),
                                      (Nayutar.Envelope.optField k o rest).get q =
                                        if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
                                    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
                                  have hk1 : (encodeEnvelopeMeta envMeta).get "kind" = some (.str "workload") := by
                                    unfold encodeEnvelopeMeta; rw [hmkEq]
                                    rw [hOptG, ite_neg' (by decide), hOptG, ite_neg' (by decide)]; simp [Fields.get, kindName]
                                  have hn1 : (encodeEnvelopeMeta envMeta).get "name" = some (.str envMeta.name) := by
                                    unfold encodeEnvelopeMeta; rw [hmkEq]
                                    rw [hOptG, ite_neg' (by decide), hOptG, ite_neg' (by decide)]
                                    simp only [Fields.get]
                                    rw [hOptG, ite_neg' (by decide)]; simp [Fields.get]
                                  simp [Value.at, Fields.get, hk1, hn1, decide_eq_false_iff_not] at hnoLong
                                  omega
                                -- Extract ws validity from decodeKrmReplicaSetSpec
                                have hwsV : ValidWorkloadSpec ws := by
                                  unfold decodeKrmReplicaSetSpec at hws
                                  simp only [bind, Except.bind] at hws
                                  have hFromD3 : ∀ (rep : Int) (d0 d1 dSel : List String) (tmplObj : KrmFields) (d2 d3 : List String),
                                      ((do
                                        let podSpecObj : KrmFields ←
                                          match tmplObj.get "spec" with
                                          | some (.obj ps) => Except.ok ps
                                          | _ => Except.error Error.malformed
                                        let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                                        if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                                          Except.error Error.refTarget
                                        else
                                          Except.ok ({ replicas := rep, template := tmpl, refs := refList }, d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) :
                                        Except Error (WorkloadSpecIR × List String)) = .ok (ws, dSpec) →
                                      ValidWorkloadSpec ws := by
                                    intro rep d0 d1 dSel tmplObj d2 d3 h3
                                    simp only [bind, Except.bind] at h3
                                    cases hps : tmplObj.get "spec" with
                                    | none => rw [hps] at h3; cases h3
                                    | some psv =>
                                      cases psv with
                                      | obj podSpecObj =>
                                        rw [hps] at h3; dsimp only at h3
                                        cases hpod : decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj with
                                        | error _ => rw [hpod] at h3; cases h3
                                        | ok pod4 =>
                                          rw [hpod] at h3; rcases pod4 with ⟨tmpl, refList, plac, d4⟩; dsimp only at h3
                                          split at h3; · cases h3
                                          rename_i hcnt; cases h3
                                          obtain ⟨htV, hra, hrV, hmulti, _⟩ := decodeKrmPodSpec_valid hpod
                                          exact ⟨hrepMax, htV, hra rfl, hrV, hmulti, by simpa using hcnt⟩
                                      | null | bool _ | int _ | str _ | arr _ => rw [hps] at h3; cases h3
                                  have hFromSel : ∀ (rep : Int) (d0 d1 dSel : List String),
                                      ((do
                                        let tmplObj : KrmFields ←
                                          match specObj.get "template" with
                                          | some (.obj tObj) => Except.ok tObj
                                          | _ => Except.error Error.malformed
                                        let d2 ← checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj
                                        let d3 : List String ←
                                          match tmplObj.get "metadata" with
                                          | none =>
                                            match mode with
                                            | .strict => Except.error Error.unsupportedFeature
                                            | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                          | some (.obj tmObj) => do
                                            let dtns : List String ←
                                              match tmObj.get "namespace" with
                                              | none => Except.ok []
                                              | some (.str tns) =>
                                                if tns != tenant then Except.error Error.tenantBoundary
                                                else
                                                  match mode with
                                                  | .strict => Except.error Error.unsupportedFeature
                                                  | .oracleProject => Except.ok ["spec.template.metadata.namespace"]
                                              | some _ => Except.error Error.tenantBoundary
                                            let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
                                            let dtl : List String ←
                                              match tmObj.get "labels" with
                                              | none =>
                                                match mode with
                                                | .strict => Except.error Error.unsupportedFeature
                                                | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                              | some (.obj tlObj) => do
                                                let _ ← decodeKrmLabels tlObj
                                                if !isCanonicalWorkloadLabels tlObj envMeta.name then
                                                  match mode with
                                                  | .strict => Except.error Error.unsupportedFeature
                                                  | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                else Except.ok []
                                              | some _ => Except.error Error.malformed
                                            Except.ok (dtns ++ dtm ++ dtl)
                                          | some _ => Except.error Error.malformed
                                        let podSpecObj : KrmFields ←
                                          match tmplObj.get "spec" with
                                          | some (.obj ps) => Except.ok ps
                                          | _ => Except.error Error.malformed
                                        let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                                        if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                                          Except.error Error.refTarget
                                        else
                                          Except.ok ({ replicas := rep, template := tmpl, refs := refList }, d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) :
                                        Except Error (WorkloadSpecIR × List String)) = .ok (ws, dSpec) →
                                      ValidWorkloadSpec ws := by
                                    intro rep d0 d1 dSel hs
                                    simp only [bind, Except.bind] at hs
                                    cases htm : specObj.get "template" with
                                    | none => rw [htm] at hs; cases hs
                                    | some tv =>
                                      cases tv with
                                      | obj tmplObj =>
                                        rw [htm] at hs; dsimp only at hs
                                        cases hx2 : checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj with
                                        | error _ => rw [hx2] at hs; cases hs
                                        | ok d2 =>
                                          rw [hx2] at hs; dsimp only at hs
                                          cases htmM : tmplObj.get "metadata" with
                                          | none =>
                                            rw [htmM] at hs; dsimp only at hs
                                            cases mode with
                                            | strict => cases hs
                                            | oracleProject => exact hFromD3 rep d0 d1 dSel tmplObj d2 ["spec.template.metadata.labels"] hs
                                          | some tmv =>
                                            cases tmv with
                                            | obj tmObj =>
                                              rw [htmM] at hs; dsimp only at hs
                                              have hAfterTns : ∀ (dtns : List String),
                                                  ((do
                                                    let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
                                                    let dtl : List String ←
                                                      match tmObj.get "labels" with
                                                      | none =>
                                                        match mode with
                                                        | .strict => Except.error Error.unsupportedFeature
                                                        | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                      | some (.obj tlObj) => do
                                                        let _ ← decodeKrmLabels tlObj
                                                        if !isCanonicalWorkloadLabels tlObj envMeta.name then
                                                          match mode with
                                                          | .strict => Except.error Error.unsupportedFeature
                                                          | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                        else Except.ok []
                                                      | some _ => Except.error Error.malformed
                                                    let podSpecObj : KrmFields ←
                                                      match tmplObj.get "spec" with
                                                      | some (.obj ps) => Except.ok ps
                                                      | _ => Except.error Error.malformed
                                                    let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                                                    if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                                                      Except.error Error.refTarget
                                                    else
                                                      Except.ok ({ replicas := rep, template := tmpl, refs := refList }, d0 ++ d1 ++ dSel ++ d2 ++ (dtns ++ dtm ++ dtl) ++ d4)) :
                                                    Except Error (WorkloadSpecIR × List String)) = .ok (ws, dSpec) →
                                                  ValidWorkloadSpec ws := by
                                                intro dtns ht
                                                simp only [bind, Except.bind] at ht
                                                cases hxm : checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj with
                                                | error _ => rw [hxm] at ht; cases ht
                                                | ok dtm =>
                                                  rw [hxm] at ht; dsimp only at ht
                                                  cases htl : tmObj.get "labels" with
                                                  | none =>
                                                    rw [htl] at ht; dsimp only at ht
                                                    cases mode with
                                                    | strict => cases ht
                                                    | oracleProject => exact hFromD3 rep d0 d1 dSel tmplObj d2 (dtns ++ dtm ++ ["spec.template.metadata.labels"]) ht
                                                  | some tlv =>
                                                    cases tlv with
                                                    | obj tlObj =>
                                                      rw [htl] at ht; dsimp only at ht
                                                      cases hdl2 : decodeKrmLabels tlObj with
                                                      | error _ => rw [hdl2] at ht; cases ht
                                                      | ok _ =>
                                                        rw [hdl2] at ht; dsimp only at ht
                                                        cases hcl : isCanonicalWorkloadLabels tlObj envMeta.name with
                                                        | true =>
                                                          rw [hcl] at ht; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at ht
                                                          exact hFromD3 rep d0 d1 dSel tmplObj d2 (dtns ++ dtm ++ []) ht
                                                        | false =>
                                                          rw [hcl] at ht; simp only [Bool.not_false, ite_true] at ht
                                                          cases mode with
                                                          | strict => cases ht
                                                          | oracleProject => exact hFromD3 rep d0 d1 dSel tmplObj d2 (dtns ++ dtm ++ ["spec.template.metadata.labels"]) ht
                                                    | null | bool _ | int _ | str _ | arr _ => rw [htl] at ht; cases ht
                                              cases htns : tmObj.get "namespace" with
                                              | none => rw [htns] at hs; dsimp only at hs; exact hAfterTns [] hs
                                              | some nsv =>
                                                cases nsv with
                                                | str tns =>
                                                  rw [htns] at hs; dsimp only at hs
                                                  cases hneq : (tns != tenant) with
                                                  | true => rw [hneq] at hs; cases hs
                                                  | false =>
                                                    rw [hneq] at hs; simp only [Bool.false_eq_true, ite_false] at hs
                                                    cases mode with
                                                    | strict => cases hs
                                                    | oracleProject => exact hAfterTns ["spec.template.metadata.namespace"] hs
                                                | null | bool _ | int _ | arr _ | obj _ => rw [htns] at hs; cases hs
                                            | null | bool _ | int _ | str _ | arr _ => rw [htmM] at hs; cases hs
                                      | null | bool _ | int _ | str _ | arr _ => rw [htm] at hs; cases hs
                                  cases hr : specObj.get "replicas" with
                                  | none => rw [hr] at hws; cases hws
                                  | some rv =>
                                    cases rv with
                                    | int rep =>
                                      rw [hr] at hws; dsimp only at hws
                                      cases hrng : decide (0 ≤ rep ∧ rep ≤ Nayutar.OrderedSet.maxInt64) with
                                      | false => rw [hrng] at hws; cases hws
                                      | true =>
                                        rw [hrng] at hws; simp only [ite_true] at hws
                                        cases hx0 : checkExtraKrmFields mode "spec" ["replicas", "selector", "template"] specObj with
                                        | error _ => rw [hx0] at hws; cases hws
                                        | ok d0 =>
                                          rw [hx0] at hws; dsimp only at hws
                                          cases hsel : specObj.get "selector" with
                                          | none => rw [hsel] at hws; cases hws
                                          | some slv =>
                                            cases slv with
                                            | obj selObj =>
                                              rw [hsel] at hws; dsimp only at hws
                                              have hAfterMeMl : ∀ (meLen : Nat) (mlOpt : Option KrmFields) (mlLen : Nat),
                                                  (if (mlLen == 0 && meLen == 0) = true then Except.error Error.malformed
                                                   else ((do
                                                     let d1 ← checkExtraKrmFields mode "spec.selector" ["matchLabels"] selObj
                                                     let dSel : List String ←
                                                       match mlOpt with
                                                       | some mlObj =>
                                                         if isCanonicalWorkloadLabels mlObj envMeta.name then Except.ok []
                                                         else
                                                           match mode with
                                                           | .strict => Except.error Error.unsupportedFeature
                                                           | .oracleProject => Except.ok ["spec.selector.matchLabels"]
                                                       | none =>
                                                         match mode with
                                                         | .strict => Except.error Error.unsupportedFeature
                                                         | .oracleProject => Except.ok ["spec.selector.matchLabels"]
                                                     let tmplObj : KrmFields ←
                                                       match specObj.get "template" with
                                                       | some (.obj tObj) => Except.ok tObj
                                                       | _ => Except.error Error.malformed
                                                     let d2 ← checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj
                                                     let d3 : List String ←
                                                       match tmplObj.get "metadata" with
                                                       | none =>
                                                         match mode with
                                                         | .strict => Except.error Error.unsupportedFeature
                                                         | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                       | some (.obj tmObj) => do
                                                         let dtns : List String ←
                                                           match tmObj.get "namespace" with
                                                           | none => Except.ok []
                                                           | some (.str tns) =>
                                                             if tns != tenant then Except.error Error.tenantBoundary
                                                             else
                                                               match mode with
                                                               | .strict => Except.error Error.unsupportedFeature
                                                               | .oracleProject => Except.ok ["spec.template.metadata.namespace"]
                                                           | some _ => Except.error Error.tenantBoundary
                                                         let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
                                                         let dtl : List String ←
                                                           match tmObj.get "labels" with
                                                           | none =>
                                                             match mode with
                                                             | .strict => Except.error Error.unsupportedFeature
                                                             | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                           | some (.obj tlObj) => do
                                                             let _ ← decodeKrmLabels tlObj
                                                             if !isCanonicalWorkloadLabels tlObj envMeta.name then
                                                               match mode with
                                                               | .strict => Except.error Error.unsupportedFeature
                                                               | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                             else Except.ok []
                                                           | some _ => Except.error Error.malformed
                                                         Except.ok (dtns ++ dtm ++ dtl)
                                                       | some _ => Except.error Error.malformed
                                                     let podSpecObj : KrmFields ←
                                                       match tmplObj.get "spec" with
                                                       | some (.obj ps) => Except.ok ps
                                                       | _ => Except.error Error.malformed
                                                     let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                                                     if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                                                       Except.error Error.refTarget
                                                     else
                                                       Except.ok ({ replicas := rep, template := tmpl, refs := refList }, d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) :
                                                     Except Error (WorkloadSpecIR × List String))) = .ok (ws, dSpec) →
                                                  ValidWorkloadSpec ws := by
                                                intro meLen mlOpt mlLen hm
                                                cases hz : (mlLen == 0 && meLen == 0) with
                                                | true => rw [hz] at hm; cases hm
                                                | false =>
                                                  rw [hz] at hm; simp only [Bool.false_eq_true, ite_false, bind, Except.bind] at hm
                                                  cases hx1 : checkExtraKrmFields mode "spec.selector" ["matchLabels"] selObj with
                                                  | error _ => rw [hx1] at hm; cases hm
                                                  | ok d1 =>
                                                    rw [hx1] at hm; dsimp only at hm
                                                    cases mlOpt with
                                                    | none =>
                                                      dsimp only at hm
                                                      cases mode with
                                                      | strict => cases hm
                                                      | oracleProject => exact hFromSel rep d0 d1 ["spec.selector.matchLabels"] hm
                                                    | some mlObj =>
                                                      dsimp only at hm
                                                      cases hcl : isCanonicalWorkloadLabels mlObj envMeta.name with
                                                      | true =>
                                                        rw [hcl] at hm; simp only [ite_true] at hm
                                                        exact hFromSel rep d0 d1 [] hm
                                                      | false =>
                                                        rw [hcl] at hm; simp only [Bool.false_eq_true, ite_false] at hm
                                                        cases mode with
                                                        | strict => cases hm
                                                        | oracleProject => exact hFromSel rep d0 d1 ["spec.selector.matchLabels"] hm
                                              have hAfterMe : ∀ (meLen : Nat),
                                                  ((do
                                                    let (mlOpt, mlLen) : Option KrmFields × Nat ←
                                                      match selObj.get "matchLabels" with
                                                      | none => Except.ok (none, 0)
                                                      | some (.obj mlObj) => do
                                                        let _ ← decodeKrmLabels mlObj
                                                        Except.ok (some mlObj, mlObj.length)
                                                      | some _ => Except.error Error.malformed
                                                    if mlLen == 0 && meLen == 0 then Except.error Error.malformed
                                                    else do
                                                      let d1 ← checkExtraKrmFields mode "spec.selector" ["matchLabels"] selObj
                                                      let dSel : List String ←
                                                        match mlOpt with
                                                        | some mlObj =>
                                                          if isCanonicalWorkloadLabels mlObj envMeta.name then Except.ok []
                                                          else
                                                            match mode with
                                                            | .strict => Except.error Error.unsupportedFeature
                                                            | .oracleProject => Except.ok ["spec.selector.matchLabels"]
                                                        | none =>
                                                          match mode with
                                                          | .strict => Except.error Error.unsupportedFeature
                                                          | .oracleProject => Except.ok ["spec.selector.matchLabels"]
                                                      let tmplObj : KrmFields ←
                                                        match specObj.get "template" with
                                                        | some (.obj tObj) => Except.ok tObj
                                                        | _ => Except.error Error.malformed
                                                      let d2 ← checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj
                                                      let d3 : List String ←
                                                        match tmplObj.get "metadata" with
                                                        | none =>
                                                          match mode with
                                                          | .strict => Except.error Error.unsupportedFeature
                                                          | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                        | some (.obj tmObj) => do
                                                          let dtns : List String ←
                                                            match tmObj.get "namespace" with
                                                            | none => Except.ok []
                                                            | some (.str tns) =>
                                                              if tns != tenant then Except.error Error.tenantBoundary
                                                              else
                                                                match mode with
                                                                | .strict => Except.error Error.unsupportedFeature
                                                                | .oracleProject => Except.ok ["spec.template.metadata.namespace"]
                                                            | some _ => Except.error Error.tenantBoundary
                                                          let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
                                                          let dtl : List String ←
                                                            match tmObj.get "labels" with
                                                            | none =>
                                                              match mode with
                                                              | .strict => Except.error Error.unsupportedFeature
                                                              | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                            | some (.obj tlObj) => do
                                                              let _ ← decodeKrmLabels tlObj
                                                              if !isCanonicalWorkloadLabels tlObj envMeta.name then
                                                                match mode with
                                                                | .strict => Except.error Error.unsupportedFeature
                                                                | .oracleProject => Except.ok ["spec.template.metadata.labels"]
                                                              else Except.ok []
                                                            | some _ => Except.error Error.malformed
                                                          Except.ok (dtns ++ dtm ++ dtl)
                                                        | some _ => Except.error Error.malformed
                                                      let podSpecObj : KrmFields ←
                                                        match tmplObj.get "spec" with
                                                        | some (.obj ps) => Except.ok ps
                                                        | _ => Except.error Error.malformed
                                                      let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                                                      if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                                                        Except.error Error.refTarget
                                                      else
                                                        Except.ok ({ replicas := rep, template := tmpl, refs := refList }, d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) :
                                                    Except Error (WorkloadSpecIR × List String)) = .ok (ws, dSpec) →
                                                  ValidWorkloadSpec ws := by
                                                intro meLen hme
                                                simp only [bind, Except.bind] at hme
                                                cases hml : selObj.get "matchLabels" with
                                                | none => rw [hml] at hme; dsimp only at hme; exact hAfterMeMl meLen none 0 hme
                                                | some mlv =>
                                                  cases mlv with
                                                  | obj mlObj =>
                                                    rw [hml] at hme; dsimp only at hme
                                                    cases hdl : decodeKrmLabels mlObj with
                                                    | error _ => rw [hdl] at hme; cases hme
                                                    | ok _ => rw [hdl] at hme; dsimp only at hme; exact hAfterMeMl meLen (some mlObj) mlObj.length hme
                                                  | null | bool _ | int _ | str _ | arr _ => rw [hml] at hme; cases hme
                                              cases hme : selObj.get "matchExpressions" with
                                              | none => rw [hme] at hws; dsimp only at hws; exact hAfterMe 0 hws
                                              | some mev =>
                                                cases mev with
                                                | arr meArr => rw [hme] at hws; dsimp only at hws; exact hAfterMe (krmArrayToList meArr).length hws
                                                | null | bool _ | int _ | str _ | obj _ => rw [hme] at hws; cases hws
                                            | null | bool _ | int _ | str _ | arr _ => rw [hsel] at hws; cases hws
                                    | null | bool _ | str _ | arr _ | obj _ => rw [hr] at hws; cases hws
                                have hstV : ∀ s, st = some s → ValidWorkloadStatus s := by
                                  intro s hsEq
                                  unfold decKrmOptWlStatus at hst
                                  generalize top.get "status" = gstw_ at hst
                                  cases gstw_ with
                                  | none => cases hst; cases hsEq
                                  | some stv =>
                                    cases stv with
                                    | obj stObj =>
                                      unfold decodeKrmReplicaSetStatus at hst
                                      simp only [bind, Except.bind] at hst
                                      cases ho : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (stObj.get "observedGeneration") with
                                      | error _ => rw [ho] at hst; cases hst
                                      | ok obs =>
                                        rw [ho] at hst; dsimp only at hst
                                        cases hc : decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (stObj.get "replicas") with
                                        | error _ => rw [hc] at hst; cases hst
                                        | ok cur =>
                                          rw [hc] at hst; dsimp only at hst
                                          cases hr : decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (stObj.get "readyReplicas") with
                                          | error _ => rw [hr] at hst; cases hst
                                          | ok rdy =>
                                            rw [hr] at hst; dsimp only at hst
                                            cases hx : checkExtraKrmFields mode "status" _ stObj with
                                            | error _ => rw [hx] at hst; cases hst
                                            | ok _ =>
                                              rw [hx] at hst; dsimp only at hst
                                              cases hcs : decKrmOptConds mode (stObj.get "conditions") with
                                              | error _ => rw [hcs] at hst; cases hst
                                              | ok csp =>
                                                rw [hcs] at hst; rcases csp with ⟨conds, _⟩; cases hst
                                                split at hsEq
                                                · rename_i hhd; cases hsEq
                                                  have hRng : ∀ lo hi v o, decKrmOptIntRange lo hi v = .ok o → ∀ n, o = some n → lo ≤ n ∧ n ≤ hi := by
                                                    intro lo hi v o h' n hn
                                                    cases v with
                                                    | none => cases h'; cases hn
                                                    | some w =>
                                                      cases w with
                                                      | int x =>
                                                        simp only [decKrmOptIntRange] at h'; split at h'
                                                        · rename_i hrng; cases h'; cases hn; exact decide_eq_true_eq.mp hrng
                                                        · cases h'
                                                      | null | bool _ | str _ | arr _ | obj _ => cases h'
                                                  exact ⟨hhd, hRng _ _ _ _ ho, decKrmOptConds_valid hcs, hRng _ _ _ _ hc, hRng _ _ _ _ hr⟩
                                                · cases hsEq
                                    | null | bool _ | int _ | str _ | arr _ => cases hst
                                exact ⟨htenV, hmetaV, hmkEq, hwlLen, hwsV, hstV⟩
                          | null | bool _ | int _ | str _ | arr _ => rw [hsp] at hdec; cases hdec
                      | unit =>
                        cases hsp : top.get "spec" with
                        | none => rw [hsp] at hdec; cases hdec
                        | some sv =>
                          cases sv with
                          | obj specObj =>
                            rw [hsp] at hdec; dsimp only at hdec
                            cases hpod : decodeKrmPodSpec mode "spec" true false specObj with
                            | error _ => rw [hpod] at hdec; cases hdec
                            | ok pod4 =>
                              rw [hpod] at hdec; rcases pod4 with ⟨tmpl, refList, plac, dSpec⟩; dsimp only at hdec
                              split at hdec; · cases hdec
                              rename_i hcnt
                              cases hst : decKrmOptUnitStatus mode (top.get "status") with
                              | error _ => rw [hst] at hdec; cases hdec
                              | ok stp =>
                                rw [hst] at hdec; rcases stp with ⟨st, dSt⟩; cases hdec
                                have hownNone : owner = none := by
                                  unfold hasUnitOwner encodeEnvelope encodeUnitSpec at hnoOwner
                                  have hOptG : ∀ (q k : String) (o : Option Value) (rest : Fields),
                                      (Nayutar.Envelope.optField k o rest).get q =
                                        if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
                                    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
                                  have hk1 : (encodeEnvelopeMeta envMeta).get "kind" = some (.str "unit") := by
                                    unfold encodeEnvelopeMeta; rw [hmkEq]
                                    rw [hOptG, ite_neg' (by decide), hOptG, ite_neg' (by decide)]; simp [Fields.get, kindName]
                                  cases ho : owner with
                                  | none => rfl
                                  | some ow =>
                                    rw [ho] at hnoOwner
                                    simp [Value.at, Fields.get, hk1, Nayutar.Envelope.optField] at hnoOwner
                                obtain ⟨htV, _, hrV, hmulti, hplV⟩ := decodeKrmPodSpec_valid hpod
                                have hcnt' : countDistinctTargets none refList ≤ Nayutar.Refs.maxTargets := by
                                  rw [hownNone] at hcnt; omega
                                have hstV : ∀ s, st = some s → ValidUnitStatus s := by
                                  intro s hsEq
                                  unfold decKrmOptUnitStatus at hst
                                  generalize top.get "status" = gstu_ at hst
                                  cases gstu_ with
                                  | none => cases hst; cases hsEq
                                  | some stv =>
                                    cases stv with
                                    | obj stObj =>
                                      unfold decodeKrmPodStatus at hst
                                      simp only [bind, Except.bind] at hst
                                      cases ho : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (stObj.get "observedGeneration") with
                                      | error _ => rw [ho] at hst; cases hst
                                      | ok obs =>
                                        rw [ho] at hst; dsimp only at hst
                                        cases hx : checkExtraKrmFields mode "status" _ stObj with
                                        | error _ => rw [hx] at hst; cases hst
                                        | ok _ =>
                                          rw [hx] at hst; dsimp only at hst
                                          cases hcs : decKrmOptConds mode (stObj.get "conditions") with
                                          | error _ => rw [hcs] at hst; cases hst
                                          | ok csp =>
                                            rw [hcs] at hst; rcases csp with ⟨conds, _⟩; dsimp only at hst
                                            cases hph : decKrmOptPhase mode (stObj.get "phase") with
                                            | error _ => rw [hph] at hst; cases hst
                                            | ok php =>
                                              rw [hph] at hst; rcases php with ⟨phase, _⟩; dsimp only at hst
                                              cases hcst : decKrmOptContainerStatuses mode phase (stObj.get "containerStatuses") with
                                              | error _ => rw [hcst] at hst; cases hst
                                              | ok cst4 =>
                                                rw [hcst] at hst; rcases cst4 with ⟨containers, rc, le, dcs⟩; cases hst
                                                split at hsEq
                                                · rename_i hhd; cases hsEq
                                                  have hRng : ∀ lo hi v o, decKrmOptIntRange lo hi v = .ok o → ∀ n, o = some n → lo ≤ n ∧ n ≤ hi := by
                                                    intro lo hi v o h' n hn
                                                    cases v with
                                                    | none => cases h'; cases hn
                                                    | some w =>
                                                      cases w with
                                                      | int x =>
                                                        simp only [decKrmOptIntRange] at h'; split at h'
                                                        · rename_i hrng; cases h'; cases hn; exact decide_eq_true_eq.mp hrng
                                                        · cases h'
                                                      | null | bool _ | str _ | arr _ | obj _ => cases h'
                                                  have hphOk : ∀ p, phase = some p → p = "pending" ∨ p = "running" ∨ p = "succeeded" ∨ p = "failed" := by
                                                    intro p hp
                                                    unfold decKrmOptPhase at hph
                                                    generalize stObj.get "phase" = gph_ at hph
                                                    cases gph_ with
                                                    | none => cases hph; cases hp
                                                    | some w =>
                                                      cases w with
                                                      | str sp =>
                                                        by_cases h1 : sp = "Pending"; · subst h1; cases hph; cases hp; exact Or.inl rfl
                                                        by_cases h2 : sp = "Running"; · subst h2; cases hph; cases hp; exact Or.inr (Or.inl rfl)
                                                        by_cases h3 : sp = "Succeeded"; · subst h3; cases hph; cases hp; exact Or.inr (Or.inr (Or.inl rfl))
                                                        by_cases h4 : sp = "Failed"; · subst h4; cases hph; cases hp; exact Or.inr (Or.inr (Or.inr rfl))
                                                        by_cases h5 : sp = "Unknown"
                                                        · subst h5; cases mode <;> simp at hph; cases hph.1; cases hp
                                                        · simp [h1, h2, h3, h4, h5] at hph
                                                      | null | bool _ | int _ | arr _ | obj _ => cases hph
                                                  have hcsOk : (∀ n, rc = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64) ∧
                                                      (∀ n, le = some n → Nayutar.OrderedSet.inInt64 n = true) ∧
                                                      ValidContainerStatuses containers ∧
                                                      ((fun cs => match cs with
                                                       | [] => rc = none ∧ le = none
                                                       | [c] => le = c.lastExitCode
                                                       | _ =>
                                                         if phase = some "succeeded" ∧ allContainersZeroExited cs = true then
                                                           le = some 0
                                                         else le = none) containers) := by
                                                    unfold decKrmOptContainerStatuses at hcst
                                                    generalize stObj.get "containerStatuses" = gcst_ at hcst
                                                    cases gcst_ with
                                                    | none =>
                                                      cases hcst
                                                      exact ⟨(fun _ hn => nomatch hn), (fun _ hn => nomatch hn),
                                                        ⟨List.Pairwise.nil, Nat.zero_le _, fun _ hm => nomatch hm⟩, ⟨rfl, rfl⟩⟩
                                                    | some w =>
                                                      cases w with
                                                      | arr ca =>
                                                        cases ca with
                                                        | nil =>
                                                          cases mode <;> simp at hcst
                                                          rcases hcst with ⟨rfl, rfl, rfl, _⟩
                                                          exact ⟨(fun _ hn => nomatch hn), (fun _ hn => nomatch hn),
                                                            ⟨List.Pairwise.nil, Nat.zero_le _, fun _ hm => nomatch hm⟩, ⟨rfl, rfl⟩⟩
                                                        | cons c0 ct =>
                                                          simp only [bind, Except.bind] at hcst
                                                          cases hp1 : parseKrmCSPass1 [] (krmArrayToList (.cons c0 ct)) with
                                                          | error _ => rw [hp1] at hcst; cases hcst
                                                          | ok parsed =>
                                                            rw [hp1] at hcst; dsimp only at hcst
                                                            split at hcst; · cases hcst
                                                            rename_i hlenLe
                                                            cases hp2 : projectKrmCSPass2 mode parsed with
                                                            | error _ => rw [hp2] at hcst; cases hcst
                                                            | ok pp2 =>
                                                              rw [hp2] at hcst; rcases pp2 with ⟨csRaw, dCS⟩; dsimp only at hcst
                                                              cases hrcR : resolveRestartCount mode parsed with
                                                              | error _ => rw [hrcR] at hcst; cases hcst
                                                              | ok prc =>
                                                                rw [hrcR] at hcst; rcases prc with ⟨rc0, dRC⟩
                                                                simp only [Except.ok.injEq, Prod.mk.injEq] at hcst
                                                                rcases hcst with ⟨hcntEq, hrcEq, hleEq, _⟩
                                                                subst hrcEq; subst hleEq
                                                                obtain ⟨hpLen, hpNd, _, hpV⟩ := parseKrmCSPass1_valid hp1
                                                                obtain ⟨h2Map, h2Len, h2V⟩ := projectKrmCSPass2_valid (fun p hp =>
                                                                  let hv := hpV p hp; ⟨hv.1, hv.2.2.1, hv.2.2.2⟩) hp2
                                                                have hrcOk := resolveRestartCount_valid (fun p hp => (hpV p hp).2.1) hrcR
                                                                have hsortPw : (sortContainerStatuses csRaw).Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true) :=
                                                                  sortContainerStatuses_pairwise (by rw [h2Map]; exact hpNd)
                                                                have hsortLen : (sortContainerStatuses csRaw).length ≤ maxContainers := by
                                                                  rw [sortContainerStatuses_length, h2Len]; omega
                                                                have hsortV : ∀ c ∈ sortContainerStatuses csRaw, ValidContainerStatus c := fun c hc =>
                                                                  h2V c ((mem_sortContainerStatuses csRaw c).mp hc)
                                                                have hne : sortContainerStatuses csRaw ≠ [] := by
                                                                  intro hnil
                                                                  have h0 : (sortContainerStatuses csRaw).length = 0 := by rw [hnil]; rfl
                                                                  rw [sortContainerStatuses_length, h2Len, hpLen] at h0
                                                                  simp [krmArrayToList] at h0
                                                                subst hcntEq
                                                                refine ⟨hrcOk, ?_, ⟨hsortPw, hsortLen, hsortV⟩, ?_⟩
                                                                · cases hcs : sortContainerStatuses csRaw with
                                                                  | nil => exact absurd hcs hne
                                                                  | cons c1 cs1 =>
                                                                    cases cs1 with
                                                                    | nil =>
                                                                      intro n hn; exact (hsortV c1 (by rw [hcs]; exact List.mem_cons_self)).lastExitOk n hn
                                                                    | cons c2 cs2 =>
                                                                      intro n hn; dsimp only at hn
                                                                      split at hn
                                                                      · cases hn; decide
                                                                      · cases hn
                                                                · cases hcs : sortContainerStatuses csRaw with
                                                                  | nil => exact absurd hcs hne
                                                                  | cons c1 cs1 =>
                                                                    cases cs1 with
                                                                    | nil => rfl
                                                                    | cons c2 cs2 =>
                                                                      dsimp only
                                                                      by_cases hcond : phase = some "succeeded" ∧ allContainersZeroExited (c1 :: c2 :: cs2) = true
                                                                      · have hb : (phase == some "succeeded" && allContainersZeroExited (c1 :: c2 :: cs2)) = true := by
                                                                          simp [hcond.1, hcond.2]
                                                                        rw [ite_eq_left hcond, hb]; rfl
                                                                      · have hb : (phase == some "succeeded" && allContainersZeroExited (c1 :: c2 :: cs2)) = false := by
                                                                          cases h1 : (phase == some "succeeded") <;> cases h2 : allContainersZeroExited (c1 :: c2 :: cs2) <;> try rfl
                                                                          exact absurd ⟨beq_iff_eq.mp h1, h2⟩ hcond
                                                                        rw [ite_eq_right hcond, hb]; rfl
                                                      | null | bool _ | int _ | str _ | obj _ => cases hcst
                                                  refine ⟨hhd, hRng _ _ _ _ ho, decKrmOptConds_valid hcs, hphOk, hcsOk.1, hcsOk.2.1, hcsOk.2.2.1, ?_⟩
                                                  dsimp only
                                                  exact hcsOk.2.2.2
                                                · cases hsEq
                                    | null | bool _ | int _ | str _ | arr _ => cases hst
                                exact ⟨htenV, hmetaV, hmkEq, ⟨hownNone, htV, hrV, hmulti, hcnt', hplV⟩, hstV⟩
                          | null | bool _ | int _ | str _ | arr _ => rw [hsp] at hdec; cases hdec
                      | secret =>
                        cases hda : decKrmOptSecretData mode (top.get "data") with
                        | error _ => rw [hda] at hdec; cases hdec
                        | ok dp =>
                          rw [hda] at hdec; rcases dp with ⟨dm, dData⟩; cases hdec
                          have hdmV : dm.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
                              ∀ p ∈ dm, isDataKey p.1 = true := by
                            cases hdg : top.get "data" with
                            | none => rw [hdg] at hda; cases hda; exact ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
                            | some dv =>
                              rw [hdg] at hda
                              cases dv with
                              | obj dObj =>
                                have hdT := krmFldsTreeSorted_get hsorted.2 hdg
                                have hv := decodeKrmSecretDataMap_valid hdT.1 hda
                                exact ⟨hv.1, hv.2.1⟩
                              | null | bool _ | int _ | str _ | arr _ => cases hda
                          exact ⟨htenV, hmetaV, hmkEq, hdmV.1, hdmV.2⟩
                      | configmap =>
                        cases hda : decKrmOptConfigMapData (top.get "data") with
                        | error _ => rw [hda] at hdec; cases hdec
                        | ok dm =>
                          rw [hda] at hdec; cases hdec
                          have hdmV : dm.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
                              ∀ p ∈ dm, isDataKey p.1 = true := by
                            cases hdg : top.get "data" with
                            | none => rw [hdg] at hda; cases hda; exact ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
                            | some dv =>
                              rw [hdg] at hda
                              cases dv with
                              | obj dObj =>
                                have hdT := krmFldsTreeSorted_get hsorted.2 hdg
                                have hv := decodeKrmKV_valid hdT.1 hda
                                exact ⟨hv.1, hv.2.1⟩
                              | null | bool _ | int _ | str _ | arr _ => cases hda
                          exact ⟨htenV, hmetaV, hmkEq, hdmV.1, hdmV.2⟩
                      | networkpolicy =>
                        cases hsp : top.get "spec" with
                        | none => rw [hsp] at hdec; cases hdec
                        | some sv =>
                          cases sv with
                          | obj specObj =>
                            rw [hsp] at hdec; dsimp only at hdec
                            cases hns : decodeKrmNetpolSpec mode specObj with
                            | error _ => rw [hns] at hdec; cases hdec
                            | ok nsp =>
                              rw [hns] at hdec; rcases nsp with ⟨ns, dSpec⟩; cases hdec
                              have hnsV : canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
                                  Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
                                  (∀ r ∈ ns.rules, ValidNetpolRule r) := by
                                unfold decodeKrmNetpolSpec at hns
                                simp only [bind, Except.bind] at hns
                                cases hx0 : checkExtraKrmFields mode "spec" _ specObj with
                                | error _ => rw [hx0] at hns; cases hns
                                | ok d0 =>
                                  rw [hx0] at hns; dsimp only at hns
                                  cases hps : specObj.get "podSelector" with
                                  | none => rw [hps] at hns; cases hns
                                  | some psv =>
                                    cases psv with
                                    | obj psObj =>
                                      cases psObj with
                                      | nil =>
                                        rw [hps] at hns; dsimp only at hns
                                        have hfinish : ∀ (ingRules egrRules : List NetpolRuleIR) (ingIntra egrIntra : Bool) (dsOut : List String),
                                            (∀ r ∈ egrRules, ValidNetpolRule r) →
                                            (∀ s i, canonicalNetpolRulesAux s i 0 egrRules = true) →
                                            (∀ r ∈ ingRules, ValidNetpolRule r) →
                                            canonicalNetpolRulesAux false 0 0 (ingRules ++ egrRules) = true →
                                            (if ingIntra != egrIntra then Except.error Error.unsupportedFeature
                                             else if !decide (Nayutar.OrderedSet.step * Int.ofNat (ingRules ++ egrRules).length ≤ Nayutar.OrderedSet.maxInt64) then
                                               Except.error Error.malformed
                                             else Except.ok (({ intraTenant := if ingIntra then .allow else .deny, rules := ingRules ++ egrRules } : NetpolSpecIR), dsOut)) = .ok (ns, dSpec) →
                                            canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
                                            Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
                                            (∀ r ∈ ns.rules, ValidNetpolRule r) := by
                                          intro ingRules egrRules ingIntra egrIntra dsOut heV heC hiV hiC hfin
                                          split at hfin; · cases hfin
                                          split at hfin; · cases hfin
                                          rename_i hbound; cases hfin
                                          refine ⟨hiC, by simpa using hbound, fun r hr => ?_⟩
                                          rcases List.mem_append.mp hr with h1 | h2
                                          · exact hiV r h1
                                          · exact heV r h2
                                        have hAfterDirs : ∀ (hasIng hasEgr : Bool) (ingOpt egrOpt : Option KrmArray) (dPt : List String),
                                            (do
                                              let (ingRules, ingIntra, d1) ←
                                                match ingOpt with
                                                | none => Except.ok ([], false, [])
                                                | some arr =>
                                                  if !hasIng then Except.ok ([], false, ["spec.ingress"])
                                                  else decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList arr)
                                              let (egrRules, egrIntra, d2) ←
                                                match egrOpt with
                                                | none => Except.ok ([], false, [])
                                                | some arr =>
                                                  if !hasEgr then Except.ok ([], false, ["spec.egress"])
                                                  else decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList arr)
                                              if ingIntra != egrIntra then Except.error Error.unsupportedFeature
                                              else
                                                let allRules := ingRules ++ egrRules
                                                if !decide (Nayutar.OrderedSet.step * Int.ofNat allRules.length ≤ Nayutar.OrderedSet.maxInt64) then Except.error Error.malformed
                                                else
                                                  let intra : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
                                                  Except.ok (({ intraTenant := intra, rules := allRules } : NetpolSpecIR), d0 ++ dPt ++ d1 ++ d2)) = Except.ok (ns, dSpec) →
                                            canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
                                            Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
                                            (∀ r ∈ ns.rules, ValidNetpolRule r) := by
                                          intro hasIng hasEgr ingOpt egrOpt dPt hns
                                          simp only [bind, Except.bind] at hns
                                          have hEgrStep : ∀ (ingRules : List NetpolRuleIR) (ingIntra : Bool) (d1 : List String),
                                              (∀ r ∈ ingRules, ValidNetpolRule r) →
                                              (∀ egrRules, (∀ s i, canonicalNetpolRulesAux s i 0 egrRules = true) → canonicalNetpolRulesAux false 0 0 (ingRules ++ egrRules) = true) →
                                              (do
                                                let (egrRules, egrIntra, d2) ←
                                                  match egrOpt with
                                                  | none => Except.ok ([], false, [])
                                                  | some arr =>
                                                    if !hasEgr then Except.ok ([], false, ["spec.egress"])
                                                    else decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList arr)
                                                if ingIntra != egrIntra then Except.error Error.unsupportedFeature
                                                else
                                                  let allRules := ingRules ++ egrRules
                                                  if !decide (Nayutar.OrderedSet.step * Int.ofNat allRules.length ≤ Nayutar.OrderedSet.maxInt64) then Except.error Error.malformed
                                                  else
                                                    let intra : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
                                                    Except.ok (({ intraTenant := intra, rules := allRules } : NetpolSpecIR), d0 ++ dPt ++ d1 ++ d2)) = Except.ok (ns, dSpec) →
                                              canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
                                              Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
                                              (∀ r ∈ ns.rules, ValidNetpolRule r) := by
                                            intro ingRules ingIntra d1 hiV hiC hns
                                            simp only [bind, Except.bind] at hns
                                            cases egrOpt with
                                            | none => exact hfinish ingRules [] ingIntra false _ (fun _ hm => nomatch hm) (fun _ _ => rfl) hiV (hiC [] (fun _ _ => rfl)) hns
                                            | some egrArr =>
                                              cases hasEgr with
                                              | false =>
                                                simp only [Bool.not_false, ite_true] at hns
                                                exact hfinish ingRules [] ingIntra false _ (fun _ hm => nomatch hm) (fun _ _ => rfl) hiV (hiC [] (fun _ _ => rfl)) hns
                                              | true =>
                                                simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hns
                                                cases heR : decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList egrArr) with
                                                | error _ => rw [heR] at hns; cases hns
                                                | ok erp =>
                                                  rw [heR] at hns; rcases erp with ⟨egrRules, egrIntra, d2⟩; dsimp only at hns
                                                  obtain ⟨heV, heC, _⟩ := decodeKrmNetpolDirRulesAux_valid heR
                                                  exact hfinish ingRules egrRules ingIntra egrIntra _ heV (heC rfl) hiV (hiC egrRules (heC rfl)) hns
                                          cases ingOpt with
                                          | none => exact hEgrStep [] false [] (fun _ hm => nomatch hm) (fun er her => by simpa using her false 0) hns
                                          | some ingArr =>
                                            cases hasIng with
                                            | false =>
                                              simp only [Bool.not_false, ite_true] at hns
                                              exact hEgrStep [] false ["spec.ingress"] (fun _ hm => nomatch hm) (fun er her => by simpa using her false 0) hns
                                            | true =>
                                              simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hns
                                              cases hiR : decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList ingArr) with
                                              | error _ => rw [hiR] at hns; cases hns
                                              | ok irp =>
                                                rw [hiR] at hns; rcases irp with ⟨ingRules, ingIntra, d1⟩; dsimp only at hns
                                                obtain ⟨hiV, _, hiC⟩ := decodeKrmNetpolDirRulesAux_valid hiR
                                                exact hEgrStep ingRules ingIntra d1 hiV (hiC rfl) hns
                                        have hAfterPt : ∀ (hasIng hasEgr : Bool),
                                            (do
                                              let ingArrOpt : Option KrmArray ←
                                                match specObj.get "ingress" with
                                                | none => Except.ok none
                                                | some (.arr arr) => Except.ok (some arr)
                                                | some _ => Except.error Error.malformed
                                              let egrArrOpt : Option KrmArray ←
                                                match specObj.get "egress" with
                                                | none => Except.ok none
                                                | some (.arr arr) => Except.ok (some arr)
                                                | some _ => Except.error Error.malformed
                                              let dPt : List String ←
                                                if !hasIng || !hasEgr then
                                                  match mode with
                                                  | .strict => Except.error Error.unsupportedFeature
                                                  | .oracleProject => Except.ok ["spec.policyTypes"]
                                                else Except.ok []
                                              let (ingRules, ingIntra, d1) ←
                                                match ingArrOpt with
                                                | none => Except.ok ([], false, [])
                                                | some arr =>
                                                  if !hasIng then Except.ok ([], false, ["spec.ingress"])
                                                  else decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList arr)
                                              let (egrRules, egrIntra, d2) ←
                                                match egrArrOpt with
                                                | none => Except.ok ([], false, [])
                                                | some arr =>
                                                  if !hasEgr then Except.ok ([], false, ["spec.egress"])
                                                  else decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList arr)
                                              if ingIntra != egrIntra then Except.error Error.unsupportedFeature
                                              else
                                                let allRules := ingRules ++ egrRules
                                                if !decide (Nayutar.OrderedSet.step * Int.ofNat allRules.length ≤ Nayutar.OrderedSet.maxInt64) then Except.error Error.malformed
                                                else
                                                  let intra : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
                                                  Except.ok (({ intraTenant := intra, rules := allRules } : NetpolSpecIR), d0 ++ dPt ++ d1 ++ d2)) = Except.ok (ns, dSpec) →
                                            canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
                                            Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
                                            (∀ r ∈ ns.rules, ValidNetpolRule r) := by
                                          intro hasIng hasEgr hns
                                          simp only [bind, Except.bind] at hns
                                          have hAfterIng : ∀ (ingOpt : Option KrmArray),
                                              (do
                                                let egrArrOpt : Option KrmArray ←
                                                  match specObj.get "egress" with
                                                  | none => Except.ok none
                                                  | some (.arr arr) => Except.ok (some arr)
                                                  | some _ => Except.error Error.malformed
                                                let dPt : List String ←
                                                  if !hasIng || !hasEgr then
                                                    match mode with
                                                    | .strict => Except.error Error.unsupportedFeature
                                                    | .oracleProject => Except.ok ["spec.policyTypes"]
                                                  else Except.ok []
                                                let (ingRules, ingIntra, d1) ←
                                                  match ingOpt with
                                                  | none => Except.ok ([], false, [])
                                                  | some arr =>
                                                    if !hasIng then Except.ok ([], false, ["spec.ingress"])
                                                    else decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList arr)
                                                let (egrRules, egrIntra, d2) ←
                                                  match egrArrOpt with
                                                  | none => Except.ok ([], false, [])
                                                  | some arr =>
                                                    if !hasEgr then Except.ok ([], false, ["spec.egress"])
                                                    else decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList arr)
                                                if ingIntra != egrIntra then Except.error Error.unsupportedFeature
                                                else
                                                  let allRules := ingRules ++ egrRules
                                                  if !decide (Nayutar.OrderedSet.step * Int.ofNat allRules.length ≤ Nayutar.OrderedSet.maxInt64) then Except.error Error.malformed
                                                  else
                                                    let intra : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
                                                    Except.ok (({ intraTenant := intra, rules := allRules } : NetpolSpecIR), d0 ++ dPt ++ d1 ++ d2)) = Except.ok (ns, dSpec) →
                                              canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
                                              Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
                                              (∀ r ∈ ns.rules, ValidNetpolRule r) := by
                                            intro ingOpt hns
                                            simp only [bind, Except.bind] at hns
                                            have hAfterEgr : ∀ (egrOpt : Option KrmArray),
                                                (do
                                                  let dPt : List String ←
                                                    if !hasIng || !hasEgr then
                                                      match mode with
                                                      | .strict => Except.error Error.unsupportedFeature
                                                      | .oracleProject => Except.ok ["spec.policyTypes"]
                                                    else Except.ok []
                                                  let (ingRules, ingIntra, d1) ←
                                                    match ingOpt with
                                                    | none => Except.ok ([], false, [])
                                                    | some arr =>
                                                      if !hasIng then Except.ok ([], false, ["spec.ingress"])
                                                      else decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList arr)
                                                  let (egrRules, egrIntra, d2) ←
                                                    match egrOpt with
                                                    | none => Except.ok ([], false, [])
                                                    | some arr =>
                                                      if !hasEgr then Except.ok ([], false, ["spec.egress"])
                                                      else decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList arr)
                                                  if ingIntra != egrIntra then Except.error Error.unsupportedFeature
                                                  else
                                                    let allRules := ingRules ++ egrRules
                                                    if !decide (Nayutar.OrderedSet.step * Int.ofNat allRules.length ≤ Nayutar.OrderedSet.maxInt64) then Except.error Error.malformed
                                                    else
                                                      let intra : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
                                                      Except.ok (({ intraTenant := intra, rules := allRules } : NetpolSpecIR), d0 ++ dPt ++ d1 ++ d2)) = Except.ok (ns, dSpec) →
                                                canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
                                                Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
                                                (∀ r ∈ ns.rules, ValidNetpolRule r) := by
                                              intro egrOpt hns
                                              simp only [bind, Except.bind] at hns
                                              cases hhi : hasIng with
                                              | true =>
                                                cases hhe : hasEgr with
                                                | true =>
                                                  rw [hhi, hhe] at hns; simp only [Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false] at hns
                                                  exact hAfterDirs true true ingOpt egrOpt [] hns
                                                | false =>
                                                  rw [hhi, hhe] at hns; simp only [Bool.not_true, Bool.not_false, Bool.false_or, ite_true] at hns
                                                  cases mode with | strict => cases hns | oracleProject => exact hAfterDirs true false ingOpt egrOpt ["spec.policyTypes"] hns
                                              | false =>
                                                rw [hhi] at hns; simp only [Bool.not_false, Bool.true_or, ite_true] at hns
                                                cases mode with | strict => cases hns | oracleProject => exact hAfterDirs false hasEgr ingOpt egrOpt ["spec.policyTypes"] hns
                                            cases heA : specObj.get "egress" with
                                            | none => rw [heA] at hns; (try dsimp only at hns); exact hAfterEgr none hns
                                            | some ev =>
                                              rw [heA] at hns
                                              cases ev with
                                              | arr egrArr => (try dsimp only at hns); exact hAfterEgr (some egrArr) hns
                                              | null | bool _ | int _ | str _ | obj _ => (try dsimp only at hns); cases hns
                                          cases hiA : specObj.get "ingress" with
                                          | none => rw [hiA] at hns; (try dsimp only at hns); exact hAfterIng none hns
                                          | some iv =>
                                            rw [hiA] at hns
                                            cases iv with
                                            | arr ingArr => (try dsimp only at hns); exact hAfterIng (some ingArr) hns
                                            | null | bool _ | int _ | str _ | obj _ => (try dsimp only at hns); cases hns
                                        cases hpt : specObj.get "policyTypes" with
                                        | none => rw [hpt] at hns; (try dsimp only at hns); exact hAfterPt true (specObj.get "egress").isSome hns
                                        | some ptv =>
                                          rw [hpt] at hns
                                          cases ptv with
                                          | arr ptArr =>
                                            try dsimp only at hns
                                            cases hptd : decodeKrmPolicyTypes false false (krmArrayToList ptArr) with
                                            | error _ => rw [hptd] at hns; cases hns
                                            | ok ptp =>
                                              rw [hptd] at hns; rcases ptp with ⟨hasIng, hasEgr⟩; try dsimp only at hns
                                              exact hAfterPt hasIng hasEgr hns
                                          | null | bool _ | int _ | str _ | obj _ => (try dsimp only at hns); cases hns
                                      | cons _ _ _ => rw [hps] at hns; (try dsimp only at hns); cases hns
                                    | null | bool _ | int _ | str _ | arr _ => rw [hps] at hns; (try dsimp only at hns); cases hns
                              exact ⟨htenV, hmetaV, hmkEq, hnsV.1, hnsV.2.1, hnsV.2.2⟩
                          | null | bool _ | int _ | str _ | arr _ => rw [hsp] at hdec; cases hdec
                | null | bool _ | int _ | str _ | arr _ => rw [hmt] at hdec; cases hdec
          | null | bool _ | int _ | arr _ | obj _ => rw [hav, hkd] at hdec; cases hdec
      | null | bool _ | int _ | arr _ | obj _ => rw [hav] at hdec; cases hdec


end Nayutar.K8sMap.Proof
