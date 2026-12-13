import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.LeafAtBase

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem krmAllGt_strip {a t : String} : ∀ {fs : KrmFields},
    krmAllGt a fs → krmAllGt a (fs.strip t)
  | .nil, _ => trivial
  | .cons k v rest, h => by
    simp only [KrmFields.strip]
    split
    · exact krmAllGt_strip h.2
    · exact ⟨h.1, krmAllGt_strip h.2⟩

theorem krmFields_strip_sorted {t : String} : ∀ {fs : KrmFields},
    krmFieldsSorted fs → krmFieldsSorted (fs.strip t)
  | .nil, _ => trivial
  | .cons k v rest, h => by
    simp only [KrmFields.strip]
    split
    · exact krmFields_strip_sorted h.2
    · exact ⟨krmAllGt_strip h.1, krmFields_strip_sorted h.2⟩

theorem insertKrmIfAbsent_sorted {t : String} {v : KrmValue} {fs : KrmFields}
    (hs : krmFieldsSorted fs) : krmFieldsSorted (insertKrmIfAbsent t v fs) := by
  unfold insertKrmIfAbsent
  cases hg : fs.get t with
  | some _ => simp [hs]
  | none => exact insertKrmSorted_sorted hs hg

theorem decodeKrmPolicyTypes_both : ∀ {xs : List KrmValue},
    decodeKrmPolicyTypes false false xs = .ok (true, true) →
    xs = [.str "Ingress", .str "Egress"] ∨ xs = [.str "Egress", .str "Ingress"]
  | [], h => by simp [decodeKrmPolicyTypes] at h
  | x :: xs, h => by
    cases x with
    | str s =>
      by_cases h1 : s = "Ingress"
      · subst h1
        simp only [decodeKrmPolicyTypes, Bool.false_eq_true, ite_false] at h
        cases xs with
        | nil => simp [decodeKrmPolicyTypes] at h
        | cons y ys =>
          cases y with
          | str s2 =>
            by_cases h2 : s2 = "Egress"
            · subst h2
              simp only [decodeKrmPolicyTypes, Bool.false_eq_true, ite_false] at h
              cases ys with
              | nil => exact Or.inl rfl
              | cons z _ =>
                cases z with
                | str s3 =>
                  by_cases h3 : s3 = "Ingress"; · subst h3; simp [decodeKrmPolicyTypes] at h
                  by_cases h4 : s3 = "Egress"; · subst h4; simp [decodeKrmPolicyTypes] at h
                  simp [decodeKrmPolicyTypes, h3, h4] at h
                | null | bool _ | int _ | arr _ | obj _ => simp [decodeKrmPolicyTypes] at h
            · by_cases h2' : s2 = "Ingress"
              · subst h2'; simp [decodeKrmPolicyTypes] at h
              · simp [decodeKrmPolicyTypes, h2, h2'] at h
          | null | bool _ | int _ | arr _ | obj _ => simp [decodeKrmPolicyTypes] at h
      · by_cases h1' : s = "Egress"
        · subst h1'
          simp only [decodeKrmPolicyTypes, Bool.false_eq_true, ite_false] at h
          cases xs with
          | nil => simp [decodeKrmPolicyTypes] at h
          | cons y ys =>
            cases y with
            | str s2 =>
              by_cases h2 : s2 = "Ingress"
              · subst h2
                simp only [decodeKrmPolicyTypes, Bool.false_eq_true, ite_false] at h
                cases ys with
                | nil => exact Or.inr rfl
                | cons z _ =>
                  cases z with
                  | str s3 =>
                    by_cases h3 : s3 = "Ingress"; · subst h3; simp [decodeKrmPolicyTypes] at h
                    by_cases h4 : s3 = "Egress"; · subst h4; simp [decodeKrmPolicyTypes] at h
                    simp [decodeKrmPolicyTypes, h3, h4] at h
                  | null | bool _ | int _ | arr _ | obj _ => simp [decodeKrmPolicyTypes] at h
              · by_cases h2' : s2 = "Egress"
                · subst h2'; simp [decodeKrmPolicyTypes] at h
                · simp [decodeKrmPolicyTypes, h2, h2'] at h
            | null | bool _ | int _ | arr _ | obj _ => simp [decodeKrmPolicyTypes] at h
        · simp [decodeKrmPolicyTypes, h1, h1'] at h
    | null | bool _ | int _ | arr _ | obj _ => simp [decodeKrmPolicyTypes] at h

theorem krmArrSorted_mem : ∀ {arr : KrmArray} {v : KrmValue},
    krmArrSorted arr → v ∈ krmArrayToList arr → krmTreeSorted v
  | .nil, _, _, hm => nomatch hm
  | .cons x xs, v, hs, hm => by
    simp only [krmArrayToList, List.mem_cons] at hm
    rcases hm with rfl | hmt
    · exact hs.1
    · exact krmArrSorted_mem hs.2 hmt

theorem decodeKrmNetpolDirRulesAux_norm {mode : Mode} {dir : Nayutar.Netpol.Direction} :
    ∀ {idx : Nat} {saw : Bool} {items : List KrmValue} {rs : List NetpolRuleIR} {intra' : Bool} {dr : List String},
    (∀ v ∈ items, krmTreeSorted v) →
    decodeKrmNetpolDirRulesAux mode dir idx saw items = .ok (rs, intra', dr) →
    let dirKey := match dir with | .ingress => "ingress" | .egress => "egress"
    let peerField := match dir with | .ingress => "from" | .egress => "to"
    (saw = true → intra' = true) ∧
    (∀ r ∈ rs, r.direction = dir) ∧
    (items.filter (isIntraNetpolKrmRule peerField)).length = (if saw = false ∧ intra' = true then 1 else 0) ∧
    (∀ v ∈ items.filter (isIntraNetpolKrmRule peerField),
      ∃ rObj, v = .obj rObj ∧
        rObj.get peerField = some (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) ∧
        rObj.get "ports" = none ∧
        ∀ k w, rObj.get k = some w → [peerField, "ports"].contains k = false → ("spec." ++ dirKey ++ "." ++ k) ∈ dr) ∧
    (items.filter (fun v => !isIntraNetpolKrmRule peerField v)).length = rs.length ∧
    ∀ (j : Nat) (hj1 : j < (items.filter (fun v => !isIntraNetpolKrmRule peerField v)).length) (hj2 : j < rs.length),
      ∃ rObj, (items.filter (fun v => !isIntraNetpolKrmRule peerField v))[j]'hj1 = .obj rObj ∧
        krmTreeSorted (.obj rObj) ∧
        (∀ k w, rObj.get k = some w → [peerField, "ports"].contains k = false → ("spec." ++ dirKey ++ "." ++ k) ∈ dr) ∧
        rObj.get peerField = some (.arr (.cons (.obj (encodeKrmNetpolPeerFields (rs[j]'hj2).peer)) .nil)) ∧
        (match normKrmNetpolRule (.obj rObj) with | .obj r2 => r2.get "ports" | _ => none) =
          encodeKrmNetpolPorts (rs[j]'hj2).protocol (rs[j]'hj2).ports
  | _, saw, [], rs, intra', dr, _, h => by
    simp only [decodeKrmNetpolDirRulesAux, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl, rfl⟩
    refine ⟨id, fun _ hm => (nomatch hm), ?_, fun _ hm => (nomatch hm), rfl, fun _ hj _ => by simp at hj⟩
    cases saw <;> rfl
  | idx, saw, it :: rest, rs, intra', dr, hallS, h => by
    have hitS := hallS it List.mem_cons_self
    have hrestS : ∀ v ∈ rest, krmTreeSorted v := fun v hv => hallS v (List.mem_cons_of_mem _ hv)
    cases it with
    | null | bool _ | int _ | str _ | arr _ => simp [decodeKrmNetpolDirRulesAux] at h
    | obj rObj =>
      have hbody : ∀ (dir' : Nayutar.Netpol.Direction) (dirKey peerField : String),
          dirKey = (match dir' with | .ingress => "ingress" | .egress => "egress") →
          peerField = (match dir' with | .ingress => "from" | .egress => "to") →
          (do
            let d0 ← checkExtraKrmFields mode ("spec." ++ dirKey) [peerField, "ports"] rObj
            let peerObj : KrmFields ←
              match rObj.get peerField with
              | none => .error .unsupportedFeature
              | some (.arr (.cons (.obj po) .nil)) => .ok po
              | some (.arr (.cons _ .nil)) => .error .malformed
              | some (.arr _) => .error .unsupportedFeature
              | some _ => .error .malformed
            match peerObj.get "podSelector" with
            | some (.obj psObj) =>
              let hasPorts := (rObj.get "ports").isSome
              match psObj, peerObj with
              | .nil, .cons _ _ .nil =>
                if hasPorts then .error .unsupportedFeature
                else if saw then .error .malformed
                else do
                  let (rs', intra', dr') ← decodeKrmNetpolDirRulesAux mode dir' idx true rest
                  .ok (rs', intra', d0 ++ dr')
              | _, _ => .error .unsupportedFeature
            | some _ => .error .malformed
            | none => do
              let peer ← decodeKrmNetpolPeer peerObj
              let (proto, ports) ← decKrmOptNetpolPorts (rObj.get "ports")
              let rule : NetpolRuleIR := {
                key := dirKey ++ "-" ++ natToDecStr idx
                direction := dir'
                peer := peer
                protocol := proto
                ports := ports
              }
              let (rs', intra', dr') ← decodeKrmNetpolDirRulesAux mode dir' (idx + 1) saw rest
              .ok (rule :: rs', intra', d0 ++ dr')) = .ok (rs, intra', dr) →
          (saw = true → intra' = true) ∧
          (∀ r ∈ rs, r.direction = dir') ∧
          ((.obj rObj :: rest).filter (isIntraNetpolKrmRule peerField)).length = (if saw = false ∧ intra' = true then 1 else 0) ∧
          (∀ v ∈ (.obj rObj :: rest).filter (isIntraNetpolKrmRule peerField),
            ∃ rObj', v = .obj rObj' ∧
              rObj'.get peerField = some (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) ∧
              rObj'.get "ports" = none ∧
              ∀ k w, rObj'.get k = some w → [peerField, "ports"].contains k = false → ("spec." ++ dirKey ++ "." ++ k) ∈ dr) ∧
          ((.obj rObj :: rest).filter (fun v => !isIntraNetpolKrmRule peerField v)).length = rs.length ∧
          ∀ (j : Nat) (hj1 : j < ((.obj rObj :: rest).filter (fun v => !isIntraNetpolKrmRule peerField v)).length) (hj2 : j < rs.length),
            ∃ rObj', ((.obj rObj :: rest).filter (fun v => !isIntraNetpolKrmRule peerField v))[j]'hj1 = .obj rObj' ∧
              krmTreeSorted (.obj rObj') ∧
              (∀ k w, rObj'.get k = some w → [peerField, "ports"].contains k = false → ("spec." ++ dirKey ++ "." ++ k) ∈ dr) ∧
              rObj'.get peerField = some (.arr (.cons (.obj (encodeKrmNetpolPeerFields (rs[j]'hj2).peer)) .nil)) ∧
              (match normKrmNetpolRule (.obj rObj') with | .obj r2 => r2.get "ports" | _ => none) =
                encodeKrmNetpolPorts (rs[j]'hj2).protocol (rs[j]'hj2).ports := by
        intro dir' dirKey peerField hdkEq hpfEq h
        simp only [bind, Except.bind] at h
        cases hx : checkExtraKrmFields mode ("spec." ++ dirKey) [peerField, "ports"] rObj with
        | error _ => rw [hx] at h; cases h
        | ok d0 =>
          rw [hx] at h; try dsimp only at h
          have hd0Mem : ∀ k w, rObj.get k = some w → [peerField, "ports"].contains k = false → ("spec." ++ dirKey ++ "." ++ k) ∈ d0 := by
            intro k w hg hn
            have hm := checkExtraKrmFields_mem hx hg hn
            have hne : "spec." ++ dirKey ≠ "" := by rw [hdkEq]; cases dir' <;> decide
            unfold joinDot at hm; simp [hne] at hm; exact hm
          cases hpf : rObj.get peerField with
          | none => rw [hpf] at h; cases h
          | some pv =>
            cases pv with
            | arr pa =>
              cases pa with
              | nil => rw [hpf] at h; (try dsimp only at h); cases h
              | cons p0 pt =>
                cases pt with
                | cons _ _ => rw [hpf] at h; cases p0 <;> cases h
                | nil =>
                  cases p0 with
                  | obj peerObj =>
                    rw [hpf] at h; try dsimp only at h
                    have hpeerS : krmTreeSorted (.obj peerObj) := (krmFldsTreeSorted_get hitS.2 hpf).1
                    cases hps : peerObj.get "podSelector" with
                    | some psv =>
                      rw [hps] at h; try dsimp only at h
                      cases psv with
                      | obj psObj =>
                        cases psObj with
                        | cons _ _ _ => (try dsimp only at h); cases h
                        | nil =>
                          cases hpo : peerObj with
                          | nil => rw [hpo] at h; (try dsimp only at h); cases h
                          | cons pk0 pv0 ptl =>
                            cases ptl with
                            | cons _ _ _ => rw [hpo] at h; (try dsimp only at h); cases h
                            | nil =>
                              rw [hpo] at h hps; try dsimp only at h
                              have hpk0 : pk0 = "podSelector" ∧ pv0 = .obj .nil := by
                                simp only [KrmFields.get] at hps
                                split at hps
                                · rename_i hpkEq; cases hps; exact ⟨hpkEq, rfl⟩
                                · cases hps
                              obtain ⟨rfl, rfl⟩ := hpk0
                              rw [hpo] at hpf
                              split at h; · cases h
                              rename_i hnoPorts
                              have hportsNone : rObj.get "ports" = none := by
                                cases hg : rObj.get "ports" with | none => rfl | some _ => rw [hg] at hnoPorts; simp at hnoPorts
                              split at h; · cases h
                              rename_i hsawF
                              have hsawFalse : saw = false := by cases saw <;> simp at hsawF ⊢
                              cases htl : decodeKrmNetpolDirRulesAux mode dir' idx true rest with
                              | error _ => rw [htl] at h; cases h
                              | ok t3 =>
                                rw [htl] at h; rcases t3 with ⟨rs', intra0, dr'⟩; cases h
                                obtain ⟨ihSaw, ihDir, ihLenI, ihMemI, ihLenO, ihGetO⟩ := decodeKrmNetpolDirRulesAux_norm hrestS htl
                                try dsimp only at ihLenI ihMemI ihLenO ihGetO
                                rw [← hpfEq] at ihLenI ihLenO
                                rw [← hdkEq, ← hpfEq] at ihMemI ihGetO
                                have hintraT : intra0 = true := ihSaw rfl
                                have hisIntra : isIntraNetpolKrmRule peerField (.obj rObj) = true := by
                                  unfold isIntraNetpolKrmRule; dsimp only; rw [hportsNone, hpf]; rfl
                                simp only [List.filter_cons, hisIntra, Bool.not_true, ite_true]
                                refine ⟨(fun hc => by rw [hsawFalse] at hc; cases hc), ihDir, ?_, ?_, ihLenO, ?_⟩
                                · simp only [List.length_cons, ihLenI, hsawFalse, hintraT, and_self, ite_true]
                                  simp
                                · intro v hv
                                  rcases List.mem_cons.mp hv with rfl | hvt
                                  · exact ⟨rObj, rfl, hpf, hportsNone, fun k w g n => List.mem_append_left _ (hd0Mem k w g n)⟩
                                  · obtain ⟨ro, h1, h2, h3, h4⟩ := ihMemI v hvt
                                    exact ⟨ro, h1, h2, h3, fun k w g n => List.mem_append_right _ (h4 k w g n)⟩
                                · intro j hj1 hj2
                                  obtain ⟨ro, h1, h2, h3, h4, h5⟩ := ihGetO j hj1 hj2
                                  exact ⟨ro, h1, h2, fun k w g n => List.mem_append_right _ (h3 k w g n), h4, h5⟩
                      | null | bool _ | int _ | str _ | arr _ => (try dsimp only at h); cases h
                    | none =>
                      rw [hps] at h; try dsimp only at h
                      have hnotIntra : isIntraNetpolKrmRule peerField (.obj rObj) = false := by
                        unfold isIntraNetpolKrmRule; dsimp only; rw [hpf]
                        cases hpo : peerObj with
                        | nil => simp
                        | cons pk0 pv0 ptl =>
                          cases ptl with
                          | cons _ _ _ => simp
                          | nil =>
                            cases pv0 with
                            | obj fs =>
                              cases fs with
                              | nil =>
                                by_cases h1 : pk0 = "podSelector"
                                · subst h1; rw [hpo] at hps; simp [KrmFields.get] at hps
                                · simp [h1]
                              | cons _ _ _ => simp
                            | null | bool _ | int _ | str _ | arr _ => simp
                      cases hpeer : decodeKrmNetpolPeer peerObj with
                      | error _ => rw [hpeer] at h; cases h
                      | ok peer =>
                        rw [hpeer] at h; try dsimp only at h
                        cases hports : decKrmOptNetpolPorts (rObj.get "ports") with
                        | error _ => rw [hports] at h; cases h
                        | ok pp =>
                          rw [hports] at h; rcases pp with ⟨proto, ports⟩; try dsimp only at h
                          cases htl : decodeKrmNetpolDirRulesAux mode dir' (idx + 1) saw rest with
                          | error _ => rw [htl] at h; cases h
                          | ok t3 =>
                            rw [htl] at h; rcases t3 with ⟨rs', intra0, dr'⟩; cases h
                            obtain ⟨ihSaw, ihDir, ihLenI, ihMemI, ihLenO, ihGetO⟩ := decodeKrmNetpolDirRulesAux_norm hrestS htl
                            try dsimp only at ihLenI ihMemI ihLenO ihGetO
                            rw [← hpfEq] at ihLenI ihLenO
                            rw [← hdkEq, ← hpfEq] at ihMemI ihGetO
                            have hpeerEq : peerObj = encodeKrmNetpolPeerFields peer := by
                              unfold decodeKrmNetpolPeer at hpeer; split at hpeer; · cases hpeer
                              rename_i hko; have hko' : krmFieldsKeysOnly ["namespaceSelector", "ipBlock"] peerObj = true := by simpa using hko
                              cases hns : peerObj.get "namespaceSelector" with
                              | some nsv =>
                                cases hip : peerObj.get "ipBlock" with
                                | some _ => rw [hns, hip] at hpeer; cases nsv <;> ((try dsimp only at hpeer); cases hpeer)
                                | none =>
                                  rw [hns, hip] at hpeer
                                  cases nsv with
                                  | obj nsObj =>
                                    dsimp only at hpeer
                                    split at hpeer
                                    · rename_i lk pt
                                      cases hlkB : (lk != namespaceMetadataLabel) with
                                      | true => rw [hlkB] at hpeer; cases hpeer
                                      | false =>
                                        rw [hlkB] at hpeer; simp only [Bool.false_eq_true, ite_false] at hpeer
                                        have hlk : lk = namespaceMetadataLabel := by simpa using hlkB
                                        cases htnB : Nayutar.Netpol.isValidTenantName pt with
                                        | false => rw [htnB] at hpeer; cases hpeer
                                        | true =>
                                          rw [htnB] at hpeer; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hpeer
                                          cases hpeer; subst hlk
                                          apply krmFieldsSorted_ext peerObj (encodeKrmNetpolPeerFields (.tenant pt)) hpeerS.1 ⟨trivial, trivial⟩
                                          intro q
                                          by_cases hq : q = "namespaceSelector"
                                          · subst hq; rw [hns]; rfl
                                          · by_cases hq2 : q = "ipBlock"
                                            · subst hq2; rw [hip]; simp [encodeKrmNetpolPeerFields, KrmFields.get]
                                            · rw [krmFieldsKeysOnly_get_none (by simp [hq, hq2]) hko']
                                              simp [encodeKrmNetpolPeerFields, KrmFields.get, Ne.symm hq]
                                    · rename_i lk _ _
                                      cases hlkB : (lk != namespaceMetadataLabel) <;> (rw [hlkB] at hpeer; cases hpeer)
                                    · cases hpeer
                                    · cases hpeer
                                    · cases hpeer
                                  | null | bool _ | int _ | str _ | arr _ => (try dsimp only at hpeer); cases hpeer
                              | none =>
                                cases hip : peerObj.get "ipBlock" with
                                | none => rw [hns, hip] at hpeer; (try dsimp only at hpeer); cases hpeer
                                | some ipv =>
                                  rw [hns, hip] at hpeer
                                  cases ipv with
                                  | obj ipObj =>
                                    dsimp only at hpeer
                                    have hipS := krmFldsTreeSorted_get hpeerS.2 hip
                                    cases hex : (ipObj.get "except").isSome with
                                    | true => rw [hex] at hpeer; cases hpeer
                                    | false =>
                                      rw [hex] at hpeer; simp only [Bool.false_eq_true, ite_false] at hpeer
                                      cases hkoIp' : krmFieldsKeysOnly ["cidr"] ipObj with
                                      | false => rw [hkoIp'] at hpeer; cases hpeer
                                      | true =>
                                        rw [hkoIp'] at hpeer; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hpeer
                                        cases hc : ipObj.get "cidr" with
                                        | none => rw [hc] at hpeer; cases hpeer
                                        | some v__0 =>
                                          cases v__0 with
                                          | str c =>
                                            rw [hc] at hpeer; dsimp only at hpeer
                                            cases hci : (parseCIDR c).isSome with
                                            | false => rw [hci] at hpeer; cases hpeer
                                            | true =>
                                              rw [hci] at hpeer; simp only [ite_true] at hpeer
                                              cases hpeer
                                              have hipEq : ipObj = .cons "cidr" (.str c) .nil := by
                                                apply krmFieldsSorted_ext ipObj (.cons "cidr" (.str c) .nil) hipS.1 ⟨trivial, trivial⟩
                                                intro q; by_cases hq : q = "cidr"
                                                · subst hq; rw [hc]; rfl
                                                · rw [krmFieldsKeysOnly_get_none (by simp [hq]) hkoIp']; simp [KrmFields.get, Ne.symm hq]
                                              apply krmFieldsSorted_ext peerObj (encodeKrmNetpolPeerFields (.cidr c)) hpeerS.1 ⟨trivial, trivial⟩
                                              intro q; by_cases hq : q = "ipBlock"
                                              · subst hq; rw [hip, hipEq]; rfl
                                              · by_cases hq2 : q = "namespaceSelector"
                                                · subst hq2; rw [hns]; simp [encodeKrmNetpolPeerFields, KrmFields.get]
                                                · rw [krmFieldsKeysOnly_get_none (by simp [hq, hq2]) hko']
                                                  simp [encodeKrmNetpolPeerFields, KrmFields.get, Ne.symm hq]
                                          | null | bool _ | int _ | arr _ | obj _ => rw [hc] at hpeer; (try dsimp only at hpeer); cases hpeer
                                  | null | bool _ | int _ | str _ | arr _ => (try dsimp only at hpeer); cases hpeer
                            have hportsEq : (match normKrmNetpolRule (.obj rObj) with | .obj r2 => r2.get "ports" | _ => none) =
                                encodeKrmNetpolPorts proto ports := by
                              unfold normKrmNetpolRule
                              dsimp only
                              rw [updateKrmField_get_self, stripKrmFieldWhen_get_self "ports" isEmptyKrm (krmFieldsSorted_keysDistinct hitS.1)]
                              unfold decKrmOptNetpolPorts at hports
                              cases hg : rObj.get "ports" with
                              | none => rw [hg] at hports; cases hports; rfl
                              | some pv =>
                                rw [hg] at hports; unfold decodeKrmNetpolPorts at hports
                                cases pv with
                                | arr pa =>
                                  cases pa with
                                  | nil => cases hports; rfl
                                  | cons p1 pt1 =>
                                    cases pt1 with
                                    | cons _ _ => cases p1 <;> cases hports
                                    | nil =>
                                      cases p1 with
                                      | obj pObj =>
                                        have hpObjS : krmFieldsSorted pObj := (krmFldsTreeSorted_get hitS.2 hg).1.1
                                        simp only [isEmptyKrm, Bool.false_eq_true, ite_false, Option.map_some]
                                        simp only [bind, Except.bind] at hports
                                        have hAfterRg : ∀ (pr0 : Nayutar.Netpol.RuleProto) (isSctp isNamed : Bool) (prRng : Option PortRangeIR),
                                            (isSctp = false → (pr0 = .tcp ∨ pr0 = .udp) ∧
                                              (insertKrmIfAbsent "protocol" (.str "TCP") pObj).get "protocol" = some (.str (if pr0 == .tcp then "TCP" else "UDP"))) →
                                            (isNamed = false →
                                              (pObj.get "port" = none ∧ pObj.get "endPort" = none ∧ prRng = none) ∨
                                              (∃ lo, pObj.get "port" = some (.int lo) ∧ pObj.get "endPort" = none ∧ prRng = some { min := lo, max := lo }) ∨
                                              (∃ lo hi, lo ≤ hi ∧ pObj.get "port" = some (.int lo) ∧ pObj.get "endPort" = some (.int hi) ∧ prRng = some { min := lo, max := hi })) →
                                            (if !krmFieldsKeysOnly ["protocol", "port", "endPort"] pObj then Except.error Error.unsupportedFeature
                                             else if isSctp then Except.error Error.unsupportedFeature
                                             else if isNamed then Except.error Error.unsupportedFeature
                                             else Except.ok (pr0, prRng)) = .ok (proto, ports) →
                                            some (KrmValue.arr (.cons (.obj (normKrmNetpolPortObj pObj)) .nil)) =
                                            encodeKrmNetpolPorts proto ports := by
                                          intro pr0 isSctp isNamed prRng hprInfo hrgInfo hports
                                          split at hports; · cases hports
                                          rename_i hkoP; have hkoP' : krmFieldsKeysOnly ["protocol", "port", "endPort"] pObj = true := by simpa using hkoP
                                          split at hports; · cases hports
                                          rename_i hnotSctp
                                          have hsF : isSctp = false := by cases isSctp <;> simp at hnotSctp ⊢
                                          split at hports; · cases hports
                                          rename_i hnotNamed
                                          have hnF : isNamed = false := by cases isNamed <;> simp at hnotNamed ⊢
                                          cases hports
                                          have hprStr := hprInfo hsF
                                          let p1 := insertKrmIfAbsent "protocol" (.str "TCP") pObj
                                          have hp1S : krmFieldsSorted p1 := insertKrmIfAbsent_sorted hpObjS
                                          have hp1Port : p1.get "port" = pObj.get "port" := insertKrmIfAbsent_get_ne (by decide) _ _
                                          have hp1End : p1.get "endPort" = pObj.get "endPort" := insertKrmIfAbsent_get_ne (by decide) _ _
                                          have hp1Oth : ∀ q, q ≠ "protocol" → q ≠ "port" → q ≠ "endPort" → p1.get q = none := fun q h1 h2 h3 => by
                                            rw [insertKrmIfAbsent_get_ne h1]; exact krmFieldsKeysOnly_get_none (by simp [h1, h2, h3]) hkoP'
                                          have hnormEq : normKrmNetpolPortObj pObj =
                                              match (generalizing := false) ports with
                                              | none => .cons "protocol" (.str (if proto == Nayutar.Netpol.RuleProto.tcp then "TCP" else "UDP")) .nil
                                              | some pr => optKrm "endPort" (if pr.max > pr.min then some (.int pr.max) else none)
                                                  (.cons "port" (.int pr.min) (.cons "protocol" (.str (if proto == Nayutar.Netpol.RuleProto.tcp then "TCP" else "UDP")) .nil)) := by
                                            unfold normKrmNetpolPortObj
                                            change (match p1.get "port", p1.get "endPort" with | some (.int lo), some (.int hi) => if lo == hi then p1.strip "endPort" else p1 | _, _ => p1) = _
                                            rw [hp1Port, hp1End]
                                            rcases hrgInfo hnF with ⟨gp, ge, rfl⟩ | ⟨lo, gp, ge, rfl⟩ | ⟨lo, hi, hle, gp, ge, rfl⟩
                                            · rw [gp, ge]; try dsimp only
                                              apply krmFieldsSorted_ext p1 _ hp1S (by simp [krmFieldsSorted, krmAllGt])
                                              intro q
                                              by_cases h1 : q = "protocol"; · subst h1; exact hprStr.2
                                              by_cases h2 : q = "port"; · subst h2; rw [hp1Port, gp]; simp [KrmFields.get]
                                              by_cases h3 : q = "endPort"; · subst h3; rw [hp1End, ge]; simp [KrmFields.get]
                                              rw [hp1Oth q h1 h2 h3]; simp [KrmFields.get, Ne.symm h1]
                                            · rw [gp, ge]; try dsimp only
                                              have hng : ¬ (lo > lo) := by omega
                                              simp only [hng, ite_false, optKrm]
                                              apply krmFieldsSorted_ext p1 _ hp1S (by simp [krmFieldsSorted, krmAllGt]; decide)
                                              intro q
                                              by_cases h1 : q = "protocol"; · subst h1; rw [hprStr.2]; simp [KrmFields.get]
                                              by_cases h2 : q = "port"; · subst h2; rw [hp1Port, gp]; simp [KrmFields.get]
                                              by_cases h3 : q = "endPort"; · subst h3; rw [hp1End, ge]; simp [KrmFields.get]
                                              rw [hp1Oth q h1 h2 h3]; simp [KrmFields.get, Ne.symm h1, Ne.symm h2]
                                            · rw [gp, ge]; try dsimp only
                                              by_cases hlt : hi > lo
                                              · have hne : (lo == hi) = false := beq_eq_false_iff_ne.mpr (by omega)
                                                simp only [hne, Bool.false_eq_true, ite_false, hlt, ite_true, optKrm]
                                                apply krmFieldsSorted_ext p1 _ hp1S (by simp [krmFieldsSorted, krmAllGt]; decide)
                                                intro q
                                                by_cases h1 : q = "protocol"; · subst h1; rw [hprStr.2]; simp [KrmFields.get]
                                                by_cases h2 : q = "port"; · subst h2; rw [hp1Port, gp]; simp [KrmFields.get]
                                                by_cases h3 : q = "endPort"; · subst h3; rw [hp1End, ge]; simp [KrmFields.get]
                                                rw [hp1Oth q h1 h2 h3]; simp [KrmFields.get, Ne.symm h1, Ne.symm h2, Ne.symm h3]
                                              · have heq : lo = hi := by omega
                                                subst heq
                                                simp only [beq_self_eq_true, ite_true, hlt, ite_false, optKrm]
                                                apply krmFieldsSorted_ext (p1.strip "endPort") _ (krmFields_strip_sorted hp1S) (by simp [krmFieldsSorted, krmAllGt]; decide)
                                                intro q
                                                by_cases h1 : q = "protocol"; · subst h1; rw [krmFields_strip_get_ne (by decide), hprStr.2]; simp [KrmFields.get]
                                                by_cases h2 : q = "port"; · subst h2; rw [krmFields_strip_get_ne (by decide), hp1Port, gp]; simp [KrmFields.get]
                                                by_cases h3 : q = "endPort"; · subst h3; rw [krmFields_strip_get_self]; simp [KrmFields.get]
                                                rw [krmFields_strip_get_ne h3, hp1Oth q h1 h2 h3]; simp [KrmFields.get, Ne.symm h1, Ne.symm h2]
                                          rw [hnormEq]
                                          rcases hprStr.1 with rfl | rfl <;> cases ports <;> simp [encodeKrmNetpolPorts]
                                        have hAfterPr : ∀ (pr0 : Nayutar.Netpol.RuleProto) (isSctp : Bool),
                                            (isSctp = false → (pr0 = .tcp ∨ pr0 = .udp) ∧
                                              (insertKrmIfAbsent "protocol" (.str "TCP") pObj).get "protocol" = some (.str (if pr0 == .tcp then "TCP" else "UDP"))) →
                                            ((do
                                              let (isNamedPort, portsRange) : Bool × Option PortRangeIR ←
                                                match pObj.get "port", pObj.get "endPort" with
                                                | none, none => Except.ok (false, none)
                                                | none, some _ => Except.error Error.malformed
                                                | some (.str _), none => Except.ok (true, none)
                                                | some (.str _), some (.int hi) =>
                                                  if decide (minPort ≤ hi ∧ hi ≤ maxPort) then Except.ok (true, none) else Except.error Error.malformed
                                                | some (.str _), some _ => Except.error Error.malformed
                                                | some (.int lo), none =>
                                                  if decide (minPort ≤ lo ∧ lo ≤ maxPort) then Except.ok (false, some { min := lo, max := lo }) else Except.error Error.malformed
                                                | some (.int lo), some (.int hi) =>
                                                  if decide (minPort ≤ lo ∧ lo ≤ hi ∧ hi ≤ maxPort) then Except.ok (false, some { min := lo, max := hi }) else Except.error Error.malformed
                                                | _, _ => Except.error Error.malformed
                                              if !krmFieldsKeysOnly ["protocol", "port", "endPort"] pObj then Except.error Error.unsupportedFeature
                                              else if isSctp then Except.error Error.unsupportedFeature
                                              else if isNamedPort then Except.error Error.unsupportedFeature
                                              else Except.ok (pr0, portsRange)) :
                                              Except Error (Nayutar.Netpol.RuleProto × Option PortRangeIR)) = .ok (proto, ports) →
                                            some (KrmValue.arr (.cons (.obj (normKrmNetpolPortObj pObj)) .nil)) =
                                            encodeKrmNetpolPorts proto ports := by
                                          intro pr0 isSctp hprInfo hports
                                          simp only [bind, Except.bind] at hports
                                          cases gp : pObj.get "port" with
                                          | none =>
                                            cases ge : pObj.get "endPort" with
                                            | none => rw [gp, ge] at hports; (try dsimp only at hports); exact hAfterRg pr0 isSctp false none hprInfo (fun _ => Or.inl ⟨gp, ge, rfl⟩) hports
                                            | some _ => rw [gp, ge] at hports; (try dsimp only at hports); cases hports
                                          | some pv0 =>
                                            cases pv0 with
                                            | str _ =>
                                              cases ge : pObj.get "endPort" with
                                              | none => rw [gp, ge] at hports; (try dsimp only at hports); exact hAfterRg pr0 isSctp true none hprInfo (fun h => by cases h) hports
                                              | some ev0 =>
                                                rw [gp, ge] at hports
                                                cases ev0 with
                                                | int hi =>
                                                  (try dsimp only at hports); split at hports
                                                  · exact hAfterRg pr0 isSctp true none hprInfo (fun h => by cases h) hports
                                                  · cases hports
                                                | null | bool _ | str _ | arr _ | obj _ => (try dsimp only at hports); cases hports
                                            | int lo =>
                                              cases ge : pObj.get "endPort" with
                                              | none =>
                                                rw [gp, ge] at hports; (try dsimp only at hports); split at hports
                                                · exact hAfterRg pr0 isSctp false (some { min := lo, max := lo }) hprInfo (fun _ => Or.inr (Or.inl ⟨lo, gp, ge, rfl⟩)) hports
                                                · cases hports
                                              | some ev0 =>
                                                rw [gp, ge] at hports
                                                cases ev0 with
                                                | int hi =>
                                                  (try dsimp only at hports); split at hports
                                                  · rename_i hrng; have hrng' := decide_eq_true_eq.mp hrng
                                                    exact hAfterRg pr0 isSctp false (some { min := lo, max := hi }) hprInfo (fun _ => Or.inr (Or.inr ⟨lo, hi, hrng'.2.1, gp, ge, rfl⟩)) hports
                                                  · cases hports
                                                | null | bool _ | str _ | arr _ | obj _ => (try dsimp only at hports); cases hports
                                            | null | bool _ | arr _ | obj _ => rw [gp] at hports; cases pObj.get "endPort" <;> ((try dsimp only at hports); cases hports)
                                        cases gpr : pObj.get "protocol" with
                                        | none =>
                                          rw [gpr] at hports; try dsimp only at hports
                                          exact hAfterPr .tcp false (fun _ => ⟨Or.inl rfl, by rw [insertKrmIfAbsent_get_self, gpr]; rfl⟩) hports
                                        | some x =>
                                          rw [gpr] at hports
                                          cases x with
                                          | str s =>
                                            by_cases a1 : s = "TCP"
                                            · subst a1; try dsimp only at hports
                                              exact hAfterPr .tcp false (fun _ => ⟨Or.inl rfl, by rw [insertKrmIfAbsent_get_self, gpr]; rfl⟩) hports
                                            · by_cases a2 : s = "UDP"
                                              · subst a2; try dsimp only at hports
                                                exact hAfterPr .udp false (fun _ => ⟨Or.inr rfl, by rw [insertKrmIfAbsent_get_self, gpr]; rfl⟩) hports
                                              · by_cases a3 : s = "SCTP"
                                                · subst a3; try dsimp only at hports
                                                  exact hAfterPr .tcp true (fun h => by cases h) hports
                                                · simp [a1, a2, a3] at hports
                                          | null | bool _ | int _ | arr _ | obj _ => (try dsimp only at hports); cases hports
                                      | null | bool _ | int _ | str _ | arr _ => (try dsimp only at hports); cases hports
                                | null | bool _ | int _ | str _ | obj _ => (try dsimp only at hports); cases hports
                            simp only [List.filter_cons, hnotIntra, Bool.not_false, ite_true]
                            refine ⟨ihSaw, (fun r hr => Or.elim (List.mem_cons.mp hr) (fun heq => heq ▸ rfl) (fun hrt => ihDir r hrt)),
                              ihLenI, (fun v hv => let ⟨ro, h1, h2, h3, h4⟩ := ihMemI v hv; ⟨ro, h1, h2, h3, fun k w g n => List.mem_append_right _ (h4 k w g n)⟩),
                              by simp [ihLenO], ?_⟩
                            intro j hj1 hj2
                            cases j with
                            | zero =>
                              exact ⟨rObj, rfl, hitS, fun k w g n => List.mem_append_left _ (hd0Mem k w g n),
                                by simp only [List.getElem_cons_zero]; rw [← hpeerEq]; exact hpf, hportsEq⟩
                            | succ j' =>
                              obtain ⟨ro, h1, h2, h3, h4, h5⟩ := ihGetO j' (by simp at hj1; omega) (by simp at hj2; omega)
                              exact ⟨ro, h1, h2, fun k w g n => List.mem_append_right _ (h3 k w g n), h4, h5⟩
                  | null | bool _ | int _ | str _ | arr _ => rw [hpf] at h; (try dsimp only at h); cases h
            | null | bool _ | int _ | str _ | obj _ => rw [hpf] at h; (try dsimp only at h); cases h
      cases dir with
      | ingress => exact hbody .ingress "ingress" "from" rfl rfl h
      | egress => exact hbody .egress "egress" "to" rfl rfl h

theorem leafAtAux_netpolSpec {mode : Mode} {specObj : KrmFields}
    {ns : NetpolSpecIR} {dSpec dropped : List String}
    (hs : krmFieldsSorted specObj) (ht : krmFldsTreeSorted specObj)
    (hdec : decodeKrmNetpolSpec mode specObj = .ok (ns, dSpec))
    (hsub : ∀ d ∈ dSpec, d ∈ dropped) :
    ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
      leafAtAux ["spec"] (.obj (normKrmNetpolSpec specObj)) rest =
      leafAtAux ["spec"] (.obj (encodeKrmNetpolSpec ns)) rest := by
  have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
      (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
  unfold decodeKrmNetpolSpec at hdec; simp only [bind, Except.bind] at hdec
  cases hx0 : checkExtraKrmFields mode "spec" ["egress", "ingress", "podSelector", "policyTypes"] specObj with
  | error _ => rw [hx0] at hdec; cases hdec
  | ok d0 =>
    rw [hx0] at hdec; dsimp only at hdec
    cases hps : specObj.get "podSelector" with
    | none => rw [hps] at hdec; cases hdec
    | some psv =>
      cases psv with
      | obj psObj =>
        cases psObj with
        | cons _ _ _ => rw [hps] at hdec; dsimp only at hdec; cases hdec
        | nil =>
          rw [hps] at hdec; dsimp only at hdec
          have hFinish : ∀ (hasIng hasEgr : Bool) (ingOpt egrOpt : Option KrmArray) (dPt : List String)
              (ingRules : List NetpolRuleIR) (ingIntra : Bool) (d1 : List String)
              (egrRules : List NetpolRuleIR) (egrIntra : Bool) (d2 : List String),
              (hasIng = true ∧ hasEgr = true →
                (specObj.get "policyTypes" = none ∧ (specObj.get "egress").isSome = true) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Egress") (.cons (.str "Ingress") .nil)))) →
              (specObj.get "ingress" = ingOpt.map KrmValue.arr) →
              (specObj.get "egress" = egrOpt.map KrmValue.arr) →
              ((hasIng = true ∧ hasEgr = true) ∨ "spec.policyTypes" ∈ dPt) →
              ((match ingOpt with | none => Except.ok ([], false, []) | some arr => if !hasIng then .ok ([], false, ["spec.ingress"]) else decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList arr)) = .ok (ingRules, ingIntra, d1)) →
              ((match egrOpt with | none => Except.ok ([], false, []) | some arr => if !hasEgr then .ok ([], false, ["spec.egress"]) else decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList arr)) = .ok (egrRules, egrIntra, d2)) →
              (if ingIntra != egrIntra then Except.error Error.unsupportedFeature
               else
                 let allRules := ingRules ++ egrRules
                 if !decide (Nayutar.OrderedSet.step * Int.ofNat allRules.length ≤ Nayutar.OrderedSet.maxInt64) then Except.error Error.malformed
                 else
                   let intra : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
                   Except.ok (({ intraTenant := intra, rules := allRules } : NetpolSpecIR), d0 ++ dPt ++ d1 ++ d2)) = Except.ok (ns, dSpec) →
              ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                leafAtAux ["spec"] (.obj (normKrmNetpolSpec specObj)) rest =
                leafAtAux ["spec"] (.obj (encodeKrmNetpolSpec ns)) rest := by
            intro hasIng hasEgr ingOpt egrOpt dPt ingRules ingIntra d1 egrRules egrIntra d2 hptInfo hgIngArr hgEgrArr hdptInfo hiR heR hdec
            obtain ⟨hintraEq, hdec1⟩ := ite_bool_error_eq_ok hdec
            have hintEq : ingIntra = egrIntra := by simpa using hintraEq
            obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
            cases hdec2
            have hsub0 : ∀ d ∈ d0, d ∈ dropped := fun d hd => hsub d (by simp [hd])
            have hsubPt : ∀ d ∈ dPt, d ∈ dropped := fun d hd => hsub d (by simp [hd])
            have hsub1 : ∀ d ∈ d1, d ∈ dropped := fun d hd => hsub d (by simp [hd])
            have hsub2 : ∀ d ∈ d2, d ∈ dropped := fun d hd => hsub d (by simp [hd])
            let intraMode : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
            let nsF : NetpolSpecIR := { intraTenant := intraMode, rules := ingRules ++ egrRules }
            have hingAll : ∀ r ∈ ingRules, r.direction = .ingress := by
              cases hiO : ingOpt with
              | none => rw [hiO] at hiR; cases hiR; exact fun _ hm => nomatch hm
              | some arr =>
                rw [hiO] at hiR; dsimp only at hiR; split at hiR
                · cases hiR; exact fun _ hm => nomatch hm
                · have hgI : specObj.get "ingress" = some (.arr arr) := by rw [hgIngArr, hiO]; rfl
                  exact (decodeKrmNetpolDirRulesAux_norm (fun v hv => krmArrSorted_mem (krmFldsTreeSorted_get ht hgI) hv) hiR).2.1
            have hegrAll : ∀ r ∈ egrRules, r.direction = .egress := by
              cases heO : egrOpt with
              | none => rw [heO] at heR; cases heR; exact fun _ hm => nomatch hm
              | some arr =>
                rw [heO] at heR; dsimp only at heR; split at heR
                · cases heR; exact fun _ hm => nomatch hm
                · have hgE : specObj.get "egress" = some (.arr arr) := by rw [hgEgrArr, heO]; rfl
                  exact (decodeKrmNetpolDirRulesAux_norm (fun v hv => krmArrSorted_mem (krmFldsTreeSorted_get ht hgE) hv) heR).2.1
            have hfiltIng : (ingRules ++ egrRules).filter (fun r => r.direction == .ingress) = ingRules := by
              rw [List.filter_append, List.filter_eq_self.mpr (fun r hr => by simp [hingAll r hr]),
                List.filter_eq_nil_iff.mpr (fun r hr => by simp [hegrAll r hr]), List.append_nil]
            have hfiltEgr : (ingRules ++ egrRules).filter (fun r => r.direction == .egress) = egrRules := by
              rw [List.filter_append, List.filter_eq_nil_iff.mpr (fun r hr => by simp [hingAll r hr]),
                List.filter_eq_self.mpr (fun r hr => by simp [hegrAll r hr]), List.nil_append]
            have hdirLeaf : ∀ (dir : Nayutar.Netpol.Direction) (hasDir : Bool) (arrOpt : Option KrmArray)
                (dirRules : List NetpolRuleIR) (dirIntra : Bool) (dDir : List String)
                (rest' : List KrmPathSeg),
                let dirKey := match dir with | .ingress => "ingress" | .egress => "egress"
                let peerField := match dir with | .ingress => "from" | .egress => "to"
                (specObj.get dirKey = arrOpt.map KrmValue.arr) →
                ((match arrOpt with | none => Except.ok ([], false, []) | some arr => if !hasDir then .ok ([], false, ["spec." ++ dirKey]) else decodeKrmNetpolDirRulesAux mode dir 0 false (krmArrayToList arr)) = .ok (dirRules, dirIntra, dDir)) →
                (dirIntra = ingIntra) →
                (∀ d ∈ dDir, d ∈ dropped) →
                coveredBy dropped (.field "spec" :: .field dirKey :: rest') = false →
                (match (specObj.get dirKey).map (fun v => match v with | .arr xs => KrmValue.arr (normKrmNetpolDirRules peerField xs) | x => x) with
                 | some w => leafAtAux [dirKey, "spec"] w rest' | none => none) =
                (let outList := (if intraMode == .allow then [KrmValue.obj (.cons peerField (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++ dirRules.map encodeKrmNetpolRule
                 match (if outList.isEmpty then none else some (KrmValue.arr (listToKrmArray outList))) with
                 | some w => leafAtAux [dirKey, "spec"] w rest' | none => none) := by
              intro dir hasDir arrOpt dirRules dirIntra dDir rest' dirKey peerField hgDir hdirDec hdInt hsubD hncD
              rw [hgDir]
              have hkaD : keyedArrayFieldFor [dirKey, "spec"] = none := by cases dir <;> rfl
              cases arrOpt with
              | none =>
                cases hdirDec
                have hmodeD : intraMode = .deny := by unfold intraMode; rw [← hdInt]; rfl
                simp [hmodeD]
              | some arr =>
                dsimp only at hdirDec
                by_cases hhd : hasDir = false
                · subst hhd; simp only [Bool.not_false, ite_true] at hdirDec; cases hdirDec
                  exfalso
                  have hcov := coveredBy_of_mem (p1 := [.field "spec", .field dirKey]) (p2 := rest')
                    (hsubD _ List.mem_cons_self) (by cases dir <;> decide) (by cases dir <;> rfl)
                  simp only [List.cons_append, List.nil_append] at hcov
                  rw [hncD] at hcov; cases hcov
                · have hht : hasDir = true := by cases h : hasDir with | true => rfl | false => exact absurd h hhd
                  subst hht; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdirDec
                  have hgArr : specObj.get dirKey = some (.arr arr) := by rw [hgDir]; rfl
                  have harrS : ∀ v ∈ krmArrayToList arr, krmTreeSorted v := fun v hv => krmArrSorted_mem (krmFldsTreeSorted_get ht hgArr) hv
                  obtain ⟨_, hdirAll, hlenI, hmemI, hlenO, hgetO⟩ := decodeKrmNetpolDirRulesAux_norm harrS hdirDec
                  let xs := krmArrayToList arr
                  let intras := xs.filter (isIntraNetpolKrmRule peerField)
                  let others := xs.filter (fun v => !isIntraNetpolKrmRule peerField v)
                  let lhsList := intras ++ others.map normKrmNetpolRule
                  let intraOut : List KrmValue := if intraMode == .allow then [.obj (.cons peerField (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []
                  let outList := intraOut ++ dirRules.map encodeKrmNetpolRule
                  have hlenIntEq : intras.length = intraOut.length := by
                    rw [hlenI]; unfold intraOut intraMode; rw [← hdInt]; cases dirIntra <;> rfl
                  have hlenO' : others.length = dirRules.length := by
                    unfold others xs peerField; cases dir <;> exact hlenO
                  have hlenEq : lhsList.length = outList.length := by
                    simp only [lhsList, outList, List.length_append, List.length_map, hlenIntEq, hlenO']
                  simp only [Option.map_some]
                  have hnormEq : normKrmNetpolDirRules peerField arr = listToKrmArray lhsList := rfl
                  rw [hnormEq]
                  cases rest' with
                  | nil => cases outList.isEmpty <;> rfl
                  | cons segI restI =>
                    cases segI with
                    | field _ | keyed _ => cases outList.isEmpty <;> simp [leafAtAux, hkaD]
                    | idx i =>
                      change leafAtAux [dirKey, "spec"] (.arr (listToKrmArray lhsList)) (.idx i :: restI) =
                        match (if outList.isEmpty then none else some (KrmValue.arr (listToKrmArray outList))) with
                        | some w => leafAtAux [dirKey, "spec"] w (.idx i :: restI) | none => none
                      cases houtE : outList with
                      | nil =>
                        have hlhsE : lhsList = [] := List.eq_nil_of_length_eq_zero (by rw [hlenEq, houtE]; rfl)
                        rw [hlhsE]; simp [leafAtAux, hkaD, krmArrayGetIdx_listToKrmArray]
                      | cons oh ot =>
                        rw [← houtE]
                        have hneOut : outList.isEmpty = false := by rw [houtE]; rfl
                        simp only [hneOut, Bool.false_eq_true, ite_false, leafAtAux, hkaD, krmArrayGetIdx_listToKrmArray]
                        by_cases hilt : i < outList.length
                        · have hiltL : i < lhsList.length := hlenEq ▸ hilt
                          rw [List.getElem?_eq_getElem hiltL, List.getElem?_eq_getElem hilt]
                          by_cases hiInt : i < intras.length
                          · have hiIntO : i < intraOut.length := hlenIntEq ▸ hiInt
                            have hgi1 : lhsList[i]'hiltL = intras[i]'hiInt := List.getElem_append_left hiInt
                            have hgi2 : outList[i]'hilt = intraOut[i]'hiIntO := List.getElem_append_left hiIntO
                            rw [hgi1, hgi2]
                            obtain ⟨rObj, hreq, hpfG, hptN, hrext⟩ := hmemI _ (List.getElem_mem hiInt)
                            have hioEq : intraOut[i]'hiIntO = .obj (.cons peerField (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil) := by
                              unfold intraOut intraMode at hiIntO ⊢; cases ingIntra <;> simp at hiIntO ⊢
                            rw [hreq, hioEq]
                            cases restI with
                            | nil => rfl
                            | cons sR rR =>
                              cases sR with
                              | idx _ | keyed _ => rfl
                              | field rk =>
                                simp only [leafAtAux]
                                by_cases hrk1 : rk = peerField
                                · subst hrk1; rw [hpfG]; simp [KrmFields.get]
                                · by_cases hrk2 : rk = "ports"
                                  · subst hrk2; rw [hptN]; cases dir <;> simp [peerField, KrmFields.get]
                                  · simp only [KrmFields.get, Ne.symm hrk1, ite_false]
                                    cases hgr : rObj.get rk with
                                    | none => rfl
                                    | some pv =>
                                      exfalso
                                      cases dir with
                                      | ingress =>
                                        have hm := hrext rk pv hgr (by simp [peerField] at hrk1; simp [hrk1, hrk2])
                                        have hcov := coveredBy_netpol_rule_extra (dir := .ingress) (i := i) (rest := rR) hrk1 hrk2 (hsubD _ hm)
                                        rw [hncD] at hcov; cases hcov
                                      | egress =>
                                        have hm := hrext rk pv hgr (by simp [peerField] at hrk1; simp [hrk1, hrk2])
                                        have hcov := coveredBy_netpol_rule_extra (dir := .egress) (i := i) (rest := rR) hrk1 hrk2 (hsubD _ hm)
                                        rw [hncD] at hcov; cases hcov
                          · have hj1 : i - intras.length < others.length := by
                              simp only [lhsList, List.length_append, List.length_map] at hiltL; omega
                            have hj2 : i - intras.length < dirRules.length := hlenO ▸ hj1
                            have hgi1 : lhsList[i]'hiltL = normKrmNetpolRule (others[i - intras.length]'hj1) := by
                              rw [List.getElem_append_right (by omega), List.getElem_map]
                            have hgi2 : outList[i]'hilt = encodeKrmNetpolRule (dirRules[i - intras.length]'hj2) := by
                              have hgeO : intraOut.length ≤ i := by omega
                              rw [List.getElem_append_right hgeO, List.getElem_map]
                              simp only [hlenIntEq]
                            rw [hgi1, hgi2]
                            obtain ⟨rObj, hreq, hrS, hrext, hpfG, hportsEq⟩ := hgetO (i - intras.length) hj1 hj2
                            let r := dirRules[i - intras.length]'hj2
                            rw [show dirRules[i - intras.length]'hj2 = r from rfl] at hportsEq ⊢
                            have hrDir : r.direction = dir := hdirAll r (List.getElem_mem hj2)
                            rw [hreq]
                            have hrNormObj : ∃ r2, normKrmNetpolRule (.obj rObj) = .obj r2 ∧
                                r2.get "ports" = encodeKrmNetpolPorts r.protocol r.ports ∧
                                (∀ q, q ≠ "ports" → r2.get q = rObj.get q) := by
                              unfold normKrmNetpolRule
                              refine ⟨_, rfl, hportsEq, fun q hq => ?_⟩
                              rw [updateKrmField_get_ne hq, stripKrmFieldWhen_get_ne hq]
                            obtain ⟨r2, hr2Eq, hr2P, hr2O⟩ := hrNormObj
                            rw [hr2Eq]
                            cases restI with
                            | nil => unfold encodeKrmNetpolRule; dsimp only; cases r.direction <;> rfl
                            | cons sR rR =>
                              cases sR with
                              | idx _ | keyed _ => unfold encodeKrmNetpolRule; dsimp only; cases r.direction <;> rfl
                              | field rk =>
                                have houtRuleG : (match encodeKrmNetpolRule r with | .obj fs => fs.get rk | _ => none) =
                                    if rk = peerField then some (.arr (.cons (.obj (encodeKrmNetpolPeerFields r.peer)) .nil))
                                    else if rk = "ports" then encodeKrmNetpolPorts r.protocol r.ports
                                    else none := by
                                  unfold encodeKrmNetpolRule peerField; dsimp only; rw [hrDir]
                                  cases dir with
                                  | ingress =>
                                    by_cases h1 : rk = "from"; · subst h1; simp [KrmFields.get]
                                    by_cases h2 : rk = "ports"
                                    · subst h2; simp only [h1, ite_false, ite_true, KrmFields.get, (by decide : "from" ≠ "ports")]
                                      rw [hoptGet, ite_pos' rfl]; cases encodeKrmNetpolPorts r.protocol r.ports <;> rfl
                                    · simp only [h1, h2, ite_false, KrmFields.get, Ne.symm h1]
                                      rw [hoptGet, ite_neg' (Ne.symm h2)]; rfl
                                  | egress =>
                                    by_cases h1 : rk = "to"
                                    · subst h1; simp only [ite_true]; rw [hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                                    · by_cases h2 : rk = "ports"
                                      · subst h2; simp only [h1, ite_false, ite_true]; rw [hoptGet, ite_pos' rfl]
                                        cases encodeKrmNetpolPorts r.protocol r.ports with
                                        | some _ => rfl | none => simp [KrmFields.get]
                                      · simp only [h1, h2, ite_false]; rw [hoptGet, ite_neg' (Ne.symm h2)]; simp [KrmFields.get, Ne.symm h1]
                                have hrhsEq : leafAtAux [dirKey, "spec"] (encodeKrmNetpolRule r) (.field rk :: rR) =
                                    match (if rk = peerField then some (.arr (.cons (.obj (encodeKrmNetpolPeerFields r.peer)) .nil))
                                           else if rk = "ports" then encodeKrmNetpolPorts r.protocol r.ports
                                           else none) with
                                    | some w => leafAtAux (rk :: dirKey :: ["spec"]) w rR | none => none := by
                                  unfold encodeKrmNetpolRule at houtRuleG ⊢; dsimp only at houtRuleG ⊢
                                  cases hd' : r.direction <;> rw [hd'] at houtRuleG <;> (simp only [leafAtAux, houtRuleG]; rfl)
                                dsimp only; rw [hrhsEq]; simp only [leafAtAux]
                                by_cases hrk1 : rk = peerField
                                · subst hrk1
                                  have hneP : peerField ≠ "ports" := by cases dir <;> decide
                                  cases dir <;> (rw [hr2O _ hneP, hpfG]; simp; rfl)
                                · by_cases hrk2 : rk = "ports"
                                  · subst hrk2; rw [hr2P]; simp [hrk1]; rfl
                                  · rw [hr2O rk hrk2]; simp only [hrk1, hrk2, ite_false]
                                    cases hgr : rObj.get rk with
                                    | none => rfl
                                    | some pv =>
                                      exfalso
                                      cases dir with
                                      | ingress =>
                                        have hm := hrext rk pv hgr (by simp [peerField] at hrk1; simp [hrk1, hrk2])
                                        have hcov := coveredBy_netpol_rule_extra (dir := .ingress) (i := i) (rest := rR) hrk1 hrk2 (hsubD _ hm)
                                        rw [hncD] at hcov; cases hcov
                                      | egress =>
                                        have hm := hrext rk pv hgr (by simp [peerField] at hrk1; simp [hrk1, hrk2])
                                        have hcov := coveredBy_netpol_rule_extra (dir := .egress) (i := i) (rest := rR) hrk1 hrk2 (hsubD _ hm)
                                        rw [hncD] at hcov; cases hcov
                        · have hgeL : ¬ (i < lhsList.length) := by omega
                          rw [List.getElem?_eq_none (by omega), List.getElem?_eq_none (by omega)]
            intro rest hnotCov
            unfold normKrmNetpolSpec
            dsimp +zetaHave only
            let s1 := match specObj.get "policyTypes" with
              | none => insertKrmSorted "policyTypes" (if (specObj.get "egress").isSome then .arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil)) else .arr (.cons (.str "Ingress") .nil)) specObj
              | some (.arr (.cons (.str "Egress") (.cons (.str "Ingress") .nil))) => updateKrmField "policyTypes" (fun _ => .arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) specObj
              | some _ => specObj
            let s2 := updateKrmField "ingress" (fun v => match v with | .arr xs => .arr (normKrmNetpolDirRules "from" xs) | x => x) s1
            let s3 := updateKrmField "egress" (fun v => match v with | .arr xs => .arr (normKrmNetpolDirRules "to" xs) | x => x) s2
            have hsGoal : ∀ (f1 f2 : KrmValue → KrmValue) (x1 : KrmFields),
                (∀ v, f1 v = match v with | .arr xs => .arr (normKrmNetpolDirRules "from" xs) | x => x) →
                (∀ v, f2 v = match v with | .arr xs => .arr (normKrmNetpolDirRules "to" xs) | x => x) →
                x1 = s1 →
                updateKrmField "egress" f2 (updateKrmField "ingress" f1 x1) = s3 := by
              intro f1 f2 x1 hf1 hf2 hx1; rw [hx1, show f1 = _ from funext hf1, show f2 = _ from funext hf2]
            rw [hsGoal _ _ _ (fun v => by cases v <;> rfl) (fun v => by cases v <;> rfl) (by
              unfold s1; cases specObj.get "policyTypes" with
              | none => rfl
              | some v =>
                cases v with
                | arr pa =>
                  cases pa with
                  | nil => rfl
                  | cons a ta => cases a <;> rfl
                | null | bool _ | int _ | str _ | obj _ => rfl)]
            have hs1KD : s1.keysDistinct = true := by
              unfold s1
              cases hg : specObj.get "policyTypes" with
              | none => exact krmFieldsSorted_keysDistinct (insertKrmSorted_sorted hs hg)
              | some v =>
                cases v with
                | arr pa =>
                  cases pa with
                  | cons a ta =>
                    cases a <;> try exact krmFieldsSorted_keysDistinct hs
                    rename_i sa; by_cases h1 : sa = "Egress"
                    · subst h1; cases ta with
                      | cons b tb =>
                        cases b <;> try exact krmFieldsSorted_keysDistinct hs
                        rename_i sb; by_cases h2 : sb = "Ingress"
                        · subst h2; cases tb with
                          | nil => exact updateKrmField_keysDistinct _ _ (krmFieldsSorted_keysDistinct hs)
                          | cons _ _ => exact krmFieldsSorted_keysDistinct hs
                        · simp [h2, krmFieldsSorted_keysDistinct hs]
                      | nil => exact krmFieldsSorted_keysDistinct hs
                    · simp [h1, krmFieldsSorted_keysDistinct hs]
                  | nil => exact krmFieldsSorted_keysDistinct hs
                | null | bool _ | int _ | str _ | obj _ => exact krmFieldsSorted_keysDistinct hs
            have hs3KD : s3.keysDistinct = true := updateKrmField_keysDistinct _ _ (updateKrmField_keysDistinct _ _ hs1KD)
            have hs4KD : (stripKrmFieldWhen "ingress" isEmptyKrm s3).keysDistinct = true := stripKrmFieldWhen_keysDistinct _ _ hs3KD
            rw [leafAtAux_stripKrmFieldWhen_isEmptyKrm _ "egress" hs4KD, leafAtAux_stripKrmFieldWhen_isEmptyKrm _ "ingress" hs3KD]
            have hs1GetNe : ∀ q, q ≠ "policyTypes" → s1.get q = specObj.get q := by
              intro q hq; unfold s1
              cases hg : specObj.get "policyTypes" with
              | none => exact insertKrmSorted_get_ne hq specObj
              | some v =>
                cases v with
                | arr pa =>
                  cases pa with
                  | cons a ta =>
                    cases a <;> try rfl
                    rename_i sa; by_cases h1 : sa = "Egress"
                    · subst h1; cases ta with
                      | cons b tb =>
                        cases b <;> try rfl
                        rename_i sb; by_cases h2 : sb = "Ingress"
                        · subst h2; cases tb with
                          | nil => exact updateKrmField_get_ne hq _ _
                          | cons _ _ => rfl
                        · simp [h2]
                      | nil => rfl
                    · simp [h1]
                  | nil => rfl
                | null | bool _ | int _ | str _ | obj _ => rfl
            cases rest with
            | nil => rfl
            | cons seg rest' =>
              cases seg with
              | idx _ | keyed _ => rfl
              | field k =>
                simp only [leafAtAux]
                by_cases hk1 : k = "podSelector"
                · subst hk1
                  have h1 : s3.get "podSelector" = some (.obj .nil) := by
                    unfold s3 s2; rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide), hs1GetNe _ (by decide), hps]
                  have h2 : (encodeKrmNetpolSpec nsF).get "podSelector" = some (.obj .nil) := by
                    unfold encodeKrmNetpolSpec; dsimp only; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                  rw [h1, h2]
                · by_cases hk2 : k = "policyTypes"
                  · subst hk2
                    have h2 : (encodeKrmNetpolSpec nsF).get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) := by
                      unfold encodeKrmNetpolSpec; dsimp only; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                    rw [h2]
                    rcases hdptInfo with hboth | hdropPt
                    · have h1 : s3.get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) := by
                        unfold s3 s2; rw [updateKrmField_get_ne (by decide), updateKrmField_get_ne (by decide)]
                        unfold s1
                        rcases hptInfo hboth with ⟨hg, hhasE⟩ | hg | hg
                        · rw [hg, hhasE]; simp only [ite_true]; exact insertKrmSorted_get_self specObj hg
                        · rw [hg]; exact hg
                        · rw [hg]; simp [updateKrmField_get_self, hg]
                      rw [h1]
                    · exfalso
                      have hcov := coveredBy_of_mem (p1 := [.field "spec", .field "policyTypes"]) (p2 := rest')
                        (hsubPt _ hdropPt) (by decide) (by rfl)
                      simp only [List.cons_append, List.nil_append] at hcov
                      rw [hnotCov] at hcov; cases hcov
                  · by_cases hk3 : k = "ingress"
                    · subst hk3
                      have h1 : s3.get "ingress" = (specObj.get "ingress").map (fun v => match v with | .arr xs => .arr (normKrmNetpolDirRules "from" xs) | x => x) := by
                        unfold s3 s2; rw [updateKrmField_get_ne (by decide), updateKrmField_get_self, hs1GetNe _ (by decide)]
                      have h2 : (encodeKrmNetpolSpec nsF).get "ingress" =
                          let outList := (if intraMode == .allow then [.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++ ingRules.map encodeKrmNetpolRule
                          if outList.isEmpty then none else some (.arr (listToKrmArray outList)) := by
                        unfold encodeKrmNetpolSpec nsF; dsimp only; rw [hfiltIng, hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                        generalize ((if intraMode == .allow then [KrmValue.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++ ingRules.map encodeKrmNetpolRule).isEmpty = b_
                        cases b_ with
                        | false => rfl | true => simp [KrmFields.get]
                      rw [h1, h2]
                      exact hdirLeaf .ingress hasIng ingOpt ingRules ingIntra d1 rest' hgIngArr hiR rfl hsub1 hnotCov
                    · by_cases hk4 : k = "egress"
                      · subst hk4
                        have h1 : s3.get "egress" = (specObj.get "egress").map (fun v => match v with | .arr xs => .arr (normKrmNetpolDirRules "to" xs) | x => x) := by
                          unfold s3 s2; rw [updateKrmField_get_self, updateKrmField_get_ne (by decide), hs1GetNe _ (by decide)]
                        have h2 : (encodeKrmNetpolSpec nsF).get "egress" =
                            let outList := (if intraMode == .allow then [.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++ egrRules.map encodeKrmNetpolRule
                            if outList.isEmpty then none else some (.arr (listToKrmArray outList)) := by
                          unfold encodeKrmNetpolSpec nsF; dsimp only; rw [hfiltEgr, hoptGet, ite_pos' rfl]
                          generalize ((if intraMode == .allow then [KrmValue.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++ egrRules.map encodeKrmNetpolRule).isEmpty = b_
                          cases b_ with
                          | false => rfl | true => simp only [ite_true]; rw [hoptGet, ite_neg' (by decide)]; simp [KrmFields.get]
                        rw [h1, h2]
                        exact hdirLeaf .egress hasEgr egrOpt egrRules egrIntra d2 rest' hgEgrArr heR hintEq.symm hsub2 hnotCov
                      · have h1 : s3.get k = specObj.get k := by
                          unfold s3 s2; rw [updateKrmField_get_ne hk4, updateKrmField_get_ne hk3, hs1GetNe k hk2]
                        have h2 : (encodeKrmNetpolSpec nsF).get k = none := by
                          unfold encodeKrmNetpolSpec; dsimp only; rw [hoptGet, ite_neg' (Ne.symm hk4), hoptGet, ite_neg' (Ne.symm hk3)]
                          simp [KrmFields.get, Ne.symm hk1, Ne.symm hk2]
                        rw [h1, h2]
                        cases hgs : specObj.get k with
                        | none => rfl
                        | some _ =>
                          exfalso
                          have hm := checkExtraKrmFields_mem hx0 hgs (by simp [hk1, hk2, hk3, hk4])
                          have hjd : joinDot "spec" k = "spec." ++ k := rfl
                          rw [hjd] at hm
                          have hcov := coveredBy_of_mem (p1 := [.field "spec", .field k]) (p2 := rest')
                            (hsub0 _ hm) (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                            (by simp [formatLeafPath, formatLeafPathAux])
                          simp only [List.cons_append, List.nil_append] at hcov
                          rw [hnotCov] at hcov; cases hcov
          have hAfterHiR : ∀ (hasIng hasEgr : Bool) (ingOpt egrOpt : Option KrmArray) (dPt : List String)
              (ingRules : List NetpolRuleIR) (ingIntra : Bool) (d1 : List String),
              (hasIng = true ∧ hasEgr = true →
                (specObj.get "policyTypes" = none ∧ (specObj.get "egress").isSome = true) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Egress") (.cons (.str "Ingress") .nil)))) →
              (specObj.get "ingress" = ingOpt.map KrmValue.arr) →
              (specObj.get "egress" = egrOpt.map KrmValue.arr) →
              ((hasIng = true ∧ hasEgr = true) ∨ "spec.policyTypes" ∈ dPt) →
              ((match ingOpt with | none => Except.ok ([], false, []) | some arr => if !hasIng then .ok ([], false, ["spec.ingress"]) else decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList arr)) = .ok (ingRules, ingIntra, d1)) →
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
              ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                leafAtAux ["spec"] (.obj (normKrmNetpolSpec specObj)) rest =
                leafAtAux ["spec"] (.obj (encodeKrmNetpolSpec ns)) rest := by
            intro hasIng hasEgr ingOpt egrOpt dPt ingRules ingIntra d1 hptInfo hgIngArr hgEgrArr hdptInfo hiR hdec
            simp only [bind, Except.bind] at hdec
            cases heO : egrOpt with
            | none =>
              rw [heO] at hdec hgEgrArr; dsimp only at hdec
              exact hFinish hasIng hasEgr ingOpt none dPt ingRules ingIntra d1 [] false [] hptInfo hgIngArr hgEgrArr hdptInfo hiR rfl hdec
            | some arr =>
              rw [heO] at hdec hgEgrArr; dsimp only at hdec
              cases hhe : hasEgr with
              | false =>
                rw [hhe] at hdec; simp only [Bool.not_false, ite_true] at hdec
                exact hFinish hasIng false ingOpt (some arr) dPt ingRules ingIntra d1 [] false ["spec.egress"]
                  (fun h => by cases h.2) hgIngArr hgEgrArr (hhe ▸ hdptInfo) hiR rfl hdec
              | true =>
                rw [hhe] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                cases hde : decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList arr) with
                | error _ => rw [hde] at hdec; cases hdec
                | ok erp =>
                  rw [hde] at hdec; rcases erp with ⟨egrRules, egrIntra, d2⟩; dsimp only at hdec
                  exact hFinish hasIng true ingOpt (some arr) dPt ingRules ingIntra d1 egrRules egrIntra d2
                    (hhe ▸ hptInfo) hgIngArr hgEgrArr (hhe ▸ hdptInfo) hiR (by simpa using hde) hdec
          have hAfterDpt : ∀ (hasIng hasEgr : Bool) (ingOpt egrOpt : Option KrmArray) (dPt : List String),
              (hasIng = true ∧ hasEgr = true →
                (specObj.get "policyTypes" = none ∧ (specObj.get "egress").isSome = true) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Egress") (.cons (.str "Ingress") .nil)))) →
              (specObj.get "ingress" = ingOpt.map KrmValue.arr) →
              (specObj.get "egress" = egrOpt.map KrmValue.arr) →
              ((hasIng = true ∧ hasEgr = true) ∨ "spec.policyTypes" ∈ dPt) →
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
              ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                leafAtAux ["spec"] (.obj (normKrmNetpolSpec specObj)) rest =
                leafAtAux ["spec"] (.obj (encodeKrmNetpolSpec ns)) rest := by
            intro hasIng hasEgr ingOpt egrOpt dPt hptInfo hgIngArr hgEgrArr hdptInfo hdec
            simp only [bind, Except.bind] at hdec
            cases hiO : ingOpt with
            | none =>
              rw [hiO] at hdec hgIngArr; dsimp only at hdec
              exact hAfterHiR hasIng hasEgr none egrOpt dPt [] false [] hptInfo hgIngArr hgEgrArr hdptInfo rfl hdec
            | some arr =>
              rw [hiO] at hdec hgIngArr; dsimp only at hdec
              cases hhi : hasIng with
              | false =>
                rw [hhi] at hdec; simp only [Bool.not_false, ite_true] at hdec
                exact hAfterHiR false hasEgr (some arr) egrOpt dPt [] false ["spec.ingress"]
                  (fun h => by cases h.1) hgIngArr hgEgrArr (hhi ▸ hdptInfo) rfl hdec
              | true =>
                rw [hhi] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                cases hdi : decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList arr) with
                | error _ => rw [hdi] at hdec; cases hdec
                | ok irp =>
                  rw [hdi] at hdec; rcases irp with ⟨ingRules, ingIntra, d1⟩; dsimp only at hdec
                  exact hAfterHiR true hasEgr (some arr) egrOpt dPt ingRules ingIntra d1
                    (hhi ▸ hptInfo) hgIngArr hgEgrArr (hhi ▸ hdptInfo) (by simpa using hdi) hdec
          have hAfterHeA : ∀ (hasIng hasEgr : Bool) (ingOpt egrOpt : Option KrmArray),
              (hasIng = true ∧ hasEgr = true →
                (specObj.get "policyTypes" = none ∧ (specObj.get "egress").isSome = true) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Egress") (.cons (.str "Ingress") .nil)))) →
              (specObj.get "ingress" = ingOpt.map KrmValue.arr) →
              (specObj.get "egress" = egrOpt.map KrmValue.arr) →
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
              ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                leafAtAux ["spec"] (.obj (normKrmNetpolSpec specObj)) rest =
                leafAtAux ["spec"] (.obj (encodeKrmNetpolSpec ns)) rest := by
            intro hasIng hasEgr ingOpt egrOpt hptInfo hgIngArr hgEgrArr hdec
            simp only [bind, Except.bind] at hdec
            cases hhi : hasIng with
            | true =>
              cases hhe : hasEgr with
              | true =>
                rw [hhi, hhe] at hdec; simp only [Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false] at hdec
                exact hAfterDpt true true ingOpt egrOpt [] (fun h => by rw [hhi, hhe] at hptInfo; exact hptInfo h) hgIngArr hgEgrArr (Or.inl ⟨rfl, rfl⟩) hdec
              | false =>
                rw [hhi, hhe] at hdec; simp only [Bool.not_true, Bool.not_false, Bool.false_or, ite_true] at hdec
                cases mode with
                | strict => cases hdec
                | oracleProject =>
                  exact hAfterDpt true false ingOpt egrOpt ["spec.policyTypes"] (fun h => by cases h.2) hgIngArr hgEgrArr (Or.inr List.mem_cons_self) hdec
            | false =>
              rw [hhi] at hdec; simp only [Bool.not_false, Bool.true_or, ite_true] at hdec
              cases mode with
              | strict => cases hdec
              | oracleProject =>
                exact hAfterDpt false hasEgr ingOpt egrOpt ["spec.policyTypes"] (fun h => by cases h.1) hgIngArr hgEgrArr (Or.inr List.mem_cons_self) hdec
          have hAfterHiA : ∀ (hasIng hasEgr : Bool) (ingOpt : Option KrmArray),
              (hasIng = true ∧ hasEgr = true →
                (specObj.get "policyTypes" = none ∧ (specObj.get "egress").isSome = true) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Egress") (.cons (.str "Ingress") .nil)))) →
              (specObj.get "ingress" = ingOpt.map KrmValue.arr) →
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
              ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                leafAtAux ["spec"] (.obj (normKrmNetpolSpec specObj)) rest =
                leafAtAux ["spec"] (.obj (encodeKrmNetpolSpec ns)) rest := by
            intro hasIng hasEgr ingOpt hptInfo hgIngArr hdec
            simp only [bind, Except.bind] at hdec
            cases hgE : specObj.get "egress" with
            | none => rw [hgE] at hdec; dsimp only at hdec; exact hAfterHeA hasIng hasEgr ingOpt none hptInfo hgIngArr hgE hdec
            | some ev =>
              rw [hgE] at hdec
              cases ev with
              | arr arr => dsimp only at hdec; exact hAfterHeA hasIng hasEgr ingOpt (some arr) hptInfo hgIngArr hgE hdec
              | null | bool _ | int _ | str _ | obj _ => dsimp only at hdec; cases hdec
          have hAfterPt : ∀ (hasIng hasEgr : Bool),
              (hasIng = true ∧ hasEgr = true →
                (specObj.get "policyTypes" = none ∧ (specObj.get "egress").isSome = true) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) ∨
                specObj.get "policyTypes" = some (.arr (.cons (.str "Egress") (.cons (.str "Ingress") .nil)))) →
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
              ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                leafAtAux ["spec"] (.obj (normKrmNetpolSpec specObj)) rest =
                leafAtAux ["spec"] (.obj (encodeKrmNetpolSpec ns)) rest := by
            intro hasIng hasEgr hptInfo hdec
            simp only [bind, Except.bind] at hdec
            cases hgI : specObj.get "ingress" with
            | none => rw [hgI] at hdec; dsimp only at hdec; exact hAfterHiA hasIng hasEgr none hptInfo hgI hdec
            | some iv =>
              rw [hgI] at hdec
              cases iv with
              | arr arr => dsimp only at hdec; exact hAfterHiA hasIng hasEgr (some arr) hptInfo hgI hdec
              | null | bool _ | int _ | str _ | obj _ => dsimp only at hdec; cases hdec
          cases hgPt : specObj.get "policyTypes" with
          | none =>
            rw [hgPt] at hdec; dsimp only at hdec
            exact hAfterPt true (specObj.get "egress").isSome (fun h => Or.inl ⟨hgPt, h.2⟩) hdec
          | some ptv =>
            rw [hgPt] at hdec
            cases ptv with
            | arr ptArr =>
              dsimp only at hdec
              cases hpt : decodeKrmPolicyTypes false false (krmArrayToList ptArr) with
              | error _ => rw [hpt] at hdec; cases hdec
              | ok ptp =>
                rw [hpt] at hdec; rcases ptp with ⟨hasIng, hasEgr⟩; dsimp only at hdec
                refine hAfterPt hasIng hasEgr (fun hboth => ?_) hdec
                obtain ⟨rfl, rfl⟩ := hboth
                rcases decodeKrmPolicyTypes_both hpt with hIE | hEI
                · have hEqArr : ptArr = .cons (.str "Ingress") (.cons (.str "Egress") .nil) := by
                    cases ptArr with
                    | nil => simp [krmArrayToList] at hIE
                    | cons a ta =>
                      cases ta with
                      | nil => simp [krmArrayToList] at hIE
                      | cons b tb =>
                        cases tb with
                        | nil => simp [krmArrayToList] at hIE; rw [hIE.1, hIE.2]
                        | cons _ _ => simp [krmArrayToList] at hIE
                  exact Or.inr (Or.inl (hEqArr ▸ hgPt))
                · have hEqArr : ptArr = .cons (.str "Egress") (.cons (.str "Ingress") .nil) := by
                    cases ptArr with
                    | nil => simp [krmArrayToList] at hEI
                    | cons a ta =>
                      cases ta with
                      | nil => simp [krmArrayToList] at hEI
                      | cons b tb =>
                        cases tb with
                        | nil => simp [krmArrayToList] at hEI; rw [hEI.1, hEI.2]
                        | cons _ _ => simp [krmArrayToList] at hEI
                  exact Or.inr (Or.inr (hEqArr ▸ hgPt))
            | null | bool _ | int _ | str _ | obj _ => dsimp only at hdec; cases hdec
      | null | bool _ | int _ | str _ | arr _ => rw [hps] at hdec; dsimp only at hdec; cases hdec


end Nayutar.K8sMap.Proof
