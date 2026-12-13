import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.LeafAtBase
import Nayutar.Proofs.K8sMap.DecodeKrmValidParts

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem leafAtAux_metadata {mode : Mode} {rKind : ResourceKind} {m : KrmFields}
    {ten : String} {envMeta : MetaIR} {dMeta dropped : List String}
    (hs : krmFieldsSorted m) (ht : krmFldsTreeSorted m)
    (hmd : decodeKrmMetadata mode rKind m = .ok (ten, envMeta, none, dMeta))
    (hsub : ∀ d ∈ dMeta, d ∈ dropped) :
    ∀ rest, coveredBy dropped (.field "metadata" :: rest) = false →
      leafAtAux ["metadata"] (.obj (stripKrmFieldWhen "labels" isEmptyKrm m)) rest =
      leafAtAux ["metadata"] (.obj (encodeKrmMetadata ten envMeta)) rest := by
  have hmkd : m.keysDistinct = true := krmFieldsSorted_keysDistinct hs
  have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
      (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
  unfold decodeKrmMetadata at hmd; simp only [bind, Except.bind] at hmd
  cases hns : m.get "namespace" with
  | none => rw [hns] at hmd; cases hmd
  | some nsv =>
    cases nsv with
    | str ns =>
      rw [hns] at hmd; dsimp only at hmd; split at hmd
      · cases hnm : m.get "name" with
        | none => rw [hnm] at hmd; cases hmd
        | some nmv =>
          cases nmv with
          | str nm =>
            rw [hnm] at hmd; dsimp only at hmd; split at hmd
            · split at hmd; · cases hmd
              cases hx : checkExtraKrmFields mode "metadata" _ m with
              | error _ => rw [hx] at hmd; cases hmd
              | ok d0 =>
                rw [hx] at hmd; dsimp only at hmd
                cases hl : decKrmOptLabels (m.get "labels") with
                | error _ => rw [hl] at hmd; cases hmd
                | ok labs =>
                  rw [hl] at hmd; dsimp only at hmd
                  cases hu : decKrmOptUID (m.get "uid") with
                  | error _ => rw [hu] at hmd; cases hmd
                  | ok uid =>
                    rw [hu] at hmd; dsimp only at hmd
                    cases hg : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (m.get "generation") with
                    | error _ => rw [hg] at hmd; cases hmd
                    | ok gen =>
                      rw [hg] at hmd; dsimp only at hmd
                      cases hr : decKrmOptRev (m.get "resourceVersion") with
                      | error _ => rw [hr] at hmd; cases hmd
                      | ok rev =>
                        rw [hr] at hmd; dsimp only at hmd
                        cases ho : decKrmOptOwnerRef mode rKind (m.get "ownerReferences") with
                        | error _ => rw [ho] at hmd; cases hmd
                        | ok op =>
                          rw [ho] at hmd; rcases op with ⟨own, d1⟩; cases hmd
                          intro rest hnotCov
                          cases rest with
                          | nil => rfl
                          | cons seg rest' =>
                            cases seg with
                            | idx _ | keyed _ => rfl
                            | field k =>
                              simp only [leafAtAux]
                              by_cases hk1 : k = "generation"
                              · subst hk1
                                rw [stripKrmFieldWhen_get_ne (by decide)]
                                have hgOut : (encodeKrmMetadata ten { kind := rKind, name := nm, labels := labs, uid := uid, generation := gen, revision := rev }).get "generation" = m.get "generation" := by
                                  unfold encodeKrmMetadata
                                  rw [hoptGet, ite_pos' rfl]
                                  cases hgg : m.get "generation" with
                                  | none =>
                                    rw [hgg] at hg; cases hg
                                    rw [hoptGet, ite_neg' (by decide)]
                                    simp only [KrmFields.get, (by decide : "name" ≠ "generation"), (by decide : "namespace" ≠ "generation"), ite_false]
                                    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
                                  | some gv =>
                                    rw [hgg] at hg; cases gv with
                                    | int n => simp only [decKrmOptIntRange] at hg; split at hg <;> cases hg; rfl
                                    | null | bool _ | str _ | arr _ | obj _ => cases hg
                                rw [hgOut]
                              · by_cases hk2 : k = "labels"
                                · subst hk2
                                  rw [stripKrmFieldWhen_get_self "labels" isEmptyKrm hmkd]
                                  have hlOut : (encodeKrmMetadata ten { kind := rKind, name := nm, labels := labs, uid := uid, generation := gen, revision := rev }).get "labels" =
                                      match m.get "labels" with | some w => if isEmptyKrm w then none else some w | none => none := by
                                    unfold encodeKrmMetadata
                                    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                                    cases hlg : m.get "labels" with
                                    | none =>
                                      rw [hlg] at hl; cases hl
                                      simp only [List.isEmpty_nil, ite_true, KrmFields.get, (by decide : "name" ≠ "labels"), (by decide : "namespace" ≠ "labels"), ite_false]
                                      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
                                    | some lv =>
                                      rw [hlg] at hl; cases lv with
                                      | obj lfs =>
                                        have hlT := krmFldsTreeSorted_get ht hlg
                                        have hlv := decodeKrmLabels_valid hlT.1 hl
                                        have hkv := decodeKrmLabels_eq_kv hl
                                        rw [sortKV_of_pairwise hlv.1, hkv]
                                        cases hlfs : lfs with
                                        | nil =>
                                          rw [hlfs] at hl; cases hl
                                          simp only [List.isEmpty_nil, ite_true, isEmptyKrm, KrmFields.get, (by decide : "name" ≠ "labels"), (by decide : "namespace" ≠ "labels"), ite_false]
                                          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
                                        | cons _ _ _ =>
                                          cases hlb : labs with
                                          | nil => rw [hlb, hlfs] at hkv; cases hkv
                                          | cons _ _ => simp [isEmptyKrm]
                                      | null | bool _ | int _ | str _ | arr _ => cases hl
                                  rw [hlOut]; cases m.get "labels" <;> rfl
                                · by_cases hk3 : k = "name"
                                  · subst hk3
                                    rw [stripKrmFieldWhen_get_ne (by decide), hnm]
                                    unfold encodeKrmMetadata
                                    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                                  · by_cases hk4 : k = "namespace"
                                    · subst hk4
                                      rw [stripKrmFieldWhen_get_ne (by decide), hns]
                                      unfold encodeKrmMetadata
                                      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                                    · by_cases hk5 : k = "resourceVersion"
                                      · subst hk5
                                        rw [stripKrmFieldWhen_get_ne (by decide)]
                                        have hrOut : (encodeKrmMetadata ten { kind := rKind, name := nm, labels := labs, uid := uid, generation := gen, revision := rev }).get "resourceVersion" = m.get "resourceVersion" := by
                                          unfold encodeKrmMetadata
                                          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                                          simp only [KrmFields.get, (by decide : "name" ≠ "resourceVersion"), (by decide : "namespace" ≠ "resourceVersion"), ite_false]
                                          rw [hoptGet, ite_pos' rfl]
                                          cases hrg : m.get "resourceVersion" with
                                          | none => rw [hrg] at hr; cases hr; rw [hoptGet, ite_neg' (by decide)]; rfl
                                          | some rv =>
                                            rw [hrg] at hr; cases rv with
                                            | str s =>
                                              simp only [decKrmOptRev] at hr
                                              cases hp : parsePosIntStr s with
                                              | none => rw [hp] at hr; cases hr
                                              | some n => rw [hp] at hr; cases hr; simp [(posIntToStr_of_parsePosIntStr hp).1]
                                            | null | bool _ | int _ | arr _ | obj _ => cases hr
                                        rw [hrOut]
                                      · by_cases hk6 : k = "uid"
                                        · subst hk6
                                          rw [stripKrmFieldWhen_get_ne (by decide)]
                                          have huOut : (encodeKrmMetadata ten { kind := rKind, name := nm, labels := labs, uid := uid, generation := gen, revision := rev }).get "uid" = m.get "uid" := by
                                            unfold encodeKrmMetadata
                                            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                                            simp only [KrmFields.get, (by decide : "name" ≠ "uid"), (by decide : "namespace" ≠ "uid"), ite_false]
                                            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                                            cases hug : m.get "uid" with
                                            | none => rw [hug] at hu; cases hu; rfl
                                            | some uv =>
                                              rw [hug] at hu; cases uv with
                                              | str u => simp only [decKrmOptUID] at hu; split at hu <;> cases hu; rfl
                                              | null | bool _ | int _ | arr _ | obj _ => cases hu
                                          rw [huOut]
                                        · rw [stripKrmFieldWhen_get_ne hk2]
                                          have houtNone : (encodeKrmMetadata ten { kind := rKind, name := nm, labels := labs, uid := uid, generation := gen, revision := rev }).get k = none := by
                                            unfold encodeKrmMetadata
                                            rw [hoptGet, ite_neg' (Ne.symm hk1), hoptGet, ite_neg' (Ne.symm hk2)]
                                            simp only [KrmFields.get, Ne.symm hk3, Ne.symm hk4, ite_false]
                                            rw [hoptGet, ite_neg' (Ne.symm hk5), hoptGet, ite_neg' (Ne.symm hk6)]; rfl
                                          rw [houtNone]
                                          cases hmg : m.get k with
                                          | none => rfl
                                          | some mv =>
                                            exfalso
                                            by_cases hkOwn : k = "ownerReferences" ∧ rKind = .unit ∧ mode = .oracleProject
                                            · obtain ⟨rfl, rfl, rfl⟩ := hkOwn
                                              rw [hmg] at ho
                                              have hmem : "metadata.ownerReferences" ∈ d1 := by
                                                unfold decKrmOptOwnerRef at ho
                                                simp only [bne_self_eq_false, Bool.or_self, Bool.false_eq_true, ite_false, bind, Except.bind] at ho
                                                cases mv with
                                                | arr orArr =>
                                                  dsimp only at ho
                                                  cases hls : krmArrayToList orArr with
                                                  | nil => rw [hls] at ho; cases ho; exact List.mem_cons_self
                                                  | cons e0 et =>
                                                    cases et with
                                                    | cons _ _ => rw [hls] at ho; cases e0 <;> (cases ho; exact List.mem_cons_self)
                                                    | nil =>
                                                      rw [hls] at ho
                                                      cases e0 with
                                                      | obj refObj =>
                                                        dsimp only at ho
                                                        split at ho; · cases ho
                                                        cases h1 : refObj.get "apiVersion" with
                                                        | none => rw [h1] at ho; cases ho
                                                        | some v1 =>
                                                          cases v1 with
                                                          | str s1 =>
                                                            cases h2 : refObj.get "kind" with
                                                            | none => rw [h1, h2] at ho; cases ho
                                                            | some v2 =>
                                                              cases v2 with
                                                              | str s2 =>
                                                                cases h3 : refObj.get "name" with
                                                                | none => rw [h1, h2, h3] at ho; cases ho
                                                                | some v3 =>
                                                                  cases v3 with
                                                                  | str s3 =>
                                                                    rw [h1, h2, h3] at ho; dsimp only at ho
                                                                    split at ho
                                                                    · cases ho; exact List.mem_cons_self
                                                                    · split at ho; · cases ho
                                                                      split at ho; · cases ho
                                                                      cases hxr : checkExtraKrmFields .oracleProject "metadata.ownerReferences[0]" ["apiVersion", "kind", "name"] refObj with
                                                                      | error _ => rw [hxr] at ho; cases ho
                                                                      | ok _ => rw [hxr] at ho; cases ho
                                                                  | null | bool _ | int _ | arr _ | obj _ => rw [h1, h2, h3] at ho; cases ho
                                                              | null | bool _ | int _ | arr _ | obj _ => rw [h1, h2] at ho; cases ho
                                                          | null | bool _ | int _ | arr _ | obj _ => rw [h1] at ho; cases ho
                                                      | null | bool _ | int _ | str _ | arr _ => cases ho
                                                | null | bool _ | int _ | str _ | obj _ => cases ho
                                              have hcov := coveredBy_of_mem (p1 := [.field "metadata", .field "ownerReferences"]) (p2 := rest')
                                                (hsub _ (List.mem_append_right _ hmem)) (by decide) (by rfl)
                                              simp only [List.cons_append, List.nil_append] at hcov
                                              rw [hnotCov] at hcov; cases hcov
                                            · have hnotAllow : (if rKind == .unit && mode == .oracleProject then
                                                  ["generation", "labels", "name", "namespace", "ownerReferences", "resourceVersion", "uid"]
                                                  else ["generation", "labels", "name", "namespace", "resourceVersion", "uid"]).contains k = false := by
                                                cases hrk : rKind <;> cases hmd' : mode <;>
                                                  simp [hk1, hk2, hk3, hk4, hk5, hk6]
                                                intro heq; exact hkOwn ⟨heq, hrk, hmd'⟩
                                              have hmem := checkExtraKrmFields_mem hx hmg hnotAllow
                                              have hjd : joinDot "metadata" k = "metadata." ++ k := rfl
                                              rw [hjd] at hmem
                                              have hcov := coveredBy_of_mem (p1 := [.field "metadata", .field k]) (p2 := rest')
                                                (hsub _ (List.mem_append_left _ hmem))
                                                (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                (by simp [formatLeafPath, formatLeafPathAux])
                                              simp only [List.cons_append, List.nil_append] at hcov
                                              rw [hnotCov] at hcov; cases hcov
            · cases hmd
          | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at hmd; cases hmd
      · cases hmd
    | null | bool _ | int _ | arr _ | obj _ => rw [hns] at hmd; cases hmd

theorem decodeKrmSecretDataMap_lookup {mode : Mode} :
    ∀ {fs : KrmFields} {dm : List (String × String)} {dData : List String} {k : String},
    krmFieldsSorted fs → decodeKrmSecretDataMap mode fs = .ok (dm, dData) →
    (fs.get k = none → (kvToKrmSecretFields dm).get k = none) ∧
    (∀ v, fs.get k = some v →
      ("data." ++ k) ∈ dData ∨ (kvToKrmSecretFields dm).get k = some v)
  | .nil, dm, dData, k, _, h => by
    simp only [decodeKrmSecretDataMap, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    exact ⟨fun _ => rfl, fun _ hg => by simp [KrmFields.get] at hg⟩
  | .cons k' v' rest, dm, dData, k, hs, h => by
    simp only [decodeKrmSecretDataMap] at h; split at h; · cases h
    cases v' with
    | str sv =>
      dsimp only at h
      cases hb64 : decodeStrictCanonicalBase64 sv with
      | none => rw [hb64] at h; cases h
      | some bs =>
        rw [hb64] at h; dsimp only at h
        cases hu8 : utf8DecodeChars bs with
        | none =>
          rw [hu8] at h; dsimp only at h
          cases mode with
          | strict => cases h
          | oracleProject =>
            simp only [bind, Except.bind] at h
            cases htl : decodeKrmSecretDataMap .oracleProject rest with
            | error _ => rw [htl] at h; cases h
            | ok pair =>
              rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
              obtain ⟨ihN, ihS⟩ := decodeKrmSecretDataMap_lookup (k := k) hs.2 htl
              refine ⟨?_, ?_⟩
              · intro hg
                simp only [KrmFields.get] at hg
                split at hg
                · cases hg
                · exact ihN hg
              · intro v hg; simp only [KrmFields.get] at hg; split at hg
                · rename_i heq; subst heq; exact Or.inl List.mem_cons_self
                · rcases ihS v hg with h1 | h2
                  · exact Or.inl (List.mem_cons_of_mem _ h1)
                  · exact Or.inr h2
        | some cs =>
          rw [hu8] at h; simp only [bind, Except.bind] at h
          cases htl : decodeKrmSecretDataMap mode rest with
          | error _ => rw [htl] at h; cases h
          | ok pair =>
            rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
            obtain ⟨ihN, ihS⟩ := decodeKrmSecretDataMap_lookup (k := k) hs.2 htl
            refine ⟨?_, ?_⟩
            · intro hg; simp only [KrmFields.get] at hg; split at hg
              · cases hg
              · rename_i hne; simp [kvToKrmSecretFields, KrmFields.get, hne, ihN hg]
            · intro v hg; simp only [KrmFields.get] at hg; split at hg
              · rename_i heq; subst heq; cases hg
                exact Or.inr (by simp [kvToKrmSecretFields, KrmFields.get, secret_b64_rt_decode hb64 hu8])
              · rename_i hne
                rcases ihS v hg with h1 | h2
                · exact Or.inl h1
                · exact Or.inr (by simp [kvToKrmSecretFields, KrmFields.get, hne, h2])
    | null | bool _ | int _ | arr _ | obj _ => cases h

theorem krmArrayFindByKey_normKrmCondsArray (cType : String) : ∀ (items : KrmArray),
    krmArrayFindByKey "type" cType (normKrmCondsArray items) =
    (krmArrayFindByKey "type" cType items).map normKrmCondElem
  | .nil => rfl
  | .cons v rest => by
    cases v with
    | obj cObj =>
      simp only [normKrmCondsArray, normKrmCondElem, krmArrayFindByKey, stripKrmFieldWhen_get_ne (by decide : "type" ≠ "lastTransitionTime")]
      cases cObj.get "type" with
      | none => exact krmArrayFindByKey_normKrmCondsArray cType rest
      | some v__7 =>
        cases v__7 with
        | str s =>
          by_cases hs : s = cType
          · subst hs; simp [normKrmCondElem]
          · simp [hs, krmArrayFindByKey_normKrmCondsArray cType rest]
        | _ => exact krmArrayFindByKey_normKrmCondsArray cType rest
    | null | bool _ | int _ | str _ | arr _ =>
      simp only [normKrmCondsArray, normKrmCondElem, krmArrayFindByKey]
      exact krmArrayFindByKey_normKrmCondsArray cType rest

theorem parseKrmCondsPass1_find (cType : String) :
    ∀ {seen : List String} {items : KrmArray} {pcs : List ParsedKrmCond},
    krmArrSorted items → parseKrmCondsPass1 seen (krmArrayToList items) = .ok pcs →
    (krmArrayFindByKey "type" cType items = none ↔ ∀ pc ∈ pcs, pc.condType ≠ cType) ∧
    (∀ v, krmArrayFindByKey "type" cType items = some v →
      ∃ pc ∈ pcs, v = .obj pc.obj ∧ pc.condType = cType ∧ krmFieldsSorted pc.obj ∧
        pc.obj.get "type" = some (.str pc.condType) ∧
        pc.obj.get "status" = some (.str (encodeCondState pc.state)) ∧
        (pc.reasonStr = "" ∧ pc.obj.get "reason" = none ∨ pc.obj.get "reason" = some (.str pc.reasonStr)) ∧
        (pc.ltt = none ∧ (pc.obj.get "lastTransitionTime" = none ∨ pc.obj.get "lastTransitionTime" = some .null) ∨
         ∃ ts, pc.ltt = some ts ∧ pc.obj.get "lastTransitionTime" = some (.str ts)))
  | _, .nil, pcs, _, h => by
    simp only [krmArrayToList, parseKrmCondsPass1, Except.ok.injEq] at h; subst h
    exact ⟨⟨fun _ _ hm => (nomatch hm), fun _ => rfl⟩, fun _ hg => by cases hg⟩
  | seen, .cons v rest, pcs, hs, h => by
    cases v with
    | obj cObj =>
      simp only [krmArrayToList, parseKrmCondsPass1, bind, Except.bind] at h
      cases ht : cObj.get "type" with
      | none => rw [ht] at h; cases h
      | some tv =>
        cases tv with
        | str ct =>
          rw [ht] at h; dsimp only at h; split at h; · cases h
          split at h; · cases h
          cases hst : decKrmCondState (cObj.get "status") with
          | error _ => rw [hst] at h; cases h
          | ok st =>
            rw [hst] at h; dsimp only at h
            have hstEq : cObj.get "status" = some (.str (encodeCondState st)) := by
              unfold decKrmCondState at hst
              cases hg : cObj.get "status" with
              | none => rw [hg] at hst; cases hst
              | some v__6 =>
                cases v__6 with
                | str s =>
                  rw [hg] at hst
                  by_cases h1 : s = "True"; · subst h1; cases hst; rfl
                  by_cases h2 : s = "False"; · subst h2; cases hst; rfl
                  by_cases h3 : s = "Unknown"; · subst h3; cases hst; rfl
                  simp [h1, h2, h3] at hst
                | _ => rw [hg] at hst; cases hst
            have hcont : ∀ (rStr : String),
                (rStr = "" ∧ cObj.get "reason" = none ∨ cObj.get "reason" = some (.str rStr)) →
                (do
                  let ltt ← decKrmCondLTT (cObj.get "lastTransitionTime")
                  let tl ← parseKrmCondsPass1 (ct :: seen) (krmArrayToList rest)
                  .ok (({ obj := cObj, condType := ct, state := st, reasonStr := rStr, ltt := ltt } : ParsedKrmCond) :: tl)) = .ok pcs →
                (krmArrayFindByKey "type" cType (.cons (.obj cObj) rest) = none ↔ ∀ pc ∈ pcs, pc.condType ≠ cType) ∧
                (∀ v, krmArrayFindByKey "type" cType (.cons (.obj cObj) rest) = some v →
                  ∃ pc ∈ pcs, v = .obj pc.obj ∧ pc.condType = cType ∧ krmFieldsSorted pc.obj ∧
                    pc.obj.get "type" = some (.str pc.condType) ∧
                    pc.obj.get "status" = some (.str (encodeCondState pc.state)) ∧
                    (pc.reasonStr = "" ∧ pc.obj.get "reason" = none ∨ pc.obj.get "reason" = some (.str pc.reasonStr)) ∧
                    (pc.ltt = none ∧ (pc.obj.get "lastTransitionTime" = none ∨ pc.obj.get "lastTransitionTime" = some .null) ∨
                     ∃ ts, pc.ltt = some ts ∧ pc.obj.get "lastTransitionTime" = some (.str ts))) := by
              intro rStr hrEq h
              simp only [bind, Except.bind] at h
              cases hltt : decKrmCondLTT (cObj.get "lastTransitionTime") with
              | error _ => rw [hltt] at h; cases h
              | ok ltt =>
                rw [hltt] at h; dsimp only at h
                have hlttEq : ltt = none ∧ (cObj.get "lastTransitionTime" = none ∨ cObj.get "lastTransitionTime" = some .null) ∨
                    ∃ ts, ltt = some ts ∧ cObj.get "lastTransitionTime" = some (.str ts) := by
                  unfold decKrmCondLTT at hltt
                  cases hg : cObj.get "lastTransitionTime" with
                  | none => rw [hg] at hltt; cases hltt; exact Or.inl ⟨rfl, Or.inl rfl⟩
                  | some lv =>
                    rw [hg] at hltt; cases lv with
                    | null => cases hltt; exact Or.inl ⟨rfl, Or.inr rfl⟩
                    | str ts =>
                      dsimp only at hltt; split at hltt
                      · cases hltt; exact Or.inr ⟨ts, rfl, rfl⟩
                      · cases hltt
                    | bool _ | int _ | arr _ | obj _ => cases hltt
                cases htl : parseKrmCondsPass1 (ct :: seen) (krmArrayToList rest) with
                | error _ => rw [htl] at h; cases h
                | ok tl =>
                  rw [htl] at h; cases h
                  obtain ⟨ihN, ihS⟩ := parseKrmCondsPass1_find cType hs.2 htl
                  simp only [krmArrayFindByKey, ht]
                  by_cases hct : ct = cType
                  · subst hct; simp only [beq_self_eq_true, ite_true]
                    refine ⟨⟨(fun h1 => by cases h1), fun hall => absurd rfl (hall _ List.mem_cons_self)⟩, ?_⟩
                    intro w hw; cases hw
                    exact ⟨_, List.mem_cons_self, rfl, rfl, hs.1.1, ht, hstEq, hrEq, hlttEq⟩
                  · simp only [beq_iff_eq, hct, ite_false]
                    refine ⟨⟨fun h1 pc hpc => ?_, fun hall => ihN.mpr (fun pc hpc => hall pc (List.mem_cons_of_mem _ hpc))⟩, ?_⟩
                    · rcases List.mem_cons.mp hpc with rfl | hpct
                      · exact hct
                      · exact ihN.mp h1 pc hpct
                    · intro w hw
                      obtain ⟨pc, hpc, hrest⟩ := ihS w hw
                      exact ⟨pc, List.mem_cons_of_mem _ hpc, hrest⟩
            cases hrg : cObj.get "reason" with
            | none => rw [hrg] at h; exact hcont "" (Or.inl ⟨rfl, hrg⟩) h
            | some rv =>
              rw [hrg] at h
              cases rv with
              | str r => exact hcont r (Or.inr hrg) h
              | null | bool _ | int _ | arr _ | obj _ => cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [ht] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [krmArrayToList, parseKrmCondsPass1] at h

theorem projectKrmCondsPass2_lookup {mode : Mode} :
    ∀ {pcs : List ParsedKrmCond} {cs : List CondIR} {dc : List String},
    projectKrmCondsPass2 mode pcs = .ok (cs, dc) →
    (∀ c ∈ cs, ∃ pc ∈ pcs, pc.condType = c.condType) ∧
    (∀ pc ∈ pcs,
      ("status.conditions." ++ pc.condType) ∈ dc ∨
      ∃ c ∈ cs, c.condType = pc.condType ∧ c.state = pc.state ∧ c.reason = pc.reasonStr ∧
        (∀ k v, pc.obj.get k = some v → ["lastTransitionTime", "reason", "status", "type"].contains k = false →
          ("status.conditions." ++ pc.condType ++ "." ++ k) ∈ dc) ∧
        (c.since = pc.ltt ∨ ("status.conditions." ++ pc.condType ++ ".lastTransitionTime") ∈ dc))
  | [], cs, dc, h => by
    simp only [projectKrmCondsPass2, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    exact ⟨fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | pc :: rest, cs, dc, h => by
    simp only [projectKrmCondsPass2, bind, Except.bind] at h
    split at h
    · cases mode with
      | strict => cases h
      | oracleProject =>
        cases htl : projectKrmCondsPass2 .oracleProject rest with
        | error _ => rw [htl] at h; cases h
        | ok pair =>
          rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
          obtain ⟨ih1, ih2⟩ := projectKrmCondsPass2_lookup htl
          refine ⟨fun c hc => let ⟨q, hq, hqe⟩ := ih1 c hc; ⟨q, List.mem_cons_of_mem _ hq, hqe⟩, fun q hq => ?_⟩
          rcases List.mem_cons.mp hq with rfl | hqt
          · exact Or.inl List.mem_cons_self
          · rcases ih2 q hqt with h1 | ⟨c, hc, h1, h2, h3, h4, h5⟩
            · exact Or.inl (List.mem_cons_of_mem _ h1)
            · exact Or.inr ⟨c, hc, h1, h2, h3, fun k v hg hn => List.mem_cons_of_mem _ (h4 k v hg hn),
                h5.imp id (List.mem_cons_of_mem _)⟩
    · split at h
      · cases mode with
        | strict => cases h
        | oracleProject =>
          cases htl : projectKrmCondsPass2 .oracleProject rest with
          | error _ => rw [htl] at h; cases h
          | ok pair =>
            rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
            obtain ⟨ih1, ih2⟩ := projectKrmCondsPass2_lookup htl
            refine ⟨fun c hc => let ⟨q, hq, hqe⟩ := ih1 c hc; ⟨q, List.mem_cons_of_mem _ hq, hqe⟩, fun q hq => ?_⟩
            rcases List.mem_cons.mp hq with rfl | hqt
            · exact Or.inl List.mem_cons_self
            · rcases ih2 q hqt with h1 | ⟨c, hc, h1, h2, h3, h4, h5⟩
              · exact Or.inl (List.mem_cons_of_mem _ h1)
              · exact Or.inr ⟨c, hc, h1, h2, h3, fun k v hg hn => List.mem_cons_of_mem _ (h4 k v hg hn),
                  h5.imp id (List.mem_cons_of_mem _)⟩
      · cases hx : checkExtraKrmFields mode ("status.conditions." ++ pc.condType) ["lastTransitionTime", "reason", "status", "type"] pc.obj with
        | error _ => rw [hx] at h; cases h
        | ok d0 =>
          rw [hx] at h; dsimp only at h
          have hcont : ∀ (since : Option String) (dLtt : List String),
              (since = pc.ltt ∨ ("status.conditions." ++ pc.condType ++ ".lastTransitionTime") ∈ dLtt) →
              (do
                let (tl, dtl) ← projectKrmCondsPass2 mode rest
                .ok (({ condType := pc.condType, state := pc.state, reason := pc.reasonStr, since := since } : CondIR) :: tl,
                  d0 ++ dLtt ++ dtl)) = .ok (cs, dc) →
              (∀ c ∈ cs, ∃ pc' ∈ pc :: rest, pc'.condType = c.condType) ∧
              (∀ pc' ∈ pc :: rest,
                ("status.conditions." ++ pc'.condType) ∈ dc ∨
                ∃ c ∈ cs, c.condType = pc'.condType ∧ c.state = pc'.state ∧ c.reason = pc'.reasonStr ∧
                  (∀ k v, pc'.obj.get k = some v → ["lastTransitionTime", "reason", "status", "type"].contains k = false →
                    ("status.conditions." ++ pc'.condType ++ "." ++ k) ∈ dc) ∧
                  (c.since = pc'.ltt ∨ ("status.conditions." ++ pc'.condType ++ ".lastTransitionTime") ∈ dc)) := by
            intro since dLtt hsn h
            simp only [bind, Except.bind] at h
            cases htl : projectKrmCondsPass2 mode rest with
            | error _ => rw [htl] at h; cases h
            | ok pair =>
              rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
              obtain ⟨ih1, ih2⟩ := projectKrmCondsPass2_lookup htl
              refine ⟨fun c hc => ?_, fun q hq => ?_⟩
              · rcases List.mem_cons.mp hc with rfl | hct
                · exact ⟨pc, List.mem_cons_self, rfl⟩
                · obtain ⟨q, hq, hqe⟩ := ih1 c hct; exact ⟨q, List.mem_cons_of_mem _ hq, hqe⟩
              · rcases List.mem_cons.mp hq with rfl | hqt
                · refine Or.inr ⟨_, List.mem_cons_self, rfl, rfl, rfl, ?_, ?_⟩
                  · intro k v hg hnot
                    have hm := checkExtraKrmFields_mem hx hg hnot
                    have hjd : joinDot ("status.conditions." ++ q.condType) k = "status.conditions." ++ q.condType ++ "." ++ k := by
                      unfold joinDot
                      have hne : ("status.conditions." ++ q.condType == "") = false := by
                        rw [beq_eq_false_iff_ne]; intro heq; have := congrArg String.toList heq; simp [String.toList_append] at this
                      simp [hne]
                    rw [hjd] at hm
                    exact List.mem_append_left _ (List.mem_append_left _ hm)
                  · exact hsn.imp id (fun hm => List.mem_append_left _ (List.mem_append_right _ hm))
                · rcases ih2 q hqt with h1 | ⟨c, hc, h1, h2, h3, h4, h5⟩
                  · exact Or.inl (List.mem_append_right _ h1)
                  · exact Or.inr ⟨c, List.mem_cons_of_mem _ hc, h1, h2, h3,
                      fun k v hg hn => List.mem_append_right _ (h4 k v hg hn),
                      h5.imp id (List.mem_append_right _)⟩
          cases hltt : pc.ltt with
          | none => rw [hltt] at h; exact hcont none [] (Or.inl hltt.symm) h
          | some ts =>
            rw [hltt] at h; dsimp only at h
            split at h
            · exact hcont (some ts) [] (Or.inl hltt.symm) h
            · cases mode with
              | strict => cases h
              | oracleProject => exact hcont none ["status.conditions." ++ pc.condType ++ ".lastTransitionTime"] (Or.inr List.mem_cons_self) h

theorem leafAtAux_conds {mode : Mode} {condOpt : Option KrmValue}
    {conds : List CondIR} {dCond dropped : List String}
    (hct : ∀ v, condOpt = some v → krmTreeSorted v)
    (hdc : decKrmOptConds mode condOpt = .ok (conds, dCond))
    (hsub : ∀ d ∈ dCond, d ∈ dropped) :
    ∀ rest, coveredBy dropped (.field "status" :: .field "conditions" :: rest) = false →
      (match condOpt.map (fun cv => match cv with | .arr xs => KrmValue.arr (normKrmCondsArray xs) | x => x) with
       | some w => if isEmptyKrm w then none else leafAtAux ["conditions", "status"] w rest
       | none => none) =
      (match (if conds.isEmpty then none else some (KrmValue.arr (encodeKrmConds conds))) with
       | some w => leafAtAux ["conditions", "status"] w rest
       | none => none) := by
  have hvc : ValidConds conds := decKrmOptConds_valid hdc
  have hndOut : ((sortConds conds).map CondIR.condType).Nodup := by
    rw [sortConds_of_pairwise hvc.1]; exact pairwise_strLt_nodup_key CondIR.condType hvc.1
  intro rest hnotCov
  cases hco : condOpt with
  | none =>
    rw [hco] at hdc; cases hdc; rfl
  | some cv =>
    rw [hco] at hdc
    cases cv with
    | arr items =>
      cases items with
      | nil => cases hdc; simp [normKrmCondsArray, isEmptyKrm]
      | cons x xs =>
        simp only [Option.map_some, normKrmCondsArray, isEmptyKrm, Bool.false_eq_true, ite_false]
        cases rest with
        | nil => cases conds.isEmpty <;> rfl
        | cons seg rest' =>
          cases seg with
          | field _ | idx _ => cases conds.isEmpty <;> simp [leafAtAux, keyedArrayFieldFor]
          | keyed cType =>
            simp only [leafAtAux, keyedArrayFieldFor]
            have hArrS : krmArrSorted (.cons x xs) := hct (.arr (.cons x xs)) hco
            unfold decKrmOptConds at hdc; simp only [bind, Except.bind] at hdc
            cases hp1 : parseKrmCondsPass1 [] (krmArrayToList (.cons x xs)) with
            | error _ => rw [hp1] at hdc; cases hdc
            | ok pcs =>
              rw [hp1] at hdc; dsimp only at hdc
              cases hp2 : projectKrmCondsPass2 mode pcs with
              | error _ => rw [hp2] at hdc; cases hdc
              | ok pair =>
                rw [hp2] at hdc; rcases pair with ⟨cs0, dc0⟩; cases hdc
                obtain ⟨hfindN, hfindS⟩ := parseKrmCondsPass1_find cType hArrS hp1
                obtain ⟨hprojB, hprojF⟩ := projectKrmCondsPass2_lookup hp2
                have hfindNorm : krmArrayFindByKey "type" cType (.cons (normKrmCondElem x) (normKrmCondsArray xs)) =
                    (krmArrayFindByKey "type" cType (.cons x xs)).map normKrmCondElem :=
                  krmArrayFindByKey_normKrmCondsArray cType (.cons x xs)
                rw [hfindNorm]
                cases hf : krmArrayFindByKey "type" cType (.cons x xs) with
                | none =>
                  have hnotIn : ∀ pc ∈ pcs, pc.condType ≠ cType := hfindN.mp hf
                  have hnoneOut : krmArrayFindByKey "type" cType (encodeKrmConds (sortConds cs0)) = none := by
                    unfold encodeKrmConds
                    apply krmArrayFindByKey_listToKrmArray_none
                    intro c hc
                    rw [sortConds_of_pairwise hvc.1] at hc
                    obtain ⟨pc, hpc, hpeq⟩ := hprojB c ((mem_sortConds cs0 c).mp hc)
                    refine ⟨_, c.condType, rfl, ?_, fun heq => hnotIn pc hpc (hpeq.trans heq)⟩
                    cases c.since <;> simp [optKrm, KrmFields.get]
                  cases (sortConds cs0).isEmpty <;> simp [leafAtAux, keyedArrayFieldFor, hnoneOut]
                | some v =>
                  obtain ⟨pc, hpc, rfl, hpcT, hpcS, hpcTypeG, hpcStG, hpcReasG, hpcLttG⟩ := hfindS v hf
                  rcases hprojF pc hpc with hdropAll | ⟨c, hc0, hcT, hcSt, hcReas, hcExt, hcSn⟩
                  · exfalso
                    have hcov := coveredBy_of_mem (p1 := [.field "status", .field "conditions", .keyed cType]) (p2 := rest')
                      (hsub _ (hpcT ▸ hdropAll))
                      (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                      (by simp [formatLeafPath, formatLeafPathAux])
                    simp only [List.cons_append, List.nil_append] at hcov
                    rw [hnotCov] at hcov; cases hcov
                  · have hcIn : c ∈ sortConds cs0 := (mem_sortConds cs0 c).mpr hc0
                    have hneEmpty : (sortConds cs0).isEmpty = false := by
                      cases h : sortConds cs0 with | nil => rw [h] at hcIn; cases hcIn | cons _ _ => rfl
                    have hfindOut : krmArrayFindByKey "type" cType (encodeKrmConds (sortConds cs0)) = some (encodeKrmCond c) := by
                      unfold encodeKrmConds
                      rw [sortConds_of_pairwise hvc.1]
                      apply krmArrayFindByKey_listToKrmArray_some "type" cType CondIR.condType encodeKrmCond
                        (by rw [sortConds_of_pairwise hvc.1] at hndOut; exact hndOut)
                        (fun q _ => ⟨_, rfl, by cases q.since <;> simp [optKrm, KrmFields.get]⟩)
                        hcIn (hcT.trans hpcT)
                    simp only [Option.map_some, hneEmpty, Bool.false_eq_true, ite_false, leafAtAux, keyedArrayFieldFor, hfindOut]
                    cases rest' with
                    | nil => rfl
                    | cons seg2 rest2 =>
                      cases seg2 with
                      | idx _ | keyed _ => rfl
                      | field k =>
                        simp only [normKrmCondElem, encodeKrmCond, leafAtAux]
                        have hkd : pc.obj.keysDistinct = true := krmFieldsSorted_keysDistinct hpcS
                        by_cases hk1 : k = "type"
                        · subst hk1
                          rw [stripKrmFieldWhen_get_ne (by decide), hpcTypeG, ← hcT]
                          cases c.since <;> simp [optKrm, KrmFields.get]
                        · by_cases hk2 : k = "status"
                          · subst hk2
                            rw [stripKrmFieldWhen_get_ne (by decide), hpcStG, ← hcSt]
                            cases c.since <;> simp [optKrm, KrmFields.get]
                          · by_cases hk3 : k = "reason"
                            · subst hk3
                              rw [stripKrmFieldWhen_get_ne (by decide)]
                              have hpcReasNe : pc.reasonStr ≠ "" := by
                                have hvr := (hvc.2 c hcIn).reasonOk
                                intro heq; rw [hcReas, heq] at hvr; revert hvr; decide
                              rcases hpcReasG with ⟨heq, _⟩ | hrg
                              · exact absurd heq hpcReasNe
                              · rw [hrg, ← hcReas]; cases c.since <;> simp [optKrm, KrmFields.get]
                            · by_cases hk4 : k = "lastTransitionTime"
                              · subst hk4
                                rw [stripKrmFieldWhen_get_self "lastTransitionTime" isNullKrm hkd]
                                rcases hcSn with hsnEq | hdropLtt
                                · have hgltt : (match pc.obj.get "lastTransitionTime" with
                                      | some w => if isNullKrm w then none else some w | none => none) = c.since.map KrmValue.str := by
                                    rw [hsnEq]
                                    rcases hpcLttG with ⟨hlN, h1 | h2⟩ | ⟨ts, hlS, h3⟩
                                    · rw [hlN, h1]; rfl
                                    · rw [hlN, h2]; rfl
                                    · rw [hlS, h3]; rfl
                                  cases hlt_ : pc.obj.get "lastTransitionTime" with | none => rw [hlt_] at hgltt; dsimp only at hgltt ⊢; cases hs_ : c.since <;> simp [hs_, optKrm, KrmFields.get] at hgltt ⊢ | some _ => rw [hlt_] at hgltt; dsimp only at hgltt ⊢; rw [hgltt]; cases c.since <;> simp [optKrm, KrmFields.get]
                                  -- (closed above)
                                · exfalso
                                  have hcov := coveredBy_of_mem (p1 := [.field "status", .field "conditions", .keyed cType, .field "lastTransitionTime"]) (p2 := rest2)
                                    (hsub _ (hpcT ▸ hdropLtt))
                                    (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                    (by simp [formatLeafPath, formatLeafPathAux]; rw [String.append_assoc]; rfl)
                                  simp only [List.cons_append, List.nil_append] at hcov
                                  rw [hnotCov] at hcov; cases hcov
                              · rw [stripKrmFieldWhen_get_ne hk4]
                                have houtN : (optKrm "lastTransitionTime" (c.since.map KrmValue.str)
                                    (.cons "reason" (.str c.reason) (.cons "status" (.str (encodeCondState c.state)) (.cons "type" (.str c.condType) .nil)))).get k = none := by
                                  cases c.since <;> simp [optKrm, KrmFields.get, Ne.symm hk1, Ne.symm hk2, Ne.symm hk3, Ne.symm hk4]
                                rw [houtN]
                                cases hpg : pc.obj.get k with
                                | none => rfl
                                | some pv =>
                                  exfalso
                                  have hnotA : ["lastTransitionTime", "reason", "status", "type"].contains k = false := by
                                    simp [hk1, hk2, hk3, hk4]
                                  have hmem := hcExt k pv hpg hnotA
                                  have hcov := coveredBy_of_mem (p1 := [.field "status", .field "conditions", .keyed cType, .field k]) (p2 := rest2)
                                    (hsub _ (hpcT ▸ hmem))
                                    (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                    (by simp [formatLeafPath, formatLeafPathAux])
                                  simp only [List.cons_append, List.nil_append] at hcov
                                  rw [hnotCov] at hcov; cases hcov
    | null | bool _ | int _ | str _ | obj _ => cases hdc

theorem leafAtAux_wlStatus {mode : Mode} {stOpt : Option KrmValue}
    {st : Option WorkloadStatusIR} {dSt dropped : List String}
    (hstT : ∀ v, stOpt = some v → krmTreeSorted v)
    (hdec : decKrmOptWlStatus mode stOpt = .ok (st, dSt))
    (hsub : ∀ d ∈ dSt, d ∈ dropped) :
    ∀ rest, coveredBy dropped (.field "status" :: rest) = false →
      (match stOpt.map (fun stv => match stv with
          | .obj stObj =>
            let st1 := updateKrmField "conditions" (fun cv => match cv with | .arr xs => .arr (normKrmCondsArray xs) | x => x) stObj
            KrmValue.obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)
          | x => x) with
       | some w => if isEmptyKrm w then none else leafAtAux ["status"] w rest
       | none => none) =
      (match st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none) with
       | some w => leafAtAux ["status"] w rest
       | none => none) := by
  have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
      (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
  intro rest hnotCov
  cases hso : stOpt with
  | none => rw [hso] at hdec; cases hdec; rfl
  | some stv =>
    rw [hso] at hdec
    cases stv with
    | obj stObj =>
      have hstS := hstT (.obj stObj) hso
      have hstKD : stObj.keysDistinct = true := krmFieldsSorted_keysDistinct hstS.1
      unfold decKrmOptWlStatus decodeKrmReplicaSetStatus at hdec
      simp only [bind, Except.bind] at hdec
      cases ho : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (stObj.get "observedGeneration") with
      | error _ => rw [ho] at hdec; cases hdec
      | ok obs =>
        rw [ho] at hdec; dsimp only at hdec
        cases hc : decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (stObj.get "replicas") with
        | error _ => rw [hc] at hdec; cases hdec
        | ok cur =>
          rw [hc] at hdec; dsimp only at hdec
          cases hr : decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (stObj.get "readyReplicas") with
          | error _ => rw [hr] at hdec; cases hdec
          | ok rdy =>
            rw [hr] at hdec; dsimp only at hdec
            cases hx : checkExtraKrmFields mode "status" ["conditions", "observedGeneration", "readyReplicas", "replicas"] stObj with
            | error _ => rw [hx] at hdec; cases hdec
            | ok d0 =>
              rw [hx] at hdec; dsimp only at hdec
              cases hcs : decKrmOptConds mode (stObj.get "conditions") with
              | error _ => rw [hcs] at hdec; cases hdec
              | ok csp =>
                rw [hcs] at hdec; rcases csp with ⟨conds, d1⟩; cases hdec
                let res : WorkloadStatusIR := { observedGeneration := obs, conditions := conds, currentUnits := cur, readyUnits := rdy }
                have hobsG : stObj.get "observedGeneration" = obs.map KrmValue.int := by
                  cases hg : stObj.get "observedGeneration" with
                  | none => rw [hg] at ho; cases ho; rfl
                  | some v =>
                    rw [hg] at ho
                    cases v with
                    | int n => simp only [decKrmOptIntRange] at ho; split at ho <;> cases ho; rfl
                    | null | bool _ | str _ | arr _ | obj _ => cases ho
                have hcurG : stObj.get "replicas" = cur.map KrmValue.int := by
                  cases hg : stObj.get "replicas" with
                  | none => rw [hg] at hc; cases hc; rfl
                  | some v =>
                    rw [hg] at hc
                    cases v with
                    | int n => simp only [decKrmOptIntRange] at hc; split at hc <;> cases hc; rfl
                    | null | bool _ | str _ | arr _ | obj _ => cases hc
                have hrdyG : stObj.get "readyReplicas" = rdy.map KrmValue.int := by
                  cases hg : stObj.get "readyReplicas" with
                  | none => rw [hg] at hr; cases hr; rfl
                  | some v =>
                    rw [hg] at hr
                    cases v with
                    | int n => simp only [decKrmOptIntRange] at hr; split at hr <;> cases hr; rfl
                    | null | bool _ | str _ | arr _ | obj _ => cases hr
                let st1 := updateKrmField "conditions" (fun cv => match cv with | .arr xs => .arr (normKrmCondsArray xs) | x => x) stObj
                have hst1KD : st1.keysDistinct = true := updateKrmField_keysDistinct _ _ hstKD
                have hlhs : (if isEmptyKrm (KrmValue.obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)) then none
                    else leafAtAux ["status"] (.obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)) rest) =
                    leafAtAux ["status"] (.obj st1) rest := by
                  cases he : isEmptyKrm (KrmValue.obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)) with
                  | true =>
                    simp only [ite_true]
                    rw [← leafAtAux_stripKrmFieldWhen_isEmptyKrm ["status"] "conditions" hst1KD rest,
                      leafAtAux_isEmptyKrm_none ["status"] he rest]
                  | false =>
                    simp only [Bool.false_eq_true, ite_false]
                    exact leafAtAux_stripKrmFieldWhen_isEmptyKrm ["status"] "conditions" hst1KD rest
                have hrhs : (match (if hasWorkloadStatusData res then some res else none).bind
                      (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none) with
                    | some w => leafAtAux ["status"] w rest | none => none) =
                    leafAtAux ["status"] (.obj (encodeKrmReplicaSetStatus res)) rest := by
                  cases hh : hasWorkloadStatusData res with
                  | true => simp [hh]
                  | false =>
                    have hnil : encodeKrmReplicaSetStatus res = .nil := by
                      unfold hasWorkloadStatusData at hh; unfold encodeKrmReplicaSetStatus
                      generalize res.observedGeneration = o_ at hh ⊢
                      generalize res.conditions.isEmpty = c_ at hh ⊢
                      generalize res.currentUnits = u_ at hh ⊢
                      generalize res.readyUnits = r_ at hh ⊢
                      cases o_ <;> cases c_ <;> cases u_ <;> cases r_ <;> simp [optKrm] at hh ⊢
                    simp [hnil, leafAtAux_isEmptyKrm_none ["status"] (v := .obj .nil) rfl rest]
                simp only [Option.map_some]
                rw [hlhs, hrhs]
                cases rest with
                | nil => rfl
                | cons seg rest' =>
                  cases seg with
                  | idx _ | keyed _ => rfl
                  | field k =>
                    simp only [leafAtAux]
                    by_cases hk1 : k = "conditions"
                    · subst hk1
                      have hcl := leafAtAux_conds (fun v hv => krmFldsTreeSorted_get hstS.2 hv) hcs
                        (fun d hd => hsub d (List.mem_append_right _ hd)) rest' hnotCov
                      have h2 : (encodeKrmReplicaSetStatus res).get "conditions" =
                          if conds.isEmpty then none else some (.arr (encodeKrmConds conds)) := by
                        unfold encodeKrmReplicaSetStatus
                        rw [hoptGet, ite_pos' rfl]
                        cases conds.isEmpty with
                        | false => rfl
                        | true => simp only [ite_true]; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
                      refine Eq.trans ?_ (hcl.trans ?_)
                      · unfold st1; rw [updateKrmField_get_self]
                        cases stObj.get "conditions" with
                        | none => rfl
                        | some cv =>
                          cases cv with
                          | arr xs =>
                            simp only [Option.map_some]
                            cases he : isEmptyKrm (.arr (normKrmCondsArray xs)) with
                            | false => simp only [Bool.false_eq_true, ite_false]
                            | true => simp only [ite_true]; exact leafAtAux_isEmptyKrm_none _ he rest'
                          | obj fs =>
                            simp only [Option.map_some]
                            cases he : isEmptyKrm (.obj fs) with
                            | false => simp only [Bool.false_eq_true, ite_false]
                            | true => simp only [ite_true]; exact leafAtAux_isEmptyKrm_none _ he rest'
                          | null | bool _ | int _ | str _ => rfl
                      · rw [h2]; cases conds.isEmpty <;> rfl
                    · by_cases hk2 : k = "observedGeneration"
                      · subst hk2
                        have h1 : st1.get "observedGeneration" = obs.map KrmValue.int := by
                          unfold st1; rw [updateKrmField_get_ne (by decide), hobsG]
                        have h2 : (encodeKrmReplicaSetStatus res).get "observedGeneration" = obs.map KrmValue.int := by
                          unfold encodeKrmReplicaSetStatus
                          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                          cases obs with | some _ => rfl | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
                        rw [h1, h2]
                      · by_cases hk3 : k = "readyReplicas"
                        · subst hk3
                          have h1 : st1.get "readyReplicas" = rdy.map KrmValue.int := by
                            unfold st1; rw [updateKrmField_get_ne (by decide), hrdyG]
                          have h2 : (encodeKrmReplicaSetStatus res).get "readyReplicas" = rdy.map KrmValue.int := by
                            unfold encodeKrmReplicaSetStatus
                            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                            cases rdy with | some _ => rfl | none => rw [hoptGet, ite_neg' (by decide)]; rfl
                          rw [h1, h2]
                        · by_cases hk4 : k = "replicas"
                          · subst hk4
                            have h1 : st1.get "replicas" = cur.map KrmValue.int := by
                              unfold st1; rw [updateKrmField_get_ne (by decide), hcurG]
                            have h2 : (encodeKrmReplicaSetStatus res).get "replicas" = cur.map KrmValue.int := by
                              unfold encodeKrmReplicaSetStatus
                              rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                              cases cur <;> rfl
                            rw [h1, h2]
                          · have h1 : st1.get k = stObj.get k := updateKrmField_get_ne hk1 _ _
                            have h2 : (encodeKrmReplicaSetStatus res).get k = none := by
                              unfold encodeKrmReplicaSetStatus
                              rw [hoptGet, ite_neg' (Ne.symm hk1), hoptGet, ite_neg' (Ne.symm hk2), hoptGet, ite_neg' (Ne.symm hk3), hoptGet, ite_neg' (Ne.symm hk4)]; rfl
                            rw [h1, h2]
                            cases hg : stObj.get k with
                            | none => rfl
                            | some sv =>
                              exfalso
                              have hnotA : ["conditions", "observedGeneration", "readyReplicas", "replicas"].contains k = false := by
                                simp [hk1, hk2, hk3, hk4]
                              have hmem := checkExtraKrmFields_mem hx hg hnotA
                              have hjd : joinDot "status" k = "status." ++ k := rfl
                              rw [hjd] at hmem
                              have hcov := coveredBy_of_mem (p1 := [.field "status", .field k]) (p2 := rest')
                                (hsub _ (List.mem_append_left _ hmem))
                                (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                (by simp [formatLeafPath, formatLeafPathAux])
                              simp only [List.cons_append, List.nil_append] at hcov
                              rw [hnotCov] at hcov; cases hcov
    | null | bool _ | int _ | str _ | arr _ => cases hdec

theorem parseKrmCSState_props {sObj : KrmFields} {sk : KrmCSStateKind}
    (h : parseKrmCSState sObj = .ok sk) :
    (sk = .none → sObj.get "running" = none ∧ sObj.get "terminated" = none ∧ sObj.get "waiting" = none) ∧
    (∀ rObj, sk = .running rObj → sObj.get "running" = some (.obj rObj) ∧ sObj.get "terminated" = none ∧ sObj.get "waiting" = none) ∧
    (∀ tObj ec, sk = .terminated tObj ec → sObj.get "running" = none ∧ sObj.get "terminated" = some (.obj tObj) ∧ sObj.get "waiting" = none ∧ tObj.get "exitCode" = some (.int ec)) ∧
    (∀ wObj, sk = .waiting wObj → sObj.get "running" = none ∧ sObj.get "terminated" = none ∧ sObj.get "waiting" = some (.obj wObj)) := by
  unfold parseKrmCSState at h; dsimp only at h
  cases hr : sObj.get "running" <;> cases ht : sObj.get "terminated" <;> cases hw : sObj.get "waiting"
  all_goals (rw [hr, ht, hw] at h; simp only [Option.isSome_none, Option.isSome_some, Bool.false_eq_true, ite_true, ite_false] at h)
  · rw [ite_neg' (by decide)] at h; cases h
    exact ⟨fun _ => ⟨rfl, rfl, rfl⟩, fun _ hc => (nomatch hc), fun _ _ hc => (nomatch hc), fun _ hc => nomatch hc⟩
  · rw [ite_neg' (by decide)] at h; rename_i wv; cases wv <;> try (cases h; done)
    cases h; exact ⟨fun hc => (nomatch hc), fun _ hc => (nomatch hc), fun _ _ hc => (nomatch hc), fun _ hc => by cases hc; exact ⟨rfl, rfl, rfl⟩⟩
  · rw [ite_neg' (by decide)] at h; rename_i tv; cases tv <;> try (cases h; done)
    rename_i tObj; dsimp only at h
    cases hec : tObj.get "exitCode" with
    | none => rw [hec] at h; cases h
    | some ev =>
      rw [hec] at h; cases ev <;> try (cases h; done)
      dsimp only at h; split at h <;> try (cases h; done)
      cases h; exact ⟨fun hc => (nomatch hc), fun _ hc => (nomatch hc), fun _ _ hc => by cases hc; exact ⟨rfl, rfl, rfl, hec⟩, fun _ hc => nomatch hc⟩
  · rw [ite_pos' (by decide)] at h; cases h
  · rw [ite_neg' (by decide)] at h; rename_i rv; cases rv <;> try (cases h; done)
    cases h; exact ⟨fun hc => (nomatch hc), fun _ hc => by cases hc; exact ⟨rfl, rfl, rfl⟩, fun _ _ hc => (nomatch hc), fun _ hc => nomatch hc⟩
  · rw [ite_pos' (by decide)] at h; cases h
  · rw [ite_pos' (by decide)] at h; cases h
  · rw [ite_pos' (by decide)] at h; cases h

def ParsedKrmCSValid (p : ParsedKrmCS) : Prop :=
  p.obj.get "name" = some (.str p.name) ∧
  p.obj.get "restartCount" = p.restartCount.map KrmValue.int ∧
  (p.stateObj = none → p.obj.get "state" = none ∧ p.stateKind = .none) ∧
  (∀ sObj, p.stateObj = some sObj → p.obj.get "state" = some (.obj sObj) ∧ parseKrmCSState sObj = .ok p.stateKind) ∧
  ((match p.stateKind with | .terminated _ _ => false | _ => true) = true →
    (p.lastStateObj = none → p.obj.get "lastState" = none ∧ p.lastTerm = none) ∧
    (∀ lsObj, p.lastStateObj = some lsObj →
      p.obj.get "lastState" = some (.obj lsObj) ∧
      (p.lastTerm = none → lsObj.get "terminated" = none) ∧
      (∀ tObj ec, p.lastTerm = some (tObj, ec) → lsObj.get "terminated" = some (.obj tObj) ∧ tObj.get "exitCode" = some (.int ec))))

theorem parseKrmCSPass1_props :
    ∀ {seen : List String} {items : KrmArray} {parsed : List ParsedKrmCS},
    parseKrmCSPass1 seen (krmArrayToList items) = .ok parsed →
    (∀ p ∈ parsed, p.name ∉ seen) ∧
    (parsed.map ParsedKrmCS.name).Nodup ∧
    (∀ p ∈ parsed, ParsedKrmCSValid p) ∧
    (parsed = [] ↔ items = .nil) ∧
    (∀ cName, krmArrayFindByKey "name" cName items = none → ∀ p ∈ parsed, p.name ≠ cName) ∧
    (∀ cName v, krmArrayFindByKey "name" cName items = some v →
      ∃ p ∈ parsed, v = .obj p.obj ∧ p.name = cName)
  | _, .nil, parsed, h => by
    simp only [krmArrayToList, parseKrmCSPass1, Except.ok.injEq] at h
    subst h
    exact ⟨fun _ hm => (nomatch hm), List.Pairwise.nil, fun _ hm => (nomatch hm),
      ⟨fun _ => rfl, fun _ => rfl⟩, fun _ _ _ hm => (nomatch hm), fun _ _ hg => by cases hg⟩
  | seen, .cons it rest, parsed, h => by
    cases it with
    | obj csObj =>
      simp only [krmArrayToList, parseKrmCSPass1, bind, Except.bind] at h
      cases hcn : csObj.get "name" with
      | none => rw [hcn] at h; cases h
      | some nv =>
        rw [hcn] at h
        cases nv with
        | str cName =>
          dsimp only at h; split at h; · cases h
          split at h; · cases h
          rename_i hnotSeen
          have hns : cName ∉ seen := by
            intro hm; exact hnotSeen (List.contains_iff_mem.mpr hm)
          cases hrc : decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (csObj.get "restartCount") with
          | error _ => rw [hrc] at h; cases h
          | ok rc =>
            rw [hrc] at h; dsimp only at h
            have hrcG : csObj.get "restartCount" = rc.map KrmValue.int := by
              cases hg : csObj.get "restartCount" with
              | none => rw [hg] at hrc; cases hrc; rfl
              | some v =>
                rw [hg] at hrc; cases v <;> try (cases hrc; done)
                simp only [decKrmOptIntRange] at hrc; split at hrc <;> cases hrc; rfl
            have hStepSt : ∀ (stateObj : Option KrmFields) (stateKind : KrmCSStateKind),
                (stateObj = none → csObj.get "state" = none ∧ stateKind = .none) →
                (∀ sObj, stateObj = some sObj → csObj.get "state" = some (.obj sObj) ∧ parseKrmCSState sObj = .ok stateKind) →
                (do
                  let isTerm := match stateKind with | .terminated _ _ => true | _ => false
                  let (lastStateObj, lastTerm) : Option KrmFields × Option (KrmFields × Int) ←
                    if isTerm then Except.ok (none, none)
                    else
                      match csObj.get "lastState" with
                      | none => Except.ok (none, none)
                      | some (.obj lsObj) =>
                        match lsObj.get "terminated" with
                        | none => Except.ok (some lsObj, none)
                        | some (.obj tObj) =>
                          match tObj.get "exitCode" with
                          | some (.int ec) =>
                            if Nayutar.OrderedSet.inInt64 ec then Except.ok (some lsObj, some (tObj, ec))
                            else Except.error Error.malformed
                          | _ => Except.error Error.malformed
                        | some _ => Except.error Error.malformed
                      | some _ => Except.error Error.malformed
                  let tl ← parseKrmCSPass1 (cName :: seen) (krmArrayToList rest)
                  Except.ok ({ obj := csObj, name := cName, restartCount := rc,
                               stateObj := stateObj, stateKind := stateKind,
                               lastStateObj := lastStateObj, lastTerm := lastTerm } :: tl)) = Except.ok parsed →
                (∀ p ∈ parsed, p.name ∉ seen) ∧
                (parsed.map ParsedKrmCS.name).Nodup ∧
                (∀ p ∈ parsed, ParsedKrmCSValid p) ∧
                (parsed = [] ↔ KrmArray.cons (.obj csObj) rest = .nil) ∧
                (∀ qName, krmArrayFindByKey "name" qName (.cons (.obj csObj) rest) = none → ∀ p ∈ parsed, p.name ≠ qName) ∧
                (∀ qName v, krmArrayFindByKey "name" qName (.cons (.obj csObj) rest) = some v →
                  ∃ p ∈ parsed, v = .obj p.obj ∧ p.name = qName) := by
              intro stateObj stateKind hstN hstS h
              simp only [bind, Except.bind] at h
              have hStepLs : ∀ (lastStateObj : Option KrmFields) (lastTerm : Option (KrmFields × Int)),
                  ((match (generalizing := false) stateKind with | .terminated _ _ => false | _ => true) = true →
                    (lastStateObj = none → csObj.get "lastState" = none ∧ lastTerm = none) ∧
                    (∀ lsObj, lastStateObj = some lsObj →
                      csObj.get "lastState" = some (.obj lsObj) ∧
                      (lastTerm = none → lsObj.get "terminated" = none) ∧
                      (∀ tObj ec, lastTerm = some (tObj, ec) → lsObj.get "terminated" = some (.obj tObj) ∧ tObj.get "exitCode" = some (.int ec)))) →
                  (do
                    let tl ← parseKrmCSPass1 (cName :: seen) (krmArrayToList rest)
                    Except.ok ({ obj := csObj, name := cName, restartCount := rc,
                                 stateObj := stateObj, stateKind := stateKind,
                                 lastStateObj := lastStateObj, lastTerm := lastTerm } :: tl)) = Except.ok parsed →
                  (∀ p ∈ parsed, p.name ∉ seen) ∧
                  (parsed.map ParsedKrmCS.name).Nodup ∧
                  (∀ p ∈ parsed, ParsedKrmCSValid p) ∧
                  (parsed = [] ↔ KrmArray.cons (.obj csObj) rest = .nil) ∧
                  (∀ qName, krmArrayFindByKey "name" qName (.cons (.obj csObj) rest) = none → ∀ p ∈ parsed, p.name ≠ qName) ∧
                  (∀ qName v, krmArrayFindByKey "name" qName (.cons (.obj csObj) rest) = some v →
                    ∃ p ∈ parsed, v = .obj p.obj ∧ p.name = qName) := by
                intro lastStateObj lastTerm hlsOk h
                simp only [bind, Except.bind] at h
                cases htl : parseKrmCSPass1 (cName :: seen) (krmArrayToList rest) with
                | error _ => rw [htl] at h; cases h
                | ok tl =>
                  rw [htl] at h; cases h
                  obtain ⟨ihSeen, ihNd, ihVal, _, ihN, ihS⟩ := parseKrmCSPass1_props htl
                  refine ⟨?_, ?_, ?_, ⟨fun hc => (nomatch hc), fun hc => nomatch hc⟩, ?_, ?_⟩
                  · intro p hp
                    rcases List.mem_cons.mp hp with rfl | hpt
                    · exact hns
                    · exact fun hm => ihSeen p hpt (List.mem_cons_of_mem _ hm)
                  · simp only [List.map_cons, List.nodup_cons]
                    refine ⟨fun hm => ?_, ihNd⟩
                    rcases List.mem_map.mp hm with ⟨q, hq, hqn⟩
                    exact ihSeen q hq (hqn ▸ List.mem_cons_self)
                  · intro p hp
                    rcases List.mem_cons.mp hp with rfl | hpt
                    · exact ⟨hcn, hrcG, hstN, hstS, hlsOk⟩
                    · exact ihVal p hpt
                  · intro qName hfn p hp
                    simp only [krmArrayFindByKey, hcn] at hfn
                    by_cases hEq : cName = qName
                    · subst hEq; simp at hfn
                    · simp only [beq_iff_eq, hEq, ite_false] at hfn
                      rcases List.mem_cons.mp hp with rfl | hpt
                      · exact hEq
                      · exact ihN qName hfn p hpt
                  · intro qName v hfs
                    simp only [krmArrayFindByKey, hcn] at hfs
                    by_cases hEq : cName = qName
                    · subst hEq; simp only [beq_self_eq_true, ite_true, Option.some.injEq] at hfs
                      subst hfs; exact ⟨_, List.mem_cons_self, rfl, rfl⟩
                    · simp only [beq_iff_eq, hEq, ite_false] at hfs
                      obtain ⟨p, hp, hv, hpn⟩ := ihS qName v hfs
                      exact ⟨p, List.mem_cons_of_mem _ hp, hv, hpn⟩
              cases stateKind with
              | terminated _ _ =>
                simp only [ite_true] at h
                exact hStepLs none none (fun hc => nomatch hc) h
              | none | running _ | waiting _ =>
                simp only [Bool.false_eq_true, ite_false] at h
                cases hls : csObj.get "lastState" with
                | none =>
                  rw [hls] at h; dsimp only at h
                  exact hStepLs none none (fun _ => ⟨fun _ => ⟨hls, rfl⟩, fun _ hc => nomatch hc⟩) h
                | some lsv =>
                  rw [hls] at h
                  cases lsv with
                  | obj lsObj =>
                    dsimp only at h
                    cases hlt : lsObj.get "terminated" with
                    | none =>
                      rw [hlt] at h; dsimp only at h
                      exact hStepLs (some lsObj) none (fun _ => ⟨fun hc => (nomatch hc), fun _ heq => by cases heq; exact ⟨hls, fun _ => hlt, fun _ _ hc => nomatch hc⟩⟩) h
                    | some ltv =>
                      rw [hlt] at h
                      cases ltv with
                      | obj tObj =>
                        dsimp only at h
                        cases hec : tObj.get "exitCode" with
                        | none => rw [hec] at h; cases h
                        | some ev =>
                          rw [hec] at h; cases ev <;> try (cases h; done)
                          rename_i ec
                          dsimp only at h; split at h <;> try (cases h; done)
                          exact hStepLs (some lsObj) (some (tObj, ec))
                            (fun _ => ⟨fun hc => (nomatch hc), fun _ heq => by cases heq; exact ⟨hls, fun hc => (nomatch hc), fun _ _ heq2 => by cases heq2; exact ⟨hlt, hec⟩⟩⟩) h
                      | null | bool _ | int _ | str _ | arr _ => cases h
                  | null | bool _ | int _ | str _ | arr _ => cases h
            cases hst : csObj.get "state" with
            | none =>
              rw [hst] at h; dsimp only at h
              exact hStepSt none .none (fun _ => ⟨hst, rfl⟩) (fun _ hc => nomatch hc) h
            | some sv =>
              rw [hst] at h
              cases sv with
              | obj sObj =>
                dsimp only at h
                cases hps : parseKrmCSState sObj with
                | error _ => rw [hps] at h; cases h
                | ok sk =>
                  rw [hps] at h; dsimp only at h
                  exact hStepSt (some sObj) sk (fun hc => nomatch hc) (fun _ heq => by cases heq; exact ⟨hst, hps⟩) h
              | null | bool _ | int _ | str _ | arr _ => cases h
        | null | bool _ | int _ | arr _ | obj _ => cases h
    | null | bool _ | int _ | str _ | arr _ => simp [krmArrayToList, parseKrmCSPass1] at h

theorem resolveRestartCount_props {mode : Mode} {parsed : List ParsedKrmCS}
    {rc : Option Int} {dRC : List String}
    (h : resolveRestartCount mode parsed = .ok (rc, dRC)) :
    ∀ p ∈ parsed, p.restartCount = rc ∨ ("status.containerStatuses." ++ p.name ++ ".restartCount") ∈ dRC := by
  unfold resolveRestartCount at h; dsimp only at h
  by_cases hany : parsed.any (fun p => p.restartCount.isSome) = true
  · rw [hany] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
    cases parsed with
    | nil => cases hany
    | cons p0 rest =>
      dsimp only at h
      cases hrc0 : p0.restartCount with
      | none =>
        rw [hrc0] at h
        cases mode with
        | strict => cases h
        | oracleProject =>
          cases h; intro p hp
          cases hpr : p.restartCount with
          | none => exact Or.inl rfl
          | some _ =>
            exact Or.inr (List.mem_filterMap.mpr ⟨p, hp, by simp [hpr]⟩)
      | some firstRC =>
        rw [hrc0] at h; dsimp only at h
        by_cases hall : rest.all (fun p => p.restartCount == some firstRC) = true
        · rw [hall] at h; simp only [ite_true, Except.ok.injEq, Prod.mk.injEq] at h
          rcases h with ⟨rfl, rfl⟩
          intro p hp
          rcases List.mem_cons.mp hp with rfl | hpr
          · exact Or.inl hrc0
          · have hbe := List.all_eq_true.mp hall p hpr
            exact Or.inl (beq_iff_eq.mp hbe)
        · have hallF : rest.all (fun p => p.restartCount == some firstRC) = false := Bool.eq_false_iff.mpr hall
          rw [hallF] at h; simp only [Bool.false_eq_true, ite_false] at h
          cases mode with
          | strict => cases h
          | oracleProject =>
            cases h; intro p hp
            cases hpr : p.restartCount with
            | none => exact Or.inl rfl
            | some _ =>
              exact Or.inr (List.mem_filterMap.mpr ⟨p, hp, by simp [hpr]⟩)
  · have hanyF : parsed.any (fun p => p.restartCount.isSome) = false := Bool.eq_false_iff.mpr hany
    rw [hanyF] at h; simp only [Bool.not_false, ite_true, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    intro p hp
    have hnone : p.restartCount.isSome = false := by
      cases hpr : p.restartCount with
      | none => rfl
      | some _ =>
        exfalso; apply hany
        exact List.any_eq_true.mpr ⟨p, hp, by simp [hpr]⟩
    cases hpr : p.restartCount with
    | none => exact Or.inl rfl
    | some _ => rw [hpr] at hnone; cases hnone

theorem projectKrmCSPass2_props {mode : Mode} :
    ∀ {parsed : List ParsedKrmCS} {csRaw : List ContainerStatusIR} {dCS : List String},
    (∀ p ∈ parsed, ParsedKrmCSValid p) →
    projectKrmCSPass2 mode parsed = .ok (csRaw, dCS) →
    csRaw.map ContainerStatusIR.name = parsed.map ParsedKrmCS.name ∧
    ∀ p ∈ parsed, ∃ cs ∈ csRaw, cs.name = p.name ∧
      ∀ (rc : Option Int) (rest2 : List KrmPathSeg) (dropped : List String),
        (∀ d ∈ dCS, d ∈ dropped) →
        (p.restartCount = rc ∨ ("status.containerStatuses." ++ p.name ++ ".restartCount") ∈ dropped) →
        coveredBy dropped (.field "status" :: .field "containerStatuses" :: .keyed p.name :: rest2) = false →
        leafAtAux ["containerStatuses", "status"] (.obj p.obj) rest2 =
        leafAtAux ["containerStatuses", "status"] (encodeKrmContainerStatus rc cs) rest2
  | [], csRaw, dCS, _, h => by
    simp only [projectKrmCSPass2, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    exact ⟨rfl, fun _ hm => nomatch hm⟩
  | p :: rest, csRaw, dCS, hval, h => by
    have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rs : KrmFields),
        (optKrm k o rs).get q = if k = q then match o with | some v => some v | none => rs.get q else rs.get q := by
      intro q k o rs; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
    have hjdNe : ∀ (a k : String), a ≠ "" → joinDot a k = a ++ "." ++ k := fun a k hne => by
      unfold joinDot; simp [hne]
    have hneStr : ∀ (a b : String), a ≠ "" → a ++ b ≠ "" := fun a b ha heq => by
      have := congrArg String.toList heq; simp [String.toList_append] at this
      exact ha (String.ext (by simp [this.1]))
    have hpVal := hval p List.mem_cons_self
    obtain ⟨hpName, hpRC, hpStN, hpStS, hpLs⟩ := hpVal
    simp only [projectKrmCSPass2, bind, Except.bind] at h
    split at h
    · cases h
    · rename_i d0 hd0_raw
      have hd0 : checkExtraKrmFields mode ("status.containerStatuses." ++ p.name)
          (if (match p.stateKind with | .terminated _ _ => true | _ => false) then ["name", "restartCount", "state"]
           else ["lastState", "name", "restartCount", "state"]) p.obj = .ok d0 := by
        cases hsk' : p.stateKind <;> rw [hsk'] at hd0_raw <;> exact hd0_raw
      have hStep1 : ∀ (isTerm : Bool) (stStr : String) (stExit : Option Int) (d1 : List String),
          isTerm = (match p.stateKind with | .terminated _ _ => true | _ => false) →
          (stStr = "exited" ↔ isTerm = true) →
          (stStr ≠ "exited" → stExit = none) →
          (∀ (le' : Option Int) (r3 : List KrmPathSeg) (dropped : List String),
            (stStr = "exited" → le' = stExit) →
            (∀ d ∈ d1, d ∈ dropped) →
            coveredBy dropped (.field "status" :: .field "containerStatuses" :: .keyed p.name :: .field "state" :: r3) = false →
            (match p.obj.get "state" with | some w => leafAtAux ("state" :: "containerStatuses" :: ["status"]) w r3 | none => none) =
            leafAtAux ("state" :: "containerStatuses" :: ["status"])
              (if stStr == "running" then .obj (.cons "running" (.obj .nil) .nil)
               else if stStr == "exited" then .obj (.cons "terminated" (.obj (.cons "exitCode" (.int (le'.getD 0)) .nil)) .nil)
               else .obj (.cons "waiting" (.obj .nil) .nil)) r3) →
          (do
            let (le, d2) : Option Int × List String ←
              if isTerm then Except.ok (stExit, [])
              else
                match p.lastStateObj with
                | none => Except.ok (stExit, [])
                | some lsObj => do
                  let dl0 ← checkExtraKrmFields mode (("status.containerStatuses." ++ p.name) ++ ".lastState") ["terminated"] lsObj
                  match p.lastTerm with
                  | some (tObj, ec) => do
                    let dl1 ← checkExtraKrmFields mode (("status.containerStatuses." ++ p.name) ++ ".lastState.terminated") ["exitCode"] tObj
                    Except.ok (some ec, dl0 ++ dl1)
                  | none =>
                    match lsObj with
                    | .nil =>
                      match mode with
                      | .strict => Except.error Error.unsupportedFeature
                      | .oracleProject => Except.ok (stExit, dl0 ++ [("status.containerStatuses." ++ p.name) ++ ".lastState"])
                    | _ => Except.ok (stExit, dl0)
            let cs : ContainerStatusIR := { name := p.name, state := stStr, lastExitCode := le }
            let (tl, dTl) ← projectKrmCSPass2 mode rest
            Except.ok (cs :: tl, d0 ++ d1 ++ d2 ++ dTl)) = Except.ok (csRaw, dCS) →
          csRaw.map ContainerStatusIR.name = (p :: rest).map ParsedKrmCS.name ∧
          ∀ q ∈ p :: rest, ∃ cs ∈ csRaw, cs.name = q.name ∧
            ∀ (rc : Option Int) (rest2 : List KrmPathSeg) (dropped : List String),
              (∀ d ∈ dCS, d ∈ dropped) →
              (q.restartCount = rc ∨ ("status.containerStatuses." ++ q.name ++ ".restartCount") ∈ dropped) →
              coveredBy dropped (.field "status" :: .field "containerStatuses" :: .keyed q.name :: rest2) = false →
              leafAtAux ["containerStatuses", "status"] (.obj q.obj) rest2 =
              leafAtAux ["containerStatuses", "status"] (encodeKrmContainerStatus rc cs) rest2 := by
        intro isTerm stStr stExit d1 hisT hExIff hStExNone hStEq h
        simp only [bind, Except.bind] at h
        have hStep2 : ∀ (le : Option Int) (d2 : List String),
            (stStr = "exited" → le = stExit) →
            (stStr ≠ "exited" → ∀ (r3 : List KrmPathSeg) (dropped : List String),
              (∀ d ∈ d2, d ∈ dropped) →
              coveredBy dropped (.field "status" :: .field "containerStatuses" :: .keyed p.name :: .field "lastState" :: r3) = false →
              (match p.obj.get "lastState" with | some w => leafAtAux ("lastState" :: "containerStatuses" :: ["status"]) w r3 | none => none) =
              (match le.map (fun ec => KrmValue.obj (.cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil)) with
               | some w => leafAtAux ("lastState" :: "containerStatuses" :: ["status"]) w r3
               | none => none)) →
            (do
              let cs : ContainerStatusIR := { name := p.name, state := stStr, lastExitCode := le }
              let (tl, dTl) ← projectKrmCSPass2 mode rest
              Except.ok (cs :: tl, d0 ++ d1 ++ d2 ++ dTl)) = Except.ok (csRaw, dCS) →
            csRaw.map ContainerStatusIR.name = (p :: rest).map ParsedKrmCS.name ∧
            ∀ q ∈ p :: rest, ∃ cs ∈ csRaw, cs.name = q.name ∧
              ∀ (rc : Option Int) (rest2 : List KrmPathSeg) (dropped : List String),
                (∀ d ∈ dCS, d ∈ dropped) →
                (q.restartCount = rc ∨ ("status.containerStatuses." ++ q.name ++ ".restartCount") ∈ dropped) →
                coveredBy dropped (.field "status" :: .field "containerStatuses" :: .keyed q.name :: rest2) = false →
                leafAtAux ["containerStatuses", "status"] (.obj q.obj) rest2 =
                leafAtAux ["containerStatuses", "status"] (encodeKrmContainerStatus rc cs) rest2 := by
          intro le d2 hleEx hLsEq h
          simp only [bind, Except.bind] at h
          cases htl : projectKrmCSPass2 mode rest with
          | error _ => rw [htl] at h; cases h
          | ok tlp =>
            rw [htl] at h; rcases tlp with ⟨tl, dTl⟩; cases h
            obtain ⟨ihMap, ihMem⟩ := projectKrmCSPass2_props (fun q hq => hval q (List.mem_cons_of_mem _ hq)) htl
            refine ⟨by simp [ihMap], fun q hq => ?_⟩
            rcases List.mem_cons.mp hq with hqp | hqr
            · rw [hqp]
              refine ⟨{ name := p.name, state := stStr, lastExitCode := le }, List.mem_cons_self, rfl, ?_⟩
              intro rc rest2 dropped hsub hrcOk hnc
              have hsub0 : ∀ d ∈ d0, d ∈ dropped := fun d hd => hsub d (by simp [hd])
              have hsub1 : ∀ d ∈ d1, d ∈ dropped := fun d hd => hsub d (by simp [hd])
              have hsub2 : ∀ d ∈ d2, d ∈ dropped := fun d hd => hsub d (by simp [hd])
              cases rest2 with
              | nil => rfl
              | cons sg r3 =>
                cases sg with
                | idx _ | keyed _ => rfl
                | field ck =>
                  simp only [encodeKrmContainerStatus, leafAtAux]
                  by_cases hck1 : ck = "name"
                  · subst hck1; rw [hpName]
                    rw [hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                  · by_cases hck2 : ck = "restartCount"
                    · subst hck2; rw [hpRC]
                      rw [hoptGet, ite_neg' (by decide)]
                      simp only [KrmFields.get, (by decide : "name" ≠ "restartCount"), ite_false]
                      rw [hoptGet, ite_pos' rfl]
                      have houtR : ∀ (sv : KrmValue), (match rc.map KrmValue.int with | some v => some v | none => (KrmFields.cons "state" sv .nil).get "restartCount") = rc.map KrmValue.int := by
                        intro sv; cases rc <;> simp [KrmFields.get]
                      rw [houtR]
                      rcases hrcOk with rfl | hdropRC
                      · rfl
                      · exfalso
                        have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "restartCount"]) (p2 := r3)
                          hdropRC (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                          (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                        simp only [List.cons_append, List.nil_append] at hcov
                        rw [hnc] at hcov; cases hcov
                    · by_cases hck3 : ck = "state"
                      · subst hck3
                        rw [hoptGet, ite_neg' (by decide)]
                        simp only [KrmFields.get, (by decide : "name" ≠ "state"), ite_false]
                        rw [hoptGet, ite_neg' (by decide)]
                        simp only [KrmFields.get, ite_true]
                        exact hStEq le r3 dropped hleEx hsub1 hnc
                      · by_cases hck4 : ck = "lastState"
                        · subst hck4
                          rw [hoptGet, ite_pos' rfl]
                          by_cases hEx : stStr = "exited"
                          · have hneB : (stStr != "exited") = false := by simp [hEx]
                            simp only [hneB, Bool.false_eq_true, ite_false]
                            simp only [KrmFields.get, (by decide : "name" ≠ "lastState"), ite_false]
                            rw [hoptGet, ite_neg' (by decide)]
                            simp only [KrmFields.get, (by decide : "state" ≠ "lastState"), ite_false]
                            cases hgl : p.obj.get "lastState" with
                            | none => rfl
                            | some _ =>
                              exfalso
                              have hisT' : (match p.stateKind with | .terminated _ _ => true | _ => false) = true := hisT ▸ hExIff.mp hEx
                              rw [hisT'] at hd0; simp only [ite_true] at hd0
                              have hmem := checkExtraKrmFields_mem hd0 hgl (by decide)
                              rw [hjdNe _ _ (hneStr "status.containerStatuses." p.name (by decide))] at hmem
                              have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "lastState"]) (p2 := r3)
                                (hsub0 _ hmem) (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                                (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                              simp only [List.cons_append, List.nil_append] at hcov
                              rw [hnc] at hcov; cases hcov
                          · have hneB : (stStr != "exited") = true := bne_iff_ne.mpr hEx
                            simp only [hneB, ite_true]
                            have houtL : ∀ (sv : KrmValue), (match le.map (fun ec => KrmValue.obj (.cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil)) with
                                | some v => some v
                                | none => (KrmFields.cons "name" (.str p.name) (optKrm "restartCount" (rc.map KrmValue.int) (.cons "state" sv .nil))).get "lastState") =
                                le.map (fun ec => KrmValue.obj (.cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil)) := by
                              intro sv
                              cases le with
                              | some _ => rfl
                              | none =>
                                simp only [Option.map_none, KrmFields.get, (by decide : "name" ≠ "lastState"), ite_false]
                                rw [hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                            rw [houtL]
                            exact hLsEq hEx r3 dropped hsub2 hnc
                        · rw [hoptGet, ite_neg' (Ne.symm hck4)]
                          simp only [KrmFields.get, Ne.symm hck1, ite_false]
                          rw [hoptGet, ite_neg' (Ne.symm hck2)]
                          simp only [KrmFields.get, Ne.symm hck3, ite_false]
                          cases hgk : p.obj.get ck with
                          | none => rfl
                          | some _ =>
                            exfalso
                            have hnotA : (if (match p.stateKind with | .terminated _ _ => true | _ => false) then ["name", "restartCount", "state"]
                                else ["lastState", "name", "restartCount", "state"]).contains ck = false := by
                              cases p.stateKind <;> simp [hck1, hck2, hck3, hck4]
                            have hmem := checkExtraKrmFields_mem hd0 hgk hnotA
                            rw [hjdNe _ _ (hneStr "status.containerStatuses." p.name (by decide))] at hmem
                            have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field ck]) (p2 := r3)
                              (hsub0 _ hmem) (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                              (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                            simp only [List.cons_append, List.nil_append] at hcov
                            rw [hnc] at hcov; cases hcov
            · obtain ⟨cs, hcs, hcsN, hcsEq⟩ := ihMem q hqr
              exact ⟨cs, List.mem_cons_of_mem _ hcs, hcsN, fun rc rest2 dropped hsub => hcsEq rc rest2 dropped (fun d hd => hsub d (by simp [hd]))⟩
        cases hsk : p.stateKind with
        | terminated _ _ =>
          rw [hsk] at hisT; subst hisT; simp only [ite_true] at h
          exact hStep2 stExit [] (fun _ => rfl) (fun hne => absurd (hExIff.mpr rfl) hne) h
        | none | running _ | waiting _ =>
          rw [hsk] at hisT hpLs; subst hisT; simp only [Bool.false_eq_true, ite_false] at h
          have hpLs' := hpLs rfl
          have hnotEx : stStr ≠ "exited" := fun hex => by cases hExIff.mp hex
          cases hlso : p.lastStateObj with
          | none =>
            rw [hlso] at h; dsimp only at h
            obtain ⟨hglN, _⟩ := hpLs'.1 hlso
            have hstExN : stExit = none := hStExNone hnotEx
            exact hStep2 stExit [] (fun hex => absurd hex hnotEx) (fun _ _ _ _ _ => by rw [hglN, hstExN]; rfl) h
          | some lsObj =>
            rw [hlso] at h; dsimp only at h
            obtain ⟨hglS, hltN, hltS⟩ := hpLs'.2 lsObj hlso
            cases hdl0 : checkExtraKrmFields mode (("status.containerStatuses." ++ p.name) ++ ".lastState") ["terminated"] lsObj with
            | error _ => rw [hdl0] at h; cases h
            | ok dl0 =>
              rw [hdl0] at h; dsimp only at h
              cases hlt : p.lastTerm with
              | some tpair =>
                rw [hlt] at h; rcases tpair with ⟨tObj, ec⟩; dsimp only at h
                obtain ⟨hlsT, htEc⟩ := hltS tObj ec hlt
                cases hdl1 : checkExtraKrmFields mode (("status.containerStatuses." ++ p.name) ++ ".lastState.terminated") ["exitCode"] tObj with
                | error _ => rw [hdl1] at h; cases h
                | ok dl1 =>
                  rw [hdl1] at h; dsimp only at h
                  refine hStep2 (some ec) (dl0 ++ dl1) (fun hex => absurd hex hnotEx) (fun _ r3 dropped hsub2 hnc => ?_) h
                  rw [hglS]; simp only [Option.map_some]
                  cases r3 with
                  | nil => rfl
                  | cons sg4 r4 =>
                    cases sg4 with
                    | idx _ | keyed _ => rfl
                    | field lfk =>
                      simp only [leafAtAux]
                      by_cases hlfk : lfk = "terminated"
                      · subst hlfk; rw [hlsT]; simp only [KrmFields.get, ite_true]
                        cases r4 with
                        | nil => rfl
                        | cons sg5 r5 =>
                          cases sg5 with
                          | idx _ | keyed _ => rfl
                          | field ke =>
                            simp only [leafAtAux]
                            by_cases hke : ke = "exitCode"
                            · subst hke; rw [htEc]; simp [KrmFields.get]
                            · simp only [KrmFields.get, Ne.symm hke, ite_false]
                              cases hge : tObj.get ke with
                              | none => rfl
                              | some _ =>
                                exfalso
                                have hmem := checkExtraKrmFields_mem hdl1 hge (by simp [hke])
                                rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                                have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "lastState", .field "terminated", .field ke]) (p2 := r5)
                                  (hsub2 _ (List.mem_append_right _ hmem))
                                  (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                                  (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                                simp only [List.cons_append, List.nil_append] at hcov
                                rw [hnc] at hcov; cases hcov
                      · simp only [KrmFields.get, Ne.symm hlfk, ite_false]
                        cases hglk : lsObj.get lfk with
                        | none => rfl
                        | some _ =>
                          exfalso
                          have hmem := checkExtraKrmFields_mem hdl0 hglk (by simp [hlfk])
                          rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                          have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "lastState", .field lfk]) (p2 := r4)
                            (hsub2 _ (List.mem_append_left _ hmem))
                            (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                            (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                          simp only [List.cons_append, List.nil_append] at hcov
                          rw [hnc] at hcov; cases hcov
              | none =>
                rw [hlt] at h; dsimp only at h
                have hlsTN := hltN hlt
                have hNoTerm : ∀ (d2' : List String), (∀ d ∈ dl0, d ∈ d2') →
                    ∀ (r3 : List KrmPathSeg) (dropped : List String),
                      (∀ d ∈ d2', d ∈ dropped) →
                      coveredBy dropped (.field "status" :: .field "containerStatuses" :: .keyed p.name :: .field "lastState" :: r3) = false →
                      (match p.obj.get "lastState" with | some w => leafAtAux ("lastState" :: "containerStatuses" :: ["status"]) w r3 | none => none) = none := by
                  intro d2' hdl0Sub r3 dropped hsub2 hnc
                  rw [hglS]
                  cases r3 with
                  | nil => rfl
                  | cons sg4 r4 =>
                    cases sg4 with
                    | idx _ | keyed _ => rfl
                    | field lfk =>
                      simp only [leafAtAux]
                      by_cases hlfk : lfk = "terminated"
                      · subst hlfk; rw [hlsTN]
                      · cases hglk : lsObj.get lfk with
                        | none => rfl
                        | some _ =>
                          exfalso
                          have hmem := checkExtraKrmFields_mem hdl0 hglk (by simp [hlfk])
                          rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                          have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "lastState", .field lfk]) (p2 := r4)
                            (hsub2 _ (hdl0Sub _ hmem))
                            (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                            (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                          simp only [List.cons_append, List.nil_append] at hcov
                          rw [hnc] at hcov; cases hcov
                cases hlsE : lsObj with
                | nil =>
                  rw [hlsE] at h; dsimp only at h
                  cases mode with
                  | strict => cases h
                  | oracleProject =>
                    refine hStep2 stExit (dl0 ++ [("status.containerStatuses." ++ p.name) ++ ".lastState"]) (fun hex => absurd hex hnotEx) (fun _ r3 dropped hsub2 hnc => ?_) h
                    rw [hStExNone hnotEx]
                    exact hNoTerm _ (fun d hd => List.mem_append_left _ hd) r3 dropped hsub2 hnc
                | cons _ _ _ =>
                  rw [hlsE] at h; dsimp only at h
                  refine hStep2 stExit dl0 (fun hex => absurd hex hnotEx) (fun _ r3 dropped hsub2 hnc => ?_) h
                  rw [hStExNone hnotEx]
                  exact hNoTerm dl0 (fun _ hd => hd) r3 dropped hsub2 hnc
      cases hsto : p.stateObj with
      | none =>
        rw [hsto] at h; dsimp only at h
        obtain ⟨hgsN, hskN⟩ := hpStN hsto
        rw [hskN] at h; dsimp only at h
        refine hStep1 false "pending" none [] (by rw [hskN]) (by decide) (fun _ => rfl) ?_ h
        intro _ r3 _ _ _ _
        rw [hgsN]; symm; exact leafAtAux_emptySubObj _ "waiting" r3
      | some sObj =>
        rw [hsto] at h; dsimp only at h
        obtain ⟨hgsS, hps⟩ := hpStS sObj hsto
        obtain ⟨hpN, hpR, hpT, hpW⟩ := parseKrmCSState_props hps
        cases hds0 : checkExtraKrmFields mode (("status.containerStatuses." ++ p.name) ++ ".state") ["running", "terminated", "waiting"] sObj with
        | error _ => rw [hds0] at h; cases h
        | ok ds0 =>
          rw [hds0] at h; dsimp only at h
          cases hsk : p.stateKind with
          | none =>
            rw [hsk] at h; dsimp only at h
            obtain ⟨hsR, hsT, hsW⟩ := hpN hsk
            refine hStep1 false "pending" none ds0 (by rw [hsk]) (by decide) (fun _ => rfl) ?_ h
            intro _ r3 dropped _ hsub1 hnc
            rw [hgsS, show (if ("pending" == "running") = true then _ else if ("pending" == "exited") = true then _ else _) = KrmValue.obj (.cons "waiting" (.obj .nil) .nil) by rfl]
            rw [leafAtAux_emptySubObj]
            cases r3 with
            | nil => rfl
            | cons sg4 r4 =>
              cases sg4 with
              | idx _ | keyed _ => rfl
              | field sk =>
                simp only [leafAtAux]
                by_cases h1 : sk = "running"; · subst h1; rw [hsR]
                by_cases h2 : sk = "terminated"; · subst h2; rw [hsT]
                by_cases h3 : sk = "waiting"; · subst h3; rw [hsW]
                cases hgk : sObj.get sk with
                | none => rfl
                | some _ =>
                  exfalso
                  have hmem := checkExtraKrmFields_mem hds0 hgk (by simp [h1, h2, h3])
                  rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                  have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "state", .field sk]) (p2 := r4)
                    (hsub1 _ hmem) (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                    (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                  simp only [List.cons_append, List.nil_append] at hcov
                  rw [hnc] at hcov; cases hcov
          | running rObj =>
            rw [hsk] at h; dsimp only at h
            obtain ⟨hsR, hsT, hsW⟩ := hpR rObj hsk
            cases hds1 : checkExtraKrmFields mode (("status.containerStatuses." ++ p.name) ++ ".state.running") [] rObj with
            | error _ => rw [hds1] at h; cases h
            | ok ds1 =>
              rw [hds1] at h; dsimp only at h
              refine hStep1 false "running" none (ds0 ++ ds1) (by rw [hsk]) (by decide) (fun _ => rfl) ?_ h
              intro _ r3 dropped _ hsub1 hnc
              rw [hgsS, show (if ("running" == "running") = true then _ else _) = KrmValue.obj (.cons "running" (.obj .nil) .nil) by rfl]
              rw [leafAtAux_emptySubObj]
              cases r3 with
              | nil => rfl
              | cons sg4 r4 =>
                cases sg4 with
                | idx _ | keyed _ => rfl
                | field sk =>
                  simp only [leafAtAux]
                  by_cases h1 : sk = "running"
                  · subst h1; rw [hsR]
                    cases r4 with
                    | nil => rfl
                    | cons sg5 r5 =>
                      cases sg5 with
                      | idx _ | keyed _ => rfl
                      | field rk =>
                        simp only [leafAtAux]
                        cases hgr : rObj.get rk with
                        | none => rfl
                        | some _ =>
                          exfalso
                          have hmem := checkExtraKrmFields_mem hds1 hgr (by rfl)
                          rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                          have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "state", .field "running", .field rk]) (p2 := r5)
                            (hsub1 _ (List.mem_append_right _ hmem))
                            (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                            (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                          simp only [List.cons_append, List.nil_append] at hcov
                          rw [hnc] at hcov; cases hcov
                  · by_cases h2 : sk = "terminated"; · subst h2; rw [hsT]
                    by_cases h3 : sk = "waiting"; · subst h3; rw [hsW]
                    cases hgk : sObj.get sk with
                    | none => rfl
                    | some _ =>
                      exfalso
                      have hmem := checkExtraKrmFields_mem hds0 hgk (by simp [h1, h2, h3])
                      rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                      have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "state", .field sk]) (p2 := r4)
                        (hsub1 _ (List.mem_append_left _ hmem))
                        (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                        (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                      simp only [List.cons_append, List.nil_append] at hcov
                      rw [hnc] at hcov; cases hcov
          | waiting wObj =>
            rw [hsk] at h; dsimp only at h
            obtain ⟨hsR, hsT, hsW⟩ := hpW wObj hsk
            cases hds1 : checkExtraKrmFields mode (("status.containerStatuses." ++ p.name) ++ ".state.waiting") [] wObj with
            | error _ => rw [hds1] at h; cases h
            | ok ds1 =>
              rw [hds1] at h; dsimp only at h
              refine hStep1 false "pending" none (ds0 ++ ds1) (by rw [hsk]) (by decide) (fun _ => rfl) ?_ h
              intro _ r3 dropped _ hsub1 hnc
              rw [hgsS, show (if ("pending" == "running") = true then _ else if ("pending" == "exited") = true then _ else _) = KrmValue.obj (.cons "waiting" (.obj .nil) .nil) by rfl]
              rw [leafAtAux_emptySubObj]
              cases r3 with
              | nil => rfl
              | cons sg4 r4 =>
                cases sg4 with
                | idx _ | keyed _ => rfl
                | field sk =>
                  simp only [leafAtAux]
                  by_cases h1 : sk = "running"; · subst h1; rw [hsR]
                  by_cases h2 : sk = "terminated"; · subst h2; rw [hsT]
                  by_cases h3 : sk = "waiting"
                  · subst h3; rw [hsW]
                    cases r4 with
                    | nil => rfl
                    | cons sg5 r5 =>
                      cases sg5 with
                      | idx _ | keyed _ => rfl
                      | field wk =>
                        simp only [leafAtAux]
                        cases hgw : wObj.get wk with
                        | none => rfl
                        | some _ =>
                          exfalso
                          have hmem := checkExtraKrmFields_mem hds1 hgw (by rfl)
                          rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                          have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "state", .field "waiting", .field wk]) (p2 := r5)
                            (hsub1 _ (List.mem_append_right _ hmem))
                            (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                            (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                          simp only [List.cons_append, List.nil_append] at hcov
                          rw [hnc] at hcov; cases hcov
                  · cases hgk : sObj.get sk with
                    | none => rfl
                    | some _ =>
                      exfalso
                      have hmem := checkExtraKrmFields_mem hds0 hgk (by simp [h1, h2, h3])
                      rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                      have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "state", .field sk]) (p2 := r4)
                        (hsub1 _ (List.mem_append_left _ hmem))
                        (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                        (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                      simp only [List.cons_append, List.nil_append] at hcov
                      rw [hnc] at hcov; cases hcov
          | terminated tObj ec =>
            rw [hsk] at h; dsimp only at h
            obtain ⟨hsR, hsT, hsW, htEc⟩ := hpT tObj ec hsk
            cases hds1 : checkExtraKrmFields mode (("status.containerStatuses." ++ p.name) ++ ".state.terminated") ["exitCode"] tObj with
            | error _ => rw [hds1] at h; cases h
            | ok ds1 =>
              rw [hds1] at h; dsimp only at h
              refine hStep1 true "exited" (some ec) (ds0 ++ ds1) (by rw [hsk]) (by decide) (fun hne => absurd rfl hne) ?_ h
              intro le' r3 dropped hleEq hsub1 hnc
              have hleVal : le' = some ec := hleEq rfl
              rw [hgsS, hleVal, show (if ("exited" == "running") = true then _ else if ("exited" == "exited") = true then _ else _) = KrmValue.obj (.cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil) by rfl]
              cases r3 with
              | nil => rfl
              | cons sg4 r4 =>
                cases sg4 with
                | idx _ | keyed _ => rfl
                | field sk =>
                  simp only [leafAtAux]
                  by_cases h1 : sk = "running"; · subst h1; rw [hsR]; simp [KrmFields.get]
                  by_cases h2 : sk = "terminated"
                  · subst h2; rw [hsT]; simp only [KrmFields.get, ite_true]
                    cases r4 with
                    | nil => rfl
                    | cons sg5 r5 =>
                      cases sg5 with
                      | idx _ | keyed _ => rfl
                      | field ke =>
                        simp only [leafAtAux]
                        by_cases hke : ke = "exitCode"
                        · subst hke; rw [htEc]; simp [KrmFields.get]
                        · simp only [KrmFields.get, Ne.symm hke, ite_false]
                          cases hge : tObj.get ke with
                          | none => rfl
                          | some _ =>
                            exfalso
                            have hmem := checkExtraKrmFields_mem hds1 hge (by simp [hke])
                            rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                            have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "state", .field "terminated", .field ke]) (p2 := r5)
                              (hsub1 _ (List.mem_append_right _ hmem))
                              (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                              (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                            simp only [List.cons_append, List.nil_append] at hcov
                            rw [hnc] at hcov; cases hcov
                  · by_cases h3 : sk = "waiting"; · subst h3; rw [hsW]; simp [KrmFields.get]
                    simp only [KrmFields.get, Ne.symm h2, ite_false]
                    cases hgk : sObj.get sk with
                    | none => rfl
                    | some _ =>
                      exfalso
                      have hmem := checkExtraKrmFields_mem hds0 hgk (by simp [h1, h2, h3])
                      rw [hjdNe _ _ (hneStr _ _ (hneStr "status.containerStatuses." p.name (by decide)))] at hmem
                      have hcov := coveredBy_of_mem (p1 := [.field "status", .field "containerStatuses", .keyed p.name, .field "state", .field sk]) (p2 := r4)
                        (hsub1 _ (List.mem_append_left _ hmem))
                        (by intro hc; have := congrArg String.toList hc; simp [String.toList_append] at this)
                        (by simp [formatLeafPath, formatLeafPathAux, String.append_assoc])
                      simp only [List.cons_append, List.nil_append] at hcov
                      rw [hnc] at hcov; cases hcov

theorem leafAtAux_podStatus {mode : Mode} {stOpt : Option KrmValue}
    {st : Option UnitStatusIR} {dSt dropped : List String}
    (hstT : ∀ v, stOpt = some v → krmTreeSorted v)
    (hdec : decKrmOptUnitStatus mode stOpt = .ok (st, dSt))
    (hsub : ∀ d ∈ dSt, d ∈ dropped) :
    ∀ rest, coveredBy dropped (.field "status" :: rest) = false →
      (match stOpt.map (fun stv => match stv with
          | .obj stObj =>
            let st1 := updateKrmField "conditions" (fun cv => match cv with | .arr xs => .arr (normKrmCondsArray xs) | x => x) stObj
            KrmValue.obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)
          | x => x) with
       | some w => if isEmptyKrm w then none else leafAtAux ["status"] w rest
       | none => none) =
      (match st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none) with
       | some w => leafAtAux ["status"] w rest
       | none => none) := by
  have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
      (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
  intro rest hnotCov
  cases hso : stOpt with
  | none => rw [hso] at hdec; cases hdec; rfl
  | some stv =>
    rw [hso] at hdec
    cases stv with
    | obj stObj =>
      have hstS := hstT (.obj stObj) hso
      have hstKD : stObj.keysDistinct = true := krmFieldsSorted_keysDistinct hstS.1
      unfold decKrmOptUnitStatus decodeKrmPodStatus at hdec
      simp only [bind, Except.bind] at hdec
      cases ho : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (stObj.get "observedGeneration") with
      | error _ => rw [ho] at hdec; cases hdec
      | ok obs =>
        rw [ho] at hdec; dsimp only at hdec
        cases hx : checkExtraKrmFields mode "status" ["conditions", "containerStatuses", "observedGeneration", "phase"] stObj with
        | error _ => rw [hx] at hdec; cases hdec
        | ok d0 =>
          rw [hx] at hdec; dsimp only at hdec
          cases hcs : decKrmOptConds mode (stObj.get "conditions") with
          | error _ => rw [hcs] at hdec; cases hdec
          | ok csp =>
            rw [hcs] at hdec; rcases csp with ⟨conds, d1⟩; dsimp only at hdec
            cases hph : decKrmOptPhase mode (stObj.get "phase") with
            | error _ => rw [hph] at hdec; cases hdec
            | ok php =>
              rw [hph] at hdec; rcases php with ⟨phase, dPh⟩; dsimp only at hdec
              cases hcst : decKrmOptContainerStatuses mode phase (stObj.get "containerStatuses") with
              | error _ => rw [hcst] at hdec; cases hdec
              | ok cst4 =>
                rw [hcst] at hdec; rcases cst4 with ⟨containers, rc, le, d2⟩; cases hdec
                let res : UnitStatusIR := { observedGeneration := obs, conditions := conds, phase := phase, restartCount := rc, lastExitCode := le, containers := containers }
                let st1 := updateKrmField "conditions" (fun cv => match cv with | .arr xs => .arr (normKrmCondsArray xs) | x => x) stObj
                have hst1KD : st1.keysDistinct = true := updateKrmField_keysDistinct _ _ hstKD
                have hlhs : (if isEmptyKrm (KrmValue.obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)) then none
                    else leafAtAux ["status"] (.obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)) rest) =
                    leafAtAux ["status"] (.obj st1) rest := by
                  cases he : isEmptyKrm (KrmValue.obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)) with
                  | true =>
                    simp only [ite_true]
                    rw [← leafAtAux_stripKrmFieldWhen_isEmptyKrm ["status"] "conditions" hst1KD rest,
                      leafAtAux_isEmptyKrm_none ["status"] he rest]
                  | false =>
                    simp only [Bool.false_eq_true, ite_false]
                    exact leafAtAux_stripKrmFieldWhen_isEmptyKrm ["status"] "conditions" hst1KD rest
                have hrhs : (match (if hasUnitStatusData res then some res else none).bind
                      (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none) with
                    | some w => leafAtAux ["status"] w rest | none => none) =
                    leafAtAux ["status"] (.obj (encodeKrmPodStatus res)) rest := by
                  cases hh : hasUnitStatusData res with
                  | true => simp [hh]
                  | false =>
                    have hnil : encodeKrmPodStatus res = .nil := by
                      unfold hasUnitStatusData at hh; unfold encodeKrmPodStatus
                      generalize res.observedGeneration = o_ at hh ⊢
                      generalize res.conditions.isEmpty = c_ at hh ⊢
                      generalize res.phase = p_ at hh ⊢
                      generalize res.containers.isEmpty = cs_ at hh ⊢
                      cases o_ <;> cases c_ <;> cases p_ <;> cases cs_ <;> simp [optKrm] at hh ⊢
                    simp [hnil, leafAtAux_isEmptyKrm_none ["status"] (v := .obj .nil) rfl rest]
                have hsub0 : ∀ d ∈ d0, d ∈ dropped := fun d hd => hsub d (List.mem_append_left _ (List.mem_append_left _ (List.mem_append_left _ hd)))
                have hsub1 : ∀ d ∈ d1, d ∈ dropped := fun d hd => hsub d (List.mem_append_left _ (List.mem_append_left _ (List.mem_append_right _ hd)))
                have hsubPh : ∀ d ∈ dPh, d ∈ dropped := fun d hd => hsub d (List.mem_append_left _ (List.mem_append_right _ hd))
                have hsub2 : ∀ d ∈ d2, d ∈ dropped := fun d hd => hsub d (List.mem_append_right _ hd)
                simp only [Option.map_some]
                rw [hlhs, hrhs]
                cases rest with
                | nil => rfl
                | cons seg rest' =>
                  cases seg with
                  | idx _ | keyed _ => rfl
                  | field k =>
                    simp only [leafAtAux]
                    by_cases hk1 : k = "conditions"
                    · subst hk1
                      have hcl := leafAtAux_conds (fun v hv => krmFldsTreeSorted_get hstS.2 hv) hcs hsub1 rest' hnotCov
                      have h2 : (encodeKrmPodStatus res).get "conditions" =
                          if conds.isEmpty then none else some (.arr (encodeKrmConds conds)) := by
                        unfold encodeKrmPodStatus; dsimp only
                        rw [hoptGet, ite_pos' rfl]
                        cases conds.isEmpty with
                        | false => rfl
                        | true => simp only [ite_true]; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
                      refine Eq.trans ?_ (hcl.trans ?_)
                      · unfold st1; rw [updateKrmField_get_self]
                        cases stObj.get "conditions" with
                        | none => rfl
                        | some cv =>
                          cases cv with
                          | arr xs =>
                            simp only [Option.map_some]
                            cases he : isEmptyKrm (.arr (normKrmCondsArray xs)) with
                            | false => simp only [Bool.false_eq_true, ite_false]
                            | true => simp only [ite_true]; exact leafAtAux_isEmptyKrm_none _ he rest'
                          | obj fs =>
                            simp only [Option.map_some]
                            cases he : isEmptyKrm (.obj fs) with
                            | false => simp only [Bool.false_eq_true, ite_false]
                            | true => simp only [ite_true]; exact leafAtAux_isEmptyKrm_none _ he rest'
                          | null | bool _ | int _ | str _ => rfl
                      · rw [h2]; cases conds.isEmpty <;> rfl
                    · by_cases hk2 : k = "observedGeneration"
                      · subst hk2
                        have hobsG : stObj.get "observedGeneration" = obs.map KrmValue.int := by
                          cases hg : stObj.get "observedGeneration" with
                          | none => rw [hg] at ho; cases ho; rfl
                          | some v =>
                            rw [hg] at ho
                            cases v with
                            | int n => simp only [decKrmOptIntRange] at ho; split at ho <;> cases ho; rfl
                            | null | bool _ | str _ | arr _ | obj _ => cases ho
                        have h1 : st1.get "observedGeneration" = obs.map KrmValue.int := by
                          unfold st1; rw [updateKrmField_get_ne (by decide), hobsG]
                        have h2 : (encodeKrmPodStatus res).get "observedGeneration" = obs.map KrmValue.int := by
                          unfold encodeKrmPodStatus; dsimp only
                          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                          cases obs with | some _ => rfl | none => rw [hoptGet, ite_neg' (by decide)]; rfl
                        rw [h1, h2]
                      · by_cases hk3 : k = "phase"
                        · subst hk3
                          have h1 : st1.get "phase" = stObj.get "phase" := updateKrmField_get_ne (by decide) _ _
                          have h2 : (encodeKrmPodStatus res).get "phase" = phase.map (fun p => .str (encodePodPhase p)) := by
                            unfold encodeKrmPodStatus; dsimp only
                            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                            cases phase <;> rfl
                          rw [h1, h2]
                          cases hpg : stObj.get "phase" with
                          | none => rw [hpg] at hph; cases hph; rfl
                          | some pv =>
                            rw [hpg] at hph; unfold decKrmOptPhase at hph
                            cases pv with
                            | str sp =>
                              by_cases p1 : sp = "Pending"; · subst p1; cases hph; rfl
                              by_cases p2 : sp = "Running"; · subst p2; cases hph; rfl
                              by_cases p3 : sp = "Succeeded"; · subst p3; cases hph; rfl
                              by_cases p4 : sp = "Failed"; · subst p4; cases hph; rfl
                              by_cases p5 : sp = "Unknown"
                              · subst p5
                                cases mode with
                                | strict => cases hph
                                | oracleProject =>
                                  cases hph; exfalso
                                  have hcov := coveredBy_of_mem (p1 := [.field "status", .field "phase"]) (p2 := rest')
                                    (hsubPh _ List.mem_cons_self) (by decide) (by rfl)
                                  simp only [List.cons_append, List.nil_append] at hcov
                                  rw [hnotCov] at hcov; cases hcov
                              · simp [p1, p2, p3, p4, p5] at hph
                            | null | bool _ | int _ | arr _ | obj _ => cases hph
                        · by_cases hk4 : k = "containerStatuses"
                          · subst hk4
                            have h1 : st1.get "containerStatuses" = stObj.get "containerStatuses" := updateKrmField_get_ne (by decide) _ _
                            rw [h1]
                            let csOut : Option KrmValue :=
                              if containers.isEmpty then none
                              else some (.arr (listToKrmArray ((sortContainerStatuses containers).map (encodeKrmContainerStatus rc))))
                            have h2 : (encodeKrmPodStatus res).get "containerStatuses" = csOut := by
                              unfold encodeKrmPodStatus; dsimp only [res, csOut]
                              rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                              cases containers.isEmpty with
                              | false => rfl
                              | true => simp only [ite_true]; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
                            rw [h2]; clear h2
                            have hkaCS : keyedArrayFieldFor ["containerStatuses", "status"] = some "name" := rfl
                            cases hcg : stObj.get "containerStatuses" with
                            | none => rw [hcg] at hcst; cases hcst; rfl
                            | some cv =>
                              rw [hcg] at hcst; unfold decKrmOptContainerStatuses at hcst
                              cases cv with
                              | arr ca =>
                                cases ca with
                                | nil =>
                                  cases mode <;> simp at hcst
                                  rcases hcst with ⟨rfl, rfl, rfl, _⟩
                                  simp [csOut, leafAtAux_isEmptyKrm_none _ (v := .arr .nil) rfl rest']
                                | cons c0 ct =>
                                  simp only [bind, Except.bind] at hcst
                                  cases hp1 : parseKrmCSPass1 [] (krmArrayToList (.cons c0 ct)) with
                                  | error _ => rw [hp1] at hcst; cases hcst
                                  | ok parsed =>
                                    rw [hp1] at hcst; dsimp only at hcst
                                    split at hcst; · cases hcst
                                    cases hp2 : projectKrmCSPass2 mode parsed with
                                    | error _ => rw [hp2] at hcst; cases hcst
                                    | ok p2p =>
                                      rw [hp2] at hcst; rcases p2p with ⟨csRaw, dCS⟩; dsimp only at hcst
                                      cases hrcR : resolveRestartCount mode parsed with
                                      | error _ => rw [hrcR] at hcst; cases hcst
                                      | ok rcp =>
                                        rw [hrcR] at hcst; rcases rcp with ⟨rc0, dRC⟩
                                        simp only [Except.ok.injEq, Prod.mk.injEq] at hcst
                                        rcases hcst with ⟨hContEq, hRcEq, _, hD2Eq⟩
                                        subst hContEq hRcEq hD2Eq
                                        obtain ⟨_, hPNd, hPVal, hPNil, hPFN, hPFS⟩ := parseKrmCSPass1_props hp1
                                        obtain ⟨hMapEq, hProjMem⟩ := projectKrmCSPass2_props hPVal hp2
                                        have hRCProps := resolveRestartCount_props hrcR
                                        have hCsNd : (csRaw.map ContainerStatusIR.name).Nodup := hMapEq ▸ hPNd
                                        have hSortPw := sortContainerStatuses_pairwise hCsNd
                                        have hSortId : sortContainerStatuses (sortContainerStatuses csRaw) = sortContainerStatuses csRaw :=
                                          sortContainerStatuses_of_pairwise hSortPw
                                        have hSortNd : ((sortContainerStatuses csRaw).map ContainerStatusIR.name).Nodup :=
                                          pairwise_strLt_nodup_key ContainerStatusIR.name hSortPw
                                        have hNeSort : (sortContainerStatuses csRaw).isEmpty = false := by
                                          cases hcsS : sortContainerStatuses csRaw with
                                          | cons _ _ => rfl
                                          | nil =>
                                            exfalso
                                            cases hpE : parsed with
                                            | nil => exact nomatch (hPNil.mp hpE)
                                            | cons p0 _ =>
                                              obtain ⟨cs0, hcs0, _, _⟩ := hProjMem p0 (hpE ▸ List.mem_cons_self)
                                              have hmem := (mem_sortContainerStatuses csRaw cs0).mpr hcs0
                                              rw [hcsS] at hmem; cases hmem
                                        have hcsOutEq : csOut = some (.arr (listToKrmArray ((sortContainerStatuses csRaw).map (encodeKrmContainerStatus rc0)))) := by
                                          simp only [csOut, hNeSort, Bool.false_eq_true, ite_false, hSortId]
                                        rw [hcsOutEq]; dsimp only
                                        have hEncObj : ∀ (cs : ContainerStatusIR),
                                            ∃ fs, encodeKrmContainerStatus rc0 cs = .obj fs ∧ fs.get "name" = some (.str cs.name) := fun cs => by
                                          refine ⟨_, rfl, ?_⟩
                                          rw [hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                                        cases rest' with
                                        | nil => rfl
                                        | cons sg1 r1 =>
                                          cases sg1 with
                                          | field _ | idx _ => simp [leafAtAux, hkaCS]
                                          | keyed cName =>
                                            simp only [leafAtAux, hkaCS]
                                            cases hf : krmArrayFindByKey "name" cName (.cons c0 ct) with
                                            | none =>
                                              have hnoneOut : krmArrayFindByKey "name" cName (listToKrmArray ((sortContainerStatuses csRaw).map (encodeKrmContainerStatus rc0))) = none := by
                                                apply krmArrayFindByKey_listToKrmArray_none "name" cName (encodeKrmContainerStatus rc0) (sortContainerStatuses csRaw)
                                                intro cs hcsM
                                                obtain ⟨fs, hfeq, hfg⟩ := hEncObj cs
                                                refine ⟨fs, cs.name, hfeq, hfg, ?_⟩
                                                have hcsInRaw := (mem_sortContainerStatuses csRaw cs).mp hcsM
                                                have hnmIn : cs.name ∈ parsed.map ParsedKrmCS.name := hMapEq ▸ List.mem_map.mpr ⟨cs, hcsInRaw, rfl⟩
                                                rcases List.mem_map.mp hnmIn with ⟨p, hp, hpn⟩
                                                rw [← hpn]; exact hPFN cName hf p hp
                                              rw [hnoneOut]
                                            | some wv =>
                                              obtain ⟨p, hp, rfl, hpn⟩ := hPFS cName wv hf
                                              obtain ⟨cs, hcsIn, hcsN, hcsLeaf⟩ := hProjMem p hp
                                              have hcsSort : cs ∈ sortContainerStatuses csRaw := (mem_sortContainerStatuses csRaw cs).mpr hcsIn
                                              have hfindOut : krmArrayFindByKey "name" cName (listToKrmArray ((sortContainerStatuses csRaw).map (encodeKrmContainerStatus rc0))) =
                                                  some (encodeKrmContainerStatus rc0 cs) :=
                                                krmArrayFindByKey_listToKrmArray_some "name" cName ContainerStatusIR.name (encodeKrmContainerStatus rc0) hSortNd
                                                  (fun q _ => hEncObj q) hcsSort (hcsN.trans hpn)
                                              rw [hfindOut]
                                              have hrcOk' : p.restartCount = rc0 ∨ ("status.containerStatuses." ++ p.name ++ ".restartCount") ∈ dropped := by
                                                rcases hRCProps p hp with h1 | h2
                                                · exact Or.inl h1
                                                · exact Or.inr (hsub2 _ (List.mem_append_right _ h2))
                                              rw [← hpn] at hnotCov
                                              exact hcsLeaf rc0 r1 dropped (fun d hd => hsub2 d (List.mem_append_left _ hd)) hrcOk' hnotCov
                              | null | bool _ | int _ | str _ | obj _ => cases hcst
                          · have h1 : st1.get k = stObj.get k := updateKrmField_get_ne hk1 _ _
                            have h2 : (encodeKrmPodStatus res).get k = none := by
                              unfold encodeKrmPodStatus; dsimp only
                              rw [hoptGet, ite_neg' (Ne.symm hk1), hoptGet, ite_neg' (Ne.symm hk4), hoptGet, ite_neg' (Ne.symm hk2), hoptGet, ite_neg' (Ne.symm hk3)]; rfl
                            rw [h1, h2]
                            cases hg : stObj.get k with
                            | none => rfl
                            | some sv =>
                              exfalso
                              have hnotA : ["conditions", "containerStatuses", "observedGeneration", "phase"].contains k = false := by
                                simp [hk1, hk2, hk3, hk4]
                              have hmem := checkExtraKrmFields_mem hx hg hnotA
                              have hjd : joinDot "status" k = "status." ++ k := rfl
                              rw [hjd] at hmem
                              have hcov := coveredBy_of_mem (p1 := [.field "status", .field k]) (p2 := rest')
                                (hsub0 _ hmem)
                                (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                (by simp [formatLeafPath, formatLeafPathAux])
                              simp only [List.cons_append, List.nil_append] at hcov
                              rw [hnotCov] at hcov; cases hcov
    | null | bool _ | int _ | str _ | arr _ => cases hdec


end Nayutar.K8sMap.Proof
