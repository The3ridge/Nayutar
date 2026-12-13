import Nayutar.K8sMap
import Nayutar.Proofs.OrderedSet
import Nayutar.Proofs.K8sMap.DecodeEnvelope
import Nayutar.Proofs.K8sMap.EncodeEnvelope
import Nayutar.Proofs.K8sMap.EncodeKrmSorted
import Nayutar.Proofs.K8sMap.DecodeKrmEncodeKrm

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

/-! ### Part 10: Theorem 1 (`k8smap_roundtrip_canonical`) -/

theorem at_unique : ∀ (p : List String) (v x : Value),
    v.unique = true → v.at p = some x → x.unique = true
  | [], v, x, hv, hat => by
    cases v <;> (simp only [Value.at, Option.some.injEq] at hat; subst hat; exact hv)
  | k :: rest, v, x, hv, hat => by
    cases v with
    | record fs =>
      simp only [unique_record, Bool.and_eq_true] at hv
      simp only [Value.at] at hat
      cases hg : fs.get k with
      | none => rw [hg] at hat; cases hat
      | some w =>
        rw [hg] at hat
        exact at_unique rest w x (fields_unique_get fs k w hv.2 hg) hat
    | _ => simp [Value.at] at hat

theorem at_eqv_exists : ∀ (p : List String) (a b va : Value),
    a.unique = true → b.unique = true → Value.eqv a b = true →
    a.at p = some va → ∃ vb, b.at p = some vb ∧ Value.eqv va vb = true
  | [], a, b, va, _, _, heqv, hat => by
    have hEq : a = va := by cases a <;> (simp only [Value.at, Option.some.injEq] at hat; exact hat)
    subst hEq
    refine ⟨b, ?_, heqv⟩
    cases b <;> rfl
  | k :: rest, a, b, va, ha, hb, heqv, hat => by
    cases a with
    | record fs =>
      cases b with
      | record gs =>
        simp only [unique_record, Bool.and_eq_true] at ha hb
        simp only [Value.at] at hat
        cases hg : fs.get k with
        | none => rw [hg] at hat; cases hat
        | some wa =>
          rw [hg] at hat
          obtain ⟨hfwd, _⟩ := record_eqv_get_iff ha.1 hb.1 heqv
          obtain ⟨wb, hbg, hww⟩ := hfwd k wa hg
          obtain ⟨vb, hbat, hveqv⟩ := at_eqv_exists rest wa wb va
            (fields_unique_get fs k wa ha.2 hg) (fields_unique_get gs k wb hb.2 hbg) hww hat
          exact ⟨vb, by simp [Value.at, hbg, hbat], hveqv⟩
      | _ => simp [Value.eqv] at heqv
    | _ => simp [Value.at] at hat

theorem insertEntry_map_key_order (e1 e2 : Nayutar.OrderedSet.Entry)
    (hk : e1.key = e2.key) (ho : e1.order = e2.order) :
    ∀ {xs ys : List Nayutar.OrderedSet.Entry},
    xs.map Nayutar.OrderedSet.Entry.key = ys.map Nayutar.OrderedSet.Entry.key →
    xs.map Nayutar.OrderedSet.Entry.order = ys.map Nayutar.OrderedSet.Entry.order →
    (Nayutar.OrderedSet.insertEntry e1 xs).map Nayutar.OrderedSet.Entry.key =
      (Nayutar.OrderedSet.insertEntry e2 ys).map Nayutar.OrderedSet.Entry.key ∧
    (Nayutar.OrderedSet.insertEntry e1 xs).map Nayutar.OrderedSet.Entry.order =
      (Nayutar.OrderedSet.insertEntry e2 ys).map Nayutar.OrderedSet.Entry.order
  | [], [], _, _ => by simp [Nayutar.OrderedSet.insertEntry, hk, ho]
  | [], _ :: _, hmk, _ => by simp at hmk
  | _ :: _, [], hmk, _ => by simp at hmk
  | x :: xs, y :: ys, hmk, hmo => by
    simp only [List.map_cons, List.cons.injEq] at hmk hmo
    simp only [Nayutar.OrderedSet.insertEntry, ho, hmo.1]
    split
    · simp [hk, ho, hmk.1, hmk.2, hmo.1, hmo.2]
    · obtain ⟨ihk, iho⟩ := insertEntry_map_key_order e1 e2 hk ho hmk.2 hmo.2
      simp [hmk.1, hmo.1, ihk, iho]

theorem sortEntries_map_key_order :
    ∀ {xs ys : List Nayutar.OrderedSet.Entry},
    xs.map Nayutar.OrderedSet.Entry.key = ys.map Nayutar.OrderedSet.Entry.key →
    xs.map Nayutar.OrderedSet.Entry.order = ys.map Nayutar.OrderedSet.Entry.order →
    (Nayutar.OrderedSet.sortEntries xs).map Nayutar.OrderedSet.Entry.key =
      (Nayutar.OrderedSet.sortEntries ys).map Nayutar.OrderedSet.Entry.key ∧
    (Nayutar.OrderedSet.sortEntries xs).map Nayutar.OrderedSet.Entry.order =
      (Nayutar.OrderedSet.sortEntries ys).map Nayutar.OrderedSet.Entry.order
  | [], [], _, _ => ⟨rfl, rfl⟩
  | [], _ :: _, hmk, _ => by simp at hmk
  | _ :: _, [], hmk, _ => by simp at hmk
  | x :: xs, y :: ys, hmk, hmo => by
    simp only [List.map_cons, List.cons.injEq] at hmk hmo
    obtain ⟨ihk, iho⟩ := sortEntries_map_key_order hmk.2 hmo.2
    exact insertEntry_map_key_order x y hmk.1 hmo.1 ihk iho

theorem extractEntries_completeNetpolRulesFields :
    ∀ {rfs : Fields} {rawC : List Nayutar.OrderedSet.Entry},
    Nayutar.OrderedSet.extractEntries (completeNetpolRulesFields rfs) = some rawC →
    ∃ raw, Nayutar.OrderedSet.extractEntries rfs = some raw ∧
      raw.map Nayutar.OrderedSet.Entry.key = rawC.map Nayutar.OrderedSet.Entry.key ∧
      raw.map Nayutar.OrderedSet.Entry.order = rawC.map Nayutar.OrderedSet.Entry.order
  | .nil, rawC, h => by
    simp only [completeNetpolRulesFields, Nayutar.OrderedSet.extractEntries, Option.some.injEq] at h
    subst h; exact ⟨[], rfl, rfl, rfl⟩
  | .cons k v rest, rawC, h => by
    cases v with
    | record rec =>
      simp only [completeNetpolRulesFields, Nayutar.OrderedSet.extractEntries] at h
      split at h
      · cases h
      · rename_i hvk
        have hord : (completeNetpolRuleFields rec).get Nayutar.OrderedSet.orderField = rec.get Nayutar.OrderedSet.orderField := by
          unfold completeNetpolRuleFields
          exact insertFieldIfAbsent_get_ne (by decide : Nayutar.OrderedSet.orderField ≠ "protocol") _ _
        rw [hord] at h
        cases ho : rec.get Nayutar.OrderedSet.orderField with
        | none => rw [ho] at h; cases h
        | some v__19 =>
          cases v__19 with
          | int ord =>
            rw [ho] at h; dsimp only at h
            split at h
            · cases h
            · rename_i hin
              cases htl : Nayutar.OrderedSet.extractEntries (completeNetpolRulesFields rest) with
              | none => rw [htl] at h; cases h
              | some tlC =>
                rw [htl] at h; cases h
                obtain ⟨tl, htlOrig, hmk, hmo⟩ := extractEntries_completeNetpolRulesFields htl
                refine ⟨{ key := k, order := ord, value := Nayutar.OrderedSet.stripField rec Nayutar.OrderedSet.orderField } :: tl,
                  ?_, by simp [hmk], by simp [hmo]⟩
                simp [Nayutar.OrderedSet.extractEntries, hvk, ho, hin, htlOrig]
          | _ => rw [ho] at h; cases h
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp only [completeNetpolRulesFields, Nayutar.OrderedSet.extractEntries] at h
      split at h <;> cases h

theorem entries_of_completeNetpolRulesFields {rfs : Fields} {esC : List Nayutar.OrderedSet.Entry}
    (hu : (Value.record rfs).unique = true)
    (h : Nayutar.OrderedSet.entries (completeNetpolRulesFields rfs) = .ok esC) :
    ∃ es, Nayutar.OrderedSet.entries rfs = .ok es ∧
      es.map Nayutar.OrderedSet.Entry.key = esC.map Nayutar.OrderedSet.Entry.key ∧
      es.map Nayutar.OrderedSet.Entry.order = esC.map Nayutar.OrderedSet.Entry.order := by
  unfold Nayutar.OrderedSet.entries at h
  split at h
  · cases h
  · cases hex : Nayutar.OrderedSet.extractEntries (completeNetpolRulesFields rfs) with
    | none => rw [hex] at h; cases h
    | some rawC =>
      rw [hex] at h; dsimp only at h
      split at h
      · cases h
      · rename_i hnodupC
        cases h
        obtain ⟨raw, hraw, hmk, hmo⟩ := extractEntries_completeNetpolRulesFields hex
        have hnodup : Nayutar.OrderedSet.hasDup (raw.map Nayutar.OrderedSet.Entry.order) = false := by
          rw [hmo]; simpa using hnodupC
        obtain ⟨hsk, hso⟩ := sortEntries_map_key_order hmk hmo
        refine ⟨Nayutar.OrderedSet.sortEntries raw, ?_, hsk, hso⟩
        unfold Nayutar.OrderedSet.entries
        simp [hu, hraw, hnodup]

theorem complete_canonValue (doc : Value) (hu : doc.unique = true) :
    complete (canonValue doc) = complete doc := by
  unfold complete; dsimp only
  rw [canonValue_of_sorted (canonValue doc) (canonValue_treeSorted doc hu)]

theorem k8smap_roundtrip_canonical_proof (tenant : String) (doc : Value) (out : ToKRMResult)
    (hto : toKRM tenant doc = .ok out) :
    ∃ res, fromKRM .strict out.primary = .ok res ∧
      res.tenant = tenant ∧
      res.droppedFields = [] ∧
      Value.eqv res.doc (complete doc) = true ∧
      (∀ rules rules',
        doc.at ["spec", "rules"] = some (.record rules) →
        res.doc.at ["spec", "rules"] = some (.record rules') →
        ∃ es es', Nayutar.OrderedSet.entries rules = .ok es ∧
          Nayutar.OrderedSet.entries rules' = .ok es' ∧
          es.map Nayutar.OrderedSet.Entry.key = es'.map Nayutar.OrderedSet.Entry.key ∧
          es.map Nayutar.OrderedSet.Entry.order = es'.map Nayutar.OrderedSet.Entry.order) := by
  unfold toKRM at hto
  split at hto
  · cases hto
  · rename_i hdocU
    have hdocU' : doc.unique = true := by simpa using hdocU
    split at hto
    · cases hto
    · rename_i hten
      have hten' : Nayutar.Netpol.isValidTenantName tenant = true := by simpa using hten
      cases hdec : decodeEnvelope (canonValue doc) with
      | error _ => rw [hdec] at hto; cases hto
      | ok ir =>
        rw [hdec] at hto; cases hto
        obtain ⟨hvalIR, heqvCompCanon⟩ :=
          decodeEnvelope_validIR_and_complete (canonValue_treeSorted doc hdocU') hdec
        rw [complete_canonValue doc hdocU'] at heqvCompCanon
        have hsortedKrm : krmTreeSorted (encodeKRM tenant ir).primary := encodeKRM_sorted tenant ir hvalIR
        have hkrmU : (encodeKRM tenant ir).primary.unique = true := krmUnique_of_sorted _ hsortedKrm
        have hcanonKrm : canonKrm (encodeKRM tenant ir).primary = (encodeKRM tenant ir).primary :=
          canonKrm_of_sorted _ hsortedKrm
        have hdecKrm : decodeKRM .strict (encodeKRM tenant ir).primary = .ok (tenant, ir, []) :=
          decodeKRM_encodeKRM tenant ir hten' hvalIR
        obtain ⟨hshapeEnc, hvsEnc, hrefsEnc⟩ := encodeEnvelope_valid hvalIR
        let res : FromKRMResult := { tenant := tenant, doc := encodeEnvelope ir, droppedFields := [] }
        have hfrom : fromKRM .strict (encodeKRM tenant ir).primary = .ok res := by
          unfold fromKRM
          simp [hkrmU, hcanonKrm, hdecKrm, hten', hshapeEnc, hvsEnc, hrefsEnc, sortStringsUnique, res]
        refine ⟨res, hfrom, rfl, rfl, heqvCompCanon, ?_⟩
        intro rules rules' hdocAt hresAt
        -- Extract OrderedSet entries directly from ir.body = .networkpolicy ns!
        have hnp : ∃ ns, ir.body = .networkpolicy ns ∧ ns.rules ≠ [] ∧
            rules' = Nayutar.OrderedSet.buildFromItems 0 (ns.rules.map netpolRuleToItem) := by
          simp only [res, encodeEnvelope] at hresAt
          cases hb : ir.body with
          | workload ws st =>
            rw [hb] at hresAt
            simp only [Value.at, Fields.get, encodeWorkloadSpec] at hresAt
            cases hre_ : ws.refs.isEmpty <;> simp [hre_, Nayutar.Envelope.optField, Value.at, Fields.get] at hresAt
          | unit us st =>
            rw [hb] at hresAt
            simp only [Value.at, Fields.get, encodeUnitSpec] at hresAt
            cases ho_ : us.owner <;> cases hp_ : us.placement <;> cases hre_ : us.refs.isEmpty <;>
              simp [ho_, hp_, hre_, Nayutar.Envelope.optField, Value.at, Fields.get] at hresAt
          | secret dm =>
            rw [hb] at hresAt
            cases hdm_ : dm.isEmpty <;> simp [hdm_, Nayutar.Envelope.optField, Value.at, Fields.get] at hresAt
          | configmap dm =>
            rw [hb] at hresAt
            cases hdm_ : dm.isEmpty <;> simp [hdm_, Nayutar.Envelope.optField, Value.at, Fields.get] at hresAt
          | networkpolicy ns =>
            rw [hb] at hresAt
            have hbV := hvalIR.2; rw [hb] at hbV
            obtain ⟨_, hcanR, hboundR, hallV⟩ := hbV
            have hfk := fromKeyedSlice_netpolRules_ok hcanR hboundR (fun r hr => (hallV r hr).keyOk)
            simp only [Value.at, Fields.get, encodeNetpolSpec] at hresAt
            cases hne : ns.rules.isEmpty with
            | true => simp [hne, Nayutar.Envelope.optField, Value.at, Fields.get] at hresAt
            | false =>
              simp [hne, hfk, Nayutar.Envelope.optField, Value.at, Fields.get] at hresAt
              exact ⟨ns, rfl, by cases h : ns.rules <;> simp [h] at hne ⊢, hresAt.symm⟩
        obtain ⟨ns, hbodyNp, hnsNe, hrules'Eq⟩ := hnp
        have hbV := hvalIR.2; rw [hbodyNp] at hbV
        obtain ⟨hkindNp, hcanR, hboundR, hallV⟩ := hbV
        have hfk := fromKeyedSlice_netpolRules_ok hcanR hboundR (fun r hr => (hallV r hr).keyOk)
        have hfkItems : Nayutar.OrderedSet.fromItems (ns.rules.map netpolRuleToItem) = .ok rules' := by
          rw [hrules'Eq]
          unfold Nayutar.OrderedSet.fromKeyedSlice at hfk
          have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
          rw [hvkf] at hfk
          simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hfk
          rw [extractKeyedItems_netpolRules (fun r hr => (hallV r hr).keyOk)] at hfk
          exact hfk
        obtain ⟨_, es', hent', hlen', hat'⟩ := Nayutar.OrderedSet.fromItems_entries_roundtrip _ rules' hfkItems
        -- On the doc side: canonValue doc has .record canonRules eqv to rules, and decodeEnvelope parsed completeNetpolRulesFields canonRules!
        obtain ⟨cVal, hcAt, hcEqv⟩ := at_eqv_exists ["spec", "rules"] doc (canonValue doc) (.record rules)
          hdocU' (canonValue_unique doc hdocU') (value_eqv_canon_right doc hdocU') hdocAt
        cases cVal with
        | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
          simp [Value.eqv] at hcEqv
        | record canonRules =>
          have hRulesU : (Value.record rules).unique = true := at_unique ["spec", "rules"] doc (.record rules) hdocU' hdocAt
          have hCanonRulesU : (Value.record canonRules).unique = true :=
            at_unique ["spec", "rules"] (canonValue doc) (.record canonRules) (canonValue_unique doc hdocU') hcAt
          -- Extract esComp from hdec on canonValue doc
          have hCompEnt : ∃ esComp, Nayutar.OrderedSet.entries (completeNetpolRulesFields canonRules) = .ok esComp ∧
              esComp.length = ns.rules.length ∧
              ∀ (i : Nat) (hi : i < esComp.length) (hr : i < ns.rules.length),
                (esComp[i]'hi).key = (ns.rules[i]'hr).key ∧
                (esComp[i]'hi).order = Nayutar.OrderedSet.step * (Int.ofNat i + 1) := by
            cases hcd : canonValue doc with
            | record top =>
              rw [hcd] at hdec hcAt
              simp only [Value.at] at hcAt
              cases hsp : top.get "spec" with
              | none => rw [hsp] at hcAt; cases hcAt
              | some sv =>
                cases sv with
                | record sf =>
                  rw [hsp] at hcAt; dsimp only [Value.at] at hcAt
                  cases hrl : sf.get "rules" with
                  | none => rw [hrl] at hcAt; cases hcAt
                  | some rv =>
                    cases rv with
                    | record rfs =>
                      rw [hrl] at hcAt; simp only [Option.some.injEq, Value.record.injEq] at hcAt
                      subst hcAt
                      unfold decodeEnvelope at hdec
                      dsimp only at hdec
                      cases hta_ : fieldsKeysAllowed ["meta", "spec", "status"] top with
                      | false => rw [hta_] at hdec; simp only [Bool.not_false, ite_true] at hdec; cases hdec
                      | true =>
                      rw [hta_] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false, bind, Except.bind] at hdec
                      cases hm : top.get "meta" with
                      | none => rw [hm] at hdec; cases hdec
                      | some mv__ =>
                        cases mv__ with
                        | record m =>
                          rw [hm] at hdec; dsimp only at hdec
                          cases hns_ : (m.get "namespace").isSome with
                          | true => rw [hns_] at hdec; simp only [ite_true] at hdec; cases hdec
                          | false =>
                          rw [hns_] at hdec; simp only [Bool.false_eq_true, ite_false] at hdec
                          cases hg : decEnvGroup (m.get "group") with
                          | error _ => rw [hg] at hdec; cases hdec
                          | ok grp =>
                            rw [hg] at hdec; dsimp only at hdec
                            cases hk : decEnvKindStr (m.get "kind") with
                            | error _ => rw [hk] at hdec; cases hdec
                            | ok ks =>
                              rw [hk] at hdec; dsimp only at hdec
                              cases hlk : lookupEnvelopeKind grp ks with
                              | none => rw [hlk] at hdec; cases hdec
                              | some rKind =>
                                rw [hlk] at hdec; dsimp only at hdec
                                cases hn : decEnvName rKind (m.get "name") with
                                | error _ => rw [hn] at hdec; cases hdec
                                | ok nm =>
                                  rw [hn] at hdec; dsimp only at hdec
                                  cases hsh_ : Nayutar.Envelope.shape (.record top) with
                                  | false => rw [hsh_] at hdec; simp only [Bool.not_false, ite_true] at hdec; cases hdec
                                  | true =>
                                  rw [hsh_] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                                  cases hgn_ : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (m.get "generation") with
                                  | false => rw [hgn_] at hdec; simp only [Bool.not_false, ite_true] at hdec; cases hdec
                                  | true =>
                                  rw [hgn_] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                                  cases hrv_ : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (m.get "revision") with
                                  | false => rw [hrv_] at hdec; simp only [Bool.not_false, ite_true] at hdec; cases hdec
                                  | true =>
                                  rw [hrv_] at hdec; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hdec
                                  cases hvs : validateKindSchema rKind (.record top) with
                                | error _ => rw [hvs] at hdec; cases hdec
                                | ok u =>
                                  rw [hvs] at hdec; dsimp only at hdec
                                  cases hvs2 : validateKindSchema rKind (completeKindSchema rKind (.record top)) with
                                  | error _ => rw [hvs2] at hdec; cases hdec
                                  | ok u2 =>
                                  rw [hvs2] at hdec; dsimp only at hdec
                                  -- rKind must be .networkpolicy since ir.body = .networkpolicy ns
                                  have hrkNp : rKind = .networkpolicy := by
                                    cases hrk' : rKind with
                                    | networkpolicy => rfl
                                    | workload =>
                                      rw [hrk'] at hdec
                                      simp only [completeKindSchema] at hdec
                                      rw [updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm,
                                        updateFieldValue_get_self,
                                        updateFieldValue_get_ne (by decide : "status" ≠ "spec"), hsp] at hdec
                                      simp only [Option.map_some] at hdec
                                      split at hdec; · cases hdec
                                      obtain ⟨_, hdec1⟩ := ite_bool_error_eq_ok hdec
                                      obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                      cases hdec2; simp at hbodyNp
                                    | unit =>
                                      rw [hrk'] at hdec
                                      simp only [completeKindSchema] at hdec
                                      rw [updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm,
                                        updateFieldValue_get_self,
                                        updateFieldValue_get_ne (by decide : "status" ≠ "spec"), hsp] at hdec
                                      simp only [Option.map_some] at hdec
                                      split at hdec; · cases hdec
                                      obtain ⟨_, hdec1⟩ := ite_bool_error_eq_ok hdec
                                      obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                      cases hdec2; simp at hbodyNp
                                    | secret =>
                                      rw [hrk'] at hdec
                                      simp only [completeKindSchema] at hdec
                                      rw [hm] at hdec; dsimp only at hdec
                                      cases hstg : top.get "status" with
                                      | some stv =>
                                        cases stv with
                                        | record _ => rw [hstg] at hdec; simp at hdec
                                        | _ =>
                                          rw [hstg] at hdec; dsimp only at hdec
                                          obtain ⟨_, hdec1⟩ := ite_bool_error_eq_ok hdec
                                          obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                          cases hdec2; simp at hbodyNp
                                      | none =>
                                        rw [hstg] at hdec; dsimp only at hdec
                                        obtain ⟨_, hdec1⟩ := ite_bool_error_eq_ok hdec
                                        obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                        cases hdec2; simp at hbodyNp
                                    | configmap =>
                                      rw [hrk'] at hdec
                                      simp only [completeKindSchema] at hdec
                                      rw [hm] at hdec; dsimp only at hdec
                                      cases hstg : top.get "status" with
                                      | some stv =>
                                        cases stv with
                                        | record _ => rw [hstg] at hdec; simp at hdec
                                        | _ =>
                                          rw [hstg] at hdec; dsimp only at hdec
                                          obtain ⟨_, hdec1⟩ := ite_bool_error_eq_ok hdec
                                          obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                          cases hdec2; simp at hbodyNp
                                      | none =>
                                        rw [hstg] at hdec; dsimp only at hdec
                                        obtain ⟨_, hdec1⟩ := ite_bool_error_eq_ok hdec
                                        obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                        cases hdec2; simp at hbodyNp
                                  subst hrkNp
                                  simp only [completeKindSchema] at hdec
                                  rw [updateFieldValue_get_ne (by decide : "meta" ≠ "spec"), hm,
                                    updateFieldValue_get_self,
                                    updateFieldValue_get_ne (by decide : "status" ≠ "spec"), hsp] at hdec
                                  simp only [Option.map_some] at hdec
                                  cases hnsD : decodeCompletedNetpolSpec (completeNetpolSpecFields sf) with
                                  | error _ => rw [hnsD] at hdec; cases hdec
                                  | ok pns =>
                                    rw [hnsD] at hdec; rcases pns with ⟨ns0, u0⟩; dsimp only at hdec
                                    obtain ⟨huA, hdec1⟩ := ite_bool_error_eq_ok hdec
                                    simp only [Bool.or_eq_false_iff] at huA
                                    have hu0 : u0 = false := huA.2.1
                                    subst hu0
                                    obtain ⟨_, hdec2⟩ := ite_bool_error_eq_ok hdec1
                                    cases hdec2; dsimp only at hbodyNp; cases hbodyNp
                                    unfold decodeCompletedNetpolSpec at hnsD; dsimp only at hnsD
                                    have hgr : (completeNetpolSpecFields sf).get "rules" =
                                        some (Value.record (completeNetpolRulesFields rfs)) := by
                                      unfold completeNetpolSpecFields; dsimp only
                                      rw [insertFieldIfAbsent_get_ne (by decide : "rules" ≠ "intraTenant"),
                                        updateFieldValue_get_self, hrl]; rfl
                                    rw [hgr] at hnsD
                                    cases hcr : completeNetpolRulesFields rfs with
                                    | nil =>
                                      rw [hcr] at hnsD; simp only [Except.ok.injEq, Prod.mk.injEq] at hnsD
                                      rcases hnsD with ⟨hnsEq, _⟩; rw [← hnsEq] at hnsNe; exact absurd rfl hnsNe
                                    | cons _ _ _ =>
                                      rw [hcr] at hnsD; dsimp only at hnsD
                                      cases heC : Nayutar.OrderedSet.entries (completeNetpolRulesFields rfs) with
                                      | error _ => rw [hcr] at heC; rw [heC] at hnsD; cases hnsD
                                      | ok esComp =>
                                        rw [hcr] at heC; rw [heC] at hnsD; simp only [bind, Except.bind] at hnsD
                                        cases hdr : decodeCompletedNetpolRules esComp with
                                        | error _ => rw [hdr] at hnsD; cases hnsD
                                        | ok rp =>
                                          rw [hdr] at hnsD; rcases rp with ⟨rs0, ur0⟩
                                          simp only [Except.ok.injEq, Prod.mk.injEq, Bool.or_eq_false_iff,
                                            Bool.not_eq_false', Bool.and_eq_true] at hnsD
                                          rcases hnsD with ⟨hnsEq, rfl, hordC, _⟩
                                          obtain ⟨hlenD, hgetD⟩ := decodeCompletedNetpolRules_props hdr
                                          refine ⟨esComp, heC, by rw [← hnsEq]; exact hlenD.symm, ?_⟩
                                          intro i hi hr
                                          have hr0 : i < rs0.length := by rw [← hnsEq] at hr; exact hr
                                          have hkI := (hgetD i hi hr0).1
                                          have hoI := canonicalNetpolOrdersAux_getElem hordC i hi
                                          simp only [Nat.zero_add] at hoI
                                          cases hnsEq; exact ⟨hkI.symm, hoI⟩
                        | _ => rw [hm] at hdec; cases hdec
                    | _ => rw [hrl] at hcAt; cases hcAt
                | _ => rw [hsp] at hcAt; cases hcAt
            | _ => rw [hcd] at hcAt; cases hcAt
          obtain ⟨esComp, hEntComp, hLenComp, hAtComp⟩ := hCompEnt
          obtain ⟨esCanon, hEntCanon, hCanonK, hCanonO⟩ := entries_of_completeNetpolRulesFields hCanonRulesU hEntComp
          have hInv := Nayutar.OrderedSet.entries_eqv_invariant rules canonRules hRulesU hCanonRulesU hcEqv
          cases hEntRules : Nayutar.OrderedSet.entries rules with
          | error ea =>
            have hErr := (hInv.1 ea).mp hEntRules
            rw [hEntCanon] at hErr; cases hErr
          | ok es =>
            obtain ⟨hlenRC, hatRC⟩ := hInv.2 es esCanon hEntRules hEntCanon
            refine ⟨es, es', rfl, hent', ?_, ?_⟩
            · have hk1 : es.map Nayutar.OrderedSet.Entry.key = esCanon.map Nayutar.OrderedSet.Entry.key := by
                apply list_eq_of_getElem
                · simp [hlenRC]
                · intro i hi1 hi2
                  simp only [List.getElem_map]
                  exact (hatRC i (by simpa using hi1) (by simpa using hi2)).1
              rw [hk1, hCanonK]
              apply list_eq_of_getElem
              · simp [hLenComp, hlen']
              · intro i hi1 hi2
                simp only [List.getElem_map]
                have hiC : i < esComp.length := by simpa using hi1
                have hiE' : i < es'.length := by simpa using hi2
                have hiR : i < ns.rules.length := hLenComp ▸ hiC
                have hiIt : i < (ns.rules.map netpolRuleToItem).length := by simp [hiR]
                have h1 := (hAtComp i hiC hiR).1
                have h2 := (hat' i hiIt hiE').1
                simp only [List.getElem_map, netpolRuleToItem] at h2
                exact h1.trans h2.symm
            · have ho1 : es.map Nayutar.OrderedSet.Entry.order = esCanon.map Nayutar.OrderedSet.Entry.order := by
                apply list_eq_of_getElem
                · simp [hlenRC]
                · intro i hi1 hi2
                  simp only [List.getElem_map]
                  exact (hatRC i (by simpa using hi1) (by simpa using hi2)).2.1
              rw [ho1, hCanonO]
              apply list_eq_of_getElem
              · simp [hLenComp, hlen']
              · intro i hi1 hi2
                simp only [List.getElem_map]
                have hiC : i < esComp.length := by simpa using hi1
                have hiE' : i < es'.length := by simpa using hi2
                have hiR : i < ns.rules.length := hLenComp ▸ hiC
                have hiIt : i < (ns.rules.map netpolRuleToItem).length := by simp [hiR]
                have h1 := (hAtComp i hiC hiR).2
                have h2 := (hat' i hiIt hiE').2.1
                exact h1.trans h2.symm



end Nayutar.K8sMap.Proof
