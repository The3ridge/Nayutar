import Lean.Data.Json
import Nayutar.Esr

set_option autoImplicit false

open Lean
open Nayutar.Esr

namespace Nayutar.Drt.Esr

/-- Wire representation of a controller scope (either a canonical preset or a custom scope). -/
inductive ScopeWire where
  | workload (tenants : List String)
  | placement (tenants : List String)
  | custom (scope : ControllerScope)

def ScopeWire.resolve : ScopeWire → ControllerScope
  | .workload ts => workloadControllerScope ts
  | .placement ts => unitPlacementControllerScope ts
  | .custom s => s

/-- Wire operation for the `esr` DRT suite covering all five Layer 1 controller primitives. -/
inductive DrtOp where
  | reconcileWorkload (snap : WorkloadSnapshot)
  | reconcilePlacement (snap : PlacementSnapshot)
  | inScope (scope : ScopeWire) (req : Request)
  | scopesDisjoint (scopeA scopeB : ScopeWire)
  | decideRetry (errClass : ErrorClass)

/-- Parsed test case for the `esr` DRT suite. -/
structure Case where
  id : Nat
  ops : List DrtOp

private def str (j : Json) (field : String) : Except String String := do
  (← j.getObjVal? field).getStr?

private def nat (j : Json) (field : String) : Except String Nat := do
  (← j.getObjVal? field).getNat?

private def bool (j : Json) (field : String) : Except String Bool := do
  (← j.getObjVal? field).getBool?

private def list {α : Type} (j : Json) (field : String) (parse : Json → Except String α) :
    Except String (List α) := do
  let arr ← (← j.getObjVal? field).getArr?
  arr.toList.mapM parse

private def optList {α : Type} (j : Json) (field : String) (parse : Json → Except String α) :
    Except String (List α) :=
  match j.getObjVal? field with
  | .error _ => pure []
  | .ok Json.null => pure []
  | .ok v => do
    let arr ← v.getArr?
    arr.toList.mapM parse

private def optField {α : Type} (j : Json) (field : String) (parse : Json → Except String α) :
    Except String (Option α) := do
  let v ← j.getObjVal? field
  match v with
  | Json.null => pure none
  | other => pure (some (← parse other))

private def parseStrElem (j : Json) : Except String String :=
  j.getStr?

private def parsePath (j : Json) : Except String (List String) := do
  let arr ← j.getArr?
  arr.toList.mapM parseStrElem

private def parseVerb : String → Except String Verb
  | "get" => pure .get
  | "list" => pure .list
  | "watch" => pure .watch
  | "apply" => pure .apply
  | "prune" => pure .prune
  | "delete" => pure .delete
  | "updateStatus" => pure .updateStatus
  | "patchStatus" => pure .patchStatus
  | other => throw s!"unknown verb: {other}"

private def parseEntrance : String → Except String Entrance
  | "none" => pure .none
  | "spec" => pure .spec
  | "status" => pure .status
  | other => throw s!"unknown entrance: {other}"

private def parseMatchKind : String → Except String MatchKind
  | "exact" => pure .exact
  | "subtree" => pure .subtree
  | "root" => pure .root
  | other => throw s!"unknown match_kind: {other}"

private def parseNodeState : String → Except String NodeState
  | "pending" => pure .pending
  | "ready" => pure .ready
  | "not_ready" => pure .notReady
  | other => throw s!"unknown node state: {other}"

private def parseUnitPhase : String → Except String UnitPhase
  | "pending" => pure .pending
  | "running" => pure .running
  | "succeeded" => pure .succeeded
  | "failed" => pure .failed
  | "stopped" => pure .stopped
  | other => throw s!"unknown unit phase: {other}"

private def parseErrorClass : String → Except String ErrorClass
  | "cas_conflict" => pure .casConflict
  | "indeterminate" => pure .indeterminate
  | "ownership_conflict" => pure .ownershipConflict
  | "policy_denied" => pure .policyDenied
  | "invalid_input" => pure .invalidInput
  | "non_revision_patch_conflict" => pure .nonRevisionPatchConflict
  | "exists" => pure .existsErr
  | "tenant_lifecycle" => pure .tenantLifecycle
  | "out_of_scope" => pure .outOfScope
  | "other_fatal" => pure .otherFatal
  | other => throw s!"unknown error_class: {other}"

private def parseGroupKind (j : Json) : Except String GroupKind := do
  return { group := ← str j "group", kind := ← str j "kind" }

private def parseObjRef (j : Json) : Except String ObjRef := do
  return { group := ← str j "group", kind := ← str j "kind", name := ← str j "name" }

private def parseWritePerm (j : Json) : Except String WritePerm := do
  return {
    group := ← str j "group"
    kind := ← str j "kind"
    entrance := ← parseEntrance (← str j "entrance")
    verb := ← parseVerb (← str j "verb")
  }

private def hasGK {α : Type} (gk : GroupKind) : List (GroupKind × α) → Bool
  | [] => false
  | (k, _) :: rest => (k == gk) || hasGK gk rest

private def dedupLastGK {α : Type} : List (GroupKind × α) → List (GroupKind × α)
  | [] => []
  | (k, v) :: rest =>
    let rest' := dedupLastGK rest
    if hasGK k rest' then rest' else (k, v) :: rest'

private def parseScopeRule (j : Json) : Except String ScopeRule := do
  let r : ScopeRule := {
    matchKind := ← parseMatchKind (← str j "match_kind")
    prefixPath := ← list j "prefix_path" parseStrElem
    allowDelete := ← bool j "allow_delete"
  }
  if !validScopeRule r then
    throw s!"invalid scope rule: {reprStr r}"
  return r

private def parseOwnershipEntry (j : Json) : Except String (GroupKind × List ScopeRule) := do
  let gk : GroupKind := { group := ← str j "group", kind := ← str j "kind" }
  let rules ← list j "rules" parseScopeRule
  return (gk, rules)

private def parseStatusPrefixEntry (j : Json) : Except String (GroupKind × List (List String)) := do
  let gk : GroupKind := { group := ← str j "group", kind := ← str j "kind" }
  let pfxs ← list j "prefixes" parsePath
  return (gk, pfxs)

private def parseScopeWire (j : Json) : Except String ScopeWire := do
  let preset ← str j "preset"
  let tenants ← list j "tenants" parseStrElem
  match preset with
  | "workload" => pure (.workload tenants)
  | "placement" => pure (.placement tenants)
  | "custom" =>
    return .custom {
      name := ← str j "name"
      tenants := tenants
      readOnlySys := ← list j "read_only_sys" parseStrElem
      primaryKinds := ← list j "primary_kinds" parseGroupKind
      refSourceKinds := ← optList j "ref_source_kinds" parseGroupKind
      writes := ← list j "writes" parseWritePerm
      ownershipScopes := dedupLastGK (← list j "ownership_scopes" parseOwnershipEntry)
      statusPrefixes := dedupLastGK (← list j "status_prefixes" parseStatusPrefixEntry)
    }
  | other => throw s!"unknown scope preset: {other}"

private def parseRefProof (j : Json) : Except String RefProof := do
  return {
    source := ← parseObjRef (← j.getObjVal? "source")
    backRefPresent := ← bool j "back_ref_present"
    sourceRefsTarget := ← bool j "source_refs_target"
  }

private def parseRequest (j : Json) : Except String Request := do
  return {
    tenant := ← str j "tenant"
    sysResource := ← str j "sys_resource"
    object := ← parseObjRef (← j.getObjVal? "object")
    entrance := ← parseEntrance (← str j "entrance")
    verb := ← parseVerb (← str j "verb")
    leafPaths := ← list j "leaf_paths" parsePath
    statusPaths := ← list j "status_paths" parsePath
    refProof := ← optField j "ref_proof" parseRefProof
    identityHash := ← str j "identity_hash"
  }

private def parseKV (j : Json) : Except String (String × String) := do
  return (← str j "key", ← str j "value")

private def parseRefEntry (j : Json) : Except String (String × (String × String)) := do
  return (← str j "key", (← str j "kind", ← str j "name"))

private def parseMountEntry (j : Json) : Except String (String × Mount) := do
  let k ← str j "key"
  let m : Mount := {
    source := ← str j "source"
    destination := ← str j "destination"
    mountType := ← str j "mount_type"
    options := ← list j "options" parseStrElem
  }
  return (k, m)

private def parseTemplate (j : Json) : Except String ContainerTemplate := do
  return {
    image := ← str j "image"
    command := ← list j "command" parseStrElem
    args := ← list j "args" parseStrElem
    env := ← list j "env" parseKV
    mounts := ← list j "mounts" parseMountEntry
    workingDir := ← str j "working_dir"
    restart := ← str j "restart"
    stopGraceMs := ← optField j "stop_grace_ms" (fun v => v.getNat?)
    backoffBaseMs := ← optField j "backoff_base_ms" (fun v => v.getNat?)
    backoffMaxMs := ← optField j "backoff_max_ms" (fun v => v.getNat?)
    backoffResetMs := ← optField j "backoff_reset_ms" (fun v => v.getNat?)
  }

private def parseConditionEntry (j : Json) : Except String (String × Condition) := do
  let name ← str j "name"
  let c : Condition := { state := ← str j "state", reason := ← str j "reason" }
  return (name, c)

private def parsePlacement (j : Json) : Except String Placement := do
  return { node := ← str j "node", epoch := ← nat j "epoch" }

private def parseWorkloadSpec (j : Json) : Except String WorkloadSpec := do
  return {
    replicas := ← nat j "replicas"
    template := ← parseTemplate (← j.getObjVal? "template")
    refs := ← list j "refs" parseRefEntry
  }

private def parseWorkloadStatus (j : Json) : Except String WorkloadStatus := do
  return {
    observedGeneration := ← nat j "observed_generation"
    desiredUnits := ← nat j "desired_units"
    currentUnits := ← nat j "current_units"
    readyUnits := ← nat j "ready_units"
    conditions := ← list j "conditions" parseConditionEntry
  }

private def parseWorkloadItem (j : Json) : Except String WorkloadItem := do
  return {
    name := ← str j "name"
    generation := ← nat j "generation"
    revision := ← nat j "revision"
    spec := ← parseWorkloadSpec (← j.getObjVal? "spec")
    status := ← parseWorkloadStatus (← j.getObjVal? "status")
    hasStatus := ← bool j "has_status"
  }

private def parseUnitSpec (j : Json) : Except String UnitSpec := do
  return {
    owner := ← list j "owner" parseStrElem
    template := ← parseTemplate (← j.getObjVal? "template")
    refs := ← list j "refs" parseRefEntry
    placement := ← optField j "placement" parsePlacement
  }

private def parseUnitStatus (j : Json) : Except String UnitStatus := do
  return {
    phase := ← parseUnitPhase (← str j "phase")
    conditions := ← list j "conditions" parseConditionEntry
  }

private def parseUnitItem (j : Json) : Except String UnitItem := do
  return {
    name := ← str j "name"
    generation := ← nat j "generation"
    revision := ← nat j "revision"
    spec := ← parseUnitSpec (← j.getObjVal? "spec")
    status := ← parseUnitStatus (← j.getObjVal? "status")
    hasStatus := ← bool j "has_status"
  }

private def parseNodeCandidate (j : Json) : Except String NodeCandidate := do
  return {
    name := ← str j "name"
    state := ← parseNodeState (← str j "state")
    evictable := ← bool j "evictable"
  }

private def parseWorkloadSnapshot (j : Json) : Except String WorkloadSnapshot := do
  return {
    tenant := ← str j "tenant"
    workload := ← parseWorkloadItem (← j.getObjVal? "workload")
    units := ← list j "units" parseUnitItem
  }

private def parsePlacementSnapshot (j : Json) : Except String PlacementSnapshot := do
  return {
    tenant := ← str j "tenant"
    unit := ← parseUnitItem (← j.getObjVal? "unit")
    nodes := ← list j "nodes" parseNodeCandidate
  }

private def parseOp (j : Json) : Except String DrtOp := do
  match ← str j "op" with
  | "reconcile_workload" =>
    return .reconcileWorkload (← parseWorkloadSnapshot (← j.getObjVal? "snapshot"))
  | "reconcile_placement" =>
    return .reconcilePlacement (← parsePlacementSnapshot (← j.getObjVal? "snapshot"))
  | "in_scope" =>
    return .inScope (← parseScopeWire (← j.getObjVal? "scope")) (← parseRequest (← j.getObjVal? "request"))
  | "scopes_disjoint" =>
    return .scopesDisjoint (← parseScopeWire (← j.getObjVal? "scope_a")) (← parseScopeWire (← j.getObjVal? "scope_b"))
  | "decide_retry" =>
    return .decideRetry (← parseErrorClass (← str j "error_class"))
  | other => throw s!"unknown esr op: {other}"

/-- Parse one JSON line into an `esr` DRT `Case`. -/
def parseCase (line : String) : Except String Case := do
  let j ← Json.parse line
  let id ← nat j "id"
  let ops ← list j "ops" parseOp
  return { id := id, ops := ops }

private def actionKindName : ActionKind → String
  | .apply => "apply"
  | .prune => "prune"
  | .delete => "delete"
  | .updateStatus => "updateStatus"
  | .patchStatus => "patchStatus"

private def dispositionName : RetryDisposition → String
  | .failClosed => "fail_closed"
  | .retryCAS => "retry_cas"
  | .reReadOnIndeterminate => "re_read_on_indeterminate"

private def insertPairSorted {α : Type} (p : String × α) : List (String × α) → List (String × α)
  | [] => [p]
  | q :: qs =>
    if Esr.strLt p.1 q.1 then p :: q :: qs
    else q :: insertPairSorted p qs

private def sortPairs {α : Type} : List (String × α) → List (String × α)
  | [] => []
  | p :: ps => insertPairSorted p (sortPairs ps)

private def canonPairs {α : Type} (xs : List (String × α)) : List (String × α) :=
  sortPairs (Nayutar.Esr.dedupLast xs)

private def pathLt : List String → List String → Bool
  | [], [] => false
  | [], _ :: _ => true
  | _ :: _, [] => false
  | a :: as, b :: bs =>
    if a == b then pathLt as bs
    else Esr.strLt a b

private def insertPathSorted (p : List String) : List (List String) → List (List String)
  | [] => [p]
  | q :: qs =>
    if p == q then q :: qs
    else if pathLt p q then p :: q :: qs
    else q :: insertPathSorted p qs

private def sortPaths : List (List String) → List (List String)
  | [] => []
  | p :: ps => insertPathSorted p (sortPaths ps)

private def pathToJson (p : List String) : Json :=
  Json.arr (p.map toJson).toArray

private def pathsToJson (ps : List (List String)) : Json :=
  Json.arr ((sortPaths ps).map pathToJson).toArray

private def rawPathsToJson (ps : List (List String)) : Json :=
  Json.arr (ps.map pathToJson).toArray

private def kvToJson (p : String × String) : Json :=
  Json.mkObj [
    ("key", toJson p.1),
    ("value", toJson p.2)
  ]

private def refEntryToJson (p : String × (String × String)) : Json :=
  Json.mkObj [
    ("key", toJson p.1),
    ("kind", toJson p.2.1),
    ("name", toJson p.2.2)
  ]

private def mountEntryToJson (p : String × Mount) : Json :=
  Json.mkObj [
    ("key", toJson p.1),
    ("source", toJson p.2.source),
    ("destination", toJson p.2.destination),
    ("mount_type", toJson p.2.mountType),
    ("options", Json.arr (p.2.options.map toJson).toArray)
  ]

private def optNatToJson : Option Nat → Json
  | none => Json.null
  | some n => toJson n

private def templateToJson (t : ContainerTemplate) : Json :=
  Json.mkObj [
    ("image", toJson t.image),
    ("command", Json.arr (t.command.map toJson).toArray),
    ("args", Json.arr (t.args.map toJson).toArray),
    ("env", Json.arr ((canonPairs t.env).map kvToJson).toArray),
    ("mounts", Json.arr ((canonPairs t.mounts).map mountEntryToJson).toArray),
    ("working_dir", toJson t.workingDir),
    ("restart", toJson t.restart),
    ("stop_grace_ms", optNatToJson t.stopGraceMs),
    ("backoff_base_ms", optNatToJson t.backoffBaseMs),
    ("backoff_max_ms", optNatToJson t.backoffMaxMs),
    ("backoff_reset_ms", optNatToJson t.backoffResetMs)
  ]

private def optTemplateToJson : Option ContainerTemplate → Json
  | none => Json.null
  | some t => templateToJson t

private def condEntryToJson (p : String × Condition) : Json :=
  Json.mkObj [
    ("name", toJson p.1),
    ("state", toJson p.2.state),
    ("reason", toJson p.2.reason)
  ]

private def statusOpToJson (p : String × Condition) : Json :=
  Json.mkObj [
    ("op_kind", toJson "set"),
    ("name", toJson p.1),
    ("state", toJson p.2.state),
    ("reason", toJson p.2.reason)
  ]

private def placementToJson : Option Placement → Json
  | none => Json.null
  | some p =>
    Json.mkObj [
      ("node", toJson p.node),
      ("epoch", toJson p.epoch)
    ]

private def workloadStatusToJson : Option WorkloadStatus → Json
  | none => Json.null
  | some ws =>
    Json.mkObj [
      ("observed_generation", toJson ws.observedGeneration),
      ("desired_units", toJson ws.desiredUnits),
      ("current_units", toJson ws.currentUnits),
      ("ready_units", toJson ws.readyUnits),
      ("conditions", Json.arr ((canonPairs ws.conditions).map condEntryToJson).toArray)
    ]

private def reconcileErrorClass (msg : String) : String :=
  if msg.startsWith "invalid tenant " then "invalid_tenant"
  else if msg.startsWith "invalid workload name " || msg.startsWith "invalid unit name " then "invalid_name"
  else if msg.startsWith "encode desired unit spec" then "invalid_spec"
  else "other"

private def actionToJson (scope : ControllerScope) (act : Action) : Json :=
  let hasSpec := act.kind == .apply || act.kind == .prune
  let req := act.toRequest
  let projFailed := hasSpec && !req.leafPaths.all isEntranceSpecPath
  let leafPaths := if projFailed then [] else req.leafPaths
  let projErr := if projFailed then "K101" else ""
  let unitOwner : List String := match act.unitSpec with
    | some us => us.owner
    | none => []
  let unitTemplate : Option ContainerTemplate := match act.unitSpec with
    | some us => some us.template
    | none => none
  let unitRefs : List (String × (String × String)) := match act.unitSpec with
    | some us => canonPairs us.refs
    | none => []
  Json.mkObj [
    ("kind", toJson (actionKindName act.kind)),
    ("tenant", toJson act.tenant),
    ("group", toJson act.object.group),
    ("kind_name", toJson act.object.kind),
    ("name", toJson act.object.name),
    ("expected_rev", toJson act.expectedRev),
    ("has_spec", toJson hasSpec),
    ("unit_owner", Json.arr (unitOwner.map toJson).toArray),
    ("unit_template", optTemplateToJson unitTemplate),
    ("unit_refs", Json.arr (unitRefs.map refEntryToJson).toArray),
    ("leaf_paths", pathsToJson leafPaths),
    ("projection_error", toJson projErr),
    ("status_paths", rawPathsToJson req.statusPaths),
    ("placement", placementToJson act.placement),
    ("workload_status", workloadStatusToJson act.workloadStatus),
    ("status_ops", Json.arr (act.statusOps.map statusOpToJson).toArray),
    ("in_scope", toJson (inScope scope req))
  ]

private def evalOp : DrtOp → Json
  | .reconcileWorkload snap =>
    let scope := workloadControllerScope [snap.tenant]
    match reconcileWorkload snap with
    | .error msg =>
      Json.mkObj [
        ("op", toJson "reconcile_workload"),
        ("ok", toJson false),
        ("error_class", toJson (reconcileErrorClass msg)),
        ("disposition", toJson ""),
        ("actions", Json.arr #[])
      ]
    | .ok acts =>
      Json.mkObj [
        ("op", toJson "reconcile_workload"),
        ("ok", toJson true),
        ("error_class", toJson ""),
        ("disposition", toJson ""),
        ("actions", Json.arr (acts.map (actionToJson scope)).toArray)
      ]
  | .reconcilePlacement snap =>
    let scope := unitPlacementControllerScope [snap.tenant]
    match reconcilePlacement snap with
    | .error msg =>
      Json.mkObj [
        ("op", toJson "reconcile_placement"),
        ("ok", toJson false),
        ("error_class", toJson (reconcileErrorClass msg)),
        ("disposition", toJson ""),
        ("actions", Json.arr #[])
      ]
    | .ok acts =>
      Json.mkObj [
        ("op", toJson "reconcile_placement"),
        ("ok", toJson true),
        ("error_class", toJson ""),
        ("disposition", toJson ""),
        ("actions", Json.arr (acts.map (actionToJson scope)).toArray)
      ]
  | .inScope scopeW req =>
    Json.mkObj [
      ("op", toJson "in_scope"),
      ("ok", toJson (inScope scopeW.resolve req)),
      ("error_class", toJson ""),
      ("disposition", toJson ""),
      ("actions", Json.arr #[])
    ]
  | .scopesDisjoint scopeA scopeB =>
    Json.mkObj [
      ("op", toJson "scopes_disjoint"),
      ("ok", toJson (scopesDisjoint scopeA.resolve scopeB.resolve)),
      ("error_class", toJson ""),
      ("disposition", toJson ""),
      ("actions", Json.arr #[])
    ]
  | .decideRetry errClass =>
    Json.mkObj [
      ("op", toJson "decide_retry"),
      ("ok", toJson true),
      ("error_class", toJson ""),
      ("disposition", toJson (dispositionName (decideRetry errClass))),
      ("actions", Json.arr #[])
    ]

/-- Evaluate `c` and render the DRT output JSON object. -/
def caseToJson (c : Case) : Json :=
  Json.mkObj [
    ("id", toJson c.id),
    ("steps", Json.arr (c.ops.map evalOp).toArray)
  ]

end Nayutar.Drt.Esr
