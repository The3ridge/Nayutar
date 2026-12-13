import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.LeafAtBase
import Nayutar.Proofs.K8sMap.DecodeKrmValidParts

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem insertKeyedKrm_nodup_fst {p : String × KrmValue} : ∀ {xs : List (String × KrmValue)},
    (xs.map Prod.fst).Nodup → p.1 ∉ xs.map Prod.fst →
    ((insertKeyedKrm p xs).map Prod.fst).Nodup
  | [], _, _ => List.pairwise_singleton _ _
  | x :: xs, hnd, hnot => by
    simp only [List.map_cons, List.nodup_cons, List.mem_cons, not_or] at hnd hnot
    simp only [insertKeyedKrm]
    split
    · exact List.nodup_cons.mpr ⟨by simp [hnot.1, hnot.2], List.nodup_cons.mpr hnd⟩
    · refine List.nodup_cons.mpr ⟨?_, insertKeyedKrm_nodup_fst hnd.2 hnot.2⟩
      intro hm
      rcases List.mem_map.mp hm with ⟨y, hy, hy1⟩
      rcases (mem_insertKeyedKrm p xs y).mp hy with rfl | hyx
      · exact hnot.1 hy1
      · exact hnd.1 (List.mem_map.mpr ⟨y, hyx, hy1⟩)

theorem sortKeyedKrm_nodup_fst : ∀ {xs : List (String × KrmValue)},
    (xs.map Prod.fst).Nodup → ((sortKeyedKrm xs).map Prod.fst).Nodup
  | [], _ => List.Pairwise.nil
  | p :: ps, hnd => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    refine insertKeyedKrm_nodup_fst (sortKeyedKrm_nodup_fst hnd.2) ?_
    intro hm
    rcases List.mem_map.mp hm with ⟨y, hy, hy1⟩
    exact hnd.1 (List.mem_map.mpr ⟨y, (mem_sortKeyedKrm ps y).mp hy, hy1⟩)

theorem lookupKV_eq_of_nodup {k v : String} : ∀ {xs : List (String × String)},
    (xs.map Prod.fst).Nodup → (k, v) ∈ xs → lookupKV k xs = some v
  | [], _, hm => nomatch hm
  | (k0, v0) :: rest, hnd, hm => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    simp only [lookupKV]
    rcases List.mem_cons.mp hm with heq | hmr
    · cases heq; simp
    · have hne : k0 ≠ k := fun h => hnd.1 (List.mem_map.mpr ⟨(k, v), hmr, h.symm⟩)
      simp only [beq_iff_eq, hne, ite_false]
      exact lookupKV_eq_of_nodup hnd.2 hmr

theorem krmArrayFindByKey_normKrmEnvArray (eName : String) : ∀ (items : KrmArray),
    krmArrayFindByKey "name" eName (normKrmEnvArray items) =
    (krmArrayFindByKey "name" eName items).map normKrmEnvElem
  | .nil => rfl
  | .cons v rest => by
    cases v with
    | obj eObj =>
      simp only [normKrmEnvArray, normKrmEnvElem]
      split
      · simp only [krmArrayFindByKey, insertKrmSorted_get_ne (by decide : "name" ≠ "value")]
        cases eObj.get "name" with
        | none => exact krmArrayFindByKey_normKrmEnvArray eName rest
        | some v__4 =>
          cases v__4 with
          | str s =>
            by_cases hs : s = eName
            · subst hs; simp [normKrmEnvElem, *]
            · simp [hs, krmArrayFindByKey_normKrmEnvArray eName rest]
          | _ => exact krmArrayFindByKey_normKrmEnvArray eName rest
      · simp only [krmArrayFindByKey]
        cases eObj.get "name" with
        | none => exact krmArrayFindByKey_normKrmEnvArray eName rest
        | some v__3 =>
          cases v__3 with
          | str s =>
            by_cases hs : s = eName
            · subst hs; simp [normKrmEnvElem, *]
            · simp [hs, krmArrayFindByKey_normKrmEnvArray eName rest]
          | _ => exact krmArrayFindByKey_normKrmEnvArray eName rest
    | null | bool _ | int _ | str _ | arr _ =>
      simp only [normKrmEnvArray, normKrmEnvElem, krmArrayFindByKey]
      exact krmArrayFindByKey_normKrmEnvArray eName rest

theorem decodeKrmEnvAux_find {mode : Mode} {pfx : String} {allowRefs : Bool} (eName : String) :
    ∀ {seen : List String} {items : KrmArray} {ep : List (String × String)} {er : List RefIR} {dr : List String},
    decodeKrmEnvAux mode pfx allowRefs seen (krmArrayToList items) = .ok (ep, er, dr) →
    (∀ r ∈ er, r.dataKey.isSome = true) ∧
    (krmArrayFindByKey "name" eName items = none →
      (∀ p ∈ ep, p.1 ≠ eName) ∧ (∀ r ∈ er, r.key ≠ eName)) ∧
    (∀ v, krmArrayFindByKey "name" eName items = some v →
      (pfx ++ "." ++ eName) ∈ dr ∨
      ∃ eObj, v = .obj eObj ∧ eObj.get "name" = some (.str eName) ∧
        (∀ k w, eObj.get k = some w → ["name", "value", "valueFrom"].contains k = false →
          (pfx ++ "." ++ eName ++ "." ++ k) ∈ dr) ∧
        ((∃ valStr, (eName, valStr) ∈ ep ∧ eObj.get "valueFrom" = none ∧
            (eObj.get "value" = some (.str valStr) ∨ (eObj.get "value" = none ∧ valStr = krmDefaultEnvVarValue))) ∨
         (∃ r dk vfObj refObj, r ∈ er ∧ r.key = eName ∧ r.dataKey = some dk ∧
            eObj.get "value" = none ∧ eObj.get "valueFrom" = some (.obj vfObj) ∧
            krmFieldsKeysOnly ["secretKeyRef", "configMapKeyRef"] vfObj = true ∧
            vfObj.get (refKeySubKey r.targetKind) = some (.obj refObj) ∧
            (∀ k2, k2 ≠ refKeySubKey r.targetKind → vfObj.get k2 = none) ∧
            refObj.get "name" = some (.str r.targetName) ∧
            refObj.get "key" = some (.str dk) ∧
            (∀ k3 w3, refObj.get k3 = some w3 → ["key", "name"].contains k3 = false →
              (pfx ++ "." ++ eName ++ ".valueFrom." ++ refKeySubKey r.targetKind ++ "." ++ k3) ∈ dr))))
  | _, .nil, ep, er, dr, h => by
    simp only [krmArrayToList, decodeKrmEnvAux, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl, rfl⟩
    exact ⟨fun _ hm => (nomatch hm), fun _ => ⟨fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩, fun _ hg => by cases hg⟩
  | seen, .cons it rest, ep, er, dr, h => by
    cases it with
    | obj eObj =>
      simp only [krmArrayToList, decodeKrmEnvAux, bind, Except.bind] at h
      cases hnm : eObj.get "name" with
      | none => rw [hnm] at h; cases h
      | some nv =>
        cases nv with
        | str name =>
          rw [hnm] at h; dsimp only at h; split at h; · cases h
          have hjd1 : ∀ (a k : String), a ≠ "" → joinDot a k = a ++ "." ++ k := fun a k hne => by
            unfold joinDot; simp [hne]
          have hnePfx : pfx ++ "." ++ name ≠ "" := by
            intro heq; have := congrArg String.toList heq; simp [String.toList_append] at this
          cases hv : eObj.get "value" with
          | some vv =>
            cases hvf : eObj.get "valueFrom" with
            | some _ => rw [hv, hvf] at h; cases h
            | none =>
              rw [hv, hvf] at h; dsimp only at h; split at h; · cases h
              cases vv with
              | str valStr =>
                dsimp only at h; split at h
                · cases mode with
                  | strict => cases h
                  | oracleProject =>
                    cases htl : decodeKrmEnvAux .oracleProject pfx allowRefs (name :: seen) (krmArrayToList rest) with
                    | error _ => rw [htl] at h; cases h
                    | ok t3 =>
                      rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                      obtain ⟨ihDk, ihN, ihS⟩ := decodeKrmEnvAux_find eName htl
                      simp only [krmArrayFindByKey, hnm]
                      by_cases hEq : name = eName
                      · subst hEq; simp only [beq_self_eq_true, ite_true]
                        exact ⟨ihDk, (fun h1 => by cases h1), fun _ _ => Or.inl List.mem_cons_self⟩
                      · simp only [beq_iff_eq, hEq, ite_false]
                        refine ⟨ihDk, ihN, fun v hv' => ?_⟩
                        rcases ihS v hv' with h1 | ⟨eo, h2, h3, h4, h5⟩
                        · exact Or.inl (List.mem_cons_of_mem _ h1)
                        · refine Or.inr ⟨eo, h2, h3, fun k w hg hn => List.mem_cons_of_mem _ (h4 k w hg hn), ?_⟩
                          rcases h5 with h5a | ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', hh⟩
                          · exact Or.inl h5a
                          · exact Or.inr ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', fun k3 w3 g3 n3 => List.mem_cons_of_mem _ (hh k3 w3 g3 n3)⟩
                · cases hx : checkExtraKrmFields mode (pfx ++ "." ++ name) ["name", "value", "valueFrom"] eObj with
                  | error _ => rw [hx] at h; cases h
                  | ok d0 =>
                    rw [hx] at h; dsimp only at h
                    cases htl : decodeKrmEnvAux mode pfx allowRefs (name :: seen) (krmArrayToList rest) with
                    | error _ => rw [htl] at h; cases h
                    | ok t3 =>
                      rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                      obtain ⟨ihDk, ihN, ihS⟩ := decodeKrmEnvAux_find eName htl
                      simp only [krmArrayFindByKey, hnm]
                      by_cases hEq : name = eName
                      · subst hEq; simp only [beq_self_eq_true, ite_true]
                        refine ⟨ihDk, (fun h1 => by cases h1), fun v hv' => ?_⟩
                        cases hv'
                        refine Or.inr ⟨eObj, rfl, hnm, fun k w hg hn => ?_,
                          Or.inl ⟨valStr, List.mem_cons_self, hvf, Or.inl hv⟩⟩
                        have hm := checkExtraKrmFields_mem hx hg hn
                        rw [hjd1 _ k hnePfx] at hm; exact List.mem_append_left _ hm
                      · simp only [beq_iff_eq, hEq, ite_false]
                        refine ⟨ihDk, (fun hn => ⟨fun p hp => Or.elim (List.mem_cons.mp hp) (fun heq => heq ▸ hEq) (fun hpt => (ihN hn).1 p hpt), (ihN hn).2⟩), fun v hv' => ?_⟩
                        rcases ihS v hv' with h1 | ⟨eo, h2, h3, h4, h5⟩
                        · exact Or.inl (List.mem_append_right _ h1)
                        · refine Or.inr ⟨eo, h2, h3, fun k w hg hn => List.mem_append_right _ (h4 k w hg hn), ?_⟩
                          rcases h5 with ⟨vs, hvs, ha, hb⟩ | ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', hh⟩
                          · exact Or.inl ⟨vs, List.mem_cons_of_mem _ hvs, ha, hb⟩
                          · exact Or.inr ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', fun k3 w3 g3 n3 => List.mem_append_right _ (hh k3 w3 g3 n3)⟩
              | null | bool _ | int _ | arr _ | obj _ => cases h
          | none =>
            cases hvf : eObj.get "valueFrom" with
            | none =>
              rw [hv, hvf] at h; dsimp only at h; split at h; · cases h
              have hnd : containsDollarParen krmDefaultEnvVarValue = false := rfl
              simp only [hnd, Bool.false_eq_true, ite_false] at h
              cases hx : checkExtraKrmFields mode (pfx ++ "." ++ name) ["name", "value", "valueFrom"] eObj with
              | error _ => rw [hx] at h; cases h
              | ok d0 =>
                rw [hx] at h; dsimp only at h
                cases htl : decodeKrmEnvAux mode pfx allowRefs (name :: seen) (krmArrayToList rest) with
                | error _ => rw [htl] at h; cases h
                | ok t3 =>
                  rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                  obtain ⟨ihDk, ihN, ihS⟩ := decodeKrmEnvAux_find eName htl
                  simp only [krmArrayFindByKey, hnm]
                  by_cases hEq : name = eName
                  · subst hEq; simp only [beq_self_eq_true, ite_true]
                    refine ⟨ihDk, (fun h1 => by cases h1), fun v hv' => ?_⟩
                    cases hv'
                    refine Or.inr ⟨eObj, rfl, hnm, fun k w hg hn => ?_,
                      Or.inl ⟨krmDefaultEnvVarValue, List.mem_cons_self, hvf, Or.inr ⟨hv, rfl⟩⟩⟩
                    have hm := checkExtraKrmFields_mem hx hg hn
                    rw [hjd1 _ k hnePfx] at hm; exact List.mem_append_left _ hm
                  · simp only [beq_iff_eq, hEq, ite_false]
                    refine ⟨ihDk, (fun hn => ⟨fun p hp => Or.elim (List.mem_cons.mp hp) (fun heq => heq ▸ hEq) (fun hpt => (ihN hn).1 p hpt), (ihN hn).2⟩), fun v hv' => ?_⟩
                    rcases ihS v hv' with h1 | ⟨eo, h2, h3, h4, h5⟩
                    · exact Or.inl (List.mem_append_right _ h1)
                    · refine Or.inr ⟨eo, h2, h3, fun k w hg hn => List.mem_append_right _ (h4 k w hg hn), ?_⟩
                      rcases h5 with ⟨vs, hvs, ha, hb⟩ | ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', hh⟩
                      · exact Or.inl ⟨vs, List.mem_cons_of_mem _ hvs, ha, hb⟩
                      · exact Or.inr ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', fun k3 w3 g3 n3 => List.mem_append_right _ (hh k3 w3 g3 n3)⟩
            | some vfv =>
              rw [hv, hvf] at h
              cases vfv with
              | obj vfObj =>
                dsimp only at h; split at h; · cases h
                cases hx : checkExtraKrmFields mode (pfx ++ "." ++ name) ["name", "value", "valueFrom"] eObj with
                | error _ => rw [hx] at h; cases h
                | ok d0 =>
                  rw [hx] at h; dsimp only at h
                  cases hallow : allowRefs with
                  | false =>
                    rw [hallow] at h; simp only [Bool.not_false, ite_true] at h
                    cases hmvf : validateKrmMultiValueFrom mode (pfx ++ "." ++ name ++ ".valueFrom") vfObj with
                    | error _ => rw [hmvf] at h; cases h
                    | ok _ =>
                      rw [hmvf] at h; dsimp only at h
                      cases mode with
                      | strict => cases h
                      | oracleProject =>
                        cases htl : decodeKrmEnvAux .oracleProject pfx false (name :: seen) (krmArrayToList rest) with
                        | error _ => rw [htl] at h; cases h
                        | ok t3 =>
                          rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                          obtain ⟨ihDk, ihN, ihS⟩ := decodeKrmEnvAux_find eName htl
                          simp only [krmArrayFindByKey, hnm]
                          by_cases hEq : name = eName
                          · subst hEq; simp only [beq_self_eq_true, ite_true]
                            exact ⟨ihDk, (fun h1 => by cases h1), fun _ _ => Or.inl List.mem_cons_self⟩
                          · simp only [beq_iff_eq, hEq, ite_false]
                            refine ⟨ihDk, ihN, fun v hv' => ?_⟩
                            rcases ihS v hv' with h1 | ⟨eo, h2, h3, h4, h5⟩
                            · exact Or.inl (List.mem_cons_of_mem _ h1)
                            · refine Or.inr ⟨eo, h2, h3, fun k w hg hn => List.mem_cons_of_mem _ (h4 k w hg hn), ?_⟩
                              rcases h5 with h5a | ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', hh⟩
                              · exact Or.inl h5a
                              · exact Or.inr ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', fun k3 w3 g3 n3 => List.mem_cons_of_mem _ (hh k3 w3 g3 n3)⟩
                  | true =>
                    rw [hallow] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
                    cases hvfD : decodeKrmValueFrom mode (pfx ++ "." ++ name ++ ".valueFrom") name vfObj with
                    | error _ => rw [hvfD] at h; cases h
                    | ok rp =>
                    rw [hvfD] at h; rcases rp with ⟨r0, d1⟩; dsimp only at h
                    cases htl : decodeKrmEnvAux mode pfx true (name :: seen) (krmArrayToList rest) with
                    | error _ => rw [htl] at h; cases h
                    | ok t3 =>
                      rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                      obtain ⟨ihDk, ihN, ihS⟩ := decodeKrmEnvAux_find eName htl
                      have hr0P : r0.key = name ∧ ∃ dk refObj, r0.dataKey = some dk ∧
                          krmFieldsKeysOnly ["secretKeyRef", "configMapKeyRef"] vfObj = true ∧
                          vfObj.get (refKeySubKey r0.targetKind) = some (.obj refObj) ∧
                          (∀ k2, k2 ≠ refKeySubKey r0.targetKind → vfObj.get k2 = none) ∧
                          refObj.get "name" = some (.str r0.targetName) ∧
                          refObj.get "key" = some (.str dk) ∧
                          (∀ k3 w3, refObj.get k3 = some w3 → ["key", "name"].contains k3 = false →
                            (pfx ++ "." ++ name ++ ".valueFrom." ++ refKeySubKey r0.targetKind ++ "." ++ k3) ∈ d1) := by
                        have hkrP : ∀ (tk : RefTargetKind) (refObj : KrmFields),
                            decodeKrmKeyRefObj mode (pfx ++ "." ++ name ++ ".valueFrom." ++ refKeySubKey tk) name tk refObj = .ok (r0, d1) →
                            r0.key = name ∧ r0.targetKind = tk ∧ ∃ dk, r0.dataKey = some dk ∧
                              refObj.get "name" = some (.str r0.targetName) ∧ refObj.get "key" = some (.str dk) ∧
                              (∀ k3 w3, refObj.get k3 = some w3 → ["key", "name"].contains k3 = false →
                                (pfx ++ "." ++ name ++ ".valueFrom." ++ refKeySubKey tk ++ "." ++ k3) ∈ d1) := by
                          intro tk refObj hkr
                          unfold decodeKrmKeyRefObj at hkr; split at hkr; · cases hkr
                          simp only [bind, Except.bind] at hkr
                          cases hxk : checkExtraKrmFields mode (pfx ++ "." ++ name ++ ".valueFrom." ++ refKeySubKey tk) ["key", "name"] refObj with
                          | error _ => rw [hxk] at hkr; cases hkr
                          | ok dk0 =>
                            rw [hxk] at hkr; dsimp only at hkr
                            cases hn' : refObj.get "name" with
                            | none => rw [hn'] at hkr; cases hkr
                            | some vn__ =>
                              cases vn__ with
                              | str n' =>
                                cases hk' : refObj.get "key" with
                                | none => rw [hn', hk'] at hkr; cases hkr
                                | some vk__ =>
                                  cases vk__ with
                                  | str k' =>
                                    rw [hn', hk'] at hkr; dsimp only at hkr
                                    split at hkr; · cases hkr
                                    split at hkr; · cases hkr
                                    cases hp_ : Nayutar.Refs.parse [tk.qkind, n', "spec", "data", k'] with
                                    | none => rw [hp_] at hkr; cases hkr
                                    | some p_ =>
                                    rw [hp_] at hkr; dsimp only at hkr
                                    split at hkr <;> try (cases hkr; done)
                                    cases hkr
                                    refine ⟨rfl, rfl, k', rfl, rfl, rfl, fun k3 w3 g3 n3 => ?_⟩
                                    have hm := checkExtraKrmFields_mem hxk g3 n3
                                    rw [hjd1 _ k3 (by intro heq; have := congrArg String.toList heq; simp [String.toList_append] at this)] at hm
                                    exact hm
                                  | _ => rw [hn', hk'] at hkr; cases hkr
                              | _ => rw [hn'] at hkr; cases hkr
                        have hkoNone : ∀ {fs : KrmFields} {al : List String} {q : String},
                            krmFieldsKeysOnly al fs = true → al.contains q = false → fs.get q = none :=
                          fun hko hna => krmFieldsKeysOnly_get_none hna hko
                        unfold decodeKrmValueFrom at hvfD; split at hvfD; · cases hvfD
                        rename_i hko
                        have hko' : krmFieldsKeysOnly ["secretKeyRef", "configMapKeyRef"] vfObj = true := by simpa using hko
                        cases hs1 : vfObj.get "secretKeyRef" with
                        | some sv1 =>
                          cases hs2 : vfObj.get "configMapKeyRef" with
                          | some _ => rw [hs1, hs2] at hvfD; cases sv1 <;> ((try dsimp only at hvfD); cases hvfD)
                          | none =>
                            rw [hs1, hs2] at hvfD
                            cases sv1 with
                            | obj refObj =>
                              dsimp only at hvfD
                              rw [show pfx ++ "." ++ name ++ ".valueFrom" ++ ".secretKeyRef" =
                                  pfx ++ "." ++ name ++ ".valueFrom." ++ refKeySubKey .secret by
                                simp only [refKeySubKey, String.append_assoc]; rfl] at hvfD
                              obtain ⟨ha, hb, dk, hc, hd, he, hf⟩ := hkrP .secret refObj hvfD
                              refine ⟨ha, dk, refObj, hc, hko', by rw [hb]; exact hs1, fun k2 hk2 => ?_, hd, he, by rw [hb]; exact hf⟩
                              rw [hb] at hk2; by_cases h2 : k2 = "configMapKeyRef"
                              · subst h2; exact hs2
                              · exact hkoNone hko' (by simp [refKeySubKey] at hk2 ⊢; exact ⟨hk2, h2⟩)
                            | null | bool _ | int _ | str _ | arr _ => dsimp only at hvfD; cases hvfD
                        | none =>
                          cases hs2 : vfObj.get "configMapKeyRef" with
                          | none => rw [hs1, hs2] at hvfD; dsimp only at hvfD; cases hvfD
                          | some sv2 =>
                            rw [hs1, hs2] at hvfD
                            cases sv2 with
                            | obj refObj =>
                              dsimp only at hvfD
                              rw [show pfx ++ "." ++ name ++ ".valueFrom" ++ ".configMapKeyRef" =
                                  pfx ++ "." ++ name ++ ".valueFrom." ++ refKeySubKey .configmap by
                                simp only [refKeySubKey, String.append_assoc]; rfl] at hvfD
                              obtain ⟨ha, hb, dk, hc, hd, he, hf⟩ := hkrP .configmap refObj hvfD
                              refine ⟨ha, dk, refObj, hc, hko', by rw [hb]; exact hs2, fun k2 hk2 => ?_, hd, he, by rw [hb]; exact hf⟩
                              rw [hb] at hk2; by_cases h2 : k2 = "secretKeyRef"
                              · subst h2; exact hs1
                              · exact hkoNone hko' (by simp [refKeySubKey] at hk2 ⊢; exact ⟨h2, hk2⟩)
                            | null | bool _ | int _ | str _ | arr _ => dsimp only at hvfD; cases hvfD
                      obtain ⟨hr0k, dk0, refObj, hr0dk, hko', hvfG, hvfN, hroN, hroK, hroExt⟩ := hr0P
                      have hallDk : ∀ r ∈ r0 :: er', r.dataKey.isSome = true := fun r hr =>
                        Or.elim (List.mem_cons.mp hr) (fun heq => by rw [heq, hr0dk]; rfl) (fun hrt => ihDk r hrt)
                      simp only [krmArrayFindByKey, hnm]
                      by_cases hEq : name = eName
                      · subst hEq; simp only [beq_self_eq_true, ite_true]
                        refine ⟨hallDk, (fun h1 => by cases h1), fun v hv' => ?_⟩
                        cases hv'
                        refine Or.inr ⟨eObj, rfl, hnm, fun k w hg hn => ?_,
                          Or.inr ⟨r0, dk0, vfObj, refObj, List.mem_cons_self, hr0k, hr0dk, hv, hvf, hko', hvfG, hvfN, hroN, hroK,
                            fun k3 w3 g3 n3 => List.mem_append_left _ (List.mem_append_right _ (hroExt k3 w3 g3 n3))⟩⟩
                        have hm := checkExtraKrmFields_mem hx hg hn
                        rw [hjd1 _ k hnePfx] at hm; exact List.mem_append_left _ (List.mem_append_left _ hm)
                      · simp only [beq_iff_eq, hEq, ite_false]
                        refine ⟨hallDk, (fun hn => ⟨(ihN hn).1, fun r hr => Or.elim (List.mem_cons.mp hr) (fun heq => by rw [heq, hr0k]; exact hEq) (fun hrt => (ihN hn).2 r hrt)⟩), fun v hv' => ?_⟩
                        rcases ihS v hv' with h1 | ⟨eo, h2, h3, h4, h5⟩
                        · exact Or.inl (List.mem_append_right _ h1)
                        · refine Or.inr ⟨eo, h2, h3, fun k w hg hn => List.mem_append_right _ (h4 k w hg hn), ?_⟩
                          rcases h5 with h5a | ⟨r, dk, vfo, ro, hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', hh⟩
                          · exact Or.inl h5a
                          · exact Or.inr ⟨r, dk, vfo, ro, List.mem_cons_of_mem _ hr, hrk, hrdk, ha, hb, hc, hd, he, hf, hg', fun k3 w3 g3 n3 => List.mem_append_right _ (hh k3 w3 g3 n3)⟩
              | null | bool _ | int _ | str _ | arr _ => cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [krmArrayToList, decodeKrmEnvAux] at h

theorem decodeKrmEnvFromAux_find {mode : Mode} {pfx : String} (pfxKey : String) :
    ∀ {seen : List String} {items : KrmArray} {rs : List RefIR} {dr : List String},
    decodeKrmEnvFromAux mode pfx seen (krmArrayToList items) = .ok (rs, dr) →
    (∀ r ∈ rs, r.dataKey = none) ∧
    (krmArrayFindByKey "prefix" pfxKey items = none → ∀ r ∈ rs, r.key ≠ pfxKey) ∧
    (∀ v, krmArrayFindByKey "prefix" pfxKey items = some v →
      ∃ eObj r refObj, v = .obj eObj ∧ r ∈ rs ∧ r.key = pfxKey ∧ r.dataKey = none ∧
        eObj.get "prefix" = some (.str pfxKey) ∧
        eObj.get (match r.targetKind with | .secret => "secretRef" | .configmap => "configMapRef") = some (.obj refObj) ∧
        (∀ k2, k2 ≠ "prefix" → k2 ≠ (match r.targetKind with | .secret => "secretRef" | .configmap => "configMapRef") → eObj.get k2 = none) ∧
        refObj.get "name" = some (.str r.targetName) ∧
        (∀ k3 w3, refObj.get k3 = some w3 → k3 ≠ "name" →
          (pfx ++ "." ++ pfxKey ++ "." ++ (match r.targetKind with | .secret => "secretRef" | .configmap => "configMapRef") ++ "." ++ k3) ∈ dr))
  | _, .nil, rs, dr, h => by
    simp only [krmArrayToList, decodeKrmEnvFromAux, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    exact ⟨fun _ hm => (nomatch hm), fun _ _ hm => (nomatch hm), fun _ hg => by cases hg⟩
  | seen, .cons it rest, rs, dr, h => by
    cases it with
    | obj eObj =>
      simp only [krmArrayToList, decodeKrmEnvFromAux] at h; split at h; · cases h
      rename_i hko; have hko' : krmFieldsKeysOnly ["prefix", "secretRef", "configMapRef"] eObj = true := by simpa using hko
      simp only [bind, Except.bind] at h
      cases hp : eObj.get "prefix" with
      | none => rw [hp] at h; cases h
      | some pv =>
        cases pv with
        | str key =>
          rw [hp] at h; dsimp only at h; split at h <;> try (cases h; done)
          split at h; · cases h
          have hkoNone : ∀ {q : String}, ["prefix", "secretRef", "configMapRef"].contains q = false → eObj.get q = none :=
            fun hna => krmFieldsKeysOnly_get_none hna hko'
          have horP : ∀ (tk : RefTargetKind) (sub : String) (refObj : KrmFields) (r0 : RefIR) (d0 : List String),
              decodeKrmObjRef mode (pfx ++ "." ++ key ++ "." ++ sub) key tk refObj = .ok (r0, d0) →
              r0.key = key ∧ r0.targetKind = tk ∧ r0.dataKey = none ∧ refObj.get "name" = some (.str r0.targetName) ∧
              (∀ k3 w3, refObj.get k3 = some w3 → k3 ≠ "name" → (pfx ++ "." ++ key ++ "." ++ sub ++ "." ++ k3) ∈ d0) := by
            intro tk sub refObj r0 d0 hor
            unfold decodeKrmObjRef at hor; split at hor; · cases hor
            simp only [bind, Except.bind] at hor
            cases hxk : checkExtraKrmFields mode (pfx ++ "." ++ key ++ "." ++ sub) ["name"] refObj with
            | error _ => rw [hxk] at hor; cases hor
            | ok dk0 =>
              rw [hxk] at hor; dsimp only at hor
              cases hn' : refObj.get "name" with
              | none => rw [hn'] at hor; cases hor
              | some vn__ =>
                cases vn__ with
                | str n' =>
                  rw [hn'] at hor; dsimp only at hor; split at hor; · cases hor
                  cases hp_ : Nayutar.Refs.parse [tk.qkind, n'] with
                  | none => rw [hp_] at hor; cases hor
                  | some p_ =>
                  rw [hp_] at hor; dsimp only at hor; split at hor <;> try (cases hor; done)
                  cases hor
                  refine ⟨rfl, rfl, rfl, rfl, fun k3 w3 g3 hne3 => ?_⟩
                  have hm := checkExtraKrmFields_mem hxk g3 (by simp [hne3])
                  have hneS : pfx ++ "." ++ key ++ "." ++ sub ≠ "" := by
                    intro heq; have := congrArg String.toList heq; simp [String.toList_append] at this
                  unfold joinDot at hm; simp [hneS] at hm; exact hm
                | _ => rw [hn'] at hor; cases hor
          cases hs1 : eObj.get "secretRef" with
          | some sv1 =>
            cases hs2 : eObj.get "configMapRef" with
            | some _ => rw [hs1, hs2] at h; cases sv1 <;> ((try dsimp only at h); cases h)
            | none =>
              rw [hs1, hs2] at h
              cases sv1 with
              | obj refObj =>
                dsimp only at h
                cases hobj : decodeKrmObjRef mode (pfx ++ "." ++ key ++ ".secretRef") key .secret refObj with
                | error _ => rw [hobj] at h; cases h
                | ok rp =>
                  rw [hobj] at h; rcases rp with ⟨r0, d0⟩; dsimp only at h
                  cases htl : decodeKrmEnvFromAux mode pfx (key :: seen) (krmArrayToList rest) with
                  | error _ => rw [htl] at h; cases h
                  | ok t2 =>
                    rw [htl] at h; rcases t2 with ⟨tl, dtl⟩; cases h
                    obtain ⟨ihDk, ihN, ihS⟩ := decodeKrmEnvFromAux_find pfxKey htl
                    rw [show pfx ++ "." ++ key ++ ".secretRef" = pfx ++ "." ++ key ++ "." ++ "secretRef" by
                      simp only [String.append_assoc]; rfl] at hobj
                    obtain ⟨hrk, hrtk, hrdk, hron, hroext⟩ := horP .secret "secretRef" refObj r0 d0 hobj
                    have hallDk : ∀ r ∈ r0 :: tl, r.dataKey = none := fun r hr =>
                      Or.elim (List.mem_cons.mp hr) (fun heq => heq ▸ hrdk) (fun hrt => ihDk r hrt)
                    simp only [krmArrayFindByKey, hp]
                    by_cases hEq : key = pfxKey
                    · subst hEq; simp only [beq_self_eq_true, ite_true]
                      refine ⟨hallDk, (fun h1 => by cases h1), fun v hv' => ?_⟩
                      cases hv'
                      refine ⟨eObj, r0, refObj, rfl, List.mem_cons_self, hrk, hrdk, hp, by rw [hrtk]; exact hs1, fun k2 h2a h2b => ?_, hron, ?_⟩
                      · rw [hrtk] at h2b
                        by_cases hcm : k2 = "configMapRef"
                        · subst hcm; exact hs2
                        · exact hkoNone (by simp [h2a, h2b, hcm])
                      · intro k3 w3 g3 hne3; rw [hrtk]; exact List.mem_append_left _ (hroext k3 w3 g3 hne3)
                    · simp only [beq_iff_eq, hEq, ite_false]
                      refine ⟨hallDk, (fun hn r hr => Or.elim (List.mem_cons.mp hr) (fun heq => by rw [heq, hrk]; exact hEq) (fun hrt => ihN hn r hrt)), fun v hv' => ?_⟩
                      obtain ⟨eo, r, ro, ha, hb, hc, hd, he, hf, hg, hh, hi⟩ := ihS v hv'
                      exact ⟨eo, r, ro, ha, List.mem_cons_of_mem _ hb, hc, hd, he, hf, hg, hh, fun k3 w3 g3 n3 => List.mem_append_right _ (hi k3 w3 g3 n3)⟩
              | null | bool _ | int _ | str _ | arr _ => dsimp only at h; cases h
          | none =>
            cases hs2 : eObj.get "configMapRef" with
            | none => rw [hs1, hs2] at h; dsimp only at h; cases h
            | some sv2 =>
              rw [hs1, hs2] at h
              cases sv2 with
              | obj refObj =>
                dsimp only at h
                cases hobj : decodeKrmObjRef mode (pfx ++ "." ++ key ++ ".configMapRef") key .configmap refObj with
                | error _ => rw [hobj] at h; cases h
                | ok rp =>
                  rw [hobj] at h; rcases rp with ⟨r0, d0⟩; dsimp only at h
                  cases htl : decodeKrmEnvFromAux mode pfx (key :: seen) (krmArrayToList rest) with
                  | error _ => rw [htl] at h; cases h
                  | ok t2 =>
                    rw [htl] at h; rcases t2 with ⟨tl, dtl⟩; cases h
                    obtain ⟨ihDk, ihN, ihS⟩ := decodeKrmEnvFromAux_find pfxKey htl
                    rw [show pfx ++ "." ++ key ++ ".configMapRef" = pfx ++ "." ++ key ++ "." ++ "configMapRef" by
                      simp only [String.append_assoc]; rfl] at hobj
                    obtain ⟨hrk, hrtk, hrdk, hron, hroext⟩ := horP .configmap "configMapRef" refObj r0 d0 hobj
                    have hallDk : ∀ r ∈ r0 :: tl, r.dataKey = none := fun r hr =>
                      Or.elim (List.mem_cons.mp hr) (fun heq => heq ▸ hrdk) (fun hrt => ihDk r hrt)
                    simp only [krmArrayFindByKey, hp]
                    by_cases hEq : key = pfxKey
                    · subst hEq; simp only [beq_self_eq_true, ite_true]
                      refine ⟨hallDk, (fun h1 => by cases h1), fun v hv' => ?_⟩
                      cases hv'
                      refine ⟨eObj, r0, refObj, rfl, List.mem_cons_self, hrk, hrdk, hp, by rw [hrtk]; exact hs2, fun k2 h2a h2b => ?_, hron, ?_⟩
                      · rw [hrtk] at h2b
                        by_cases hsr : k2 = "secretRef"
                        · subst hsr; exact hs1
                        · exact hkoNone (by simp [h2a, h2b, hsr])
                      · intro k3 w3 g3 hne3; rw [hrtk]; exact List.mem_append_left _ (hroext k3 w3 g3 hne3)
                    · simp only [beq_iff_eq, hEq, ite_false]
                      refine ⟨hallDk, (fun hn r hr => Or.elim (List.mem_cons.mp hr) (fun heq => by rw [heq, hrk]; exact hEq) (fun hrt => ihN hn r hrt)), fun v hv' => ?_⟩
                      obtain ⟨eo, r, ro, ha, hb, hc, hd, he, hf, hg, hh, hi⟩ := ihS v hv'
                      exact ⟨eo, r, ro, ha, List.mem_cons_of_mem _ hb, hc, hd, he, hf, hg, hh, fun k3 w3 g3 n3 => List.mem_append_right _ (hi k3 w3 g3 n3)⟩
              | null | bool _ | int _ | str _ | arr _ => dsimp only at h; cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [hp] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [krmArrayToList, decodeKrmEnvFromAux] at h

theorem decodeKrmVolumesAux_find {mode : Mode} {pfx : String} (vName : String) :
    ∀ {seen : List String} {items : KrmArray} {dvs dr : List String},
    decodeKrmVolumesAux mode pfx seen (krmArrayToList items) = .ok (dvs, dr) →
    ∀ v, krmArrayFindByKey "name" vName items = some v → (pfx ++ ".volumes." ++ vName) ∈ dr
  | _, .nil, dvs, dr, _, _, hg => by cases hg
  | seen, .cons it rest, dvs, dr, h, v, hg => by
    cases it with
    | obj vObj =>
      simp only [krmArrayToList, decodeKrmVolumesAux, bind, Except.bind] at h
      cases hnm : vObj.get "name" with
      | none => rw [hnm] at h; cases h
      | some nv =>
        cases nv with
        | str vn =>
          rw [hnm] at h; dsimp only at h; split at h <;> try (cases h; done)
          split at h; · cases h
          have hStep : (match mode with
              | .strict => Except.error Error.unsupportedFeature
              | .oracleProject => do
                let (dvs', dr') ← decodeKrmVolumesAux mode pfx (vn :: seen) (krmArrayToList rest)
                .ok (vn :: dvs', (pfx ++ ".volumes." ++ vn) :: dr')) = .ok (dvs, dr) →
              (pfx ++ ".volumes." ++ vName) ∈ dr := by
            intro hm
            cases mode with
            | strict => cases hm
            | oracleProject =>
              simp only [bind, Except.bind] at hm
              cases htl : decodeKrmVolumesAux .oracleProject pfx (vn :: seen) (krmArrayToList rest) with
              | error _ => rw [htl] at hm; cases hm
              | ok t2 =>
                rw [htl] at hm; rcases t2 with ⟨dvs', dr'⟩; cases hm
                simp only [krmArrayFindByKey, hnm] at hg
                by_cases hEq : vn = vName
                · subst hEq; exact List.mem_cons_self
                · simp only [beq_iff_eq, hEq, ite_false] at hg
                  exact List.mem_cons_of_mem _ (decodeKrmVolumesAux_find vName htl v hg)
          cases hhp : vObj.get "hostPath" with
          | none => rw [hhp] at h; exact hStep h
          | some hpv =>
            rw [hhp] at h
            cases hpv with
            | obj hpObj =>
              dsimp only at h
              cases hpa : hpObj.get "path" with
              | none => rw [hpa] at h; cases h
              | some pav =>
                rw [hpa] at h
                cases pav with
                | str pStr =>
                  dsimp only at h; split at h; · cases h
                  exact hStep h
                | null | bool _ | int _ | arr _ | obj _ => cases h
            | null | bool _ | int _ | str _ | arr _ => dsimp only at h; cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [krmArrayToList, decodeKrmVolumesAux] at h

theorem decodeKrmVolumeMountsAux_find {mode : Mode} {pfx : String}
    {dvs : List String} (mName : String) :
    ∀ {items : KrmArray} {dr : List String},
    decodeKrmVolumeMountsAux mode pfx dvs (krmArrayToList items) = .ok dr →
    ∀ v, krmArrayFindByKey "name" mName items = some v → (pfx ++ "." ++ mName) ∈ dr
  | .nil, dr, _, _, hg => by cases hg
  | .cons it rest, dr, h, v, hg => by
    cases it with
    | obj mObj =>
      simp only [krmArrayToList, decodeKrmVolumeMountsAux, bind, Except.bind] at h
      cases hnm : mObj.get "name" with
      | none => rw [hnm] at h; cases h
      | some nv =>
        cases nv with
        | str mn =>
          rw [hnm] at h; dsimp only at h; split at h <;> try (cases h; done)
          split at h
          · cases htl : decodeKrmVolumeMountsAux mode pfx dvs (krmArrayToList rest) with
            | error _ => rw [htl] at h; cases h
            | ok dr' =>
              rw [htl] at h; cases h
              simp only [krmArrayFindByKey, hnm] at hg
              by_cases hEq : mn = mName
              · subst hEq; exact List.mem_cons_self
              · simp only [beq_iff_eq, hEq, ite_false] at hg
                exact List.mem_cons_of_mem _ (decodeKrmVolumeMountsAux_find mName htl v hg)
          · cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [krmArrayToList, decodeKrmVolumeMountsAux] at h

theorem decodeKrmContainers_getIdx {mode : Mode} {pfx : String} {allowRefs : Bool}
    {droppedVols : List String} :
    ∀ {seen : List String} {idx : Nat} {items : KrmArray}
      {parsed : List (String × KrmFields)} {cs : List ContainerSpecIR}
      {rl : List RefIR} {dr : List String} (ci : Nat),
    krmArrSorted items →
    parseKrmContainersPass1 seen (krmArrayToList items) = .ok parsed →
    decodeKrmContainersLoop mode pfx allowRefs droppedVols idx parsed = .ok (cs, rl, dr) →
    (krmArrayGetIdx (normKrmContainersArray items) ci = none ∧
      ∀ (cRefs : List RefIR), krmArrayGetIdx (listToKrmArray (cs.map (fun c => KrmValue.obj (encodeKrmContainer c cRefs)))) ci = none) ∨
    (∃ cName cObj c cRl cDr,
      krmArrayGetIdx (normKrmContainersArray items) ci = some (.obj (normKrmContainer cObj)) ∧
      (∀ (cRefs : List RefIR), krmArrayGetIdx (listToKrmArray (cs.map (fun c => KrmValue.obj (encodeKrmContainer c cRefs)))) ci = some (.obj (encodeKrmContainer c cRefs))) ∧
      krmTreeSorted (.obj cObj) ∧
      Nayutar.Netpol.isValidTenantName cName = true ∧
      cObj.get "name" = some (.str cName) ∧
      decodeKrmContainer mode (pfx ++ ".containers[" ++ natToDecStr (idx + ci) ++ "]") cName cObj allowRefs droppedVols = .ok (c, cRl, cDr) ∧
      (∀ d ∈ cDr, d ∈ dr) ∧
      (allowRefs = true → ci = 0 → cRl = rl))
  | _, _, .nil, parsed, cs, rl, dr, ci, _, hp1, hlp => by
    simp only [krmArrayToList, parseKrmContainersPass1, Except.ok.injEq] at hp1; subst hp1
    simp only [decodeKrmContainersLoop, Except.ok.injEq, Prod.mk.injEq] at hlp
    rcases hlp with ⟨rfl, rfl, rfl⟩
    exact Or.inl ⟨by cases ci <;> rfl, fun _ => by cases ci <;> rfl⟩
  | seen, idx, .cons it rest, parsed, cs, rl, dr, ci, hsA, hp1, hlp => by
    cases it with
    | obj cObj =>
      simp only [krmArrayToList, parseKrmContainersPass1, bind, Except.bind] at hp1
      cases hnm : cObj.get "name" with
      | none => rw [hnm] at hp1; cases hp1
      | some nv =>
        cases nv with
        | str cn =>
          rw [hnm] at hp1; dsimp only at hp1
          cases hvn : Nayutar.Netpol.isValidTenantName cn with
          | false => rw [hvn] at hp1; cases hp1
          | true =>
            rw [hvn] at hp1; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hp1
            split at hp1
            · cases hp1
            · cases hptl : parseKrmContainersPass1 (cn :: seen) (krmArrayToList rest) with
              | error _ => rw [hptl] at hp1; cases hp1
              | ok ptl =>
                rw [hptl] at hp1; cases hp1
                simp only [decodeKrmContainersLoop, bind, Except.bind] at hlp
                cases hc0 : decodeKrmContainer mode (pfx ++ ".containers[" ++ natToDecStr idx ++ "]") cn cObj allowRefs droppedVols with
                | error _ => rw [hc0] at hlp; cases hlp
                | ok cp0 =>
                  rw [hc0] at hlp; rcases cp0 with ⟨c0, rl0, dr0⟩; dsimp only at hlp
                  cases hltl : decodeKrmContainersLoop mode pfx allowRefs droppedVols (idx + 1) ptl with
                  | error _ => rw [hltl] at hlp; cases hlp
                  | ok cptl =>
                    rw [hltl] at hlp; rcases cptl with ⟨csTl, rlTl, drTl⟩; cases hlp
                    cases ci with
                    | zero =>
                      refine Or.inr ⟨cn, cObj, c0, rl0, dr0, rfl, fun _ => rfl, hsA.1, hvn, hnm,
                        by simpa using hc0, fun d hd => List.mem_append_left _ hd, fun har _ => by simp [har]⟩
                    | succ ci' =>
                      rcases decodeKrmContainers_getIdx ci' hsA.2 hptl hltl with ⟨hN1, hN2⟩ | ⟨cName, cObj', c', cRl, cDr, hG1, hG2, hT, hV, hN, hC, hSub, _⟩
                      · exact Or.inl ⟨hN1, hN2⟩
                      · refine Or.inr ⟨cName, cObj', c', cRl, cDr, hG1, hG2, hT, hV, hN, ?_,
                          fun d hd => List.mem_append_right _ (hSub d hd), fun _ h0 => nomatch h0⟩
                        have hEqIdx : idx + (ci' + 1) = idx + 1 + ci' := by omega
                        rw [hEqIdx]; exact hC
        | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at hp1; cases hp1
    | null | bool _ | int _ | str _ | arr _ => simp [krmArrayToList, parseKrmContainersPass1] at hp1

theorem parseKrmContainersPass1_treeSorted :
    ∀ {seen : List String} {items : KrmArray} {parsed : List (String × KrmFields)},
    krmArrSorted items →
    parseKrmContainersPass1 seen (krmArrayToList items) = .ok parsed →
    ∀ p ∈ parsed, krmTreeSorted (.obj p.2)
  | _, .nil, parsed, _, h => by
    simp only [krmArrayToList, parseKrmContainersPass1, Except.ok.injEq] at h; subst h
    exact fun _ hm => nomatch hm
  | seen, .cons it rest, parsed, hsA, h => by
    cases it with
    | obj cObj =>
      simp only [krmArrayToList, parseKrmContainersPass1, bind, Except.bind] at h
      cases hnm : cObj.get "name" with
      | none => rw [hnm] at h; cases h
      | some nv =>
        cases nv with
        | str cn =>
          rw [hnm] at h; dsimp only at h
          cases hvn : Nayutar.Netpol.isValidTenantName cn with
          | false => rw [hvn] at h; cases h
          | true =>
            rw [hvn] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
            split at h
            · cases h
            · cases hptl : parseKrmContainersPass1 (cn :: seen) (krmArrayToList rest) with
              | error _ => rw [hptl] at h; cases h
              | ok ptl =>
                rw [hptl] at h; cases h
                intro p hp
                rcases List.mem_cons.mp hp with rfl | hpt
                · exact hsA.1
                · exact parseKrmContainersPass1_treeSorted hsA.2 hptl p hpt
        | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [krmArrayToList, parseKrmContainersPass1] at h

set_option maxHeartbeats 800000 in
theorem leafAtAux_container {mode : Mode} {pPfx : List KrmPathSeg} {rf : List String} {pfx : String}
    {ci : Nat} {cName : String} {cObj : KrmFields} {allowRefs : Bool}
    {droppedVols : List String}
    {c : ContainerSpecIR} {rl : List RefIR} {dr dropped : List String}
    (hpCtx : (pPfx = [.field "spec"] ∧ rf = ["spec"] ∧ pfx = "spec") ∨
             (pPfx = [.field "spec", .field "template", .field "spec"] ∧ rf = ["spec", "template", "spec"] ∧ pfx = "spec.template.spec"))
    (hcObjS : krmTreeSorted (.obj cObj))
    (hng : cObj.get "name" = some (.str cName))
    (hvc : ValidContainerSpec c)
    (hrv : ValidRefs (c.env.map Prod.fst) rl)
    (hcont : decodeKrmContainer mode (pfx ++ ".containers[" ++ natToDecStr ci ++ "]") cName cObj allowRefs droppedVols = .ok (c, rl, dr))
    (hsub : ∀ d ∈ dr, d ∈ dropped) :
    ∀ restC, coveredBy dropped (pPfx ++ .field "containers" :: .idx ci :: restC) = false →
      leafAtAux ("containers" :: rf) (.obj (normKrmContainer cObj)) restC =
      leafAtAux ("containers" :: rf) (.obj (encodeKrmContainer c rl)) restC := by
  have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
      (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
  have hpPfxNe : pPfx ≠ [] := by rcases hpCtx with ⟨rfl, _, _⟩ | ⟨rfl, _, _⟩ <;> simp
  have hfmtPfx : formatLeafPath pPfx = pfx ∧ pfx ≠ "" := by
    rcases hpCtx with ⟨rfl, rfl, rfl⟩ | ⟨rfl, rfl, rfl⟩ <;>
      exact ⟨by simp [formatLeafPath, formatLeafPathAux], by decide⟩
  have hkaEnv : keyedArrayFieldFor ("env" :: "containers" :: rf) = some "name" := by
    rcases hpCtx with ⟨_, rfl, _⟩ | ⟨_, rfl, _⟩ <;> rfl
  have hkaEF : keyedArrayFieldFor ("envFrom" :: "containers" :: rf) = some "prefix" := by
    rcases hpCtx with ⟨_, rfl, _⟩ | ⟨_, rfl, _⟩ <;> rfl
  have hkaVM : keyedArrayFieldFor ("volumeMounts" :: "containers" :: rf) = some "name" := by
    rcases hpCtx with ⟨_, rfl, _⟩ | ⟨_, rfl, _⟩ <;> rfl
  have hcObjKD : cObj.keysDistinct = true := krmFieldsSorted_keysDistinct hcObjS.1
  let cPath := pfx ++ ".containers[" ++ natToDecStr ci ++ "]"
  have hfmtCi : formatLeafPath (pPfx ++ [.field "containers", .idx ci]) = cPath := by
    rw [formatLeafPath_append hpPfxNe, hfmtPfx.1]
    simp [cPath, formatLeafPathAux, String.append_assoc]
  unfold decodeKrmContainer at hcont; simp only [bind, Except.bind] at hcont
  cases hcd0 : checkExtraKrmFields mode cPath
      ["args", "command", "env", "envFrom", "image", "name", "volumeMounts", "workingDir"] cObj with
  | error _ => rw [hcd0] at hcont; cases hcont
  | ok cd0 =>
    rw [hcd0] at hcont; dsimp only at hcont
    cases himg : cObj.get "image" with
    | none => rw [himg] at hcont; cases hcont
    | some imgv =>
      rw [himg] at hcont
      cases imgv with
      | str image =>
        dsimp only at hcont; split at hcont; · cases hcont
        cases hcmd : decKrmOptStrList (cObj.get "command") with
        | error _ => rw [hcmd] at hcont; cases hcont
        | ok command =>
          rw [hcmd] at hcont; dsimp only at hcont
          cases harg : decKrmOptStrList (cObj.get "args") with
          | error _ => rw [harg] at hcont; cases hcont
          | ok args =>
            rw [harg] at hcont; dsimp only at hcont
            cases hwd : decKrmOptNonEmptyStr (cObj.get "workingDir") with
            | error _ => rw [hwd] at hcont; cases hcont
            | ok wd =>
              rw [hwd] at hcont; dsimp only at hcont
              cases henv : decKrmOptEnv mode (cPath ++ ".env") allowRefs (cObj.get "env") with
              | error _ => rw [henv] at hcont; cases hcont
              | ok ep3 =>
                rw [henv] at hcont; rcases ep3 with ⟨envPairs, envRefs, cd1⟩; dsimp only at hcont
                cases hef : decKrmOptEnvFrom mode (cPath ++ ".envFrom") allowRefs (envRefs.map RefIR.key) (cObj.get "envFrom") with
                | error _ => rw [hef] at hcont; cases hcont
                | ok ef2 =>
                  rw [hef] at hcont; rcases ef2 with ⟨fromRefs, cd2⟩; dsimp only at hcont
                  cases hvm : decKrmOptVolMounts mode (cPath ++ ".volumeMounts") droppedVols (cObj.get "volumeMounts") with
                  | error _ => rw [hvm] at hcont; cases hcont
                  | ok cd3 =>
                    rw [hvm] at hcont
                    simp only [Except.ok.injEq, Prod.mk.injEq] at hcont
                    rcases hcont with ⟨hcEq, hrlEq, hdEq⟩
                    rw [← hcEq] at hvc hrv
                    rw [← hrlEq] at hrv
                    rw [← hcEq, ← hrlEq]
                    rw [← hdEq] at hsub
                    have hsubC0 : ∀ d ∈ cd0, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                    have hsubC1 : ∀ d ∈ cd1, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                    have hsubC2 : ∀ d ∈ cd2, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                    have hsubC3 : ∀ d ∈ cd3, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                    let cF : ContainerSpecIR := { name := cName, image := image, command := command, args := args, env := sortKV envPairs, workingDir := wd }
                    let rlF := sortRefs (envRefs ++ fromRefs)
                    intro restC hnotCov
                    unfold normKrmContainer
                    dsimp +zetaHave only
                    let c1 := updateKrmField "env" (fun v => match v with | .arr xs => .arr (normKrmEnvArray xs) | x => x) cObj
                    have hcEq1 : ∀ (f1 : KrmValue → KrmValue),
                        (∀ v, f1 v = match v with | .arr xs => .arr (normKrmEnvArray xs) | x => x) →
                        updateKrmField "env" f1 cObj = c1 :=
                      fun f1 hf1 => by rw [show f1 = _ from funext hf1]
                    rw [hcEq1 _ (fun v => by cases v <;> rfl)]
                    have hc1KD : c1.keysDistinct = true := updateKrmField_keysDistinct _ _ hcObjKD
                    have hc2KD := stripKrmFieldWhen_keysDistinct "args" isEmptyKrm hc1KD
                    have hc3KD := stripKrmFieldWhen_keysDistinct "command" isEmptyKrm hc2KD
                    have hc4KD := stripKrmFieldWhen_keysDistinct "env" isEmptyKrm hc3KD
                    have hc5KD := stripKrmFieldWhen_keysDistinct "envFrom" isEmptyKrm hc4KD
                    rw [leafAtAux_stripKrmFieldWhen_isEmptyKrm _ "volumeMounts" hc5KD,
                      leafAtAux_stripKrmFieldWhen_isEmptyKrm _ "envFrom" hc4KD,
                      leafAtAux_stripKrmFieldWhen_isEmptyKrm _ "env" hc3KD,
                      leafAtAux_stripKrmFieldWhen_isEmptyKrm _ "command" hc2KD,
                      leafAtAux_stripKrmFieldWhen_isEmptyKrm _ "args" hc1KD]
                    cases restC with
                    | nil => rfl
                    | cons segF restF =>
                      cases segF with
                      | idx _ | keyed _ => rfl
                      | field ck =>
                        simp only [leafAtAux]
                        by_cases hck1 : ck = "args"
                        · subst hck1
                          have hca1 : c1.get "args" = cObj.get "args" := by
                            unfold c1; rw [updateKrmField_get_ne (by decide)]
                          have hca2 : (encodeKrmContainer cF rlF).get "args" =
                              if args.isEmpty then none else some (.arr (stringsToKrmArray args)) := by
                            unfold encodeKrmContainer; dsimp only; rw [hoptGet, ite_pos' rfl]
                            cases args.isEmpty with
                            | false => rfl
                            | true =>
                              simp only [ite_true]; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                              simp only [KrmFields.get, (by decide : "image" ≠ "args"), (by decide : "name" ≠ "args"), ite_false]
                              rw [hoptGet, ite_neg' (by decide)]; rfl
                          rw [hca1, hca2]
                          cases hg : cObj.get "args" with
                          | none => rw [hg] at harg; cases harg; rfl
                          | some av =>
                            rw [hg] at harg; cases av with
                            | arr aItems =>
                              have heqA := decodeKrmStringList_eq_arr harg
                              cases ha : args with
                              | nil => rw [ha] at heqA; rw [← heqA]; exact leafAtAux_isEmptyKrm_none _ (v := .arr .nil) rfl restF
                              | cons _ _ => rw [ha] at heqA; rw [← heqA]; simp
                            | null | bool _ | int _ | str _ | obj _ => cases harg
                        · by_cases hck2 : ck = "command"
                          · subst hck2
                            have hcc1 : c1.get "command" = cObj.get "command" := by
                              unfold c1; rw [updateKrmField_get_ne (by decide)]
                            have hcc2 : (encodeKrmContainer cF rlF).get "command" =
                                if command.isEmpty then none else some (.arr (stringsToKrmArray command)) := by
                              unfold encodeKrmContainer; dsimp only; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                              cases command.isEmpty with
                              | false => rfl
                              | true =>
                                simp only [ite_true]; rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                                simp only [KrmFields.get, (by decide : "image" ≠ "command"), (by decide : "name" ≠ "command"), ite_false]
                                rw [hoptGet, ite_neg' (by decide)]; rfl
                            rw [hcc1, hcc2]
                            cases hg : cObj.get "command" with
                            | none => rw [hg] at hcmd; cases hcmd; rfl
                            | some av =>
                              rw [hg] at hcmd; cases av with
                              | arr aItems =>
                                have heqC := decodeKrmStringList_eq_arr hcmd
                                cases ha : command with
                                | nil => rw [ha] at heqC; rw [← heqC]; exact leafAtAux_isEmptyKrm_none _ (v := .arr .nil) rfl restF
                                | cons _ _ => rw [ha] at heqC; rw [← heqC]; simp
                              | null | bool _ | int _ | str _ | obj _ => cases hcmd
                          · by_cases hck3 : ck = "image"
                            · subst hck3
                              have hci1 : c1.get "image" = some (.str image) := by
                                unfold c1; rw [updateKrmField_get_ne (by decide), himg]
                              have hci2 : (encodeKrmContainer cF rlF).get "image" = some (.str image) := by
                                unfold encodeKrmContainer; dsimp only
                                rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                                simp [KrmFields.get, cF]
                              rw [hci1, hci2]
                            · by_cases hck4 : ck = "name"
                              · subst hck4
                                have hcn1 : c1.get "name" = some (.str cName) := by
                                  unfold c1; rw [updateKrmField_get_ne (by decide), hng]
                                have hcn2 : (encodeKrmContainer cF rlF).get "name" = some (.str cName) :=
                                  encodeKrmContainer_get_name cF rlF
                                rw [hcn1, hcn2]
                              · by_cases hck5 : ck = "workingDir"
                                · subst hck5
                                  have hcw1 : c1.get "workingDir" = wd.map KrmValue.str := by
                                    unfold c1; rw [updateKrmField_get_ne (by decide)]
                                    unfold decKrmOptNonEmptyStr at hwd
                                    cases hg : cObj.get "workingDir" with
                                    | none => rw [hg] at hwd; cases hwd; rfl
                                    | some wv =>
                                      rw [hg] at hwd; cases wv with
                                      | str w => dsimp only at hwd; split at hwd <;> cases hwd; rfl
                                      | null | bool _ | int _ | arr _ | obj _ => cases hwd
                                  have hcw2 : (encodeKrmContainer cF rlF).get "workingDir" = wd.map KrmValue.str := by
                                    unfold encodeKrmContainer; dsimp only
                                    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                                    simp only [KrmFields.get, (by decide : "image" ≠ "workingDir"), (by decide : "name" ≠ "workingDir"), ite_false]
                                    rw [hoptGet, ite_pos' rfl]
                                    cases wd <;> rfl
                                  rw [hcw1, hcw2]
                                · by_cases hck6 : ck = "env"
                                  · subst hck6
                                    have hce1 : c1.get "env" = (cObj.get "env").map (fun v => match v with | .arr xs => .arr (normKrmEnvArray xs) | x => x) := by
                                      unfold c1; rw [updateKrmField_get_self]
                                    have hce2 : (encodeKrmContainer cF rlF).get "env" =
                                        if (envEntriesForContainer cF.env rlF).isEmpty then none
                                        else some (.arr (listToKrmArray (envEntriesForContainer cF.env rlF))) := by
                                      unfold encodeKrmContainer; dsimp only
                                      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                                      cases (envEntriesForContainer cF.env rlF).isEmpty with
                                      | false => rfl
                                      | true =>
                                        simp only [ite_true]; rw [hoptGet, ite_neg' (by decide)]
                                        simp only [KrmFields.get, (by decide : "image" ≠ "env"), (by decide : "name" ≠ "env"), ite_false]
                                        rw [hoptGet, ite_neg' (by decide)]; rfl
                                    rw [hce1, hce2]
                                    let allEnv := sortKeyedKrm (cF.env.map (fun (k, v) => (k, mkImmEnvKrm k v)) ++ rlF.filterMap envRefEntry)
                                    have hfromNone : ∀ r ∈ fromRefs, r.dataKey = none := by
                                      unfold decKrmOptEnvFrom at hef
                                      cases hg : cObj.get "envFrom" with
                                      | none => rw [hg] at hef; cases hef; exact fun _ hm => nomatch hm
                                      | some v =>
                                        rw [hg] at hef
                                        cases v with
                                        | arr items =>
                                          cases allowRefs with
                                          | true =>
                                            simp only [ite_true] at hef
                                            exact (decodeKrmEnvFromAux_find "" hef).1
                                          | false =>
                                            simp only [Bool.false_eq_true, ite_false, bind, Except.bind] at hef
                                            cases hv : validateKrmMultiEnvFromAux mode (cPath ++ ".envFrom") (krmArrayToList items) with
                                            | error _ => rw [hv] at hef; cases hef
                                            | ok _ =>
                                              rw [hv] at hef; dsimp only at hef
                                              split at hef
                                              · cases hef; exact fun _ hm => nomatch hm
                                              · cases mode <;> simp at hef; rcases hef with ⟨rfl, _⟩; exact fun _ hm => nomatch hm
                                        | null | bool _ | int _ | str _ | obj _ => cases hef
                                    have hdisjER : ∀ k, k ∈ (rlF.filterMap envRefEntry).map Prod.fst → k ∉ cF.env.map Prod.fst := by
                                      intro k hk hm
                                      rcases List.mem_map.mp hk with ⟨p, hp, rfl⟩
                                      rcases List.mem_filterMap.mp hp with ⟨r, hr, hrf⟩
                                      unfold envRefEntry at hrf
                                      cases hdk : r.dataKey with
                                      | none => rw [hdk] at hrf; cases hrf
                                      | some dk =>
                                        rw [hdk] at hrf; cases hrf
                                        have hvr := hrv.2 r hr
                                        have hv4 := hvr.2.2.2; rw [hdk] at hv4
                                        exact hv4.2.2 (by simpa [cF] using hm)
                                    have hndAllEnv : (allEnv.map Prod.fst).Nodup := by
                                      apply sortKeyedKrm_nodup_fst
                                      have heqM : (Prod.fst ∘ fun (p : String × String) => (p.1, mkImmEnvKrm p.1 p.2)) = Prod.fst := funext (fun _ => rfl)
                                      rw [List.map_append, List.map_map, heqM, List.nodup_append]
                                      have hndImm : (cF.env.map Prod.fst).Nodup := pairwise_strLt_nodup_key Prod.fst hvc.envSorted
                                      have hndRef : ((rlF.filterMap envRefEntry).map Prod.fst).Nodup := by
                                        have hsubNd : ∀ {xs : List RefIR}, (xs.map RefIR.key).Nodup → ((xs.filterMap envRefEntry).map Prod.fst).Nodup := by
                                          intro xs hxn; induction xs with
                                          | nil => exact List.Pairwise.nil
                                          | cons r rt ihr =>
                                            simp only [List.map_cons, List.nodup_cons] at hxn
                                            simp only [List.filterMap_cons]
                                            cases hdk : r.dataKey with
                                            | none => simp [envRefEntry, hdk, ihr hxn.2]
                                            | some dk =>
                                              simp only [envRefEntry, hdk, List.map_cons, List.nodup_cons]
                                              refine ⟨fun hm => ?_, ihr hxn.2⟩
                                              rcases List.mem_map.mp hm with ⟨p, hp, hp1⟩
                                              rcases List.mem_filterMap.mp hp with ⟨r', hr', hrf'⟩
                                              unfold envRefEntry at hrf'; cases hd' : r'.dataKey <;> rw [hd'] at hrf' <;> cases hrf'
                                              exact hxn.1 (List.mem_map.mpr ⟨r', hr', hp1⟩)
                                        exact hsubNd (pairwise_strLt_nodup_key RefIR.key hrv.1)
                                      exact ⟨hndImm, hndRef, fun a ha b hb heq => hdisjER b hb (heq ▸ ha)⟩
                                    have hallEnvObj : ∀ p ∈ allEnv, ∃ fs, p.2 = .obj fs ∧ fs.get "name" = some (.str p.1) := by
                                      intro p hp
                                      rcases List.mem_append.mp ((mem_sortKeyedKrm _ p).mp hp) with hi | href
                                      · rcases List.mem_map.mp hi with ⟨⟨k0, v0⟩, _, hpEq⟩; rw [← hpEq]; exact ⟨_, rfl, by simp [KrmFields.get]⟩
                                      · rcases List.mem_filterMap.mp href with ⟨r, _, hrf⟩
                                        unfold envRefEntry at hrf; cases hdk : r.dataKey <;> rw [hdk] at hrf <;> cases hrf
                                        exact ⟨_, rfl, by simp [KrmFields.get]⟩
                                    cases restF with
                                    | nil =>
                                      generalize cObj.get "env" = ge_ at henv ⊢
                                      cases ge_ with
                                      | none => cases (envEntriesForContainer cF.env rlF).isEmpty <;> rfl
                                      | some w => cases w <;> simp [decKrmOptEnv] at henv; cases (envEntriesForContainer cF.env rlF).isEmpty <;> rfl
                                    | cons segE restE =>
                                      cases segE with
                                      | field _ | idx _ =>
                                        generalize cObj.get "env" = ge_ at henv ⊢
                                        cases ge_ with
                                        | none => cases (envEntriesForContainer cF.env rlF).isEmpty <;> simp [leafAtAux, hkaEnv]
                                        | some w => cases w <;> simp [decKrmOptEnv] at henv; cases (envEntriesForContainer cF.env rlF).isEmpty <;> simp [leafAtAux, hkaEnv]
                                      | keyed eName =>
                                        cases heg : cObj.get "env" with
                                        | none =>
                                          rw [heg] at henv; cases henv
                                          have hallNil : envEntriesForContainer cF.env rlF = [] := by
                                            unfold envEntriesForContainer; simp only [cF, rlF, sortKV, List.map_nil, List.nil_append]
                                            have hfm : (sortRefs fromRefs).filterMap envRefEntry = [] := by
                                              apply List.filterMap_eq_nil_iff.mpr; intro r hr
                                              have hdk := hfromNone r ((mem_sortRefs fromRefs r).mp hr)
                                              simp [envRefEntry, hdk]
                                            simp [hfm, sortKeyedKrm]
                                          rw [hallNil]; rfl
                                        | some ev =>
                                          rw [heg] at henv; cases ev with
                                          | arr eItems =>
                                            obtain ⟨_, henvN, henvS⟩ := decodeKrmEnvAux_find eName henv
                                            simp only [Option.map_some, leafAtAux, hkaEnv, krmArrayFindByKey_normKrmEnvArray]
                                            cases hf : krmArrayFindByKey "name" eName eItems with
                                            | none =>
                                              have hnoneOut : krmArrayFindByKey "name" eName (listToKrmArray (envEntriesForContainer cF.env rlF)) = none := by
                                                unfold envEntriesForContainer
                                                apply krmArrayFindByKey_listToKrmArray_none "name" eName Prod.snd allEnv
                                                intro p hp
                                                obtain ⟨fs, hp2, hgN⟩ := hallEnvObj p hp
                                                refine ⟨fs, p.1, hp2, hgN, ?_⟩
                                                rcases List.mem_append.mp ((mem_sortKeyedKrm _ p).mp hp) with hi | href
                                                · rcases List.mem_map.mp hi with ⟨⟨k0, v0⟩, hk0, hpEq⟩
                                                  rw [← hpEq]; exact (henvN hf).1 (k0, v0) ((mem_sortKV envPairs _).mp hk0)
                                                · rcases List.mem_filterMap.mp href with ⟨r, hr, hrf⟩
                                                  unfold envRefEntry at hrf; cases hdk : r.dataKey <;> rw [hdk] at hrf <;> cases hrf
                                                  rcases List.mem_append.mp ((mem_sortRefs _ r).mp hr) with hre | hrf'
                                                  · exact (henvN hf).2 r hre
                                                  · rw [hfromNone r hrf'] at hdk; cases hdk
                                              cases (envEntriesForContainer cF.env rlF).isEmpty <;> simp [leafAtAux, hkaEnv, hnoneOut]
                                            | some we =>
                                              rcases henvS we hf with hdropE | ⟨eObj, rfl, heN, heExt, heBody⟩
                                              · exfalso
                                                have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "containers", .idx ci, .field "env", .keyed eName]) (p2 := restE)
                                                  (hsubC1 _ hdropE)
                                                  (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                  (by have hA : pPfx ++ [.field "containers", .idx ci, .field "env", .keyed eName] = (pPfx ++ [.field "containers", .idx ci]) ++ [.field "env", .keyed eName] := by simp
                                                      rw [hA, formatLeafPath_append (by simp), hfmtCi]; simp [cPath, formatLeafPathAux, String.append_assoc])
                                                rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                rw [hnotCov] at hcov; cases hcov
                                              · rcases heBody with ⟨valStr, hmemP, hvfN, hvEq⟩ | ⟨r, dk, vfObj, refObj, hrIn, hrK, hrDk, hvN, hvfS, _, hvfG, hvfO, hroN, hroK, hroExt⟩
                                                · have hpIn : (eName, mkImmEnvKrm eName valStr) ∈ allEnv :=
                                                    (mem_sortKeyedKrm _ _).mpr (List.mem_append_left _ (List.mem_map.mpr ⟨(eName, valStr), (mem_sortKV envPairs _).mpr hmemP, rfl⟩))
                                                  have hneEnv : (envEntriesForContainer cF.env rlF).isEmpty = false := by
                                                    unfold envEntriesForContainer; dsimp only; change (allEnv.map Prod.snd).isEmpty = false
                                                    cases h : allEnv with | nil => rw [h] at hpIn; cases hpIn | cons _ _ => rfl
                                                  have hfindOut : krmArrayFindByKey "name" eName (listToKrmArray (envEntriesForContainer cF.env rlF)) = some (mkImmEnvKrm eName valStr) :=
                                                    krmArrayFindByKey_listToKrmArray_some "name" eName Prod.fst Prod.snd hndAllEnv hallEnvObj hpIn rfl
                                                  simp only [Option.map_some, hneEnv, Bool.false_eq_true, ite_false, leafAtAux, hkaEnv, hfindOut]
                                                  cases restE with
                                                  | nil =>
                                                    unfold normKrmEnvElem; split <;> (split <;> rfl)
                                                  | cons se2 re2 =>
                                                    cases se2 with
                                                    | idx _ | keyed _ => unfold normKrmEnvElem; split <;> (split <;> rfl)
                                                    | field ek =>
                                                      have hnormGet : ∀ q, (match normKrmEnvElem (.obj eObj) with | .obj fs => fs.get q | _ => none) =
                                                          if q = "value" then some (.str valStr) else eObj.get q := by
                                                        intro q; unfold normKrmEnvElem
                                                        rcases hvEq with hvs | ⟨hvn, rfl⟩
                                                        · simp only [hvs, Option.isNone_some, Bool.false_and, Bool.false_eq_true, ite_false]
                                                          by_cases hq : q = "value"
                                                          · subst hq; simp [hvs]
                                                          · simp [hq]
                                                        · simp only [hvn, hvfN, Option.isNone_none, Bool.and_self, ite_true]
                                                          by_cases hq : q = "value"
                                                          · subst hq; simp [insertKrmSorted_get_self eObj hvn]
                                                          · simp [hq, insertKrmSorted_get_ne hq eObj]
                                                      have hlg : leafAtAux ("env" :: "containers" :: rf) (normKrmEnvElem (.obj eObj)) (.field ek :: re2) =
                                                          (match (if ek = "value" then some (.str valStr) else eObj.get ek) with | some w => leafAtAux (ek :: "env" :: "containers" :: rf) w re2 | none => none) := by
                                                        have h := hnormGet ek; unfold normKrmEnvElem at h ⊢
                                                        by_cases hcond : ((eObj.get "value").isNone && (eObj.get "valueFrom").isNone) = true
                                                        · simp only [hcond, ite_true, leafAtAux] at h ⊢; rw [h]; rfl
                                                        · simp only [hcond, Bool.false_eq_true, ite_false, leafAtAux] at h ⊢
                                                          by_cases hekv : ek = "value"
                                                          · simp only [hekv, ite_true] at h ⊢; rw [h]
                                                          · simp only [hekv, ite_false]; rfl
                                                      refine Eq.trans hlg ?_
                                                      by_cases hek1 : ek = "name"
                                                      · subst hek1; simp [heN, mkImmEnvKrm, leafAtAux, KrmFields.get]
                                                      · by_cases hek2 : ek = "value"
                                                        · subst hek2; simp [mkImmEnvKrm, leafAtAux, KrmFields.get]
                                                        · by_cases hek3 : ek = "valueFrom"
                                                          · subst hek3; simp [hvfN, mkImmEnvKrm, leafAtAux, KrmFields.get]
                                                          · simp [hek2, mkImmEnvKrm, leafAtAux, KrmFields.get, Ne.symm hek1, Ne.symm hek2]
                                                            cases hge : eObj.get ek with
                                                            | none => rfl
                                                            | some pv =>
                                                              exfalso
                                                              have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "containers", .idx ci, .field "env", .keyed eName, .field ek]) (p2 := re2)
                                                                (hsubC1 _ (heExt ek pv hge (by simp [hek1, hek2, hek3])))
                                                                (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                                (by have hA : pPfx ++ [.field "containers", .idx ci, .field "env", .keyed eName, .field ek] = (pPfx ++ [.field "containers", .idx ci]) ++ [.field "env", .keyed eName, .field ek] := by simp
                                                                    rw [hA, formatLeafPath_append (by simp), hfmtCi]; simp [cPath, formatLeafPathAux, String.append_assoc])
                                                              rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                              rw [hnotCov] at hcov; cases hcov
                                                · have hrInRl : r ∈ rlF := (mem_sortRefs _ r).mpr (List.mem_append_left _ hrIn)
                                                  have hpIn : (r.key, mkRefEnvKrm r dk) ∈ allEnv :=
                                                    (mem_sortKeyedKrm _ _).mpr (List.mem_append_right _ (List.mem_filterMap.mpr ⟨r, hrInRl, by simp [envRefEntry, hrDk]⟩))
                                                  have hneEnv : (envEntriesForContainer cF.env rlF).isEmpty = false := by
                                                    unfold envEntriesForContainer; dsimp only; change (allEnv.map Prod.snd).isEmpty = false
                                                    cases h : allEnv with | nil => rw [h] at hpIn; cases hpIn | cons _ _ => rfl
                                                  have hfindOut : krmArrayFindByKey "name" eName (listToKrmArray (envEntriesForContainer cF.env rlF)) = some (mkRefEnvKrm r dk) :=
                                                    krmArrayFindByKey_listToKrmArray_some "name" eName Prod.fst Prod.snd hndAllEnv hallEnvObj hpIn hrK
                                                  have hnormId : normKrmEnvElem (.obj eObj) = .obj eObj := by simp [normKrmEnvElem, hvfS]
                                                  simp only [Option.map_some, hnormId, hneEnv, Bool.false_eq_true, ite_false, leafAtAux, hkaEnv, hfindOut]
                                                  cases restE with
                                                  | nil => rfl
                                                  | cons se2 re2 =>
                                                    cases se2 with
                                                    | idx _ | keyed _ => rfl
                                                    | field ek =>
                                                      simp only [mkRefEnvKrm, leafAtAux]
                                                      by_cases hek1 : ek = "name"
                                                      · subst hek1; rw [heN, hrK]; simp [KrmFields.get]
                                                      · by_cases hek2 : ek = "value"
                                                        · subst hek2; rw [hvN]; simp [KrmFields.get]
                                                        · by_cases hek3 : ek = "valueFrom"
                                                          · subst hek3; rw [hvfS]; simp only [KrmFields.get, (by decide : "name" ≠ "valueFrom"), ite_false, ite_true]
                                                            cases re2 with
                                                            | nil => rfl
                                                            | cons se3 re3 =>
                                                              cases se3 with
                                                              | idx _ | keyed _ => rfl
                                                              | field vfk =>
                                                                simp only [leafAtAux]
                                                                by_cases hvfk : vfk = refKeySubKey r.targetKind
                                                                · subst hvfk; rw [hvfG]; simp only [KrmFields.get, ite_true]
                                                                  cases re3 with
                                                                  | nil => rfl
                                                                  | cons se4 re4 =>
                                                                    cases se4 with
                                                                    | idx _ | keyed _ => rfl
                                                                    | field rk =>
                                                                      simp only [leafAtAux]
                                                                      by_cases hrk1 : rk = "key"
                                                                      · subst hrk1; rw [hroK]; simp [KrmFields.get]
                                                                      · by_cases hrk2 : rk = "name"
                                                                        · subst hrk2; rw [hroN]; simp [KrmFields.get]
                                                                        · simp only [KrmFields.get, Ne.symm hrk1, Ne.symm hrk2, ite_false]
                                                                          cases hgr : refObj.get rk with
                                                                          | none => rfl
                                                                          | some pv =>
                                                                            exfalso
                                                                            have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "containers", .idx ci, .field "env", .keyed eName, .field "valueFrom", .field (refKeySubKey r.targetKind), .field rk]) (p2 := re4)
                                                                              (hsubC1 _ (hroExt rk pv hgr (by simp [hrk1, hrk2])))
                                                                              (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                                              (by have hA : pPfx ++ [.field "containers", .idx ci, .field "env", .keyed eName, .field "valueFrom", .field (refKeySubKey r.targetKind), .field rk] = (pPfx ++ [.field "containers", .idx ci]) ++ [.field "env", .keyed eName, .field "valueFrom", .field (refKeySubKey r.targetKind), .field rk] := by simp
                                                                                  rw [hA, formatLeafPath_append (by simp), hfmtCi]; simp [cPath, formatLeafPathAux, String.append_assoc])
                                                                            rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                                            rw [hnotCov] at hcov; cases hcov
                                                                · rw [hvfO vfk hvfk]; simp [KrmFields.get, Ne.symm hvfk]
                                                          · simp only [KrmFields.get, Ne.symm hek1, Ne.symm hek3, ite_false]
                                                            cases hge : eObj.get ek with
                                                            | none => rfl
                                                            | some pv =>
                                                              exfalso
                                                              have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "containers", .idx ci, .field "env", .keyed eName, .field ek]) (p2 := re2)
                                                                (hsubC1 _ (heExt ek pv hge (by simp [hek1, hek2, hek3])))
                                                                (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                                (by have hA : pPfx ++ [.field "containers", .idx ci, .field "env", .keyed eName, .field ek] = (pPfx ++ [.field "containers", .idx ci]) ++ [.field "env", .keyed eName, .field ek] := by simp
                                                                    rw [hA, formatLeafPath_append (by simp), hfmtCi]; simp [cPath, formatLeafPathAux, String.append_assoc])
                                                              rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                              rw [hnotCov] at hcov; cases hcov
                                          | null | bool _ | int _ | str _ | obj _ => cases henv
                                  · by_cases hck7 : ck = "envFrom"
                                    · subst hck7
                                      have hcf1 : c1.get "envFrom" = cObj.get "envFrom" := by
                                        unfold c1; rw [updateKrmField_get_ne (by decide)]
                                      have hcf2 : (encodeKrmContainer cF rlF).get "envFrom" =
                                          if (envFromEntriesForContainer rlF).isEmpty then none
                                          else some (.arr (listToKrmArray (envFromEntriesForContainer rlF))) := by
                                        unfold encodeKrmContainer; dsimp only
                                        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                                        cases (envFromEntriesForContainer rlF).isEmpty with
                                        | false => rfl
                                        | true =>
                                          simp only [ite_true, KrmFields.get, (by decide : "image" ≠ "envFrom"), (by decide : "name" ≠ "envFrom"), ite_false]
                                          rw [hoptGet, ite_neg' (by decide)]; rfl
                                      rw [hcf1, hcf2]
                                      let allEF := sortKeyedKrm (rlF.filterMap envFromEntry)
                                      have henvSome : ∀ r ∈ envRefs, r.dataKey.isSome = true := by
                                        unfold decKrmOptEnv at henv
                                        cases hg : cObj.get "env" with
                                        | none => rw [hg] at henv; cases henv; exact fun _ hm => nomatch hm
                                        | some v =>
                                          rw [hg] at henv
                                          cases v with
                                          | arr items => exact (decodeKrmEnvAux_find "" henv).1
                                          | null | bool _ | int _ | str _ | obj _ => cases henv
                                      have hndAllEF : (allEF.map Prod.fst).Nodup := by
                                        apply sortKeyedKrm_nodup_fst
                                        have hsubNd : ∀ {xs : List RefIR}, (xs.map RefIR.key).Nodup → ((xs.filterMap envFromEntry).map Prod.fst).Nodup := by
                                          intro xs hxn; induction xs with
                                          | nil => exact List.Pairwise.nil
                                          | cons r rt ihr =>
                                            simp only [List.map_cons, List.nodup_cons] at hxn
                                            simp only [List.filterMap_cons]
                                            cases hdk : r.dataKey with
                                            | some _ => simp [envFromEntry, hdk, ihr hxn.2]
                                            | none =>
                                              simp only [envFromEntry, hdk, List.map_cons, List.nodup_cons]
                                              refine ⟨fun hm => ?_, ihr hxn.2⟩
                                              rcases List.mem_map.mp hm with ⟨p, hp, hp1⟩
                                              rcases List.mem_filterMap.mp hp with ⟨r', hr', hrf'⟩
                                              unfold envFromEntry at hrf'; cases hd' : r'.dataKey <;> rw [hd'] at hrf' <;> cases hrf'
                                              exact hxn.1 (List.mem_map.mpr ⟨r', hr', hp1⟩)
                                        exact hsubNd (pairwise_strLt_nodup_key RefIR.key hrv.1)
                                      have hallEFObj : ∀ p ∈ allEF, ∃ fs, p.2 = .obj fs ∧ fs.get "prefix" = some (.str p.1) := by
                                        intro p hp
                                        rcases List.mem_filterMap.mp ((mem_sortKeyedKrm _ p).mp hp) with ⟨r, _, hrf⟩
                                        unfold envFromEntry at hrf; cases hdk : r.dataKey <;> rw [hdk] at hrf <;> cases hrf
                                        cases htk : r.targetKind
                                        · exact ⟨.cons "prefix" (.str r.key) (.cons "secretRef" (.obj (.cons "name" (.str r.targetName) .nil)) .nil),
                                            by simp [mkEnvFromKrm, htk], by simp [KrmFields.get]⟩
                                        · exact ⟨.cons "configMapRef" (.obj (.cons "name" (.str r.targetName) .nil)) (.cons "prefix" (.str r.key) .nil),
                                            by simp [mkEnvFromKrm, htk], by simp [KrmFields.get]⟩
                                      cases restF with
                                      | nil =>
                                        generalize cObj.get "envFrom" = gef_ at hef ⊢
                                        cases gef_ with
                                        | none => cases (envFromEntriesForContainer rlF).isEmpty <;> rfl
                                        | some w => cases w <;> simp [decKrmOptEnvFrom] at hef; cases (envFromEntriesForContainer rlF).isEmpty <;> rfl
                                      | cons segEF restEF =>
                                        cases segEF with
                                        | field _ | idx _ =>
                                          generalize cObj.get "envFrom" = gef_ at hef ⊢
                                          cases gef_ with
                                          | none => cases (envFromEntriesForContainer rlF).isEmpty <;> simp [leafAtAux, hkaEF]
                                          | some w => cases w <;> simp [decKrmOptEnvFrom] at hef; cases (envFromEntriesForContainer rlF).isEmpty <;> simp [leafAtAux, hkaEF]
                                        | keyed pfxKey =>
                                          cases hfg : cObj.get "envFrom" with
                                          | none =>
                                            rw [hfg] at hef; cases hef
                                            have hallNil : envFromEntriesForContainer rlF = [] := by
                                              unfold envFromEntriesForContainer
                                              have hfm : rlF.filterMap envFromEntry = [] := by
                                                apply List.filterMap_eq_nil_iff.mpr; intro r hr
                                                have hre : r ∈ envRefs := by simpa [rlF] using (mem_sortRefs _ r).mp hr
                                                have hsome := henvSome r hre
                                                cases hdk : r.dataKey with | none => rw [hdk] at hsome; cases hsome | some _ => simp [envFromEntry, hdk]
                                              simp [hfm, sortKeyedKrm]
                                            rw [hallNil]; rfl
                                          | some efv =>
                                            rw [hfg] at hef; cases efv with
                                            | arr efItems =>
                                              unfold decKrmOptEnvFrom at hef
                                              cases allowRefs with
                                              | false =>
                                                simp only [Bool.false_eq_true, ite_false, bind, Except.bind] at hef
                                                cases hv : validateKrmMultiEnvFromAux mode (cPath ++ ".envFrom") (krmArrayToList efItems) with
                                                | error _ => rw [hv] at hef; cases hef
                                                | ok _ =>
                                                  rw [hv] at hef; dsimp only at hef
                                                  cases hre : (krmArrayToList efItems).isEmpty with
                                                  | true =>
                                                    rw [hre] at hef; simp only [ite_true, Except.ok.injEq, Prod.mk.injEq] at hef
                                                    rcases hef with ⟨rfl, rfl⟩
                                                    have hefNil : efItems = .nil := by cases efItems <;> simp [krmArrayToList] at hre; rfl
                                                    subst hefNil
                                                    have hallNil : envFromEntriesForContainer rlF = [] := by
                                                      unfold envFromEntriesForContainer
                                                      have hfm : rlF.filterMap envFromEntry = [] := by
                                                        apply List.filterMap_eq_nil_iff.mpr; intro r hr
                                                        have hre' : r ∈ envRefs := by simpa [rlF] using (mem_sortRefs _ r).mp hr
                                                        have hsome := henvSome r hre'
                                                        cases hdk : r.dataKey with | none => rw [hdk] at hsome; cases hsome | some _ => simp [envFromEntry, hdk]
                                                      simp [hfm, sortKeyedKrm]
                                                    rw [hallNil]
                                                    simp only [List.isEmpty_nil, ite_true, leafAtAux, hkaEF, krmArrayFindByKey]
                                                  | false =>
                                                    rw [hre] at hef; simp only [Bool.false_eq_true, ite_false] at hef
                                                    cases mode <;> simp at hef; rcases hef with ⟨rfl, rfl⟩
                                                    exfalso
                                                    have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "containers", .idx ci, .field "envFrom"]) (p2 := .keyed pfxKey :: restEF)
                                                      (hsubC2 _ List.mem_cons_self)
                                                      (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                      (by have hA : pPfx ++ [.field "containers", .idx ci, .field "envFrom"] = (pPfx ++ [.field "containers", .idx ci]) ++ [.field "envFrom"] := by simp
                                                          rw [hA, formatLeafPath_append (by simp), hfmtCi]; simp [cPath, formatLeafPathAux, String.append_assoc])
                                                    rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                    rw [hnotCov] at hcov; cases hcov
                                              | true =>
                                                  simp only [ite_true] at hef
                                                  obtain ⟨_, hefN, hefS⟩ := decodeKrmEnvFromAux_find pfxKey hef
                                                  simp only [leafAtAux, hkaEF]
                                                  cases hf : krmArrayFindByKey "prefix" pfxKey efItems with
                                                  | none =>
                                                    have hnoneOut : krmArrayFindByKey "prefix" pfxKey (listToKrmArray (envFromEntriesForContainer rlF)) = none := by
                                                      unfold envFromEntriesForContainer
                                                      apply krmArrayFindByKey_listToKrmArray_none "prefix" pfxKey Prod.snd allEF
                                                      intro p hp
                                                      obtain ⟨fs, hp2, hgP⟩ := hallEFObj p hp
                                                      rcases List.mem_filterMap.mp ((mem_sortKeyedKrm _ p).mp hp) with ⟨r, hr, hrf⟩
                                                      unfold envFromEntry at hrf; cases hdk : r.dataKey <;> rw [hdk] at hrf <;> cases hrf
                                                      refine ⟨fs, r.key, hp2, hgP, ?_⟩
                                                      rcases List.mem_append.mp ((mem_sortRefs _ r).mp hr) with hre | hrf'
                                                      · have hsome := henvSome r hre; rw [hdk] at hsome; cases hsome
                                                      · exact hefN hf r hrf'
                                                    cases (envFromEntriesForContainer rlF).isEmpty <;> simp [leafAtAux, hkaEF, hnoneOut]
                                                  | some wef =>
                                                    obtain ⟨eObj, r, refObj, rfl, hrIn, hrK, hrDk, heP, heRef, heOth, hroN, hroExt⟩ := hefS wef hf
                                                    have hrInRl : r ∈ rlF := (mem_sortRefs _ r).mpr (List.mem_append_right _ hrIn)
                                                    have hpIn : (r.key, mkEnvFromKrm r) ∈ allEF :=
                                                      (mem_sortKeyedKrm _ _).mpr (List.mem_filterMap.mpr ⟨r, hrInRl, by simp [envFromEntry, hrDk]⟩)
                                                    have hneEF : (envFromEntriesForContainer rlF).isEmpty = false := by
                                                      unfold envFromEntriesForContainer; change (allEF.map Prod.snd).isEmpty = false
                                                      cases h : allEF with | nil => rw [h] at hpIn; cases hpIn | cons _ _ => rfl
                                                    have hfindOut : krmArrayFindByKey "prefix" pfxKey (listToKrmArray (envFromEntriesForContainer rlF)) = some (mkEnvFromKrm r) :=
                                                      krmArrayFindByKey_listToKrmArray_some "prefix" pfxKey Prod.fst Prod.snd hndAllEF hallEFObj hpIn hrK
                                                    simp only [hneEF, Bool.false_eq_true, ite_false, leafAtAux, hkaEF, hfindOut]
                                                    cases restEF with
                                                    | nil => unfold mkEnvFromKrm; cases r.targetKind <;> rfl
                                                    | cons sf2 rf2 =>
                                                      cases sf2 with
                                                      | idx _ | keyed _ => unfold mkEnvFromKrm; cases r.targetKind <;> rfl
                                                      | field efk =>
                                                        let subK := match r.targetKind with | .secret => "secretRef" | .configmap => "configMapRef"
                                                        have heRef' : eObj.get subK = some (.obj refObj) := by
                                                          unfold subK; cases htk : r.targetKind <;> (rw [htk] at heRef; exact heRef)
                                                        have heOth' : ∀ k, k ≠ "prefix" → k ≠ subK → eObj.get k = none := fun k h1 h2 => by
                                                          unfold subK at h2; cases htk : r.targetKind <;> (rw [htk] at heOth h2; exact heOth k h1 h2)
                                                        by_cases hek1 : efk = "prefix"
                                                        · subst hek1; simp only [leafAtAux, heP]
                                                          unfold mkEnvFromKrm; cases r.targetKind <;> simp [leafAtAux, KrmFields.get, hrK]
                                                        · by_cases hek2 : efk = subK
                                                          · subst hek2
                                                            have hrEq : leafAtAux ("envFrom" :: "containers" :: rf) (mkEnvFromKrm r) (.field subK :: rf2) =
                                                                leafAtAux (subK :: "envFrom" :: "containers" :: rf) (.obj (.cons "name" (.str r.targetName) .nil)) rf2 := by
                                                              unfold mkEnvFromKrm subK; cases r.targetKind <;> simp [leafAtAux, KrmFields.get]
                                                            rw [hrEq]; simp only [leafAtAux, heRef']
                                                            cases rf2 with
                                                            | nil => rfl
                                                            | cons sf3 rf3 =>
                                                              cases sf3 with
                                                              | idx _ | keyed _ => rfl
                                                              | field rk =>
                                                                simp only [leafAtAux]
                                                                by_cases hrk1 : rk = "name"
                                                                · subst hrk1; rw [hroN]; simp [KrmFields.get]
                                                                · simp only [KrmFields.get, Ne.symm hrk1, ite_false]
                                                                  cases hgr : refObj.get rk with
                                                                  | none => rfl
                                                                  | some pv =>
                                                                    exfalso
                                                                    have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "containers", .idx ci, .field "envFrom", .keyed pfxKey, .field subK, .field rk]) (p2 := rf3)
                                                                      (hsubC2 _ (hroExt rk pv hgr hrk1))
                                                                      (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                                      (by have hA : pPfx ++ [.field "containers", .idx ci, .field "envFrom", .keyed pfxKey, .field subK, .field rk] = (pPfx ++ [.field "containers", .idx ci]) ++ [.field "envFrom", .keyed pfxKey, .field subK, .field rk] := by simp
                                                                          rw [hA, formatLeafPath_append (by simp), hfmtCi]; unfold subK; cases r.targetKind <;> simp [cPath, formatLeafPathAux, String.append_assoc])
                                                                    rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                                    rw [hnotCov] at hcov; cases hcov
                                                          · have hrN : leafAtAux ("envFrom" :: "containers" :: rf) (mkEnvFromKrm r) (.field efk :: rf2) = none := by
                                                              unfold mkEnvFromKrm; unfold subK at hek2
                                                              cases htk : r.targetKind <;> (rw [htk] at hek2; simp [leafAtAux, KrmFields.get, Ne.symm hek1, Ne.symm hek2])
                                                            rw [hrN]; simp only [leafAtAux, heOth' efk hek1 hek2]
                                            | null | bool _ | int _ | str _ | obj _ => cases hef
                                    · by_cases hck8 : ck = "volumeMounts"
                                      · subst hck8
                                        have hcvm1 : c1.get "volumeMounts" = cObj.get "volumeMounts" := by
                                          unfold c1; rw [updateKrmField_get_ne (by decide)]
                                        have hcvm2 : (encodeKrmContainer cF rlF).get "volumeMounts" = none := by
                                          unfold encodeKrmContainer; dsimp only
                                          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                                          simp only [KrmFields.get, (by decide : "image" ≠ "volumeMounts"), (by decide : "name" ≠ "volumeMounts"), ite_false]
                                          rw [hoptGet, ite_neg' (by decide)]; rfl
                                        rw [hcvm1, hcvm2]
                                        cases hvmg : cObj.get "volumeMounts" with
                                        | none => rfl
                                        | some vmv =>
                                          rw [hvmg] at hvm; cases vmv with
                                          | arr vmItems =>
                                            cases restF with
                                            | nil => rfl
                                            | cons segM restM =>
                                              cases segM with
                                              | field _ | idx _ => simp [leafAtAux, hkaVM]
                                              | keyed mName =>
                                                simp only [leafAtAux, hkaVM]
                                                cases hf : krmArrayFindByKey "name" mName vmItems with
                                                | none => rfl
                                                | some wvm =>
                                                  exfalso
                                                  have hdropM := decodeKrmVolumeMountsAux_find mName hvm wvm hf
                                                  have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "containers", .idx ci, .field "volumeMounts", .keyed mName]) (p2 := restM)
                                                    (hsubC3 _ hdropM)
                                                    (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                    (by have hA : pPfx ++ [.field "containers", .idx ci, .field "volumeMounts", .keyed mName] = (pPfx ++ [.field "containers", .idx ci]) ++ [.field "volumeMounts", .keyed mName] := by simp
                                                        rw [hA, formatLeafPath_append (by simp), hfmtCi]; simp [cPath, formatLeafPathAux, String.append_assoc])
                                                  rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                  rw [hnotCov] at hcov; cases hcov
                                          | null | bool _ | int _ | str _ | obj _ => cases hvm
                                      · have hcO1 : c1.get ck = cObj.get ck := by
                                          unfold c1; rw [updateKrmField_get_ne hck6]
                                        have hcO2 : (encodeKrmContainer cF rlF).get ck = none := by
                                          unfold encodeKrmContainer; dsimp only
                                          rw [hoptGet, ite_neg' (Ne.symm hck1), hoptGet, ite_neg' (Ne.symm hck2), hoptGet, ite_neg' (Ne.symm hck6), hoptGet, ite_neg' (Ne.symm hck7)]
                                          simp only [KrmFields.get, Ne.symm hck3, Ne.symm hck4, ite_false]
                                          rw [hoptGet, ite_neg' (Ne.symm hck5)]; rfl
                                        rw [hcO1, hcO2]
                                        cases hgc : cObj.get ck with
                                        | none => rfl
                                        | some pv =>
                                          exfalso
                                          have hnotA : ["args", "command", "env", "envFrom", "image", "name", "volumeMounts", "workingDir"].contains ck = false := by
                                            simp [hck1, hck2, hck3, hck4, hck5, hck6, hck7, hck8]
                                          have hm := checkExtraKrmFields_mem hcd0 hgc hnotA
                                          have hne : cPath ≠ "" := by intro heq; have := congrArg String.toList heq; simp [cPath, String.toList_append] at this
                                          unfold joinDot at hm; simp [hne] at hm
                                          have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "containers", .idx ci, .field ck]) (p2 := restF)
                                            (hsubC0 _ hm)
                                            (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                            (by have hA : pPfx ++ [.field "containers", .idx ci, .field ck] = (pPfx ++ [.field "containers", .idx ci]) ++ [.field ck] := by simp
                                                rw [hA, formatLeafPath_append (by simp), hfmtCi]; simp [cPath, formatLeafPathAux, String.append_assoc])
                                          rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                          rw [hnotCov] at hcov; cases hcov
      | null | bool _ | int _ | arr _ | obj _ => cases hcont

set_option maxHeartbeats 800000 in
theorem leafAtAux_podSpec {mode : Mode} {pPfx : List KrmPathSeg} {rf : List String} {pfx : String}
    {allowNodeName reqAlways : Bool} {specObj : KrmFields}
    {tmpl : UnitTemplateIR} {refList : List RefIR} {placement : Option PlacementIR} {dSpec dropped : List String}
    (hpCtx : (pPfx = [.field "spec"] ∧ rf = ["spec"] ∧ pfx = "spec") ∨
             (pPfx = [.field "spec", .field "template", .field "spec"] ∧ rf = ["spec", "template", "spec"] ∧ pfx = "spec.template.spec"))
    (hs : krmFieldsSorted specObj) (ht : krmFldsTreeSorted specObj)
    (hdec : decodeKrmPodSpec mode pfx allowNodeName reqAlways specObj = .ok (tmpl, refList, placement, dSpec))
    (hsub : ∀ d ∈ dSpec, d ∈ dropped) :
    ∀ rest, coveredBy dropped (pPfx ++ rest) = false →
      leafAtAux rf (.obj (normKrmPodSpec specObj)) rest =
      leafAtAux rf (.obj (encodeKrmPodSpec tmpl refList placement)) rest := by
  have hoptGet : ∀ (q k : String) (o : Option KrmValue) (rest : KrmFields),
      (optKrm k o rest).get q = if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest; cases o <;> by_cases hkq : k = q <;> simp [optKrm, KrmFields.get, hkq]
  have hpPfxNe : pPfx ≠ [] := by
    rcases hpCtx with ⟨rfl, _, _⟩ | ⟨rfl, _, _⟩ <;> simp
  have hfmtPfx : formatLeafPath pPfx = pfx ∧ pfx ≠ "" := by
    rcases hpCtx with ⟨rfl, rfl, rfl⟩ | ⟨rfl, rfl, rfl⟩ <;>
      exact ⟨by simp [formatLeafPath, formatLeafPathAux], by decide⟩
  have hkdSpec : specObj.keysDistinct = true := krmFieldsSorted_keysDistinct hs
  have hkaVol : keyedArrayFieldFor ("volumes" :: rf) = some "name" := by
    rcases hpCtx with ⟨_, rfl, _⟩ | ⟨_, rfl, _⟩ <;> rfl
  have hkaCont : keyedArrayFieldFor ("containers" :: rf) = none := by
    rcases hpCtx with ⟨_, rfl, _⟩ | ⟨_, rfl, _⟩ <;> rfl
  unfold decodeKrmPodSpec at hdec; simp only [bind, Except.bind] at hdec
  cases hsg : decKrmStopGrace (specObj.get "terminationGracePeriodSeconds") with
  | error _ => rw [hsg] at hdec; cases hdec
  | ok stopGraceMs =>
    rw [hsg] at hdec; dsimp only at hdec
    cases hrcr : decKrmRuntimeClassRaw (specObj.get "runtimeClassName") with
    | error _ => rw [hrcr] at hdec; cases hdec
    | ok rcRaw =>
      rw [hrcr] at hdec; dsimp only at hdec
      cases hrst : decKrmRestart reqAlways (specObj.get "restartPolicy") with
      | error _ => rw [hrst] at hdec; cases hdec
      | ok restart =>
        rw [hrst] at hdec; dsimp only at hdec
        cases hdi : decKrmOptEmptyArr mode (pfx ++ ".initContainers") (specObj.get "initContainers") with
        | error _ => rw [hdi] at hdec; cases hdec
        | ok dInit =>
          rw [hdi] at hdec; dsimp only at hdec
          cases hde : decKrmOptEmptyArr mode (pfx ++ ".ephemeralContainers") (specObj.get "ephemeralContainers") with
          | error _ => rw [hde] at hdec; cases hdec
          | ok dEph =>
            rw [hde] at hdec; dsimp only at hdec
            cases hx0 : checkExtraKrmFields mode pfx _ specObj with
            | error _ => rw [hx0] at hdec; cases hdec
            | ok d0 =>
              rw [hx0] at hdec; dsimp only at hdec
              cases hc : specObj.get "containers" with
              | none => rw [hc] at hdec; cases hdec
              | some cv =>
                cases cv with
                | arr ca =>
                  cases ca with
                  | nil => rw [hc] at hdec; cases hdec
                  | cons c0 ct =>
                    rw [hc] at hdec; dsimp only at hdec
                    have hitemsS : krmArrSorted (.cons c0 ct) := krmFldsTreeSorted_get ht hc
                    cases hp1 : parseKrmContainersPass1 [] (krmArrayToList (.cons c0 ct)) with
                    | error _ => rw [hp1] at hdec; cases hdec
                    | ok parsed =>
                      rw [hp1] at hdec; dsimp only at hdec
                      split at hdec; · cases hdec
                      cases hvol : decKrmOptVolumes mode pfx (specObj.get "volumes") with
                      | error _ => rw [hvol] at hdec; cases hdec
                      | ok vp =>
                        rw [hvol] at hdec; rcases vp with ⟨droppedVols, d1⟩; dsimp only at hdec
                        cases hlp : decodeKrmContainersLoop mode pfx (parsed.length == 1) droppedVols 0 parsed with
                        | error _ => rw [hlp] at hdec; cases hdec
                        | ok lp =>
                          rw [hlp] at hdec; rcases lp with ⟨containers, rl, d2⟩; dsimp only at hdec
                          cases hrcd : decKrmRuntimeClassDefault mode pfx rcRaw with
                          | error _ => rw [hrcd] at hdec; cases hdec
                          | ok rcp =>
                            rw [hrcd] at hdec; rcases rcp with ⟨runtimeClass, dRc⟩; dsimp only at hdec
                            cases hpl : decKrmOptPlacement mode pfx allowNodeName (specObj.get "nodeName") with
                            | error _ => rw [hpl] at hdec; cases hdec
                            | ok plp =>
                                rw [hpl] at hdec; rcases plp with ⟨plac, d4⟩
                                simp only [Except.ok.injEq, Prod.mk.injEq] at hdec
                                rcases hdec with ⟨htEq, hrlEq, hplEq, hdEq⟩
                                rw [← htEq, ← hrlEq, ← hplEq]
                                rw [← hdEq] at hsub
                                have hsub0 : ∀ d ∈ d0, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                                have hsub1 : ∀ d ∈ d1, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                                have hsub2 : ∀ d ∈ d2, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                                have hsubRc : ∀ d ∈ dRc, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                                have hsub4 : ∀ d ∈ d4, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                                obtain ⟨_, _, _, hpNames⟩ := parseKrmContainersPass1_valid hp1
                                obtain ⟨_, hlpLen, _, _, _⟩ := decodeKrmContainersLoop_valid hpNames hlp
                                let tmplF : UnitTemplateIR := { containers := containers, runtimeClass := runtimeClass, restart := restart, stopGraceMs := stopGraceMs }
                                intro rest hnotCov
                                unfold normKrmPodSpec
                                dsimp +zetaHave only
                                let s1 := updateKrmField "containers" (fun v => match v with | .arr xs => .arr (normKrmContainersArray xs) | x => x) specObj
                                let s2 := insertKrmIfAbsent "restartPolicy" (.str krmDefaultRestartPolicy) s1
                                let s3 := insertKrmIfAbsent "terminationGracePeriodSeconds" (.int krmDefaultTerminationGracePeriodSeconds) s2
                                have hs1Eq : ∀ (f : KrmValue → KrmValue),
                                    (∀ v, f v = match v with | .arr xs => .arr (normKrmContainersArray xs) | x => x) →
                                    updateKrmField "containers" f specObj = s1 :=
                                  fun f hf => by rw [show f = _ from funext hf]
                                rw [hs1Eq _ (fun v => by cases v <;> rfl)]
                                have hs3KD : s3.keysDistinct = true :=
                                  insertKrmIfAbsent_keysDistinct _ _ (insertKrmIfAbsent_keysDistinct _ _ (updateKrmField_keysDistinct _ _ hkdSpec))
                                rw [leafAtAux_stripKrmFieldWhen_isEmptyKrm rf "volumes" hs3KD rest]
                                cases rest with
                                | nil => rfl
                                | cons seg rest' =>
                                  cases seg with
                                  | idx _ | keyed _ => rfl
                                  | field k =>
                                    simp only [leafAtAux]
                                    by_cases hk1 : k = "terminationGracePeriodSeconds"
                                    · subst hk1
                                      have h1 : s3.get "terminationGracePeriodSeconds" = some (.int (stopGraceMs / 1000)) := by
                                        unfold s3 s2 s1
                                        rw [insertKrmIfAbsent_get_self, insertKrmIfAbsent_get_ne (by decide), updateKrmField_get_ne (by decide)]
                                        unfold decKrmStopGrace at hsg
                                        cases hg : specObj.get "terminationGracePeriodSeconds" with
                                        | none => rw [hg] at hsg; cases hsg; rfl
                                        | some v =>
                                          rw [hg] at hsg; cases v with
                                          | int s =>
                                            dsimp only at hsg; split at hsg <;> try (cases hsg; done)
                                            cases hsg; have hdiv : s * 1000 / 1000 = s := by omega
                                            simp [hdiv]
                                          | null | bool _ | str _ | arr _ | obj _ => cases hsg
                                      have h2 : (encodeKrmPodSpec tmplF rl plac).get "terminationGracePeriodSeconds" = some (.int (stopGraceMs / 1000)) := by
                                        unfold encodeKrmPodSpec; dsimp only
                                        simp only [KrmFields.get, (by decide : "containers" ≠ "terminationGracePeriodSeconds"), ite_false]
                                        rw [hoptGet, ite_neg' (by decide)]
                                        simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "terminationGracePeriodSeconds"), ite_false]
                                        rw [hoptGet, ite_neg' (by decide)]; simp [KrmFields.get, tmplF]
                                      rw [h1, h2]
                                    · by_cases hk2 : k = "restartPolicy"
                                      · subst hk2
                                        have h1 : s3.get "restartPolicy" = some (.str (encodeRestartPolicy restart)) := by
                                          unfold s3 s2 s1
                                          rw [insertKrmIfAbsent_get_ne (by decide), insertKrmIfAbsent_get_self, updateKrmField_get_ne (by decide)]
                                          unfold decKrmRestart at hrst
                                          cases hg : specObj.get "restartPolicy" with
                                          | none => rw [hg] at hrst; cases hrst; rfl
                                          | some v =>
                                            rw [hg] at hrst; cases v with
                                            | str s =>
                                              by_cases a1 : s = "Always"; · subst a1; cases hrst; rfl
                                              by_cases a2 : s = "Never"; · subst a2; cases reqAlways <;> simp at hrst; subst hrst; rfl
                                              by_cases a3 : s = "OnFailure"; · subst a3; cases reqAlways <;> simp at hrst; subst hrst; rfl
                                              simp [a1, a2, a3] at hrst
                                            | null | bool _ | int _ | arr _ | obj _ => cases hrst
                                        have h2 : (encodeKrmPodSpec tmplF rl plac).get "restartPolicy" = some (.str (encodeRestartPolicy restart)) := by
                                          unfold encodeKrmPodSpec; dsimp only
                                          simp only [KrmFields.get, (by decide : "containers" ≠ "restartPolicy"), ite_false]
                                          rw [hoptGet, ite_neg' (by decide)]; simp [KrmFields.get, tmplF]
                                        rw [h1, h2]
                                      · by_cases hk3 : k = "nodeName"
                                        · subst hk3
                                          have h1 : s3.get "nodeName" = specObj.get "nodeName" := by
                                            unfold s3 s2 s1; rw [insertKrmIfAbsent_get_ne (by decide), insertKrmIfAbsent_get_ne (by decide), updateKrmField_get_ne (by decide)]
                                          have h2 : (encodeKrmPodSpec tmplF rl plac).get "nodeName" = plac.map (fun p => .str p.node) := by
                                            unfold encodeKrmPodSpec; dsimp only
                                            simp only [KrmFields.get, (by decide : "containers" ≠ "nodeName"), ite_false]
                                            rw [hoptGet, ite_pos' rfl]
                                            cases plac with
                                            | some _ => rfl
                                            | none =>
                                              simp only [Option.map_none, KrmFields.get, (by decide : "restartPolicy" ≠ "nodeName"), ite_false]
                                              rw [hoptGet, ite_neg' (by decide)]
                                              simp only [KrmFields.get, (by decide : "terminationGracePeriodSeconds" ≠ "nodeName"), ite_false]
                                          rw [h1, h2]
                                          cases hg : specObj.get "nodeName" with
                                          | none =>
                                            unfold decKrmOptPlacement at hpl; split at hpl <;> (try rw [hg] at hpl); all_goals (cases hpl; rfl)
                                          | some nv =>
                                            by_cases han : allowNodeName = true
                                            · subst han; unfold decKrmOptPlacement at hpl; simp only [Bool.not_true, Bool.false_eq_true, ite_false, hg] at hpl
                                              cases nv with
                                              | str nn =>
                                                dsimp only at hpl
                                                split at hpl
                                                · cases mode <;> simp at hpl; rcases hpl with ⟨rfl, rfl⟩; exfalso
                                                  have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "nodeName"]) (p2 := rest')
                                                    (hsub4 _ List.mem_cons_self)
                                                    (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                    (by rw [formatLeafPath_append hpPfxNe, hfmtPfx.1]; simp [formatLeafPathAux, String.append_assoc])
                                                  rw [List.append_assoc, List.cons_append, List.nil_append] at hcov; rw [hnotCov] at hcov; cases hcov
                                                · split at hpl
                                                  · cases hpl; rfl
                                                  · split at hpl
                                                    · cases mode <;> simp at hpl; rcases hpl with ⟨rfl, rfl⟩; exfalso
                                                      have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "nodeName"]) (p2 := rest')
                                                        (hsub4 _ List.mem_cons_self)
                                                        (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                        (by rw [formatLeafPath_append hpPfxNe, hfmtPfx.1]; simp [formatLeafPathAux, String.append_assoc])
                                                      rw [List.append_assoc, List.cons_append, List.nil_append] at hcov; rw [hnotCov] at hcov; cases hcov
                                                    · cases hpl
                                              | null | bool _ | int _ | arr _ | obj _ => cases hpl
                                            · have haf : allowNodeName = false := Bool.eq_false_iff.mpr han
                                              subst haf; exfalso
                                              have hmem := checkExtraKrmFields_mem hx0 hg (by decide)
                                              unfold joinDot at hmem; simp [hfmtPfx.2] at hmem
                                              have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "nodeName"]) (p2 := rest')
                                                (hsub0 _ hmem)
                                                (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                (by rw [formatLeafPath_append hpPfxNe, hfmtPfx.1]; simp [formatLeafPathAux])
                                              rw [List.append_assoc, List.cons_append, List.nil_append] at hcov; rw [hnotCov] at hcov; cases hcov
                                        · by_cases hk4 : k = "runtimeClassName"
                                          · subst hk4
                                            have h1 : s3.get "runtimeClassName" = specObj.get "runtimeClassName" := by
                                              unfold s3 s2 s1; rw [insertKrmIfAbsent_get_ne (by decide), insertKrmIfAbsent_get_ne (by decide), updateKrmField_get_ne (by decide)]
                                            let rcOpt : Option KrmValue :=
                                              if runtimeClass != "" && runtimeClass != defaultRuntimeClass then some (.str runtimeClass) else none
                                            have h2 : (encodeKrmPodSpec tmplF rl plac).get "runtimeClassName" = rcOpt := by
                                              unfold encodeKrmPodSpec; dsimp only
                                              simp only [KrmFields.get, (by decide : "containers" ≠ "runtimeClassName"), ite_false]
                                              rw [hoptGet, ite_neg' (by decide)]
                                              simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "runtimeClassName"), ite_false]
                                              rw [hoptGet, ite_pos' rfl]
                                              change (match rcOpt with | some v => some v | none => _) = rcOpt
                                              cases rcOpt with
                                              | some _ => rfl
                                              | none =>
                                                simp only [KrmFields.get, (by decide : "terminationGracePeriodSeconds" ≠ "runtimeClassName"), ite_false]
                                            rw [h1, h2]
                                            cases hg : specObj.get "runtimeClassName" with
                                            | none =>
                                              rw [hg] at hrcr; unfold decKrmRuntimeClassRaw at hrcr; cases hrcr
                                              unfold decKrmRuntimeClassDefault at hrcd; cases hrcd
                                              rfl
                                            | some rcv =>
                                              rw [hg] at hrcr; cases rcv with
                                              | str s =>
                                                unfold decKrmRuntimeClassRaw at hrcr; dsimp only at hrcr
                                                cases hvn : Nayutar.Netpol.isValidTenantName s with
                                                | false =>
                                                  rw [hvn] at hrcr; simp only [Bool.false_or] at hrcr
                                                  cases hns : isValidNodeSubdomain s with
                                                  | false => rw [hns] at hrcr; cases hrcr
                                                  | true =>
                                                    rw [hns] at hrcr; simp only [ite_true, Except.ok.injEq] at hrcr; subst hrcr
                                                    simp only [decKrmRuntimeClassDefault, hvn, Bool.not_false, Bool.or_true, ite_true] at hrcd
                                                    cases mode <;> simp at hrcd; rcases hrcd with ⟨rfl, rfl⟩
                                                    exfalso
                                                    have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "runtimeClassName"]) (p2 := rest')
                                                      (hsubRc _ List.mem_cons_self)
                                                      (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                      (by rw [formatLeafPath_append hpPfxNe, hfmtPfx.1]; simp [formatLeafPathAux, String.append_assoc])
                                                    rw [List.append_assoc, List.cons_append, List.nil_append] at hcov; rw [hnotCov] at hcov; cases hcov
                                                | true =>
                                                  rw [hvn] at hrcr; simp only [Bool.true_or, ite_true, Except.ok.injEq] at hrcr; subst hrcr
                                                  have hsNe : s ≠ "" := fun he => by subst he; exact absurd hvn (by decide)
                                                  by_cases hdef : s = defaultRuntimeClass
                                                  · subst hdef
                                                    simp only [decKrmRuntimeClassDefault, beq_self_eq_true, Bool.true_or, ite_true] at hrcd
                                                    cases mode <;> simp at hrcd; rcases hrcd with ⟨rfl, rfl⟩
                                                    exfalso
                                                    have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "runtimeClassName"]) (p2 := rest')
                                                      (hsubRc _ List.mem_cons_self)
                                                      (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                      (by rw [formatLeafPath_append hpPfxNe, hfmtPfx.1]; simp [formatLeafPathAux, String.append_assoc])
                                                    rw [List.append_assoc, List.cons_append, List.nil_append] at hcov; rw [hnotCov] at hcov; cases hcov
                                                  · have hbeqF : (s == defaultRuntimeClass) = false := beq_false_of_ne hdef
                                                    simp only [decKrmRuntimeClassDefault, hbeqF, hvn, Bool.not_true, Bool.or_false, Bool.false_eq_true, ite_false, Except.ok.injEq, Prod.mk.injEq] at hrcd
                                                    rcases hrcd with ⟨rfl, rfl⟩
                                                    have hrcOptEq : rcOpt = some (.str s) := by
                                                      have h1' : (s != "") = true := bne_iff_ne.mpr hsNe
                                                      have h2' : (s != defaultRuntimeClass) = true := bne_iff_ne.mpr hdef
                                                      simp only [rcOpt, h1', h2', Bool.and_self, ite_true]
                                                    rw [hrcOptEq]
                                              | null | bool _ | int _ | arr _ | obj _ => cases hrcr
                                          · by_cases hk5 : k = "volumes"
                                            · subst hk5
                                              have h1 : s3.get "volumes" = specObj.get "volumes" := by
                                                unfold s3 s2 s1; rw [insertKrmIfAbsent_get_ne (by decide), insertKrmIfAbsent_get_ne (by decide), updateKrmField_get_ne (by decide)]
                                              have h2 : (encodeKrmPodSpec tmplF rl plac).get "volumes" = none := by
                                                unfold encodeKrmPodSpec; dsimp only
                                                simp only [KrmFields.get, (by decide : "containers" ≠ "volumes"), ite_false]
                                                rw [hoptGet, ite_neg' (by decide)]
                                                simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "volumes"), ite_false]
                                                rw [hoptGet, ite_neg' (by decide)]
                                                simp only [KrmFields.get, (by decide : "terminationGracePeriodSeconds" ≠ "volumes"), ite_false]
                                              rw [h1, h2]
                                              cases hvg : specObj.get "volumes" with
                                              | none => rfl
                                              | some vv =>
                                                rw [hvg] at hvol; cases vv with
                                                | arr vItems =>
                                                  cases rest' with
                                                  | nil => rfl
                                                  | cons segV restV =>
                                                    cases segV with
                                                    | field _ | idx _ => simp [leafAtAux, hkaVol]
                                                    | keyed vName =>
                                                      simp only [leafAtAux, hkaVol]
                                                      cases hf : krmArrayFindByKey "name" vName vItems with
                                                      | none => rfl
                                                      | some wv =>
                                                        exfalso
                                                        have hdropV := decodeKrmVolumesAux_find vName hvol wv hf
                                                        have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field "volumes", .keyed vName]) (p2 := restV)
                                                          (hsub1 _ hdropV)
                                                          (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                          (by rw [formatLeafPath_append hpPfxNe, hfmtPfx.1]; simp [formatLeafPathAux, String.append_assoc])
                                                        rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                        rw [hnotCov] at hcov; cases hcov
                                                | null | bool _ | int _ | str _ | obj _ => cases hvol
                                            · by_cases hk6 : k = "containers"
                                              · subst hk6
                                                let cRefs := if containers.length == 1 then rl else []
                                                have h1 : s3.get "containers" = some (.arr (normKrmContainersArray (.cons c0 ct))) := by
                                                  unfold s3 s2 s1
                                                  rw [insertKrmIfAbsent_get_ne (by decide), insertKrmIfAbsent_get_ne (by decide), updateKrmField_get_self, hc]; rfl
                                                have h2 : (encodeKrmPodSpec tmplF rl plac).get "containers" =
                                                    some (.arr (listToKrmArray (containers.map (fun c => KrmValue.obj (encodeKrmContainer c cRefs))))) := rfl
                                                rw [h1, h2]
                                                cases rest' with
                                                | nil => rfl
                                                | cons segC restC =>
                                                  cases segC with
                                                  | field _ | keyed _ => simp [leafAtAux, hkaCont]
                                                  | idx ci =>
                                                    simp only [leafAtAux, hkaCont]
                                                    rcases decodeKrmContainers_getIdx ci hitemsS hp1 hlp with ⟨hN1, hN2⟩ | ⟨cName, cObj, c, cRl, cDr, hG1, hG2, hObjS, hNameV, hNameG, hCont, hSubC, hOneRl⟩
                                                    · rw [hN1, hN2 cRefs]
                                                    · rw [hG1, hG2 cRefs]; dsimp only
                                                      obtain ⟨_, hvc, hrv, hcRlNil⟩ := decodeKrmContainer_valid hNameV hCont
                                                      cases hlen1 : (parsed.length == 1) with
                                                      | true =>
                                                        have hcLen1 : containers.length = 1 := by rw [hlpLen]; exact beq_iff_eq.mp hlen1
                                                        have hcRefsEq : cRefs = rl := by simp [cRefs, hcLen1]
                                                        cases ci with
                                                        | zero =>
                                                          have hcRlEq : cRl = rl := hOneRl hlen1 rfl
                                                          rw [hcRefsEq, ← hcRlEq]
                                                          exact leafAtAux_container hpCtx hObjS hNameG hvc hrv (by simpa using hCont) (fun d hd => hsub2 d (hSubC d hd)) restC hnotCov
                                                        | succ ci' =>
                                                          exfalso
                                                          have hG2' := hG2 cRefs
                                                          cases containers with
                                                          | nil => cases hcLen1
                                                          | cons _ ctl =>
                                                            cases ctl with
                                                            | nil => simp [listToKrmArray, krmArrayGetIdx] at hG2'
                                                            | cons _ _ => simp at hcLen1
                                                      | false =>
                                                        have hcLenNe : (containers.length == 1) = false := by rw [hlpLen]; exact hlen1
                                                        have hcRefsEq : cRefs = [] := by simp [cRefs, hcLenNe]
                                                        have hcRlEq : cRl = [] := hcRlNil hlen1
                                                        rw [hcRefsEq, ← hcRlEq]
                                                        exact leafAtAux_container hpCtx hObjS hNameG hvc hrv (by simpa using hCont) (fun d hd => hsub2 d (hSubC d hd)) restC hnotCov
                                              · -- Any other field of specObj (initContainers, ephemeralContainers, or extra)
                                                have h1 : s3.get k = specObj.get k := by
                                                  unfold s3 s2 s1
                                                  rw [insertKrmIfAbsent_get_ne hk1, insertKrmIfAbsent_get_ne hk2, updateKrmField_get_ne hk6]
                                                have h2 : (encodeKrmPodSpec tmplF rl plac).get k = none := by
                                                  unfold encodeKrmPodSpec; dsimp only
                                                  simp only [KrmFields.get, Ne.symm hk6, ite_false]
                                                  rw [hoptGet, ite_neg' (Ne.symm hk3)]
                                                  simp only [KrmFields.get, Ne.symm hk2, ite_false]
                                                  rw [hoptGet, ite_neg' (Ne.symm hk4)]
                                                  simp only [KrmFields.get, Ne.symm hk1, ite_false]
                                                rw [h1, h2]
                                                by_cases hkI : k = "initContainers"
                                                · subst hkI
                                                  cases hg : specObj.get "initContainers" with
                                                  | none => rfl
                                                  | some v =>
                                                    rw [hg] at hdi; cases v with
                                                    | arr arr =>
                                                      cases arr with
                                                      | nil => exact leafAtAux_isEmptyKrm_none _ (v := .arr .nil) rfl rest'
                                                      | cons _ _ => dsimp only [decKrmOptEmptyArr] at hdi; cases hdi
                                                    | null | bool _ | int _ | str _ | obj _ => dsimp only [decKrmOptEmptyArr] at hdi; cases hdi
                                                · by_cases hkE : k = "ephemeralContainers"
                                                  · subst hkE
                                                    cases hg : specObj.get "ephemeralContainers" with
                                                    | none => rfl
                                                    | some v =>
                                                      rw [hg] at hde; cases v with
                                                      | arr arr =>
                                                        cases arr with
                                                        | nil => exact leafAtAux_isEmptyKrm_none _ (v := .arr .nil) rfl rest'
                                                        | cons _ _ => dsimp only [decKrmOptEmptyArr] at hde; cases hde
                                                      | null | bool _ | int _ | str _ | obj _ => dsimp only [decKrmOptEmptyArr] at hde; cases hde
                                                  · cases hg : specObj.get k with
                                                    | none => rfl
                                                    | some pv =>
                                                      exfalso
                                                      have hnotA : (if allowNodeName then
                                                          ["containers", "ephemeralContainers", "initContainers", "nodeName", "restartPolicy", "runtimeClassName", "terminationGracePeriodSeconds", "volumes"]
                                                          else ["containers", "ephemeralContainers", "initContainers", "restartPolicy", "runtimeClassName", "terminationGracePeriodSeconds", "volumes"]).contains k = false := by
                                                        cases allowNodeName <;> simp [hk1, hk2, hk3, hk4, hk5, hk6, hkI, hkE]
                                                      have hm := checkExtraKrmFields_mem hx0 hg hnotA
                                                      unfold joinDot at hm; simp [hfmtPfx.2] at hm
                                                      have hcov := coveredBy_of_mem (p1 := pPfx ++ [.field k]) (p2 := rest')
                                                        (hsub0 _ hm)
                                                        (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                        (by rw [formatLeafPath_append hpPfxNe, hfmtPfx.1]; simp [formatLeafPathAux])
                                                      rw [List.append_assoc] at hcov; simp only [List.cons_append, List.nil_append] at hcov
                                                      rw [hnotCov] at hcov; cases hcov
                | null | bool _ | int _ | str _ | obj _ => rw [hc] at hdec; cases hdec

set_option maxHeartbeats 800000 in
theorem leafAtAux_rsSpec {mode : Mode} {tenant metaName : String} {specObj : KrmFields}
    {ws : WorkloadSpecIR} {dSpec dropped : List String}
    (_ : krmFieldsSorted specObj) (ht : krmFldsTreeSorted specObj)
    (hdec : decodeKrmReplicaSetSpec mode tenant metaName specObj = .ok (ws, dSpec))
    (hsub : ∀ d ∈ dSpec, d ∈ dropped) :
    ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
      leafAtAux ["spec"] (.obj (updateKrmField "template" (fun tv => match tv with
        | .obj tObj => .obj (updateKrmField "spec" (fun psv => match psv with | .obj psObj => .obj (normKrmPodSpec psObj) | x => x) tObj)
        | x => x) specObj)) rest =
      leafAtAux ["spec"] (.obj (encodeKrmReplicaSetSpec metaName ws)) rest := by
  have hcanonLbl : ∀ (fs : KrmFields), isCanonicalWorkloadLabels fs metaName = true →
      fs = .cons workloadSelectorLabelKey (.str metaName) .nil := by
    intro fs hc; unfold isCanonicalWorkloadLabels at hc
    cases fs with
    | cons k v tail =>
      cases v <;> try cases hc
      cases tail <;> try cases hc
      simp only [Bool.and_eq_true, beq_iff_eq] at hc; rw [hc.1, hc.2]
    | nil => cases hc
  unfold decodeKrmReplicaSetSpec at hdec; simp only [bind, Except.bind] at hdec
  cases hr1 : specObj.get "replicas" with
  | none => rw [hr1] at hdec; cases hdec
  | some rv =>
    cases rv with
    | int rep =>
      rw [hr1] at hdec; dsimp only at hdec; split at hdec <;> try (cases hdec; done)
      cases hx0 : checkExtraKrmFields mode "spec" ["replicas", "selector", "template"] specObj with
      | error _ => rw [hx0] at hdec; cases hdec
      | ok d0 =>
        rw [hx0] at hdec; dsimp only at hdec
        cases hsel : specObj.get "selector" with
        | none => rw [hsel] at hdec; cases hdec
        | some selv =>
          cases selv with
          | obj selObj =>
            rw [hsel] at hdec; dsimp only at hdec
            have hAfterSel : ∀ (d1 dSel : List String),
                checkExtraKrmFields mode "spec.selector" ["matchLabels"] selObj = .ok d1 →
                (selObj.get "matchLabels" = some (.obj (.cons workloadSelectorLabelKey (.str metaName) .nil)) ∨
                  "spec.selector.matchLabels" ∈ dSel) →
                (do
                  let tmplObj : KrmFields ←
                    match specObj.get "template" with
                    | some (.obj tObj) => Except.ok tObj
                    | _ => Except.error Error.malformed
                  let d2 ← checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj
                  let d3 : List String ←
                    match tmplObj.get "metadata" with
                    | none =>
                      match mode with
                      | .strict => .error .unsupportedFeature
                      | .oracleProject => .ok ["spec.template.metadata.labels"]
                    | some (.obj tmObj) => do
                      let dtns : List String ←
                        match tmObj.get "namespace" with
                        | none => .ok []
                        | some (.str tns) =>
                          if tns != tenant then .error .tenantBoundary
                          else
                            match mode with
                            | .strict => .error .unsupportedFeature
                            | .oracleProject => .ok ["spec.template.metadata.namespace"]
                        | some _ => .error .tenantBoundary
                      let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
                      let dtl : List String ←
                        match tmObj.get "labels" with
                        | none =>
                          match mode with
                          | .strict => .error .unsupportedFeature
                          | .oracleProject => .ok ["spec.template.metadata.labels"]
                        | some (.obj tlObj) => do
                          let _ ← decodeKrmLabels tlObj
                          if !isCanonicalWorkloadLabels tlObj metaName then
                            match mode with
                            | .strict => .error .unsupportedFeature
                            | .oracleProject => .ok ["spec.template.metadata.labels"]
                          else .ok []
                        | some _ => .error .malformed
                      .ok (dtns ++ dtm ++ dtl)
                    | some _ => .error .malformed
                  let podSpecObj : KrmFields ←
                    match tmplObj.get "spec" with
                    | some (.obj ps) => .ok ps
                    | _ => .error .malformed
                  let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                  if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                    .error .refTarget
                  else
                    .ok (({ replicas := rep, template := tmpl, refs := refList } : WorkloadSpecIR), d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) = .ok (ws, dSpec) →
                ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                  leafAtAux ["spec"] (.obj (updateKrmField "template" (fun tv => match tv with
                    | .obj tObj => .obj (updateKrmField "spec" (fun psv => match psv with | .obj psObj => .obj (normKrmPodSpec psObj) | x => x) tObj)
                    | x => x) specObj)) rest =
                  leafAtAux ["spec"] (.obj (encodeKrmReplicaSetSpec metaName ws)) rest := by
              intro d1 dSel hx1 hSelOk hdec
              simp only [bind, Except.bind] at hdec
              cases htm : specObj.get "template" with
              | none => rw [htm] at hdec; cases hdec
              | some tmv =>
                cases tmv with
                | obj tmplObj =>
                  rw [htm] at hdec; dsimp only at hdec
                  have htmS := krmFldsTreeSorted_get ht htm
                  cases hx2 : checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj with
                  | error _ => rw [hx2] at hdec; cases hdec
                  | ok d2 =>
                    rw [hx2] at hdec; dsimp only at hdec
                    have hAfterTmplMeta : ∀ (d3 : List String),
                        (∀ r2, (∀ d ∈ d3, d ∈ dropped) →
                          coveredBy dropped (.field "spec" :: .field "template" :: .field "metadata" :: r2) = false →
                          (match tmplObj.get "metadata" with | some w => leafAtAux ["metadata", "template", "spec"] w r2 | none => none) =
                          leafAtAux ["metadata", "template", "spec"] (.obj (.cons "labels" (.obj (.cons workloadSelectorLabelKey (.str metaName) .nil)) .nil)) r2) →
                        (do
                          let podSpecObj : KrmFields ←
                            match tmplObj.get "spec" with
                            | some (.obj ps) => Except.ok ps
                            | _ => Except.error Error.malformed
                          let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                          if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                            Except.error Error.refTarget
                          else
                            Except.ok (({ replicas := rep, template := tmpl, refs := refList } : WorkloadSpecIR), d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) = Except.ok (ws, dSpec) →
                        ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                          leafAtAux ["spec"] (.obj (updateKrmField "template" (fun tv => match tv with
                            | .obj tObj => .obj (updateKrmField "spec" (fun psv => match psv with | .obj psObj => .obj (normKrmPodSpec psObj) | x => x) tObj)
                            | x => x) specObj)) rest =
                          leafAtAux ["spec"] (.obj (encodeKrmReplicaSetSpec metaName ws)) rest := by
                      intro d3 hTmplMetaOk hdec
                      simp only [bind, Except.bind] at hdec
                      cases hps : tmplObj.get "spec" with
                      | none => rw [hps] at hdec; cases hdec
                      | some psv =>
                        cases psv with
                        | obj podSpecObj =>
                          rw [hps] at hdec; dsimp only at hdec
                          have hpsS := krmFldsTreeSorted_get htmS.2 hps
                          cases hpod : decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj with
                          | error _ => rw [hpod] at hdec; cases hdec
                          | ok pod4 =>
                            rw [hpod] at hdec; rcases pod4 with ⟨tmpl, rls, pl0, d4⟩; dsimp only at hdec
                            have hplNone : pl0 = none := by
                              have h1 := hpod
                              unfold decodeKrmPodSpec decKrmOptPlacement at h1
                              simp only [bind, Except.bind, Bool.not_false, Bool.false_eq_true, ite_true, ite_false] at h1
                              cases h1_sg : decKrmStopGrace (podSpecObj.get "terminationGracePeriodSeconds") <;> rw [h1_sg] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              cases h1_rc : decKrmRuntimeClassRaw (podSpecObj.get "runtimeClassName") <;> rw [h1_rc] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              cases h1_rs : decKrmRestart true (podSpecObj.get "restartPolicy") <;> rw [h1_rs] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              cases h1_in : decKrmOptEmptyArr mode ("spec.template.spec" ++ ".initContainers") (podSpecObj.get "initContainers") <;> rw [h1_in] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              cases h1_ep : decKrmOptEmptyArr mode ("spec.template.spec" ++ ".ephemeralContainers") (podSpecObj.get "ephemeralContainers") <;> rw [h1_ep] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              cases h1_ex : checkExtraKrmFields mode "spec.template.spec" _ podSpecObj <;> rw [h1_ex] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              cases h1_ct : podSpecObj.get "containers" <;> rw [h1_ct] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              rename_i cv; cases cv <;> (try dsimp only at h1) <;> try (cases h1; done)
                              rename_i ca; cases ca <;> (try dsimp only at h1) <;> try (cases h1; done)
                              cases h1_p1 : parseKrmContainersPass1 [] (krmArrayToList _) <;> rw [h1_p1] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              split at h1 <;> try (cases h1; done)
                              cases h1_vo : decKrmOptVolumes mode "spec.template.spec" (podSpecObj.get "volumes") <;> rw [h1_vo] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              rename_i vp; rcases vp with ⟨dv, _⟩; try dsimp only at h1
                              cases h1_cn : decodeKrmContainersLoop mode "spec.template.spec" _ dv 0 _ <;> rw [h1_cn] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              rename_i cp; rcases cp with ⟨_, _, _⟩; try dsimp only at h1
                              cases h1_rcd : decKrmRuntimeClassDefault mode "spec.template.spec" _ <;> rw [h1_rcd] at h1 <;> (try dsimp only at h1) <;> try (cases h1; done)
                              rename_i rcp; rcases rcp with ⟨_, _⟩; try dsimp only at h1
                              simp only [Except.ok.injEq, Prod.mk.injEq] at h1
                              exact h1.2.2.1.symm
                            subst hplNone
                            split at hdec; · cases hdec
                            cases hdec
                            have hsub0 : ∀ d ∈ d0, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                            have hsub1 : ∀ d ∈ d1, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                            have hsubS : ∀ d ∈ dSel, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                            have hsub2 : ∀ d ∈ d2, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                            have hsub3 : ∀ d ∈ d3, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                            have hsub4 : ∀ d ∈ d4, d ∈ dropped := fun d hd => hsub d (by simp [hd])
                            intro rest hnotCov
                            cases rest with
                            | nil => rfl
                            | cons seg rest' =>
                              cases seg with
                              | idx _ | keyed _ => rfl
                              | field k =>
                                simp only [leafAtAux]
                                by_cases hk1 : k = "replicas"
                                · subst hk1; rw [updateKrmField_get_ne (by decide), hr1]; simp [encodeKrmReplicaSetSpec, KrmFields.get]
                                · by_cases hk2 : k = "selector"
                                  · subst hk2; rw [updateKrmField_get_ne (by decide), hsel]; simp only [encodeKrmReplicaSetSpec, KrmFields.get, (by decide : "replicas" ≠ "selector"), ite_false, ite_true]
                                    cases rest' with
                                    | nil => rfl
                                    | cons sg2 r2 =>
                                      cases sg2 with
                                      | idx _ | keyed _ => rfl
                                      | field sk =>
                                        simp only [leafAtAux]
                                        by_cases hsk : sk = "matchLabels"
                                        · subst hsk; simp only [KrmFields.get, ite_true]
                                          rcases hSelOk with hmlCan | hdropSel
                                          · rw [hmlCan]
                                          · exfalso
                                            have hcov := coveredBy_of_mem (p1 := [.field "spec", .field "selector", .field "matchLabels"]) (p2 := r2)
                                              (hsubS _ hdropSel) (by decide) (by rfl)
                                            simp only [List.cons_append, List.nil_append] at hcov
                                            rw [hnotCov] at hcov; cases hcov
                                        · simp only [KrmFields.get, Ne.symm hsk, ite_false]
                                          cases hgs : selObj.get sk with
                                          | none => rfl
                                          | some _ =>
                                            exfalso
                                            have hm := checkExtraKrmFields_mem hx1 hgs (by simp [hsk])
                                            have hjd : joinDot "spec.selector" sk = "spec.selector." ++ sk := rfl
                                            rw [hjd] at hm
                                            have hcov := coveredBy_of_mem (p1 := [.field "spec", .field "selector", .field sk]) (p2 := r2)
                                              (hsub1 _ hm) (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                              (by simp [formatLeafPath, formatLeafPathAux])
                                            simp only [List.cons_append, List.nil_append] at hcov
                                            rw [hnotCov] at hcov; cases hcov
                                  · by_cases hk3 : k = "template"
                                    · subst hk3; rw [updateKrmField_get_self, htm]
                                      simp only [Option.map_some, encodeKrmReplicaSetSpec, KrmFields.get,
                                        (by decide : "replicas" ≠ "template"), (by decide : "selector" ≠ "template"), ite_false, ite_true]
                                      cases rest' with
                                      | nil => rfl
                                      | cons sg2 r2 =>
                                        cases sg2 with
                                        | idx _ | keyed _ => rfl
                                        | field tk =>
                                          simp only [leafAtAux]
                                          by_cases htk1 : tk = "spec"
                                          · subst htk1; rw [updateKrmField_get_self, hps]
                                            simp only [Option.map_some, KrmFields.get, (by decide : "metadata" ≠ "spec"), ite_false, ite_true]
                                            exact leafAtAux_podSpec (Or.inr ⟨rfl, rfl, rfl⟩) hpsS.1 hpsS.2 hpod hsub4 r2 hnotCov
                                          · by_cases htk2 : tk = "metadata"
                                            · subst htk2; rw [updateKrmField_get_ne (by decide)]
                                              simp only [KrmFields.get, ite_true]
                                              exact hTmplMetaOk r2 hsub3 hnotCov
                                            · rw [updateKrmField_get_ne htk1]; simp only [KrmFields.get, Ne.symm htk1, Ne.symm htk2, ite_false]
                                              cases hgt : tmplObj.get tk with
                                              | none => rfl
                                              | some _ =>
                                                exfalso
                                                have hm := checkExtraKrmFields_mem hx2 hgt (by simp [htk1, htk2])
                                                have hjd : joinDot "spec.template" tk = "spec.template." ++ tk := rfl
                                                rw [hjd] at hm
                                                have hcov := coveredBy_of_mem (p1 := [.field "spec", .field "template", .field tk]) (p2 := r2)
                                                  (hsub2 _ hm) (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                                  (by simp [formatLeafPath, formatLeafPathAux])
                                                simp only [List.cons_append, List.nil_append] at hcov
                                                rw [hnotCov] at hcov; cases hcov
                                    · rw [updateKrmField_get_ne hk3]
                                      simp only [encodeKrmReplicaSetSpec, KrmFields.get, Ne.symm hk1, Ne.symm hk2, Ne.symm hk3, ite_false]
                                      cases hgs : specObj.get k with
                                      | none => rfl
                                      | some _ =>
                                        exfalso
                                        have hm := checkExtraKrmFields_mem hx0 hgs (by simp [hk1, hk2, hk3])
                                        have hjd : joinDot "spec" k = "spec." ++ k := rfl
                                        rw [hjd] at hm
                                        have hcov := coveredBy_of_mem (p1 := [.field "spec", .field k]) (p2 := rest')
                                          (hsub0 _ hm) (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                          (by simp [formatLeafPath, formatLeafPathAux])
                                        simp only [List.cons_append, List.nil_append] at hcov
                                        rw [hnotCov] at hcov; cases hcov
                        | null | bool _ | int _ | str _ | arr _ => rw [hps] at hdec; dsimp only at hdec; cases hdec
                    cases htmM : tmplObj.get "metadata" with
                    | none =>
                      rw [htmM] at hdec; dsimp only at hdec
                      cases mode with
                      | strict => cases hdec
                      | oracleProject =>
                        refine hAfterTmplMeta ["spec.template.metadata.labels"] (fun r2 hsub3 hnotCov => ?_) hdec
                        rw [htmM]; cases r2 with
                        | nil => rfl
                        | cons sg3 r3 =>
                          cases sg3 with
                          | idx _ | keyed _ => rfl
                          | field mk =>
                            simp only [leafAtAux]
                            by_cases hmk : mk = "labels"
                            · subst hmk; exfalso
                              have hcov := coveredBy_of_mem (p1 := [.field "spec", .field "template", .field "metadata", .field "labels"]) (p2 := r3)
                                (hsub3 _ List.mem_cons_self) (by decide) (by rfl)
                              simp only [List.cons_append, List.nil_append] at hcov
                              rw [hnotCov] at hcov; cases hcov
                            · simp [KrmFields.get, Ne.symm hmk]
                    | some tmmv =>
                      rw [htmM] at hdec
                      cases tmmv with
                      | obj tmObj =>
                        dsimp only at hdec
                        have hAfterDtns : ∀ (dtns : List String),
                            (tmObj.get "namespace" = none ∨ "spec.template.metadata.namespace" ∈ dtns) →
                            (do
                              let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
                              let dtl : List String ←
                                match tmObj.get "labels" with
                                | none =>
                                  match mode with
                                  | .strict => .error .unsupportedFeature
                                  | .oracleProject => .ok ["spec.template.metadata.labels"]
                                | some (.obj tlObj) => do
                                  let _ ← decodeKrmLabels tlObj
                                  if !isCanonicalWorkloadLabels tlObj metaName then
                                    match mode with
                                    | .strict => .error .unsupportedFeature
                                    | .oracleProject => .ok ["spec.template.metadata.labels"]
                                  else .ok []
                                | some _ => .error .malformed
                              let d3 := dtns ++ dtm ++ dtl
                              let podSpecObj : KrmFields ←
                                match tmplObj.get "spec" with
                                | some (.obj ps) => .ok ps
                                | _ => .error .malformed
                              let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                              if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                                .error .refTarget
                              else
                                .ok (({ replicas := rep, template := tmpl, refs := refList } : WorkloadSpecIR), d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) = .ok (ws, dSpec) →
                            ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                              leafAtAux ["spec"] (.obj (updateKrmField "template" (fun tv => match tv with
                                | .obj tObj => .obj (updateKrmField "spec" (fun psv => match psv with | .obj psObj => .obj (normKrmPodSpec psObj) | x => x) tObj)
                                | x => x) specObj)) rest =
                              leafAtAux ["spec"] (.obj (encodeKrmReplicaSetSpec metaName ws)) rest := by
                          intro dtns hnsOk hdec
                          simp only [bind, Except.bind] at hdec
                          cases hdtm : checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj with
                          | error _ => rw [hdtm] at hdec; cases hdec
                          | ok dtm =>
                            rw [hdtm] at hdec; dsimp only at hdec
                            have hMkTmMeta : ∀ (dtl : List String),
                                (tmObj.get "labels" = some (.obj (.cons workloadSelectorLabelKey (.str metaName) .nil)) ∨
                                  "spec.template.metadata.labels" ∈ dtl) →
                                ∀ r2, (∀ d ∈ dtns ++ dtm ++ dtl, d ∈ dropped) →
                                  coveredBy dropped (.field "spec" :: .field "template" :: .field "metadata" :: r2) = false →
                                  (match tmplObj.get "metadata" with | some w => leafAtAux ["metadata", "template", "spec"] w r2 | none => none) =
                                  leafAtAux ["metadata", "template", "spec"] (.obj (.cons "labels" (.obj (.cons workloadSelectorLabelKey (.str metaName) .nil)) .nil)) r2 := by
                              intro dtl htlOk r2 hsub3 hnotCov
                              rw [htmM]; cases r2 with
                              | nil => rfl
                              | cons sg3 r3 =>
                                cases sg3 with
                                | idx _ | keyed _ => rfl
                                | field mk =>
                                  simp only [leafAtAux]
                                  by_cases hmk1 : mk = "labels"
                                  · subst hmk1; simp only [KrmFields.get, ite_true]
                                    rcases htlOk with htlCan | hdropTl
                                    · rw [htlCan]
                                    · exfalso
                                      have hcov := coveredBy_of_mem (p1 := [.field "spec", .field "template", .field "metadata", .field "labels"]) (p2 := r3)
                                        (hsub3 _ (List.mem_append_right _ hdropTl)) (by decide) (by rfl)
                                      simp only [List.cons_append, List.nil_append] at hcov
                                      rw [hnotCov] at hcov; cases hcov
                                  · by_cases hmk2 : mk = "namespace"
                                    · subst hmk2; simp only [KrmFields.get, (by decide : "labels" ≠ "namespace"), ite_false]
                                      rcases hnsOk with hnsN | hdropNs
                                      · rw [hnsN]
                                      · exfalso
                                        have hcov := coveredBy_of_mem (p1 := [.field "spec", .field "template", .field "metadata", .field "namespace"]) (p2 := r3)
                                          (hsub3 _ (List.mem_append_left _ (List.mem_append_left _ hdropNs))) (by decide) (by rfl)
                                        simp only [List.cons_append, List.nil_append] at hcov
                                        rw [hnotCov] at hcov; cases hcov
                                    · simp only [KrmFields.get, Ne.symm hmk1, ite_false]
                                      cases hgm : tmObj.get mk with
                                      | none => rfl
                                      | some _ =>
                                        exfalso
                                        have hm := checkExtraKrmFields_mem hdtm hgm (by simp [hmk1, hmk2])
                                        have hjd : joinDot "spec.template.metadata" mk = "spec.template.metadata." ++ mk := rfl
                                        rw [hjd] at hm
                                        have hcov := coveredBy_of_mem (p1 := [.field "spec", .field "template", .field "metadata", .field mk]) (p2 := r3)
                                          (hsub3 _ (List.mem_append_left _ (List.mem_append_right _ hm)))
                                          (by intro h; have := congrArg String.toList h; simp [String.toList_append] at this)
                                          (by simp [formatLeafPath, formatLeafPathAux])
                                        simp only [List.cons_append, List.nil_append] at hcov
                                        rw [hnotCov] at hcov; cases hcov
                            cases htlG : tmObj.get "labels" with
                            | none =>
                              rw [htlG] at hdec; dsimp only at hdec
                              cases mode with
                              | strict => cases hdec
                              | oracleProject =>
                                exact hAfterTmplMeta (dtns ++ dtm ++ ["spec.template.metadata.labels"])
                                  (hMkTmMeta _ (Or.inr List.mem_cons_self)) hdec
                            | some tlv =>
                              rw [htlG] at hdec
                              cases tlv with
                              | obj tlObj =>
                                dsimp only at hdec
                                cases hdkl : decodeKrmLabels tlObj with
                                | error _ => rw [hdkl] at hdec; cases hdec
                                | ok _ =>
                                  rw [hdkl] at hdec; dsimp only at hdec
                                  by_cases hcanT : isCanonicalWorkloadLabels tlObj metaName = true
                                  · rw [hcanT] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                                    exact hAfterTmplMeta (dtns ++ dtm ++ [])
                                      (hMkTmMeta _ (Or.inl (by rw [htlG, hcanonLbl tlObj hcanT]))) hdec
                                  · have hcf : isCanonicalWorkloadLabels tlObj metaName = false := Bool.eq_false_iff.mpr hcanT
                                    rw [hcf] at hdec; simp only [Bool.not_false, ite_true] at hdec
                                    cases mode with
                                    | strict => cases hdec
                                    | oracleProject =>
                                      exact hAfterTmplMeta (dtns ++ dtm ++ ["spec.template.metadata.labels"])
                                        (hMkTmMeta _ (Or.inr List.mem_cons_self)) hdec
                              | null | bool _ | int _ | str _ | arr _ => dsimp only at hdec; cases hdec
                        cases hng : tmObj.get "namespace" with
                        | none =>
                          rw [hng] at hdec; dsimp only at hdec
                          exact hAfterDtns [] (Or.inl hng) hdec
                        | some nv =>
                          rw [hng] at hdec
                          cases nv with
                          | str tns =>
                            dsimp only at hdec; split at hdec; · cases hdec
                            cases mode with
                            | strict => cases hdec
                            | oracleProject => exact hAfterDtns ["spec.template.metadata.namespace"] (Or.inr List.mem_cons_self) hdec
                          | null | bool _ | int _ | arr _ | obj _ => dsimp only at hdec; cases hdec
                      | null | bool _ | int _ | str _ | arr _ => dsimp only at hdec; cases hdec
                | null | bool _ | int _ | str _ | arr _ => rw [htm] at hdec; dsimp only at hdec; cases hdec
            have hAfterMeMl : ∀ (meLen mlLen : Nat) (mlOpt : Option KrmFields),
                (∀ mlObj, mlOpt = some mlObj → selObj.get "matchLabels" = some (.obj mlObj)) →
                (if mlLen == 0 && meLen == 0 then .error .malformed
                 else do
                   let d1 ← checkExtraKrmFields mode "spec.selector" ["matchLabels"] selObj
                   let dSel : List String ←
                     match mlOpt with
                     | some mlObj =>
                       if isCanonicalWorkloadLabels mlObj metaName then .ok []
                       else
                         match mode with
                         | .strict => .error .unsupportedFeature
                         | .oracleProject => .ok ["spec.selector.matchLabels"]
                     | none =>
                       match mode with
                       | .strict => .error .unsupportedFeature
                       | .oracleProject => .ok ["spec.selector.matchLabels"]
                   let tmplObj : KrmFields ←
                     match specObj.get "template" with
                     | some (.obj tObj) => .ok tObj
                     | _ => .error .malformed
                   let d2 ← checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj
                   let d3 : List String ←
                     match tmplObj.get "metadata" with
                     | none =>
                       match mode with
                       | .strict => .error .unsupportedFeature
                       | .oracleProject => .ok ["spec.template.metadata.labels"]
                     | some (.obj tmObj) => do
                       let dtns : List String ←
                         match tmObj.get "namespace" with
                         | none => .ok []
                         | some (.str tns) =>
                           if tns != tenant then .error .tenantBoundary
                           else
                             match mode with
                             | .strict => .error .unsupportedFeature
                             | .oracleProject => .ok ["spec.template.metadata.namespace"]
                         | some _ => .error .tenantBoundary
                       let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
                       let dtl : List String ←
                         match tmObj.get "labels" with
                         | none =>
                           match mode with
                           | .strict => .error .unsupportedFeature
                           | .oracleProject => .ok ["spec.template.metadata.labels"]
                         | some (.obj tlObj) => do
                           let _ ← decodeKrmLabels tlObj
                           if !isCanonicalWorkloadLabels tlObj metaName then
                             match mode with
                             | .strict => .error .unsupportedFeature
                             | .oracleProject => .ok ["spec.template.metadata.labels"]
                           else .ok []
                         | some _ => .error .malformed
                       .ok (dtns ++ dtm ++ dtl)
                     | some _ => .error .malformed
                   let podSpecObj : KrmFields ←
                     match tmplObj.get "spec" with
                     | some (.obj ps) => .ok ps
                     | _ => .error .malformed
                   let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                   if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                     .error .refTarget
                   else
                     .ok (({ replicas := rep, template := tmpl, refs := refList } : WorkloadSpecIR), d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) = .ok (ws, dSpec) →
                ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                  leafAtAux ["spec"] (.obj (updateKrmField "template" (fun tv => match tv with
                    | .obj tObj => .obj (updateKrmField "spec" (fun psv => match psv with | .obj psObj => .obj (normKrmPodSpec psObj) | x => x) tObj)
                    | x => x) specObj)) rest =
                  leafAtAux ["spec"] (.obj (encodeKrmReplicaSetSpec metaName ws)) rest := by
              intro meLen mlLen mlOpt hmlOptOk hdec
              split at hdec; · cases hdec
              simp only [bind, Except.bind] at hdec
              cases hx1 : checkExtraKrmFields mode "spec.selector" ["matchLabels"] selObj with
              | error _ => rw [hx1] at hdec; cases hdec
              | ok d1 =>
                rw [hx1] at hdec; dsimp only at hdec
                cases hmlC : mlOpt with
                | none =>
                  rw [hmlC] at hdec; dsimp only at hdec
                  cases mode with
                  | strict => cases hdec
                  | oracleProject => exact hAfterSel d1 ["spec.selector.matchLabels"] hx1 (Or.inr List.mem_cons_self) hdec
                | some mlObj =>
                  rw [hmlC] at hdec; dsimp only at hdec
                  by_cases hcanM : isCanonicalWorkloadLabels mlObj metaName = true
                  · rw [hcanM] at hdec; simp only [ite_true] at hdec
                    exact hAfterSel d1 [] hx1 (Or.inl (by rw [hmlOptOk mlObj hmlC, hcanonLbl mlObj hcanM])) hdec
                  · have hcf : isCanonicalWorkloadLabels mlObj metaName = false := Bool.eq_false_iff.mpr hcanM
                    rw [hcf] at hdec; simp only [Bool.false_eq_true, ite_false] at hdec
                    cases mode with
                    | strict => cases hdec
                    | oracleProject => exact hAfterSel d1 ["spec.selector.matchLabels"] hx1 (Or.inr List.mem_cons_self) hdec
            have hAfterMe : ∀ (meLen : Nat),
                (do
                  let (mlOpt, mlLen) : Option KrmFields × Nat ←
                    match selObj.get "matchLabels" with
                    | none => Except.ok (none, 0)
                    | some (.obj mlObj) => do
                      let _ ← decodeKrmLabels mlObj
                      Except.ok (some mlObj, mlObj.length)
                    | some _ => Except.error Error.malformed
                  if mlLen == 0 && meLen == 0 then .error .malformed
                  else do
                    let d1 ← checkExtraKrmFields mode "spec.selector" ["matchLabels"] selObj
                    let dSel : List String ←
                      match mlOpt with
                      | some mlObj =>
                        if isCanonicalWorkloadLabels mlObj metaName then .ok []
                        else
                          match mode with
                          | .strict => .error .unsupportedFeature
                          | .oracleProject => .ok ["spec.selector.matchLabels"]
                      | none =>
                        match mode with
                        | .strict => .error .unsupportedFeature
                        | .oracleProject => .ok ["spec.selector.matchLabels"]
                    let tmplObj : KrmFields ←
                      match specObj.get "template" with
                      | some (.obj tObj) => .ok tObj
                      | _ => .error .malformed
                    let d2 ← checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj
                    let d3 : List String ←
                      match tmplObj.get "metadata" with
                      | none =>
                        match mode with
                        | .strict => .error .unsupportedFeature
                        | .oracleProject => .ok ["spec.template.metadata.labels"]
                      | some (.obj tmObj) => do
                        let dtns : List String ←
                          match tmObj.get "namespace" with
                          | none => .ok []
                          | some (.str tns) =>
                            if tns != tenant then .error .tenantBoundary
                            else
                              match mode with
                              | .strict => .error .unsupportedFeature
                              | .oracleProject => .ok ["spec.template.metadata.namespace"]
                          | some _ => .error .tenantBoundary
                        let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
                        let dtl : List String ←
                          match tmObj.get "labels" with
                          | none =>
                            match mode with
                            | .strict => .error .unsupportedFeature
                            | .oracleProject => .ok ["spec.template.metadata.labels"]
                          | some (.obj tlObj) => do
                            let _ ← decodeKrmLabels tlObj
                            if !isCanonicalWorkloadLabels tlObj metaName then
                              match mode with
                              | .strict => .error .unsupportedFeature
                              | .oracleProject => .ok ["spec.template.metadata.labels"]
                            else .ok []
                          | some _ => .error .malformed
                        .ok (dtns ++ dtm ++ dtl)
                      | some _ => .error .malformed
                    let podSpecObj : KrmFields ←
                      match tmplObj.get "spec" with
                      | some (.obj ps) => .ok ps
                      | _ => .error .malformed
                    let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
                    if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
                      .error .refTarget
                    else
                      .ok (({ replicas := rep, template := tmpl, refs := refList } : WorkloadSpecIR), d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)) = .ok (ws, dSpec) →
                ∀ rest, coveredBy dropped (.field "spec" :: rest) = false →
                  leafAtAux ["spec"] (.obj (updateKrmField "template" (fun tv => match tv with
                    | .obj tObj => .obj (updateKrmField "spec" (fun psv => match psv with | .obj psObj => .obj (normKrmPodSpec psObj) | x => x) tObj)
                    | x => x) specObj)) rest =
                  leafAtAux ["spec"] (.obj (encodeKrmReplicaSetSpec metaName ws)) rest := by
              intro meLen hdec
              simp only [bind, Except.bind] at hdec
              cases hgml : selObj.get "matchLabels" with
              | none => rw [hgml] at hdec; (try dsimp only at hdec); exact hAfterMeMl meLen 0 none (fun _ h => by cases h) hdec
              | some mlv =>
                rw [hgml] at hdec
                cases mlv with
                | obj mlObj =>
                  try dsimp only at hdec
                  cases hdl : decodeKrmLabels mlObj with
                  | error _ => rw [hdl] at hdec; cases hdec
                  | ok _ =>
                    rw [hdl] at hdec; try dsimp only at hdec
                    exact hAfterMeMl meLen mlObj.length (some mlObj) (fun m hm => by cases hm; exact hgml) hdec
                | null | bool _ | int _ | str _ | arr _ => (try dsimp only at hdec); cases hdec
            cases hme : selObj.get "matchExpressions" with
            | none => rw [hme] at hdec; (try dsimp only at hdec); exact hAfterMe 0 hdec
            | some mev =>
              rw [hme] at hdec
              cases mev with
              | arr arr => (try dsimp only at hdec); exact hAfterMe (krmArrayToList arr).length hdec
              | null | bool _ | int _ | str _ | obj _ => (try dsimp only at hdec); cases hdec
          | null | bool _ | int _ | str _ | arr _ => rw [hsel] at hdec; (try dsimp only at hdec); cases hdec
    | null | bool _ | str _ | arr _ | obj _ => rw [hr1] at hdec; (try dsimp only at hdec); cases hdec


end Nayutar.K8sMap.Proof
