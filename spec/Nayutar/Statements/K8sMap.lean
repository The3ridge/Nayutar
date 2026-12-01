import Nayutar.K8sMap

set_option autoImplicit false

namespace Nayutar.K8sMap

open Nayutar.Envelope (Value)

/-- Any Nayutar envelope accepted by `toKRM` round-trips losslessly through `fromKRM .strict`,
preserving tenant, completed envelope equivalence, and `OrderedSet` rule keys and orders. -/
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
          es.map Nayutar.OrderedSet.Entry.order = es'.map Nayutar.OrderedSet.Entry.order) := by
  sorry

/-- Every envelope accepted by `fromKRM` satisfies `Envelope.shape`, uniqueness, and RFC 1123
tenant validity. -/
theorem k8smap_fromKRM_well_formed (mode : Mode) (krm : KrmValue) (res : FromKRMResult)
    (h : fromKRM mode krm = .ok res) :
    Nayutar.Envelope.shape res.doc = true ∧
    res.doc.unique = true ∧
    Nayutar.Netpol.isValidTenantName res.tenant = true := by
  sorry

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
  sorry

/-- `fromKRM` never leaks `metadata.namespace` into `meta/namespace` and enforces tenant-local
reference closure under `spec/owner` and `spec/refs/*` within `Refs.maxTargets`. -/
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
  sorry

/-- Both `toKRM` and `fromKRM` are invariant under field-order permutation of unique inputs. -/
theorem k8smap_deterministic :
    (∀ (tenant : String) (a b : Value),
      a.unique = true → b.unique = true → Value.eqv a b = true →
      toKRM tenant a = toKRM tenant b) ∧
    (∀ (mode : Mode) (a b : KrmValue),
      a.unique = true → b.unique = true → KrmValue.eqv a b = true →
      fromKRM mode a = fromKRM mode b) := by
  sorry

end Nayutar.K8sMap
