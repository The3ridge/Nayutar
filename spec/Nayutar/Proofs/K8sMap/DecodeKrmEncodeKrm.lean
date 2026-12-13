import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.ValidIR

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

/-! ### Part 9: Round-trip decode of encoded KRM (`decodeKRM .strict (encodeKRM tenant ir).primary`) -/

theorem checkExtraKrmFields_ok (mode : Mode) (pfx : String) (allowed : List String) :
    ∀ {fs : KrmFields}, krmFieldsKeysOnly allowed fs = true →
    checkExtraKrmFields mode pfx allowed fs = .ok []
  | .nil, _ => rfl
  | .cons k _ rest, h => by
    simp only [krmFieldsKeysOnly, Bool.and_eq_true] at h
    unfold checkExtraKrmFields
    rw [checkExtraKrmFields_ok mode pfx allowed h.2]
    dsimp only [bind, Except.bind]
    rw [h.1]; rfl

theorem decodeKrmLabels_kvToKrmFields : ∀ {xs : List (String × String)},
    (∀ p ∈ xs, utf8ByteLen p.2 ≤ krmLabelValueMaxLength) →
    decodeKrmLabels (kvToKrmFields xs) = .ok xs
  | [], _ => rfl
  | (k, v) :: rest, h => by
    have hlen : utf8ByteLen v ≤ krmLabelValueMaxLength := h (k, v) List.mem_cons_self
    have hnot : ¬ (utf8ByteLen v > krmLabelValueMaxLength) := by omega
    have ih := decodeKrmLabels_kvToKrmFields (fun q hq => h q (List.mem_cons_of_mem _ hq))
    simp [kvToKrmFields, decodeKrmLabels, hnot, ih, bind, Except.bind]

theorem decodeKrmKV_kvToKrmFields {ck : String → Bool} : ∀ {xs : List (String × String)},
    (∀ p ∈ xs, ck p.1 = true) →
    decodeKrmKV ck (kvToKrmFields xs) = .ok xs
  | [], _ => rfl
  | (k, v) :: rest, h => by
    have hk : ck k = true := h (k, v) List.mem_cons_self
    have ih := decodeKrmKV_kvToKrmFields (fun q hq => h q (List.mem_cons_of_mem _ hq))
    simp [kvToKrmFields, decodeKrmKV, hk, ih, bind, Except.bind]

theorem decodeKrmSecretDataMap_kvToKrmSecretFields (mode : Mode) :
    ∀ {xs : List (String × String)},
    (∀ p ∈ xs, isDataKey p.1 = true) →
    decodeKrmSecretDataMap mode (kvToKrmSecretFields xs) = .ok (xs, [])
  | [], _ => rfl
  | (k, v) :: rest, h => by
    have hk : isDataKey k = true := h (k, v) List.mem_cons_self
    obtain ⟨hb64, hutf8⟩ := secret_b64_rt_encode v
    have ih := decodeKrmSecretDataMap_kvToKrmSecretFields mode (fun q hq => h q (List.mem_cons_of_mem _ hq))
    simp [kvToKrmSecretFields, decodeKrmSecretDataMap, hk, hb64, hutf8, charsToStr_toList, ih,
      bind, Except.bind]

theorem decodeKrmStringList_map_str : ∀ (xs : List String),
    decodeKrmStringList (xs.map KrmValue.str) = .ok xs
  | [] => rfl
  | s :: ss => by simp [decodeKrmStringList, decodeKrmStringList_map_str ss, bind, Except.bind]

theorem decodeKrmMetadata_encodeKrmMetadata (tenant : String) (m : MetaIR)
    (ht : Nayutar.Netpol.isValidTenantName tenant = true) (hm : ValidMeta m) :
    decodeKrmMetadata .strict m.kind (encodeKrmMetadata tenant m) = .ok (tenant, m, none, []) := by
  have hgNs : (encodeKrmMetadata tenant m).get "namespace" = some (.str tenant) := by
    unfold encodeKrmMetadata
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
    simp [KrmFields.get]
  have hgName : (encodeKrmMetadata tenant m).get "name" = some (.str m.name) := by
    unfold encodeKrmMetadata
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
    simp [KrmFields.get]
  have hgLab : (encodeKrmMetadata tenant m).get "labels" =
      if m.labels.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV m.labels))) := by
    unfold encodeKrmMetadata
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
    cases m.labels.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true, KrmFields.get, (by decide : "name" ≠ "labels"),
        (by decide : "namespace" ≠ "labels"), ite_false]
      rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; rfl
  have hgUid : (encodeKrmMetadata tenant m).get "uid" = m.uid.map KrmValue.str := by
    unfold encodeKrmMetadata
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "name" ≠ "uid"), (by decide : "namespace" ≠ "uid"), ite_false]
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
    cases m.uid <;> rfl
  have hgGen : (encodeKrmMetadata tenant m).get "generation" = m.generation.map KrmValue.int := by
    unfold encodeKrmMetadata
    rw [optKrm_get, ite_pos' rfl]
    cases m.generation with
    | some _ => rfl
    | none =>
      rw [optKrm_get, ite_neg' (by decide)]
      simp only [KrmFields.get, (by decide : "name" ≠ "generation"), (by decide : "namespace" ≠ "generation"), ite_false]
      rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; rfl
  have hgRev : (encodeKrmMetadata tenant m).get "resourceVersion" =
      m.revision.map (fun r => .str (posIntToStr r)) := by
    unfold encodeKrmMetadata
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "name" ≠ "resourceVersion"), (by decide : "namespace" ≠ "resourceVersion"), ite_false]
    rw [optKrm_get, ite_pos' rfl]
    cases m.revision with
    | some _ => rfl
    | none => rw [optKrm_get, ite_neg' (by decide)]; rfl
  have hgOr : (encodeKrmMetadata tenant m).get "ownerReferences" = none := by
    unfold encodeKrmMetadata
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "name" ≠ "ownerReferences"), (by decide : "namespace" ≠ "ownerReferences"), ite_false]
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; rfl
  have hkeysOk : krmFieldsKeysOnly ["generation", "labels", "name", "namespace", "resourceVersion", "uid"]
      (encodeKrmMetadata tenant m) = true := by
    unfold encodeKrmMetadata
    cases m.generation <;> cases m.labels.isEmpty <;> cases m.revision <;> cases m.uid <;>
      simp [optKrm, krmFieldsKeysOnly]
  have hlabDec : decKrmOptLabels ((encodeKrmMetadata tenant m).get "labels") = .ok m.labels := by
    rw [hgLab]
    cases hl : m.labels with
    | nil => rfl
    | cons _ _ =>
      simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, decKrmOptLabels]
      rw [← hl, sortKV_of_pairwise hm.labelsSorted]
      exact decodeKrmLabels_kvToKrmFields hm.labelsLenOk
  have huidDec : decKrmOptUID ((encodeKrmMetadata tenant m).get "uid") = .ok m.uid := by
    rw [hgUid]
    cases hu : m.uid with
    | none => rfl
    | some u => simp [decKrmOptUID, hm.uidOk u hu]
  have hgenDec : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 ((encodeKrmMetadata tenant m).get "generation") =
      .ok m.generation := by
    rw [hgGen]
    cases hg : m.generation with
    | none => rfl
    | some g => simp [decKrmOptIntRange, hm.genOk g hg]
  have hrevDec : decKrmOptRev ((encodeKrmMetadata tenant m).get "resourceVersion") = .ok m.revision := by
    rw [hgRev]
    cases hr : m.revision with
    | none => rfl
    | some r =>
      obtain ⟨hlo, hhi⟩ := hm.revOk r hr
      simp [decKrmOptRev, parsePosIntStr_posIntToStr r hlo hhi]
  have hextra := checkExtraKrmFields_ok .strict "metadata"
    ["generation", "labels", "name", "namespace", "resourceVersion", "uid"] hkeysOk
  unfold decodeKrmMetadata
  simp [hgNs, ht, hgName, hm.keyOk, hm.notDefaultDeny, hextra, hlabDec, huidDec, hgenDec,
    hrevDec, decKrmOptOwnerRef, bind, Except.bind]

theorem isValidTenantName_ne_empty {s : String} (h : Nayutar.Netpol.isValidTenantName s = true) :
    s ≠ "" := by
  intro heq; subst heq; revert h; decide

theorem isConditionType_ne_empty {s : String} (h : Nayutar.Envelope.isConditionType s = true) :
    s ≠ "" := by
  intro heq; subst heq; simp [Nayutar.Envelope.isConditionType] at h

theorem isReason_ne_empty {s : String} (h : Nayutar.Envelope.isReason s = true) :
    s ≠ "" := by
  intro heq; subst heq; simp [Nayutar.Envelope.isReason] at h

theorem parseKrmCondsPass1_encode : ∀ {seen : List String} {cs : List CondIR},
    ValidConds cs → (∀ c ∈ cs, c.condType ∉ seen) →
    parseKrmCondsPass1 seen (cs.map encodeKrmCond) =
      .ok (cs.map (fun c => {
        obj := optKrm "lastTransitionTime" (c.since.map KrmValue.str)
          (.cons "reason" (.str c.reason) (.cons "status" (.str (encodeCondState c.state)) (.cons "type" (.str c.condType) .nil)))
        condType := c.condType, state := c.state, reasonStr := c.reason, ltt := c.since }))
  | _, [], _, _ => rfl
  | seen, c :: cs, ⟨hp, hok⟩, hns => by
    simp only [List.pairwise_cons] at hp
    have hvc := hok c List.mem_cons_self
    have hne : c.condType ≠ "" := isConditionType_ne_empty hvc.typeOk
    have hnotS : seen.contains c.condType = false := list_contains_eq_false_iff.mpr (hns c List.mem_cons_self)
    have hrestNs : ∀ q ∈ cs, q.condType ∉ (c.condType :: seen) := by
      intro q hq hm
      rcases List.mem_cons.mp hm with heq | hms
      · exact strLt_ne (hp.1 q hq) heq.symm
      · exact hns q (List.mem_cons_of_mem c hq) hms
    have ih := parseKrmCondsPass1_encode ⟨hp.2, fun q hq => hok q (List.mem_cons_of_mem c hq)⟩ hrestNs
    have hstDec : decKrmCondState (some (.str (encodeCondState c.state))) = .ok c.state := by
      rcases hvc.stateOk with h | h | h <;> simp [h, encodeCondState, decKrmCondState]
    have hlttDec : decKrmCondLTT (c.since.map KrmValue.str) = .ok c.since := by
      cases hs : c.since with
      | none => rfl
      | some sn => simp [decKrmCondLTT, hvc.sinceOk sn hs]
    simp only [List.map_cons, encodeKrmCond, parseKrmCondsPass1]
    have hgType : (optKrm "lastTransitionTime" (c.since.map KrmValue.str)
        (.cons "reason" (.str c.reason) (.cons "status" (.str (encodeCondState c.state)) (.cons "type" (.str c.condType) .nil)))).get "type" =
        some (.str c.condType) := by rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
    have hgSt : (optKrm "lastTransitionTime" (c.since.map KrmValue.str)
        (.cons "reason" (.str c.reason) (.cons "status" (.str (encodeCondState c.state)) (.cons "type" (.str c.condType) .nil)))).get "status" =
        some (.str (encodeCondState c.state)) := by rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
    have hgReas : (optKrm "lastTransitionTime" (c.since.map KrmValue.str)
        (.cons "reason" (.str c.reason) (.cons "status" (.str (encodeCondState c.state)) (.cons "type" (.str c.condType) .nil)))).get "reason" =
        some (.str c.reason) := by rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
    have hgLtt : (optKrm "lastTransitionTime" (c.since.map KrmValue.str)
        (.cons "reason" (.str c.reason) (.cons "status" (.str (encodeCondState c.state)) (.cons "type" (.str c.condType) .nil)))).get "lastTransitionTime" =
        c.since.map KrmValue.str := by
      rw [optKrm_get, ite_pos' rfl]
      cases c.since <;> simp [KrmFields.get]
    simp [hgType, hne, hns c List.mem_cons_self, hgSt, hstDec, hgReas, hgLtt, hlttDec, ih, bind, Except.bind]

theorem projectKrmCondsPass2_encode : ∀ {cs : List CondIR},
    (∀ c ∈ cs, ValidCond c) →
    projectKrmCondsPass2 .strict (cs.map (fun c => {
        obj := optKrm "lastTransitionTime" (c.since.map KrmValue.str)
          (.cons "reason" (.str c.reason) (.cons "status" (.str (encodeCondState c.state)) (.cons "type" (.str c.condType) .nil)))
        condType := c.condType, state := c.state, reasonStr := c.reason, ltt := c.since })) =
      .ok (cs, [])
  | [], _ => rfl
  | c :: cs, hok => by
    have hvc := hok c List.mem_cons_self
    have hne : c.reason ≠ "" := isReason_ne_empty hvc.reasonOk
    have hkeys : krmFieldsKeysOnly ["lastTransitionTime", "reason", "status", "type"]
        (optKrm "lastTransitionTime" (c.since.map KrmValue.str)
          (.cons "reason" (.str c.reason) (.cons "status" (.str (encodeCondState c.state)) (.cons "type" (.str c.condType) .nil)))) = true := by
      cases c.since <;> simp [optKrm, krmFieldsKeysOnly]
    have hextra := checkExtraKrmFields_ok .strict ("status.conditions." ++ c.condType)
      ["lastTransitionTime", "reason", "status", "type"] hkeys
    have ih := projectKrmCondsPass2_encode (fun q hq => hok q (List.mem_cons_of_mem c hq))
    cases hs : c.since with
    | none =>
      simp only [hs, Option.map_none] at hextra
      have hcmk : ({ condType := c.condType, state := c.state, reason := c.reason, since := none } : CondIR) = c := by
        cases c; dsimp only at hs; subst hs; rfl
      simp [List.map_cons, projectKrmCondsPass2, hvc.typeOk, hne, hvc.reasonOk, hextra, hs,
        ih, hcmk, bind, Except.bind]
    | some sn =>
      simp only [hs, Option.map_some] at hextra
      have hts := hvc.sinceOk sn hs
      have hcmk : ({ condType := c.condType, state := c.state, reason := c.reason, since := some sn } : CondIR) = c := by
        cases c; dsimp only at hs; subst hs; rfl
      simp [List.map_cons, projectKrmCondsPass2, hvc.typeOk, hne, hvc.reasonOk, hextra, hs,
        hts, ih, hcmk, bind, Except.bind]

theorem decKrmOptConds_encode {cs : List CondIR} (hcs : ValidConds cs) :
    decKrmOptConds .strict (if cs.isEmpty then none else some (.arr (encodeKrmConds cs))) = .ok (cs, []) := by
  cases hce : cs with
  | nil => rfl
  | cons c0 ct =>
    have hsort : sortConds (c0 :: ct) = c0 :: ct := by rw [← hce]; exact sortConds_of_pairwise hcs.1
    simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, encodeKrmConds, hsort,
      List.map_cons, listToKrmArray, decKrmOptConds, krmArrayToList, krmArrayToList_listToKrmArray]
    have hp1 := parseKrmCondsPass1_encode (seen := []) hcs (fun _ _ => List.not_mem_nil)
    rw [hce, List.map_cons] at hp1
    rw [hp1]
    dsimp only [bind, Except.bind]
    have hp2 := projectKrmCondsPass2_encode hcs.2
    rw [hce] at hp2
    rw [hp2]
    dsimp only
    rw [hsort]

theorem decodeKrmEnvAux_encoded (pfx : String) (allowRefs : Bool)
    (env : List (String × String)) (rs : List RefIR)
    (hallow : ∀ r ∈ rs, allowRefs = true)
    (henvOk : ∀ p ∈ env, isEnvKey p.1 = true ∧ containsDollarParen p.2 = false)
    (hrefOk : ∀ r ∈ rs, ValidRef (env.map Prod.fst) r) :
    ∀ (seen : List String) (items : List (String × KrmValue)),
    (items.map Prod.fst).Nodup →
    (∀ x ∈ items, x.1 ∉ seen) →
    (∀ x ∈ items,
      (∃ v, (x.1, v) ∈ env ∧ x.2 = mkImmEnvKrm x.1 v) ∨
      (∃ r dk, r ∈ rs ∧ r.key = x.1 ∧ r.dataKey = some dk ∧ x.2 = mkRefEnvKrm r dk)) →
    ∃ ep er, decodeKrmEnvAux .strict pfx allowRefs seen (items.map Prod.snd) = .ok (ep, er, []) ∧
      (∀ p, p ∈ ep ↔ ∃ x ∈ items, x.2 = mkImmEnvKrm p.1 p.2 ∧ x.1 = p.1) ∧
      (∀ r, r ∈ er ↔ ∃ x ∈ items, ∃ dk, r.dataKey = some dk ∧ x.2 = mkRefEnvKrm r dk ∧ x.1 = r.key)
  | _, [], _, _, _ => ⟨[], [], rfl, by simp, by simp⟩
  | seen, x :: rest, hnd, hns, hmem => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    have hxNotIn : x.1 ∉ seen := hns x List.mem_cons_self
    have hrestNs : ∀ y ∈ rest, y.1 ∉ (x.1 :: seen) := by
      intro y hy hm
      rcases List.mem_cons.mp hm with heq | hms
      · exact hnd.1 (List.mem_map.mpr ⟨y, hy, heq⟩)
      · exact hns y (List.mem_cons_of_mem x hy) hms
    obtain ⟨ep, er, hdecR, hepIff, herIff⟩ :=
      decodeKrmEnvAux_encoded pfx allowRefs env rs hallow henvOk hrefOk (x.1 :: seen) rest hnd.2 hrestNs
        (fun y hy => hmem y (List.mem_cons_of_mem x hy))
    rcases hmem x List.mem_cons_self with ⟨v, hvMem, hxEq⟩ | ⟨r, dk, hrMem, hrk, hrdk, hxEq⟩
    · obtain ⟨hkOk, hnoDol⟩ := henvOk (x.1, v) hvMem
      have hkeys : krmFieldsKeysOnly ["name", "value", "valueFrom"] (.cons "name" (.str x.1) (.cons "value" (.str v) .nil)) = true := by
        simp [krmFieldsKeysOnly]
      have hextra := checkExtraKrmFields_ok .strict (pfx ++ "." ++ x.1) ["name", "value", "valueFrom"] hkeys
      refine ⟨(x.1, v) :: ep, er, ?_, ?_, ?_⟩
      · simp [List.map_cons, hxEq, mkImmEnvKrm, decodeKrmEnvAux, KrmFields.get, hxNotIn, hkOk,
          hnoDol, hextra, hdecR, bind, Except.bind]
      · intro p
        constructor
        · intro hp
          rcases List.mem_cons.mp hp with rfl | hpt
          · exact ⟨x, List.mem_cons_self, hxEq, rfl⟩
          · obtain ⟨y, hy, hyEq, hyk⟩ := (hepIff p).mp hpt
            exact ⟨y, List.mem_cons_of_mem x hy, hyEq, hyk⟩
        · rintro ⟨y, hy, hyEq, hyk⟩
          rcases List.mem_cons.mp hy with rfl | hyt
          · rw [hxEq] at hyEq
            simp [mkImmEnvKrm] at hyEq
            rcases hyEq with ⟨h1, h2⟩
            cases p; dsimp only at h1 h2; subst h1; subst h2
            exact List.mem_cons_self
          · exact List.mem_cons_of_mem _ ((hepIff p).mpr ⟨y, hyt, hyEq, hyk⟩)
      · intro r'
        constructor
        · intro hr'
          obtain ⟨y, hy, dk', hdk', hyEq, hyk⟩ := (herIff r').mp hr'
          exact ⟨y, List.mem_cons_of_mem x hy, dk', hdk', hyEq, hyk⟩
        · rintro ⟨y, hy, dk', hdk', hyEq, hyk⟩
          rcases List.mem_cons.mp hy with rfl | hyt
          · rw [hxEq] at hyEq; simp [mkImmEnvKrm, mkRefEnvKrm] at hyEq
          · exact (herIff r').mpr ⟨y, hyt, dk', hdk', hyEq, hyk⟩
    · have hvr := hrefOk r hrMem
      have hvrDk := hvr.2.2.2; rw [hrdk] at hvrDk
      obtain ⟨hdkOk, ⟨p, hp, hobj, hleaf⟩, _⟩ := hvrDk
      have hkeysE : krmFieldsKeysOnly ["name", "value", "valueFrom"]
          (.cons "name" (.str r.key) (.cons "valueFrom" (.obj (.cons (refKeySubKey r.targetKind)
            (.obj (.cons "key" (.str dk) (.cons "name" (.str r.targetName) .nil))) .nil)) .nil)) = true := by
        simp [krmFieldsKeysOnly]
      have hextraE := checkExtraKrmFields_ok .strict (pfx ++ "." ++ r.key) ["name", "value", "valueFrom"] hkeysE
      have hkeysR : krmFieldsKeysOnly ["key", "name"] (.cons "key" (.str dk) (.cons "name" (.str r.targetName) .nil)) = true := by
        simp [krmFieldsKeysOnly]
      have hvfDec : decodeKrmValueFrom .strict (pfx ++ "." ++ r.key ++ ".valueFrom") r.key
          (.cons (refKeySubKey r.targetKind) (.obj (.cons "key" (.str dk) (.cons "name" (.str r.targetName) .nil))) .nil) =
          .ok (r, []) := by
        have hobjG : p.obj.group = "core" := by rw [hobj]
        have hobjK : p.obj.kind = r.targetKind.qkind := by rw [hobj]
        have hobjN : p.obj.name = r.targetName := by rw [hobj]
        have hrMk : ({ key := r.key, targetKind := r.targetKind, targetName := r.targetName, dataKey := some dk } : RefIR) = r := by
          cases r; dsimp only at hrdk; subst hrdk; rfl
        have hnoSlash : '/' ∉ r.targetName.toList := list_contains_eq_false_iff.mp hvr.2.2.1
        cases htk : r.targetKind <;> rw [htk] at hobjK hp
        · have hextraR := checkExtraKrmFields_ok .strict (pfx ++ "." ++ r.key ++ ".valueFrom" ++ ".secretKeyRef") ["key", "name"] hkeysR
          have hrMk' : ({ key := r.key, targetKind := .secret, targetName := r.targetName, dataKey := some dk } : RefIR) = r := by
            rw [← htk]; exact hrMk
          simp [decodeKrmValueFrom, refKeySubKey, krmFieldsKeysOnly, KrmFields.get, decodeKrmKeyRefObj,
            hextraR, hnoSlash, hdkOk, hp, hobjG, hobjK, hobjN, hleaf, hrMk', bind, Except.bind]
        · have hextraR := checkExtraKrmFields_ok .strict (pfx ++ "." ++ r.key ++ ".valueFrom" ++ ".configMapKeyRef") ["key", "name"] hkeysR
          have hrMk' : ({ key := r.key, targetKind := .configmap, targetName := r.targetName, dataKey := some dk } : RefIR) = r := by
            rw [← htk]; exact hrMk
          simp [decodeKrmValueFrom, refKeySubKey, krmFieldsKeysOnly, KrmFields.get, decodeKrmKeyRefObj,
            hextraR, hnoSlash, hdkOk, hp, hobjG, hobjK, hobjN, hleaf, hrMk', bind, Except.bind]
      have hrkNotIn : r.key ∉ seen := hrk ▸ hxNotIn
      have hallowR : allowRefs = true := hallow r hrMem
      have hdecR' : decodeKrmEnvAux .strict pfx true (r.key :: seen) (rest.map Prod.snd) = .ok (ep, er, []) := by
        rw [← hallowR, hrk]; exact hdecR
      refine ⟨ep, r :: er, ?_, ?_, ?_⟩
      · simp [List.map_cons, hxEq, mkRefEnvKrm, decodeKrmEnvAux, KrmFields.get, hrkNotIn,
          hvr.1, hextraE, hvfDec, hallowR, hdecR', bind, Except.bind]
      · intro p'
        constructor
        · intro hp'
          obtain ⟨y, hy, hyEq, hyk⟩ := (hepIff p').mp hp'
          exact ⟨y, List.mem_cons_of_mem x hy, hyEq, hyk⟩
        · rintro ⟨y, hy, hyEq, hyk⟩
          rcases List.mem_cons.mp hy with rfl | hyt
          · rw [hxEq] at hyEq; simp [mkImmEnvKrm, mkRefEnvKrm] at hyEq
          · exact (hepIff p').mpr ⟨y, hyt, hyEq, hyk⟩
      · intro r'
        constructor
        · intro hr'
          rcases List.mem_cons.mp hr' with rfl | hrt
          · exact ⟨x, List.mem_cons_self, dk, hrdk, hxEq, hrk.symm⟩
          · obtain ⟨y, hy, dk', hdk', hyEq, hyk⟩ := (herIff r').mp hrt
            exact ⟨y, List.mem_cons_of_mem x hy, dk', hdk', hyEq, hyk⟩
        · rintro ⟨y, hy, dk', hdk', hyEq, hyk⟩
          rcases List.mem_cons.mp hy with rfl | hyt
          · rw [hxEq] at hyEq
            have hreq : r' = r := by
              rcases r with ⟨rk, rtk, rtn, rdk⟩
              rcases r' with ⟨rk', rtk', rtn', rdk'⟩
              unfold mkRefEnvKrm at hyEq
              dsimp only at hrdk hdk'
              subst hrdk; subst hdk'
              simp only [KrmValue.obj.injEq, KrmFields.cons.injEq, KrmValue.str.injEq, true_and] at hyEq
              obtain ⟨heqk, heqvf⟩ := hyEq
              have htkEq : rtk' = rtk := by
                cases rtk' <;> cases rtk <;> simp [refKeySubKey] at heqvf ⊢
              subst htkEq
              simp only [true_and, and_true] at heqvf
              obtain ⟨heqdk, heqtn⟩ := heqvf
              subst heqk; subst heqdk; subst heqtn; rfl
            subst hreq; exact List.mem_cons_self
          · exact List.mem_cons_of_mem _ ((herIff r').mpr ⟨y, hyt, dk', hdk', hyEq, hyk⟩)

theorem decodeKrmEnvFromAux_encoded (pfx : String) (rs : List RefIR) (envKeys : List String)
    (hrefOk : ∀ r ∈ rs, ValidRef envKeys r) :
    ∀ (seen : List String) (items : List (String × KrmValue)),
    (items.map Prod.fst).Nodup →
    (∀ x ∈ items, x.1 ∉ seen) →
    (∀ x ∈ items, ∃ r, r ∈ rs ∧ r.key = x.1 ∧ r.dataKey = none ∧ x.2 = mkEnvFromKrm r) →
    ∃ fr, decodeKrmEnvFromAux .strict pfx seen (items.map Prod.snd) = .ok (fr, []) ∧
      (∀ r, r ∈ fr ↔ ∃ x ∈ items, r.dataKey = none ∧ x.2 = mkEnvFromKrm r ∧ x.1 = r.key)
  | _, [], _, _, _ => ⟨[], rfl, by simp⟩
  | seen, x :: rest, hnd, hns, hmem => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    have hxNotIn : x.1 ∉ seen := hns x List.mem_cons_self
    have hrestNs : ∀ y ∈ rest, y.1 ∉ (x.1 :: seen) := by
      intro y hy hm
      rcases List.mem_cons.mp hm with heq | hms
      · exact hnd.1 (List.mem_map.mpr ⟨y, hy, heq⟩)
      · exact hns y (List.mem_cons_of_mem x hy) hms
    obtain ⟨fr, hdecR, hfrIff⟩ :=
      decodeKrmEnvFromAux_encoded pfx rs envKeys hrefOk (x.1 :: seen) rest hnd.2 hrestNs
        (fun y hy => hmem y (List.mem_cons_of_mem x hy))
    obtain ⟨r, hrMem, hrk, hrdk, hxEq⟩ := hmem x List.mem_cons_self
    have hvr := hrefOk r hrMem
    have hvrNone := hvr.2.2.2; rw [hrdk] at hvrNone
    obtain ⟨p, hp, hobj, hleaf⟩ := hvrNone
    have hobjG : p.obj.group = "core" := by rw [hobj]
    have hobjK : p.obj.kind = r.targetKind.qkind := by rw [hobj]
    have hobjN : p.obj.name = r.targetName := by rw [hobj]
    have hrMk : ({ key := r.key, targetKind := r.targetKind, targetName := r.targetName, dataKey := none } : RefIR) = r := by
      cases r; dsimp only at hrdk; subst hrdk; rfl
    have hstep : decodeKrmEnvFromAux .strict pfx seen (mkEnvFromKrm r :: rest.map Prod.snd) = .ok (r :: fr, []) := by
      have hkeysN : krmFieldsKeysOnly ["name"] (.cons "name" (.str r.targetName) .nil) = true := by simp [krmFieldsKeysOnly]
      have hrkNotIn : r.key ∉ seen := hrk ▸ hxNotIn
      have hdecR' : decodeKrmEnvFromAux .strict pfx (r.key :: seen) (rest.map Prod.snd) = .ok (fr, []) := hrk ▸ hdecR
      have hnoSlash : '/' ∉ r.targetName.toList := list_contains_eq_false_iff.mp hvr.2.2.1
      cases htk : r.targetKind <;> rw [htk] at hp hobjK
      · have hextra := checkExtraKrmFields_ok .strict (pfx ++ "." ++ r.key ++ ".secretRef") ["name"] hkeysN
        have hmk : mkEnvFromKrm r = .obj (.cons "prefix" (.str r.key) (.cons "secretRef" (.obj (.cons "name" (.str r.targetName) .nil)) .nil)) := by
          unfold mkEnvFromKrm; rw [htk]
        have hrMk' : ({ key := r.key, targetKind := .secret, targetName := r.targetName, dataKey := none } : RefIR) = r := by
          rw [← htk]; exact hrMk
        simp [hmk, decodeKrmEnvFromAux, krmFieldsKeysOnly, KrmFields.get, hvr.1, hrkNotIn,
          decodeKrmObjRef, hextra, hnoSlash, hp, hobjG, hobjK, hobjN, hleaf, hrMk', hdecR',
          bind, Except.bind]
      · have hextra := checkExtraKrmFields_ok .strict (pfx ++ "." ++ r.key ++ ".configMapRef") ["name"] hkeysN
        have hmk : mkEnvFromKrm r = .obj (.cons "configMapRef" (.obj (.cons "name" (.str r.targetName) .nil)) (.cons "prefix" (.str r.key) .nil)) := by
          unfold mkEnvFromKrm; rw [htk]
        have hrMk' : ({ key := r.key, targetKind := .configmap, targetName := r.targetName, dataKey := none } : RefIR) = r := by
          rw [← htk]; exact hrMk
        simp [hmk, decodeKrmEnvFromAux, krmFieldsKeysOnly, KrmFields.get, hvr.1, hrkNotIn,
          decodeKrmObjRef, hextra, hnoSlash, hp, hobjG, hobjK, hobjN, hleaf, hrMk', hdecR',
          bind, Except.bind]
    refine ⟨r :: fr, by rw [List.map_cons, hxEq]; exact hstep, ?_⟩
    intro r'
    constructor
    · intro hr'
      rcases List.mem_cons.mp hr' with rfl | hrt
      · exact ⟨x, List.mem_cons_self, hrdk, hxEq, hrk.symm⟩
      · obtain ⟨y, hy, hdk', hyEq, hyk⟩ := (hfrIff r').mp hrt
        exact ⟨y, List.mem_cons_of_mem x hy, hdk', hyEq, hyk⟩
    · rintro ⟨y, hy, hdk', hyEq, hyk⟩
      rcases List.mem_cons.mp hy with rfl | hyt
      · rw [hxEq] at hyEq
        have hreq : r' = r := by
          rcases r with ⟨rk, rtk, rtn, rdk⟩
          rcases r' with ⟨rk', rtk', rtn', rdk'⟩
          dsimp only at hrdk hdk'; subst hrdk; subst hdk'
          cases rtk' <;> cases rtk <;> simp [mkEnvFromKrm] at hyEq
          · obtain ⟨rfl, rfl⟩ := hyEq; rfl
          · obtain ⟨rfl, rfl⟩ := hyEq; rfl
        subst hreq; exact List.mem_cons_self
      · exact List.mem_cons_of_mem _ ((hfrIff r').mpr ⟨y, hyt, hdk', hyEq, hyk⟩)

theorem lookupKV_isSome_iff (k : String) : ∀ (xs : List (String × String)),
    (lookupKV k xs).isSome = true ↔ k ∈ xs.map Prod.fst
  | [] => by simp [lookupKV]
  | (a, b) :: rest => by
    unfold lookupKV
    by_cases h : a = k
    · subst h; simp
    · have hne : (a == k) = false := beq_false_of_ne h
      simp [hne, Ne.symm h, lookupKV_isSome_iff k rest]

theorem lookupKV_of_pairwise_mem {k v : String} : ∀ {xs : List (String × String)},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) →
    (k, v) ∈ xs → lookupKV k xs = some v
  | [], _, h => nomatch h
  | (a, b) :: rest, hpw, h => by
    simp only [List.pairwise_cons] at hpw
    rcases List.mem_cons.mp h with heq | htl
    · cases heq; simp [lookupKV]
    · have hne : (a == k) = false := beq_false_of_ne (strLt_ne (hpw.1 (k, v) htl))
      simp [lookupKV, hne, lookupKV_of_pairwise_mem hpw.2 htl]

theorem parseKrmContainersPass1_encode (cRefs : List RefIR) :
    ∀ {seen : List String} {cs : List ContainerSpecIR},
    (cs.map ContainerSpecIR.name).Nodup →
    (∀ c ∈ cs, ValidContainerSpec c ∧ c.name ∉ seen) →
    parseKrmContainersPass1 seen (cs.map (fun c => KrmValue.obj (encodeKrmContainer c cRefs))) =
      .ok (cs.map (fun c => (c.name, encodeKrmContainer c cRefs)))
  | _, [], _, _ => rfl
  | seen, c :: cs, hnd, hok => by
    simp only [List.map_cons, List.nodup_cons] at hnd
    obtain ⟨hvc, hns⟩ := hok c List.mem_cons_self
    have hrest : ∀ c' ∈ cs, ValidContainerSpec c' ∧ c'.name ∉ (c.name :: seen) := by
      intro c' hc'
      obtain ⟨hvc', hns'⟩ := hok c' (List.mem_cons_of_mem c hc')
      refine ⟨hvc', fun hm => ?_⟩
      rcases List.mem_cons.mp hm with heq | hms
      · exact hnd.1 (List.mem_map.mpr ⟨c', hc', heq⟩)
      · exact hns' hms
    have ih := parseKrmContainersPass1_encode cRefs hnd.2 hrest
    have hgn := encodeKrmContainer_get_name c cRefs
    simp [List.map_cons, parseKrmContainersPass1, hgn, hvc.nameOk, hns, ih, bind, Except.bind]

theorem decodeKrmContainer_encodeKrmContainer (cPath : String) (allowRefs : Bool)
    (t : ContainerSpecIR) (rs : List RefIR)
    (ht : ValidContainerSpec t)
    (hallow : ∀ r ∈ rs, allowRefs = true)
    (hr : ValidRefs (t.env.map Prod.fst) rs) :
    decodeKrmContainer .strict cPath t.name (encodeKrmContainer t rs) allowRefs [] =
      .ok (t, rs, []) := by
    have hcKeys : krmFieldsKeysOnly ["args", "command", "env", "envFrom", "image", "name", "volumeMounts", "workingDir"]
        (encodeKrmContainer t rs) = true := by
      unfold encodeKrmContainer; dsimp only
      cases t.args.isEmpty <;> cases t.command.isEmpty <;> cases (envEntriesForContainer t.env rs).isEmpty <;>
        cases (envFromEntriesForContainer rs).isEmpty <;>
        cases t.workingDir <;> simp [optKrm, krmFieldsKeysOnly]
    have hextraC := checkExtraKrmFields_ok .strict cPath _ hcKeys
    have hgImg : (encodeKrmContainer t rs).get "image" = some (.str t.image) := by
      unfold encodeKrmContainer; dsimp only
      rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide),
        optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
    have hgCmd : (encodeKrmContainer t rs).get "command" =
        if t.command.isEmpty then none else some (.arr (stringsToKrmArray t.command)) := by
      unfold encodeKrmContainer; dsimp only
      rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
      cases t.command.isEmpty with
      | false => rfl
      | true =>
        simp only [ite_true]
        rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
        simp only [KrmFields.get, (by decide : "image" ≠ "command"), (by decide : "name" ≠ "command"), ite_false]
        rw [optKrm_get, ite_neg' (by decide)]; rfl
    have hgArgs : (encodeKrmContainer t rs).get "args" =
        if t.args.isEmpty then none else some (.arr (stringsToKrmArray t.args)) := by
      unfold encodeKrmContainer; dsimp only
      rw [optKrm_get, ite_pos' rfl]
      cases t.args.isEmpty with
      | false => rfl
      | true =>
        simp only [ite_true]
        rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
        simp only [KrmFields.get, (by decide : "image" ≠ "args"), (by decide : "name" ≠ "args"), ite_false]
        rw [optKrm_get, ite_neg' (by decide)]; rfl
    have hgWd : (encodeKrmContainer t rs).get "workingDir" = t.workingDir.map KrmValue.str := by
      unfold encodeKrmContainer; dsimp only
      rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide),
        optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
      simp only [KrmFields.get, (by decide : "image" ≠ "workingDir"), (by decide : "name" ≠ "workingDir"), ite_false]
      rw [optKrm_get, ite_pos' rfl]
      cases t.workingDir <;> rfl
    have hgEnv : (encodeKrmContainer t rs).get "env" =
        if (envEntriesForContainer t.env rs).isEmpty then none
        else some (.arr (listToKrmArray (envEntriesForContainer t.env rs))) := by
      unfold encodeKrmContainer; dsimp only
      rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
      cases (envEntriesForContainer t.env rs).isEmpty with
      | false => rfl
      | true =>
        simp only [ite_true]
        rw [optKrm_get, ite_neg' (by decide)]
        simp only [KrmFields.get, (by decide : "image" ≠ "env"), (by decide : "name" ≠ "env"), ite_false]
        rw [optKrm_get, ite_neg' (by decide)]; rfl
    have hgEnvFrom : (encodeKrmContainer t rs).get "envFrom" =
        if (envFromEntriesForContainer rs).isEmpty then none
        else some (.arr (listToKrmArray (envFromEntriesForContainer rs))) := by
      unfold encodeKrmContainer; dsimp only
      rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide),
        optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
      cases (envFromEntriesForContainer rs).isEmpty with
      | false => rfl
      | true =>
        simp only [ite_true, KrmFields.get, (by decide : "image" ≠ "envFrom"), (by decide : "name" ≠ "envFrom"), ite_false]
        rw [optKrm_get, ite_neg' (by decide)]; rfl
    have hgVms : (encodeKrmContainer t rs).get "volumeMounts" = none := by
      unfold encodeKrmContainer; dsimp only
      rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide),
        optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]
      simp only [KrmFields.get, (by decide : "image" ≠ "volumeMounts"), (by decide : "name" ≠ "volumeMounts"), ite_false]
      rw [optKrm_get, ite_neg' (by decide)]; rfl
    have hcmdDec : decKrmOptStrList ((encodeKrmContainer t rs).get "command") = .ok t.command := by
      rw [hgCmd]; cases hc : t.command with
      | nil => rfl
      | cons _ _ =>
        simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, decKrmOptStrList,
          stringsToKrmArray, krmArrayToList_listToKrmArray]
        exact decodeKrmStringList_map_str _
    have hargsDec : decKrmOptStrList ((encodeKrmContainer t rs).get "args") = .ok t.args := by
      rw [hgArgs]; cases ha : t.args with
      | nil => rfl
      | cons _ _ =>
        simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, decKrmOptStrList,
          stringsToKrmArray, krmArrayToList_listToKrmArray]
        exact decodeKrmStringList_map_str _
    have hwdDec : decKrmOptNonEmptyStr ((encodeKrmContainer t rs).get "workingDir") = .ok t.workingDir := by
      rw [hgWd]; cases hw : t.workingDir with
      | none => rfl
      | some w => simp [decKrmOptNonEmptyStr, ht.wdOk w hw]
    have hvmDec : decKrmOptVolMounts .strict (cPath ++ ".volumeMounts")
        [] ((encodeKrmContainer t rs).get "volumeMounts") = .ok [] := by
      rw [hgVms]; rfl
    -- Env & envFrom decode
    let rawEnv := t.env.map (fun p => (p.1, mkImmEnvKrm p.1 p.2)) ++ rs.filterMap envRefEntry
    have hrawEnvNd : (rawEnv.map Prod.fst).Nodup := by
      have h1 : (t.env.map Prod.fst).Nodup := pairwise_strLt_nodup_key Prod.fst ht.envSorted
      have h2gen : ∀ (rs' : List RefIR), (rs'.map RefIR.key).Nodup → ((rs'.filterMap envRefEntry).map Prod.fst).Nodup := by
        intro rs' hrnd
        induction rs' with
        | nil => exact List.Pairwise.nil
        | cons r0 rt ihr =>
          simp only [List.map_cons, List.nodup_cons] at hrnd
          simp only [List.filterMap_cons, envRefEntry]
          cases hdk : r0.dataKey with
          | none => exact ihr hrnd.2
          | some dk =>
            simp only [List.map_cons, List.nodup_cons]
            refine ⟨?_, ihr hrnd.2⟩
            intro hm
            rcases List.mem_map.mp hm with ⟨p, hp, hpk⟩
            rcases List.mem_filterMap.mp hp with ⟨r1, hr1, hr1e⟩
            unfold envRefEntry at hr1e
            cases hdk1 : r1.dataKey with
            | none => rw [hdk1] at hr1e; cases hr1e
            | some dk1 =>
              rw [hdk1] at hr1e; cases hr1e
              exact hrnd.1 (List.mem_map.mpr ⟨r1, hr1, hpk⟩)
      have h2 := h2gen rs (pairwise_strLt_nodup_key RefIR.key hr.1)
      have hmap1 : (t.env.map (fun p => (p.1, mkImmEnvKrm p.1 p.2))).map Prod.fst = t.env.map Prod.fst := by
        simp [List.map_map, Function.comp]
      rw [List.map_append, hmap1, List.nodup_append]
      refine ⟨h1, h2, ?_⟩
      intro a ha b hb heq
      subst heq
      rcases List.mem_map.mp hb with ⟨p, hp, hpk⟩
      rcases List.mem_filterMap.mp hp with ⟨r1, hr1, hr1e⟩
      unfold envRefEntry at hr1e
      cases hdk1 : r1.dataKey with
      | none => rw [hdk1] at hr1e; cases hr1e
      | some dk1 =>
        rw [hdk1] at hr1e; cases hr1e
        have hvr := hr.2 r1 hr1
        have hvr' := hvr.2.2.2; rw [hdk1] at hvr'
        dsimp only at hpk; subst hpk
        exact hvr'.2.2 ha
    have hsortedEnvNd : ((sortKeyedKrm rawEnv).map Prod.fst).Nodup :=
      pairwise_strLt_nodup_key Prod.fst (sortKeyedKrm_pairwise hrawEnvNd)
    obtain ⟨ep, er, hdecEnvAux, hepIff, herIff⟩ :=
      decodeKrmEnvAux_encoded (cPath ++ ".env") allowRefs t.env rs hallow
        (fun p hp => ⟨ht.envKeysOk p hp, ht.envNoDollar p hp⟩) hr.2 [] (sortKeyedKrm rawEnv)
        hsortedEnvNd (fun _ _ => List.not_mem_nil) (fun x hx => by
          have hm := (mem_sortKeyedKrm rawEnv x).mp hx
          rcases List.mem_append.mp hm with h1 | h2
          · rcases List.mem_map.mp h1 with ⟨p, hp, rfl⟩
            exact Or.inl ⟨p.2, hp, rfl⟩
          · rcases List.mem_filterMap.mp h2 with ⟨r, hrM, hre⟩
            unfold envRefEntry at hre
            cases hdk : r.dataKey with
            | none => rw [hdk] at hre; cases hre
            | some dk => rw [hdk] at hre; cases hre; exact Or.inr ⟨r, dk, hrM, rfl, hdk, rfl⟩)
    have hdecEnv : decKrmOptEnv .strict (cPath ++ ".env") allowRefs ((encodeKrmContainer t rs).get "env") =
        .ok (ep, er, []) := by
      rw [hgEnv]
      unfold envEntriesForContainer; dsimp only
      change decKrmOptEnv .strict (cPath ++ ".env") allowRefs
        (if ((sortKeyedKrm rawEnv).map Prod.snd).isEmpty then none
         else some (KrmValue.arr (listToKrmArray ((sortKeyedKrm rawEnv).map Prod.snd)))) = .ok (ep, er, [])
      cases he : ((sortKeyedKrm rawEnv).map Prod.snd) with
      | nil =>
        rw [he] at hdecEnvAux; simp only [decodeKrmEnvAux, Except.ok.injEq, Prod.mk.injEq] at hdecEnvAux
        rcases hdecEnvAux with ⟨rfl, rfl, _⟩; rfl
      | cons _ _ =>
        simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, decKrmOptEnv, krmArrayToList_listToKrmArray]
        rw [← he]; exact hdecEnvAux
    -- envFrom decode
    let rawEF := rs.filterMap envFromEntry
    have hrawEFNd : (rawEF.map Prod.fst).Nodup := by
      have hgen : ∀ (rs' : List RefIR), (rs'.map RefIR.key).Nodup → ((rs'.filterMap envFromEntry).map Prod.fst).Nodup := by
        intro rs' hrnd
        induction rs' with
        | nil => exact List.Pairwise.nil
        | cons r0 rt ihr =>
          simp only [List.map_cons, List.nodup_cons] at hrnd
          simp only [List.filterMap_cons, envFromEntry]
          cases hdk : r0.dataKey with
          | some _ => exact ihr hrnd.2
          | none =>
            simp only [List.map_cons, List.nodup_cons]
            refine ⟨?_, ihr hrnd.2⟩
            intro hm
            rcases List.mem_map.mp hm with ⟨p, hp, hpk⟩
            rcases List.mem_filterMap.mp hp with ⟨r1, hr1, hr1e⟩
            unfold envFromEntry at hr1e
            cases hdk1 : r1.dataKey with
            | some _ => rw [hdk1] at hr1e; cases hr1e
            | none =>
              rw [hdk1] at hr1e; cases hr1e
              exact hrnd.1 (List.mem_map.mpr ⟨r1, hr1, hpk⟩)
      exact hgen rs (pairwise_strLt_nodup_key RefIR.key hr.1)
    have hsortedEFNd : ((sortKeyedKrm rawEF).map Prod.fst).Nodup :=
      pairwise_strLt_nodup_key Prod.fst (sortKeyedKrm_pairwise hrawEFNd)
    have hdisjEF : ∀ x ∈ sortKeyedKrm rawEF, x.1 ∉ er.map RefIR.key := by
      intro x hx hm
      have hxm := (mem_sortKeyedKrm rawEF x).mp hx
      rcases List.mem_filterMap.mp hxm with ⟨r1, hr1, hr1e⟩
      unfold envFromEntry at hr1e
      cases hdk1 : r1.dataKey with
      | some _ => rw [hdk1] at hr1e; cases hr1e
      | none =>
        rw [hdk1] at hr1e; cases hr1e
        rcases List.mem_map.mp hm with ⟨r2, hr2, hr2k⟩
        obtain ⟨y, hy, dk2, hdk2, hyEq, hyk⟩ := (herIff r2).mp hr2
        have hym := (mem_sortKeyedKrm rawEnv y).mp hy
        rcases List.mem_append.mp hym with h1 | h2
        · rcases List.mem_map.mp h1 with ⟨p, _, hpEq⟩
          rw [← hpEq] at hyEq; simp [mkImmEnvKrm, mkRefEnvKrm] at hyEq
        · rcases List.mem_filterMap.mp h2 with ⟨r3, hr3, hr3e⟩
          unfold envRefEntry at hr3e
          cases hdk3 : r3.dataKey with
          | none => rw [hdk3] at hr3e; cases hr3e
          | some dk3 =>
            rw [hdk3] at hr3e; cases hr3e
            have hr3k : r3.key = r1.key := hyk.trans hr2k
            have hr13gen : ∀ (rs' : List RefIR),
                rs'.Pairwise (fun a b => Nayutar.Netpol.strLt a.key b.key = true) →
                r1 ∈ rs' → r3 ∈ rs' → r1 = r3 := by
              intro rs' hpw' h1' h3'
              induction rs' with
              | nil => cases h1'
              | cons a as iha =>
                simp only [List.pairwise_cons] at hpw'
                rcases List.mem_cons.mp h1' with rfl | h1t <;> rcases List.mem_cons.mp h3' with rfl | h3t
                · rfl
                · exact absurd hr3k.symm (strLt_ne (hpw'.1 r3 h3t))
                · exact absurd hr3k (strLt_ne (hpw'.1 r1 h1t))
                · exact iha hpw'.2 h1t h3t
            have hr13 := hr13gen rs hr.1 hr1 hr3
            subst hr13; rw [hdk1] at hdk3; cases hdk3
    obtain ⟨fr, hdecEFAux, hfrIff⟩ :=
      decodeKrmEnvFromAux_encoded (cPath ++ ".envFrom") rs (t.env.map Prod.fst) hr.2
        (er.map RefIR.key) (sortKeyedKrm rawEF) hsortedEFNd hdisjEF (fun x hx => by
          have hm := (mem_sortKeyedKrm rawEF x).mp hx
          rcases List.mem_filterMap.mp hm with ⟨r, hrM, hre⟩
          unfold envFromEntry at hre
          cases hdk : r.dataKey with
          | some _ => rw [hdk] at hre; cases hre
          | none => rw [hdk] at hre; cases hre; exact ⟨r, hrM, rfl, hdk, rfl⟩)
    have hdecEF : decKrmOptEnvFrom .strict (cPath ++ ".envFrom") allowRefs (er.map RefIR.key)
        ((encodeKrmContainer t rs).get "envFrom") = .ok (fr, []) := by
      rw [hgEnvFrom]
      unfold envFromEntriesForContainer
      change decKrmOptEnvFrom .strict (cPath ++ ".envFrom") allowRefs (er.map RefIR.key)
        (if ((sortKeyedKrm rawEF).map Prod.snd).isEmpty then none
         else some (KrmValue.arr (listToKrmArray ((sortKeyedKrm rawEF).map Prod.snd)))) = .ok (fr, [])
      cases he : ((sortKeyedKrm rawEF).map Prod.snd) with
      | nil =>
        rw [he] at hdecEFAux; simp only [decodeKrmEnvFromAux, Except.ok.injEq, Prod.mk.injEq] at hdecEFAux
        rcases hdecEFAux with ⟨rfl, _⟩; rfl
      | cons v0 vt =>
        have hallowT : allowRefs = true := by
          have hv0 : v0 ∈ (sortKeyedKrm rawEF).map Prod.snd := by rw [he]; exact List.mem_cons_self
          rcases List.mem_map.mp hv0 with ⟨x, hx, _⟩
          have hxm := (mem_sortKeyedKrm rawEF x).mp hx
          rcases List.mem_filterMap.mp hxm with ⟨r, hrM, _⟩
          exact hallow r hrM
        simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, decKrmOptEnvFrom, krmArrayToList_listToKrmArray,
          hallowT, ite_true, bind, Except.bind]
        rw [← he, hdecEFAux]
    -- Prove sortKV ep = t.env and sortRefs (er ++ fr) = rs!
    have hepEq : sortKV ep = t.env := by
      have hepNd : (ep.map Prod.fst).Nodup := by
        -- Prove directly from hsortedEnvNd via decodeKrmEnvAux_encoded!
        have hsub : ∀ p ∈ ep, p ∈ t.env := by
          intro p hp
          obtain ⟨x, hx, hxEq, hxk⟩ := (hepIff p).mp hp
          have hm := (mem_sortKeyedKrm rawEnv x).mp hx
          rcases List.mem_append.mp hm with h1 | h2
          · rcases List.mem_map.mp h1 with ⟨q, hq, rfl⟩
            simp [mkImmEnvKrm] at hxEq
            rcases hxEq with ⟨h1', h2'⟩; cases p; dsimp only at h1' h2'; subst h1'; subst h2'; exact hq
          · rcases List.mem_filterMap.mp h2 with ⟨r, _, hre⟩
            unfold envRefEntry at hre
            cases hdk : r.dataKey with
            | none => rw [hdk] at hre; cases hre
            | some dk => rw [hdk] at hre; cases hre; simp [mkImmEnvKrm, mkRefEnvKrm] at hxEq
        -- Check nodup from decodeKrmEnvAux maintaining seen!
        have hndAux : ∀ {s : List String} {xs : List KrmValue} {ep' : List (String × String)} {er' : List RefIR} {d' : List String},
            decodeKrmEnvAux .strict (cPath ++ ".env") allowRefs s xs = .ok (ep', er', d') →
            (ep'.map Prod.fst).Nodup ∧ (∀ p ∈ ep', p.1 ∉ s) := by
          intro s xs ep' er' d' h
          induction xs generalizing s ep' er' d' with
          | nil =>
            simp only [decodeKrmEnvAux, Except.ok.injEq, Prod.mk.injEq] at h
            rcases h with ⟨rfl, _, _⟩; exact ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
          | cons v vt ih =>
            cases v with
            | obj eObj =>
              simp only [decodeKrmEnvAux, bind, Except.bind] at h
              cases hnm : eObj.get "name" with
              | none => rw [hnm] at h; cases h
              | some v__23 =>
                cases v__23 with
                | str n =>
                  rw [hnm] at h; dsimp only at h
                  split at h
                  · cases h
                  · rename_i hnotC
                    have hnotC' : n ∉ s := list_contains_eq_false_iff.mp (by simpa using hnotC)
                    cases hv1 : eObj.get "value" <;> cases hv2 : eObj.get "valueFrom" <;> rw [hv1, hv2] at h
                    · dsimp only at h
                      split at h
                      · cases h
                      · split at h
                        · cases h
                        · cases he0 : checkExtraKrmFields .strict _ _ eObj with
                          | error _ => rw [he0] at h; cases h
                          | ok _ =>
                            rw [he0] at h; dsimp only at h
                            cases htl : decodeKrmEnvAux .strict _ allowRefs (n :: s) vt with
                            | error _ => rw [htl] at h; cases h
                            | ok tr =>
                              rw [htl] at h; rcases tr with ⟨ept, ert, dt⟩
                              simp only [Except.ok.injEq, Prod.mk.injEq] at h
                              rcases h with ⟨rfl, _, _⟩
                              obtain ⟨ihnd, ihns⟩ := ih htl
                              refine ⟨List.nodup_cons.mpr ⟨fun hm => ?_, ihnd⟩, fun p hp => ?_⟩
                              · rcases List.mem_map.mp hm with ⟨q, hq, hqk⟩
                                exact ihns q hq (hqk ▸ List.mem_cons_self)
                              · rcases List.mem_cons.mp hp with rfl | hpt
                                · exact hnotC'
                                · exact fun hm => ihns p hpt (List.mem_cons_of_mem n hm)
                    · rename_i vf
                      cases vf with
                      | obj vfObj =>
                        dsimp only at h
                        split at h
                        · cases h
                        · cases he0 : checkExtraKrmFields .strict _ _ eObj with
                          | error _ => rw [he0] at h; cases h
                          | ok _ =>
                            rw [he0] at h; dsimp only at h
                            split at h
                            · cases hmv : validateKrmMultiValueFrom .strict (cPath ++ ".env" ++ "." ++ n ++ ".valueFrom") vfObj with
                              | error _ => rw [hmv] at h; cases h
                              | ok _ => rw [hmv] at h; dsimp only at h; cases h
                            · cases hvf : decodeKrmValueFrom .strict _ n vfObj with
                              | error _ => rw [hvf] at h; cases h
                              | ok _ =>
                                rw [hvf] at h; dsimp only at h
                                cases htl : decodeKrmEnvAux .strict _ allowRefs (n :: s) vt with
                                | error _ => rw [htl] at h; cases h
                                | ok tr =>
                                  rw [htl] at h; rcases tr with ⟨ept, ert, dt⟩
                                  simp only [Except.ok.injEq, Prod.mk.injEq] at h
                                  rcases h with ⟨rfl, _, _⟩
                                  obtain ⟨ihnd, ihns⟩ := ih htl
                                  exact ⟨ihnd, fun p hp hm => ihns p hp (List.mem_cons_of_mem n hm)⟩
                      | _ => dsimp only at h; cases h
                    · rename_i v0
                      dsimp only at h
                      split at h
                      · cases h
                      · cases v0 with
                        | str sv =>
                          dsimp only at h
                          split at h
                          · cases h
                          · cases he0 : checkExtraKrmFields .strict _ _ eObj with
                            | error _ => rw [he0] at h; cases h
                            | ok _ =>
                              rw [he0] at h; dsimp only at h
                              cases htl : decodeKrmEnvAux .strict _ allowRefs (n :: s) vt with
                              | error _ => rw [htl] at h; cases h
                              | ok tr =>
                                rw [htl] at h; rcases tr with ⟨ept, ert, dt⟩
                                simp only [Except.ok.injEq, Prod.mk.injEq] at h
                                rcases h with ⟨rfl, _, _⟩
                                obtain ⟨ihnd, ihns⟩ := ih htl
                                refine ⟨List.nodup_cons.mpr ⟨fun hm => ?_, ihnd⟩, fun p hp => ?_⟩
                                · rcases List.mem_map.mp hm with ⟨q, hq, hqk⟩
                                  exact ihns q hq (hqk ▸ List.mem_cons_self)
                                · rcases List.mem_cons.mp hp with rfl | hpt
                                  · exact hnotC'
                                  · exact fun hm => ihns p hpt (List.mem_cons_of_mem n hm)
                        | _ => dsimp only at h; cases h
                    · dsimp only at h; cases h
                | _ => rw [hnm] at h; cases h
            | _ => simp [decodeKrmEnvAux] at h
        exact (hndAux hdecEnvAux).1
      apply pairwise_strLt_unique Prod.fst (sortKV ep) t.env (sortKV_pairwise hepNd) ht.envSorted
      intro p
      rw [mem_sortKV, hepIff]
      constructor
      · rintro ⟨x, hx, hxEq, _⟩
        have hm := (mem_sortKeyedKrm rawEnv x).mp hx
        rcases List.mem_append.mp hm with h1 | h2
        · rcases List.mem_map.mp h1 with ⟨q, hq, rfl⟩
          simp [mkImmEnvKrm] at hxEq
          rcases hxEq with ⟨h1', h2'⟩; cases p; dsimp only at h1' h2'; subst h1'; subst h2'; exact hq
        · rcases List.mem_filterMap.mp h2 with ⟨r, _, hre⟩
          unfold envRefEntry at hre
          cases hdk : r.dataKey with
          | none => rw [hdk] at hre; cases hre
          | some dk => rw [hdk] at hre; cases hre; simp [mkImmEnvKrm, mkRefEnvKrm] at hxEq
      · intro hp
        exact ⟨(p.1, mkImmEnvKrm p.1 p.2),
          (mem_sortKeyedKrm rawEnv _).mpr (List.mem_append_left _ (List.mem_map.mpr ⟨p, hp, rfl⟩)), rfl, rfl⟩
    have hrefsEq : sortRefs (er ++ fr) = rs := by
      have herNd : (er.map RefIR.key).Nodup := by
        have hndAux : ∀ {s : List String} {xs : List KrmValue} {ep' : List (String × String)} {er' : List RefIR} {d' : List String},
            decodeKrmEnvAux .strict (cPath ++ ".env") allowRefs s xs = .ok (ep', er', d') →
            (er'.map RefIR.key).Nodup ∧ (∀ r ∈ er', r.key ∉ s) := by
          intro s xs ep' er' d' h
          induction xs generalizing s ep' er' d' with
          | nil =>
            simp only [decodeKrmEnvAux, Except.ok.injEq, Prod.mk.injEq] at h
            rcases h with ⟨_, rfl, _⟩; exact ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
          | cons v vt ih =>
            cases v with
            | obj eObj =>
              simp only [decodeKrmEnvAux, bind, Except.bind] at h
              cases hnm : eObj.get "name" with
              | none => rw [hnm] at h; cases h
              | some v__22 =>
                cases v__22 with
                | str n =>
                  rw [hnm] at h; dsimp only at h
                  split at h
                  · cases h
                  · rename_i hnotC
                    have hnotC' : n ∉ s := list_contains_eq_false_iff.mp (by simpa using hnotC)
                    cases hv1 : eObj.get "value" <;> cases hv2 : eObj.get "valueFrom" <;> rw [hv1, hv2] at h
                    · dsimp only at h
                      split at h
                      · cases h
                      · split at h
                        · cases h
                        · cases he0 : checkExtraKrmFields .strict _ _ eObj with
                          | error _ => rw [he0] at h; cases h
                          | ok _ =>
                            rw [he0] at h; dsimp only at h
                            cases htl : decodeKrmEnvAux .strict _ allowRefs (n :: s) vt with
                            | error _ => rw [htl] at h; cases h
                            | ok tr =>
                              rw [htl] at h; rcases tr with ⟨ept, ert, dt⟩
                              simp only [Except.ok.injEq, Prod.mk.injEq] at h
                              rcases h with ⟨_, rfl, _⟩
                              obtain ⟨ihnd, ihns⟩ := ih htl
                              exact ⟨ihnd, fun r hr hm => ihns r hr (List.mem_cons_of_mem n hm)⟩
                    · rename_i vf
                      cases vf with
                      | obj vfObj =>
                        dsimp only at h
                        split at h
                        · cases h
                        · cases he0 : checkExtraKrmFields .strict _ _ eObj with
                          | error _ => rw [he0] at h; cases h
                          | ok _ =>
                            rw [he0] at h; dsimp only at h
                            split at h
                            · cases hmv : validateKrmMultiValueFrom .strict (cPath ++ ".env" ++ "." ++ n ++ ".valueFrom") vfObj with
                              | error _ => rw [hmv] at h; cases h
                              | ok _ => rw [hmv] at h; dsimp only at h; cases h
                            · cases hvf : decodeKrmValueFrom .strict _ n vfObj with
                              | error _ => rw [hvf] at h; cases h
                              | ok pair =>
                                rw [hvf] at h; rcases pair with ⟨r0, _⟩
                                have hr0k : r0.key = n := by
                                  have hkeyRefK : ∀ (path : String) (tk : RefTargetKind) (ro : KrmFields) (r1 : RefIR) (d1 : List String),
                                      decodeKrmKeyRefObj .strict path n tk ro = .ok (r1, d1) → r1.key = n := by
                                    intro path tk ro r1 d1 ho
                                    unfold decodeKrmKeyRefObj at ho
                                    split at ho; · cases ho
                                    simp only [bind, Except.bind] at ho
                                    cases hc : checkExtraKrmFields .strict path ["key", "name"] ro with
                                    | error _ => rw [hc] at ho; cases ho
                                    | ok _ =>
                                      rw [hc] at ho; dsimp only at ho
                                      cases g1 : ro.get "name" with
                                      | none => rw [g1] at ho; cases ho
                                      | some v1 =>
                                        cases v1 with
                                        | str nn =>
                                          cases g2 : ro.get "key" with
                                          | none => rw [g1, g2] at ho; cases ho
                                          | some v2 =>
                                            cases v2 with
                                            | str kk =>
                                              rw [g1, g2] at ho; dsimp only at ho
                                              repeat (split at ho <;> try (cases ho; done))
                                              cases ho; rfl
                                            | _ => rw [g1, g2] at ho; cases ho
                                        | _ => rw [g1] at ho; cases ho
                                  unfold decodeKrmValueFrom at hvf
                                  split at hvf
                                  · cases hvf
                                  · cases h1 : vfObj.get "secretKeyRef" with
                                    | none =>
                                      cases h2 : vfObj.get "configMapKeyRef" with
                                      | none => rw [h1, h2] at hvf; cases hvf
                                      | some o2 =>
                                        rw [h1, h2] at hvf
                                        cases o2 with
                                        | obj ro => exact hkeyRefK _ .configmap ro r0 _ hvf
                                        | _ => cases hvf
                                    | some o1 =>
                                      cases h2 : vfObj.get "configMapKeyRef" with
                                      | none =>
                                        rw [h1, h2] at hvf
                                        cases o1 with
                                        | obj ro => exact hkeyRefK _ .secret ro r0 _ hvf
                                        | _ => cases hvf
                                      | some _ => rw [h1, h2] at hvf; cases o1 <;> (dsimp only at hvf; cases hvf)
                                dsimp only at h
                                cases htl : decodeKrmEnvAux .strict _ allowRefs (n :: s) vt with
                                | error _ => rw [htl] at h; cases h
                                | ok tr =>
                                  rw [htl] at h; rcases tr with ⟨ept, ert, dt⟩
                                  simp only [Except.ok.injEq, Prod.mk.injEq] at h
                                  rcases h with ⟨_, rfl, _⟩
                                  obtain ⟨ihnd, ihns⟩ := ih htl
                                  refine ⟨List.nodup_cons.mpr ⟨fun hm => ?_, ihnd⟩, fun r hr => ?_⟩
                                  · rcases List.mem_map.mp hm with ⟨q, hq, hqk⟩
                                    exact ihns q hq (hqk.trans hr0k ▸ List.mem_cons_self)
                                  · rcases List.mem_cons.mp hr with rfl | hrt
                                    · rw [hr0k]; exact hnotC'
                                    · exact fun hm => ihns r hrt (List.mem_cons_of_mem n hm)
                      | _ => dsimp only at h; cases h
                    · rename_i v0
                      dsimp only at h
                      split at h
                      · cases h
                      · cases v0 with
                        | str sv =>
                          dsimp only at h; split at h
                          · cases h
                          · cases he0 : checkExtraKrmFields .strict _ _ eObj with
                            | error _ => rw [he0] at h; cases h
                            | ok _ =>
                              rw [he0] at h; dsimp only at h
                              cases htl : decodeKrmEnvAux .strict _ allowRefs (n :: s) vt with
                              | error _ => rw [htl] at h; cases h
                              | ok tr =>
                                rw [htl] at h; rcases tr with ⟨ept, ert, dt⟩
                                simp only [Except.ok.injEq, Prod.mk.injEq] at h
                                rcases h with ⟨_, rfl, _⟩
                                obtain ⟨ihnd, ihns⟩ := ih htl
                                exact ⟨ihnd, fun r hr hm => ihns r hr (List.mem_cons_of_mem n hm)⟩
                        | _ => dsimp only at h; cases h
                    · dsimp only at h; cases h
                | _ => rw [hnm] at h; cases h
            | _ => simp [decodeKrmEnvAux] at h
        exact (hndAux hdecEnvAux).1
      have hfrNd : (fr.map RefIR.key).Nodup ∧ (∀ r ∈ fr, r.key ∉ er.map RefIR.key) := by
        have hndAux : ∀ {s : List String} {xs : List KrmValue} {fr' : List RefIR} {d' : List String},
            decodeKrmEnvFromAux .strict (cPath ++ ".envFrom") s xs = .ok (fr', d') →
            (fr'.map RefIR.key).Nodup ∧ (∀ r ∈ fr', r.key ∉ s) := by
          intro s xs fr' d' h
          induction xs generalizing s fr' d' with
          | nil =>
            simp only [decodeKrmEnvFromAux, Except.ok.injEq, Prod.mk.injEq] at h
            rcases h with ⟨rfl, _⟩; exact ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
          | cons v vt ih =>
            cases v with
            | obj eObj =>
              simp only [decodeKrmEnvFromAux] at h
              split at h
              · cases h
              · simp only [bind, Except.bind] at h
                cases hpfx : eObj.get "prefix" with
                | none => rw [hpfx] at h; cases h
                | some v__21 =>
                  cases v__21 with
                  | str pk =>
                    rw [hpfx] at h; dsimp only at h
                    split at h
                    · split at h
                      · cases h
                      · rename_i hnotC
                        have hnotC' : pk ∉ s := list_contains_eq_false_iff.mp (by simpa using hnotC)
                        have hobjK : ∀ (path : String) (tk : RefTargetKind) (ro : KrmFields) (r0 : RefIR) (d0 : List String),
                            decodeKrmObjRef .strict path pk tk ro = .ok (r0, d0) → r0.key = pk := by
                          intro path tk ro r0 d0 ho
                          unfold decodeKrmObjRef at ho
                          split at ho; · cases ho
                          simp only [bind, Except.bind] at ho
                          cases hc : checkExtraKrmFields .strict path ["name"] ro with
                          | error _ => rw [hc] at ho; cases ho
                          | ok _ =>
                            rw [hc] at ho; dsimp only at ho
                            cases gn : ro.get "name" with
                            | none => rw [gn] at ho; cases ho
                            | some v__20 =>
                              cases v__20 with
                              | str nn =>
                                rw [gn] at ho; dsimp only at ho
                                repeat (split at ho <;> try (cases ho; done))
                                cases ho; rfl
                              | _ => rw [gn] at ho; cases ho
                        cases g1 : eObj.get "secretRef" with
                        | none =>
                          cases g2 : eObj.get "configMapRef" with
                          | none => rw [g1, g2] at h; cases h
                          | some o2 =>
                            rw [g1, g2] at h
                            cases o2 with
                            | obj refObj =>
                              dsimp only at h
                              cases ho : decodeKrmObjRef .strict (cPath ++ ".envFrom" ++ "." ++ pk ++ ".configMapRef") pk .configmap refObj with
                              | error _ => rw [ho] at h; cases h
                              | ok pr =>
                                rw [ho] at h; rcases pr with ⟨r0, _⟩; dsimp only at h
                                cases htl : decodeKrmEnvFromAux .strict _ (pk :: s) vt with
                                | error _ => rw [htl] at h; cases h
                                | ok tr =>
                                  rw [htl] at h; rcases tr with ⟨frt, _⟩
                                  simp only [Except.ok.injEq, Prod.mk.injEq] at h; rcases h with ⟨rfl, _⟩
                                  obtain ⟨ihnd, ihns⟩ := ih htl
                                  have hk0 := hobjK _ .configmap refObj r0 _ ho
                                  refine ⟨List.nodup_cons.mpr ⟨fun hm => ?_, ihnd⟩, fun r hr => ?_⟩
                                  · rcases List.mem_map.mp hm with ⟨q, hq, hqk⟩
                                    exact ihns q hq (hqk.trans hk0 ▸ List.mem_cons_self)
                                  · rcases List.mem_cons.mp hr with rfl | hrt
                                    · rw [hk0]; exact hnotC'
                                    · exact fun hm => ihns r hrt (List.mem_cons_of_mem pk hm)
                            | _ => cases h
                        | some o1 =>
                          cases g2 : eObj.get "configMapRef" with
                          | some _ => rw [g1, g2] at h; cases o1 <;> (dsimp only at h; cases h)
                          | none =>
                            rw [g1, g2] at h
                            cases o1 with
                            | obj refObj =>
                              dsimp only at h
                              cases ho : decodeKrmObjRef .strict (cPath ++ ".envFrom" ++ "." ++ pk ++ ".secretRef") pk .secret refObj with
                              | error _ => rw [ho] at h; cases h
                              | ok pr =>
                                rw [ho] at h; rcases pr with ⟨r0, _⟩; dsimp only at h
                                cases htl : decodeKrmEnvFromAux .strict _ (pk :: s) vt with
                                | error _ => rw [htl] at h; cases h
                                | ok tr =>
                                  rw [htl] at h; rcases tr with ⟨frt, _⟩
                                  simp only [Except.ok.injEq, Prod.mk.injEq] at h; rcases h with ⟨rfl, _⟩
                                  obtain ⟨ihnd, ihns⟩ := ih htl
                                  have hk0 := hobjK _ .secret refObj r0 _ ho
                                  refine ⟨List.nodup_cons.mpr ⟨fun hm => ?_, ihnd⟩, fun r hr => ?_⟩
                                  · rcases List.mem_map.mp hm with ⟨q, hq, hqk⟩
                                    exact ihns q hq (hqk.trans hk0 ▸ List.mem_cons_self)
                                  · rcases List.mem_cons.mp hr with rfl | hrt
                                    · rw [hk0]; exact hnotC'
                                    · exact fun hm => ihns r hrt (List.mem_cons_of_mem pk hm)
                            | _ => cases h
                    · cases h
                  | _ => rw [hpfx] at h; cases h
            | _ => simp [decodeKrmEnvFromAux] at h
        exact hndAux hdecEFAux
      have happNd : ((er ++ fr).map RefIR.key).Nodup := by
        rw [List.map_append, List.nodup_append]
        refine ⟨herNd, hfrNd.1, fun a ha b hb heq => ?_⟩
        subst heq
        rcases List.mem_map.mp hb with ⟨r, hrM, rfl⟩
        exact hfrNd.2 r hrM ha
      apply pairwise_strLt_unique RefIR.key (sortRefs (er ++ fr)) rs (sortRefs_pairwise happNd) hr.1
      intro r
      rw [mem_sortRefs, List.mem_append, herIff, hfrIff]
      constructor
      · rintro (⟨x, hx, dk, hdk, hxEq, _⟩ | ⟨x, hx, hdk, hxEq, _⟩)
        · have hm := (mem_sortKeyedKrm rawEnv x).mp hx
          rcases List.mem_append.mp hm with h1 | h2
          · rcases List.mem_map.mp h1 with ⟨_, _, hpEq⟩
            rw [← hpEq] at hxEq; simp [mkImmEnvKrm, mkRefEnvKrm] at hxEq
          · rcases List.mem_filterMap.mp h2 with ⟨r0, hr0, hr0e⟩
            unfold envRefEntry at hr0e
            cases hdk0 : r0.dataKey with
            | none => rw [hdk0] at hr0e; cases hr0e
            | some dk0 =>
              rw [hdk0] at hr0e; cases hr0e
              have heq : r = r0 := by
                rcases r with ⟨rk, rtk, rtn, rdk⟩
                rcases r0 with ⟨rk0, rtk0, rtn0, rdk0⟩
                dsimp only at hdk hdk0; subst hdk; subst hdk0
                unfold mkRefEnvKrm at hxEq
                simp only [KrmValue.obj.injEq, KrmFields.cons.injEq, KrmValue.str.injEq, true_and] at hxEq
                obtain ⟨heqk, heqvf⟩ := hxEq
                have htk : rtk = rtk0 := by cases rtk <;> cases rtk0 <;> simp [refKeySubKey] at heqvf ⊢
                subst htk
                simp only [true_and, and_true] at heqvf
                obtain ⟨rfl, rfl⟩ := heqvf; subst heqk; rfl
              subst heq; exact hr0
        · have hm := (mem_sortKeyedKrm rawEF x).mp hx
          rcases List.mem_filterMap.mp hm with ⟨r0, hr0, hr0e⟩
          unfold envFromEntry at hr0e
          cases hdk0 : r0.dataKey with
          | some _ => rw [hdk0] at hr0e; cases hr0e
          | none =>
            rw [hdk0] at hr0e; cases hr0e
            have heq : r = r0 := by
              rcases r with ⟨rk, rtk, rtn, rdk⟩
              rcases r0 with ⟨rk0, rtk0, rtn0, rdk0⟩
              dsimp only at hdk hdk0; subst hdk; subst hdk0
              cases rtk <;> cases rtk0 <;> simp [mkEnvFromKrm] at hxEq
              · obtain ⟨rfl, rfl⟩ := hxEq; rfl
              · obtain ⟨rfl, rfl⟩ := hxEq; rfl
            subst heq; exact hr0
      · intro hrM
        cases hdk : r.dataKey with
        | some dk =>
          left
          refine ⟨(r.key, mkRefEnvKrm r dk), (mem_sortKeyedKrm rawEnv _).mpr
            (List.mem_append_right _ (List.mem_filterMap.mpr ⟨r, hrM, by simp [envRefEntry, hdk]⟩)), dk, rfl, rfl, rfl⟩
        | none =>
          right
          refine ⟨(r.key, mkEnvFromKrm r), (mem_sortKeyedKrm rawEF _).mpr
            (List.mem_filterMap.mpr ⟨r, hrM, by simp [envFromEntry, hdk]⟩), rfl, rfl, rfl⟩
    unfold decodeKrmContainer
    simp [hextraC, hgImg, ht.imageNe, hcmdDec, hargsDec, hwdDec,
      hdecEnv, hdecEF, hvmDec, hepEq, hrefsEq,
      bind, Except.bind]

theorem decodeKrmContainersLoop_multi (pfx : String) :
    ∀ (idx : Nat) (cs : List ContainerSpecIR),
    (∀ c ∈ cs, ValidContainerSpec c) →
    decodeKrmContainersLoop .strict pfx false [] idx
        (cs.map (fun c => (c.name, encodeKrmContainer c []))) = .ok (cs, [], [])
  | _, [], _ => rfl
  | idx, c :: cs, hok => by
    have hvc := hok c List.mem_cons_self
    have hcDec := decodeKrmContainer_encodeKrmContainer
      (pfx ++ ".containers[" ++ natToDecStr idx ++ "]") false c []
      hvc (fun _ hm => nomatch hm) ⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩
    have htl := decodeKrmContainersLoop_multi pfx (idx + 1) cs
      (fun c' hc' => hok c' (List.mem_cons_of_mem c hc'))
    simp [List.map_cons, decodeKrmContainersLoop, hcDec, htl, bind, Except.bind]

theorem decodeKrmPodSpec_encodeKrmPodSpec (pfx : String) (allowNode reqAlways : Bool)
    (t : UnitTemplateIR) (rs : List RefIR) (pl : Option PlacementIR)
    (ht : ValidUnitTemplate t) (hr : ValidRefs (templateEnvKeys t.containers) rs)
    (hrefsEmpty : t.containers.length > 1 → rs = [])
    (hreq : reqAlways = true → t.restart = "always")
    (hpl : allowNode = false → pl = none)
    (hplOk : ∀ p, pl = some p → Nayutar.Netpol.isValidTenantName p.node = true ∧ p.epoch = 1) :
    decodeKrmPodSpec .strict pfx allowNode reqAlways (encodeKrmPodSpec t rs pl) = .ok (t, rs, pl, []) := by
  let cRefs := if t.containers.length == 1 then rs else []
  let cVals := t.containers.map (fun c => KrmValue.obj (encodeKrmContainer c cRefs))
  let rcOpt : Option KrmValue :=
    if t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass then
      some (.str t.runtimeClass)
    else none
  have hgGr : (encodeKrmPodSpec t rs pl).get "terminationGracePeriodSeconds" = some (.int (t.stopGraceMs / 1000)) := by
    unfold encodeKrmPodSpec; dsimp only
    simp only [KrmFields.get, (by decide : "containers" ≠ "terminationGracePeriodSeconds"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "terminationGracePeriodSeconds"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
  have hgRc : (encodeKrmPodSpec t rs pl).get "runtimeClassName" = rcOpt := by
    unfold encodeKrmPodSpec; dsimp only
    simp only [KrmFields.get, (by decide : "containers" ≠ "runtimeClassName"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "runtimeClassName"), ite_false]
    rw [optKrm_get, ite_pos' rfl]
    dsimp only [rcOpt]
    cases (t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass) with
    | true => rfl
    | false =>
      simp only [Bool.false_eq_true, ite_false, KrmFields.get,
        (by decide : "terminationGracePeriodSeconds" ≠ "runtimeClassName"), ite_false]
  have hgInit : (encodeKrmPodSpec t rs pl).get "initContainers" = none := by
    unfold encodeKrmPodSpec; dsimp only
    simp only [KrmFields.get, (by decide : "containers" ≠ "initContainers"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "initContainers"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "terminationGracePeriodSeconds" ≠ "initContainers"), ite_false]
  have hgEph : (encodeKrmPodSpec t rs pl).get "ephemeralContainers" = none := by
    unfold encodeKrmPodSpec; dsimp only
    simp only [KrmFields.get, (by decide : "containers" ≠ "ephemeralContainers"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "ephemeralContainers"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "terminationGracePeriodSeconds" ≠ "ephemeralContainers"), ite_false]
  have hgCont : (encodeKrmPodSpec t rs pl).get "containers" = some (.arr (listToKrmArray cVals)) := by
    simp [encodeKrmPodSpec, KrmFields.get, cVals, cRefs]
  have hgVols : (encodeKrmPodSpec t rs pl).get "volumes" = none := by
    unfold encodeKrmPodSpec; dsimp only
    simp only [KrmFields.get, (by decide : "containers" ≠ "volumes"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "volumes"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]
    simp only [KrmFields.get, (by decide : "terminationGracePeriodSeconds" ≠ "volumes"), ite_false]
  have hgRst : (encodeKrmPodSpec t rs pl).get "restartPolicy" = some (.str (encodeRestartPolicy t.restart)) := by
    unfold encodeKrmPodSpec; dsimp only
    simp only [KrmFields.get, (by decide : "containers" ≠ "restartPolicy"), ite_false]
    rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
  have hgNode : (encodeKrmPodSpec t rs pl).get "nodeName" = pl.map (fun p => .str p.node) := by
    unfold encodeKrmPodSpec; dsimp only
    simp only [KrmFields.get, (by decide : "containers" ≠ "nodeName"), ite_false]
    rw [optKrm_get, ite_pos' rfl]
    cases pl with
    | some _ => rfl
    | none =>
      simp only [KrmFields.get, (by decide : "restartPolicy" ≠ "nodeName"), ite_false]
      rw [optKrm_get, ite_neg' (by decide)]
      simp only [KrmFields.get, (by decide : "terminationGracePeriodSeconds" ≠ "nodeName"), ite_false]; rfl
  have hgrDec : decKrmStopGrace ((encodeKrmPodSpec t rs pl).get "terminationGracePeriodSeconds") = .ok t.stopGraceMs := by
    rw [hgGr]
    obtain ⟨hlo, hhi, hmod⟩ := ht.graceOk
    have hms : maxStopGraceMs = 3600000 := rfl
    have hss : maxStopGraceS = 3600 := rfl
    have hbounds : 0 ≤ t.stopGraceMs / 1000 ∧ t.stopGraceMs / 1000 ≤ maxStopGraceS := by omega
    have hmul : (t.stopGraceMs / 1000) * 1000 = t.stopGraceMs := by omega
    simp [decKrmStopGrace, hbounds, hmul]
  have hrcCase : ∃ rcRaw, decKrmRuntimeClassRaw ((encodeKrmPodSpec t rs pl).get "runtimeClassName") = .ok rcRaw ∧
      decKrmRuntimeClassDefault .strict pfx rcRaw = .ok (t.runtimeClass, []) := by
    rw [hgRc]
    dsimp only [rcOpt]
    by_cases hdef : t.runtimeClass = defaultRuntimeClass
    · refine ⟨none, ?_, ?_⟩
      · simp [hdef, decKrmRuntimeClassRaw]
      · rw [hdef]; rfl
    · have hcond : (t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass) = true := by
        simp [isValidTenantName_ne_empty ht.runtimeClassOk, hdef]
      refine ⟨some t.runtimeClass, ?_, ?_⟩
      · simp [hcond, decKrmRuntimeClassRaw, ht.runtimeClassOk]
      · simp [decKrmRuntimeClassDefault, hdef, ht.runtimeClassOk]
  obtain ⟨rcRaw, hrcRaw, hrcDef⟩ := hrcCase
  have hpsKeys : krmFieldsKeysOnly (if allowNode then
      ["containers", "ephemeralContainers", "initContainers", "nodeName", "restartPolicy", "runtimeClassName", "terminationGracePeriodSeconds", "volumes"]
      else ["containers", "ephemeralContainers", "initContainers", "restartPolicy", "runtimeClassName", "terminationGracePeriodSeconds", "volumes"])
      (encodeKrmPodSpec t rs pl) = true := by
    unfold encodeKrmPodSpec; dsimp only
    cases han : allowNode with
    | true =>
      cases pl <;> cases (t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass) <;>
        simp [optKrm, krmFieldsKeysOnly]
    | false =>
      have hpn := hpl han; subst hpn
      cases (t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass) <;>
        simp [optKrm, krmFieldsKeysOnly]
  have hextraPs := checkExtraKrmFields_ok .strict pfx _ hpsKeys
  have hvolDec : decKrmOptVolumes .strict pfx ((encodeKrmPodSpec t rs pl).get "volumes") =
      .ok ([], []) := by
    rw [hgVols]; rfl
  -- Containers pass 1 & pass 2
  have hp1 : parseKrmContainersPass1 [] cVals = .ok (t.containers.map (fun c => (c.name, encodeKrmContainer c cRefs))) :=
    parseKrmContainersPass1_encode cRefs ht.containersNamesNodup
      (fun c hc => ⟨ht.containersOk c hc, List.not_mem_nil⟩)
  have hnotGtC : ¬ ((t.containers.map (fun c => (c.name, encodeKrmContainer c cRefs))).length > maxContainers) := by
    simp only [List.length_map]; have := ht.containersLen.2; omega
  have hloop : decodeKrmContainersLoop .strict pfx (t.containers.length == 1) [] 0
      (t.containers.map (fun c => (c.name, encodeKrmContainer c cRefs))) = .ok (t.containers, rs, []) := by
    cases hce : t.containers with
    | nil => have hlen1 := ht.containersLen.1; simp [hce] at hlen1
    | cons c0 ct =>
      cases ct with
      | nil =>
        have hvc0 := ht.containersOk c0 (hce ▸ List.mem_cons_self)
        have hr0 : ValidRefs (c0.env.map Prod.fst) rs := by
          have := hr; rw [hce] at this; exact this
        have hc0Dec := decodeKrmContainer_encodeKrmContainer (pfx ++ ".containers[" ++ natToDecStr 0 ++ "]") true
          c0 rs hvc0 (fun _ _ => rfl) hr0
        simp [cRefs, hce, decodeKrmContainersLoop, hc0Dec, bind, Except.bind]
      | cons c1 ct' =>
        have hgt1 : t.containers.length > 1 := by rw [hce]; simp
        have hrsNil : rs = [] := hrefsEmpty hgt1
        have hne1 : ((c0 :: c1 :: ct').length == 1) = false := by simp
        have hmul := decodeKrmContainersLoop_multi pfx 0 (c0 :: c1 :: ct')
          (fun c hc => ht.containersOk c (hce ▸ hc))
        simp only [cRefs, hce, hne1, Bool.false_eq_true, ite_false, hrsNil]
        exact hmul
  -- RestartPolicy decode
  have hrstDec : decKrmRestart reqAlways ((encodeKrmPodSpec t rs pl).get "restartPolicy") = .ok t.restart := by
    rw [hgRst]
    rcases ht.restartOk with h1 | h2 | h3
    · cases hreq' : reqAlways with
      | true => have htmp := hreq hreq'; rw [h1] at htmp; exact absurd htmp (by decide)
      | false => simp [h1, encodeRestartPolicy, decKrmRestart]
    · cases hreq' : reqAlways with
      | true => have htmp := hreq hreq'; rw [h2] at htmp; exact absurd htmp (by decide)
      | false => simp [h2, encodeRestartPolicy, decKrmRestart]
    · simp [h3, encodeRestartPolicy, decKrmRestart]
  -- Placement decode
  have hplDec : decKrmOptPlacement .strict pfx allowNode ((encodeKrmPodSpec t rs pl).get "nodeName") = .ok (pl, []) := by
    rw [hgNode]
    cases han : allowNode with
    | false => rw [hpl han]; rfl
    | true =>
      cases hp : pl with
      | none => rfl
      | some p =>
        obtain ⟨hnOk, heq1⟩ := hplOk p hp
        have hne : p.node ≠ "" := isValidTenantName_ne_empty hnOk
        have hpEq : ({ node := p.node, epoch := 1 } : PlacementIR) = p := by cases p; dsimp only at heq1; subst heq1; rfl
        simp [decKrmOptPlacement, hne, hnOk, hpEq]
  unfold decodeKrmPodSpec
  rw [hgrDec, hrcRaw, hrstDec, hgInit, hgEph]
  simp only [decKrmOptEmptyArr, hextraPs, bind, Except.bind]
  rw [hgCont]
  cases hce : t.containers with
  | nil => have hlen1 := ht.containersLen.1; simp [hce] at hlen1
  | cons c0 ct =>
    have hcValsEq : cVals = KrmValue.obj (encodeKrmContainer c0 cRefs) :: ct.map (fun c => KrmValue.obj (encodeKrmContainer c cRefs)) := by
      simp [cVals, hce]
    rw [hcValsEq]
    simp only [listToKrmArray, krmArrayToList, krmArrayToList_listToKrmArray]
    rw [← hcValsEq, hp1]
    simp only [hnotGtC, ite_false]
    rw [hvolDec]
    simp only [List.length_map]
    rw [hloop]
    simp only
    rw [hrcDef]
    simp only
    rw [hplDec]
    simp only [List.nil_append]

theorem canonicalNetpolRulesAux_split :
    ∀ {sawEgr : Bool} {ingIdx egrIdx : Nat} {rs : List NetpolRuleIR},
    canonicalNetpolRulesAux sawEgr ingIdx egrIdx rs = true →
    (rs.filter (fun r => r.direction == .ingress)) ++ (rs.filter (fun r => r.direction == .egress)) = rs ∧
    (sawEgr = true → rs.filter (fun r => r.direction == .ingress) = [])
  | _, _, _, [], _ => ⟨rfl, fun _ => rfl⟩
  | sawEgr, ingIdx, egrIdx, r0 :: rs, hc => by
    simp only [canonicalNetpolRulesAux] at hc
    cases hd : r0.direction with
    | ingress =>
      rw [hd] at hc
      simp only [Bool.and_eq_true, Bool.not_eq_true', beq_iff_eq] at hc
      obtain ⟨⟨hse, _⟩, hrest⟩ := hc
      obtain ⟨ihApp, _⟩ := canonicalNetpolRulesAux_split hrest
      exact ⟨by simp [hd, ihApp], fun h => by rw [h] at hse; cases hse⟩
    | egress =>
      rw [hd] at hc
      simp only [Bool.and_eq_true, beq_iff_eq] at hc
      obtain ⟨_, hrest⟩ := hc
      obtain ⟨ihApp, ihEmpty⟩ := canonicalNetpolRulesAux_split hrest
      have hempty := ihEmpty rfl
      exact ⟨by simp [hd, hempty] at ihApp ⊢; exact ihApp, fun _ => by simp [hd, hempty]⟩

theorem decodeKrmNetpolDirRulesAux_encoded (dir : Nayutar.Netpol.Direction) :
    ∀ (idx : Nat) (sawIntra : Bool) (rs : List NetpolRuleIR),
    (∀ r ∈ rs, ValidNetpolRule r ∧ r.direction = dir) →
    (∀ (i : Nat) (hi : i < rs.length),
      (rs[i]'hi).key = (match dir with | .ingress => "ingress" | .egress => "egress") ++ "-" ++ natToDecStr (idx + i)) →
    decodeKrmNetpolDirRulesAux .strict dir idx sawIntra (rs.map encodeKrmNetpolRule) = .ok (rs, sawIntra, [])
  | _, _, [], _, _ => rfl
  | idx, sawIntra, r0 :: rs, hok, hkeys => by
    obtain ⟨hvr, hdir⟩ := hok r0 List.mem_cons_self
    have ih := decodeKrmNetpolDirRulesAux_encoded dir (idx + 1) sawIntra rs
      (fun q hq => hok q (List.mem_cons_of_mem r0 hq))
      (fun i hi => by
        have := hkeys (i + 1) (by simp; omega)
        have hadd : idx + (i + 1) = idx + 1 + i := by omega
        simpa [hadd] using this)
    have hpeerDec : decodeKrmNetpolPeer (encodeKrmNetpolPeerFields r0.peer) = .ok r0.peer := by
      cases hp : r0.peer with
      | tenant pt =>
        have hpt : Nayutar.Netpol.isValidTenantName pt = true := by have := hvr.peerOk; rw [hp] at this; exact this
        simp [encodeKrmNetpolPeerFields, decodeKrmNetpolPeer, krmFieldsKeysOnly, KrmFields.get,
          namespaceMetadataLabel, hpt]
      | cidr pc =>
        have hpc : (parseCIDR pc).isSome = true := by have := hvr.peerOk; rw [hp] at this; exact this
        simp [encodeKrmNetpolPeerFields, decodeKrmNetpolPeer, krmFieldsKeysOnly, KrmFields.get, hpc]
    have hportsDec : decKrmOptNetpolPorts (encodeKrmNetpolPorts r0.protocol r0.ports) = .ok (r0.protocol, r0.ports) := by
      cases hpr : r0.protocol with
      | icmp => exact absurd hpr hvr.notIcmp
      | any =>
        have hpn : r0.ports = none := by
          cases hpt : r0.ports with
          | none => rfl
          | some pr => have := hvr.portsOk; rw [hpr, hpt] at this; rcases this.2.2.2 with h | h <;> cases h
        simp [hpn, encodeKrmNetpolPorts, decKrmOptNetpolPorts]
      | tcp =>
        cases hpt : r0.ports with
        | none =>
          simp [encodeKrmNetpolPorts, decKrmOptNetpolPorts, decodeKrmNetpolPorts, KrmFields.get,
            krmFieldsKeysOnly, bind, Except.bind]
        | some pr =>
          have hpok := hvr.portsOk; rw [hpr, hpt] at hpok
          obtain ⟨hmin, hle, hmax, _⟩ := hpok
          by_cases hgt : pr.max > pr.min
          · simp [encodeKrmNetpolPorts, hgt, optKrm, decKrmOptNetpolPorts, decodeKrmNetpolPorts,
              KrmFields.get, krmFieldsKeysOnly, hmin, hle, hmax, bind, Except.bind]
          · have heq : pr.max = pr.min := by omega
            have hprEq : ({ min := pr.min, max := pr.min } : PortRangeIR) = pr := by cases pr; dsimp only at heq; subst heq; rfl
            simp [encodeKrmNetpolPorts, hgt, optKrm, decKrmOptNetpolPorts, decodeKrmNetpolPorts,
              KrmFields.get, krmFieldsKeysOnly, hmin, Int.le_trans hle hmax, hprEq,
              bind, Except.bind]
      | udp =>
        cases hpt : r0.ports with
        | none =>
          simp [encodeKrmNetpolPorts, decKrmOptNetpolPorts, decodeKrmNetpolPorts, KrmFields.get,
            krmFieldsKeysOnly, bind, Except.bind]
        | some pr =>
          have hpok := hvr.portsOk; rw [hpr, hpt] at hpok
          obtain ⟨hmin, hle, hmax, _⟩ := hpok
          by_cases hgt : pr.max > pr.min
          · simp [encodeKrmNetpolPorts, hgt, optKrm, decKrmOptNetpolPorts, decodeKrmNetpolPorts,
              KrmFields.get, krmFieldsKeysOnly, hmin, hle, hmax, bind, Except.bind]
          · have heq : pr.max = pr.min := by omega
            have hprEq : ({ min := pr.min, max := pr.min } : PortRangeIR) = pr := by cases pr; dsimp only at heq; subst heq; rfl
            simp [encodeKrmNetpolPorts, hgt, optKrm, decKrmOptNetpolPorts, decodeKrmNetpolPorts,
              KrmFields.get, krmFieldsKeysOnly, hmin, Int.le_trans hle hmax, hprEq,
              bind, Except.bind]
    have hnoPS : (encodeKrmNetpolPeerFields r0.peer).get "podSelector" = none := by
      cases r0.peer <;> simp [encodeKrmNetpolPeerFields, KrmFields.get]
    cases dir with
    | ingress =>
      have hk0 : r0.key = "ingress-" ++ natToDecStr idx := by
        have h0 := hkeys 0 (by simp)
        simp only [List.getElem_cons_zero, Nat.add_zero] at h0
        rw [show ("ingress" ++ "-") = "ingress-" from by decide] at h0
        exact h0
      have hrMk : ({ key := "ingress-" ++ natToDecStr idx, direction := .ingress, peer := r0.peer, protocol := r0.protocol, ports := r0.ports } : NetpolRuleIR) = r0 := by
        cases r0; dsimp only at hk0 hdir; subst hdir; subst hk0; rfl
      have hk : krmFieldsKeysOnly ["from", "ports"] (.cons "from" (.arr (.cons (.obj (encodeKrmNetpolPeerFields r0.peer)) .nil))
          (optKrm "ports" (encodeKrmNetpolPorts r0.protocol r0.ports) .nil)) = true := by
        cases encodeKrmNetpolPorts r0.protocol r0.ports <;> simp [optKrm, krmFieldsKeysOnly]
      have hextra := checkExtraKrmFields_ok .strict "spec.ingress" ["from", "ports"] hk
      have hgPorts : (optKrm "ports" (encodeKrmNetpolPorts r0.protocol r0.ports) .nil).get "ports" =
          encodeKrmNetpolPorts r0.protocol r0.ports := by
        cases encodeKrmNetpolPorts r0.protocol r0.ports <;> rfl
      simp [List.map_cons, encodeKrmNetpolRule, hdir, decodeKrmNetpolDirRulesAux, hextra,
        KrmFields.get, hnoPS, hpeerDec, hgPorts, hportsDec, hrMk, ih, bind, Except.bind]
    | egress =>
      have hk0 : r0.key = "egress-" ++ natToDecStr idx := by
        have h0 := hkeys 0 (by simp)
        simp only [List.getElem_cons_zero, Nat.add_zero] at h0
        rw [show ("egress" ++ "-") = "egress-" from by decide] at h0
        exact h0
      have hrMk : ({ key := "egress-" ++ natToDecStr idx, direction := .egress, peer := r0.peer, protocol := r0.protocol, ports := r0.ports } : NetpolRuleIR) = r0 := by
        cases r0; dsimp only at hk0 hdir; subst hdir; subst hk0; rfl
      have hk : krmFieldsKeysOnly ["to", "ports"] (optKrm "ports" (encodeKrmNetpolPorts r0.protocol r0.ports)
          (.cons "to" (.arr (.cons (.obj (encodeKrmNetpolPeerFields r0.peer)) .nil)) .nil)) = true := by
        cases encodeKrmNetpolPorts r0.protocol r0.ports <;> simp [optKrm, krmFieldsKeysOnly]
      have hextra := checkExtraKrmFields_ok .strict "spec.egress" ["to", "ports"] hk
      have hgTo : (optKrm "ports" (encodeKrmNetpolPorts r0.protocol r0.ports)
          (.cons "to" (.arr (.cons (.obj (encodeKrmNetpolPeerFields r0.peer)) .nil)) .nil)).get "to" =
          some (.arr (.cons (.obj (encodeKrmNetpolPeerFields r0.peer)) .nil)) := by
        rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
      have hgPorts : (optKrm "ports" (encodeKrmNetpolPorts r0.protocol r0.ports)
          (.cons "to" (.arr (.cons (.obj (encodeKrmNetpolPeerFields r0.peer)) .nil)) .nil)).get "ports" =
          encodeKrmNetpolPorts r0.protocol r0.ports := by
        rw [optKrm_get, ite_pos' rfl]
        cases encodeKrmNetpolPorts r0.protocol r0.ports <;> simp [KrmFields.get]
      simp [List.map_cons, encodeKrmNetpolRule, hdir, decodeKrmNetpolDirRulesAux, hextra,
        hgTo, hnoPS, hpeerDec, hgPorts, hportsDec, hrMk, ih, bind, Except.bind]

theorem canonicalNetpolRulesAux_dir_keys :
    ∀ {sawEgr : Bool} {ingIdx egrIdx : Nat} {rs : List NetpolRuleIR},
    canonicalNetpolRulesAux sawEgr ingIdx egrIdx rs = true →
    (∀ (i : Nat) (hi : i < (rs.filter (fun r => r.direction == .ingress)).length),
      ((rs.filter (fun r => r.direction == .ingress))[i]'hi).key = "ingress-" ++ natToDecStr (ingIdx + i)) ∧
    (∀ (j : Nat) (hj : j < (rs.filter (fun r => r.direction == .egress)).length),
      ((rs.filter (fun r => r.direction == .egress))[j]'hj).key = "egress-" ++ natToDecStr (egrIdx + j))
  | _, _, _, [], _ => ⟨fun _ hi => by simp at hi, fun _ hj => by simp at hj⟩
  | sawEgr, ingIdx, egrIdx, r0 :: rs, hc => by
    simp only [canonicalNetpolRulesAux] at hc
    cases hd : r0.direction with
    | ingress =>
      rw [hd] at hc
      simp only [Bool.and_eq_true, Bool.not_eq_true', beq_iff_eq] at hc
      obtain ⟨⟨_, hk0⟩, hrest⟩ := hc
      obtain ⟨ihI, ihE⟩ := canonicalNetpolRulesAux_dir_keys hrest
      refine ⟨fun i hi => ?_, fun j hj => ?_⟩
      · simp only [List.filter_cons, hd, beq_self_eq_true, ite_true] at hi ⊢
        cases i with
        | zero => simpa using hk0
        | succ i' =>
          have := ihI i' (by simp at hi; omega)
          have hadd : ingIdx + (i' + 1) = ingIdx + 1 + i' := by omega
          simpa [hadd] using this
      · simp only [List.filter_cons, hd] at hj ⊢
        exact ihE j hj
    | egress =>
      rw [hd] at hc
      simp only [Bool.and_eq_true, beq_iff_eq] at hc
      obtain ⟨hk0, hrest⟩ := hc
      obtain ⟨ihI, ihE⟩ := canonicalNetpolRulesAux_dir_keys hrest
      refine ⟨fun i hi => ?_, fun j hj => ?_⟩
      · simp only [List.filter_cons, hd] at hi ⊢
        exact ihI i hi
      · simp only [List.filter_cons, hd, beq_self_eq_true, ite_true] at hj ⊢
        cases j with
        | zero => simpa using hk0
        | succ j' =>
          have := ihE j' (by simp at hj; omega)
          have hadd : egrIdx + (j' + 1) = egrIdx + 1 + j' := by omega
          simpa [hadd] using this

theorem decodeKRM_encodeKRM_workload (tenant : String) (ir : EnvelopeIR)
    (ws : WorkloadSpecIR) (st : Option WorkloadStatusIR)
    (ht : Nayutar.Netpol.isValidTenantName tenant = true)
    (hmVal : ValidMeta ir.envMeta) (hb : ir.body = .workload ws st)
    (hkind : ir.envMeta.kind = .workload)
    (hnameLen : utf8ByteLen ir.envMeta.name ≤ krmLabelValueMaxLength)
    (hws : ValidWorkloadSpec ws)
    (hst : ∀ s, st = some s → ValidWorkloadStatus s) :
    decodeKRM .strict (encodeKRM tenant ir).primary = .ok (tenant, ir, []) := by
  have hmetaDec := decodeKrmMetadata_encodeKrmMetadata tenant ir.envMeta ht hmVal
  have hlk : lookupKrmKind (kindKrmIdentity ir.envMeta.kind).1 (kindKrmIdentity ir.envMeta.kind).2 = some ir.envMeta.kind := by
    cases ir.envMeta.kind <;> rfl
  unfold decodeKRM encodeKRM; rw [hb]
  have htopKeys : krmFieldsKeysOnly ["apiVersion", "kind", "metadata", "spec", "status"]
      (.cons "apiVersion" (.str (kindKrmIdentity ir.envMeta.kind).1)
        (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta))
            (.cons "spec" (.obj (encodeKrmReplicaSetSpec ir.envMeta.name ws))
              (optKrm "status" (st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none)) .nil))))) = true := by
    cases st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none) <;>
      simp [optKrm, krmFieldsKeysOnly]
  have hextraTop := checkExtraKrmFields_ok .strict "" ["apiVersion", "kind", "metadata", "spec", "status"] htopKeys
  have hspecDec : decodeKrmReplicaSetSpec .strict tenant ir.envMeta.name (encodeKrmReplicaSetSpec ir.envMeta.name ws) = .ok (ws, []) := by
    have hmaxR : maxReplicas = 1000 := rfl
    have hmaxI : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
    have hrepB : 0 ≤ ws.replicas ∧ ws.replicas ≤ Nayutar.OrderedSet.maxInt64 := by
      obtain ⟨hlo, hhi⟩ := hws.replicasOk; omega
    have hnotGt : ¬ (utf8ByteLen ir.envMeta.name > krmLabelValueMaxLength) := by omega
    have hselLab : decodeKrmLabels (.cons workloadSelectorLabelKey (.str ir.envMeta.name) .nil) =
        .ok [(workloadSelectorLabelKey, ir.envMeta.name)] := by
      simp [decodeKrmLabels, hnotGt, bind, Except.bind]
    have hcanonL : isCanonicalWorkloadLabels (.cons workloadSelectorLabelKey (.str ir.envMeta.name) .nil) ir.envMeta.name = true := by
      simp [isCanonicalWorkloadLabels]
    have hpodDec := decodeKrmPodSpec_encodeKrmPodSpec "spec.template.spec" false true ws.template ws.refs none
      hws.tmplOk hws.refsOk hws.refsEmptyIfMulti (fun _ => hws.restartAlways) (fun _ => rfl) (fun _ h => by cases h)
    have hnotMax : ¬ (countDistinctTargets none ws.refs > Nayutar.Refs.maxTargets) := by
      have := hws.maxTargetsOk; omega
    unfold decodeKrmReplicaSetSpec encodeKrmReplicaSetSpec; dsimp only
    simp [KrmFields.get, KrmFields.length, hrepB, checkExtraKrmFields,
      hselLab, hcanonL, hpodDec, hnotMax, bind, Except.bind]
  have hstDec : decKrmOptWlStatus .strict
      (st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none)) =
      .ok (st, []) := by
    cases hstE : st with
    | none => rfl
    | some s =>
      have hvs := hst s hstE
      simp only [Option.bind_some, hvs.hasData, ite_true, decKrmOptWlStatus]
      unfold decodeKrmReplicaSetStatus
      have hgObs : (encodeKrmReplicaSetStatus s).get "observedGeneration" = s.observedGeneration.map KrmValue.int := by
        unfold encodeKrmReplicaSetStatus
        rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
        cases s.observedGeneration with | some _ => rfl | none => rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; rfl
      have hgCur : (encodeKrmReplicaSetStatus s).get "replicas" = s.currentUnits.map KrmValue.int := by
        unfold encodeKrmReplicaSetStatus
        rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
        cases s.currentUnits <;> rfl
      have hgRdy : (encodeKrmReplicaSetStatus s).get "readyReplicas" = s.readyUnits.map KrmValue.int := by
        unfold encodeKrmReplicaSetStatus
        rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
        cases s.readyUnits with | some _ => rfl | none => rw [optKrm_get, ite_neg' (by decide)]; rfl
      have hgCond : (encodeKrmReplicaSetStatus s).get "conditions" =
          if s.conditions.isEmpty then none else some (.arr (encodeKrmConds s.conditions)) := by
        unfold encodeKrmReplicaSetStatus
        rw [optKrm_get, ite_pos' rfl]
        cases s.conditions.isEmpty with
        | false => rfl
        | true => simp only [ite_true]; rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; rfl
      have hobsD : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (s.observedGeneration.map KrmValue.int) = .ok s.observedGeneration := by
        cases ho : s.observedGeneration with | none => rfl | some n => simp [decKrmOptIntRange, hvs.obsOk n ho]
      have hcurD : decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (s.currentUnits.map KrmValue.int) = .ok s.currentUnits := by
        cases hc : s.currentUnits with | none => rfl | some n => simp [decKrmOptIntRange, hvs.currentOk n hc]
      have hrdyD : decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (s.readyUnits.map KrmValue.int) = .ok s.readyUnits := by
        cases hr : s.readyUnits with | none => rfl | some n => simp [decKrmOptIntRange, hvs.readyOk n hr]
      have hk : krmFieldsKeysOnly ["conditions", "observedGeneration", "readyReplicas", "replicas"]
          (encodeKrmReplicaSetStatus s) = true := by
        unfold encodeKrmReplicaSetStatus
        cases s.conditions.isEmpty <;> cases s.observedGeneration <;> cases s.readyUnits <;> cases s.currentUnits <;>
          simp [optKrm, krmFieldsKeysOnly]
      have he := checkExtraKrmFields_ok .strict "status" _ hk
      have hcD := decKrmOptConds_encode hvs.condsOk
      rw [hgObs, hgCur, hgRdy, hgCond, hobsD, hcurD, hrdyD, he, hcD]
      simp [hvs.hasData, bind, Except.bind]
  have hgSt : (optKrm "status" (st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none)) .nil).get "status" =
      st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none) := by
    cases st.bind (fun x => if hasWorkloadStatusData x then some (KrmValue.obj (encodeKrmReplicaSetStatus x)) else none) <;> rfl
  have hirEq : ({ envMeta := ir.envMeta, body := .workload ws st } : EnvelopeIR) = ir := by cases ir; dsimp only at hb; subst hb; rfl
  rw [hkind] at hlk hmetaDec hextraTop
  simp [KrmFields.get, hlk, hmetaDec, hkind, hextraTop, hspecDec, hgSt, hstDec, hirEq, bind, Except.bind]

theorem parseAndProjectKrmCS_encode (rc : Option Int)
    (hrc : ∀ n, rc = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64) :
    ∀ {seen : List String} {cs : List ContainerStatusIR},
    cs.Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true) →
    (∀ c ∈ cs, ValidContainerStatus c ∧ c.name ∉ seen) →
    ∃ parsed, parseKrmCSPass1 seen (cs.map (encodeKrmContainerStatus rc)) = .ok parsed ∧
      parsed.length = cs.length ∧
      (∀ p ∈ parsed, p.restartCount = rc) ∧
      projectKrmCSPass2 .strict parsed = .ok (cs, [])
  | _, [], _, _ => ⟨[], rfl, rfl, fun _ h => absurd h List.not_mem_nil, rfl⟩
  | seen, c :: cs, hpw, hok => by
    simp only [List.pairwise_cons] at hpw
    obtain ⟨hvc, hns⟩ := hok c List.mem_cons_self
    have hrest : ∀ c' ∈ cs, ValidContainerStatus c' ∧ c'.name ∉ (c.name :: seen) := by
      intro c' hc'
      obtain ⟨hvc', hns'⟩ := hok c' (List.mem_cons_of_mem c hc')
      refine ⟨hvc', fun hm => ?_⟩
      rcases List.mem_cons.mp hm with heq | hms
      · exact strLt_ne (hpw.1 c' hc') heq.symm
      · exact hns' hms
    obtain ⟨ptl, hp1tl, hlen, hrctl, hp2tl⟩ := parseAndProjectKrmCS_encode rc hrc hpw.2 hrest
    rcases hvc.stateOk with hst | hst | hst
    · cases hle : c.lastExitCode with
      | none =>
        have hcMk : ({ name := c.name, state := "pending", lastExitCode := none } : ContainerStatusIR) = c := by
          cases c; dsimp only at hst hle; subst hst; subst hle; rfl
        cases hrcE : rc with
        | none =>
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "name" (.str c.name) (.cons "state" (.obj (.cons "waiting" (.obj .nil) .nil)) .nil),
                    name := c.name, restartCount := none,
                    stateObj := some (.cons "waiting" (.obj .nil) .nil), stateKind := .waiting .nil,
                    lastStateObj := none, lastTerm := none } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hp1tl, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, bind, Except.bind]
        | some r =>
          have hrOk := hrc r hrcE
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "name" (.str c.name) (.cons "restartCount" (.int r) (.cons "state" (.obj (.cons "waiting" (.obj .nil) .nil)) .nil)),
                    name := c.name, restartCount := some r,
                    stateObj := some (.cons "waiting" (.obj .nil) .nil), stateKind := .waiting .nil,
                    lastStateObj := none, lastTerm := none } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hrOk, hp1tl, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, bind, Except.bind]
      | some ec =>
        have hecOk := hvc.lastExitOk ec hle
        have hcMk : ({ name := c.name, state := "pending", lastExitCode := some ec } : ContainerStatusIR) = c := by
          cases c; dsimp only at hst hle; subst hst; subst hle; rfl
        let lsObj : KrmFields := .cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil
        cases hrcE : rc with
        | none =>
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "lastState" (.obj lsObj) (.cons "name" (.str c.name) (.cons "state" (.obj (.cons "waiting" (.obj .nil) .nil)) .nil)),
                    name := c.name, restartCount := none,
                    stateObj := some (.cons "waiting" (.obj .nil) .nil), stateKind := .waiting .nil,
                    lastStateObj := some lsObj, lastTerm := some (.cons "exitCode" (.int ec) .nil, ec) } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hecOk, hp1tl, lsObj, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, lsObj, bind, Except.bind]
        | some r =>
          have hrOk := hrc r hrcE
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "lastState" (.obj lsObj) (.cons "name" (.str c.name) (.cons "restartCount" (.int r) (.cons "state" (.obj (.cons "waiting" (.obj .nil) .nil)) .nil))),
                    name := c.name, restartCount := some r,
                    stateObj := some (.cons "waiting" (.obj .nil) .nil), stateKind := .waiting .nil,
                    lastStateObj := some lsObj, lastTerm := some (.cons "exitCode" (.int ec) .nil, ec) } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hrOk, hecOk, hp1tl, lsObj, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, lsObj, bind, Except.bind]
    · cases hle : c.lastExitCode with
      | none =>
        have hcMk : ({ name := c.name, state := "running", lastExitCode := none } : ContainerStatusIR) = c := by
          cases c; dsimp only at hst hle; subst hst; subst hle; rfl
        cases hrcE : rc with
        | none =>
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "name" (.str c.name) (.cons "state" (.obj (.cons "running" (.obj .nil) .nil)) .nil),
                    name := c.name, restartCount := none,
                    stateObj := some (.cons "running" (.obj .nil) .nil), stateKind := .running .nil,
                    lastStateObj := none, lastTerm := none } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hp1tl, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, bind, Except.bind]
        | some r =>
          have hrOk := hrc r hrcE
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "name" (.str c.name) (.cons "restartCount" (.int r) (.cons "state" (.obj (.cons "running" (.obj .nil) .nil)) .nil)),
                    name := c.name, restartCount := some r,
                    stateObj := some (.cons "running" (.obj .nil) .nil), stateKind := .running .nil,
                    lastStateObj := none, lastTerm := none } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hrOk, hp1tl, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, bind, Except.bind]
      | some ec =>
        have hecOk := hvc.lastExitOk ec hle
        have hcMk : ({ name := c.name, state := "running", lastExitCode := some ec } : ContainerStatusIR) = c := by
          cases c; dsimp only at hst hle; subst hst; subst hle; rfl
        let lsObj : KrmFields := .cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil
        cases hrcE : rc with
        | none =>
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "lastState" (.obj lsObj) (.cons "name" (.str c.name) (.cons "state" (.obj (.cons "running" (.obj .nil) .nil)) .nil)),
                    name := c.name, restartCount := none,
                    stateObj := some (.cons "running" (.obj .nil) .nil), stateKind := .running .nil,
                    lastStateObj := some lsObj, lastTerm := some (.cons "exitCode" (.int ec) .nil, ec) } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hecOk, hp1tl, lsObj, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, lsObj, bind, Except.bind]
        | some r =>
          have hrOk := hrc r hrcE
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "lastState" (.obj lsObj) (.cons "name" (.str c.name) (.cons "restartCount" (.int r) (.cons "state" (.obj (.cons "running" (.obj .nil) .nil)) .nil))),
                    name := c.name, restartCount := some r,
                    stateObj := some (.cons "running" (.obj .nil) .nil), stateKind := .running .nil,
                    lastStateObj := some lsObj, lastTerm := some (.cons "exitCode" (.int ec) .nil, ec) } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hrOk, hecOk, hp1tl, lsObj, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, lsObj, bind, Except.bind]
    · have hex := hvc.exitedHasCode hst
      cases hle : c.lastExitCode with
      | none => rw [hle] at hex; cases hex
      | some ec =>
        have hecOk := hvc.lastExitOk ec hle
        have hcMk : ({ name := c.name, state := "exited", lastExitCode := some ec } : ContainerStatusIR) = c := by
          cases c; dsimp only at hst hle; subst hst; subst hle; rfl
        let stObj : KrmFields := .cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil
        cases hrcE : rc with
        | none =>
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "name" (.str c.name) (.cons "state" (.obj stObj) .nil),
                    name := c.name, restartCount := none,
                    stateObj := some stObj, stateKind := .terminated (.cons "exitCode" (.int ec) .nil) ec,
                    lastStateObj := none, lastTerm := none } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hecOk, hp1tl, stObj, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, stObj, bind, Except.bind]
        | some r =>
          have hrOk := hrc r hrcE
          rw [hrcE] at hp1tl hrctl
          refine ⟨{ obj := .cons "name" (.str c.name) (.cons "restartCount" (.int r) (.cons "state" (.obj stObj) .nil)),
                    name := c.name, restartCount := some r,
                    stateObj := some stObj, stateKind := .terminated (.cons "exitCode" (.int ec) .nil) ec,
                    lastStateObj := none, lastTerm := none } :: ptl, ?_, ?_, ?_, ?_⟩
          · simp [List.map_cons, encodeKrmContainerStatus, hst, hle, optKrm, parseKrmCSPass1, parseKrmCSState,
              KrmFields.get, hvc.nameOk, hns, decKrmOptIntRange, hrOk, hecOk, hp1tl, stObj, bind, Except.bind]
          · simp [hlen]
          · intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rfl
            · exact hrctl p hpm
          · simp [projectKrmCSPass2, checkExtraKrmFields, hp2tl, hcMk, stObj, bind, Except.bind]

theorem decodeKRM_encodeKRM_unit_cs (s : UnitStatusIR) (hvs : ValidUnitStatus s) :
    decKrmOptContainerStatuses .strict s.phase ((encodeKrmPodStatus s).get "containerStatuses") =
      .ok (s.containers, s.restartCount, s.lastExitCode, []) := by
  have hgCS : (encodeKrmPodStatus s).get "containerStatuses" =
      if s.containers.isEmpty then none
      else some (.arr (listToKrmArray ((sortContainerStatuses s.containers).map (encodeKrmContainerStatus s.restartCount)))) := by
    unfold encodeKrmPodStatus; dsimp only
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
    cases s.containers.isEmpty with
    | false => rfl
    | true => simp only [ite_true]; rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; rfl
  rw [hgCS, sortContainerStatuses_of_pairwise hvs.containersOk.1]
  cases hce : s.containers with
  | nil =>
    have hcr := hvs.crossOk
    rw [hce] at hcr
    simp [hcr.1, hcr.2, decKrmOptContainerStatuses]
  | cons c0 ct =>
    have hsort : sortContainerStatuses (c0 :: ct) = c0 :: ct := by
      rw [← hce]; exact sortContainerStatuses_of_pairwise hvs.containersOk.1
    obtain ⟨parsed, hp1, hlen, hprc, hp2⟩ := parseAndProjectKrmCS_encode s.restartCount hvs.restartOk
      (seen := []) (hce ▸ hvs.containersOk.1) (fun c hc => ⟨hvs.containersOk.2.2 c (hce ▸ hc), List.not_mem_nil⟩)
    have hnotGt : ¬ (parsed.length > maxContainers) := by
      have hle := hvs.containersOk.2.1; rw [hce] at hle; omega
    cases hpe : parsed with
    | nil => simp [hpe] at hlen
    | cons p0 pt =>
      have hrcRes : resolveRestartCount .strict (p0 :: pt) = .ok (s.restartCount, []) := by
        have hp0 : p0.restartCount = s.restartCount := hprc p0 (hpe ▸ List.mem_cons_self)
        have hpt : ∀ p ∈ pt, p.restartCount = s.restartCount := fun p hp => hprc p (hpe ▸ List.mem_cons_of_mem p0 hp)
        unfold resolveRestartCount
        cases hrcE : s.restartCount with
        | none =>
          have hany : (p0 :: pt).any (fun p => p.restartCount.isSome) = false := by
            simp only [List.any_eq_false, Bool.not_eq_true]
            intro p hp
            rcases List.mem_cons.mp hp with rfl | hpm
            · rw [hp0, hrcE]; rfl
            · rw [hpt p hpm, hrcE]; rfl
          simp [hany]
        | some r =>
          have hany : (p0 :: pt).any (fun p => p.restartCount.isSome) = true := by simp [hp0, hrcE]
          have hall : pt.all (fun p => p.restartCount == some r) = true := by
            simp only [List.all_eq_true, beq_iff_eq]
            intro p hp; rw [hpt p hp, hrcE]
          simp [hany, hp0, hrcE, hall]
      rw [hpe] at hp1 hp2 hnotGt
      simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, List.map_cons, listToKrmArray,
        decKrmOptContainerStatuses, krmArrayToList, krmArrayToList_listToKrmArray]
      simp only [List.map_cons] at hp1
      rw [hp1]
      simp only [hnotGt, ite_false, hp2, hsort, hrcRes, bind, Except.bind, List.nil_append]
      have hcr := hvs.crossOk
      rw [hce] at hcr
      cases ct with
      | nil => dsimp only at hcr ⊢; rw [hcr]
      | cons c1 ct' =>
        dsimp only at hcr ⊢
        by_cases hcond : s.phase = some "succeeded" ∧ allContainersZeroExited (c0 :: c1 :: ct') = true
        · rw [ite_eq_left hcond] at hcr
          simp [hcond.1, hcond.2, hcr]
        · rw [ite_eq_right hcond] at hcr
          have hbf : (s.phase == some "succeeded" && allContainersZeroExited (c0 :: c1 :: ct')) = false := by
            cases h1 : (s.phase == some "succeeded") <;> cases h2 : allContainersZeroExited (c0 :: c1 :: ct')
            · rfl
            · rfl
            · rfl
            · exact absurd ⟨beq_iff_eq.mp h1, h2⟩ hcond
          simp [hbf, hcr]

theorem decodeKRM_encodeKRM_unit (tenant : String) (ir : EnvelopeIR)
    (us : UnitSpecIR) (st : Option UnitStatusIR)
    (ht : Nayutar.Netpol.isValidTenantName tenant = true)
    (hmVal : ValidMeta ir.envMeta) (hb : ir.body = .unit us st)
    (hkind : ir.envMeta.kind = .unit)
    (hus : ValidUnitSpec us)
    (hst : ∀ s, st = some s → ValidUnitStatus s) :
    decodeKRM .strict (encodeKRM tenant ir).primary = .ok (tenant, ir, []) := by
  have hmetaDec := decodeKrmMetadata_encodeKrmMetadata tenant ir.envMeta ht hmVal
  have hlk : lookupKrmKind (kindKrmIdentity ir.envMeta.kind).1 (kindKrmIdentity ir.envMeta.kind).2 = some ir.envMeta.kind := by
    cases ir.envMeta.kind <;> rfl
  unfold decodeKRM encodeKRM; rw [hb]
  have htopKeys : krmFieldsKeysOnly ["apiVersion", "kind", "metadata", "spec", "status"]
      (.cons "apiVersion" (.str (kindKrmIdentity ir.envMeta.kind).1)
        (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta))
            (.cons "spec" (.obj (encodeKrmPodSpec us.template us.refs us.placement))
              (optKrm "status" (st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none)) .nil))))) = true := by
    cases st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none) <;>
      simp [optKrm, krmFieldsKeysOnly]
  have hextraTop := checkExtraKrmFields_ok .strict "" ["apiVersion", "kind", "metadata", "spec", "status"] htopKeys
  have hpodDec := decodeKrmPodSpec_encodeKrmPodSpec "spec" true false us.template us.refs us.placement
    hus.tmplOk hus.refsOk hus.refsEmptyIfMulti (fun h => by cases h) (fun h => by cases h) hus.placementOk
  have hnotMax : ¬ (countDistinctTargets none us.refs > Nayutar.Refs.maxTargets) := by
    have := hus.maxTargetsOk; omega
  have hstDec : decKrmOptUnitStatus .strict
      (st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none)) =
      .ok (st, []) := by
    cases hstE : st with
    | none => rfl
    | some s =>
      have hvs := hst s hstE
      simp only [Option.bind_some, hvs.hasData, ite_true, decKrmOptUnitStatus]
      unfold decodeKrmPodStatus
      have hgObs : (encodeKrmPodStatus s).get "observedGeneration" = s.observedGeneration.map KrmValue.int := by
        unfold encodeKrmPodStatus; dsimp only
        rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
        cases s.observedGeneration with | some _ => rfl | none => rw [optKrm_get, ite_neg' (by decide)]; rfl
      have hgCond : (encodeKrmPodStatus s).get "conditions" =
          if s.conditions.isEmpty then none else some (.arr (encodeKrmConds s.conditions)) := by
        unfold encodeKrmPodStatus; dsimp only
        rw [optKrm_get, ite_pos' rfl]
        cases s.conditions.isEmpty with
        | false => rfl
        | true => simp only [ite_true]; rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; rfl
      have hgPh : (encodeKrmPodStatus s).get "phase" = s.phase.map (fun p => .str (encodePodPhase p)) := by
        unfold encodeKrmPodStatus; dsimp only
        rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
        cases s.phase <;> rfl
      have hobsD : decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (s.observedGeneration.map KrmValue.int) = .ok s.observedGeneration := by
        cases ho : s.observedGeneration with | none => rfl | some n => simp [decKrmOptIntRange, hvs.obsOk n ho]
      have hk : krmFieldsKeysOnly ["conditions", "containerStatuses", "observedGeneration", "phase"] (encodeKrmPodStatus s) = true := by
        unfold encodeKrmPodStatus; dsimp only
        cases s.conditions.isEmpty <;> cases s.containers.isEmpty <;>
          cases s.observedGeneration <;> cases s.phase <;> simp [optKrm, krmFieldsKeysOnly]
      have he := checkExtraKrmFields_ok .strict "status" _ hk
      have hcD := decKrmOptConds_encode hvs.condsOk
      have hphD : decKrmOptPhase .strict (s.phase.map (fun p => .str (encodePodPhase p))) = .ok (s.phase, []) := by
        cases hp : s.phase with
        | none => rfl
        | some p =>
          rcases hvs.phaseOk p hp with rfl | rfl | rfl | rfl <;> rfl
      have hcsD := decodeKRM_encodeKRM_unit_cs s hvs
      rw [hgObs, hgCond, hgPh, hobsD, he, hcD, hphD]
      simp only [bind, Except.bind]
      rw [hcsD]
      simp [hvs.hasData]
  have hgSt : (optKrm "status" (st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none)) .nil).get "status" =
      st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none) := by
    cases st.bind (fun x => if hasUnitStatusData x then some (KrmValue.obj (encodeKrmPodStatus x)) else none) <;> rfl
  have husEq : ({ owner := none, template := us.template, refs := us.refs, placement := us.placement } : UnitSpecIR) = us := by
    cases us; have := hus.ownerNone; dsimp only at this; subst this; rfl
  have hirEq : ({ envMeta := ir.envMeta, body := .unit us st } : EnvelopeIR) = ir := by cases ir; dsimp only at hb; subst hb; rfl
  rw [hkind] at hlk hmetaDec hextraTop
  simp [KrmFields.get, hlk, hmetaDec, hkind, hextraTop, hpodDec, hnotMax, hgSt, hstDec, husEq,
    hirEq, bind, Except.bind]

theorem decodeKrmNetpolSpec_strict_eval {specObj : KrmFields} {ingOpt egrOpt : Option KrmArray}
    {ingRules egrRules : List NetpolRuleIR} {intraB : Bool}
    (hextra : checkExtraKrmFields .strict "spec" ["egress", "ingress", "podSelector", "policyTypes"] specObj = .ok [])
    (hps : specObj.get "podSelector" = some (.obj .nil))
    (hpt : specObj.get "policyTypes" = some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))))
    (hingG : specObj.get "ingress" = ingOpt.map KrmValue.arr)
    (hegrG : specObj.get "egress" = egrOpt.map KrmValue.arr)
    (hingNone : ingOpt = none → ingRules = [] ∧ intraB = false)
    (hingSome : ∀ arr, ingOpt = some arr →
      decodeKrmNetpolDirRulesAux .strict .ingress 0 false (krmArrayToList arr) = .ok (ingRules, intraB, []))
    (hegrNone : egrOpt = none → egrRules = [] ∧ intraB = false)
    (hegrSome : ∀ arr, egrOpt = some arr →
      decodeKrmNetpolDirRulesAux .strict .egress 0 false (krmArrayToList arr) = .ok (egrRules, intraB, []))
    (hbound : Nayutar.OrderedSet.step * Int.ofNat (ingRules ++ egrRules).length ≤ Nayutar.OrderedSet.maxInt64) :
    decodeKrmNetpolSpec .strict specObj =
      .ok ({ intraTenant := if intraB then .allow else .deny, rules := ingRules ++ egrRules }, []) := by
  have hptDec : decodeKrmPolicyTypes false false [.str "Ingress", .str "Egress"] = .ok (true, true) := rfl
  unfold decodeKrmNetpolSpec
  rw [hextra, hps, hpt, hingG, hegrG]
  cases hingOpt : ingOpt with
  | none =>
    obtain ⟨rfl, rfl⟩ := hingNone hingOpt
    cases hegrOpt : egrOpt with
    | none =>
      obtain ⟨rfl, _⟩ := hegrNone hegrOpt
      simp only [List.nil_append] at hbound
      simp only [Option.map_none, krmArrayToList, hptDec, bind, Except.bind,
        Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false, bne_self_eq_false,
        List.nil_append, hbound, decide_true]
    | some eArr =>
      have heD := hegrSome eArr hegrOpt
      simp only [List.nil_append] at hbound
      simp only [Option.map_none, Option.map_some, krmArrayToList, hptDec, heD, bind, Except.bind,
        Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false, bne_self_eq_false,
        List.nil_append, hbound, decide_true]
  | some iArr =>
    have hiD := hingSome iArr hingOpt
    cases hegrOpt : egrOpt with
    | none =>
      obtain ⟨rfl, rfl⟩ := hegrNone hegrOpt
      simp only [List.append_nil] at hbound
      simp only [Option.map_none, Option.map_some, krmArrayToList, hptDec, hiD, bind, Except.bind,
        Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false, bne_self_eq_false,
        List.nil_append, List.append_nil, hbound, decide_true]
    | some eArr =>
      have heD := hegrSome eArr hegrOpt
      simp only [Option.map_some, krmArrayToList, hptDec, hiD, heD, bind, Except.bind,
        Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false, bne_self_eq_false,
        List.nil_append, hbound, decide_true]

theorem decodeKRM_encodeKRM_netpol_spec (ns : NetpolSpecIR)
    (hcan : canonicalNetpolRulesAux false 0 0 ns.rules = true)
    (hbound : Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64)
    (hallV : ∀ r ∈ ns.rules, ValidNetpolRule r) :
    decodeKrmNetpolSpec .strict (encodeKrmNetpolSpec ns) = .ok (ns, []) := by
  let ingFilt := ns.rules.filter (fun r => r.direction == .ingress)
  let egrFilt := ns.rules.filter (fun r => r.direction == .egress)
  obtain ⟨hsplit, _⟩ := canonicalNetpolRulesAux_split hcan
  obtain ⟨hIngKeys, hEgrKeys⟩ := canonicalNetpolRulesAux_dir_keys hcan
  have hIngDec : ∀ b, decodeKrmNetpolDirRulesAux .strict .ingress 0 b (ingFilt.map encodeKrmNetpolRule) =
      .ok (ingFilt, b, []) := fun b =>
    decodeKrmNetpolDirRulesAux_encoded .ingress 0 b ingFilt
      (fun r hr => by
        have hm := List.mem_filter.mp hr
        exact ⟨hallV r hm.1, beq_iff_eq.mp hm.2⟩)
      (fun i hi => by simpa using hIngKeys i hi)
  have hEgrDec : ∀ b, decodeKrmNetpolDirRulesAux .strict .egress 0 b (egrFilt.map encodeKrmNetpolRule) =
      .ok (egrFilt, b, []) := fun b =>
    decodeKrmNetpolDirRulesAux_encoded .egress 0 b egrFilt
      (fun r hr => by
        have hm := List.mem_filter.mp hr
        exact ⟨hallV r hm.1, beq_iff_eq.mp hm.2⟩)
      (fun j hj => by simpa using hEgrKeys j hj)
  have hspKeys : krmFieldsKeysOnly ["egress", "ingress", "podSelector", "policyTypes"] (encodeKrmNetpolSpec ns) = true := by
    unfold encodeKrmNetpolSpec; dsimp only
    have hoptK : ∀ (k : String) (o : Option KrmValue) (rest : KrmFields),
        ["egress", "ingress", "podSelector", "policyTypes"].contains k = true →
        krmFieldsKeysOnly ["egress", "ingress", "podSelector", "policyTypes"] rest = true →
        krmFieldsKeysOnly ["egress", "ingress", "podSelector", "policyTypes"] (optKrm k o rest) = true := by
      intro k o rest hk hr; cases o <;> simp only [optKrm, krmFieldsKeysOnly, hk, hr, Bool.and_self]
    exact hoptK "egress" _ _ (by decide) (hoptK "ingress" _ _ (by decide) (by decide))
  have hextraSp := checkExtraKrmFields_ok .strict "spec" _ hspKeys
  have hgPS : (encodeKrmNetpolSpec ns).get "podSelector" = some (.obj .nil) := by
    unfold encodeKrmNetpolSpec; dsimp only
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
  have hgPT : (encodeKrmNetpolSpec ns).get "policyTypes" =
      some (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) := by
    unfold encodeKrmNetpolSpec; dsimp only
    rw [optKrm_get, ite_neg' (by decide), optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
  have hsplit' : ingFilt ++ egrFilt = ns.rules := hsplit
  have hbound' : Nayutar.OrderedSet.step * Int.ofNat (ingFilt ++ egrFilt).length ≤ Nayutar.OrderedSet.maxInt64 := by
    rw [hsplit']; exact hbound
  cases hintra : ns.intraTenant with
  | allow =>
    let iArr := listToKrmArray ([KrmValue.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] ++
      ingFilt.map encodeKrmNetpolRule)
    let eArr := listToKrmArray ([KrmValue.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] ++
      egrFilt.map encodeKrmNetpolRule)
    have hgEgr : (encodeKrmNetpolSpec ns).get "egress" = (some eArr).map KrmValue.arr := by
      unfold encodeKrmNetpolSpec; dsimp only
      rw [hintra, optKrm_get, ite_pos' rfl]; rfl
    have hgIng : (encodeKrmNetpolSpec ns).get "ingress" = (some iArr).map KrmValue.arr := by
      unfold encodeKrmNetpolSpec; dsimp only
      rw [hintra, optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]; rfl
    have hIngA : decodeKrmNetpolDirRulesAux .strict .ingress 0 false (krmArrayToList iArr) = .ok (ingFilt, true, []) := by
      simp [iArr, krmArrayToList_listToKrmArray, decodeKrmNetpolDirRulesAux, checkExtraKrmFields, KrmFields.get, hIngDec true, bind, Except.bind]
    have hEgrA : decodeKrmNetpolDirRulesAux .strict .egress 0 false (krmArrayToList eArr) = .ok (egrFilt, true, []) := by
      simp [eArr, krmArrayToList_listToKrmArray, decodeKrmNetpolDirRulesAux, checkExtraKrmFields, KrmFields.get, hEgrDec true, bind, Except.bind]
    have hnsEq : ({ intraTenant := .allow, rules := ns.rules } : NetpolSpecIR) = ns := by
      cases ns; dsimp only at hintra; subst hintra; rfl
    rw [decodeKrmNetpolSpec_strict_eval (ingOpt := some iArr) (egrOpt := some eArr)
      (ingRules := ingFilt) (egrRules := egrFilt) (intraB := true)
      hextraSp hgPS hgPT hgIng hgEgr
      (fun h => by cases h) (fun arr h => by cases h; exact hIngA)
      (fun h => by cases h) (fun arr h => by cases h; exact hEgrA)
      hbound']
    simp [hsplit', hnsEq]
  | deny =>
    let ingOpt : Option KrmArray := if ingFilt.isEmpty then none else some (listToKrmArray (ingFilt.map encodeKrmNetpolRule))
    let egrOpt : Option KrmArray := if egrFilt.isEmpty then none else some (listToKrmArray (egrFilt.map encodeKrmNetpolRule))
    have hgEgr : (encodeKrmNetpolSpec ns).get "egress" = egrOpt.map KrmValue.arr := by
      unfold encodeKrmNetpolSpec egrOpt; dsimp only
      rw [hintra, optKrm_get, ite_pos' rfl]
      rw [show (ns.rules.filter (fun r => r.direction == .egress)) = egrFilt from rfl]
      cases he : egrFilt with
      | nil =>
        simp only [(by decide : (Nayutar.Netpol.IntraTenantMode.deny == .allow) = false),
          Bool.false_eq_true, ite_false, List.nil_append, List.map_nil, List.isEmpty_nil, ite_true, Option.map_none]
        rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
      | cons _ _ => rfl
    have hgIng : (encodeKrmNetpolSpec ns).get "ingress" = ingOpt.map KrmValue.arr := by
      unfold encodeKrmNetpolSpec ingOpt; dsimp only
      rw [hintra, optKrm_get, ite_neg' (by decide), optKrm_get, ite_pos' rfl]
      rw [show (ns.rules.filter (fun r => r.direction == .ingress)) = ingFilt from rfl]
      cases hi : ingFilt with
      | nil => simp [KrmFields.get]
      | cons _ _ => rfl
    have hIngNone : ingOpt = none → ingFilt = [] ∧ false = false := by
      intro h; unfold ingOpt at h; cases hi : ingFilt with
      | nil => exact ⟨rfl, rfl⟩
      | cons _ _ => rw [hi] at h; simp at h
    have hIngSome : ∀ arr, ingOpt = some arr → decodeKrmNetpolDirRulesAux .strict .ingress 0 false (krmArrayToList arr) = .ok (ingFilt, false, []) := by
      intro arr h; unfold ingOpt at h; cases hi : ingFilt with
      | nil => rw [hi] at h; simp at h
      | cons _ _ =>
        rw [hi] at h; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, Option.some.injEq] at h
        subst h; rw [krmArrayToList_listToKrmArray, ← hi]; exact hIngDec false
    have hEgrNone : egrOpt = none → egrFilt = [] ∧ false = false := by
      intro h; unfold egrOpt at h; cases he : egrFilt with
      | nil => exact ⟨rfl, rfl⟩
      | cons _ _ => rw [he] at h; simp at h
    have hEgrSome : ∀ arr, egrOpt = some arr → decodeKrmNetpolDirRulesAux .strict .egress 0 false (krmArrayToList arr) = .ok (egrFilt, false, []) := by
      intro arr h; unfold egrOpt at h; cases he : egrFilt with
      | nil => rw [he] at h; simp at h
      | cons _ _ =>
        rw [he] at h; simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, Option.some.injEq] at h
        subst h; rw [krmArrayToList_listToKrmArray, ← he]; exact hEgrDec false
    have hnsEq : ({ intraTenant := .deny, rules := ns.rules } : NetpolSpecIR) = ns := by
      cases ns; dsimp only at hintra; subst hintra; rfl
    rw [decodeKrmNetpolSpec_strict_eval (ingOpt := ingOpt) (egrOpt := egrOpt)
      (ingRules := ingFilt) (egrRules := egrFilt) (intraB := false)
      hextraSp hgPS hgPT hgIng hgEgr hIngNone hIngSome hEgrNone hEgrSome hbound']
    simp [hsplit', hnsEq]

theorem decodeKRM_encodeKRM_netpol (tenant : String) (ir : EnvelopeIR)
    (ns : NetpolSpecIR)
    (ht : Nayutar.Netpol.isValidTenantName tenant = true)
    (hmVal : ValidMeta ir.envMeta) (hb : ir.body = .networkpolicy ns)
    (hkind : ir.envMeta.kind = .networkpolicy)
    (hcan : canonicalNetpolRulesAux false 0 0 ns.rules = true)
    (hbound : Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64)
    (hallV : ∀ r ∈ ns.rules, ValidNetpolRule r) :
    decodeKRM .strict (encodeKRM tenant ir).primary = .ok (tenant, ir, []) := by
  have hmetaDec := decodeKrmMetadata_encodeKrmMetadata tenant ir.envMeta ht hmVal
  have hlk : lookupKrmKind (kindKrmIdentity ir.envMeta.kind).1 (kindKrmIdentity ir.envMeta.kind).2 = some ir.envMeta.kind := by
    cases ir.envMeta.kind <;> rfl
  have hspecDec := decodeKRM_encodeKRM_netpol_spec ns hcan hbound hallV
  unfold decodeKRM encodeKRM; rw [hb]
  have hirEq : ({ envMeta := ir.envMeta, body := .networkpolicy ns } : EnvelopeIR) = ir := by
    cases ir; dsimp only at hb; subst hb; rfl
  rw [hkind] at hlk hmetaDec
  simp [KrmFields.get, hlk, hmetaDec, hkind, checkExtraKrmFields, hspecDec, hirEq, bind, Except.bind]

theorem decodeKRM_encodeKRM (tenant : String) (ir : EnvelopeIR)
    (ht : Nayutar.Netpol.isValidTenantName tenant = true) (hval : ValidIR ir) :
    decodeKRM .strict (encodeKRM tenant ir).primary = .ok (tenant, ir, []) := by
  obtain ⟨hmVal, hbody⟩ := hval
  cases hb : ir.body with
  | workload ws st =>
    rw [hb] at hbody; obtain ⟨hkind, hnameLen, hws, hst⟩ := hbody
    exact decodeKRM_encodeKRM_workload tenant ir ws st ht hmVal hb hkind hnameLen hws hst
  | unit us st =>
    rw [hb] at hbody; obtain ⟨hkind, hus, hst⟩ := hbody
    exact decodeKRM_encodeKRM_unit tenant ir us st ht hmVal hb hkind hus hst
  | secret dm =>
    have hmetaDec := decodeKrmMetadata_encodeKrmMetadata tenant ir.envMeta ht hmVal
    have hlk : lookupKrmKind (kindKrmIdentity ir.envMeta.kind).1 (kindKrmIdentity ir.envMeta.kind).2 = some ir.envMeta.kind := by
      cases ir.envMeta.kind <;> rfl
    unfold decodeKRM encodeKRM; rw [hb] at hbody ⊢
    obtain ⟨hkind, hpw, hdk⟩ := hbody
    have htopKeys : krmFieldsKeysOnly ["apiVersion", "data", "kind", "metadata"]
        (.cons "apiVersion" (.str (kindKrmIdentity ir.envMeta.kind).1)
          (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm))))
            (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
              (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta)) .nil)))) = true := by
      cases dm.isEmpty <;> simp [optKrm, krmFieldsKeysOnly]
    have hextraTop := checkExtraKrmFields_ok .strict "" ["apiVersion", "data", "kind", "metadata"] htopKeys
    have hgData : (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm))))
        (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta)) .nil))).get "data" =
        if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm))) := by
      rw [optKrm_get, ite_pos' rfl]; cases dm.isEmpty <;> simp [KrmFields.get]
    have hdmDec : decKrmOptSecretData .strict (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm)))) = .ok (dm, []) := by
      rw [sortKV_of_pairwise hpw]
      cases hdm : dm with
      | nil => rfl
      | cons _ _ =>
        simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, decKrmOptSecretData]
        rw [← hdm]
        exact decodeKrmSecretDataMap_kvToKrmSecretFields .strict hdk
    have hirEq : ({ envMeta := ir.envMeta, body := .secret dm } : EnvelopeIR) = ir := by cases ir; dsimp only at hb; subst hb; rfl
    have hgKind : (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm))))
        (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta)) .nil))).get "kind" =
        some (.str (kindKrmIdentity ir.envMeta.kind).2) := by
      rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
    have hgMeta : (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmSecretFields (sortKV dm))))
        (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta)) .nil))).get "metadata" =
        some (KrmValue.obj (encodeKrmMetadata tenant ir.envMeta)) := by
      rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
    rw [hkind] at hlk hmetaDec hextraTop hgKind hgMeta hgData
    simp only [KrmFields.get, (by decide : "apiVersion" ≠ "kind"), (by decide : "apiVersion" ≠ "metadata"),
      (by decide : "apiVersion" ≠ "data"), ite_true, ite_false, hgKind, hgMeta, hlk, hmetaDec,
      hkind, hextraTop, hgData, hdmDec, hirEq, bind, Except.bind, List.nil_append]
  | configmap dm =>
    have hmetaDec := decodeKrmMetadata_encodeKrmMetadata tenant ir.envMeta ht hmVal
    have hlk : lookupKrmKind (kindKrmIdentity ir.envMeta.kind).1 (kindKrmIdentity ir.envMeta.kind).2 = some ir.envMeta.kind := by
      cases ir.envMeta.kind <;> rfl
    unfold decodeKRM encodeKRM; rw [hb] at hbody ⊢
    obtain ⟨hkind, hpw, hdk⟩ := hbody
    have htopKeys : krmFieldsKeysOnly ["apiVersion", "data", "kind", "metadata"]
        (.cons "apiVersion" (.str (kindKrmIdentity ir.envMeta.kind).1)
          (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm))))
            (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
              (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta)) .nil)))) = true := by
      cases dm.isEmpty <;> simp [optKrm, krmFieldsKeysOnly]
    have hextraTop := checkExtraKrmFields_ok .strict "" ["apiVersion", "data", "kind", "metadata"] htopKeys
    have hgData : (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm))))
        (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta)) .nil))).get "data" =
        if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm))) := by
      rw [optKrm_get, ite_pos' rfl]; cases dm.isEmpty <;> simp [KrmFields.get]
    have hdmDec : decKrmOptConfigMapData (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm)))) = .ok dm := by
      rw [sortKV_of_pairwise hpw]
      cases hdm : dm with
      | nil => rfl
      | cons _ _ =>
        simp only [List.isEmpty_cons, Bool.false_eq_true, ite_false, decKrmOptConfigMapData]
        rw [← hdm]
        exact decodeKrmKV_kvToKrmFields hdk
    have hirEq : ({ envMeta := ir.envMeta, body := .configmap dm } : EnvelopeIR) = ir := by cases ir; dsimp only at hb; subst hb; rfl
    have hgKind : (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm))))
        (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta)) .nil))).get "kind" =
        some (.str (kindKrmIdentity ir.envMeta.kind).2) := by
      rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
    have hgMeta : (optKrm "data" (if dm.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV dm))))
        (.cons "kind" (.str (kindKrmIdentity ir.envMeta.kind).2)
          (.cons "metadata" (.obj (encodeKrmMetadata tenant ir.envMeta)) .nil))).get "metadata" =
        some (KrmValue.obj (encodeKrmMetadata tenant ir.envMeta)) := by
      rw [optKrm_get, ite_neg' (by decide)]; simp [KrmFields.get]
    rw [hkind] at hlk hmetaDec hextraTop hgKind hgMeta hgData
    simp only [KrmFields.get, (by decide : "apiVersion" ≠ "kind"), (by decide : "apiVersion" ≠ "metadata"),
      (by decide : "apiVersion" ≠ "data"), ite_true, ite_false, hgKind, hgMeta, hlk, hmetaDec,
      hkind, hextraTop, hgData, hdmDec, hirEq, bind, Except.bind, List.nil_append]
  | networkpolicy ns =>
    rw [hb] at hbody; obtain ⟨hkind, hcan, hbound, hallV⟩ := hbody
    exact decodeKRM_encodeKRM_netpol tenant ir ns ht hmVal hb hkind hcan hbound hallV


end Nayutar.K8sMap.Proof
