import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.ValidIR

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem decodeCompletedNetpolRule_key {k : String} {fs : Fields} {r : NetpolRuleIR} {u : Bool}
    (h : decodeCompletedNetpolRule k fs = .ok (r, u)) : r.key = k := by
  unfold decodeCompletedNetpolRule at h
  dsimp only at h
  simp only [bind, Except.bind] at h
  generalize fs.get "peerTenant" = gpt at h
  generalize fs.get "peerCIDR" = gcidr at h
  generalize fs.get "ports" = gp at h
  cases gpt with
  | none =>
    cases gcidr with
    | none => cases h
    | some cv =>
      cases cv with
      | str pc =>
        dsimp only at h
        cases hc : (parseCIDR pc).isSome with
        | false => rw [hc] at h; simp only [Bool.false_eq_true, ite_false] at h; cases h
        | true =>
          rw [hc] at h; simp only [ite_true] at h
          cases gp with
          | none => dsimp only at h; cases h; rfl
          | some pv =>
            cases pv with
            | record pfs =>
              dsimp only at h
              cases gmn : pfs.get "min" with
              | none => rw [gmn] at h; cases pfs.get "max" <;> (dsimp only at h; cases h)
              | some v1 =>
                cases gmx : pfs.get "max" with
                | none => rw [gmn, gmx] at h; cases v1 <;> (dsimp only at h; cases h)
                | some v2 =>
                  rw [gmn, gmx] at h
                  cases v1 <;> cases v2 <;> try (dsimp only at h; cases h; done)
                  rename_i lo hi
                  dsimp only at h
                  by_cases h1 : lo > hi
                  · simp only [h1, ite_true] at h; cases h
                  · simp only [h1, ite_false] at h
                    obtain ⟨_, h2⟩ := ite_bool_error_eq_ok h
                    cases h2; rfl
            | _ => dsimp only at h; cases h
      | _ => cases h
  | some tv =>
    cases tv with
    | str pt =>
      cases gcidr with
      | some _ => cases h
      | none =>
        dsimp only at h
        cases gp with
        | none => dsimp only at h; cases h; rfl
        | some pv =>
          cases pv with
          | record pfs =>
            dsimp only at h
            cases gmn : pfs.get "min" with
            | none => rw [gmn] at h; cases pfs.get "max" <;> (dsimp only at h; cases h)
            | some v1 =>
              cases gmx : pfs.get "max" with
              | none => rw [gmn, gmx] at h; cases v1 <;> (dsimp only at h; cases h)
              | some v2 =>
                rw [gmn, gmx] at h
                cases v1 <;> cases v2 <;> try (dsimp only at h; cases h; done)
                rename_i lo hi
                dsimp only at h
                by_cases h1 : lo > hi
                · simp only [h1, ite_true] at h; cases h
                · simp only [h1, ite_false] at h
                  obtain ⟨_, h2⟩ := ite_bool_error_eq_ok h
                  cases h2; rfl
          | _ => dsimp only at h; cases h
    | _ => cases h

theorem decodeCompletedNetpolRules_props :
    ∀ {es : List Nayutar.OrderedSet.Entry} {rs : List NetpolRuleIR},
    decodeCompletedNetpolRules es = .ok (rs, false) →
    rs.length = es.length ∧
    ∀ (i : Nat) (hi : i < es.length) (hr : i < rs.length),
      (rs[i]'hr).key = (es[i]'hi).key ∧
      decodeCompletedNetpolRule (es[i]'hi).key (es[i]'hi).value = .ok (rs[i]'hr, false)
  | [], rs, h => by
    simp only [decodeCompletedNetpolRules, Except.ok.injEq, Prod.mk.injEq] at h
    rcases h with ⟨rfl, _⟩
    exact ⟨rfl, fun _ hi _ => by simp at hi⟩
  | e :: es, rs, h => by
    simp only [decodeCompletedNetpolRules, bind, Except.bind] at h
    cases hr0 : decodeCompletedNetpolRule e.key e.value with
    | error _ => rw [hr0] at h; cases h
    | ok p0 =>
      rw [hr0] at h; rcases p0 with ⟨r0, u0⟩
      cases htl : decodeCompletedNetpolRules es with
      | error _ => rw [htl] at h; cases h
      | ok p1 =>
        rw [htl] at h; rcases p1 with ⟨tl, utl⟩
        simp only [Except.ok.injEq, Prod.mk.injEq, Bool.or_eq_false_iff] at h
        rcases h with ⟨rfl, rfl, rfl⟩
        obtain ⟨ihlen, ihget⟩ := decodeCompletedNetpolRules_props htl
        refine ⟨by simp [ihlen], ?_⟩
        intro i hi hr
        cases i with
        | zero => exact ⟨decodeCompletedNetpolRule_key hr0, hr0⟩
        | succ i' => exact ihget i' (by simp at hi; omega) (by simp at hr; omega)

theorem decodeCompletedNetpolRule_valid_and_canon {k : String} {ord : Int} {rec : Fields} {r : NetpolRuleIR}
    (hs : fieldsSorted rec) (ht : fldsTreeSorted rec)
    (hok : netpolRuleSchemaOk rec = true) (hkey : isRuleKey k = true)
    (hord : rec.get Nayutar.OrderedSet.orderField = some (.int ord))
    (hdec : decodeCompletedNetpolRule k (Nayutar.OrderedSet.stripField (completeNetpolRuleFields rec) Nayutar.OrderedSet.orderField) = .ok (r, false)) :
    ValidNetpolRule r ∧
    r.key = k ∧
    canonFields (.cons Nayutar.OrderedSet.orderField (.int ord) (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields r) "name")) =
      completeNetpolRuleFields rec := by
  unfold netpolRuleSchemaOk at hok
  simp only [Bool.and_eq_true] at hok
  obtain ⟨⟨⟨⟨⟨⟨hallow, hordOk⟩, hdirOk⟩, hptOk⟩, hcidrOk⟩, hprotoOk⟩, hportsOk⟩ := hok
  let cr := completeNetpolRuleFields rec
  let sr := Nayutar.OrderedSet.stripField cr Nayutar.OrderedSet.orderField
  rw [show completeNetpolRuleFields rec = cr from rfl] at hdec ⊢
  rw [show Nayutar.OrderedSet.stripField cr Nayutar.OrderedSet.orderField = sr from rfl] at hdec
  have hcrSorted : fieldsSorted cr := insertFieldIfAbsent_sorted hs
  have hcr_ord : cr.get Nayutar.OrderedSet.orderField = some (.int ord) := by
    unfold cr completeNetpolRuleFields
    rw [insertFieldIfAbsent_get_ne (by decide : Nayutar.OrderedSet.orderField ≠ "protocol"), hord]
  have hsr_get : ∀ q, q ≠ Nayutar.OrderedSet.orderField → sr.get q = cr.get q := fun q hq =>
    stripField_get_ne hq cr
  have hcr_other : ∀ q, q ≠ "protocol" → cr.get q = rec.get q := fun q hq =>
    insertFieldIfAbsent_get_ne hq _ _
  have hcr_proto : cr.get "protocol" = match rec.get "protocol" with
      | some w => some w | none => some (.enum "any") :=
    insertFieldIfAbsent_get_self "protocol" (.enum "any") rec
  unfold decodeCompletedNetpolRule at hdec
  simp only [bind, Except.bind] at hdec
  -- Extract peer, ports, and protocol
  have hdirVal : ∃ dStr, rec.get "direction" = some (.enum dStr) ∧ (dStr = "ingress" ∨ dStr = "egress") := by
    cases hg : rec.get "direction" with
    | none => rw [hg] at hdirOk; simp at hdirOk
    | some v =>
      rw [hg] at hdirOk
      cases v with
      | enum dStr =>
        simp only [Bool.or_eq_true, beq_iff_eq] at hdirOk
        exact ⟨dStr, rfl, hdirOk⟩
      | _ => simp at hdirOk
  obtain ⟨dStr, hdirG, hdirCases⟩ := hdirVal
  have hsr_dir : sr.get "direction" = some (.enum dStr) := by
    rw [hsr_get "direction" (by decide), hcr_other "direction" (by decide), hdirG]
  have hprotoVal : ∃ pStr, cr.get "protocol" = some (.enum pStr) ∧
      (pStr = "any" ∨ pStr = "tcp" ∨ pStr = "udp" ∨ pStr = "icmp") := by
    rw [hcr_proto]
    cases hg : rec.get "protocol" with
    | none => exact ⟨"any", rfl, Or.inl rfl⟩
    | some v =>
      rw [hg] at hprotoOk
      cases v with
      | enum pStr =>
        simp only [Bool.or_eq_true, beq_iff_eq] at hprotoOk
        exact ⟨pStr, rfl, by rcases hprotoOk with ((rfl | rfl) | rfl) | rfl <;> simp⟩
      | _ => simp at hprotoOk
  obtain ⟨pStr, hprotoG, hprotoCases⟩ := hprotoVal
  have hsr_proto : sr.get "protocol" = some (.enum pStr) := by
    rw [hsr_get "protocol" (by decide), hprotoG]
  have hsr_pt : sr.get "peerTenant" = rec.get "peerTenant" := by
    rw [hsr_get "peerTenant" (by decide), hcr_other "peerTenant" (by decide)]
  have hsr_cidr : sr.get "peerCIDR" = rec.get "peerCIDR" := by
    rw [hsr_get "peerCIDR" (by decide), hcr_other "peerCIDR" (by decide)]
  have hsr_ports : sr.get "ports" = rec.get "ports" := by
    rw [hsr_get "ports" (by decide), hcr_other "ports" (by decide)]
  -- Unpack peer match in hdec
  have hpeer : ∃ peer, ValidPeer peer ∧
      (match peer with
       | .tenant pt => rec.get "peerTenant" = some (.str pt) ∧ rec.get "peerCIDR" = none
       | .cidr pc => rec.get "peerTenant" = none ∧ rec.get "peerCIDR" = some (.str pc)) := by
    cases hptg : rec.get "peerTenant" with
    | none =>
      cases hcg : rec.get "peerCIDR" with
      | none => rw [hsr_pt, hsr_cidr, hptg, hcg] at hdec; cases hdec
      | some cv =>
        cases cv with
        | str pc =>
          rw [hsr_pt, hsr_cidr, hptg, hcg] at hdec
          dsimp only at hdec
          cases hcid : (parseCIDR pc).isSome with
          | true => exact ⟨.cidr pc, hcid, rfl, rfl⟩
          | false => rw [hcid] at hdec; simp only [Bool.false_eq_true, ite_false] at hdec; cases hdec
        | _ => rw [hsr_pt, hsr_cidr, hptg, hcg] at hdec; cases hdec
    | some tv =>
      cases tv with
      | str pt =>
        cases hcg : rec.get "peerCIDR" with
        | none =>
          rw [hptg] at hptOk
          exact ⟨.tenant pt, hptOk, rfl, rfl⟩
        | some _ => rw [hsr_pt, hsr_cidr, hptg, hcg] at hdec; cases hdec
      | _ => rw [hsr_pt, hsr_cidr, hptg] at hdec; cases hdec
  obtain ⟨peer, hpeerValid, hpeerRec⟩ := hpeer
  -- Unpack protocol
  let proto : Nayutar.Netpol.RuleProto :=
    match sr.get "protocol" with
    | some (.enum "tcp") => .tcp
    | some (.enum "udp") => .udp
    | some (.enum "icmp") => .icmp
    | _ => .any
  -- Unpack ports directly without an intermediate match-aux lemma
  have hports : ∃ prOpt, ValidPorts proto prOpt ∧
      ({ key := k, direction := (match sr.get "direction" with | some (.enum "egress") => .egress | _ => .ingress), peer := peer, protocol := proto, ports := prOpt } : NetpolRuleIR) = r ∧
      (proto == Nayutar.Netpol.RuleProto.icmp) = false ∧
      (prOpt.map (fun pr => Value.record (.cons "max" (.int pr.max) (.cons "min" (.int pr.min) .nil)))) =
        rec.get "ports" := by
    cases hpg : rec.get "ports" with
    | none =>
      cases peer with
      | tenant pt =>
        rw [hsr_pt, hsr_cidr, hpeerRec.1, hpeerRec.2, hsr_ports, hpg] at hdec
        dsimp only at hdec; simp only [Except.ok.injEq, Prod.mk.injEq] at hdec
        exact ⟨none, trivial, hdec.1, hdec.2, rfl⟩
      | cidr pc =>
        rw [hsr_pt, hsr_cidr, hpeerRec.1, hpeerRec.2, hsr_ports, hpg] at hdec
        have hcid : (parseCIDR pc).isSome = true := hpeerValid
        dsimp only at hdec; simp only [hcid, ite_true, Except.ok.injEq, Prod.mk.injEq] at hdec
        exact ⟨none, trivial, hdec.1, hdec.2, rfl⟩
    | some pv =>
      rw [hpg] at hportsOk
      cases pv with
      | record pfs =>
        simp only [Bool.and_eq_true] at hportsOk
        obtain ⟨⟨hpAllow, hpMin⟩, hpMax⟩ := hportsOk
        have hpfsSorted : fieldsSorted pfs := (fldsTreeSorted_get ht hpg).1
        cases hming : pfs.get "min" with
        | none => rw [hming] at hpMin; simp [reqIntRangeOk] at hpMin
        | some minv =>
          cases minv with
          | int lo =>
            rw [hming] at hpMin; simp only [reqIntRangeOk, decide_eq_true_eq] at hpMin
            cases hmaxg : pfs.get "max" with
            | none => rw [hmaxg] at hpMax; simp [reqIntRangeOk] at hpMax
            | some maxv =>
              cases maxv with
              | int hi =>
                rw [hmaxg] at hpMax; simp only [reqIntRangeOk, decide_eq_true_eq] at hpMax
                have hdecStep : (if lo > hi then Except.error Error.malformed
                    else if (proto != Nayutar.Netpol.RuleProto.tcp && proto != Nayutar.Netpol.RuleProto.udp) = true then Except.error Error.malformed
                    else Except.ok (({ key := k, direction := (match sr.get "direction" with | some (.enum "egress") => .egress | _ => .ingress), peer := peer, protocol := proto, ports := some { min := lo, max := hi } } : NetpolRuleIR), proto == Nayutar.Netpol.RuleProto.icmp)) = .ok (r, false) := by
                  cases peer with
                  | tenant pt =>
                    rw [hsr_pt, hsr_cidr, hpeerRec.1, hpeerRec.2, hsr_ports, hpg] at hdec
                    dsimp only at hdec; rw [hming, hmaxg] at hdec; exact hdec
                  | cidr pc =>
                    rw [hsr_pt, hsr_cidr, hpeerRec.1, hpeerRec.2, hsr_ports, hpg] at hdec
                    have hcid : (parseCIDR pc).isSome = true := hpeerValid
                    dsimp only at hdec; simp only [hcid, ite_true] at hdec
                    rw [hming, hmaxg] at hdec; exact hdec
                by_cases hgt : lo > hi
                · simp only [hgt, ite_true] at hdecStep; cases hdecStep
                · simp only [hgt, ite_false] at hdecStep
                  obtain ⟨hpb, hokEq⟩ := ite_bool_error_eq_ok hdecStep
                  simp only [Except.ok.injEq, Prod.mk.injEq] at hokEq
                  have hprotCases : proto = .tcp ∨ proto = .udp := by
                    cases hp' : proto with
                    | tcp => exact Or.inl rfl
                    | udp => exact Or.inr rfl
                    | any | icmp => rw [hp'] at hpb; cases hpb
                  have hpfsEq : Fields.cons "max" (.int hi) (.cons "min" (.int lo) .nil) = pfs := by
                    apply fieldsSorted_ext (.cons "max" (.int hi) (.cons "min" (.int lo) .nil)) pfs ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩ hpfsSorted
                    intro q
                    by_cases hq1 : q = "max"
                    · subst hq1; simp [Fields.get, hmaxg]
                    · by_cases hq2 : q = "min"
                      · subst hq2; simp [Fields.get, hming]
                      · rw [fieldsKeysAllowed_get_none ["min", "max"] q
                          (by simp [hq1, hq2]) pfs hpAllow]
                        simp [Fields.get, Ne.symm hq1, Ne.symm hq2]
                  exact ⟨some { min := lo, max := hi }, ⟨hpMin.1, by dsimp only; omega, hpMax.2, hprotCases⟩,
                    hokEq.1, hokEq.2, by simp [hpfsEq]⟩
              | _ => rw [hmaxg] at hpMax; simp [reqIntRangeOk] at hpMax
          | _ => rw [hming] at hpMin; simp [reqIntRangeOk] at hpMin
      | _ => simp at hportsOk
  obtain ⟨prOpt, hprValid, hrEq, hnotIcmp, hprRec⟩ := hports
  have hnotIcmp' : proto ≠ .icmp := by
    intro h; rw [h] at hnotIcmp; cases hnotIcmp
  have hprotoEnum : protoToEnum proto = pStr := by
    unfold proto at hnotIcmp' ⊢
    rw [hsr_proto] at hnotIcmp' ⊢
    rcases hprotoCases with rfl | rfl | rfl | rfl
    · rfl
    · rfl
    · rfl
    · exact absurd rfl hnotIcmp'
  have hdirEnum : dirToEnum (match sr.get "direction" with | some (.enum "egress") => .egress | _ => .ingress) = dStr := by
    rw [hsr_dir]
    rcases hdirCases with rfl | rfl <;> rfl
  subst hrEq
  refine ⟨⟨hkey, hpeerValid, hnotIcmp', hprValid⟩, rfl, ?_⟩
  -- Prove canonFields equals completeNetpolRuleFields rec via fieldsSorted_ext
  let encFs := Fields.cons Nayutar.OrderedSet.orderField (.int ord)
    (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields
      { key := k, direction := match sr.get "direction" with | some (.enum "egress") => .egress | _ => .ingress,
        peer := peer, protocol := proto, ports := prOpt }) "name")
  have hencU : (Value.record encFs).unique = true := by
    obtain ⟨_, _, hnoOrd, hstripU⟩ := netpolRuleToKeyedFields_props
      { key := k, direction := match sr.get "direction" with | some (.enum "egress") => .egress | _ => .ingress,
        peer := peer, protocol := proto, ports := prOpt }
    simp only [Value.unique, Bool.and_eq_true] at hstripU ⊢
    simp [encFs, Fields.keysDistinct, Fields.unique, Value.unique, hnoOrd, hstripU.1, hstripU.2]
  simp only [Value.unique, Bool.and_eq_true] at hencU
  obtain ⟨hcs, _, _, _, hcg⟩ := canonFields_props encFs hencU.1 hencU.2
  apply fieldsSorted_ext (canonFields encFs) cr hcs hcrSorted
  intro q
  rw [hcg q]
  have hencStrip : ∀ (q : String), q ≠ Nayutar.OrderedSet.orderField → q ≠ "name" →
      encFs.get q = (netpolRuleToKeyedFields
        { key := k, direction := match sr.get "direction" with | some (.enum "egress") => .egress | _ => .ingress,
          peer := peer, protocol := proto, ports := prOpt }).get q := by
    intro q h1 h2
    simp only [encFs, Fields.get, Ne.symm h1, ite_false]
    exact stripField_get_ne h2 _
  by_cases hq_ord : q = Nayutar.OrderedSet.orderField
  · subst hq_ord; rw [hcr_ord]; simp [encFs, Fields.get, canonValue]
  · by_cases hq_dir : q = "direction"
    · subst hq_dir
      rw [hencStrip "direction" (by decide) (by decide), hcr_other "direction" (by decide), hdirG]
      cases peer <;> simp [netpolRuleToKeyedFields, Fields.get, canonValue, hdirEnum]
    · by_cases hq_proto : q = "protocol"
      · subst hq_proto
        rw [hencStrip "protocol" (by decide) (by decide), hprotoG]
        cases peer <;> cases prOpt <;>
          simp [netpolRuleToKeyedFields, Nayutar.Envelope.optField, Fields.get, canonValue, hprotoEnum]
      · by_cases hq_pt : q = "peerTenant"
        · subst hq_pt
          rw [hencStrip "peerTenant" (by decide) (by decide), hcr_other "peerTenant" (by decide)]
          cases peer with
          | tenant pt =>
            rw [hpeerRec.1]; simp [netpolRuleToKeyedFields, Fields.get, canonValue]
          | cidr pc =>
            rw [hpeerRec.1]
            cases prOpt <;> simp [netpolRuleToKeyedFields, Nayutar.Envelope.optField, Fields.get]
        · by_cases hq_cidr : q = "peerCIDR"
          · subst hq_cidr
            rw [hencStrip "peerCIDR" (by decide) (by decide), hcr_other "peerCIDR" (by decide)]
            cases peer with
            | tenant pt =>
              rw [hpeerRec.2]
              cases prOpt <;> simp [netpolRuleToKeyedFields, Nayutar.Envelope.optField, Fields.get]
            | cidr pc =>
              rw [hpeerRec.2]; simp [netpolRuleToKeyedFields, Fields.get, canonValue]
          · by_cases hq_ports : q = "ports"
            · subst hq_ports
              rw [hencStrip "ports" (by decide) (by decide), hcr_other "ports" (by decide), ← hprRec]
              cases peer <;> cases prOpt with
              | none => simp [netpolRuleToKeyedFields, Nayutar.Envelope.optField, Fields.get]
              | some pr =>
                have hcanPr : canonValue (.record (.cons "max" (.int pr.max) (.cons "min" (.int pr.min) .nil))) =
                    .record (.cons "max" (.int pr.max) (.cons "min" (.int pr.min) .nil)) := by
                  apply canonValue_of_sorted
                  exact ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩, ⟨trivial, ⟨trivial, trivial⟩⟩⟩
                simp [netpolRuleToKeyedFields, Nayutar.Envelope.optField, Fields.get, hcanPr]
            · rw [hcr_other q hq_proto]
              have hq_ord' : q ≠ "order" := hq_ord
              have hnotA : ["order", "direction", "peerTenant", "peerCIDR", "protocol", "ports"].contains q = false := by
                simp [hq_ord', hq_dir, hq_pt, hq_cidr, hq_proto, hq_ports]
              rw [fieldsKeysAllowed_get_none _ q hnotA rec hallow]
              by_cases hq_name : q = "name"
              · subst hq_name
                simp only [encFs, Fields.get, (by decide : Nayutar.OrderedSet.orderField ≠ "name"), ite_false,
                  stripField_get_self]; rfl
              · rw [hencStrip q hq_ord hq_name]
                cases peer <;> cases prOpt <;>
                  simp [netpolRuleToKeyedFields, Nayutar.Envelope.optField, Fields.get,
                    Ne.symm hq_name, Ne.symm hq_dir, Ne.symm hq_pt, Ne.symm hq_cidr,
                    Ne.symm hq_ports, Ne.symm hq_proto]

theorem metaKeysOk_fieldsKeysAllowed : ∀ (m : Fields),
    Nayutar.Envelope.metaKeysOk m = true →
    fieldsKeysAllowed ["group", "kind", "name", "labels", "uid", "revision", "generation"] m = true
  | .nil, _ => rfl
  | .cons k' _ r', hmKeys => by
    simp only [Nayutar.Envelope.metaKeysOk, Bool.and_eq_true, Bool.or_eq_true, beq_iff_eq] at hmKeys
    simp only [fieldsKeysAllowed, Bool.and_eq_true, list_contains_eq_true_iff, List.mem_cons, List.not_mem_nil, or_false]
    exact ⟨by rcases hmKeys.1 with (((((rfl | rfl) | rfl) | rfl) | rfl) | rfl) | rfl <;> simp,
      metaKeysOk_fieldsKeysAllowed r' hmKeys.2⟩

theorem extractEnvelopeMeta_valid {rKind : ResourceKind} {m : Fields} {objName : String}
    (hmTree : valTreeSorted (.record m))
    (hmetaOk : Nayutar.Envelope.metaOk m = true)
    (hmGrp : m.get "group" = (kindGroup rKind).map Value.str)
    (hmKind : m.get "kind" = some (.str (kindName rKind)))
    (hmNameG : m.get "name" = some (.str objName))
    (hkeyOk : Nayutar.Envelope.keyOk (kindGroup rKind) (kindName rKind) objName = true)
    (hnotDD : (rKind == .networkpolicy && objName == defaultDenyPolicyName) = false)
    (hgenOk : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (m.get "generation") = true)
    (hrevOk : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (m.get "revision") = true)
    (hlabLen : ∀ p ∈ (extractEnvelopeMeta rKind m).labels, utf8ByteLen p.2 ≤ krmLabelValueMaxLength) :
    ValidMeta (extractEnvelopeMeta rKind m) ∧
    (extractEnvelopeMeta rKind m).name = objName ∧
    encodeEnvelopeMeta (extractEnvelopeMeta rKind m) = stripFieldWhen "labels" isEmptyValue m := by
  unfold Nayutar.Envelope.metaOk at hmetaOk
  simp only [Bool.and_eq_true] at hmetaOk
  obtain ⟨⟨⟨⟨⟨hmKeys, _⟩, hmLabs⟩, hmUid⟩, hmRev⟩, hmGen⟩ := hmetaOk
  have hlabProps :
      let ls := match m.get "labels" with | some (.record lfs) => extractKVFields lfs | _ => []
      ls.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
      (if ls.isEmpty then none else some (Value.record (kvToFields (sortKV ls)))) =
        match m.get "labels" with
        | some w => if isEmptyValue w then none else some w
        | none => none := by
    cases hlg : m.get "labels" with
    | none => simp
    | some lv =>
      rw [hlg] at hmLabs
      cases lv with
      | record lfs =>
        have hlvt := fldsTreeSorted_get hmTree.2 hlg
        obtain ⟨hpw, hkv, _⟩ := extractKVFields_allStrings hlvt.1 hmLabs
        refine ⟨hpw, ?_⟩
        rw [sortKV_of_pairwise hpw, hkv]
        cases lfs with
        | nil => simp [extractKVFields, isEmptyValue]
        | cons _ v' _ =>
          cases v' <;> simp [Nayutar.Envelope.labelsOk, Nayutar.Envelope.allStrings, extractKVFields, isEmptyValue] at hmLabs ⊢
      | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
        simp [Nayutar.Envelope.labelsOk] at hmLabs
  have hnameEq : (extractEnvelopeMeta rKind m).name = objName := by
    simp [extractEnvelopeMeta, hmNameG]
  have huidOk : ∀ u, (extractEnvelopeMeta rKind m).uid = some u → Nayutar.Envelope.isUID u = true := by
    intro u hu
    simp only [extractEnvelopeMeta] at hu
    cases hug : m.get "uid" with
    | none => rw [hug] at hu; cases hu
    | some uv =>
      rw [hug] at hu hmUid
      cases uv with
      | str s => cases hu; exact hmUid
      | _ => cases hu
  have hgenValid : ∀ g, (extractEnvelopeMeta rKind m).generation = some g →
      1 ≤ g ∧ g ≤ Nayutar.OrderedSet.maxInt64 := by
    intro g hg
    simp only [extractEnvelopeMeta] at hg
    cases hgg : m.get "generation" with
    | none => rw [hgg] at hg; cases hg
    | some gv =>
      rw [hgg] at hg hgenOk
      cases gv with
      | int n =>
        cases hg
        simp only [optIntRangeOk, decide_eq_true_eq] at hgenOk
        exact hgenOk
      | _ => cases hg
  have hrevValid : ∀ r, (extractEnvelopeMeta rKind m).revision = some r →
      1 ≤ r ∧ r ≤ Nayutar.OrderedSet.maxInt64 := by
    intro r hr
    simp only [extractEnvelopeMeta] at hr
    cases hrg : m.get "revision" with
    | none => rw [hrg] at hr; cases hr
    | some rv =>
      rw [hrg] at hr hrevOk
      cases rv with
      | int n =>
        cases hr
        simp only [optIntRangeOk, decide_eq_true_eq] at hrevOk
        exact hrevOk
      | _ => cases hr
  have hvalidMeta : ValidMeta (extractEnvelopeMeta rKind m) :=
    ⟨by rw [hnameEq]; exact hkeyOk, by rw [hnameEq]; exact hnotDD,
      hlabProps.1, hlabLen, huidOk, hgenValid, hrevValid⟩
  refine ⟨hvalidMeta, hnameEq, ?_⟩
  have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
      Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
    intro a k o rest hlt hr
    cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
  have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
      fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
    intro k o rest hgt hs
    cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
  have hencSorted : fieldsSorted (encodeEnvelopeMeta (extractEnvelopeMeta rKind m)) := by
    unfold encodeEnvelopeMeta
    refine hoptSorted (hoptAllGt (by decide) ⟨by decide, hoptAllGt (by decide) ⟨by decide,
      hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩⟩) ?_
    refine hoptSorted ⟨by decide, hoptAllGt (by decide) ⟨by decide,
      hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩⟩ ?_
    refine ⟨hoptAllGt (by decide) ⟨by decide, hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩, ?_⟩
    refine hoptSorted ⟨by decide, hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩ ?_
    refine ⟨hoptAllGt (by decide) (hoptAllGt (by decide) trivial), ?_⟩
    refine hoptSorted (hoptAllGt (by decide) trivial) ?_
    exact hoptSorted trivial trivial
  have hstripSorted : fieldsSorted (stripFieldWhen "labels" isEmptyValue m) :=
    stripFieldWhen_sorted hmTree.1
  apply fieldsSorted_ext _ _ hencSorted hstripSorted
  intro q
  have hoptGet : ∀ (k : String) (o : Option Value) (rest : Fields),
      (Nayutar.Envelope.optField k o rest).get q =
        if k = q then match o with | some v => some v | none => rest.get q
        else rest.get q := by
    intro k o rest
    cases o with
    | none => by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, hkq]
    | some v => simp [Nayutar.Envelope.optField, Fields.get]
  have hmKD : m.keysDistinct = true := fieldsSorted_keysDistinct hmTree.1
  by_cases hq1 : q = "generation"
  · subst hq1
    rw [stripFieldWhen_get_ne (by decide)]
    unfold encodeEnvelopeMeta
    rw [hoptGet, ite_pos' rfl]
    simp only [extractEnvelopeMeta]
    cases hgg : m.get "generation" with
    | none =>
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "kind" ≠ "generation"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "name" ≠ "generation"), ite_false]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
    | some gv =>
      rw [hgg] at hgenOk
      cases gv with
      | int n => rfl
      | _ => simp [optIntRangeOk] at hgenOk
  · by_cases hq2 : q = "group"
    · subst hq2
      rw [stripFieldWhen_get_ne (by decide), hmGrp]
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
      simp only [extractEnvelopeMeta]
      cases kindGroup rKind with
      | none =>
        simp only [Option.map_none, Fields.get, (by decide : "kind" ≠ "group"), ite_false]
        rw [hoptGet, ite_neg' (by decide)]
        simp only [Fields.get, (by decide : "name" ≠ "group"), ite_false]
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
      | some g => rfl
    · by_cases hq3 : q = "kind"
      · subst hq3
        rw [stripFieldWhen_get_ne (by decide), hmKind]
        unfold encodeEnvelopeMeta
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
        simp [Fields.get, extractEnvelopeMeta]
      · by_cases hq4 : q = "labels"
        · subst hq4
          rw [stripFieldWhen_get_self "labels" isEmptyValue hmKD]
          unfold encodeEnvelopeMeta
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
          simp only [Fields.get, (by decide : "kind" ≠ "labels"), ite_false]
          rw [hoptGet, ite_pos' rfl]
          have hle : (if (extractEnvelopeMeta rKind m).labels.isEmpty then none
              else some (Value.record (kvToFields (sortKV (extractEnvelopeMeta rKind m).labels)))) =
              match m.get "labels" with
              | some w => if isEmptyValue w then none else some w
              | none => none := hlabProps.2
          rw [hle]
          cases m.get "labels" with
          | none =>
            dsimp only
            simp only [Fields.get, (by decide : "name" ≠ "labels"), ite_false]
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
          | some w =>
            dsimp only
            cases isEmptyValue w with
            | true =>
              simp only [ite_true, Fields.get, (by decide : "name" ≠ "labels"), ite_false]
              rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
            | false => simp only [Bool.false_eq_true, ite_false]
        · by_cases hq5 : q = "name"
          · subst hq5
            rw [stripFieldWhen_get_ne (by decide), hmNameG]
            unfold encodeEnvelopeMeta
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
            simp only [Fields.get, (by decide : "kind" ≠ "name"), ite_false]
            rw [hoptGet, ite_neg' (by decide)]
            simp [Fields.get, hnameEq]
          · by_cases hq6 : q = "revision"
            · subst hq6
              rw [stripFieldWhen_get_ne (by decide)]
              unfold encodeEnvelopeMeta
              rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
              simp only [Fields.get, (by decide : "kind" ≠ "revision"), ite_false]
              rw [hoptGet, ite_neg' (by decide)]
              simp only [Fields.get, (by decide : "name" ≠ "revision"), ite_false]
              rw [hoptGet, ite_pos' rfl]
              simp only [extractEnvelopeMeta]
              cases hrg : m.get "revision" with
              | none => rw [hoptGet, ite_neg' (by decide)]; rfl
              | some rv =>
                rw [hrg] at hrevOk
                cases rv with
                | int n => rfl
                | _ => simp [optIntRangeOk] at hrevOk
            · by_cases hq7 : q = "uid"
              · subst hq7
                rw [stripFieldWhen_get_ne (by decide)]
                unfold encodeEnvelopeMeta
                rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
                simp only [Fields.get, (by decide : "kind" ≠ "uid"), ite_false]
                rw [hoptGet, ite_neg' (by decide)]
                simp only [Fields.get, (by decide : "name" ≠ "uid"), ite_false]
                rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                simp only [extractEnvelopeMeta]
                cases hug : m.get "uid" with
                | none => rfl
                | some uv =>
                  rw [hug] at hmUid
                  cases uv with
                  | str s => rfl
                  | _ => simp [Nayutar.Envelope.optString] at hmUid
              · rw [stripFieldWhen_get_ne hq4]
                have hmAllow : fieldsKeysAllowed ["group", "kind", "name", "labels", "uid", "revision", "generation"] m = true :=
                  metaKeysOk_fieldsKeysAllowed m hmKeys
                rw [fieldsKeysAllowed_get_none _ q
                  (by simp [hq1, hq2, hq3, hq4, hq5, hq6, hq7]) m hmAllow]
                unfold encodeEnvelopeMeta
                rw [hoptGet, ite_neg' (Ne.symm hq1), hoptGet, ite_neg' (Ne.symm hq2)]
                simp only [Fields.get, Ne.symm hq3, ite_false]
                rw [hoptGet, ite_neg' (Ne.symm hq4)]
                simp only [Fields.get, Ne.symm hq5, ite_false]
                rw [hoptGet, ite_neg' (Ne.symm hq6), hoptGet, ite_neg' (Ne.symm hq7)]; rfl

theorem decodeCompletedWorkloadStatus_valid {stf : Fields}
    (hstTree : valTreeSorted (.record stf))
    (hstShape : Nayutar.Envelope.statusOk stf = true)
    (hstSchema : statusSchemaStructOk .workload (some (.record stf)) = true)
    (hu : (decodeCompletedWorkloadStatus stf).2 = false) :
    let stOpt := (decodeCompletedWorkloadStatus stf).1
    (∀ s, stOpt = some s → ValidWorkloadStatus s) ∧
    (stOpt.bind (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none)) =
      (let s1 := stripFieldWhen "condition" isEmptyValue stf
       if isEmptyValue (Value.record s1) then none else some (.record s1)) := by
  unfold Nayutar.Envelope.statusOk at hstShape
  simp only [Bool.and_eq_true] at hstShape
  obtain ⟨_, hcondShape⟩ := hstShape
  unfold statusSchemaStructOk at hstSchema
  simp only [Bool.and_eq_true] at hstSchema
  obtain ⟨hobsOk, ⟨⟨⟨hallow, _⟩, hcurOk⟩, hrdyOk⟩⟩ := hstSchema
  unfold decodeCompletedWorkloadStatus at hu
  dsimp only at hu
  have hnoDesired : stf.get "desiredUnits" = none := by
    cases hg : stf.get "desiredUnits" with
    | none => rfl
    | some _ => rw [hg] at hu; simp at hu
  have hcondProps :
      let cs := match stf.get "condition" with | some (.record cfs) => extractEnvelopeConds cfs | _ => []
      ValidConds cs ∧
      (if cs.isEmpty then none else some (Value.record (condsToFields (sortConds cs)))) =
        match stf.get "condition" with
        | some w => if isEmptyValue w then none else some w
        | none => none := by
    cases hcg : stf.get "condition" with
    | none => exact ⟨⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩, rfl⟩
    | some cv =>
      rw [hcg] at hcondShape
      cases cv with
      | record cfs =>
        have hcvt := fldsTreeSorted_get hstTree.2 hcg
        obtain ⟨hvc, hcf, _⟩ := extractEnvelopeConds_valid hcvt.1 hcvt.2 hcondShape
        refine ⟨hvc, ?_⟩
        rw [sortConds_of_pairwise hvc.1, hcf]
        cases cfs with
        | nil => simp [extractEnvelopeConds, isEmptyValue]
        | cons _ v' _ => cases v' <;> simp [Nayutar.Envelope.condsOk, Nayutar.Envelope.condOk, extractEnvelopeConds, isEmptyValue] at hcondShape ⊢
      | _ => simp at hcondShape
  let res : WorkloadStatusIR := {
    observedGeneration := match stf.get "observedGeneration" with | some (.int n) => some n | _ => none
    conditions := match stf.get "condition" with | some (.record cfs) => extractEnvelopeConds cfs | _ => []
    currentUnits := match stf.get "currentUnits" with | some (.int n) => some n | _ => none
    readyUnits := match stf.get "readyUnits" with | some (.int n) => some n | _ => none
  }
  have hrecEq : encodeWorkloadStatus res = stripFieldWhen "condition" isEmptyValue stf := by
    have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
        Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
      intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
    have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
        fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
      intro k o rest hgt hs; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
    have hencS : fieldsSorted (encodeWorkloadStatus res) := by
      unfold encodeWorkloadStatus
      exact hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))
        (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))
          (hoptSorted (hoptAllGt (by decide) trivial) (hoptSorted trivial trivial)))
    apply fieldsSorted_ext _ _ hencS (stripFieldWhen_sorted hstTree.1)
    intro q
    have hoptGet : ∀ (k : String) (o : Option Value) (rest : Fields),
        (Nayutar.Envelope.optField k o rest).get q =
          if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
      intro k o rest
      cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
    have hkd := fieldsSorted_keysDistinct hstTree.1
    by_cases hq1 : q = "condition"
    · subst hq1
      rw [stripFieldWhen_get_self "condition" isEmptyValue hkd]
      unfold encodeWorkloadStatus
      rw [hoptGet, ite_pos' rfl]
      have hce := hcondProps.2
      change (match (if res.conditions.isEmpty then none else some (Value.record (condsToFields (sortConds res.conditions)))) with
        | some v => some v | none => _) = _
      rw [hce]
      cases stf.get "condition" with
      | none =>
        dsimp only
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
      | some w =>
        dsimp only
        cases isEmptyValue w with
        | true =>
          simp only [ite_true]
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
        | false => simp only [Bool.false_eq_true, ite_false]
    · by_cases hq2 : q = "currentUnits"
      · subst hq2
        rw [stripFieldWhen_get_ne (by decide)]
        unfold encodeWorkloadStatus
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
        simp only [res]
        cases hg : stf.get "currentUnits" with
        | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
        | some v => rw [hg] at hcurOk; cases v <;> simp [optIntRangeOk] at hcurOk ⊢
      · by_cases hq3 : q = "observedGeneration"
        · subst hq3
          rw [stripFieldWhen_get_ne (by decide)]
          unfold encodeWorkloadStatus
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          simp only [res]
          cases hg : stf.get "observedGeneration" with
          | none => rw [hoptGet, ite_neg' (by decide)]; rfl
          | some v => rw [hg] at hobsOk; cases v <;> simp [optIntRangeOk] at hobsOk ⊢
        · by_cases hq4 : q = "readyUnits"
          · subst hq4
            rw [stripFieldWhen_get_ne (by decide)]
            unfold encodeWorkloadStatus
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
            simp only [res]
            cases hg : stf.get "readyUnits" with
            | none => rfl
            | some v => rw [hg] at hrdyOk; cases v <;> simp [optIntRangeOk] at hrdyOk ⊢
          · rw [stripFieldWhen_get_ne hq1]
            by_cases hq5 : q = "desiredUnits"
            · subst hq5; rw [hnoDesired]
              unfold encodeWorkloadStatus
              rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
            · rw [fieldsKeysAllowed_get_none _ q (by simp [hq1, hq2, hq3, hq4, hq5]) stf hallow]
              unfold encodeWorkloadStatus
              rw [hoptGet, ite_neg' (Ne.symm hq1), hoptGet, ite_neg' (Ne.symm hq2), hoptGet, ite_neg' (Ne.symm hq3), hoptGet, ite_neg' (Ne.symm hq4)]; rfl
  have hhasDataIff : hasWorkloadStatusData res = true ↔ encodeWorkloadStatus res ≠ .nil := by
    unfold hasWorkloadStatusData encodeWorkloadStatus
    cases res.observedGeneration <;> cases res.conditions.isEmpty <;> cases res.currentUnits <;> cases res.readyUnits <;>
      simp [Nayutar.Envelope.optField]
  refine ⟨?_, ?_⟩
  · intro s hs
    unfold decodeCompletedWorkloadStatus at hs
    dsimp only at hs
    change (if hasWorkloadStatusData res then some res else none) = some s at hs
    split at hs
    · rename_i hhd; cases hs
      refine ⟨hhd, ?_, hcondProps.1, ?_, ?_⟩
      · intro n hn; simp only [res] at hn
        cases hg : stf.get "observedGeneration" with
        | none => rw [hg] at hn; cases hn
        | some v => rw [hg] at hn hobsOk; cases v <;> try cases hn
                    simpa [optIntRangeOk] using hobsOk
      · intro n hn; simp only [res] at hn
        cases hg : stf.get "currentUnits" with
        | none => rw [hg] at hn; cases hn
        | some v => rw [hg] at hn hcurOk; cases v <;> try cases hn
                    simpa [optIntRangeOk] using hcurOk
      · intro n hn; simp only [res] at hn
        cases hg : stf.get "readyUnits" with
        | none => rw [hg] at hn; cases hn
        | some v => rw [hg] at hn hrdyOk; cases v <;> try cases hn
                    simpa [optIntRangeOk] using hrdyOk
    · cases hs
  · unfold decodeCompletedWorkloadStatus
    dsimp only
    change ((if hasWorkloadStatusData res then some res else none).bind
      (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none)) = _
    rw [← hrecEq]
    cases hhd : hasWorkloadStatusData res with
    | false =>
      have hnil : encodeWorkloadStatus res = .nil := by
        cases he : encodeWorkloadStatus res with
        | nil => rfl
        | cons _ _ _ =>
          have := hhasDataIff.mpr (by rw [he]; intro h; cases h)
          rw [hhd] at this; cases this
      rw [hnil]; rfl
    | true =>
      have hne : encodeWorkloadStatus res ≠ .nil := hhasDataIff.mp hhd
      cases he : encodeWorkloadStatus res with
      | nil => exact absurd he hne
      | cons _ _ _ => simp [hhd, he, isEmptyValue]

theorem extractCompletedContainerStatuses_valid : ∀ {fs : Fields},
    fieldsSorted fs → fldsTreeSorted fs → containerStatusesSchemaOk fs = true →
    (extractCompletedContainerStatuses fs).2 = false →
    let cs := (extractCompletedContainerStatuses fs).1
    cs.Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true) ∧
    cs.length = fs.length ∧
    (∀ c ∈ cs, ValidContainerStatus c) ∧
    containerStatusesToFields cs = fs ∧
    (∀ c ∈ cs, ∃ rec, fs.get c.name = some (.record rec))
  | .nil, _, _, _, _ =>
    ⟨List.Pairwise.nil, rfl, fun _ h => (nomatch h), rfl, fun _ h => (nomatch h)⟩
  | .cons k v rest, hs, ht, hok, hu => by
    cases v with
    | record rec =>
      simp only [containerStatusesSchemaOk, Bool.and_eq_true] at hok
      obtain ⟨⟨hkOk, hcsOk⟩, hrestOk⟩ := hok
      unfold containerStatusSchemaOk at hcsOk
      simp only [Bool.and_eq_true] at hcsOk
      obtain ⟨⟨hallow, hstOk⟩, hleOk⟩ := hcsOk
      simp only [extractCompletedContainerStatuses, Bool.or_eq_false_iff] at hu ⊢
      obtain ⟨huEntry, huTl⟩ := hu
      cases hstg : rec.get "state" with
      | none => rw [hstg] at hstOk; simp at hstOk
      | some stv =>
        cases stv with
        | enum stStr =>
          rw [hstg] at hstOk huEntry
          simp only [Bool.or_eq_true, beq_iff_eq] at hstOk
          obtain ⟨ihpw, ihlen, ihv, ihf, ihget⟩ :=
            extractCompletedContainerStatuses_valid hs.2 ht.2 hrestOk huTl
          let leOpt := match rec.get "lastExitCode" with | some (.int n) => some n | _ => none
          have hleValid : ∀ n, leOpt = some n → Nayutar.OrderedSet.inInt64 n = true := by
            intro n hn
            dsimp only [leOpt] at hn
            cases hg : rec.get "lastExitCode" with
            | none => rw [hg] at hn; cases hn
            | some lv =>
              rw [hg] at hn hleOk
              cases lv with
              | int m => cases hn; exact hleOk
              | _ => cases hn
          have hexCode : stStr = "exited" → leOpt.isSome = true := by
            intro hex
            rw [hex] at huEntry
            simp only [beq_self_eq_true, Bool.true_and] at huEntry
            change leOpt.isNone = false at huEntry
            cases hle : leOpt with
            | none => rw [hle] at huEntry; simp at huEntry
            | some _ => rfl
          have hcsRecEq : containerStatusToFields { name := k, state := stStr, lastExitCode := leOpt } = rec := by
            have hcsS : fieldsSorted (containerStatusToFields { name := k, state := stStr, lastExitCode := leOpt }) := by
              unfold containerStatusToFields
              cases leOpt
              · exact ⟨trivial, trivial⟩
              · exact ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩
            apply fieldsSorted_ext _ _ hcsS ht.1.1
            intro q
            by_cases hq1 : q = "lastExitCode"
            · subst hq1
              unfold containerStatusToFields
              dsimp only [leOpt]
              cases hg : rec.get "lastExitCode" with
              | none => simp [Nayutar.Envelope.optField, Fields.get]
              | some lv =>
                rw [hg] at hleOk
                cases lv with
                | int m => simp [Nayutar.Envelope.optField, Fields.get]
                | _ => simp [optInt64Ok] at hleOk
            · by_cases hq2 : q = "state"
              · subst hq2
                unfold containerStatusToFields
                cases leOpt <;> simp [Nayutar.Envelope.optField, Fields.get, hstg]
              · rw [fieldsKeysAllowed_get_none ["state", "lastExitCode"] q (by simp [hq1, hq2]) rec hallow]
                unfold containerStatusToFields
                cases leOpt <;> simp [Nayutar.Envelope.optField, Fields.get, Ne.symm hq1, Ne.symm hq2]
          refine ⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, by simp [Fields.length, ihlen], ?_, ?_, ?_⟩
          · intro q hq
            obtain ⟨_, hqg⟩ := ihget q hq
            exact fieldsAllGt_mem_key_lt hs.1 hqg
          · intro c hc
            simp only [List.mem_cons] at hc
            rcases hc with rfl | hct
            · exact ⟨hkOk, by rcases hstOk with (rfl | rfl) | rfl <;> simp, hleValid, hexCode⟩
            · exact ihv c hct
          · simp only [containerStatusesToFields]
            rw [ihf]; congr 2
          · intro c hc
            simp only [List.mem_cons] at hc
            rcases hc with rfl | hct
            · exact ⟨rec, by simp [Fields.get]⟩
            · obtain ⟨r', hrg'⟩ := ihget c hct
              have hne : k ≠ c.name := strLt_ne (fieldsAllGt_mem_key_lt hs.1 hrg')
              exact ⟨r', by simp [Fields.get, hne, hrg']⟩
        | str _ | int _ | dec _ | bool _ | qty _ _ | ref _ | list _ | record _ =>
          rw [hstg] at hstOk; simp at hstOk
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp [containerStatusesSchemaOk] at hok

theorem decodeCompletedUnitStatus_valid {stf : Fields}
    (hstTree : valTreeSorted (.record stf))
    (hstShape : Nayutar.Envelope.statusOk stf = true)
    (hstSchema : statusSchemaStructOk .unit (some (.record stf)) = true)
    (hu : (decodeCompletedUnitStatus stf).2 = false) :
    let stOpt := (decodeCompletedUnitStatus stf).1
    (∀ s, stOpt = some s → ValidUnitStatus s) ∧
    (stOpt.bind (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none)) =
      (let s1 := stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf)
       if isEmptyValue (Value.record s1) then none else some (.record s1)) := by
  unfold Nayutar.Envelope.statusOk at hstShape
  simp only [Bool.and_eq_true] at hstShape
  obtain ⟨_, hcondShape⟩ := hstShape
  unfold statusSchemaStructOk at hstSchema
  simp only [Bool.and_eq_true] at hstSchema
  obtain ⟨hobsOk, ⟨⟨⟨⟨⟨hallow, hphOk⟩, _⟩, hrcOk⟩, hleOk⟩, hcsSchema⟩⟩ := hstSchema
  unfold decodeCompletedUnitStatus at hu
  simp only [Bool.or_eq_false_iff] at hu
  obtain ⟨⟨⟨huPh, huAss⟩, huCS⟩, huCross⟩ := hu
  have hnoAssigned : stf.get "assignedNode" = none := by
    cases hg : stf.get "assignedNode" with
    | none => rfl
    | some _ => rw [hg] at huAss; simp at huAss
  have hphNotStopped : stf.get "phase" ≠ some (.enum "stopped") := by
    intro h; rw [h] at huPh; simp at huPh
  have hcondProps :
      let cs := match stf.get "condition" with | some (.record cfs) => extractEnvelopeConds cfs | _ => []
      ValidConds cs ∧
      (if cs.isEmpty then none else some (Value.record (condsToFields (sortConds cs)))) =
        match stf.get "condition" with
        | some w => if isEmptyValue w then none else some w
        | none => none := by
    cases hcg : stf.get "condition" with
    | none => exact ⟨⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩, rfl⟩
    | some cv =>
      rw [hcg] at hcondShape
      cases cv with
      | record cfs =>
        have hcvt := fldsTreeSorted_get hstTree.2 hcg
        obtain ⟨hvc, hcf, _⟩ := extractEnvelopeConds_valid hcvt.1 hcvt.2 hcondShape
        refine ⟨hvc, ?_⟩
        rw [sortConds_of_pairwise hvc.1, hcf]
        cases cfs with
        | nil => simp [extractEnvelopeConds, isEmptyValue]
        | cons _ v' _ => cases v' <;> simp [Nayutar.Envelope.condsOk, Nayutar.Envelope.condOk, extractEnvelopeConds, isEmptyValue] at hcondShape ⊢
      | _ => simp at hcondShape
  let csRes : List ContainerStatusIR :=
    (match stf.get "containers" with
     | some (.record cfs) =>
       if cfs.length == 0 then ([], false)
       else
         let uTooMany := cfs.length > maxContainers
         let (csList, uEntries) := extractCompletedContainerStatuses cfs
         (csList, uTooMany || uEntries)
     | _ => ([], false)).1
  have hcsProps :
      ValidContainerStatuses csRes ∧
      (if csRes.isEmpty then none else some (Value.record (containerStatusesToFields (sortContainerStatuses csRes)))) =
        match stf.get "containers" with
        | some w => if isEmptyValue w then none else some w
        | none => none := by
    cases hcg : stf.get "containers" with
    | none =>
      simp only [csRes, hcg]
      exact ⟨⟨List.Pairwise.nil, by decide, fun _ h => (nomatch h)⟩, rfl⟩
    | some cv =>
      simp only [csRes, hcg]
      rw [hcg] at hcsSchema huCS
      cases cv with
      | record cfs =>
        cases hcfs : cfs with
        | nil =>
          simp [Fields.length, isEmptyValue]
          exact ⟨List.Pairwise.nil, by decide, fun _ h => (nomatch h)⟩
        | cons ck cv' crest =>
          rw [hcfs] at hcsSchema huCS
          have hlenNe : ((Fields.cons ck cv' crest).length == 0) = false := by simp [Fields.length]
          simp only [hlenNe, Bool.false_eq_true, ite_false, Bool.or_eq_false_iff, decide_eq_false_iff_not] at huCS ⊢
          obtain ⟨hnotTooMany, huEnt⟩ := huCS
          have hcvt := fldsTreeSorted_get hstTree.2 (hcfs ▸ hcg)
          obtain ⟨hpw, hlen, hv, hcf, _⟩ :=
            extractCompletedContainerStatuses_valid hcvt.1 hcvt.2 hcsSchema huEnt
          refine ⟨⟨hpw, by omega, hv⟩, ?_⟩
          rw [sortContainerStatuses_of_pairwise hpw, hcf]
          cases cv' <;> simp [containerStatusesSchemaOk, extractCompletedContainerStatuses, isEmptyValue] at hcsSchema ⊢
      | _ => simp at hcsSchema
  let phOpt : Option String :=
    (match stf.get "phase" with
     | none => (none, false)
     | some (.enum "stopped") => (none, true)
     | some (.enum p) => (some p, false)
     | some _ => (none, false)).1
  have hphMap : phOpt.map Value.enum = stf.get "phase" := by
    unfold phOpt
    cases hg : stf.get "phase" with
    | none => rfl
    | some v =>
      rw [hg] at hphOk hphNotStopped
      cases v with
      | enum p =>
        by_cases hp : p = "stopped"
        · subst hp; exact absurd rfl hphNotStopped
        · simp
      | _ => simp at hphOk
  let res : UnitStatusIR := {
    observedGeneration := match stf.get "observedGeneration" with | some (.int n) => some n | _ => none
    conditions := match stf.get "condition" with | some (.record cfs) => extractEnvelopeConds cfs | _ => []
    phase := phOpt
    restartCount := match stf.get "restartCount" with | some (.int n) => some n | _ => none
    lastExitCode := match stf.get "lastExitCode" with | some (.int n) => some n | _ => none
    containers := csRes
  }
  have hrecEq : encodeUnitStatus res = stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf) := by
    have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
        Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
      intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
    have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
        fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
      intro k o rest hgt hs; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
    have hencS : fieldsSorted (encodeUnitStatus res) := by
      unfold encodeUnitStatus
      exact hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))))
        (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))))
          (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))
            (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))
              (hoptSorted (hoptAllGt (by decide) trivial) (hoptSorted trivial trivial)))))
    have hs1 : fieldsSorted (stripFieldWhen "condition" isEmptyValue stf) := stripFieldWhen_sorted hstTree.1
    apply fieldsSorted_ext _ _ hencS (stripFieldWhen_sorted hs1)
    intro q
    have hoptGet : ∀ (k : String) (o : Option Value) (rest : Fields),
        (Nayutar.Envelope.optField k o rest).get q =
          if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
      intro k o rest
      cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
    have hkd := fieldsSorted_keysDistinct hstTree.1
    have hkd1 := fieldsSorted_keysDistinct hs1
    by_cases hq1 : q = "condition"
    · subst hq1
      rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_self "condition" isEmptyValue hkd]
      unfold encodeUnitStatus
      rw [hoptGet, ite_pos' rfl]
      have hce := hcondProps.2
      change (match (if res.conditions.isEmpty then none else some (Value.record (condsToFields (sortConds res.conditions)))) with
        | some v => some v | none => _) = _
      rw [hce]
      cases stf.get "condition" with
      | none =>
        dsimp only
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
          hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
      | some w =>
        dsimp only
        cases isEmptyValue w with
        | true =>
          simp only [ite_true]
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
            hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
        | false => simp only [Bool.false_eq_true, ite_false]
    · by_cases hq_cs : q = "containers"
      · subst hq_cs
        rw [stripFieldWhen_get_self "containers" isEmptyValue hkd1, stripFieldWhen_get_ne (by decide)]
        unfold encodeUnitStatus
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
        have hce := hcsProps.2
        change (match (if res.containers.isEmpty then none else some (Value.record (containerStatusesToFields (sortContainerStatuses res.containers)))) with
          | some v => some v | none => _) = _
        rw [hce]
        cases stf.get "containers" with
        | none =>
          dsimp only
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
            hoptGet, ite_neg' (by decide)]; rfl
        | some w =>
          dsimp only
          cases isEmptyValue w with
          | true =>
            simp only [ite_true]
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
              hoptGet, ite_neg' (by decide)]; rfl
          | false => simp only [Bool.false_eq_true, ite_false]
      · by_cases hq2 : q = "lastExitCode"
        · subst hq2
          rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide)]
          unfold encodeUnitStatus
          rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
          simp only [res]
          cases hg : stf.get "lastExitCode" with
          | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
          | some v => rw [hg] at hleOk; cases v <;> simp [optInt64Ok] at hleOk ⊢
        · by_cases hq3 : q = "observedGeneration"
          · subst hq3
            rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide)]
            unfold encodeUnitStatus
            rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
            simp only [res]
            cases hg : stf.get "observedGeneration" with
            | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
            | some v => rw [hg] at hobsOk; cases v <;> simp [optIntRangeOk] at hobsOk ⊢
          · by_cases hq4 : q = "phase"
            · subst hq4
              rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide)]
              unfold encodeUnitStatus
              rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
                hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
              change (match phOpt.map Value.enum with | some v => some v | none => _) = _
              rw [hphMap]
              cases stf.get "phase" with
              | none => rw [hoptGet, ite_neg' (by decide)]; rfl
              | some v => rfl
            · by_cases hq5 : q = "restartCount"
              · subst hq5
                rw [stripFieldWhen_get_ne (by decide), stripFieldWhen_get_ne (by decide)]
                unfold encodeUnitStatus
                rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
                  hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
                simp only [res]
                cases hg : stf.get "restartCount" with
                | none => rfl
                | some v => rw [hg] at hrcOk; cases v <;> simp [optIntRangeOk] at hrcOk ⊢
              · rw [stripFieldWhen_get_ne hq_cs, stripFieldWhen_get_ne hq1]
                by_cases hq6 : q = "assignedNode"
                · subst hq6; rw [hnoAssigned]
                  unfold encodeUnitStatus
                  rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
                    hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
                · rw [fieldsKeysAllowed_get_none _ q (by simp [hq1, hq_cs, hq2, hq3, hq4, hq5, hq6]) stf hallow]
                  unfold encodeUnitStatus
                  rw [hoptGet, ite_neg' (Ne.symm hq1), hoptGet, ite_neg' (Ne.symm hq_cs), hoptGet, ite_neg' (Ne.symm hq2),
                    hoptGet, ite_neg' (Ne.symm hq3), hoptGet, ite_neg' (Ne.symm hq4), hoptGet, ite_neg' (Ne.symm hq5)]; rfl
  have hhasDataIff : hasUnitStatusData res = true ↔ encodeUnitStatus res ≠ .nil := by
    unfold hasUnitStatusData encodeUnitStatus
    cases res.observedGeneration <;> cases res.conditions.isEmpty <;> cases res.phase <;>
      cases res.restartCount <;> cases res.lastExitCode <;> cases res.containers.isEmpty <;>
      simp [Nayutar.Envelope.optField]
  refine ⟨?_, ?_⟩
  · intro s hs
    unfold decodeCompletedUnitStatus at hs
    dsimp only at hs
    change (if hasUnitStatusData res then some res else none) = some s at hs
    split at hs
    · rename_i hhd; cases hs
      refine ⟨hhd, ?_, hcondProps.1, ?_, ?_, ?_, hcsProps.1, ?_⟩
      · intro n hn; simp only [res] at hn
        cases hg : stf.get "observedGeneration" with
        | none => rw [hg] at hn; cases hn
        | some v => rw [hg] at hn hobsOk; cases v <;> try cases hn
                    simpa [optIntRangeOk] using hobsOk
      · intro p hp; simp only [res] at hp
        have hpg : stf.get "phase" = some (.enum p) := by rw [← hphMap, hp]; rfl
        rw [hpg] at hphOk hphNotStopped
        simp only [Bool.or_eq_true, beq_iff_eq] at hphOk
        rcases hphOk with (((rfl | rfl) | rfl) | rfl) | rfl
        · exact Or.inl rfl
        · exact Or.inr (Or.inl rfl)
        · exact Or.inr (Or.inr (Or.inl rfl))
        · exact Or.inr (Or.inr (Or.inr rfl))
        · exact absurd rfl hphNotStopped
      · intro n hn; simp only [res] at hn
        cases hg : stf.get "restartCount" with
        | none => rw [hg] at hn; cases hn
        | some v => rw [hg] at hn hrcOk; cases v <;> try cases hn
                    simpa [optIntRangeOk] using hrcOk
      · intro n hn; simp only [res] at hn
        cases hg : stf.get "lastExitCode" with
        | none => rw [hg] at hn; cases hn
        | some v => rw [hg] at hn hleOk; cases v <;> try cases hn
                    simpa [optInt64Ok] using hleOk
      · clear hcsProps
        dsimp only [res]
        change (match csRes with
          | [] => (match stf.get "restartCount" with | some (.int n) => some n | _ => none).isSome ||
                  (match stf.get "lastExitCode" with | some (.int n) => some n | _ => none).isSome
          | [c] => (match stf.get "lastExitCode" with | some (.int n) => some n | _ => none) != c.lastExitCode
          | _ =>
            let allZeroExited := phOpt == some "succeeded" && allContainersZeroExited csRes
            if allZeroExited then (match stf.get "lastExitCode" with | some (.int n) => some n | _ => none) != some 0
            else (match stf.get "lastExitCode" with | some (.int n) => some n | _ => none).isSome) = false at huCross
        have hcrossAux : ∀ (rcOpt leOpt : Option Int) (ph : Option String) (cs : List ContainerStatusIR),
            (match cs with
              | [] => rcOpt.isSome || leOpt.isSome
              | [c] => leOpt != c.lastExitCode
              | _ =>
                let allZeroExited := ph == some "succeeded" && allContainersZeroExited cs
                if allZeroExited then leOpt != some 0 else leOpt.isSome) = false →
            match cs with
            | [] => rcOpt = none ∧ leOpt = none
            | [c] => leOpt = c.lastExitCode
            | _ =>
              if ph = some "succeeded" ∧ allContainersZeroExited cs = true then
                leOpt = some 0
              else leOpt = none := by
          intro rcOpt leOpt ph cs h
          cases cs with
          | nil =>
            simp only [Bool.or_eq_false_iff, Option.isSome_eq_false_iff, Option.isNone_iff_eq_none] at h
            exact h
          | cons c0 ct =>
            cases ct with
            | nil => exact eq_of_bne_eq_false h
            | cons c1 ct' =>
              by_cases hall : ph = some "succeeded" ∧ allContainersZeroExited (c0 :: c1 :: ct') = true
              · simp only [hall.1, hall.2, beq_self_eq_true, Bool.and_self, ite_true] at h
                simp only [hall, and_self, ite_true]
                exact eq_of_bne_eq_false h
              · have hallF : (ph == some "succeeded" && allContainersZeroExited (c0 :: c1 :: ct')) = false := by
                  cases h1 : (ph == some "succeeded") <;> cases h2 : allContainersZeroExited (c0 :: c1 :: ct') <;>
                    simp_all
                simp only [hallF, Bool.false_eq_true, ite_false, Option.isSome_eq_false_iff, Option.isNone_iff_eq_none] at h
                simp only [hall, ite_false]
                exact h
        exact hcrossAux _ _ phOpt csRes huCross
    · cases hs
  · unfold decodeCompletedUnitStatus
    dsimp only
    change ((if hasUnitStatusData res then some res else none).bind
      (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none)) = _
    rw [← hrecEq]
    cases hhd : hasUnitStatusData res with
    | false =>
      have hnil : encodeUnitStatus res = .nil := by
        cases he : encodeUnitStatus res with
        | nil => rfl
        | cons _ _ _ =>
          have := hhasDataIff.mpr (by rw [he]; intro h; cases h)
          rw [hhd] at this; cases this
      rw [hnil]; rfl
    | true =>
      have hne : encodeUnitStatus res ≠ .nil := hhasDataIff.mp hhd
      cases he : encodeUnitStatus res with
      | nil => exact absurd he hne
      | cons _ _ _ => simp [hhd, he, isEmptyValue]


end Nayutar.K8sMap.Proof
