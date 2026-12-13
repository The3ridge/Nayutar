import Nayutar.K8sMap
import Nayutar.Proofs.OrderedSet
import Nayutar.Proofs.K8sMap.Base
import Nayutar.Proofs.K8sMap.RoundtripCanonical
import Nayutar.Proofs.K8sMap.DecodeKrmStrict
import Nayutar.Proofs.K8sMap.ToKrmEncodeEnvelope
import Nayutar.Proofs.K8sMap.DecodeKrmValidIR
import Nayutar.Proofs.K8sMap.LeafAtMain

set_option autoImplicit false

namespace Nayutar.K8sMap

open Nayutar.K8sMap.Proof
open Nayutar.Envelope (Value Values Fields)

/-! ### Theorem 5: Field-order determinism -/

theorem k8smap_deterministic :
    (∀ (tenant : String) (a b : Value),
      a.unique = true → b.unique = true → Value.eqv a b = true →
      toKRM tenant a = toKRM tenant b) ∧
    (∀ (mode : Mode) (a b : KrmValue),
      a.unique = true → b.unique = true → KrmValue.eqv a b = true →
      fromKRM mode a = fromKRM mode b) := by
  constructor
  · intro tenant a b ha hb heqv
    unfold toKRM
    rw [ha, hb, canonValue_eq_of_eqv a ha b hb heqv]
  · intro mode a b ha hb heqv
    unfold fromKRM
    rw [ha, hb, canonKrm_eq_of_eqv a ha b hb heqv]

/-! ### Part 3: Well-formedness and tenant isolation (`fromKRM`) -/

private theorem fromKRM_ok {mode : Mode} {krm : KrmValue} {res : FromKRMResult}
    (h : fromKRM mode krm = .ok res) :
    krm.unique = true ∧
    Nayutar.Netpol.isValidTenantName res.tenant = true ∧
    Nayutar.Envelope.shape res.doc = true ∧
    refsValidInTenant res.doc = true ∧
    ∃ ir dropped,
      decodeKRM mode (canonKrm krm) = .ok (res.tenant, ir, dropped) ∧
      res.doc = encodeEnvelope ir ∧
      res.droppedFields = sortStringsUnique dropped ∧
      validateKindSchema ir.envMeta.kind res.doc = .ok () := by
  unfold fromKRM at h
  split at h
  · cases h
  · rename_i hu
    have hu' : krm.unique = true := by simpa using hu
    cases hdec : decodeKRM mode (canonKrm krm) with
    | error e => rw [hdec] at h; cases h
    | ok triple =>
      rw [hdec] at h
      rcases triple with ⟨tenant, ir, dropped⟩
      dsimp only at h
      split at h
      · cases h
      · rename_i ht
        split at h
        · cases h
        · rename_i hs
          cases hvs : validateKindSchema ir.envMeta.kind (encodeEnvelope ir) with
          | error e => rw [hvs] at h; cases h
          | ok u =>
            cases u
            rw [hvs] at h; dsimp only at h
            split at h
            · cases h
            · rename_i hr
              cases h
              exact ⟨hu', by simpa using ht, by simpa using hs, by simpa using hr,
                ir, dropped, rfl, rfl, rfl, hvs⟩

theorem k8smap_fromKRM_well_formed (mode : Mode) (krm : KrmValue) (res : FromKRMResult)
    (h : fromKRM mode krm = .ok res) :
    Nayutar.Envelope.shape res.doc = true ∧
    res.doc.unique = true ∧
    Nayutar.Netpol.isValidTenantName res.tenant = true := by
  obtain ⟨_, ht, hshape, _, _⟩ := fromKRM_ok h
  have huniq : res.doc.unique = true := by
    unfold Nayutar.Envelope.shape at hshape
    simp only [Bool.and_eq_true] at hshape
    exact hshape.1
  exact ⟨hshape, huniq, ht⟩

private theorem metaKeysOk_get_namespace_none : ∀ (m : Fields),
    Nayutar.Envelope.metaKeysOk m = true → m.get "namespace" = none
  | .nil, _ => rfl
  | .cons k v rest, h => by
    simp only [Nayutar.Envelope.metaKeysOk, Bool.and_eq_true] at h
    have hne : k ≠ "namespace" := by
      intro heq
      subst heq
      simp at h
    simp only [Fields.get, hne, ite_false]
    exact metaKeysOk_get_namespace_none rest h.2

private theorem shape_meta_namespace_none {doc : Value} (h : Nayutar.Envelope.shape doc = true) :
    doc.at ["meta", "namespace"] = none := by
  unfold Nayutar.Envelope.shape at h
  simp only [Bool.and_eq_true] at h
  cases doc with
  | record top =>
    simp only [Bool.and_eq_true] at h
    cases hm : top.get "meta" with
    | none => rw [hm] at h; simp at h
    | some mv =>
      cases mv with
      | record m =>
        rw [hm] at h
        simp only [Nayutar.Envelope.metaOk, Bool.and_eq_true] at h
        have hns := metaKeysOk_get_namespace_none m h.2.1.2.1.1.1.1.1
        simp [Value.at, hm, hns]
      | str _ => rw [hm] at h; simp at h
      | int _ => rw [hm] at h; simp at h
      | dec _ => rw [hm] at h; simp at h
      | bool _ => rw [hm] at h; simp at h
      | enum _ => rw [hm] at h; simp at h
      | qty _ _ => rw [hm] at h; simp at h
      | ref _ => rw [hm] at h; simp at h
      | list _ => rw [hm] at h; simp at h
  | str _ => simp at h
  | int _ => simp at h
  | dec _ => simp at h
  | bool _ => simp at h
  | enum _ => simp at h
  | qty _ _ => simp at h
  | ref _ => simp at h
  | list _ => simp at h

theorem k8smap_tenant_no_leak (mode : Mode) (krm : KrmValue) (res : FromKRMResult)
    (h : fromKRM mode krm = .ok res) :
    res.doc.at ["meta", "namespace"] = none ∧
    (Nayutar.Refs.targets res.doc).length ≤ Nayutar.Refs.maxTargets ∧
    ∀ o ∈ Nayutar.Refs.occurrences res.doc,
      Nayutar.Refs.inSpec o = true ∧
      Nayutar.Refs.validKeys o.keys = true ∧
      ∃ t, Nayutar.Refs.parse o.ref = some t ∧
        ((o.keys = ["spec", "owner"] ∧ t.qkind = "workload.work.nayutar" ∧ t.leaf = []) ∨
         (∃ k, o.keys = ["spec", "refs", k] ∧
           (t.qkind = "secret" ∨ t.qkind = "configmap") ∧
           (t.leaf = [] ∨ ∃ dk, t.leaf = ["spec", "data", dk]))) := by
  obtain ⟨_, _, hshape, hrefs, _⟩ := fromKRM_ok h
  unfold refsValidInTenant at hrefs
  simp only [Bool.and_eq_true, decide_eq_true_eq] at hrefs
  obtain ⟨hall, hmax⟩ := hrefs
  refine ⟨shape_meta_namespace_none hshape, hmax, ?_⟩
  intro o ho
  have h1 := List.all_eq_true.mp hall o ho
  simp only [Bool.and_eq_true] at h1
  obtain ⟨⟨hspec, hvk⟩, hparse⟩ := h1
  refine ⟨hspec, hvk, ?_⟩
  cases hp : Nayutar.Refs.parse o.ref with
  | none => rw [hp] at hparse; simp at hparse
  | some t =>
    rw [hp] at hparse
    refine ⟨t, rfl, ?_⟩
    simp only [Bool.or_eq_true] at hparse
    rcases hparse with hown | href
    · left
      simp only [Bool.and_eq_true, beq_iff_eq] at hown
      have hleaf : t.leaf = [] := by
        cases hl : t.leaf with
        | nil => rfl
        | cons _ _ => rw [hl] at hown; simp at hown
      exact ⟨hown.1.1, hown.1.2, hleaf⟩
    · right
      cases hk : o.keys with
      | nil => rw [hk] at href; simp at href
      | cons a rest1 =>
        by_cases ha : a = "spec"
        · subst ha
          cases rest1 with
          | nil => rw [hk] at href; simp at href
          | cons b rest2 =>
            by_cases hb : b = "refs"
            · subst hb
              cases rest2 with
              | nil => rw [hk] at href; simp at href
              | cons k rest3 =>
                cases rest3 with
                | nil =>
                  rw [hk] at href
                  simp only [Bool.and_eq_true, Bool.or_eq_true, beq_iff_eq] at href
                  refine ⟨k, rfl, href.1, ?_⟩
                  rcases href.2 with hemp | hdl
                  · left
                    cases hl : t.leaf with
                    | nil => rfl
                    | cons _ _ => rw [hl] at hemp; simp at hemp
                  · right
                    cases hl : t.leaf with
                    | nil => rw [hl] at hdl; simp at hdl
                    | cons l1 ls1 =>
                      by_cases hl1 : l1 = "spec"
                      · subst hl1
                        cases ls1 with
                        | nil => rw [hl] at hdl; simp at hdl
                        | cons l2 ls2 =>
                          by_cases hl2 : l2 = "data"
                          · subst hl2
                            cases ls2 with
                            | nil => rw [hl] at hdl; simp at hdl
                            | cons dk ls3 =>
                              cases ls3 with
                              | nil => exact ⟨dk, rfl⟩
                              | cons _ _ => rw [hl] at hdl; simp at hdl
                          · rw [hl] at hdl; simp [hl2] at hdl
                      · rw [hl] at hdl; simp [hl1] at hdl
                | cons _ _ => rw [hk] at href; simp at href
            · rw [hk] at href; simp [hb] at href
        · rw [hk] at href; simp [ha] at href


/-! ### Theorem 1 (`k8smap_roundtrip_canonical`) -/

theorem k8smap_roundtrip_canonical (tenant : String) (doc : Value) (out : ToKRMResult)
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
          es.map Nayutar.OrderedSet.Entry.order = es'.map Nayutar.OrderedSet.Entry.order) :=
  k8smap_roundtrip_canonical_proof tenant doc out hto

/-- Every scalar leaf of a KRM object accepted by `fromKRM` is either preserved losslessly through
`toKRM` (modulo `krmNormalize`) or explicitly recorded in `res.droppedFields`.
In `.strict` mode, `droppedFields` is empty and `toKRM` unconditionally succeeds with total leaf
preservation. In `.oracleProject` mode, `toKRM` succeeds whenever the projected envelope stays
within the KRM-representable subset (`hasUnitOwner = false ∧ hasLongWorkloadName = false`),
preserving every leaf not covered by `res.droppedFields`. -/
theorem k8smap_fromKRM_accounts_for_every_leaf (mode : Mode) (krm : KrmValue)
    (res : FromKRMResult) (h : fromKRM mode krm = .ok res) :
    (mode = .strict → res.droppedFields = []) ∧
    ((mode = .strict ∨ (hasUnitOwner res.doc = false ∧ hasLongWorkloadName res.doc = false)) →
      ∃ out, toKRM res.tenant res.doc = .ok out ∧
        ∀ p, coveredBy res.droppedFields p = false →
          (krmNormalize krm).leafAt p = (krmNormalize out.primary).leafAt p) := by
  unfold fromKRM at h
  cases huniq' : krm.unique with
  | false => rw [huniq'] at h; simp only [Bool.not_false, ite_true] at h; cases h
  | true =>
  rw [huniq'] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
  cases hdec : decodeKRM mode (canonKrm krm) with
  | error _ => rw [hdec] at h; cases h
  | ok dec3 =>
    rw [hdec] at h; rcases dec3 with ⟨ten, ir, dropped⟩; dsimp only at h
    cases htn_ : Nayutar.Netpol.isValidTenantName ten with
    | false => rw [htn_] at h; simp only [Bool.not_false, ite_true] at h; cases h
    | true =>
    rw [htn_] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
    cases hsh_ : Nayutar.Envelope.shape (encodeEnvelope ir) with
    | false => rw [hsh_] at h; simp only [Bool.not_false, ite_true] at h; cases h
    | true =>
    rw [hsh_] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
    cases hvs : validateKindSchema ir.envMeta.kind (encodeEnvelope ir) with
    | error _ => rw [hvs] at h; cases h
    | ok _ =>
      rw [hvs] at h; dsimp only at h
      cases hrf_ : refsValidInTenant (encodeEnvelope ir) with
      | false => rw [hrf_] at h; simp only [Bool.not_false, ite_true] at h; cases h
      | true =>
      rw [hrf_] at h; simp only [Bool.not_true, Bool.false_eq_true, ite_false] at h
      cases h
      have hsorted : krmTreeSorted (canonKrm krm) := canonKrm_treeSorted krm huniq'
      refine ⟨?_, ?_⟩
      · intro hst
        subst hst
        obtain ⟨hdNil, _, _⟩ := decodeKRM_strict_props hdec
        simp [hdNil, sortStringsUnique]
      · intro hcond
        have hguards : hasUnitOwner (encodeEnvelope ir) = false ∧ hasLongWorkloadName (encodeEnvelope ir) = false := by
          rcases hcond with rfl | hgl
          · obtain ⟨_, h1, h2⟩ := decodeKRM_strict_props hdec
            exact ⟨h1, h2⟩
          · exact hgl
        obtain ⟨htenV, hval⟩ := decodeKRM_validIR hsorted hdec hvs hguards.1 hguards.2
        refine ⟨encodeKRM ten ir, toKRM_encodeEnvelope htenV hval, ?_⟩
        intro p hnotCov
        have hnc : coveredBy dropped p = false := coveredBy_sortStringsUnique hnotCov
        rw [← krmNormalize_canonKrm huniq', krmNormalize_encodeKRM hval]
        exact leafAt_decodeKRM_eq hsorted hdec hval p hnc

end Nayutar.K8sMap


