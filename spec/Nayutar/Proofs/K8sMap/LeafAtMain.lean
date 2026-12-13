import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.LeafAtMetaStatus
import Nayutar.Proofs.K8sMap.LeafAtWorkloadUnit
import Nayutar.Proofs.K8sMap.LeafAtNetpol
import Nayutar.Proofs.K8sMap.DecodeKrmValidParts

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem leafAt_decodeKRM_eq {mode : Mode} {krm : KrmValue} {tenant : String}
    {ir : EnvelopeIR} {dropped : List String}
    (hsorted : krmTreeSorted krm)
    (hdec : decodeKRM mode krm = .ok (tenant, ir, dropped))
    (hval : ValidIR ir) :
    ∀ p, coveredBy dropped p = false →
      (krmNormalize krm).leafAt p = (encodeKRM tenant ir).primary.leafAt p := by
  have hcanon : canonKrm krm = krm := canonKrm_of_sorted krm hsorted
  cases krm with
  | null | bool _ | int _ | str _ | arr _ => unfold decodeKRM at hdec; cases hdec
  | obj top =>
    have htopKD : top.keysDistinct = true := krmFieldsSorted_keysDistinct hsorted.1
    unfold decodeKRM at hdec; simp only [bind, Except.bind] at hdec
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
              have hidEq : apiVer = (kindKrmIdentity rKind).1 ∧ kindStr = (kindKrmIdentity rKind).2 := by
                unfold lookupKrmKind at hrk
                split at hrk; · rename_i h1; cases hrk; simp only [Bool.and_eq_true, beq_iff_eq] at h1; exact h1
                split at hrk; · rename_i h2; cases hrk; simp only [Bool.and_eq_true, beq_iff_eq] at h2; exact h2
                split at hrk; · rename_i h3; cases hrk; simp only [Bool.and_eq_true, beq_iff_eq] at h3; exact h3
                split at hrk; · rename_i h4; cases hrk; simp only [Bool.and_eq_true, beq_iff_eq] at h4; exact h4
                split at hrk; · rename_i h5; cases hrk; simp only [Bool.and_eq_true, beq_iff_eq] at h5; exact h5
                cases hrk
              obtain ⟨havEq, hkdEq⟩ := hidEq
              cases hmt : top.get "metadata" with
              | none => rw [hmt] at hdec; cases hdec
              | some mv =>
                cases mv with
                | obj metaObj =>
                  rw [hmt] at hdec; dsimp only at hdec
                  have hmtS := krmFldsTreeSorted_get hsorted.2 hmt
                  cases hmd : decodeKrmMetadata mode rKind metaObj with
                  | error _ => rw [hmd] at hdec; cases hdec
                  | ok mp =>
                    rw [hmd] at hdec; rcases mp with ⟨ten, envMeta, owner, dMeta⟩; dsimp only at hdec
                    have hmkEq : envMeta.kind = rKind := (decodeKrmMetadata_valid hmtS.1 hmtS.2 hmd).2.1
                    cases hdt : checkExtraKrmFields mode "" _ top with
                    | error _ => rw [hdt] at hdec; cases hdec
                    | ok dTop =>
                      rw [hdt] at hdec; dsimp only at hdec
                      let top0 := updateKrmField "metadata" (fun mv => match mv with | .obj mObj => .obj (stripKrmFieldWhen "labels" isEmptyKrm mObj) | x => x) top
                      have htop0KD : top0.keysDistinct = true := updateKrmField_keysDistinct _ _ htopKD
                      have htop0AV : top0.get "apiVersion" = some (.str apiVer) := by unfold top0; rw [updateKrmField_get_ne (by decide), hav]
                      have htop0KD' : top0.get "kind" = some (.str kindStr) := by unfold top0; rw [updateKrmField_get_ne (by decide), hkd]
                      have htop0M : top0.get "metadata" = some (KrmValue.obj (stripKrmFieldWhen "labels" isEmptyKrm metaObj)) := by
                        unfold top0; rw [updateKrmField_get_self, hmt]; rfl
                      have htop0Ne : ∀ q, q ≠ "metadata" → top0.get q = top.get q := fun q hq => updateKrmField_get_ne hq _ _
                      have hownNoneOf : rKind ≠ .unit → owner = none := by
                        intro hne
                        unfold decodeKrmMetadata at hmd
                        simp only [bind, Except.bind] at hmd
                        cases hns : metaObj.get "namespace" with
                        | none => rw [hns] at hmd; cases hmd
                        | some nsv =>
                          cases nsv with
                          | str ns =>
                            rw [hns] at hmd; dsimp only at hmd
                            cases hvn : Nayutar.Netpol.isValidTenantName ns with
                            | false => rw [hvn] at hmd; cases hmd
                            | true =>
                              rw [hvn] at hmd; simp only [ite_true] at hmd
                              cases hnm : metaObj.get "name" with
                              | none => rw [hnm] at hmd; cases hmd
                              | some nmv =>
                                cases nmv with
                                | str nm =>
                                  rw [hnm] at hmd; dsimp only at hmd
                                  cases hko : Nayutar.Envelope.keyOk (kindGroup rKind) (kindName rKind) nm with
                                  | false => rw [hko] at hmd; cases hmd
                                  | true =>
                                    rw [hko] at hmd; simp only [ite_true] at hmd
                                    cases hdd : (rKind == .networkpolicy && nm == defaultDenyPolicyName) with
                                    | true => rw [hdd] at hmd; cases hmd
                                    | false =>
                                      rw [hdd] at hmd; simp only [Bool.false_eq_true, ite_false] at hmd
                                      cases hd0 : checkExtraKrmFields mode "metadata" _ metaObj with
                                      | error _ => rw [hd0] at hmd; cases hmd
                                      | ok _ =>
                                        rw [hd0] at hmd; dsimp only at hmd
                                        cases hlb : decKrmOptLabels (metaObj.get "labels") with
                                        | error _ => rw [hlb] at hmd; cases hmd
                                        | ok _ =>
                                          rw [hlb] at hmd; dsimp only at hmd
                                          cases hui : decKrmOptUID (metaObj.get "uid") with
                                          | error _ => rw [hui] at hmd; cases hmd
                                          | ok _ =>
                                            rw [hui] at hmd; dsimp only at hmd
                                            cases hgn : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (metaObj.get "generation") with
                                            | error _ => rw [hgn] at hmd; cases hmd
                                            | ok _ =>
                                              rw [hgn] at hmd; dsimp only at hmd
                                              cases hrv : decKrmOptRev (metaObj.get "resourceVersion") with
                                              | error _ => rw [hrv] at hmd; cases hmd
                                              | ok _ =>
                                                rw [hrv] at hmd; dsimp only at hmd
                                                cases ho : decKrmOptOwnerRef mode rKind (metaObj.get "ownerReferences") with
                                                | error _ => rw [ho] at hmd; cases hmd
                                                | ok owp =>
                                                  rw [ho] at hmd; rcases owp with ⟨ow, d1⟩; dsimp only at hmd
                                                  simp only [Except.ok.injEq, Prod.mk.injEq] at hmd
                                                  rw [← hmd.2.2.1]
                                                  have hneB : (rKind != .unit) = true := bne_iff_ne.mpr hne
                                                  simp [decKrmOptOwnerRef, hneB] at ho
                                                  exact ho.1.symm
                                | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at hmd; cases hmd
                          | null | bool _ | int _ | arr _ | obj _ => rw [hns] at hmd; cases hmd
                      cases rKind with
                      | workload =>
                        cases hsp : top.get "spec" with
                        | none => rw [hsp] at hdec; cases hdec
                        | some sv =>
                          cases sv with
                          | obj specObj =>
                            rw [hsp] at hdec; dsimp only at hdec
                            have hspS := krmFldsTreeSorted_get hsorted.2 hsp
                            cases hws : decodeKrmReplicaSetSpec mode ten envMeta.name specObj with
                            | error _ => rw [hws] at hdec; cases hdec
                            | ok wsp =>
                              rw [hws] at hdec; rcases wsp with ⟨ws, dSpec⟩; dsimp only at hdec
                              cases hst : decKrmOptWlStatus mode (top.get "status") with
                              | error _ => rw [hst] at hdec; cases hdec
                              | ok stp =>
                                rw [hst] at hdec; rcases stp with ⟨st, dSt⟩; cases hdec
                                have hownN : owner = none := hownNoneOf (by decide)
                                subst hownN
                                intro p hnotCov
                                unfold KrmValue.leafAt krmNormalize encodeKRM; dsimp only
                                rw [hcanon, hmkEq]; dsimp only
                                rw [updateKrmField_get_ne (by decide : "apiVersion" ≠ "metadata"), hav,
                                  updateKrmField_get_ne (by decide : "kind" ≠ "metadata"), hkd, havEq, hkdEq]
                                simp only [kindKrmIdentity]
                                unfold normKrmStatus
                                rw [leafAtAux_stripKrmFieldWhen_isEmptyKrm [] "status"
                                  (updateKrmField_keysDistinct _ _ (updateKrmField_keysDistinct _ _ (updateKrmField_keysDistinct _ _ htopKD))) p]
                                cases p with
                                | nil => rfl
                                | cons seg rest =>
                                  cases seg with
                                  | idx _ | keyed _ => rfl
                                  | field k =>
                                    simp only [leafAtAux]
                                    by_cases hk1 : k = "apiVersion"
                                    · subst hk1
                                      rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), hav, havEq]; rfl
                                    · by_cases hk2 : k = "kind"
                                      · subst hk2
                                        rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), hkd, hkdEq]; rfl
                                      · by_cases hk3 : k = "metadata"
                                        · subst hk3
                                          rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), updateKrmField_get_self, hmt]
                                          simp only [Option.map_some, KrmFields.get, (by decide : "apiVersion" ≠ "metadata"), (by decide : "kind" ≠ "metadata"), ite_false, ite_true]
                                          exact leafAtAux_metadata hmtS.1 hmtS.2 hmd (fun d hd => by simp [hd]) rest hnotCov
                                        · by_cases hk4 : k = "spec"
                                          · subst hk4
                                            rw [updateKrmField_get_ne (by decide), updateKrmField_get_self, updateKrmField_get_ne (by decide), hsp]
                                            simp only [Option.map_some, KrmFields.get, (by decide : "apiVersion" ≠ "spec"), (by decide : "kind" ≠ "spec"), (by decide : "metadata" ≠ "spec"), ite_false, ite_true]
                                            exact leafAtAux_rsSpec hspS.1 hspS.2 hws (fun d hd => by simp [hd]) rest hnotCov
                                          · by_cases hk5 : k = "status"
                                            · subst hk5
                                              rw [updateKrmField_get_self, updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide)]
                                              have hr1 : (KrmFields.cons "apiVersion" (.str "apps/v1") (.cons "kind" (.str "ReplicaSet") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) (.cons "spec" (.obj (encodeKrmReplicaSetSpec envMeta.name ws)) (optKrm "status" (st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none)) .nil))))).get "status" =
                                                  st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none) := by
                                                simp only [KrmFields.get, (by decide : "apiVersion" ≠ "status"), (by decide : "kind" ≠ "status"), (by decide : "metadata" ≠ "status"), (by decide : "spec" ≠ "status"), ite_false]
                                                cases st.bind _ <;> simp [optKrm, KrmFields.get]
                                              rw [hr1]
                                              have hstEq := leafAtAux_wlStatus (fun v hv => krmFldsTreeSorted_get hsorted.2 hv) hst (fun d hd => by simp [hd]) rest hnotCov
                                              refine Eq.trans ?_ hstEq
                                              have hdropEmpty : ∀ (w : KrmValue), leafAtAux ["status"] w rest = if isEmptyKrm w then none else leafAtAux ["status"] w rest := fun w => by
                                                cases he : isEmptyKrm w with | false => rfl | true => exact leafAtAux_isEmptyKrm_none ["status"] he rest
                                              cases top.get "status" with
                                              | none => rfl
                                              | some stv => cases stv <;> exact hdropEmpty _
                                            · rw [updateKrmField_get_ne hk5, updateKrmField_get_ne hk4, updateKrmField_get_ne hk3]
                                              have hr1 : (KrmFields.cons "apiVersion" (.str "apps/v1") (.cons "kind" (.str "ReplicaSet") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) (.cons "spec" (.obj (encodeKrmReplicaSetSpec envMeta.name ws)) (optKrm "status" (st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none)) .nil))))).get k = none := by
                                                simp only [KrmFields.get, Ne.symm hk1, Ne.symm hk2, Ne.symm hk3, Ne.symm hk4, ite_false]
                                                cases st.bind _ <;> simp [optKrm, KrmFields.get, Ne.symm hk5]
                                              rw [hr1]
                                              cases hg : top.get k with
                                              | none => rfl
                                              | some _ =>
                                                exfalso
                                                have hm := checkExtraKrmFields_mem hdt hg (by simp [hk1, hk2, hk3, hk4, hk5])
                                                have hjd : joinDot "" k = k := rfl; rw [hjd] at hm
                                                have hmemD : k ∈ dMeta ++ dTop ++ dSpec ++ dSt := by simp [hm]
                                                have hcov := coveredBy_of_mem_top (rest := rest) hmemD
                                                rw [hnotCov] at hcov; cases hcov
                          | null | bool _ | int _ | str _ | arr _ => rw [hsp] at hdec; cases hdec
                      | unit =>
                        cases hsp : top.get "spec" with
                        | none => rw [hsp] at hdec; cases hdec
                        | some sv =>
                          cases sv with
                          | obj specObj =>
                            rw [hsp] at hdec; dsimp only at hdec
                            have hspS := krmFldsTreeSorted_get hsorted.2 hsp
                            cases hpod : decodeKrmPodSpec mode "spec" true false specObj with
                            | error _ => rw [hpod] at hdec; cases hdec
                            | ok pod4 =>
                              rw [hpod] at hdec; rcases pod4 with ⟨tmpl, refList, plac, dSpec⟩; dsimp only at hdec
                              split at hdec; · cases hdec
                              cases hst : decKrmOptUnitStatus mode (top.get "status") with
                              | error _ => rw [hst] at hdec; cases hdec
                              | ok stp =>
                                rw [hst] at hdec; rcases stp with ⟨st, dSt⟩; cases hdec
                                have hownN : owner = none := hval.2.2.1.ownerNone
                                subst hownN
                                intro p hnotCov
                                unfold KrmValue.leafAt krmNormalize encodeKRM; dsimp only
                                rw [hcanon, hmkEq]; dsimp only
                                rw [updateKrmField_get_ne (by decide : "apiVersion" ≠ "metadata"), hav,
                                  updateKrmField_get_ne (by decide : "kind" ≠ "metadata"), hkd, havEq, hkdEq]
                                simp only [kindKrmIdentity]
                                unfold normKrmStatus
                                rw [leafAtAux_stripKrmFieldWhen_isEmptyKrm [] "status"
                                  (updateKrmField_keysDistinct _ _ (updateKrmField_keysDistinct _ _ (updateKrmField_keysDistinct _ _ htopKD))) p]
                                cases p with
                                | nil => rfl
                                | cons seg rest =>
                                  cases seg with
                                  | idx _ | keyed _ => rfl
                                  | field k =>
                                    simp only [leafAtAux]
                                    by_cases hk1 : k = "apiVersion"
                                    · subst hk1
                                      rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), hav, havEq]; rfl
                                    · by_cases hk2 : k = "kind"
                                      · subst hk2
                                        rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), hkd, hkdEq]; rfl
                                      · by_cases hk3 : k = "metadata"
                                        · subst hk3
                                          rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), updateKrmField_get_self, hmt]
                                          simp only [Option.map_some, KrmFields.get, (by decide : "apiVersion" ≠ "metadata"), (by decide : "kind" ≠ "metadata"), ite_false, ite_true]
                                          exact leafAtAux_metadata hmtS.1 hmtS.2 hmd (fun d hd => by simp [hd]) rest hnotCov
                                        · by_cases hk4 : k = "spec"
                                          · subst hk4
                                            rw [updateKrmField_get_ne (by decide), updateKrmField_get_self, updateKrmField_get_ne (by decide), hsp]
                                            simp only [Option.map_some, KrmFields.get, (by decide : "apiVersion" ≠ "spec"), (by decide : "kind" ≠ "spec"), (by decide : "metadata" ≠ "spec"), ite_false, ite_true]
                                            exact leafAtAux_podSpec (Or.inl ⟨rfl, rfl, rfl⟩) hspS.1 hspS.2 hpod (fun d hd => by simp [hd]) rest hnotCov
                                          · by_cases hk5 : k = "status"
                                            · subst hk5
                                              rw [updateKrmField_get_self, updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide)]
                                              have hr1 : (KrmFields.cons "apiVersion" (.str "v1") (.cons "kind" (.str "Pod") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) (.cons "spec" (.obj (encodeKrmPodSpec tmpl refList plac)) (optKrm "status" (st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none)) .nil))))).get "status" =
                                                  st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none) := by
                                                simp only [KrmFields.get, (by decide : "apiVersion" ≠ "status"), (by decide : "kind" ≠ "status"), (by decide : "metadata" ≠ "status"), (by decide : "spec" ≠ "status"), ite_false]
                                                cases st.bind _ <;> simp [optKrm, KrmFields.get]
                                              rw [hr1]
                                              have hstEq := leafAtAux_podStatus (fun v hv => krmFldsTreeSorted_get hsorted.2 hv) hst (fun d hd => by simp [hd]) rest hnotCov
                                              refine Eq.trans ?_ hstEq
                                              have hdropEmpty : ∀ (w : KrmValue), leafAtAux ["status"] w rest = if isEmptyKrm w then none else leafAtAux ["status"] w rest := fun w => by
                                                cases he : isEmptyKrm w with | false => rfl | true => exact leafAtAux_isEmptyKrm_none ["status"] he rest
                                              cases top.get "status" with
                                              | none => rfl
                                              | some stv => cases stv <;> exact hdropEmpty _
                                            · rw [updateKrmField_get_ne hk5, updateKrmField_get_ne hk4, updateKrmField_get_ne hk3]
                                              have hr1 : (KrmFields.cons "apiVersion" (.str "v1") (.cons "kind" (.str "Pod") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) (.cons "spec" (.obj (encodeKrmPodSpec tmpl refList plac)) (optKrm "status" (st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none)) .nil))))).get k = none := by
                                                simp only [KrmFields.get, Ne.symm hk1, Ne.symm hk2, Ne.symm hk3, Ne.symm hk4, ite_false]
                                                cases st.bind _ <;> simp [optKrm, KrmFields.get, Ne.symm hk5]
                                              rw [hr1]
                                              cases hg : top.get k with
                                              | none => rfl
                                              | some _ =>
                                                exfalso
                                                have hm := checkExtraKrmFields_mem hdt hg (by simp [hk1, hk2, hk3, hk4, hk5])
                                                have hjd : joinDot "" k = k := rfl; rw [hjd] at hm
                                                have hmemD : k ∈ dMeta ++ dTop ++ dSpec ++ dSt := by simp [hm]
                                                have hcov := coveredBy_of_mem_top (rest := rest) hmemD
                                                rw [hnotCov] at hcov; cases hcov
                          | null | bool _ | int _ | str _ | arr _ => rw [hsp] at hdec; cases hdec
                      | secret =>
                        cases hda : decKrmOptSecretData mode (top.get "data") with
                        | error _ => rw [hda] at hdec; cases hdec
                        | ok dp =>
                          rw [hda] at hdec; rcases dp with ⟨dm, dData⟩; cases hdec
                          have hownN : owner = none := hownNoneOf (by decide)
                          subst hownN
                          have hdmPw := hval.2.2.1
                          intro p hnotCov
                          unfold KrmValue.leafAt krmNormalize encodeKRM; dsimp only
                          rw [hcanon, hmkEq]; dsimp only
                          rw [updateKrmField_get_ne (by decide : "apiVersion" ≠ "metadata"), hav,
                            updateKrmField_get_ne (by decide : "kind" ≠ "metadata"), hkd, havEq, hkdEq]
                          simp only [kindKrmIdentity]
                          rw [leafAtAux_stripKrmFieldWhen_isEmptyKrm [] "data" (updateKrmField_keysDistinct _ _ htopKD) p]
                          cases p with
                          | nil => rfl
                          | cons seg rest =>
                            cases seg with
                            | idx _ | keyed _ => rfl
                            | field k =>
                              simp only [leafAtAux]
                              by_cases hk1 : k = "apiVersion"
                              · subst hk1; rw [updateKrmField_get_ne (by decide), hav, havEq]; rfl
                              · by_cases hk2 : k = "kind"
                                · subst hk2; rw [updateKrmField_get_ne (by decide), hkd, hkdEq]
                                  cases dm.isEmpty <;> simp [optKrm, KrmFields.get, kindKrmIdentity]
                                · by_cases hk3 : k = "metadata"
                                  · subst hk3; rw [updateKrmField_get_self, hmt]; simp only [Option.map_some]
                                    have hmg : (KrmFields.cons "apiVersion" (.str "v1") (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm)))) (.cons "kind" (.str "Secret") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) .nil)))).get "metadata" = some (KrmValue.obj (encodeKrmMetadata tenant envMeta)) := by
                                      cases dm.isEmpty <;> simp [optKrm, KrmFields.get]
                                    rw [hmg]
                                    exact leafAtAux_metadata hmtS.1 hmtS.2 hmd (fun d hd => by simp [hd]) rest hnotCov
                                  · by_cases hk4 : k = "data"
                                    · subst hk4; rw [updateKrmField_get_ne (by decide)]
                                      have hdgOut : (KrmFields.cons "apiVersion" (.str "v1") (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm)))) (.cons "kind" (.str "Secret") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) .nil)))).get "data" =
                                          if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields dm)) := by
                                        rw [sortKV_of_pairwise hdmPw]; cases dm.isEmpty <;> simp [optKrm, KrmFields.get]
                                      rw [hdgOut]
                                      cases hdg : top.get "data" with
                                      | none => rw [hdg] at hda; cases hda; rfl
                                      | some dv =>
                                        rw [hdg] at hda; cases dv with
                                        | obj dObj =>
                                          have hdS := krmFldsTreeSorted_get hsorted.2 hdg
                                          cases rest with
                                          | nil => cases dm.isEmpty <;> rfl
                                          | cons segD restD =>
                                            cases segD with
                                            | idx _ | keyed _ => cases dm.isEmpty <;> rfl
                                            | field dk =>
                                              obtain ⟨hlN, hlS⟩ := decodeKrmSecretDataMap_lookup (k := dk) hdS.1 hda
                                              have hrhsD : (match (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields dm))) with | some w => leafAtAux ["data"] w (.field dk :: restD) | none => none) =
                                                  match (kvToKrmSecretFields dm).get dk with | some w => leafAtAux [dk, "data"] w restD | none => none := by
                                                cases hdmE : dm with
                                                | nil => rfl
                                                | cons _ _ => rfl
                                              refine Eq.trans ?_ hrhsD.symm
                                              simp only [leafAtAux]
                                              cases hgk : dObj.get dk with
                                              | none => rw [hlN hgk]
                                              | some sv =>
                                                rcases hlS sv hgk with hdropD | hmatchD
                                                · exfalso
                                                  have hmemD : "data." ++ dk ∈ dMeta ++ dTop ++ dData := by simp [hdropD]
                                                  have hcov := coveredBy_of_mem (p1 := [.field "data", .field dk]) (p2 := restD)
                                                    hmemD
                                                    (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                    (by simp [formatLeafPath, formatLeafPathAux])
                                                  simp only [List.cons_append, List.nil_append] at hcov
                                                  rw [hnotCov] at hcov; cases hcov
                                                · rw [hmatchD]
                                        | null | bool _ | int _ | str _ | arr _ => cases hda
                                    · rw [updateKrmField_get_ne hk3]
                                      have hrN : (KrmFields.cons "apiVersion" (.str "v1") (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm)))) (.cons "kind" (.str "Secret") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) .nil)))).get k = none := by
                                        cases dm.isEmpty <;> simp [optKrm, KrmFields.get, Ne.symm hk1, Ne.symm hk2, Ne.symm hk3, Ne.symm hk4]
                                      rw [hrN]
                                      cases hg : top.get k with
                                      | none => rfl
                                      | some _ =>
                                        exfalso
                                        have hm := checkExtraKrmFields_mem hdt hg (by simp [hk1, hk2, hk3, hk4])
                                        have hjd : joinDot "" k = k := rfl; rw [hjd] at hm
                                        have hmemD : k ∈ dMeta ++ dTop ++ dData := by simp [hm]
                                        have hcov := coveredBy_of_mem_top (rest := rest) hmemD
                                        rw [hnotCov] at hcov; cases hcov
                      | configmap =>
                        cases hda : decKrmOptConfigMapData (top.get "data") with
                        | error _ => rw [hda] at hdec; cases hdec
                        | ok dm =>
                          rw [hda] at hdec; cases hdec
                          have hownN : owner = none := hownNoneOf (by decide)
                          subst hownN
                          have hdmPw := hval.2.2.1
                          intro p hnotCov
                          unfold KrmValue.leafAt krmNormalize encodeKRM; dsimp only
                          rw [hcanon, hmkEq]; dsimp only
                          rw [updateKrmField_get_ne (by decide : "apiVersion" ≠ "metadata"), hav,
                            updateKrmField_get_ne (by decide : "kind" ≠ "metadata"), hkd, havEq, hkdEq]
                          simp only [kindKrmIdentity]
                          rw [leafAtAux_stripKrmFieldWhen_isEmptyKrm [] "data" (updateKrmField_keysDistinct _ _ htopKD) p]
                          cases p with
                          | nil => rfl
                          | cons seg rest =>
                            cases seg with
                            | idx _ | keyed _ => rfl
                            | field k =>
                              simp only [leafAtAux]
                              by_cases hk1 : k = "apiVersion"
                              · subst hk1; rw [updateKrmField_get_ne (by decide), hav, havEq]; rfl
                              · by_cases hk2 : k = "kind"
                                · subst hk2; rw [updateKrmField_get_ne (by decide), hkd, hkdEq]
                                  cases dm.isEmpty <;> simp [optKrm, KrmFields.get, kindKrmIdentity]
                                · by_cases hk3 : k = "metadata"
                                  · subst hk3; rw [updateKrmField_get_self, hmt]; simp only [Option.map_some]
                                    have hmg : (KrmFields.cons "apiVersion" (.str "v1") (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm)))) (.cons "kind" (.str "ConfigMap") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) .nil)))).get "metadata" = some (KrmValue.obj (encodeKrmMetadata tenant envMeta)) := by
                                      cases dm.isEmpty <;> simp [optKrm, KrmFields.get]
                                    rw [hmg]
                                    exact leafAtAux_metadata hmtS.1 hmtS.2 hmd (fun d hd => by simp [hd]) rest hnotCov
                                  · by_cases hk4 : k = "data"
                                    · subst hk4; rw [updateKrmField_get_ne (by decide)]
                                      have hdgOut : (KrmFields.cons "apiVersion" (.str "v1") (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm)))) (.cons "kind" (.str "ConfigMap") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) .nil)))).get "data" =
                                          if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields dm)) := by
                                        rw [sortKV_of_pairwise hdmPw]; cases dm.isEmpty <;> simp [optKrm, KrmFields.get]
                                      rw [hdgOut]
                                      cases hdg : top.get "data" with
                                      | none => rw [hdg] at hda; cases hda; rfl
                                      | some dv =>
                                        rw [hdg] at hda; cases dv with
                                        | obj dObj =>
                                          have hkv := decodeKrmKV_eq_kv hda
                                          rw [← hkv]
                                          cases hdmE : dm with
                                          | nil => exact leafAtAux_isEmptyKrm_none ["data"] (v := .obj .nil) rfl rest
                                          | cons _ _ => simp
                                        | null | bool _ | int _ | str _ | arr _ => cases hda
                                    · rw [updateKrmField_get_ne hk3]
                                      have hrN : (KrmFields.cons "apiVersion" (.str "v1") (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm)))) (.cons "kind" (.str "ConfigMap") (.cons "metadata" (.obj (encodeKrmMetadata tenant envMeta)) .nil)))).get k = none := by
                                        cases dm.isEmpty <;> simp [optKrm, KrmFields.get, Ne.symm hk1, Ne.symm hk2, Ne.symm hk3, Ne.symm hk4]
                                      rw [hrN]
                                      cases hg : top.get k with
                                      | none => rfl
                                      | some _ =>
                                        exfalso
                                        have hm := checkExtraKrmFields_mem hdt hg (by simp [hk1, hk2, hk3, hk4])
                                        have hjd : joinDot "" k = k := rfl; rw [hjd] at hm
                                        have hmemD : k ∈ dMeta ++ dTop := by simp [hm]
                                        have hcov := coveredBy_of_mem_top (rest := rest) hmemD
                                        rw [hnotCov] at hcov; cases hcov
                      | networkpolicy =>
                        cases hsp : top.get "spec" with
                        | none => rw [hsp] at hdec; cases hdec
                        | some sv =>
                          cases sv with
                          | obj specObj =>
                            rw [hsp] at hdec; dsimp only at hdec
                            have hspS := krmFldsTreeSorted_get hsorted.2 hsp
                            cases hns : decodeKrmNetpolSpec mode specObj with
                            | error _ => rw [hns] at hdec; cases hdec
                            | ok nsp =>
                              rw [hns] at hdec; rcases nsp with ⟨ns, dSpec⟩; cases hdec
                              have hownN : owner = none := hownNoneOf (by decide)
                              subst hownN
                              intro p hnotCov
                              unfold KrmValue.leafAt krmNormalize encodeKRM; dsimp only
                              rw [hcanon, hmkEq]; dsimp only
                              rw [updateKrmField_get_ne (by decide : "apiVersion" ≠ "metadata"), hav,
                                updateKrmField_get_ne (by decide : "kind" ≠ "metadata"), hkd, havEq, hkdEq]
                              simp only [kindKrmIdentity]
                              cases p with
                              | nil => rfl
                              | cons seg rest =>
                                cases seg with
                                | idx _ | keyed _ => rfl
                                | field k =>
                                  simp only [leafAtAux]
                                  by_cases hk1 : k = "apiVersion"
                                  · subst hk1; rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), hav, havEq]; rfl
                                  · by_cases hk2 : k = "kind"
                                    · subst hk2; rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), hkd, hkdEq]; rfl
                                    · by_cases hk3 : k = "metadata"
                                      · subst hk3; rw [updateKrmField_get_ne (by decide), updateKrmField_get_self, hmt]
                                        simp only [Option.map_some, KrmFields.get, (by decide : "apiVersion" ≠ "metadata"), (by decide : "kind" ≠ "metadata"), ite_false, ite_true]
                                        exact leafAtAux_metadata hmtS.1 hmtS.2 hmd (fun d hd => by simp [hd]) rest hnotCov
                                      · by_cases hk4 : k = "spec"
                                        · subst hk4; rw [updateKrmField_get_self, updateKrmField_get_ne (by decide), hsp]
                                          simp only [Option.map_some, KrmFields.get, (by decide : "apiVersion" ≠ "spec"), (by decide : "kind" ≠ "spec"), (by decide : "metadata" ≠ "spec"), ite_false, ite_true]
                                          exact leafAtAux_netpolSpec hspS.1 hspS.2 hns (fun d hd => by simp [hd]) rest hnotCov
                                        · rw [updateKrmField_get_ne hk4, updateKrmField_get_ne hk3]
                                          simp only [KrmFields.get, Ne.symm hk1, Ne.symm hk2, Ne.symm hk3, Ne.symm hk4, ite_false]
                                          cases hg : top.get k with
                                          | none => rfl
                                          | some _ =>
                                            exfalso
                                            have hm := checkExtraKrmFields_mem hdt hg (by simp [hk1, hk2, hk3, hk4])
                                            have hjd : joinDot "" k = k := rfl; rw [hjd] at hm
                                            have hmemD : k ∈ dMeta ++ dTop ++ dSpec := by simp [hm]
                                            have hcov := coveredBy_of_mem_top (rest := rest) hmemD
                                            rw [hnotCov] at hcov; cases hcov
                          | null | bool _ | int _ | str _ | arr _ => rw [hsp] at hdec; cases hdec
                | null | bool _ | int _ | str _ | arr _ => rw [hmt] at hdec; cases hdec
          | null | bool _ | int _ | arr _ | obj _ => rw [hav, hkd] at hdec; cases hdec
      | null | bool _ | int _ | arr _ | obj _ => rw [hav] at hdec; cases hdec


end Nayutar.K8sMap.Proof
