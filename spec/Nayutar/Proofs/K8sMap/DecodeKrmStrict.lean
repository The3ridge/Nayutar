import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.Base

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

/-! ### Part 11: `decodeKRM` invariants, strict `dropped = []`, `ValidIR`, and `toKRM (encodeEnvelope ir)` -/

theorem checkExtraKrmFields_strict_nil (pfx : String) (allowed : List String) :
    ∀ {fs : KrmFields} {ds : List String},
    checkExtraKrmFields .strict pfx allowed fs = .ok ds → ds = []
  | .nil, _, h => by simp [checkExtraKrmFields] at h; exact h
  | .cons k _ rest, ds, h => by
    simp only [checkExtraKrmFields, bind, Except.bind] at h
    cases htl : checkExtraKrmFields .strict pfx allowed rest with
    | error _ => rw [htl] at h; cases h
    | ok tl =>
      rw [htl] at h; dsimp only at h
      split at h
      · cases h; exact checkExtraKrmFields_strict_nil pfx allowed htl
      · cases h

theorem decodeKrmEnvAux_strict_nil {pfx : String} {allowRefs : Bool} :
    ∀ {seen : List String} {xs : List KrmValue} {ep : List (String × String)} {er : List RefIR} {ds : List String},
    decodeKrmEnvAux .strict pfx allowRefs seen xs = .ok (ep, er, ds) → ds = []
  | _, [], _, _, _, h => by simp [decodeKrmEnvAux] at h; exact h.2.2
  | seen, .obj eObj :: rest, ep, er, ds, h => by
    simp only [decodeKrmEnvAux, bind, Except.bind] at h
    cases hnm : eObj.get "name" with
    | none => rw [hnm] at h; cases h
    | some v__18 =>
      cases v__18 with
      | str n =>
        rw [hnm] at h; dsimp only at h
        split at h; · cases h
        cases hv1 : eObj.get "value" <;> cases hv2 : eObj.get "valueFrom" <;> rw [hv1, hv2] at h
        · dsimp only at h
          split at h; · cases h
          split at h; · cases h
          cases he : checkExtraKrmFields .strict _ _ eObj with
          | error _ => rw [he] at h; cases h
          | ok d0 =>
            rw [he] at h; dsimp only at h
            cases htl : decodeKrmEnvAux .strict pfx allowRefs (n :: seen) rest with
            | error _ => rw [htl] at h; cases h
            | ok tr =>
              rw [htl] at h; rcases tr with ⟨_, _, dr⟩; cases h
              rw [checkExtraKrmFields_strict_nil _ _ he, decodeKrmEnvAux_strict_nil htl]; rfl
        · rename_i vf; cases vf with
          | obj vfObj =>
            dsimp only at h
            split at h; · cases h
            cases he : checkExtraKrmFields .strict _ _ eObj with
            | error _ => rw [he] at h; cases h
            | ok d0 =>
              rw [he] at h; dsimp only at h
              cases har : allowRefs with
              | false =>
                rw [har] at h; simp only [Bool.not_false, ite_true] at h
                cases hvv : validateKrmMultiValueFrom .strict _ vfObj with
                | error _ => rw [hvv] at h; cases h
                | ok _ => rw [hvv] at h; cases h
              | true =>
                rw [har] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
                cases hvf : decodeKrmValueFrom .strict _ n vfObj with
                | error _ => rw [hvf] at h; cases h
                | ok pr =>
                  rw [hvf] at h; rcases pr with ⟨r, d1⟩; dsimp only at h
                  have hd1 : d1 = [] := by
                    have hkeyNil : ∀ {p k tk ro r0 d}, decodeKrmKeyRefObj .strict p k tk ro = .ok (r0, d) → d = [] := by
                      intro p k tk ro r0 d ho
                      unfold decodeKrmKeyRefObj at ho
                      split at ho; · cases ho
                      simp only [bind, Except.bind] at ho
                      cases hc : checkExtraKrmFields .strict p ["key", "name"] ro with
                      | error _ => rw [hc] at ho; cases ho
                      | ok dc =>
                        rw [hc] at ho; dsimp only at ho
                        cases f1 : ro.get "name" with
                        | none => rw [f1] at ho; cases ho
                        | some v1 =>
                          cases v1 with
                          | str _ =>
                            cases f2 : ro.get "key" with
                            | none => rw [f1, f2] at ho; cases ho
                            | some v2 =>
                              cases v2 with
                              | str _ =>
                                rw [f1, f2] at ho; dsimp only at ho
                                repeat (split at ho <;> try (cases ho; done))
                                cases ho; exact checkExtraKrmFields_strict_nil _ _ hc
                              | _ => rw [f1, f2] at ho; cases ho
                          | _ => rw [f1] at ho; cases ho
                    unfold decodeKrmValueFrom at hvf
                    split at hvf; · cases hvf
                    cases g1 : vfObj.get "secretKeyRef" with
                    | none =>
                      cases g2 : vfObj.get "configMapKeyRef" with
                      | none => rw [g1, g2] at hvf; cases hvf
                      | some o2 =>
                        rw [g1, g2] at hvf
                        cases o2 with
                        | obj ro => exact hkeyNil hvf
                        | _ => cases hvf
                    | some o1 =>
                      cases g2 : vfObj.get "configMapKeyRef" with
                      | none =>
                        rw [g1, g2] at hvf
                        cases o1 with
                        | obj ro => exact hkeyNil hvf
                        | _ => cases hvf
                      | some _ => rw [g1, g2] at hvf; cases o1 <;> (dsimp only at hvf; cases hvf)
                  cases htl : decodeKrmEnvAux .strict pfx true (n :: seen) rest with
                  | error _ => rw [htl] at h; cases h
                  | ok tr =>
                    rw [htl] at h; rcases tr with ⟨_, _, dr⟩; cases h
                    rw [checkExtraKrmFields_strict_nil _ _ he, hd1, decodeKrmEnvAux_strict_nil htl]; rfl
          | _ => dsimp only at h; cases h
        · rename_i v0
          dsimp only at h
          split at h; · cases h
          cases v0 with
          | str sv =>
            dsimp only at h; split at h; · cases h
            cases he : checkExtraKrmFields .strict _ _ eObj with
            | error _ => rw [he] at h; cases h
            | ok d0 =>
              rw [he] at h; dsimp only at h
              cases htl : decodeKrmEnvAux .strict pfx allowRefs (n :: seen) rest with
              | error _ => rw [htl] at h; cases h
              | ok tr =>
                rw [htl] at h; rcases tr with ⟨_, _, dr⟩; cases h
                rw [checkExtraKrmFields_strict_nil _ _ he, decodeKrmEnvAux_strict_nil htl]; rfl
          | _ => dsimp only at h; cases h
        · dsimp only at h; cases h
      | _ => rw [hnm] at h; cases h
  | _, .null :: _, _, _, _, h | _, .bool _ :: _, _, _, _, h | _, .int _ :: _, _, _, _, h
  | _, .str _ :: _, _, _, _, h | _, .arr _ :: _, _, _, _, h => by cases h

theorem decodeKrmEnvFromAux_strict_nil {pfx : String} :
    ∀ {seen : List String} {xs : List KrmValue} {fr : List RefIR} {ds : List String},
    decodeKrmEnvFromAux .strict pfx seen xs = .ok (fr, ds) → ds = []
  | _, [], _, _, h => by simp [decodeKrmEnvFromAux] at h; exact h.2
  | seen, .obj eObj :: rest, fr, ds, h => by
    simp only [decodeKrmEnvFromAux] at h
    split at h; · cases h
    simp only [bind, Except.bind] at h
    cases hp : eObj.get "prefix" with
    | none => rw [hp] at h; cases h
    | some v__17 =>
      cases v__17 with
      | str pk =>
        rw [hp] at h; dsimp only at h; split at h <;> try (cases h; done)
        split at h; · cases h
        have hobjNil : ∀ {p k tk ro r d}, decodeKrmObjRef .strict p k tk ro = .ok (r, d) → d = [] := by
          intro p k tk ro r d ho
          unfold decodeKrmObjRef at ho; split at ho; · cases ho
          simp only [bind, Except.bind] at ho
          cases hc : checkExtraKrmFields .strict p ["name"] ro with
          | error _ => rw [hc] at ho; cases ho
          | ok dc =>
            rw [hc] at ho; dsimp only at ho
            cases gn : ro.get "name" with
            | none => rw [gn] at ho; cases ho
            | some v__16 =>
              cases v__16 with
              | str nn =>
                rw [gn] at ho; dsimp only at ho
                repeat (split at ho <;> try (cases ho; done))
                cases ho; exact checkExtraKrmFields_strict_nil _ _ hc
              | _ => rw [gn] at ho; cases ho
        cases g1 : eObj.get "secretRef" with
        | none =>
          cases g2 : eObj.get "configMapRef" with
          | none => rw [g1, g2] at h; cases h
          | some o2 =>
            rw [g1, g2] at h
            cases o2 with
            | obj ro =>
              dsimp only at h
              cases ho : decodeKrmObjRef .strict (pfx ++ "." ++ pk ++ ".configMapRef") pk .configmap ro with
              | error _ => rw [ho] at h; cases h
              | ok pr =>
                rw [ho] at h; rcases pr with ⟨_, d0⟩; dsimp only at h
                cases htl : decodeKrmEnvFromAux .strict pfx (pk :: seen) rest with
                | error _ => rw [htl] at h; cases h
                | ok tr =>
                  rw [htl] at h; rcases tr with ⟨_, dr⟩; cases h
                  rw [hobjNil ho, decodeKrmEnvFromAux_strict_nil htl]; rfl
            | _ => cases h
        | some o1 =>
          cases g2 : eObj.get "configMapRef" with
          | none =>
            rw [g1, g2] at h
            cases o1 with
            | obj ro =>
              dsimp only at h
              cases ho : decodeKrmObjRef .strict (pfx ++ "." ++ pk ++ ".secretRef") pk .secret ro with
              | error _ => rw [ho] at h; cases h
              | ok pr =>
                rw [ho] at h; rcases pr with ⟨_, d0⟩; dsimp only at h
                cases htl : decodeKrmEnvFromAux .strict pfx (pk :: seen) rest with
                | error _ => rw [htl] at h; cases h
                | ok tr =>
                  rw [htl] at h; rcases tr with ⟨_, dr⟩; cases h
                  rw [hobjNil ho, decodeKrmEnvFromAux_strict_nil htl]; rfl
            | _ => cases h
          | some _ => rw [g1, g2] at h; cases o1 <;> (dsimp only at h; cases h)
      | _ => rw [hp] at h; cases h
  | _, .null :: _, _, _, h | _, .bool _ :: _, _, _, h | _, .int _ :: _, _, _, h
  | _, .str _ :: _, _, _, h | _, .arr _ :: _, _, _, h => by cases h

theorem decodeKrmVolumesAux_strict_nil {pfx : String} :
    ∀ {seen : List String} {xs : List KrmValue} {dvs ds : List String},
    decodeKrmVolumesAux .strict pfx seen xs = .ok (dvs, ds) → dvs = [] ∧ ds = []
  | _, [], _, _, h => by simp [decodeKrmVolumesAux] at h; exact ⟨h.1, h.2⟩
  | seen, .obj vObj :: rest, dvs, ds, h => by
    simp only [decodeKrmVolumesAux, bind, Except.bind] at h
    cases hnm : vObj.get "name" with
    | none => rw [hnm] at h; cases h
    | some v__15 =>
      cases v__15 with
      | str n =>
        rw [hnm] at h; dsimp only at h; split at h <;> try (cases h; done)
        split at h; · cases h
        cases hhp : vObj.get "hostPath" with
        | none => rw [hhp] at h; cases h
        | some v__14 =>
          cases v__14 with
          | obj hpObj =>
            rw [hhp] at h; dsimp only at h
            cases hp : hpObj.get "path" with
            | none => rw [hp] at h; cases h
            | some v__13 =>
              cases v__13 with
              | str ps => rw [hp] at h; dsimp only at h; split at h <;> cases h
              | _ => rw [hp] at h; cases h
          | _ => rw [hhp] at h; cases h
      | _ => rw [hnm] at h; cases h
  | _, .null :: _, _, _, h | _, .bool _ :: _, _, _, h | _, .int _ :: _, _, _, h
  | _, .str _ :: _, _, _, h | _, .arr _ :: _, _, _, h => by cases h

theorem decodeKrmVolumeMountsAux_strict_nil {pfx : String} :
    ∀ {xs : List KrmValue} {ds : List String},
    decodeKrmVolumeMountsAux .strict pfx [] xs = .ok ds → ds = []
  | [], _, h => by simp [decodeKrmVolumeMountsAux] at h; exact h
  | .obj mObj :: rest, ds, h => by
    simp only [decodeKrmVolumeMountsAux, bind, Except.bind] at h
    cases hnm : mObj.get "name" with
    | none => rw [hnm] at h; cases h
    | some v__12 =>
      cases v__12 with
      | str n =>
        rw [hnm] at h; dsimp only at h; split at h <;> try (cases h; done)
      | _ => rw [hnm] at h; cases h
  | .null :: _, _, h | .bool _ :: _, _, h | .int _ :: _, _, h
  | .str _ :: _, _, h | .arr _ :: _, _, h => by cases h

theorem decodeKrmSecretDataMap_strict_nil :
    ∀ {fs : KrmFields} {dm : List (String × String)} {ds : List String},
    decodeKrmSecretDataMap .strict fs = .ok (dm, ds) → ds = []
  | .nil, _, _, h => by simp [decodeKrmSecretDataMap] at h; exact h.2
  | .cons k v rest, dm, ds, h => by
    simp only [decodeKrmSecretDataMap] at h
    split at h; · cases h
    cases v with
    | str sv =>
      dsimp only at h
      cases hb : decodeStrictCanonicalBase64 sv with
      | none => rw [hb] at h; cases h
      | some bs =>
        rw [hb] at h; dsimp only at h
        cases hu : utf8DecodeChars bs with
        | none => rw [hu] at h; cases h
        | some cs =>
          rw [hu] at h; simp only [bind, Except.bind] at h
          cases htl : decodeKrmSecretDataMap .strict rest with
          | error _ => rw [htl] at h; cases h
          | ok pr => rw [htl] at h; rcases pr with ⟨_, dr⟩; cases h; exact decodeKrmSecretDataMap_strict_nil htl
    | _ => cases h

theorem decodeKrmNetpolDirRulesAux_strict_nil {dir : Nayutar.Netpol.Direction} :
    ∀ {idx : Nat} {saw : Bool} {xs : List KrmValue} {rs : List NetpolRuleIR} {intra : Bool} {ds : List String},
    decodeKrmNetpolDirRulesAux .strict dir idx saw xs = .ok (rs, intra, ds) → ds = []
  | _, _, [], _, _, _, h => by simp [decodeKrmNetpolDirRulesAux] at h; exact h.2.2
  | idx, saw, .obj rObj :: rest, rs, intra, ds, h => by
    simp only [decodeKrmNetpolDirRulesAux, bind, Except.bind] at h
    cases he0 : checkExtraKrmFields .strict _ _ rObj with
    | error _ => rw [he0] at h; cases h
    | ok d0 =>
      rw [he0] at h; dsimp only at h
      have hd0 := checkExtraKrmFields_strict_nil _ _ he0
      have hbody : ∀ (dirKey pf : String),
          (match rObj.get pf with
          | none => Except.error Error.unsupportedFeature
          | some (.arr (.cons (.obj po) .nil)) =>
            match po.get "podSelector" with
            | some (.obj psObj) =>
              match psObj, po with
              | .nil, .cons _ _ .nil =>
                if (rObj.get "ports").isSome then .error .unsupportedFeature
                else if saw then .error .malformed
                else do
                  let (rs', intra', dr) ← decodeKrmNetpolDirRulesAux .strict dir idx true rest
                  .ok (rs', intra', d0 ++ dr)
              | _, _ => .error .unsupportedFeature
            | some _ => .error .malformed
            | none => do
              let peer ← decodeKrmNetpolPeer po
              let (proto, ports) ← decKrmOptNetpolPorts (rObj.get "ports")
              let rule : NetpolRuleIR := {
                key := dirKey ++ "-" ++ natToDecStr idx
                direction := dir, peer := peer, protocol := proto, ports := ports
              }
              let (rs', intra', dr) ← decodeKrmNetpolDirRulesAux .strict dir (idx + 1) saw rest
              .ok (rule :: rs', intra', d0 ++ dr)
          | some (.arr (.cons _ .nil)) => .error .malformed
          | some (.arr _) => .error .unsupportedFeature
          | some _ => .error .malformed) = .ok (rs, intra, ds) → ds = [] := by
        intro dirKey pf h'
        cases hp : rObj.get pf with
        | none => rw [hp] at h'; cases h'
        | some pv =>
          cases pv with
          | arr parr =>
            cases parr with
            | nil => rw [hp] at h'; cases h'
            | cons p0 ptl =>
              cases ptl with
              | cons _ _ => rw [hp] at h'; cases p0 <;> cases h'
              | nil =>
                cases p0 with
                | obj peerObj =>
                  rw [hp] at h'; dsimp only at h'
                  cases hps : peerObj.get "podSelector" with
                  | some psv__ =>
                    cases psv__ with
                    | obj psObj =>
                      rw [hps] at h'; dsimp only at h'
                      cases psObj with
                      | nil =>
                        cases peerObj with
                        | cons _ _ tail =>
                          cases tail with
                          | nil =>
                            cases hpo1 : (rObj.get "ports").isSome with
                            | true => rw [hpo1] at h'; simp at h'
                            | false =>
                              rw [hpo1] at h'; simp only [Bool.false_eq_true, ite_false] at h'
                              cases saw with
                              | true => simp at h'
                              | false =>
                                simp only [Bool.false_eq_true, ite_false, bind, Except.bind] at h'
                                cases htl : decodeKrmNetpolDirRulesAux .strict dir idx true rest with
                                | error _ => rw [htl] at h'; cases h'
                                | ok tr =>
                                  rw [htl] at h'; rcases tr with ⟨_, _, dr⟩; cases h'
                                  rw [hd0, decodeKrmNetpolDirRulesAux_strict_nil htl]; rfl
                          | cons _ _ _ => cases h'
                        | nil => cases h'
                      | cons _ _ _ => cases h'
                    | _ => rw [hps] at h'; cases h'
                  | none =>
                    rw [hps] at h'; simp only [bind, Except.bind] at h'
                    cases hpr : decodeKrmNetpolPeer peerObj with
                    | error _ => rw [hpr] at h'; cases h'
                    | ok peer =>
                      rw [hpr] at h'; dsimp only at h'
                      cases hpt : decKrmOptNetpolPorts (rObj.get "ports") with
                      | error _ => rw [hpt] at h'; cases h'
                      | ok pt =>
                        rw [hpt] at h'; dsimp only at h'
                        cases htl : decodeKrmNetpolDirRulesAux .strict dir (idx + 1) saw rest with
                        | error _ => rw [htl] at h'; cases h'
                        | ok tr =>
                          rw [htl] at h'; rcases tr with ⟨_, _, dr⟩; cases h'
                          rw [hd0, decodeKrmNetpolDirRulesAux_strict_nil htl]; rfl
                | _ => rw [hp] at h'; cases h'
          | _ => rw [hp] at h'; cases h'
      cases dir with
      | ingress => exact hbody "ingress" "from" h
      | egress => exact hbody "egress" "to" h
  | _, _, .null :: _, _, _, _, h | _, _, .bool _ :: _, _, _, _, h | _, _, .int _ :: _, _, _, _, h
  | _, _, .str _ :: _, _, _, _, h | _, _, .arr _ :: _, _, _, _, h => by cases h

theorem projectKrmCondsPass2_strict_nil :
    ∀ {pcs : List ParsedKrmCond} {cs : List CondIR} {ds : List String},
    projectKrmCondsPass2 .strict pcs = .ok (cs, ds) → ds = []
  | [], _, _, h => by simp [projectKrmCondsPass2] at h; exact h.2
  | pc :: rest, cs, ds, h => by
    simp only [projectKrmCondsPass2] at h
    split at h; · cases h
    split at h; · cases h
    simp only [bind, Except.bind] at h
    cases he0 : checkExtraKrmFields .strict _ _ pc.obj with
    | error _ => rw [he0] at h; cases h
    | ok d0 =>
      rw [he0] at h; dsimp only at h
      have hd0 := checkExtraKrmFields_strict_nil _ _ he0
      cases hltt : pc.ltt with
      | none =>
        rw [hltt] at h; dsimp only at h
        cases htl : projectKrmCondsPass2 .strict rest with
        | error _ => rw [htl] at h; cases h
        | ok tr =>
          rw [htl] at h; rcases tr with ⟨_, dr⟩; cases h
          rw [hd0, projectKrmCondsPass2_strict_nil htl]; rfl
      | some ts =>
        rw [hltt] at h; dsimp only at h
        split at h
        · cases htl : projectKrmCondsPass2 .strict rest with
          | error _ => rw [htl] at h; cases h
          | ok tr =>
            rw [htl] at h; rcases tr with ⟨_, dr⟩; cases h
            rw [hd0, projectKrmCondsPass2_strict_nil htl]; rfl
        · cases h

theorem decodeKRM_strict_props {krm : KrmValue} {tenant : String} {ir : EnvelopeIR} {dropped : List String}
    (hdec : decodeKRM .strict krm = .ok (tenant, ir, dropped)) :
    dropped = [] ∧
    hasUnitOwner (encodeEnvelope ir) = false ∧
    hasLongWorkloadName (encodeEnvelope ir) = false := by
  have hdecPodNil : ∀ {pfx an ra so t rs pl ds},
      decodeKrmPodSpec .strict pfx an ra so = .ok (t, rs, pl, ds) → ds = [] := by
    intro pfx an ra so t rs pl ds h
    have hEaNil : ∀ {p v d}, decKrmOptEmptyArr .strict p v = .ok d → d = [] := by
      intro p v d he
      cases v with
      | none => cases he; rfl
      | some x =>
        cases x with
        | arr a => cases a <;> cases he
        | _ => cases he
    have hContNil : ∀ {cp cn cObj ar cs0 rs0 d},
        decodeKrmContainer .strict cp cn cObj ar [] = .ok (cs0, rs0, d) → d = [] := by
      intro cp cn cObj ar cs0 rs0 d hct
      unfold decodeKrmContainer at hct; simp only [bind, Except.bind] at hct
      cases hc0 : checkExtraKrmFields .strict _ _ cObj with
      | error _ => rw [hc0] at hct; cases hct
      | ok dc0 =>
        rw [hc0] at hct; dsimp only at hct
        cases him : cObj.get "image" with
        | none => rw [him] at hct; cases hct
        | some imv =>
          cases imv with
          | str ims =>
            rw [him] at hct; dsimp only at hct
            split at hct; · cases hct
            cases hcm : decKrmOptStrList (cObj.get "command") with
            | error _ => rw [hcm] at hct; cases hct
            | ok _ =>
              rw [hcm] at hct; dsimp only at hct
              cases har : decKrmOptStrList (cObj.get "args") with
              | error _ => rw [har] at hct; cases hct
              | ok _ =>
                rw [har] at hct; dsimp only at hct
                cases hwd : decKrmOptNonEmptyStr (cObj.get "workingDir") with
                | error _ => rw [hwd] at hct; cases hct
                | ok _ =>
                  rw [hwd] at hct; dsimp only at hct
                  cases hen : decKrmOptEnv .strict _ ar (cObj.get "env") with
                  | error _ => rw [hen] at hct; cases hct
                  | ok pen =>
                    rw [hen] at hct; rcases pen with ⟨_, er, de1⟩; dsimp only at hct
                    have hde1 : de1 = [] := by
                      cases g : cObj.get "env" <;> rw [g] at hen
                      · cases hen; rfl
                      · rename_i v; cases v <;> try cases hen
                        exact decodeKrmEnvAux_strict_nil hen
                    cases hef : decKrmOptEnvFrom .strict _ ar _ (cObj.get "envFrom") with
                    | error _ => rw [hef] at hct; cases hct
                    | ok pef =>
                      rw [hef] at hct; rcases pef with ⟨_, de2⟩; dsimp only at hct
                      have hde2 : de2 = [] := by
                        cases g : cObj.get "envFrom" <;> rw [g] at hef
                        · cases hef; rfl
                        · rename_i v; cases v <;> try cases hef
                          simp only [decKrmOptEnvFrom] at hef
                          cases har : ar with
                          | true =>
                            rw [har] at hef; simp only [ite_true] at hef
                            exact decodeKrmEnvFromAux_strict_nil hef
                          | false =>
                            rw [har] at hef; simp only [Bool.false_eq_true, ite_false, bind, Except.bind] at hef
                            cases hv : validateKrmMultiEnvFromAux .strict _ _ with
                            | error _ => rw [hv] at hef; cases hef
                            | ok _ =>
                              rw [hv] at hef; dsimp only at hef
                              split at hef
                              · cases hef; rfl
                              · cases hef
                      cases hvm : decKrmOptVolMounts .strict _ [] (cObj.get "volumeMounts") with
                      | error _ => rw [hvm] at hct; cases hct
                      | ok de3 =>
                        rw [hvm] at hct; cases hct
                        have hde3 : de3 = [] := by
                          cases g : cObj.get "volumeMounts" <;> rw [g] at hvm
                          · cases hvm; rfl
                          · rename_i v; cases v <;> try cases hvm
                            exact decodeKrmVolumeMountsAux_strict_nil hvm
                        rw [checkExtraKrmFields_strict_nil _ _ hc0, hde1, hde2, hde3]; rfl
          | _ => rw [him] at hct; cases hct
    have hLoopNil : ∀ (parsed : List (String × KrmFields)) (idx : Nat) {ar cs0 rs0 d},
        decodeKrmContainersLoop .strict pfx ar [] idx parsed = .ok (cs0, rs0, d) → d = [] := by
      intro parsed
      induction parsed with
      | nil => intro _ _ _ _ _ hlp; cases hlp; rfl
      | cons hd tl ih =>
        intro idx ar cs0 rs0 d hlp
        rcases hd with ⟨cn, cObj⟩
        simp only [decodeKrmContainersLoop, bind, Except.bind] at hlp
        cases hc1 : decodeKrmContainer .strict _ cn cObj ar [] with
        | error _ => rw [hc1] at hlp; cases hlp
        | ok pc1 =>
          rw [hc1] at hlp; rcases pc1 with ⟨_, _, dr1⟩; dsimp only at hlp
          cases hc2 : decodeKrmContainersLoop .strict pfx ar [] (idx + 1) tl with
          | error _ => rw [hc2] at hlp; cases hlp
          | ok pc2 =>
            rw [hc2] at hlp; rcases pc2 with ⟨_, _, dr2⟩; cases hlp
            rw [hContNil hc1, ih (idx + 1) hc2]; rfl
    unfold decodeKrmPodSpec at h; simp only [bind, Except.bind] at h
    cases hgr : decKrmStopGrace (so.get "terminationGracePeriodSeconds") with
    | error _ => rw [hgr] at h; cases h
    | ok _ =>
      rw [hgr] at h; dsimp only at h
      cases hrcr : decKrmRuntimeClassRaw (so.get "runtimeClassName") with
      | error _ => rw [hrcr] at h; cases h
      | ok rcRaw =>
        rw [hrcr] at h; dsimp only at h
        cases hrst : decKrmRestart ra (so.get "restartPolicy") with
        | error _ => rw [hrst] at h; cases h
        | ok _ =>
          rw [hrst] at h; dsimp only at h
          cases hi : decKrmOptEmptyArr .strict _ (so.get "initContainers") with
          | error _ => rw [hi] at h; cases h
          | ok dI =>
            rw [hi] at h; dsimp only at h
            cases he : decKrmOptEmptyArr .strict _ (so.get "ephemeralContainers") with
            | error _ => rw [he] at h; cases h
            | ok dE =>
              rw [he] at h; dsimp only at h
              cases hx : checkExtraKrmFields .strict pfx _ so with
              | error _ => rw [hx] at h; cases h
              | ok d0 =>
                rw [hx] at h; dsimp only at h
                cases hc : so.get "containers" with
                | none => rw [hc] at h; cases h
                | some cv =>
                  cases cv with
                  | arr carr =>
                    cases carr with
                    | nil => rw [hc] at h; cases h
                    | cons c0 ctl =>
                      rw [hc] at h; dsimp only at h
                      cases hp1 : parseKrmContainersPass1 [] (krmArrayToList (.cons c0 ctl)) with
                      | error _ => rw [hp1] at h; cases h
                      | ok parsed =>
                        rw [hp1] at h; dsimp only at h
                        split at h; · cases h
                        cases hv : decKrmOptVolumes .strict pfx (so.get "volumes") with
                        | error _ => rw [hv] at h; cases h
                        | ok pv =>
                          rw [hv] at h; rcases pv with ⟨dvs, d1⟩; dsimp only at h
                          have hd1 : dvs = [] ∧ d1 = [] := by
                            cases g : so.get "volumes" <;> rw [g] at hv
                            · cases hv; exact ⟨rfl, rfl⟩
                            · rename_i vv; cases vv <;> try cases hv
                              exact decodeKrmVolumesAux_strict_nil hv
                          rw [hd1.1] at h
                          cases hlp : decodeKrmContainersLoop .strict pfx (parsed.length == 1) [] 0 parsed with
                          | error _ => rw [hlp] at h; cases h
                          | ok plp =>
                            rw [hlp] at h; rcases plp with ⟨_, _, d2⟩; dsimp only at h
                            cases hrcd : decKrmRuntimeClassDefault .strict pfx rcRaw with
                            | error _ => rw [hrcd] at h; cases h
                            | ok prc =>
                              rw [hrcd] at h; rcases prc with ⟨_, dRc⟩; dsimp only at h
                              have hdRc : dRc = [] := by
                                cases rcRaw with
                                | none => cases hrcd; rfl
                                | some rcs =>
                                  simp only [decKrmRuntimeClassDefault] at hrcd
                                  split at hrcd
                                  · cases hrcd
                                  · cases hrcd; rfl
                              cases hpl : decKrmOptPlacement .strict pfx an (so.get "nodeName") with
                              | error _ => rw [hpl] at h; cases h
                              | ok ppl =>
                                rw [hpl] at h; rcases ppl with ⟨_, d4⟩; cases h
                                have hd4 : d4 = [] := by
                                  unfold decKrmOptPlacement at hpl
                                  split at hpl
                                  · cases hpl; rfl
                                  · cases g : so.get "nodeName" with
                                    | none => rw [g] at hpl; cases hpl; rfl
                                    | some v =>
                                      rw [g] at hpl
                                      cases v with
                                      | str _ =>
                                        dsimp only at hpl
                                        split at hpl; · cases hpl
                                        split at hpl; · cases hpl; rfl
                                        split at hpl; · cases hpl
                                        cases hpl
                                      | _ => cases hpl
                                rw [hEaNil hi, hEaNil he, checkExtraKrmFields_strict_nil _ _ hx, hd1.2,
                                  hLoopNil parsed 0 hlp, hdRc, hd4]; rfl
                  | _ => rw [hc] at h; cases h
  have hcondNil : ∀ {v cs dc}, decKrmOptConds .strict v = .ok (cs, dc) → dc = [] := by
    intro v cs dc hc
    cases v with
    | none => cases hc; rfl
    | some x =>
      cases x with
      | arr items =>
        cases items with
        | nil => cases hc; rfl
        | cons _ _ =>
          simp only [decKrmOptConds, bind, Except.bind] at hc
          cases hp1 : parseKrmCondsPass1 [] _ with
          | error _ => rw [hp1] at hc; cases hc
          | ok pcs =>
            rw [hp1] at hc; dsimp only at hc
            cases hp2 : projectKrmCondsPass2 .strict pcs with
            | error _ => rw [hp2] at hc; cases hc
            | ok pr => rw [hp2] at hc; rcases pr with ⟨_, d2⟩; cases hc; exact projectKrmCondsPass2_strict_nil hp2
      | _ => cases hc
  cases krm with
  | str _ | null | bool _ | int _ | arr _ => unfold decodeKRM at hdec; cases hdec
  | obj top =>
    unfold decodeKRM at hdec; simp only [bind, Except.bind] at hdec
    cases hav : top.get "apiVersion" <;> rw [hav] at hdec <;> try cases hdec
    rename_i av; cases av <;> try cases hdec
    dsimp only at hdec
    cases hkd : top.get "kind" <;> rw [hkd] at hdec <;> try cases hdec
    rename_i kv; cases kv <;> try cases hdec
    dsimp only at hdec
    cases hlk : lookupKrmKind _ _ with
    | none => rw [hlk] at hdec; cases hdec
    | some rKind =>
      rw [hlk] at hdec; dsimp only at hdec
      cases hmo : top.get "metadata" <;> rw [hmo] at hdec <;> try cases hdec
      rename_i mv; cases mv <;> try cases hdec
      rename_i metaObj; dsimp only at hdec
      cases hm : decodeKrmMetadata .strict rKind metaObj with
      | error _ => rw [hm] at hdec; cases hdec
      | ok pm =>
        rw [hm] at hdec; rcases pm with ⟨ten, envMeta, owner, dMeta⟩; dsimp only at hdec
        have hmProps : dMeta = [] ∧ owner = none ∧ envMeta.kind = rKind := by
          unfold decodeKrmMetadata at hm; simp only [bind, Except.bind] at hm
          cases g1 : metaObj.get "namespace" <;> rw [g1] at hm <;> try cases hm
          rename_i v1; cases v1 <;> try cases hm
          dsimp only at hm; split at hm <;> try (cases hm; done)
          cases g2 : metaObj.get "name" <;> rw [g2] at hm <;> try cases hm
          rename_i v2; cases v2 <;> try cases hm
          dsimp only at hm; split at hm <;> try (cases hm; done)
          split at hm; · cases hm
          cases hx : checkExtraKrmFields .strict "metadata" _ metaObj with
          | error _ => rw [hx] at hm; cases hm
          | ok d0 =>
            rw [hx] at hm; dsimp only at hm
            cases hl : decKrmOptLabels (metaObj.get "labels") with
            | error _ => rw [hl] at hm; cases hm
            | ok _ =>
              rw [hl] at hm; dsimp only at hm
              cases hu : decKrmOptUID (metaObj.get "uid") with
              | error _ => rw [hu] at hm; cases hm
              | ok _ =>
                rw [hu] at hm; dsimp only at hm
                cases hg : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (metaObj.get "generation") with
                | error _ => rw [hg] at hm; cases hm
                | ok _ =>
                  rw [hg] at hm; dsimp only at hm
                  cases hr : decKrmOptRev (metaObj.get "resourceVersion") with
                  | error _ => rw [hr] at hm; cases hm
                  | ok _ =>
                    rw [hr] at hm; simp [decKrmOptOwnerRef] at hm
                    rcases hm with ⟨_, rfl, rfl, rfl⟩
                    exact ⟨checkExtraKrmFields_strict_nil _ _ hx, rfl, rfl⟩
        obtain ⟨hdMeta, hownNone, hmkEq⟩ := hmProps
        cases hdt : checkExtraKrmFields .strict "" _ top with
        | error _ => rw [hdt] at hdec; cases hdec
        | ok dTop =>
          rw [hdt] at hdec; dsimp only at hdec
          have hdTop := checkExtraKrmFields_strict_nil _ _ hdt
          cases rKind with
          | workload =>
            cases hsp : top.get "spec" <;> rw [hsp] at hdec <;> try cases hdec
            rename_i sv; cases sv <;> try cases hdec
            rename_i specObj; dsimp only at hdec
            cases hws : decodeKrmReplicaSetSpec .strict ten envMeta.name specObj with
            | error _ => rw [hws] at hdec; cases hdec
            | ok pws =>
              rw [hws] at hdec; rcases pws with ⟨ws, dSpec⟩; dsimp only at hdec
              have hwsProps : dSpec = [] ∧ utf8ByteLen envMeta.name ≤ krmLabelValueMaxLength := by
                unfold decodeKrmReplicaSetSpec at hws; simp only [bind, Except.bind] at hws
                cases hr : specObj.get "replicas" <;> rw [hr] at hws <;> try cases hws
                rename_i rv; cases rv <;> try cases hws
                dsimp only at hws; split at hws <;> try (cases hws; done)
                cases hx0 : checkExtraKrmFields .strict "spec" _ specObj with
                | error _ => rw [hx0] at hws; cases hws
                | ok ds0 =>
                  rw [hx0] at hws; dsimp only at hws
                  cases hsel : specObj.get "selector" <;> rw [hsel] at hws <;> try cases hws
                  rename_i slv; cases slv <;> try cases hws
                  rename_i selObj; dsimp only at hws
                  split at hws
                  case h_3 => cases hws
                  all_goals
                    cases hml : selObj.get "matchLabels" with
                    | none =>
                      rw [hml] at hws; dsimp only at hws
                      split at hws; · cases hws
                      cases hx1 : checkExtraKrmFields .strict "spec.selector" _ selObj with
                      | error _ => rw [hx1] at hws; cases hws
                      | ok _ => rw [hx1] at hws; dsimp only at hws; cases hws
                    | some mlv =>
                      cases mlv with
                      | obj mlObj =>
                        rw [hml] at hws; dsimp only at hws
                        cases hdl : decodeKrmLabels mlObj with
                        | error _ => rw [hdl] at hws; cases hws
                        | ok _ =>
                          rw [hdl] at hws; dsimp only at hws
                          split at hws; · cases hws
                          cases hx1 : checkExtraKrmFields .strict "spec.selector" _ selObj with
                          | error _ => rw [hx1] at hws; cases hws
                          | ok ds1 =>
                            rw [hx1] at hws; dsimp only at hws
                            split at hws <;> try ((try dsimp only at hws); cases hws; done)
                            rename_i hcanL
                            have hnmLen : utf8ByteLen envMeta.name ≤ krmLabelValueMaxLength := by
                              unfold isCanonicalWorkloadLabels at hcanL
                              cases mlObj with
                              | cons k1 v1 r1 =>
                                cases v1 <;> cases r1 <;> try simp at hcanL
                                rename_i s1
                                simp only [decodeKrmLabels] at hdl
                                split at hdl; · cases hdl
                                rename_i hle; rw [← hcanL.2]; omega
                              | nil => simp at hcanL
                            cases htm : specObj.get "template" <;> rw [htm] at hws <;> try cases hws
                            rename_i tv; cases tv <;> try cases hws
                            rename_i tmplObj
                            dsimp only at hws
                            cases hx2 : checkExtraKrmFields .strict "spec.template" _ tmplObj with
                            | error _ => rw [hx2] at hws; cases hws
                            | ok ds2 =>
                              rw [hx2] at hws; dsimp only at hws
                              cases htmM : tmplObj.get "metadata" <;> rw [htmM] at hws <;> try (dsimp only at hws; cases hws; done)
                              rename_i tmv; cases tmv <;> try cases hws
                              rename_i tmObj
                              dsimp only at hws
                              cases htns : tmObj.get "namespace" with
                              | some nsV =>
                                rw [htns] at hws; cases nsV <;> try cases hws
                                (try dsimp only at hws); split at hws <;> ((try dsimp only at hws); cases hws)
                              | none =>
                                rw [htns] at hws; dsimp only at hws
                                cases hxM : checkExtraKrmFields .strict "spec.template.metadata" _ tmObj with
                                | error _ => rw [hxM] at hws; cases hws
                                | ok dtm =>
                                  rw [hxM] at hws; dsimp only at hws
                                  cases htl : tmObj.get "labels" <;> rw [htl] at hws <;> try (dsimp only at hws; cases hws; done)
                                  rename_i tlv; cases tlv <;> try cases hws
                                  rename_i tlObj
                                  dsimp only at hws
                                  cases hdl2 : decodeKrmLabels tlObj with
                                  | error _ => rw [hdl2] at hws; cases hws
                                  | ok _ =>
                                    rw [hdl2] at hws; dsimp only at hws
                                    split at hws; · (try dsimp only at hws); cases hws
                                    cases hps : tmplObj.get "spec" <;> rw [hps] at hws <;> try cases hws
                                    rename_i psv; cases psv <;> try cases hws
                                    rename_i podSpecObj
                                    dsimp only at hws
                                    cases hpd : decodeKrmPodSpec .strict "spec.template.spec" false true podSpecObj with
                                    | error _ => rw [hpd] at hws; cases hws
                                    | ok ppd =>
                                      rw [hpd] at hws; rcases ppd with ⟨_, _, _, ds4⟩; dsimp only at hws
                                      split at hws; · cases hws
                                      cases hws
                                      rw [checkExtraKrmFields_strict_nil _ _ hx0, checkExtraKrmFields_strict_nil _ _ hx1,
                                        checkExtraKrmFields_strict_nil _ _ hx2, checkExtraKrmFields_strict_nil _ _ hxM,
                                        hdecPodNil hpd]
                                      exact ⟨rfl, hnmLen⟩
                      | _ => rw [hml] at hws; cases hws
              cases hst : decKrmOptWlStatus .strict (top.get "status") with
              | error _ => rw [hst] at hdec; cases hdec
              | ok pst =>
                rw [hst] at hdec; rcases pst with ⟨st, dSt⟩; cases hdec
                have hdSt : dSt = [] := by
                  cases g : top.get "status" <;> rw [g] at hst
                  · cases hst; rfl
                  · rename_i v; cases v <;> try cases hst
                    rename_i stObj
                    unfold decKrmOptWlStatus decodeKrmReplicaSetStatus at hst; simp only [bind, Except.bind] at hst
                    cases g1 : decKrmOptIntRange 1 _ _ <;> rw [g1] at hst <;> try cases hst
                    cases g2 : decKrmOptIntRange 0 _ _ <;> rw [g2] at hst <;> try cases hst
                    cases g3 : decKrmOptIntRange 0 _ _ <;> rw [g3] at hst <;> try cases hst
                    cases hx : checkExtraKrmFields .strict "status" _ stObj with
                    | error _ => rw [hx] at hst; cases hst
                    | ok d0 =>
                      rw [hx] at hst; dsimp only at hst
                      cases gc : decKrmOptConds .strict _ with
                      | error _ => rw [gc] at hst; cases hst
                      | ok pc =>
                        rw [gc] at hst; rcases pc with ⟨_, d1⟩; cases hst
                        rw [checkExtraKrmFields_strict_nil _ _ hx, hcondNil gc]; rfl
                have hgtF : decide (utf8ByteLen envMeta.name > krmLabelValueMaxLength) = false :=
                  decide_eq_false (by have := hwsProps.2; omega)
                have hmKind : (encodeEnvelopeMeta envMeta).get "kind" = some (.str "workload") := by
                  unfold encodeEnvelopeMeta
                  rw [hmkEq]; cases envMeta.generation <;> simp [Nayutar.Envelope.optField, Fields.get, kindGroup, kindName]
                have hmName : (encodeEnvelopeMeta envMeta).get "name" = some (.str envMeta.name) := by
                  unfold encodeEnvelopeMeta
                  rw [hmkEq]; cases envMeta.generation <;> cases envMeta.labels.isEmpty <;>
                    simp [Nayutar.Envelope.optField, Fields.get, kindGroup, kindName]
                refine ⟨by rw [hdMeta, hdTop, hwsProps.1, hdSt]; rfl, ?_, ?_⟩
                · simp [hasUnitOwner, encodeEnvelope, Value.at, Fields.get, hmKind]
                · simp [hasLongWorkloadName, encodeEnvelope, Value.at, Fields.get, hmKind, hmName, hgtF]
          | unit =>
            cases hsp : top.get "spec" <;> rw [hsp] at hdec <;> try cases hdec
            rename_i sv; cases sv <;> try cases hdec
            rename_i specObj; dsimp only at hdec
            cases hpd : decodeKrmPodSpec .strict "spec" true false specObj with
            | error _ => rw [hpd] at hdec; cases hdec
            | ok ppd =>
              rw [hpd] at hdec; rcases ppd with ⟨tmpl, refList, pl, dSpec⟩; dsimp only at hdec
              split at hdec; · cases hdec
              cases hst : decKrmOptUnitStatus .strict (top.get "status") with
              | error _ => rw [hst] at hdec; cases hdec
              | ok pst =>
                rw [hst] at hdec; rcases pst with ⟨st, dSt⟩; cases hdec
                have hdSt : dSt = [] := by
                  cases g : top.get "status" <;> rw [g] at hst
                  · cases hst; rfl
                  · rename_i v; cases v <;> try cases hst
                    rename_i stObj
                    unfold decKrmOptUnitStatus decodeKrmPodStatus at hst; simp only [bind, Except.bind] at hst
                    cases g1 : decKrmOptIntRange 1 _ _ <;> rw [g1] at hst <;> try cases hst
                    cases hx : checkExtraKrmFields .strict "status" _ stObj with
                    | error _ => rw [hx] at hst; cases hst
                    | ok d0 =>
                      rw [hx] at hst; dsimp only at hst
                      cases gc : decKrmOptConds .strict _ with
                      | error _ => rw [gc] at hst; cases hst
                      | ok pc =>
                        rw [gc] at hst; rcases pc with ⟨_, d1⟩; dsimp only at hst
                        cases gp : decKrmOptPhase .strict _ with
                        | error _ => rw [gp] at hst; cases hst
                        | ok pp =>
                          rw [gp] at hst; rcases pp with ⟨ph, dPh⟩; dsimp only at hst
                          have hdPh : dPh = [] := by
                            cases x : stObj.get "phase" <;> rw [x] at gp <;> try cases gp
                            · rfl
                            · rename_i pv; cases pv <;> try cases gp
                              rename_i ps; unfold decKrmOptPhase at gp
                              split at gp <;> try cases gp
                              all_goals rfl
                          cases gcs : decKrmOptContainerStatuses .strict ph _ with
                          | error _ => rw [gcs] at hst; cases hst
                          | ok pcs =>
                            rw [gcs] at hst; rcases pcs with ⟨_, _, _, d2⟩; cases hst
                            have hd2 : d2 = [] := by
                              have hcsP2Nil : ∀ (ps : List ParsedKrmCS) {cs d},
                                  projectKrmCSPass2 .strict ps = .ok (cs, d) → d = [] := by
                                intro ps
                                induction ps with
                                | nil => intro _ _ hp2; cases hp2; rfl
                                | cons p tl ih =>
                                  intro cs d hp2
                                  simp only [projectKrmCSPass2, bind, Except.bind] at hp2
                                  cases hx0 : checkExtraKrmFields .strict _ _ p.obj with
                                  | error _ => rw [hx0] at hp2; cases hp2
                                  | ok dc0 =>
                                    rw [hx0] at hp2; dsimp only at hp2
                                    have hFin : ∀ {c0 : ContainerStatusIR} {d1 d2 : List String},
                                        d1 = [] → d2 = [] →
                                        ((do
                                          let (tl', dTl) ← projectKrmCSPass2 .strict tl
                                          Except.ok (c0 :: tl', dc0 ++ d1 ++ d2 ++ dTl)) :
                                          Except Error (List ContainerStatusIR × List String)) = .ok (cs, d) →
                                        d = [] := by
                                      intro c0 d1 d2 hd1 hd2 hf
                                      simp only [bind, Except.bind] at hf
                                      cases htl2 : projectKrmCSPass2 .strict tl with
                                      | error _ => rw [htl2] at hf; cases hf
                                      | ok ptl2 =>
                                        rw [htl2] at hf; rcases ptl2 with ⟨_, dtl2⟩; cases hf
                                        rw [checkExtraKrmFields_strict_nil _ _ hx0, hd1, hd2, ih htl2]; rfl
                                    have hStep : ∀ (stStr : String) (stExit : Option Int) (d1 : List String),
                                        d1 = [] →
                                        ((do
                                          let (le, d2) : Option Int × List String ←
                                            if (match p.stateKind with | .terminated _ _ => true | _ => false) = true then
                                              Except.ok (stExit, [])
                                            else
                                              match p.lastStateObj with
                                              | none => Except.ok (stExit, [])
                                              | some lsObj => do
                                                let dl0 ← checkExtraKrmFields .strict ("status.containerStatuses." ++ p.name ++ ".lastState") ["terminated"] lsObj
                                                match p.lastTerm with
                                                | some (tObj, ec) => do
                                                  let dl1 ← checkExtraKrmFields .strict ("status.containerStatuses." ++ p.name ++ ".lastState.terminated") ["exitCode"] tObj
                                                  Except.ok (some ec, dl0 ++ dl1)
                                                | none =>
                                                  match lsObj with
                                                  | .nil => Except.error Error.unsupportedFeature
                                                  | _ => Except.ok (stExit, dl0)
                                          let c0 : ContainerStatusIR := { name := p.name, state := stStr, lastExitCode := le }
                                          let (tl', dTl) ← projectKrmCSPass2 .strict tl
                                          Except.ok (c0 :: tl', dc0 ++ d1 ++ d2 ++ dTl)) :
                                          Except Error (List ContainerStatusIR × List String)) = .ok (cs, d) →
                                        d = [] := by
                                      intro stStr stExit d1 hd1 hs
                                      simp only [bind, Except.bind] at hs
                                      split at hs
                                      · exact hFin hd1 rfl hs
                                      · cases hlso : p.lastStateObj with
                                        | none => rw [hlso] at hs; dsimp only at hs; exact hFin hd1 rfl hs
                                        | some lsObj =>
                                          rw [hlso] at hs; dsimp only at hs
                                          cases hxl : checkExtraKrmFields .strict _ _ lsObj with
                                          | error _ => rw [hxl] at hs; cases hs
                                          | ok dl0 =>
                                            rw [hxl] at hs; dsimp only at hs
                                            cases hlt : p.lastTerm with
                                            | none =>
                                              rw [hlt] at hs; dsimp only at hs
                                              cases lsObj with
                                              | nil => cases hs
                                              | cons _ _ _ => exact hFin hd1 (checkExtraKrmFields_strict_nil _ _ hxl) hs
                                            | some pt =>
                                              rw [hlt] at hs; rcases pt with ⟨tObj, ec⟩; dsimp only at hs
                                              cases hxlt : checkExtraKrmFields .strict _ _ tObj with
                                              | error _ => rw [hxlt] at hs; cases hs
                                              | ok dl1 =>
                                                rw [hxlt] at hs; dsimp only at hs
                                                exact hFin hd1 (by rw [checkExtraKrmFields_strict_nil _ _ hxl, checkExtraKrmFields_strict_nil _ _ hxlt]; rfl) hs
                                    cases hso : p.stateObj with
                                    | none => rw [hso] at hp2; dsimp only at hp2; exact hStep "pending" none [] rfl hp2
                                    | some sObj =>
                                      rw [hso] at hp2; dsimp only at hp2
                                      cases hxs : checkExtraKrmFields .strict _ _ sObj with
                                      | error _ => rw [hxs] at hp2; cases hp2
                                      | ok ds0 =>
                                        rw [hxs] at hp2; dsimp only at hp2
                                        cases hsk : p.stateKind with
                                        | none =>
                                          rw [hsk] at hp2; dsimp only at hp2
                                          have hStep' := hStep; simp only [hsk] at hStep'
                                          exact hStep' "pending" none ds0 (checkExtraKrmFields_strict_nil _ _ hxs) hp2
                                        | running rObj =>
                                          rw [hsk] at hp2; dsimp only at hp2
                                          cases hxr : checkExtraKrmFields .strict _ _ rObj with
                                          | error _ => rw [hxr] at hp2; cases hp2
                                          | ok dr1 =>
                                            rw [hxr] at hp2; dsimp only at hp2
                                            have hStep' := hStep; simp only [hsk] at hStep'
                                            exact hStep' "running" none (ds0 ++ dr1) (by rw [checkExtraKrmFields_strict_nil _ _ hxs, checkExtraKrmFields_strict_nil _ _ hxr]; rfl) hp2
                                        | terminated tObj ec =>
                                          rw [hsk] at hp2; dsimp only at hp2
                                          cases hxt : checkExtraKrmFields .strict _ _ tObj with
                                          | error _ => rw [hxt] at hp2; cases hp2
                                          | ok dt1 =>
                                            rw [hxt] at hp2; dsimp only at hp2
                                            have hStep' := hStep; simp only [hsk] at hStep'
                                            exact hStep' "exited" (some ec) (ds0 ++ dt1) (by rw [checkExtraKrmFields_strict_nil _ _ hxs, checkExtraKrmFields_strict_nil _ _ hxt]; rfl) hp2
                                        | waiting wObj =>
                                          rw [hsk] at hp2; dsimp only at hp2
                                          cases hxw : checkExtraKrmFields .strict _ _ wObj with
                                          | error _ => rw [hxw] at hp2; cases hp2
                                          | ok dw1 =>
                                            rw [hxw] at hp2; dsimp only at hp2
                                            have hStep' := hStep; simp only [hsk] at hStep'
                                            exact hStep' "pending" none (ds0 ++ dw1) (by rw [checkExtraKrmFields_strict_nil _ _ hxs, checkExtraKrmFields_strict_nil _ _ hxw]; rfl) hp2
                              have hrcNil : ∀ {ps rc d}, resolveRestartCount .strict ps = .ok (rc, d) → d = [] := by
                                intro ps rc d hrc
                                unfold resolveRestartCount at hrc
                                dsimp only at hrc
                                by_cases hAny : (!ps.any (fun p => p.restartCount.isSome)) = true
                                · rw [ite_eq_left hAny] at hrc; cases hrc; rfl
                                · rw [ite_eq_right hAny] at hrc
                                  cases ps with
                                  | nil => cases hrc; rfl
                                  | cons p0 rest =>
                                    dsimp only at hrc
                                    cases hrc0 : p0.restartCount with
                                    | none => rw [hrc0] at hrc; cases hrc
                                    | some firstRC =>
                                      rw [hrc0] at hrc; dsimp only at hrc
                                      split at hrc
                                      · cases hrc; rfl
                                      · cases hrc
                              cases x : stObj.get "containerStatuses" <;> rw [x] at gcs <;> try cases gcs
                              · rfl
                              · rename_i csv; cases csv <;> try cases gcs
                                rename_i csArr; cases csArr with
                                | nil => cases gcs
                                | cons c0 ct =>
                                  simp only [decKrmOptContainerStatuses, bind, Except.bind] at gcs
                                  cases hp1 : parseKrmCSPass1 [] (krmArrayToList (.cons c0 ct)) with
                                  | error _ => rw [hp1] at gcs; cases gcs
                                  | ok parsed =>
                                    rw [hp1] at gcs; dsimp only at gcs
                                    split at gcs; · cases gcs
                                    cases hp2 : projectKrmCSPass2 .strict parsed with
                                    | error _ => rw [hp2] at gcs; cases gcs
                                    | ok pp2 =>
                                      rw [hp2] at gcs; rcases pp2 with ⟨_, dCS⟩; dsimp only at gcs
                                      cases hrc : resolveRestartCount .strict parsed with
                                      | error _ => rw [hrc] at gcs; cases gcs
                                      | ok prc =>
                                        rw [hrc] at gcs; rcases prc with ⟨_, dRC⟩; cases gcs
                                        rw [hcsP2Nil parsed hp2, hrcNil hrc]; rfl
                            rw [checkExtraKrmFields_strict_nil _ _ hx, hcondNil gc, hdPh, hd2]; rfl
                have hmKind : (encodeEnvelopeMeta envMeta).get "kind" = some (.str "unit") := by
                  unfold encodeEnvelopeMeta
                  rw [hmkEq]; cases envMeta.generation <;> simp [Nayutar.Envelope.optField, Fields.get, kindGroup, kindName]
                have hnoOwn : (encodeUnitSpec { owner := none, template := tmpl, refs := refList, placement := pl }).get "owner" = none := by
                  unfold encodeUnitSpec
                  cases pl <;> cases refList.isEmpty <;> simp [Nayutar.Envelope.optField, Fields.get]
                refine ⟨by rw [hdMeta, hdTop, hdecPodNil hpd, hdSt]; rfl, ?_, ?_⟩
                · simp [hasUnitOwner, encodeEnvelope, Value.at, Fields.get, hmKind, hownNone, hnoOwn]
                · simp [hasLongWorkloadName, encodeEnvelope, Value.at, Fields.get, hmKind]
          | secret =>
            cases hdm : decKrmOptSecretData .strict (top.get "data") with
            | error _ => rw [hdm] at hdec; cases hdec
            | ok pdm =>
              rw [hdm] at hdec; rcases pdm with ⟨dm, dData⟩; cases hdec
              have hdData : dData = [] := by
                cases g : top.get "data" <;> rw [g] at hdm
                · cases hdm; rfl
                · rename_i v; cases v <;> try cases hdm
                  exact decodeKrmSecretDataMap_strict_nil hdm
              have hmKind : (encodeEnvelopeMeta envMeta).get "kind" = some (.str "secret") := by
                unfold encodeEnvelopeMeta
                rw [hmkEq]; cases envMeta.generation <;> simp [Nayutar.Envelope.optField, Fields.get, kindGroup, kindName]
              refine ⟨by rw [hdMeta, hdTop, hdData]; rfl, ?_, ?_⟩
              · simp [hasUnitOwner, encodeEnvelope, Value.at, Fields.get, hmKind]
              · simp [hasLongWorkloadName, encodeEnvelope, Value.at, Fields.get, hmKind]
          | configmap =>
            cases hdm : decKrmOptConfigMapData (top.get "data") with
            | error _ => rw [hdm] at hdec; cases hdec
            | ok dm =>
              rw [hdm] at hdec; cases hdec
              have hmKind : (encodeEnvelopeMeta envMeta).get "kind" = some (.str "configmap") := by
                unfold encodeEnvelopeMeta
                rw [hmkEq]; cases envMeta.generation <;> simp [Nayutar.Envelope.optField, Fields.get, kindGroup, kindName]
              refine ⟨by rw [hdMeta, hdTop]; rfl, ?_, ?_⟩
              · simp [hasUnitOwner, encodeEnvelope, Value.at, Fields.get, hmKind]
              · simp [hasLongWorkloadName, encodeEnvelope, Value.at, Fields.get, hmKind]
          | networkpolicy =>
            cases hsp : top.get "spec" <;> rw [hsp] at hdec <;> try cases hdec
            rename_i sv; cases sv <;> try cases hdec
            rename_i specObj; dsimp only at hdec
            cases hns : decodeKrmNetpolSpec .strict specObj with
            | error _ => rw [hns] at hdec; cases hdec
            | ok pns =>
              rw [hns] at hdec; rcases pns with ⟨ns, dSpec⟩; cases hdec
              have hdSpec : dSpec = [] := by
                have hfinish : ∀ (d0 : List String) (hasIng hasEgr : Bool) (ingOpt egrOpt : Option KrmArray),
                    d0 = [] →
                    ((do
                      let dPt : List String ←
                        if !hasIng || !hasEgr then Except.error Error.unsupportedFeature else Except.ok []
                      let (ingRules, ingIntra, d1) ←
                        match ingOpt with
                        | none => Except.ok ([], false, [])
                        | some arr =>
                          if !hasIng then Except.ok ([], false, ["spec.ingress"])
                          else decodeKrmNetpolDirRulesAux .strict .ingress 0 false (krmArrayToList arr)
                      let (egrRules, egrIntra, d2) ←
                        match egrOpt with
                        | none => Except.ok ([], false, [])
                        | some arr =>
                          if !hasEgr then Except.ok ([], false, ["spec.egress"])
                          else decodeKrmNetpolDirRulesAux .strict .egress 0 false (krmArrayToList arr)
                      if ingIntra != egrIntra then Except.error Error.unsupportedFeature
                      else
                        let allRules := ingRules ++ egrRules
                        if !decide (Nayutar.OrderedSet.step * Int.ofNat allRules.length ≤ Nayutar.OrderedSet.maxInt64) then
                          Except.error Error.malformed
                        else
                          let intra : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
                          Except.ok (({ intraTenant := intra, rules := allRules } : NetpolSpecIR), d0 ++ dPt ++ d1 ++ d2)) :
                      Except Error (NetpolSpecIR × List String)) = .ok (ns, dSpec) →
                    dSpec = [] := by
                  intro d0 hasIng hasEgr ingOpt egrOpt hd0 hf
                  cases hasIng with
                  | false => simp [bind, Except.bind] at hf
                  | true =>
                    cases hasEgr with
                    | false => simp [bind, Except.bind] at hf
                    | true =>
                      simp only [Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false, bind, Except.bind] at hf
                      cases ingOpt with
                      | none =>
                        dsimp only at hf
                        cases egrOpt with
                        | none =>
                          dsimp only at hf
                          obtain ⟨_, hf⟩ := ite_bool_error_eq_ok hf
                          obtain ⟨_, hf⟩ := ite_bool_error_eq_ok hf
                          cases hf; rw [hd0]; rfl
                        | some eArr =>
                          dsimp only at hf
                          cases heR : decodeKrmNetpolDirRulesAux .strict .egress 0 false (krmArrayToList eArr) with
                          | error _ => rw [heR] at hf; cases hf
                          | ok pe =>
                            rw [heR] at hf; rcases pe with ⟨_, _, d2⟩; dsimp only at hf
                            obtain ⟨_, hf⟩ := ite_bool_error_eq_ok hf
                            obtain ⟨_, hf⟩ := ite_bool_error_eq_ok hf
                            cases hf; rw [hd0, decodeKrmNetpolDirRulesAux_strict_nil heR]; rfl
                      | some iArr =>
                        dsimp only at hf
                        cases hiR : decodeKrmNetpolDirRulesAux .strict .ingress 0 false (krmArrayToList iArr) with
                        | error _ => rw [hiR] at hf; cases hf
                        | ok pi =>
                          rw [hiR] at hf; rcases pi with ⟨_, _, d1⟩; dsimp only at hf
                          cases egrOpt with
                          | none =>
                            dsimp only at hf
                            obtain ⟨_, hf⟩ := ite_bool_error_eq_ok hf
                            obtain ⟨_, hf⟩ := ite_bool_error_eq_ok hf
                            cases hf; rw [hd0, decodeKrmNetpolDirRulesAux_strict_nil hiR]; rfl
                          | some eArr =>
                            dsimp only at hf
                            cases heR : decodeKrmNetpolDirRulesAux .strict .egress 0 false (krmArrayToList eArr) with
                            | error _ => rw [heR] at hf; cases hf
                            | ok pe =>
                              rw [heR] at hf; rcases pe with ⟨_, _, d2⟩; dsimp only at hf
                              obtain ⟨_, hf⟩ := ite_bool_error_eq_ok hf
                              obtain ⟨_, hf⟩ := ite_bool_error_eq_ok hf
                              cases hf; rw [hd0, decodeKrmNetpolDirRulesAux_strict_nil hiR, decodeKrmNetpolDirRulesAux_strict_nil heR]; rfl
                unfold decodeKrmNetpolSpec at hns
                cases hx0 : checkExtraKrmFields .strict "spec" ["egress", "ingress", "podSelector", "policyTypes"] specObj with
                | error _ => rw [hx0] at hns; simp [bind, Except.bind] at hns
                | ok d0 =>
                  have hd0 := checkExtraKrmFields_strict_nil _ _ hx0
                  rw [hx0] at hns; simp only [bind, Except.bind] at hns
                  cases hps : specObj.get "podSelector" with
                  | none => rw [hps] at hns; simp at hns
                  | some psv =>
                    rw [hps] at hns
                    cases psv <;> try (simp at hns; done)
                    rename_i psf; cases psf <;> try (simp at hns; done)
                    dsimp only at hns
                    cases hpt : specObj.get "policyTypes" with
                    | none =>
                      rw [hpt] at hns; dsimp only at hns
                      cases hiA : specObj.get "ingress" with
                      | none =>
                        rw [hiA] at hns; dsimp only at hns
                        cases heA : specObj.get "egress" with
                        | none => rw [heA] at hns; simp at hns
                        | some ev =>
                          rw [heA] at hns; cases ev <;> try (simp at hns; done)
                          exact hfinish d0 true true none (some _) hd0 (by simpa only [bind, Except.bind, Option.isSome_some] using hns)
                      | some iv =>
                        rw [hiA] at hns; cases iv <;> try (simp at hns; done)
                        cases heA : specObj.get "egress" with
                        | none => rw [heA] at hns; simp at hns
                        | some ev =>
                          rw [heA] at hns; cases ev <;> try (simp at hns; done)
                          exact hfinish d0 true true (some _) (some _) hd0 (by simpa only [bind, Except.bind, Option.isSome_some] using hns)
                    | some ptv =>
                      rw [hpt] at hns; cases ptv <;> try (simp at hns; done)
                      rename_i ptArr; dsimp only at hns
                      cases hptd : decodeKrmPolicyTypes false false (krmArrayToList ptArr) with
                      | error _ => rw [hptd] at hns; simp at hns
                      | ok ppt =>
                        rw [hptd] at hns; rcases ppt with ⟨hasIng, hasEgr⟩; dsimp only at hns
                        cases hiA : specObj.get "ingress" with
                        | none =>
                          rw [hiA] at hns; dsimp only at hns
                          cases heA : specObj.get "egress" with
                          | none =>
                            rw [heA] at hns
                            exact hfinish d0 hasIng hasEgr none none hd0 (by simpa only [bind, Except.bind] using hns)
                          | some ev =>
                            rw [heA] at hns; cases ev <;> try (simp at hns; done)
                            exact hfinish d0 hasIng hasEgr none (some _) hd0 (by simpa only [bind, Except.bind] using hns)
                        | some iv =>
                          rw [hiA] at hns; cases iv <;> try (simp at hns; done)
                          cases heA : specObj.get "egress" with
                          | none =>
                            rw [heA] at hns
                            exact hfinish d0 hasIng hasEgr (some _) none hd0 (by simpa only [bind, Except.bind] using hns)
                          | some ev =>
                            rw [heA] at hns; cases ev <;> try (simp at hns; done)
                            exact hfinish d0 hasIng hasEgr (some _) (some _) hd0 (by simpa only [bind, Except.bind] using hns)
              have hmKind : (encodeEnvelopeMeta envMeta).get "kind" = some (.str "networkpolicy") := by
                unfold encodeEnvelopeMeta
                rw [hmkEq]; cases envMeta.generation <;> simp [Nayutar.Envelope.optField, Fields.get, kindGroup, kindName]
              refine ⟨by rw [hdMeta, hdTop, hdSpec]; rfl, ?_, ?_⟩
              · simp [hasUnitOwner, encodeEnvelope, Value.at, Fields.get, hmKind]
              · simp [hasLongWorkloadName, encodeEnvelope, Value.at, Fields.get, hmKind]


end Nayutar.K8sMap.Proof
