import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.ValidIR

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof


theorem decodeKrmLabels_valid : ∀ {fs : KrmFields} {xs : List (String × String)},
    krmFieldsSorted fs → decodeKrmLabels fs = .ok xs →
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
    (∀ p ∈ xs, utf8ByteLen p.2 ≤ krmLabelValueMaxLength) ∧
    (∀ p ∈ xs, fs.get p.1 = some (.str p.2))
  | .nil, xs, _, h => by
    simp only [decodeKrmLabels, Except.ok.injEq] at h; subst h
    exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | .cons k v rest, xs, hs, h => by
    cases v with
    | str s =>
      simp only [decodeKrmLabels] at h
      split at h
      · cases h
      · rename_i hlen
        simp only [bind, Except.bind] at h
        cases htl : decodeKrmLabels rest with
        | error _ => rw [htl] at h; cases h
        | ok tl =>
          rw [htl] at h; cases h
          obtain ⟨ihpw, ihlen, ihget⟩ := decodeKrmLabels_valid hs.2 htl
          refine ⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, ?_, ?_⟩
          · intro p hp
            exact krmAllGt_mem_key_lt hs.1 (ihget p hp)
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpt
            · dsimp only; omega
            · exact ihlen p hpt
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpt
            · simp [KrmFields.get]
            · have hg := ihget p hpt
              have hne : k ≠ p.1 := strLt_ne (krmAllGt_mem_key_lt hs.1 hg)
              simp [KrmFields.get, hne, hg]
    | null | bool _ | int _ | arr _ | obj _ => simp [decodeKrmLabels] at h

theorem decodeKrmKV_valid {ck : String → Bool} : ∀ {fs : KrmFields} {xs : List (String × String)},
    krmFieldsSorted fs → decodeKrmKV ck fs = .ok xs →
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
    (∀ p ∈ xs, ck p.1 = true) ∧
    (∀ p ∈ xs, fs.get p.1 = some (.str p.2))
  | .nil, xs, _, h => by
    simp only [decodeKrmKV, Except.ok.injEq] at h; subst h
    exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | .cons k v rest, xs, hs, h => by
    simp only [decodeKrmKV] at h
    split at h
    · cases h
    · rename_i hck
      have hck' : ck k = true := by simpa using hck
      cases v with
      | str s =>
        simp only [bind, Except.bind] at h
        cases htl : decodeKrmKV ck rest with
        | error _ => rw [htl] at h; cases h
        | ok tl =>
          rw [htl] at h; cases h
          obtain ⟨ihpw, ihck, ihget⟩ := decodeKrmKV_valid hs.2 htl
          refine ⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, ?_, ?_⟩
          · intro p hp; exact krmAllGt_mem_key_lt hs.1 (ihget p hp)
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpt
            · exact hck'
            · exact ihck p hpt
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpt
            · simp [KrmFields.get]
            · have hg := ihget p hpt
              have hne : k ≠ p.1 := strLt_ne (krmAllGt_mem_key_lt hs.1 hg)
              simp [KrmFields.get, hne, hg]
      | null | bool _ | int _ | arr _ | obj _ => cases h

theorem decodeKrmSecretDataMap_valid {mode : Mode} :
    ∀ {fs : KrmFields} {xs : List (String × String)} {dr : List String},
    krmFieldsSorted fs → decodeKrmSecretDataMap mode fs = .ok (xs, dr) →
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
    (∀ p ∈ xs, isDataKey p.1 = true) ∧
    (∀ p ∈ xs, ∃ s, fs.get p.1 = some (.str s) ∧ encodeCanonicalBase64 p.2 = s)
  | .nil, xs, dr, _, h => by
    simp only [decodeKrmSecretDataMap, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | .cons k v rest, xs, dr, hs, h => by
    simp only [decodeKrmSecretDataMap] at h
    split at h
    · cases h
    · rename_i hdk
      have hdk' : isDataKey k = true := by simpa using hdk
      cases v with
      | str sv =>
        dsimp only at h
        cases hb64 : decodeStrictCanonicalBase64 sv with
        | none => rw [hb64] at h; cases h
        | some bs =>
          rw [hb64] at h; dsimp only at h
          cases hu8 : utf8DecodeChars bs with
          | none =>
            rw [hu8] at h
            cases mode with
            | strict => cases h
            | oracleProject =>
              simp only [bind, Except.bind] at h
              cases htl : decodeKrmSecretDataMap .oracleProject rest with
              | error _ => rw [htl] at h; cases h
              | ok pair =>
                rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
                obtain ⟨ihpw, ihdk, ihget⟩ := decodeKrmSecretDataMap_valid hs.2 htl
                refine ⟨ihpw, ihdk, fun p hp => ?_⟩
                obtain ⟨s, hg, hrt⟩ := ihget p hp
                have hne : k ≠ p.1 := strLt_ne (krmAllGt_mem_key_lt hs.1 hg)
                exact ⟨s, by simp [KrmFields.get, hne, hg], hrt⟩
          | some cs =>
            rw [hu8] at h
            simp only [bind, Except.bind] at h
            cases htl : decodeKrmSecretDataMap mode rest with
            | error _ => rw [htl] at h; cases h
            | ok pair =>
              rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
              obtain ⟨ihpw, ihdk, ihget⟩ := decodeKrmSecretDataMap_valid hs.2 htl
              refine ⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, ?_, ?_⟩
              · intro p hp
                obtain ⟨_, hg, _⟩ := ihget p hp
                exact krmAllGt_mem_key_lt hs.1 hg
              · intro p hp
                rcases List.mem_cons.mp hp with rfl | hpt
                · exact hdk'
                · exact ihdk p hpt
              · intro p hp
                rcases List.mem_cons.mp hp with rfl | hpt
                · exact ⟨sv, by simp [KrmFields.get], secret_b64_rt_decode hb64 hu8⟩
                · obtain ⟨s, hg, hrt⟩ := ihget p hpt
                  have hne : k ≠ p.1 := strLt_ne (krmAllGt_mem_key_lt hs.1 hg)
                  exact ⟨s, by simp [KrmFields.get, hne, hg], hrt⟩
      | null | bool _ | int _ | arr _ | obj _ => cases h

theorem decodeKrmMetadata_valid {mode : Mode} {rKind : ResourceKind} {m : KrmFields}
    {tenant : String} {envMeta : MetaIR} {owner : Option String} {dMeta : List String}
    (_ : krmFieldsSorted m) (ht : krmFldsTreeSorted m)
    (h : decodeKrmMetadata mode rKind m = .ok (tenant, envMeta, owner, dMeta)) :
    Nayutar.Netpol.isValidTenantName tenant = true ∧
    envMeta.kind = rKind ∧
    ValidMeta envMeta := by
  unfold decodeKrmMetadata at h
  simp only [bind, Except.bind] at h
  cases hns : m.get "namespace" with
  | none => rw [hns] at h; cases h
  | some nsv =>
    cases nsv with
    | str ns =>
      rw [hns] at h; dsimp only at h
      split at h
      · rename_i hten
        cases hnm : m.get "name" with
        | none => rw [hnm] at h; cases h
        | some nmv =>
          cases nmv with
          | str nm =>
            rw [hnm] at h; dsimp only at h
            split at h
            · rename_i hkeyOk
              split at h
              · cases h
              · rename_i hnotDD
                cases hx : checkExtraKrmFields mode "metadata" _ m with
                | error _ => rw [hx] at h; cases h
                | ok d0 =>
                  rw [hx] at h; dsimp only at h
                  cases hl : decKrmOptLabels (m.get "labels") with
                  | error _ => rw [hl] at h; cases h
                  | ok labs =>
                    rw [hl] at h; dsimp only at h
                    cases hu : decKrmOptUID (m.get "uid") with
                    | error _ => rw [hu] at h; cases h
                    | ok uid =>
                      rw [hu] at h; dsimp only at h
                      cases hg : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (m.get "generation") with
                      | error _ => rw [hg] at h; cases h
                      | ok gen =>
                        rw [hg] at h; dsimp only at h
                        cases hr : decKrmOptRev (m.get "resourceVersion") with
                        | error _ => rw [hr] at h; cases h
                        | ok rev =>
                          rw [hr] at h; dsimp only at h
                          cases ho : decKrmOptOwnerRef mode rKind (m.get "ownerReferences") with
                          | error _ => rw [ho] at h; cases h
                          | ok op =>
                            rw [ho] at h; rcases op with ⟨own, d1⟩; cases h
                            have hlabV : labs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
                                ∀ p ∈ labs, utf8ByteLen p.2 ≤ krmLabelValueMaxLength := by
                              cases hlg : m.get "labels" with
                              | none => rw [hlg] at hl; cases hl; exact ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
                              | some lv =>
                                rw [hlg] at hl
                                cases lv with
                                | obj lfs =>
                                  have hlt := krmFldsTreeSorted_get ht hlg
                                  have hv := decodeKrmLabels_valid hlt.1 hl
                                  exact ⟨hv.1, hv.2.1⟩
                                | null | bool _ | int _ | str _ | arr _ => cases hl
                            have huidV : ∀ u, uid = some u → Nayutar.Envelope.isUID u = true := by
                              intro u hueq
                              cases hug : m.get "uid" with
                              | none => rw [hug] at hu; cases hu; cases hueq
                              | some uv =>
                                rw [hug] at hu
                                cases uv with
                                | str s =>
                                  simp only [decKrmOptUID] at hu; split at hu
                                  · cases hu; cases hueq; assumption
                                  · cases hu
                                | null | bool _ | int _ | arr _ | obj _ => cases hu
                            have hgenV : ∀ g, gen = some g → 1 ≤ g ∧ g ≤ Nayutar.OrderedSet.maxInt64 := by
                              intro g hgeq
                              cases hgg : m.get "generation" with
                              | none => rw [hgg] at hg; cases hg; cases hgeq
                              | some gv =>
                                rw [hgg] at hg
                                cases gv with
                                | int n =>
                                  simp only [decKrmOptIntRange] at hg; split at hg
                                  · rename_i hrng; cases hg; cases hgeq; exact decide_eq_true_eq.mp hrng
                                  · cases hg
                                | null | bool _ | str _ | arr _ | obj _ => cases hg
                            have hrevV : ∀ r, rev = some r → 1 ≤ r ∧ r ≤ Nayutar.OrderedSet.maxInt64 := by
                              intro r hreq
                              cases hrg : m.get "resourceVersion" with
                              | none => rw [hrg] at hr; cases hr; cases hreq
                              | some rv =>
                                rw [hrg] at hr
                                cases rv with
                                | str s =>
                                  simp only [decKrmOptRev] at hr
                                  cases hp : parsePosIntStr s with
                                  | none => rw [hp] at hr; cases hr
                                  | some n =>
                                    rw [hp] at hr; cases hr; cases hreq
                                    exact (posIntToStr_of_parsePosIntStr hp).2
                                | null | bool _ | int _ | arr _ | obj _ => cases hr
                            exact ⟨hten, rfl, ⟨hkeyOk, by simpa using hnotDD, hlabV.1, hlabV.2, huidV, hgenV, hrevV⟩⟩
            · cases h
          | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at h; cases h
      · cases h
    | null | bool _ | int _ | arr _ | obj _ => rw [hns] at h; cases h

theorem parseRel_empty_name_none (tk : RefTargetKind) :
    Nayutar.Keyspace.parseRel "t" s!"ref/{tk.qkind}/{""}/k/n" = none := by
  cases tk <;> decide

theorem decodeKrmKeyRefObj_valid {mode : Mode} {path envName : String} {tk : RefTargetKind}
    {refObj : KrmFields} {r : RefIR} {d : List String}
    (_ : isDataKey envName = true)
    (h : decodeKrmKeyRefObj mode path envName tk refObj = .ok (r, d)) :
    r.key = envName ∧ r.targetKind = tk ∧ r.targetName ≠ "" ∧ r.targetName.toList.contains '/' = false ∧
    ∃ dk, r.dataKey = some dk ∧ isDataKey dk = true ∧
      ∃ p, Nayutar.Refs.parse [tk.qkind, r.targetName, "spec", "data", dk] = some p ∧
        p.obj = { group := "core", kind := tk.qkind, name := r.targetName } ∧
        p.leaf = ["spec", "data", dk] := by
  unfold decodeKrmKeyRefObj at h
  split at h
  · cases h
  · simp only [bind, Except.bind] at h
    cases hx : checkExtraKrmFields mode path ["key", "name"] refObj with
    | error _ => rw [hx] at h; cases h
    | ok d0 =>
      rw [hx] at h; dsimp only at h
      cases hn : refObj.get "name" with
      | none => rw [hn] at h; cases h
      | some nv =>
        cases nv with
        | str n =>
          cases hk : refObj.get "key" with
          | none => rw [hn, hk] at h; cases h
          | some kv =>
            cases kv with
            | str k =>
              rw [hn, hk] at h; dsimp only at h
              split at h
              · cases h
              · rename_i hnoSlash
                split at h
                · cases h
                · rename_i hdk
                  have hdk' : isDataKey k = true := by simpa using hdk
                  cases hp : Nayutar.Refs.parse [tk.qkind, n, "spec", "data", k] with
                  | none => rw [hp] at h; cases h
                  | some p =>
                    rw [hp] at h; dsimp only at h
                    split at h
                    · rename_i hchk
                      cases h
                      simp only [Bool.and_eq_true, beq_iff_eq] at hchk
                      obtain ⟨⟨⟨hgrp, hknd⟩, hnm⟩, hlf⟩ := hchk
                      have hne : n ≠ "" := by
                        intro heq; subst heq
                        unfold Nayutar.Refs.parse at hp; dsimp only at hp
                        rw [parseRel_empty_name_none tk] at hp; cases hp
                      have hobj : p.obj = { group := "core", kind := tk.qkind, name := n } := by
                        cases hpo : p.obj with
                        | mk g kk nn => rw [hpo] at hgrp hknd hnm; dsimp only at hgrp hknd hnm; subst hgrp; subst hknd; subst hnm; rfl
                      exact ⟨rfl, rfl, hne, Bool.eq_false_iff.mpr hnoSlash, k, rfl, hdk', p, hp, hobj, hlf⟩
                    · cases h
            | null | bool _ | int _ | arr _ | obj _ => rw [hn, hk] at h; cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [hn] at h; cases h

theorem decodeKrmObjRef_valid {mode : Mode} {path key : String} {tk : RefTargetKind}
    {refObj : KrmFields} {r : RefIR} {d : List String}
    (h : decodeKrmObjRef mode path key tk refObj = .ok (r, d)) :
    r.key = key ∧ r.targetKind = tk ∧ r.targetName ≠ "" ∧ r.targetName.toList.contains '/' = false ∧
    r.dataKey = none ∧
    ∃ p, Nayutar.Refs.parse [tk.qkind, r.targetName] = some p ∧
      p.obj = { group := "core", kind := tk.qkind, name := r.targetName } ∧
      p.leaf = [] := by
  unfold decodeKrmObjRef at h
  split at h
  · cases h
  · simp only [bind, Except.bind] at h
    cases hx : checkExtraKrmFields mode path ["name"] refObj with
    | error _ => rw [hx] at h; cases h
    | ok d0 =>
      rw [hx] at h; dsimp only at h
      cases hn : refObj.get "name" with
      | none => rw [hn] at h; cases h
      | some nv =>
        cases nv with
        | str n =>
          rw [hn] at h; dsimp only at h
          split at h
          · cases h
          · rename_i hnoSlash
            cases hp : Nayutar.Refs.parse [tk.qkind, n] with
            | none => rw [hp] at h; cases h
            | some p =>
              rw [hp] at h; dsimp only at h
              split at h
              · rename_i hchk
                cases h
                simp only [Bool.and_eq_true, beq_iff_eq, List.isEmpty_iff] at hchk
                obtain ⟨⟨⟨hgrp, hknd⟩, hnm⟩, hlf⟩ := hchk
                have hne : n ≠ "" := by
                  intro heq; subst heq
                  unfold Nayutar.Refs.parse at hp; dsimp only at hp
                  rw [parseRel_empty_name_none tk] at hp; cases hp
                have hobj : p.obj = { group := "core", kind := tk.qkind, name := n } := by
                  cases hpo : p.obj with
                  | mk g kk nn => rw [hpo] at hgrp hknd hnm; dsimp only at hgrp hknd hnm; subst hgrp; subst hknd; subst hnm; rfl
                exact ⟨rfl, rfl, hne, Bool.eq_false_iff.mpr hnoSlash, rfl, p, hp, hobj, hlf⟩
              · cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [hn] at h; cases h

theorem decodeKrmEnvAux_valid {mode : Mode} {pfx : String} {allowRefs : Bool} :
    ∀ {seen : List String} {items : List KrmValue} {ep : List (String × String)} {er : List RefIR} {dr : List String},
    decodeKrmEnvAux mode pfx allowRefs seen items = .ok (ep, er, dr) →
    (ep.map Prod.fst).Nodup ∧
    (er.map RefIR.key).Nodup ∧
    (∀ k ∈ ep.map Prod.fst, k ∉ seen) ∧
    (∀ k ∈ er.map RefIR.key, k ∉ seen) ∧
    (∀ k ∈ er.map RefIR.key, k ∉ ep.map Prod.fst) ∧
    (∀ p ∈ ep, isEnvKey p.1 = true ∧ containsDollarParen p.2 = false) ∧
    (∀ r ∈ er, ValidRef (ep.map Prod.fst) r) ∧
    (allowRefs = false → er = [])
  | _, [], ep, er, dr, h => by
    simp only [decodeKrmEnvAux, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl, rfl⟩
    exact ⟨List.Pairwise.nil, List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => (nomatch hm),
      fun _ hm => (nomatch hm), fun _ hm => (nomatch hm), fun _ hm => (nomatch hm), fun _ => rfl⟩
  | seen, it :: rest, ep, er, dr, h => by
    cases it with
    | obj eObj =>
      simp only [decodeKrmEnvAux, bind, Except.bind] at h
      cases hnm : eObj.get "name" with
      | none => rw [hnm] at h; cases h
      | some nv =>
        cases nv with
        | str name =>
          rw [hnm] at h; dsimp only at h
          split at h
          · cases h
          · rename_i hnotSeen
            have hnotSeen' : name ∉ seen := by simpa [list_contains_eq_false_iff] using hnotSeen
            cases hv : eObj.get "value" with
            | some vv =>
              cases hvf : eObj.get "valueFrom" with
              | some _ => rw [hv, hvf] at h; cases h
              | none =>
                rw [hv, hvf] at h; dsimp only at h
                split at h
                · cases h
                · rename_i hek
                  have hek' : isEnvKey name = true := by simpa using hek
                  cases vv with
                  | str valStr =>
                    dsimp only at h
                    split at h
                    · cases mode with
                      | strict => cases h
                      | oracleProject =>
                        cases htl : decodeKrmEnvAux .oracleProject pfx allowRefs (name :: seen) rest with
                        | error _ => rw [htl] at h; cases h
                        | ok t3 =>
                          rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                          obtain ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩ := decodeKrmEnvAux_valid htl
                          exact ⟨h1, h2, fun k hk hs => h3 k hk (List.mem_cons_of_mem name hs),
                            fun k hk hs => h4 k hk (List.mem_cons_of_mem name hs), h5, h6, h7, h8⟩
                    · rename_i hndol
                      have hndol' : containsDollarParen valStr = false := by simpa using hndol
                      cases hx : checkExtraKrmFields mode (pfx ++ "." ++ name) ["name", "value", "valueFrom"] eObj with
                      | error _ => rw [hx] at h; cases h
                      | ok d0 =>
                        rw [hx] at h; dsimp only at h
                        cases htl : decodeKrmEnvAux mode pfx allowRefs (name :: seen) rest with
                        | error _ => rw [htl] at h; cases h
                        | ok t3 =>
                          rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                          obtain ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩ := decodeKrmEnvAux_valid htl
                          refine ⟨List.nodup_cons.mpr ⟨fun hm => h3 name hm List.mem_cons_self, h1⟩, h2, ?_, ?_, ?_, ?_, ?_, h8⟩
                          · intro k hk
                            rcases List.mem_cons.mp hk with rfl | hkt
                            · exact hnotSeen'
                            · exact fun hs => h3 k hkt (List.mem_cons_of_mem name hs)
                          · intro k hk hs; exact h4 k hk (List.mem_cons_of_mem name hs)
                          · intro k hk hm
                            rcases List.mem_cons.mp hm with rfl | hmt
                            · exact h4 k hk List.mem_cons_self
                            · exact h5 k hk hmt
                          · intro p hp
                            rcases List.mem_cons.mp hp with rfl | hpt
                            · exact ⟨hek', hndol'⟩
                            · exact h6 p hpt
                          · intro r hr
                            have hvr := h7 r hr
                            refine ⟨hvr.1, hvr.2.1, hvr.2.2.1, ?_⟩
                            have hv4 := hvr.2.2.2
                            cases hdk : r.dataKey with
                            | none => rw [hdk] at hv4; exact hv4
                            | some dk =>
                              rw [hdk] at hv4
                              refine ⟨hv4.1, hv4.2.1, fun hm => ?_⟩
                              rcases List.mem_cons.mp hm with heq | hmt
                              · exact h4 r.key (List.mem_map.mpr ⟨r, hr, rfl⟩) (heq ▸ List.mem_cons_self)
                              · exact hv4.2.2 hmt
                  | null | bool _ | int _ | arr _ | obj _ => cases h
            | none =>
              cases hvf : eObj.get "valueFrom" with
              | none =>
                rw [hv, hvf] at h; dsimp only at h
                split at h
                · cases h
                · rename_i hek
                  have hek' : isEnvKey name = true := by simpa using hek
                  have hndol' : containsDollarParen krmDefaultEnvVarValue = false := rfl
                  simp only [hndol', Bool.false_eq_true, ite_false] at h
                  cases hx : checkExtraKrmFields mode (pfx ++ "." ++ name) ["name", "value", "valueFrom"] eObj with
                  | error _ => rw [hx] at h; cases h
                  | ok d0 =>
                    rw [hx] at h; dsimp only at h
                    cases htl : decodeKrmEnvAux mode pfx allowRefs (name :: seen) rest with
                    | error _ => rw [htl] at h; cases h
                    | ok t3 =>
                      rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                      obtain ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩ := decodeKrmEnvAux_valid htl
                      refine ⟨List.nodup_cons.mpr ⟨fun hm => h3 name hm List.mem_cons_self, h1⟩, h2, ?_, ?_, ?_, ?_, ?_, h8⟩
                      · intro k hk
                        rcases List.mem_cons.mp hk with rfl | hkt
                        · exact hnotSeen'
                        · exact fun hs => h3 k hkt (List.mem_cons_of_mem name hs)
                      · intro k hk hs; exact h4 k hk (List.mem_cons_of_mem name hs)
                      · intro k hk hm
                        rcases List.mem_cons.mp hm with rfl | hmt
                        · exact h4 k hk List.mem_cons_self
                        · exact h5 k hk hmt
                      · intro p hp
                        rcases List.mem_cons.mp hp with rfl | hpt
                        · exact ⟨hek', hndol'⟩
                        · exact h6 p hpt
                      · intro r hr
                        have hvr := h7 r hr
                        refine ⟨hvr.1, hvr.2.1, hvr.2.2.1, ?_⟩
                        have hv4 := hvr.2.2.2
                        cases hdk : r.dataKey with
                        | none => rw [hdk] at hv4; exact hv4
                        | some dk =>
                          rw [hdk] at hv4
                          refine ⟨hv4.1, hv4.2.1, fun hm => ?_⟩
                          rcases List.mem_cons.mp hm with heq | hmt
                          · exact h4 r.key (List.mem_map.mpr ⟨r, hr, rfl⟩) (heq ▸ List.mem_cons_self)
                          · exact hv4.2.2 hmt
              | some vfv =>
                rw [hv, hvf] at h
                cases vfv with
                | obj vfObj =>
                  dsimp only at h
                  split at h
                  · cases h
                  · rename_i hdk
                    have hdk' : isDataKey name = true := by simpa using hdk
                    cases hx : checkExtraKrmFields mode (pfx ++ "." ++ name) ["name", "value", "valueFrom"] eObj with
                    | error _ => rw [hx] at h; cases h
                    | ok d0 =>
                      rw [hx] at h; dsimp only at h
                      cases har : allowRefs with
                      | false =>
                        rw [har] at h; simp only [Bool.not_false, ite_true] at h
                        cases hvv : validateKrmMultiValueFrom mode (pfx ++ "." ++ name ++ ".valueFrom") vfObj with
                        | error _ => rw [hvv] at h; cases h
                        | ok _ =>
                          rw [hvv] at h; dsimp only at h
                          cases mode with
                          | strict => cases h
                          | oracleProject =>
                            cases htl : decodeKrmEnvAux .oracleProject pfx false (name :: seen) rest with
                            | error _ => rw [htl] at h; cases h
                            | ok t3 =>
                              rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                              obtain ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩ := decodeKrmEnvAux_valid htl
                              exact ⟨h1, h2, fun k hk hs => h3 k hk (List.mem_cons_of_mem name hs),
                                fun k hk hs => h4 k hk (List.mem_cons_of_mem name hs), h5, h6, h7, h8⟩
                      | true =>
                        rw [har] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
                        cases hvfD : decodeKrmValueFrom mode (pfx ++ "." ++ name ++ ".valueFrom") name vfObj with
                        | error _ => rw [hvfD] at h; cases h
                        | ok rp =>
                          rw [hvfD] at h; rcases rp with ⟨r0, d1⟩; dsimp only at h
                          cases htl : decodeKrmEnvAux mode pfx true (name :: seen) rest with
                          | error _ => rw [htl] at h; cases h
                          | ok t3 =>
                            rw [htl] at h; rcases t3 with ⟨ep', er', dr'⟩; cases h
                            obtain ⟨h1, h2, h3, h4, h5, h6, h7, _⟩ := decodeKrmEnvAux_valid htl
                            have hr0V : r0.key = name ∧ r0.targetName ≠ "" ∧ r0.targetName.toList.contains '/' = false ∧
                                ∃ dk, r0.dataKey = some dk ∧ isDataKey dk = true ∧
                                  ∃ p, Nayutar.Refs.parse [r0.targetKind.qkind, r0.targetName, "spec", "data", dk] = some p ∧
                                    p.obj = { group := "core", kind := r0.targetKind.qkind, name := r0.targetName } ∧
                                    p.leaf = ["spec", "data", dk] := by
                              unfold decodeKrmValueFrom at hvfD
                              split at hvfD
                              · cases hvfD
                              · cases hs1 : vfObj.get "secretKeyRef" with
                                | some sv1 =>
                                  cases hs2 : vfObj.get "configMapKeyRef" with
                                  | some _ => rw [hs1, hs2] at hvfD; cases sv1 <;> ((try dsimp only at hvfD); cases hvfD)
                                  | none =>
                                    rw [hs1, hs2] at hvfD
                                    cases sv1 with
                                    | obj refObj =>
                                      dsimp only at hvfD
                                      obtain ⟨ha, hb, hc, hd, dk, he, hf, p, hp, ho, hl⟩ := decodeKrmKeyRefObj_valid hdk' hvfD
                                      rw [← hb] at hp ho
                                      exact ⟨ha, hc, hd, dk, he, hf, p, hp, ho, hl⟩
                                    | null | bool _ | int _ | str _ | arr _ => dsimp only at hvfD; cases hvfD
                                | none =>
                                  cases hs2 : vfObj.get "configMapKeyRef" with
                                  | none => rw [hs1, hs2] at hvfD; dsimp only at hvfD; cases hvfD
                                  | some sv2 =>
                                    rw [hs1, hs2] at hvfD
                                    cases sv2 with
                                    | obj refObj =>
                                      dsimp only at hvfD
                                      obtain ⟨ha, hb, hc, hd, dk, he, hf, p, hp, ho, hl⟩ := decodeKrmKeyRefObj_valid hdk' hvfD
                                      rw [← hb] at hp ho
                                      exact ⟨ha, hc, hd, dk, he, hf, p, hp, ho, hl⟩
                                    | null | bool _ | int _ | str _ | arr _ => dsimp only at hvfD; cases hvfD
                            obtain ⟨hr0k, hr0ne, hr0ns, dk, hr0dk, hdkOk, p, hp, ho, hl⟩ := hr0V
                            refine ⟨h1, List.nodup_cons.mpr ⟨fun hm => h4 r0.key hm (hr0k ▸ List.mem_cons_self), h2⟩,
                              fun k hk hs => h3 k hk (List.mem_cons_of_mem name hs), ?_, ?_, h6, ?_, fun hc => by cases hc⟩
                            · intro k hk
                              rcases List.mem_cons.mp hk with rfl | hkt
                              · rw [hr0k]; exact hnotSeen'
                              · exact fun hs => h4 k hkt (List.mem_cons_of_mem name hs)
                            · intro k hk
                              rcases List.mem_cons.mp hk with rfl | hkt
                              · intro hm; exact h3 r0.key hm (hr0k ▸ List.mem_cons_self)
                              · exact h5 k hkt
                            · intro r hr
                              rcases List.mem_cons.mp hr with rfl | hrt
                              · refine ⟨by rw [hr0k]; exact hdk', hr0ne, hr0ns, ?_⟩
                                rw [hr0dk]
                                exact ⟨hdkOk, ⟨p, hp, ho, hl⟩, fun hm => h3 r.key hm (hr0k ▸ List.mem_cons_self)⟩
                              · exact h7 r hrt
                | null | bool _ | int _ | str _ | arr _ => cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [decodeKrmEnvAux] at h

theorem decodeKrmEnvFromAux_valid {mode : Mode} {pfx : String} {envKeys : List String} :
    ∀ {seen : List String} {items : List KrmValue} {rs : List RefIR} {dr : List String},
    decodeKrmEnvFromAux mode pfx seen items = .ok (rs, dr) →
    (rs.map RefIR.key).Nodup ∧
    (∀ k ∈ rs.map RefIR.key, k ∉ seen) ∧
    (∀ r ∈ rs, ValidRef envKeys r)
  | _, [], rs, dr, h => by
    simp only [decodeKrmEnvFromAux, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | seen, it :: rest, rs, dr, h => by
    cases it with
    | obj eObj =>
      simp only [decodeKrmEnvFromAux] at h
      split at h
      · cases h
      · simp only [bind, Except.bind] at h
        cases hp : eObj.get "prefix" with
        | none => rw [hp] at h; cases h
        | some pv =>
          cases pv with
          | str key =>
            rw [hp] at h; dsimp only at h
            split at h
            · rename_i hdk
              split at h
              · cases h
              · rename_i hnotSeen
                have hnotSeen' : key ∉ seen := by simpa [list_contains_eq_false_iff] using hnotSeen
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
                        cases htl : decodeKrmEnvFromAux mode pfx (key :: seen) rest with
                        | error _ => rw [htl] at h; cases h
                        | ok t2 =>
                          rw [htl] at h; rcases t2 with ⟨tl, dtl⟩; cases h
                          obtain ⟨ih1, ih2, ih3⟩ := decodeKrmEnvFromAux_valid (envKeys := envKeys) htl
                          obtain ⟨hk0, htk0, hne0, hns0, hdk0, pr, hpr, hopr, hlpr⟩ := decodeKrmObjRef_valid hobj
                          refine ⟨List.nodup_cons.mpr ⟨fun hm => ih2 r0.key hm (hk0 ▸ List.mem_cons_self), ih1⟩, ?_, ?_⟩
                          · intro k hk
                            rcases List.mem_cons.mp hk with rfl | hkt
                            · rw [hk0]; exact hnotSeen'
                            · exact fun hs => ih2 k hkt (List.mem_cons_of_mem key hs)
                          · intro r hr
                            rcases List.mem_cons.mp hr with rfl | hrt
                            · refine ⟨by rw [hk0]; exact hdk, hne0, hns0, ?_⟩
                              rw [hdk0, htk0]; exact ⟨pr, hpr, hopr, hlpr⟩
                            · exact ih3 r hrt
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
                        cases htl : decodeKrmEnvFromAux mode pfx (key :: seen) rest with
                        | error _ => rw [htl] at h; cases h
                        | ok t2 =>
                          rw [htl] at h; rcases t2 with ⟨tl, dtl⟩; cases h
                          obtain ⟨ih1, ih2, ih3⟩ := decodeKrmEnvFromAux_valid (envKeys := envKeys) htl
                          obtain ⟨hk0, htk0, hne0, hns0, hdk0, pr, hpr, hopr, hlpr⟩ := decodeKrmObjRef_valid hobj
                          refine ⟨List.nodup_cons.mpr ⟨fun hm => ih2 r0.key hm (hk0 ▸ List.mem_cons_self), ih1⟩, ?_, ?_⟩
                          · intro k hk
                            rcases List.mem_cons.mp hk with rfl | hkt
                            · rw [hk0]; exact hnotSeen'
                            · exact fun hs => ih2 k hkt (List.mem_cons_of_mem key hs)
                          · intro r hr
                            rcases List.mem_cons.mp hr with rfl | hrt
                            · refine ⟨by rw [hk0]; exact hdk, hne0, hns0, ?_⟩
                              rw [hdk0, htk0]; exact ⟨pr, hpr, hopr, hlpr⟩
                            · exact ih3 r hrt
                    | null | bool _ | int _ | str _ | arr _ => dsimp only at h; cases h
            · cases h
          | null | bool _ | int _ | arr _ | obj _ => rw [hp] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [decodeKrmEnvFromAux] at h

theorem lookupKV_mem {key val : String} : ∀ {xs : List (String × String)},
    lookupKV key xs = some val → (key, val) ∈ xs
  | [], h => by simp [lookupKV] at h
  | (k, v) :: rest, h => by
    simp only [lookupKV] at h
    split at h
    · rename_i heq; cases h; rw [beq_iff_eq.mp heq]; exact List.mem_cons_self
    · exact List.mem_cons_of_mem _ (lookupKV_mem h)

theorem parseKrmContainersPass1_valid :
    ∀ {seen : List String} {items : List KrmValue} {parsed : List (String × KrmFields)},
    parseKrmContainersPass1 seen items = .ok parsed →
    parsed.length = items.length ∧
    (parsed.map Prod.fst).Nodup ∧
    (∀ k ∈ parsed.map Prod.fst, k ∉ seen) ∧
    (∀ p ∈ parsed, Nayutar.Netpol.isValidTenantName p.1 = true)
  | _, [], parsed, h => by
    simp only [parseKrmContainersPass1, Except.ok.injEq] at h; subst h
    exact ⟨rfl, List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | seen, it :: rest, parsed, h => by
    cases it with
    | obj cObj =>
      simp only [parseKrmContainersPass1, bind, Except.bind] at h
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
            · rename_i hnotSeen
              have hnotSeen' : cn ∉ seen := by simpa [list_contains_eq_false_iff] using hnotSeen
              cases htl : parseKrmContainersPass1 (cn :: seen) rest with
              | error _ => rw [htl] at h; cases h
              | ok tl =>
                rw [htl] at h; cases h
                obtain ⟨ihLen, ihNd, ihSeen, ihValid⟩ := parseKrmContainersPass1_valid htl
                refine ⟨by simp [ihLen], List.nodup_cons.mpr ⟨fun hm => ihSeen cn hm List.mem_cons_self, ihNd⟩, ?_, ?_⟩
                · intro k hk
                  rcases List.mem_cons.mp hk with rfl | hkt
                  · exact hnotSeen'
                  · exact fun hs => ihSeen k hkt (List.mem_cons_of_mem cn hs)
                · intro p hp
                  rcases List.mem_cons.mp hp with rfl | hpt
                  · exact hvn
                  · exact ihValid p hpt
        | null | bool _ | int _ | arr _ | obj _ => rw [hnm] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [parseKrmContainersPass1] at h

theorem decodeKrmContainer_valid {mode : Mode} {pfx name : String} {cObj : KrmFields}
    {allowRefs : Bool} {droppedVols : List String}
    {c : ContainerSpecIR} {rl : List RefIR} {dr : List String}
    (hname : Nayutar.Netpol.isValidTenantName name = true)
    (hcont : decodeKrmContainer mode pfx name cObj allowRefs droppedVols = .ok (c, rl, dr)) :
    c.name = name ∧
    ValidContainerSpec c ∧
    ValidRefs (c.env.map Prod.fst) rl ∧
    (allowRefs = false → rl = []) := by
  unfold decodeKrmContainer at hcont
  simp only [bind, Except.bind] at hcont
  cases hcd0 : checkExtraKrmFields mode pfx _ cObj with
  | error _ => rw [hcd0] at hcont; cases hcont
  | ok cd0 =>
    rw [hcd0] at hcont; dsimp only at hcont
    cases himg : cObj.get "image" with
    | none => rw [himg] at hcont; cases hcont
    | some imgv =>
      cases imgv with
      | str image =>
        rw [himg] at hcont; dsimp only at hcont; split at hcont
        · cases hcont
        · rename_i himgNe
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
                cases henv : decKrmOptEnv mode (pfx ++ ".env") allowRefs (cObj.get "env") with
                | error _ => rw [henv] at hcont; cases hcont
                | ok ep3 =>
                  rw [henv] at hcont; rcases ep3 with ⟨envPairs, envRefs, cd1⟩; dsimp only at hcont
                  cases hef : decKrmOptEnvFrom mode (pfx ++ ".envFrom") allowRefs (envRefs.map RefIR.key) (cObj.get "envFrom") with
                  | error _ => rw [hef] at hcont; cases hcont
                  | ok ef2 =>
                    rw [hef] at hcont; rcases ef2 with ⟨fromRefs, cd2⟩; dsimp only at hcont
                    cases hvm : decKrmOptVolMounts mode (pfx ++ ".volumeMounts") droppedVols (cObj.get "volumeMounts") with
                    | error _ => rw [hvm] at hcont; cases hcont
                    | ok cd3 =>
                      rw [hvm] at hcont; cases hcont
                      have hwdOk : ∀ w, wd = some w → w ≠ "" := by
                        intro w hw; unfold decKrmOptNonEmptyStr at hwd
                        generalize cObj.get "workingDir" = gwd_ at hwd
                        cases gwd_ with
                        | none => cases hwd; cases hw
                        | some v =>
                          cases v with
                          | str s =>
                            dsimp only at hwd; split at hwd
                            · cases hwd
                            · rename_i hne; cases hwd; cases hw; simpa using hne
                          | null | bool _ | int _ | arr _ | obj _ => cases hwd
                      have henvV : (envPairs.map Prod.fst).Nodup ∧ (envRefs.map RefIR.key).Nodup ∧
                          (∀ p ∈ envPairs, isEnvKey p.1 = true ∧ containsDollarParen p.2 = false) ∧
                          (∀ r ∈ envRefs, ValidRef (envPairs.map Prod.fst) r) ∧
                          (allowRefs = false → envRefs = []) := by
                        unfold decKrmOptEnv at henv
                        generalize cObj.get "env" = genv_ at henv
                        cases genv_ with
                        | none => cases henv; exact ⟨List.Pairwise.nil, List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => (nomatch hm), fun _ => rfl⟩
                        | some v =>
                          cases v with
                          | arr items =>
                            obtain ⟨a, b, _, _, _, c, d, e⟩ := decodeKrmEnvAux_valid henv
                            exact ⟨a, b, c, d, e⟩
                          | null | bool _ | int _ | str _ | obj _ => cases henv
                      have hefV : (fromRefs.map RefIR.key).Nodup ∧
                          (∀ k ∈ fromRefs.map RefIR.key, k ∉ envRefs.map RefIR.key) ∧
                          (∀ r ∈ fromRefs, ValidRef ((sortKV envPairs).map Prod.fst) r) ∧
                          (allowRefs = false → fromRefs = []) := by
                        unfold decKrmOptEnvFrom at hef
                        generalize cObj.get "envFrom" = gef_ at hef
                        cases gef_ with
                        | none => cases hef; exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => (nomatch hm), fun _ => rfl⟩
                        | some v =>
                          cases v with
                          | arr items =>
                            cases har : allowRefs with
                            | true =>
                              rw [har] at hef; simp only [ite_true] at hef
                              obtain ⟨a, b, c⟩ := decodeKrmEnvFromAux_valid (envKeys := (sortKV envPairs).map Prod.fst) hef
                              exact ⟨a, b, c, fun hc => by cases hc⟩
                            | false =>
                              rw [har] at hef; simp only [Bool.false_eq_true, ite_false, bind, Except.bind] at hef
                              cases hv : validateKrmMultiEnvFromAux mode (pfx ++ ".envFrom") (krmArrayToList items) with
                              | error _ => rw [hv] at hef; cases hef
                              | ok _ =>
                                rw [hv] at hef; dsimp only at hef
                                split at hef
                                · cases hef; exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => (nomatch hm), fun _ => rfl⟩
                                · cases mode <;> cases hef
                                  exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => (nomatch hm), fun _ => rfl⟩
                          | null | bool _ | int _ | str _ | obj _ => cases hef
                      have hrefsNd : ((envRefs ++ fromRefs).map RefIR.key).Nodup := by
                        rw [List.map_append, List.nodup_append]
                        exact ⟨henvV.2.1, hefV.1, fun a ha b hb heq => hefV.2.1 b hb (heq ▸ ha)⟩
                      have hsortMemFst : ∀ k, k ∈ (sortKV envPairs).map Prod.fst ↔ k ∈ envPairs.map Prod.fst := by
                        intro k; constructor
                        · intro hm; rcases List.mem_map.mp hm with ⟨p, hp, rfl⟩
                          exact List.mem_map.mpr ⟨p, (mem_sortKV envPairs p).mp hp, rfl⟩
                        · intro hm; rcases List.mem_map.mp hm with ⟨p, hp, rfl⟩
                          exact List.mem_map.mpr ⟨p, (mem_sortKV envPairs p).mpr hp, rfl⟩
                      refine ⟨rfl, ⟨hname, by simpa using himgNe, sortKV_pairwise henvV.1,
                        fun p hp => (henvV.2.2.1 p ((mem_sortKV envPairs p).mp hp)).1,
                        fun p hp => (henvV.2.2.1 p ((mem_sortKV envPairs p).mp hp)).2,
                        hwdOk⟩, ⟨sortRefs_pairwise hrefsNd, ?_⟩, ?_⟩
                      · intro r hr
                        rcases List.mem_append.mp ((mem_sortRefs (envRefs ++ fromRefs) r).mp hr) with hre | hrf
                        · have hv := henvV.2.2.2.1 r hre
                          refine ⟨hv.1, hv.2.1, hv.2.2.1, ?_⟩
                          have hv4 := hv.2.2.2
                          cases hdk : r.dataKey with
                          | none => rw [hdk] at hv4; exact hv4
                          | some dk =>
                            rw [hdk] at hv4
                            exact ⟨hv4.1, hv4.2.1, fun hm => hv4.2.2 ((hsortMemFst r.key).mp hm)⟩
                        · exact hefV.2.2.1 r hrf
                      · intro hf
                        rw [henvV.2.2.2.2 hf, hefV.2.2.2 hf]; rfl
      | null | bool _ | int _ | arr _ | obj _ => rw [himg] at hcont; cases hcont

theorem decodeKrmContainersLoop_valid {mode : Mode} {pfx : String} {allowRefs : Bool}
    {droppedVols : List String} :
    ∀ {idx : Nat} {parsed : List (String × KrmFields)} {cs : List ContainerSpecIR}
      {rl : List RefIR} {dr : List String},
    (∀ p ∈ parsed, Nayutar.Netpol.isValidTenantName p.1 = true) →
    decodeKrmContainersLoop mode pfx allowRefs droppedVols idx parsed = .ok (cs, rl, dr) →
    cs.map ContainerSpecIR.name = parsed.map Prod.fst ∧
    cs.length = parsed.length ∧
    (∀ c ∈ cs, ValidContainerSpec c) ∧
    (allowRefs = false → rl = []) ∧
    (∀ p0, parsed = [p0] → allowRefs = true → ∃ c0, cs = [c0] ∧ ValidRefs (c0.env.map Prod.fst) rl)
  | _, [], cs, rl, _, _, h => by
    simp only [decodeKrmContainersLoop, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl, _⟩
    exact ⟨rfl, rfl, fun _ hm => (nomatch hm), fun _ => rfl, fun _ hp => by cases hp⟩
  | idx, (cn, cObj) :: rest, cs, rl, dr, hnames, h => by
    simp only [decodeKrmContainersLoop, bind, Except.bind] at h
    cases hc1 : decodeKrmContainer mode (pfx ++ ".containers[" ++ natToDecStr idx ++ "]") cn cObj allowRefs droppedVols with
    | error _ => rw [hc1] at h; cases h
    | ok p1 =>
      rw [hc1] at h; rcases p1 with ⟨c1, rl1, dr1⟩; dsimp only at h
      cases htl : decodeKrmContainersLoop mode pfx allowRefs droppedVols (idx + 1) rest with
      | error _ => rw [htl] at h; cases h
      | ok p2 =>
        rw [htl] at h; rcases p2 with ⟨csTl, rlTl, drTl⟩; cases h
        obtain ⟨hcn1, hc1V, hrl1V, _⟩ := decodeKrmContainer_valid (hnames (cn, cObj) List.mem_cons_self) hc1
        obtain ⟨ihMap, ihLen, ihV, ihNoRef, _⟩ :=
          decodeKrmContainersLoop_valid (fun p hp => hnames p (List.mem_cons_of_mem _ hp)) htl
        refine ⟨by simp [hcn1, ihMap], by simp [ihLen], ?_, ?_, ?_⟩
        · intro c hc
          rcases List.mem_cons.mp hc with rfl | hct
          · exact hc1V
          · exact ihV c hct
        · intro hf; rw [hf]; exact ihNoRef hf
        · intro p0 hp0 ht
          cases hp0
          cases htl
          rw [ht]
          exact ⟨c1, rfl, hrl1V⟩

theorem decodeKrmPodSpec_valid {mode : Mode} {pfx : String} {allowNodeName reqAlways : Bool}
    {specObj : KrmFields} {tmpl : UnitTemplateIR} {refList : List RefIR}
    {placement : Option PlacementIR} {dr : List String}
    (h : decodeKrmPodSpec mode pfx allowNodeName reqAlways specObj = .ok (tmpl, refList, placement, dr)) :
    ValidUnitTemplate tmpl ∧
    (reqAlways = true → tmpl.restart = "always") ∧
    ValidRefs (templateEnvKeys tmpl.containers) refList ∧
    (tmpl.containers.length > 1 → refList = []) ∧
    (∀ p, placement = some p → Nayutar.Netpol.isValidTenantName p.node = true ∧ p.epoch = 1) := by
  unfold decodeKrmPodSpec at h
  simp only [bind, Except.bind] at h
  cases hsg : decKrmStopGrace (specObj.get "terminationGracePeriodSeconds") with
  | error _ => rw [hsg] at h; cases h
  | ok stopGraceMs =>
    rw [hsg] at h; dsimp only at h
    cases hrcr : decKrmRuntimeClassRaw (specObj.get "runtimeClassName") with
    | error _ => rw [hrcr] at h; cases h
    | ok rcRaw =>
      rw [hrcr] at h; dsimp only at h
      cases hrst : decKrmRestart reqAlways (specObj.get "restartPolicy") with
      | error _ => rw [hrst] at h; cases h
      | ok restart =>
        rw [hrst] at h; dsimp only at h
        cases hdi : decKrmOptEmptyArr mode (pfx ++ ".initContainers") (specObj.get "initContainers") with
        | error _ => rw [hdi] at h; cases h
        | ok dInit =>
          rw [hdi] at h; dsimp only at h
          cases hde : decKrmOptEmptyArr mode (pfx ++ ".ephemeralContainers") (specObj.get "ephemeralContainers") with
          | error _ => rw [hde] at h; cases h
          | ok dEph =>
            rw [hde] at h; dsimp only at h
            cases hx0 : checkExtraKrmFields mode pfx _ specObj with
            | error _ => rw [hx0] at h; cases h
            | ok d0 =>
              rw [hx0] at h; dsimp only at h
              cases hc : specObj.get "containers" with
              | none => rw [hc] at h; cases h
              | some cv =>
                cases cv with
                | arr ca =>
                  cases ca with
                  | nil => rw [hc] at h; cases h
                  | cons c0 ct =>
                    rw [hc] at h; dsimp only at h
                    cases hp1 : parseKrmContainersPass1 [] (krmArrayToList (.cons c0 ct)) with
                    | error _ => rw [hp1] at h; cases h
                    | ok parsed =>
                      rw [hp1] at h; dsimp only at h
                      split at h; · cases h
                      rename_i hlenLe
                      cases hvol : decKrmOptVolumes mode pfx (specObj.get "volumes") with
                      | error _ => rw [hvol] at h; cases h
                      | ok vp =>
                        rw [hvol] at h; rcases vp with ⟨droppedVols, d1⟩; dsimp only at h
                        cases hlp : decodeKrmContainersLoop mode pfx (parsed.length == 1) droppedVols 0 parsed with
                        | error _ => rw [hlp] at h; cases h
                        | ok lp =>
                          rw [hlp] at h; rcases lp with ⟨containers, rl, d2⟩; dsimp only at h
                          cases hrcd : decKrmRuntimeClassDefault mode pfx rcRaw with
                          | error _ => rw [hrcd] at h; cases h
                          | ok rcp =>
                            rw [hrcd] at h; rcases rcp with ⟨runtimeClass, dRc⟩; dsimp only at h
                            cases hpl : decKrmOptPlacement mode pfx allowNodeName (specObj.get "nodeName") with
                            | error _ => rw [hpl] at h; cases h
                            | ok plp =>
                              rw [hpl] at h; rcases plp with ⟨plac, d4⟩
                              simp only [Except.ok.injEq, Prod.mk.injEq] at h
                              rcases h with ⟨htEq, hrlEq, hplEq, _⟩
                              rw [← htEq, ← hrlEq, ← hplEq]
                              have hgraceOk : 0 ≤ stopGraceMs ∧ stopGraceMs ≤ maxStopGraceMs ∧ stopGraceMs % 1000 = 0 := by
                                unfold decKrmStopGrace at hsg
                                generalize specObj.get "terminationGracePeriodSeconds" = gsg_ at hsg
                                cases gsg_ with
                                | none => cases hsg; decide
                                | some v =>
                                  cases v with
                                  | int s =>
                                    dsimp only at hsg; split at hsg
                                    · rename_i hrng; cases hsg
                                      have hr := decide_eq_true_eq.mp hrng
                                      have hms : maxStopGraceS = 3600 := rfl
                                      have hms2 : maxStopGraceMs = 3600000 := rfl
                                      omega
                                    · cases hsg
                                  | null | bool _ | str _ | arr _ | obj _ => cases hsg
                              have hrcOk : Nayutar.Netpol.isValidTenantName runtimeClass = true := by
                                cases hrr : rcRaw with
                                | none => rw [hrr] at hrcd; cases hrcd; decide
                                | some s =>
                                  rw [hrr] at hrcd; simp only [decKrmRuntimeClassDefault] at hrcd
                                  split at hrcd
                                  · cases mode <;> cases hrcd; unfold krmDefaultRuntimeClass; decide
                                  · rename_i hcond; cases hrcd
                                    cases hvn : Nayutar.Netpol.isValidTenantName runtimeClass with
                                    | true => rfl
                                    | false => rw [hvn] at hcond; simp at hcond
                              have hrstOk : (restart = "never" ∨ restart = "onFailure" ∨ restart = "always") ∧
                                  (reqAlways = true → restart = "always") := by
                                unfold decKrmRestart at hrst
                                generalize specObj.get "restartPolicy" = grst_ at hrst
                                cases grst_ with
                                | none => cases hrst; exact ⟨Or.inr (Or.inr rfl), fun _ => rfl⟩
                                | some v =>
                                  cases v with
                                  | str s =>
                                    by_cases h1 : s = "Always"
                                    · subst h1; cases hrst; exact ⟨Or.inr (Or.inr rfl), fun _ => rfl⟩
                                    · by_cases h2 : s = "Never"
                                      · subst h2; cases reqAlways <;> simp at hrst; subst hrst; exact ⟨Or.inl rfl, fun hc => by cases hc⟩
                                      · by_cases h3 : s = "OnFailure"
                                        · subst h3; cases reqAlways <;> simp at hrst; subst hrst; exact ⟨Or.inr (Or.inl rfl), fun hc => by cases hc⟩
                                        · simp [h1, h2, h3] at hrst
                                  | null | bool _ | int _ | arr _ | obj _ => cases hrst
                              have hplOk : ∀ p, plac = some p → Nayutar.Netpol.isValidTenantName p.node = true ∧ p.epoch = 1 := by
                                intro p hp
                                unfold decKrmOptPlacement at hpl
                                split at hpl
                                · cases hpl; cases hp
                                · generalize specObj.get "nodeName" = gnn_ at hpl
                                  cases gnn_ with
                                  | none => cases hpl; cases hp
                                  | some v =>
                                    cases v with
                                    | str nn =>
                                      dsimp only at hpl
                                      split at hpl
                                      · cases mode <;> simp at hpl; cases hpl.1; cases hp
                                      · split at hpl
                                        · rename_i htn; cases hpl; cases hp; exact ⟨htn, rfl⟩
                                        · split at hpl
                                          · cases mode <;> simp at hpl; cases hpl.1; cases hp
                                          · cases hpl
                                    | null | bool _ | int _ | arr _ | obj _ => cases hpl
                              obtain ⟨hpLen, hpNd, _, hpNames⟩ := parseKrmContainersPass1_valid hp1
                              obtain ⟨hlpMap, hlpLen, hlpV, hlpNoRef, hlpOne⟩ := decodeKrmContainersLoop_valid hpNames hlp
                              have hcLenGe : 1 ≤ containers.length := by
                                rw [hlpLen, hpLen]; simp [krmArrayToList]
                              have hcLenLe : containers.length ≤ maxContainers := by
                                rw [hlpLen]; omega
                              have hrefsBoth : ValidRefs (templateEnvKeys containers) rl ∧ (containers.length > 1 → rl = []) := by
                                cases hpeq : (parsed.length == 1) with
                                | false =>
                                  have hrlNil := hlpNoRef hpeq
                                  rw [hrlNil]
                                  exact ⟨⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩, fun _ => rfl⟩
                                | true =>
                                  have hpl1 : parsed.length = 1 := beq_iff_eq.mp hpeq
                                  cases hpEq : parsed with
                                  | nil => rw [hpEq] at hpl1; cases hpl1
                                  | cons p0 pt =>
                                    cases pt with
                                    | cons _ _ => rw [hpEq] at hpl1; cases hpl1
                                    | nil =>
                                      obtain ⟨c1, hc1Eq, hrl1⟩ := hlpOne p0 hpEq hpeq
                                      rw [hc1Eq]
                                      exact ⟨hrl1, fun hgt => by simp at hgt⟩
                              exact ⟨⟨⟨hcLenGe, hcLenLe⟩, by rw [hlpMap]; exact hpNd, hlpV, hrcOk, hrstOk.1, hgraceOk⟩,
                                hrstOk.2, hrefsBoth.1, hrefsBoth.2, hplOk⟩
                | null | bool _ | int _ | str _ | obj _ => rw [hc] at h; cases h

theorem parseKrmCondsPass1_valid : ∀ {seen : List String} {items : List KrmValue} {pcs : List ParsedKrmCond},
    parseKrmCondsPass1 seen items = .ok pcs →
    (pcs.map ParsedKrmCond.condType).Nodup ∧
    (∀ t ∈ pcs.map ParsedKrmCond.condType, t ∉ seen) ∧
    (∀ pc ∈ pcs, pc.state = "true" ∨ pc.state = "false" ∨ pc.state = "unknown")
  | _, [], pcs, h => by
    simp only [parseKrmCondsPass1, Except.ok.injEq] at h; subst h
    exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | seen, it :: rest, pcs, h => by
    cases it with
    | obj cObj =>
      simp only [parseKrmCondsPass1, bind, Except.bind] at h
      cases ht : cObj.get "type" with
      | none => rw [ht] at h; cases h
      | some tv =>
        cases tv with
        | str ct =>
          rw [ht] at h; dsimp only at h; split at h
          · cases h
          · split at h
            · cases h
            · rename_i hnotSeen
              have hnotSeen' : ct ∉ seen := by simpa [list_contains_eq_false_iff] using hnotSeen
              cases hst : decKrmCondState (cObj.get "status") with
              | error _ => rw [hst] at h; cases h
              | ok st =>
                rw [hst] at h; dsimp only at h
                have hstV : st = "true" ∨ st = "false" ∨ st = "unknown" := by
                  unfold decKrmCondState at hst
                  generalize cObj.get "status" = gst_ at hst
                  cases gst_ with
                  | none => cases hst
                  | some sv_ =>
                    cases sv_ with
                    | str s =>
                      by_cases h1 : s = "True"; · subst h1; cases hst; exact Or.inl rfl
                      by_cases h2 : s = "False"; · subst h2; cases hst; exact Or.inr (Or.inl rfl)
                      by_cases h3 : s = "Unknown"; · subst h3; cases hst; exact Or.inr (Or.inr rfl)
                      simp [h1, h2, h3] at hst
                    | _ => cases hst
                have hreasStep : ∀ (rStr : String) (ltt : Option String) (tl : List ParsedKrmCond),
                    parseKrmCondsPass1 (ct :: seen) rest = .ok tl →
                    pcs = ({ obj := cObj, condType := ct, state := st, reasonStr := rStr, ltt := ltt } : ParsedKrmCond) :: tl →
                    (pcs.map ParsedKrmCond.condType).Nodup ∧
                    (∀ t ∈ pcs.map ParsedKrmCond.condType, t ∉ seen) ∧
                    (∀ pc ∈ pcs, pc.state = "true" ∨ pc.state = "false" ∨ pc.state = "unknown") := by
                  intro rStr ltt tl htl hpcs
                  subst hpcs
                  obtain ⟨ih1, ih2, ih3⟩ := parseKrmCondsPass1_valid htl
                  refine ⟨List.nodup_cons.mpr ⟨fun hm => ih2 ct hm List.mem_cons_self, ih1⟩, ?_, ?_⟩
                  · intro t htm
                    rcases List.mem_cons.mp htm with rfl | htt
                    · exact hnotSeen'
                    · exact fun hs => ih2 t htt (List.mem_cons_of_mem ct hs)
                  · intro pc hpc
                    rcases List.mem_cons.mp hpc with rfl | hpct
                    · exact hstV
                    · exact ih3 pc hpct
                cases hr : cObj.get "reason" with
                | none =>
                  rw [hr] at h; dsimp only at h
                  cases hltt : decKrmCondLTT (cObj.get "lastTransitionTime") with
                  | error _ => rw [hltt] at h; cases h
                  | ok ltt =>
                    rw [hltt] at h; dsimp only at h
                    cases htl : parseKrmCondsPass1 (ct :: seen) rest with
                    | error _ => rw [htl] at h; cases h
                    | ok tl => rw [htl] at h; cases h; exact hreasStep "" ltt tl htl rfl
                | some rv =>
                  cases rv with
                  | str rStr =>
                    rw [hr] at h; dsimp only at h
                    cases hltt : decKrmCondLTT (cObj.get "lastTransitionTime") with
                    | error _ => rw [hltt] at h; cases h
                    | ok ltt =>
                      rw [hltt] at h; dsimp only at h
                      cases htl : parseKrmCondsPass1 (ct :: seen) rest with
                      | error _ => rw [htl] at h; cases h
                      | ok tl => rw [htl] at h; cases h; exact hreasStep rStr ltt tl htl rfl
                  | null | bool _ | int _ | arr _ | obj _ => rw [hr] at h; cases h
        | null | bool _ | int _ | arr _ | obj _ => rw [ht] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [parseKrmCondsPass1] at h

theorem projectKrmCondsPass2_valid {mode : Mode} :
    ∀ {pcs : List ParsedKrmCond} {cs : List CondIR} {dc : List String},
    (pcs.map ParsedKrmCond.condType).Nodup →
    (∀ pc ∈ pcs, pc.state = "true" ∨ pc.state = "false" ∨ pc.state = "unknown") →
    projectKrmCondsPass2 mode pcs = .ok (cs, dc) →
    (cs.map CondIR.condType).Nodup ∧
    (∀ t ∈ cs.map CondIR.condType, t ∈ pcs.map ParsedKrmCond.condType) ∧
    (∀ c ∈ cs, ValidCond c)
  | [], cs, dc, _, _, h => by
    simp only [projectKrmCondsPass2, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    exact ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | pc :: rest, cs, dc, hnd, hst, h => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    have hstRest : ∀ q ∈ rest, q.state = "true" ∨ q.state = "false" ∨ q.state = "unknown" :=
      fun q hq => hst q (List.mem_cons_of_mem pc hq)
    simp only [projectKrmCondsPass2, bind, Except.bind] at h
    split at h
    · cases mode with
      | strict => cases h
      | oracleProject =>
        cases htl : projectKrmCondsPass2 .oracleProject rest with
        | error _ => rw [htl] at h; cases h
        | ok pair =>
          rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
          obtain ⟨ih1, ih2, ih3⟩ := projectKrmCondsPass2_valid hnd.2 hstRest htl
          exact ⟨ih1, fun t ht => List.mem_cons_of_mem pc.condType (ih2 t ht), ih3⟩
    · rename_i hct
      have hct' : Nayutar.Envelope.isConditionType pc.condType = true := by simpa using hct
      split at h
      · cases mode with
        | strict => cases h
        | oracleProject =>
          cases htl : projectKrmCondsPass2 .oracleProject rest with
          | error _ => rw [htl] at h; cases h
          | ok pair =>
            rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
            obtain ⟨ih1, ih2, ih3⟩ := projectKrmCondsPass2_valid hnd.2 hstRest htl
            exact ⟨ih1, fun t ht => List.mem_cons_of_mem pc.condType (ih2 t ht), ih3⟩
      · rename_i hreas
        simp only [Bool.or_eq_true, beq_iff_eq, Bool.not_eq_true', not_or, Bool.not_eq_false] at hreas
        cases hx : checkExtraKrmFields mode ("status.conditions." ++ pc.condType) ["lastTransitionTime", "reason", "status", "type"] pc.obj with
        | error _ => rw [hx] at h; cases h
        | ok d0 =>
          rw [hx] at h; dsimp only at h
          cases hltt : pc.ltt with
          | none =>
            rw [hltt] at h; dsimp only at h
            cases htl : projectKrmCondsPass2 mode rest with
            | error _ => rw [htl] at h; cases h
            | ok pair =>
              rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
              obtain ⟨ih1, ih2, ih3⟩ := projectKrmCondsPass2_valid hnd.2 hstRest htl
              refine ⟨List.nodup_cons.mpr ⟨fun hm => hnd.1 (ih2 pc.condType hm), ih1⟩, ?_, ?_⟩
              · intro t ht
                rcases List.mem_cons.mp ht with rfl | htt
                · exact List.mem_cons_self
                · exact List.mem_cons_of_mem pc.condType (ih2 t htt)
              · intro c hc
                rcases List.mem_cons.mp hc with rfl | hct'
                · exact ⟨hct', hst pc List.mem_cons_self, hreas.2, fun _ hsn => by cases hsn⟩
                · exact ih3 c hct'
          | some ts =>
            rw [hltt] at h; dsimp only at h
            split at h
            · rename_i hts
              cases htl : projectKrmCondsPass2 mode rest with
              | error _ => rw [htl] at h; cases h
              | ok pair =>
                rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
                obtain ⟨ih1, ih2, ih3⟩ := projectKrmCondsPass2_valid hnd.2 hstRest htl
                refine ⟨List.nodup_cons.mpr ⟨fun hm => hnd.1 (ih2 pc.condType hm), ih1⟩, ?_, ?_⟩
                · intro t ht
                  rcases List.mem_cons.mp ht with rfl | htt
                  · exact List.mem_cons_self
                  · exact List.mem_cons_of_mem pc.condType (ih2 t htt)
                · intro c hc
                  rcases List.mem_cons.mp hc with rfl | hct'
                  · exact ⟨hct', hst pc List.mem_cons_self, hreas.2, fun _ hsn => by cases hsn; exact hts⟩
                  · exact ih3 c hct'
            · cases mode with
              | strict => cases h
              | oracleProject =>
                cases htl : projectKrmCondsPass2 .oracleProject rest with
                | error _ => rw [htl] at h; cases h
                | ok pair =>
                  rw [htl] at h; rcases pair with ⟨tl, dtl⟩; cases h
                  obtain ⟨ih1, ih2, ih3⟩ := projectKrmCondsPass2_valid hnd.2 hstRest htl
                  refine ⟨List.nodup_cons.mpr ⟨fun hm => hnd.1 (ih2 pc.condType hm), ih1⟩, ?_, ?_⟩
                  · intro t ht
                    rcases List.mem_cons.mp ht with rfl | htt
                    · exact List.mem_cons_self
                    · exact List.mem_cons_of_mem pc.condType (ih2 t htt)
                  · intro c hc
                    rcases List.mem_cons.mp hc with rfl | hct'
                    · exact ⟨hct', hst pc List.mem_cons_self, hreas.2, fun _ hsn => by cases hsn⟩
                    · exact ih3 c hct'

theorem decKrmOptConds_valid {mode : Mode} {v : Option KrmValue} {cs : List CondIR} {dc : List String}
    (h : decKrmOptConds mode v = .ok (cs, dc)) : ValidConds cs := by
  unfold decKrmOptConds at h
  cases v with
  | none => cases h; exact ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
  | some w =>
    cases w with
    | arr items =>
      cases items with
      | nil => cases h; exact ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
      | cons x xs =>
        simp only [bind, Except.bind] at h
        cases hp1 : parseKrmCondsPass1 [] (krmArrayToList (.cons x xs)) with
        | error _ => rw [hp1] at h; cases h
        | ok pcs =>
          rw [hp1] at h; dsimp only at h
          cases hp2 : projectKrmCondsPass2 mode pcs with
          | error _ => rw [hp2] at h; cases h
          | ok pair =>
            rw [hp2] at h; rcases pair with ⟨cs0, dc0⟩; cases h
            obtain ⟨hnd1, _, hst1⟩ := parseKrmCondsPass1_valid hp1
            obtain ⟨hnd2, _, hv2⟩ := projectKrmCondsPass2_valid hnd1 hst1 hp2
            exact ⟨sortConds_pairwise hnd2, fun c hc => hv2 c ((mem_sortConds cs0 c).mp hc)⟩
    | null | bool _ | int _ | str _ | obj _ => cases h

theorem digitChar_isDataKeyChar (d : Nat) : isDataKeyChar (digitChar d) = true := by
  unfold digitChar; split <;> decide

theorem natToDecCharsAux_props : ∀ (fuel n : Nat) (acc : List Char),
    (natToDecCharsAux fuel n acc).length ≤ fuel + acc.length ∧
    ((∀ c ∈ acc, isDataKeyChar c = true) → ∀ c ∈ natToDecCharsAux fuel n acc, isDataKeyChar c = true)
  | 0, _, acc => ⟨by simp [natToDecCharsAux], fun h c hc => h c hc⟩
  | fuel + 1, n, acc => by
    simp only [natToDecCharsAux]
    split
    · refine ⟨by simp; omega, fun h c hc => ?_⟩
      rcases List.mem_cons.mp hc with rfl | hca
      · exact digitChar_isDataKeyChar _
      · exact h c hca
    · obtain ⟨ih1, ih2⟩ := natToDecCharsAux_props fuel (n / 10) (digitChar (n % 10) :: acc)
      refine ⟨by simp at ih1; omega, fun h => ih2 (fun c hc => ?_)⟩
      rcases List.mem_cons.mp hc with rfl | hca
      · exact digitChar_isDataKeyChar _
      · exact h c hca

theorem isRuleKey_dirIdx (dirKey : String) (n : Nat)
    (hdir : dirKey = "ingress" ∨ dirKey = "egress") :
    isRuleKey (dirKey ++ "-" ++ natToDecStr n) = true := by
  obtain ⟨hlen, hall⟩ := natToDecCharsAux_props 20 n []
  simp only [List.length_nil, Nat.add_zero] at hlen
  have hallD : ∀ c ∈ natToDecCharsAux 20 n [], isDataKeyChar c = true := hall (fun _ hm => nomatch hm)
  unfold isRuleKey isMountKey
  simp only [Bool.and_eq_true, decide_eq_true_eq, List.all_eq_true]
  have htl : (dirKey ++ "-" ++ natToDecStr n).toList = (dirKey ++ "-").toList ++ natToDecCharsAux 20 n [] := by
    unfold natToDecStr; rw [String.toList_append, toList_charsToStr]
  rw [htl, List.length_append]
  have hpre : (dirKey ++ "-").toList.length ≤ 8 ∧ 1 ≤ (dirKey ++ "-").toList.length ∧
      ∀ c ∈ (dirKey ++ "-").toList, isDataKeyChar c = true := by
    rcases hdir with rfl | rfl <;> decide
  refine ⟨⟨by omega, by omega⟩, fun c hc => ?_⟩
  rcases List.mem_append.mp hc with h1 | h2
  · exact hpre.2.2 c h1
  · exact hallD c h2

theorem decodeKrmNetpolDirRulesAux_valid {mode : Mode} {dir : Nayutar.Netpol.Direction} :
    ∀ {idx : Nat} {saw : Bool} {items : List KrmValue} {rs : List NetpolRuleIR} {intra : Bool} {dr : List String},
    decodeKrmNetpolDirRulesAux mode dir idx saw items = .ok (rs, intra, dr) →
    (∀ r ∈ rs, ValidNetpolRule r) ∧
    (dir = .egress → ∀ sawEgr ingIdx, canonicalNetpolRulesAux sawEgr ingIdx idx rs = true) ∧
    (dir = .ingress → ∀ egrRules, (∀ s i, canonicalNetpolRulesAux s i 0 egrRules = true) →
      canonicalNetpolRulesAux false idx 0 (rs ++ egrRules) = true)
  | idx, _, [], rs, _, _, h => by
    simp only [decodeKrmNetpolDirRulesAux, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, _, _⟩
    exact ⟨fun _ hm => (nomatch hm), fun _ _ _ => rfl, fun _ egr h => by simpa using h false idx⟩
  | idx, saw, it :: rest, rs, intra, dr, h => by
    cases it with
    | obj rObj =>
      simp only [decodeKrmNetpolDirRulesAux, bind, Except.bind] at h
      have hbody : ∀ (dirKey peerField : String),
          (dirKey = "ingress" ∨ dirKey = "egress") →
          (dir = .ingress → dirKey = "ingress") →
          (dir = .egress → dirKey = "egress") →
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
                  let (rs', intra', dr') ← decodeKrmNetpolDirRulesAux mode dir idx true rest
                  .ok (rs', intra', d0 ++ dr')
              | _, _ => .error .unsupportedFeature
            | some _ => .error .malformed
            | none => do
              let peer ← decodeKrmNetpolPeer peerObj
              let (proto, ports) ← decKrmOptNetpolPorts (rObj.get "ports")
              let rule : NetpolRuleIR := {
                key := dirKey ++ "-" ++ natToDecStr idx
                direction := dir, peer := peer, protocol := proto, ports := ports
              }
              let (rs', intra', dr') ← decodeKrmNetpolDirRulesAux mode dir (idx + 1) saw rest
              .ok (rule :: rs', intra', d0 ++ dr')) = .ok (rs, intra, dr) →
          (∀ r ∈ rs, ValidNetpolRule r) ∧
          (dir = .egress → ∀ sawEgr ingIdx, canonicalNetpolRulesAux sawEgr ingIdx idx rs = true) ∧
          (dir = .ingress → ∀ egrRules, (∀ s i, canonicalNetpolRulesAux s i 0 egrRules = true) →
            canonicalNetpolRulesAux false idx 0 (rs ++ egrRules) = true) := by
        intro dirKey peerField hdirK hdirI hdirE h
        simp only [bind, Except.bind] at h
        cases hx : checkExtraKrmFields mode ("spec." ++ dirKey) [peerField, "ports"] rObj with
        | error _ => rw [hx] at h; cases h
        | ok d0 =>
          rw [hx] at h; dsimp only at h
          cases hpf : rObj.get peerField with
          | none => rw [hpf] at h; cases h
          | some pv =>
            cases pv with
            | arr pa =>
              cases pa with
              | cons p0 pt =>
                cases pt with
                | nil =>
                  cases p0 with
                  | obj peerObj =>
                    rw [hpf] at h; dsimp only at h
                    cases hps : peerObj.get "podSelector" with
                    | some psv =>
                      rw [hps] at h
                      cases psv with
                      | obj psObj =>
                        cases psObj with
                        | nil =>
                          cases peerObj with
                          | cons _ _ tail =>
                            cases tail with
                            | nil =>
                              dsimp only at h
                              split at h; · cases h
                              split at h; · cases h
                              cases htl : decodeKrmNetpolDirRulesAux mode dir idx true rest with
                              | error _ => rw [htl] at h; cases h
                              | ok t3 =>
                                rw [htl] at h; rcases t3 with ⟨rs', _, _⟩; cases h
                                exact decodeKrmNetpolDirRulesAux_valid htl
                            | cons _ _ _ => cases h
                          | nil => cases h
                        | cons _ _ _ => cases h
                      | null | bool _ | int _ | str _ | arr _ => cases h
                    | none =>
                      rw [hps] at h; dsimp only at h
                      cases hpeer : decodeKrmNetpolPeer peerObj with
                      | error _ => rw [hpeer] at h; cases h
                      | ok peer =>
                        rw [hpeer] at h; dsimp only at h
                        cases hports : decKrmOptNetpolPorts (rObj.get "ports") with
                        | error _ => rw [hports] at h; cases h
                        | ok pp =>
                          rw [hports] at h; rcases pp with ⟨proto, ports⟩; dsimp only at h
                          cases htl : decodeKrmNetpolDirRulesAux mode dir (idx + 1) saw rest with
                          | error _ => rw [htl] at h; cases h
                          | ok t3 =>
                            rw [htl] at h; rcases t3 with ⟨rs', _, _⟩; cases h
                            obtain ⟨ihV, ihE, ihI⟩ := decodeKrmNetpolDirRulesAux_valid htl
                            have hpeerV : ValidPeer peer := by
                              unfold decodeKrmNetpolPeer at hpeer
                              split at hpeer
                              · cases hpeer
                              · cases hns : peerObj.get "namespaceSelector" with
                                | none =>
                                  cases hip : peerObj.get "ipBlock" with
                                  | none => rw [hns, hip] at hpeer; dsimp only at hpeer; cases hpeer
                                  | some ipv =>
                                    rw [hns, hip] at hpeer
                                    cases ipv with
                                    | obj ipObj =>
                                      dsimp only at hpeer
                                      cases he : (ipObj.get "except").isSome with
                                      | true => rw [he] at hpeer; cases hpeer
                                      | false =>
                                        rw [he] at hpeer; simp only [Bool.false_eq_true, ite_false] at hpeer
                                        cases hk : krmFieldsKeysOnly ["cidr"] ipObj with
                                        | false => rw [hk] at hpeer; cases hpeer
                                        | true =>
                                          rw [hk] at hpeer; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hpeer
                                          cases hc : ipObj.get "cidr" with
                                          | none => rw [hc] at hpeer; cases hpeer
                                          | some v__9 =>
                                            cases v__9 with
                                            | str c =>
                                              rw [hc] at hpeer; dsimp only at hpeer
                                              cases hci : (parseCIDR c).isSome with
                                              | false => rw [hci] at hpeer; cases hpeer
                                              | true => rw [hci] at hpeer; simp only [ite_true] at hpeer; cases hpeer; exact hci
                                            | null | bool _ | int _ | arr _ | obj _ => rw [hc] at hpeer; cases hpeer
                                    | null | bool _ | int _ | str _ | arr _ => dsimp only at hpeer; cases hpeer
                                | some nsv =>
                                  cases hip : peerObj.get "ipBlock" with
                                  | some _ => rw [hns, hip] at hpeer; cases nsv <;> ((try dsimp only at hpeer); cases hpeer)
                                  | none =>
                                    rw [hns, hip] at hpeer
                                    cases nsv with
                                    | obj nsObj =>
                                      dsimp only at hpeer
                                      split at hpeer
                                      · rename_i lblKey pt
                                        cases hlk : (lblKey != namespaceMetadataLabel) with
                                        | true => rw [hlk] at hpeer; cases hpeer
                                        | false =>
                                          rw [hlk] at hpeer; simp only [Bool.false_eq_true, ite_false] at hpeer
                                          cases htn : Nayutar.Netpol.isValidTenantName pt with
                                          | false => rw [htn] at hpeer; cases hpeer
                                          | true =>
                                            rw [htn] at hpeer; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hpeer
                                            cases hpeer; exact htn
                                      · rename_i lblKey _ _
                                        cases hlk : (lblKey != namespaceMetadataLabel) <;> (rw [hlk] at hpeer; cases hpeer)
                                      · cases hpeer
                                      · cases hpeer
                                      · cases hpeer
                                    | null | bool _ | int _ | str _ | arr _ => dsimp only at hpeer; cases hpeer
                            have hppV : proto ≠ .icmp ∧ ValidPorts proto ports := by
                              unfold decKrmOptNetpolPorts at hports
                              generalize rObj.get "ports" = grp_ at hports
                              cases grp_ with
                              | none => cases hports; exact ⟨by decide, trivial⟩
                              | some pv =>
                                unfold decodeKrmNetpolPorts at hports
                                cases pv with
                                | arr pa =>
                                  cases pa with
                                  | nil => cases hports; exact ⟨by decide, trivial⟩
                                  | cons p1 pt1 =>
                                    cases pt1 with
                                    | nil =>
                                      cases p1 with
                                      | obj pObj =>
                                        simp only [bind, Except.bind] at hports
                                        have hprStep : ∀ (pr0 : Nayutar.Netpol.RuleProto) (isSctp : Bool),
                                            (pr0 = .tcp ∨ pr0 = .udp) →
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
                                              Except Error (Nayutar.Netpol.RuleProto × Option PortRangeIR)) = Except.ok (proto, ports) →
                                            proto ≠ .icmp ∧ ValidPorts proto ports := by
                                          intro pr0 isSctp hprTU hp'
                                          simp only [bind, Except.bind] at hp'
                                          cases gp : pObj.get "port" with
                                          | none =>
                                            cases gep : pObj.get "endPort" with
                                            | none =>
                                              rw [gp, gep] at hp'; dsimp only at hp'
                                              split at hp'; · cases hp'
                                              split at hp'; · cases hp'
                                              cases hp'
                                              exact ⟨by rcases hprTU with rfl | rfl <;> decide, trivial⟩
                                            | some _ => rw [gp, gep] at hp'; dsimp only at hp'; cases hp'
                                          | some pv0 =>
                                            cases pv0 with
                                            | str _ =>
                                              cases gep : pObj.get "endPort" with
                                              | none =>
                                                rw [gp, gep] at hp'; dsimp only at hp'
                                                split at hp'; · cases hp'
                                                split at hp'; · cases hp'
                                                cases hp'
                                              | some ev0 =>
                                                cases ev0 with
                                                | int hi =>
                                                  rw [gp, gep] at hp'; dsimp only at hp'
                                                  split at hp'
                                                  · split at hp'; · cases hp'
                                                    split at hp'; · cases hp'
                                                    cases hp'
                                                  · cases hp'
                                                | null | bool _ | str _ | arr _ | obj _ => rw [gp, gep] at hp'; dsimp only at hp'; cases hp'
                                            | int lo =>
                                              cases gep : pObj.get "endPort" with
                                              | none =>
                                                rw [gp, gep] at hp'; dsimp only at hp'
                                                split at hp'
                                                · rename_i hr1
                                                  split at hp'; · cases hp'
                                                  split at hp'; · cases hp'
                                                  cases hp'
                                                  have hr1' := decide_eq_true_eq.mp hr1
                                                  exact ⟨by rcases hprTU with rfl | rfl <;> decide, hr1'.1, Int.le_refl lo, hr1'.2, hprTU⟩
                                                · cases hp'
                                              | some ev0 =>
                                                cases ev0 with
                                                | int hi =>
                                                  rw [gp, gep] at hp'; dsimp only at hp'
                                                  split at hp'
                                                  · rename_i hr2
                                                    split at hp'; · cases hp'
                                                    split at hp'; · cases hp'
                                                    cases hp'
                                                    have hr2' := decide_eq_true_eq.mp hr2
                                                    exact ⟨by rcases hprTU with rfl | rfl <;> decide, hr2'.1, hr2'.2.1, hr2'.2.2, hprTU⟩
                                                  · cases hp'
                                                | null | bool _ | str _ | arr _ | obj _ => rw [gp, gep] at hp'; dsimp only at hp'; cases hp'
                                            | null | bool _ | arr _ | obj _ => rw [gp] at hp'; cases pObj.get "endPort" <;> (dsimp only at hp'; cases hp')
                                        cases gpr : pObj.get "protocol" with
                                        | none => rw [gpr] at hports; dsimp only at hports; exact hprStep .tcp false (Or.inl rfl) hports
                                        | some x =>
                                          cases x with
                                          | str s =>
                                            rw [gpr] at hports
                                            by_cases h1 : s = "TCP"
                                            · subst h1; exact hprStep .tcp false (Or.inl rfl) hports
                                            · by_cases h2 : s = "UDP"
                                              · subst h2; exact hprStep .udp false (Or.inr rfl) hports
                                              · by_cases h3 : s = "SCTP"
                                                · subst h3; exact hprStep .tcp true (Or.inl rfl) hports
                                                · simp [h1, h2, h3] at hports
                                          | null | bool _ | int _ | arr _ | obj _ => rw [gpr] at hports; dsimp only at hports; cases hports
                                      | null | bool _ | int _ | str _ | arr _ => dsimp only at hports; cases hports
                                    | cons _ _ => cases p1 <;> ((try dsimp only at hports); cases hports)
                                | null | bool _ | int _ | str _ | obj _ => dsimp only at hports; cases hports
                            refine ⟨?_, ?_, ?_⟩
                            · intro r hr
                              rcases List.mem_cons.mp hr with rfl | hrt
                              · exact ⟨isRuleKey_dirIdx dirKey idx hdirK, hpeerV, hppV.1, hppV.2⟩
                              · exact ihV r hrt
                            · intro hde sawEgr ingIdx
                              have hdkE := hdirE hde
                              subst hde; subst hdkE
                              simp [canonicalNetpolRulesAux, ihE rfl true ingIdx]
                            · intro hdi egrRules hegr
                              have hdkI := hdirI hdi
                              subst hdi; subst hdkI
                              simp [canonicalNetpolRulesAux, ihI rfl egrRules hegr]
                  | null | bool _ | int _ | str _ | arr _ => rw [hpf] at h; dsimp only at h; cases h
                | cons _ _ => cases p0 <;> (rw [hpf] at h; cases h)
              | nil => rw [hpf] at h; dsimp only at h; cases h
            | null | bool _ | int _ | str _ | obj _ => rw [hpf] at h; dsimp only at h; cases h
      cases dir with
      | ingress => exact hbody "ingress" "from" (Or.inl rfl) (fun _ => rfl) (fun hc => by cases hc) h
      | egress => exact hbody "egress" "to" (Or.inr rfl) (fun hc => by cases hc) (fun _ => rfl) h
    | null | bool _ | int _ | str _ | arr _ => simp [decodeKrmNetpolDirRulesAux] at h

theorem insertContainerStatus_length (c : ContainerStatusIR) :
    ∀ (xs : List ContainerStatusIR), (insertContainerStatus c xs).length = xs.length + 1
  | [] => rfl
  | x :: xs => by
    simp only [insertContainerStatus]
    split
    · rfl
    · simp [insertContainerStatus_length c xs]

theorem sortContainerStatuses_length :
    ∀ (xs : List ContainerStatusIR), (sortContainerStatuses xs).length = xs.length
  | [] => rfl
  | x :: xs => by
    simp only [sortContainerStatuses, insertContainerStatus_length, sortContainerStatuses_length xs, List.length_cons]

theorem parseKrmCSState_valid {sObj : KrmFields} {sk : KrmCSStateKind}
    (h : parseKrmCSState sObj = .ok sk) :
    ∀ tObj ec, sk = .terminated tObj ec → Nayutar.OrderedSet.inInt64 ec = true := by
  intro tObj ec hsk
  unfold parseKrmCSState at h
  dsimp only at h
  cases h1 : sObj.get "running" <;> cases h2 : sObj.get "terminated" <;> cases h3 : sObj.get "waiting" <;>
    simp [h1, h2, h3] at h
  · cases h; cases hsk
  · rename_i v
    cases v with
    | obj wObj => dsimp only at h; cases h; cases hsk
    | null | bool _ | int _ | str _ | arr _ => cases h
  · rename_i v
    cases v with
    | obj to_ =>
      dsimp only at h
      cases hec : to_.get "exitCode" with
      | none => rw [hec] at h; cases h
      | some ev =>
        cases ev with
        | int ec0 =>
          rw [hec] at h; dsimp only at h
          split at h
          · rename_i hin; cases h; cases hsk; exact hin
          · cases h
        | null | bool _ | str _ | arr _ | obj _ => rw [hec] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => cases h
  · rename_i v
    cases v with
    | obj rObj => dsimp only at h; cases h; cases hsk
    | null | bool _ | int _ | str _ | arr _ => cases h

theorem parseKrmCSPass1_valid :
    ∀ {seen : List String} {items : List KrmValue} {parsed : List ParsedKrmCS},
    parseKrmCSPass1 seen items = .ok parsed →
    parsed.length = items.length ∧
    (parsed.map ParsedKrmCS.name).Nodup ∧
    (∀ k ∈ parsed.map ParsedKrmCS.name, k ∉ seen) ∧
    (∀ p ∈ parsed,
      Nayutar.Netpol.isValidTenantName p.name = true ∧
      (∀ n, p.restartCount = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64) ∧
      (∀ tObj ec, p.stateKind = .terminated tObj ec → Nayutar.OrderedSet.inInt64 ec = true) ∧
      (∀ tObj ec, p.lastTerm = some (tObj, ec) → Nayutar.OrderedSet.inInt64 ec = true))
  | _, [], parsed, h => by
    simp only [parseKrmCSPass1, Except.ok.injEq] at h; subst h
    exact ⟨rfl, List.Pairwise.nil, fun _ hm => (nomatch hm), fun _ hm => nomatch hm⟩
  | seen, it :: rest, parsed, h => by
    cases it with
    | obj csObj =>
      simp only [parseKrmCSPass1, bind, Except.bind] at h
      cases hnm : csObj.get "name" with
      | none => rw [hnm] at h; cases h
      | some nv =>
        cases nv with
        | str cName =>
          rw [hnm] at h; dsimp only at h
          cases hvn : Nayutar.Netpol.isValidTenantName cName with
          | false => rw [hvn] at h; cases h
          | true =>
            rw [hvn] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
            split at h; · cases h
            rename_i hnotSeen
            have hnotSeen' : cName ∉ seen := by simpa [list_contains_eq_false_iff] using hnotSeen
            cases hrc : decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (csObj.get "restartCount") with
            | error _ => rw [hrc] at h; cases h
            | ok rc =>
              rw [hrc] at h; dsimp only at h
              have hrcOk : ∀ n, rc = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64 := by
                intro n hn; unfold decKrmOptIntRange at hrc
                generalize csObj.get "restartCount" = grc_ at hrc
                cases grc_ with
                | none => cases hrc; cases hn
                | some w =>
                  cases w with
                  | int x =>
                    dsimp only at hrc; split at hrc
                    · rename_i hrng; cases hrc; cases hn; exact decide_eq_true_eq.mp hrng
                    · cases hrc
                  | _ => cases hrc
              have hAfterState : ∀ (stateObj : Option KrmFields) (stateKind : KrmCSStateKind),
                  (∀ tObj ec, stateKind = .terminated tObj ec → Nayutar.OrderedSet.inInt64 ec = true) →
                  ((do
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
                    let tl ← parseKrmCSPass1 (cName :: seen) rest
                    Except.ok ({ obj := csObj, name := cName, restartCount := rc, stateObj := stateObj, stateKind := stateKind, lastStateObj := lastStateObj, lastTerm := lastTerm } :: tl)) :
                    Except Error (List ParsedKrmCS)) = .ok parsed →
                  parsed.length = (KrmValue.obj csObj :: rest).length ∧
                  (parsed.map ParsedKrmCS.name).Nodup ∧
                  (∀ k ∈ parsed.map ParsedKrmCS.name, k ∉ seen) ∧
                  (∀ p ∈ parsed,
                    Nayutar.Netpol.isValidTenantName p.name = true ∧
                    (∀ n, p.restartCount = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64) ∧
                    (∀ tObj ec, p.stateKind = .terminated tObj ec → Nayutar.OrderedSet.inInt64 ec = true) ∧
                    (∀ tObj ec, p.lastTerm = some (tObj, ec) → Nayutar.OrderedSet.inInt64 ec = true)) := by
                intro stateObj stateKind hskOk hs
                simp only [bind, Except.bind] at hs
                have hAfterLast : ∀ (lastStateObj : Option KrmFields) (lastTerm : Option (KrmFields × Int)),
                    (∀ tObj ec, lastTerm = some (tObj, ec) → Nayutar.OrderedSet.inInt64 ec = true) →
                    ((do
                      let tl ← parseKrmCSPass1 (cName :: seen) rest
                      Except.ok ({ obj := csObj, name := cName, restartCount := rc, stateObj := stateObj, stateKind := stateKind, lastStateObj := lastStateObj, lastTerm := lastTerm } :: tl)) :
                      Except Error (List ParsedKrmCS)) = .ok parsed →
                    parsed.length = (KrmValue.obj csObj :: rest).length ∧
                    (parsed.map ParsedKrmCS.name).Nodup ∧
                    (∀ k ∈ parsed.map ParsedKrmCS.name, k ∉ seen) ∧
                    (∀ p ∈ parsed,
                      Nayutar.Netpol.isValidTenantName p.name = true ∧
                      (∀ n, p.restartCount = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64) ∧
                      (∀ tObj ec, p.stateKind = .terminated tObj ec → Nayutar.OrderedSet.inInt64 ec = true) ∧
                      (∀ tObj ec, p.lastTerm = some (tObj, ec) → Nayutar.OrderedSet.inInt64 ec = true)) := by
                  intro lastStateObj lastTerm hltOk hl
                  simp only [bind, Except.bind] at hl
                  cases htl : parseKrmCSPass1 (cName :: seen) rest with
                  | error _ => rw [htl] at hl; cases hl
                  | ok tl =>
                    rw [htl] at hl; cases hl
                    obtain ⟨ihLen, ihNd, ihSeen, ihV⟩ := parseKrmCSPass1_valid htl
                    refine ⟨by simp [ihLen], List.nodup_cons.mpr ⟨fun hm => ihSeen cName hm List.mem_cons_self, ihNd⟩, ?_, ?_⟩
                    · intro k hk
                      rcases List.mem_cons.mp hk with rfl | hkt
                      · exact hnotSeen'
                      · exact fun hse => ihSeen k hkt (List.mem_cons_of_mem cName hse)
                    · intro p hp
                      rcases List.mem_cons.mp hp with rfl | hpt
                      · exact ⟨hvn, hrcOk, hskOk, hltOk⟩
                      · exact ihV p hpt
                split at hs
                · exact hAfterLast none none (fun _ _ hc => by cases hc) hs
                · cases hls : csObj.get "lastState" with
                  | none => rw [hls] at hs; dsimp only at hs; exact hAfterLast none none (fun _ _ hc => by cases hc) hs
                  | some lsv =>
                    cases lsv with
                    | obj lsObj =>
                      rw [hls] at hs; dsimp only at hs
                      cases ht : lsObj.get "terminated" with
                      | none => rw [ht] at hs; dsimp only at hs; exact hAfterLast (some lsObj) none (fun _ _ hc => by cases hc) hs
                      | some tv =>
                        cases tv with
                        | obj tObj =>
                          rw [ht] at hs; dsimp only at hs
                          cases hec : tObj.get "exitCode" with
                          | none => rw [hec] at hs; cases hs
                          | some ev =>
                            cases ev with
                            | int ec =>
                              rw [hec] at hs; dsimp only at hs
                              cases hin : Nayutar.OrderedSet.inInt64 ec with
                              | false => simp [hin] at hs
                              | true =>
                                simp only [Bool.false_eq_true, ite_false, hin, ite_true] at hs
                                exact hAfterLast (some lsObj) (some (tObj, ec)) (fun _ _ hq => by cases hq; exact hin) hs
                            | _ => rw [hec] at hs; cases hs
                        | _ => rw [ht] at hs; cases hs
                    | _ => rw [hls] at hs; cases hs
              cases hst : csObj.get "state" with
              | none => rw [hst] at h; dsimp only at h; exact hAfterState none .none (fun _ _ hc => by cases hc) h
              | some sv =>
                cases sv with
                | obj sObj =>
                  rw [hst] at h; dsimp only at h
                  cases hsk : parseKrmCSState sObj with
                  | error _ => rw [hsk] at h; cases h
                  | ok sk => rw [hsk] at h; dsimp only at h; exact hAfterState (some sObj) sk (parseKrmCSState_valid hsk) h
                | _ => rw [hst] at h; cases h
        | _ => rw [hnm] at h; cases h
    | null | bool _ | int _ | str _ | arr _ => simp [parseKrmCSPass1] at h

theorem projectKrmCSPass2_valid {mode : Mode} :
    ∀ {parsed : List ParsedKrmCS} {cs : List ContainerStatusIR} {dr : List String},
    (∀ p ∈ parsed,
      Nayutar.Netpol.isValidTenantName p.name = true ∧
      (∀ tObj ec, p.stateKind = .terminated tObj ec → Nayutar.OrderedSet.inInt64 ec = true) ∧
      (∀ tObj ec, p.lastTerm = some (tObj, ec) → Nayutar.OrderedSet.inInt64 ec = true)) →
    projectKrmCSPass2 mode parsed = .ok (cs, dr) →
    cs.map ContainerStatusIR.name = parsed.map ParsedKrmCS.name ∧
    cs.length = parsed.length ∧
    (∀ c ∈ cs, ValidContainerStatus c)
  | [], cs, dr, _, h => by
    simp only [projectKrmCSPass2, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, rfl⟩
    exact ⟨rfl, rfl, fun _ hm => nomatch hm⟩
  | p :: rest, cs, dr, hpV, h => by
    obtain ⟨hpName, hpSk, hpLt⟩ := hpV p List.mem_cons_self
    simp only [projectKrmCSPass2, bind, Except.bind] at h
    cases hx0 : checkExtraKrmFields mode _ _ p.obj with
    | error _ => rw [hx0] at h; cases h
    | ok d0 =>
      rw [hx0] at h; dsimp only at h
      have hStep : ∀ (stStr : String) (stExit : Option Int) (d1 : List String),
          (stStr = "pending" ∨ stStr = "running" ∨ stStr = "exited") →
          (∀ n, stExit = some n → Nayutar.OrderedSet.inInt64 n = true) →
          (stStr = "exited" → stExit.isSome = true) →
          ((do
            let (le, d2) : Option Int × List String ←
              if (match p.stateKind with | .terminated _ _ => true | _ => false) then Except.ok (stExit, [])
              else
                match p.lastStateObj with
                | none => Except.ok (stExit, [])
                | some lsObj => do
                  let dl0 ← checkExtraKrmFields mode ("status.containerStatuses." ++ p.name ++ ".lastState") ["terminated"] lsObj
                  match p.lastTerm with
                  | some (tObj, ec) => do
                    let dl1 ← checkExtraKrmFields mode ("status.containerStatuses." ++ p.name ++ ".lastState.terminated") ["exitCode"] tObj
                    Except.ok (some ec, dl0 ++ dl1)
                  | none =>
                    match lsObj with
                    | .nil =>
                      match mode with
                      | .strict => Except.error Error.unsupportedFeature
                      | .oracleProject => Except.ok (stExit, dl0 ++ ["status.containerStatuses." ++ p.name ++ ".lastState"])
                    | _ => Except.ok (stExit, dl0)
            let c0 : ContainerStatusIR := { name := p.name, state := stStr, lastExitCode := le }
            let (tl, dTl) ← projectKrmCSPass2 mode rest
            Except.ok (c0 :: tl, d0 ++ d1 ++ d2 ++ dTl)) :
            Except Error (List ContainerStatusIR × List String)) = .ok (cs, dr) →
          cs.map ContainerStatusIR.name = (p :: rest).map ParsedKrmCS.name ∧
          cs.length = (p :: rest).length ∧
          (∀ c ∈ cs, ValidContainerStatus c) := by
        intro stStr stExit d1 hstOk hseOk hexitOk hs
        simp only [bind, Except.bind] at hs
        have hFin : ∀ (le : Option Int) (d2 : List String),
            (∀ n, le = some n → Nayutar.OrderedSet.inInt64 n = true) →
            (stStr = "exited" → le.isSome = true) →
            ((do
              let c0 : ContainerStatusIR := { name := p.name, state := stStr, lastExitCode := le }
              let (tl, dTl) ← projectKrmCSPass2 mode rest
              Except.ok (c0 :: tl, d0 ++ d1 ++ d2 ++ dTl)) :
              Except Error (List ContainerStatusIR × List String)) = .ok (cs, dr) →
            cs.map ContainerStatusIR.name = (p :: rest).map ParsedKrmCS.name ∧
            cs.length = (p :: rest).length ∧
            (∀ c ∈ cs, ValidContainerStatus c) := by
          intro le d2 hleOk hleEx hf
          simp only [bind, Except.bind] at hf
          cases htl : projectKrmCSPass2 mode rest with
          | error _ => rw [htl] at hf; cases hf
          | ok ptl =>
            rw [htl] at hf; rcases ptl with ⟨tl, dTl⟩; cases hf
            obtain ⟨ihMap, ihLen, ihV⟩ := projectKrmCSPass2_valid (fun q hq => hpV q (List.mem_cons_of_mem p hq)) htl
            refine ⟨by simp [ihMap], by simp [ihLen], fun c hc => ?_⟩
            rcases List.mem_cons.mp hc with rfl | hct
            · exact ⟨hpName, hstOk, hleOk, hleEx⟩
            · exact ihV c hct
        split at hs
        · exact hFin stExit [] hseOk hexitOk hs
        · cases hls : p.lastStateObj with
          | none => rw [hls] at hs; dsimp only at hs; exact hFin stExit [] hseOk hexitOk hs
          | some lsObj =>
            rw [hls] at hs; dsimp only at hs
            cases hdl0 : checkExtraKrmFields mode _ ["terminated"] lsObj with
            | error _ => rw [hdl0] at hs; cases hs
            | ok dl0 =>
              rw [hdl0] at hs; dsimp only at hs
              cases hlt : p.lastTerm with
              | some pt =>
                rcases pt with ⟨tObj, ec⟩
                rw [hlt] at hs; dsimp only at hs
                cases hdl1 : checkExtraKrmFields mode _ ["exitCode"] tObj with
                | error _ => rw [hdl1] at hs; cases hs
                | ok dl1 =>
                  rw [hdl1] at hs; dsimp only at hs
                  exact hFin (some ec) (dl0 ++ dl1) (fun _ hq => by cases hq; exact hpLt tObj ec hlt) (fun _ => rfl) hs
              | none =>
                rw [hlt] at hs; dsimp only at hs
                cases lsObj with
                | nil =>
                  cases mode with
                  | strict => cases hs
                  | oracleProject => exact hFin stExit _ hseOk hexitOk hs
                | cons _ _ _ => exact hFin stExit dl0 hseOk hexitOk hs
      cases hso : p.stateObj with
      | none =>
        rw [hso] at h; dsimp only at h
        exact hStep "pending" none [] (Or.inl rfl) (fun _ hc => by cases hc) (fun hc => by simp at hc) h
      | some sObj =>
        rw [hso] at h; dsimp only at h
        cases hds0 : checkExtraKrmFields mode _ ["running", "terminated", "waiting"] sObj with
        | error _ => rw [hds0] at h; cases h
        | ok ds0 =>
          rw [hds0] at h; dsimp only at h
          cases hsk : p.stateKind with
          | none =>
            rw [hsk] at h; dsimp only at h
            have hStep' := hStep; simp only [hsk] at hStep'
            exact hStep' "pending" none ds0 (Or.inl rfl) (fun _ hc => by cases hc) (fun hc => by simp at hc) h
          | running rObj =>
            rw [hsk] at h; dsimp only at h
            cases hds1 : checkExtraKrmFields mode _ [] rObj with
            | error _ => rw [hds1] at h; cases h
            | ok ds1 =>
              rw [hds1] at h; dsimp only at h
              have hStep' := hStep; simp only [hsk] at hStep'
              exact hStep' "running" none (ds0 ++ ds1) (Or.inr (Or.inl rfl)) (fun _ hc => by cases hc) (fun hc => by simp at hc) h
          | terminated tObj ec =>
            rw [hsk] at h; dsimp only at h
            cases hds1 : checkExtraKrmFields mode _ ["exitCode"] tObj with
            | error _ => rw [hds1] at h; cases h
            | ok ds1 =>
              rw [hds1] at h; dsimp only at h
              have hStep' := hStep; simp only [hsk] at hStep'
              exact hStep' "exited" (some ec) (ds0 ++ ds1) (Or.inr (Or.inr rfl)) (fun _ hq => by cases hq; exact hpSk tObj ec hsk) (fun _ => rfl) h
          | waiting wObj =>
            rw [hsk] at h; dsimp only at h
            cases hds1 : checkExtraKrmFields mode _ [] wObj with
            | error _ => rw [hds1] at h; cases h
            | ok ds1 =>
              rw [hds1] at h; dsimp only at h
              have hStep' := hStep; simp only [hsk] at hStep'
              exact hStep' "pending" none (ds0 ++ ds1) (Or.inl rfl) (fun _ hc => by cases hc) (fun hc => by simp at hc) h

theorem resolveRestartCount_valid {mode : Mode} {parsed : List ParsedKrmCS}
    {rc : Option Int} {d : List String}
    (hpOk : ∀ p ∈ parsed, ∀ n, p.restartCount = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64)
    (h : resolveRestartCount mode parsed = .ok (rc, d)) :
    ∀ n, rc = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64 := by
  intro n hn
  unfold resolveRestartCount at h
  dsimp only at h
  by_cases hAny : (!parsed.any (fun p => p.restartCount.isSome)) = true
  · rw [ite_eq_left hAny] at h; cases h; cases hn
  · rw [ite_eq_right hAny] at h
    cases parsed with
    | nil => cases h; cases hn
    | cons p0 rest =>
      dsimp only at h
      cases hrc0 : p0.restartCount with
      | none =>
        rw [hrc0] at h; cases mode <;> cases h; cases hn
      | some firstRC =>
        rw [hrc0] at h; dsimp only at h
        split at h
        · cases h; cases hn; exact hpOk p0 List.mem_cons_self n hrc0
        · cases mode <;> cases h; cases hn


end Nayutar.K8sMap.Proof
